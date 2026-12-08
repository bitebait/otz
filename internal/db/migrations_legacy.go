// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"fmt"
	"time"
)

func (m *Manager) updateEarlyDatabase(version int32) uint32 {
	switch version {
	case 0:
		return m.migrate0()
	case 1:
		return m.migrate1()
	case 2:
		return m.migrate2()
	case 3:
		return m.migrate3()
	case 4:
		return m.done(5, "ALTER TABLE `player_deaths` ADD `altkilled_by` VARCHAR(255) NOT NULL;")
	case 5:
		return m.migrate5()
	case 6:
		return m.migrate6()
	case 7:
		return m.migrate7()
	case 8:
		return m.done(9, "ALTER TABLE `bans` ADD `statement` VARCHAR(255) NOT NULL;")
	case 9:
		return m.done(10)
	case 10:
		return m.migrate10()
	case 11:
		return m.migrate11()
	case 12:
		return m.done(13,
			"ALTER TABLE `accounts` DROP KEY `group_id`;",
			"ALTER TABLE `players` DROP KEY `group_id`;",
			"DROP TABLE `groups`;")
	case 13:
		return m.migrate13()
	case 14:
		return m.migrate14()
	case 15:
		return m.migrate15()
	case 16:
		return m.migrate16()
	case 17:
		return m.migrate17()
	case 18:
		return m.migrate18()
	case 19:
		return m.migrate19()
	case 20:
		return m.done(21,
			"UPDATE `bans` SET `type` = 3 WHERE `type` = 5;",
			"UPDATE `bans` SET `param` = 2 WHERE `type` = 2;",
			"UPDATE `bans` SET `param` = 0 WHERE `type` IN (3,4);")
	case 21:
		return m.migrate21()
	}
	return 0
}

