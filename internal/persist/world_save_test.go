// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestWorldSaveAtomic(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		ctx := t.Context()
		before, after := worldSaveRecords(false), worldSaveRecords(true)
		baseline := w.SaveWorld(ctx, before)
		if baseline.Outcome != WorldSaveCommitted || baseline.Err != nil {
			t.Fatalf("baseline = %+v", baseline)
		}
		checkWorldSaveState(t, d, before, baseline.OperationID)
		fault := errors.New("injected statement failure")
		for _, test := range []struct {
			stage WorldSaveStage
			sql   string
		}{
			{WorldSaveBegin, ""},
			{WorldSaveMarker, "INSERT INTO `world_save_commits`"},
			{WorldSavePlayers, "INSERT INTO `player_depotitems`"},
			{WorldSaveHouses, "INSERT INTO `house_lists`"},
			{WorldSaveItems, "INSERT INTO `tile_items`"},
			{WorldSaveGlobals, "INSERT INTO `global_storage`"},
			{WorldSaveGlobals, "INSERT INTO `otz_global_storage_text`"},
			{WorldSaveMarker, "UPDATE `world_save_commits`"},
		} {
			t.Run(string(test.stage)+test.sql, func(t *testing.T) {
				src := &worldSaveSource{ContextSource: d}
				if test.sql == "" {
					src.begin = func(context.Context, int) error { return fault }
				} else {
					src.exec = func(_ int, sql string, _ db.Tx) error {
						if strings.HasPrefix(sql, test.sql) {
							return fault
						}
						return nil
					}
				}
				got := NewWorldSaveWriter(src, Config{}).SaveWorld(ctx, after)
				if got.ID != after.ID || got.Outcome != WorldSaveRolledBack || got.Stage != test.stage ||
					!errors.Is(got.Err, fault) || got.CleanupErr != nil || got.Attempts != 1 {
					t.Fatalf("save = %+v", got)
				}
				checkWorldSaveState(t, d, before, baseline.OperationID)
			})
		}
		got := w.SaveWorld(ctx, after)
		if got.Outcome != WorldSaveCommitted || got.PreviousOperationID != baseline.OperationID || got.OperationID == baseline.OperationID {
			t.Fatalf("save = %+v", got)
		}
		checkWorldSaveState(t, d, after, got.OperationID)
		q := "SELECT (SELECT SUM(`count`) FROM `player_items` WHERE `player_id` IN (100, 101)) + " +
			"(SELECT SUM(`count`) FROM `player_depotitems` WHERE `player_id` = 100) + " +
			"(SELECT SUM(`count`) FROM `tile_items` WHERE `world_id` = 0) AS n"
		if items := dbtest.Count(t, d, q); items != 20 {
			t.Fatalf("inventory + depot + house = %d, want 20", items)
		}
		if money := dbtest.Count(t, d, "SELECT SUM(`balance`) AS n FROM `players` WHERE `id` IN (100, 101)"); money != 100 {
			t.Fatalf("saved balance = %d, want 100", money)
		}
	})
}

func TestWorldSaveReconciliation(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		lost := errors.New("commit response lost")
		unreachable := errors.New("database unavailable during reconciliation")
		before, after := worldSaveRecords(false), worldSaveRecords(true)
		for _, test := range []struct {
			name    string
			commit  bool
			readErr bool
			otherID string
			want    WorldSaveOutcome
		}{
			{name: "rolled back", want: WorldSaveRolledBack},
			{name: "committed", commit: true, want: WorldSaveCommitted},
			{name: "unavailable", commit: true, readErr: true, want: WorldSaveIndeterminate},
			{name: "other writer", commit: true, otherID: "another-writer", want: WorldSaveIndeterminate},
		} {
			t.Run(test.name, func(t *testing.T) {
				baseline := w.SaveWorld(t.Context(), before)
				if baseline.Outcome != WorldSaveCommitted {
					t.Fatalf("baseline = %+v", baseline)
				}
				src := &worldSaveSource{ContextSource: d,
					begin: func(_ context.Context, attempt int) error {
						if attempt == 2 && test.readErr {
							return unreachable
						}
						return nil
					},
					end: func(tx db.Tx) error {
						finish := tx.Rollback
						if test.commit {
							finish = tx.Commit
						}
						if err := finish(); err != nil {
							t.Fatal(err)
						}
						if test.otherID != "" {
							mustExec(t, d, "UPDATE `world_save_commits` SET `operation_id` = ? WHERE `world_id` = 0", test.otherID)
						}
						return lost
					},
				}
				got := NewWorldSaveWriter(src, Config{}).SaveWorld(t.Context(), after)
				if got.Outcome != test.want || got.Stage != WorldSaveCommit || got.Attempts != 1 || src.begun != 2 ||
					!errors.Is(got.Err, lost) || got.PreviousOperationID != baseline.OperationID ||
					(got.CleanupErr != nil) != (test.want == WorldSaveIndeterminate) ||
					test.readErr && !errors.Is(got.CleanupErr, unreachable) {
					t.Fatalf("save = %+v, began %d times", got, src.begun)
				}
				for _, phase := range []WorldSavePhase{SavePhaseCommit, SavePhaseReconcile} {
					if got.Timings[phase].Runs != 1 {
						t.Errorf("%s runs = %d, want one", phase, got.Timings[phase].Runs)
					}
				}
				state, marker := before, baseline.OperationID
				if test.commit {
					state, marker = after, got.OperationID
				}
				if test.otherID != "" {
					marker = test.otherID
				}
				checkWorldSaveState(t, d, state, marker)
			})
		}
	})
}

