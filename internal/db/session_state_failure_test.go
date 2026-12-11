// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
)

var errSessionRejected = errors.New("session statement rejected")

// failingSetCounter fails SET and USE statements with a plain error and counts driver connections.
func failingSetCounter() (*core, *atomic.Int32) {
	dials := new(atomic.Int32)
	pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
		dials.Add(1)
		return testDriverConn{
			exec: func(_ context.Context, q string) (driver.Result, error) {
				if changesSessionState(q) {
					return nil, errSessionRejected
				}
				return driver.RowsAffected(1), nil
			},
			query: func(q string, _ []driver.NamedValue) (driver.Rows, error) {
				if changesSessionState(q) {
					return nil, errSessionRejected
				}
				return failingDriverRows{}, nil
			},
		}
	}))
	return newCore(&mysqlDialect{}, pool, &Options{}), dials
}

// A rejected SET may still have changed the session, so its connection must not return to the pool.
func TestFailedSessionStateStatementDiscardsTheConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(*core, string) error
	}{
		{name: "Query", do: func(c *core, q string) error { return c.Query(q) }},
		{name: "StoreQuery", do: func(c *core, q string) error { _, err := c.StoreQuery(q); return err }},
		{name: "Exec", do: func(c *core, q string) error { _, err := c.Exec(q); return err }},
	} {
		for _, q := range []string{"SET NAMES gbk", "USE other"} {
			t.Run(tc.name+"/"+q, func(t *testing.T) {
				c, dials := failingSetCounter()
				t.Cleanup(func() { _ = c.Close() })
				if err := tc.do(c, q); !errors.Is(err, errSessionRejected) {
					t.Fatalf("error = %v, want %v", err, errSessionRejected)
				}
				if err := c.Query("SELECT 1"); err != nil {
					t.Fatal(err)
				}
				if got := int(dials.Load()); got != 2 {
					t.Errorf("connections opened = %d, want 2", got)
				}
			})
		}
	}
}

func TestFailedSessionStateStatementInsideTransactionDiscardsTheConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(Tx) error
	}{
		{name: "commit", end: Tx.Commit},
		{name: "rollback", end: Tx.Rollback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, dials := failingSetCounter()
			t.Cleanup(func() { _ = c.Close() })
			tx, err := c.NewScope().Begin()
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.Query("SET NAMES gbk"); !errors.Is(err, errSessionRejected) {
				t.Fatalf("error = %v, want %v", err, errSessionRejected)
			}
			if err := tc.end(tx); err != nil {
				t.Fatal(err)
			}
			if err := c.Query("SELECT 1"); err != nil {
				t.Fatal(err)
			}
			if got := int(dials.Load()); got != 2 {
				t.Errorf("connections opened = %d, want 2", got)
			}
		})
	}
}

// The legacy TransBegin API runs raw SQL on one transaction, which must also drop the connection.
func TestLegacySessionTransactionDiscardsTheConnectionAfterSessionState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		query     string
		end       func(Session) error
		failing   bool
		wantDials int
	}{
		{name: "SET then commit", query: "SET NAMES gbk", end: Session.TransCommit, wantDials: 2},
		{name: "SET then rollback", query: "SET NAMES gbk", end: Session.TransRollback, wantDials: 2},
		{name: "USE then commit", query: "USE other", end: Session.TransCommit, wantDials: 2},
		{name: "failing SET then rollback", query: "SET NAMES gbk", end: Session.TransRollback, failing: true, wantDials: 2},
		{name: "SELECT then commit", query: "SELECT 1", end: Session.TransCommit, wantDials: 1},
		{name: "SELECT then rollback", query: "SELECT 1", end: Session.TransRollback, wantDials: 1},
	} {
		for _, run := range []struct {
			name string
			do   func(Session, string) error
		}{
			{name: "Query", do: func(s Session, q string) error { return s.Query(q) }},
			{name: "StoreQuery", do: func(s Session, q string) error { _, err := s.StoreQuery(q); return err }},
			{name: "Exec", do: func(s Session, q string) error { _, err := s.Exec(q); return err }},
		} {
			t.Run(tc.name+"/"+run.name, func(t *testing.T) {
				var c *core
				var dials *atomic.Int32
				if tc.failing {
					c, dials = failingSetCounter()
				} else {
					c, dials = dialCounter(&mysqlDialect{})
				}
				t.Cleanup(func() { _ = c.Close() })
				session := NewSession(c)
				if err := session.TransBegin(); err != nil {
					t.Fatal(err)
				}
				err := run.do(session, tc.query)
				if tc.failing != errors.Is(err, errSessionRejected) || (!tc.failing && err != nil) {
					t.Fatalf("error = %v, failing = %t", err, tc.failing)
				}
				if err := tc.end(session); err != nil {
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
