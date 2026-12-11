// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/go-sql-driver/mysql"
)

func TestStorageCatalogColumnLabels(t *testing.T) {
	d := &storageCatalogFixture{Source: storageFixture(t), t: t}
	for _, tc := range []struct {
		table, want string
	}{
		{"global_storage", "INT(10) ZEROFILL"},
		{"player_storage", "VARCHAR(255)"},
	} {
		t.Run(tc.table, func(t *testing.T) {
			if got, err := storageColumnType(d, tc.table, "key"); err != nil || got != tc.want {
				t.Fatalf("key type = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
	if charset, collation, err := storageKeyCollation(d, "player_storage"); err != nil || charset != "utf8mb4" || collation != "utf8mb4_bin" {
		t.Fatalf("key collation = %q, %q, %v", charset, collation, err)
	}
}

func TestStoragePreparePrivileges(t *testing.T) {
	createDenied := &mysql.MySQLError{Number: 1142, Message: "CREATE command denied to user 'test'@'example.invalid'"}
	missing := &mysql.MySQLError{Number: 1146}
	selectDenied := &mysql.MySQLError{Number: 1142, Message: "SELECT command denied to user 'test'@'example.invalid'"}
	for _, tc := range []struct {
		name                            string
		createErr, catalogErr, probeErr error
		visible, divergent, invalidBase bool
		engines                         map[string]string
		warning                         bool
		wantError                       string
		creates, probes                 int
	}{
		{name: "missing", createErr: createDenied, probeErr: missing, warning: true, creates: 1, probes: 1},
		{name: "visible existing", visible: true, probes: 1},
		{name: "legacy MyISAM base tables", visible: true, probes: 1, engines: map[string]string{"global_storage": "MyISAM", "player_storage": "MyISAM"}},
		{name: "MyISAM auxiliary", visible: true, probes: 1, engines: map[string]string{"otz_global_storage_text": "MyISAM"}, wantError: "verify otz_global_storage_text"},
		{name: "hidden existing", createErr: createDenied, creates: 1, probes: 1},
		{name: "hidden divergent", createErr: createDenied, divergent: true, wantError: "verify otz_global_storage_text", creates: 1, probes: 1},
		{name: "denied catalog", catalogErr: selectDenied, wantError: "inspect otz_global_storage_text catalog"},
		{name: "denied verification", createErr: createDenied, probeErr: selectDenied, wantError: "probe otz_global_storage_text", creates: 1, probes: 1},
		{name: "missing after successful create", probeErr: missing, wantError: "probe otz_global_storage_text", creates: 1, probes: 1},
		{name: "unrelated ddl error", createErr: &mysql.MySQLError{Number: 1005}, wantError: "create otz_global_storage_text", creates: 1},
		{name: "denied references", createErr: &mysql.MySQLError{Number: 1142, Message: "REFERENCES command denied to user 'test'@'example.invalid'"}, wantError: "create otz_global_storage_text", creates: 1},
		{name: "unusable player base", invalidBase: true, wantError: "player_storage value type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &storageCatalogFixture{Source: storageFixture(t), t: t, createErr: tc.createErr, catalogErr: tc.catalogErr,
				probeErr: tc.probeErr, visible: tc.visible, divergent: tc.divergent, invalidBase: tc.invalidBase, engines: tc.engines}
			for range 2 {
				d.creates, d.probes = 0, 0
				layout, warnings, err := PrepareStorage(d)
				if tc.wantError != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantError) || strings.Contains(err.Error(), "example.invalid") || len(warnings) != 0 {
						t.Fatalf("PrepareStorage errors = %v, warnings = %v", err, warnings)
					}
				} else {
					if err != nil || !layout.PlayerTextEnabled() || layout.GlobalTextEnabled() == tc.warning {
						t.Fatalf("PrepareStorage player text=%t global text=%t: %v", layout.PlayerTextEnabled(), layout.GlobalTextEnabled(), err)
					}
					if tc.warning && (len(warnings) != 1 || !errors.Is(warnings[0], createDenied) || strings.Contains(warnings[0].Error(), "example.invalid")) || !tc.warning && len(warnings) != 0 {
						t.Fatalf("PrepareStorage warnings = %v", warnings)
					}
				}
				if d.creates != tc.creates || d.probes != tc.probes {
					t.Fatalf("CREATE count = %d, SELECT probe count = %d", d.creates, d.probes)
				}
			}
		})
	}
}

type storageCatalogFixture struct {
	db.Source
	t                               *testing.T
	createErr, catalogErr, probeErr error
	visible, divergent, invalidBase bool
	creates, probes                 int
	engines                         map[string]string // per-table override; unlisted tables report InnoDB
}

func (d *storageCatalogFixture) Engine() db.Engine { return db.EngineMySQL }

func (d *storageCatalogFixture) Query(q string) error {
	d.t.Helper()
	d.creates++
	if !strings.HasPrefix(q, "CREATE TABLE IF NOT EXISTS `otz_global_storage_text` (`world_id` TINYINT UNSIGNED ") {
		d.t.Fatalf("unexpected DDL: %s", q)
	}
	return d.createErr
}

func (d *storageCatalogFixture) StoreQuery(q string, args ...any) (db.Result, error) {
	d.t.Helper()
	switch {
	case strings.HasPrefix(q, "SELECT column_type"):
		table, column := args[0], args[1]
		label := mysqlCatalogLabel(q, "column_type")
		if table == "global_storage" && column == "world_id" {
			return d.Source.StoreQuery("SELECT 'tinyint(2) unsigned zerofill' AS " + label)
		}
		if table == "global_storage" && column == "key" {
			return d.Source.StoreQuery("SELECT 'int(10) zerofill' AS " + label)
		}
		if table == "player_storage" && column == "key" {
			return d.Source.StoreQuery("SELECT 'varchar(255)' AS " + label)
		}
		if table == "player_storage" && column == "value" && d.invalidBase {
			return nil, nil
		}
		return d.Source.StoreQuery("SELECT type AS "+label+" FROM pragma_table_info(?) WHERE name = ?", args...)
	case strings.HasPrefix(q, "SELECT TABLE_NAME AS name, ENGINE AS engine"):
		rows := make([]string, len(args))
		var rowArgs []any
		for i, arg := range args {
			engine := "InnoDB"
			if override, ok := d.engines[arg.(string)]; ok {
				engine = override
			}
			rows[i] = "SELECT ? AS name, ? AS engine"
			rowArgs = append(rowArgs, arg, engine)
		}
		return d.Source.StoreQuery(strings.Join(rows, " UNION ALL "), rowArgs...)
	case strings.HasPrefix(q, "SELECT character_set_name"):
		return d.Source.StoreQuery("SELECT 'utf8mb4' AS " + mysqlCatalogLabel(q, "character_set_name") +
			", 'utf8mb4_bin' AS " + mysqlCatalogLabel(q, "collation_name"))
	case strings.HasPrefix(q, "SELECT table_type"):
		if d.visible {
			return d.Source.StoreQuery("SELECT 'BASE TABLE' AS table_type")
		}
		return nil, d.catalogErr
	case q == "SELECT 1 FROM `otz_global_storage_text` WHERE 1=0":
		d.probes++
		return nil, d.probeErr
	case q == "SELECT `world_id` AS owner, CAST(`key` AS BINARY) AS `key` FROM `otz_global_storage_text`":
		return nil, nil
	case strings.HasPrefix(q, "SELECT column_name AS name"):
		return d.Source.StoreQuery("SELECT 'world_id' AS name, 'tinyint unsigned' AS type, 1 AS required UNION ALL " +
			"SELECT 'key', 'varbinary(128)', 1 UNION ALL SELECT 'value', 'varchar(255)', 1")
	case strings.HasPrefix(q, "SELECT seq_in_index AS position"):
		if d.divergent {
			return d.Source.StoreQuery("SELECT 1 AS position, 'key' AS name")
		}
		return d.Source.StoreQuery("SELECT 1 AS position, 'world_id' AS name UNION ALL SELECT 2, 'key'")
	default:
		d.t.Fatalf("unexpected catalog query: %s", q)
		return nil, nil
	}
}

func mysqlCatalogLabel(query, column string) string {
	if strings.Contains(query, column+" AS "+column) {
		return column
	}
	return strings.ToUpper(column)
}

func TestStorageLegacyEngineConstructors(t *testing.T) {
	d := &storageCatalogFixture{Source: storageFixture(t), t: t, visible: true,
		engines: map[string]string{"global_storage": "MyISAM", "player_storage": "MyISAM"}}
	layout := detectStorageLayout(d)
	if layout.err() != nil {
		t.Fatalf("detectStorageLayout rejected MyISAM base tables: %v", layout.err())
	}
	s := New(d, Config{})
	if s.schema.playerKey.err != nil || s.schema.globalKey.err != nil {
		t.Fatalf("constructor rejected MyISAM base tables: %v, %v", s.schema.playerKey.err, s.schema.globalKey.err)
	}
}

// legacyEngineCases lists the base tables that may stay MyISAM on a legacy database.
var legacyEngineCases = []struct {
	name, table string
	player      bool // the table belongs to the player domain
}{
	{name: "global storage", table: "global_storage"},
	{name: "player storage", table: "player_storage", player: true},
}

// convertToMyISAM mirrors a legacy database. MariaDB refuses to convert a table
// that holds a foreign key (error 1217), so the player table first drops it.
func convertToMyISAM(t *testing.T, d db.DB, table string) {
	t.Helper()
	if table == "player_storage" {
		mustExec(t, d, "ALTER TABLE `player_storage` DROP FOREIGN KEY `player_storage_ibfk_1`")
	}
	mustExec(t, d, "ALTER TABLE `"+table+"` ENGINE=MyISAM")
}

func loadStorage(t *testing.T, s *store, name string) map[StorageKey]string {
	t.Helper()
	rec, ok := s.LoadPlayer(name, false)
	if !ok {
		t.Fatalf("LoadPlayer(%q) failed", name)
	}
	got := make(map[StorageKey]string, len(rec.Storage))
	for _, e := range rec.Storage {
		got[e.Key] = e.Value
	}
	return got
}

// A legacy MyISAM base table stays usable for numeric saves, while a world
// save that must write it is refused at validation.
func TestStorageLegacyMyISAMBase(t *testing.T) {
	for _, tc := range legacyEngineCases {
		t.Run(tc.name, func(t *testing.T) {
			d := worldSaveFixture(t, mysqlEnv)
			convertToMyISAM(t, d, tc.table)
			layout, warnings, err := PrepareStorage(d)
			if err != nil || len(warnings) != 0 || layout.err() != nil {
				t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
			}
			for _, prepared := range []bool{true, false} {
				// Each lap writes values no other lap writes, so a reload cannot pass on stale rows.
				tag := "bare"
				cfg := testConfig()
				if prepared {
					tag = "prepared"
					cfg.StorageLayout = &layout
				}
				s := New(d, cfg)
				if !tc.player {
					if !s.SaveGlobalStorage(map[StorageKey]string{"7": "numeric-" + tag}) {
						t.Fatalf("prepared=%t: numeric global save failed", prepared)
					}
					if got, ok := s.LoadGlobalStorage(); !ok || got["7"] != "numeric-"+tag {
						t.Fatalf("prepared=%t: global storage = %v, loaded = %t", prepared, got, ok)
					}
					continue
				}
				first, _ := s.LoadPlayer("Dono", false)
				second, _ := s.LoadPlayer("Visitante", false)
				first.Saving, first.Storage = true, []StorageEntry{{"7", "single-" + tag}}
				second.Saving, second.Storage = true, []StorageEntry{{"8", "unsaved-" + tag}}
				if !s.SavePlayer(&first, false, false) || loadStorage(t, s, "Dono")["7"] != "single-"+tag {
					t.Fatalf("prepared=%t: numeric player save failed", prepared)
				}
				if got := loadStorage(t, s, "Visitante")["8"]; got == "unsaved-"+tag {
					t.Fatalf("prepared=%t: single save wrote the other player", prepared)
				}
				first.Storage = []StorageEntry{{"7", "first-" + tag}}
				second.Storage = []StorageEntry{{"8", "second-" + tag}}
				if !s.SavePlayers(&first, &second) ||
					loadStorage(t, s, "Dono")["7"] != "first-"+tag || loadStorage(t, s, "Visitante")["8"] != "second-"+tag {
					t.Fatalf("prepared=%t: numeric player pair save failed", prepared)
				}
			}

			refused := worldSaveRecords(true)
			refused.GlobalsSaved = !tc.player
			got := NewWorldSaveWriter(d, Config{}).SaveWorld(t.Context(), refused)
			if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Attempts != 1 ||
				got.Err == nil || !strings.Contains(got.Err.Error(), tc.table) {
				t.Fatalf("batch writing %s = %+v", tc.table, got)
			}

			omitted := worldSaveRecords(true)
			omitted.ID, omitted.GlobalsSaved, omitted.GlobalStorage = 12, false, nil
			for i := range omitted.Players {
				omitted.Players[i].Saving, omitted.Players[i].RequireItemSave = false, false
			}
			if got := NewWorldSaveWriter(d, Config{}).SaveWorld(t.Context(), omitted); got.Outcome != WorldSaveCommitted {
				t.Fatalf("batch omitting %s = %+v", tc.table, got)
			}
		})
	}
}

// With a MyISAM base the auxiliary write cannot be rolled back with it, so a
// save that reconciles the auxiliary is refused before any base DML.
func TestStorageMyISAMBaseRefusesAuxiliaryWrite(t *testing.T) {
	for _, tc := range legacyEngineCases {
		t.Run(tc.name, func(t *testing.T) {
			d := worldSaveFixture(t, mysqlEnv)
			layout, warnings, err := PrepareStorage(d)
			if err != nil || len(warnings) != 0 || !layout.PlayerTextEnabled() || !layout.GlobalTextEnabled() {
				t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
			}
			cfg := testConfig()
			cfg.StorageLayout = &layout
			s := New(d, cfg)
			before := map[StorageKey]string{"1": "old", "literal": "old"}
			after := []StorageEntry{{"1", "new"}, {"literal", "new"}}
			save := func(s *store, entries []StorageEntry, name string) bool {
				if !tc.player {
					values := make(map[StorageKey]string, len(entries))
					for _, e := range entries {
						values[e.Key] = e.Value
					}
					return s.SaveGlobalStorage(values)
				}
				rec, _ := s.LoadPlayer(name, false)
				rec.Saving, rec.Storage = true, entries
				return s.SavePlayer(&rec, false, false)
			}
			load := func() map[StorageKey]string {
				if !tc.player {
					got, _ := s.LoadGlobalStorage()
					return got
				}
				return loadStorage(t, s, "Dono")
			}
			if !save(s, []StorageEntry{{"1", "old"}, {"literal", "old"}}, "Dono") || !maps.Equal(load(), before) {
				t.Fatalf("seed = %v", load())
			}
			convertToMyISAM(t, d, tc.table)
			if layout, warnings, err = PrepareStorage(d); err != nil || len(warnings) != 0 {
				t.Fatalf("PrepareStorage after ALTER = %+v, %v", warnings, err)
			}
			cfg.StorageLayout = &layout
			spy := dbtest.NewSpy(d)
			s = New(spy, cfg)
			spy.Reset()
			if save(s, after, "Dono") || !maps.Equal(load(), before) {
				t.Fatalf("reconciling save over MyISAM changed storage: %v", load())
			}
			for _, stmt := range spy.Statements() {
				if stmt.Kind == "exec" && strings.Contains(stmt.SQL, "_storage") {
					t.Fatalf("refused save wrote before failing: %s", stmt.SQL)
				}
			}
			if tc.player {
				// The first player is numeric-only, the second reconciles the auxiliary.
				spy.Reset()
				visitor := loadStorage(t, s, "Visitante")
				numericOnly, _ := s.LoadPlayer("Visitante", false)
				withText, _ := s.LoadPlayer("Dono", false)
				numericOnly.Saving, numericOnly.Storage = true, []StorageEntry{{"2", "pair"}}
				withText.Saving, withText.Storage = true, after
				if s.SavePlayers(&numericOnly, &withText) {
					t.Fatal("SavePlayers reconciling over MyISAM succeeded")
				}
				if got := loadStorage(t, s, "Visitante"); !maps.Equal(got, visitor) || !maps.Equal(load(), before) {
					t.Fatalf("refused pair changed storage: %v, %v", got, load())
				}
				for _, stmt := range spy.Statements() {
					if stmt.Kind == "begin" || stmt.Kind == "exec" && strings.Contains(stmt.SQL, "_storage") {
						t.Fatalf("refused pair opened a write: %s %s", stmt.Kind, stmt.SQL)
					}
				}
			}

			// An owner without auxiliary rows takes the numeric path and needs no engine query.
			other := cfg
			if !tc.player {
				other.WorldID = 1
			}
			spy.Reset()
			numeric := New(spy, other)
			spy.Reset()
			if !save(numeric, []StorageEntry{{"1", "new"}}, "Visitante") {
				t.Fatal("numeric save over MyISAM failed")
			}
			for _, stmt := range spy.Statements() {
				if strings.Contains(stmt.SQL, "information_schema") {
					t.Fatalf("numeric save read the catalog: %s", stmt.SQL)
				}
			}
		})
	}
}

func TestStorageSharedLayout(t *testing.T) {
	d := storageFixture(t)
	layout, warnings, err := PrepareStorage(d)
	if err != nil || len(warnings) != 0 || !layout.PlayerTextEnabled() || !layout.GlobalTextEnabled() {
		t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
	}
	cfg := Config{StorageLayout: &layout}
	spy := dbtest.NewSpy(d)
	network, world := NewSQLiteStores(spy, db.NewSession(d), cfg)
	for _, store := range []*store{New(spy, cfg), network, world} {
		if store.schema.playerKey != layout.player || store.schema.globalKey != layout.global {
			t.Fatal("store did not use the prepared layout")
		}
	}
	w := NewWorldSaveWriter(d, cfg).(*worldSaveWriter)
	if w.schema.playerKey != layout.player || w.schema.globalKey != layout.global || len(spy.Statements()) != 0 {
		t.Fatal("constructor did not reuse the prepared storage layout")
	}
}

func TestStorageNumericOnlySave(t *testing.T) {
	d := storageFixture(t)
	spy := dbtest.NewSpy(d)
	layout := detectStorageLayout(d)
	s := New(spy, Config{StorageLayout: &layout})
	rec, ok := s.LoadPlayer("Heroi", false)
	if !ok {
		t.Fatal("load player")
	}
	rec.Saving = true
	rec.Storage = []StorageEntry{{"1", "old"}}
	if !s.SavePlayer(&rec, false, false) || !s.SaveGlobalStorage(map[StorageKey]string{"1": "old"}) {
		t.Fatal("numeric save failed")
	}
	for _, stmt := range spy.Statements() {
		if stmt.InTx && stmt.Kind == "store" && strings.Contains(stmt.SQL, "_storage") {
			t.Fatalf("numeric save added a query: %s", stmt.SQL)
		}
	}
	spy.Reset()
	rec.Storage = []StorageEntry{{"1", "new"}, {"literal", "new"}}
	if s.SavePlayer(&rec, false, false) || s.SaveGlobalStorage(map[StorageKey]string{"1": "new", "literal": "new"}) {
		t.Fatal("numeric-only store accepted mixed keys")
	}
	for _, stmt := range spy.Statements() {
		if stmt.Kind == "exec" || stmt.Kind == "query" {
			t.Fatalf("rejected snapshot attempted a mutation: %s", stmt.SQL)
		}
	}
	if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, map[StorageKey]string{"1": "old"}) {
		t.Fatalf("global storage = %v, loaded = %t", got, ok)
	}
	if got, ok := s.LoadPlayer("Heroi", false); !ok || len(got.Storage) != 1 || got.Storage[0] != (StorageEntry{"1", "old"}) {
		t.Fatalf("player storage = %v, loaded = %t", got.Storage, ok)
	}
}

