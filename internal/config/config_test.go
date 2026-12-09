// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const refDir = "../../reference/3777"

func refFile(t *testing.T, rel string) string {
	t.Helper()
	if _, err := os.Stat(refDir); os.IsNotExist(err) {
		t.Skipf("reference/3777 is required for config parity (%s)", rel)
	} else if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(refDir, rel)
}

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.lua")
	writeFile(t, p, body)
	return p
}

func TestSpecsMatchSource(t *testing.T) {
	src, err := os.ReadFile(refFile(t, "src/configmanager.cpp"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`m_conf(String|Number|Double|Bool)\[\w+\]\s*=\s*getGlobal(String|Number|Double|Bool)\("(\w+)"`)
	var names []string
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		names = append(names, m[3])
	}
	if len(names) != 234 {
		t.Fatalf("source has %d keys, expected 234", len(names))
	}
	if len(specs) != len(names) {
		t.Fatalf("specs have %d entries, source %d", len(specs), len(names))
	}
	for i, sp := range specs {
		if sp.name != names[i] {
			t.Fatalf("specs[%d] = %q, fonte %q", i, sp.name, names[i])
		}
	}
	var s, n, d, b int
	for _, sp := range specs {
		switch sp.kind {
		case kString:
			s++
		case kNumber:
			n++
		case kDouble:
			d++
		case kBool:
			b++
		}
	}
	if s != 30 || n != 104 || d != 19 || b != 81 {
		t.Fatalf("string/number/double/bool = %d/%d/%d/%d, expected 30/104/19/81", s, n, d, b)
	}
}

