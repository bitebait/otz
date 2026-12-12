// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/position"
)

func openHouseSaveSQLite(t testing.TB) db.Handle {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	schema, err := os.ReadFile(filepath.Join(filepath.Dir(source), "..", "..", "schemas", "sqlite.sql"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "houses.sqlite")
	raw, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.ExecContext(t.Context(), string(schema))
	if err := errors.Join(err, raw.Close()); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(db.Options{Type: "sqlite", File: file})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("close house save database: %v", err)
		}
	})
	return d
}

func selectedHouseFixture(t *testing.T) db.ContextSource {
	t.Helper()
	return worldSaveFixture(t, func(t *testing.T, _ ...func(*Config)) (*store, db.Source) {
		return nil, openHouseSaveSQLite(t)
	})
}

type houseSQLCounts struct {
	meta, items, maxID, guard, checks int
}

func (c *houseSQLCounts) record(query string) {
	switch {
	case strings.HasPrefix(query, "SELECT 1 FROM `houses` WHERE `world_id` <> ?"):
		c.guard++
	case strings.Contains(query, "MAX(`id`)") && strings.Contains(query, "`tiles`"):
		c.maxID++
	case strings.Contains(query, "`houses`") || strings.Contains(query, "`house_lists`"):
		c.meta++
	case strings.Contains(query, "`tiles`") || strings.Contains(query, "`tile_items`") ||
		strings.Contains(query, "`house_data`") || strings.Contains(query, "`tile_store`"):
		c.items++
	}
}

func observeHouseSQL(d db.ContextSource, counts *houseSQLCounts) *worldSaveSource {
	return &worldSaveSource{
		ContextSource: d,
		query:         func(q string, _ []any) { counts.record(q) },
		exec: func(_ int, q string, _ db.Tx) error {
			counts.record(q)
			return nil
		},
		tableExists: func(name string) {
			switch name {
			case "houses", "house_lists", "tiles", "tile_items", "house_data", "tile_store":
				counts.checks++
			}
		},
	}
}

func selectedHouseBatch(format HouseItemsFormat, houses ...TransferHouse) WorldSaveBatch {
	return WorldSaveBatch{HouseItems: format, HouseItemUpdates: &HouseItemUpdates{Houses: houses}}
}

func relationalHouseUpdate(id uint32, at position.Position) TransferHouse {
	return TransferHouse{ID: id, Items: TransferHouseItems{
		Format: HouseItemsRelational,
		Tiles:  []TileRow{{ID: 0, HouseID: id, Pos: at}},
		TileItems: []TileItemRow{
			{TileID: 0, SID: 1, ItemType: 1987, Count: 1},
			{TileID: 0, SID: 2, PID: 1, ItemType: 2148, Count: 8, Attrs: []byte{0, 1}},
		},
	}}
}

func saveSelectedAndCount(t *testing.T, w WorldSaveWriter, counts *houseSQLCounts, batch WorldSaveBatch, want houseSQLCounts) WorldSaveResult {
	t.Helper()
	*counts = houseSQLCounts{}
	got := w.SaveWorld(t.Context(), batch)
	if got.Outcome != WorldSaveCommitted || got.Err != nil {
		t.Fatalf("save = %+v", got)
	}
	if *counts != want {
		t.Fatalf("house SQL = %+v, want %+v", *counts, want)
	}
	t.Logf("house SQL: meta=%d items=%d max_id=%d guard=%d checks=%d", counts.meta, counts.items, counts.maxID, counts.guard, counts.checks)
	return got
}

