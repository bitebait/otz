// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestStorageGuardCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &storageCoordinator{guards: make(map[storageOwner]storageGuard)}
		world := storageOwner{id: 1}
		player := storageOwner{player: true, id: 100}
		if err := c.lock(t.Context(), []storageOwner{player}); err != nil {
			t.Fatal(err)
		}
		if c.guards[player].ready != nil {
			t.Fatal("uncontended lock allocated a wait channel")
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- c.lock(ctx, []storageOwner{world, player})
		}()
		synctest.Wait()
		if len(c.guards) != 2 || c.guards[player].users != 2 {
			t.Fatalf("guards before cancellation = %+v", c.guards)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("wait error = %v", err)
		}
		if len(c.guards) != 1 || c.guards[player].users != 1 {
			t.Fatalf("guards after cancellation = %+v", c.guards)
		}
		c.unlock([]storageOwner{player})
		if len(c.guards) != 0 {
			t.Fatalf("idle guards = %+v", c.guards)
		}
	})
}

func TestStoragePresenceRestart(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(*testing.T) db.Source
	}{
		{"sqlite", func(t *testing.T) db.Source { return storageFixture(t) }},
		{"mysql", func(t *testing.T) db.Source {
			d := newMySQLFixture(t)
			addHeroPlayer(t, d)
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, AccountID: 10, Name: "Other"})
			return d
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.open(t)
			if err := db.EnsureWorldSaveSchema(d); err != nil {
				t.Fatal(err)
			}
			prepareStorageTestLayout(t, d)
			external, err := d.NewScope().Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer external.Rollback()
			for _, set := range []struct {
				table, owner string
				id, other    int
			}{{"otz_player_storage_text", "player_id", 100, 101}, {"otz_global_storage_text", "world_id", 0, 1}} {
				insert := "INSERT INTO `" + set.table + "` (`" + set.owner + "`, `key`, `value`) VALUES (?, ?, ?)"
				for _, key := range [][]byte{[]byte(""), []byte("nul\x00key"), {0xff}, []byte("1")} {
					mustExec(t, external, insert, set.id, key, "opaque")
				}
				mustExec(t, external, insert, set.id, []byte("01"), "legacy")
				mustExec(t, external, insert, set.other, []byte("other"), "keep")
				if d.Engine() == db.EngineSQLite {
					mustExec(t, external, insert, set.id, "01", "legacy")
				}
			}
			if err := external.Commit(); err != nil {
				t.Fatal(err)
			}
			var layout StorageLayout
			for range 2 {
				layout = prepareStorageTestLayout(t, d)
				if empty, _ := layout.player.coordinator.absence(storageOwner{player: true, id: 100}); empty {
					t.Fatal("player literal was omitted at boot")
				}
				if empty, _ := layout.global.coordinator.absence(storageOwner{}); empty {
					t.Fatal("global literal was omitted at boot")
				}
			}
			spy := dbtest.NewSpy(d)
			cfg := testConfig()
			cfg.StorageLayout = &layout
			s := New(spy, cfg)
			rec, ok := s.LoadPlayer("Heroi", false)
			if !ok || !slices.Contains(rec.Storage, StorageEntry{"01", "legacy"}) {
				t.Fatalf("boot player storage = %v, loaded = %t", rec.Storage, ok)
			}
			if got, ok := s.LoadGlobalStorage(); !ok || got["01"] != "legacy" {
				t.Fatalf("boot global storage = %v, loaded = %t", got, ok)
			}
			rec.Saving = true
			rec.Storage = []StorageEntry{{"1", "base"}}
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(nil) {
				t.Fatal("cleanup save failed")
			}
			for _, table := range []string{"otz_player_storage_text", "otz_global_storage_text"} {
				q := "SELECT HEX(`key`) AS raw FROM `" + table + "` ORDER BY raw"
				wantRows(t, table, rowsOf(t, d, q, "raw"), "", "31", "6E756C006B6579", "6F74686572", "FF")
			}
			spy.Reset()
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(nil) {
				t.Fatal("numeric save after cleanup failed")
			}
			assertNoStorageAuxiliary(t, spy)
		})
	}
}

