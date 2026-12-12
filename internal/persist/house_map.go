// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

// UpdateHouses synchronizes all houses in a single transaction.
func (s *store) UpdateHouses(_ uint32, hs []HouseSync) ([]bool, bool) {
	if len(hs) == 0 {
		return []bool{}, true
	}
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return nil, false
	}
	defer func() { _ = tx.Rollback() }()

	changed, ok := syncHouses(tx, int64(s.cfg.WorldID), hs)
	if !ok || tx.Commit() != nil {
		return nil, false
	}
	return changed, true
}

func syncHouses(tx db.Tx, world int64, hs []HouseSync) ([]bool, bool) {
	changed := make([]bool, 0, len(hs))
	r, err := tx.StoreQuery("SELECT `id`, `price` FROM `houses` WHERE `world_id` = ?", world)
	if err != nil {
		return nil, false
	}
	prices := make(map[uint32]uint32, len(hs))
	if r != nil {
		forEach(r, func(r db.Result) {
			prices[uint32(r.Int("id"))] = uint32(r.Int("price"))
		})
	}
	for _, h := range hs {
		price, exists := prices[h.ID]
		var q string
		var args []any
		if exists {
			changed = append(changed, price != h.Price)
			q = "UPDATE `houses` SET "
			if h.Flags&HouseSyncName != 0 {
				q += "`name` = ?, "
				args = append(args, h.Name)
			}
			if h.Flags&HouseSyncTown != 0 {
				q += "`town` = ?, "
				args = append(args, int64(h.TownID))
			}
			if h.Flags&HouseSyncSize != 0 {
				q += "`size` = ?, "
				args = append(args, int64(h.Size))
			}
			if h.Flags&HouseSyncPrice != 0 {
				q += "`price` = ?, "
				args = append(args, int64(h.Price))
			}
			if h.Flags&HouseSyncRent != 0 {
				q += "`rent` = ?, "
				args = append(args, int64(h.Rent))
			}
			q += "`doors` = ?, `beds` = ?, `tiles` = ?"
			args = append(args, int64(h.Doors), int64(h.Beds), int64(h.Tiles))
			if h.Flags&HouseSyncGuild != 0 {
				q += ", `guild` = ?"
				args = append(args, b2i(h.Guild))
			}
			q += " WHERE `id` = ? AND `world_id` = ?" + tx.UpdateLimiter()
			args = append(args, int64(h.ID), world)
		} else {
			changed = append(changed, false)
			// Supply owner because the column has no default.
			q = "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`, `town`, `size`, `price`, `rent`, `doors`, `beds`, `tiles`, `guild`) VALUES (?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
			args = []any{int64(h.ID), world, h.Name, int64(h.TownID), int64(h.Size), int64(h.Price), int64(h.Rent),
				int64(h.Doors), int64(h.Beds), int64(h.Tiles), b2i(h.Guild)}
		}
		if _, err := tx.Exec(q, args...); err != nil {
			return nil, false
		}
		if !exists || h.Flags&HouseSyncPrice != 0 {
			prices[h.ID] = h.Price
		}
	}
	return changed, true
}

// ExpiredAuctions lists auctions due for processing in the requested world.
func (s *store) ExpiredAuctions(world int32, now int64) ([]Auction, bool) {
	r, err := s.db.StoreQuery("SELECT `house_id`, `player_id`, `bid`, `endtime` FROM `house_auctions` WHERE `endtime` < ? AND `world_id` = ?", now, world)
	if err != nil {
		return nil, false
	}
	// An empty auction table is a successful read. storeQuery yields no result then.
	if r == nil {
		return nil, true
	}
	var out []Auction
	forEach(r, func(r db.Result) {
		out = append(out, Auction{
			HouseID: uint32(int32(r.Int("house_id"))), PlayerID: uint32(int32(r.Int("player_id"))),
			Bid: uint32(int32(r.Int("bid"))), EndTime: r.Int("endtime"),
		})
	})
	return out, true
}

// SaveHouse writes one house and its access lists through the transactional batch path.
func (s *store) SaveHouse(rec HouseRecord) bool {
	return s.SaveHouses([]HouseRecord{rec})
}

// SaveHouses updates house state and replaces its access lists in a single transaction.
func (s *store) SaveHouses(recs []HouseRecord) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	return saveHouses(tx, int64(s.cfg.WorldID), recs, nil) == nil && tx.Commit() == nil
}

// preservedRows is the lookup form of a batch's quarantined houses.
type preservedRows struct {
	houses    map[uint32]struct{}
	positions map[position.Position]struct{}
}

