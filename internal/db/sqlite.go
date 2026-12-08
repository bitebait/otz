// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	sqlite "modernc.org/sqlite"
)

// openSQLite requires an existing file and keeps sqlite3_open defaults:
// DELETE journal, deferred BEGIN, no busy timeout, and synchronous FULL.
// A single connection preserves the original database lock behavior.
func openSQLite(o Options) (Handle, error) {
	log := o.logger()
	if st, err := os.Stat(o.File); err != nil || st.IsDir() {
		return nil, fmt.Errorf("db: SQLite file %q not found", o.File)
	}
	pool, err := sql.Open("sqlite", sqliteDSN(o.File))
	if err == nil {
		pool.SetMaxOpenConns(1)
		pool.SetMaxIdleConns(1)
		err = pool.Ping()
	}
	if err != nil {
		log.Error("Failed to initialize SQLite connection.")
		if pool != nil {
			pool.Close()
		}
		return nil, fmt.Errorf("db: open SQLite %q: %w", o.File, err)
	}
	return newCore(sqliteDialect{}, pool, &o), nil
}

func sqliteDSN(file string) string {
	if abs, err := filepath.Abs(file); err == nil {
		file = abs
	}
	esc := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(file)
	return "file:" + esc
}

type sqliteDialect struct{}

func (sqliteDialect) engine() Engine         { return EngineSQLite }
func (sqliteDialect) resultName() string     { return "SQLiteResult" }
func (sqliteDialect) stringComparer() string { return "LIKE " }
func (sqliteDialect) updateLimiter() string  { return ";" }
func (sqliteDialect) multiInsert() bool      { return false }

var errEmptyStatement = errors.New("not an SQL statement")

// prepare applies _parse before keeping the first statement as sqlite3_prepare does.
func (sqliteDialect) prepare(q string) (string, error) {
	stmt, ok := sqliteFirstStatement(sqliteParse(q))
	if !ok {
		return "", errEmptyStatement
	}
	return stmt, nil
}

// SQLITE_ERROR is reported during preparation with the query. Other errors
// are reported during sqlite3_step, as in the original.
func (sqliteDialect) logError(log *slog.Logger, q string, err error, _ ...string) {
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code()&0xff == 1 || errors.Is(err, errEmptyStatement) {
		log.Error("OTSYS_SQLITE3_PREPARE(): SQLITE ERROR: " + err.Error() + " (" + q + ")")
		return
	}
	log.Error("sqlite3_step(): SQLITE ERROR: " + err.Error())
}

// escapeString doubles quotes without the original %Q buffer truncation.
// It stops at NUL. The original Boost replacements leave LIKE wildcards unchanged.
func (sqliteDialect) escapeString(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "''"
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			b.WriteByte('\'')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('\'')
	return b.String()
}

func (sqliteDialect) escapeBlob(p []byte) string {
	const hex = "0123456789abcdef"
	b := make([]byte, 0, 3+2*len(p))
	b = append(b, 'x', '\'')
	for _, c := range p {
		b = append(b, hex[c>>4], hex[c&15])
	}
	return string(append(b, '\''))
}