func TestWorldSaveRetry(t *testing.T) {
	for _, backend := range []struct {
		name        string
		env         envFunc
		virtualTime bool
	}{
		{"sqlite", env, true},
		{"mysql", mysqlEnv, false},
	} {
		t.Run(backend.name, func(t *testing.T) {
			for _, failures := range []int{2, 3} {
				t.Run(strconv.Itoa(failures), func(t *testing.T) {
					if backend.virtualTime {
						synctest.Test(t, func(t *testing.T) { testWorldSaveRetry(t, backend.env, failures, true) })
					} else {
						testWorldSaveRetry(t, backend.env, failures, false)
					}
				})
			}
		})
	}
}

func testWorldSaveRetry(t *testing.T, env envFunc, failures int, checkDelay bool) {
	t.Helper()
	d := worldSaveFixture(t, env)
	transient := worldSaveBusyError(t, d)
	if !db.IsWriteContention(transient) {
		t.Fatalf("not classified as contention: %v", transient)
	}
	var at []time.Time
	src := &worldSaveSource{ContextSource: d,
		begin: func(_ context.Context, _ int) error {
			if checkDelay {
				at = append(at, time.Now())
			}
			return nil
		},
		exec: func(n int, sql string, _ db.Tx) error {
			if n <= failures && strings.HasPrefix(sql, "INSERT INTO `global_storage`") {
				return transient
			}
			return nil
		},
	}
	before, after := worldSaveRecords(false), worldSaveRecords(true)
	baseline := NewWorldSaveWriter(d, Config{}).SaveWorld(t.Context(), before)
	if baseline.Outcome != WorldSaveCommitted {
		t.Fatalf("baseline = %+v", baseline)
	}
	got := NewWorldSaveWriter(src, Config{}).SaveWorld(t.Context(), after)
	if got.Attempts != 3 {
		t.Fatalf("save = %+v, want three attempts", got)
	}
	if got.Timings[SavePhaseBackoff].Runs != 2 || got.Timings[SavePhaseGlobals].Runs != 3 ||
		got.Timings[SavePhaseRollback].Runs != failures || got.Timings[SavePhaseReconcile].Runs != 0 {
		t.Fatalf("retry phases = %+v", got.Timings)
	}
	if checkDelay && got.Timings[SavePhaseBackoff].Duration != 250*time.Millisecond {
		t.Fatalf("backoff duration = %v, want 250ms", got.Timings[SavePhaseBackoff].Duration)
	}
	if checkDelay && (len(at) != 3 || at[1].Sub(at[0]) != 50*time.Millisecond || at[2].Sub(at[1]) != 200*time.Millisecond) {
		t.Fatalf("attempts at %v, want retries after 50ms and 200ms", at)
	}
	if failures == 2 {
		if got.Outcome != WorldSaveCommitted || got.Err != nil {
			t.Fatalf("save = %+v", got)
		}
		checkWorldSaveState(t, d, after, got.OperationID)
	} else {
		if got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, transient) || got.CleanupErr != nil {
			t.Fatalf("save = %+v", got)
		}
		checkWorldSaveState(t, d, before, baseline.OperationID)
	}
}