func (m *Manager) migrate0() uint32 {
	m.step("> Updating database to version: %d...", 1)
	if m.isSQLite() {
		_ = m.db.Query("CREATE TABLE IF NOT EXISTS `server_config` (`config` VARCHAR(35) NOT NULL DEFAULT '', `value` INTEGER NOT NULL);")
	} else {
		_ = m.db.Query("CREATE TABLE IF NOT EXISTS `server_config` (`config` VARCHAR(35) NOT NULL DEFAULT '', `value` INT NOT NULL) ENGINE = InnoDB;")
	}
	_ = m.db.Query("INSERT INTO `server_config` VALUES ('db_version', 1);")
	if m.isSQLite() {
		// The original has no SQLite migration from 0.2.
		m.log.Error("> SQLite migration from 0.2 support not available, please use latest database!")
		return 1
	}

	if !m.TableExists("server_motd") {

		if m.db.Query("CREATE TABLE IF NOT EXISTS `bans2` (`id` INT UNSIGNED NOT NULL auto_increment, `type` TINYINT(1) NOT NULL COMMENT 'this field defines if its ip, account, player, or any else ban', `value` INT UNSIGNED NOT NULL COMMENT 'ip, player guid, account number', `param` INT UNSIGNED NOT NULL DEFAULT 4294967295 COMMENT 'mask', `active` TINYINT(1) NOT NULL DEFAULT TRUE, `expires` INT UNSIGNED NOT NULL, `added` INT UNSIGNED NOT NULL, `admin_id` INT UNSIGNED NOT NULL DEFAULT 0, `comment` TEXT NOT NULL, `reason` INT UNSIGNED NOT NULL DEFAULT 0, `action` INT UNSIGNED NOT NULL DEFAULT 0, PRIMARY KEY (`id`), KEY `type` (`type`, `value`)) ENGINE = InnoDB;") == nil {
			now := time.Now().Unix()
			forEachRow(m.store("SELECT * FROM `bans`;"), func(r Result) {
				// Compare an int32 database timestamp against time_t.
				active := func() int { return b01(int64(int32(r.Int("time"))) > now) }
				var q string
				switch typ := int32(r.Int("type")); typ {
				case 1:
					q = fmt.Sprintf("INSERT INTO `bans2` (`type`, `value`, `param`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`) VALUES (1, %d, %d, %d, %d, 0, %d, %s, %d, %d);",
						int32(r.Int("ip")), int32(r.Int("mask")), active(), int32(r.Int("time")), int32(r.Int("banned_by")), m.db.EscapeString(r.String("comment")), int32(r.Int("reason_id")), int32(r.Int("action_id")))
				case 2:
					q = fmt.Sprintf("INSERT INTO `bans2` (`type`, `value`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`) VALUES (2, %d, %d, 0, %d, %d, %s, %d, %d);",
						int32(r.Int("player")), active(), int32(r.Int("time")), int32(r.Int("banned_by")), m.db.EscapeString(r.String("comment")), int32(r.Int("reason_id")), int32(r.Int("action_id")))
				case 3:
					q = fmt.Sprintf("INSERT INTO `bans2` (`type`, `value`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`) VALUES (3, %d, %d, %d, 0, %d, %s, %d, %d);",
						int32(r.Int("player")), active(), int32(r.Int("time")), int32(r.Int("banned_by")), m.db.EscapeString(r.String("comment")), int32(r.Int("reason_id")), int32(r.Int("action_id")))
				case 4, 5:
					q = fmt.Sprintf("INSERT INTO `bans2` (`type`, `value`, `active`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`) VALUES (%d, %d, %d, 0, %d, %d, %s, %d, %d);",
						typ, int32(r.Int("player")), active(), int32(r.Int("time")), int32(r.Int("banned_by")), m.db.EscapeString(r.String("comment")), int32(r.Int("reason_id")), int32(r.Int("action_id")))
				}
				if q != "" {
					_ = m.db.Query(q)
				}
			})
			_ = m.db.Query("DROP TABLE `bans`;")
			_ = m.db.Query("RENAME TABLE `bans2` TO `bans`;")
		}

		m.run(

			"CREATE TABLE IF NOT EXISTS `server_record` (`record` INT NOT NULL, `timestamp` BIGINT NOT NULL, PRIMARY KEY (`timestamp`)) ENGINE = InnoDB;",

			"CREATE TABLE IF NOT EXISTS `server_reports` (`id` INT NOT NULL AUTO_INCREMENT, `player_id` INT UNSIGNED NOT NULL DEFAULT 0, `posx` INT NOT NULL DEFAULT 0, `posy` INT NOT NULL DEFAULT 0, `posz` INT NOT NULL DEFAULT 0, `timestamp` BIGINT NOT NULL DEFAULT 0, `report` TEXT NOT NULL, `reads` INT NOT NULL DEFAULT 0, PRIMARY KEY (`id`), KEY (`player_id`), KEY (`reads`)) ENGINE = InnoDB;",

			"CREATE TABLE `server_motd` (`id` INT NOT NULL AUTO_INCREMENT, `text` TEXT NOT NULL, PRIMARY KEY (`id`)) ENGINE = InnoDB;",

			"CREATE TABLE IF NOT EXISTS `global_storage` (`key` INT UNSIGNED NOT NULL, `value` INT NOT NULL, PRIMARY KEY (`key`)) ENGINE = InnoDB;",

			"INSERT INTO `server_record` VALUES (0, 0);",
			"INSERT INTO `server_motd` VALUES (1, 'Welcome to OTZ!');",

			"ALTER TABLE `players` ADD `balance` BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER `blessings`;",
			"ALTER TABLE `players` ADD `stamina` BIGINT UNSIGNED NOT NULL DEFAULT 201660000 AFTER `balance`;",
			"ALTER TABLE `players` ADD `loss_items` INT NOT NULL DEFAULT 10 AFTER `loss_skills`;",
			"ALTER TABLE `players` ADD `marriage` INT UNSIGNED NOT NULL DEFAULT 0;",
			"UPDATE `players` SET `loss_experience` = 10, `loss_mana` = 10, `loss_skills` = 10, `loss_items` = 10;",

			"ALTER TABLE `accounts` DROP `type`;",

			"ALTER TABLE `player_deaths` DROP `is_player`;",

			"ALTER TABLE `houses` CHANGE `warnings` `warnings` INT NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `lastwarning` INT UNSIGNED NOT NULL DEFAULT 0;",

			"DROP TRIGGER IF EXISTS `ondelete_accounts`;",
			"DROP TRIGGER IF EXISTS `ondelete_players`;",
			"CREATE TRIGGER `ondelete_accounts` BEFORE DELETE ON `accounts` FOR EACH ROW BEGIN DELETE FROM `bans` WHERE `type` != 1 AND `type` != 2 AND `value` = OLD.`id`; END;",
			"CREATE TRIGGER `ondelete_players` BEFORE DELETE ON `players` FOR EACH ROW BEGIN DELETE FROM `bans` WHERE `type` = 2 AND `value` = OLD.`id`; UPDATE `houses` SET `owner` = 0 WHERE `owner` = OLD.`id`; END;",
		)
	}
	return 1
}

