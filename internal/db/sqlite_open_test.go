// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The original sqlite3_open applies no PRAGMA or connection options.
func TestSQLiteOpensLikeSqlite3Open(t *testing.T) {
	h, _, file := newSQLite(t, false)
	if dsn := sqliteDSN(file); !strings.HasPrefix(dsn, "file:") || strings.Contains(dsn, "?_") || strings.Contains(dsn, "&") {
		t.Errorf("unexpected DSN with options: %s", dsn)
	}
	r, _ := h.StoreQuery("PRAGMA journal_mode")
	// sqlite3_open keeps the default journal mode.
	if got := r.String("journal_mode"); got != "delete" {
		t.Errorf("journal_mode = %q, want delete", got)
	}
	r.Close()
	r, _ = h.StoreQuery("PRAGMA foreign_keys")
	if got := r.Int("foreign_keys"); got != 0 {
		t.Errorf("foreign_keys = %d, want 0 because triggers enforce the constraints", got)
	}
	r.Close()

	_ = h.Query("CREATE TABLE `t` (`v` INTEGER)")
	tx, _ := h.NewScope().Begin()
	_ = tx.Query("INSERT INTO `t` VALUES (1)")
	_ = tx.Commit()
	// DELETE journal mode preserves the single-file backup behavior.
	ents, _ := os.ReadDir(filepath.Dir(file))
	for _, e := range ents {
		if e.Name() != filepath.Base(file) {
			t.Errorf("unexpected file next to the database: %s", e.Name())
		}
	}

	r, _ = h.StoreQuery("PRAGMA busy_timeout")
	if got := r.Int("timeout"); got != 0 {
		t.Errorf("busy_timeout = %d, want 0", got)
	}
	r.Close()
}

// Without busy_timeout, an external write lock fails immediately.
func TestSQLiteBusyFromExternalConnectionFailsAtOnce(t *testing.T) {
	h, _, file := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`v` INTEGER)")
	ext, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Close()
	conn, err := ext.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := count(t, h, "SELECT timeout AS n FROM pragma_busy_timeout"); got != 0 {
		t.Fatalf("busy timeout = %d, want 0", got)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}

	locked := func(name string, f func() error) {
		t.Helper()
		if err := f(); err == nil || !strings.Contains(err.Error(), "locked") {
			t.Errorf("%s: err = %v, want database is locked", name, err)
		}
	}
	locked("Query", func() error { return h.Query("INSERT INTO `t` VALUES (1)") })
	locked("StoreQuery", func() error { _, err := h.StoreQuery("SELECT * FROM `t`"); return err })
	locked("Exec", func() error { _, err := h.Exec("INSERT INTO `t` VALUES (?)", 1); return err })
	// Deferred BEGIN succeeds before the first statement hits the lock.
	tx, err := h.NewScope().Begin()
	if err != nil {
		t.Fatalf("deferred Begin should succeed: %v", err)
	}
	locked("tx.Query", func() error { return tx.Query("INSERT INTO `t` VALUES (2)") })
	_ = tx.Rollback()

	if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err := h.Query("INSERT INTO `t` VALUES (3)"); err != nil {
		t.Errorf("unexpected result after releasing the lock: %v", err)
	}
}