func worldSaveBusyError(t *testing.T, d db.ContextSource) error {
	t.Helper()
	if d.Engine() == db.EngineMySQL {
		for _, n := range []uint16{1205, 1213} {
			if !db.IsWriteContention(&mysql.MySQLError{Number: n}) {
				t.Fatalf("unclassified MySQL error %d", n)
			}
		}
		return &mysql.MySQLError{Number: 1213}
	}
	other := openOtherWorldSaveSQLite(t, d)
	held, err := d.BeginContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	mustExec(t, held, "INSERT INTO `world_save_commits` (`world_id`, `operation_id`) VALUES (99, '')")
	_, err = other.Exec("INSERT INTO `world_save_commits` (`world_id`, `operation_id`) VALUES (99, '')")
	return err
}

func openOtherWorldSaveSQLite(t *testing.T, d db.DB) db.Handle {
	t.Helper()
	r, err := d.StoreQuery("SELECT file FROM pragma_database_list WHERE name = 'main'")
	if err != nil || r == nil {
		t.Fatalf("fixture path = %v, %v", r, err)
	}
	file := r.String("file")
	r.Close()
	other, err := db.Open(db.Options{Type: "sqlite", File: file})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	return other
}

func TestWorldSaveBusyCommitSQLite(t *testing.T) {
	d := worldSaveFixture(t, env)
	w := NewWorldSaveWriter(d, Config{})
	before, after := worldSaveRecords(false), worldSaveRecords(true)
	baseline := w.SaveWorld(t.Context(), before)
	if baseline.Outcome != WorldSaveCommitted {
		t.Fatalf("baseline = %+v", baseline)
	}
	mustExec(t, d, "PRAGMA busy_timeout = 31000")
	other := openOtherWorldSaveSQLite(t, d)
	reader, err := other.BeginContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback() }()
	if got := dbtest.Count(t, reader, "SELECT `balance` AS n FROM `players` WHERE `id` = 100"); got != 10 {
		t.Fatalf("initial balance = %d", got)
	}
	start := time.Now()
	got := w.SaveWorld(t.Context(), after)
	if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveCommit || got.Attempts != 3 ||
		!db.IsWriteContention(got.Err) || got.CleanupErr != nil || time.Since(start) > 30*time.Second {
		t.Fatalf("busy commit = %+v after %s", got, time.Since(start))
	}
	if err := reader.Commit(); err != nil {
		t.Fatal(err)
	}
	checkWorldSaveState(t, d, before, baseline.OperationID)
	const settings = "SELECT timeout AS n FROM pragma_busy_timeout"
	if timeout := dbtest.Count(t, d, settings); timeout != 31000 {
		t.Fatalf("busy timeout after rollback = %d, want 31000", timeout)
	}
	if got := w.SaveWorld(t.Context(), after); got.Outcome != WorldSaveCommitted {
		t.Fatalf("save after releasing reader = %+v", got)
	}
	if timeout := dbtest.Count(t, d, settings); timeout != 31000 {
		t.Fatalf("busy timeout after commit = %d, want 31000", timeout)
	}
}

func TestWorldSaveDeadline(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			testWorldSaveDeadline(t, env, WorldSaveBegin, func(w WorldSaveStore, batch WorldSaveBatch, _ db.ContextSource) WorldSaveResult {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				return w.SaveWorld(ctx, batch)
			})
		})
	})
	t.Run("mysql", func(t *testing.T) {
		testWorldSaveDeadline(t, mysqlEnv, WorldSaveMarker, func(w WorldSaveStore, batch WorldSaveBatch, d db.ContextSource) WorldSaveResult {
			expired := make(chan struct{})
			expire := sync.OnceFunc(func() { close(expired) })
			defer expire()
			ctx := worldSaveDeadline{Context: t.Context(), expired: expired}
			done := make(chan WorldSaveResult, 1)
			go func() { done <- w.SaveWorld(ctx, batch) }()
			waitForMySQLWorldSaveMarker(t, d, done)
			expire()
			return <-done
		})
	})
}

type worldSaveDeadline struct {
	context.Context
	expired <-chan struct{}
}

