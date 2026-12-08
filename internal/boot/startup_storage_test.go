// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/world"
)

func TestOpenDatabaseInitializesOnlyMissingDefaultSQLite(t *testing.T) {
	schema, err := os.ReadFile("../../" + initSQLiteSchema)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path                             string
		installSchema, badSchema, danglingLink bool
		existing, wantInit                     bool
	}{
		{name: "bundled defaults", path: defaultSQLiteFile, installSchema: true, wantInit: true},
		{name: "custom path", path: "custom.s3db", installSchema: true},
		{name: "no schema", path: defaultSQLiteFile},
		{name: "invalid schema", path: defaultSQLiteFile, installSchema: true, badSchema: true},
		{name: "existing file", path: defaultSQLiteFile, installSchema: true, existing: true},
		{name: "dangling symlink", path: defaultSQLiteFile, installSchema: true, danglingLink: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tc.installSchema {
				if err := os.Mkdir("schemas", 0o700); err != nil {
					t.Fatal(err)
				}
				contents := schema
				if tc.badSchema {
					contents = []byte("INVALID SQL;")
				}
				if err := os.WriteFile(initSQLiteSchema, contents, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			const invalidDatabase = "existing invalid SQLite contents"
			if tc.existing {
				if err := os.WriteFile(tc.path, []byte(invalidDatabase), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.danglingLink {
				if err := os.Symlink("missing.s3db", tc.path); err != nil {
					t.Skipf("cannot create symlink: %v", err)
				}
			}
			settings := fmt.Sprintf("sqlType = 'SQLite'\nsqlFile = %q\naccountManager = true\nencryptionType = 'plain'\n", tc.path)
			if err := os.WriteFile(config.DefaultFile, []byte(settings), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(config.DefaultFile)
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			s := &Server{Config: cfg, out: newConsole(&out)}
			s.slog = newLogger(s.out)
			_, err = s.openDatabase()
			if s.DB != nil {
				t.Cleanup(func() {
					if err := s.DB.Close(); err != nil {
						t.Error(err)
					}
				})
			}
			if s.sqliteAutoInitialized != tc.wantInit || tc.wantInit && err != nil {
				t.Fatalf("auto-initialized = %t, error = %v:\n%s", s.sqliteAutoInitialized, err, &out)
			}
			if announced := strings.Contains(out.String(), `>> Initializing new SQLite database "theforgottenserver.s3db" (Account Manager: 1/1)...`); announced != (tc.wantInit || tc.badSchema) {
				t.Fatalf("unexpected startup output:\n%s", &out)
			}
			switch {
			case tc.wantInit:
				account, err := s.DB.StoreQuery("SELECT name, password FROM accounts WHERE id = 1")
				if err != nil || account == nil {
					t.Fatalf("query bundled Account Manager: %v", err)
				}
				defer account.Close()
				if account.String("name") != "1" || account.String("password") != "1" {
					t.Fatal("expected bundled Account Manager credentials")
				}
			case tc.existing:
				if contents, err := os.ReadFile(tc.path); err != nil || string(contents) != invalidDatabase {
					t.Fatalf("existing database contents = %q, error = %v", contents, err)
				}
			case tc.danglingLink:
				if target, err := os.Readlink(tc.path); err != nil || target != "missing.s3db" {
					t.Fatalf("database symlink = %q, error = %v", target, err)
				}
			default:
				if _, err := os.Lstat(tc.path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected missing database, got %v", err)
				}
			}
		})
	}
}

func TestOpenDatabaseReportsCauseAndGuidance(t *testing.T) {
	check := func(t *testing.T, sqlType, sqlFile, cause, guidance string) {
		t.Helper()
		cfgFile := filepath.Join(t.TempDir(), "config.lua")
		lua := fmt.Sprintf("sqlType = %q\nsqlFile = %q\n", sqlType, sqlFile)
		if err := os.WriteFile(cfgFile, []byte(lua), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(cfgFile)
		if err != nil {
			t.Fatal(err)
		}

		var out strings.Builder
		s := &Server{Config: cfg, out: newConsole(&out)}
		s.slog = newLogger(s.out)
		if _, err := s.openDatabase(); err == nil {
			s.DB.Close()
			t.Fatal("expected database startup to fail")
		}
		if output := out.String(); !strings.Contains(output, cause) || !strings.Contains(output, guidance) || strings.Contains(output, "--init-sqlite") {
			t.Errorf("expected cause %q and guidance %q in output:\n%s", cause, guidance, output)
		}
	}

	t.Run("sqlite permission denied", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "unreadable.sqlite")
		if err := os.WriteFile(file, nil, 0); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(file)
		if err == nil {
			f.Close()
			t.Skip("file mode does not deny access to this process")
		}
		if !os.IsPermission(err) {
			t.Fatal(err)
		}
		check(t, "SQLite", file, "unable to open database file", "Permission denied for SQLite sqlFile")
	})
	t.Run("sqlite directory", func(t *testing.T) {
		check(t, "SQLite", t.TempDir(), "not a valid SQLite database file", "Point sqlFile at a valid database or restore a backup.")
	})

	t.Run("unknown sqlType", func(t *testing.T) {
		check(t, "oracle", "", "db: unknown sqlType \"oracle\"", "Set sqlType to sqlite or mysql in the configuration.")
	})
}

func TestSQLiteInitCommandQuotesPaths(t *testing.T) {
	for _, tc := range []struct {
		name, config, file, want string
		windows                  bool
	}{
		{"POSIX default config", "", "new database.s3db", "./otz --init-sqlite", false},
		{"Windows default config", "", "new database.s3db", ".\\otz.exe --init-sqlite", true},
		{"POSIX", `-server $local="test".lua`, "db/first \\`copy`.s3db", "./otz --config \"./-server \\$local=\\\"test\\\".lua\" --init-sqlite=\"db/first \\\\\\`copy\\`.s3db\"", false},
		{"Windows PowerShell", `C:\server files\test=$local.lua`, `D:\db files\-first.s3db`, ".\\otz.exe --config \"C:\\server files\\test=`$local.lua\" --init-sqlite=\"D:\\db files\\-first.s3db\"", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sqliteInitCommand(tc.config, tc.file, tc.windows); got != tc.want {
				t.Fatalf("command = %q, want %q", got, tc.want)
			}
		})
	}
}

// After a supplementary item XML load fails, only an explicit affirmative answer allows boot to proceed with the binary item definitions.
// OTB alone; any other input, EOF or absent stdin stops with the original message.
func TestLoadItemsXMLFailurePromptsToContinue(t *testing.T) {
	cases := []struct {
		name      string
		stdin     string
		noStdin   bool
		continue_ bool
	}{
		{"y", "y\n", false, true},
		{"Y", "Y", false, true},
		{"n", "n\n", false, false},
		{"unrecognized key", "x\n", false, false},
		{"EOF", "", false, false},
		{"no standard input", "", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newReservedEnv(t, "")
			root := refRoot(t)
			// Symlink original data/ except for an invalid items/items.xml.
			data := filepath.Join(env.dir, "data")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.MkdirAll(filepath.Join(data, "items"), 0o755))
			ents, err := os.ReadDir(filepath.Join(root, "data"))
			must(err)
			for _, e := range ents {
				if e.Name() != "items" {
					must(os.Symlink(filepath.Join(root, "data", e.Name()), filepath.Join(data, e.Name())))
				}
			}
			for _, f := range []string{"items.otb", "randomization.xml"} {
				must(os.Symlink(filepath.Join(root, "data", "items", f), filepath.Join(data, "items", f)))
			}
			must(os.WriteFile(filepath.Join(data, "items", "items.xml"), []byte("<items><item id="), 0o600))
			cfg, err := os.ReadFile(env.opts.Overrides.ConfigFile)
			must(err)
			must(os.WriteFile(env.opts.Overrides.ConfigFile, append(cfg, "\ndataDirectory = "+strconv.Quote(data+"/")+"\n"...), 0o600))
			if !c.noStdin {
				env.opts.Stdin = strings.NewReader(c.stdin)
			}

			s, err := Boot(env.opts)
			out := env.out.String()
			requireInOrder(t, out, ">> Loading items (XML)", "[Warning - Items::loadFromXml] Cannot load items file.",
				"Unable to load items (XML)! Continue? (y/N)")
			if !c.continue_ {
				if err == nil {
					s.Close()
					t.Fatal("Boot should stop.")
				}
				if !strings.Contains(out, "> ERROR: Unable to load items (XML)!") || strings.Contains(out, ">> Loading groups") {
					t.Errorf("unexpected shutdown output:\n%s", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("Boot: %v\n%s", err, out)
			}
			t.Cleanup(s.Close)
			requireInOrder(t, out, "Unable to load items (XML)! Continue? (y/N)", ">> Loading groups", ">> Loading map and spawns...")
			if s.Items == nil || s.Items.Get(2160).ID != 2160 {
				t.Error("catalogue only with OTB missing")
			}
		})
	}
}

// INIT loads storage and updates premium; save persists VM changes to the same store.
func TestBootLoadsAccountPremiumSQLite(t *testing.T) {
	now := time.Now().Unix()
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true,
		config: "freePremium = false\nsaveGlobalStorage = true\n",
		preBoot: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `INSERT INTO global_storage (key,world_id,value) VALUES (88771,0,'123')`)
			if _, err := db.Exec(`UPDATE accounts SET premdays=5,lastday=? WHERE id=10`, now-2*86400-30); err != nil {
				t.Fatal(err)
			}
		},
		place: placeChatTestCharacters(chatTestMage),
	})
	var days int
	if err := w.db.QueryRow(`SELECT premdays FROM accounts WHERE id=10`).Scan(&days); err != nil {
		t.Fatal(err)
	}
	if days != 3 {
		t.Errorf("Premium after INIT=%d, want 3", days)
	}
	var luaErr error
	w.onQueue(func(g *world.Game) {
		luaErr = w.s.Scripts.TalkActions.Interface().State().DoString(`assert(getGlobalStorageValue(88771) == 123); assert(setGlobalStorageValue(88771, "456"))`)
		if luaErr == nil {
			g.SaveServer(false)
		}
	})
	if luaErr != nil {
		t.Fatalf("Storage loaded at VM: %v", luaErr)
	}
	w.onQueue(func(*world.Game) {})
	if err := w.s.Game.WaitForWorldPersistence(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := w.db.QueryRow(`SELECT value FROM global_storage WHERE key=88771 AND world_id=0`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "456" {
		t.Errorf("storage after save=%q, want 456", value)
	}
}

// Use a dedicated disposable database for the MariaDB persistence check.
func TestBootLoadsAccountPremiumMariaDB(t *testing.T) {
	fixture := openMySQLTestDatabase(t, "TFS3777_STATE_MYSQL", "tfs_state_fixture")
	db := fixture.db
	seedAlice(t, db)
	execFixtureSQL(t, db, "INSERT INTO global_storage (`key`,world_id,value) VALUES (88771,0,'123')")
	if _, err := db.Exec("UPDATE accounts SET premdays=5,lastday=? WHERE id=10", time.Now().Unix()-2*86400-30); err != nil {
		t.Fatal(err)
	}
	env := newReservedEnv(t, combatTestConfig+fixture.config+"freePremium = false\nsaveGlobalStorage = true\n")
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	var days int
	if err := db.QueryRow("SELECT premdays FROM accounts WHERE id=10").Scan(&days); err != nil {
		t.Fatal(err)
	}
	if days != 3 {
		t.Errorf("premium=%d, want 3", days)
	}
	result := make(chan error, 1)
	if !s.Queue.Post(func() {
		e := s.Scripts.TalkActions.Interface().State().DoString(`assert(getGlobalStorageValue(88771) == 123); assert(setGlobalStorageValue(88771, "456"))`)
		if e == nil {
			s.Game.SaveServer(false)
		}
		result <- e
	}) {
		t.Fatal("closed queue")
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	barrier := make(chan struct{})
	if !s.Queue.Post(func() { close(barrier) }) {
		t.Fatal("closed queue")
	}
	<-barrier
	if err := s.Game.WaitForWorldPersistence(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := db.QueryRow("SELECT value FROM global_storage WHERE `key`=88771 AND world_id=0").Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "456" {
		t.Errorf("storage=%q, want 456", value)
	}
}
