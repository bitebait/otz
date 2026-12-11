// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

// TransferBatch owns its snapshots and their nested data until Transfer returns.
type TransferBatch struct {
	ID              uint64
	WorldID         int32
	Options         WorldSaveOptions
	Players         []TransferPlayer
	Houses          []TransferHouse
	SettledAuctions []Auction
	Rescue          *HouseRescue
}

// HouseRescue moves items from the observed house image to the current owner's depot.
type HouseRescue struct {
	Before HouseRentHouse
	Owner  HouseRentOwner
	Depot  HouseRentDepot
}

// TransferPlayer holds the player snapshot and whether to apply pre-save adjustments.
type TransferPlayer struct {
	Record  PlayerRecord
	PreSave bool
}

// TransferHouse collects the house metadata and item changes needed for a transfer.
type TransferHouse struct {
	ID        uint32
	Record    *HouseRecord
	ClearOnly bool
	Items     TransferHouseItems
	// Legacy rows have no house owner. The position identifies the row read by World.
	LegacyTileIDs map[uint32]position.Position
}

// An enabled format replaces the house's stored items, including with an empty snapshot.
type TransferHouseItems struct {
	Format     HouseItemsFormat
	Tiles      []TileRow
	TileItems  []TileItemRow
	HouseBlobs []HouseBlob
}

func (b TransferBatch) validate(tileStore bool) error {
	if b.Rescue != nil {
		if len(b.Houses) != 1 || len(b.Players) != 0 || len(b.SettledAuctions) != 0 {
			return errors.New("house rescue requires one isolated house change")
		}
		if err := b.Rescue.validate(b.Houses[0]); err != nil {
			return err
		}
	}
	if len(b.Players) == 0 && len(b.Houses) == 0 {
		return errors.New("transfer requires at least one player or a house")
	}
	guids := make(map[uint32]struct{}, len(b.Players))
	for _, p := range b.Players {
		rec := p.Record
		if rec.GUID == 0 {
			return errors.New("transfer player GUID must be nonzero")
		}
		if _, found := guids[rec.GUID]; found {
			return fmt.Errorf("duplicate player GUID %d", rec.GUID)
		}
		guids[rec.GUID] = struct{}{}
		rec.RequireItemSave = rec.RequireItemSave || b.requiresFullPlayers()
		if err := validatePlayerSave(&rec, false); err != nil {
			return err
		}
	}
	houses := make(map[uint32]bool, len(b.Houses))
	legacyIDs := make(map[uint32]struct{})
	for _, house := range b.Houses {
		if _, found := houses[house.ID]; found {
			return fmt.Errorf("duplicate transfer house %d", house.ID)
		}
		houses[house.ID] = house.Record != nil
		if err := house.validate(tileStore); err != nil {
			return err
		}
		for id := range house.LegacyTileIDs {
			if _, found := legacyIDs[id]; found {
				return fmt.Errorf("duplicate legacy tile ID %d", id)
			}
			legacyIDs[id] = struct{}{}
		}
	}
	for _, a := range b.SettledAuctions {
		if !houses[a.HouseID] {
			return fmt.Errorf("auction settlement requires a house record for %d", a.HouseID)
		}
		houses[a.HouseID] = false
	}
	return nil
}

