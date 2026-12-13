// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func preflightFixture(t *testing.T, configText string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, dir := range []string{"data/items", "data/world", "mods", "database"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, contents := range map[string]string{
		"data/items/items.otb":         string(preflightEmptyOTB()),
		"data/items/items.xml":         "<items/>",
		"data/items/randomization.xml": "<randomization/>",
		"data/world/start.otbm":        string(preflightEmptyMap()),
		"start.otbm-spawn.xml":         "<spawns/>",
		"start.otbm-house.xml":         "<houses/>",
		"entry.lua":                    configText + "\nmapName = 'start.otbm'\n",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func preflightEmptyOTB() []byte {
	otb := []byte{0, 0, 0, 0, 0xfe, 0, 0, 0, 0, 0, 1, 140, 0, 3, 0, 0, 0, 20, 0, 0, 0, 1, 0, 0, 0}
	return append(append(otb, make([]byte, 128)...), 0xff)
}

func preflightEmptyMap() []byte {
	return []byte{0, 0, 0, 0, 0xfe, 1, 3, 0, 0, 0, 1, 0, 1, 0, 3, 0, 0, 0, 20, 0, 0, 0, 0xfe, 2, 0xff, 0xff}
}

func preflightSeedSQLite(t *testing.T, statements string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "database/example.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(statements); err != nil {
		t.Fatal(err)
	}
	return db
}

func preflightRun(t *testing.T, expectedCode int, expected ...string) string {
	t.Helper()
	var out bytes.Buffer
	code := Main([]string{"--config", "entry.lua", "--check", "--runfile=server.pid", "--log=output.log"}, nil, &out)
	result := out.String()
	if code != expectedCode {
		t.Fatalf("exit %d, expected %d:\n%s", code, expectedCode, result)
	}
	for _, want := range expected {
		if !strings.Contains(result, want+"\n") {
			t.Errorf("missing %q in:\n%s", want, result)
		}
	}
	var groups []string
	for _, line := range strings.Split(strings.TrimSuffix(result, "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			t.Fatalf("invalid report line %q", line)
		}
		if fields[0] != "SUMMARY" && (len(groups) == 0 || groups[len(groups)-1] != fields[1]) {
			groups = append(groups, fields[1])
		}
	}
	if !slices.Equal(groups, preflightGroups[:]) {
		t.Errorf("groups = %v", groups)
	}
	return result
}

func TestPreflightSQLiteReadOnly(t *testing.T) {
	preflightFixture(t, "sqlType='sqlite'\nsqlFile='database/example.sqlite'\nencryptionType='SHA1'\nfragsLimit=10\nloginPot=7171")
	db := preflightSeedSQLite(t, `
CREATE TABLE Accounts (id integer);
CREATE TABLE PLAYERS (id integer);
CREATE TABLE server_config (config text, value text);
INSERT INTO server_config VALUES ('encryption', '0');
`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("data/sql.lua", []byte("db.getResult('SELECT * FROM aCCounts JOIN optional_table')"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile("database/example.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	first := preflightRun(t, 0,
		"WARN config loginPot: unknown configuration key; use loginPort",
		"WARN config fragsLimit: legacy configuration key; use fragsFirstLimit",
		"OK db passed", "OK encryption startup can convert plain to sha1",
		"SKIP sql_mode applies to MySQL/MariaDB", "SKIP max_allowed_packet applies to MySQL/MariaDB",
		`WARN tables data/sql.lua:1: table "optional_table" is absent`, "SUMMARY errors=0 warnings=3")
	if again := preflightRun(t, 0); first != again {
		t.Fatalf("non-deterministic output:\n%s\n%s", first, again)
	}
	after, err := os.ReadFile("database/example.sqlite")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("database changed: %v", err)
	}
	for _, path := range []string{"logs", "server.pid", "database/example.sqlite-journal", "database/example.sqlite-wal", "database/example.sqlite-shm"} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected file %s: %v", path, err)
		}
	}
}