func (m *Manager) migrate1() uint32 {
	m.step("> Updating database to version: %d...", 2)
	if m.isSQLite() {
		_ = m.db.Query("ALTER TABLE `players` ADD `promotion` INTEGER NOT NULL DEFAULT 0;")
	} else {
		_ = m.db.Query("ALTER TABLE `players` ADD `promotion` INT NOT NULL DEFAULT 0;")
	}

	forEachRow(m.store("SELECT `player_id`, `value` FROM `player_storage` WHERE `key` = 30018 AND `value` > 0"), func(r Result) {
		_ = m.db.Query(fmt.Sprintf("UPDATE `players` SET `promotion` = %d WHERE `id` = %d;", r.Int("value"), int32(r.Int("player_id"))))
	})

	_ = m.db.Query("DELETE FROM `player_storage` WHERE `key` = 30018;")
	_ = m.db.Query("ALTER TABLE `accounts` ADD `name` VARCHAR(32) NOT NULL DEFAULT '';")
	forEachRow(m.store("SELECT `id` FROM `accounts`;"), func(r Result) {
		id := int32(r.Int("id"))
		_ = m.db.Query(fmt.Sprintf("UPDATE `accounts` SET `name` = '%d' WHERE `id` = %d;", id, id))
	})

	if m.isSQLite() {
		_ = m.db.Query("ALTER TABLE `players` ADD `deleted` INTEGER NOT NULL DEFAULT 0;")
	} else {
		_ = m.db.Query("ALTER TABLE `players` ADD `deleted` INT NOT NULL DEFAULT 0;")
	}
	if m.isMySQL() {
		_ = m.db.Query("ALTER TABLE `player_items` CHANGE `attributes` `attributes` BLOB NOT NULL;")
	}

	m.RegisterDatabaseConfigInt("db_version", 2)
	return 2
}

func (m *Manager) migrate2() uint32 {
	m.step("> Updating database to version: %d...", 3)
	_ = m.db.Query("UPDATE `players` SET `vocation` = `vocation` - 4 WHERE `vocation` >= 5 AND `vocation` <= 8;")

	if r := m.store("SELECT COUNT(`id`) AS `count` FROM `players` WHERE `vocation` > 4;"); r != nil {
		if n := int32(r.Int("count")); n != 0 {
			m.log.Warn(fmt.Sprintf("[Warning] There are still %d players with vocation above 4, please mind to update them manually.", n))
		}
		r.Close()
	}

	m.RegisterDatabaseConfigInt("db_version", 3)
	return 3
}

func (m *Manager) migrate3() uint32 {
	m.step("> Updating database to version: %d...", 4)
	_ = m.db.Query("ALTER TABLE `houses` ADD `name` VARCHAR(255) NOT NULL;")
	if m.isSQLite() {
		m.run(
			"ALTER TABLE `houses` ADD `size` INTEGER NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `town` INTEGER NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `price` INTEGER NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `rent` INTEGER NOT NULL DEFAULT 0;")
	} else {
		m.run(
			"ALTER TABLE `houses` ADD `size` INT UNSIGNED NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `town` INT UNSIGNED NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `price` INT UNSIGNED NOT NULL DEFAULT 0;",
			"ALTER TABLE `houses` ADD `rent` INT UNSIGNED NOT NULL DEFAULT 0;")
	}
	m.RegisterDatabaseConfigInt("db_version", 4)
	return 4
}

