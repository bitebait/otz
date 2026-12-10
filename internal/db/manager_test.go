// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestHashHexVectors(t *testing.T) {

	cases := []struct {
		enc  int32
		in   string
		want string
	}{
		{EncryptionMD5, "1", "c4ca4238a0b923820dcc509a6f75849b"},
		{EncryptionMD5, "abc", "900150983cd24fb0d6963f7d28e17f72"},
		{EncryptionSHA1, "1", "356a192b7913b04c54574d18c28d46e6395428ab"},
		{EncryptionSHA256, "1", "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b"},
		{EncryptionSHA512, "1", "4dff4ea340f0a823f15d3f4f01ab62eae0e5da579ccb851f8db9dfe84c58b2b37b89903a740e1ee172da793a6e79d560e5f7f9bd058a12a280433ed6fa46510a"},
		{EncryptionPlain, "texto", "texto"},
	}
	for _, c := range cases {
		if got := hashHex(c.enc, c.in); got != c.want {
			t.Errorf("hashHex(%d, %q) = %q, want %q", c.enc, c.in, got, c.want)
		}
	}
	m := &Manager{cfg: ManagerConfig{Encryption: EncryptionMD5}}
	if m.encrypt("1", true) != strings.ToUpper("c4ca4238a0b923820dcc509a6f75849b") {
		t.Error("encrypt upper")
	}
	m.cfg.Encryption = EncryptionPlain
	if m.encrypt("abc", true) != "ABC" || m.encrypt("abc", false) != "abc" {
		t.Error("encrypt plain")
	}
}

func TestManagerConfigRoundTrip(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	m := NewManager(h, ManagerConfig{}, quiet)
	if _, ok := m.GetDatabaseConfigInt("x"); ok {
		t.Fatal("x does not exist")
	}
	m.RegisterDatabaseConfigInt("x", 7)
	m.RegisterDatabaseConfigInt("x", 8)
	if v, ok := m.GetDatabaseConfigInt("x"); !ok || v != 8 {
		t.Errorf("x = %d, %v", v, ok)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `server_config` WHERE `config` = 'x'"); n != 1 {
		t.Errorf("config x has %d rows, want 1", n)
	}
	m.RegisterDatabaseConfigString("s", "it's ok")
	m.RegisterDatabaseConfigString("s", "outro '; DROP TABLE server_config; --")
	if v, ok := m.GetDatabaseConfigString("s"); !ok || v != "outro '; DROP TABLE server_config; --" {
		t.Errorf("s = %q, %v", v, ok)
	}
	if !m.TableExists("server_config") || m.TableExists("nao_existe") || !m.TriggerExists("oncreate_guilds") || m.TriggerExists("nao_existe") {
		t.Error("TableExists/TriggerExists")
	}
	if !m.IsDatabaseSetup() || !m.OptimizeTables() {
		t.Error("IsDatabaseSetup/OptimizeTables (VACUUM)")
	}
}

