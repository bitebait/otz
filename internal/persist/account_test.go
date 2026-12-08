// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func TestFuturePremiumAnchor(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		now := testNow
		s, d := env(t, func(c *Config) { c.Clock = func() time.Time { return now } })
		anchor := int(now.Unix()) + 3600
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Premium", PremDays: 3, LastDay: anchor})

		s.RemovePremium(s.LoadAccount(10, true))
		if a := s.LoadAccount(10, true); a.PremiumDays != 3 || a.LastDay != uint32(anchor) {
			t.Fatalf("future anchor debited premium: %+v", a)
		}
		now = time.Unix(int64(anchor)+86400+3, 0)
		s.RemovePremium(s.LoadAccount(10, true))
		if a := s.LoadAccount(10, true); a.PremiumDays != 2 || a.LastDay != uint32(anchor+86400) {
			t.Fatalf("expected one completed day: %+v", a)
		}
	})
}

func TestSQLiteLiteralAccountName(t *testing.T) {
	s, d := env(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Team XW"})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Team_%\\West"})

	for _, tc := range []struct {
		name string
		id   uint32
	}{
		{"team xw", 10},
		{"team_%\\west", 11},
		{"team x_", 0},
		{"team %", 0},
	} {
		if id, ok := s.GetAccountID(tc.name); id != tc.id || ok != (tc.id != 0) {
			t.Errorf("account name %q: got (%d, %t), want %d", tc.name, id, ok, tc.id)
		}
		if exists := s.AccountNameExists(tc.name); exists != (tc.id != 0) {
			t.Errorf("account name %q: exists=%t, want %t", tc.name, exists, tc.id != 0)
		}
	}
}

func TestBcryptV22RecoveryKeys(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, legacy := range []string{"sha1", "plain"} {
			t.Run(legacy, func(t *testing.T) {
				_, d := env(t)
				mustExec(t, d, "ALTER TABLE guilds DROP COLUMN checkdata")
				mustExec(t, d, "UPDATE server_config SET value='22' WHERE config='db_version'")
				mustExec(t, d, "INSERT INTO server_config (config, value) VALUES ('password_type', '0')")
				const id, sentinelID = 10, 11
				const key = "REC'OVER_%"
				const password = "original-pass"
				mode := db.EncryptionPlain
				if legacy == "sha1" {
					mode = db.EncryptionSHA1
				}
				storedPassword := tools.Encrypt(password, enums.Encryption(mode), false)
				dbtest.AddAccount(t, d, dbtest.Account{ID: id, Name: "retained", Password: storedPassword, Key: key})
				dbtest.AddAccount(t, d, dbtest.Account{ID: sentinelID, Name: "no-key", Password: "other-pass"})
				fallback := modernConfig(t, "", false)
				s := New(d, Config{Holder: config.NewHolder(fallback)})
				opts := db.ManagerConfig{Bcrypt: true, BcryptLegacyType: legacy, AccountManager: true}
				if d.Engine() == db.EngineMySQL {
					names := rowsOf(t, d, "SELECT DATABASE() AS dbname", "dbname")
					if len(names) != 1 || names[0] == "" {
						t.Fatal("missing fixture database name")
					}
					opts.SQLDB = names[0]
				}
				m := db.NewManager(d, opts, nil)
				checkAccount := func(wantKey string) {
					t.Helper()
					a := s.LoadAccount(id, true)
					if a.RecoveryKey != wantKey || a.Password != storedPassword || s.LoadAccount(sentinelID, true).RecoveryKey != "0" {
						t.Fatal("migration changed unrelated credentials or stored the wrong recovery key")
					}
				}
				wantKey := key
				if legacy == "sha1" {
					wantKey = tools.TransformToSHA1(key, false)
					wantError := "accounts.key must hold at least 40 characters"
					if d.Engine() == db.EngineSQLite {
						wantError = "injected migration failure"
						mustExec(t, d, `CREATE TRIGGER reject_version BEFORE UPDATE ON server_config
							WHEN NEW.config = 'db_version' BEGIN SELECT RAISE(ABORT, 'injected migration failure'); END`)
						unknown := db.NewManager(d, db.ManagerConfig{Bcrypt: true, AccountManager: true}, nil)
						if err := unknown.Startup(false); err == nil || !strings.Contains(err.Error(), "bcryptLegacyType") {
							t.Fatalf("missing legacy mode error: %v", err)
						}
					}
					if err := m.Startup(false); err == nil || !strings.Contains(err.Error(), wantError) || m.GetDatabaseVersion() != 22 {
						t.Fatalf("failed migration did not stay at v22: %v", err)
					}
					checkAccount(key)
					if _, found := m.GetDatabaseConfigString("password_type"); !found {
						t.Fatal("failed migration removed password_type")
					}
					if _, found := m.GetDatabaseConfigInt("encryption"); found {
						t.Fatal("failed migration wrote the encryption marker")
					}
					if d.Engine() == db.EngineSQLite {
						mustExec(t, d, "DROP TRIGGER reject_version")
					} else {
						mustExec(t, d, "ALTER TABLE accounts MODIFY `key` VARCHAR(40) NOT NULL DEFAULT '0'")
					}
				}
				for range 2 {
					if err := m.Startup(false); err != nil || m.GetDatabaseVersion() != db.VersionDatabase {
						t.Fatalf("v22 startup: %v, version=%d", err, m.GetDatabaseVersion())
					}
					checkAccount(wantKey)
					if stored, found := m.GetDatabaseConfigInt("encryption"); !found || stored != mode {
						t.Fatalf("migration stored encryption=%d (present=%t), want %d", stored, found, mode)
					}
					if !CheckAccountPassword(s, s.LoadAccount(id, true), password, fallback) {
						t.Fatal("legacy password did not verify using the stored marker")
					}
					if !s.ValidRecoveryKey(id, key) || s.ValidRecoveryKey(id, key+"x") {
						t.Fatal("migrated recovery key did not verify exactly using the stored marker")
					}
					if _, found := m.GetDatabaseConfigString("password_type"); found {
						t.Fatal("migration left the obsolete password_type marker")
					}
				}
			})
		}
	})
}

