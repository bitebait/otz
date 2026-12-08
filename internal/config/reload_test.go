// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func writeCfgDisk(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.lua")
	writeFile(t, p, body)
	return p
}

type srcKey struct {
	name string
	line int
}

func referenceSourceKeys(t *testing.T) ([]srcKey, int, int) {
	t.Helper()
	b, err := os.ReadFile(refFile(t, "src/configmanager.cpp"))
	if err != nil {
		t.Fatal(err)
	}
	return sourceKeys(string(b))
}

func sourceKeys(source string) (keys []srcKey, blockStart, blockEnd int) {
	re := regexp.MustCompile(`m_conf(?:String|Number|Double|Bool)\[\w+\]\s*=\s*getGlobal\w+\("(\w+)"`)
	reGet := regexp.MustCompile(`getGlobal\w+\("(\w+)"`)
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.Contains(l, "if(!m_loaded)") {
			blockStart = i + 1

			for j := i + 1; j < len(lines); j++ {
				if lines[j] == "\t}" {
					blockEnd = j + 1
					break
				}
			}
			break
		}
	}
	for i, l := range lines {
		if m := re.FindStringSubmatch(l); m != nil {
			keys = append(keys, srcKey{m[1], i + 1})
		} else if m := reGet.FindStringSubmatch(l); m != nil && strings.Contains(l, "m_conf") {
			keys = append(keys, srcKey{m[1], i + 1})
		}
	}
	return keys, blockStart, blockEnd
}

func TestOnceBlockMatchesSource(t *testing.T) {
	keys, start, end := referenceSourceKeys(t)
	if start != 57 || end != 119 {
		t.Fatalf("!m_loaded block on lines %d–%d, want 57–119", start, end)
	}
	byName := map[string]*spec{}
	for i := range specs {
		byName[specs[i].name] = &specs[i]
	}
	once := 0
	for _, k := range keys {
		sp := byName[k.name]
		if sp == nil {
			t.Fatalf("key %s (configmanager.cpp:%d) has no spec", k.name, k.line)
		}
		in := k.line > start && k.line < end
		if sp.once != in {
			t.Errorf("%s (configmanager.cpp:%d): once=%v, source has %v", k.name, k.line, sp.once, in)
		}
		if in {
			once++
		}
	}
	if once != 36 {
		t.Errorf("%d keys in the block, want 36", once)
	}
}

func TestSourceKeysAcrossLineEndings(t *testing.T) {
	lines := []string{
		"\tif(!m_loaded)",
		"\t{",
		"\t\tm_confString[MAP_NAME] = getGlobalString(\"mapName\");",
		"\t}",
	}
	for _, tc := range []struct{ name, separator string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			keys, start, end := sourceKeys(strings.Join(lines, tc.separator))
			if start != 1 || end != 4 || !slices.Equal(keys, []srcKey{{"mapName", 3}}) {
				t.Fatalf("block lines %d–%d, keys %v", start, end, keys)
			}
		})
	}
}

func lit(sp *spec, g int) string {
	switch sp.kind {
	case kString:
		return strconv.Quote(fmt.Sprintf("v%d_%s", g, sp.name))
	case kNumber:
		return strconv.Itoa(g*10000 + sp.key)
	case kDouble:
		return fmt.Sprintf("%d.5", g*100+sp.key%50)
	}
	return strconv.FormatBool(g == 2)
}

func genFile(g int) string {
	var b strings.Builder
	for i := range specs {
		fmt.Fprintf(&b, "%s = %s\n", specs[i].name, lit(&specs[i], g))
	}
	return b.String()
}

