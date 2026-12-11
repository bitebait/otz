// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestSQLiteStoreUsesDispatcherTransaction(t *testing.T) {
	d := dbtest.New(t)
	addHeroPlayer(t, d)
	path := rowsOf(t, d, "PRAGMA database_list", "file")[0]
	root, err := db.Open(db.Options{Type: "sqlite", File: path, AcquireTimeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	session := db.NewSession(root)
	network, world := NewSQLiteStores(root, session, testConfig())
	initialID, initialText, initialOK := world.LoadMotd()

	if name, ok := world.GetNameByGUID(100, false); !ok || name != "Heroi" {
		t.Fatalf("initial world name: %q, %t", name, ok)
	}
	if name, ok := network.GetNameByGUID(100, false); !ok || name != "Heroi" {
		t.Fatalf("initial network name: %q, %t", name, ok)
	}
	if err := session.TransBegin(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.TransRollback() })
	mustExec(t, session, "INSERT INTO bans (type, value, expires, added, comment) VALUES (?, ?, 0, 0, '')", int(BanAccount), 10)
	if !world.IsAccountBanished(10, 0) {
		t.Fatal("world did not read the pending account ban")
	}
	mustExec(t, session, "UPDATE players SET name = ? WHERE id = 100", "Temporary")
	if name, ok := world.GetNameByGUID(100, false); !ok || name != "Temporary" {
		t.Fatalf("world did not read the pending change: %q, %t", name, ok)
	}
	if guid, _, ok := world.GetGUIDByName("Temporary", false); !ok || guid != 100 {
		t.Fatalf("world did not find the pending name: %d, %t", guid, ok)
	}
	if !world.ChangeName(100, "Pending Rename", "Temporary") {
		t.Fatal("world rename did not join the Lua transaction")
	}
	if name, ok := world.GetNameByGUID(100, false); !ok || name != "Pending Rename" {
		t.Fatalf("world did not read the pending rename: %q, %t", name, ok)
	}
	if name, ok := network.GetNameByGUID(100, false); ok {
		t.Fatalf("network read the uncommitted name: %q", name)
	}

	if !world.SaveMotd(5, "pending") {
		t.Fatal("single statement store write did not join the Lua transaction")
	}
	if world.SaveGlobalStorage(map[StorageKey]string{"5": "pending"}) {
		t.Fatal("nested BEGIN must fail")
	}
	if err := session.TransRollback(); err != nil {
		t.Fatal(err)
	}
	if world.IsAccountBanished(10, 0) {
		t.Fatal("world retained the rolled back account ban")
	}
	if id, text, ok := world.LoadMotd(); id != initialID || text != initialText || ok != initialOK {
		t.Fatalf("rolled back MOTD: %d %q", id, text)
	}
	if _, _, ok := world.GetGUIDByName("Temporary", false); ok {
		t.Fatal("world retained the GUID of the rolled back name")
	}
	if _, _, ok := world.GetGUIDByName("Pending Rename", false); ok {
		t.Fatal("world retained the GUID of the rolled back rename")
	}
	if name, ok := world.GetNameByGUID(100, false); !ok || name != "Heroi" {
		t.Fatalf("world retained the rolled back name: %q, %t", name, ok)
	}
	if !world.ChangeName(100, "Updated", "Heroi") {
		t.Fatal("world rename failed")
	}
	if name, ok := network.GetNameByGUID(100, false); !ok || name != "Updated" {
		t.Fatalf("network retained the old name: %q, %t", name, ok)
	}
	if !world.SaveGlobalStorage(map[StorageKey]string{"5": "saved"}) {
		t.Fatal("standalone store transaction failed")
	}
}

