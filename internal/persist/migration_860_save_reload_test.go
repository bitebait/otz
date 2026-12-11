// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

const (
	migrationOwner      = "Aster Wayfarer"
	migrationGuest      = "Briar Wayfarer"
	migrationHouseID    = 1
	migrationGuestList  = 256
	migrationPlayerKey  = "45000"
	migrationGlobalKey  = "45001"
	migrationBookAttrs  = "80010004007465787401080000004b65657073616b65"
	migrationBinaryHead = "650064000701000000c30717020000009e07"
)

var migrationHousePosition = position.Position{X: 101, Y: 100, Z: 7}

type migrationHouseFormat struct {
	name       string
	seed       string
	itemTable  string
	saveFormat HouseItemsFormat
}

type migrationState struct {
	balance       uint64
	nestedGold    byte
	depotGold     byte
	houseGold     byte
	keepsSword    bool
	playerStorage string
	globalStorage string
	houseOwner    uint32
	houseWarnings uint32
	houseGuest    string
}

func TestMigration860SaveReload(t *testing.T) {
	backends := []struct {
		name          string
		versionPrefix string
		mariaDB       bool
	}{
		{name: "sqlite"},
		{name: "mysql", versionPrefix: "8."},
		{name: "mariadb", versionPrefix: "11.", mariaDB: true},
	}
	formats := []migrationHouseFormat{
		{name: "binary", seed: "house-binary.sql", itemTable: "house_data", saveFormat: HouseItemsBinary},
		{name: "relational", seed: "house-relational.sql", itemTable: "tile_items", saveFormat: HouseItemsRelational},
	}

	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			for _, format := range formats {
				t.Run(format.name, func(t *testing.T) {
					opts := migrationDatabase(t, backend.versionPrefix, backend.mariaDB)
					checkMigrationSaveReload(t, opts, backend.name, format)
				})
			}
		})
	}
}

func migrationDatabase(t *testing.T, versionPrefix string, mariaDB bool) db.Options {
	t.Helper()
	if versionPrefix == "" {
		file := filepath.Join(t.TempDir(), "world.sqlite")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return db.Options{Type: "sqlite", File: file}
	}

	opts := mysqlOptions(t)
	admin := openMigrationHandle(t, opts)
	t.Cleanup(func() { closeMigrationHandle(t, admin) })
	r, err := admin.StoreQuery("SELECT VERSION() AS version, @@SESSION.sql_mode AS sql_mode")
	if err != nil || r == nil {
		t.Fatalf("read server identity: %v", err)
	}
	version, mode := r.String("version"), r.String("sql_mode")
	r.Close()
	if !strings.HasPrefix(version, versionPrefix) || strings.Contains(strings.ToLower(version), "mariadb") != mariaDB {
		t.Fatalf("server version = %q, want %s (MariaDB = %t)", version, versionPrefix, mariaDB)
	}
	if !mariaDB && !slices.Contains(strings.Split(mode, ","), "STRICT_TRANS_TABLES") &&
		!slices.Contains(strings.Split(mode, ","), "STRICT_ALL_TABLES") {
		t.Fatalf("MySQL requires strict SQL mode, got %q", mode)
	}
	t.Logf("server version=%s sql_mode=%s", version, mode)

	opts.Name = "otz_migration_" + strings.ToLower(rand.Text())
	mustExec(t, admin, "CREATE DATABASE `"+opts.Name+"`")
	t.Cleanup(func() {
		if err := admin.Query("DROP DATABASE `" + opts.Name + "`"); err != nil {
			t.Errorf("drop disposable database: %v", err)
		}
	})
	return opts
}

func openMigrationHandle(t *testing.T, opts db.Options) db.Handle {
	t.Helper()
	d, err := db.Open(opts)
	if err != nil {
		t.Fatalf("open migration database: %v", err)
	}
	return d
}

func closeMigrationHandle(t *testing.T, d db.Handle) {
	t.Helper()
	if err := d.Close(); err != nil {
		t.Errorf("close migration database: %v", err)
	}
}

