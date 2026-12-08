// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"modernc.org/sqlite"
)

func openSQLiteWith(t *testing.T, o Options) (Handle, *logBuf) {
	t.Helper()
	h, _, file := newSQLite(t, false)
	h.Close()
	o.Type, o.File = "sqlite", file
	log, lb := newLogger()
	o.Logger = log
	h2, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h2.Close() })
	return h2, lb
}

func requireScopeRejected(t *testing.T, s Scope) {
	t.Helper()
	_, storeErr := s.StoreQuery("SELECT 1")
	_, execErr := s.Exec("INSERT INTO t VALUES (?)", 1)
	tx, beginErr := s.Begin()
	if tx != nil {
		_ = tx.Rollback()
	}
	for name, err := range map[string]error{
		"Query": s.Query("INSERT INTO t VALUES (1)"), "StoreQuery": storeErr,
		"Exec": execErr, "Begin": beginErr,
	} {
		if !errors.Is(err, ErrTxScope) {
			t.Errorf("%s: err = %v, want ErrTxScope", name, err)
		}
	}
}

func TestTxScopeRejectsRootAndNested(t *testing.T) {
	h, _ := openSQLiteWith(t, Options{AcquireTimeout: 100 * time.Millisecond})
	c := h.(*core)
	// An extra free connection distinguishes the scope guard from a pool timeout.
	c.pool.SetMaxOpenConns(2)
	s := h.NewScope()
	if err := s.Query("CREATE TABLE t (v INTEGER)"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	alias := s
	requireScopeRejected(t, alias)
	if nested, err := tx.Begin(); nested != nil || !errors.Is(err, ErrTxScope) {
		t.Fatalf("Tx.Begin: Tx=%v, err=%v", nested, err)
	}
	written := make(chan error, 1)
	go func() { written <- tx.Query("INSERT INTO t VALUES (7)") }()
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if n := count(t, h.NewScope(), "SELECT COUNT(*) AS n FROM t"); n != 0 {
		t.Fatalf("another root scope saw %d rows before Commit", n)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	requireScopeRejected(t, alias)
	_, storeErr := tx.StoreQuery("SELECT 1")
	_, execErr := tx.Exec("INSERT INTO t VALUES (?)", 2)
	for name, err := range map[string]error{
		"Query": tx.Query("INSERT INTO t VALUES (2)"), "StoreQuery": storeErr,
		"Exec": execErr, "Commit": tx.Commit(),
	} {
		if !errors.Is(err, sql.ErrTxDone) {
			t.Errorf("%s after Commit: %v, want sql.ErrTxDone", name, err)
		}
	}
	if n := count(t, h, "SELECT COUNT(*) AS n FROM t"); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

func TestTxScopeReservesBeforeAcquiring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := openSQLiteWith(t, Options{AcquireTimeout: 5 * time.Second})
		c := h.(*core)
		cn, err := c.conn()
		if err != nil {
			t.Fatal(err)
		}
		defer cn.Close()
		s := h.NewScope()
		if c.pool.Stats().InUse != 1 {
			t.Fatal("NewScope acquired a connection")
		}
		before := c.pool.Stats().WaitCount
		began := make(chan error, 1)
		release := make(chan struct{})
		exited := make(chan struct{})
		defer func() {
			_ = cn.Close()
			close(release)
			<-exited
		}()
		go func() {
			defer close(exited)
			tx, err := s.Begin()
			began <- err
			if err == nil {
				defer tx.Rollback()
				<-release
			}
		}()
		synctest.Wait()
		if got := c.pool.Stats().WaitCount; got != before+1 {
			t.Fatalf("pool waits = %d, want %d", got, before+1)
		}
		requireScopeRejected(t, s) // Check from another goroutine while the pool is occupied.
		if got := c.pool.Stats().WaitCount; got != before+1 {
			t.Errorf("reserved root scope used the pool: %d additional waits", got-before)
		}
		if err := cn.Close(); err != nil {
			t.Fatal(err)
		}
		if err := <-began; err != nil {
			t.Fatal(err)
		}
		requireScopeRejected(t, s) // The opening goroutine still owns the reserved transaction.
	})
}

