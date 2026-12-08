// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestMySQLConnectionGuidance(t *testing.T) {
	for _, tc := range []struct {
		name          string
		code          uint16
		want, exclude string
	}{
		{"local socket unavailable", 2002, `set MYSQL_UNIX_PORT, or set sqlHost = "127.0.0.1" for TCP`, "sqlPass"},
		{"access denied", 1045, "Check sqlDatabase, sqlUser and sqlPass.", "sqlDb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const driverMessage = "private connection settings"
			err := fmt.Errorf("open connection: %w", &mysql.MySQLError{Number: tc.code, Message: driverMessage})
			got := preflightDBProblem(nil, "mysql", err)
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.exclude) || strings.Contains(got, driverMessage) {
				t.Fatalf("connection guidance = %q", got)
			}
		})
	}
}

func TestMissingRequiredTablesGiveMySQLImportGuidance(t *testing.T) {
	for _, tc := range []struct {
		engine, present, missing string
		wantImport               bool
	}{
		{"mysql", "accounts", "players", true},
		{"mysql", "players", "accounts", true},
		{"sqlite", "accounts", "players", false},
	} {
		t.Run(tc.engine+" missing "+tc.missing, func(t *testing.T) {
			var report preflightReport
			report.requiredTables(preflightCatalog{names: map[string]bool{tc.present: true}}, tc.engine)
			var out strings.Builder
			code := report.write(&out)
			got := out.String()
			if code != 1 || !strings.Contains(got, "ERROR db required table "+tc.missing+" is absent") || strings.Contains(got, "import schemas/mysql.sql into an empty database (never over an existing database)") != tc.wantImport {
				t.Fatalf("database diagnostics returned %d:\n%s", code, got)
			}
		})
	}
}

func TestBcryptEncryptionPreflight(t *testing.T) {
	for _, tc := range []struct {
		name, legacy, column, marker, message string
		code                                  int
	}{
		{"known", "md5", "VARCHAR(60)", "INSERT INTO server_config VALUES ('encryption', '1');", "OK encryption bcrypt enabled with a known legacy mode", 0},
		{"unknown", "", "TEXT", "", "WARN encryption bcrypt enabled; legacy passwords require bcryptLegacyType or a stored encryption mode", 0},
		{"mismatch", "sha1", "TEXT", "INSERT INTO server_config VALUES ('encryption', '1');", "ERROR encryption bcryptLegacyType disagrees with stored encryption mode", 1},
		{"narrow", "", "VARCHAR(59)", "", "ERROR encryption bcrypt requires accounts.password to hold a 60-byte hash", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, "sqlType='sqlite'\nsqlFile='database/example.sqlite'\nencryptionType='bcrypt'\nbcryptUpgradeOnLogin=true\nbcryptLegacyType='"+tc.legacy+"'")
			preflightSeedSQLite(t, "CREATE TABLE accounts (password "+tc.column+"); CREATE TABLE players (id integer); CREATE TABLE server_config (config text, value text); "+tc.marker)
			out := preflightRun(t, tc.code, tc.message)
			if strings.Contains(out, "unknown configuration key") || strings.Contains(out, "falls back to plain") {
				t.Fatal("bcrypt settings were reported as unknown")
			}
		})
	}
}
