// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type dialect interface {
	engine() Engine
	resultName() string
	// prepare applies the dialect's SQL rules before calling the driver.
	prepare(sql string) (string, error)
	// logError uses the original server's error messages.
	logError(log *slog.Logger, sql string, err error, prefix ...string)
	escapeString(s string) string
	escapeBlob(b []byte) string
	stringComparer() string
	updateLimiter() string
	multiInsert() bool
}

// core borrows a connection per operation. SQLite uses a single connection
// to match the original database lock.
type core struct {
	*sqlSession
	d       dialect
	pool    *sql.DB
	log     *slog.Logger
	acquire time.Duration

	lastID  atomic.Uint64 // Only the root Query updates Lua's db.lastInsertId.
	lastUse atomic.Int64  // Elapsed nanoseconds since opened.
	closed  atomic.Bool

	opened time.Time
	ctx    context.Context // Lifetime of the open handle and its transactions.
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newCore(d dialect, pool *sql.DB, o *Options) *core {
	ctx, cancel := context.WithCancel(context.Background())
	c := &core{d: d, pool: pool, log: o.logger(), acquire: o.acquireTimeout(), opened: time.Now(), ctx: ctx, cancel: cancel}
	c.sqlSession = &sqlSession{base: coreStatements{c}, begin: c.begin}
	c.touch()
	return c
}

func (c *core) touch() { c.lastUse.Store(int64(time.Since(c.opened))) }

type runner interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func (c *core) conn() (*sql.Conn, error) {
	ctx, cancel := context.WithTimeout(c.ctx, c.acquire)
	defer cancel()
	return c.checkout(ctx)
}

func (c *core) checkout(ctx context.Context) (*sql.Conn, error) {
	if c.closed.Load() {
		return nil, ErrClosed
	}
	cn, err := c.pool.Conn(ctx)
	if err != nil {
		if c.closed.Load() {
			return nil, ErrClosed
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w after %v: %w", ErrBusy, c.acquire, err)
		}
		return nil, fmt.Errorf("db: no connection available: %w", err)
	}
	// Close may release the keepalive connection while this wait is in
	// progress. A connection delivered after the handle is closed must not
	// run the statement.
	if c.closed.Load() {
		_ = cn.Close()
		return nil, ErrClosed
	}
	return cn, nil
}

func (c *core) prepare(q string) (string, error) {
	if c.closed.Load() {
		return "", ErrClosed
	}
	c.touch()
	p, err := c.d.prepare(q)
	if err != nil {
		c.d.logError(c.log, q, err)
		return "", fmt.Errorf("db: prepare statement: %w", err)
	}
	return p, nil
}

func (c *core) doQuery(ctx context.Context, r runner, last *atomic.Uint64, q string) error {
	p, err := c.prepare(q)
	if err != nil {
		return err
	}
	res, err := r.ExecContext(ctx, p)
	if err != nil {
		c.logStatementError(r, q, err)
		return fmt.Errorf("db: execute query: %w", err)
	}
	c.record(last, res)
	return nil
}

func (c *core) doStore(ctx context.Context, r runner, q string, args []any) (Result, error) {
	res, failed, err := c.tryStore(ctx, r, q, args)
	if failed != nil {
		c.logStatementError(r, q, failed)
	}
	return res, err
}

// tryStore runs a read without logging it. failed is the statement error that
// the caller must report once; prepare errors are logged here already.
func (c *core) tryStore(ctx context.Context, r runner, q string, args []any) (_ Result, failed, err error) {
	p, err := c.prepare(q)
	if err != nil {
		return nil, nil, err
	}
	if len(args) == 1 {
		if value, ok := args[0].(TextProtocolInt64); ok && c.Engine() == EngineMySQL {
			p, args = bindMySQLTextInt(p, value, args)
		}
	}
	rows, err := r.QueryContext(ctx, p, args...)
	if err != nil {
		return nil, err, fmt.Errorf("db: query rows: %w", err)
	}
	buffered, err := readResult(rows, c.d.resultName(), c.log)
	if err != nil {
		return nil, err, fmt.Errorf("db: read query result: %w", err)
	}
	if buffered == nil {
		return nil, nil, nil
	}
	return buffered, nil, nil
}

// TextProtocolInt64 binds a lone trailing MySQL read parameter as a decimal integer.
// It avoids preparing a one-use statement and binds normally on other engines.
type TextProtocolInt64 int64

func bindMySQLTextInt(query string, value TextProtocolInt64, args []any) (string, []any) {
	prefix, ok := strings.CutSuffix(query, "?")
	if !ok || strings.Contains(prefix, "?") {
		return query, args
	}
	return prefix + strconv.FormatInt(int64(value), 10), nil
}

func (c *core) doExec(ctx context.Context, r runner, last *atomic.Uint64, q string, args []any) (ExecResult, error) {
	p, err := c.prepare(q)
	if err != nil {
		return nil, err
	}
	res, err := r.ExecContext(ctx, p, args...)
	if err != nil {
		c.logStatementError(r, q, err)
		return nil, fmt.Errorf("db: execute statement: %w", err)
	}
	return c.record(last, res), nil
}

func (c *core) logStatementError(r runner, q string, err error) {
	if r, ok := r.(*connRunner); ok && r.checkoutFailed {
		c.log.Error("db: " + err.Error())
		return
	}
	c.d.logError(c.log, q, err)
}

// record uses the executing connection's result. A transaction tracks IDs from
// Query and Exec, while the root only tracks Query.
func (c *core) record(last *atomic.Uint64, res sql.Result) ExecResult {
	er := execResult{}
	if id, err := res.LastInsertId(); err == nil {
		er.id = id
		if last != nil {
			last.Store(uint64(id))
		}
	}
	if n, err := res.RowsAffected(); err == nil {
		er.rows = n
	}
	return er
}

type execResult struct{ id, rows int64 }

// LastInsertID returns the ID reported for this statement.
func (e execResult) LastInsertID() int64 { return e.id }

// RowsAffected returns the driver's affected row count for this statement.
func (e execResult) RowsAffected() int64 { return e.rows }

// coreStatements bypasses the legacy session, including for explicit scopes.
type coreStatements struct{ *core }

// connRunner keeps the successful connection until the result has been read.
type connRunner struct {
	*core
	conn           *sql.Conn
	checkoutFailed bool
	sessionDirty   bool // The statement may have changed per-connection state.
}

func runOnConn[T any](ctx context.Context, r *connRunner, run func(*sql.Conn) (T, error)) (T, error) {
	acquireCtx, cancel := context.WithTimeout(ctx, r.acquire)
	defer cancel()
	var value T
	var err error
	for range 3 {
		cn, checkoutErr := r.checkout(acquireCtx)
		if checkoutErr != nil {
			r.checkoutFailed = true
			return value, checkoutErr
		}
		r.conn = cn
		value, err = run(cn)
		if err == nil {
			return value, nil
		}
		r.release()
		// Drivers return ErrBadConn only if retrying cannot repeat an operation.
		if !errors.Is(err, driver.ErrBadConn) {
			return value, err
		}
	}
	return value, err
}

// ExecContext executes on a checked-out connection and retries only when the driver guarantees safe replay.
func (r *connRunner) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	r.sessionDirty = r.sessionDirty || r.changesSession(q)
	return runOnConn(ctx, r, func(cn *sql.Conn) (sql.Result, error) {
		return cn.ExecContext(ctx, q, args...)
	})
}