func TestTxScopeRejectsBeginDuringRootSQL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := openSQLiteWith(t, Options{AcquireTimeout: 5 * time.Second})
		c := h.(*core)
		cn, err := c.conn()
		if err != nil {
			t.Fatal(err)
		}
		defer cn.Close()
		s := h.NewScope()
		before := c.pool.Stats().WaitCount
		queried := make(chan error, 1)
		go func() { queried <- s.Query("SELECT 1") }()
		synctest.Wait()
		if got := c.pool.Stats().WaitCount; got != before+1 {
			t.Fatalf("pool waits = %d, want %d", got, before+1)
		}
		if tx, err := s.Begin(); !errors.Is(err, ErrTxScope) {
			if tx != nil {
				_ = tx.Rollback()
			}
			t.Errorf("unexpected Begin result with root SQL pending: %v", err)
		}
		if err := cn.Close(); err != nil {
			t.Fatal(err)
		}
		if err := <-queried; err != nil {
			t.Fatal(err)
		}
		tx, err := s.Begin()
		if err != nil {
			t.Fatalf("Begin failed after root SQL completed: %v", err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestTxScopeIndependentTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := openSQLiteWith(t, Options{AcquireTimeout: 50 * time.Millisecond})
		tx, err := h.NewScope().Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()

		s := h.NewScope()
		if blocked, err := s.Begin(); blocked != nil || !errors.Is(err, ErrBusy) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Begin in an independent root scope: Tx=%v, err=%v, want ErrBusy and context.DeadlineExceeded", blocked, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		requireScopeRejected(t, s)
		retry, err := h.NewScope().Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := retry.Rollback(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestTxScopeRollbackOnPanic(t *testing.T) {
	h, _ := openSQLiteWith(t, Options{})
	if err := h.Query("CREATE TABLE t (v INTEGER)"); err != nil {
		t.Fatal(err)
	}
	s := h.NewScope()
	tx, err := s.Begin()
	if err != nil {
		t.Fatal(err)
	}
	const failure = "simulated failure"
	func() {
		defer func() {
			if got := recover(); got != failure {
				t.Fatalf("panic = %v", got)
			}
		}()
		defer tx.Rollback()
		if err := tx.Query("INSERT INTO t VALUES (1)"); err != nil {
			t.Fatal(err)
		}
		panic(failure)
	}()
	requireScopeRejected(t, s)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS n FROM t"); n != 0 {
		t.Errorf("rows after panic = %d, want 0", n)
	}
}

type txScopeBlockedSQL struct {
	dialect
	query            string
	started, proceed chan struct{}
}

func (d txScopeBlockedSQL) prepare(q string) (string, error) {
	if q == d.query {
		close(d.started)
		<-d.proceed
	}
	return d.dialect.prepare(q)
}

func testWaitDeadline(t *testing.T) <-chan time.Time {
	t.Helper()
	wait := 2 * time.Minute
	if deadline, ok := t.Deadline(); ok {
		remaining := time.Until(deadline)
		// Leave time for cleanup before the test binary panics.
		wait = remaining - min(5*time.Second, remaining/5)
	}
	timer := time.NewTimer(wait)
	t.Cleanup(func() { timer.Stop() })
	return timer.C
}

func TestTxScopeSerializesFinalization(t *testing.T) {
	h, _ := openSQLiteWith(t, Options{})
	if err := h.Query("CREATE TABLE t (v INTEGER)"); err != nil {
		t.Fatal(err)
	}
	c := h.(*core)
	gate := txScopeBlockedSQL{c.d, "INSERT INTO t VALUES (7)", make(chan struct{}), make(chan struct{})}
	c.d = gate
	transaction, err := h.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback()
	written := make(chan error, 1)
	deadline := testWaitDeadline(t)
	go func() { written <- transaction.Query(gate.query) }()
	select {
	case <-gate.started:
	case <-deadline:
		close(gate.proceed)
		t.Fatal("transaction SQL did not start")
	}
	if transaction.(*tx).mu.TryLock() {
		transaction.(*tx).mu.Unlock()
		t.Error("running SQL did not reserve the finalization state")
	}
	committed := make(chan error, 1)
	go func() { committed <- transaction.Commit() }()
	close(gate.proceed)
	if err := <-written; err != nil {
		t.Errorf("running SQL lost the transaction: %v", err)
	}
	if err := <-committed; err != nil {
		t.Errorf("Commit after SQL failed: %v", err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS n FROM t"); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

// A deferred foreign-key violation makes SQLite leave the transaction open after COMMIT fails.
func TestCommitFailureLeavesConnectionClean(t *testing.T) {
	h, lb := openSQLiteWith(t, Options{})
	for _, q := range []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE `p` (`id` INTEGER PRIMARY KEY)",
		"CREATE TABLE `c` (`id` INTEGER PRIMARY KEY, `pid` INTEGER REFERENCES `p` (`id`) DEFERRABLE INITIALLY DEFERRED)",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(q, err)
		}
	}
	tx, _ := h.NewScope().Begin()
	if err := tx.Query("INSERT INTO `c` VALUES (1, 99)"); err != nil {
		t.Fatal(err)
	}
	err := tx.Commit()
	var driverErr *sqlite.Error
	if !errors.As(err, &driverErr) || !strings.Contains(driverErr.Error(), "FOREIGN KEY") {
		t.Fatalf("Commit should fail on the FOREIGN KEY constraint, err = %v", err)
	}
	if !strings.Contains(lb.String(), "COMMIT") {
		t.Errorf("log is missing the COMMIT error:\n%s", lb.String())
	}
	if err := tx.Rollback(); err != nil {
		t.Errorf("Rollback after a failed Commit should be a no-op: %v", err)
	}
	if err := tx.Commit(); err == nil {
		t.Error("second Commit should return an error")
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `c`"); n != 0 {
		t.Errorf("failed transaction left %d committed rows", n)
	}

	tx2, err := h.NewScope().Begin()
	if err != nil {
		t.Fatalf("Begin failed after a failed Commit: %v (connection may still have an open transaction)", err)
	}
	_ = tx2.Query("INSERT INTO `p` VALUES (1)")
	_ = tx2.Query("INSERT INTO `c` VALUES (1, 1)")
	if err := tx2.Commit(); err != nil {
		t.Errorf("valid Commit failed after an earlier failed Commit: %v", err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `c`"); n != 1 {
		t.Errorf("c = %d, want 1", n)
	}
}

// Exercise cleanup with a transaction still open, as after SQLITE_BUSY on COMMIT.
func TestRollbackAfterFailedCommitHelper(t *testing.T) {
	h, lb := openSQLiteWith(t, Options{})
	_ = h.Query("CREATE TABLE `t` (`v` INTEGER)")
	c := h.(*core)
	cn, err := c.conn()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if _, err := cn.ExecContext(t.Context(), "INSERT INTO `t` VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	(&tx{c: c, cn: cn}).rollbackAfterFailedCommit()
	cn.Close()
	if !strings.Contains(lb.String(), "ROLLBACK done before releasing the connection") {
		t.Errorf("log is missing the ROLLBACK warning:\n%s", lb.String())
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `t`"); n != 0 {
		t.Errorf("open transaction left %d rows", n)
	}
	tx0, err := h.NewScope().Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	_ = tx0.Rollback()

	cn, _ = c.conn()
	before := lb.String()
	(&tx{c: c, cn: cn}).rollbackAfterFailedCommit()
	cn.Close()
	if lb.String() != before {
		t.Errorf("ROLLBACK should not log anything on a clean connection:\n%s", strings.TrimPrefix(lb.String(), before))
	}
}

// Root Query owns Lua's insert ID. Exec returns its own ID without updating it.
// A transaction tracks IDs independently.
func TestLastInsertIDScopes(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	_ = h.Query("CREATE TABLE `t` (`id` INTEGER PRIMARY KEY, `v` TEXT)")
	_ = h.Query("INSERT INTO `t` (`v`) VALUES ('fila')")
	if h.LastInsertID() != 1 {
		t.Fatalf("insert ID after Query = %d, want 1", h.LastInsertID())
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.Exec("INSERT INTO `t` (`v`) VALUES (?)", "outra"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if h.LastInsertID() != 1 {
		t.Errorf("Exec in other goroutines changed the DB insert ID: %d", h.LastInsertID())
	}
	tx, _ := h.NewScope().Begin()
	res, _ := tx.Exec("INSERT INTO `t` (`v`) VALUES ('tx')")
	if tx.LastInsertID() != 6 || res.LastInsertID() != 6 {
		t.Errorf("Tx: id=%d res=%d, want 6", tx.LastInsertID(), res.LastInsertID())
	}
	_ = tx.Query("INSERT INTO `t` (`v`) VALUES ('tx2')")
	if tx.LastInsertID() != 7 {
		t.Errorf("transaction insert ID after Query = %d, want 7", tx.LastInsertID())
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if h.LastInsertID() != 1 {
		t.Errorf("transaction changed the DB insert ID: %d", h.LastInsertID())
	}
	_ = h.Query("INSERT INTO `t` (`v`) VALUES ('de novo')")
	if h.LastInsertID() != 8 {
		t.Errorf("insert ID after the next Query = %d, want 8", h.LastInsertID())
	}
}
