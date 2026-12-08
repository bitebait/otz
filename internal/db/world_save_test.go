// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

type migrationLockConnector struct {
	driver.Connector
	retry chan struct{}
}

func (c migrationLockConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &migrationLockConn{Conn: conn, retry: c.retry}, nil
}

type migrationLockConn struct {
	driver.Conn
	retry  chan struct{}
	probes int
}

func (c *migrationLockConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.HasPrefix(q, "SELECT GET_LOCK(") {
		if !strings.HasSuffix(q, ", 0)") {
			return nil, fmt.Errorf("migration lock acquired with a blocking query: %q", q)
		}
		c.probes++
		if c.probes == 2 {
			close(c.retry)
		}
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

func TestWorldSaveMySQLRetriesHeldMigrationLock(t *testing.T) {
	opts := mysqlOptions(t)
	opts.Name = ""
	admin, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	opts.Name = "migration_" + strings.ToLower(rand.Text())
	if err := admin.Query("CREATE DATABASE `" + opts.Name + "`"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Query("DROP DATABASE `" + opts.Name + "`"); err != nil {
			t.Error(err)
		}
	})

	d, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	holder, err := d.BeginContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()

	const lock = "CONCAT('tfs3777:tile_fk:', MD5(LOWER(DATABASE())))"
	if got := count(t, holder, "SELECT GET_LOCK("+lock+", 0) AS n"); got != 1 {
		t.Fatalf("acquire test lock = %d, want 1", got)
	}

	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.DBName = opts.User, opts.Pass, opts.Name
	cfg.Net, cfg.Addr, err = ResolveMySQLEndpoint(opts.Host, opts.Port)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ReadTimeout, cfg.WriteTimeout = opts.ReadTimeout, opts.WriteTimeout
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	retry := make(chan struct{})
	pool := sql.OpenDB(migrationLockConnector{Connector: connector, retry: retry})
	peer := newCore(&mysqlDialect{}, pool, &opts)
	t.Cleanup(func() { _ = peer.Close() })

	done := make(chan error, 1)
	go func() { done <- EnsureWorldSaveSchema(peer) }()
	select {
	case err := <-done:
		t.Fatalf("migration returned without retrying the held lock: %v", err)
	case <-retry:
	case <-time.After(30 * time.Second):
		t.Fatal("migration did not retry the held lock")
	}
	if got := count(t, holder, "SELECT RELEASE_LOCK("+lock+") AS n"); got != 1 {
		t.Fatalf("release test lock = %d, want 1", got)
	}
	if err := <-done; err != nil {
		t.Fatalf("migrate after releasing lock: %v", err)
	}
}
