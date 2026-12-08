// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStatementSchemaCreatesWarObjects(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	for _, q := range []string{
		"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL, `value` VARCHAR(255) NOT NULL)",
		"INSERT INTO `server_config` VALUES ('db_version', '31')",
		"CREATE TABLE `player_statements` (`id` INTEGER PRIMARY KEY, `player_id` INTEGER NOT NULL, `text` VARCHAR(255) NOT NULL)",
		"CREATE TABLE `guilds` (`id` INTEGER PRIMARY KEY, `name` VARCHAR(255) NOT NULL)",
		"CREATE TABLE `players` (`id` INTEGER PRIMARY KEY, `name` VARCHAR(255) NOT NULL)",
		"CREATE TABLE `killers` (`id` INTEGER PRIMARY KEY, `death_id` INTEGER NOT NULL, `final_hit` INTEGER NOT NULL DEFAULT 0, `unjustified` INTEGER NOT NULL DEFAULT 0)",
		"CREATE TABLE `player_deaths` (`id` INTEGER PRIMARY KEY, `player_id` INTEGER NOT NULL, `date` INTEGER NOT NULL, `level` INTEGER NOT NULL)",
		"INSERT INTO `guilds` (`id`, `name`) VALUES (1, 'a'), (2, 'b')",
		"INSERT INTO `player_deaths` (`id`, `player_id`, `date`, `level`) VALUES (9, 1, 1, 1)",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(q, err)
		}
	}
	m := NewManager(h, ManagerConfig{}, quiet)
	if err := m.ensureStatementSchema(); err != nil {
		t.Fatal(err)
	}
	if v := m.GetDatabaseVersion(); v != 31 {
		t.Fatalf("db_version = %d, want 31", v)
	}
	for _, table := range []string{"guild_wars", "guild_kills"} {
		if !m.TableExists(table) {
			t.Errorf("missing %s", table)
		}
	}
	for _, col := range []struct{ table, column string }{{"players", "ip"}, {"killers", "war"}, {"guilds", "balance"}} {
		typ, err := h.ColumnType(col.table, col.column)
		if err != nil || typ == "" {
			t.Errorf("%s.%s type = %q, %v", col.table, col.column, typ, err)
		}
	}
	for _, absent := range []struct{ table, column string }{
		{"players", "offlinetraining_time"},
		{"players", "offlinetraining_skill"},
		{"players", "reset"},
	} {
		typ, err := h.ColumnType(absent.table, absent.column)
		if err != nil || typ != "" {
			t.Errorf("%s.%s = %q, %v", absent.table, absent.column, typ, err)
		}
	}
	for _, table := range []string{"login_history", "trade_off_offers", "trade_off_container_items", "player_autoloot"} {
		if m.TableExists(table) {
			t.Errorf("created %s", table)
		}
	}
	if _, err := h.Exec("INSERT INTO `guild_wars` (`guild_id`, `enemy_id`) VALUES (1, 2)"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec("INSERT INTO `guild_kills` (`guild_id`, `war_id`, `death_id`) VALUES (1, 1, 9)"); err != nil {
		t.Fatal(err)
	}
	if err := m.ensureStatementSchema(); err != nil {
		t.Fatal(err)
	}
}

func TestStatementSchemaLeavesOtherLayouts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		extra   string
	}{
		{name: "revision without statements", version: "26"},
		{name: "version alone", version: "31"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := newSQLite(t, false)
			for _, q := range []string{
				"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL, `value` VARCHAR(255) NOT NULL)",
				"INSERT INTO `server_config` VALUES ('db_version', '" + tc.version + "')",
				"CREATE TABLE `guilds` (`id` INTEGER PRIMARY KEY)",
				"CREATE TABLE `players` (`id` INTEGER PRIMARY KEY)",
				"CREATE TABLE `killers` (`id` INTEGER PRIMARY KEY, `death_id` INTEGER NOT NULL)",
			} {
				if err := h.Query(q); err != nil {
					t.Fatal(err)
				}
			}
			if tc.extra != "" {
				if err := h.Query(tc.extra); err != nil {
					t.Fatal(err)
				}
			}
			m := NewManager(h, ManagerConfig{}, quiet)
			if err := m.ensureStatementSchema(); err != nil {
				t.Fatal(err)
			}
			if m.TableExists("guild_wars") || m.TableExists("guild_kills") {
				t.Fatal("created guild war tables")
			}
			typ, err := h.ColumnType("killers", "war")
			if err != nil || typ != "" {
				t.Fatalf("killers.war = %q, %v", typ, err)
			}
			bal, err := h.ColumnType("guilds", "balance")
			if err != nil || bal == "" {
				t.Fatalf("guilds.balance = %q, %v", bal, err)
			}
			if v := m.GetDatabaseVersion(); v != int32(atoll(tc.version)) {
				t.Fatalf("db_version = %d", v)
			}
		})
	}
}

