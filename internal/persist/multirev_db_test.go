// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"maps"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestMRBancoAccountSalt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		salt    bool
		version int
	}{
		{"db25", false, 25},
		{"db27", true, 27},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := dbtest.NewPureSchema(t)
			mustExec(t, d, "UPDATE server_config SET value = ? WHERE config = 'db_version'", tc.version)
			if tc.salt {
				mustExec(t, d, "ALTER TABLE accounts ADD COLUMN salt VARCHAR(40) NOT NULL DEFAULT ''")
			}
			m := db.NewManager(d, db.ManagerConfig{}, nil)
			if updated := m.UpdateDatabase(); updated != 0 || m.GetDatabaseVersion() != int32(tc.version) {
				t.Fatalf("schema already supported: migration to %d, version %d", updated, m.GetDatabaseVersion())
			}
			dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Importada", Password: tools.Encrypt("pw", enums.ENCRYPTION_SHA1, false)})
			if tc.salt {
				mustExec(t, d, "UPDATE accounts SET salt = ?, password = ? WHERE id = 10", "import", tools.Encrypt("importpw", enums.ENCRYPTION_SHA1, false))
			}
			dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 10, Name: "Heroi"})

			cfg := testConfig()
			cfg.Holder = holderWith(t, nil, map[config.NumberKey]int32{config.Encryption: db.EncryptionSHA1})
			if typ := cfg.Holder.Load().Number(config.Encryption); typ != db.EncryptionSHA1 {
				t.Fatalf("encryptionType of test: %d", typ)
			}

			s := New(d, cfg)
			typ := enums.ENCRYPTION_SHA1
			a := s.LoadAccount(10, false)
			if (a.Salt != "") != tc.salt || !a.CheckPassword("pw", typ) || a.CheckPassword("errada", typ) {
				t.Fatal("authentication by the imported account")
			}
			if !CheckCharacterPassword(s, 10, "Heroi", "pw", typ) ||
				CheckCharacterPassword(s, 10, "Outro", "pw", typ) ||
				CheckCharacterPassword(s, 10, "Heroi", "errada", typ) {
				t.Fatal("authentication by character")
			}

			cfg.GenerateAccountSalt = true
			s = New(d, cfg)
			first := uint32(s.CreateAccount("Nova", "nova"))
			second := uint32(s.CreateAccount("Outra", "nova"))
			if first == 0 || second == 0 || first == second {
				t.Fatal("creation of accounts")
			}
			newAccount, other := s.LoadAccount(first, true), s.LoadAccount(second, true)
			if !newAccount.CheckPassword("nova", typ) || !other.CheckPassword("nova", typ) ||
				(newAccount.Salt != "") != tc.salt || (other.Salt != "") != tc.salt ||
				(tc.salt && (newAccount.Salt == other.Salt || newAccount.Password == other.Password)) {
				t.Fatal("salt and hash on create")
			}
			if !s.SetPassword(10, "atualizada") {
				t.Fatal("switch of password")
			}
			reset := s.LoadAccount(10, true)
			if reset.Salt != a.Salt || !reset.CheckPassword("atualizada", typ) || reset.CheckPassword("pw", typ) {
				t.Fatal("imported salt and switch of password")
			}

			dbtest.AddAccount(t, d, dbtest.Account{ID: 50, Name: "SemSalt", Password: tools.Encrypt("x", typ, false)})
			if !s.SetPassword(50, "y") {
				t.Fatal("switch of password of account without salt")
			}
			upgraded := s.LoadAccount(50, true)
			if (upgraded.Salt != "") != tc.salt || !upgraded.CheckPassword("y", typ) {
				t.Fatal("generation of salt on the switch of password")
			}
		})
	}
}

