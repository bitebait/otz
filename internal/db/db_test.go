// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newLogger() (*slog.Logger, *logBuf) {
	lb := &logBuf{}
	return slog.New(slog.NewTextHandler(lb, &slog.HandlerOptions{Level: slog.LevelDebug})), lb
}

const schemaDir = "../../reference/3777/schemas"

func newSQLite(t *testing.T, schema bool) (Handle, *logBuf, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "test.s3db")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log, lb := newLogger()
	h, err := Open(Options{Type: "sqlite", File: file, Logger: log})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { h.Close() })
	if schema {
		loadSchema(t, h)
	}
	return h, lb, file
}

func loadSchema(t *testing.T, d DB) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(schemaDir, "sqlite.sql"))
	if err != nil {
		t.Skipf("schemas/sqlite.sql is unavailable (reference/ is outside Git): %v", err)
	}
	rest := string(raw)
	n := 0
	for {
		start, end, ok := sqliteStatementBounds(rest)
		if !ok {
			break
		}
		stmt := rest[start:end]
		if err := d.Query(stmt); err != nil {

			if strings.HasPrefix(strings.TrimSpace(stmt), `INSERT INTO "players" VALUES (1, 'Account Manager'`) {
				t.Logf("schemas/sqlite.sql: Account Manager INSERT rejected (missing comma): %v", err)
			} else {
				t.Fatalf("schema statement %d (%.60q): %v", n, stmt, err)
			}
		}
		n++
		rest = rest[end:]
	}
}

func count(t *testing.T, d DB, q string) int64 {
	t.Helper()
	r, err := d.StoreQuery(q)
	if err != nil || r == nil {
		t.Fatalf("%s: r=%v err=%v", q, r, err)
	}
	defer r.Close()
	return r.Int("n")
}

func TestSQLiteSchemaFromOriginal(t *testing.T) {
	h, _, _ := newSQLite(t, true)

	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `sqlite_master` WHERE `type` = 'table' AND `name` NOT LIKE 'sqlite_%'"); n != 31 {
		t.Errorf("tables = %d, want 31", n)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `sqlite_master` WHERE `type` = 'trigger'"); n != 37 {
		t.Errorf("triggers = %d, want 37", n)
	}
	log, lb := newLogger()
	m := NewManager(h, ManagerConfig{}, log)

	if v := m.GetDatabaseVersion(); v != 26 {
		t.Errorf("GetDatabaseVersion = %d, want 26", v)
	}
	if v := m.UpdateDatabase(); v != 0 {
		t.Errorf("UpdateDatabase = %d, want 0", v)
	}
	if v := m.GetDatabaseVersion(); v != 26 {
		t.Errorf("version changed to %d", v)
	}
	m.CheckTriggers()
	if strings.Contains(lb.String(), "does not exist") {
		t.Errorf("CheckTriggers reported a missing trigger in a complete schema:\n%s", lb.String())
	}
	if strings.Contains(lb.String(), "level=ERROR") {
		t.Errorf("unexpected errors in the log:\n%s", lb.String())
	}
}

func TestSQLiteOpenMissingFileDoesNotCreate(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nao-existe.s3db")
	if _, err := Open(Options{Type: "sqlite", File: file}); err == nil {
		t.Fatal("Open should fail for a missing file")
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("Open created the database file")
	}
	if _, err := Open(Options{Type: "oracle"}); err == nil {
		t.Fatal("unknown sqlType should fail")
	}
}

func TestSQLiteTransactionCommitRollback(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	if err := h.Query("CREATE TABLE `t` (`id` INTEGER PRIMARY KEY, `v` VARCHAR(20) NOT NULL)"); err != nil {
		t.Fatal(err)
	}

	tx, err := h.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO `t` (`v`) VALUES (?)", "a"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, tx, "SELECT COUNT(*) AS `n` FROM `t`"); n != 1 {
		t.Errorf("transaction sees %d rows after its own write, want 1", n)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 0 {
		t.Errorf("rows after Rollback = %d, want 0", n)
	}
	if err := tx.Rollback(); err != nil {
		t.Errorf("repeated Rollback should be a no-op: %v", err)
	}

	func() {
		tx, _ := h.NewScope().Begin()
		defer tx.Rollback()
		_ = tx.Query("INSERT INTO `t` (`v`) VALUES ('b')")
	}()
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 0 {
		t.Errorf("rows without Commit = %d, want 0", n)
	}

	tx, _ = h.NewScope().Begin()
	_ = tx.Query("INSERT INTO `t` (`v`) VALUES ('c')")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Errorf("Rollback after Commit failed: %v", err)
	}
	if err := tx.Commit(); err == nil {
		t.Error("second Commit should return an error")
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 1 {
		t.Errorf("rows after Commit = %d, want 1", n)
	}

	// A NOT NULL failure rolls back the whole transaction.
	tx, _ = h.NewScope().Begin()
	_ = tx.Query("INSERT INTO `t` (`v`) VALUES ('d')")
	if err := tx.Query("INSERT INTO `t` (`v`) VALUES (NULL)"); err == nil {
		t.Error("NOT NULL constraint should reject the write")
	}
	_ = tx.Rollback()
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 1 {
		t.Errorf("rows after failure = %d, want 1", n)
	}
	if _, err := tx.Begin(); err == nil {
		t.Error("transaction should reject a nested Begin")
	}
}