func TestReloadEveryKey(t *testing.T) {
	keys, _, _ := referenceSourceKeys(t)
	line := map[string]int{}
	for _, k := range keys {
		line[k.name] = k.line
	}
	path := writeCfgDisk(t, genFile(1))
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, genFile(2))
	r, err := c.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if r == c {
		t.Fatal("Reload returned the same pointer")
	}
	get := func(cf *Config, sp *spec) string {
		switch sp.kind {
		case kString:
			return cf.String(StringKey(sp.key))
		case kNumber:
			return strconv.Itoa(int(cf.Number(NumberKey(sp.key))))
		case kDouble:
			return strconv.FormatFloat(cf.Double(DoubleKey(sp.key)), 'g', -1, 64)
		}
		return strconv.FormatBool(cf.Bool(BoolKey(sp.key)))
	}
	norm := func(sp *spec, s string) string {
		if sp.kind == kString {
			u, _ := strconv.Unquote(s)
			return u
		}
		return s
	}
	var kept, changed int
	for i := range specs {
		sp := &specs[i]
		v1, v2 := norm(sp, lit(sp, 1)), norm(sp, lit(sp, 2))
		old, now := get(c, sp), get(r, sp)

		if sp.once {
			kept++
			if now != old {
				t.Errorf("%s (configmanager.cpp:%d): reload changed %q to %q", sp.name, line[sp.name], old, now)
			}
		} else {
			changed++
			if now != v2 || old != v1 {
				t.Errorf("%s (configmanager.cpp:%d): old %q (want %q), new %q (want %q)", sp.name, line[sp.name], old, v1, now, v2)
			}
		}
	}
	if kept != 36 || changed != 198 {
		t.Errorf("%d kept, %d reloaded", kept, changed)
	}

	for i := range specs {
		sp := &specs[i]
		if sp.once {
			continue
		}
		if get(c, sp) != norm(sp, lit(sp, 1)) {
			t.Errorf("%s: Reload modified the old Config", sp.name)
		}
	}

	if c.Raw("mapAuthor") != "v1_mapAuthor" || r.Raw("mapAuthor") != "v2_mapAuthor" {
		t.Errorf("Raw: %v / %v", c.Raw("mapAuthor"), r.Raw("mapAuthor"))
	}
}

func TestReloadContractKeys(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	path := writeCfgDisk(t, `globalSaveEnabled = true
globalSaveHour = 8
globalSaveMinute = 30
houseRentPeriod = "monthly"
storeTrash = true
guildHalls = false
logsDirectory = "logs1/"
worldId = 1
shutdownAtGlobalSave = false
cleanMapAtGlobalSave = true
updatePremiumStateAtStartup = true
cleanProtectedZones = true
useHouseDataStorage = true
allowClones = 0
ingameGuildManagement = true
blessingOnlyPremium = true
useBlackSkull = true
optionalWarAttackableAlly = false
`)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, `globalSaveEnabled = false
globalSaveHour = 3
globalSaveMinute = 5
houseRentPeriod = "daily"
storeTrash = false
guildHalls = true
logsDirectory = "logs2/"
worldId = 2
shutdownAtGlobalSave = true
cleanMapAtGlobalSave = false
updatePremiumStateAtStartup = false
cleanProtectedZones = false
useHouseDataStorage = false
allowClones = 1
ingameGuildManagement = false
blessingOnlyPremium = false
useBlackSkull = false
optionalWarAttackableAlly = true
`)
	r, err := c.Reload()
	if err != nil {
		t.Fatal(err)
	}

	if !r.Bool(GlobalsaveEnabled) || r.Number(GlobalsaveH) != 8 || r.Number(GlobalsaveM) != 30 ||
		r.String(HouseRentPeriod) != "monthly" || !r.Bool(StoreTrash) || r.Bool(GuildHalls) ||
		r.String(LogsDirectory) != "logs1/" || r.Number(WorldId) != 1 {
		t.Errorf("Startup key changed: gs=%v %d:%d rent=%q trash=%v gh=%v logs=%q world=%d",
			r.Bool(GlobalsaveEnabled), r.Number(GlobalsaveH), r.Number(GlobalsaveM), r.String(HouseRentPeriod),
			r.Bool(StoreTrash), r.Bool(GuildHalls), r.String(LogsDirectory), r.Number(WorldId))
	}

	if !r.Bool(ShutdownAtGlobalsave) || r.Bool(CleanMapAtGlobalsave) || r.Bool(InitPremiumUpdate) ||
		r.Bool(CleanProtectedZones) || r.Bool(HouseStorage) || r.Number(AllowClones) != 1 ||
		r.Bool(IngameGuildManagement) || r.Bool(BlessingOnlyPremium) || r.Bool(UseBlackSkull) ||
		!r.Bool(OptionalWarAttackAlly) {
		t.Errorf("Reloaded key did not change")
	}
}

func TestReloadNotLoaded(t *testing.T) {
	var zero Config
	if r, err := zero.Reload(); r != nil || !errors.Is(err, ErrNotLoaded) {
		t.Errorf("Reload before initial load: %v %v", r, err)
	}

	c, err := Load(writeCfg(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := c.WithNumber(MaxPlayers, 7)
	if _, err := d.Reload(); err != nil {
		t.Errorf("Reload of derived configuration: %v", err)
	}
}

func TestReloadFailureKeepsCurrent(t *testing.T) {
	path := writeCfg(t, "rateExperience = 3\n")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var le *LoadError
	if r, err := c.Reload(); r != nil || !errors.As(err, &le) {
		t.Fatalf("Reload with a missing file: %v %v", r, err)
	}
	if c.Double(RateExperience) != 3 {
		t.Error("Current value changed")
	}
}
