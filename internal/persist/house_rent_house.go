// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/db"
)

// HouseRentHouse holds the state and item data used to verify the house before applying rent changes.
type HouseRentHouse struct {
	State         HouseState
	Lists         []HouseAccessList
	Items         TransferHouseItems
	FallbackTiles []uint32
}

// LoadHouseRentHouse reads rent state and any requested eviction data in a single snapshot.
func (w *worldSaveWriter) LoadHouseRentHouse(ctx context.Context, worldID int32, houseID uint32, format HouseItemsFormat, fallbackTiles []uint32) (HouseRentHouse, error) {
	tx, err := db.BeginReadSnapshotContext(ctx, w.db.NewScope())
	if err != nil {
		return HouseRentHouse{}, fmt.Errorf("begin rent house snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	house, err := w.readRentHouse(tx, worldID, houseID, format, fallbackTiles, false)
	if err != nil {
		return HouseRentHouse{}, fmt.Errorf("read world %d rent house %d: %w", worldID, houseID, err)
	}
	if err := tx.Commit(); err != nil {
		return HouseRentHouse{}, fmt.Errorf("close rent house snapshot: %w", err)
	}
	return house, nil
}

func (w *worldSaveWriter) readRentHouse(tx db.Tx, worldID int32, houseID uint32, format HouseItemsFormat, fallbackTiles []uint32, lock bool) (HouseRentHouse, error) {
	if len(fallbackTiles) != 0 && format != HouseItemsRelational {
		return HouseRentHouse{}, fmt.Errorf("positional sources require relational house items")
	}
	suffix := rentReadLock(tx, lock)
	const query = "SELECT `owner`, `paid`, `warnings`, `lastwarning`, `clear` FROM `houses` WHERE `id` = ? AND `world_id` = ?"
	r, err := tx.StoreQuery(query+suffix, houseID, worldID)
	if err != nil {
		return HouseRentHouse{}, err
	}
	if r == nil {
		return HouseRentHouse{}, fmt.Errorf("%w: house %d is missing", ErrHouseRentChanged, houseID)
	}
	h := HouseRentHouse{
		State: HouseState{
			ID: houseID, Owner: uint32(r.Int("owner")), PaidUntil: r.Int("paid"),
			Warnings: uint32(r.Int("warnings")), LastWarning: r.Int("lastwarning"), Clear: int32(r.Int("clear")) != 0,
		},
		Items: TransferHouseItems{Format: format}, FallbackTiles: slices.Clone(fallbackTiles),
	}
	r.Close()
	if format == HouseItemsDisabled {
		return h, nil
	}
	const lists = "SELECT `listid`, `list` FROM `house_lists` WHERE `house_id` = ? AND `world_id` = ? ORDER BY `listid`, `list`"
	r, err = tx.StoreQuery(lists+suffix, houseID, worldID)
	if err != nil {
		return HouseRentHouse{}, err
	}
	if r != nil {
		forEach(r, func(r db.Result) {
			h.Lists = append(h.Lists, HouseAccessList{ListID: uint32(r.Int("listid")), Text: r.String("list")})
		})
	}
	switch format {
	case HouseItemsRelational:
		err = readRentHouseTiles(tx, worldID, houseID, &h, suffix)
	case HouseItemsBinary:
		err = w.readRentHouseBlobs(tx, worldID, houseID, &h.Items, suffix)
	default:
		err = fmt.Errorf("invalid rent house items format %d", format)
	}
	return h, err
}

func readRentHouseTiles(tx db.Tx, worldID int32, houseID uint32, house *HouseRentHouse, suffix string) error {
	const tile = "SELECT `id`, `house_id`, `x`, `y`, `z` FROM `tiles` WHERE `world_id` = ? AND "
	const item = "SELECT i.`tile_id`, i.`sid`, i.`pid`, i.`itemtype`, i.`count`, i.`attributes` FROM `tile_items` i "
	r, err := tx.StoreQuery(tile+"`house_id` = ? ORDER BY `id`"+suffix, worldID, houseID)
	if err != nil {
		return err
	}
	if r != nil {
		forEach(r, func(r db.Result) { house.Items.Tiles = append(house.Items.Tiles, readTile(r)) })
	}
	if len(house.FallbackTiles) != 0 {
		if len(house.Items.Tiles) != 0 {
			return fmt.Errorf("%w: house %d has associated tiles", ErrHouseRentChanged, houseID)
		}
		return readRentFallbackTiles(tx, worldID, house, tile, item, suffix)
	}
	r, err = tx.StoreQuery(item+"JOIN `tiles` t ON t.`id` = i.`tile_id` AND t.`world_id` = i.`world_id` "+
		"WHERE t.`house_id` = ? AND t.`world_id` = ? ORDER BY i.`tile_id`, i.`sid` DESC"+suffix, houseID, worldID)
	if err != nil {
		return err
	}
	if r != nil {
		forEach(r, func(r db.Result) { house.Items.TileItems = append(house.Items.TileItems, readTileItem(r)) })
	}
	return nil
}

// houseIDBatchSize bounds the IDs of one IN list, far below every engine's parameter limit.
const houseIDBatchSize = 250

// rentTileIDs maps positional tile IDs to their stored keys, dropping repeats
// and keeping first-occurrence order.
func rentTileIDs(d db.DB, ids []uint32) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	keys := make([]int64, 0, len(ids))
	for _, id := range ids {
		key := storedTileID(d, id)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
	}
	return keys
}

// forHouseIDBatches calls fn with the IN list placeholders and the world plus
// ID arguments of each chunk of keys.
func forHouseIDBatches(world int32, keys []int64, fn func(list string, args []any) error) error {
	for len(keys) != 0 {
		n := min(len(keys), houseIDBatchSize)
		args := make([]any, 0, n+1)
		args = append(args, world)
		for _, key := range keys[:n] {
			args = append(args, key)
		}
		if err := fn(placeholders(n), args); err != nil {
			return err
		}
		keys = keys[n:]
	}
	return nil
}

// readRentFallbackTiles reads every positional tile and its items in chunks
// and emits them in FallbackTiles order, so the image compares like a per-tile read.
func readRentFallbackTiles(tx db.Tx, worldID int32, house *HouseRentHouse, tile, item, suffix string) error {
	keys := rentTileIDs(tx, house.FallbackTiles)
	tiles := make(map[int64]TileRow, len(keys))
	items := make(map[int64][]TileItemRow, len(keys))
	err := forHouseIDBatches(worldID, keys, func(list string, args []any) error {
		r, err := tx.StoreQuery(tile+"`id` IN ("+list+")"+suffix, args...)
		if err != nil {
			return err
		}
		if r != nil {
			forEach(r, func(r db.Result) { tiles[r.Int("id")] = readTile(r) })
		}
		r, err = tx.StoreQuery(item+"WHERE i.`world_id` = ? AND i.`tile_id` IN ("+list+") ORDER BY i.`tile_id`, i.`sid` DESC"+suffix, args...)
		if err != nil {
			return err
		}
		if r != nil {
			forEach(r, func(r db.Result) {
				key := r.Int("tile_id")
				items[key] = append(items[key], readTileItem(r))
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range house.FallbackTiles {
		key := storedTileID(tx, id)
		pos, ok := tiles[key]
		if !ok {
			return fmt.Errorf("%w: positional tile %d is missing", ErrHouseRentChanged, id)
		}
		house.Items.Tiles = append(house.Items.Tiles, pos)
		house.Items.TileItems = append(house.Items.TileItems, items[key]...)
	}
	return nil
}

func storedTileID(d db.DB, id uint32) int64 {
	if d.Engine() == db.EngineSQLite {
		return int64(int32(id))
	}
	return int64(id)
}

func (w *worldSaveWriter) readRentHouseBlobs(tx db.Tx, worldID int32, houseID uint32, items *TransferHouseItems, suffix string) error {
	table, hasWorld := w.schema.houseBlobTable()
	query := "SELECT `data` FROM `" + table + "` WHERE `house_id` = ?"
	args := []any{houseID}
	if hasWorld {
		query += " AND `world_id` = ?"
		args = append(args, worldID)
	}
	r, err := tx.StoreQuery(query+suffix, args...)
	if err != nil {
		return err
	}
	if r != nil {
		forEach(r, func(r db.Result) {
			items.HouseBlobs = append(items.HouseBlobs, HouseBlob{HouseID: houseID, Data: r.Blob("data")})
		})
	}
	return nil
}

func sameRentHouseItems(a, b TransferHouseItems) bool {
	return a.Format == b.Format && slices.Equal(a.Tiles, b.Tiles) &&
		slices.EqualFunc(a.TileItems, b.TileItems, func(x, y TileItemRow) bool {
			return x.TileID == y.TileID && x.SID == y.SID && x.PID == y.PID &&
				x.ItemType == y.ItemType && x.Count == y.Count && bytes.Equal(x.Attrs, y.Attrs)
		}) && slices.EqualFunc(a.HouseBlobs, b.HouseBlobs, func(x, y HouseBlob) bool {
		return x.HouseID == y.HouseID && bytes.Equal(x.Data, y.Data)
	})
}

func (w *worldSaveWriter) writeRentEviction(tx db.Tx, plan HouseRentBatch) (WorldSaveStage, error) {
	err := forHouseIDBatches(plan.WorldID, rentTileIDs(tx, plan.Before.FallbackTiles), func(list string, args []any) error {
		_, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` IN ("+list+")", args...)
		return err
	})
	if err != nil {
		return WorldSaveItems, err
	}
	return w.writeTransferHouse(tx, int64(plan.WorldID), *plan.Eviction)
}