func TestSQLiteEscapeStringRoundTrip(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`id` INTEGER PRIMARY KEY, `v` TEXT)")
	cases := []string{
		"abc", "a'b", "a'", "'", "''", "'''", "'a'", "it's", `a"b`, "a`b", `back\slash`,
		"x'; DROP TABLE t; --", "100%", "a_b", "; DELETE FROM t", "çãõ UTF-8 ✓", "\xe3\xe9 latin1",
		"--", "/* c */", "linha\nnova\r\n", strings.Repeat("'", 50), strings.Repeat("a'", 300),
	}
	testEscapedStrings(t, h, "t", cases)
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != int64(len(cases)) {
		t.Errorf("row count = %d, want %d after escaping SQL-like values (possible SQL injection)", n, len(cases))
	}
}

func TestSQLiteEscapeStringText(t *testing.T) {
	var d sqliteDialect
	cases := []struct{ in, want string }{
		{"", "''"},
		{"abc", "'abc'"},
		{"a'b", "'a''b'"},

		{"a'", "'a'''"},
		{"'", "''''"},
		{"a%b_c", "'a%b_c'"},
		{`x\y`, `'x\y'`},
		{"ab\x00cd", "'ab'"},
		{"\x00", "''"},
	}
	for _, c := range cases {
		if got := d.escapeString(c.in); got != c.want {
			t.Errorf("escapeString(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSQLiteEscapeBlobRoundTrip(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `b` (`id` INTEGER PRIMARY KEY, `d` BLOB)")
	if got := h.EscapeBlob([]byte{0x00, 0xAB, 0x7f}); got != "x'00ab7f'" {
		t.Errorf("EscapeBlob = %q", got)
	}
	if got := h.EscapeBlob(nil); got != "x''" {
		t.Errorf("EscapeBlob(nil) = %q", got)
	}
	testEscapedBlobs(t, h, "b", "d", 1, [][]byte{
		nil, {}, {0}, {0, 1, 2}, {1, 0, 3}, allByteValues(), bytes.Repeat([]byte{0x27}, 40),
	})
}

func testEscapedStrings(t *testing.T, h Handle, table string, cases []string) {
	t.Helper()
	for i, want := range cases {
		id := i + 1
		insert := fmt.Sprintf("INSERT INTO `%s` (`id`, `v`) VALUES (%d, %s)", table, id, h.EscapeString(want))
		if err := h.Query(insert); err != nil {
			t.Errorf("insert %q: %v", want, err)
			continue
		}
		r, err := h.StoreQuery(fmt.Sprintf("SELECT `v` FROM `%s` WHERE `id` = %d", table, id))
		if err != nil || r == nil {
			t.Errorf("no row for %q: %v", want, err)
			continue
		}
		if got := r.String("v"); got != want {
			t.Errorf("text round trip: got %q, want %q", got, want)
		}
		r.Close()
	}
}

func testEscapedBlobs(t *testing.T, h Handle, table, column string, firstID int, cases [][]byte) {
	t.Helper()
	for i, want := range cases {
		id := firstID + i
		insert := fmt.Sprintf("INSERT INTO `%s` (`id`, `%s`) VALUES (%d, %s)", table, column, id, h.EscapeBlob(want))
		if err := h.Query(insert); err != nil {
			t.Fatal(err)
		}
		r, err := h.StoreQuery(fmt.Sprintf("SELECT `%s` FROM `%s` WHERE `id` = %d", column, table, id))
		if err != nil || r == nil {
			t.Fatalf("no row for blob %d: %v", id, err)
		}
		if got := r.Blob(column); !bytes.Equal(got, want) {
			t.Errorf("blob %d: got %x, want %x", id, got, want)
		}
		r.Close()
	}
}

func allByteValues() []byte {
	values := make([]byte, 256)
	for i := range values {
		values[i] = byte(i)
	}
	return values
}

func TestSQLiteStoreQueryArgs(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	if err := h.Query("CREATE TABLE test_params (id INTEGER PRIMARY KEY, v TEXT, b BLOB)"); err != nil {
		t.Fatal(err)
	}
	testStoreQueryArgs(t, h, "test_params")
}

func testStoreQueryArgs(t *testing.T, d Source, table string) {
	t.Helper()
	const prefix = "D'Ouro; --"
	const name = prefix + "\x00resto"
	payload := []byte{0, 0xff, 0x27, 0, 0x5c}
	insert := "INSERT INTO " + table + " (id, v, b) VALUES (?, ?, ?)"
	query := "SELECT id, v, b FROM " + table + " WHERE v = ? AND b = ? AND id = ?"
	check := func(d DB, id int, wantRow bool) {
		t.Helper()
		r, err := d.StoreQuery(query, name, payload, id)
		if err != nil {
			t.Fatal(err)
		}
		if r != nil {
			defer r.Close()
		}
		if !wantRow {
			if r != nil {
				t.Fatalf("unexpected row %d", id)
			}
			return
		}
		if r == nil || r.Int("id") != int64(id) || string(r.Blob("v")) != name {
			t.Fatalf("StoreQuery did not find row %d with the integer value", id)
		}
		if got := r.String("v"); got != prefix {
			t.Errorf("String(v) = %q, want %q", got, prefix)
		}
		if got := r.String("b"); got != "" {
			t.Errorf("String(b) with leading NUL = %q, want empty", got)
		}
		if got := r.Blob("b"); !bytes.Equal(got, payload) {
			t.Errorf("Blob(b) after String(b) = %x, want %x", got, payload)
		}
	}

	if _, err := d.Exec(insert, 1, name, payload); err != nil {
		t.Fatal(err)
	}
	check(d, 1, true)
	scope := d.NewScope()
	check(scope, 1, true)
	tx, err := scope.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(insert, 2, name, payload); err != nil {
		t.Fatal(err)
	}
	check(tx, 2, true)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	check(d, 2, false)
}

func TestSQLiteResultRealMatchesCast(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	const query = `SELECT v, CAST(v AS TEXT) AS text, CAST(v AS BLOB) AS blob,
		CAST(v AS INTEGER) AS integer FROM (SELECT ? AS v)`
	for _, v := range []float64{
		1e-5, -1e-5, 1e15, 1.0, -2.75, math.Copysign(0, -1),
		1.0000000000000002, 9007199254740991, math.SmallestNonzeroFloat64,
		math.MaxFloat64, math.Inf(1), math.Inf(-1),
	} {
		r, err := h.StoreQuery(query, v)
		if err != nil || r == nil {
			t.Fatalf("REAL %g: result=%v err=%v", v, r, err)
		}
		if got, want := r.String("v"), r.String("text"); got != want {
			t.Errorf("String(%g) = %q, want %q", v, got, want)
		}
		if got, want := r.Blob("v"), r.Blob("blob"); !bytes.Equal(got, want) {
			t.Errorf("Blob(%g) = %q, want %q", v, got, want)
		}
		if got, want := r.Int("v"), r.Int("integer"); got != want {
			t.Errorf("Int(%g) = %d, want %d", v, got, want)
		}
		r.Close()
	}
}

func TestSQLiteResultSemantics(t *testing.T) {
	h, lb, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`id` INTEGER, `s` VARCHAR(20), `b` BLOB, `x` INTEGER)")
	_ = h.Query("INSERT INTO `t` VALUES (1, CAST(x'756d007878' AS TEXT), x'010002', NULL), (2, '2abc', NULL, 7), (3, NULL, x'', 9223372036854775807)")

	if r, err := h.StoreQuery("SELECT * FROM `t` WHERE `id` = 99"); r != nil || err != nil {
		t.Errorf("query with no rows: r=%v err=%v", r, err)
	}

	r, err := h.StoreQuery("SELECT * FROM `t` ORDER BY `id`")
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	var ids []int64
	for {
		ids = append(ids, r.Int("id"))
		switch r.Int("id") {
		case 1:
			if got := r.String("s"); got != "um" {
				t.Errorf("String(s) = %q, want %q", got, "um")
			}
			if !bytes.Equal(r.Blob("b"), []byte{1, 0, 2}) || !bytes.Equal(r.Blob("s"), []byte("um\x00xx")) || r.Int("x") != 0 {
				t.Error("getDataStream or getDataLong changed the first row")
			}
		case 2:
			if r.Int("s") != 2 {
				t.Errorf("Int(\"2abc\") = %d", r.Int("s"))
			}
			if r.Blob("b") != nil || r.Int("x") != 7 {
				t.Errorf("unexpected second row")
			}
		case 3:
			if r.String("s") != "" || len(r.Blob("b")) != 0 || r.Int("x") != 9223372036854775807 {
				t.Errorf("unexpected third row")
			}
		}
		if !r.Next() {
			break
		}
	}
	if fmt.Sprint(ids) != "[1 2 3]" {
		t.Errorf("ids = %v", ids)
	}
	if r.Next() {
		t.Error("Next advanced past the last row")
	}

	_ = r.Int("nada")
	_ = r.String("nada")
	_ = r.Blob("nada")
	r.Close()
	r.Close()
	out := lb.String()
	for _, want := range []string{"Error during getDataLong(nada).", "Error during getDataString(nada).", "Error during getDataStream(nada).",
		"[Critical - SQLiteResult::free] Trying to free already freed result!!!"} {
		if !strings.Contains(out, want) {
			t.Errorf("log is missing %q:\n%s", want, out)
		}
	}

	if r, err := h.StoreQuery("SELEKT 1"); r != nil || err == nil {
		t.Errorf("syntax error: r=%v err=%v", r, err)
	}
	if err := h.Query("INSERT INTO `nao_existe` VALUES (1)"); err == nil {
		t.Error("query on a missing table should fail")
	}
	if !strings.Contains(lb.String(), "OTSYS_SQLITE3_PREPARE(): SQLITE ERROR:") {
		t.Errorf("log is missing the prepare error:\n%s", lb.String())
	}
	if err := h.Query(""); err == nil {
		t.Error("empty statement should fail (stmt is NULL)")
	}
}

func TestBufferedResultOwnsRows(t *testing.T) {
	check := func(t *testing.T, h Handle) {
		t.Helper()
		for _, extra := range []string{"", strings.Repeat(", 0", 13)} {
			q := "SELECT 1 AS ord, 100 AS duplicated, X'310078' AS payload, 7 AS duplicated" + extra +
				" UNION ALL SELECT 2, 200, X'320079', 8" + extra + " ORDER BY ord"
			r, err := h.StoreQuery(q)
			if err != nil || r == nil {
				t.Fatal(r, err)
			}
			defer r.Close()

			other, err := h.StoreQuery("SELECT 99")
			if err != nil || other == nil {
				t.Fatal(other, err)
			}
			other.Close()
			if r.Int("duplicated") != 7 || r.Int("payload") != 1 || r.String("payload") != "1" {
				t.Fatal("first row or duplicate column changed")
			}
			b := r.Blob("payload")
			if !bytes.Equal(b, []byte{'1', 0, 'x'}) {
				t.Fatalf("first-row blob = %q", b)
			}
			b[0] = 'Z'
			if r.String("payload") != "1" || !r.Next() || r.Int("duplicated") != 8 ||
				!bytes.Equal(r.Blob("payload"), []byte{'2', 0, 'y'}) || r.Next() {
				t.Fatal("blob, row advancement, or second-row values changed")
			}
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		h, _, _ := newSQLite(t, false)
		check(t, h)
	})
	t.Run("mysql", func(t *testing.T) {
		h, err := Open(mysqlOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.Close() })
		check(t, h)
	})
}