func TestStorageNativeTypes(t *testing.T) {
	for _, typ := range []string{"VARCHAR(255)", "CHAR(32)", "TEXT", "LONGTEXT"} {
		t.Run(typ, func(t *testing.T) {
			d := storageFixture(t)
			mustExec(t, d, "DROP TABLE global_storage")
			mustExec(t, d, "CREATE TABLE global_storage (world_id INTEGER NOT NULL, `key` "+typ+" NOT NULL, value TEXT NOT NULL, PRIMARY KEY (world_id, `key`))")
			layout, warnings, err := PrepareStorage(d)
			if err != nil || len(warnings) != 0 || !layout.GlobalTextEnabled() || d.TableExists("otz_global_storage_text") {
				t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
			}
			s := New(d, Config{StorageLayout: &layout})
			old := map[StorageKey]string{"1": "old", "key ": "literal"}
			if !s.SaveGlobalStorage(old) {
				t.Fatal("native storage rejected valid keys")
			}
			mustExec(t, d, "CREATE TRIGGER trim_storage AFTER INSERT ON global_storage WHEN NEW.`key` <> rtrim(NEW.`key`) "+
				"BEGIN UPDATE global_storage SET `key` = rtrim(NEW.`key`) WHERE world_id = NEW.world_id AND `key` = NEW.`key`; END")
			if s.SaveGlobalStorage(map[StorageKey]string{"1": "new", "new ": "literal"}) {
				t.Fatal("native storage accepted changed key bytes")
			}
			if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, old) {
				t.Fatalf("after rollback = %v, loaded = %t", got, ok)
			}
		})
	}
}