func TestWorldSaveSelectedHouseSQL(t *testing.T) {
	d := selectedHouseFixture(t)
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (9, 0, 2, 20, 20, 7), (10, 1, 1, 10, 10, 7)")
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (9, 0, 1, 2148, 9, 'retained'), (10, 1, 1, 2148, 10, 'other')")
	var counts houseSQLCounts
	w := NewWorldSaveWriter(observeHouseSQL(d, &counts), Config{})
	update := relationalHouseUpdate(1, position.New(10, 10, 7))
	first := selectedHouseBatch(HouseItemsRelational, update)
	first.Houses = []HouseRecord{{ID: 1, Owner: 100, Lists: []HouseAccessList{{ListID: 256, Text: "first"}}}}
	committed := saveSelectedAndCount(t, w, &counts, first, houseSQLCounts{meta: 3, items: 5, maxID: 1})
	if want := (WorldSaveWorkload{Houses: 1, HouseItemUpdates: 1}); committed.Workload != want {
		t.Fatalf("workload = %+v, want %+v", committed.Workload, want)
	}
	const itemRows = "SELECT `world_id`, `tile_id`, `sid`, `pid`, `count` FROM `tile_items` ORDER BY `world_id`, `tile_id`, `sid`"
	wantRows(t, "first save", rows(t, d, itemRows, "world_id", "tile_id", "sid", "pid", "count"),
		"world_id=0|tile_id=9|sid=1|pid=0|count=9", "world_id=0|tile_id=10|sid=1|pid=0|count=1",
		"world_id=0|tile_id=10|sid=2|pid=1|count=8", "world_id=1|tile_id=10|sid=1|pid=0|count=10")
	unchanged := selectedHouseBatch(HouseItemsRelational)
	unchanged.GlobalsSaved = true
	unchanged.GlobalStorage = map[StorageKey]string{"10": "updated"}
	second := saveSelectedAndCount(t, w, &counts, unchanged, houseSQLCounts{})
	if second.PreviousOperationID != committed.OperationID || second.OperationID == committed.OperationID ||
		second.Timings[SavePhaseItems].Runs != 0 || second.Timings[SavePhaseHouses].Runs != 0 {
		t.Fatalf("unchanged save = %+v", second)
	}
	wantRows(t, "globals", rows(t, d, "SELECT `value` FROM `global_storage` WHERE `world_id` = 0", "value"), "value=updated")
	metaOnly := selectedHouseBatch(HouseItemsRelational)
	metaOnly.Houses = []HouseRecord{{ID: 1, Owner: 101, Lists: []HouseAccessList{{ListID: 256, Text: "new"}, {ListID: 257}}}}
	saveSelectedAndCount(t, w, &counts, metaOnly, houseSQLCounts{meta: 3})
	update.Items.TileItems[1].Count = 6
	mustExec(t, d, "UPDATE `houses` SET `clear` = 1 WHERE `id` = 1 AND `world_id` = 0")
	saveSelectedAndCount(t, w, &counts, selectedHouseBatch(HouseItemsRelational, update), houseSQLCounts{items: 5})
	wantRows(t, "updated child", rows(t, d, "SELECT `pid`, `count`, hex(`attributes`) AS attrs FROM `tile_items` WHERE `world_id` = 0 AND `tile_id` = 10 AND `sid` = 2", "pid", "count", "attrs"),
		"pid=1|count=6|attrs=0001")
	update.Items.Tiles, update.Items.TileItems = nil, nil
	saveSelectedAndCount(t, w, &counts, selectedHouseBatch(HouseItemsRelational, update), houseSQLCounts{items: 3})
	wantRows(t, "retained items", rows(t, d, itemRows, "world_id", "tile_id", "sid", "pid", "count"),
		"world_id=0|tile_id=9|sid=1|pid=0|count=9", "world_id=1|tile_id=10|sid=1|pid=0|count=10")
	wantRows(t, "retained tiles", rows(t, d, "SELECT `world_id`, `id`, `house_id` FROM `tiles` ORDER BY `world_id`, `id`", "world_id", "id", "house_id"),
		"world_id=0|id=9|house_id=2", "world_id=1|id=10|house_id=1")
	wantRows(t, "house metadata", rows(t, d, "SELECT `world_id`, `id`, `owner`, `clear` FROM `houses` ORDER BY `world_id`, `id`", "world_id", "id", "owner", "clear"),
		"world_id=0|id=1|owner=101|clear=1", "world_id=0|id=2|owner=0|clear=1", "world_id=1|id=1|owner=103|clear=0")
	wantRows(t, "house lists", rows(t, d, "SELECT `world_id`, `listid`, `list` FROM `house_lists` ORDER BY `world_id`, `listid`", "world_id", "listid", "list"),
		"world_id=0|listid=256|list=new", "world_id=1|listid=256|list=Mundo1")
}

