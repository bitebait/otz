// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"database/sql"
	"database/sql/driver"
	"sync/atomic"
	"testing"
)

func TestChangesSessionState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
		want  bool
	}{
		{name: "set sql_mode", query: "SET SESSION sql_mode='NO_BACKSLASH_ESCAPES'", want: true},
		{name: "set names", query: "SET NAMES gbk", want: true},
		{name: "lower case", query: "set names gbk", want: true},
		{name: "leading space", query: " \t\r\n SET @a = 1", want: true},
		{name: "no space before user variable", query: "SET@a=1", want: true},
		{name: "bare keyword", query: "SET", want: true},
		{name: "use schema", query: "USE `other`", want: true},
		{name: "block comment first", query: "/* x */ SET NAMES gbk", want: true},
		{name: "line comment first", query: "-- note\nSET NAMES gbk", want: true},
		{name: "hash comment first", query: "# note\nSET NAMES gbk", want: true},
		{name: "executable comment", query: "/*!40101 SET NAMES gbk */", want: true},
		{name: "MariaDB executable comment", query: "/*M!100100 SET NAMES gbk */", want: true},
		{name: "several comments", query: "/* a */ -- b\n# c\n  set sql_mode=''", want: true},
		{name: "select", query: "SELECT 1", want: false},
		{name: "select naming set", query: "SELECT 'SET NAMES gbk'", want: false},
		{name: "update with SET clause", query: "UPDATE `players` SET `name` = 'a'", want: false},
		{name: "keyword prefix", query: "SETTINGS", want: false},
		{name: "identifier prefix", query: "SET_x", want: false},
		{name: "USER function", query: "USER()", want: false},
		{name: "USE as prefix", query: "USED", want: false},
		{name: "comment hides SET", query: "/* SET NAMES gbk */ SELECT 1", want: false},
		{name: "line comment hides SET", query: "-- SET NAMES gbk\nSELECT 1", want: false},
		{name: "hint comment", query: "/*+ SET_VAR(x=1) */ SELECT 1", want: false},
		{name: "double dash without space", query: "--SET NAMES gbk", want: false},
		{name: "unterminated comment", query: "/* SET NAMES gbk", want: false},
		{name: "comment only", query: "-- SET", want: false},
		{name: "empty", query: "", want: false},
		{name: "high byte after keyword", query: "SET\xff", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := changesSessionState(tc.query); got != tc.want {
				t.Errorf("changesSessionState(%q) = %v, want %v", tc.query, got, tc.want)
			}
		})
	}
}

// dialCounter counts driver connections, so a discarded connection shows up as an extra dial.
func dialCounter(d dialect) (*core, *atomic.Int32) {
	dials := new(atomic.Int32)
	pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
		dials.Add(1)
		return testDriverConn{}
	}))
	return newCore(d, pool, &Options{}), dials
}

func TestSessionStateStatementsDiscardTheConnection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dialect   dialect
		query     string
		wantDials int
	}{
		{name: "MySQL SET", dialect: &mysqlDialect{}, query: "SET SESSION sql_mode='NO_BACKSLASH_ESCAPES'", wantDials: 2},
		{name: "MySQL SET NAMES", dialect: &mysqlDialect{}, query: "SET NAMES gbk", wantDials: 2},
		{name: "MySQL USE", dialect: &mysqlDialect{}, query: "USE other", wantDials: 2},
		{name: "MySQL commented SET", dialect: &mysqlDialect{}, query: "/* x */ set names sjis", wantDials: 2},
		{name: "MySQL SELECT", dialect: &mysqlDialect{}, query: "SELECT 1", wantDials: 1},
		{name: "MySQL UPDATE SET clause", dialect: &mysqlDialect{}, query: "UPDATE t SET a = 1", wantDials: 1},
		{name: "SQLite SET", dialect: &sqliteDialect{}, query: "SET NAMES gbk", wantDials: 1},
	} {
		for _, run := range []struct {
			name string
			do   func(*core, string) error
		}{
			{name: "Query", do: func(c *core, q string) error { return c.Query(q) }},
			{name: "StoreQuery", do: func(c *core, q string) error { _, err := c.StoreQuery(q); return err }},
			{name: "Exec", do: func(c *core, q string) error { _, err := c.Exec(q); return err }},
		} {
			t.Run(tc.name+"/"+run.name, func(t *testing.T) {
				c, dials := dialCounter(tc.dialect)
				t.Cleanup(func() { _ = c.Close() })
				if err := run.do(c, tc.query); err != nil {
					t.Fatal(err)
				}
				if err := c.Query("SELECT 1"); err != nil {
					t.Fatal(err)
				}
				if got := int(dials.Load()); got != tc.wantDials {
					t.Errorf("connections opened = %d, want %d", got, tc.wantDials)
				}
			})
		}
	}
}

func TestSessionStateInsideTransactionDiscardsTheConnection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		query     string
		end       func(Tx) error
		wantDials int
	}{
		{name: "SET then commit", query: "SET NAMES gbk", end: Tx.Commit, wantDials: 2},
		{name: "SET then rollback", query: "SET NAMES gbk", end: Tx.Rollback, wantDials: 2},
		{name: "SELECT then commit", query: "SELECT 1", end: Tx.Commit, wantDials: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, dials := dialCounter(&mysqlDialect{})
			t.Cleanup(func() { _ = c.Close() })
			tx, err := c.NewScope().Begin()
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.Query(tc.query); err != nil {
				t.Fatal(err)
			}
			if err := tc.end(tx); err != nil {
				t.Fatal(err)
			}
			if err := c.Query("SELECT 1"); err != nil {
				t.Fatal(err)
			}
			if got := int(dials.Load()); got != tc.wantDials {
				t.Errorf("connections opened = %d, want %d", got, tc.wantDials)
			}
		})
	}
}
