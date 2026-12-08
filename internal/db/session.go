// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "sync"

// Session owns legacy transactions and provides scopes for the same caller.
type Session interface {
	DB
	NewScope() Scope
	InTransaction() bool
}

// NewSession isolates legacy transactions from other owners of the pool.
// The caller must end the transaction even if the script fails.
func NewSession(d Source) Session {
	root := d.NewScope()
	return &sessionDB{
		dbSettings: root,
		source:     d,
		sqlSession: &sqlSession{base: root, begin: func() (Tx, error) { return d.NewScope().Begin() }},
	}
}

type sessionDB struct {
	dbSettings
	*sqlSession
	source Source
}

// TableExists checks the catalog using the active session transaction when one exists.
func (s *sessionDB) TableExists(name string) bool { return tableExists(s, s.Engine(), name) }

// InTransaction reports whether the legacy session currently holds a transaction.
func (s *sessionDB) InTransaction() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tx != nil
}

// NewScope joins the current session transaction when present or opens an independent scope otherwise.
func (s *sessionDB) NewScope() Scope {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.tx == nil {
		return s.source.NewScope()
	}
	return sessionScope{sqlStatements: s.tx, dbSettings: s.tx}
}

// A scope opened in a legacy transaction may use it but cannot end it.
type sessionScope struct {
	sqlStatements
	dbSettings
	noSessionTx
}

// TableExists looks up a table through the session's reserved transaction.
func (s sessionScope) TableExists(name string) bool { return tableExists(s, s.Engine(), name) }

// Begin rejects nesting inside a scope that borrowed the session transaction.
func (sessionScope) Begin() (Tx, error) { return nil, ErrTxScope }

type sqlSession struct {
	base  sqlStatements
	begin func() (Tx, error)

	mu sync.RWMutex // Keeps the transaction active while session SQL runs.
	tx Tx
}

func (s *sqlSession) statements() sqlStatements {
	if s.tx != nil {
		return s.tx
	}
	return s.base
}

// Query runs raw SQL on the active session transaction or on the base handle.
func (s *sqlSession) Query(q string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statements().Query(q)
}

// StoreQuery reads rows without letting the active session transaction change during the query.
func (s *sqlSession) StoreQuery(q string, args ...any) (Result, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statements().StoreQuery(q, args...)
}

// Exec runs parameterized SQL on the active session transaction or on the base handle.
func (s *sqlSession) Exec(q string, args ...any) (ExecResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statements().Exec(q, args...)
}

// LastInsertID reads the ID from the same statement path the session currently uses.
func (s *sqlSession) LastInsertID() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statements().LastInsertID()
}

// TransBegin reserves the session for one legacy transaction.
func (s *sqlSession) TransBegin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tx != nil {
		return ErrTxScope
	}
	t, err := s.begin()
	s.tx = t
	return err
}

// TransCommit commits the legacy transaction and clears the session's transaction slot.
func (s *sqlSession) TransCommit() error { return s.finish(Tx.Commit) }

// TransRollback rolls back the legacy transaction and clears the session's transaction slot.
func (s *sqlSession) TransRollback() error { return s.finish(Tx.Rollback) }

func (s *sqlSession) finish(end func(Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tx == nil {
		return ErrTxScope
	}
	err := end(s.tx)
	s.tx = nil
	return err
}

// Explicit scopes use Begin and reject legacy transactions.
type noSessionTx struct{}

// TransBegin rejects the legacy transaction API on an explicit scope.
func (noSessionTx) TransBegin() error { return ErrTxScope }

// TransCommit rejects legacy commits on an explicit scope.
func (noSessionTx) TransCommit() error { return ErrTxScope }

// TransRollback rejects legacy rollbacks on an explicit scope.
func (noSessionTx) TransRollback() error { return ErrTxScope }
