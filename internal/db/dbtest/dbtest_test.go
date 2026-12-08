// SPDX-License-Identifier: GPL-3.0-or-later

package dbtest

import (
	"os"
	"testing"
)

func TestPureSchemaIsLikeAnImportedDatabase(t *testing.T) {
	d := NewPureSchema(t)
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `sqlite_master` WHERE `type` = 'table' AND `name` NOT LIKE 'sqlite_%'"); n != 31 {
		t.Errorf("tables = %d, want 31", n)
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `sqlite_master` WHERE `type` = 'trigger'"); n != 37 {
		t.Errorf("triggers = %d, want 37", n)
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `accounts` WHERE `id` = 1"); n != 1 {
		t.Errorf("schema did not insert account 1: %d", n)
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `players`"); n != 0 {
		t.Errorf("imported schema has %d players, want 0 without the separate Account Manager insert", n)
	}
}

func TestPureSchemaRefusesLine114(t *testing.T) {
	raw, err := os.ReadFile(SchemaPath())
	if err != nil {
		t.Skipf("schemas/sqlite.sql is unavailable: %v", err)
	}
	d := NewPureSchema(t)
	found := false
	for _, stmt := range splitSchema(string(raw)) {
		if IsAccountManagerInsert(stmt) {
			found = true
			if err := d.Query(stmt); err == nil {
				t.Error("SQLite accepted the INSERT on line 114. Check whether the schema fixture still contains the invalid INSERT.")
			}
		}
	}
	if !found {
		t.Error("Account Manager INSERT is missing from the schema")
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `players`"); n != 0 {
		t.Errorf("players = %d", n)
	}
}

func TestFixtureLoadsSchemaAndAccountManager(t *testing.T) {
	d := NewWithAccountManager(t)
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `sqlite_master` WHERE `type` = 'table' AND `name` NOT LIKE 'sqlite_%'"); n != 31 {
		t.Errorf("tables = %d, want 31", n)
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `sqlite_master` WHERE `type` = 'trigger'"); n != 37 {
		t.Errorf("triggers = %d, want 37", n)
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `players` WHERE `id` = 1 AND `name` = 'Account Manager'"); n != 1 {
		t.Errorf("separate Account Manager INSERT (line 114) left %d rows, want 1", n)
	}
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_skills` WHERE `player_id` = 1"); n != 0 {
		t.Errorf("Account Manager skills = %d, want 0 because the schema creates the trigger after the INSERT", n)
	}
	AddAccount(t, d, Account{ID: 2, Name: "conta2", Password: "senha"})
	AddPlayer(t, d, Player{ID: 2, Name: "Fulano", AccountID: 2})
	if n := Count(t, d, "SELECT COUNT(*) AS `n` FROM `player_skills` WHERE `player_id` = 2"); n != 7 {
		t.Errorf("skills = %d", n)
	}
	if got := len(splitSchema("A;\nCREATE TRIGGER x\nBEGIN\nSELECT 1;\nEND;\nB;\n")); got != 3 {
		t.Errorf("splitSchema = %d", got)
	}
}