func (c worldSaveDeadline) Done() <-chan struct{} { return c.expired }
func (c worldSaveDeadline) Err() error {
	select {
	case <-c.expired:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func testWorldSaveDeadline(t *testing.T, env envFunc, stage WorldSaveStage,
	save func(WorldSaveStore, WorldSaveBatch, db.ContextSource) WorldSaveResult) {
	t.Helper()
	d := worldSaveFixture(t, env)
	w := NewWorldSaveWriter(d, Config{})
	before, after := worldSaveRecords(false), worldSaveRecords(true)
	baseline := w.SaveWorld(t.Context(), before)
	if baseline.Outcome != WorldSaveCommitted {
		t.Fatalf("baseline = %+v", baseline)
	}
	held, err := d.BeginContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	if _, err := lockWorldSaveMarker(held, 0); err != nil {
		t.Fatal(err)
	}
	got := save(w, after, d)
	if got.Stage != stage || got.Outcome != WorldSaveRolledBack || got.Attempts != 1 ||
		!errors.Is(got.Err, context.DeadlineExceeded) {
		t.Fatalf("deadline = %+v", got)
	}
	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	checkWorldSaveState(t, d, before, baseline.OperationID)
}

func TestWorldSaveDurability(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		q := "PRAGMA synchronous = NORMAL"
		if d.Engine() == db.EngineMySQL {
			q = "ALTER TABLE `global_storage` ENGINE=MyISAM"
		}
		mustExec(t, d, q)
		got := NewWorldSaveWriter(d, Config{}).SaveWorld(t.Context(), worldSaveRecords(true))
		if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil || got.Attempts != 1 {
			t.Fatalf("durability validation = %+v", got)
		}
		wantRows(t, "no commit", rows(t, d, "SELECT `operation_id` FROM `world_save_commits`", "operation_id"))
	})
}

func TestWorldSaveMarkerStartup(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		cfg := db.ManagerConfig{}
		if d.Engine() == db.EngineMySQL {
			r, err := d.StoreQuery("SELECT DATABASE() AS name")
			if err != nil || r == nil {
				t.Fatalf("database name = %v, %v", r, err)
			}
			cfg.SQLDB = r.String("name")
			r.Close()
		}
		m := db.NewManager(d, cfg, nil)
		version := m.GetDatabaseVersion()
		if err := m.Startup(false); err != nil {
			t.Fatal(err)
		}
		got := NewWorldSaveWriter(d.(db.ContextSource), Config{}).SaveWorld(t.Context(), WorldSaveBatch{})
		if got.Outcome != WorldSaveCommitted {
			t.Fatalf("save with migrated marker = %+v", got)
		}
		if err := m.Startup(false); err != nil {
			t.Fatal(err)
		}
		if m.GetDatabaseVersion() != version {
			t.Fatal("marker installation changed legacy version")
		}
		wantRows(t, "marker survives startup", rows(t, d, "SELECT `operation_id` FROM `world_save_commits`", "operation_id"), "operation_id="+got.OperationID)
	})
}