func TestWorldSaveSelectedHouseBlobs(t *testing.T) {
	for _, tc := range []struct {
		table string
		store bool
	}{
		{table: "house_data"},
		{table: "tile_store", store: true},
	} {
		t.Run(tc.table, func(t *testing.T) {
			d := selectedHouseFixture(t)
			if tc.store {
				mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
				mustExec(t, d, "INSERT INTO `tile_store` (`house_id`, `world_id`, `data`) VALUES (1, 1, 'other')")
			}
			table := "`" + tc.table + "`"
			mustExec(t, d, "INSERT INTO "+table+" (`house_id`, `world_id`, `data`) VALUES (2, 0, 'retained')")
			var counts houseSQLCounts
			w := NewWorldSaveWriter(observeHouseSQL(d, &counts), Config{TileBasedHouseStorage: tc.store})
			update := TransferHouse{ID: 1, Items: TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte("one")}}}}
			if tc.store {
				update.Items.HouseBlobs = append(update.Items.HouseBlobs, HouseBlob{HouseID: 1, Data: []byte("two")})
			}
			batch := selectedHouseBatch(HouseItemsBinary, update)
			got := saveSelectedAndCount(t, w, &counts, batch, houseSQLCounts{items: 2})
			n := len(update.Items.HouseBlobs)
			if want := (WorldSaveWorkload{HouseItemUpdates: 1, HouseBlobs: n, BlobBytes: 3 * int64(n)}); got.Workload != want {
				t.Fatalf("workload = %+v, want %+v", got.Workload, want)
			}
			q := "SELECT `house_id`, `world_id`, `data` FROM " + table + " ORDER BY `world_id`, `house_id`, `data`"
			kept := []string{"house_id=2|world_id=0|data=retained", "house_id=1|world_id=1|data=other"}
			want := []string{"house_id=1|world_id=0|data=one"}
			if tc.store {
				want = append(want, "house_id=1|world_id=0|data=two")
			}
			wantRows(t, "stored blobs", rows(t, d, q, "house_id", "world_id", "data"), append(want, kept...)...)
			saveSelectedAndCount(t, w, &counts, selectedHouseBatch(HouseItemsBinary), houseSQLCounts{})
			update.Items.HouseBlobs = nil
			saveSelectedAndCount(t, w, &counts, selectedHouseBatch(HouseItemsBinary, update), houseSQLCounts{items: 1})
			wantRows(t, "retained blobs", rows(t, d, q, "house_id", "world_id", "data"), kept...)
		})
	}
}

func TestWorldSaveSelectedHouseLegacyBlobGuard(t *testing.T) {
	d := selectedHouseFixture(t)
	mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
	mustExec(t, d, "INSERT INTO `tile_store` (`house_id`, `data`) VALUES (1, 'first'), (2, 'second')")
	mustExec(t, d, "CREATE TABLE delete_order (`house_id` INTEGER NOT NULL)")
	mustExec(t, d, "CREATE TRIGGER record_deletions AFTER DELETE ON `tile_store` BEGIN INSERT INTO delete_order VALUES (OLD.house_id); END")
	var counts houseSQLCounts
	w := NewWorldSaveWriter(observeHouseSQL(d, &counts), Config{TileBasedHouseStorage: true}).(*worldSaveWriter)
	empty := selectedHouseBatch(HouseItemsBinary)
	saveSelectedAndCount(t, w, &counts, empty, houseSQLCounts{})
	if tables := w.writeTables(empty); len(tables) != 0 || w.writesLegacyTileStore(empty.writtenHouseItems()) {
		t.Fatalf("empty update plans tables %v or the legacy sentinel", tables)
	}
	items := TransferHouseItems{Format: HouseItemsBinary}
	batch := selectedHouseBatch(HouseItemsBinary, TransferHouse{ID: 2, Items: items}, TransferHouse{ID: 1, Items: items})
	if tables := w.writeTables(batch); !slices.Equal(tables, []string{"tile_store"}) || !w.writesLegacyTileStore(batch.writtenHouseItems()) {
		t.Fatalf("legacy updates plan tables %v or miss the sentinel", tables)
	}
	if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil {
		t.Fatalf("unscoped multiworld save = %+v", got)
	}
	if counts != (houseSQLCounts{guard: 1}) {
		t.Fatalf("rejected update SQL = %+v", counts)
	}
	for _, table := range []string{"global_storage", "players", "houses"} {
		mustExec(t, d, "DELETE FROM `"+table+"` WHERE `world_id` = 1")
	}
	saveSelectedAndCount(t, w, &counts, batch, houseSQLCounts{items: 2, guard: 1})
	if batch.HouseItemUpdates.Houses[0].ID != 2 {
		t.Fatal("save reordered the caller's slice")
	}
	wantRows(t, "deletion order", rows(t, d, "SELECT `house_id` FROM delete_order ORDER BY rowid", "house_id"), "house_id=1", "house_id=2")
	if n := dbtest.Count(t, d, "SELECT count(*) AS n FROM `tile_store`"); n != 0 {
		t.Fatalf("tile_store has %d rows after clearing", n)
	}
}

