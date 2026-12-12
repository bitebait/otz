// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

// HouseItemUpdates replaces items only for the listed houses. An empty list
// leaves all items untouched. A nil pointer in WorldSaveBatch replaces the
// world's items using the batch's legacy fields.
type HouseItemUpdates struct {
	// Entries use only ID, Items and LegacyTileIDs.
	Houses []TransferHouse
}

func (b WorldSaveBatch) writtenHouseItems() HouseItemsFormat {
	if b.HouseItemUpdates != nil && len(b.HouseItemUpdates.Houses) == 0 {
		return HouseItemsDisabled
	}
	return b.HouseItems
}

func (b WorldSaveBatch) validateHouseItemUpdates(tileStore bool) error {
	if len(b.Tiles) != 0 || len(b.TileItems) != 0 || len(b.HouseBlobs) != 0 {
		return errors.New("selective house items require empty world item fields")
	}
	if err := validateHouseItems(b.HouseItems, nil, nil, nil); err != nil {
		return err
	}
	houses := b.HouseItemUpdates.Houses
	if len(houses) == 0 && len(b.Houses) == 0 {
		return nil
	}
	var preserved preservedRows
	if len(b.PreserveHouses) != 0 {
		preserved = newPreservedRows(b.PreserveHouses)
	}
	seen := make(map[uint32]struct{}, max(len(b.Houses), len(houses)))
	for _, rec := range b.Houses {
		if err := validateSelectedHouse(rec.ID, seen, preserved.houses); err != nil {
			return err
		}
	}
	clear(seen)
	positions := make(map[position.Position]uint32)
	for _, house := range houses {
		if err := validateSelectedHouse(house.ID, seen, preserved.houses); err != nil {
			return err
		}
		if house.Record != nil || house.ClearOnly {
			return fmt.Errorf("house %d item update contains metadata", house.ID)
		}
		if b.HouseItems == HouseItemsDisabled || house.Items.Format != b.HouseItems {
			return fmt.Errorf("house %d items do not match the world save format", house.ID)
		}
		if err := house.validate(tileStore); err != nil {
			return fmt.Errorf("house %d items: %w", house.ID, err)
		}
		for _, tile := range house.Items.Tiles {
			if _, found := positions[tile.Pos]; found || has(preserved.positions, tile.Pos) {
				return fmt.Errorf("overlapping tile position %s", tile.Pos)
			}
			positions[tile.Pos] = house.ID
		}
	}
	return validateSelectedLegacyTiles(houses, positions, preserved.positions)
}

func validateSelectedHouse(id uint32, seen, preserved map[uint32]struct{}) error {
	if id == 0 {
		return errors.New("selected house ID must be nonzero")
	}
	if has(seen, id) || has(preserved, id) {
		return fmt.Errorf("house %d is repeated or preserved", id)
	}
	seen[id] = struct{}{}
	return nil
}

func validateSelectedLegacyTiles(houses []TransferHouse, positions map[position.Position]uint32, preserved map[position.Position]struct{}) error {
	ids := make(map[uint32]struct{})
	legacyPositions := make(map[position.Position]struct{})
	for _, house := range houses {
		for id, at := range house.LegacyTileIDs {
			if has(ids, id) {
				return fmt.Errorf("duplicate legacy tile ID %d", id)
			}
			owner := positions[at]
			if has(legacyPositions, at) || has(preserved, at) || (owner != 0 && owner != house.ID) {
				return fmt.Errorf("overlapping legacy tile position %s", at)
			}
			ids[id] = struct{}{}
			legacyPositions[at] = struct{}{}
		}
	}
	return nil
}

func (w *worldSaveWriter) writeHouseItemUpdates(tx db.Tx, world int64, format HouseItemsFormat, houses []TransferHouse) error {
	byID := func(a, b TransferHouse) int { return cmp.Compare(a.ID, b.ID) }
	if !slices.IsSortedFunc(houses, byID) {
		houses = slices.Clone(houses)
		slices.SortFunc(houses, byID)
	}
	if format == HouseItemsRelational {
		return saveHouseTilesBatch(tx, world, houses)
	}
	table, hasWorld := w.schema.houseBlobTable()
	if err := w.checkHouseBlobWorld(tx, hasWorld, world); err != nil {
		return err
	}
	for _, house := range houses {
		if err := saveHouseData(tx, table, hasWorld, world, &house.ID, house.Items.HouseBlobs, nil); err != nil {
			return fmt.Errorf("save house %d blobs: %w", house.ID, err)
		}
	}
	return nil
}

type houseTileSaveIDs struct {
	legacy []uint32
	reused []int64
}

