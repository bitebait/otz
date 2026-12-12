// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// TFS3777_MYSQL_TEST also runs the suite against a disposable MySQL or MariaDB server.
//
// TFS3777_MYSQL_TEST="user:password@host:port/database"
//
// Each test creates and drops its own database using the supplied connection.
const mysqlEnvVar = "TFS3777_MYSQL_TEST"

type envFunc func(t *testing.T, mod ...func(*Config)) (*store, db.Source)

func forBackends(t *testing.T, body func(t *testing.T, env envFunc)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { body(t, env) })
	t.Run("mysql", func(t *testing.T) { body(t, mysqlEnv) })
}

func mysqlEnv(t *testing.T, mod ...func(*Config)) (*store, db.Source) {
	t.Helper()
	d := newMySQLFixture(t)
	cfg := testConfig()
	for _, m := range mod {
		m(&cfg)
	}
	return New(d, cfg), d
}

func mysqlOptions(t *testing.T) db.Options {
	t.Helper()
	spec := os.Getenv(mysqlEnvVar)
	if spec == "" {
		t.Skip(mysqlEnvVar + " is unset; a disposable MySQL or MariaDB server is required")
	}
	at, slash := strings.LastIndex(spec, "@"), strings.LastIndex(spec, "/")
	if at < 0 || slash < at {
		t.Fatalf("%s invalid; use user:password@host:port/database", mysqlEnvVar)
	}
	user, pass, _ := strings.Cut(spec[:at], ":")
	host, portS, _ := strings.Cut(spec[at+1:slash], ":")
	port := 3306
	if portS != "" {
		var err error
		if port, err = strconv.Atoi(portS); err != nil {
			t.Fatal(err)
		}
	}
	return db.Options{Type: "mysql", Host: host, Port: port, User: user, Pass: pass,
		ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second}
}

// newMySQLFixture imports the unmodified mysql.sql into a fresh database.
func newMySQLFixture(t *testing.T) db.Source {
	t.Helper()
	return newMySQLFixtureWithCollation(t, "")
}

func newMySQLFixtureWithCollation(t *testing.T, collation string) db.Source {
	t.Helper()
	o := mysqlOptions(t)
	raw, err := os.ReadFile(strings.Replace(dbtestSchemaPath(), "sqlite.sql", "mysql.sql", 1))
	if err != nil {
		t.Skipf("schemas/mysql.unavailable sql (reference/ stays outside of the Git): %v", err)
	}
	admin, err := db.Open(o)
	if err != nil {
		t.Fatalf("mysql admin: %v", err)
	}
	name := fmt.Sprintf("tfs3777_m3_%d", time.Now().UnixNano())
	if err := admin.Query("CREATE DATABASE `" + name + "`"); err != nil {
		admin.Close()
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	t.Cleanup(func() {
		_ = admin.Query("DROP DATABASE IF EXISTS `" + name + "`")
		admin.Close()
	})
	o.Name = name
	o.Collation = collation
	h, err := db.Open(o)
	if err != nil {
		t.Fatalf("mysql: %v", err)
	}
	t.Cleanup(func() { h.Close() })
	for _, stmt := range splitMySQLSchema(string(raw)) {
		if err := h.Query(stmt); err != nil {
			t.Fatalf("schemas/mysql.sql (%.70q): %v", stmt, err)
		}
	}
	return h
}

// splitMySQLSchema respects DELIMITER blocks for trigger bodies.
func splitMySQLSchema(s string) []string {
	var out, cur []string
	delim := ";"
	for _, line := range strings.Split(s, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(trim), "DELIMITER ") {
			delim = strings.TrimSpace(trim[len("DELIMITER "):])
			continue
		}
		if len(cur) == 0 && trim == "" {
			continue
		}
		if strings.HasSuffix(trim, delim) {
			cur = append(cur, strings.TrimSuffix(strings.TrimRight(line, " \t\r"), delim))
			out = append(out, strings.Join(cur, "\n"))
			cur = nil
			continue
		}
		cur = append(cur, line)
	}
	return out
}

// SQLite RAISE(ABORT) and MySQL SIGNAL abort the statement only.
func failTrigger(t *testing.T, d db.DB, name, event, table, cond string) {
	t.Helper()
	if d.Engine() == db.EngineMySQL {
		when := "TRUE"
		if cond != "" {
			when = cond
		}
		mustExec(t, d, "CREATE TRIGGER `"+name+"` BEFORE "+event+" ON `"+table+"` FOR EACH ROW BEGIN IF "+when+" THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'test failure'; END IF; END")
		return
	}
	w := ""
	if cond != "" {
		w = " WHEN " + cond
	}
	mustExec(t, d, "CREATE TRIGGER `"+name+"` BEFORE "+event+" ON `"+table+"`"+w+" BEGIN SELECT RAISE(ABORT, 'test failure'); END;")
}

func rows(t *testing.T, d db.DB, q string, cols ...string) []string {
	t.Helper()
	return readRows(t, d, q, true, cols...)
}