func newPreservedRows(list []PreservedHouse) preservedRows {
	rows := preservedRows{houses: make(map[uint32]struct{}, len(list)), positions: make(map[position.Position]struct{})}
	for _, house := range list {
		rows.houses[house.ID] = struct{}{}
		for _, at := range house.Positions {
			rows.positions[at] = struct{}{}
		}
	}
	return rows
}

// keeps reports whether a stored tile survives a world save: the rows of a
// preserved house, and ownerless legacy rows at that house's positions.
func (p preservedRows) keeps(houseID, x, y, z int64) bool {
	if houseID != 0 {
		return houseID > 0 && houseID <= math.MaxUint32 && has(p.houses, uint32(houseID))
	}
	if x < 0 || x > math.MaxUint16 || y < 0 || y > math.MaxUint16 || z < 0 || z > math.MaxUint16 {
		return false
	}
	return has(p.positions, position.New(uint16(x), uint16(y), uint16(z)))
}

func has[K comparable](set map[K]struct{}, key K) bool {
	_, found := set[key]
	return found
}

func saveHouses(tx db.Tx, world int64, recs []HouseRecord, preserve map[uint32]struct{}) error {
	for _, rec := range recs {
		if has(preserve, rec.ID) {
			continue
		}
		if err := saveHouse(tx, world, rec); err != nil {
			return err
		}
	}
	return nil
}

func saveHouse(d db.DB, world int64, rec HouseRecord) error {
	if _, err := d.Exec("UPDATE `houses` SET `owner` = ?, `paid` = ?, `warnings` = ?, `lastwarning` = ?, `clear` = 0 WHERE `id` = ? AND `world_id` = ?"+d.UpdateLimiter(),
		int64(rec.Owner), rec.Paid, int64(rec.Warnings), rec.LastWarning, int64(rec.ID), world); err != nil {
		return err
	}
	if _, err := d.Exec("DELETE FROM `house_lists` WHERE `house_id` = ? AND `world_id` = ?", int64(rec.ID), world); err != nil {
		return err
	}
	ins := newInserter(d, "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES ")
	for _, l := range rec.Lists {
		if l.Text == "" {
			continue
		}
		if err := ins.addRow(int64(rec.ID), world, int64(l.ListID), l.Text); err != nil {
			return err
		}
	}
	return ins.flushRows()
}

// LoadHouseData reads the configured world's serialized house item data.
func (s *store) LoadHouseData(_ uint32) ([]HouseBlob, bool) {
	blobs, found, err := s.ReadHouseData(0)
	return blobs, found && err == nil
}

// ReadHouseData reads serialized items from the configured schema and returns any query failure.
func (s *store) ReadHouseData(_ uint32) ([]HouseBlob, bool, error) {
	table, hasWorld := s.schema.houseBlobTable()
	query := "SELECT `house_id`, `data` FROM `" + table + "`"
	if hasWorld {
		query += " WHERE `world_id` = " + s.worldID()
	}
	r, err := s.db.StoreQuery(query)
	if err != nil || r == nil {
		return nil, false, err
	}
	var out []HouseBlob
	forEach(r, func(r db.Result) {
		out = append(out, HouseBlob{HouseID: uint32(int32(r.Int("house_id"))), Data: r.Blob("data")})
	})
	return out, true, nil
}

// SaveHouseData receives complete blobs. The World skips the call if tile serialization fails.
func (s *store) SaveHouseData(_ uint32, blobs []HouseBlob) bool {
	return s.saveHouseBlobs(nil, blobs)
}

// SaveHouseTileBlobs replaces serialized tile contents for just one house.
func (s *store) SaveHouseTileBlobs(_ uint32, houseID uint32, blobs []HouseBlob) bool {
	for _, b := range blobs {
		if b.HouseID != houseID {
			return false
		}
	}
	return s.saveHouseBlobs(&houseID, blobs)
}

func (s *store) saveHouseBlobs(houseID *uint32, blobs []HouseBlob) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	table, hasWorld := s.schema.houseBlobTable()
	return saveHouseData(tx, table, hasWorld, int64(s.cfg.WorldID), houseID, blobs, nil) == nil && tx.Commit() == nil
}

// TileBasedHouseStorage requires one tile per HouseBlob.
func (s *store) TileBasedHouseStorage() bool { return s.schema.tileStore }

func (s storeSchema) houseBlobTable() (string, bool) {
	if s.tileStore {
		return "tile_store", s.tileStoreWorld
	}
	return "house_data", true
}

