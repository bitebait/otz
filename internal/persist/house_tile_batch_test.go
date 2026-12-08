// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/position"
)

type countedTileReads struct {
	db.Tx
	queries int
}

func (d *countedTileReads) StoreQuery(q string, args ...any) (db.Result, error) {
	d.queries++
	return d.Tx.StoreQuery(q, args...)
}

func TestHouseTileBatch(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+
			"(8, 0, 1, 100, 101, 7), (3, 0, 1, 102, 101, 7), (5, 0, 2, 104, 101, 7), (8, 1, 1, 100, 101, 7), (7, 1, 1, 106, 101, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+
			"(8, 0, 2, 0, 2148, 1, 'root'), (8, 0, -1, 0, 2152, 1, 'negative'), (8, 0, 9, 2, 2160, 3, 'child'), "+
			"(8, 1, 9, 0, 2345, 2, 'other'), (7, 0, 1, 0, 2148, 1, 'orphan')")
		tx, err := db.BeginReadSnapshot(d.NewScope())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		counted := &countedTileReads{Tx: tx}
		batch, err := readHouseTileBatch(counted, 0)
		wantQueries := 2
		if d.Engine() == db.EngineSQLite {
			wantQueries++ // Plan probe for the legacy tile order.
		}
		if err != nil || counted.queries != wantQueries {
			t.Fatalf("batch queries=%d, want %d: %v", counted.queries, wantQueries, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		for _, id := range []uint32{1, 2} {
			tiles, items, ok := s.LoadHouseTileItems(0, id)
			if !ok || !slices.Equal(tiles, batch.TilesByHouse[id]) {
				t.Fatalf("house %d: tiles %v, legacy %v", id, batch.TilesByHouse[id], tiles)
			}
			for _, tile := range tiles {
				if !sameRentHouseItems(TransferHouseItems{TileItems: items[tile.ID]}, TransferHouseItems{TileItems: batch.ItemsByTile[tile.ID]}) {
					t.Fatalf("tile %d: items %v, legacy %v", tile.ID, batch.ItemsByTile[tile.ID], items[tile.ID])
				}
			}
		}
		if len(batch.ItemsByTile) != 1 || len(batch.ItemsByTile[8]) != 3 {
			t.Fatalf("wrong world or orphan item: %v", batch.ItemsByTile)
		}
		if want := map[uint32]uint32{8: 1, 3: 1, 5: 2}; !maps.Equal(batch.TileHouseByID, want) {
			t.Fatalf("TileHouseByID = %v, want %v", batch.TileHouseByID, want)
		}

		pos := position.Position{X: 100, Y: 101, Z: 7}
		mustExec(t, d, "UPDATE `tiles` SET `x` = 100 WHERE `id` = 3 AND `world_id` = 0")
		batch, err = s.LoadHouseTileBatch(0)
		wantID, ok := s.TileIDAt(0, pos)
		if err != nil || !ok || batch.TilesAt[pos] != wantID {
			t.Fatalf("ambiguous tile = %d, legacy %d: %v", batch.TilesAt[pos], wantID, err)
		}
		other, err := s.LoadHouseTileBatch(1)
		if err != nil || len(other.ItemsByTile[8]) != 1 || string(other.ItemsByTile[8][0].Attrs) != "other" {
			t.Fatalf("other world = %v: %v", other, err)
		}
		empty, err := s.LoadHouseTileBatch(7)
		if err != nil || len(empty.TilesByHouse) != 0 || len(empty.ItemsByTile) != 0 {
			t.Fatalf("empty world = %v: %v", empty, err)
		}
		if d.Engine() == db.EngineSQLite {
			mustExec(t, d, "UPDATE `tiles` SET `x` = 'invalid' WHERE `id` = 5 AND `world_id` = 0")
			batch, err = s.LoadHouseTileBatch(0)
			if _, ok := batch.TilesAt[position.Position{Y: 101, Z: 7}]; err != nil || ok {
				t.Fatalf("invalid SQL coordinate became a positional fallback: %v", err)
			}
		}
		mustExec(t, d, "ALTER TABLE `tile_items` RENAME TO `m16_missing_items`")
		if _, err := s.LoadHouseTileBatch(0); err == nil {
			t.Fatal("missing table reported as empty")
		}
	})
}

