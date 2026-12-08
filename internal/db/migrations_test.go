// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"strings"
	"testing"
)

func TestMigrationRejectsUnchangedDatabaseVersion(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	for _, q := range []string{
		"CREATE TABLE server_config (config TEXT PRIMARY KEY, value TEXT)",
		"INSERT INTO server_config VALUES ('db_version', '9')",
		"CREATE TRIGGER block_version BEFORE UPDATE ON server_config BEGIN SELECT RAISE(ABORT, 'write blocked'); END",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(h, ManagerConfig{}, quiet)
	err := m.Startup(false)
	if err == nil || !strings.Contains(err.Error(), "migrate database 9 to 10: db_version did not advance") {
		t.Fatalf("Startup returned %v", err)
	}
	if got := m.GetDatabaseVersion(); got != 9 {
		t.Errorf("db_version = %d, want 9", got)
	}
}
