// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ContextSource extends a database source with transactions whose lifetime can be bounded by a caller.
type ContextSource interface {
	Source
	BeginContext(context.Context) (Tx, error)
}

type readCommittedWriteKey struct{}

// ReadCommittedWriteContext requests statement-level snapshots for a MySQL write transaction.
func ReadCommittedWriteContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, readCommittedWriteKey{}, true)
}

// BeginContext starts a write transaction whose statements and completion honor cancellation.
func (c *core) BeginContext(parent context.Context) (Tx, error) {
	return c.beginContext(parent, false)
}

// BeginTiming separates connection acquisition from transaction setup.
type BeginTiming struct {
	Acquire  time.Duration
	Begin    time.Duration
	SetupRan bool
}

// BeginMeasuredContext starts a write transaction and measures its setup.
func (c *core) BeginMeasuredContext(ctx context.Context) (Tx, BeginTiming, error) {
	var timing BeginTiming
	tx, err := c.beginTransaction(ctx, false, &timing)
	return tx, timing, err
}

// beginContext wraps the transaction so that SQLite contention waits observe
// the context. A reader keeps its configured wait, but polls in short steps;
// the writer fails fast because its caller retries the whole commit. A reader
// on MySQL or MariaDB opens a read-only REPEATABLE READ transaction.
func (c *core) beginContext(parent context.Context, read bool) (Tx, error) {
	return c.beginTransaction(parent, read, nil)
}

func (c *core) beginTransaction(parent context.Context, read bool, timing *BeginTiming) (Tx, error) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(c.ctx, cancel)
	release := func() {
		stop()
		cancel()
	}
	acquire, cancelAcquire := context.WithTimeout(ctx, c.acquire)
	var started time.Time
	if timing != nil {
		started = time.Now()
	}
	cn, err := c.checkout(acquire)
	if timing != nil {
		timing.Acquire = time.Since(started)
	}
	cancelAcquire()
	if err != nil {
		release()
		return nil, err
	}
	// Explicit transaction commands allow COMMIT itself to observe the deadline.
	command := func(sql string) error {
		_, err := cn.ExecContext(ctx, sql)
		return err
	}
	t := &tx{c: c, cn: cn, runner: cn, ctx: ctx, release: release,
		commit: func() error { return command("COMMIT") }, rollback: func() error { return command("ROLLBACK") }}
	if timing != nil {
		started = time.Now()
	}
	err = t.beginContext(command, read)
	if timing != nil {
		timing.SetupRan = true
		timing.Begin = time.Since(started)
	}
	if err != nil {
		t.discardConn()
		_ = cn.Close()
		release()
		return nil, fmt.Errorf("db: begin transaction: %w", err)
	}
	return t, nil
}

func (t *tx) beginContext(command func(string) error, read bool) error {
	if t.Engine() == EngineSQLite {
		var busyTimeout int64
		if err := t.cn.QueryRowContext(t.ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			return err
		}
		if busyTimeout != 0 {
			if read {
				t.readWait = time.Duration(busyTimeout) * time.Millisecond
			}
			// SQLite's busy handler can outlive the context deadline.
			if err := command("PRAGMA busy_timeout = 0"); err != nil {
				return err
			}
			release := t.release
			t.release = func() {
				if err := command(fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeout)); err != nil {
					t.discardConn()
				}
				release()
			}
		}
	}
	if read && t.Engine() == EngineMySQL {
		if err := command("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ"); err != nil {
			return err
		}
		return command("START TRANSACTION READ ONLY")
	}
	if t.Engine() == EngineMySQL && t.ctx.Value(readCommittedWriteKey{}) == true {
		if err := command("SET TRANSACTION ISOLATION LEVEL READ COMMITTED"); err != nil {
			return err
		}
	}
	return command("BEGIN")
}

// IsWriteContention recognizes lock conflicts and deadlocks that can justify retrying an entire write transaction.
func IsWriteContention(err error) bool {
	var sq *sqlite.Error
	if errors.As(err, &sq) {
		code := sq.Code() & 0xff
		return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
	}
	var my *mysql.MySQLError
	return errors.As(err, &my) && (my.Number == 1205 || my.Number == 1213)
}

// EnsureWorldSaveMarker installs the per-world transaction marker when missing.
func EnsureWorldSaveMarker(d DB) error {
	if !d.TableExists("world_save_commits") {
		q := "CREATE TABLE IF NOT EXISTS `world_save_commits` (`world_id` INTEGER NOT NULL PRIMARY KEY, `operation_id` VARCHAR(32) NOT NULL)"
		if d.Engine() == EngineMySQL {
			q += " ENGINE=InnoDB"
		}
		if err := d.Query(q); err != nil {
			return fmt.Errorf("db: create world save marker: %w", err)
		}
	}
	return nil
}

// EnsureWorldSaveSchema installs the save marker and scopes the legacy tile cascade.
func EnsureWorldSaveSchema(d Source) error {
	if err := EnsureWorldSaveMarker(d); err != nil {
		return err
	}
	var err error
	switch d.Engine() {
	case EngineSQLite:
		err = scopeSQLiteTileDelete(d)
	case EngineMySQL:
		err = scopeMySQLTileDelete(d)
	}
	if err != nil {
		return fmt.Errorf("db: scope tile item deletion to its world: %w", err)
	}
	return nil
}