func TestStoragePlayerNumericOnlyMySQL(t *testing.T) {
	d := newMySQLFixture(t)
	addHeroPlayer(t, d)
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareStorage(d); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, "DROP TABLE `otz_player_storage_text`")
	restricted := openStorageRestrictedMySQL(t, d)

	for range 2 {
		layout, warnings, err := PrepareStorage(restricted)
		if err != nil || layout.PlayerTextEnabled() || !layout.GlobalTextEnabled() ||
			len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "create otz_player_storage_text") {
			t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
		}
		cfg := Config{StorageLayout: &layout}
		s := New(restricted, cfg)
		rec, ok := s.LoadPlayer("Heroi", false)
		if !ok {
			t.Fatal("load player")
		}
		rec.Saving = true
		numeric := []StorageEntry{{"1", "kept"}}
		rec.Storage = numeric
		if !s.SavePlayer(&rec, false, false) {
			t.Fatal("save numeric player storage")
		}
		w := NewWorldSaveWriter(restricted, cfg)
		globals := map[StorageKey]string{"literal": "saved"}
		batch := WorldSaveBatch{Players: []PlayerRecord{rec}, GlobalsSaved: true, GlobalStorage: globals}
		if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("save world with numeric player storage and textual globals: %+v", got)
		}
		rec.Storage = []StorageEntry{{"1", "changed"}, {"literal", "rejected"}}
		if s.SavePlayer(&rec, false, false) {
			t.Fatal("numeric-only player storage accepted a literal")
		}
		batch.Players[0] = rec
		batch.GlobalStorage = map[StorageKey]string{"literal": "changed"}
		if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSavePlayers ||
			got.Err == nil || !strings.Contains(got.Err.Error(), "player_storage") {
			t.Fatalf("world save accepted a player literal: %+v", got)
		}
		if loaded, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(loaded.Storage, numeric) {
			t.Fatalf("player after rollback = %v, loaded = %t", loaded.Storage, ok)
		}
		if loaded, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(loaded, globals) {
			t.Fatalf("global storage after rollback = %v, loaded = %t", loaded, ok)
		}
	}
}