func saveHouseData(tx db.Tx, table string, hasWorld bool, world int64, houseID *uint32, blobs []HouseBlob, preserve map[uint32]struct{}) error {
	table = "`" + table + "`"
	insertSQL := "INSERT INTO " + table + " (`house_id`, `data`) VALUES "
	// scope selects the world's rows; houses extends it with the house predicate.
	scope, scopeArgs := "", []any(nil)
	if hasWorld {
		scope, scopeArgs = " WHERE `world_id` = ?", []any{world}
		insertSQL = "INSERT INTO " + table + " (`house_id`, `world_id`, `data`) VALUES "
	}
	houses := func(ids []any) error {
		where, args := scope, scopeArgs
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += "`house_id` IN " + sqlIDList(len(ids))
		_, err := tx.Exec("DELETE FROM "+table+where, append(slices.Clone(args), ids...)...)
		return err
	}
	var err error
	switch {
	case houseID != nil:
		err = houses([]any{int64(*houseID)})
	case len(preserve) != 0:
		err = deleteUnpreservedHouseData(tx, table, scope, scopeArgs, preserve, houses)
	default:
		_, err = tx.Exec("DELETE FROM "+table+scope, scopeArgs...)
	}
	if err != nil {
		return err
	}
	ins := newInserter(tx, insertSQL)
	for _, b := range blobs {
		args := make([]any, 0, 3)
		args = append(args, int64(b.HouseID))
		if hasWorld {
			args = append(args, world)
		}
		if err := ins.addRow(append(args, blob(b.Data))...); err != nil {
			return err
		}
	}
	return ins.flushRows()
}

// sqlDeleteBatch keeps ID lists far below every engine's parameter limit.
const sqlDeleteBatch = 500

// deleteUnpreservedHouseData removes the world's blobs except those of the
// preserved houses, listing the doomed houses so no statement grows with the
// preserved set.
func deleteUnpreservedHouseData(tx db.Tx, table, scope string, scopeArgs []any, preserve map[uint32]struct{}, houses func([]any) error) error {
	r, err := tx.StoreQuery("SELECT DISTINCT `house_id` FROM "+table+scope, scopeArgs...)
	if err != nil {
		return err
	}
	var doomed []any
	if r != nil {
		forEach(r, func(r db.Result) {
			id := r.Int("house_id")
			if id < 0 || id > math.MaxUint32 || !has(preserve, uint32(id)) {
				doomed = append(doomed, id)
			}
		})
	}
	for chunk := range slices.Chunk(doomed, sqlDeleteBatch) {
		if err := houses(chunk); err != nil {
			return err
		}
	}
	return nil
}

// LoadHouseTiles reads rows identifying the persisted tiles of one house.
func (s *store) LoadHouseTiles(world uint32, houseID uint32) ([]TileRow, bool) {
	tiles, found, err := s.ReadHouseTiles(world, houseID)
	return tiles, found && err == nil
}

// ReadHouseTiles loads one house's tile rows and reports database errors to the caller.
func (s *store) ReadHouseTiles(_ uint32, houseID uint32) ([]TileRow, bool, error) {
	r, err := s.db.StoreQuery(legacyTilesQuery(houseID, s.cfg.WorldID))
	if err != nil || r == nil {
		return nil, false, err
	}
	var out []TileRow
	forEach(r, func(r db.Result) {
		out = append(out, readTile(r))
	})
	return out, true, nil
}

func readTile(r db.Result) TileRow {
	return TileRow{
		ID:      uint32(int32(r.Int("id"))),
		HouseID: uint32(int32(r.Int("house_id"))),
		Pos:     position.Position{X: uint16(int32(r.Int("x"))), Y: uint16(int32(r.Int("y"))), Z: uint16(int32(r.Int("z")))},
	}
}

// HouseTileSnapshot pairs a house's tile rows with its item rows indexed by tile ID.
type HouseTileSnapshot struct {
	Tiles []TileRow
	Items map[uint32][]TileItemRow
}

// LoadHouseTileItems returns one house's tiles and item groups through the legacy boolean interface.
func (s *store) LoadHouseTileItems(world uint32, houseID uint32) ([]TileRow, map[uint32][]TileItemRow, bool) {
	snapshot, _, err := s.ReadHouseTileItems(world, houseID)
	return snapshot.Tiles, snapshot.Items, err == nil
}

