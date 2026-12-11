// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"net"
	"strings"
	"testing"
	"time"
)

type fakeDB struct {
	noSessionTx
	engine   Engine
	multi    bool
	queries  []string
	store    func(q string) Result
	queryErr func(q string) error
	txs      []string
}

func (f *fakeDB) Connected() bool                           { return true }
func (f *fakeDB) TableExists(name string) bool              { return tableExists(f, f.engine, name) }
func (f *fakeDB) ColumnType(string, string) (string, error) { return "", nil }

func (f *fakeDB) Query(q string) error {
	f.queries = append(f.queries, q)
	if f.queryErr != nil {
		return f.queryErr(q)
	}
	return nil
}
func (f *fakeDB) StoreQuery(q string, _ ...any) (Result, error) {
	f.queries = append(f.queries, q)
	if f.store != nil {
		if r := f.store(q); r != nil {
			return r, nil
		}
	}
	return nil, nil
}
func (f *fakeDB) EscapeString(s string) string { return "'" + s + "'" }
func (f *fakeDB) EscapeBlob(b []byte) string   { return "x'" + string(b) + "'" }
func (f *fakeDB) StringComparer() string       { return "= " }
func (f *fakeDB) UpdateLimiter() string        { return " LIMIT 1;" }
func (f *fakeDB) MultiInsert() bool            { return f.multi }
func (f *fakeDB) Engine() Engine               { return f.engine }
func (f *fakeDB) LastInsertID() uint64         { return 0 }
func (f *fakeDB) Exec(q string, args ...any) (ExecResult, error) {
	f.queries = append(f.queries, q)
	return execResult{}, nil
}
func (f *fakeDB) NewScope() Scope { return &fakeScope{fakeDB: f} }

type fakeScope struct{ *fakeDB }

func (s *fakeScope) Begin() (Tx, error) {
	s.txs = append(s.txs, "begin")
	return &fakeTx{fakeDB: s.fakeDB}, nil
}

type fakeTx struct{ *fakeDB }

func (t *fakeTx) Begin() (Tx, error) { return nil, ErrTxScope }

func (t *fakeTx) Commit() error   { t.txs = append(t.txs, "commit"); return nil }
func (t *fakeTx) Rollback() error { t.txs = append(t.txs, "rollback"); return nil }

type fakeResult struct {
	rows []map[string]string
	pos  int
}

func rowsResult(rows ...map[string]string) Result { return &fakeResult{rows: rows} }

func (r *fakeResult) Next() bool { r.pos++; return r.pos < len(r.rows) }
func (r *fakeResult) Int(c string) int64 {
	return atoll(r.rows[r.pos][c])
}
func (r *fakeResult) String(c string) string { return r.rows[r.pos][c] }
func (r *fakeResult) Blob(c string) []byte   { return []byte(r.rows[r.pos][c]) }
func (r *fakeResult) Close()                 {}