func TestLoadDist(t *testing.T) {
	c, err := Load(refFile(t, "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"serverName", c.String(ServerName), "Forgotten"},
		{"mapName", c.String(MapName), "forgotten.otbm"},
		{"mapAuthor", c.String(MapAuthor), "Komic"},
		{"sqlType", c.String(SqlType), "mysql"},
		{"sqlFile", c.String(SqlFile), "theforgottenserver.s3db"},
		{"houseRentPeriod", c.String(HouseRentPeriod), "never"},
		{"dataDirectory", c.String(DataDirectory), "data/"},
		{"logsDirectory", c.String(LogsDirectory), "data/logs/"},
		{"ip", c.String(Ip), "127.0.0.1"},
		{"url", c.String(Url), "http://otland.net/"},
		{"loginPort", c.Number(LoginPort), int32(7171)},
		{"gamePort", c.Number(GamePort), int32(7172)},
		{"loginTries", c.Number(LoginTries), int32(10)},
		{"retryTimeout", c.Number(RetryTimeout), int32(5000)},
		{"loginTimeout", c.Number(LoginTimeout), int32(60000)},
		{"maxPlayers", c.Number(MaxPlayers), int32(1000)},
		{"allowClones(false→0)", c.Number(AllowClones), int32(0)},
		{"criticalHitChance", c.Number(CriticalHitChance), int32(7)},
		{"redSkullLength", c.Number(RedSkullLength), int32(30 * 24 * 60 * 60)},
		{"blackDaily=red", c.Number(BlackDailyLimit), int32(3)},
		{"banWeekly=red", c.Number(BanWeeklyLimit), int32(5)},
		{"healthHealingColor(COLOR_GREEN nil→18)", c.Number(HealthHealingColor), int32(18)},
		{"manaHealingColor(COLOR_DARKPURPLE nil→112)", c.Number(ManaHealingColor), int32(112)},
		{"gainExperienceColor", c.Number(ExperienceColor), int32(215)},
		{"deathAssistCount", c.Number(DeathAssists), int32(19)},
		{"housePrice", c.Number(HousePrice), int32(1000)},
		{"timeBetweenActions", c.Number(ActionsDelayInterval), int32(500)},
		{"staminaRatingLimitTop", c.Number(StaminaLimitTop), int32(40 * 60)},
		{"rateExperience", c.Double(RateExperience), 5.0},
		{"rateSkill", c.Double(RateSkill), 3.0},
		{"rateLoot", c.Double(RateLoot), 2.0},
		{"partyDifference 2/3", c.Double(PartyDifference), 2.0 / 3.0},
		{"efpMin", c.Double(EfpMinThreshold), 0.9},
		{"efpMax", c.Double(EfpMaxThreshold), 1.1},
		{"formulaLevel", c.Double(FormulaLevel), 5.0},
		{"accountManager", c.Bool(AccountManager), true},
		{"namelockManager", c.Bool(NamelockManager), true},
		{"newPlayerChooseVoc", c.Bool(StartChoosevoc), true},
		{"generateAccountNumber", c.Bool(GenerateAccountNumber), false},
		{"globalSaveEnabled", c.Bool(GlobalsaveEnabled), false},
		{"experienceStages", c.Bool(ExperienceStages), false},
		{"skipItemsVersionCheck", c.Bool(SkipItemsVersion), true},
		{"confirmOutdatedVersion", c.Bool(ConfirmOutdatedVersion), false},
		{"freePremium", c.Bool(FreePremium), true},
		{"truncateLogOnStartup defaults to true when the sample uses truncateLogsOnStartup", c.Bool(TruncateLog), true},
		{"encryptionType plain", c.Number(Encryption), EncryptionPlain},
		{"scriptSystem", c.Bool(ScriptSystem), true},
		{"startClosed", c.Bool(StartClosed), false},
		{"bindOnlyGlobalAddress", c.Bool(BindOnlyGlobalAddress), true},
		{"adminRequireLogin", c.Bool(AdminRequireLogin), true},
		{"managerLogs", c.Bool(ManagerLogs), true},
		{"loginMessage is ignored by the login message setting", c.String(LoginMsg), ""},
	}
	for _, ck := range checks {
		if ck.got != ck.want {
			t.Errorf("%s = %v (%T), expected %v (%T)", ck.name, ck.got, ck.got, ck.want, ck.want)
		}
	}

	d, err := Load(writeCfg(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if d.Double(EfpMinThreshold) != float64(float32(0.9)) || d.Double(EfpMinThreshold) == 0.9 {
		t.Errorf("default of minLevelThresholdForKilledPlayer = %v", d.Double(EfpMinThreshold))
	}
	if d.Double(RateStaminaAbove) != 1.5 || d.Double(RateStaminaUnder) != 0.5 {
		t.Errorf("defaults of estamina: %v %v", d.Double(RateStaminaAbove), d.Double(RateStaminaUnder))
	}
}

func TestDefaultsEmptyFile(t *testing.T) {
	c, err := Load(writeCfg(t, "-- empty\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.String(MapName) != "forgotten.otbm" || c.Number(LoginTries) != 3 || c.Number(RetryTimeout) != 30000 ||
		c.Number(StaminaLimitTop) != 41*60 || c.String(CoresUsed) != "-1" || c.String(WorldType) != "open" ||
		c.Bool(SkipItemsVersion) != true || c.Number(ExhaustOnbuy) != 500 || c.Double(RatePvpExperience) != 0 {
		t.Errorf("defaults divergentes: map=%q tries=%d", c.String(MapName), c.Number(LoginTries))
	}
	if c.String(DataDirectory) != "data/" || c.String(LogsDirectory) != "logs/" {
		t.Errorf("directories: %q %q", c.String(DataDirectory), c.String(LogsDirectory))
	}
	if c.Number(Encryption) != EncryptionSHA1 {
		t.Errorf("default encryptionType=sha1, Encryption=%d", c.Number(Encryption))
	}
}

func TestStatusTimeoutDefaultAndOverride(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		want int32
	}{
		{"distribution template", filepath.Join("..", "..", "config.lua.dist"), 5000},
		{"omitted", writeCfg(t, ""), 5000},
		{"explicit interval", writeCfg(t, "statusTimeout = 5 * 60 * 1000"), 300000},
		{"disabled", writeCfg(t, "statusTimeout = 0"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Number(StatusqueryTimeout); got != tc.want {
				t.Errorf("statusTimeout = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestLuaTypeCoercion(t *testing.T) {
	c, err := Load(writeCfg(t, `
		accountManager = "no"          -- text without a truthy value
		namelockManager = "YES"
		startupDatabaseOptimization = 0
		storeTrash = "3"
		randomizeTiles = 0.5           -- atoi("0.5") = 0
		bankSystem = {}                -- a table falls back to true
		loginTries = "12"              -- numeric string
		maxPlayers = 7.9               -- truncates
		retryTimeout = false           -- a boolean falls back to the default
		pzLocked = "abc"
		serverName = 1234              -- coerces the number to a string
		motd = true                    -- a boolean falls back to the empty string
		rateExperience = "2.5"
		allowClones = true
		onePlayerOnlinePerAccount = "true"
		sqlPort = 0x10
		dailyFragsToRedSkull = 4
		dailyFragsToBlackSkull = dailyFragsToRedSkull + 1
		huntingDuration = 2^31         -- out of int32 range, yields INT_MIN
	`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Bool(AccountManager) || !c.Bool(NamelockManager) || c.Bool(OptimizeDatabase) || !c.Bool(StoreTrash) ||
		c.Bool(RandomizeTiles) || !c.Bool(BankSystem) || !c.Bool(OnePlayerOnAccount) {
		t.Errorf("bool: acc=%v nl=%v opt=%v trash=%v rnd=%v bank=%v one=%v", c.Bool(AccountManager), c.Bool(NamelockManager),
			c.Bool(OptimizeDatabase), c.Bool(StoreTrash), c.Bool(RandomizeTiles), c.Bool(BankSystem), c.Bool(OnePlayerOnAccount))
	}
	if c.Number(LoginTries) != 12 || c.Number(MaxPlayers) != 7 || c.Number(RetryTimeout) != 30000 || c.Number(PzLocked) != 60000 {
		t.Errorf("number: %d %d %d %d", c.Number(LoginTries), c.Number(MaxPlayers), c.Number(RetryTimeout), c.Number(PzLocked))
	}
	if c.String(ServerName) != "1234" || c.String(Motd) != "" {
		t.Errorf("string: %q %q", c.String(ServerName), c.String(Motd))
	}
	if c.Double(RateExperience) != 2.5 || c.Number(AllowClones) != 0 || c.Number(SqlPort) != 16 {
		t.Errorf("misc: %v %d %d", c.Double(RateExperience), c.Number(AllowClones), c.Number(SqlPort))
	}
	if c.Number(RedDailyLimit) != 4 || c.Number(BlackDailyLimit) != 5 || c.Number(BanDailyLimit) != 4 {
		t.Errorf("frags: %d %d %d", c.Number(RedDailyLimit), c.Number(BlackDailyLimit), c.Number(BanDailyLimit))
	}
	if c.Number(HuntingDuration) != math.MinInt32 {
		t.Errorf("huntingDuration = %d", c.Number(HuntingDuration))
	}
}

func TestConfigRejectsDigitSeparatorsInNumericStrings(t *testing.T) {
	c, err := Load(writeCfg(t, `
		rateExperience = "2_0"
		rateLoot = "0x1_0p0"
		rateSpawn = "1_2"
		rateSkill = " 2.5e1 "
		rateMagic = "0x10"
	`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		got, want float64
	}{
		{"rateExperience", c.Double(RateExperience), 1},
		{"rateLoot", c.Double(RateLoot), 1},
		{"rateSpawn", float64(c.Number(RateSpawn)), 1},
		{"rateSkill", c.Double(RateSkill), 25},
		{"rateMagic", c.Double(RateMagic), 16},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %g, expected %g", tc.name, tc.got, tc.want)
		}
	}
}

func TestEncryptionAndDirs(t *testing.T) {
	c, err := Load(writeCfg(t, `encryptionType = "SHA256"
dataDirectory = "mydata///"
logsDirectory = ""`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Number(Encryption) != EncryptionSHA256 || c.String(DataDirectory) != "mydata/" || c.String(LogsDirectory) != "/" {

		t.Errorf("enc=%d data=%q logs=%q", c.Number(Encryption), c.String(DataDirectory), c.String(LogsDirectory))
	}
}

func TestOverridesAndReload(t *testing.T) {
	path := writeCfg(t, `loginPort = 1111
gamePort = 2222
ip = "10.0.0.1"
dataDirectory = "d/"
mapName = "a.otbm"
rateExperience = 2
sqlHost = "h1"
`)
	c, err := LoadWith(path, Overrides{LoginPort: 9000, IP: "1.2.3.4", Closed: true, NoScript: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Number(LoginPort) != 9000 || c.Number(GamePort) != 2222 || c.String(Ip) != "1.2.3.4" || !c.Bool(StartClosed) || c.Bool(ScriptSystem) {
		t.Errorf("overrides: lp=%d gp=%d ip=%q closed=%v script=%v", c.Number(LoginPort), c.Number(GamePort), c.String(Ip), c.Bool(StartClosed), c.Bool(ScriptSystem))
	}

	if err := os.WriteFile(path, []byte("loginPort = 5\nmapName = \"b.otbm\"\nrateExperience = 7\nsqlHost = \"h2\"\ncustom = {1,2,x=3}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := c.Reload()
	if err != nil {
		t.Fatal(err)
	}

	if r.String(MapName) != "a.otbm" || r.String(SqlHost) != "h1" || r.Number(LoginPort) != 9000 || r.Double(RateExperience) != 7 {
		t.Errorf("reload: map=%q sql=%q lp=%d rate=%v", r.String(MapName), r.String(SqlHost), r.Number(LoginPort), r.Double(RateExperience))
	}

	if c.Double(RateExperience) != 2 || c.Raw("custom") != nil {
		t.Errorf("old value was changed: rate=%v custom=%v", c.Double(RateExperience), c.Raw("custom"))
	}
	tbl, ok := r.Raw("custom").(*Table)
	if !ok || len(tbl.Pairs) != 3 {
		t.Fatalf("Raw(custom) = %#v", r.Raw("custom"))
	}

	n, err := r.WithNumber(MaxPlayers, 5)
	if err != nil || n.Number(MaxPlayers) != 5 || r.Number(MaxPlayers) == 5 {
		t.Errorf("WithNumber: %v %d %d", err, n.Number(MaxPlayers), r.Number(MaxPlayers))
	}
	if _, err := r.WithNumber(NumberKey(9999), 1); err == nil || !strings.Contains(err.Error(), "ConfigManager::setNumber") {
		t.Errorf("invalid key: %v", err)
	}
}

func TestRawValues(t *testing.T) {
	c, err := Load(writeCfg(t, `a = 1
b = "x"
c = true
d = {k = "v", {1}}
f = function() end
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Raw("a") != 1.0 || c.Raw("b") != "x" || c.Raw("c") != true || c.Raw("f") != nil || c.Raw("string") != nil || c.Raw("nope") != nil {
		t.Errorf("Raw: %v %v %v %v %v", c.Raw("a"), c.Raw("b"), c.Raw("c"), c.Raw("f"), c.Raw("string"))
	}
	if d, ok := c.Raw("d").(*Table); !ok || len(d.Pairs) != 2 {
		t.Errorf("Raw(d) = %#v", c.Raw("d"))
	}
}

func TestConfigLuaPower(t *testing.T) {
	c, err := Load(writeCfg(t, `
local x, y = 0.9, 5
operator = x ^ y
library = math.pow(x, y)
dynamic = assert(loadstring("return 0.9 ^ 5"))()
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"operator", "library", "dynamic"} {
		if got := c.Raw(key); got != 0.59049000000000007 {
			t.Errorf("%s = %.17g", key, got)
		}
	}
	if c.Raw("__tfs_pow") != nil {
		t.Fatal("the function internal appeared in the globals of the config")
	}
}

func TestLoadErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nao-existe.lua")
	_, err := Load(missing)
	var le *LoadError
	if !errors.As(err, &le) || err.Error() != "Unable to load "+missing+"!" {
		t.Errorf("file missing: %v", err)
	}
	bad := writeCfg(t, "a = 1\nb = = 2\n")
	_, err = Load(bad)

	if err == nil || err.Error() != "Unable to load "+bad+"!" {
		t.Errorf("error of syntax: %v", err)
	}
	if !errors.As(err, &le) || !strings.Contains(le.Detail(), "config.lua") || !strings.Contains(le.Detail(), ":2") ||
		le.Path != bad || errors.Unwrap(err) == nil {
		t.Errorf("Detail without a file/line: %+v", le)
	}
	_, err = Load(writeCfg(t, "error('boom')"))
	if !errors.As(err, &le) || !strings.Contains(le.Detail(), "boom") || strings.Contains(err.Error(), "boom") {
		t.Errorf("error of execution: %v", err)
	}

	good := writeCfg(t, "serverName = 'x'\n")
	c, err := Load(good)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(good, []byte("serverName = = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reload(); !errors.As(err, &le) || err.Error() != "Unable to load "+good+"!" {
		t.Errorf("Reload: %v", err)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func FuzzConfigLoadAndReload(f *testing.F) {
	f.Add(uint16(7171), uint8(1), uint8(7), false, false)
	f.Add(uint16(8000), uint8(2), uint8(8), true, false)
	f.Add(uint16(0), uint8(0), uint8(0), true, true)
	f.Fuzz(func(t *testing.T, port uint16, first, second uint8, legacyFlag, invalid bool) {
		path := writeCfgDisk(t, fmt.Sprintf(`mapName = "first.otbm"
loginPort = 7171
rateExperience = %d
houseDataStorage = "BINARY-TILEBASED"
`, first))
		override := Overrides{ConfigFile: path, LoginPort: int32(port) + 1}
		old, err := LoadWith("unused.lua", override)
		if err != nil {
			t.Fatal(err)
		}
		checkOld := func() {
			t.Helper()
			if old.Number(LoginPort) != override.LoginPort || old.Overrides() != override ||
				old.String(MapName) != "first.otbm" || old.Double(RateExperience) != float64(first) ||
				old.String(HouseDataStorage) != "binary-tilebased" || !old.Bool(HouseStorage) {
				t.Fatal("the first snapshot does not retain its path, override, or values")
			}
		}
		checkOld()
		source := fmt.Sprintf(`mapName = "second.otbm"
loginPort = 7172
rateExperience = %d
houseDataStorage = "binary-tilebased"
useHouseDataStorage = %t
`, second, legacyFlag)
		if invalid {
			source += "\nrateExperience = ("
		}
		writeFile(t, path, source)
		next, err := old.Reload()
		checkOld()
		if invalid {
			var diagnostic *LoadError
			if next != nil || !errors.As(err, &diagnostic) || diagnostic.Path != path || diagnostic.Detail() == "" {
				t.Fatalf("unexpected reload error: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		wantStorage := "relational"
		if legacyFlag {
			wantStorage = "binary"
		}
		if next.Number(LoginPort) != override.LoginPort || next.String(MapName) != "first.otbm" ||
			next.Double(RateExperience) != float64(second) || next.Bool(HouseStorage) != legacyFlag ||
			next.String(HouseDataStorage) != wantStorage {
			t.Fatal("reload changed startup values or failed to apply reload priorities")
		}
	})
}

func FuzzConfigTypedOptions(f *testing.F) {
	for family := uint8(0); family < 5; family++ {
		for _, n := range []int32{-1, 0, 1, 40, 100, math.MaxInt32} {
			f.Add(family, n, uint8(0))
		}
		f.Add(family, int32(1), uint8(1))
		f.Add(family, int32(1), uint8(2))
	}
	f.Fuzz(func(t *testing.T, family uint8, n int32, variant uint8) {
		var key, setup string
		var minValue, maxValue, fallback int32
		maxValue = math.MaxInt32
		var value func(*Config) int32
		switch family % 5 {
		case 0:
			key, minValue, maxValue, fallback = "autoLootMaxItems", 0, 40, 10
			setup = `autoLootEnabled = true; autoLootMaxItemsPremium = 40; autoLootMoneyIds = "1, 65535, 1"`
			value = func(c *Config) int32 { return int32(c.AutoLoot().MaxItems) }
		case 1:
			key, maxValue = "castExpBonusPercent", 100
			setup = `antiAdvertising = true; antiAdvertisingList = "example.org"`
			value = func(c *Config) int32 { return int32(c.ChatCast().ExpBonusPercent) }
		case 2:
			key = "maxPacketsPerSecond"
			setup = `loginBlockSameProtocol = true`
			value = func(c *Config) int32 { return c.NetworkShield().MaxPacketsPerSecond }
		case 3:
			key = slowTickThresholdKey
			setup = `metricsListen = "127.0.0.1:9000"`
			value = func(c *Config) int32 { return int32(c.Observability().SlowTickThreshold / time.Millisecond) }
		case 4:
			key, minValue, fallback = "accountManagerWindowSeconds", 1, defaultAccountManagerWindowSeconds
			value = func(c *Config) int32 { return c.WorldShield().AccountManagerWindowSeconds }
		}
		source := setup
		want, valid := n, n >= minValue && n <= maxValue
		switch variant % 3 {
		case 0:
			source += fmt.Sprintf("\n%s = %d", key, n)
		case 1:
			source += fmt.Sprintf("\n%s = \"%d\"", key, n)
			valid = false
		case 2:
			want, valid = fallback, true
		}
		cfg, err := Load(writeCfgDisk(t, source))
		if !valid {
			if err == nil || !strings.Contains(fmt.Sprint(errors.Unwrap(err), err), key) {
				t.Fatalf("invalid %s should name the key in its diagnostic: %v", key, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := value(cfg); got != want || cfg.Number(LoginPort) != 7171 {
			t.Fatalf("%s = %d, want %d, or unrelated login port changed", key, got, want)
		}
		switch family % 5 {
		case 0:
			if !slices.Equal(cfg.AutoLoot().MoneyIDs, []uint16{1, 65535}) {
				t.Fatalf("unexpected money IDs: %v", cfg.AutoLoot().MoneyIDs)
			}
		case 1:
			if !cfg.ChatCast().BlocksSpeech("example.org") {
				t.Fatal("configured advertising rule was not loaded")
			}
		case 2:
			if !cfg.NetworkShieldOptIn().LoginBlockSameProtocol {
				t.Fatal("network opt-in was not loaded")
			}
		case 3:
			if cfg.Observability().MetricsListen.String() != "127.0.0.1:9000" {
				t.Fatal("metrics address was not loaded")
			}
		}
	})
}

func FuzzConfigLuaValues(f *testing.F) {
	f.Add("text", int32(0), true, true)
	f.Add("caf\xe9", int32(-7), false, false)
	f.Fuzz(func(t *testing.T, text string, n int32, flag, cycle bool) {
		if len(text) > 256 {
			t.Skip()
		}
		L := lua.NewState(lua.Options{SkipOpenLibs: true})
		defer L.Close()
		root, child := L.NewTable(), L.NewTable()
		root.RawSetString("text", lua.LString(text))
		root.RawSetString("number", lua.LNumber(n))
		root.RawSetString("flag", lua.LBool(flag))
		root.RawSetString("left", child)
		root.RawSetString("right", child)
		root.RawSetString("ignored", L.NewFunction(func(*lua.LState) int { return 0 }))
		child.RawSetString("value", lua.LNumber(n))
		if cycle {
			child.RawSetString("parent", root)
		}
		conv := converter{seen: map[*lua.LTable]struct{}{}}
		value, ok := conv.convert(root)
		table, isTable := value.(*Table)
		if !ok || !isTable || len(table.Pairs) != 5 || len(conv.seen) != 0 {
			t.Fatalf("unexpected conversion: %#v", value)
		}
		got := make(map[string]Value)
		for _, pair := range table.Pairs {
			got[pair.Key.(string)] = pair.Val
		}
		if got["text"] != text || got["number"] != float64(n) || got["flag"] != flag {
			t.Fatalf("scalars changed: %#v", got)
		}
		wantChild := &Table{Pairs: []Pair{{Key: "value", Val: float64(n)}}}
		if cycle {
			wantChild.Pairs = append(wantChild.Pairs, Pair{Key: "parent", Val: nil})
		}
		for _, key := range []string{"left", "right"} {
			if child, ok := got[key].(*Table); !ok || len(child.Pairs) != len(wantChild.Pairs) {
				t.Fatalf("wrong shared child at %s: %#v", key, got[key])
			} else {
				for _, pair := range wantChild.Pairs {
					if !slices.Contains(child.Pairs, pair) {
						t.Fatalf("missing shared child field: %#v", pair)
					}
				}
			}
		}
		cfg := &Config{globals: map[string]Value{"serverName": text, "zzFuzzUnknown": value, "aaFuzzUnknown": n}}
		findings := Validate(cfg)
		if len(findings) != 2 || findings[0].Key != "aaFuzzUnknown" || findings[1].Key != "zzFuzzUnknown" ||
			findings[0].Kind != "unknown" || findings[1].Kind != "unknown" || !reflect.DeepEqual(findings, Validate(cfg)) {
			t.Fatalf("unstable or incorrect key diagnostics: %v", findings)
		}
	})
}