func TestSQLiteOnlyFirstStatementRuns(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`v` INTEGER)")

	if err := h.Query("INSERT INTO `t` VALUES (1); INSERT INTO `t` VALUES (2); DROP TABLE `t`;"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 1 {
		t.Errorf("row count = %d, want 1 from the first statement only", n)
	}

	if err := h.Query(";; INSERT INTO `t` VALUES (5)"); err != nil {
		t.Fatal(err)
	}

	if _, err := h.Exec("INSERT INTO `t` VALUES (?); DROP TABLE `t`", 6); err != nil {
		t.Fatal(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 3 {
		t.Errorf("rows = %d, want 3", n)
	}
}

func TestSQLiteBacktickConversion(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `my table` (`my col` TEXT)")

	if err := h.Query("INSERT INTO `my table` (`my col`) VALUES ('a`b')"); err != nil {
		t.Fatal(err)
	}
	r, _ := h.StoreQuery("SELECT `my col` FROM `my table`")
	if r.String("my col") != "a`b" {
		t.Errorf("got %q", r.String("my col"))
	}
	r.Close()
}

func TestSQLiteExecAndLastInsertID(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`id` INTEGER PRIMARY KEY, `v` TEXT)")
	evil := "x'); DROP TABLE t; --"
	res, err := h.Exec("INSERT INTO `t` (`v`) VALUES (?)", evil)
	if err != nil {
		t.Fatal(err)
	}
	if res.LastInsertID() != 1 || res.RowsAffected() != 1 {
		t.Errorf("id=%d rows=%d", res.LastInsertID(), res.RowsAffected())
	}
	if h.LastInsertID() != 0 {
		t.Errorf("Exec changed the DB LastInsertID, which only Query should update: %d", h.LastInsertID())
	}
	_ = h.Query("INSERT INTO `t` (`v`) VALUES ('b')")
	if h.LastInsertID() != 2 {
		t.Errorf("LastInsertID after Query = %d, want 2 as exposed by Lua db.lastInsertId", h.LastInsertID())
	}
	r, _ := h.StoreQuery("SELECT `v` FROM `t` WHERE `id` = 1")
	if r.String("v") != evil {
		t.Errorf("value = %q", r.String("v"))
	}
	r.Close()
	res, _ = h.Exec("UPDATE `t` SET `v` = ? WHERE `id` > ?", "z", 0)
	if res.RowsAffected() != 2 {
		t.Errorf("RowsAffected = %d", res.RowsAffected())
	}
}

func TestSQLiteConcurrentUse(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`id` INTEGER PRIMARY KEY, `g` INTEGER, `v` INTEGER)")
	const goroutines, per = 8, 40
	var wg sync.WaitGroup
	errs := make(chan error, goroutines*per*2)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if i%10 == 0 {
					tx, err := h.NewScope().Begin()
					if err != nil {
						errs <- err
						return
					}
					if _, err := tx.Exec("INSERT INTO `t` (`g`, `v`) VALUES (?, ?)", g, i); err != nil {
						errs <- err
					}
					if err := tx.Commit(); err != nil {
						errs <- err
					}
					continue
				}
				if _, err := h.Exec("INSERT INTO `t` (`g`, `v`) VALUES (?, ?)", g, i); err != nil {
					errs <- err
				}
				if r, err := h.StoreQuery("SELECT COUNT(*) AS `n` FROM `t`"); err != nil || r == nil {
					errs <- fmt.Errorf("select: %v", err)
				} else {
					r.Close()
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != goroutines*per {
		t.Errorf("rows = %d, want %d", n, goroutines*per)
	}
}

func TestClosedDB(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.Query("SELECT 1"); err == nil {
		t.Error("Query should fail after Close")
	}
	if _, err := h.NewScope().Begin(); err == nil {
		t.Error("Begin should fail after Close")
	}
	if err := h.Close(); err != nil {
		t.Errorf("repeated Close failed: %v", err)
	}
}

func TestEngineParams(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	if h.Engine() != EngineSQLite || h.StringComparer() != "LIKE " || h.UpdateLimiter() != ";" || h.MultiInsert() {
		t.Error("unexpected SQLite parameters")
	}
	var m mysqlDialect
	if m.engine() != EngineMySQL || m.stringComparer() != "= " || m.updateLimiter() != " LIMIT 1;" || !m.multiInsert() {
		t.Error("unexpected MySQL parameters")
	}
}

func TestKeepAliveStopsOnClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := newSQLite(t, false)
		c := h.(*core)
		c.startKeepAlive(time.Minute)
		synctest.Wait()
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if c.Connected() {
			t.Fatal("database is still connected after Close")
		}
	})
}

func TestAtollAndToInt64(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 0}, {"12", 12}, {"  -7x", -7}, {"+5", 5}, {"abc", 0}, {"1.9", 1}, {"1e3", 1},
		{"9223372036854775807", 9223372036854775807}, {"9223372036854775808", 9223372036854775807},
		{"-9223372036854775808", -9223372036854775808}, {"-9223372036854775809", -9223372036854775808},
		{"99999999999999999999999", 9223372036854775807}, {"4294967295", 4294967295},
	}
	for _, c := range cases {
		if got := atoll(c.in); got != c.want {
			t.Errorf("atoll(%q) = %d, want %d", c.in, got, c.want)
		}
	}
	if toInt64(float64(3.9)) != 3 || toInt64(true) != 1 || toInt64(nil) != 0 || toInt64(uint64(1<<63)) != 9223372036854775807 {
		t.Error("toInt64")
	}

	if int32(atoll("4294967295")) != -1 {
		t.Error("int32 wrap")
	}
}

var quiet = slog.New(slog.DiscardHandler)