func (m *Manager) migrate5() uint32 {
	return m.done(6, m.byEngine([]string{
		"ALTER TABLE `global_storage` CHANGE `value` `value` VARCHAR(255) NOT NULL DEFAULT '0'",
		"ALTER TABLE `player_storage` CHANGE `value` `value` VARCHAR(255) NOT NULL DEFAULT '0'",
		"ALTER TABLE `tiles` CHANGE `x` `x` INT(5) UNSIGNED NOT NULL, CHANGE `y` `y` INT(5) UNSIGNED NOT NULL, CHANGE `z` `z` TINYINT(2) UNSIGNED NOT NULL;",
		"ALTER TABLE `tiles` ADD INDEX (`x`, `y`, `z`);",
		"ALTER TABLE `tile_items` ADD INDEX (`sid`);",
	}, []string{
		"ALTER TABLE `global_storage` RENAME TO `global_storage2`;",
		"CREATE TABLE `global_storage` (`key` INTEGER NOT NULL, `value` VARCHAR(255) NOT NULL DEFAULT '0', UNIQUE (`key`));",
		"INSERT INTO `global_storage` SELECT * FROM `global_storage2`;",
		"ALTER TABLE `player_storage` RENAME TO `player_storage2`;",
		"CREATE TABLE `player_storage` (`player_id` INTEGER NOT NULL, `key` INTEGER NOT NULL, `value` VARCHAR(255) NOT NULL DEFAULT '0', UNIQUE (`player_id`, `key`), FOREIGN KEY (`player_id`) REFERENCES `players` (`id`));",
		"INSERT INTO `player_storage` SELECT * FROM `player_storage2`;",
	})...)
}

func (m *Manager) migrate6() uint32 {
	m.step("> Updating database to version: %d...", 7)
	if m.cfg.IngameGuildManagement {
		forEachRow(m.store("SELECT `r`.`id`, `r`.`guild_id` FROM `guild_ranks` r LEFT JOIN `guilds` g ON `r`.`guild_id` = `g`.`id` WHERE `g`.`ownerid` = `g`.`id` AND `r`.`level` = 3;"), func(r Result) {
			_ = m.db.Query(fmt.Sprintf("UPDATE `guilds`, `players` SET `guilds`.`ownerid` = `players`.`id` WHERE `guilds`.`id` = %d AND `players`.`rank_id` = %d;", int32(r.Int("guild_id")), int32(r.Int("id"))))
		})
	}
	m.RegisterDatabaseConfigInt("db_version", 7)
	return 7
}

func (m *Manager) migrate7() uint32 {
	m.step("> Updating database version to: %d...", 8)
	// The original has no SQLite migration for this step.
	m.run(m.byEngine([]string{
		"ALTER TABLE `server_motd` CHANGE `id` `id` INT UNSIGNED NOT NULL;",
		"ALTER TABLE `server_motd` DROP PRIMARY KEY;",
		"ALTER TABLE `server_motd` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `server_motd` ADD UNIQUE (`id`, `world_id`);",
		"ALTER TABLE `server_record` DROP PRIMARY KEY;",
		"ALTER TABLE `server_record` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `server_record` ADD UNIQUE (`timestamp`, `record`, `world_id`);",
		"ALTER TABLE `server_reports` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `server_reports` ADD INDEX (`world_id`);",
		"ALTER TABLE `players` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `global_storage` DROP PRIMARY KEY;",
		"ALTER TABLE `global_storage` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `global_storage` ADD UNIQUE (`key`, `world_id`);",
		"ALTER TABLE `guilds` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `guilds` ADD UNIQUE (`name`, `world_id`);",
		"ALTER TABLE `house_lists` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `house_lists` ADD UNIQUE (`house_id`, `world_id`, `listid`);",
		"ALTER TABLE `houses` CHANGE `id` `id` INT NOT NULL;",
		"ALTER TABLE `houses` DROP PRIMARY KEY;",
		"ALTER TABLE `houses` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `houses` ADD UNIQUE (`id`, `world_id`);",
		"ALTER TABLE `tiles` CHANGE `id` `id` INT NOT NULL;",
		"ALTER TABLE `tiles` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `tiles` ADD UNIQUE (`id`, `world_id`);",
		"ALTER TABLE `tile_items` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `tile_items` ADD UNIQUE (`tile_id`, `world_id`, `sid`);",
	}, nil)...)
	m.RegisterDatabaseConfigInt("db_version", 8)
	return 8
}