func TestWorldSaveSelectedHouseValidation(t *testing.T) {
	source := &worldSaveSource{ContextSource: openHouseSaveSQLite(t)}
	w := NewWorldSaveWriter(source, Config{})
	at, next := position.New(10, 10, 7), position.New(20, 20, 7)
	for _, tc := range []struct {
		name string
		edit func(*WorldSaveBatch, *TransferHouse)
	}{
		{"top-level tiles", func(b *WorldSaveBatch, h *TransferHouse) { b.Tiles = h.Items.Tiles }},
		{"top-level children", func(b *WorldSaveBatch, h *TransferHouse) { b.TileItems = h.Items.TileItems }},
		{"top-level blobs", func(b *WorldSaveBatch, _ *TransferHouse) { b.HouseBlobs = []HouseBlob{{HouseID: 1}} }},
		{"duplicate metadata", func(b *WorldSaveBatch, _ *TransferHouse) { b.Houses = []HouseRecord{{ID: 1}, {ID: 1}} }},
		{"zero metadata ID", func(b *WorldSaveBatch, _ *TransferHouse) { b.Houses = []HouseRecord{{}} }},
		{"zero house ID", func(_ *WorldSaveBatch, h *TransferHouse) { h.ID = 0 }},
		{"duplicate house ID", func(b *WorldSaveBatch, h *TransferHouse) {
			b.HouseItemUpdates.Houses = append(b.HouseItemUpdates.Houses, *h)
		}},
		{"house metadata in item update", func(_ *WorldSaveBatch, h *TransferHouse) { h.Record = &HouseRecord{ID: h.ID} }},
		{"clear flag in item update", func(_ *WorldSaveBatch, h *TransferHouse) { h.ClearOnly = true }},
		{"disabled update", func(b *WorldSaveBatch, h *TransferHouse) {
			b.HouseItems, h.Items = HouseItemsDisabled, TransferHouseItems{}
		}},
		{"mismatched format", func(_ *WorldSaveBatch, h *TransferHouse) { h.Items.Format = HouseItemsBinary }},
		{"wrong tile house", func(_ *WorldSaveBatch, h *TransferHouse) { h.Items.Tiles[0].HouseID = 2 }},
		{"child without tile", func(_ *WorldSaveBatch, h *TransferHouse) { h.Items.TileItems[1].TileID = 99 }},
		{"duplicate local tile key", func(_ *WorldSaveBatch, h *TransferHouse) {
			h.Items.Tiles = append(h.Items.Tiles, TileRow{ID: 0, HouseID: h.ID, Pos: next})
		}},
		{"wrong blob house", func(b *WorldSaveBatch, h *TransferHouse) {
			b.HouseItems = HouseItemsBinary
			h.Items = TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 2}}}
		}},
		{"multiple house data blobs", func(b *WorldSaveBatch, h *TransferHouse) {
			b.HouseItems = HouseItemsBinary
			h.Items = TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1}, {HouseID: 1}}}
		}},
		{"preserved house", func(b *WorldSaveBatch, h *TransferHouse) {
			b.PreserveHouses = []PreservedHouse{{ID: h.ID, Positions: []position.Position{at}}}
		}},
		{"preserved metadata", func(b *WorldSaveBatch, _ *TransferHouse) {
			b.Houses = []HouseRecord{{ID: 2}}
			b.PreserveHouses = []PreservedHouse{{ID: 2, Positions: []position.Position{next}}}
		}},
		{"legacy in binary format", func(b *WorldSaveBatch, h *TransferHouse) {
			b.HouseItems, h.Items = HouseItemsBinary, TransferHouseItems{Format: HouseItemsBinary}
			h.LegacyTileIDs = map[uint32]position.Position{0: at}
		}},
		{"duplicate legacy key", func(b *WorldSaveBatch, h *TransferHouse) {
			h.LegacyTileIDs = map[uint32]position.Position{0: at}
			peer := relationalHouseUpdate(2, next)
			peer.LegacyTileIDs = map[uint32]position.Position{0: next}
			b.HouseItemUpdates.Houses = append(b.HouseItemUpdates.Houses, peer)
		}},
		{"duplicate legacy position", func(_ *WorldSaveBatch, h *TransferHouse) {
			h.LegacyTileIDs = map[uint32]position.Position{0: at, 1: at}
		}},
		{"legacy position held by preserved house", func(b *WorldSaveBatch, h *TransferHouse) {
			h.LegacyTileIDs = map[uint32]position.Position{0: next}
			b.PreserveHouses = []PreservedHouse{{ID: 2, Positions: []position.Position{next}}}
		}},
		{"legacy position written by another house", func(b *WorldSaveBatch, h *TransferHouse) {
			h.LegacyTileIDs = map[uint32]position.Position{0: next}
			b.HouseItemUpdates.Houses = append(b.HouseItemUpdates.Houses, relationalHouseUpdate(2, next))
		}},
		{"tile position written by another house", func(b *WorldSaveBatch, _ *TransferHouse) {
			b.HouseItemUpdates.Houses = append(b.HouseItemUpdates.Houses, relationalHouseUpdate(2, at))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batch := selectedHouseBatch(HouseItemsRelational, relationalHouseUpdate(1, at))
			tc.edit(&batch, &batch.HouseItemUpdates.Houses[0])
			got := w.SaveWorld(t.Context(), batch)
			if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil || got.Attempts != 0 || source.begun != 0 {
				t.Fatalf("invalid save = %+v, begins = %d", got, source.begun)
			}
		})
	}
}