// QueryContext keeps the checked-out connection available while the caller reads the rows.
func (r *connRunner) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	r.sessionDirty = r.sessionDirty || r.changesSession(q)
	return runOnConn(ctx, r, func(cn *sql.Conn) (*sql.Rows, error) {
		return cn.QueryContext(ctx, q, args...)
	})
}

func (r *connRunner) release() {
	if r.conn != nil {
		if r.sessionDirty {
			discardConn(r.conn)
		}
		r.conn.Close()
		r.conn = nil
	}
}

// changesSession reports whether q can leave per-connection state on MySQL.
func (c *core) changesSession(q string) bool {
	return c.d.engine() == EngineMySQL && changesSessionState(q)
}

// discardConn makes the pool close cn instead of reusing it.
func discardConn(cn *sql.Conn) {
	_ = cn.Raw(func(any) error { return driver.ErrBadConn })
}

// Query runs SQL outside the legacy session and records its insert ID.
func (c coreStatements) Query(q string) error {
	r := connRunner{core: c.core}
	defer r.release()
	return c.doQuery(c.ctx, &r, &c.lastID, q)
}

// StoreQuery buffers rows from an independent connection before returning it to the pool.
func (c coreStatements) StoreQuery(q string, args ...any) (Result, error) {
	r := connRunner{core: c.core}
	defer r.release()
	return c.doStore(c.ctx, &r, q, args)
}

