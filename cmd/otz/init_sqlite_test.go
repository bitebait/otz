// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const accountSchema = `
BEGIN;
CREATE TABLE accounts (id integer PRIMARY KEY, name text NOT NULL, password text NOT NULL, group_id integer DEFAULT 1);
INSERT INTO accounts (id, name, password) VALUES (1, '1', '1');
CREATE TABLE players (id integer PRIMARY KEY, name text NOT NULL, account_id integer NOT NULL, group_id integer NOT NULL);
INSERT INTO players VALUES (1, 'Account Manager', 1, 1);
COMMIT;
`

func TestInitSQLite(t *testing.T) {
	var help bytes.Buffer
	if code := run([]string{"--help"}, nil, &help); code != 0 || !strings.Contains(help.String(), "Bundled Account Manager: account 1, password 1.") {
		t.Fatalf("help returned %d: %s", code, &help)
	}

	for _, tc := range []struct {
		name   string
		args   []string
		config string
		file   string
	}{
		{"missing configuration", []string{"--init-sqlite"}, "", "theforgottenserver.s3db"},
		{"missing sqlFile", []string{"--init-sqlite"}, `sqlType = "sqlite"`, "theforgottenserver.s3db"},
		{"empty sqlFile", []string{"--init-sqlite"}, `sqlFile = ""`, "theforgottenserver.s3db"},
		{"configured sqlFile", []string{"--init-sqlite"}, `sqlFile = "custom" .. ".s3db"`, "custom.s3db"},
		{"selected configuration", []string{"--init-sqlite", "--config", "server.lua"}, `sqlFile = "default.s3db"`, "selected.s3db"},
		{"explicit file", []string{"--init-sqlite", "explicit.s3db"}, `sqlFile = "default.s3db"`, "explicit.s3db"},
		{"explicit file with equals", []string{"--init-sqlite=local=test.s3db"}, "invalid lua =", "local=test.s3db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir("schemas", 0o700); err != nil {
				t.Fatal(err)
			}
			writeCLIFile(t, "schemas/sqlite.sql", accountSchema)
			writeCLIFile(t, "server.lua", `sqlFile = "selected.s3db"`)
			if tc.config != "" {
				writeCLIFile(t, "config.lua", tc.config)
			}

			var out bytes.Buffer
			if code := run(tc.args, nil, &out); code != 0 {
				t.Fatalf("init returned %d: %s", code, &out)
			}
			if want := fmt.Sprintf("Created SQLite database %q.\n", tc.file); out.String() != want {
				t.Fatalf("output = %q, want %q", out.String(), want)
			}
			checkAccountManager(t, tc.file)
			out.Reset()
			if code := run(tc.args, nil, &out); code != 1 || !strings.Contains(out.String(), "already exists") {
				t.Fatalf("repeat init returned %d: %s", code, &out)
			}
			checkAccountManager(t, tc.file)
		})
	}
}

func TestInitSQLiteRejectsInvalidConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	writeCLIFile(t, "broken.lua", "sqlFile =")

	var out bytes.Buffer
	if code := run([]string{"--config=broken.lua", "--init-sqlite"}, nil, &out); code != 1 || !strings.Contains(out.String(), "Unable to load broken.lua!") {
		t.Fatalf("init with invalid configuration returned %d: %s", code, &out)
	}
}

func TestInitSQLiteConcurrent(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("schemas", 0o700); err != nil {
		t.Fatal(err)
	}
	writeCLIFile(t, "schemas/sqlite.sql", accountSchema)
	var codes [2]int
	var wait sync.WaitGroup
	for i := range codes {
		wait.Go(func() {
			var out bytes.Buffer
			codes[i] = run([]string{"--init-sqlite", "same.s3db"}, nil, &out)
		})
	}
	wait.Wait()
	if codes != [2]int{0, 1} && codes != [2]int{1, 0} {
		t.Fatalf("want one successful init and one refusal, got %v", codes)
	}
	checkAccountManager(t, "same.s3db")
	checkNoInitSQLiteTemp(t)
}

func TestInitSQLiteFailureLeavesNoDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("schemas", 0o700); err != nil {
		t.Fatal(err)
	}
	writeCLIFile(t, "schemas/sqlite.sql", "BEGIN; CREATE TABLE accounts (id int, password text); invalid;")
	for _, args := range [][]string{
		{"--init-sqlite", "failed.s3db", "--check"},
		{"--init-sqlite", "failed.s3db"},
	} {
		var out bytes.Buffer
		if code := run(args, nil, &out); code != 1 || strings.Contains(out.String(), "Created SQLite database") {
			t.Fatalf("failed init returned %d: %s", code, &out)
		}
	}
	files, err := filepath.Glob("*.s3db")
	if err != nil || len(files) != 0 {
		t.Fatalf("database files after failure: %v, %v", files, err)
	}
	checkNoInitSQLiteTemp(t)
}

func checkNoInitSQLiteTemp(t *testing.T) {
	t.Helper()
	files, err := filepath.Glob(".otz-init-*")
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary files after failure: %v, %v", files, err)
	}
}

func checkAccountManager(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	var account, password string
	var group int
	if err := db.QueryRow("SELECT name, password, group_id FROM accounts WHERE id=1").Scan(&account, &password, &group); err != nil {
		t.Fatal(err)
	}
	if account != "1" || password != "1" || group != 1 {
		t.Fatal("expected account 1 with the default password and group 1")
	}
	var player string
	if err := db.QueryRow("SELECT name, group_id FROM players WHERE id=1 AND account_id=1").Scan(&player, &group); err != nil {
		t.Fatal(err)
	}
	if player != "Account Manager" || group != 1 {
		t.Fatalf("character = %q, group = %d, want Account Manager in group 1", player, group)
	}
}