func TestReadPreflightCatalogPreservesCancellation(t *testing.T) {
	pool, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readPreflightCatalog(ctx, conn, "sqlite"); !errors.Is(err, context.Canceled) {
		t.Fatalf("catalog error = %v, want context.Canceled", err)
	}
}

func TestPreflightSQLiteIssues(t *testing.T) {
	preflightFixture(t, "sqlType='sqlite'\nsqlFile='database/example.sqlite'\nencryptionType='md5'")
	preflightSeedSQLite(t, `
CREATE TABLE accounts (id integer);
CREATE VIEW players AS SELECT * FROM accounts;
CREATE TABLE server_config (config text, value text);
INSERT INTO server_config VALUES ('encryption', '2');
`)
	if err := os.Mkdir("world", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join("world", "start.otbm"), 0o700); err != nil {
		t.Fatal(err)
	}
	preflightRun(t, 1, "ERROR paths world/start.otbm: cannot read map",
		"ERROR db required table players is absent", "ERROR encryption cannot switch encryption from sha1 to md5",
		"SUMMARY errors=3 warnings=0")
}

func TestPreflightAutoLootModCurrency(t *testing.T) {
	for _, tc := range []struct {
		name    string
		moneyID int
		code    int
		want    []string
	}{
		{"mod currency", 42, 0, []string{"OK config passed", "SUMMARY errors=0 warnings=0"}},
		{"missing currency", 65535, 1, []string{
			"ERROR config autoLootMoneyIds: item ID 65535 is absent from the catalog",
			"SUMMARY errors=1 warnings=0",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, fmt.Sprintf(`
sqlType = 'sqlite'
sqlFile = 'database/example.sqlite'
encryptionType = 'plain'
autoLootEnabled = true
autoLootMoneyIds = '%d'
autoLootMaxItems = 5
autoLootMaxItemsPremium = 15
autoLootStorageKey = 9000123
`, tc.moneyID))
			preflightSeedSQLite(t, `
CREATE TABLE accounts (id integer);
CREATE TABLE players (id integer);
CREATE TABLE server_config (config text, value text);
INSERT INTO server_config VALUES ('encryption', '0');
`)

			// An empty 8.60 OTB makes the mod the sole source of item 42 (XML ID 20042).
			for path, contents := range map[string][]byte{
				"data/items/items.otb":         preflightEmptyOTB(),
				"data/items/randomization.xml": []byte(`<randomization/>`),
				"mods/currency.xml": []byte(`<mod name="Currency" enabled="true">
	<item id="20042" name="test coin"><attribute key="worth" value="100"/></item>
</mod>`),
			} {
				if err := os.WriteFile(path, contents, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			preflightRun(t, tc.code, tc.want...)
		})
	}
}

func TestPreflightMissingRoots(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("entry.lua", []byte("sqlType='sqlite'"), 0o600); err != nil {
		t.Fatal(err)
	}
	preflightRun(t, 1, "ERROR paths data/: cannot read data directory", "ERROR paths mods/: cannot read mods directory",
		"SKIP tables database catalog unavailable", "SKIP encoding data/: directory unavailable", "SKIP encoding mods/: directory unavailable",
		"SKIP lua data/: directory unavailable", "SUMMARY errors=3 warnings=0")
}

func TestPreflightSQLiteFileGuidance(t *testing.T) {
	for _, tc := range []struct {
		name, problem        string
		setup                func(string) error
		init, needDeniedMode bool
	}{
		{"missing", `SQLite sqlFile "database/game file.s3db" is missing`, nil, true, false},
		{"directory", `sqlFile "database/game file.s3db" is not a valid SQLite database file`, func(path string) error { return os.Mkdir(path, 0o700) }, false, false},
		{"invalid content", `sqlFile "database/game file.s3db" is not a valid SQLite database file`, func(path string) error { return os.WriteFile(path, []byte(strings.Repeat("invalid", 1024)), 0o600) }, false, false},
		{"permission denied", `Permission denied for SQLite sqlFile "database/game file.s3db"`, func(path string) error { return os.WriteFile(path, nil, 0) }, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const file = "database/game file.s3db"
			preflightFixture(t, "sqlType='sqlite'\nsqlFile='"+file+"'")
			if tc.setup != nil {
				if err := tc.setup(file); err != nil {
					t.Fatal(err)
				}
			}
			if tc.needDeniedMode && !errors.Is(preflightReadPath(file, false), os.ErrPermission) {
				t.Skip("file mode does not deny access to this process")
			}
			out := preflightRun(t, 1, `OK encoding clientEncoding = "raw"`)
			command := sqliteInitCommand("entry.lua", file, runtime.GOOS == "windows")
			if !strings.Contains(out, tc.problem) || strings.Contains(out, "--init-sqlite") != tc.init || tc.init && !strings.Contains(out, command) {
				t.Fatalf("missing or unsafe SQLite guidance:\n%s", out)
			}
		})
	}
}