func importMigrationSQL(t *testing.T, d db.DB, opts db.Options, houseSeed string) {
	t.Helper()
	var sqlite *sql.DB
	if d.Engine() == db.EngineSQLite {
		var err error
		sqlite, err = sql.Open("sqlite", opts.File)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := sqlite.Close(); err != nil {
				t.Errorf("close SQLite import: %v", err)
			}
		}()
	}
	for _, file := range []string{"schema-" + opts.Type + ".sql", "world.sql", houseSeed} {
		raw, err := os.ReadFile(filepath.Join("testdata", "migration860", file))
		if err != nil {
			t.Fatal(err)
		}
		if sqlite != nil {
			if _, err := sqlite.ExecContext(t.Context(), string(raw)); err != nil {
				t.Fatalf("import %s: %v", file, err)
			}
			continue
		}
		for i, stmt := range splitMySQLSchema(string(raw)) {
			if err := d.Query(stmt); err != nil {
				t.Fatalf("import %s statement %d: %v", file, i+1, err)
			}
		}
	}
}

func checkMigrationSaveReload(t *testing.T, opts db.Options, engine string, format migrationHouseFormat) {
	t.Helper()
	imported := migrationState{
		balance: 410, nestedGold: 90, depotGold: 12, houseGold: 32, keepsSword: true,
		playerStorage: "41", globalStorage: "before save", houseOwner: 100,
		houseWarnings: 2, houseGuest: migrationGuest,
	}
	saved := migrationState{
		balance: 415, nestedGold: 100, depotGold: 15, houseGold: 37,
		playerStorage: "42", globalStorage: "after save", houseOwner: 101,
		houseWarnings: 1, houseGuest: migrationOwner,
	}
	discarded := migrationState{
		balance: 417, nestedGold: 79, depotGold: 17, houseGold: 39,
		playerStorage: "43", globalStorage: "failed save", houseOwner: 100,
		houseWarnings: 0, houseGuest: migrationGuest,
	}

	committed := commitMigrationSave(t, opts, engine, format, imported, saved)
	rejectMigrationSave(t, opts, format, saved, discarded, committed)
	d := openMigrationHandle(t, opts)
	defer closeMigrationHandle(t, d)
	assertMigrationState(t, New(d, Config{}), format, saved)
	assertMigrationMarker(t, d, committed)
	t.Log("rollback reload: last commit intact")
}

func commitMigrationSave(t *testing.T, opts db.Options, engine string, format migrationHouseFormat, imported, saved migrationState) string {
	t.Helper()
	d := openMigrationHandle(t, opts)
	defer closeMigrationHandle(t, d)
	if d.Engine() == db.EngineSQLite {
		r, err := d.StoreQuery("SELECT sqlite_version() AS version")
		if err != nil || r == nil {
			t.Fatalf("read SQLite version: %v", err)
		}
		t.Logf("server version=%s", r.String("version"))
		r.Close()
	}

	importMigrationSQL(t, d, opts, format.seed)
	manager := db.NewManager(d, db.ManagerConfig{SQLDB: opts.Name}, nil)
	if version := manager.GetDatabaseVersion(); version != 26 {
		t.Fatalf("historical schema version = %d, want 26", version)
	}
	t.Logf("engine=%s house_format=%s imported_schema=26", engine, format.name)
	assertMigrationState(t, New(d, Config{}), format, imported)
	t.Log("import: historical player, house and storage values verified")
	if err := manager.Startup(false); err != nil {
		t.Fatalf("start database manager: %v", err)
	}
	cfg := migrationStorageConfig(t, d)
	s := New(d, cfg)
	p := assertMigrationState(t, s, format, imported)
	batch := migrationBatch(t, 1, p, format, saved)
	got := NewWorldSaveWriter(d, cfg).SaveWorld(t.Context(), batch)
	if got.ID != batch.ID || got.Outcome != WorldSaveCommitted || got.Stage != WorldSaveCommit ||
		got.Err != nil || got.CleanupErr != nil || got.OperationID == "" {
		t.Fatalf("full save: %+v", got)
	}
	assertMigrationState(t, s, format, saved)
	assertMigrationMarker(t, d, got.OperationID)
	t.Logf("full save: outcome=%s stage=%s, saved values verified", got.Outcome, got.Stage)
	return got.OperationID
}