func (m *Manager) migrate10() uint32 {
	m.step("> Updating database to version: %d...", 11)
	_ = m.db.Query("ALTER TABLE `players` ADD `description` VARCHAR(255) NOT NULL DEFAULT '';")
	if m.TableExists("map_storage") {
		_ = m.db.Query("ALTER TABLE `map_storage` RENAME TO `house_data`;")
		_ = m.db.Query("ALTER TABLE `house_data` ADD `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0 AFTER `house_id`;")
	} else if !m.TableExists("house_storage") {
		q := "CREATE TABLE `house_data` (`house_id` INT UNSIGNED NOT NULL, `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0, `data` LONGBLOB NOT NULL, UNIQUE (`house_id`, `world_id`)"
		if m.isSQLite() {
			q += ", FOREIGN KEY (`house_id`) REFERENCES `houses` (`id`) ON DELETE CASCADE"
		}
		q += ")"
		if m.isMySQL() {
			q += " ENGINE = InnoDB"
		}
		q += ";"
		_ = m.db.Query(q)
	} else {
		_ = m.db.Query("ALTER TABLE `house_storage` RENAME TO `house_data`;")
	}
	m.RegisterDatabaseConfigInt("db_version", 11)
	return 11
}

func (m *Manager) migrate11() uint32 {
	m.step("> Updating database to version: %d...", 12)
	_ = m.db.Query("UPDATE `players` SET `stamina` = 151200000 WHERE `stamina` > 151200000;")
	_ = m.db.Query("UPDATE `players` SET `loss_experience` = `loss_experience` * 10, `loss_mana` = `loss_mana` * 10, `loss_skills` = `loss_skills` * 10, `loss_items` = `loss_items` * 10;")
	m.run(m.byEngine([]string{
		"ALTER TABLE `players` CHANGE `stamina` `stamina` INT NOT NULL DEFAULT 151200000;",
		"ALTER TABLE `players` CHANGE `loss_experience` `loss_experience` INT NOT NULL DEFAULT 100;",
		"ALTER TABLE `players` CHANGE `loss_mana` `loss_mana` INT NOT NULL DEFAULT 100;",
		"ALTER TABLE `players` CHANGE `loss_skills` `loss_skills` INT NOT NULL DEFAULT 100;",
		"ALTER TABLE `players` CHANGE `loss_items` `loss_items` INT NOT NULL DEFAULT 100;",
		"ALTER TABLE `players` ADD `loss_containers` INT NOT NULL DEFAULT 100 AFTER `loss_skills`;",
	}, nil)...)
	m.RegisterDatabaseConfigInt("db_version", 12)
	return 12
}

func (m *Manager) migrate13() uint32 {
	return m.done(14, m.byEngine([]string{
		"ALTER TABLE `houses` ADD `doors` INT UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `houses` ADD `beds` INT UNSIGNED NOT NULL DEFAULT 0;",
		"ALTER TABLE `houses` ADD `guild` TINYINT(1) UNSIGNED NOT NULL DEFAULT FALSE;",
	}, []string{
		"ALTER TABLE `houses` ADD `doors` INTEGER NOT NULL DEFAULT 0;",
		"ALTER TABLE `houses` ADD `beds` INTEGER NOT NULL DEFAULT 0;",
		"ALTER TABLE `houses` ADD `guild` BOOLEAN NOT NULL DEFAULT FALSE;",
	})...)
}