func saveHouseTilesBatch(tx db.Tx, world int64, houses []TransferHouse) error {
	ids := make([]houseTileSaveIDs, len(houses))
	// Check legacy ownership before deleting rows from any group.
	for i, house := range houses {
		if len(house.LegacyTileIDs) == 0 {
			continue
		}
		legacy, err := checkLegacyTiles(tx, world, house.ID, house.LegacyTileIDs)
		if err != nil {
			return fmt.Errorf("save house %d tiles: %w", house.ID, err)
		}
		ids[i].legacy = legacy
	}
	for start := 0; start < len(houses); start += houseIDBatchSize {
		end := min(start+houseIDBatchSize, len(houses))
		if err := removeHouseTileGroup(tx, world, houses[start:end], ids[start:end]); err != nil {
			return err
		}
	}

	lastID, missing, tileCount := int64(-1), 0, 0
	for i, house := range houses {
		count := len(house.Items.Tiles)
		ids[i].reused = ids[i].reused[:min(count, len(ids[i].reused))]
		reused := ids[i].reused
		if len(reused) != 0 {
			lastID = max(lastID, reused[len(reused)-1])
		}
		missing += count - len(reused)
		tileCount += count
	}
	if missing != 0 {
		r, err := tx.StoreQuery("SELECT COALESCE(MAX(`id`), -1) AS `max_id` FROM `tiles` WHERE `world_id` = ?", world)
		if err != nil {
			return err
		}
		if r == nil {
			return errors.New("missing maximum tile ID")
		}
		lastID = max(lastID, r.Int("max_id"))
		r.Close()
		if lastID > math.MaxInt32-int64(missing) {
			return errors.New("tile ID exceeds int32 range")
		}
	}
	return insertHouseTileBatch(tx, world, houses, ids, lastID, tileCount)
}

func removeHouseTileGroup(tx db.Tx, world int64, houses []TransferHouse, ids []houseTileSaveIDs) error {
	args := make([]any, 2, len(houses)+2)
	args[0], args[1] = world, world
	for _, house := range houses {
		args = append(args, int64(house.ID))
	}
	scope := " WHERE `world_id` = ? AND `house_id` IN " + sqlIDList(len(houses))
	r, err := tx.StoreQuery("SELECT `house_id`, `id` FROM `tiles`"+scope+" ORDER BY `house_id`, `id`", args[1:]...)
	if err != nil {
		return err
	}
	if r != nil {
		i := 0
		forEach(r, func(r db.Result) {
			houseID := uint32(r.Int("house_id"))
			for houses[i].ID < houseID {
				i++
			}
			ids[i].reused = append(ids[i].reused, r.Int("id"))
		})
	}
	if _, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` IN (SELECT `id` FROM `tiles`"+scope+")", args...); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM `tiles`"+scope, args[1:]...); err != nil {
		return err
	}
	var legacyKeys []int64
	for i := range ids {
		if len(ids[i].legacy) == 0 {
			continue
		}
		for _, id := range ids[i].legacy {
			key := storedTileID(tx, id)
			legacyKeys = append(legacyKeys, key)
			ids[i].reused = append(ids[i].reused, key)
		}
		slices.Sort(ids[i].reused)
	}
	return forHouseIDBatches(int32(world), legacyKeys, func(list string, args []any) error {
		if _, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` IN ("+list+")", args...); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM `tiles` WHERE `world_id` = ? AND `house_id` = 0 AND `id` IN ("+list+")", args...)
		return err
	})
}

func insertHouseTileBatch(tx db.Tx, world int64, houses []TransferHouse, ids []houseTileSaveIDs, lastID int64, tileCount int) error {
	type tileKey struct{ house, local uint32 }
	storedIDs := make(map[tileKey]int64, tileCount)
	tiles := newInserter(tx, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES ")
	for i, house := range houses {
		for j, tile := range house.Items.Tiles {
			var id int64
			if j < len(ids[i].reused) {
				id = ids[i].reused[j]
			} else {
				lastID++
				id = lastID
			}
			storedIDs[tileKey{house.ID, tile.ID}] = id
			if err := tiles.addRow(id, world, int64(house.ID), int64(tile.Pos.X), int64(tile.Pos.Y), int64(tile.Pos.Z)); err != nil {
				return err
			}
		}
	}
	if err := tiles.flushRows(); err != nil {
		return err
	}
	items := newInserter(tx, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES ")
	for _, house := range houses {
		for _, it := range house.Items.TileItems {
			id := storedIDs[tileKey{house.ID, it.TileID}]
			if err := items.addRow(id, world, int64(it.SID), int64(it.PID), int64(it.ItemType), int64(it.Count), blob(it.Attrs)); err != nil {
				return err
			}
		}
	}
	return items.flushRows()
}