// ReadHouseTileItems reads tile and item rows for one house and distinguishes absence from a query error.
func (s *store) ReadHouseTileItems(world uint32, houseID uint32) (HouseTileSnapshot, bool, error) {
	tiles, found, err := s.ReadHouseTiles(world, houseID)
	if err != nil || !found {
		return HouseTileSnapshot{}, found, err
	}
	r, err := s.db.StoreQuery("SELECT i.* FROM `tile_items` i JOIN `tiles` t ON t.`id` = i.`tile_id` AND t.`world_id` = i.`world_id` "+
		"WHERE t.`house_id` = ? AND t.`world_id` = ? ORDER BY i.`sid` DESC", houseID, s.cfg.WorldID)
	if err != nil {
		return HouseTileSnapshot{}, true, err
	}
	items := make(map[uint32][]TileItemRow)
	if r != nil {
		forEach(r, func(r db.Result) {
			item := readTileItem(r)
			items[item.TileID] = append(items[item.TileID], item)
		})
	}
	return HouseTileSnapshot{Tiles: tiles, Items: items}, true, nil
}

// ReadLegacyTileAt finds a legacy tile without a house owner and rejects ambiguous coordinates.
func (s *store) ReadLegacyTileAt(_ uint32, pos position.Position) (uint32, bool, error) {
	return legacyTileAt(s.db, int64(s.cfg.WorldID), pos)
}

func legacyTileAt(d db.DB, world int64, pos position.Position) (uint32, bool, error) {
	r, err := d.StoreQuery("SELECT `id`, `house_id` FROM `tiles` WHERE `world_id` = ? AND `x` = ? AND `y` = ? AND `z` = ? LIMIT 2",
		world, pos.X, pos.Y, pos.Z)
	if err != nil || r == nil {
		return 0, false, err
	}
	defer r.Close()
	id := uint32(r.Int("id"))
	if r.Int("house_id") != 0 || r.Next() {
		return 0, true, fmt.Errorf("tile at %s has a house owner or multiple rows", pos)
	}
	return id, true, nil
}

// TileIDAt supports the legacy positional lookup.
func (s *store) TileIDAt(_ uint32, pos position.Position) (uint32, bool) {
	r, _ := s.db.StoreQuery("SELECT `id` FROM `tiles` WHERE `x` = " + u(uint32(pos.X)) + " AND `y` = " + u(uint32(pos.Y)) +
		" AND `z` = " + u(uint32(pos.Z)) + " AND `world_id` = " + s.worldID() + " LIMIT 1")
	if r == nil {
		return 0, false
	}
	defer r.Close()
	return uint32(int32(r.Int("id"))), true
}

// LoadTileItems returns descending sid order.
func (s *store) LoadTileItems(world uint32, tileID uint32) ([]TileItemRow, bool) {
	items, found, err := s.ReadTileItems(world, tileID)
	return items, found && err == nil
}

// ReadTileItems reads the items on a persisted tile and reports database errors separately.
func (s *store) ReadTileItems(_ uint32, tileID uint32) ([]TileItemRow, bool, error) {
	r, err := s.db.StoreQuery("SELECT * FROM `tile_items` WHERE `tile_id` = " + i(int32(tileID)) + " AND `world_id` = " + s.worldID() + " ORDER BY `sid` DESC")
	if err != nil || r == nil {
		return nil, false, err
	}
	var out []TileItemRow
	forEach(r, func(r db.Result) {
		out = append(out, readTileItem(r))
	})
	return out, true, nil
}

func readTileItem(r db.Result) TileItemRow {
	return TileItemRow{
		TileID:   uint32(int32(r.Int("tile_id"))),
		SID:      int32(r.Int("sid")),
		PID:      int32(r.Int("pid")),
		ItemType: int32(r.Int("itemtype")),
		Count:    int32(r.Int("count")),
		Attrs:    r.Blob("attributes"),
	}
}

// SaveTiles replaces the world's persisted tile and item rows atomically.
func (s *store) SaveTiles(_ uint32, t []TileRow, items []TileItemRow) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	return saveTiles(tx, int64(s.cfg.WorldID), t, items, preservedRows{}) == nil && tx.Commit() == nil
}

// SaveHouseTiles replaces the tile and item rows belonging to one house.
func (s *store) SaveHouseTiles(_ uint32, houseID uint32, tiles []TileRow, items []TileItemRow) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer func() { _ = tx.Rollback() }()
	return saveHouseTiles(tx, int64(s.cfg.WorldID), houseID, tiles, items, nil) == nil && tx.Commit() == nil
}