func TestHouseTileBatchExplain(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		explain := "EXPLAIN QUERY PLAN "
		keys := []string{"detail"}
		order := " ORDER BY rowid"
		if d.Engine() == db.EngineMySQL {
			explain, order = "EXPLAIN ", " ORDER BY `id`"
			keys = []string{"table", "type", "key", "rows", "Extra"}
		}
		for _, stmt := range []struct{ label, sql string }{
			{"legacy tiles", "SELECT * FROM `tiles` WHERE `house_id` = 1 AND `world_id` = ?"},
			{"legacy items", "SELECT i.* FROM `tile_items` i JOIN `tiles` t ON t.`id` = i.`tile_id` AND t.`world_id` = i.`world_id` " +
				"WHERE t.`house_id` = 1 AND t.`world_id` = ? ORDER BY i.`sid` DESC"},
			{"batch tiles", worldTilesQuery + order},
			{"batch items", worldTileItemsQuery},
		} {
			result, err := d.StoreQuery(explain+stmt.sql, 0)
			if err != nil || result == nil {
				t.Fatalf("explain %s: %v", stmt.label, err)
			}
			forEach(result, func(r db.Result) {
				var vals []string
				for _, key := range keys {
					vals = append(vals, fmt.Sprintf("%s=%s", key, r.String(key)))
				}
				t.Log(stmt.label, vals)
			})
		}
	})
}

type interleavedTileReads struct {
	db.Tx
	change func()
}

func (d *interleavedTileReads) StoreQuery(q string, args ...any) (db.Result, error) {
	result, err := d.Tx.StoreQuery(q, args...)
	if d.change != nil {
		change := d.change
		d.change = nil
		change()
	}
	return result, err
}

func TestHouseTileSnapshot(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (1, 0, 1, 100, 101, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `attributes`) VALUES (1, 0, 1, 2148, 'old')")
		var other db.DB = d
		if d.Engine() == db.EngineSQLite {
			other = openOtherWorldSaveSQLite(t, d)
		}
		tx, err := db.BeginReadSnapshot(d.NewScope())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		interleaved := &interleavedTileReads{Tx: tx, change: func() {
			_, err := other.Exec("UPDATE `tile_items` SET `attributes` = ? WHERE `tile_id` = 1 AND `world_id` = 0", []byte("new"))
			if d.Engine() == db.EngineMySQL && err != nil {
				t.Fatalf("interleaved update: %v", err)
			}
			if d.Engine() == db.EngineSQLite && !db.IsWriteContention(err) {
				t.Fatalf("expected competing update to fail with a lock: %v", err)
			}
		}}
		batch, err := readHouseTileBatch(interleaved, 0)
		if err != nil || len(batch.ItemsByTile[1]) != 1 || string(batch.ItemsByTile[1][0].Attrs) != "old" {
			t.Fatalf("torn snapshot = %v: %v", batch, err)
		}
	})
}

func TestHouseTileBatchLegacyOrderWithIndexSQLite(t *testing.T) {
	s, d := env(t)
	houseWorld(t, d)
	mustExec(t, d, "CREATE INDEX `audit_house_tiles` ON `tiles` (`house_id`, `world_id`, `id`)")
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+
		"(8, 0, 1, 100, 101, 7), (3, 0, 1, 102, 101, 7), (9, 0, 2, 104, 101, 7), (4, 0, 2, 105, 101, 7), (2, 1, 1, 106, 101, 7)")
	batch, err := s.LoadHouseTileBatch(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{1, 2} {
		legacy, ok := s.LoadHouseTiles(0, id)
		if !ok || !slices.Equal(legacy, batch.TilesByHouse[id]) {
			t.Fatalf("house %d: batch %v, legacy %v", id, batch.TilesByHouse[id], legacy)
		}
	}
	if got := batch.TilesByHouse[1]; got[0].ID != 3 || got[1].ID != 8 {
		t.Fatalf("index order was not preserved: %v", got)
	}
}

// errorLog counts ERROR records so a retried busy read can be told from a failed one.
type errorLog struct {
	slog.Handler
	errors *atomic.Int32
}

func (l errorLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		l.errors.Add(1)
	}
	return l.Handler.Handle(ctx, r)
}

func (l errorLog) Enabled(context.Context, slog.Level) bool { return true }
func (l errorLog) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l errorLog) WithGroup(string) slog.Handler            { return l }

func loggedSQLiteEnv(t *testing.T) (*store, db.Source, *atomic.Int32) {
	t.Helper()
	count := new(atomic.Int32)
	d := dbtest.NewLogged(t, slog.New(errorLog{Handler: slog.DiscardHandler, errors: count}))
	return New(d, testConfig()), d, count
}

