// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Engine selects the SQL dialect and catalog operations for a database handle.
type Engine uint8

const (
	EngineNone Engine = iota
	EngineMySQL
	EngineSQLite
)

// String provides the name used to identify the backend.
func (e Engine) String() string {
	switch e {
	case EngineMySQL:
		return "mysql"
	case EngineSQLite:
		return "sqlite"
	}
	return "none"
}

// DB is safe for concurrent use. TransBegin groups SQL on the same handle
// until TransCommit or TransRollback. Use NewSession or Scope for independent owners.
type DB interface {
	sqlStatements
	dbSettings
	TableExists(name string) bool
	TransBegin() error
	TransCommit() error
	TransRollback() error
}

type sqlStatements interface {
	// Query executes raw SQL and logs driver errors.
	Query(sql string) error
	// StoreQuery binds '?' parameters. It returns (nil, nil) for no rows.
	// A result starts on the first row and owns no connection.
	StoreQuery(sql string, args ...any) (Result, error)

	Exec(sql string, args ...any) (ExecResult, error)
	// LastInsertID tracks Query on the root, and Query and Exec in a transaction.
	// Root Exec reports its ID through ExecResult.
	LastInsertID() uint64
}

type dbSettings interface {
	Connected() bool
	EscapeString(s string) string // Includes the surrounding quotes.
	EscapeBlob(b []byte) string
	StringComparer() string // SQLite "LIKE ", MySQL "= ".
	UpdateLimiter() string  // SQLite ";", MySQL " LIMIT 1;".
	MultiInsert() bool      // getParam(DBPARAM_MULTIINSERT)
	Engine() Engine         // getDatabaseEngine()
}

// Source creates independent scopes without reserving connections.
type Source interface {
	DB
	NewScope() Scope
	// ColumnType returns the declared type, or "" for a missing column.
	ColumnType(table, column string) (string, error)
}

// Scope is single-use once Begin reserves a connection.
type Scope interface {
	DB
	Begin() (Tx, error)
}

// Tx allows deferring Rollback because repeated calls and calls after Commit are no-ops.
type Tx interface {
	Scope
	Commit() error
	Rollback() error
}

// Result is used by one goroutine at a time. Column names are case-sensitive.
// Missing columns log an error. Missing or NULL values return zero, "", or nil.
type Result interface {
	Next() bool
	// Int parses the numeric prefix as atoll does. Cast to int32 for getDataInt.

	Int(col string) int64
	String(col string) string
	Blob(col string) []byte // Returns a copy.
	Close()                 // Repeated calls log the original free() warning.
}

// ExecResult gets its insert ID from the connection that executed the statement.
type ExecResult interface {
	LastInsertID() int64
	RowsAffected() int64
}

// Handle owns the connection pool and its keepalive.
type Handle interface {
	ContextSource
	Close() error
}

// Options holds the database settings from config.lua.
type Options struct {
	Type string // sqlType, case-insensitive.
	File string // sqlFile must already exist.

	Host string // sqlHost uses a Unix socket for localhost or an empty host, TCP otherwise.
	Port int
	User string
	Pass string
	Name string

	KeepAlive    time.Duration // sqlKeepAlive in seconds in config.lua. Zero disables idle MySQL pings.
	ReadTimeout  time.Duration // mysqlReadTimeout in seconds in config.lua. Zero is unlimited.
	WriteTimeout time.Duration // mysqlWriteTimeout in seconds in config.lua. Zero is unlimited.
	HouseStorage bool          // houseStorage warns if MySQL max_allowed_packet is below 16776192 bytes.

	// Collation defaults to latin1_swedish_ci to preserve Latin-1 bytes.
	// Escape is byte-based, so only latin1, ascii, and utf8 variants are supported.

	Collation string

	// MaxConns defaults to four for MySQL. SQLite always uses one connection.
	// EffectiveMaxConns resolves both rules.
	MaxConns int

	// AcquireTimeout defaults to 60 seconds, including when SQLite's only connection is busy.

	AcquireTimeout time.Duration

	Logger *slog.Logger // nil uses slog.Default().
}

var (
	ErrUnknownType = errors.New("db: unknown sqlType")
	ErrClosed      = errors.New("db: closed")
	// ErrTxScope covers a reserved or spent scope, Begin during SQL, or nested Begin.

	ErrTxScope = errors.New("db: transaction scope unavailable")
	// ErrBusy means no connection became available within AcquireTimeout.
	ErrBusy = errors.New("db: no connection available (busy)")
)

// EffectiveMaxConns is the pool size Open uses: one for SQLite, MaxConns or four otherwise.
func (o Options) EffectiveMaxConns() int {
	if strings.EqualFold(o.Type, "sqlite") {
		return 1
	}
	if o.MaxConns <= 0 {
		return 4
	}
	return o.MaxConns
}

// Open opens a database handle with the driver selected in the options.
func Open(o Options) (Handle, error) {
	switch strings.ToLower(o.Type) {
	case "mysql":
		return openMySQL(o)
	case "sqlite":
		return openSQLite(o)
	}
	return nil, fmt.Errorf("%w %q", ErrUnknownType, o.Type)
}

func (o *Options) logger() *slog.Logger {
	if o.Logger != nil {
		return o.Logger
	}
	return slog.Default()
}

func (o *Options) acquireTimeout() time.Duration {
	if o.AcquireTimeout > 0 {
		return o.AcquireTimeout
	}
	return 60 * time.Second
}