func TestPreflightSQLiteInitCommandMatchesConfig(t *testing.T) {
	program := "./otz"
	if runtime.GOOS == "windows" {
		program = ".\\otz.exe"
	}
	for _, tc := range []struct {
		name, configFile, configText, command string
		needsParent                           bool
	}{
		{"default configuration at root", config.DefaultFile, "sqlFile='server.s3db'", " --init-sqlite", false},
		{"default configuration in subdirectory", config.DefaultFile, "sqlFile='database/server.s3db'", " --init-sqlite", true},
		{"default configuration without sqlFile", config.DefaultFile, "", " --config \"config.lua\" --init-sqlite=\"forgottenserver.s3db\"", false},
		{"custom configuration", "server config.lua", "sqlFile='server data.s3db'", " --config \"server config.lua\" --init-sqlite=\"server data.s3db\"", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, "")
			content := "sqlType='sqlite'\nmapName='start.otbm'\n" + tc.configText
			if err := os.WriteFile(tc.configFile, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			code := Main([]string{"--check", "--config", tc.configFile}, nil, &out)
			if code != 1 || !strings.Contains(out.String(), program+tc.command+"\n") ||
				strings.Contains(out.String(), "ensure the parent directory exists") != tc.needsParent {
				t.Fatalf("exit %d, report:\n%s", code, &out)
			}
		})
	}
}

func TestPreflightChecksLuaSyntaxWithoutRunningScripts(t *testing.T) {
	preflightFixture(t, "sqlType = 'sqlite'\nsqlFile = 'database/example.sqlite'")
	preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer);")
	if err := os.Mkdir("data/lib", 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("data", "lib", "constants.lua")
	const marker = "library-executed"
	if err := os.WriteFile(path, []byte(`assert(io.open("library-executed", "w")):close()`), 0o600); err != nil {
		t.Fatal(err)
	}
	preflightRun(t, 0, "OK lua passed")
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Lua library created %s: %v", marker, err)
	}
	if err := os.WriteFile(path, []byte("local lookHead = 1,\nlocal lookBody = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertLuaError := func(report string) {
		t.Helper()
		if !strings.Contains(report, "ERROR lua "+path+":2: ") {
			t.Fatalf("missing Lua diagnostic at %s:2:\n%s", path, report)
		}
	}
	assertLuaError(preflightRun(t, 1, "SUMMARY errors=1 warnings=0"))
	if err := os.Remove("mods"); err != nil {
		t.Fatal(err)
	}
	assertLuaError(preflightRun(t, 1, "ERROR paths mods/: cannot read mods directory", "SUMMARY errors=2 warnings=0"))
}