func rowsOf(t *testing.T, d db.DB, q string, cols ...string) []string {
	t.Helper()
	return readRows(t, d, q, false, cols...)
}

func readRows(t *testing.T, d db.DB, q string, includeColumnNames bool, cols ...string) []string {
	t.Helper()
	r, err := d.StoreQuery(q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	if r == nil {
		return nil
	}
	var out []string
	for {
		parts := make([]string, len(cols))
		for i, c := range cols {
			parts[i] = r.String(c)
			if includeColumnNames {
				parts[i] = c + "=" + parts[i]
			}
		}
		out = append(out, strings.Join(parts, "|"))
		if !r.Next() {
			break
		}
	}
	r.Close()
	return out
}

func wantRows(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
		t.Errorf("%s:\n got %q\nwant %q", label, got, want)
	}
}

func holderWith(t *testing.T, bools map[config.BoolKey]bool, nums map[config.NumberKey]int32) *config.Holder {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return config.NewHolder(withKeys(t, c, bools, nums))
}

func withKeys(t *testing.T, c *config.Config, bools map[config.BoolKey]bool, nums map[config.NumberKey]int32) *config.Config {
	t.Helper()
	var err error
	for k, v := range bools {
		if c, err = c.WithBool(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range nums {
		if c, err = c.WithNumber(k, v); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestManagerUsesToolsEncrypt(t *testing.T) {
	for _, typ := range []enums.Encryption{enums.ENCRYPTION_MD5, enums.ENCRYPTION_SHA1, enums.ENCRYPTION_SHA256, enums.ENCRYPTION_SHA512} {
		d := dbtest.New(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 2, Name: "a2", Password: "Second Password"})
		dbtest.AddAccount(t, d, dbtest.Account{ID: 3, Name: "a3", Password: "different"})
		enc := func(s string, tp int32, upper bool) string { return tools.Encrypt(s, enums.Encryption(tp), upper) }
		plain := db.NewManager(d, db.ManagerConfig{Encryption: int32(enums.ENCRYPTION_PLAIN), Encrypt: enc}, nil)
		plain.CheckEncryption()
		m := db.NewManager(d, db.ManagerConfig{Encryption: int32(typ), Encrypt: enc}, nil)
		m.CheckEncryption()

		s := New(d, testConfig())
		for _, c := range []struct {
			id uint32
			pw string
		}{{2, "Second Password"}, {3, "different"}} {
			hash, ok := s.GetPassword(c.id, "")
			if !ok || hash == c.pw {
				t.Fatalf("type %d: account %d without hash (%q)", typ, c.id, hash)
			}
			if !tools.EncryptTest(c.pw, hash, typ) {
				t.Errorf("type %d: the login does not accept the correct password of the account %d", typ, c.id)
			}
			if tools.EncryptTest(c.pw+"x", hash, typ) {
				t.Errorf("type %d: the login accepted password wrong", typ)
			}
		}
	}
}

func useBinaryPlayerNameCollation(t *testing.T, d db.DB) {
	t.Helper()
	if d.Engine() == db.EngineMySQL {
		mustExec(t, d, "ALTER TABLE `players` MODIFY `name` VARCHAR(255) CHARACTER SET latin1 COLLATE latin1_bin NOT NULL")
	}
}

func mustExec(t *testing.T, d db.DB, q string, args ...any) {
	t.Helper()
	if _, err := d.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func firstDiff(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for k := 0; k < len(la) && k < len(lb); k++ {
		if la[k] != lb[k] {
			return "antes:  " + la[k] + "\ndepois: " + lb[k]
		}
	}
	return "tamanhos diferentes"
}

func dbtestSchemaPath() string { return dbtest.SchemaPath() }

type fakeGroups struct{ flags, custom map[int32]uint64 }

func (g fakeGroups) HasFlag(id int32, f enums.PlayerFlags) bool {
	return g.flags[id]&(1<<uint(f)) != 0
}

func (g fakeGroups) HasCustomFlag(id int32, f enums.PlayerCustomFlags) bool {
	return g.custom[id]&(1<<uint(f)) != 0
}

var testNow = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

func testConfig() Config {
	return Config{
		WorldID: 0, StoreDirection: true, UseBlackSkull: true, Blessings: true, IngameGuildManagement: true,
		BlackSkullDeathHealth: 40, BlackSkullDeathMana: 0,
		Groups: fakeGroups{
			flags:  map[int32]uint64{1: 0, 3: 1 << uint(enums.PlayerFlag_CannotBeBanned)},
			custom: map[int32]uint64{3: 1 << uint(enums.PlayerCustomFlag_CanLoginMultipleCharacters)},
		},
		Clock: func() time.Time { return testNow },
	}
}

func env(t *testing.T, mod ...func(*Config)) (*store, db.Source) {
	t.Helper()
	d := dbtest.New(t)
	cfg := testConfig()
	for _, m := range mod {
		m(&cfg)
	}
	return New(d, cfg), d
}