func TestMRBancoSaltedEncryptionMigration(t *testing.T) {
	d := dbtest.NewPureSchema(t)
	mustExec(t, d, "ALTER TABLE accounts ADD COLUMN salt VARCHAR(40) NOT NULL DEFAULT ''")
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Importada", Password: "importpw", Key: "recover"})
	mustExec(t, d, "UPDATE accounts SET salt = 'import' WHERE id = 10")
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "SemSalt", Password: "pw", Key: "recover"})

	db.NewManager(d, db.ManagerConfig{Encryption: db.EncryptionPlain}, nil).CheckEncryption()
	manager := db.NewManager(d, db.ManagerConfig{Encryption: db.EncryptionMD5, GenerateAccountSalt: true}, nil)
	manager.CheckEncryption()
	manager.CheckEncryption()
	if mode, ok := manager.GetDatabaseConfigInt("encryption"); !ok || mode != db.EncryptionMD5 {
		t.Fatalf("cipher mode %d, found=%t", mode, ok)
	}
	s := New(d, testConfig())
	for _, id := range []uint32{10, 11} {
		a := s.LoadAccount(id, true)
		if a.Salt == "" || !a.CheckPassword("pw", enums.ENCRYPTION_MD5) ||
			a.RecoveryKey != tools.Encrypt("recover", enums.ENCRYPTION_MD5, false) {
			t.Fatalf("migration of the credentials of the account %d", id)
		}
	}
}

func TestMRBancoSaltedAccountManager(t *testing.T) {
	d := dbtest.NewPureSchema(t)
	mustExec(t, d, "ALTER TABLE accounts ADD COLUMN salt VARCHAR(40) NOT NULL DEFAULT ''")
	mustExec(t, d, "UPDATE accounts SET salt = '1' WHERE id = 1")
	m := db.NewManager(d, db.ManagerConfig{Encryption: db.EncryptionMD5, AccountManager: true}, nil)
	m.CheckEncryption()
	a := New(d, testConfig()).LoadAccount(1, true)
	if !a.CheckPassword("1", enums.ENCRYPTION_MD5) || a.Salt != "1" {
		t.Fatal("initial credential of the Account Manager")
	}
}

func TestStorageNumericKeysRoundTrip(t *testing.T) {
	sqlite := func(t *testing.T) db.Source { return dbtest.NewPureSchema(t) }
	for _, tc := range []struct {
		name string
		open func(*testing.T) db.Source
		text bool
	}{
		{"INTEGER", sqlite, false},
		{"VARCHAR(32)", sqlite, true},
		{"mysql unsigned integer", newMySQLFixture, false},
		{"mysql varchar", newMySQLFixture, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.open(t)
			addHeroPlayer(t, d)
			var literals []StorageEntry
			var literalValues map[StorageKey]string
			if tc.text {
				if d.Engine() == db.EngineMySQL {
					const textKey = " MODIFY COLUMN `key` VARCHAR(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"
					mustExec(t, d, "ALTER TABLE `player_storage`"+textKey)
					mustExec(t, d, "ALTER TABLE `global_storage`"+textKey)
				} else {
					mustExec(t, d, "DROP TABLE player_storage")
					mustExec(t, d, "DROP TABLE global_storage")
					mustExec(t, d, "CREATE TABLE player_storage (player_id INTEGER, `key` VARCHAR(32), value TEXT, PRIMARY KEY (player_id, `key`))")
					mustExec(t, d, "CREATE TABLE global_storage (world_id INTEGER, `key` VARCHAR(32), value TEXT, PRIMARY KEY (world_id, `key`))")
				}
				literalValues = make(map[StorageKey]string)
				for _, key := range []StorageKey{"quest", "01", "4294967296", "1suffix"} {
					literals = append(literals, StorageEntry{Key: key, Value: "external"})
					literalValues[key] = "external"
				}
				for _, key := range []StorageKey{"quest", "01", "4294967296", "1suffix", "1\x00suffix"} {
					mustExec(t, d, "INSERT INTO player_storage (player_id, `key`, value) VALUES (100, ?, 'external')", string(key))
					mustExec(t, d, "INSERT INTO global_storage (world_id, `key`, value) VALUES (0, ?, 'external')", string(key))
				}
			}
			mustExec(t, d, "INSERT INTO global_storage (world_id, `key`, value) VALUES (3, '1', 'other world')")
			s := New(d, testConfig())
			rec := fullRecord()
			rec.Storage = []StorageEntry{{Key: "0", Value: "zero"}, {Key: "1", Value: "one"}, {Key: "4294967295", Value: "max"}}
			rec.Storage = append(rec.Storage, literals...)
			want := map[StorageKey]string{"0": "zero", "1": "one", "4294967295": "max"}
			maps.Copy(want, literalValues)
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(want) {
				t.Fatal("could not save player and global storage")
			}
			loaded, ok := s.LoadPlayer("Heroi", false)
			if !ok || len(loaded.Storage) != len(rec.Storage) {
				t.Fatalf("player storage = %v, loaded = %t", loaded.Storage, ok)
			}
			for _, e := range loaded.Storage {
				if e.Value != want[e.Key] {
					t.Errorf("key %q: value = %q, want %q", e.Key, e.Value, want[e.Key])
				}
			}
			if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, want) {
				t.Fatalf("global storage = %v, loaded = %t", got, ok)
			}
			rec.Storage = literals
			if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(literalValues) {
				t.Fatal("could not remove numeric keys")
			}
			for _, table := range []string{"player_storage", "global_storage"} {
				if got := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM "+table+" WHERE value IN ('zero', 'one', 'max')"); got != 0 {
					t.Errorf("%s: found %d numeric rows after removal", table, got)
				}
			}
			if tc.text {
				for _, table := range []string{"player_storage", "global_storage"} {
					if got := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM "+table+" WHERE value = 'external'"); got != 5 {
						t.Errorf("%s: preserved %d external keys, want 5", table, got)
					}
				}
			}
			if got := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM global_storage WHERE world_id = 3"); got != 1 {
				t.Fatal("global storage of another world changed")
			}
		})
	}
}

