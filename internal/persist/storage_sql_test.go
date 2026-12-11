// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func setNativeStorage(t *testing.T, d db.DB, table, owner, collation string) {
	t.Helper()
	mustExec(t, d, "DROP TABLE "+table)
	mustExec(t, d, "CREATE TABLE "+table+" ("+owner+" INTEGER NOT NULL, `key` VARCHAR(32) COLLATE "+collation+
		" NOT NULL, value VARCHAR(255) NOT NULL, PRIMARY KEY ("+owner+", `key`))")
}

func TestStorageSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		playerNative, globalNative bool
	}{
		{"legacy upgrade", false, false},
		{"native keys", true, true},
		{"native player", true, false},
		{"native global", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := storageFixture(t)
			if tc.playerNative {
				setNativeStorage(t, d, "player_storage", "player_id", "BINARY")
			}
			if tc.globalNative {
				setNativeStorage(t, d, "global_storage", "world_id", "BINARY")
			}
			version := rowsOf(t, d, "SELECT value FROM server_config WHERE config = 'db_version'", "value")
			mustExec(t, d, "INSERT INTO player_storage (player_id, `key`, value) VALUES (100, 1, 'old'), (101, 1, 'other')")
			mustExec(t, d, "INSERT INTO global_storage (world_id, `key`, value) VALUES (0, 1, 'old'), (3, 1, 'other')")
			s := New(d, testConfig())
			rec, ok := s.LoadPlayer("Heroi", false)
			if !ok || !slices.Equal(rec.Storage, []StorageEntry{{"1", "old"}}) {
				t.Fatalf("existing player storage = %v, loaded = %t", rec.Storage, ok)
			}
			globals, ok := s.LoadGlobalStorage()
			if !ok || !maps.Equal(globals, map[StorageKey]string{"1": "old"}) {
				t.Fatalf("existing global storage = %v, loaded = %t", globals, ok)
			}

			other := New(d, Config{WorldID: 3})
			otherPlayer, ok := s.LoadPlayer("Other", false)
			if !ok {
				t.Fatal("other player could not load")
			}
			otherPlayer.Saving = true
			otherPlayer.Storage = append(otherPlayer.Storage, StorageEntry{"Quest", "other"})
			if !s.SavePlayer(&otherPlayer, false, false) || !other.SaveGlobalStorage(map[StorageKey]string{"1": "other", "Quest": "other"}) {
				t.Fatal("could not seed storage for other owners")
			}

			playerText, globalText := "otz_player_storage_text", "otz_global_storage_text"
			if tc.playerNative {
				playerText = "player_storage"
			}
			if tc.globalNative {
				globalText = "global_storage"
			}
			opaque := []any{"", "a\x00b", []byte{0xff}, strings.Repeat("\u00e9", 33)}
			for _, key := range opaque {
				mustExec(t, d, "INSERT INTO "+playerText+" (player_id, `key`, value) VALUES (100, ?, 'opaque')", key)
				mustExec(t, d, "INSERT INTO "+globalText+" (world_id, `key`, value) VALUES (0, ?, 'opaque')", key)
			}
			readOpaque := func(table string) []string {
				return rowsOf(t, d, "SELECT hex(`key`) AS raw FROM "+table+" WHERE value = 'opaque' ORDER BY raw", "raw")
			}
			playerOpaque, globalOpaque := readOpaque(playerText), readOpaque(globalText)
			want := []StorageEntry{
				{"0", "zero"}, {"1", "changed"}, {"10", "ten"}, {"4294967295", "max"},
				{" quest ", "space"}, {"-1", "signed"}, {"01", "leading zero"}, {"4294967296", "overflow"},
				{"Quest", "capital"}, {"quest", "lowercase"}, {"qu\u00east", "accent"},
				{StorageKey(strings.Repeat("\U0001F511", 32)), "limit"},
			}
			rec.Saving = true
			rec.Storage = slices.Clone(want)
			slices.Reverse(rec.Storage)
			values := make(map[StorageKey]string, len(want))
			for _, entry := range want {
				values[entry.Key] = entry.Value
			}
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(values) {
				t.Fatal("could not save player and global keys")
			}
			s = New(d, testConfig())
			loaded, ok := s.LoadPlayer("Heroi", false)
			if !ok || !slices.Equal(loaded.Storage, want) {
				t.Fatalf("player storage after restart = %v, loaded = %t", loaded.Storage, ok)
			}
			if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, values) {
				t.Fatalf("global storage after restart = %v, loaded = %t", got, ok)
			}
			if d.TableExists("otz_player_storage_text") == tc.playerNative || d.TableExists("otz_global_storage_text") == tc.globalNative {
				t.Fatal("storage layout was not selected independently")
			}
			if !tc.globalNative {
				keys := rowsOf(t, d, "SELECT typeof(`key`) AS kind FROM otz_global_storage_text WHERE world_id = 3", "kind")
				if !slices.Equal(keys, []string{"blob"}) {
					t.Fatalf("literal key column contains %v", keys)
				}
			}

			if !tc.playerNative {
				legacy := rows(t, d, "SELECT `key`, value FROM player_storage WHERE player_id = 100 ORDER BY `key`", "key", "value")
				if !slices.Equal(legacy, []string{"key=0|value=zero", "key=1|value=changed", "key=10|value=ten", "key=4294967295|value=max"}) {
					t.Fatalf("legacy player storage = %v", legacy)
				}
			}
			if !tc.globalNative {
				mustExec(t, d, "DELETE FROM global_storage WHERE world_id = 0")
				mustExec(t, d, "INSERT INTO global_storage (`key`, world_id, value) VALUES (1, 0, 'legacy write')")
				got, loaded := s.LoadGlobalStorage()
				if !loaded || got["1"] != "legacy write" || got["Quest"] != "capital" {
					t.Fatalf("storage after legacy write = %v, loaded = %t", got, loaded)
				}
			}

			rec.Storage = []StorageEntry{{StorageKey(strings.Repeat("\U0001F511", 33)), "too long"}}
			if s.SavePlayer(&rec, false, false) || s.SaveGlobalStorage(map[StorageKey]string{"a\x00b": "invalid"}) {
				t.Fatal("save accepted an invalid key")
			}
			rec.Storage = nil
			if !s.SavePlayer(&rec, false, true) {
				t.Fatal("shallow save failed")
			}
			if loaded, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(loaded.Storage, want) {
				t.Fatalf("shallow save changed storage: %v, loaded = %t", loaded.Storage, ok)
			}
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(nil) {
				t.Fatal("could not delete the managed keys")
			}
			if loaded, ok := s.LoadPlayer("Heroi", false); !ok || len(loaded.Storage) != 0 {
				t.Fatalf("player storage after deletion = %v, loaded = %t", loaded.Storage, ok)
			}
			if got, ok := s.LoadGlobalStorage(); !ok || len(got) != 0 {
				t.Fatalf("global storage after deletion = %v, loaded = %t", got, ok)
			}
			if !slices.Equal(readOpaque(playerText), playerOpaque) || !slices.Equal(readOpaque(globalText), globalOpaque) {
				t.Fatal("save changed opaque keys")
			}
			if loaded, ok := s.LoadPlayer("Other", false); !ok || !slices.Equal(loaded.Storage, otherPlayer.Storage) {
				t.Fatalf("other player storage = %v, loaded = %t", loaded.Storage, ok)
			}
			if got, ok := other.LoadGlobalStorage(); !ok || !maps.Equal(got, map[StorageKey]string{"1": "other", "Quest": "other"}) {
				t.Fatalf("other world storage = %v, loaded = %t", got, ok)
			}
			if !slices.Equal(rowsOf(t, d, "SELECT value FROM server_config WHERE config = 'db_version'", "value"), version) {
				t.Fatal("storage initialization changed the database version")
			}
			if !tc.playerNative {
				mustExec(t, d, "DELETE FROM players WHERE id = 101")
				if n := dbtest.Count(t, d, "SELECT count(*) AS n FROM otz_player_storage_text WHERE player_id = 101"); n != 0 {
					t.Fatalf("player deletion left %d literal keys", n)
				}
			}
		})
	}
}

