// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

type testDriverConnector func() driver.Conn

func (c testDriverConnector) Connect(context.Context) (driver.Conn, error) { return c(), nil }
func (c testDriverConnector) Driver() driver.Driver                        { return c }
func (c testDriverConnector) Open(string) (driver.Conn, error)             { return c(), nil }

type testDriverConn struct {
	bad     bool
	rowsErr error
	ping    func(context.Context) error
	exec    func(context.Context, string) (driver.Result, error)
	query   func(string, []driver.NamedValue) (driver.Rows, error)
}

func (c testDriverConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c testDriverConn) Close() error                        { return nil }

func (c testDriverConn) Begin() (driver.Tx, error) {
	if c.bad {
		return nil, driver.ErrBadConn
	}
	return noopDriverTx{}, nil
}

func (c testDriverConn) ExecContext(ctx context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	if c.exec != nil {
		return c.exec(ctx, q)
	}
	if c.bad {
		return nil, driver.ErrBadConn
	}
	return driver.RowsAffected(1), nil
}

func (c testDriverConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if c.query != nil {
		return c.query(q, args)
	}
	if c.bad {
		return nil, driver.ErrBadConn
	}
	return failingDriverRows{c.rowsErr}, nil
}

func (c testDriverConn) Ping(ctx context.Context) error { return c.ping(ctx) }

type noopDriverTx struct{}

func (noopDriverTx) Commit() error   { return nil }
func (noopDriverTx) Rollback() error { return nil }

type failingDriverRows struct{ err error }

func (failingDriverRows) Columns() []string { return []string{"id"} }
func (r failingDriverRows) Next([]driver.Value) error {
	if r.err != nil {
		return r.err
	}
	return io.EOF
}
func (failingDriverRows) Close() error { return nil }

func TestTextProtocolInt64_BindsLoneMySQLReadParameter(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dialect   dialect
		args      []any
		query     string
		wantQuery string
		wantArgs  []driver.NamedValue
	}{
		{"decimal owner", &mysqlDialect{}, []any{TextProtocolInt64(4294967295)}, "SELECT ?", "SELECT 4294967295", nil},
		{"normal MySQL parameter", &mysqlDialect{}, []any{int64(7)}, "SELECT ?", "SELECT ?", []driver.NamedValue{{Ordinal: 1, Value: int64(7)}}},
		{"SQLite parameter", &sqliteDialect{}, []any{TextProtocolInt64(-7)}, "SELECT ?", "SELECT ?", []driver.NamedValue{{Ordinal: 1, Value: int64(-7)}}},
		{"other placeholder in SQL", &mysqlDialect{}, []any{TextProtocolInt64(-7)}, "SELECT '?', ?", "SELECT '?', ?", []driver.NamedValue{{Ordinal: 1, Value: int64(-7)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
				return testDriverConn{query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
					if query != tc.wantQuery || !slices.Equal(args, tc.wantArgs) {
						t.Errorf("driver got %q %v, want %q %v", query, args, tc.wantQuery, tc.wantArgs)
					}
					return failingDriverRows{}, nil
				}}
			}))
			d := newCore(tc.dialect, pool, &Options{})
			t.Cleanup(func() { _ = d.Close() })
			if _, err := d.NewScope().StoreQuery(tc.query, tc.args...); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCoreRetriesBadConnections(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*core) error
	}{
		{"Query", func(c *core) error { return c.Query("SELECT 1") }},
		{"StoreQuery", func(c *core) error { _, err := c.StoreQuery("SELECT 1"); return err }},
		{"Exec", func(c *core) error { _, err := c.Exec("DELETE FROM test"); return err }},
		{"Begin", func(c *core) error {
			tx, err := c.NewScope().Begin()
			if err != nil {
				return err
			}
			return tx.Rollback()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dials := 0
			pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
				dials++
				return testDriverConn{bad: dials <= 2}
			}))
			c := newCore(&mysqlDialect{}, pool, &Options{})
			t.Cleanup(func() { _ = c.Close() })
			if err := tc.run(c); err != nil {
				t.Fatal(err)
			}
			if dials != 3 || pool.Stats().InUse != 0 {
				t.Fatalf("dials = %d, in use = %d", dials, pool.Stats().InUse)
			}
		})
	}
}

func TestCoreDoesNotRetryAfterReceivingRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"no matching rows", nil},
		{"driver failure", driver.ErrBadConn},
		{"explicit no rows error", sql.ErrNoRows},
		{"canceled", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dials := 0
			pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
				dials++
				return testDriverConn{rowsErr: tc.err}
			}))
			c := newCore(&mysqlDialect{}, pool, &Options{Logger: quiet})
			t.Cleanup(func() { _ = c.Close() })
			if res, err := c.StoreQuery("SELECT 1"); res != nil || !errors.Is(err, tc.err) {
				t.Errorf("StoreQuery = (%v, %v), want (nil, %v)", res, err, tc.err)
			}
			if dials != 1 {
				t.Errorf("dials = %d, want 1", dials)
			}
		})
	}
}

func TestCoreCloseCancelsKeepAliveAndPendingCheckout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pingStarted := make(chan struct{})
		pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
			return testDriverConn{ping: func(ctx context.Context) error {
				close(pingStarted)
				<-ctx.Done()
				return ctx.Err()
			}}
		}))
		pool.SetMaxOpenConns(1)
		c := newCore(&mysqlDialect{}, pool, &Options{})
		const every = time.Hour
		c.startKeepAlive(every)
		<-pingStarted

		queryDone := make(chan error, 1)
		go func() { queryDone <- c.Query("SELECT 1") }()
		synctest.Wait()

		started := time.Now()
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(started); elapsed != 0 {
			t.Errorf("Close advanced the clock by %v", elapsed)
		}
		if err := <-queryDone; !errors.Is(err, ErrClosed) {
			t.Errorf("blocked query returned %v, want ErrClosed", err)
		}
	})
}

func TestFailedCommitRollbackUsesIndependentDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var executed bool
		pool := sql.OpenDB(testDriverConnector(func() driver.Conn {
			return testDriverConn{exec: func(ctx context.Context, q string) (driver.Result, error) {
				if q != "ROLLBACK" || ctx.Err() != nil {
					t.Fatalf("cleanup received %q with context error %v", q, ctx.Err())
				}
				executed = true
				<-ctx.Done()
				return nil, ctx.Err()
			}}
		}))
		c := newCore(&mysqlDialect{}, pool, &Options{Logger: quiet})
		t.Cleanup(func() { _ = c.Close() })
		cn, err := c.conn()
		if err != nil {
			t.Fatal(err)
		}
		defer cn.Close()

		c.cancel()
		started := time.Now()
		(&tx{c: c, cn: cn}).rollbackAfterFailedCommit()
		if elapsed := time.Since(started); !executed || elapsed != 5*time.Second {
			t.Fatalf("rollback executed=%t after %v, want a 5s cleanup deadline", executed, elapsed)
		}
		if err := cn.Raw(func(any) error { return nil }); !errors.Is(err, sql.ErrConnDone) {
			t.Errorf("connection after cleanup timeout: %v, want sql.ErrConnDone", err)
		}
	})
}