func TestStorageAACPlayerReuse(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		layout := prepareStorageTestLayout(t, d)
		cfg := testConfig()
		cfg.StorageLayout = &layout
		s := New(d, cfg)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "AAC", Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 10, Name: "Original"})
		rec, ok := s.LoadPlayer("Original", false)
		if !ok {
			t.Fatal("load original player")
		}
		rec.Saving = true
		rec.Storage = []StorageEntry{{"1", "old"}, {"quest", "old"}}
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("seed original storage")
		}
		external, err := d.NewScope().Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer external.Rollback()
		mustExec(t, external, "INSERT INTO `otz_player_storage_text` (`player_id`, `key`, `value`) VALUES (100, ?, 'old')", []byte{})
		mustExec(t, external, "DELETE FROM `players` WHERE `id` = 100")
		dbtest.AddPlayer(t, external, dbtest.Player{ID: 100, AccountID: 10, Name: "Replacement"})
		if err := external.Commit(); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"player_storage", "otz_player_storage_text"} {
			if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `"+table+"` WHERE `player_id` = 100"); n != 0 {
				t.Errorf("reused GUID has %d old rows in %s", n, table)
			}
		}
		newPlayer, ok := s.LoadPlayer("Replacement", false)
		if !ok || len(newPlayer.Storage) != 0 {
			t.Fatalf("reused GUID: storage = %v, loaded = %t", newPlayer.Storage, ok)
		}
		newPlayer.Saving = true
		newPlayer.Storage = []StorageEntry{{"1", "new"}}
		if !s.SavePlayer(&newPlayer, false, false) {
			t.Fatal("save replacement storage")
		}
		wantRows(t, "replacement legacy storage", rows(t, d,
			"SELECT `key`, `value` FROM `player_storage` WHERE `player_id` = 100", "key", "value"), "key=1|value=new")
		if got := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `otz_player_storage_text` WHERE `player_id` = 100"); got != 0 {
			t.Fatalf("replacement has %d auxiliary rows", got)
		}
		if empty, _ := layout.player.coordinator.absence(storageOwner{player: true, id: 100}); !empty {
			t.Fatal("reused GUID still has possible literal storage")
		}
	})
}

func TestStoragePresenceFailure(t *testing.T) {
	d := storageFixture(t)
	prepareStorageTestLayout(t, d)
	mustExec(t, d, "INSERT INTO otz_global_storage_text (world_id, `key`, value) VALUES (0, X'3031', 'legacy')")
	failed := &storageReadFault{Source: d, match: "SELECT `world_id` AS owner", failure: errors.New("presence unavailable")}
	layout, warnings, err := PrepareStorage(failed)
	if err != nil || len(warnings) != 1 || !errors.Is(warnings[0], failed.failure) {
		t.Fatalf("prepare error = %v, warnings = %v", err, warnings)
	}
	spy := dbtest.NewSpy(d)
	cfg := Config{StorageLayout: &layout}
	if !New(spy, cfg).SaveGlobalStorage(map[StorageKey]string{"1": "numeric"}) {
		t.Fatal("save with unknown coverage")
	}
	if dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM otz_global_storage_text") != 0 {
		t.Fatal("save left an old literal")
	}
	if empty, _ := layout.global.coordinator.absence(storageOwner{}); empty {
		t.Fatal("one reconciled owner marked the namespace complete")
	}
	if got, ok := New(d, cfg).LoadGlobalStorage(); !ok || !maps.Equal(got, map[StorageKey]string{"1": "numeric"}) {
		t.Fatalf("global storage = %v, loaded = %t", got, ok)
	}
}