func FuzzPersistItemBlobs(f *testing.F) {
	d := itemAttributeDB(f)
	s := New(d, testConfig())

	for _, query := range []string{
		`INSERT INTO houses (id, owner, name) VALUES (1, 0, 'Test house')`,
		`INSERT INTO tiles (id, house_id, x, y, z) VALUES (1, 1, 100, 100, 7)`,
		`INSERT INTO player_depotitems (player_id, pid, sid, itemtype, count, attributes) VALUES
			(100, 2, 101, 2591, 1, x'0a0200'), (100, 101, 102, 1988, 1, x'')`,
		`INSERT INTO tile_items (tile_id, sid, pid, itemtype, count, attributes) VALUES
			(1, 1, 0, 1988, 1, x'040100'), (1, 2, 1, 2400, 1, x'')`,
	} {
		if _, err := d.Exec(query); err != nil {
			f.Fatal(err)
		}
	}
	for _, tc := range itemAttributeCases {
		f.Add(tc.data)
	}
	f.Add([]byte{6, 1, 0, 'x', 0})

	f.Fuzz(func(t *testing.T, attrs []byte) {
		mustExec(t, d, "UPDATE player_depotitems SET attributes = ? WHERE player_id = 100 AND sid = 102", blob(attrs))
		mustExec(t, d, "UPDATE tile_items SET attributes = ? WHERE tile_id = 1 AND sid = 2", blob(attrs))

		player := antiExploitLoad(t, s, "AttrPlayer")
		if len(player.Depots) != 1 {
			t.Fatalf("depot roots = %d, want 1", len(player.Depots))
		}
		root := player.Depots[0]
		if root.Slot != 2 || root.ID != 2591 || !bytes.Equal(root.Attrs, []byte{10, 2, 0}) || len(root.Items) != 1 {
			t.Fatal("depot root or its child link changed")
		}
		child := root.Items[0]
		if child.Slot != 102 || child.ID != 1988 || child.Count != 1 || !bytes.Equal(child.Attrs, attrs) {
			t.Fatalf("depot child or its attributes changed (%d bytes)", len(attrs))
		}
		tiles, ok := s.LoadTileItems(0, 1)
		if !ok || len(tiles) != 2 || tiles[0].SID != 2 || tiles[0].PID != 1 ||
			tiles[0].ItemType != 2400 || tiles[0].Count != 1 || !bytes.Equal(tiles[0].Attrs, attrs) ||
			tiles[1].SID != 1 || tiles[1].PID != 0 || !bytes.Equal(tiles[1].Attrs, []byte{4, 1, 0}) {
			t.Fatalf("tile rows or their attributes changed (%d bytes)", len(attrs))
		}
	})
}

func TestNameMissExpiry(t *testing.T) {
	d := dbtest.New(t)
	s, spy, now := nameMissTestStore(t, d)
	for range 1000 {
		if name, ok := s.PlayerExistsByName("nobody", false, true); ok || name != "" {
			t.Fatalf("missing character lookup = %q, %t", name, ok)
		}
	}
	if n := len(spy.Statements()); n != 1 {
		t.Fatalf("queries before expiry = %d, want 1", n)
	}

	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, Name: "Nobody"})
	*now = now.Add(10*time.Second - time.Millisecond)
	if _, ok := s.PlayerExistsByName("Nobody", false, true); ok || len(spy.Statements()) != 1 {
		t.Fatal("negative entry expired before ten seconds")
	}
	*now = now.Add(time.Millisecond)
	if name, ok := s.PlayerExistsByName("nobody", false, true); !ok || name != "Nobody" || len(spy.Statements()) != 2 {
		t.Fatalf("lookup at expiry = %q, %t, queries=%d", name, ok, len(spy.Statements()))
	}
}

func TestNameMissExpiresWhenClockMovesBack(t *testing.T) {
	d := dbtest.New(t)
	s, spy, now := nameMissTestStore(t, d)
	if _, ok := s.PlayerExistsByName("Bob", false, true); ok || !s.isNameMissing("Bob") {
		t.Fatal("initial lookup did not cache the miss")
	}

	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, Name: "Bob"})
	*now = now.Add(-time.Hour)
	if name, ok := s.PlayerExistsByName("Bob", false, true); !ok || name != "Bob" || len(spy.Statements()) != 2 {
		t.Fatalf("lookup after clock rollback = %q, %t, queries=%d", name, ok, len(spy.Statements()))
	}
}

func TestNameMissReusesASCIICase(t *testing.T) {
	s, spy, _ := nameMissTestStore(t, dbtest.New(t))
	for _, name := range []string{"Missing", "missing", "Absent", "absent"} {
		if _, ok := s.PlayerExistsByName(name, false, true); ok {
			t.Errorf("found missing character %q", name)
		}
	}
	calls := spy.Statements()
	if len(calls) != 2 || len(calls[0].Args) != 1 || len(calls[1].Args) != 1 ||
		calls[0].Args[0] != "Missing" || calls[1].Args[0] != "Absent" {
		t.Fatalf("queries = %v, want one per name", calls)
	}
}

