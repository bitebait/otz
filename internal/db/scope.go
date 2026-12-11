// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"sync"
)

// scope holds its lock only while updating the reservation, never during pool or SQL calls.
type scope struct {
	noSessionTx
	c *core

	mu      sync.Mutex
	used    bool
	running int
}

// NewScope creates an operation scope that can reserve a transaction independently of the legacy session.
func (c *core) NewScope() Scope { return &scope{c: c} }

func (s *scope) startSQL() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used {
		return ErrTxScope
	}
	s.running++
	return nil
}

func (s *scope) endSQL() {
	s.mu.Lock()
	s.running--
	s.mu.Unlock()
}

// Query runs raw SQL outside the legacy session while preventing a concurrent transaction from claiming the scope.
func (s *scope) Query(q string) error {
	if err := s.startSQL(); err != nil {
		return err
	}
	defer s.endSQL()
	return (coreStatements{s.c}).Query(q)
}

// StoreQuery buffers rows outside the legacy session before giving up the scope's statement slot.
func (s *scope) StoreQuery(q string, args ...any) (Result, error) {
	if err := s.startSQL(); err != nil {
		return nil, err
	}
	defer s.endSQL()
	return (coreStatements{s.c}).StoreQuery(q, args...)
}

// Exec runs parameterized SQL while holding the scope's statement slot.
func (s *scope) Exec(q string, args ...any) (ExecResult, error) {
	if err := s.startSQL(); err != nil {
		return nil, err
	}
	defer s.endSQL()
	return (coreStatements{s.c}).Exec(q, args...)
}

// BeginReadSnapshot holds one view across multiple reads, even when the server
// defaults to READ COMMITTED.
func BeginReadSnapshot(s Scope) (Tx, error) {
	if reader, ok := s.(interface{ BeginReadSnapshot() (Tx, error) }); ok {
		return reader.BeginReadSnapshot()
	}
	if s.Engine() == EngineSQLite {
		return s.Begin()
	}
	return nil, ErrTxScope
}

// BeginReadSnapshotContext is BeginReadSnapshot whose waits, statements and
// completion end with ctx as well as with the database. A scope that cannot
// observe ctx still returns a snapshot, bound to the database's lifetime only.
func BeginReadSnapshotContext(ctx context.Context, s Scope) (Tx, error) {
	if reader, ok := s.(interface {
		BeginReadSnapshotContext(context.Context) (Tx, error)
	}); ok {
		return reader.BeginReadSnapshotContext(ctx)
	}
	return BeginReadSnapshot(s)
}

// BeginReadSnapshotContext reserves the scope for consistent reads and binds the transaction to the supplied context.
func (s *scope) BeginReadSnapshotContext(ctx context.Context) (Tx, error) {
	if err := s.claim(); err != nil {
		return nil, err
	}
	return s.c.beginContext(ctx, true)
}

// BeginReadSnapshot on SQLite reserves one connection whose busy waits end
// when the database closes.
func (s *scope) BeginReadSnapshot() (Tx, error) {
	if s.Engine() == EngineSQLite {
		if err := s.claim(); err != nil {
			return nil, err
		}
		return s.c.beginContext(context.Background(), true)
	}
	return s.begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

// Begin claims the scope for one transaction outside the legacy session.
func (s *scope) Begin() (Tx, error) {
	return s.begin(nil)
}

// BeginReadCommitted starts a write transaction with statement-level snapshots on MySQL.
func BeginReadCommitted(s Scope) (Tx, error) {
	if s.Engine() != EngineMySQL {
		return s.Begin()
	}
	if scope, ok := s.(interface{ BeginReadCommitted() (Tx, error) }); ok {
		return scope.BeginReadCommitted()
	}
	return nil, ErrTxScope
}

// BeginReadCommitted reserves the scope with transaction-local isolation.
func (s *scope) BeginReadCommitted() (Tx, error) {
	if err := s.claim(); err != nil {
		return nil, err
	}
	return s.c.BeginContext(ReadCommittedWriteContext(context.Background()))
}

func (s *scope) begin(options *sql.TxOptions) (Tx, error) {
	if err := s.claim(); err != nil {
		return nil, err
	}
	return s.c.beginWithOptions(options)
}

func (s *scope) claim() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used || s.running != 0 {
		return ErrTxScope
	}
	s.used = true
	return nil
}

// EscapeString quotes text with the handle's dialect without claiming the scope.
func (s *scope) EscapeString(v string) string { return s.c.EscapeString(v) }

// EscapeBlob encodes binary data with the handle's dialect without claiming the scope.
func (s *scope) EscapeBlob(v []byte) string { return s.c.EscapeBlob(v) }

// StringComparer returns the handle's text comparison operator for use in scope SQL.
func (s *scope) StringComparer() string { return s.c.StringComparer() }

// UpdateLimiter returns the engine's update limit suffix for use in scope SQL.
func (s *scope) UpdateLimiter() string { return s.c.UpdateLimiter() }

// MultiInsert reports whether the scope's database supports multi-row insert statements.
func (s *scope) MultiInsert() bool { return s.c.MultiInsert() }

// Connected reports whether the underlying handle remains open.
func (s *scope) Connected() bool { return s.c.Connected() }

// TableExists looks up a table through the scope's own statement path.
func (s *scope) TableExists(name string) bool { return tableExists(s, s.Engine(), name) }

// Engine identifies the backend used by this scope.
func (s *scope) Engine() Engine { return s.c.Engine() }

// LastInsertID returns the ID recorded by the underlying handle outside the legacy session.
func (s *scope) LastInsertID() uint64 { return (coreStatements{s.c}).LastInsertID() }
