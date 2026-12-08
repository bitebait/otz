// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"errors"
	"testing"
)

func TestSQLiteSessionScope(t *testing.T) {
	d, _, _ := newSQLite(t, false)
	if err := d.Query("CREATE TABLE probe (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	session := NewSession(d)
	if err := session.TransBegin(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.TransRollback() })
	scope := session.NewScope()
	if _, err := scope.Exec("INSERT INTO probe VALUES (?)", 1); err != nil {
		t.Fatal(err)
	}
	if tx, err := scope.Begin(); tx != nil || !errors.Is(err, ErrTxScope) {
		t.Fatalf("nested BEGIN: %v, %v", tx, err)
	}
	if n := count(t, session, "SELECT COUNT(*) AS n FROM probe"); n != 1 {
		t.Fatalf("session saw %d pending rows", n)
	}
	if err := session.TransRollback(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, "SELECT COUNT(*) AS n FROM probe"); n != 0 {
		t.Fatalf("rollback left %d rows", n)
	}
}