func TestMRBancoTileStore(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		exists, sharedWorlds, selected bool
	}{
		{"original", false, false, true},
		{"disabled", true, true, false},
		{"tilebased", true, false, true},
		{"tilebased-multiworld", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := dbtest.NewPureSchema(t)
			if tc.exists {
				if tc.sharedWorlds {
					mustExec(t, d, "CREATE TABLE tile_store (house_id INTEGER, world_id INTEGER, data BLOB NOT NULL)")
					mustExec(t, d, "INSERT INTO tile_store VALUES (1, 1, x'aa')")
				} else {
					mustExec(t, d, "CREATE TABLE tile_store (house_id INTEGER, data BLOB NOT NULL)")
				}
			}
			dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10"})
			mustExec(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 0, 'Casa1')")
			cfg := testConfig()
			cfg.TileBasedHouseStorage = tc.selected
			s := New(d, cfg)
			active := tc.selected && tc.exists
			if got := s.TileBasedHouseStorage(); got != active {
				t.Fatalf("mode tile-based: %v, expected %v", got, active)
			}
			blobs := []HouseBlob{{HouseID: 1, Data: []byte{7, 0, 8}}}
			if active {
				blobs = append(blobs, HouseBlob{HouseID: 1, Data: []byte{9, 0, 10}})
			}
			if !s.SaveHouseData(0, blobs) {
				t.Fatal("write of the blobs")
			}
			loaded, ok := s.LoadHouseData(0)
			if !ok || len(loaded) != len(blobs) {
				t.Fatalf("blobs loaded: %v, %v", loaded, ok)
			}
			for _, want := range blobs {
				var found bool
				for _, b := range loaded {
					found = found || b.HouseID == want.HouseID && bytes.Equal(b.Data, want.Data)
				}
				if !found {
					t.Fatalf("missing blob: %v", want)
				}
			}
			if tc.sharedWorlds && dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM tile_store WHERE world_id = 1") != 1 {
				t.Fatal("tile_store of other world changed")
			}
			if active && dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM house_data") != 0 {
				t.Fatal("modo tile-based alterou house_data")
			}
			if active {
				mustExec(t, d, "CREATE TRIGGER tile_fail BEFORE INSERT ON tile_store WHEN hex(NEW.data) = 'FF' BEGIN SELECT RAISE(ABORT, 'falha de teste'); END;")
				next := []HouseBlob{{HouseID: 1, Data: []byte{0, 1}}, {HouseID: 1, Data: []byte{255}}}
				if s.SaveHouseData(0, next) {
					t.Fatal("write should fail on the second tile")
				}
				again, ok := s.LoadHouseData(0)
				if !ok || len(again) != len(loaded) {
					t.Fatalf("rollback of the replacement of tiles: %v, %v", again, ok)
				}
				for i := range loaded {
					if loaded[i].HouseID != again[i].HouseID || !bytes.Equal(loaded[i].Data, again[i].Data) {
						t.Fatal("rollback preserved count, but changed the blobs")
					}
				}
			}
		})
	}
}