func TestNameMissCacheBypass(t *testing.T) {
	d := dbtest.New(t)
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, WorldID: 1, Name: "Remote"})
	s, spy, _ := nameMissTestStore(t, d)
	if _, ok := s.PlayerExistsByName("Remote", false, true); ok {
		t.Fatal("local lookup found a character from another world")
	}
	if _, _, ok := s.GetGUIDByName("Remote", true); !ok {
		t.Fatal("multiworld GUID lookup reused a local miss")
	}
	if _, ok := s.PlayerExistsByName("Remote", true, true); !ok {
		t.Fatal("multiworld existence check reused a local miss")
	}
	if _, ok := s.PlayerExistsByName("Remote", false, false); ok || len(spy.Statements()) != 4 {
		t.Fatal("uncached local lookup did not query the database")
	}

	s.uncachedName = true
	spy.Reset()
	for range 2 {
		if _, _, _, ok := s.GetGUIDByNameEx("Remote"); ok {
			t.Fatal("local VIP lookup found a character from another world")
		}
		if _, _, _, ok := s.GetGUIDByNameEx("Absent"); ok {
			t.Fatal("local VIP lookup found a missing character")
		}
	}
	if len(spy.Statements()) != 4 || len(s.missing) != 1 {
		t.Fatal("uncached store used or wrote a negative entry")
	}
}

func TestNameMissRespectsCaseSensitiveComparison(t *testing.T) {
	d := dbtest.New(t)
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, Name: "Nobody"})
	s, spy, _ := nameMissTestStore(t, mysqlish{d})
	for range 2 {
		if _, ok := s.PlayerExistsByName("nobody", false, true); ok {
			t.Fatal("case-sensitive lookup accepted the wrong spelling")
		}
	}
	if n := len(spy.Statements()); n != 1 {
		t.Fatalf("queries for the same spelling = %d, want 1", n)
	}
	if name, ok := s.PlayerExistsByName("Nobody", false, true); !ok || name != "Nobody" {
		t.Fatalf("lookup with the stored spelling = %q, %t", name, ok)
	}
}

func TestCreateCharacterInvalidatesNameMiss(t *testing.T) {
	s, _, _ := nameMissTestStore(t, dbtest.New(t))
	spellings := []string{"bob", "Bob ", "Bób"}
	for _, spelling := range spellings {
		if _, ok := s.PlayerExistsByName(spelling, false, true); ok || !s.isNameMissing(spelling) {
			t.Fatalf("initial lookup for %q did not cache the miss", spelling)
		}
	}
	if !s.CreateCharacter(CharacterCreation{Name: "Bob", AccountID: 1}) {
		t.Fatal("creation failed")
	}
	for _, spelling := range spellings {
		if s.isNameMissing(spelling) {
			t.Errorf("miss for %q survived creation", spelling)
		}
	}
	if name, ok := s.PlayerExistsByName("bob", false, true); !ok || name != "Bob" {
		t.Fatalf("lookup after creation = %q, %t", name, ok)
	}
}

func TestCreateCharacterChecksDatabaseAfterNameMiss(t *testing.T) {
	d := dbtest.New(t)
	s, _, _ := nameMissTestStore(t, d)
	if _, ok := s.PlayerExistsByName("nobody", false, true); ok {
		t.Fatal("character already exists")
	}
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, Name: "Nobody"})
	if s.CreateCharacter(CharacterCreation{Name: "NOBODY", AccountID: 1}) {
		t.Fatal("created a duplicate with a different spelling")
	}
}

func TestChangeNameInvalidatesNameMiss(t *testing.T) {
	d := dbtest.New(t)
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, AccountID: 1, Name: "Before"})
	s, _, _ := nameMissTestStore(t, d)
	if _, ok := s.PlayerExistsByName("after", false, true); ok {
		t.Fatal("new name already exists")
	}
	if _, ok := s.PlayerExistsByName("After ", false, true); ok || !s.isNameMissing("After ") {
		t.Fatal("initial lookup did not cache the alternate spelling")
	}
	if !s.ChangeName(100, "After", "Before") {
		t.Fatal("rename failed")
	}
	if s.isNameMissing("After ") {
		t.Fatal("miss for alternate spelling survived rename")
	}
	if guid, name, _, ok := s.GetGUIDByNameEx("after"); !ok || guid != 100 || name != "After" {
		t.Fatalf("lookup after rename = %d, %q, %t", guid, name, ok)
	}
}