func TestPreflightDatapackIndependentErrors(t *testing.T) {
	for _, tc := range []struct {
		name, newline, locale, hint string
	}{
		{"LF", "\n", "es_ES.UTF-8", "Revisa el archivo items.otb"},
		{"CRLF", "\r\n", "pt-BR", "Confira o arquivo items.otb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, "sqlType = 'sqlite'\nsqlFile = 'database/example.sqlite'")
			preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer);")
			t.Setenv("LC_ALL", tc.locale)
			t.Setenv("LC_MESSAGES", "en_US")
			if err := os.Mkdir("data/lib", 0o700); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				"data/lib/broken.lua":   "local value = 1," + tc.newline + "local other = 2" + tc.newline,
				"data/items/items.otb":  "bad!",
				"data/items/items.xml":  "<items>" + tc.newline + "<item></items>",
				"data/world/start.otbm": "bad!",
			}
			for path, data := range files {
				if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			result := preflightRun(t, 1)
			last := -1
			for _, want := range []string{"ERROR lua " + filepath.FromSlash("data/lib/broken.lua") + ":2:",
				"ERROR datapack data/items/items.otb", "ERROR datapack data/items/items.xml:2:",
				"ERROR datapack data/world/start.otbm offset 0x0:"} {
				index := strings.Index(result, want)
				if index <= last || strings.Count(result, want) != 1 {
					t.Fatalf("missing, duplicate or out-of-order %q:\n%s", want, result)
				}
				last = index
			}
			if !strings.Contains(result, tc.hint) {
				t.Fatalf("missing localized hint %q:\n%s", tc.hint, result)
			}
			for path, want := range files {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != want {
					t.Fatalf("preflight changed %s: %v", path, err)
				}
			}
		})
	}
}