func TestStartupOnStatementSchema(t *testing.T) {
	h, lb, _ := newSQLite(t, false)
	for _, q := range []string{
		"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL, `value` VARCHAR(255) NOT NULL)",
		"INSERT INTO `server_config` VALUES ('db_version', '31')",
		"CREATE TABLE `player_statements` (`id` INTEGER PRIMARY KEY, `player_id` INTEGER NOT NULL)",
		"CREATE TABLE `guilds` (`id` INTEGER PRIMARY KEY)",
		"CREATE TABLE `players` (`id` INTEGER PRIMARY KEY, `name` VARCHAR(255) NOT NULL DEFAULT '')",
		"CREATE TABLE `killers` (`id` INTEGER PRIMARY KEY, `death_id` INTEGER NOT NULL)",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := NewManager(h, ManagerConfig{Encryption: EncryptionPlain}, quiet).Startup(false); err != nil {
		t.Fatal(err)
	}
	m := NewManager(h, ManagerConfig{}, quiet)
	if v := m.GetDatabaseVersion(); v != 31 {
		t.Fatalf("db_version = %d\n%s", v, lb.String())
	}
	if !m.TableExists("guild_wars") {
		t.Fatal("guild_wars")
	}
	typ, err := h.ColumnType("players", "ip")
	if err != nil || typ == "" {
		t.Fatalf("players.ip = %q, %v", typ, err)
	}
	if strings.Contains(lb.String(), "offlinetraining") || strings.Contains(lb.String(), "trade_off") {
		t.Fatalf("log applied a later migration:\n%s", lb.String())
	}
	bal, err := h.ColumnType("guilds", "balance")
	if err != nil || bal == "" {
		t.Fatalf("guilds.balance = %q, %v", bal, err)
	}
}

func TestSQLiteGuildBalanceWithoutStatements(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	for _, q := range []string{
		"CREATE TABLE `guilds` (`id` INTEGER PRIMARY KEY, `name` VARCHAR(255) NOT NULL)",
		"INSERT INTO `guilds` (`id`, `name`) VALUES (1, 'a')",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(h, ManagerConfig{}, quiet)
	if err := m.ensureStatementSchema(); err != nil {
		t.Fatal(err)
	}
	if m.TableExists("guild_wars") || m.TableExists("guild_kills") {
		t.Fatal("created guild war tables")
	}
	if _, err := h.Exec("UPDATE `guilds` SET `balance` = 7 WHERE `id` = 1"); err != nil {
		t.Fatal(err)
	}
	if err := m.ensureStatementSchema(); err != nil {
		t.Fatal(err)
	}
	r, err := h.StoreQuery("SELECT `balance` FROM `guilds` WHERE `id` = 1")
	if err != nil || r == nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := r.Int("balance"); got != 7 {
		t.Fatalf("balance = %d, want 7", got)
	}
}

func TestMySQLStatementSchema(t *testing.T) {
	t.Run("without statements", func(t *testing.T) {
		h, name := openMySQLDatabase(t)
		mustQuery(t, h,
			"CREATE TABLE `guilds` (`id` INT NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"CREATE TABLE `killers` (`id` INT NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"CREATE TABLE `players` (`id` INT NOT NULL, `name` VARCHAR(255) NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"INSERT INTO `guilds` (`id`) VALUES (1)",
			"INSERT INTO `players` (`id`, `name`) VALUES (1, 'a')",
		)
		m := NewManager(h, ManagerConfig{SQLDB: name}, quiet)
		if err := m.ensureStatementSchema(); err != nil {
			t.Fatal(err)
		}
		if m.TableExists("guild_wars") || m.TableExists("guild_kills") || m.TableExists("login_history") {
			t.Fatal("created statement objects")
		}
		for _, col := range []struct{ table, column string }{{"guilds", "balance"}, {"killers", "war"}, {"players", "ip"}} {
			typ, err := h.ColumnType(col.table, col.column)
			if err != nil || typ != "" {
				t.Fatalf("%s.%s = %q, %v", col.table, col.column, typ, err)
			}
		}
	})
	t.Run("with statements", func(t *testing.T) {
		h, name := openMySQLDatabase(t)
		mustQuery(t, h,
			"CREATE TABLE `guilds` (`id` INT NOT NULL, `name` VARCHAR(255) NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"CREATE TABLE `players` (`id` INT NOT NULL, `name` VARCHAR(255) NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"CREATE TABLE `player_deaths` (`id` INT NOT NULL, `player_id` INT NOT NULL, `date` INT NOT NULL, `level` INT NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"CREATE TABLE `killers` (`id` INT NOT NULL AUTO_INCREMENT, `death_id` INT NOT NULL, `final_hit` TINYINT(1) NOT NULL DEFAULT 0, `unjustified` TINYINT(1) NOT NULL DEFAULT 0, PRIMARY KEY (`id`), FOREIGN KEY (`death_id`) REFERENCES `player_deaths` (`id`)) ENGINE=InnoDB",
			"CREATE TABLE `player_statements` (`id` INT NOT NULL, `player_id` INT NOT NULL, PRIMARY KEY (`id`)) ENGINE=InnoDB",
			"INSERT INTO `guilds` (`id`, `name`) VALUES (1, 'a'), (2, 'b')",
			"INSERT INTO `players` (`id`, `name`) VALUES (1, 'a')",
			"INSERT INTO `player_deaths` (`id`, `player_id`, `date`, `level`) VALUES (9, 1, 1, 1)",
		)
		m := NewManager(h, ManagerConfig{SQLDB: name}, quiet)
		if err := m.ensureStatementSchema(); err != nil {
			t.Fatal(err)
		}
		if err := m.ensureStatementSchema(); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"guild_wars", "guild_kills"} {
			if !m.TableExists(table) {
				t.Errorf("missing %s", table)
			}
		}
		for _, col := range []struct{ table, column string }{{"guilds", "balance"}, {"killers", "war"}, {"players", "ip"}} {
			typ, err := h.ColumnType(col.table, col.column)
			if err != nil || typ == "" {
				t.Errorf("%s.%s = %q, %v", col.table, col.column, typ, err)
			}
		}
		if m.TableExists("login_history") {
			t.Fatal("created login_history")
		}
		for _, col := range []string{"offlinetraining_time", "offlinetraining_skill", "reset"} {
			typ, err := h.ColumnType("players", col)
			if err != nil || typ != "" {
				t.Errorf("players.%s = %q, %v", col, typ, err)
			}
		}
		ipType, err := h.StoreQuery("SELECT COLUMN_TYPE AS v FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'players' AND COLUMN_NAME = 'ip'")
		if err != nil || ipType == nil || ipType.String("v") != "varchar(17)" {
			got := ""
			if ipType != nil {
				got = ipType.String("v")
				ipType.Close()
			}
			t.Fatalf("players.ip type = %q, %v", got, err)
		}
		ipType.Close()
		stored, err := h.StoreQuery("SELECT `ip` AS v FROM `players` WHERE `id` = 1")
		if err != nil || stored == nil || stored.String("v") != "0" {
			got := ""
			if stored != nil {
				got = stored.String("v")
				stored.Close()
			}
			t.Fatalf("default ip = %q, %v", got, err)
		}
		stored.Close()
		if _, err := h.Exec("INSERT INTO `guild_wars` (`guild_id`, `enemy_id`) VALUES (1, 2)"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Exec("INSERT INTO `guild_kills` (`guild_id`, `war_id`, `death_id`) VALUES (1, 1, 9)"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Exec("UPDATE `guilds` SET `balance` = 4 WHERE `id` = 1"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Exec("UPDATE `players` SET `ip` = '192.0.2.1' WHERE `id` = 1"); err != nil {
			t.Fatal(err)
		}
		if err := m.ensureStatementSchema(); err != nil {
			t.Fatal(err)
		}
		r, err := h.StoreQuery("SELECT `balance` FROM `guilds` WHERE `id` = 1")
		if err != nil || r == nil {
			t.Fatal(err)
		}
		if got := r.Int("balance"); got != 4 {
			r.Close()
			t.Fatalf("balance = %d, want 4", got)
		}
		r.Close()
		r, err = h.StoreQuery("SELECT `ip` FROM `players` WHERE `id` = 1")
		if err != nil || r == nil {
			t.Fatal(err)
		}
		defer r.Close()
		if got := r.String("ip"); got != "192.0.2.1" {
			t.Fatalf("ip = %q", got)
		}
	})
}

func openMySQLDatabase(t *testing.T) (Handle, string) {
	t.Helper()
	o := mysqlOptions(t)
	admin, err := Open(o)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	name := fmt.Sprintf("tfs_stmt_%d", time.Now().UnixNano())
	if err := admin.Query("CREATE DATABASE `" + name + "`"); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = admin.Query("DROP DATABASE IF EXISTS `" + name + "`")
		admin.Close()
	})
	o.Name = name
	h, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h, name
}

func mustQuery(t *testing.T, d DB, stmts ...string) {
	t.Helper()
	for _, q := range stmts {
		if err := d.Query(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}