func TestNameLookupErrorsAreNotCached(t *testing.T) {
	d := &nameMissQueryFault{Source: dbtest.New(t)}
	s, spy, _ := nameMissTestStore(t, d)
	lookups := []struct {
		name    string
		find    func(string) bool
		queries int
	}{
		{"exists", func(name string) bool {
			_, ok := s.PlayerExistsByName(name, false, true)
			return ok
		}, 2},
		{"guid", func(name string) bool {
			_, _, ok := s.GetGUIDByName(name, false)
			return ok
		}, 3},
		{"guid-ex", func(name string) bool {
			_, _, _, ok := s.GetGUIDByNameEx(name)
			return ok
		}, 3},
	}
	for _, lookup := range lookups {
		t.Run(lookup.name, func(t *testing.T) {
			spy.Reset()
			d.err = errors.New("forced query failure")
			if lookup.find(lookup.name) || len(s.missing) != 0 || len(spy.Statements()) != 1 {
				t.Fatal("query error was cached")
			}
			d.err = nil
			foundOnRetry := lookup.find(lookup.name)
			if foundOnRetry || lookup.find(lookup.name) || len(spy.Statements()) != lookup.queries {
				t.Fatal("query did not retry with the expected miss caching")
			}
			clear(s.missing)
		})
	}
}

func TestNameMissCapacity(t *testing.T) {
	s, _, now := nameMissTestStore(t, dbtest.New(t))
	for i := range 5000 {
		if _, ok := s.PlayerExistsByName("missing "+strconv.Itoa(i), false, true); ok {
			t.Fatalf("found missing character %d", i)
		}
		if len(s.missing) > 4096 {
			t.Fatalf("cache exceeded capacity at iteration %d", i)
		}
	}
	if len(s.missing) != 5000-4096 {
		t.Fatalf("cache size after filling with live entries = %d", len(s.missing))
	}

	clear(s.missing)
	s.cacheMissingName("expired")
	*now = now.Add(time.Second)
	for i := range 4095 {
		s.cacheMissingName("live " + strconv.Itoa(i))
	}
	*now = now.Add(9 * time.Second)
	s.cacheMissingName("new")
	if len(s.missing) != 4096 || !s.isNameMissing("live 0") || !s.isNameMissing("new") {
		t.Fatal("capacity cleanup evicted live entries despite an expired entry")
	}
	if _, ok := s.missing["expired"]; ok {
		t.Fatal("capacity cleanup kept the expired entry")
	}
}

// The name cache is checked before world and deletion filters.
func TestStore_GUIDCache(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		useBinaryPlayerNameCollation(t, d)
		houseWorld(t, d)
		spy := dbtest.NewSpy(d)
		s := New(spy, testConfig())

		if _, ok := s.LoadPlayer("Dono", false); !ok {
			t.Fatal("LoadPlayer")
		}
		mustExec(t, d, "UPDATE `players` SET `deleted` = 1 WHERE `id` = 100")
		spy.Reset()
		if g, n, ok := s.GetGUIDByName("dONO", false); ok || g != 0 || n != "" || len(spy.Statements()) != 1 {
			t.Errorf("GUID lookup returned cached deleted character: %d %q %t, queries=%v", g, n, ok, spy.Statements())
		}
		if n, ok := s.PlayerExistsByName("DONO", false, true); !ok || n != "Dono" || len(spy.Statements()) != 1 {
			t.Errorf("playerExists hit: %q %t, queries=%v", n, ok, spy.Statements())
		}

		if n, ok := s.PlayerExistsByName("Dono", false, false); ok || n != "" || len(spy.Statements()) != 2 {
			t.Errorf("without a cache: %q %t, queries=%d", n, ok, len(spy.Statements()))
		}

		if g, n, ok := s.GetGUIDByName("Mundo1", true); !ok || g != 103 || n != "Mundo1" {
			t.Fatalf("multiworld: %d %q %t", g, n, ok)
		}
		spy.Reset()
		if g, n, ok := s.GetGUIDByName("Mundo1", false); ok || g != 0 || n != "" || len(spy.Statements()) != 1 {
			t.Errorf("local query after multiworld: %d %q %t, queries=%v", g, n, ok, spy.Statements())
		}
		if _, ok := s.PlayerExistsByName("Mundo1", false, false); ok {
			t.Error("with checkCache=false the filter of world holds")
		}
		if n, ok := s.PlayerExistsByName("Mundo1", true, false); !ok || n != "Mundo1" {
			t.Errorf("multiworld without a cache: %q %t", n, ok)
		}

		s2 := New(spy, testConfig())
		spy.Reset()
		if _, _, ok := s2.GetGUIDByName("Excluido", false); ok {
			t.Error("deleted=1 does not exist")
		}
		if _, _, ok := s2.GetGUIDByName("Excluido", false); ok || len(spy.Statements()) != 2 {
			t.Errorf("deleted player lookup did not read fresh candidates: queries=%d", len(spy.Statements()))
		}
	})
}