func TestWorldSaveModes(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		ctx := t.Context()
		before := worldSaveRecords(false)
		if got := w.SaveWorld(ctx, before); got.Outcome != WorldSaveCommitted {
			t.Fatalf("initial save = %+v", got)
		}
		batch := worldSaveRecords(true)
		batch.Shallow = true
		if got := w.SaveWorld(ctx, batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Attempts != 0 ||
			got.Timings[SavePhaseValidate].Runs != 1 || got.Timings[SavePhaseAcquire].Runs != 0 {
			t.Fatalf("incomplete transfer save = %+v", got)
		}
		for i := range batch.Players {
			batch.Players[i].RequireItemSave = false
		}
		if got := w.SaveWorld(ctx, batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("shallow save = %+v", got)
		}
		wantRows(t, "player items", rows(t, d, "SELECT `count` FROM `player_items` WHERE `player_id` = 100", "count"), "count=5")
		wantRows(t, "house items", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 0", "count"), "count=8")
		mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
		p := worldSaveRecords(true).Players[0]
		p.LastLogin = 123
		if got := w.SaveWorld(ctx, WorldSaveBatch{Players: []PlayerRecord{p}}); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSavePlayers {
			t.Fatalf("required items with save disabled = %+v", got)
		}
		p.RequireItemSave = false
		if got := w.SaveWorld(ctx, WorldSaveBatch{Players: []PlayerRecord{p}}); got.Outcome != WorldSaveCommitted {
			t.Fatalf("save disabled = %+v", got)
		}
		wantRows(t, "disabled player save", rows(t, d, "SELECT `lastlogin`, `level` FROM `players` WHERE `id` = 100", "lastlogin", "level"), "lastlogin=123|level=20")
		wantRows(t, "globals unchanged", rows(t, d, "SELECT `value` FROM `global_storage` WHERE `world_id` = 0 AND `key` = 10", "value"), "value=new")
		wantRows(t, "house items unchanged", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 0", "count"), "count=8")
		for _, guid := range []uint32{103, 999} {
			skipped := PlayerRecord{GUID: guid, Saving: true, LastLogin: 456}
			p.LastLogin++
			batch := WorldSaveBatch{Players: []PlayerRecord{p, skipped}}
			if got := w.SaveWorld(ctx, batch); got.Outcome != WorldSaveCommitted {
				t.Fatalf("optional player %d = %+v", guid, got)
			}
			batch.Players[0].LastLogin++
			batch.Players[1].RequireItemSave = true
			if got := w.SaveWorld(ctx, batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSavePlayers || !errors.Is(got.Err, errPlayerRowNotFound) {
				t.Fatalf("required player %d = %+v", guid, got)
			}
			q := "SELECT `lastlogin` AS n FROM `players` WHERE `id` = 100"
			if got := dbtest.Count(t, d, q); got != p.LastLogin {
				t.Fatalf("last login = %d, want %d", got, p.LastLogin)
			}
		}
		wantRows(t, "player from another world", rows(t, d, "SELECT `lastlogin` FROM `players` WHERE `id` = 103", "lastlogin"), "lastlogin=0")
		if got := w.SaveWorld(ctx, WorldSaveBatch{Players: []PlayerRecord{p, p}}); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate {
			t.Fatalf("duplicate GUID = %+v", got)
		}
		binary := WorldSaveBatch{HouseItems: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte{0, 42}}}}
		got := w.SaveWorld(ctx, binary)
		if got.Outcome != WorldSaveCommitted || got.Timings[SavePhaseItems].Runs != 1 ||
			got.Timings[SavePhasePlayers].Runs != 0 || got.Workload != (WorldSaveWorkload{HouseBlobs: 1, BlobBytes: 2}) {
			t.Fatalf("binary save = %+v", got)
		}
		blobs, _ := New(d, Config{}).LoadHouseData(0)
		if !reflect.DeepEqual(blobs, binary.HouseBlobs) {
			t.Fatalf("saved blobs = %v", blobs)
		}
		if got := w.SaveWorld(ctx, WorldSaveBatch{HouseItems: HouseItemsBinary, GlobalsSaved: true}); got.Outcome != WorldSaveCommitted {
			t.Fatalf("empty binary and globals save = %+v", got)
		}
		wantRows(t, "blobs other world", rows(t, d, "SELECT `world_id`, `data` FROM `house_data`", "world_id", "data"), "world_id=1|data=other")
		wantRows(t, "globals other world", rows(t, d, "SELECT `world_id`, `value` FROM `global_storage`", "world_id", "value"), "world_id=1|value=other")
		if got := w.SaveWorld(ctx, WorldSaveBatch{HouseItems: HouseItemsRelational}); got.Outcome != WorldSaveCommitted {
			t.Fatalf("empty relational save = %+v", got)
		}
		wantRows(t, "empty relational items", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 0", "count"))
	})
}

func TestWorldSaveMySQLConcurrentStartup(t *testing.T) {
	for _, state := range []struct {
		name string
		ddl  string
	}{
		{name: "legacy key"},
		{name: "both keys", ddl: "ALTER TABLE `tile_items` ADD FOREIGN KEY (`tile_id`, `world_id`) REFERENCES `tiles` (`id`, `world_id`) ON DELETE CASCADE"},
		{name: "missing key", ddl: "ALTER TABLE `tile_items` DROP FOREIGN KEY `tile_items_ibfk_1`"},
	} {
		t.Run(state.name, func(t *testing.T) {
			_, d := mysqlEnv(t)
			houseWorld(t, d)
			if state.ddl != "" {
				mustExec(t, d, state.ddl)
			}
			mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (0, 0, 1, 10, 10, 7), (0, 1, 1, 20, 20, 7)")
			mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (0, 0, 1, 2148, 5, ''), (0, 1, 1, 2148, 10, '')")
			if got := dbtest.Count(t, d, "SELECT @@SESSION.foreign_key_checks AS n"); got != 1 {
				t.Fatalf("foreign_key_checks = %d, want 1", got)
			}
			opts := mysqlOptions(t)
			r, err := d.StoreQuery("SELECT DATABASE() AS name")
			if err != nil || r == nil {
				t.Fatalf("read fixture database name: %v", err)
			}
			opts.Name = r.String("name")
			r.Close()
			peer, err := db.Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = peer.Close() })
			start := make(chan struct{})
			results := make(chan error, 2)
			cfg := db.ManagerConfig{SQLDB: opts.Name, Encryption: db.EncryptionPlain}
			for _, handle := range []db.Source{d, peer} {
				go func() {
					<-start
					results <- db.NewManager(handle, cfg, nil).Startup(false)
				}()
			}
			close(start)
			for range 2 {
				if err := <-results; err != nil {
					t.Errorf("concurrent startup: %v", err)
				}
			}
			const keys = `SELECT COUNT(DISTINCT CONSTRAINT_NAME) AS n FROM information_schema.KEY_COLUMN_USAGE
				WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'tile_items' AND REFERENCED_TABLE_NAME = 'tiles'`
			if got := dbtest.Count(t, d, keys); got != 1 {
				t.Errorf("tile foreign keys = %d, want 1", got)
			}
			const items = "SELECT `world_id`, `count` FROM `tile_items` ORDER BY `world_id`"
			wantRows(t, "items before cascade", rows(t, d, items, "world_id", "count"), "world_id=0|count=5", "world_id=1|count=10")
			mustExec(t, d, "DELETE FROM `tiles` WHERE `id` = 0 AND `world_id` = 0")
			wantRows(t, "items after cascade", rows(t, d, items, "world_id", "count"), "world_id=1|count=10")
		})
	}
}

