// SPDX-License-Identifier: GPL-3.0-or-later

package db

import "fmt"

// An imported SQLite file can ship player_statements without the guild-war
// tables or players.ip. db_version is not the signal: other playable schemas
// also store 26 and must keep killers without a war column.
//
// INTEGER PRIMARY KEY assigns a row id when the INSERT omits id. A separate
// primary-key constraint does not, and death records write guild_kills that way.
//
// Ending a war credits guilds.balance. Older SQLite files omit that column,
// so startup adds it whenever guilds exists. A file without player_statements
// does not gain the war tables.
//
// A MySQL or MariaDB database that already has player_statements is missing
// those war objects, guilds.balance, and players.ip. Startup creates them.
// A database without player_statements is left unchanged.
const (
	guildWarsTable = "CREATE TABLE IF NOT EXISTS `guild_wars` (" +
		"`id` INTEGER PRIMARY KEY," +
		"`guild_id` INT NOT NULL," +
		"`enemy_id` INT NOT NULL," +
		"`begin` BIGINT NOT NULL DEFAULT '0'," +
		"`end` BIGINT NOT NULL DEFAULT '0'," +
		"`frags` INT NOT NULL DEFAULT '0'," +
		"`payment` BIGINT NOT NULL DEFAULT '0'," +
		"`guild_kills` INT NOT NULL DEFAULT '0'," +
		"`enemy_kills` INT NOT NULL DEFAULT '0'," +
		"`status` TINYINT(1) NOT NULL DEFAULT '0'," +
		"FOREIGN KEY (`guild_id`) REFERENCES `guilds`(`id`)," +
		"FOREIGN KEY (`enemy_id`) REFERENCES `guilds`(`id`))"

	guildKillsTable = "CREATE TABLE IF NOT EXISTS `guild_kills` (" +
		"`id` INTEGER PRIMARY KEY," +
		"`guild_id` INT NOT NULL," +
		"`war_id` INT NOT NULL," +
		"`death_id` INT NOT NULL)"

	playersIPColumn          = "ALTER TABLE `players` ADD `ip` varchar(17) NOT NULL DEFAULT '0'"
	killersWarColumn         = "ALTER TABLE `killers` ADD `war` BIGINT NOT NULL DEFAULT 0"
	sqliteGuildBalanceColumn = "ALTER TABLE `guilds` ADD `balance` INTEGER NOT NULL DEFAULT 0"

	mysqlGuildBalanceColumn = "ALTER TABLE `guilds` ADD `balance` BIGINT UNSIGNED NOT NULL DEFAULT 0"
	mysqlKillersWarColumn   = "ALTER TABLE `killers` ADD `war` INT NOT NULL DEFAULT 0"
	mysqlGuildWarsTable     = "CREATE TABLE IF NOT EXISTS `guild_wars` (" +
		"`id` INT NOT NULL AUTO_INCREMENT," +
		"`guild_id` INT NOT NULL," +
		"`enemy_id` INT NOT NULL," +
		"`begin` BIGINT NOT NULL DEFAULT 0," +
		"`end` BIGINT NOT NULL DEFAULT 0," +
		"`frags` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`payment` BIGINT UNSIGNED NOT NULL DEFAULT 0," +
		"`guild_kills` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`enemy_kills` INT UNSIGNED NOT NULL DEFAULT 0," +
		"`status` TINYINT(1) UNSIGNED NOT NULL DEFAULT 0," +
		"PRIMARY KEY (`id`)," +
		"KEY `status` (`status`)," +
		"KEY `guild_id` (`guild_id`)," +
		"KEY `enemy_id` (`enemy_id`)," +
		"FOREIGN KEY (`guild_id`) REFERENCES `guilds` (`id`) ON DELETE CASCADE," +
		"FOREIGN KEY (`enemy_id`) REFERENCES `guilds` (`id`) ON DELETE CASCADE" +
		") ENGINE=InnoDB"
	mysqlGuildKillsTable = "CREATE TABLE IF NOT EXISTS `guild_kills` (" +
		"`id` INT NOT NULL AUTO_INCREMENT," +
		"`guild_id` INT NOT NULL," +
		"`war_id` INT NOT NULL," +
		"`death_id` INT NOT NULL," +
		"PRIMARY KEY (`id`)," +
		"FOREIGN KEY (`guild_id`) REFERENCES `guilds` (`id`) ON DELETE CASCADE," +
		"FOREIGN KEY (`war_id`) REFERENCES `guild_wars` (`id`) ON DELETE CASCADE," +
		"FOREIGN KEY (`death_id`) REFERENCES `player_deaths` (`id`) ON DELETE CASCADE" +
		") ENGINE=InnoDB"
)

func (m *Manager) ensureStatementSchema() error {
	if m.TableExists("player_statements") {
		var err error
		if m.isSQLite() {
			err = m.ensureSQLiteStatementObjects()
		} else {
			err = m.ensureMySQLStatementObjects()
		}
		if err != nil {
			return err
		}
	}
	if m.isSQLite() && m.TableExists("guilds") {
		return addColumnIfAbsent(m.db, "guilds", "balance", sqliteGuildBalanceColumn)
	}
	return nil
}

func (m *Manager) ensureMySQLStatementObjects() error {
	if m.TableExists("guilds") {
		if err := addColumnIfAbsent(m.db, "guilds", "balance", mysqlGuildBalanceColumn); err != nil {
			return err
		}
	}
	if !m.TableExists("guild_wars") {
		if err := m.db.Query(mysqlGuildWarsTable); err != nil {
			return fmt.Errorf("db: create guild_wars: %w", err)
		}
	}
	if !m.TableExists("guild_kills") {
		if err := m.db.Query(mysqlGuildKillsTable); err != nil {
			return fmt.Errorf("db: create guild_kills: %w", err)
		}
	}
	if err := addColumnIfAbsent(m.db, "killers", "war", mysqlKillersWarColumn); err != nil {
		return err
	}
	// Login stores the address in players.ip. login_history is not created:
	// this server does not write that table.
	return addColumnIfAbsent(m.db, "players", "ip", playersIPColumn)
}

func (m *Manager) ensureSQLiteStatementObjects() error {
	if !m.TableExists("guild_wars") {
		if err := m.db.Query(guildWarsTable); err != nil {
			return fmt.Errorf("db: create guild_wars: %w", err)
		}
	}
	if !m.TableExists("guild_kills") {
		if err := m.db.Query(guildKillsTable); err != nil {
			return fmt.Errorf("db: create guild_kills: %w", err)
		}
	}
	if err := addColumnIfAbsent(m.db, "players", "ip", playersIPColumn); err != nil {
		return err
	}
	return addColumnIfAbsent(m.db, "killers", "war", killersWarColumn)
}

func addColumnIfAbsent(d Source, table, column, stmt string) error {
	typ, err := d.ColumnType(table, column)
	if err != nil {
		return err
	}
	if typ != "" {
		return nil
	}
	if err := d.Query(stmt); err != nil {
		return fmt.Errorf("db: add %s.%s: %w", table, column, err)
	}
	return nil
}