func TestHouseTileBatchReadWaitsForSQLiteLock(t *testing.T) {
	s, d, logged := loggedSQLiteEnv(t)
	houseWorld(t, d)
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (8, 0, 1, 100, 101, 7)")
	mustExec(t, d, "PRAGMA busy_timeout = 3000")
	other := openOtherWorldSaveSQLite(t, d.(db.DB))
	if err := other.Query("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	var waited bool
	var rollbackErr error
	db.SetSQLiteReadWaitHook(func() {
		if !waited {
			waited = true
			rollbackErr = other.Query("ROLLBACK")
		}
	})
	defer db.SetSQLiteReadWaitHook(nil)
	batch, err := s.LoadHouseTileBatch(0)
	if !waited || rollbackErr != nil {
		t.Fatalf("read waited = %t, release lock: %v", waited, rollbackErr)
	}
	if err != nil || len(batch.TilesByHouse[1]) != 1 {
		t.Fatalf("read after release = %v: %v", batch.TilesByHouse, err)
	}
	if got := dbtest.Count(t, d.(db.DB), "SELECT timeout AS n FROM pragma_busy_timeout"); got != 3000 {
		t.Fatalf("busy timeout after read = %d", got)
	}
	if n := logged.Load(); n != 0 {
		t.Fatalf("a read that waited and succeeded logged %d errors", n)
	}
}

func TestHouseTileBatchReadCancelsUnderSQLiteLock(t *testing.T) {
	s, d, logged := loggedSQLiteEnv(t)
	houseWorld(t, d)
	mustExec(t, d, "PRAGMA busy_timeout = 1200")
	other := openOtherWorldSaveSQLite(t, d.(db.DB))
	if err := other.Query("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Query("ROLLBACK") }()
	waiting := make(chan struct{}, 1)
	db.SetSQLiteReadWaitHook(func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() { db.SetSQLiteReadWaitHook(nil) })
	done := make(chan error, 1)
	logged.Store(0)
	deadline := testWaitDeadline(t)
	go func() {
		_, err := s.LoadHouseTileBatch(0)
		done <- err
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("read finished before the lock wait: %v", err)
	case <-deadline:
		t.Fatal("read never reached the sqlite lock wait")
	}
	closed := make(chan error, 1)
	go func() { closed <- d.(db.Handle).Close() }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !db.IsWriteContention(err) {
			t.Fatalf("read ended with %v", err)
		}
	case <-deadline:
		t.Fatal("read ignored cancellation")
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if n := logged.Load(); n != 1 {
		t.Fatalf("a failed read logged %d errors, want 1", n)
	}
}

// rebuildTiles replaces the canonical tiles table, which carries no data yet.
func rebuildTiles(t *testing.T, d db.DB, ddl string) {
	t.Helper()
	mustExec(t, d, ddl)
	mustExec(t, d, "DROP TABLE `tiles`")
	// Triggers on tile_items still name the dropped table until the rename.
	mustExec(t, d, "PRAGMA legacy_alter_table = ON")
	mustExec(t, d, "ALTER TABLE `tiles_new` RENAME TO `tiles`")
	mustExec(t, d, "PRAGMA legacy_alter_table = OFF")
}

func TestHouseTileBatchLegacyOrderMatrixSQLite(t *testing.T) {
	const columns = "`id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL DEFAULT 0, `house_id` INTEGER NOT NULL, `x` INTEGER NOT NULL, `y` INTEGER NOT NULL, `z` INTEGER NOT NULL"
	index := func(ddl string) func(*testing.T, db.DB) {
		return func(t *testing.T, d db.DB) { mustExec(t, d, ddl) }
	}
	rebuild := func(ddl string) func(*testing.T, db.DB) {
		return func(t *testing.T, d db.DB) { rebuildTiles(t, d, ddl) }
	}
	// fast is the expected answer of the predicate before and after ANALYZE.
	for _, c := range []struct {
		name                  string
		prepare               func(*testing.T, db.DB)
		worlds                int
		fastBefore, fastAfter bool
	}{
		{"canonical", nil, 1, true, true},
		{"canonical in 20 worlds", nil, 20, true, false},
		{"house world id", index("CREATE INDEX `m` ON `tiles` (`house_id`, `world_id`, `id`)"), 1, false, false},
		{"z house", index("CREATE INDEX `m` ON `tiles` (`z`, `house_id`)"), 1, false, false},
		{"z house world", index("CREATE INDEX `m` ON `tiles` (`z`, `house_id`, `world_id`)"), 1, false, false},
		{"world", index("CREATE INDEX `m` ON `tiles` (`world_id`)"), 1, false, false},
		{"position is inert", index("CREATE INDEX `m` ON `tiles` (`x`, `y`, `z`)"), 1, true, true},
		{"partial", index("CREATE INDEX `m` ON `tiles` (`id`) WHERE `z` = 7"), 1, false, false},
		{"expression", index("CREATE INDEX `m` ON `tiles` (`house_id` + 0)"), 1, false, false},
		{"without rowid", rebuild("CREATE TABLE `tiles_new` (" + columns + ", PRIMARY KEY (`id`, `world_id`)) WITHOUT ROWID"), 1, false, false},
		{"primary key on house", rebuild("CREATE TABLE `tiles_new` (" + columns + ", PRIMARY KEY (`house_id`, `world_id`, `id`))"), 1, false, false},
		{"reverse unordered selects", func(t *testing.T, d db.DB) { mustExec(t, d, "PRAGMA reverse_unordered_selects = 1") }, 1, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, src := env(t)
			d := src.(db.DB)
			houseWorld(t, d)
			if c.prepare != nil {
				c.prepare(t, d)
			}
			mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy')")
			mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+
				"(8, 0, 1, 100, 101, 7), (3, 0, 1, 102, 101, 6), (9, 0, 2, 104, 101, 7), (4, 0, 2, 105, 101, 6)")
			mustExec(t, d, "WITH RECURSIVE n(i) AS (SELECT 100 UNION ALL SELECT i + 1 FROM n WHERE i < 2099) "+
				"INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) SELECT i, 0, 0, i, 1, 7 FROM n")
			for world := 1; world < c.worlds; world++ {
				mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, ?, 0, 'Legacy')", world)
				mustExec(t, d, "WITH RECURSIVE n(i) AS (SELECT 100 UNION ALL SELECT i + 1 FROM n WHERE i < 2099) "+
					"INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) SELECT i, ?, 0, i, 1, 7 FROM n", world)
			}
			check := func(stage string, wantFast bool) {
				t.Helper()
				tx, err := db.BeginReadSnapshot(src.NewScope())
				if err != nil {
					t.Fatal(err)
				}
				fast, err := tilesEnumerateByRowid(tx)
				if err != nil {
					t.Fatal(err)
				}
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				if fast != wantFast {
					t.Fatalf("%s: fast path = %t, want %t", stage, fast, wantFast)
				}
				batch, err := s.LoadHouseTileBatch(0)
				if err != nil {
					t.Fatal(err)
				}
				for _, id := range []uint32{1, 2} {
					legacy, ok := s.LoadHouseTiles(0, id)
					if !ok || !slices.Equal(legacy, batch.TilesByHouse[id]) {
						t.Fatalf("%s: house %d batch %v, legacy %v", stage, id, batch.TilesByHouse[id], legacy)
					}
				}
			}
			check("before ANALYZE", c.fastBefore)
			mustExec(t, d, "ANALYZE")
			check("after ANALYZE", c.fastAfter)
		})
	}
}

func TestHouseTileBatchKeepsRowidOrderWithoutLeadingIndexSQLite(t *testing.T) {
	s, d := env(t)
	houseWorld(t, d)
	mustExec(t, d, "CREATE INDEX `by_position` ON `tiles` (`x`, `y`, `z`)")
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (8, 0, 1, 100, 101, 7), (3, 0, 1, 102, 101, 7)")
	tx, err := db.BeginReadSnapshot(d.NewScope())
	if err != nil {
		t.Fatal(err)
	}
	counted := &countedTileReads{Tx: tx}
	batch, err := readHouseTileBatch(counted, 0)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err != nil || counted.queries != 3 || batch.TilesByHouse[1][0].ID != 8 {
		t.Fatalf("position index changed the batch: %d queries, %v, %v", counted.queries, batch.TilesByHouse[1], err)
	}
	legacy, _ := s.LoadHouseTiles(0, 1)
	if !slices.Equal(legacy, batch.TilesByHouse[1]) {
		t.Fatalf("batch %v, legacy %v", batch.TilesByHouse[1], legacy)
	}
}