func (r HouseRescue) validate(house TransferHouse) error {
	before := r.Before
	if house.ID == 0 || before.State.ID != house.ID || before.State.Clear ||
		house.Record != nil || house.ClearOnly ||
		house.Items.Format == HouseItemsDisabled || house.Items.Format != before.Items.Format {
		return errors.New("house rescue requires a replacement for the observed non-pending house items")
	}
	if len(house.LegacyTileIDs) != len(before.FallbackTiles) {
		return errors.New("house rescue must replace exactly the observed positional rows")
	}
	if len(before.FallbackTiles) != 0 {
		observed := make(map[uint32]position.Position, len(before.Items.Tiles))
		for _, tile := range before.Items.Tiles {
			if tile.HouseID != 0 {
				return fmt.Errorf("house rescue positional tile %d belongs to house %d", tile.ID, tile.HouseID)
			}
			observed[tile.ID] = tile.Pos
		}
		if !maps.Equal(house.LegacyTileIDs, observed) {
			return errors.New("house rescue requires the observed positional tiles")
		}
	}
	owner, depot := r.Owner, r.Depot
	if owner.Key.ID == 0 || owner.Key.ID != before.State.Owner ||
		!owner.PlayerFound || !owner.AccountFound || owner.GUID == 0 {
		return errors.New("house rescue requires the persisted owner and account")
	}
	if !owner.Save {
		return ErrHouseRentSaveDisabled
	}
	if depot.Slot < 0 || depot.Slot >= 100 || len(depot.After) == 0 {
		return errors.New("house rescue requires a valid destination depot")
	}
	for _, root := range depot.After {
		if root.Slot != depot.Slot {
			return fmt.Errorf("house rescue depot root belongs to slot %d", root.Slot)
		}
	}
	return nil
}

func (b TransferBatch) requiresFullPlayers() bool {
	return len(b.Players) > 1 || len(b.Houses) != 0
}

func (h TransferHouse) validate(tileStore bool) error {
	if h.Record != nil && (h.ClearOnly || h.Record.ID != h.ID) {
		return errors.New("house record must match the transfer house and excludes clear-only updates")
	}
	items := h.Items
	if len(h.LegacyTileIDs) != 0 && (h.ID == 0 || items.Format != HouseItemsRelational) {
		return errors.New("legacy tiles require a relational transfer to a nonzero house")
	}
	if err := validateHouseItems(items.Format, items.Tiles, items.TileItems, items.HouseBlobs); err != nil {
		return err
	}
	if !tileStore && len(items.HouseBlobs) > 1 {
		return errors.New("house_data allows at most one blob per house")
	}
	for _, tile := range items.Tiles {
		if tile.HouseID != h.ID {
			return fmt.Errorf("tile %d belongs to house %d", tile.ID, tile.HouseID)
		}
	}
	for _, blob := range items.HouseBlobs {
		if blob.HouseID != h.ID {
			return fmt.Errorf("blob belongs to house %d", blob.HouseID)
		}
	}
	return nil
}

func (w *worldSaveWriter) transferTables(batch TransferBatch) []string {
	var tables []string
	if batch.Rescue != nil {
		tables = append(tables, "players", "accounts", "player_depotitems", "house_lists")
		if batch.Rescue.Owner.Key.Guild {
			tables = append(tables, "guilds")
		}
	}
	if len(batch.Players) != 0 {
		tables = append(tables, "players")
	}
	if len(batch.SettledAuctions) != 0 {
		tables = append(tables, "house_auctions")
	}
	for _, h := range batch.Houses {
		tables = append(tables, "houses")
		if h.Record != nil {
			tables = append(tables, "house_lists")
		}
		tables = append(tables, w.houseItemTables(h.Items.Format)...)
	}
	slices.Sort(tables)
	return slices.Compact(tables)
}

func (batch TransferBatch) saveRecords() []PlayerRecord {
	cfg := batch.Options.config(batch.WorldID)
	records := make([]PlayerRecord, len(batch.Players))
	for i, p := range batch.Players {
		records[i] = p.Record
		records[i].RequireItemSave = records[i].RequireItemSave || batch.requiresFullPlayers()
		if p.PreSave {
			preSavePlayer(&records[i], cfg)
		}
	}
	orderSavePlayers(records)
	return records
}