func TestStoragePresenceCommit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		unknown bool
	}{
		{"rolled back before commit", false},
		{"committed without acknowledgement", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := storageFixture(t)
			if err := db.EnsureWorldSaveSchema(d); err != nil {
				t.Fatal(err)
			}
			layout := prepareStorageTestLayout(t, d)
			cfg := testConfig()
			cfg.StorageLayout = &layout
			spy := dbtest.NewSpy(d)
			s := New(spy, cfg)
			rec := fullRecord()
			rec.Storage = []StorageEntry{{"1", "old"}}
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(map[StorageKey]string{"1": "old"}) {
				t.Fatal("seed numeric snapshots")
			}
			injected := errors.New("write acknowledgement lost")
			source := &worldSaveSource{ContextSource: d}
			want := WorldSaveRolledBack
			if tc.unknown {
				want = WorldSaveIndeterminate
				source.end = func(tx db.Tx) error { return errors.Join(tx.Commit(), injected) }
				source.begin = func(_ context.Context, attempt int) error {
					if attempt > 1 {
						return errors.New("marker unavailable")
					}
					return nil
				}
			} else {
				source.exec = func(_ int, query string, _ db.Tx) error {
					if strings.HasPrefix(query, "INSERT INTO `otz_global_storage_text`") {
						return injected
					}
					return nil
				}
			}
			rec.Storage = []StorageEntry{{"1", "new"}, {"quest", "new"}}
			w := NewWorldSaveWriter(source, cfg)
			batch := WorldSaveBatch{
				Players: []PlayerRecord{rec}, GlobalsSaved: true, GlobalStorage: map[StorageKey]string{"1": "new", "quest": "new"},
			}
			if res := w.SaveWorld(t.Context(), batch); res.Outcome != want || !errors.Is(res.Err, injected) {
				t.Fatalf("save = %+v, want %s", res, want)
			}
			wanted := []StorageEntry{{"1", "old"}}
			if tc.unknown {
				wanted = rec.Storage
			}
			if got, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(got.Storage, wanted) {
				t.Fatalf("player after fault = %v, loaded = %t", got.Storage, ok)
			}
			if got, ok := s.LoadGlobalStorage(); !ok || !slices.Equal(storageEntries(got), wanted) {
				t.Fatalf("globals after fault = %v, loaded = %t", got, ok)
			}
			spy.Reset()
			rec.Storage = []StorageEntry{{"1", "last"}}
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(nil) {
				t.Fatal("numeric cleanup after fault")
			}
			if !tc.unknown {
				assertNoStorageAuxiliary(t, spy)
			}
			for _, table := range []string{"otz_player_storage_text", "otz_global_storage_text"} {
				if dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM "+table) != 0 {
					t.Fatalf("old text remains in %s", table)
				}
			}
			spy.Reset()
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(nil) {
				t.Fatal("numeric save after cleanup")
			}
			assertNoStorageAuxiliary(t, spy)
		})
	}
}

type storageReadFault struct {
	db.Source
	match   string
	failure error
}

func (d *storageReadFault) StoreQuery(q string, args ...any) (db.Result, error) {
	if strings.HasPrefix(q, d.match) {
		return nil, d.failure
	}
	return d.Source.StoreQuery(q, args...)
}

func prepareStorageTestLayout(t *testing.T, d db.Source) StorageLayout {
	t.Helper()
	layout, warnings, err := PrepareStorage(d)
	if err != nil || len(warnings) != 0 || !layout.PlayerTextEnabled() || !layout.GlobalTextEnabled() {
		t.Fatalf("prepare storage: %v, warnings: %v, player text: %t, global text: %t",
			err, warnings, layout.PlayerTextEnabled(), layout.GlobalTextEnabled())
	}
	return layout
}

func assertNoStorageAuxiliary(t *testing.T, spy *dbtest.Spy) {
	t.Helper()
	for _, stmt := range spy.Statements() {
		if strings.Contains(stmt.SQL, "otz_player_storage_text") || strings.Contains(stmt.SQL, "otz_global_storage_text") {
			t.Fatalf("unexpected auxiliary SQL: %v", stmt)
		}
		if stmt.Kind == "begin" && stmt.SQL != "" {
			t.Fatalf("unexpected transaction setup: %v", stmt)
		}
	}
}

// A store built without a prepared layout detects the schema itself. On a
// legacy MyISAM base it must know which owners hold auxiliary rows, or every
// numeric save looks like a reconcile and is refused (found on MariaDB).
func TestDetectedLayoutAttachesLegacyCoordinator(t *testing.T) {
	detect := func(legacy bool) StorageLayout {
		d := db.SchemaDiagnostics(storageFixture(t))
		layout := detectStorageLayout(d)
		layout.prepare(d)
		layout.player.legacyBase, layout.global.legacyBase = legacy, legacy
		layout.attachLegacyCoordinator(d)
		if err := layout.err(); err != nil {
			t.Fatal(err)
		}
		return layout
	}
	if layout := detect(false); layout.player.coordinator != nil || layout.global.coordinator != nil {
		t.Fatal("InnoDB layout gained a coordinator at store creation")
	}
	layout := detect(true)
	for name, storage := range map[string]storageSchema{"player": layout.player, "global": layout.global} {
		if storage.text.name == "" || storage.coordinator == nil {
			t.Fatalf("%s: text = %q, coordinator = %v", name, storage.text.name, storage.coordinator)
		}
		if storage.reconcileAuxiliary(100, []StorageEntry{{"7", "x"}}) {
			t.Fatalf("%s: numeric save of an owner without auxiliary rows reconciles", name)
		}
		if !storage.reconcileAuxiliary(100, []StorageEntry{{"quest", "x"}}) {
			t.Fatalf("%s: literal key does not reconcile", name)
		}
	}
}