func (m *Manager) migrate14() uint32 {
	m.step("> Updating database to version: %d...", 15)
	_ = m.db.Query("DROP TABLE `player_deaths`;") // The original drops the table because it cannot move the rows.
	m.run(m.byEngine([]string{
		"CREATE TABLE `player_deaths` (`id` INT NOT NULL AUTO_INCREMENT, `player_id` INT NOT NULL, `date` BIGINT UNSIGNED NOT NULL, `level` INT UNSIGNED NOT NULL, FOREIGN KEY (`player_id`) REFERENCES `players` (`id`) ON DELETE CASCADE, PRIMARY KEY(`id`), INDEX(`date`)) ENGINE = InnoDB;",
		"CREATE TABLE `killers` (`id` INT NOT NULL AUTO_INCREMENT, `death_id` INT NOT NULL, `final_hit` TINYINT(1) UNSIGNED NOT NULL DEFAULT FALSE, PRIMARY KEY(`id`), FOREIGN KEY (`death_id`) REFERENCES `player_deaths` (`id`) ON DELETE CASCADE) ENGINE = InnoDB;",
		"CREATE TABLE `player_killers` (`kill_id` INT NOT NULL, `player_id` INT NOT NULL, FOREIGN KEY (`kill_id`) REFERENCES `killers` (`id`) ON DELETE CASCADE, FOREIGN KEY (`player_id`) REFERENCES `players` (`id`) ON DELETE CASCADE) ENGINE = InnoDB;",
		"CREATE TABLE `environment_killers` (`kill_id` INT NOT NULL, `name` VARCHAR(255) NOT NULL, FOREIGN KEY (`kill_id`) REFERENCES `killers` (`id`) ON DELETE CASCADE) ENGINE = InnoDB;",
	}, []string{
		"CREATE TABLE `player_deaths` (`id` INTEGER PRIMARY KEY, `player_id` INTEGER NOT NULL, `date` INTEGER NOT NULL, `level` INTEGER NOT NULL, FOREIGN KEY (`player_id`) REFERENCES `players` (`id`));",
		"CREATE TABLE `killers` (`id` INTEGER PRIMARY KEY, `death_id` INTEGER NOT NULL, `final_hit` BOOLEAN NOT NULL DEFAULT FALSE, FOREIGN KEY (`death_id`) REFERENCES `player_deaths` (`id`));",
		"CREATE TABLE `player_killers` (`kill_id` INTEGER NOT NULL, `player_id` INTEGER NOT NULL, FOREIGN KEY (`kill_id`) REFERENCES `killers` (`id`), FOREIGN KEY (`player_id`) REFERENCES `players` (`id`));",
		"CREATE TABLE `environment_killers` (`kill_id` INTEGER NOT NULL, `name` VARCHAR(255) NOT NULL, FOREIGN KEY (`kill_id`) REFERENCES `killers` (`id`));",
	})...)
	m.RegisterDatabaseConfigInt("db_version", 15)
	return 15
}

func (m *Manager) migrate15() uint32 {
	return m.done(16, m.byEngine([]string{
		"ALTER TABLE `players` DROP `redskull`;",
		"ALTER TABLE `players` CHANGE `redskulltime` `redskulltime` INT NOT NULL DEFAULT 0;",
		"ALTER TABLE `killers` ADD `unjustified` TINYINT(1) UNSIGNED NOT NULL DEFAULT FALSE;",
		"UPDATE `players` SET `redskulltime` = 0;",
	}, []string{
		// SQLite cannot drop redskull here. redskulltime is already INTEGER.
		"ALTER TABLE `killers` ADD `unjustified` BOOLEAN NOT NULL DEFAULT FALSE;",
		"UPDATE `players` SET `redskulltime` = 0;",
	})...)
}

func (m *Manager) migrate16() uint32 {
	return m.done(17, m.byEngine([]string{
		"CREATE TABLE IF NOT EXISTS `player_namelocks` (`player_id` INT NOT NULL DEFAULT 0, `name` VARCHAR(255) NOT NULL, `new_name` VARCHAR(255) NOT NULL, `date` BIGINT NOT NULL DEFAULT 0, KEY (`player_id`), FOREIGN KEY (`player_id`) REFERENCES `players`(`id`) ON DELETE CASCADE) ENGINE = InnoDB;",
	}, []string{
		"CREATE TABLE IF NOT EXISTS `player_namelocks` (`player_id` INTEGER NOT NULL, `name` VARCHAR(255) NOT NULL, `new_name` VARCHAR(255) NOT NULL, `date` INTEGER NOT NULL DEFAULT 0, FOREIGN KEY (`player_id`) REFERENCES `players` (`id`));",
	})...)
}