func TestPreflightDatapackWithoutCatalog(t *testing.T) {
	preflightFixture(t, "sqlType = 'sqlite'\nsqlFile = 'database/example.sqlite'")
	preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer);")
	if err := os.Remove("data/items/items.otb"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("start.otbm-spawn.xml"); err != nil {
		t.Fatal(err)
	}
	const mapPath = "data/world/start.otbm"
	const skip = "SKIP datapack " + mapPath + ": map item checks need an item catalog"
	result := preflightRun(t, 1, skip)
	if strings.Contains(result, "ERROR datapack "+mapPath) || !strings.Contains(result, "WARN datapack start.otbm-spawn.xml:") {
		t.Fatalf("unexpected map or spawn result:\n%s", result)
	}
	if err := os.WriteFile(mapPath, []byte("bad!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if result := preflightRun(t, 1, skip); !strings.Contains(result, "ERROR datapack "+mapPath+" offset 0x0:") {
		t.Fatalf("missing map structural error:\n%s", result)
	}
}

func TestPreflightCheckEncodingWarnings(t *testing.T) {
	const raw = `non-Latin-1 character (%s) in Lua string; "latin1" replaces it with '?'. Use ASCII/Latin-1 for official 8.60 clients or keep "raw" for UTF-8 OTClient`
	const latin1 = `non-Latin-1 character (%s) in Lua string; clientEncoding="latin1" replaces it with '?'. Use ASCII/Latin-1 or use "raw" with a UTF-8 OTClient`
	const xml = "non-Latin-1 character (U+2014) in XML; XML loader falls back to UTF-8 for this value"
	for _, tc := range []struct {
		name, config string
		mixed        bool
		code         int
		want         []string
	}{
		{"raw", "serverName = 'Caf\u00e9'\nclientEncoding = 'raw'", true, 0, []string{
			`OK encoding clientEncoding = "raw"`,
			"WARN encoding data/cp1252.xml:1: " + xml,
			`WARN encoding data/text.lua:1: non-Latin-1 character (U+2014) in Lua string; "latin1" substitutes "-". Use ASCII/Latin-1 for official 8.60 clients or keep "raw" for UTF-8 OTClient`,
			"WARN encoding data/text.lua:2: " + fmt.Sprintf(raw, "U+0142"),
			"WARN encoding data/text.lua:3: " + fmt.Sprintf(raw, "U+0416"),
			"WARN encoding data/text.lua:4: " + fmt.Sprintf(raw, "U+65E5"),
			`WARN encoding entry.lua:3: Latin-1 representable UTF-8 in Lua string (U+00E9); set clientEncoding = "latin1" for official 8.60 clients or keep "raw" for UTF-8 OTClient`,
			"WARN encoding mods/text.xml:1: " + xml,
			"SUMMARY errors=0 warnings=7",
		}},
		{"latin1", "serverName = 'Caf\u00e9'\nclientEncoding = 'latin1'", true, 0, []string{
			`OK encoding clientEncoding = "latin1"`,
			"WARN encoding data/cp1252.xml:1: " + xml,
			"WARN encoding data/text.lua:2: " + fmt.Sprintf(latin1, "U+0142"),
			"WARN encoding data/text.lua:3: " + fmt.Sprintf(latin1, "U+0416"),
			"WARN encoding data/text.lua:4: " + fmt.Sprintf(latin1, "U+65E5"),
			"WARN encoding mods/text.xml:1: " + xml,
			"SUMMARY errors=0 warnings=5",
		}},
		{"legacy Lua and Latin-1 XML", "", false, 0, []string{
			`OK encoding clientEncoding = "raw"`, "SUMMARY errors=0 warnings=0",
		}},
		{"unsupported mode", "clientEncoding = 'utf8'", false, 1, []string{
			`ERROR config Unable to load entry.lua! clientEncoding: invalid value "utf8" (expected "raw" or "latin1")`,
			"SKIP encoding configuration unavailable", "SUMMARY errors=1 warnings=0",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, "sqlType = 'sqlite'\nsqlFile = 'database/example.sqlite'\n"+tc.config)
			preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer);")
			files := map[string]string{
				"data/legacy.lua": "-- \u00e9\nlocal greeting = 'Ol\xe1'\n",
				"data/accent.xml": "<text>Caf\u00e9</text>",
			}
			if tc.mixed {
				files["data/text.lua"] = "local dash = '\u2014'\nlocal polish = '\u0142'\nlocal cyrillic = '\u0416'\nlocal japanese = '\u65e5'\n"
				files["data/cp1252.xml"] = "<?xml version='1.0' encoding='windows-1252'?><text>\x97</text>"
				files["mods/text.xml"] = "<mod name='&#x2014;'/>"
			}
			for path, contents := range files {
				if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			preflightRun(t, tc.code, tc.want...)
		})
	}
}