func openStorageRestrictedMySQL(t *testing.T, d db.Source) db.ContextSource {
	t.Helper()
	result, err := d.StoreQuery("SELECT DATABASE() AS name")
	if err != nil || result == nil {
		t.Fatalf("read fixture database: %v", err)
	}
	opts := mysqlOptions(t)
	opts.Name = result.String("name")
	result.Close()
	opts.User = opts.Name
	opts.Pass = rand.Text() + "a0!"
	account := d.EscapeString(opts.User) + "@'%'"
	admin := db.SchemaDiagnostics(d)
	if err := admin.Query("CREATE USER " + account + " IDENTIFIED BY " + d.EscapeString(opts.Pass)); err != nil {
		t.Fatal(strings.ReplaceAll(err.Error(), opts.Pass, "[redacted]"))
	}
	t.Cleanup(func() {
		if err := admin.Query("DROP USER " + account); err != nil {
			t.Error(err)
		}
	})
	mustExec(t, d, "GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON `"+opts.Name+"`.* TO "+account)
	restricted, err := db.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restricted.Close() })
	return restricted
}

func TestStorageNativeTypesMySQL(t *testing.T) {
	for _, tc := range []struct {
		typ, index   string
		spaceRemoved bool
	}{
		{typ: "VARCHAR(255)"}, {typ: "CHAR(32)", spaceRemoved: true},
		{typ: "TINYTEXT", index: "(32)"}, {typ: "TEXT", index: "(32)"},
		{typ: "MEDIUMTEXT", index: "(32)"}, {typ: "LONGTEXT", index: "(32)"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			d := newMySQLFixture(t)
			mustExec(t, d, "DROP TABLE global_storage")
			mustExec(t, d, "CREATE TABLE global_storage (world_id TINYINT(2) ZEROFILL NOT NULL, `key` "+tc.typ+
				" CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL, value VARCHAR(255) NOT NULL, "+
				"UNIQUE KEY storage_key (world_id, `key`"+tc.index+")) ENGINE=InnoDB")
			mustExec(t, d, "ALTER TABLE `player_storage` MODIFY `key` INT(10) ZEROFILL NOT NULL")
			addHeroPlayer(t, d)
			for range 2 {
				layout, warnings, err := PrepareStorage(d)
				if err != nil || len(warnings) != 0 || !layout.PlayerTextEnabled() || !layout.GlobalTextEnabled() {
					t.Fatalf("PrepareStorage = %+v, %v, %v", layout, warnings, err)
				}
				s := New(d, Config{StorageLayout: &layout})
				rec, ok := s.LoadPlayer("Heroi", false)
				if !ok {
					t.Fatal("load player with ZEROFILL")
				}
				rec.Saving = true
				rec.Storage = []StorageEntry{{"1", "zero padded"}, {"4294967295", "unsigned limit"}, {"literal", "text"}}
				if !s.SavePlayer(&rec, false, false) {
					t.Fatal("save player with ZEROFILL")
				}
				if got, ok := s.LoadPlayer("Heroi", false); !ok || !slices.Equal(got.Storage, rec.Storage) {
					t.Fatalf("player storage = %v, loaded = %t", got.Storage, ok)
				}
				old := map[StorageKey]string{"1": "old", "quest": "kept"}
				if !s.SaveGlobalStorage(old) {
					t.Fatal("seed global storage")
				}
				if s.SaveGlobalStorage(map[StorageKey]string{"1": "changed", "Quest": "collision"}) {
					t.Fatal("collation collision was accepted")
				}
				withSpace := map[StorageKey]string{"1": "changed", "tail ": "literal"}
				if s.SaveGlobalStorage(withSpace) == tc.spaceRemoved {
					t.Fatal("unexpected result when saving a key with a trailing space")
				}
				want := withSpace
				if tc.spaceRemoved {
					want = old
				}
				if got, ok := s.LoadGlobalStorage(); !ok || !maps.Equal(got, want) {
					t.Fatalf("global storage = %v, loaded = %t, want %v", got, ok, want)
				}
			}
		})
	}
}