func rejectMigrationSave(t *testing.T, opts db.Options, format migrationHouseFormat, saved, discarded migrationState, committed string) {
	t.Helper()
	d := openMigrationHandle(t, opts)
	defer closeMigrationHandle(t, d)
	cfg := migrationStorageConfig(t, d)
	p := assertMigrationState(t, New(d, cfg), format, saved)
	assertMigrationMarker(t, d, committed)
	t.Log("reload: first commit verified on a new connection")

	batch := migrationBatch(t, 2, p, format, discarded)
	// The trigger can fire only after the transaction has written the new balance.
	failTrigger(t, d, "reject_house_items", "INSERT", format.itemTable,
		"(SELECT `balance` FROM `players` WHERE `id` = 100) = 417")
	got := NewWorldSaveWriter(d, cfg).SaveWorld(t.Context(), batch)
	if got.ID != batch.ID || got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems ||
		got.Err == nil || !strings.Contains(got.Err.Error(), "test failure") || got.CleanupErr != nil || got.Attempts != 1 {
		t.Fatalf("failed save: %+v", got)
	}
	t.Logf("failed save after player write: outcome=%s stage=%s", got.Outcome, got.Stage)
}

func migrationStorageConfig(t *testing.T, d db.Handle) Config {
	t.Helper()
	layout, warnings, err := PrepareStorage(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, warning := range warnings {
		t.Log(warning)
	}
	return Config{StorageLayout: &layout}
}

func migrationBatch(t *testing.T, id uint64, p PlayerRecord, format migrationHouseFormat, state migrationState) WorldSaveBatch {
	t.Helper()
	p.Saving, p.RequireItemSave = true, true
	p.Inventory = migrationInventory(state)
	p.Depots = migrationDepots(state.depotGold)
	p.Balance = state.balance
	p.Storage = []StorageEntry{{Key: migrationPlayerKey, Value: state.playerStorage}}

	batch := WorldSaveBatch{
		ID: id, Shallow: false, Players: []PlayerRecord{p},
		Houses: []HouseRecord{{
			ID: migrationHouseID, Owner: state.houseOwner, Warnings: state.houseWarnings,
			Paid: 1700000000, LastWarning: 1690000000, Lists: migrationHouseLists(state),
		}},
		HouseItems: format.saveFormat, GlobalsSaved: true,
		GlobalStorage: map[StorageKey]string{migrationGlobalKey: state.globalStorage},
	}
	if format.saveFormat == HouseItemsBinary {
		batch.HouseBlobs = []HouseBlob{{HouseID: migrationHouseID, Data: migrationHouseBlob(t, state.houseGold)}}
	} else {
		batch.Tiles = []TileRow{{ID: 7, HouseID: migrationHouseID, Pos: migrationHousePosition}}
		batch.TileItems = migrationHouseItems(t, batch.Tiles[0].ID, state.houseGold)
	}
	return batch
}

func migrationInventory(state migrationState) []ItemRecord {
	nested := ItemRecord{Slot: 102, ID: 1987, Count: 1}
	nextSID := int32(103)
	if state.keepsSword {
		nextSID++
	}
	nested.Items = append(nested.Items, migrationStack(nextSID, 2148, state.nestedGold))
	for count := byte(1); count <= 7; count++ {
		nested.Items = append(nested.Items, migrationStack(nextSID+int32(count), 2671, count))
	}
	backpack := ItemRecord{Slot: 3, ID: 1988, Count: 1, Items: []ItemRecord{nested}}
	if state.keepsSword {
		backpack.Items = append(backpack.Items, ItemRecord{Slot: 103, ID: 2376, Count: 1})
	}
	return []ItemRecord{backpack}
}

func migrationDepots(count byte) []ItemRecord {
	chest := ItemRecord{Slot: 102, ID: 2594, Count: 1, Items: []ItemRecord{migrationStack(103, 2148, count)}}
	return []ItemRecord{{Slot: 1, ID: 2589, Count: 1, Items: []ItemRecord{chest}}}
}

func migrationStack(slot int32, id uint16, count byte) ItemRecord {
	return ItemRecord{Slot: slot, ID: id, Count: uint16(count), Attrs: []byte{15, count}}
}

func migrationHouseLists(state migrationState) []HouseAccessList {
	return []HouseAccessList{{ListID: migrationGuestList, Text: state.houseGuest}}
}

func migrationHex(t *testing.T, attr string) []byte {
	t.Helper()
	data, err := hex.DecodeString(attr)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func migrationHouseBlob(t *testing.T, count byte) []byte {
	t.Helper()
	blob := migrationHex(t, migrationBinaryHead+migrationBookAttrs+"0064080f")
	return append(blob, count, 0, 0)
}

func migrationHouseItems(t *testing.T, tileID uint32, count byte) []TileItemRow {
	t.Helper()
	return []TileItemRow{
		{TileID: tileID, SID: 1, ItemType: 1987, Count: 1},
		{TileID: tileID, SID: 2, PID: 1, ItemType: 2148, Count: int32(count), Attrs: []byte{15, count}},
		{TileID: tileID, SID: 3, PID: 1, ItemType: 1950, Count: 1, Attrs: migrationHex(t, migrationBookAttrs)},
	}
}

func assertMigrationState(t *testing.T, s *store, format migrationHouseFormat, want migrationState) PlayerRecord {
	t.Helper()
	p, found, err := s.ReadPlayer(migrationOwner, false)
	if err != nil || !found {
		t.Fatalf("read migrated player: found=%t err=%v", found, err)
	}
	if p.GUID != 100 || p.AccountID != 10 || p.Level != 10 || p.Experience != 9300 || p.Balance != want.balance {
		t.Fatalf("player: id=%d account=%d level=%d experience=%d balance=%d, want 100/10/10/9300/%d",
			p.GUID, p.AccountID, p.Level, p.Experience, p.Balance, want.balance)
	}
	assertMigrationValue(t, "inventory", p.Inventory, migrationInventory(want))
	assertMigrationValue(t, "depot", p.Depots, migrationDepots(want.depotGold))
	assertMigrationValue(t, "player storage", p.Storage, []StorageEntry{{Key: migrationPlayerKey, Value: want.playerStorage}})
	globals, ok := s.LoadGlobalStorage()
	if !ok {
		t.Fatal("read migrated global storage")
	}
	assertMigrationValue(t, "global storage", globals, map[StorageKey]string{migrationGlobalKey: want.globalStorage})

	houses, err := s.ReadHouseState(0)
	if err != nil {
		t.Fatal(err)
	}
	assertMigrationValue(t, "house", houses, []HouseState{{
		ID: migrationHouseID, Owner: want.houseOwner, Warnings: want.houseWarnings,
		PaidUntil: 1700000000, LastWarning: 1690000000,
	}})
	lists, err := s.ReadAllHouseLists(0)
	if err != nil {
		t.Fatal(err)
	}
	assertMigrationValue(t, "house lists", lists, map[uint32][]HouseAccessList{migrationHouseID: migrationHouseLists(want)})
	assertMigrationHouseItems(t, s, format, want.houseGold)
	return p
}

func assertMigrationHouseItems(t *testing.T, s *store, format migrationHouseFormat, count byte) {
	t.Helper()
	if format.saveFormat == HouseItemsBinary {
		blobs, found, err := s.ReadHouseData(0)
		if err != nil || !found {
			t.Fatalf("read binary house items: found=%t err=%v", found, err)
		}
		assertMigrationValue(t, "binary house blob", blobs, []HouseBlob{{HouseID: migrationHouseID, Data: migrationHouseBlob(t, count)}})
		return
	}

	snapshot, found, err := s.ReadHouseTileItems(0, migrationHouseID)
	if err != nil || !found || len(snapshot.Tiles) != 1 {
		t.Fatalf("read relational house tile: tiles=%+v found=%t err=%v", snapshot.Tiles, found, err)
	}
	tileID := snapshot.Tiles[0].ID
	assertMigrationValue(t, "relational tile", snapshot.Tiles[0], TileRow{ID: tileID, HouseID: migrationHouseID, Pos: migrationHousePosition})
	items := snapshot.Items[tileID]
	for i := range items {
		if len(items[i].Attrs) == 0 {
			items[i].Attrs = nil
		}
	}
	wantItems := migrationHouseItems(t, tileID, count)
	slices.Reverse(wantItems)
	assertMigrationValue(t, "relational house items", snapshot.Items, map[uint32][]TileItemRow{tileID: wantItems})
}

func assertMigrationMarker(t *testing.T, d db.DB, want string) {
	t.Helper()
	r, err := d.StoreQuery("SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0")
	if err != nil || r == nil {
		t.Fatalf("read save marker: %v", err)
	}
	defer r.Close()
	assertMigrationValue(t, "last committed operation", r.String("operation_id"), want)
}

func assertMigrationValue(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %#v, want %#v", name, got, want)
	}
}