func TestBcryptEmptyLegacyPassword(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		mustExec(t, d, "ALTER TABLE accounts ADD salt VARCHAR(40) NOT NULL DEFAULT ''")
		const id = 10
		dbtest.AddAccount(t, d, dbtest.Account{ID: id, Name: "empty-password", Password: ""})
		cfg := modernConfig(t, "plain", true)
		s := New(d, Config{Holder: config.NewHolder(cfg)})
		if !CheckAccountPassword(s, s.LoadAccount(id, true), "", cfg) ||
			!tools.CheckBcrypt("", s.LoadAccount(id, true).Password) {
			t.Fatal("empty legacy password did not authenticate and upgrade")
		}
	})
}

func TestBcryptBackends(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, salted := range []bool{false, true} {
			t.Run(fmt.Sprintf("salt=%t", salted), func(t *testing.T) {
				_, d := env(t)
				if salted {
					mustExec(t, d, "ALTER TABLE accounts ADD salt VARCHAR(40) NOT NULL DEFAULT ''")
				}
				off := modernConfig(t, "", false)
				on := modernConfig(t, "", true)
				s := New(d, Config{Holder: config.NewHolder(on), GenerateAccountSalt: true})
				const id = 10
				const character = "Auth Character"
				dbtest.AddAccount(t, d, dbtest.Account{ID: id, Name: "auth", Password: modernFixture})
				dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: character, AccountID: id})
				salt := ""
				if salted {
					salt = "imported-salt"
					mustExec(t, d, "UPDATE accounts SET salt=? WHERE id=?", salt, id)
				}
				account := s.LoadAccount(id, true)
				if !CheckAccountPassword(s, account, "CaseSensitive", off) ||
					!CheckWorldPassword(s, id, character, "CaseSensitive", off) ||
					CheckWorldPassword(s, 1, character, "CaseSensitive", off) ||
					CheckWorldPassword(s, id, "", "CaseSensitive", off) ||
					CheckAccountPassword(s, account, "casesensitive", off) {
					t.Fatal("bcrypt case, salt isolation, missing origin, or ownership check")
				}

				manager := db.NewManager(d, db.ManagerConfig{Bcrypt: true}, nil)
				if err := manager.CheckEncryption(); err != nil {
					t.Fatal(err)
				}
				if _, found := manager.GetDatabaseConfigString("encryption"); found {
					t.Fatal("bcrypt invented a legacy marker")
				}
				mustExec(t, d, "UPDATE accounts SET password=? WHERE id=?", salt+"Legacy", id)
				if CheckAccountPassword(s, account, "Legacy", off) ||
					!CheckAccountPassword(s, account, "Legacy", modernConfig(t, "plain", false)) {
					t.Fatal("missing legacy origin was inferred or explicit origin was ignored")
				}

				mustExec(t, d, "UPDATE accounts SET password=? WHERE id=?", "$2y$bad", id)
				manager.RegisterDatabaseConfigInt("encryption", db.EncryptionPlain)
				if CheckAccountPassword(s, account, "$2y$bad", on) {
					t.Fatal("malformed bcrypt fell back to plain")
				}

				for _, mode := range []int32{db.EncryptionPlain, db.EncryptionMD5, db.EncryptionSHA1, db.EncryptionSHA256, db.EncryptionSHA512} {
					manager.RegisterDatabaseConfigInt("encryption", mode)
					legacy := tools.Encrypt(salt+"Legacy", enums.Encryption(mode), false)
					mustExec(t, d, "UPDATE accounts SET password=? WHERE id=?", legacy, id)
					if !CheckAccountPassword(s, account, "Legacy", off) ||
						CheckAccountPassword(s, account, "wrong", on) ||
						s.LoadAccount(id, true).Password != legacy {
						t.Fatalf("legacy verification or read-only login failed for mode %d", mode)
					}
				}

				manager.RegisterDatabaseConfigInt("encryption", db.EncryptionMD5)
				const recovery = "recover%_"
				if !s.SetRecoveryKey(id, recovery) || !s.ValidRecoveryKey(id, recovery) ||
					s.ValidRecoveryKey(id, "bad") {
					t.Fatal("recovery key roundtrip")
				}
				long := strings.Repeat("x", 73)
				for _, password := range []string{long, "legacy\x00password", "Legacy"} {
					legacy := tools.Encrypt(salt+password, enums.ENCRYPTION_MD5, false)
					mustExec(t, d, "UPDATE accounts SET password=? WHERE id=?", legacy, id)
					if !CheckAccountPassword(s, account, password, on) {
						t.Fatal("valid legacy password rejected")
					}
					got := s.LoadAccount(id, true)
					if tools.BcryptPasswordValid(password) {
						if !tools.CheckBcrypt(password, got.Password) {
							t.Fatal("upgrade did not commit")
						}
					} else if got.Password != legacy {
						t.Fatal("unrepresentable legacy password was upgraded")
					}
					if got.Salt != salt || !s.ValidRecoveryKey(id, recovery) {
						t.Fatal("upgrade changed the salt or recovery key")
					}
				}
				if s.SetPassword(id, long) || s.CreateAccount("invalid-bcrypt", "bad\x00password") != 0 {
					t.Fatal("wrote an unrepresentable password")
				}
				if !s.SetPassword(id, "TemporaryPassword") ||
					!CheckWorldPassword(s, id, character, "TemporaryPassword", off) ||
					!s.ValidRecoveryKey(id, recovery) || s.LoadAccount(id, true).Salt != salt {
					t.Fatal("password reset failed or changed recovery credentials")
				}
				created := uint32(s.CreateAccount("new-bcrypt", "NewPassword"))
				a := s.LoadAccount(created, true)
				if created == 0 || !tools.CheckBcrypt("NewPassword", a.Password) || (a.Salt != "") != salted {
					t.Fatal("new account did not store a bcrypt hash and preserve salt policy")
				}
				mismatch := db.NewManager(d, db.ManagerConfig{Bcrypt: true, BcryptLegacyType: "sha1"}, nil)
				if err := mismatch.CheckEncryption(); err == nil {
					t.Fatal("explicit origin conflicts with the stored origin")
				}
				if mode, found := manager.GetDatabaseConfigInt("encryption"); !found || mode != db.EncryptionMD5 {
					t.Fatal("bcrypt replaced the legacy marker")
				}
			})
		}
	})
}