func TestInsertMultiRowBatching(t *testing.T) {
	f := &fakeDB{multi: true}
	ins := NewInsert(f)
	ins.SetQuery("INSERT INTO `t` (`a`) VALUES ")
	row := "'" + strings.Repeat("x", 1000) + "'"
	const n = 20
	for i := 0; i < n; i++ {
		if err := ins.AddRow(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := ins.Execute(); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, q := range f.queries {
		if !strings.HasPrefix(q, "INSERT INTO `t` (`a`) VALUES (") {
			t.Fatalf("unexpected query: %.60q", q)
		}
		total += strings.Count(q, row)
	}
	if total != n {
		t.Errorf("sent %d rows, want %d", total, n)
	}
	if len(f.queries) < 2 {
		t.Errorf("buffer larger than 8192 bytes should split into multiple queries, got %d", len(f.queries))
	}

	for _, q := range f.queries[:len(f.queries)-1] {
		if len(q) < 8192 {
			t.Errorf("%d-byte batch was sent too early", len(q))
		}
	}
}

func TestInsertLastRowAfterFlushIsNotLost(t *testing.T) {
	f := &fakeDB{multi: true}
	ins := NewInsert(f)
	ins.SetQuery("INSERT INTO `t` VALUES ")
	big := "'" + strings.Repeat("y", 9000) + "'"
	_ = ins.AddRow(big)
	_ = ins.AddRow("'ultima'")
	_ = ins.Execute()
	if len(f.queries) != 2 || !strings.Contains(f.queries[1], "'ultima'") {
		t.Fatalf("last row was lost: %d queries", len(f.queries))
	}

	_ = ins.Execute()
	if len(f.queries) != 2 {
		t.Errorf("Execute sent a query for an empty batch")
	}
}

func TestInsertSingleRowWhenNoMultiInsert(t *testing.T) {
	f := &fakeDB{multi: false}
	ins := NewInsert(f)
	ins.SetQuery("INSERT INTO `t` (`a`) VALUES ")
	_ = ins.AddRow("1")
	_ = ins.AddRow("2")
	_ = ins.Execute()
	want := []string{"INSERT INTO `t` (`a`) VALUES (1)", "INSERT INTO `t` (`a`) VALUES (2)"}
	if strings.Join(f.queries, "|") != strings.Join(want, "|") {
		t.Errorf("queries = %q", f.queries)
	}
}

func TestMySQLManagerSQL(t *testing.T) {
	f := &fakeDB{engine: EngineMySQL}
	m := NewManager(f, ManagerConfig{SQLDB: "tfs"}, quiet)
	m.TableExists("accounts")
	m.TriggerExists("oncreate_guilds")
	m.IsDatabaseSetup()
	want := []string{
		"SELECT `TABLE_NAME` FROM `information_schema`.`tables` WHERE `TABLE_SCHEMA` = 'tfs' AND `TABLE_NAME` = 'accounts';",
		"SELECT `TRIGGER_NAME` FROM `information_schema`.`triggers` WHERE `TRIGGER_SCHEMA` = 'tfs' AND `TRIGGER_NAME` = 'oncreate_guilds';",
		"SELECT `TABLE_NAME` FROM `information_schema`.`tables` WHERE `TABLE_SCHEMA` = 'tfs';",
	}
	if strings.Join(f.queries, "\n") != strings.Join(want, "\n") {
		t.Errorf("unexpected MySQL SQL:\n%s", strings.Join(f.queries, "\n"))
	}

	f.queries = nil
	m.CheckTriggers()
	var created []string
	for _, q := range f.queries {
		if strings.HasPrefix(q, "CREATE TRIGGER `") {
			created = append(created, strings.SplitN(q, "`", 3)[1])
		}
	}
	if strings.Join(created, ",") != "ondelete_accounts,oncreate_guilds,ondelete_guilds,oncreate_players,ondelete_players" {
		t.Errorf("triggers created: %v", created)
	}

	f.queries = nil
	f.store = func(q string) Result {
		if strings.Contains(q, "DATA_FREE") {
			return rowsResult(map[string]string{"TABLE_NAME": "players"}, map[string]string{"TABLE_NAME": "houses"})
		}
		return nil
	}
	if !m.OptimizeTables() {
		t.Error("OptimizeTables = false")
	}
	if got := strings.Join(f.queries[1:], "|"); got != "OPTIMIZE TABLE `players`;|OPTIMIZE TABLE `houses`;" {
		t.Errorf("unexpected optimized query: %s", got)
	}
}

func TestMySQLOptimizeTablesQuotesHostileNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "a`b", want: "OPTIMIZE TABLE `a``b`;"},
		{name: "`", want: "OPTIMIZE TABLE ````;"},
		{name: "x`;DROP TABLE y;--", want: "OPTIMIZE TABLE `x``;DROP TABLE y;--`;"},
		{name: "plain", want: "OPTIMIZE TABLE `plain`;"},
	} {
		f := &fakeDB{engine: EngineMySQL}
		m := NewManager(f, ManagerConfig{SQLDB: "tfs"}, quiet)
		f.store = func(q string) Result {
			if strings.Contains(q, "DATA_FREE") {
				return rowsResult(map[string]string{"TABLE_NAME": tc.name})
			}
			return nil
		}
		if !m.OptimizeTables() {
			t.Fatalf("%q: OptimizeTables = false", tc.name)
		}
		if got := f.queries[1:]; len(got) != 1 || got[0] != tc.want {
			t.Errorf("%q: optimize queries = %q, want [%q]", tc.name, got, tc.want)
		}
	}
}