func (m *Manager) migrate17() uint32 {
	return m.done(18, m.byEngine([]string{
		"ALTER TABLE `player_depotitems` DROP KEY `player_id`;",
		"ALTER TABLE `player_depotitems` DROP `depot_id`;",
		"ALTER TABLE `player_depotitems` ADD KEY (`player_id`);",
		"ALTER TABLE `house_data` ADD FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`) ON DELETE CASCADE;",
		"ALTER TABLE `house_lists` ADD FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`) ON DELETE CASCADE;",
		"ALTER TABLE `guild_invites` ADD FOREIGN KEY (`player_id`) REFERENCES `players`(`id`) ON DELETE CASCADE;",
		"ALTER TABLE `guild_invites` ADD FOREIGN KEY (`guild_id`) REFERENCES `guilds`(`id`) ON DELETE CASCADE;",
		"ALTER TABLE `tiles` ADD `house_id` INT UNSIGNED NOT NULL AFTER `world_id`;",
		"ALTER TABLE `tiles` ADD FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`) ON DELETE CASCADE;",
		"ALTER TABLE `houses` ADD `clear` TINYINT(1) UNSIGNED NOT NULL DEFAULT FALSE;",
	}, []string{
		"ALTER TABLE `house_data` ADD FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`);",
		"ALTER TABLE `house_lists` ADD FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`);",
		"ALTER TABLE `guild_invites` ADD FOREIGN KEY (`player_id`) REFERENCES `players`(`id`);",
		"ALTER TABLE `guild_invites` ADD FOREIGN KEY (`guild_id`) REFERENCES `guilds`(`id`);",
		"ALTER TABLE `tiles` ADD `house_id` INTEGER NOT NULL;",
		"ALTER TABLE `tiles` ADD FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`);",
		"ALTER TABLE `houses` ADD `clear` BOOLEAN NOT NULL DEFAULT FALSE;",
	})...)
}

func (m *Manager) migrate18() uint32 {
	return m.done(19, m.byEngine([]string{
		"ALTER TABLE `houses` ADD `tiles` INT UNSIGNED NOT NULL DEFAULT 0 AFTER `beds`;",
		"CREATE TABLE `house_auctions` (`house_id` INT UNSIGNED NOT NULL, `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0, `player_id` INT NOT NULL, `bid` INT UNSIGNED NOT NULL DEFAULT 0, `limit` INT UNSIGNED NOT NULL DEFAULT 0, `endtime` BIGINT UNSIGNED NOT NULL DEFAULT 0, UNIQUE (`house_id`, `world_id`), FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses`(`id`, `world_id`) ON DELETE CASCADE, FOREIGN KEY (`player_id`) REFERENCES `players` (`id`) ON DELETE CASCADE) ENGINE = InnoDB;",
	}, []string{
		"ALTER TABLE `houses` ADD `tiles` INTEGER NOT NULL DEFAULT 0;",
		"CREATE TABLE `house_auctions` (`house_id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL DEFAULT 0, `player_id` INTEGER NOT NULL, `bid` INTEGER NOT NULL DEFAULT 0, `limit` INTEGER NOT NULL DEFAULT 0, `endtime` INTEGER NOT NULL DEFAULT 0, UNIQUE (`house_id`, `world_id`), FOREIGN KEY (`house_id`, `world_id`) REFERENCES `houses` (`id`, `world_id`) FOREIGN KEY (`player_id`) REFERENCES `players` (`id`));",
	})...)
}

func (m *Manager) migrate19() uint32 {
	return m.done(20, m.byEngine([]string{
		"ALTER TABLE `players` CHANGE `redskulltime` `skulltime` INT NOT NULL DEFAULT 0;",
		"ALTER TABLE `players` ADD `skull` TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 AFTER `save`;",
	}, []string{
		"ALTER TABLE `players` ADD `skulltime` INTEGER NOT NULL DEFAULT 0;",
		"ALTER TABLE `players` ADD `skull` INTEGER NOT NULL DEFAULT 0;",
		"UPDATE `players` SET `skulltime` = `redskulltime`, `redskulltime` = 0;",
	})...)
}

func (m *Manager) migrate21() uint32 {
	return m.done(22, m.byEngine([]string{
		"CREATE TABLE `account_viplist` (`account_id` INT NOT NULL, `world_id` TINYINT(2) UNSIGNED NOT NULL DEFAULT 0, `player_id` INT NOT NULL, KEY (`account_id`), KEY (`player_id`), KEY (`world_id`), UNIQUE (`account_id`, `player_id`), FOREIGN KEY (`account_id`) REFERENCES `accounts`(`id`) ON DELETE CASCADE, FOREIGN KEY (`player_id`) REFERENCES `players`(`id`) ON DELETE CASCADE) ENGINE = InnoDB;",
	}, []string{
		// SQLite rejects the original foreign key without a column list.
		"CREATE TABLE `account_viplist` (`account_id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL DEFAULT 0, `player_id` INTEGER NOT NULL, UNIQUE (`account_id`, `player_id`), FOREIGN KEY `account_id` REFERENCES `accounts` (`id`), FOREIGN KEY `player_id` REFERENCES `players` (`id`));",
	})...)
}