// Exec executes a parameterized statement outside the legacy session and returns its result directly.
func (c coreStatements) Exec(q string, args ...any) (ExecResult, error) {
	r := connRunner{core: c.core}
	defer r.release()
	return c.doExec(c.ctx, &r, nil, q, args)
}

func (c *core) begin() (Tx, error) {
	return c.beginWithOptions(nil)
}

func (c *core) beginWithOptions(options *sql.TxOptions) (Tx, error) {
	r := connRunner{core: c}
	defer r.release()
	stx, err := runOnConn(c.ctx, &r, func(cn *sql.Conn) (*sql.Tx, error) {
		return cn.BeginTx(c.ctx, options)
	})
	if err != nil {
		if r.checkoutFailed {
			c.log.Error("db: " + err.Error())
			return nil, err
		}
		c.log.Error("db: BEGIN failed: " + err.Error())
		return nil, fmt.Errorf("db: begin transaction: %w", err)
	}
	t := &tx{c: c, cn: r.conn, runner: stx, ctx: c.ctx, commit: stx.Commit, rollback: stx.Rollback}
	r.conn = nil
	return t, nil
}

// EscapeString quotes text according to the engine's string literal rules.
func (c *core) EscapeString(s string) string { return c.d.escapeString(s) }

// EscapeBlob encodes binary data as an engine-specific SQL literal.
func (c *core) EscapeBlob(b []byte) string { return c.d.escapeBlob(b) }

// StringComparer returns the engine's SQL operator for text comparisons.
func (c *core) StringComparer() string { return c.d.stringComparer() }

// UpdateLimiter returns the SQL suffix used to limit an update when the engine supports it.
func (c *core) UpdateLimiter() string { return c.d.updateLimiter() }

// MultiInsert reports whether one statement may insert multiple rows.
func (c *core) MultiInsert() bool { return c.d.multiInsert() }

// Connected reports whether the handle is still open.
func (c *core) Connected() bool { return !c.closed.Load() }

// TableExists checks the active database catalog for the named table.
func (c *core) TableExists(name string) bool { return tableExists(c, c.Engine(), name) }

// Engine identifies the backend that supplies this handle's SQL dialect.
func (c *core) Engine() Engine { return c.d.engine() }

// LastInsertID returns the last insert ID recorded by SQL outside the legacy session.
func (c coreStatements) LastInsertID() uint64 { return c.lastID.Load() }

// Close stops keepalive and closes the pool. Later operations return ErrClosed.
func (c *core) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	c.cancel()
	_ = c.TransRollback()
	c.wg.Wait()
	return c.pool.Close()
}

func (c *core) startKeepAlive(every time.Duration) {
	if every <= 0 {
		return
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-t.C:
				if time.Since(c.opened)-time.Duration(c.lastUse.Load()) > every {
					ctx, cancel := context.WithTimeout(c.ctx, every)
					_ = c.pool.PingContext(ctx)
					cancel()
				}
			}
		}
	}()
}

type tx struct {
	noSessionTx
	c        *core
	cn       *sql.Conn
	runner   runner
	ctx      context.Context
	release  func()
	commit   func() error
	rollback func() error
	mu       sync.Mutex // Serializes SQL with transaction completion.
	done     bool
	dirty    bool // A statement may have changed per-connection state.
	lastID   atomic.Uint64
	readWait time.Duration // SQLite contention budget for reads; zero fails at once.
}