func TestQuoteIdentifier(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "``"},
		{"a", "`a`"},
		{"a`b", "`a``b`"},
		{"``", "``````"},
		{"x`;DROP TABLE y;--", "`x``;DROP TABLE y;--`"},
	} {
		if got := quoteIdentifier(tc.in); got != tc.want {
			t.Errorf("quoteIdentifier(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMySQLCheckEncryptionUsesServerHash(t *testing.T) {
	f := &fakeDB{engine: EngineMySQL}
	f.store = func(q string) Result {
		if strings.Contains(q, "`config` = 'encryption'") {
			return rowsResult(map[string]string{"value": "0"})
		}
		if strings.Contains(q, "CHARACTER_MAXIMUM_LENGTH") {
			return rowsResult(map[string]string{"key_len": "128"})
		}
		return nil
	}
	if err := NewManager(f, ManagerConfig{Encryption: EncryptionSHA1}, quiet).CheckEncryption(); err != nil {
		t.Fatal(err)
	}
	var update string
	for _, q := range f.queries {
		if strings.HasPrefix(q, "UPDATE `accounts`") {
			update = q
		}
	}
	const want = "UPDATE `accounts` SET `password` = CASE WHEN CHAR_LENGTH(`password`) = 40 AND `password` REGEXP '^[0-9a-fA-F]{40}$' THEN `password` ELSE SHA1(`password`) END, `key` = CASE WHEN CHAR_LENGTH(`key`) = 40 AND `key` REGEXP '^[0-9a-fA-F]{40}$' THEN `key` ELSE SHA1(`key`) END;"
	if update != want {
		t.Errorf("UPDATE = %q", update)
	}
	if strings.Join(f.txs, ",") != "begin,commit,rollback" {
		t.Errorf("unexpected transaction error: %v", f.txs)
	}
}

func TestMySQLEscape(t *testing.T) {
	var d mysqlDialect
	cases := []struct{ in, want string }{
		{"", "''"},
		{"abc", "'abc'"},
		{"a'b", `'a\'b'`},
		{`a"b`, `'a\"b'`},
		{`a\b`, `'a\\b'`},
		{"a\nb\rc", `'a\nb\rc'`},
		{"a\x00b", `'a\0b'`},
		{"\x00abc", `'\0abc'`},
		{"a\x1ab", `'a\Zb'`},
		{"x'; DROP TABLE t; --", `'x\'; DROP TABLE t; --'`},
		{"\xe3\xe9", "'\xe3\xe9'"},
	}
	for _, c := range cases {
		if got := d.escapeString(c.in); got != c.want {
			t.Errorf("escapeString(%q) = %q, want %q", c.in, got, c.want)
		}
		if got := d.escapeBlob([]byte(c.in)); got != c.want {
			t.Errorf("escapeBlob(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	d.noBackslash.Store(true)
	if got := d.escapeString(`a'b\c`); got != `'a''b\c'` {
		t.Errorf("NO_BACKSLASH_ESCAPES: %q", got)
	}
}

func TestMySQLCollationAllowlist(t *testing.T) {
	for c, ok := range map[string]bool{
		"latin1_swedish_ci": true, "utf8mb4_general_ci": true, "utf8_general_ci": true, "ascii_bin": true,
		"gbk_chinese_ci": false, "sjis_japanese_ci": false, "big5_chinese_ci": false, "binary": false,
	} {
		if safeCollation(c) != ok {
			t.Errorf("safeCollation(%q) = %v", c, !ok)
		}
	}
	if _, err := Open(Options{Type: "mysql", Host: "127.0.0.1", Port: 1, Collation: "gbk_chinese_ci"}); err == nil {
		t.Error("multibyte collation should be rejected before connecting")
	}
}

func TestMySQLOpenFailureIsReportedAndLogged(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback is unavailable: %v", err)
	}
	defer listener.Close()
	accepted := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			err = conn.Close()
		}
		accepted <- err
	}()

	log, lb := newLogger()
	_, err = Open(Options{Type: "mysql", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		User: "x", Name: "y", Logger: log, ReadTimeout: 20 * time.Second, WriteTimeout: 20 * time.Second})
	_ = listener.Close()
	if acceptErr := <-accepted; acceptErr != nil {
		t.Fatalf("accept MySQL connection: %v", acceptErr)
	}
	if err == nil {
		t.Fatal("Open succeeded after the server closed the connection")
	}
	if !strings.Contains(lb.String(), "Failed connecting to database - MYSQL ERROR:") {
		t.Errorf("log is missing the original message:\n%s", lb.String())
	}
}
