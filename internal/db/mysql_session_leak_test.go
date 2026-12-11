// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// openSingleConn opens a one-connection pool, so a reused connection is observable.
func openSingleConn(t *testing.T) Handle {
	t.Helper()
	opts := mysqlOptions(t)
	opts.MaxConns = 1
	h, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func scalar(t *testing.T, q DB, query string) string {
	t.Helper()
	r, err := q.StoreQuery(query)
	if err != nil || r == nil {
		t.Fatalf("%s: r=%v err=%v", query, r, err)
	}
	defer r.Close()
	return r.String("v")
}

// Statements outside plain read/DML must not leave session state in the pool.
func TestMySQLSessionStateLeakByStatementForm(t *testing.T) {
	const charset = "SELECT @@SESSION.character_set_client AS `v`"
	const mode = "SELECT @@SESSION.sql_mode AS `v`"
	h := openSingleConn(t)
	wantCharset, wantMode := scalar(t, h, charset), scalar(t, h, mode)
	mariaDB := strings.Contains(scalar(t, h, "SELECT VERSION() AS `v`"), "MariaDB")

	verify := func(t *testing.T, after string) {
		t.Helper()
		if got := scalar(t, h, charset); got != wantCharset {
			t.Errorf("after %s: character_set_client = %q, want %q", after, got, wantCharset)
		}
		if got := scalar(t, h, mode); got != wantMode {
			t.Errorf("after %s: sql_mode = %q, want %q", after, got, wantMode)
		}
	}

	t.Run("prepare then execute", func(t *testing.T) {
		if err := h.Query("PREPARE s FROM 'SET NAMES gbk'"); err != nil {
			t.Fatal(err)
		}
		// A discarded connection has no prepared statement, so EXECUTE may fail.
		_ = h.Query("EXECUTE s")
		verify(t, "PREPARE and EXECUTE")
	})
	t.Run("prepare then execute inside a transaction", func(t *testing.T) {
		tx, err := h.NewScope().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Query("PREPARE s FROM 'SET NAMES gbk'"); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		_ = tx.Query("EXECUTE s")
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		verify(t, "PREPARE and EXECUTE in a transaction")
	})
	for _, q := range []string{
		"BEGIN NOT ATOMIC SET NAMES gbk; END",
		"EXECUTE IMMEDIATE 'SET NAMES gbk'",
	} {
		t.Run(q, func(t *testing.T) {
			if !mariaDB {
				t.Skip("MariaDB-only syntax")
			}
			if err := h.Query(q); err != nil {
				t.Fatal(err)
			}
			verify(t, q)
		})
	}
	t.Run("start transaction", func(t *testing.T) {
		before := scalar(t, h, "SELECT CONNECTION_ID() AS `v`")
		if err := h.Query("START TRANSACTION"); err != nil {
			t.Fatal(err)
		}
		if after := scalar(t, h, "SELECT CONNECTION_ID() AS `v`"); after == before {
			t.Errorf("connection %s was reused after START TRANSACTION", before)
		}
	})
}

// Plain statements must keep reusing the connection.
func TestMySQLCleanStatementsReuseConnection(t *testing.T) {
	h := openSingleConn(t)
	table := fmt.Sprintf("tfs3777_clean_%d", time.Now().UnixNano())
	if err := h.Query("CREATE TABLE `" + table + "` (`id` INT NOT NULL, PRIMARY KEY (`id`)) ENGINE = InnoDB"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Query("DROP TABLE IF EXISTS `" + table + "`") })

	id := scalar(t, h, "SELECT CONNECTION_ID() AS `v`")
	for _, q := range []string{
		"INSERT INTO `" + table + "` (`id`) VALUES (1)",
		"UPDATE `" + table + "` SET `id` = 2",
		"REPLACE INTO `" + table + "` (`id`) VALUES (3)",
		"DELETE FROM `" + table + "` WHERE `id` = 3",
		"SHOW TABLES",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SELECT 1",
	} {
		if err := h.Query(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if got := scalar(t, h, "SELECT CONNECTION_ID() AS `v`"); got != id {
			t.Fatalf("connection changed after %q: %s, want %s", q, got, id)
		}
	}
}