func accountDBManager(d db.Source, encryption int32, accountManager bool) *db.Manager {
	return db.NewManager(d, db.ManagerConfig{
		Encryption:     encryption,
		AccountManager: accountManager,
		Encrypt: func(s string, typ int32, upper bool) string {
			return tools.Encrypt(s, enums.Encryption(typ), upper)
		},
	}, nil)
}

func requireDatabaseConfigInt(t *testing.T, m *db.Manager, key string, want int32) {
	t.Helper()
	if got, ok := m.GetDatabaseConfigInt(key); !ok || got != want {
		t.Fatalf("%s = %d (present=%t), expected %d", key, got, ok, want)
	}
}

func requireStoredCredentials(t *testing.T, s *store, id uint32, password, key string) {
	t.Helper()
	got := s.LoadAccount(id, true)
	if got.Number != id || got.Password != password || got.RecoveryKey != key {
		t.Fatalf("account %d: cadastro, password or key diferem of the expected fixture", id)
	}
}

const (
	fixtureAccountPassword          = "abc"
	fixtureAccountRecoveryKey       = "salt:abc"
	fixtureAccountPasswordSHA256    = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	fixtureAccountRecoveryKeySHA256 = "3581c353fcf9b9ac030a9991798806c3416d6d5c71b14f2d6a0246bec768c208"
)

func TestDBManager_CheckEncryption(t *testing.T) {
	t.Run("conversao_e_retry", func(t *testing.T) {
		d := dbtest.NewPureSchema(t)
		s := New(d, testConfig())
		dbtest.AddAccount(t, d, dbtest.Account{ID: 2, Name: "A2", Password: fixtureAccountPassword, Key: fixtureAccountRecoveryKey})
		dbtest.AddAccount(t, d, dbtest.Account{ID: 3, Name: "A3", Password: fixtureAccountPassword, Key: fixtureAccountRecoveryKey})
		plain := accountDBManager(d, db.EncryptionPlain, false)
		plain.CheckEncryption()
		requireDatabaseConfigInt(t, plain, "encryption", db.EncryptionPlain)
		requireStoredCredentials(t, s, 2, fixtureAccountPassword, fixtureAccountRecoveryKey)
		requireStoredCredentials(t, s, 3, fixtureAccountPassword, fixtureAccountRecoveryKey)

		mustExec(t, d, `CREATE TRIGGER recusa_encryption BEFORE UPDATE ON server_config
			WHEN OLD.config = 'encryption' BEGIN SELECT RAISE(ABORT, 'recusa de teste'); END;`)
		m := accountDBManager(d, db.EncryptionSHA256, false)
		m.CheckEncryption()
		requireDatabaseConfigInt(t, m, "encryption", db.EncryptionPlain)
		requireStoredCredentials(t, s, 2, fixtureAccountPassword, fixtureAccountRecoveryKey)
		requireStoredCredentials(t, s, 3, fixtureAccountPassword, fixtureAccountRecoveryKey)
		mustExec(t, d, "DROP TRIGGER recusa_encryption")

		m.CheckEncryption()
		requireDatabaseConfigInt(t, m, "encryption", db.EncryptionSHA256)
		requireStoredCredentials(t, s, 2, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)
		requireStoredCredentials(t, s, 3, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)

		for _, requested := range []*db.Manager{m, accountDBManager(d, db.EncryptionSHA1, false), plain} {
			requested.CheckEncryption()
			requireDatabaseConfigInt(t, m, "encryption", db.EncryptionSHA256)
			requireStoredCredentials(t, s, 2, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)
			requireStoredCredentials(t, s, 3, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)
		}
	})

	t.Run("importacao_com_hash", func(t *testing.T) {
		d := dbtest.NewPureSchema(t)
		s := New(d, testConfig())
		dbtest.AddAccount(t, d, dbtest.Account{ID: 2, Name: "A2", Password: fixtureAccountPasswordSHA256, Key: fixtureAccountRecoveryKeySHA256})
		m := accountDBManager(d, db.EncryptionSHA256, true)
		m.CheckEncryption()
		const accountManagerSHA256 = "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b"
		requireDatabaseConfigInt(t, m, "encryption", db.EncryptionSHA256)
		requireStoredCredentials(t, s, 1, accountManagerSHA256, "0")
		requireStoredCredentials(t, s, 2, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)
		m.CheckEncryption()
		requireStoredCredentials(t, s, 1, accountManagerSHA256, "0")
		requireStoredCredentials(t, s, 2, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)
	})
}