func waitForMySQLWorldSaveMarker(t *testing.T, d db.ContextSource, done <-chan WorldSaveResult) {
	t.Helper()
	const query = "SELECT COUNT(*) AS n FROM information_schema.PROCESSLIST " +
		"WHERE DB = DATABASE() AND ID <> CONNECTION_ID() AND INFO LIKE 'INSERT INTO `world_save_commits`%'"
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case got := <-done:
			t.Fatalf("save returned before waiting for the marker: %+v", got)
		default:
		}
		if dbtest.Count(t, d, query) != 0 {
			return
		}
	}
	t.Fatal("save did not reach the MySQL marker lock")
}

func TestWorldSaveMySQLConcurrentLegacyTileStore(t *testing.T) {
	d := newMySQLFixture(t).(db.ContextSource)
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, "DELETE FROM `players`")
	mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `data` BLOB NOT NULL) ENGINE=InnoDB")

	firstWriting := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(releaseFirst)
		}
	}()
	source := &worldSaveSource{ContextSource: d, exec: func(attempt int, query string, _ db.Tx) error {
		if attempt == 1 && query == "DELETE FROM `tile_store`" {
			firstWriting <- struct{}{}
			<-releaseFirst
		}
		return nil
	}}
	cfg := Config{TileBasedHouseStorage: true}
	first, second := NewWorldSaveWriter(source, cfg), NewWorldSaveWriter(d, cfg)
	batch := func(world int32, data string) WorldSaveBatch {
		return WorldSaveBatch{WorldID: world, HouseItems: HouseItemsBinary,
			HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte(data)}}}
	}
	firstDone, secondDone := make(chan WorldSaveResult, 1), make(chan WorldSaveResult, 1)
	go func() { firstDone <- first.SaveWorld(t.Context(), batch(0, "first")) }()
	select {
	case <-firstWriting:
	case got := <-firstDone:
		t.Fatalf("first save returned before writing the legacy store: %+v", got)
	}
	go func() { secondDone <- second.SaveWorld(t.Context(), batch(1, "second")) }()
	waitForMySQLWorldSaveMarker(t, d, secondDone)
	close(releaseFirst)
	released = true
	if got := <-firstDone; got.Outcome != WorldSaveCommitted {
		t.Fatalf("first save = %+v", got)
	}
	if got := <-secondDone; got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil ||
		!strings.Contains(got.Err.Error(), "tile_store has no world_id") {
		t.Fatalf("second save = %+v", got)
	}
	wantRows(t, "first world's blob", rows(t, d, "SELECT `data` FROM `tile_store`", "data"), "data=first")
	wantRows(t, "committed world", rows(t, d, "SELECT `world_id` FROM `world_save_commits` WHERE `world_id` >= 0", "world_id"), "world_id=0")
}

func TestWorldSaveDurabilityLoginOnlyMariaDB(t *testing.T) {
	d := worldSaveFixture(t, mysqlEnv)
	mustExec(t, d, "ALTER TABLE `player_skills` DROP FOREIGN KEY `player_skills_ibfk_1`")
	mustExec(t, d, "ALTER TABLE `player_skills` ENGINE=MyISAM")
	mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
	w := NewWorldSaveWriter(d, Config{})
	players := []PlayerRecord{{GUID: 100, Saving: true, LastLogin: 123}, {GUID: 101, Saving: false, LastLogin: 124}}
	batch := WorldSaveBatch{Players: players}
	if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
		t.Fatalf("login-only save = %+v", got)
	}
	players[0].LastLogin = 125
	players[1].Saving = true
	got := w.SaveWorld(t.Context(), batch)
	if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil || !strings.Contains(got.Err.Error(), "player_skills") {
		t.Fatalf("save with a nontransactional child table = %+v", got)
	}
	q := "SELECT `id`, `lastlogin` FROM `players` WHERE `id` IN (100, 101) ORDER BY `id`"
	wantRows(t, "login-only updates", rows(t, d, q, "id", "lastlogin"), "id=100|lastlogin=123", "id=101|lastlogin=124")
}