func addAccounts(t *testing.T, d DB, n int) {
	t.Helper()
	for i := 2; i <= n; i++ {
		if _, err := d.Exec("INSERT INTO `accounts` (`id`, `name`, `password`, `key`) VALUES (?, ?, ?, ?)", i, fmt.Sprint("conta", i), fmt.Sprint("senha", i), fmt.Sprint("chave", i)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckEncryptionConvertsEveryAccount(t *testing.T) {
	for _, tc := range []struct {
		enc  int32
		name string
	}{{EncryptionMD5, "MD5"}, {EncryptionSHA1, "SHA1"}, {EncryptionSHA256, "SHA256"}, {EncryptionSHA512, "SHA512"}} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := newSQLite(t, true)
			addAccounts(t, h, 4)
			log, lb := newLogger()

			m := NewManager(h, ManagerConfig{Encryption: EncryptionPlain}, log)
			m.CheckEncryption()
			if v, _ := m.GetDatabaseConfigInt("encryption"); v != EncryptionPlain {
				t.Fatalf("encryption = %d", v)
			}

			m = NewManager(h, ManagerConfig{Encryption: tc.enc}, log)
			m.CheckEncryption()
			if v, _ := m.GetDatabaseConfigInt("encryption"); v != tc.enc {
				t.Errorf("encryption = %d, want %d", v, tc.enc)
			}
			r, _ := h.StoreQuery("SELECT `id`, `password`, `key` FROM `accounts` ORDER BY `id`")
			want := map[int64][2]string{1: {"1", "0"}, 2: {"senha2", "chave2"}, 3: {"senha3", "chave3"}, 4: {"senha4", "chave4"}}
			rows := 0
			for {
				w := want[r.Int("id")]
				if r.String("password") != hashHex(tc.enc, w[0]) || r.String("key") != hashHex(tc.enc, w[1]) {
					t.Errorf("account %d: password=%q key=%q", r.Int("id"), r.String("password"), r.String("key"))
				}
				rows++
				if !r.Next() {
					break
				}
			}
			r.Close()
			if rows != 4 {
				t.Errorf("%d accounts", rows)
			}
			if !strings.Contains(lb.String(), "Encryption") {
				t.Errorf("without a message of conversion:\n%s", lb.String())
			}

			before := count(t, h, "SELECT COUNT(*) AS `n` FROM `accounts` WHERE `password` = '"+hashHex(tc.enc, "senha2")+"'")
			m.CheckEncryption()
			other := EncryptionSHA512
			if tc.enc == EncryptionSHA512 {
				other = EncryptionMD5
			}
			NewManager(h, ManagerConfig{Encryption: other}, log).CheckEncryption()
			NewManager(h, ManagerConfig{Encryption: EncryptionPlain}, log).CheckEncryption()
			after := count(t, h, "SELECT COUNT(*) AS `n` FROM `accounts` WHERE `password` = '"+hashHex(tc.enc, "senha2")+"'")
			if before != 1 || after != 1 {
				t.Errorf("password changed: %d → %d", before, after)
			}
			if v, _ := m.GetDatabaseConfigInt("encryption"); v != tc.enc {
				t.Errorf("encryption changed to %d", v)
			}
			for _, w := range []string{"cannot change the encryption to " + strings.ToUpper(encryptionNames[other]), "cannot switch from hashed passwords to plain text"} {
				if !strings.Contains(strings.ToUpper(lb.String()), strings.ToUpper(w)) {
					t.Errorf("log without %q:\n%s", w, lb.String())
				}
			}
		})
	}
}

func TestCheckEncryptionFirstRunAccountManager(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	m := NewManager(h, ManagerConfig{Encryption: EncryptionMD5, AccountManager: true}, quiet)
	m.CheckEncryption()
	r, _ := h.StoreQuery("SELECT `password` FROM `accounts` WHERE `id` = 1")
	if got := r.String("password"); got != hashHex(EncryptionMD5, "1") {
		t.Errorf("password of the account 1 = %q", got)
	}
	r.Close()
}

func TestCheckEncryptionFailureRollsBack(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	addAccounts(t, h, 3)
	NewManager(h, ManagerConfig{Encryption: EncryptionPlain}, quiet).CheckEncryption()

	if err := h.Query("CREATE TRIGGER `test_failure` BEFORE UPDATE ON `accounts` WHEN OLD.`id` = 3 BEGIN SELECT RAISE(ABORT, 'test failure'); END;"); err != nil {
		t.Fatal(err)
	}
	NewManager(h, ManagerConfig{Encryption: EncryptionSHA1}, quiet).CheckEncryption()
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `accounts` WHERE `password` IN ('1', 'senha2', 'senha3')"); n != 3 {
		t.Errorf("%d accounts in plain, want 3: the conversion had to undo everything", n)
	}
	m := NewManager(h, ManagerConfig{}, quiet)
	if v, _ := m.GetDatabaseConfigInt("encryption"); v != EncryptionPlain {
		t.Errorf("encryption = %d, want plain", v)
	}
}

