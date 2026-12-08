// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "fmt"

// VersionDatabase is the last migration target. The shipped SQLite schema at
// version 26 is accepted as-is.
const VersionDatabase = 25

// UpdateDatabase applies one migration and returns its version, or zero when done.
func (m *Manager) UpdateDatabase() uint32 {
	version, err := m.updateDatabase()
	if err != nil {
		m.log.Error(err.Error())
	}
	return version
}

func (m *Manager) updateDatabase() (uint32, error) {
	version := m.GetDatabaseVersion()
	if version == 22 && m.cfg.Bcrypt {
		if err := m.migrate22Bcrypt(); err != nil {
			return 0, fmt.Errorf("migrate database 22 to 23: %w", err)
		}
		return 23, nil
	}
	next := m.updateLegacyDatabase(version)
	if next == 0 {
		return 0, nil
	}
	value, found, err := databaseConfigString(m.db, "db_version")
	if err != nil {
		return 0, fmt.Errorf("migrate database %d to %d: read db_version: %w", version, next, err)
	}
	if !found || atoll(value) != int64(next) {
		return 0, fmt.Errorf("migrate database %d to %d: db_version did not advance (read %q)", version, next, value)
	}
	return next, nil
}

func (m *Manager) updateLegacyDatabase(version int32) uint32 {
	switch version {
	case 22:
		return m.migrate22()
	case 23:
		return m.migrate23()
	case 24:
		return m.migrate24()
	default:
		return m.updateEarlyDatabase(version)
	}
}

func (m *Manager) step(format string, n int) {
	m.log.Info(fmt.Sprintf(format, n))
}

// Legacy migration failures are logged by the driver and otherwise ignored.
func (m *Manager) run(list ...string) {
	for _, q := range list {
		_ = m.db.Query(q)
	}
}

func (m *Manager) done(to int, list ...string) uint32 {
	m.step("> Updating database to version: %d...", to)
	m.run(list...)
	m.RegisterDatabaseConfigInt("db_version", int32(to))
	return uint32(to)
}

func (m *Manager) isSQLite() bool { return m.db.Engine() == EngineSQLite }
func (m *Manager) isMySQL() bool  { return m.db.Engine() == EngineMySQL }

func (m *Manager) byEngine(mysql, sqlite []string) []string {
	switch m.db.Engine() {
	case EngineMySQL:
		return mysql
	case EngineSQLite:
		return sqlite
	}
	return nil
}

func forEachRow(r Result, f func(Result)) {
	if r == nil {
		return
	}
	for {
		f(r)
		if !r.Next() {
			break
		}
	}
	r.Close()
}

func (m *Manager) store(q string) Result {
	r, _ := m.db.StoreQuery(q)
	return r
}

func b01(c bool) int {
	if c {
		return 1
	}
	return 0
}

func (m *Manager) migrate23() uint32 {
	m.step("> Updating database to version %d...", 24)
	q := "ALTER TABLE `guilds` ADD `checkdata` "
	if m.isSQLite() {
		q += "INTEGER NOT NULL;"
	} else {
		q += "INT NOT NULL AFTER `creationdata`;"
	}
	_ = m.db.Query(q)
	m.RegisterDatabaseConfigInt("db_version", 24)
	return 24
}

func (m *Manager) migrate24() uint32 {
	m.step("> Updating database to version %d...", 25)
	switch m.db.Engine() {
	case EngineSQLite:
		return m.migrate24SQLite()
	case EngineMySQL:
		return m.migrate24MySQL()
	default:
		return 0
	}
}

func (m *Manager) migrate24SQLite() uint32 {
	tx, err := m.db.NewScope().Begin()
	if err != nil {
		return 0
	}
	defer tx.Rollback()
	var marker string
	var found bool
	if m.cfg.Bcrypt {
		marker, found, err = databaseConfigString(tx, "encryption")
		if err != nil {
			return 0
		}
	}
	// Replace the catalog atomically on SQLite.
	if tx.Query("DROP TABLE `server_config`;") != nil ||
		tx.Query("CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL DEFAULT '', `value` VARCHAR(255) NOT NULL DEFAULT '', UNIQUE (`config`));") != nil {
		return 0
	}
	if m.cfg.Bcrypt {
		if found {
			if _, err := tx.Exec("INSERT INTO `server_config` VALUES (?, ?)", "encryption", marker); err != nil {
				return 0
			}
		}
	} else if registerInt(tx, "encryption", m.cfg.Encryption) != nil {
		return 0
	}
	if registerInt(tx, "db_version", 25) != nil || tx.Commit() != nil {
		return 0
	}
	return 25
}

func (m *Manager) migrate24MySQL() uint32 {
	// MySQL ALTER TABLE commits implicitly. Retrying is safe if the marker write fails.
	if m.db.Query("ALTER TABLE `server_config` CHANGE `value` `value` VARCHAR(255) NOT NULL DEFAULT '';") != nil ||
		registerInt(m.db, "db_version", 25) != nil {
		return 0
	}
	return 25
}