func TestPreflightEncodingScansAvailableRoots(t *testing.T) {
	for _, tc := range []struct {
		unavailable, available string
	}{
		{"data", "mods"},
		{"mods", "data"},
	} {
		t.Run(tc.available, func(t *testing.T) {
			preflightFixture(t, "serverName = 'Caf\u00e9'")
			for _, dir := range []string{"data", "mods"} {
				if err := os.WriteFile(filepath.Join(dir, "text.lua"), []byte("local dash = '\u2014'"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.Load("entry.lua")
			if err != nil {
				t.Fatal(err)
			}
			var report preflightReport
			report.encoding(cfg, map[string]error{tc.unavailable: os.ErrNotExist})
			out := report.groups[checkEncoding]
			want := []string{tc.available + "/text.lua:1: ", "entry.lua:1: "}
			slices.Sort(want)
			if len(out) != 3 || !strings.HasPrefix(out[0].detail, want[0]) || !strings.HasPrefix(out[1].detail, want[1]) ||
				out[2].level != "SKIP" || !strings.HasPrefix(out[2].detail, tc.unavailable+"/") {
				t.Fatalf("encoding findings: %v", out)
			}
		})
	}
}

func TestPreflightEncodingReadFailureWarns(t *testing.T) {
	preflightFixture(t, "")
	cfg, err := config.Load("entry.lua")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("entry.lua"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("data/text.xml", []byte("<text>&#x2014;</text>"), 0o600); err != nil {
		t.Fatal(err)
	}
	var report preflightReport
	report.encoding(cfg, nil)
	var out bytes.Buffer
	if code := report.write(&out); code != 0 ||
		!strings.Contains(out.String(), "WARN encoding cannot scan encoding: ") ||
		!strings.Contains(out.String(), "WARN encoding data/text.xml:1: ") ||
		!strings.HasSuffix(out.String(), "SUMMARY errors=0 warnings=2\n") {
		t.Fatalf("exit %d, report:\n%s", code, &out)
	}
}

func TestPreflightEncodingReportsScanLimits(t *testing.T) {
	preflightFixture(t, "sqlType = 'sqlite'\nsqlFile = 'database/example.sqlite'")
	preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer);")
	for i := range 11 {
		path := fmt.Sprintf("data/text%02d.lua", i)
		if err := os.WriteFile(path, []byte(strings.Repeat("local dash = '\u2014'\n", 5)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const large = "data/large.xml"
	if err := os.WriteFile(large, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(large, (16<<20)+1); err != nil {
		t.Fatal(err)
	}
	preflightRun(t, 0,
		"WARN encoding data/large.xml: skipped (exceeds 16 MiB scan limit)",
		"WARN encoding 5 additional encoding warning(s) omitted (limit 50 reached)",
		"SUMMARY errors=0 warnings=52")
}

func TestPreflightMySQLUnavailable(t *testing.T) {
	closed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := closed.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		if c, err := closed.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = closed.Close()
		<-done
	})
	preflightFixture(t, fmt.Sprintf("sqlType='mysql'\nsqlHost='127.0.0.1'\nsqlPort=%d\nsqlPass='preflight-secret'\nencryptionType='invalid'", port))
	report := preflightRun(t, 1,
		"ERROR db cannot connect to selected MySQL endpoint. Check sqlHost, sqlPort and whether MySQL is running.",
		"WARN encryption unknown encryptionType falls back to plain; set encryptionType to a supported value",
		"SKIP sql_mode database unavailable", "SKIP max_allowed_packet database unavailable",
		"SUMMARY errors=1 warnings=1")
	if strings.Contains(report, "preflight-secret") {
		t.Fatal("report leaked SQL password")
	}
}

type preflightShortWriter struct{}

func (preflightShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestPreflightAcceptsLoopbackAndRejectsWildcardMetrics(t *testing.T) {
	bound := metricsTestListener(t)
	preflightFixture(t, fmt.Sprintf(`
sqlType = 'sqlite'
sqlFile = 'database/example.sqlite'
slowScriptThresholdMs = 1
slowTickThresholdMs = 0
metricsListen = %q
enablePprof = true
`, bound.Addr().String()))
	preflightSeedSQLite(t, "CREATE TABLE accounts (id integer); CREATE TABLE players (id integer);")
	preflightRun(t, 0, "OK config passed", "SUMMARY errors=0 warnings=0")

	if err := os.WriteFile("entry.lua", []byte(`metricsListen = '0.0.0.0:9090'`), 0o600); err != nil {
		t.Fatal(err)
	}
	preflightRun(t, 1, "ERROR config metricsListen: expected a specific unicast IP and a port from 1 to 65535",
		"SKIP db configuration unavailable", "SUMMARY errors=1 warnings=0")
}

func TestPreflightConfigFailureAndShortWrite(t *testing.T) {
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	if code := PreflightCheck(context.Background(), config.Overrides{ConfigFile: "missing-file.lua"}, &out); code != 1 {
		t.Fatalf("exit %d", code)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := []string{
		"ERROR config Unable to load missing-file.lua! Check the --config path.",
		"SKIP paths configuration unavailable", "SKIP db configuration unavailable",
		"SKIP encryption configuration unavailable", "SKIP sql_mode configuration unavailable",
		"SKIP max_allowed_packet configuration unavailable", "SKIP tables configuration unavailable", "SKIP encoding configuration unavailable",
		"SKIP lua configuration unavailable", "SKIP datapack configuration unavailable",
		"SUMMARY errors=1 warnings=0",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("report:\n%s", out.String())
	}
	if code := (&preflightReport{}).write(preflightShortWriter{}); code != 1 {
		t.Fatalf("short write exit %d", code)
	}
}

func TestPreflightReportEscapesLineBreaks(t *testing.T) {
	var report preflightReport
	report.add(checkConfig, "WARN", "first\rsecond\nthird")

	var out strings.Builder
	if code := report.write(&out); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if want := `WARN config first\rsecond\nthird` + "\n"; !strings.HasPrefix(out.String(), want) {
		t.Fatalf("report = %q, want prefix %q", out.String(), want)
	}
}

func TestPreflightSQLiteWALReadOnly(t *testing.T) {
	preflightFixture(t, "sqlFile='database/example.sqlite'")
	preflightSeedSQLite(t, `
PRAGMA journal_mode=WAL;
PRAGMA wal_autocheckpoint=0;
CREATE TABLE accounts (id integer);
CREATE TABLE players (id integer);
`)
	before, err := os.ReadFile("database/example.sqlite-wal")
	if err != nil || len(before) == 0 {
		t.Fatalf("WAL fixture: %v", err)
	}
	preflightRun(t, 1,
		"ERROR db database/example.sqlite-wal: SQLite has a journal or WAL; stop the writer and check a clean database copy",
		"SUMMARY errors=1 warnings=0")
	after, err := os.ReadFile("database/example.sqlite-wal")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("WAL changed: %v", err)
	}
}

func TestPreflightPacketThreshold(t *testing.T) {
	for _, test := range []struct {
		limit   int64
		storage bool
		level   string
	}{
		{16776192, true, "OK"},
		{16776191, true, "WARN"},
		{16776191, false, "OK"},
	} {
		var report preflightReport
		report.packetLimit(test.limit, test.storage)
		if got := report.groups[checkPacket][0].level; got != test.level {
			t.Errorf("at %d bytes, house storage %t: got %s, want %s", test.limit, test.storage, got, test.level)
		}
	}
}

// A short outputLog name is checked like any other. The disabled values are skipped.
func TestPreflightOutputLogShortAndDisabledValues(t *testing.T) {
	for _, tc := range []struct {
		value           string
		warns           bool
		summaryWarnings string
	}{
		{"ab", true, "1"}, {"x", true, "1"}, {"yes", true, "1"},
		{"0", false, "0"}, {"false", false, "0"}, {"no", false, "0"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			preflightFixture(t, "")
			// A directory in place of the log file is not writable as a file.
			if err := os.MkdirAll(filepath.Join("logs", tc.value), 0o700); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			code := Main([]string{"--config", "entry.lua", "--check", "--runfile=server.pid", "--log=" + tc.value}, nil, &out)
			// The fixture has no SQLite file, so its one error is the missing database.
			if code != 1 || !strings.Contains(out.String(), "\nERROR db SQLite sqlFile ") {
				t.Fatalf("outputLog %q: exit %d, want 1 for the missing database:\n%s", tc.value, code, &out)
			}
			got := strings.Contains(out.String(), "cannot establish write access to output log")
			if got != tc.warns {
				t.Fatalf("outputLog %q: warning = %v, want %v:\n%s", tc.value, got, tc.warns, out.String())
			}
			if !strings.Contains(out.String(), "\nSUMMARY errors=1 warnings="+tc.summaryWarnings+"\n") {
				t.Fatalf("outputLog %q: unexpected summary:\n%s", tc.value, &out)
			}
		})
	}
}