func TestDBManager_UpdateDatabase(t *testing.T) {
	t.Run("schema_26", func(t *testing.T) {
		d := dbtest.NewPureSchema(t)
		m := db.NewManager(d, db.ManagerConfig{}, nil)
		m.RegisterDatabaseConfigString("sentinela", "importado")
		for i := 0; i < 2; i++ {
			if got := m.UpdateDatabase(); got != 0 {
				t.Fatalf("schema 26: UpdateDatabase = %d, expected 0", got)
			}
			requireDatabaseConfigInt(t, m, "db_version", 26)
			if got, ok := m.GetDatabaseConfigString("sentinela"); !ok || got != "importado" {
				t.Fatalf("schema 26 lost the configuration: %q, present=%t", got, ok)
			}
		}
	})

	t.Run("24_para_25_apos_lock", func(t *testing.T) {
		var logs bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logs, nil))
		d := dbtest.NewPureSchemaLogged(t, log)
		mustExec(t, d, "DROP TABLE server_config")
		mustExec(t, d, "CREATE TABLE server_config (config VARCHAR(35) NOT NULL DEFAULT '', value INTEGER NOT NULL)")
		mustExec(t, d, "INSERT INTO server_config VALUES ('db_version', 24), ('sentinela', 42)")
		dbtest.AddAccount(t, d, dbtest.Account{ID: 2, Name: "A2", Password: fixtureAccountPasswordSHA256, Key: fixtureAccountRecoveryKeySHA256})

		r, err := d.StoreQuery("PRAGMA database_list")
		if err != nil || r == nil {
			t.Fatalf("file of the fixture: %v", err)
		}
		file := r.String("file")
		r.Close()
		peer, err := db.Open(db.Options{Type: "sqlite", File: file, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close()
		reader, err := peer.NewScope().Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Rollback()
		if n := dbtest.Count(t, reader, "SELECT COUNT(*) AS n FROM server_config"); n != 2 {
			t.Fatalf("fixture v24: %d configurations, expected 2", n)
		}

		m := db.NewManager(d, db.ManagerConfig{Encryption: db.EncryptionSHA256}, log)

		if got := m.UpdateDatabase(); got != 0 || !strings.Contains(logs.String(), "database is locked") {
			t.Fatalf("migration blocked: return=%d, error of lock=%t", got, strings.Contains(logs.String(), "database is locked"))
		}
		requireDatabaseConfigInt(t, m, "db_version", 24)
		requireDatabaseConfigInt(t, m, "sentinela", 42)
		if _, ok := m.GetDatabaseConfigInt("encryption"); ok {
			t.Fatal("migration blocked wrote encryption")
		}

		if err := reader.Rollback(); err != nil {
			t.Fatal(err)
		}
		if got := m.UpdateDatabase(); got != 25 {
			t.Fatalf("retry: UpdateDatabase = %d, expected 25", got)
		}
		check := db.NewManager(peer, db.ManagerConfig{}, log)
		requireDatabaseConfigInt(t, check, "db_version", 25)
		requireDatabaseConfigInt(t, check, "encryption", db.EncryptionSHA256)
		if _, ok := check.GetDatabaseConfigString("sentinela"); ok {
			t.Fatal("the recreation of server_config retained configuration v24")
		}
		if err := peer.Query("INSERT INTO server_config VALUES ('db_version', 25)"); err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
			t.Fatalf("recreation without UNIQUE(config): %v", err)
		}
		mustExec(t, peer, "INSERT INTO server_config VALUES ('sentinela', 'depois')")
		if got := m.UpdateDatabase(); got != 0 {
			t.Fatalf("repetition in v25: UpdateDatabase = %d, expected 0", got)
		}
		if got, ok := check.GetDatabaseConfigString("sentinela"); !ok || got != "depois" {
			t.Fatalf("repetition in v25 changed sentinela: %q, present=%t", got, ok)
		}
		requireStoredCredentials(t, New(peer, testConfig()), 2, fixtureAccountPasswordSHA256, fixtureAccountRecoveryKeySHA256)
	})
}