func TestEncryptionReadFailure(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	addAccounts(t, h, 2)
	NewManager(h, ManagerConfig{Encryption: EncryptionPlain}, quiet).CheckEncryption()
	m := NewManager(h, ManagerConfig{Encryption: EncryptionSHA256}, quiet)

	if err := h.Query("ALTER TABLE accounts RENAME TO l6_accounts"); err != nil {
		t.Fatal(err)
	}
	m.CheckEncryption()
	if got, ok := m.GetDatabaseConfigInt("encryption"); !ok || got != EncryptionPlain {
		t.Errorf("read failed, encryption = %d (%t), expected plain", got, ok)
	}
	if err := h.Query("ALTER TABLE l6_accounts RENAME TO accounts"); err != nil {
		t.Fatal(err)
	}

	m.CheckEncryption()
	if got, ok := m.GetDatabaseConfigInt("encryption"); !ok || got != EncryptionSHA256 {
		t.Errorf("retry: encryption = %d (%t), expected SHA256", got, ok)
	}
	if n := count(t, h, "SELECT COUNT(*) AS n FROM accounts WHERE password = '"+hashHex(EncryptionSHA256, "senha2")+"'"); n != 1 {
		t.Errorf("retry: %d accounts converted to the expected password, want 1", n)
	}
}