// checkLegacyTiles locks the positional rows in chunks and returns, in ID
// order, the IDs whose ownerless row the boot read is still alive. A save that
// consumed a row leaves its position empty or owned by the house itself; that
// is accepted only while no ownerless row keeps the ID elsewhere, because
// deleting by ID would hit it.
func checkLegacyTiles(tx db.Tx, world int64, houseID uint32, legacy map[uint32]position.Position) ([]uint32, error) {
	lock := ""
	if tx.Engine() == db.EngineMySQL {
		lock = " FOR UPDATE"
	}
	type spot struct{ x, y, z uint16 }
	type stored struct{ id, house int64 }
	var alive []uint32
	for chunk := range slices.Chunk(slices.Sorted(maps.Keys(legacy)), houseIDBatchSize) {
		rows := make(map[spot][]stored, len(chunk))
		args := []any{world}
		var spots []string
		for _, id := range chunk {
			at := legacy[id]
			key := spot{at.X, at.Y, at.Z}
			if _, seen := rows[key]; !seen {
				rows[key] = nil
				spots = append(spots, "(`x` = ? AND `y` = ? AND `z` = ?)")
				args = append(args, at.X, at.Y, at.Z)
			}
		}
		r, err := tx.StoreQuery("SELECT `id`, `house_id`, `x`, `y`, `z` FROM `tiles` WHERE `world_id` = ? AND ("+strings.Join(spots, " OR ")+")"+lock, args...)
		if err != nil {
			return nil, err
		}
		if r != nil {
			forEach(r, func(r db.Result) {
				key := spot{uint16(r.Int("x")), uint16(r.Int("y")), uint16(r.Int("z"))}
				rows[key] = append(rows[key], stored{r.Int("id"), r.Int("house_id")})
			})
		}
		var consumed []uint32
		for _, id := range chunk {
			at := legacy[id]
			key := storedTileID(tx, id)
			var found, others int
			for _, row := range rows[spot{at.X, at.Y, at.Z}] {
				switch {
				case row.house == int64(houseID):
				case row.house == 0 && row.id == key:
					found++
				default:
					others++
				}
			}
			if others != 0 || found > 1 {
				return nil, fmt.Errorf("legacy tile %d no longer matches position %s", id, at)
			}
			if found == 1 {
				alive = append(alive, id)
			} else {
				consumed = append(consumed, id)
			}
		}
		if len(consumed) == 0 {
			continue
		}
		keys := make([]any, 0, len(consumed)+1)
		keys = append(keys, world)
		for _, id := range consumed {
			keys = append(keys, storedTileID(tx, id))
		}
		r, err = tx.StoreQuery("SELECT `id` FROM `tiles` WHERE `world_id` = ? AND `house_id` = 0 AND `id` IN "+sqlIDList(len(consumed))+" ORDER BY `id`"+lock, keys...)
		if err != nil {
			return nil, err
		}
		if r != nil {
			id := r.Int("id")
			r.Close()
			return nil, fmt.Errorf("legacy tile %d moved away from its position", id)
		}
	}
	return alive, nil
}

func saveHouseTiles(tx db.Tx, world int64, houseID uint32, tiles []TileRow, items []TileItemRow, legacy map[uint32]position.Position) error {
	const worldTiles = " WHERE `world_id` = ?"
	scope := worldTiles + " AND `house_id` = ?"
	args := []any{world, int64(houseID)}
	legacyIDs, err := checkLegacyTiles(tx, world, houseID, legacy)
	if err != nil {
		return err
	}
	houseTiles := "SELECT `id` FROM `tiles`" + scope
	var ids []int64
	r, err := tx.StoreQuery(houseTiles+" ORDER BY `id`", args...)
	if err != nil {
		return err
	}
	if r != nil {
		forEach(r, func(r db.Result) { ids = append(ids, r.Int("id")) })
	}
	if _, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` IN ("+houseTiles+")", append([]any{world}, args...)...); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM `tiles`"+scope, args...); err != nil {
		return err
	}
	if len(legacyIDs) != 0 {
		keys := make([]int64, len(legacyIDs))
		for i, id := range legacyIDs {
			keys[i] = storedTileID(tx, id)
		}
		err := forHouseIDBatches(int32(world), keys, func(list string, args []any) error {
			if _, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` IN ("+list+")", args...); err != nil {
				return err
			}
			_, err := tx.Exec("DELETE FROM `tiles` WHERE `world_id` = ? AND `house_id` = 0 AND `id` IN ("+list+")", args...)
			return err
		})
		if err != nil {
			return err
		}
		ids = append(ids, keys...)
		slices.Sort(ids)
	}
	if len(ids) < len(tiles) {
		r, err := tx.StoreQuery("SELECT COALESCE(MAX(`id`), -1) AS `max_id` FROM `tiles` WHERE `world_id` = ?", world)
		if err != nil {
			return err
		}
		if r == nil {
			return errors.New("missing maximum tile ID")
		}
		lastID := r.Int("max_id")
		r.Close()
		if len(ids) != 0 {
			lastID = max(lastID, ids[len(ids)-1])
		}
		if lastID+int64(len(tiles)-len(ids)) > math.MaxInt32 {
			return errors.New("tile ID exceeds int32 range")
		}
		for len(ids) < len(tiles) {
			lastID++
			ids = append(ids, lastID)
		}
	}
	byTile := itemsByTile(items)
	for i, tile := range tiles {
		if tile.HouseID != houseID {
			return fmt.Errorf("tile %d belongs to house %d", tile.ID, tile.HouseID)
		}
		if err := saveTileItems(tx, ids[i], world, tile, byTile[tile.ID]); err != nil {
			return err
		}
	}
	return nil
}