func TestBcryptConcurrentUpgrade(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		mustExec(t, d, "ALTER TABLE accounts ADD salt VARCHAR(40) NOT NULL DEFAULT ''")
		const id = 10
		dbtest.AddAccount(t, d, dbtest.Account{ID: id, Name: "auth-race", Password: "Legacy"})
		mustExec(t, d, "INSERT INTO server_config (config, value) VALUES ('encryption', '0')")
		cfg := modernConfig(t, "", true)
		opts := Config{Holder: config.NewHolder(cfg)}
		s := New(d, opts)
		account := s.LoadAccount(id, true)
		start := make(chan struct{})
		result := make(chan bool, 2)
		for range 2 {
			go func() {
				<-start
				result <- CheckAccountPassword(s, account, "Legacy", cfg)
			}()
		}
		close(start)
		first, second := <-result, <-result
		if !first || !second || !tools.CheckBcrypt("Legacy", s.LoadAccount(id, true).Password) {
			t.Fatal("simultaneous upgrades with an empty salt did not both verify")
		}

		mustExec(t, d, "UPDATE accounts SET password='Legacy' WHERE id=?", id)
		fail := New(&authRaceSource{Source: d, failCommit: true}, opts)
		if CheckAccountPassword(fail, account, "Legacy", cfg) || s.LoadAccount(id, true).Password != "Legacy" {
			t.Fatal("failed commit authenticated or left the password changed")
		}

		changes := 0
		race := New(&authRaceSource{Source: d, beforeBegin: func() {
			changes++
			if changes == 1 {
				mustExec(t, d, "UPDATE accounts SET password='legacy' WHERE id=?", id)
			}
		}}, opts)
		if !CheckAccountPassword(race, account, "Legacy", cfg) || changes != 2 {
			t.Fatal("case-only update did not force byte-exact CAS and revalidation")
		}

		mustExec(t, d, "UPDATE accounts SET password='Legacy' WHERE id=?", id)
		const legacy, changedLegacy = "Legacy", "legacy"
		changes = 0
		passwords := [2]string{legacy, changedLegacy}
		race = New(&authRaceSource{Source: d, beforeBegin: func() {
			changes++
			mustExec(t, d, "UPDATE accounts SET password=? WHERE id=?", passwords[changes%len(passwords)], id)
		}}, opts)
		if !CheckAccountPassword(race, account, legacy, cfg) || changes != 3 || s.LoadAccount(id, true).Password != changedLegacy {
			t.Fatalf("valid credential was rejected or overwritten after %d CAS attempts", changes)
		}

		mustExec(t, d, "UPDATE accounts SET password='Legacy' WHERE id=?", id)
		race = New(&authRaceSource{Source: d, beforeBegin: func() {
			mustExec(t, d, "UPDATE accounts SET salt='new-salt' WHERE id=?", id)
		}}, opts)
		if CheckAccountPassword(race, account, "Legacy", cfg) || s.LoadAccount(id, true).Password != "Legacy" {
			t.Fatal("concurrent salt change was overwritten or authenticated")
		}

		mustExec(t, d, "UPDATE accounts SET password='Legacy', salt='' WHERE id=?", id)
		race = New(&authRaceSource{Source: d, beforeBegin: func() {
			mustExec(t, d, "UPDATE accounts SET password=? WHERE id=?", modernFixture, id)
		}}, opts)
		if CheckAccountPassword(race, account, "Legacy", cfg) || s.LoadAccount(id, true).Password != modernFixture {
			t.Fatal("concurrent password reset was overwritten or authenticated with the stale password")
		}
	})
}

