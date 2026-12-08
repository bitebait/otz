// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

// HouseTileBatch indexes one world's tiles by house and position, with item rows grouped by tile ID.
type HouseTileBatch struct {
	TilesByHouse map[uint32][]TileRow
	ItemsByTile  map[uint32][]TileItemRow
	TilesAt      map[position.Position]uint32
	// TileHouseByID maps every tile of the world to its house_id, 0 when unowned.
	TileHouseByID map[uint32]uint32
}

// HouseTileBatchReader allows the world loader to read the relational map state in one snapshot.
type HouseTileBatchReader interface {
	LoadHouseTileBatch(worldID uint32) (HouseTileBatch, error)
}

const worldTilesQuery = "SELECT `id`, `house_id`, `x`, `y`, `z` FROM `tiles` WHERE `world_id` = ?"
const worldTileItemsQuery = "SELECT `tile_id`, `sid`, `pid`, `itemtype`, `count`, `attributes` FROM `tile_items` WHERE `world_id` = ?"

// LoadHouseTileBatch reads tiles and items against the same view so they agree during map loading.
func (s *store) LoadHouseTileBatch(worldID uint32) (HouseTileBatch, error) {
	tx, err := db.BeginReadSnapshot(s.db.NewScope())
	if err != nil {
		return HouseTileBatch{}, fmt.Errorf("begin house tile snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	batch, err := readHouseTileBatch(tx, worldID)
	if err != nil {
		return HouseTileBatch{}, err
	}
	if err := tx.Commit(); err != nil {
		return HouseTileBatch{}, fmt.Errorf("close house tile snapshot: %w", err)
	}
	return batch, nil
}

func readHouseTileBatch(tx db.Tx, worldID uint32) (HouseTileBatch, error) {
	order := " ORDER BY `id`"
	byRowid := false
	if tx.Engine() == db.EngineSQLite {
		// Without rowid order the tiles are re-sequenced per house below.
		var err error
		if byRowid, err = tilesEnumerateByRowid(tx); err != nil {
			return HouseTileBatch{}, fmt.Errorf("probe world %d tile order: %w", worldID, err)
		}
		order = ""
		if byRowid {
			order = " ORDER BY rowid"
		}
	}
	world := int32(worldID)
	rows, err := tx.StoreQuery(worldTilesQuery+order, world)
	if err != nil {
		return HouseTileBatch{}, fmt.Errorf("read world %d tiles: %w", worldID, err)
	}
	batch := HouseTileBatch{
		TilesByHouse:  make(map[uint32][]TileRow),
		ItemsByTile:   make(map[uint32][]TileItemRow),
		TilesAt:       make(map[position.Position]uint32),
		TileHouseByID: make(map[uint32]uint32),
	}
	ids := make(map[string]struct{})
	ambiguous := make(map[position.Position]struct{})
	if rows != nil {
		forEach(rows, func(r db.Result) {
			tile := readTile(r)
			ids[r.String("id")] = struct{}{}
			batch.TilesByHouse[tile.HouseID] = append(batch.TilesByHouse[tile.HouseID], tile)
			batch.TileHouseByID[tile.ID] = tile.HouseID
			pos := tile.Pos
			if !tileCoordinate(r, "x", pos.X) || !tileCoordinate(r, "y", pos.Y) || !tileCoordinate(r, "z", pos.Z) {
				return
			}
			if _, ok := batch.TilesAt[pos]; ok {
				ambiguous[pos] = struct{}{}
			}
			batch.TilesAt[pos] = tile.ID
		})
	}
	rows, err = tx.StoreQuery(worldTileItemsQuery, world)
	if err != nil {
		return HouseTileBatch{}, fmt.Errorf("read world %d tile items: %w", worldID, err)
	}
	if rows != nil {
		forEach(rows, func(r db.Result) {
			// Both buffers belong to this world, so the raw ID completes the join.
			if _, ok := ids[r.String("tile_id")]; ok {
				row := readTileItem(r)
				batch.ItemsByTile[row.TileID] = append(batch.ItemsByTile[row.TileID], row)
			}
		})
	}
	for _, items := range batch.ItemsByTile {
		slices.SortStableFunc(items, func(a, b TileItemRow) int {
			return cmp.Compare(b.SID, a.SID)
		})
	}
	if tx.Engine() == db.EngineSQLite && !byRowid {
		if err := restoreLegacyTileOrder(tx, worldID, batch.TilesByHouse); err != nil {
			return HouseTileBatch{}, err
		}
	}
	for pos := range ambiguous {
		r, err := tx.StoreQuery("SELECT `id` FROM `tiles` WHERE `x` = ? AND `y` = ? AND `z` = ? AND `world_id` = ? LIMIT 1",
			pos.X, pos.Y, pos.Z, world)
		if err != nil {
			return HouseTileBatch{}, fmt.Errorf("resolve world %d tile at %v: %w", worldID, pos, err)
		}
		if r != nil {
			batch.TilesAt[pos] = uint32(int32(r.Int("id")))
			r.Close()
		}
	}
	return batch, nil
}

// legacyTilesQuery is the per-house selector of loadHouseTiles; it must stay
// textually identical so that SQLite plans and enumerates the rows alike.
func legacyTilesQuery(houseID uint32, worldID int32) string {
	return "SELECT * FROM `tiles` WHERE `house_id` = " + u(houseID) + " AND `world_id` = " + strconv.FormatInt(int64(worldID), 10)
}

// tileOrderProbe lists the tiles indexes with the settings that decide how the
// legacy selector enumerates rows. A table without indexes yields one row with
// a NULL index.
const tileOrderProbe = "SELECT (SELECT `reverse_unordered_selects` FROM pragma_reverse_unordered_selects) AS `reverse`, " +
	"(SELECT COUNT(*) FROM `sqlite_master` WHERE `type` = 'table' AND `name` = 'sqlite_stat1') AS `has_stat`, " +
	"l.`name` AS `idx`, l.`origin` AS `origin`, l.`partial` AS `partial`, " +
	"(SELECT group_concat(x.`name`, ',') FROM (SELECT `name` FROM pragma_index_xinfo(l.`name`) WHERE `key` = 1 ORDER BY `seqno`) x) AS `keys`, " +
	"(SELECT COUNT(*) FROM pragma_index_xinfo(l.`name`) WHERE `key` = 1 AND (`cid` = -2 OR `name` IN ('house_id', 'world_id'))) AS `leads` " +
	"FROM (SELECT 1) d LEFT JOIN pragma_index_list('tiles') l"

// skipScanRows is the average rows per `id` from which SQLite may skip-scan the
// canonical (id, world_id) index (a LogEst of 42, about 18 rows).
const skipScanRows = 18

// tilesEnumerateByRowid reports whether the legacy per-house selector walks
// `tiles` in rowid order for every house and world, so that one ORDER BY rowid
// pass reproduces it. It holds only when no index can serve a house_id or
// world_id lookup (inert indexes, or the canonical UNIQUE(id, world_id) that
// cannot skip-scan). It never depends on a query plan, which varies with the
// literal house and with ANALYZE. Any doubt or unreadable pragma answers false;
// only contention or a closed database is returned, as the data reads would fail alike.
func tilesEnumerateByRowid(tx db.Tx) (bool, error) {
	r, err := tx.StoreQuery(tileOrderProbe)
	if err != nil || r == nil {
		return false, probeFailure(err)
	}
	var canonical []string
	hasStat, ok := false, true
	forEach(r, func(r db.Result) {
		hasStat = r.Int("has_stat") != 0
		ok = ok && r.Int("reverse") == 0
		name := r.String("idx")
		switch partial := r.Int("partial") != 0; {
		case name == "":
		case r.String("origin") == "pk":
			ok = false
		case !partial && r.String("origin") == "u" && r.String("keys") == "id,world_id":
			canonical = append(canonical, name)
		case partial || r.Int("leads") != 0:
			ok = false
		}
	})
	if !ok || !hasStat {
		return ok, nil
	}
	for _, name := range canonical {
		if safe, err := canonicalIndexSkipsNothing(tx, name); !safe || err != nil {
			return false, err
		}
	}
	return true, nil
}

func probeFailure(err error) error {
	if db.IsWriteContention(err) || errors.Is(err, context.Canceled) || errors.Is(err, db.ErrClosed) {
		return err
	}
	return nil
}

func canonicalIndexSkipsNothing(tx db.Tx, index string) (bool, error) {
	r, err := tx.StoreQuery("SELECT `stat` FROM `sqlite_stat1` WHERE `tbl` = 'tiles' AND `idx` = ?", index)
	if err != nil {
		return false, probeFailure(err)
	}
	if r == nil {
		return true, nil
	}
	stat := r.String("stat")
	r.Close()
	fields := strings.Fields(stat)
	if slices.Contains(fields, "noskipscan") {
		return true, nil
	}
	var counts []int
	for _, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil {
			break
		}
		counts = append(counts, n)
	}
	return len(counts) >= 2 && counts[1] < skipScanRows, nil
}

// restoreLegacyTileOrder rereads the order of the legacy selector for each
// house inside the same snapshot and applies it to the batch.
func restoreLegacyTileOrder(tx db.Tx, worldID uint32, byHouse map[uint32][]TileRow) error {
	world := int32(worldID)
	for house, tiles := range byHouse {
		r, err := tx.StoreQuery(legacyTilesQuery(house, world))
		if err != nil {
			return fmt.Errorf("read world %d house %d legacy tile order: %w", worldID, house, err)
		}
		rank := make(map[uint32]int, len(tiles))
		if r != nil {
			forEach(r, func(r db.Result) { rank[readTile(r).ID] = len(rank) })
		}
		slices.SortStableFunc(tiles, func(a, b TileRow) int { return cmp.Compare(rank[a.ID], rank[b.ID]) })
	}
	return nil
}

func tileCoordinate(row db.Result, column string, value uint16) bool {
	return row.String(column) == strconv.FormatUint(uint64(value), 10)
}