func TestWorldSaveMySQLConcurrentTextStorage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		populated bool
	}{
		{name: "empty"},
		{name: "populated", populated: true},
	} {
		t.Run(tc.name, func(t *testing.T) { testWorldSaveMySQLConcurrentTextStorage(t, tc.populated) })
	}
	t.Run("same players in opposite order", testWorldSaveMySQLSamePlayers)
	for _, tc := range []struct {
		name      string
		peerWorld int32
	}{
		{name: "same world", peerWorld: 0},
		{name: "distinct worlds", peerWorld: 1},
	} {
		t.Run(tc.name, func(t *testing.T) { testWorldSaveMySQLGlobalStorage(t, tc.peerWorld) })
	}
}

func testWorldSaveMySQLConcurrentTextStorage(t *testing.T, populated bool) {
	d := newMySQLFixture(t).(db.ContextSource)
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	layout, warnings, err := PrepareStorage(d)
	if err != nil || len(warnings) != 0 || !layout.PlayerTextEnabled() {
		t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
	}
	cfg := Config{StorageLayout: &layout}
	s := New(d, cfg)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "storage", Password: "pw"})
	load := func(id uint32, name string) PlayerRecord {
		t.Helper()
		dbtest.AddPlayer(t, d, dbtest.Player{ID: id, AccountID: 10, Name: name})
		rec, ok := s.LoadPlayer(name, false)
		if !ok {
			t.Fatalf("load player %s", name)
		}
		rec.Saving = true
		rec.Storage = []StorageEntry{{"1", "numeric"}, {"seed", "existing literal"}}
		if populated && !s.SavePlayer(&rec, false, false) {
			t.Fatalf("seed storage for %s", name)
		}
		rec.Storage = []StorageEntry{{"1", "numeric"}, {"fresh", name}}
		return rec
	}
	first, peer, last := load(100, "First"), load(101, "Peer"), load(102, "Last")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	worldWriting, peerWriting := make(chan struct{}), make(chan struct{})
	var worldOnce, peerOnce sync.Once
	worldSource := textStorageSource(t, d, func(query string) error {
		if strings.HasPrefix(query, "INSERT INTO `otz_player_storage_text`") {
			worldOnce.Do(func() {
				close(worldWriting)
				select {
				case <-peerWriting:
				case <-ctx.Done():
				}
			})
		}
		return ctx.Err()
	})
	peerSource := textStorageSource(t, d, func(query string) error {
		if strings.HasPrefix(query, "INSERT INTO `otz_player_storage_text`") {
			peerOnce.Do(func() { close(peerWriting) })
		}
		return ctx.Err()
	})
	writer := NewWorldSaveWriter(worldSource, cfg)
	peerStore := New(peerSource, cfg)
	worldDone := make(chan WorldSaveResult, 1)
	go func() {
		worldDone <- writer.SaveWorld(ctx, WorldSaveBatch{Players: []PlayerRecord{first, last}})
	}()
	select {
	case <-worldWriting:
	case got := <-worldDone:
		t.Fatalf("world save ended before writing text storage: %+v", got)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	peerDone := make(chan bool, 1)
	go func() { peerDone <- peerStore.SavePlayer(&peer, false, false) }()
	var got WorldSaveResult
	var saved bool
	select {
	case got = <-worldDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case saved = <-peerDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got.Outcome != WorldSaveCommitted || got.Attempts != 1 || got.Err != nil || got.CleanupErr != nil || !saved {
		t.Fatalf("concurrent saves: world=%+v, player=%t", got, saved)
	}
	checkTextStorageCommits(t, worldSource, peerSource)
	for _, want := range []PlayerRecord{first, peer, last} {
		got, ok := s.LoadPlayer(want.Name, false)
		if !ok || !reflect.DeepEqual(got.Storage, want.Storage) {
			t.Errorf("player %s storage = %v, loaded = %t, want %v", want.Name, got.Storage, ok, want.Storage)
		}
	}
}

func testWorldSaveMySQLSamePlayers(t *testing.T) {
	d := worldSaveFixture(t, mysqlEnv)
	layout := prepareStorageTestLayout(t, d)
	cfg := Config{StorageLayout: &layout}
	s := New(d, cfg)
	first := []PlayerRecord{
		{GUID: 101, Saving: true, Storage: []StorageEntry{{"1", "first"}, {"before", "first"}}},
		{GUID: 100, Saving: true, Storage: []StorageEntry{{"1", "first"}, {"before", "first"}}},
	}
	second := []TransferPlayer{
		{Record: PlayerRecord{GUID: 100, Saving: true, Storage: []StorageEntry{{"2", "next"}, {"after", "next"}}}},
		{Record: PlayerRecord{GUID: 101, Saving: true, Storage: []StorageEntry{{"2", "next"}, {"after", "next"}}}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	writing, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	firstSource := textStorageSource(t, d, func(query string) error {
		if strings.HasPrefix(query, "INSERT INTO `otz_player_storage_text`") {
			once.Do(func() { close(writing) })
			return waitTextStorageEvent(ctx, started)
		}
		return ctx.Err()
	})
	secondSource := textStorageSource(t, d, func(string) error { return ctx.Err() })
	worldDone := make(chan WorldSaveResult, 1)
	go func() {
		worldDone <- NewWorldSaveWriter(firstSource, cfg).SaveWorld(ctx, WorldSaveBatch{Players: first})
	}()
	if err := waitTextStorageEvent(ctx, writing); err != nil {
		t.Fatal(err)
	}
	go func() {
		close(started)
		worldDone <- NewWorldSaveWriter(secondSource, cfg).Transfer(ctx, TransferBatch{Players: second})
	}()
	for range 2 {
		select {
		case got := <-worldDone:
			if got.Outcome != WorldSaveCommitted || got.Attempts != 1 {
				t.Fatalf("concurrent player batches: %+v", got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	checkTextStorageCommits(t, firstSource, secondSource)
	if first[0].GUID != 101 || second[0].Record.GUID != 100 {
		t.Fatal("save reordered a caller's snapshot")
	}
	for _, p := range second {
		got, err := s.schema.playerKey.load(d, int64(p.Record.GUID))
		if err != nil || !maps.Equal(got, map[StorageKey]string{"2": "next", "after": "next"}) {
			t.Fatalf("player %d storage = %v, err = %v", p.Record.GUID, got, err)
		}
	}
}

func testWorldSaveMySQLGlobalStorage(t *testing.T, peerWorld int32) {
	d := worldSaveFixture(t, mysqlEnv)
	layout := prepareStorageTestLayout(t, d)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	worldWriting, peerReady := make(chan struct{}), make(chan struct{})
	worldSource, peerSource := globalStorageSaveSources(t, d, ctx, worldWriting, peerReady, peerWorld != 0)
	first := map[StorageKey]string{"1": "first", "before": "first"}
	second := map[StorageKey]string{"2": "next", "after": "next"}
	writer := NewWorldSaveWriter(worldSource, Config{StorageLayout: &layout})
	peer := New(peerSource, Config{WorldID: peerWorld, StorageLayout: &layout})
	worldDone, peerDone := make(chan WorldSaveResult, 1), make(chan bool, 1)
	go func() { worldDone <- writer.SaveWorld(ctx, WorldSaveBatch{GlobalsSaved: true, GlobalStorage: first}) }()
	if err := waitTextStorageEvent(ctx, worldWriting); err != nil {
		t.Fatal(err)
	}
	go func() {
		if peerWorld == 0 {
			close(peerReady)
		}
		peerDone <- peer.SaveGlobalStorage(second)
	}()
	var world WorldSaveResult
	select {
	case world = <-worldDone:
		if world.Outcome != WorldSaveCommitted || world.Attempts != 1 || world.Err != nil {
			t.Fatalf("global world save: %+v", world)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case saved := <-peerDone:
		if !saved {
			t.Fatal("global standalone save failed")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkTextStorageCommits(t, worldSource, peerSource)
	if values, ok := peer.LoadGlobalStorage(); !ok || !maps.Equal(values, second) {
		t.Fatalf("peer global storage = %v, loaded = %t", values, ok)
	}
	if peerWorld != 0 {
		if values, ok := New(d, Config{StorageLayout: &layout}).LoadGlobalStorage(); !ok || !maps.Equal(values, first) {
			t.Fatalf("first global storage = %v, loaded = %t", values, ok)
		}
	}
	wantRows(t, "standalone preserves marker", rowsOf(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id"), world.OperationID)
}