func TestStorageSnapshotRollback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		native bool
	}{
		{"literal write fails after numeric write", false},
		{"native index treats distinct keys as equal", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := storageFixture(t)
			if tc.native {
				setNativeStorage(t, d, "player_storage", "player_id", "NOCASE")
				setNativeStorage(t, d, "global_storage", "world_id", "NOCASE")
			}
			s := New(d, testConfig())
			rec := fullRecord()
			prior := []StorageEntry{{"1", "old"}, {"Quest", "old"}}
			priorGlobal := map[StorageKey]string{"1": "old", "Quest": "old"}
			rec.Storage = prior
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(priorGlobal) {
				t.Fatal("could not save initial snapshot")
			}
			if !tc.native {
				for _, table := range []string{"otz_player_storage_text", "otz_global_storage_text"} {
					failTrigger(t, d, table+"_failure", "INSERT", table, "NEW.`key` = CAST('quest' AS BLOB)")
				}
			}
			rec.Storage = []StorageEntry{{"1", "new"}, {"quest", "new"}}
			if s.SavePlayer(&rec, false, false) || s.SaveGlobalStorage(map[StorageKey]string{"1": "new", "quest": "new"}) {
				t.Fatal("save accepted a failing literal write")
			}
			if loaded, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(loaded.Storage, prior) {
				t.Fatalf("player after rollback = %v, loaded = %t", loaded.Storage, ok)
			}
			if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, priorGlobal) {
				t.Fatalf("global storage after rollback = %v, loaded = %t", got, ok)
			}
		})
	}
}