func TestStorageSaveQueryBudget(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		addHeroPlayer(t, d)
		spy := dbtest.NewSpy(d)
		s := New(spy, testConfig())
		rec, ok := s.LoadPlayer("Heroi", false)
		if !ok {
			t.Fatal("load player")
		}
		rec.Saving = true
		rec.Storage = []StorageEntry{{"1", "numeric"}}
		for _, tc := range []struct {
			name, table string
			save        func() bool
			want        int
		}{
			{"full", "otz_player_storage_text", func() bool { return s.SavePlayer(&rec, false, false) }, 1},
			{"shallow", "otz_player_storage_text", func() bool { return s.SavePlayer(&rec, false, true) }, 0},
			{"global", "otz_global_storage_text", func() bool { return s.SaveGlobalStorage(map[StorageKey]string{"1": "numeric"}) }, 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				spy.Reset()
				if !tc.save() {
					t.Fatal("save failed")
				}
				var count int
				for _, stmt := range spy.Statements() {
					if stmt.Kind == "store" && strings.Contains(stmt.SQL, "_storage") {
						if !stmt.InTx || !strings.Contains(stmt.SQL, "FROM `"+tc.table+"` WHERE ") ||
							strings.HasSuffix(stmt.SQL, " FOR UPDATE") {
							t.Fatalf("storage read = %+v", stmt)
						}
						count++
					}
				}
				if count != tc.want {
					t.Fatalf("storage reads = %d, want %d", count, tc.want)
				}
			})
		}
	})
}

func TestStorageRejectsInvalidSupplementalTable(t *testing.T) {
	d := storageFixture(t)
	mustExec(t, d, "CREATE TABLE otz_global_storage_text (world_id INTEGER NOT NULL, `key` BLOB NOT NULL, value VARCHAR(255) NOT NULL, PRIMARY KEY (`key`, world_id))")
	mustExec(t, d, "INSERT INTO global_storage (`key`, world_id, value) VALUES (1, 0, 'old')")
	s := New(d, Config{})
	if got, ok := s.LoadGlobalStorage(); ok || got != nil {
		t.Fatalf("invalid schema returned storage %v, loaded = %t", got, ok)
	}
	if s.SaveGlobalStorage(nil) || dbtest.Count(t, d, "SELECT count(*) AS n FROM global_storage") != 1 {
		t.Fatal("invalid schema allowed a numeric write")
	}
}

func storageFixture(t *testing.T) db.Handle {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "..", "schemas", "sqlite.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "storage.s3db")
	installer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = installer.ExecContext(t.Context(), string(schema))
	if err := errors.Join(err, installer.Close()); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(db.Options{Type: "sqlite", File: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	addHeroPlayer(t, d)
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, AccountID: 10, Name: "Other"})
	return d
}