func TestAccountManagerFirstRunRollback(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	if err := h.Query("CREATE TRIGGER l6_fail BEFORE UPDATE ON accounts BEGIN SELECT RAISE(ABORT, 'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	m := NewManager(h, ManagerConfig{Encryption: EncryptionSHA256, AccountManager: true}, quiet)
	m.CheckEncryption()
	if got, ok := m.GetDatabaseConfigInt("encryption"); ok {
		t.Errorf("first boot recorded encryption=%d despite of the failure", got)
	}
	if err := h.Query("DROP TRIGGER l6_fail"); err != nil {
		t.Fatal(err)
	}
	m.CheckEncryption()
	if got, ok := m.GetDatabaseConfigInt("encryption"); !ok || got != EncryptionSHA256 {
		t.Errorf("retry: encryption = %d (%t), expected SHA256", got, ok)
	}
	if n := count(t, h, "SELECT COUNT(*) AS n FROM accounts WHERE id = 1 AND password = '"+hashHex(EncryptionSHA256, "1")+"'"); n != 1 {
		t.Error("retry did not convert the password of the account 1")
	}
}

func TestCheckTriggersRecreatesSchemaTriggers(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	norm := func(s string) string {
		s = strings.NewReplacer("`", `"`, "'", `"`).Replace(s)
		return strings.ToUpper(strings.Join(strings.Fields(s), ""))
	}
	orig := map[string]string{}
	r, _ := h.StoreQuery("SELECT `name`, `sql` FROM `sqlite_master` WHERE `type` = 'trigger'")
	var names []string
	for {
		name := r.String("name")
		orig[name] = norm(r.String("sql"))
		if name == "ondelete_tiles" {
			orig[name] = strings.Replace(orig[name], `OLD."ID";`, `OLD."ID"AND"WORLD_ID"=OLD."WORLD_ID";`, 1)
		}
		names = append(names, name)
		if !r.Next() {
			break
		}
	}
	r.Close()
	if len(names) != 37 {
		t.Fatalf("%d triggers in the schema", len(names))
	}
	for _, n := range names {
		if err := h.Query("DROP TRIGGER `" + n + "`;"); err != nil {
			t.Fatal(err)
		}
	}
	log, lb := newLogger()
	NewManager(h, ManagerConfig{}, log).CheckTriggers()
	if strings.Contains(lb.String(), "level=ERROR") {
		t.Fatalf("error to the recreate:\n%s", lb.String())
	}
	if got := strings.Count(lb.String(), "does not exist, creating it..."); got != 37 {
		t.Errorf("%d triggers recreated, want 37", got)
	}
	r, _ = h.StoreQuery("SELECT `name`, `sql` FROM `sqlite_master` WHERE `type` = 'trigger'")
	n := 0
	for {
		name := r.String("name")
		n++
		if got := norm(r.String("sql")); got != orig[name] {
			t.Errorf("trigger %s differs from the schema:\n  schema: %s\n  manager: %s", name, orig[name], got)
		}
		if !r.Next() {
			break
		}
	}
	r.Close()
	if n != 37 {
		t.Errorf("%d triggers after", n)
	}

	if _, err := h.Exec("INSERT INTO `players` (`id`, `name`, `group_id`, `account_id`, `town_id`, `conditions`, `rank_id`) VALUES (100, 'Teste', 1, 1, 1, x'', 0)"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, h, "SELECT COUNT(*) AS `n` FROM `player_skills` WHERE `player_id` = 100"); n != 7 {
		t.Errorf("skills = %d, want 7", n)
	}
	if err := h.Query("INSERT INTO `players` (`id`, `name`, `group_id`, `account_id`, `town_id`, `conditions`, `rank_id`) VALUES (101, 'Missing Account', 1, 999, 1, x'', 0)"); err == nil {
		t.Error("oninsert_players should refuse account missing")
	}
}

func TestStartupEmptyDatabase(t *testing.T) {
	pool := sql.OpenDB(testDriverConnector(func() driver.Conn { return testDriverConn{} }))
	c := newCore(&mysqlDialect{}, pool, &Options{Logger: quiet})
	t.Cleanup(func() { _ = c.Close() })
	err := NewManager(c, ManagerConfig{}, quiet).Startup(false)
	const want = "The database you have specified in config.lua is empty, please import schemas/<engine>.sql to the database."
	if err != ErrDatabaseEmpty || err.Error() != want {
		t.Fatalf("Startup = %v, want ErrDatabaseEmpty with the original text", err)
	}
}

func TestStartupOnSchema(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	log, lb := newLogger()
	if err := NewManager(h, ManagerConfig{Encryption: EncryptionPlain}, log).Startup(true); err != nil {
		t.Fatal(err)
	}
	out := lb.String()
	for _, want := range []string{">> Running Database Manager", "> Optimized database."} {
		if !strings.Contains(out, want) {
			t.Errorf("log without %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Database has been updated") {
		t.Errorf("schema 26 should not migrate:\n%s", out)
	}
}

func TestMigrateFrom22To25(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	for _, q := range []string{
		"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL DEFAULT '', `value` INTEGER NOT NULL)",
		"INSERT INTO `server_config` VALUES ('db_version', '22')",
		"INSERT INTO `server_config` VALUES ('password_type', '1')",
		"CREATE TABLE `accounts` (`id` INTEGER PRIMARY KEY, `key` VARCHAR(32) NOT NULL DEFAULT '0')",
		"INSERT INTO `accounts` VALUES (1, 'abc'), (2, '0')",
		"CREATE TABLE `guilds` (`id` INTEGER PRIMARY KEY, `creationdata` INTEGER)",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(q, err)
		}
	}
	log, lb := newLogger()
	m := NewManager(h, ManagerConfig{Encryption: EncryptionMD5, AccountManager: true}, log)
	var got []uint32
	for {
		v := m.UpdateDatabase()
		if v == 0 {
			break
		}
		got = append(got, v)
		if v >= VersionDatabase {
			break
		}
	}
	if fmt.Sprint(got) != "[23 24 25]" {
		t.Fatalf("versions = %v\n%s", got, lb.String())
	}
	if v := m.GetDatabaseVersion(); v != 25 {
		t.Errorf("version = %d", v)
	}
	if v, ok := m.GetDatabaseConfigInt("encryption"); !ok || v != EncryptionMD5 {
		t.Errorf("encryption = %d, %v", v, ok)
	}
	if _, ok := m.GetDatabaseConfigString("password_type"); ok {
		t.Error("password_type should have been deleted")
	}
	r, _ := h.StoreQuery("SELECT `key` FROM `accounts` WHERE `id` = 1")
	if r.String("key") != hashHex(EncryptionMD5, "abc") {
		t.Errorf("account 1 key = %q", r.String("key"))
	}
	r.Close()
	r, _ = h.StoreQuery("SELECT `key` FROM `accounts` WHERE `id` = 2")
	if r.String("key") != "0" {
		t.Errorf("key '0' could not change: %q", r.String("key"))
	}
	r.Close()
	if err := h.Query("ALTER TABLE `guilds` ADD `checkdata` INTEGER NOT NULL;"); err == nil {
		t.Error("checkdata already should exist")
	}

	if err := h.Query("INSERT INTO `server_config` VALUES ('db_version', '25')"); err == nil {
		t.Error("server_config without UNIQUE")
	}
	for _, want := range []string{"> Updating database to version 23...", "> Updating database to version 24...", "> Updating database to version 25..."} {
		if !strings.Contains(lb.String(), want) {
			t.Errorf("log without %q", want)
		}
	}
}

func TestMigrateChainFromVersion1Reaches25(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	for _, q := range []string{
		"CREATE TABLE `server_config` (`config` VARCHAR(35) NOT NULL DEFAULT '', `value` INTEGER NOT NULL)",
		"CREATE TABLE `accounts` (`id` INTEGER PRIMARY KEY, `key` VARCHAR(32) NOT NULL DEFAULT '0')",
		"CREATE TABLE `players` (`id` INTEGER PRIMARY KEY, `vocation` INTEGER NOT NULL DEFAULT 0, `stamina` INTEGER NOT NULL DEFAULT 0, `loss_experience` INTEGER NOT NULL DEFAULT 10, `loss_mana` INTEGER, `loss_skills` INTEGER, `loss_items` INTEGER, `redskulltime` INTEGER NOT NULL DEFAULT 0)",
		"CREATE TABLE `player_storage` (`player_id` INTEGER NOT NULL, `key` INTEGER NOT NULL, `value` INTEGER NOT NULL)",
		"CREATE TABLE `global_storage` (`key` INTEGER NOT NULL, `value` INTEGER NOT NULL)",
		"CREATE TABLE `houses` (`id` INTEGER PRIMARY KEY, `owner` INTEGER)",
		"CREATE TABLE `guilds` (`id` INTEGER PRIMARY KEY, `ownerid` INTEGER, `creationdata` INTEGER)",
		"CREATE TABLE `bans` (`id` INTEGER PRIMARY KEY, `type` INTEGER, `param` INTEGER)",
		"CREATE TABLE `player_deaths` (`id` INTEGER PRIMARY KEY)",
		"INSERT INTO `server_config` VALUES ('db_version', '1')",
		"INSERT INTO `accounts` VALUES (1, '0'), (2, '0')",
		"INSERT INTO `players` (`id`, `vocation`) VALUES (1, 5), (2, 9)",
		"INSERT INTO `player_storage` VALUES (1, 30018, 3)",
	} {
		if err := h.Query(q); err != nil {
			t.Fatal(q, err)
		}
	}
	log, lb := newLogger()
	m := NewManager(h, ManagerConfig{Encryption: EncryptionSHA1, IngameGuildManagement: true}, log)
	if err := m.Startup(false); err != nil {
		t.Fatal(err)
	}
	if v := m.GetDatabaseVersion(); v != 25 {
		t.Fatalf("final version = %d\n%s", v, lb.String())
	}
	out := lb.String()
	for v := 2; v <= 25; v++ {
		if !strings.Contains(out, fmt.Sprintf("> Database has been updated to version: %d.", v)) {
			t.Errorf("log without the version %d", v)
		}
	}

	r, _ := h.StoreQuery("SELECT `promotion` FROM `players` WHERE `id` = 1")
	if r == nil || r.Int("promotion") != 3 {
		t.Errorf("promotion of the player 1 wrong")
	}
	if r != nil {
		r.Close()
	}
	r, _ = h.StoreQuery("SELECT `vocation` FROM `players` WHERE `id` = 1")
	if r.Int("vocation") != 1 {
		t.Errorf("vocation = %d, want 1", r.Int("vocation"))
	}
	r.Close()
	r, _ = h.StoreQuery("SELECT `name` FROM `accounts` WHERE `id` = 2")
	if r.String("name") != "2" {
		t.Errorf("account name = %q, want \"2\" (v2)", r.String("name"))
	}
	r.Close()
	if !strings.Contains(out, "[Warning] There are still 1 players with vocation above 4") {
		t.Errorf("missing the warning of the v3:\n%s", out)
	}
}

func TestDatabaseVersionWithoutConfig(t *testing.T) {
	h, _, _ := newSQLite(t, false)
	m := NewManager(h, ManagerConfig{}, quiet)
	if v := m.GetDatabaseVersion(); v != 0 {
		t.Errorf("without server_config: %d, want 0", v)
	}
	_ = h.Query("CREATE TABLE `server_config` (`config` VARCHAR(35), `value` VARCHAR(255))")
	if v := m.GetDatabaseVersion(); v != 1 {
		t.Errorf("without db_version: %d, want 1", v)
	}

	h2, lb, _ := newSQLite(t, false)
	log, _ := newLogger()
	m2 := NewManager(h2, ManagerConfig{}, log)
	if v := m2.UpdateDatabase(); v != 1 {
		t.Errorf("UpdateDatabase v0 = %d, want 1", v)
	}
	_ = lb
}

func TestRecreatedGuildTriggerCreatesRanks(t *testing.T) {
	h, _, _ := newSQLite(t, true)
	if err := h.Query("DROP TRIGGER `oncreate_guilds`;"); err != nil {
		t.Fatal(err)
	}
	log, lb := newLogger()
	NewManager(h, ManagerConfig{}, log).CheckTriggers()
	if got := strings.Count(lb.String(), "does not exist, creating it..."); got != 1 || strings.Contains(lb.String(), "level=ERROR") {
		t.Fatalf("recreation:\n%s", lb.String())
	}
	r, _ := h.StoreQuery("SELECT `sql` FROM `sqlite_master` WHERE `name` = 'oncreate_guilds'")
	if sql := r.String("sql"); !strings.Contains(sql, `"Leader"`) || strings.Contains(sql, "`Leader`") {
		t.Errorf("recorded trigger text: %s", sql)
	}
	r.Close()

	if _, err := h.Exec("INSERT INTO `players` (`id`, `name`, `group_id`, `account_id`, `town_id`, `conditions`, `rank_id`) VALUES (100, 'Dono', 1, 1, 1, x'', 0)"); err != nil {
		t.Fatal(err)
	}
	res, err := h.Exec("INSERT INTO `guilds` (`name`, `ownerid`, `creationdata`, `checkdata`) VALUES ('Guilda', 100, 1, 1)")
	if err != nil {
		t.Fatal(err)
	}
	r, _ = h.StoreQuery("SELECT `name`, `level` FROM `guild_ranks` WHERE `guild_id` = " + itoa(res.LastInsertID()) + " ORDER BY `level`")
	if r == nil {
		t.Fatal("the guild spawned without ranks")
	}
	var got []string
	for {
		got = append(got, r.String("name")+":"+itoa(r.Int("level")))
		if !r.Next() {
			break
		}
	}
	r.Close()
	if strings.Join(got, ",") != "Member:1,Vice-Leader:2,Leader:3" {
		t.Errorf("ranks = %v", got)
	}
}

func itoa(n int64) string { return fmt.Sprint(n) }

func TestBcryptManagerStartup(t *testing.T) {
	type startupOutcome int
	const (
		migrates startupOutcome = iota
		rejectsOrigin
		rejectsColumn
	)
	for _, tc := range []struct {
		name, column, marker, explicit string
		want                           startupOutcome
	}{
		{"preserve", "VARCHAR(60)", "02", "sha1", migrates},
		{"absent", "TEXT", "", "plain", migrates},
		{"mismatch", "TEXT", "1", "sha1", rejectsOrigin},
		{"narrow", "VARCHAR(59)", "", "", rejectsColumn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, _ := newSQLite(t, false)
			for _, q := range []string{
				"CREATE TABLE server_config (config TEXT, value TEXT)",
				"INSERT INTO server_config VALUES ('db_version', '24')",
				"CREATE TABLE accounts (id INTEGER PRIMARY KEY, password " + tc.column + ", key TEXT)",
				"INSERT INTO accounts VALUES (1, 'example', 'recover')",
			} {
				if err := d.Query(q); err != nil {
					t.Fatal(err)
				}
			}
			if tc.marker != "" {
				if _, err := d.Exec("INSERT INTO server_config VALUES ('encryption', ?)", tc.marker); err != nil {
					t.Fatal(err)
				}
			}
			m := NewManager(d, ManagerConfig{Bcrypt: true, BcryptLegacyType: tc.explicit, AccountManager: true}, nil)
			err := m.Startup(false)
			switch tc.want {
			case rejectsOrigin:
				if err == nil || m.GetDatabaseVersion() != 24 {
					t.Fatal("startup accepted conflicting origin or migrated before refusing it")
				}
			case rejectsColumn:
				if !errors.Is(err, ErrBcryptPasswordColumn) || m.GetDatabaseVersion() != 24 {
					t.Fatalf("narrow column: %v", err)
				}
			case migrates:
				got, found := m.GetDatabaseConfigString("encryption")
				if err != nil || m.GetDatabaseVersion() != 25 || got != tc.marker || found != (tc.marker != "") {
					t.Fatalf("migration changed encryption marker: %q, found=%v, err=%v", got, found, err)
				}
				res, err := d.StoreQuery("SELECT password, key FROM accounts WHERE id = 1")
				if err != nil || res == nil {
					t.Fatalf("account missing: %v", err)
				}
				defer res.Close()
				if res.String("password") != "example" || res.String("key") != "recover" {
					t.Fatal("bcrypt startup changed credentials")
				}
			}
		})
	}
}

func TestMySQL8RecoveryKeyColumnHeader(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int64
	}{
		{"fits SHA-1", 40},
		{"too narrow", 39},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDB{engine: EngineMySQL}
			d.store = func(q string) Result {
				projection, _, schemaQuery := strings.Cut(q, " FROM information_schema.columns")
				if !schemaQuery {
					return rowsResult(map[string]string{"id": "1", "key": "recovery"})
				}
				name := "CHARACTER_MAXIMUM_LENGTH"
				if _, alias, found := strings.Cut(projection, " AS "); found {
					name = alias
				}
				return &bufferedResult{log: slog.Default(), names: []string{name}, rows: [][]any{{tc.width}}}
			}
			m := &Manager{}
			err := m.migrateBcryptRecoveryKeys(&fakeTx{fakeDB: d}, EncryptionSHA1)
			if tc.width < 40 {
				if err == nil || !strings.Contains(err.Error(), "accounts.key must hold at least 40 characters") || len(d.queries) != 2 {
					t.Fatalf("metadata of narrow column: error = %v, queries = %d", err, len(d.queries))
				}
				return
			}
			if err != nil || len(d.queries) != 3 || !strings.HasPrefix(d.queries[2], "UPDATE `accounts` SET `key`") {
				t.Fatalf("migration with header MySQL 8: error = %v, queries = %d", err, len(d.queries))
			}
		})
	}
}

func TestMySQLMigrationRetriesAfterMarkerFailure(t *testing.T) {
	d, name := openMySQLDatabase(t)
	mustQuery(t, d,
		"CREATE TABLE server_config (config VARCHAR(35) NOT NULL PRIMARY KEY, value INT NOT NULL)",
		"INSERT INTO server_config VALUES ('db_version', 24)",
		"CREATE TRIGGER fail_version_update BEFORE UPDATE ON server_config FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'test failure'",
	)
	m := NewManager(d, ManagerConfig{SQLDB: name}, nil)
	if got := m.UpdateDatabase(); got != 0 {
		t.Errorf("migration with blocked marker update returned %d, want 0", got)
	}
	if got, ok := m.GetDatabaseConfigInt("db_version"); !ok || got != 24 {
		t.Errorf("after failure, version = %d, present = %t; want 24", got, ok)
	}

	mustQuery(t, d, "DROP TRIGGER fail_version_update")
	if got := m.UpdateDatabase(); got != 25 {
		t.Fatalf("retry returned %d, want 25", got)
	}
	if got, ok := m.GetDatabaseConfigInt("db_version"); !ok || got != 25 {
		t.Errorf("after retry, version = %d, present = %t; want 25", got, ok)
	}
}
