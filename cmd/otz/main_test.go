// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestRunSetupModesKeepMissingConfigMissing(t *testing.T) {
	for _, tc := range []struct {
		flag, output string
		code         int
	}{
		{"--check", "Copy config.lua.dist to config.lua", 1},
		{"--init-sqlite", `Created SQLite database "theforgottenserver.s3db".`, 0},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeCLIFile(t, "config.lua.dist", `sqlFile = "template.s3db"`)
			if err := os.Mkdir("schemas", 0o700); err != nil {
				t.Fatal(err)
			}
			writeCLIFile(t, "schemas/sqlite.sql", accountSchema)
			var out bytes.Buffer
			if code := run([]string{tc.flag}, nil, &out); code != tc.code || !strings.Contains(out.String(), tc.output) {
				t.Fatalf("%s returned %d:\n%s", tc.flag, code, &out)
			}
			if _, err := os.Lstat("config.lua"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected missing config.lua, got %v", err)
			}
			if _, err := os.Lstat("template.s3db"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected missing template database, got %v", err)
			}
		})
	}
}

func TestRunFlagsAndExitCodes(t *testing.T) {
	t.Chdir(t.TempDir())
	writeCLIFile(t, "invalid.lua", "sqlType =\n")

	for _, tc := range []struct {
		name   string
		args   []string
		code   int
		prefix string
		suffix string
	}{
		{name: "help", args: []string{"--config", "missing", "--check", "--help", "--version"}, prefix: "Usage:\n  otz", suffix: "  otz --config=server.lua --login-port=7171\n"},
		{name: "short help", args: []string{"-h"}, prefix: "Usage:\n  otz"},
		{name: "version", args: []string{"--config", "missing", "--check", "--version", "--help"}, prefix: "OTZ dev\nBuild: ", suffix: "Platform: " + runtime.GOOS + "/" + runtime.GOARCH + "\nCompatibility: 8.60 / TFS 0.4 r3777\n"},
		{name: "short version", args: []string{"-v", "--no-color"}, prefix: "OTZ dev\nBuild: "},
		{name: "invalid check", args: []string{"--config=invalid.lua", "--check"}, code: 1, prefix: "ERROR config Unable to load invalid.lua! invalid.lua at EOF:", suffix: "SUMMARY errors=1 warnings=0\n"},
		{name: "missing check config", args: []string{"--check"}, code: 1, prefix: "ERROR config Unable to load config.lua! Copy config.lua.dist", suffix: "SUMMARY errors=1 warnings=0\n"},
		{name: "missing startup config", code: 1, suffix: "Copy config.lua.dist to config.lua and review the settings.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			code := run(tc.args, strings.NewReader("y\n"), &stdout)
			if code != tc.code {
				t.Fatalf("exit code = %d, want %d\n%s", code, tc.code, &stdout)
			}
			out := stdout.String()
			if strings.Contains(out, "\x1b[") {
				t.Errorf("unexpected ANSI escape outside a terminal: %q", out)
			}
			if !strings.HasPrefix(out, tc.prefix) || !strings.HasSuffix(out, tc.suffix) {
				t.Errorf("stdout = %q, want prefix %q and suffix %q", out, tc.prefix, tc.suffix)
			}
		})
	}
}

func TestRunCheckSQLite(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"data/items", "data/world", "mods", "logs"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeCLIFile(t, "server.lua", "sqlType='sqlite'\nsqlFile='server.sqlite'\nmapName='test.otbm'\n")
	itemsOTB := []byte{
		0, 0, 0, 0, // File identifier.
		0xfe, 0, 0, 0, 0, 0, // Root node with no flags.
		1, 140, 0, // Version attribute and length.
		3, 0, 0, 0, 20, 0, 0, 0, 1, 0, 0, 0, // Major, minor and build.
	}
	itemsOTB = append(itemsOTB, make([]byte, 128)...) // Fixed-width version text.
	itemsOTB = append(itemsOTB, 0xff)
	writeCLIFile(t, "data/items/items.otb", string(itemsOTB))
	writeCLIFile(t, "data/items/items.xml", "<items/>")
	writeCLIFile(t, "data/items/randomization.xml", "<randomization/>")
	worldOTBM := []byte{
		0, 0, 0, 0, // File identifier.
		0xfe, 1, 3, 0, 0, 0, // Root node and map format version.
		1, 0, 1, 0, // Width and height.
		3, 0, 0, 0, 20, 0, 0, 0, // Item versions matching the OTB.
		0xfe, 2, 0xff, 0xff, // Empty map data node and end of root.
	}
	writeCLIFile(t, "data/world/test.otbm", string(worldOTBM))
	writeCLIFile(t, "test.otbm-spawn.xml", "<spawns/>")
	writeCLIFile(t, "test.otbm-house.xml", "<houses/>")

	db, err := sql.Open("sqlite", "server.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	_, execErr := db.Exec("CREATE TABLE accounts (id integer); CREATE TABLE players (id integer)")
	closeErr := db.Close()
	if execErr != nil {
		t.Fatal(execErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	var stdout bytes.Buffer
	if code := run([]string{"--check", "--config", "server.lua"}, nil, &stdout); code != 0 {
		t.Fatalf("exit code = %d, want 0\n%s", code, &stdout)
	}
	for _, want := range []string{"OK config passed\n", "OK paths passed\n", "OK db passed\n"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, &stdout)
		}
	}
	if !strings.HasSuffix(stdout.String(), "SUMMARY errors=0 warnings=0\n") {
		t.Errorf("unexpected summary:\n%s", &stdout)
	}
}

func TestRunCheckSuggestsInitForDefaultConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	const file = "new database.sqlite"
	writeCLIFile(t, "config.lua", "sqlType='sqlite'\nsqlFile='"+file+"'\n")
	if err := os.Mkdir("schemas", 0o700); err != nil {
		t.Fatal(err)
	}
	writeCLIFile(t, "schemas/sqlite.sql", accountSchema)
	program := "./otz"
	if runtime.GOOS == "windows" {
		program = ".\\otz.exe"
	}

	var out bytes.Buffer
	if code := run([]string{"--check"}, nil, &out); code != 1 ||
		!strings.Contains(out.String(), program+" --init-sqlite\n") {
		t.Fatalf("check returned %d:\n%s", code, &out)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("checking the database changed the path: %v", err)
	}
	out.Reset()
	if code := run([]string{"--init-sqlite"}, nil, &out); code != 0 ||
		out.String() != "Created SQLite database \"new database.sqlite\".\n" {
		t.Fatalf("initialization returned %d:\n%s", code, &out)
	}
	checkAccountManager(t, file)
}

func TestRunCheckKeepsDefaultSQLiteMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	const file = "theforgottenserver.s3db"
	writeCLIFile(t, "config.lua", "sqlType='sqlite'\nsqlFile='"+file+"'\n")
	if err := os.Mkdir("schemas", 0o700); err != nil {
		t.Fatal(err)
	}
	writeCLIFile(t, "schemas/sqlite.sql", accountSchema)
	var out bytes.Buffer
	if code := run([]string{"--check"}, nil, &out); code != 1 || !strings.Contains(out.String(), `SQLite sqlFile "theforgottenserver.s3db" is missing`) {
		t.Fatalf("check returned %d:\n%s", code, &out)
	}
	if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing default database, got %v", err)
	}
}

func writeCLIFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}
