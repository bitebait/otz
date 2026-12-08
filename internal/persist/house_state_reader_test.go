// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestHouseStateReaderSeparatesEmptyFromSQLError(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		var reader HouseStateReader = s
		rows, err := reader.ReadHouseState(0)
		if err != nil || rows != nil {
			t.Fatalf("empty houses: %v, %v", rows, err)
		}
		lists, err := reader.ReadAllHouseLists(0)
		if err != nil || lists != nil {
			t.Fatalf("empty lists: %v, %v", lists, err)
		}

		houseWorld(t, d)
		rows, err = reader.ReadHouseState(0)
		legacy, ok := s.LoadHouseState(0)
		if err != nil || !ok || len(rows) != 2 || len(legacy) != len(rows) {
			t.Fatalf("houses: %v, %v (legacy %v, %v)", rows, err, legacy, ok)
		}
		for i := range rows {
			if rows[i] != legacy[i] {
				t.Fatalf("house %d: %v, legacy %v", i, rows[i], legacy[i])
			}
		}
		lists, err = reader.ReadAllHouseLists(0)
		legacyLists, ok := s.LoadAllHouseLists(0)
		if err != nil || !ok || len(lists[1]) != 3 || len(lists) != len(legacyLists) {
			t.Fatalf("lists: %v, %v (legacy %v, %v)", lists, err, legacyLists, ok)
		}

		mustExec(t, d, "ALTER TABLE `houses` RENAME TO `m16_missing_houses`")
		mustExec(t, d, "ALTER TABLE `house_lists` RENAME TO `m16_missing_lists`")
		if rows, err := reader.ReadHouseState(0); err == nil || rows != nil {
			t.Fatalf("missing houses table reported as empty: %v, %v", rows, err)
		}
		if lists, err := reader.ReadAllHouseLists(0); err == nil || lists != nil {
			t.Fatalf("missing lists table reported as empty: %v, %v", lists, err)
		}
		if rows, ok := s.LoadHouseState(0); ok || rows != nil {
			t.Fatalf("legacy loader changed: %v, %v", rows, ok)
		}
	})
}