func scopeSQLiteTileDelete(d Source) error {
	r, err := d.StoreQuery("SELECT `sql` FROM `sqlite_master` WHERE `type` = 'trigger' AND `name` = 'ondelete_tiles'")
	if err != nil || r == nil {
		return err
	}
	stmt := r.String("sql")
	r.Close()
	stmt = strings.NewReplacer("`", "", `"`, "").Replace(strings.ToLower(strings.Join(strings.Fields(stmt), "")))
	if strings.TrimSuffix(stmt, ";") != "createtriggerondelete_tilesbeforedeleteontilesforeachrowbegindeletefromtile_itemswheretile_id=old.id;end" {
		return nil
	}
	tx, err := d.NewScope().Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.Query("DROP TRIGGER `ondelete_tiles`"); err != nil {
		return err
	}
	if err := tx.Query(sqliteTileDeleteTrigger); err != nil {
		return err
	}
	return tx.Commit()
}

func scopeMySQLTileDelete(d Source) error {
	c, ok := d.(*core)
	if !ok {
		return errors.New("tile item migration requires a MySQL connection pool")
	}
	cn, err := c.conn()
	if err != nil {
		return err
	}
	// Closing the physical connection releases the session lock even if a query fails.
	defer func() {
		_ = cn.Raw(func(any) error { return driver.ErrBadConn })
		_ = cn.Close()
	}()
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	// A server-side wait could exceed the connection's read timeout.
	const lock = "SELECT GET_LOCK(CONCAT('tfs3777:tile_fk:', MD5(LOWER(DATABASE()))), 0)"
	for {
		var acquired int
		if err := cn.QueryRowContext(ctx, lock).Scan(&acquired); err != nil {
			return fmt.Errorf("acquire tile item migration lock: %w", err)
		}
		if acquired == 1 {
			return migrateMySQLTileDelete(c.ctx, cn)
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("acquire tile item migration lock: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

func migrateMySQLTileDelete(ctx context.Context, cn *sql.Conn) error {
	drops, scoped, err := mysqlTileForeignKeys(ctx, cn)
	if err != nil {
		return err
	}
	if !scoped {
		if len(drops) == 0 {
			const tables = `SELECT COUNT(*) FROM information_schema.COLUMNS c
				JOIN information_schema.TABLES t USING (TABLE_SCHEMA, TABLE_NAME)
				WHERE c.TABLE_SCHEMA = DATABASE() AND c.TABLE_NAME IN ('tile_items', 'tiles')
				AND c.COLUMN_NAME = 'world_id' AND t.ENGINE = 'InnoDB'`
			var count int
			if err := cn.QueryRowContext(ctx, tables).Scan(&count); err != nil {
				return err
			}
			if count != 2 {
				return nil
			}
		}
		// Install the replacement before dropping the old key so every step keeps a constraint.
		const add = "ALTER TABLE `tile_items` ADD FOREIGN KEY (`tile_id`, `world_id`) REFERENCES `tiles` (`id`, `world_id`) ON DELETE CASCADE"
		if _, err := cn.ExecContext(ctx, add); err != nil {
			return fmt.Errorf("add world-scoped tile foreign key: %w", err)
		}
	}
	if len(drops) != 0 {
		if _, err := cn.ExecContext(ctx, "ALTER TABLE `tile_items` "+strings.Join(drops, ", ")); err != nil {
			return fmt.Errorf("drop legacy tile foreign keys: %w", err)
		}
	}
	return nil
}

func mysqlTileForeignKeys(ctx context.Context, cn *sql.Conn) (drops []string, scoped bool, err error) {
	const query = `SELECT k.CONSTRAINT_NAME, COUNT(*) = 1 AS legacy
		FROM information_schema.KEY_COLUMN_USAGE k
		JOIN information_schema.REFERENTIAL_CONSTRAINTS r
		ON r.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME AND r.TABLE_NAME = k.TABLE_NAME
		WHERE k.TABLE_SCHEMA = DATABASE() AND k.TABLE_NAME = 'tile_items'
		AND k.REFERENCED_TABLE_SCHEMA = DATABASE() AND k.REFERENCED_TABLE_NAME = 'tiles'
		GROUP BY k.CONSTRAINT_NAME, r.DELETE_RULE
		HAVING SUM(k.COLUMN_NAME = 'tile_id' AND k.REFERENCED_COLUMN_NAME = 'id') = 1
		AND (COUNT(*) = 1 OR (COUNT(*) = 2 AND r.DELETE_RULE = 'CASCADE'
		AND SUM(k.COLUMN_NAME = 'world_id' AND k.REFERENCED_COLUMN_NAME = 'world_id') = 1))`
	rows, err := cn.QueryContext(ctx, query)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		var legacy bool
		if err := rows.Scan(&name, &legacy); err != nil {
			return nil, false, err
		}
		if legacy {
			drops = append(drops, "DROP FOREIGN KEY `"+strings.ReplaceAll(name, "`", "``")+"`")
		} else {
			scoped = true
		}
	}
	return drops, scoped, rows.Err()
}
