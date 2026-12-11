// SPDX-License-Identifier: GPL-3.0-or-later

package dbtest

import (
	"strings"
	"sync"

	"github.com/bitebait/otz/internal/db"
)

// Statement captures a database operation for assertions about SQL and transaction boundaries.
type Statement struct {
	Kind string // "query", "store", "exec", "begin", "commit", "rollback"
	SQL  string // Begin may include a transaction setup command.
	Args []any  // Used only for exec.
	InTx bool
}

// String formats the operation and SQL with a prefix when the operation ran inside a transaction.
func (s Statement) String() string {
	var b strings.Builder
	if s.InTx {
		b.WriteString("tx.")
	}
	b.WriteString(s.Kind)
	if s.SQL != "" {
		b.WriteString(" ")
		b.WriteString(s.SQL)
	}
	return b.String()
}

// Spy records the SQL sent through the source and its transactions.
type Spy struct {
	db.Source
	mu   sync.Mutex
	list []Statement
}

// NewSpy wraps a source so assertions can inspect the operations sent to it.
func NewSpy(d db.Source) *Spy { return &Spy{Source: d} }

func (s *Spy) add(st Statement) {
	s.mu.Lock()
	s.list = append(s.list, st)
	s.mu.Unlock()
}

// Statements returns a snapshot of the recorded operations.
func (s *Spy) Statements() []Statement {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Statement(nil), s.list...)
}

// Reset clears the recording so later assertions can isolate one operation.
func (s *Spy) Reset() {
	s.mu.Lock()
	s.list = nil
	s.mu.Unlock()
}

// Query records raw SQL before forwarding it to the source.
func (s *Spy) Query(q string) error {
	s.add(Statement{Kind: "query", SQL: q})
	return s.Source.Query(q)
}

// StoreQuery records a read and its parameters before forwarding it to the source.
func (s *Spy) StoreQuery(q string, args ...any) (db.Result, error) {
	s.add(Statement{Kind: "store", SQL: q, Args: args})
	return s.Source.StoreQuery(q, args...)
}

// Exec records an execution and its parameters before forwarding it to the source.
func (s *Spy) Exec(q string, args ...any) (db.ExecResult, error) {
	s.add(Statement{Kind: "exec", SQL: q, Args: args})
	return s.Source.Exec(q, args...)
}

// NewScope keeps operations from a new scope in the same recording.
func (s *Spy) NewScope() db.Scope {
	return &spyScope{Scope: s.Source.NewScope(), spy: s}
}

type spyScope struct {
	db.Scope
	spy *Spy
}

// Query records raw SQL executed through an independent scope.
func (s *spyScope) Query(q string) error {
	s.spy.add(Statement{Kind: "query", SQL: q})
	return s.Scope.Query(q)
}

// StoreQuery records a read sent through an independent scope.
func (s *spyScope) StoreQuery(q string, args ...any) (db.Result, error) {
	s.spy.add(Statement{Kind: "store", SQL: q, Args: args})
	return s.Scope.StoreQuery(q, args...)
}

// Exec records a parameterized statement sent through an independent scope.
func (s *spyScope) Exec(q string, args ...any) (db.ExecResult, error) {
	s.spy.add(Statement{Kind: "exec", SQL: q, Args: args})
	return s.Scope.Exec(q, args...)
}

// Begin records the transaction attempt and wraps successful transactions to track their statements.
func (s *spyScope) Begin() (db.Tx, error) {
	return s.begin(s.Scope.Begin, "")
}

// BeginReadCommitted records the isolation command issued by the driver.
func (s *spyScope) BeginReadCommitted() (db.Tx, error) {
	return s.begin(func() (db.Tx, error) { return db.BeginReadCommitted(s.Scope) }, "SET TRANSACTION ISOLATION LEVEL READ COMMITTED")
}

func (s *spyScope) begin(begin func() (db.Tx, error), setup string) (db.Tx, error) {
	s.spy.add(Statement{Kind: "begin", SQL: setup})
	tx, err := begin()
	if err != nil {
		return nil, err
	}
	return &spyTx{Tx: tx, spy: s.spy}, nil
}

type spyTx struct {
	db.Tx
	spy *Spy
}

// Query records raw SQL as part of the transaction before executing it.
func (t *spyTx) Query(q string) error {
	t.spy.add(Statement{Kind: "query", SQL: q, InTx: true})
	return t.Tx.Query(q)
}

// StoreQuery records a read as part of the transaction before forwarding it.
func (t *spyTx) StoreQuery(q string, args ...any) (db.Result, error) {
	t.spy.add(Statement{Kind: "store", SQL: q, Args: args, InTx: true})
	return t.Tx.StoreQuery(q, args...)
}

// Exec records a parameterized statement as part of the transaction before forwarding it.
func (t *spyTx) Exec(q string, args ...any) (db.ExecResult, error) {
	t.spy.add(Statement{Kind: "exec", SQL: q, Args: args, InTx: true})
	return t.Tx.Exec(q, args...)
}

// Commit records the commit attempt before the transaction is finalized.
func (t *spyTx) Commit() error {
	t.spy.add(Statement{Kind: "commit", InTx: true})
	return t.Tx.Commit()
}

// Rollback records the rollback attempt before pending changes are discarded.
func (t *spyTx) Rollback() error {
	t.spy.add(Statement{Kind: "rollback", InTx: true})
	return t.Tx.Rollback()
}