func TestStore_BatchedLoaders(t *testing.T) {
	_, d := env(t)
	houseWorld(t, d)
	spy := dbtest.NewSpy(d)
	s := New(spy, testConfig())
	spy.Reset()
	lists, ok := s.LoadAllHouseLists(0)
	if !ok || len(lists) != 1 || len(lists[1]) != 3 || len(spy.Statements()) != 1 {
		t.Fatalf("batched lists = %v, %t", lists, ok)
	}
	spy.Reset()
	ids, ok := s.LoadAccountGUIDs(10)
	slices.Sort(ids)
	if !ok || !slices.Equal(ids, []uint32{100, 101}) || len(spy.Statements()) != 1 {
		t.Fatalf("batched GUIDs = %v, %t", ids, ok)
	}
	spy.Reset()
	changed, ok := s.UpdateHouses(0, []HouseSync{{ID: 1, Price: 10, Flags: HouseSyncPrice}, {ID: 2}, {ID: 1, Price: 10}})
	if !ok || !slices.Equal(changed, []bool{true, false, false}) {
		t.Fatalf("batched prices = %v, %t", changed, ok)
	}
	var statements []string
	for _, st := range spy.Statements() {
		statements = append(statements, st.Kind)
		if st.Kind != "begin" && !st.InTx {
			t.Fatalf("house sync %s ran outside the transaction", st.Kind)
		}
	}
	if len(statements) > 0 && statements[len(statements)-1] == "rollback" {
		statements = statements[:len(statements)-1]
	}
	if want := []string{"begin", "store", "exec", "exec", "exec", "commit"}; !slices.Equal(statements, want) {
		t.Fatalf("house sync statements = %v, want %v", statements, want)
	}
}

func TestStore_BanAndHouseDates(t *testing.T) {
	now := int64(math.MaxInt32) + 60
	s, d := env(t, func(c *Config) { c.Clock = func() time.Time { return time.Unix(now, 0) } })
	houseWorld(t, d)
	if !s.AddAccountBanishment(10, now+20, 0, 0, "", 0, 0, "") || !s.IsAccountBanished(10, 0) {
		t.Fatal("future ban is missing")
	}
	now += 21
	if s.IsAccountBanished(10, 0) {
		t.Fatal("expired ban still applies after 2038")
	}
	for _, expiry := range []int64{now - 1, now, now + 1, -1} {
		mustExec(t, d, "INSERT INTO bans (type, value, expires, added, comment) VALUES (?, 10, ?, ?, '')", BanAccount, expiry, now)
	}
	if !s.ClearTemporials() {
		t.Fatal("clear temporials failed")
	}
	wantRows(t, "active ban dates", rows(t, d, "SELECT expires FROM bans WHERE active = 1 ORDER BY expires", "expires"),
		"expires=-1", "expires="+itoa64(now+1))
	mustExec(t, d, "UPDATE houses SET paid = ?, lastwarning = ? WHERE world_id = 0 AND id = 1", now+100, now)
	houses, ok := s.LoadHouseState(0)
	if !ok {
		t.Fatal("house state read failed")
	}
	for _, house := range houses {
		if house.ID == 1 && house.PaidUntil == now+100 && house.LastWarning == now {
			return
		}
	}
	t.Fatal("house timestamps were narrowed")
}