func TestRentHouseCommitWithoutRowidSQLite(t *testing.T) {
	d := worldSaveFixture(t, func(t *testing.T, mod ...func(*Config)) (*store, db.Source) { return env(t, mod...) })
	const columns = "`id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL DEFAULT 0, `house_id` INTEGER NOT NULL, `x` INTEGER NOT NULL, `y` INTEGER NOT NULL, `z` INTEGER NOT NULL"
	rebuildTiles(t, d.(db.DB), "CREATE TABLE `tiles_new` ("+columns+", PRIMARY KEY (`id`, `world_id`)) WITHOUT ROWID")
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+
		"(8, 0, 1, 100, 100, 7), (3, 0, 1, 101, 100, 7), (9, 0, 2, 102, 100, 7)")
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+
		"(8, 0, 1, 0, 2148, 4, 'house'), (3, 0, 1, 0, 2152, 2, 'second'), (9, 0, 1, 0, 2160, 3, 'cleared')")
	mustExec(t, d, "UPDATE `houses` SET `owner` = 100 WHERE `id` = 2 AND `world_id` = 0")
	w := NewWorldSaveWriter(d, Config{})
	key := HouseRentOwnerKey{ID: 100}
	owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
	if err != nil {
		t.Fatal(err)
	}
	owner := owners[key]
	const (
		tileItems = "SELECT COUNT(*) AS n FROM `tile_items` WHERE `world_id` = 0 AND `tile_id` IN "
		clear     = "SELECT `clear` AS n FROM `houses` WHERE `id` = 2 AND `world_id` = 0"
	)

	evictBefore, err := w.LoadHouseRentHouse(t.Context(), 0, 1, HouseItemsRelational, nil)
	if err != nil || len(evictBefore.Items.Tiles) != 2 || evictBefore.Items.Tiles[0].ID != 3 || len(evictBefore.Items.TileItems) != 2 {
		t.Fatalf("eviction source: %+v, %v", evictBefore, err)
	}
	previous, err := w.LoadHouseRentDepot(t.Context(), 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	evict := HouseRentBatch{ID: 1, HouseID: 1, Before: evictBefore, Owner: &owner,
		Eviction: &TransferHouse{ID: 1, Record: &HouseRecord{ID: 1}, Items: TransferHouseItems{Format: HouseItemsRelational}},
		Depot: &HouseRentDepot{Slot: 2, Before: previous, After: []ItemRecord{
			item(2, 2152, 2, []byte("second")), item(2, 2148, 4, []byte("house"))}},
	}
	if got := w.CommitHouseRent(t.Context(), evict); got.Outcome != WorldSaveCommitted || got.Err != nil {
		t.Fatalf("eviction = %+v", got)
	}
	depot, err := w.LoadHouseRentDepot(t.Context(), 100, 2)
	if err != nil || !sameRentDepot(depot, evict.Depot.After) || dbtest.Count(t, d, tileItems+"(3, 8)") != 0 ||
		dbtest.Count(t, d, "SELECT `owner` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0") != 0 ||
		dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = 0") != 0 ||
		dbtest.Count(t, d, tileItems+"(9)") != 1 {
		t.Fatalf("eviction result: depot %v: %v", depot, err)
	}

	clearBefore, err := w.LoadHouseRentHouse(t.Context(), 0, 2, HouseItemsRelational, nil)
	if err != nil || !clearBefore.State.Clear || len(clearBefore.Items.Tiles) != 1 {
		t.Fatalf("clear source: %+v, %v", clearBefore, err)
	}
	pending := HouseRentBatch{ID: 2, HouseID: 2, Before: clearBefore, Owner: &owner,
		Eviction: &TransferHouse{ID: 2, ClearOnly: true, Items: TransferHouseItems{Format: HouseItemsRelational}},
		Depot:    &HouseRentDepot{Slot: 7, After: []ItemRecord{item(7, 2160, 3, []byte("cleared"))}},
	}
	if got := w.CommitHouseRent(t.Context(), pending); got.Outcome != WorldSaveCommitted || got.Err != nil {
		t.Fatalf("pending clear = %+v", got)
	}
	depot, err = w.LoadHouseRentDepot(t.Context(), 100, 7)
	if err != nil || !sameRentDepot(depot, pending.Depot.After) || dbtest.Count(t, d, tileItems+"(9)") != 0 ||
		dbtest.Count(t, d, clear) != 0 {
		t.Fatalf("pending clear result: depot %v: %v", depot, err)
	}
}

func TestRentHouseTilesReadWithoutRowidSQLite(t *testing.T) {
	_, d := env(t)
	houseWorld(t, d)
	const columns = "`id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL DEFAULT 0, `house_id` INTEGER NOT NULL, `x` INTEGER NOT NULL, `y` INTEGER NOT NULL, `z` INTEGER NOT NULL"
	rebuildTiles(t, d.(db.DB), "CREATE TABLE `tiles_new` ("+columns+", PRIMARY KEY (`id`, `world_id`)) WITHOUT ROWID")
	mustExec(t, d.(db.DB), "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+
		"(8, 0, 1, 100, 101, 7), (3, 0, 1, 102, 101, 7), (5, 0, 2, 104, 101, 7)")
	tx, err := db.BeginReadSnapshot(d.NewScope())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var house HouseRentHouse
	if err := readRentHouseTiles(tx, 0, 1, &house, ""); err != nil {
		t.Fatalf("WITHOUT ROWID tiles: %v", err)
	}
	if got := house.Items.Tiles; len(got) != 2 || got[0].ID != 3 || got[1].ID != 8 {
		t.Fatalf("tiles = %v, want ids 3, 8", got)
	}
}