func TestStorageLoginReadBudget(t *testing.T) {
	d := storageFixture(t)
	layout := prepareStorageTestLayout(t, d)
	spy := dbtest.NewSpy(d)
	cfg := testConfig()
	cfg.StorageLayout = &layout
	s := New(spy, cfg)
	rec := fullRecord()
	rec.Storage = []StorageEntry{{"1", "numeric"}}
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("seed numeric storage")
	}
	mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
	spy.Reset()
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("login-only save")
	}
	if got, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(got.Storage, rec.Storage) {
		t.Fatalf("numeric login storage = %v, loaded = %t", got.Storage, ok)
	}
	if got, ok := s.LoadPlayer("Other", false); !ok || len(got.Storage) != 0 {
		t.Fatalf("empty login storage = %v, loaded = %t", got.Storage, ok)
	}
	assertNoStorageAuxiliary(t, spy)

	mysql := dbtest.NewSpy(mysqlish{d})
	values, err := layout.player.load(mysql, 100)
	if err != nil || !maps.Equal(values, map[StorageKey]string{"1": "numeric"}) {
		t.Fatalf("MySQL numeric login storage = %v, err = %v", values, err)
	}
	statements := mysql.Statements()
	if len(statements) != 1 ||
		statements[0].SQL != "SELECT `key`, `value` FROM `player_storage` WHERE `player_id` = ?" ||
		!slices.Equal(statements[0].Args, []any{db.TextProtocolInt64(100)}) {
		t.Fatalf("MySQL storage query did not use the text protocol parameter: %+v", statements)
	}

	unprepared := New(spy, testConfig())
	spy.Reset()
	if got, ok := unprepared.LoadPlayer("Heroi", false); !ok || !slices.Equal(got.Storage, rec.Storage) {
		t.Fatalf("unprepared login storage = %v, loaded = %t", got.Storage, ok)
	}
	var reads int
	for _, stmt := range spy.Statements() {
		if strings.Contains(stmt.SQL, "UNION ALL") && strings.Contains(stmt.SQL, "`otz_player_storage_text`") && !stmt.InTx {
			reads++
		}
	}
	if reads != 1 {
		t.Fatalf("unprepared login did %d compound storage reads, want 1", reads)
	}
	mustExec(t, d, "UPDATE `players` SET `save` = 1 WHERE `id` = 100")
	rec.Storage = append(rec.Storage, StorageEntry{"literal", "visible"})
	if !s.SavePlayer(&rec, false, false) {
		t.Fatal("add literal storage")
	}
	if got, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(got.Storage, rec.Storage) {
		t.Fatalf("literal login storage = %v, loaded = %t", got.Storage, ok)
	}
}