func TestWorldSaveSelectedHouseLegacyTiles(t *testing.T) {
	d := selectedHouseFixture(t)
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy'), (0, 1, 0, 'Other legacy')")
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (0, 0, 0, 11, 10, 7), (7, 0, 0, 20, 20, 7), (8, 0, 0, 30, 30, 7), (9, 0, 2, 40, 40, 7), (0, 1, 0, 10, 10, 7)")
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (0, 0, 1, 2148, 4, 'legacy'), (7, 0, 1, 2148, 7, 'quarantined'), (8, 0, 1, 2148, 8, 'unclaimed'), (9, 0, 1, 2148, 9, 'omitted'), (0, 1, 1, 2148, 10, 'other')")
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (3, 0, 0, 'Quarantined')")
	at := position.New(10, 10, 7)
	update := relationalHouseUpdate(1, at)
	update.LegacyTileIDs = map[uint32]position.Position{0: at}
	batch := selectedHouseBatch(HouseItemsRelational, update)
	batch.PreserveHouses = []PreservedHouse{{ID: 3, Positions: []position.Position{position.New(20, 20, 7)}}}
	var counts houseSQLCounts
	w := NewWorldSaveWriter(observeHouseSQL(d, &counts), Config{})
	if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil {
		t.Fatalf("save with moved legacy ID = %+v", got)
	}
	wantRows(t, "moved legacy item", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `tile_id` = 0 AND `world_id` = 0", "count"), "count=4")
	mustExec(t, d, "UPDATE `tiles` SET `x` = 10 WHERE `id` = 0 AND `world_id` = 0")
	saveSelectedAndCount(t, w, &counts, batch, houseSQLCounts{items: 8})
	saveSelectedAndCount(t, w, &counts, batch, houseSQLCounts{items: 7})
	q := "SELECT t.`world_id`, t.`id`, t.`house_id`, i.`count` FROM `tiles` t JOIN `tile_items` i ON t.`id` = i.`tile_id` AND t.`world_id` = i.`world_id` ORDER BY t.`world_id`, t.`id`, i.`sid`"
	wantRows(t, "migration and retained rows", rows(t, d, q, "world_id", "id", "house_id", "count"),
		"world_id=0|id=0|house_id=1|count=1", "world_id=0|id=0|house_id=1|count=8", "world_id=0|id=7|house_id=0|count=7",
		"world_id=0|id=8|house_id=0|count=8", "world_id=0|id=9|house_id=2|count=9", "world_id=1|id=0|house_id=0|count=10")
}

func TestWorldSaveSelectedHouseTileGroups(t *testing.T) {
	d := selectedHouseFixture(t)
	const count = 251
	houses := make([]TransferHouse, 0, count)
	for id := uint32(count); id > 0; id-- {
		if id > 2 {
			mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (?, 0, 0, 'House')", id)
		}
		update := relationalHouseUpdate(id, position.New(uint16(id), 10, 7))
		update.Items.TileItems[1].Count = int32(id)
		if id == 2 {
			update.Items.Tiles, update.Items.TileItems = nil, nil
		}
		houses = append(houses, update)
	}
	const insertTile = "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (?, ?, ?, ?, 10, 7)"
	mustExec(t, d, insertTile, 7, 0, 2, 2)
	mustExec(t, d, insertTile, 900, 0, count, count)
	mustExec(t, d, insertTile, math.MaxInt32, 1, 1, 2)
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (7, 0, 1, 2148, 7, 'removed')")
	var counts houseSQLCounts
	w := NewWorldSaveWriter(observeHouseSQL(d, &counts), Config{})
	batch := selectedHouseBatch(HouseItemsRelational, houses...)
	houses[0].LegacyTileIDs = map[uint32]position.Position{7: position.New(2, 10, 7)}
	if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil {
		t.Fatalf("save with legacy tile from earlier group = %+v", got)
	}
	wantRows(t, "retained after rejection", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 0 AND `tile_id` = 7", "count"), "count=7")
	houses[0].LegacyTileIDs = nil
	saveSelectedAndCount(t, w, &counts, batch, houseSQLCounts{items: 12, maxID: 1})
	if houses[0].ID != count {
		t.Fatalf("input order changed: first house = %d", houses[0].ID)
	}
	wantRows(t, "saved tiles by world", rows(t, d, "SELECT `world_id`, COUNT(*) AS n FROM `tiles` GROUP BY `world_id` ORDER BY `world_id`", "world_id", "n"),
		"world_id=0|n=250", "world_id=1|n=1")
	const children = "SELECT t.`house_id`, t.`id`, i.`pid`, i.`count`, hex(i.`attributes`) AS attrs FROM `tiles` t JOIN `tile_items` i ON t.`id` = i.`tile_id` AND t.`world_id` = i.`world_id` WHERE t.`world_id` = 0 AND i.`sid` = 2 AND t.`house_id` IN (1, 2, 250, 251) ORDER BY t.`house_id`"
	wantRows(t, "children across groups", rows(t, d, children, "house_id", "id", "pid", "count", "attrs"),
		"house_id=1|id=901|pid=1|count=1|attrs=0001", "house_id=250|id=1149|pid=1|count=250|attrs=0001", "house_id=251|id=900|pid=1|count=251|attrs=0001")
	saveSelectedAndCount(t, w, &counts, batch, houseSQLCounts{items: 12})
}

func TestWorldSaveSelectedHouseTileIDOverflow(t *testing.T) {
	d := selectedHouseFixture(t)
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (?, 0, 2, 20, 10, 7)", math.MaxInt32)
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (?, 0, 1, 2148, 8, 'old')", math.MaxInt32)
	first := relationalHouseUpdate(1, position.New(1, 10, 7))
	second := relationalHouseUpdate(2, position.New(2, 10, 7))
	w := NewWorldSaveWriter(d, Config{})
	got := w.SaveWorld(t.Context(), selectedHouseBatch(HouseItemsRelational, first, second))
	if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil || !strings.Contains(got.Err.Error(), "tile ID exceeds int32 range") {
		t.Fatalf("save at maximum tile ID = %+v", got)
	}
	wantRows(t, "old tile", rows(t, d, "SELECT `house_id`, `x` FROM `tiles` WHERE `world_id` = 0", "house_id", "x"), "house_id=2|x=20")
	wantRows(t, "old item", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 0", "count"), "count=8")
}

func TestWorldSaveSelectedHouseAtomic(t *testing.T) {
	d := selectedHouseFixture(t)
	w := NewWorldSaveWriter(d, Config{})
	before, after := worldSaveRecords(false), worldSaveRecords(true)
	baseline := w.SaveWorld(t.Context(), before)
	if baseline.Outcome != WorldSaveCommitted || baseline.Err != nil {
		t.Fatalf("baseline = %+v", baseline)
	}
	batch := after
	batch.HouseItemUpdates = &HouseItemUpdates{Houses: []TransferHouse{{ID: 1, Items: TransferHouseItems{
		Format: after.HouseItems, Tiles: after.Tiles, TileItems: after.TileItems,
	}}}}
	batch.Tiles, batch.TileItems = nil, nil
	fault := errors.New("injected write failure")
	source := &worldSaveSource{ContextSource: d}
	w = NewWorldSaveWriter(source, Config{})
	for _, tc := range []struct {
		name      string
		statement string
		wantStage WorldSaveStage
	}{
		{"before marker", "UPDATE `world_save_commits`", WorldSaveMarker},
		{"between tile and item inserts", "INSERT INTO `tile_items`", WorldSaveItems},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source.exec = func(_ int, q string, _ db.Tx) error {
				if strings.HasPrefix(q, tc.statement) {
					return fault
				}
				return nil
			}
			if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != tc.wantStage || !errors.Is(got.Err, fault) {
				t.Fatalf("save = %+v, want rollback at %s with %v", got, tc.wantStage, fault)
			}
			checkWorldSaveState(t, d, before, baseline.OperationID)
		})
	}
	lost := errors.New("commit response lost")
	source.exec = nil
	source.end = func(tx db.Tx) error {
		if err := tx.Commit(); err != nil {
			return err
		}
		return lost
	}
	got := w.SaveWorld(t.Context(), batch)
	if got.Outcome != WorldSaveCommitted || got.Stage != WorldSaveCommit || !errors.Is(got.Err, lost) || got.CleanupErr != nil {
		t.Fatalf("reconciled save = %+v", got)
	}
	checkWorldSaveState(t, d, after, got.OperationID)
	beforeReconcile := source.begun + 2
	source.begin = func(_ context.Context, attempt int) error {
		if attempt == beforeReconcile {
			return fault
		}
		return nil
	}
	unconfirmed := w.SaveWorld(t.Context(), batch)
	if unconfirmed.Outcome != WorldSaveIndeterminate || unconfirmed.Stage != WorldSaveCommit || !errors.Is(unconfirmed.Err, lost) || !errors.Is(unconfirmed.CleanupErr, fault) {
		t.Fatalf("unconfirmed save = %+v", unconfirmed)
	}
	checkWorldSaveState(t, d, after, unconfirmed.OperationID)
}

func BenchmarkWorldSaveSelectedHouseItems(b *testing.B) {
	for _, tc := range []struct {
		name   string
		legacy bool
		houses int
	}{
		{name: "legacy", legacy: true, houses: 16},
		{name: "unchanged"},
		{name: "sparse", houses: 1},
		{name: "all", houses: 16},
	} {
		b.Run(tc.name, func(b *testing.B) {
			d := openHouseSaveSQLite(b)
			if err := db.EnsureWorldSaveSchema(d); err != nil {
				b.Fatal(err)
			}
			const count = 16
			houses := make([]TransferHouse, 0, count)
			for id := uint32(1); id <= count; id++ {
				if _, err := d.Exec("INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (?, 0, 0, 'House')", id); err != nil {
					b.Fatal(err)
				}
				houses = append(houses, relationalHouseUpdate(id, position.New(uint16(id), 10, 7)))
			}
			w := NewWorldSaveWriter(d, Config{})
			if got := w.SaveWorld(b.Context(), selectedHouseBatch(HouseItemsRelational, houses...)); got.Outcome != WorldSaveCommitted || got.Err != nil {
				b.Fatalf("seed save = %+v", got)
			}
			batch := selectedHouseBatch(HouseItemsRelational, houses[:tc.houses]...)
			if tc.legacy {
				batch.HouseItemUpdates = nil
				for _, house := range houses {
					tile := house.Items.Tiles[0]
					tile.ID = house.ID
					batch.Tiles = append(batch.Tiles, tile)
					for _, row := range house.Items.TileItems {
						row.TileID = tile.ID
						batch.TileItems = append(batch.TileItems, row)
					}
				}
			}
			var counts houseSQLCounts
			observed := NewWorldSaveWriter(observeHouseSQL(d, &counts), Config{})
			if got := observed.SaveWorld(b.Context(), batch); got.Outcome != WorldSaveCommitted || got.Err != nil {
				b.Fatalf("count house SQL = %+v", got)
			}
			b.ReportAllocs()
			for b.Loop() {
				if got := w.SaveWorld(b.Context(), batch); got.Outcome != WorldSaveCommitted || got.Err != nil {
					b.Fatalf("save = %+v", got)
				}
			}
			b.ReportMetric(float64(counts.items+counts.maxID+counts.meta+counts.guard+counts.checks), "house-SQL/op")
		})
	}
}
