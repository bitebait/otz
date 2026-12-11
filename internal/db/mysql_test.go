// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// TFS3777_MYSQL_TEST enables these tests against a disposable server.
//
// TFS3777_MYSQL_TEST="user:password@host:port/database"
func mysqlOptions(t *testing.T) Options {
	t.Helper()
	spec := os.Getenv("TFS3777_MYSQL_TEST")
	if spec == "" {
		t.Skip("MySQL test requires a server configured through TFS3777_MYSQL_TEST")
	}
	at := strings.LastIndex(spec, "@")
	slash := strings.LastIndex(spec, "/")
	if at < 0 || slash < at {
		t.Fatalf("invalid TFS3777_MYSQL_TEST (expected user:password@host:port/database)")
	}
	cred, hostport, name := spec[:at], spec[at+1:slash], spec[slash+1:]
	user, pass, _ := strings.Cut(cred, ":")
	host, portS, _ := strings.Cut(hostport, ":")
	port := 3306
	if portS != "" {
		var err error
		if port, err = strconv.Atoi(portS); err != nil {
			t.Fatal(err)
		}
	}
	log, _ := newLogger()
	return Options{Type: "mysql", Host: host, Port: port, User: user, Pass: pass, Name: name,
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, Logger: log}
}

func newMySQL(t *testing.T) (Handle, string) {
	t.Helper()
	h, err := Open(mysqlOptions(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	table := fmt.Sprintf("tfs3777_test_%d", time.Now().UnixNano())
	if err := h.Query("CREATE TABLE `" + table + "` (`id` INT NOT NULL AUTO_INCREMENT, `v` VARCHAR(300) CHARACTER SET latin1 DEFAULT NULL, `b` BLOB, PRIMARY KEY (`id`)) ENGINE = InnoDB;"); err != nil {
		h.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = h.Query("DROP TABLE IF EXISTS `" + table + "`;")
		h.Close()
	})
	return h, table
}

// A zero config port selects the environment or library default before narrowing.
func TestMySQLDefaultPortEndpoint(t *testing.T) {
	for _, c := range []struct {
		env, want string
		present   bool
		explicit  int
	}{

		{"", "3306", false, 0}, {"", "0", true, 0}, {"  +0suffix", "0", true, 0},
		{"número inválido", "0", true, 0}, {" \t+3307suffix", "3307", true, 0},
		{"4294967296", "0", true, 0}, {"-1", "-1", true, 0},
		{"68843", "3307", true, 0}, {"0", "3308", true, 3308},

		{"", "3307", false, 68843}, {"4000", "3307", true, 68843}, {"4000", "4464", true, 70000},
		{"", "3306", false, 3306}, {"4000", "3306", true, 3306}, {"4000", "65535", true, 65535},

		{"4000", "0", true, 65536}, {"", "0", false, 65536}, {"4000", "0", true, 131072},
		{"4000", "65535", true, 2147483647},

		{"", "-1", false, -1}, {"4000", "-1", true, -1}, {"4000", "-2147483648", true, -2147483648},
	} {
		lookup := func(string) (string, bool) { return c.env, c.present }
		network, addr, err := mysqlEndpoint("127.0.0.1", c.explicit, lookup, nil)
		if err != nil || network != "tcp" || addr != "127.0.0.1:"+c.want {
			t.Errorf("sqlPort=%d MYSQL_TCP_PORT=%q (set=%t): endpoint = %q %q %v, want tcp 127.0.0.1:%s",
				c.explicit, c.env, c.present, network, addr, err, c.want)
		}
	}
}

// Exercise port narrowing against the real server, including a port that narrows
// to zero and an invalid negative service number.
func TestMySQLConnectWithExplicitPortNarrowing(t *testing.T) {
	opts := mysqlOptions(t)
	real := opts.Port
	if opts.Host != "127.0.0.1" || real <= 0 || real > 65535 {
		t.Skip("requires the fixture on 127.0.0.1 with a 16-bit port")
	}
	connects := func(port int) bool {
		o := opts
		o.Port = port
		h, err := Open(o)
		if err == nil {
			h.Close()
		}
		return err == nil
	}
	for _, env := range []string{strconv.Itoa(real), "1", "nenhuma"} {
		if env == "nenhuma" {
			t.Setenv("MYSQL_TCP_PORT", "")
			if err := os.Unsetenv("MYSQL_TCP_PORT"); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Setenv("MYSQL_TCP_PORT", env)
		}
		for _, port := range []int{real, real + 65536, real + 131072} {
			if !connects(port) {
				t.Errorf("MYSQL_TCP_PORT=%s sqlPort=%d should connect to port %d", env, port, real)
			}
		}
		for _, port := range []int{65536, 131072, -1, -real} {
			if connects(port) {
				t.Errorf("MYSQL_TCP_PORT=%s sqlPort=%d should not connect", env, port)
			}
		}
	}
}

func TestMySQLConnectWithDefaultPort(t *testing.T) {
	opts := mysqlOptions(t)
	if opts.Host != "127.0.0.1" || opts.Port != 3306 {
		t.Skip("requires the fixture on 127.0.0.1:3306")
	}
	t.Setenv("MYSQL_TCP_PORT", "")
	if err := os.Unsetenv("MYSQL_TCP_PORT"); err != nil {
		t.Fatal(err)
	}
	opts.Port = 0
	h, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	if n := count(t, h, "SELECT @@port AS `n`"); n != 3306 {
		t.Errorf("port = %d, want 3306", n)
	}
}

func TestMySQLConnectWithEnvPort(t *testing.T) {
	opts := mysqlOptions(t)
	if opts.Host != "127.0.0.1" {
		t.Skip("requires the fixture on loopback")
	}
	explicit := opts.Port
	opts.Port = 0
	for _, value := range []string{fmt.Sprintf(" \t+%dsuffix", explicit), fmt.Sprintf("%dextra", explicit)} {
		t.Setenv("MYSQL_TCP_PORT", value)
		h, err := Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		h.Close()
	}
	for _, value := range []string{"", "0", "sem dígitos"} {
		t.Setenv("MYSQL_TCP_PORT", value)
		if h, err := Open(opts); err == nil {
			h.Close()
			t.Fatalf("MYSQL_TCP_PORT=%q should attempt port zero", value)
		}
	}
	opts.Port = explicit
	h, err := Open(opts)
	if err != nil {
		t.Fatalf("the explicit port should take precedence: %v", err)
	}
	h.Close()
}

func TestMySQLBasics(t *testing.T) {
	h, tb := newMySQL(t)
	if h.Engine() != EngineMySQL || !h.MultiInsert() || h.StringComparer() != "= " || h.UpdateLimiter() != " LIMIT 1;" {
		t.Error("unexpected MySQL parameters")
	}
	if err := h.Query("INSERT INTO `" + tb + "` (`v`) VALUES ('a')"); err != nil || h.LastInsertID() != 1 {
		t.Errorf("Query: %v, id=%d", err, h.LastInsertID())
	}
	res, err := h.Exec("INSERT INTO `"+tb+"` (`v`) VALUES (?)", "x'; DROP TABLE "+tb+"; --")
	if err != nil || res.LastInsertID() != 2 || res.RowsAffected() != 1 {
		t.Fatalf("Exec: %v %v", res, err)
	}
	if r, err := h.StoreQuery("SELECT * FROM `" + tb + "` WHERE `id` = 99"); r != nil || err != nil {
		t.Errorf("query with no rows: %v %v", r, err)
	}
	r, _ := h.StoreQuery("SELECT `id`, `v` FROM `" + tb + "` ORDER BY `id`")
	n := 0
	for {
		n++
		if !r.Next() {
			break
		}
	}
	r.Close()
	if n != 2 {
		t.Errorf("row count = %d", n)
	}

	if err := h.Query("INSERT INTO `" + tb + "` (`v`) VALUES ('p'); INSERT INTO `" + tb + "` (`v`) VALUES ('q')"); err == nil {
		t.Error("stacked query should fail")
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
}

func TestMySQLResultNUL(t *testing.T) {
	raw := []byte("um\x00xx")
	r := &bufferedResult{
		name: "MySQLResult",
		cols: map[string]int{"s": 0},
		rows: [][]any{{raw}},
	}
	if got := r.String("s"); got != "um" {
		t.Errorf("String(s) = %q, want %q", got, "um")
	}
	if got := r.Blob("s"); !bytes.Equal(got, raw) {
		t.Errorf("Blob(s) = %q, want %q", got, raw)
	}
}

func TestMySQLStoreQueryArgs(t *testing.T) {
	h, table := newMySQL(t)
	testStoreQueryArgs(t, h, table)
}

func TestMySQLEscapeRoundTrip(t *testing.T) {
	h, tb := newMySQL(t)
	cases := []string{"abc", "a'b", `a"b`, `a\b`, "a\nb\rc", "a\x1ab", "x'; DROP TABLE t; --", "100%", "\xe3\xe9 latin1", `\'`, strings.Repeat(`\`, 20)}
	testEscapedStrings(t, h, tb, cases)
	testEscapedBlobs(t, h, tb, "b", 100, [][]byte{{0, 1, 2}, {1, 0, 3}, allByteValues()})
}

func TestMySQLTransactions(t *testing.T) {
	h, tb := newMySQL(t)
	scope := h.NewScope()
	tx, err := scope.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_ = tx.Query("INSERT INTO `" + tb + "` (`v`) VALUES ('a')")
	if n := count(t, tx, "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); n != 1 {
		t.Errorf("rows inside the transaction: %d", n)
	}

	rejected := make(chan error, 1)
	go func() { rejected <- scope.Query("SELECT 1") }()
	if err := <-rejected; !errors.Is(err, ErrTxScope) {
		t.Errorf("SQL in the root scope during the transaction: err = %v, want ErrTxScope", err)
	}

	if n := count(t, h.NewScope(), "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); n != 0 {
		t.Errorf("rows outside the transaction before Commit: %d", n)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); n != 0 {
		t.Errorf("rows after Rollback: %d", n)
	}
	func() {
		tx, _ := h.NewScope().Begin()
		defer tx.Rollback()
		_ = tx.Query("INSERT INTO `" + tb + "` (`v`) VALUES ('b')")
	}()
	tx, _ = h.NewScope().Begin()
	_, _ = tx.Exec("INSERT INTO `"+tb+"` (`v`) VALUES (?)", "c")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback()
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); n != 1 {
		t.Errorf("rows after Commit: %d", n)
	}
}

func TestMySQLInsertBatching(t *testing.T) {
	h, tb := newMySQL(t)
	ins := NewInsert(h)
	ins.SetQuery("INSERT INTO `" + tb + "` (`v`) VALUES ")
	const n = 400
	for i := 0; i < n; i++ {
		if err := ins.AddRow(h.EscapeString(strings.Repeat("z", 100))); err != nil {
			t.Fatal(err)
		}
	}
	if err := ins.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := count(t, h, "SELECT COUNT(*) AS `n` FROM `"+tb+"`"); got != n {
		t.Errorf("rows = %d, want %d", got, n)
	}
}

func TestMySQLManagerSchemaQueries(t *testing.T) {
	o := mysqlOptions(t)
	h, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	m := NewManager(h, ManagerConfig{SQLDB: o.Name}, o.Logger)
	if !m.IsDatabaseSetup() && m.TableExists("server_config") {
		t.Error("inconsistent row state")
	}
	if m.TableExists("tfs3777_tabela_que_nao_existe") || m.TriggerExists("tfs3777_trigger_que_nao_existe") {
		t.Error("unexpected existence check result")
	}
}

func TestMySQLConnectorEscapeMode(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"", `'a\'b\\c'`},
		{"STRICT_TRANS_TABLES", `'a\'b\\c'`},
		{"STRICT_TRANS_TABLES,NO_BACKSLASH_ESCAPES,NO_ENGINE_SUBSTITUTION", `'a''b\c'`},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			cfg := mysql.NewConfig()
			d := pinMySQLEscapeMode(cfg, tc.mode)
			if got, want := cfg.Params["sql_mode"], "'"+tc.mode+"'"; got != want {
				t.Errorf("connector sql_mode = %q, want %q", got, want)
			}
			const input = `a'b\c`
			if got := d.escapeString(input); got != tc.want {
				t.Errorf("escapeString = %q, want %q", got, tc.want)
			}
			if got := d.escapeBlob([]byte(input)); got != tc.want {
				t.Errorf("escapeBlob = %q, want %q", got, tc.want)
			}
		})
	}
}

// A script-issued SET must not reach the next statement through the pool.
func TestMySQLSessionStateDoesNotLeak(t *testing.T) {
	opts := mysqlOptions(t)
	opts.MaxConns = 1
	h, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	text := func(query, column string) string {
		t.Helper()
		r, err := h.StoreQuery(query)
		if err != nil || r == nil {
			t.Fatalf("%s: r=%v err=%v", query, r, err)
		}
		defer r.Close()
		return r.String(column)
	}
	const clientCharset = "SELECT @@SESSION.character_set_client AS `v`"
	const mode = "SELECT @@SESSION.sql_mode AS `v`"
	wantCharset, wantMode := text(clientCharset, "v"), text(mode, "v")

	for _, set := range []string{
		"SET SESSION sql_mode = 'NO_BACKSLASH_ESCAPES'",
		"/* x */ set names gbk",
		"SET NAMES sjis",
	} {
		if err := h.Query(set); err != nil {
			t.Fatalf("%s: %v", set, err)
		}
		if got := text(mode, "v"); got != wantMode {
			t.Errorf("after %q: sql_mode = %q, want %q", set, got, wantMode)
		}
		if got := text(clientCharset, "v"); got != wantCharset {
			t.Errorf("after %q: character_set_client = %q, want %q", set, got, wantCharset)
		}
		if got := text("SELECT "+h.EscapeString("a'b")+" AS `v`", "v"); got != "a'b" {
			t.Errorf("after %q: escaped literal reads %q, want a'b", set, got)
		}
	}
}
