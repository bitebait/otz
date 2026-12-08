// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "testing"

// Reference cases come from SQLite's C sqlite3_prepare_v2 and its pzTail offset.
var prepareTailGolden = []struct {
	sql  string
	rc   int
	null bool
	tail int
}{
	{"SELECT 1", 0, false, 8},
	{"SELECT 1;", 0, false, 9},
	{"SELECT 1; SELECT 2;", 0, false, 9},
	{"  ; ;; SELECT 1; SELECT 2", 0, false, 16},
	{"; INSERT INTO t VALUES(1); INSERT INTO t VALUES(2)", 0, false, 26},
	{"", 0, true, 0},
	{";", 0, true, 1},
	{"-- c\nSELECT 1; SELECT 2", 0, false, 14},
	{"/* a;b */ SELECT 1; SELECT 2", 0, false, 19},
	{"SELECT 'a;b'; SELECT 2", 0, false, 13},
	{"SELECT \"a;b\"; SELECT 2", 0, false, 13},
	{"SELECT `a;b`; SELECT 2", 1, true, 13},
	{"SELECT [a;b]; SELECT 2", 1, true, 13},
	{"CREATE TRIGGER t1 AFTER INSERT ON t BEGIN INSERT INTO u VALUES(1); INSERT INTO u VALUES(2); END; SELECT 3", 0, false, 96},
	{"CREATE TEMP TRIGGER t1 AFTER INSERT ON t BEGIN INSERT INTO u VALUES(1); END; SELECT 3", 0, false, 76},
	{"create temporary trigger t1 after insert on t begin insert into u values(1); end; select 3", 0, false, 81},
	{"SELECT CASE WHEN 1 THEN 2 END; SELECT 4", 0, false, 30},
	{"SELECT 1 -- trailing", 0, false, 20},
	{"SELECT 1; -- trailing", 0, false, 9},
	{"EXPLAIN SELECT 1; SELECT 2", 0, false, 17},
	{"EXPLAIN CREATE TRIGGER t1 AFTER INSERT ON t BEGIN INSERT INTO u VALUES(1); INSERT INTO u VALUES(2); END; SELECT 2", 0, false, 104},
	{"SELECT 'it''s'; SELECT 2", 0, false, 15},
	{"SELECT 1;;SELECT 2", 0, false, 9},
	{"   ", 0, true, 3},
	{"/* only comment */", 0, true, 18},
	{"-- only comment", 0, true, 15},
	{"\n\t SELECT 1 ;\nSELECT 2", 0, false, 13},
	{"INSERT INTO t VALUES(1);INSERT INTO t VALUES(2);", 0, false, 24},
	{"SELECT 1/*x*/;SELECT 2", 0, false, 14},
	{"SELECT 5 -- x;y\n; SELECT 6", 0, false, 17},
	{"CREATE TABLE IF NOT EXISTS x(a); SELECT 1", 0, false, 32},
	{"/* c1 */ ; /* c2 */ SELECT 1; SELECT 2", 0, false, 29},
	{"SELECT 1 /* open", 0, false, 16},
	{"SELECT trigger FROM (SELECT 1 AS trigger); SELECT 2", 0, false, 42},
	{"SELECT created FROM (SELECT 1 AS created); SELECT 2", 0, false, 42},
	{"SELECT 1 AS \"end\"; SELECT 2", 0, false, 18},
	{"SELECT 'a' || `Leader`; SELECT 2", 1, true, 23},
}

func TestSQLiteFirstStatementMatchesPrepareTail(t *testing.T) {
	for _, g := range prepareTailGolden {
		start, end, ok := sqliteStatementBounds(g.sql)
		// A nonzero return code still means SQLite found a statement, even when it rejected it.

		wantOK := !(g.null && g.rc == 0)
		if ok != wantOK {
			t.Errorf("%q: ok=%v, want %v", g.sql, ok, wantOK)
			continue
		}
		if ok && end != g.tail {
			t.Errorf("%q: end=%d (start=%d), SQLite tail=%d", g.sql, end, start, g.tail)
		}
	}
}

func TestSQLiteParseBacktick(t *testing.T) {
	cases := []struct{ in, want string }{
		{"SELECT `a` FROM `t`", `SELECT "a" FROM "t"`},
		{"SELECT 'a`b', `c`", "SELECT 'a`b', \"c\""},
		{"", ""},
		{"x", "x"},
		{"'it''s `x`' `y`", "'it''s `x`' \"y\""},
		{"'a''' `y`", "'a''' \"y\""},
	}
	for _, c := range cases {
		if got := sqliteParse(c.in); got != c.want {
			t.Errorf("sqliteParse(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