func saveTiles(tx db.Tx, world int64, tiles []TileRow, items []TileItemRow, preserve preservedRows) error {
	usedIDs := make(map[int64]struct{})
	if len(preserve.houses) == 0 {
		if _, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ?", world); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM `tiles` WHERE `world_id` = ?", world); err != nil {
			return err
		}
	} else if err := deleteUnpreservedTiles(tx, world, preserve, usedIDs); err != nil {
		return err
	}
	byTile := itemsByTile(items)
	var id int64
	for _, tile := range tiles {
		for {
			if _, used := usedIDs[id]; !used {
				break
			}
			id++
		}
		if err := saveTileItems(tx, id, world, tile, byTile[tile.ID]); err != nil {
			return err
		}
		id++
	}
	return nil
}

// deleteUnpreservedTiles empties the world's tiles and items except the rows
// preserve keeps, whose IDs it records in kept. The classification runs in Go
// so the statements carry bounded ID lists.
func deleteUnpreservedTiles(tx db.Tx, world int64, preserve preservedRows, kept map[int64]struct{}) error {
	r, err := tx.StoreQuery("SELECT `id`, `house_id`, `x`, `y`, `z` FROM `tiles` WHERE `world_id` = ?", world)
	if err != nil {
		return err
	}
	var doomed []any
	if r != nil {
		forEach(r, func(r db.Result) {
			if preserve.keeps(r.Int("house_id"), r.Int("x"), r.Int("y"), r.Int("z")) {
				kept[r.Int("id")] = struct{}{}
			} else {
				doomed = append(doomed, r.Int("id"))
			}
		})
	}
	for chunk := range slices.Chunk(doomed, sqlDeleteBatch) {
		ids := sqlIDList(len(chunk))
		args := append([]any{world}, chunk...)
		if _, err := tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` IN "+ids, args...); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM `tiles` WHERE `world_id` = ? AND `id` IN "+ids, args...); err != nil {
			return err
		}
	}
	// Items left without a surviving tile are as stale as the tiles removed above.
	_, err = tx.Exec("DELETE FROM `tile_items` WHERE `world_id` = ? AND `tile_id` NOT IN (SELECT `id` FROM `tiles` WHERE `world_id` = ?)", world, world)
	return err
}

func sqlIDList(n int) string {
	return "(?" + strings.Repeat(", ?", n-1) + ")"
}

func itemsByTile(items []TileItemRow) map[uint32][]TileItemRow {
	byTile := make(map[uint32][]TileItemRow)
	for _, it := range items {
		byTile[it.TileID] = append(byTile[it.TileID], it)
	}
	return byTile
}

func saveTileItems(d db.DB, tileID, world int64, tl TileRow, rows []TileItemRow) error {
	if _, err := d.Exec("INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (?, ?, ?, ?, ?, ?)",
		tileID, world, int64(tl.HouseID), int64(tl.Pos.X), int64(tl.Pos.Y), int64(tl.Pos.Z)); err != nil {
		return err
	}
	ins := newInserter(d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES ")
	for _, it := range rows {
		if err := ins.addRow(tileID, world, int64(it.SID), int64(it.PID), int64(it.ItemType), int64(it.Count), blob(it.Attrs)); err != nil {
			return err
		}
	}
	return ins.flushRows()
}