func testWaitDeadline(t *testing.T) <-chan time.Time {
	t.Helper()
	wait := 2 * time.Minute
	if deadline, ok := t.Deadline(); ok {
		remaining := time.Until(deadline)
		// Leave time for cleanup before the test binary panics.
		wait = remaining - min(5*time.Second, remaining/5)
	}
	timer := time.NewTimer(wait)
	t.Cleanup(func() { timer.Stop() })
	return timer.C
}

func TestBcryptCASCommitsOneUpgrade(t *testing.T) {
	_, d := env(t)
	const id, password, salt = 10, "Legacy", "legacy-salt-"
	dbtest.AddAccount(t, d, dbtest.Account{ID: id, Name: "legacy-account", Password: salt + password})
	mustExec(t, d, "ALTER TABLE accounts ADD salt VARCHAR(40) NOT NULL DEFAULT ''")
	mustExec(t, d, "UPDATE accounts SET salt = ? WHERE id = ?", salt, id)
	mustExec(t, d, "CREATE TABLE password_updates (account_id INTEGER NOT NULL)")
	mustExec(t, d, `CREATE TRIGGER count_password_changes AFTER UPDATE OF password ON accounts BEGIN
		INSERT INTO password_updates VALUES (NEW.id);
	END;`)
	cfg := modernConfig(t, "plain", true)
	const workers = 3
	ready := make(chan struct{}, workers)
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	defer release()
	s := New(&authRaceSource{Source: d, beforeBegin: func() {
		select {
		case ready <- struct{}{}:
			<-released
		case <-released:
		}
	}}, testConfig())
	account := s.LoadAccount(id, true)
	results := make(chan bool, workers)
	deadline := testWaitDeadline(t)
	for range workers {
		go func() { results <- CheckAccountPassword(s, account, password, cfg) }()
	}
	for range workers {
		select {
		case <-ready:
		case <-results:
			t.Fatal("authentication finished before reaching the CAS barrier")
		case <-deadline:
			t.Fatal("not all authentication calls reached the CAS barrier")
		}
	}
	release()
	for range workers {
		select {
		case ok := <-results:
			if !ok {
				t.Error("valid password rejected after a concurrent upgrade")
			}
		case <-deadline:
			t.Fatal("concurrent upgrades did not finish")
		}
	}
	if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM password_updates WHERE account_id = 10"); n != 1 {
		t.Fatalf("committed password updates = %d, want 1", n)
	}
	stored := s.LoadAccount(id, true)
	if stored.Salt != salt || !tools.CheckBcrypt(password, stored.Password) {
		t.Fatal("the upgrade changed the salt or did not store a valid bcrypt hash")
	}
}

func TestPremiumBatch(t *testing.T) {
	_, d := env(t)
	now := testNow.Unix()
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Free", LastDay: 0})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Premium", PremDays: 5, LastDay: int(now - 86400)})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 12, Name: "New", PremDays: 5, LastDay: 0})
	spy := dbtest.NewSpy(d)
	s := New(spy, testConfig())
	spy.Reset()
	if !s.UpdatePremiumDays() {
		t.Fatal("update failed")
	}
	var reads int
	for _, st := range spy.Statements() {
		if st.Kind == "store" {
			reads++
		}
	}
	if reads != 1 {
		t.Fatalf("account reads = %d, want 1", reads)
	}
	wantRows(t, "premium", rows(t, d, "SELECT id, premdays, lastday FROM accounts WHERE id >= 10 ORDER BY id", "id", "premdays", "lastday"),
		"id=10|premdays=0|lastday=0", "id=11|premdays=4|lastday="+itoa64(now), "id=12|premdays=5|lastday="+itoa64(now))
}