// Query runs SQL on the transaction and records its insert ID before another caller can use the transaction.
func (t *tx) Query(q string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return sql.ErrTxDone
	}
	t.dirty = t.dirty || t.c.changesSession(q)
	return t.c.doQuery(t.ctx, t.runner, &t.lastID, q)
}

// StoreQuery reads through the transaction and honors its SQLite read wait budget.
func (t *tx) StoreQuery(q string, args ...any) (Result, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return nil, sql.ErrTxDone
	}
	t.dirty = t.dirty || t.c.changesSession(q)
	return t.storeWaiting(q, args)
}

// sqliteReadWaitHook runs after a busy read and before the poll sleeps.
// It holds the transaction lock, so the hook must not block or use that tx.
var sqliteReadWaitHook atomic.Value // func()

func noteSQLiteReadWait() {
	fn, _ := sqliteReadWaitHook.Load().(func())
	if fn != nil {
		fn()
	}
}

// SetSQLiteReadWaitHook installs fn for tests that must cancel only after
// SQLite has already reported SQLITE_BUSY or SQLITE_LOCKED. Pass nil to clear.
func SetSQLiteReadWaitHook(fn func()) {
	if fn == nil {
		sqliteReadWaitHook.Store(func() {})
		return
	}
	sqliteReadWaitHook.Store(fn)
}

// storeWaiting polls a read that SQLite rejects as busy, so cancellation ends
// the wait. Once a read succeeded the view is held and no later read is busy.
// Only the final failure is logged; a busy attempt that is retried is not an error.
// A cancel that lands inside the next query used to drop the busy error and
// surface a bare context.Canceled. The earlier busy error stays attached.
func (t *tx) storeWaiting(q string, args []any) (Result, error) {
	deadline := time.Now().Add(t.readWait)
	var busyErr, busyCause error
	for delay := time.Millisecond; ; delay = min(delay*2, 25*time.Millisecond) {
		if busyErr != nil {
			if ctxErr := t.ctx.Err(); ctxErr != nil {
				return t.finishReadWait(q, busyCause, busyErr, ctxErr)
			}
		}
		r, failed, err := t.c.tryStore(t.ctx, t.runner, q, args)
		if err == nil {
			return r, nil
		}
		contended := failed != nil && IsWriteContention(failed)
		if contended {
			busyErr, busyCause = err, failed
		}
		if busyErr != nil && !contended {
			if ctxErr := t.ctx.Err(); ctxErr != nil {
				return t.finishReadWait(q, busyCause, busyErr, ctxErr)
			}
		}
		if !contended || t.readWait == 0 || time.Now().Add(delay).After(deadline) {
			if failed != nil {
				t.c.logStatementError(t.runner, q, failed)
			}
			return nil, err
		}
		noteSQLiteReadWait()
		select {
		case <-t.ctx.Done():
			return t.finishReadWait(q, failed, err, t.ctx.Err())
		case <-time.After(delay):
		}
	}
}

func (t *tx) finishReadWait(q string, cause, busy, ctxErr error) (Result, error) {
	t.c.logStatementError(t.runner, q, cause)
	return nil, fmt.Errorf("%w (read wait ended: %w)", busy, ctxErr)
}

// Exec executes a parameterized statement and updates the transaction's insert ID.
func (t *tx) Exec(q string, args ...any) (ExecResult, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return nil, sql.ErrTxDone
	}
	t.dirty = t.dirty || t.c.changesSession(q)
	return t.c.doExec(t.ctx, t.runner, &t.lastID, q, args)
}

// Begin rejects nested transactions on the reserved connection.
func (t *tx) Begin() (Tx, error) { return nil, ErrTxScope }

// EscapeString quotes text using the dialect of the reserved connection.
func (t *tx) EscapeString(s string) string { return t.c.d.escapeString(s) }

// EscapeBlob encodes binary data using the dialect of the reserved connection.
func (t *tx) EscapeBlob(b []byte) string { return t.c.d.escapeBlob(b) }

// StringComparer returns the text comparison operator for SQL in this transaction.
func (t *tx) StringComparer() string { return t.c.d.stringComparer() }

// UpdateLimiter returns the dialect-specific suffix for limiting updates in this transaction.
func (t *tx) UpdateLimiter() string { return t.c.d.updateLimiter() }

