// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"errors"
	"testing"
	"time"
)

func TestMRBancoDBSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		wrap func(Handle) DB
	}{
		{"root", func(d Handle) DB { return d }},
		{"session", func(d Handle) DB { return NewSession(d) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, file := newSQLite(t, false)
			d, err := Open(Options{Type: "sqlite", File: file, AcquireTimeout: 20 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.Close() })
			session := tc.wrap(d)
			if !session.Connected() || session.TableExists("tx_table") {
				t.Fatal("unexpected initial state")
			}
			if err := session.TransBegin(); err != nil {
				t.Fatal(err)
			}
			if err := session.TransBegin(); !errors.Is(err, ErrTxScope) {
				t.Fatalf("unexpected result from nested transaction: %v", err)
			}
			if err := session.Query("CREATE TABLE tx_table (id INTEGER PRIMARY KEY, value VARCHAR(32))"); err != nil {
				t.Fatal(err)
			}
			if !session.TableExists("tx_table") || session.TableExists("tx_table' OR 1=1 --") {
				t.Fatal("transaction metadata query failed")
			}
			if _, err := session.Exec("INSERT INTO tx_table (id, value) VALUES (?, ?)", 5, "value"); err != nil {
				t.Fatal(err)
			}
			if session.LastInsertID() != 5 {
				t.Fatalf("LastInsertID in transaction: %d", session.LastInsertID())
			}
			if _, err := d.NewScope().StoreQuery("SELECT 1"); !errors.Is(err, ErrBusy) {
				t.Fatalf("independent scope joined the transaction: %v", err)
			}
			if err := session.TransRollback(); err != nil || session.TableExists("tx_table") {
				t.Fatalf("failed to roll back table creation: %v", err)
			}
			if err := session.TransBegin(); err != nil {
				t.Fatal(err)
			}
			if err := session.Query("CREATE TABLE tx_table (id INTEGER PRIMARY KEY, value VARCHAR(32))"); err != nil {
				t.Fatal(err)
			}
			if err := session.TransCommit(); err != nil || !d.TableExists("tx_table") {
				t.Fatalf("failed to commit table creation: %v", err)
			}
			if typ, err := d.ColumnType("tx_table", "value"); err != nil || typ != "VARCHAR(32)" {
				t.Fatalf("unexpected column type: %q, %v", typ, err)
			}
			if typ, err := d.ColumnType("tx_table", "missing"); err != nil || typ != "" {
				t.Fatalf("column is missing: %q, %v", typ, err)
			}
			if err := d.Close(); err != nil || session.Connected() {
				t.Fatalf("unexpected state after Close: %v", err)
			}
		})
	}
}

func TestMRBancoDBSessionCommitFailure(t *testing.T) {
	d, _, _ := newSQLite(t, false)
	session := NewSession(d)
	for _, q := range []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (parent_id INTEGER REFERENCES parent(id) DEFERRABLE INITIALLY DEFERRED)",
	} {
		if err := session.Query(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.TransBegin(); err != nil {
		t.Fatal(err)
	}
	if err := session.Query("INSERT INTO child VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if err := session.TransCommit(); err == nil {
		t.Fatal("COMMIT should fail on a deferred foreign key constraint")
	}
	if n := count(t, d, "SELECT COUNT(*) AS n FROM child"); n != 0 {
		t.Fatalf("failed commit left %d rows", n)
	}
	if err := session.TransBegin(); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"INSERT INTO parent VALUES (1)", "INSERT INTO child VALUES (1)"} {
		if err := session.Query(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.TransCommit(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, "SELECT COUNT(*) AS n FROM child"); n != 1 {
		t.Fatalf("retry committed %d rows", n)
	}
}