func (w *worldSaveWriter) writeTransfer(tx db.Tx, batch TransferBatch, storage *worldSaveStorage, timing *WorldSaveTimings) (WorldSaveStage, error) {
	if batch.Rescue != nil {
		return w.writeHouseRescue(tx, batch.WorldID, batch.Houses[0], *batch.Rescue)
	}
	cfg := batch.Options.config(batch.WorldID)
	if stage, err := w.writePlayers(tx, storage, cfg, false, timing); err != nil {
		return stage, err
	}
	for _, house := range batch.Houses {
		if stage, err := w.writeTransferHouse(tx, int64(batch.WorldID), house); err != nil {
			return stage, err
		}
	}
	const deleteAuction = "DELETE FROM `house_auctions` WHERE `house_id` = ? AND `world_id` = ? AND `player_id` = ? AND `bid` = ? AND `endtime` = ?"
	for _, a := range batch.SettledAuctions {
		res, err := tx.Exec(deleteAuction, int64(a.HouseID), batch.WorldID, int64(a.PlayerID), int64(a.Bid), a.EndTime)
		if err != nil {
			return WorldSaveHouses, err
		}
		if res.RowsAffected() != 1 {
			return WorldSaveHouses, fmt.Errorf("auction for house %d in world %d changed or was removed", a.HouseID, batch.WorldID)
		}
	}
	return WorldSaveMarker, nil
}

func (w *worldSaveWriter) writeHouseRescue(tx db.Tx, world int32, house TransferHouse, rescue HouseRescue) (WorldSaveStage, error) {
	observed := HouseRentBatch{WorldID: world, HouseID: house.ID, Before: rescue.Before}
	if err := w.checkRentHouse(tx, observed); err != nil {
		return WorldSaveHouses, err
	}
	owner, depot := rescue.Owner, rescue.Depot
	owners, err := readHouseRentOwners(tx, world, []HouseRentOwnerKey{owner.Key}, true)
	if err != nil {
		return WorldSavePlayers, err
	}
	if owner != owners[owner.Key] {
		return WorldSavePlayers, fmt.Errorf("%w: owner %d", ErrHouseRentChanged, owner.Key.ID)
	}
	rows, err := readRentDepot(tx, owner.GUID, depot.Slot, true)
	if err != nil {
		return WorldSavePlayers, err
	}
	if !sameRentDepot(depot.Before, rows.records) {
		return WorldSavePlayers, fmt.Errorf("%w: player %d depot %d", ErrHouseRentChanged, owner.GUID, depot.Slot)
	}
	if err := writeRentDepot(tx, owner.GUID, rows, depot.After); err != nil {
		return WorldSavePlayers, err
	}
	return w.writeTransferHouseItems(tx, int64(world), house)
}

func (w *worldSaveWriter) writeTransferHouse(tx db.Tx, world int64, house TransferHouse) (WorldSaveStage, error) {
	if err := lockTransferHouse(tx, world, house.ID); err != nil {
		return WorldSaveHouses, err
	}
	switch {
	case house.Record != nil:
		if err := saveHouse(tx, world, *house.Record); err != nil {
			return WorldSaveHouses, err
		}
	case house.ClearOnly:
		const clear = "UPDATE `houses` SET `clear` = 0 WHERE `id` = ? AND `world_id` = ?"
		if _, err := tx.Exec(clear, int64(house.ID), world); err != nil {
			return WorldSaveHouses, err
		}
	}
	return w.writeTransferHouseItems(tx, world, house)
}

func (w *worldSaveWriter) writeTransferHouseItems(tx db.Tx, world int64, house TransferHouse) (WorldSaveStage, error) {
	items := house.Items
	switch items.Format {
	case HouseItemsRelational:
		return WorldSaveItems, saveHouseTiles(tx, world, house.ID, items.Tiles, items.TileItems, house.LegacyTileIDs)
	case HouseItemsBinary:
		table, hasWorld := w.schema.houseBlobTable()
		if err := w.checkHouseBlobWorld(tx, hasWorld, world); err != nil {
			return WorldSaveItems, err
		}
		return WorldSaveItems, saveHouseData(tx, table, hasWorld, world, &house.ID, items.HouseBlobs, nil)
	default:
		return WorldSaveMarker, nil
	}
}

func lockTransferHouse(tx db.Tx, world int64, id uint32) error {
	query := "SELECT 1 FROM `houses` WHERE `id` = ? AND `world_id` = ? LIMIT 1"
	if tx.Engine() == db.EngineMySQL {
		query += " FOR UPDATE"
	}
	r, err := tx.StoreQuery(query, id, world)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("house %d not found in world %d", id, world)
	}
	r.Close()
	return nil
}