// MultiInsert reports whether the transaction's engine supports multi-row inserts.
func (t *tx) MultiInsert() bool { return t.c.d.multiInsert() }

// Connected reports whether the transaction is active on an open handle.
func (t *tx) Connected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.done && t.c.Connected()
}

// TableExists checks the catalog through the transaction so its current schema view is used.
func (t *tx) TableExists(name string) bool { return tableExists(t, t.Engine(), name) }

// Engine identifies the backend of the transaction's reserved connection.
func (t *tx) Engine() Engine { return t.c.d.engine() }

// LastInsertID returns the last insert ID recorded within this transaction.
func (t *tx) LastInsertID() uint64 { return t.lastID.Load() }

// finish runs afterErr with the connection still reserved.
func (t *tx) finish(f func() error, afterErr func()) (ran bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return false, nil
	}
	t.done = true
	err = f()
	if err != nil && afterErr != nil {
		afterErr()
	}
	if t.release != nil {
		t.release()
	}
	if t.dirty {
		t.discardConn()
	}
	_ = t.cn.Close()
	return true, err
}

// Commit cleans up an open transaction before returning the connection to the pool.
func (t *tx) Commit() error {
	return t.commitTransaction(t.commit, t.rollbackAfterFailedCommit)
}

// CommitTiming separates the commit command from rollback after a failed commit.
type CommitTiming struct {
	Commit      time.Duration
	Rollback    time.Duration
	RollbackRan bool
}

// CommitMeasured commits the transaction and measures its commands.
func (t *tx) CommitMeasured() (CommitTiming, error) {
	var timing CommitTiming
	err := t.commitTransaction(func() error {
		started := time.Now()
		err := t.commit()
		timing.Commit = time.Since(started)
		return err
	}, func() {
		started := time.Now()
		t.rollbackAfterFailedCommit()
		timing.Rollback = time.Since(started)
		timing.RollbackRan = true
	})
	return timing, err
}

func (t *tx) commitTransaction(commit func() error, cleanup func()) error {
	ran, err := t.finish(commit, cleanup)
	if !ran {
		return sql.ErrTxDone
	}
	if err != nil {
		t.c.log.Error("db: COMMIT failed: " + err.Error())
		return fmt.Errorf("db: commit transaction: %w", err)
	}
	return nil
}

// SQLite can leave the transaction open after a failed COMMIT, including
// SQLITE_BUSY and deferred foreign-key violations. Roll back on the same
// connection before reusing it. Discard the connection if cleanup fails.
func (t *tx) rollbackAfterFailedCommit() {
	// Cleanup can outlive shutdown but must release or discard the connection.
	cleanup := context.WithoutCancel(t.c.ctx)
	if t.release != nil {
		cleanup = t.ctx
	}
	ctx, cancel := context.WithTimeout(cleanup, 5*time.Second)
	defer cancel()
	_, err := t.cn.ExecContext(ctx, "ROLLBACK")
	switch {
	case err == nil:
		t.c.log.Warn("db: COMMIT failed and left the transaction open; ROLLBACK done before releasing the connection")
	case t.alreadyRolledBack(err):

	default:
		t.c.log.Error("db: ROLLBACK after failed COMMIT failed, discarding the connection: " + err.Error())
		t.discardConn()
	}
}

// Rollback discards pending changes and releases the reserved connection, even if rollback fails.
func (t *tx) Rollback() error {
	ran, err := t.finish(func() error {
		err := t.rollback()
		if err != nil && !t.alreadyRolledBack(err) {
			t.discardConn()
		}
		return err
	}, nil)
	if ran && err != nil {
		// A canceled context makes ROLLBACK fail by design; the connection is discarded.
		if t.ctx.Err() == nil {
			t.c.log.Error("db: ROLLBACK failed: " + err.Error())
		}
		return fmt.Errorf("db: roll back transaction: %w", err)
	}
	return nil
}

func (t *tx) alreadyRolledBack(err error) bool {
	return t.Engine() == EngineSQLite && strings.Contains(err.Error(), "no transaction is active")
}

func (t *tx) discardConn() { discardConn(t.cn) }
