// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func monRun(t *testing.T, list string, files map[string]string, opt MonsterOptions) (*Monsters, []string, error) {
	t.Helper()
	monReal(t)
	dir := filepath.ToSlash(t.TempDir()) + "/monster/"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if list != "" {
		if err := os.WriteFile(dir+"monsters.xml", []byte(list), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		if err := os.WriteFile(dir+name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ms, w, err := LoadMonstersWith(dir+"monsters.xml", monShared.cat, opt)
	var out []string
	for _, x := range w {
		out = append(out, strings.ReplaceAll(x.Msg, dir, "D/"))
	}
	return ms, out, err
}

func monOne(t *testing.T, attrs, body string, opt ...MonsterOptions) (*MonsterType, []string) {
	t.Helper()
	var o MonsterOptions
	if len(opt) > 0 {
		o = opt[0]
	}
	ms, w, err := monRun(t, `<monsters><monster name="T" file="t.xml"/></monsters>`,
		map[string]string{"t.xml": `<monster name="T" ` + attrs + `>` + body + `</monster>`}, o)
	if err != nil {
		t.Fatal(err)
	}
	return ms.Get("T"), w
}

func monEq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %#v\n want %#v", what, got, want)
	}
}

func TestMonsterListFatalErrors(t *testing.T) {

	ms, w, err := monRun(t, "", nil, MonsterOptions{})
	if err == nil || ms != nil || len(w) != 2 || w[0] != "[Warning - Monsters::loadFromXml] Cannot load monsters file." || w[1] == "" {
		t.Errorf("missing: %v %v %v", ms, w, err)
	}

	ms, w, err = monRun(t, `<monsters><monster name="a"`, nil, MonsterOptions{})
	if err == nil || ms != nil || len(w) != 2 || w[0] != "[Warning - Monsters::loadFromXml] Cannot load monsters file." {
		t.Errorf("malformed: %v %v %v", ms, w, err)
	}

	ms, w, err = monRun(t, `<monster/>`, nil, MonsterOptions{})
	if err == nil || ms != nil || !reflect.DeepEqual(w, []string{"[Error - Monsters::loadFromXml] Malformed monsters file."}) {
		t.Errorf("unexpected root: %v %v %v", ms, w, err)
	}

	ms, w, err = monRun(t, `<monsters/>`, nil, MonsterOptions{})
	if err != nil || ms.Len() != 0 || len(w) != 0 {
		t.Errorf("empty: %v %v %v", ms, w, err)
	}
}

func TestMonsterListEntries(t *testing.T) {
	ms, w, err := monRun(t, `<monsters>
	<!-- comments are ignored -->
	<foo name="x" file="a.xml"/>
	<monster file="a.xml"/>
	<monster name="NoFile"/>
	<monster name="A" file="a.xml"/>
	<monster name="a" file="never-read.xml"/>
	<monster name="Gone" file="gone.xml"/>
	<monster name="Bad" file="bad.xml"/>
	<monster name="NoName" file="noname.xml"/>
	<monster name="B" file="a.xml"/>
</monsters>`, map[string]string{
		"a.xml":      `<monster name="Alpha"><health now="5" max="6"/></monster>`,
		"bad.xml":    `<monsterx name="x"/>`,
		"noname.xml": `<monster><health now="1" max="1"/><bogus/></monster>`,
	}, MonsterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"[Warning - Monsters::loadFromXml] Unknown node name (foo).",
		"[Warning - Monsters::loadMonster] Duplicate registered monster with name: a",
		"[Warning - Monsters::loadMonster] Cannot load monster (Gone) file (D/gone.xml).",
		"",
		"[Error - Monsters::loadMonster] Malformed monster (Bad) file (D/bad.xml).",
	}
	if len(w) != len(want) {
		t.Fatalf("warnings: %q", w)
	}
	for i := range want {
		if want[i] != "" && w[i] != want[i] {
			t.Errorf("warning %d: %q, expected %q", i, w[i], want[i])
		}
	}
	if !strings.Contains(w[3], "gone.xml") {
		t.Errorf("line of the error of read: %q", w[3])
	}

	if ms.Len() != 2 {
		t.Fatalf("Len = %d", ms.Len())
	}
	a, b := ms.Get("A"), ms.Get("b")
	if a == nil || b == nil || a == b || a.ID != 1 || b.ID != 2 || a.Name != "Alpha" || a.RegisteredName != "A" || ms.IDByName("a") != 1 {
		t.Errorf("A=%+v B=%+v", a, b)
	}
	if ms.Get("Gone") != nil || ms.Get("Bad") != nil || ms.Get("NoName") != nil || ms.Get("a ") != nil {
		t.Error("a monster that failed should not be registered")
	}
	if a.Health != 5 || a.HealthMax != 6 {
		t.Errorf("health %d/%d", a.Health, a.HealthMax)
	}
}

func TestMonsterIDsSkipFailures(t *testing.T) {
	ms, _, err := monRun(t, `<monsters><monster name="A" file="a.xml"/><monster name="X" file="x.xml"/><monster name="C" file="a.xml"/></monsters>`,
		map[string]string{"a.xml": `<monster name="n"><health now="1" max="1"/></monster>`, "x.xml": `<monster name="x"><health now="1"/></monster>`}, MonsterOptions{})
	if err != nil || ms.Len() != 2 || ms.Get("A").ID != 1 || ms.Get("C").ID != 2 || ms.ByID(2) != ms.Get("C") || ms.ByID(3) != nil {
		t.Errorf("%v %v", ms, err)
	}
}

func TestMultiRevMonsterHealth(t *testing.T) {
	for _, tc := range []struct {
		health string
		now    int32
	}{
		{`<health max="80"/>`, 80},
		{`<health now="0" max="80"/>`, 0},
		{`<health now="30" max="80"/>`, 30},
	} {
		t.Run(tc.health, func(t *testing.T) {
			m, warnings := monOne(t, "", tc.health)
			if m == nil || len(warnings) != 0 {
				t.Fatalf("expected a load with no warnings: monster=%v, warnings=%v", m, warnings)
			}
			if m.Health != tc.now || m.HealthMax != 80 {
				t.Errorf("health = %d/%d, expected %d/80", m.Health, m.HealthMax, tc.now)
			}
		})
	}
}

func TestMonsterLoadWarnings(t *testing.T) {
	cases := []struct {
		name, attrs, body string
		want              []string
	}{
		{"missing health.now and health.max", ``, `<health/><flags><flag pushable="1"/></flags><bogus/>`, []string{
			"[Error - Monsters::loadMonster] Missing health.now. (D/t.xml)", "[Error - Monsters::loadMonster] Missing health.max. (D/t.xml)"}},
		{"missing health.max", ``, `<health now="3"/>`, []string{"[Error - Monsters::loadMonster] Missing health.max. (D/t.xml)"}},
		{"warnings before health are retained", `race="zzz"`, `<health now="1"/>`, []string{
			"[Warning - Monsters::loadMonster] Unknown race type zzz. (D/t.xml)", "[Error - Monsters::loadMonster] Missing health.max. (D/t.xml)"}},
		{"missing health stops parsing subsequent nodes", ``, `<health now="1"/><bogus/>`, []string{"[Error - Monsters::loadMonster] Missing health.max. (D/t.xml)"}},
		{"mixed-case race", `race="Blood"`, `<health now="1" max="1"/>`, nil},
		{"staticattack out of range", ``, `<flags><flag staticattack="101"/><flag staticattack="-1"/></flags>`, []string{
			"[Warning - Monsters::loadMonster] staticattack lower than 0 or greater than 100. (D/t.xml)",
			"[Warning - Monsters::loadMonster] staticattack lower than 0 or greater than 100. (D/t.xml)"}},
		{"targetdistance exceeds the viewport", ``, `<flags><flag targetdistance="12"/></flags>`, []string{
			"[Warning - Monsters::loadMonster] targetdistance greater than maxViewportX. (D/t.xml)"}},
		{"empty targetchange", ``, `<targetchange/>`, []string{
			"[Warning - Monsters::loadMonster] Missing targetchange.speed. (D/t.xml)", "[Warning - Monsters::loadMonster] Missing targetchange.chance. (D/t.xml)"}},
		{"look without a type", ``, `<look head="3"/>`, []string{"[Warning - Monsters::loadMonster] Missing look type/typeex. (D/t.xml)"}},
		{"voice without a sentence", ``, `<voices><voice yell="1"/></voices>`, []string{
			"[Warning - Monsters::loadMonster] Missing voices.speed. (D/t.xml)", "[Warning - Monsters::loadMonster] Missing voices.chance. (D/t.xml)",
			"[Warning - Monsters::loadMonster] Missing voice.sentence. (D/t.xml)"}},
		{"summon without a name", ``, `<summons><summon chance="5"/></summons>`, []string{"[Warning - Monsters::loadMonster] Missing summon.name. (D/t.xml)"}},
		{"event without a name", ``, `<script><event/><event name="x"/></script>`, []string{"[Warning - Monsters::loadMonster] Missing name for script event. (D/t.xml)"}},
		{"unknown element", ``, `<foo/><Flags/>`, []string{
			"[Warning - Monsters::loadMonster] Unknown attribute type - foo. (D/t.xml)", "[Warning - Monsters::loadMonster] Unknown attribute type - Flags. (D/t.xml)"}},
		{"unknown immunity", ``, `<immunities><immunity name="Foo"/><immunity name="FIRE"/></immunities>`, []string{
			"[Warning - Monsters::loadMonster] Unknown immunity name Foo. (D/t.xml)"}},
		{"loot without an ID or name", ``, `<loot><item chance="5"/><!-- c --><item id="x"/><item name="no such item at all"/></loot>`, []string{
			"[Warning - Monsters::loadMonster] Cannot load loot. (D/t.xml)", "[Warning - Monsters::loadMonster] Cannot load loot. (D/t.xml)"}},
		{"spell without a name or script", ``, `<attacks><attack interval="1"/></attacks><defenses><defense chance="1"/></defenses>`, []string{
			"[Warning - Monsters::loadMonster] Cannot load spell. (D/t.xml)", "[Warning - Monsters::loadMonster] Cannot load spell. (D/t.xml)"}},
		{"unknown spell", ``, `<attacks><attack name="Fire Wave2"/><attack name="physicalcondition"/></attacks>`, []string{
			"[Error - Monsters::deserializeSpell] T - Unknown spell name: Fire Wave2", "[Warning - Monsters::loadMonster] Cannot load spell. (D/t.xml)",
			"[Error - Monsters::deserializeSpell] T - Unknown spell name: physicalcondition", "[Warning - Monsters::loadMonster] Cannot load spell. (D/t.xml)"}},
		{"effect attributes", ``, `<attacks><attack name="fire"><attribute key="shootEffect" value="zzz"/><attribute key="AreaEffect" value="qqq"/>` +
			`<attribute key="Foo" value="1"/><attribute key="shooteffect"/><attribute value="x"/><attribute key="areaeffect" value="firearea"/></attack></attacks>`, []string{
			"[Warning - Monsters::deserializeSpell] T - Unknown shootEffect: zzz", "[Warning - Monsters::deserializeSpell] T - Unknown areaEffect: qqq",
			"[Warning - Monsters::deserializeSpells] Effect type \"Foo\" does not exist."}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := c.body
			if !strings.Contains(body, "<health") {
				body = `<health now="1" max="1"/>` + body
			}
			_, w := monOne(t, c.attrs, body)
			if len(w) == 0 && len(c.want) == 0 {
				return
			}
			monEq(t, "warnings", w, c.want)
		})
	}
}

func TestMonsterRootAttributes(t *testing.T) {
	m, w := monOne(t, `race="3" experience="-1" speed="-5" manacost="7" skull="red" shield="blue" emblem="green"`, `<health now="1" max="1"/>`)
	if len(w) != 0 || m.Race != enums.RACE_UNDEAD || m.Experience != ^uint64(0) || m.BaseSpeed != -5 || m.ManaCost != 7 ||
		m.Skull != enums.SKULL_RED || m.PartyShield != enums.SHIELD_BLUE || m.GuildEmblem != enums.EMBLEM_GREEN {
		t.Errorf("%+v %v", m, w)
	}
	if m.NameDescription != "a t" {
		t.Errorf("default nameDescription = %q", m.NameDescription)
	}
	m, _ = monOne(t, `nameDescription="Ye Olde T" race="Energy"`, `<health now="1" max="1"/>`)
	if m.NameDescription != "Ye Olde T" || m.Race != enums.RACE_ENERGY {
		t.Errorf("%q %v", m.NameDescription, m.Race)
	}

	d, _ := monOne(t, ``, `<health now="1" max="1"/>`)
	want := newMonsterType()
	want.ID, want.RegisteredName, want.Name, want.NameDescription, want.Health, want.HealthMax = 1, "T", "T", "a t", 1, 1
	monEq(t, "defaults", d, want)
	if !d.IsAttackable || !d.IsHostile || !d.Pushable || d.MaxSummons != -1 || d.TargetDistance != 1 || d.StaticAttackChance != 95 ||
		d.BaseSpeed != 200 || d.Race != enums.RACE_BLOOD || d.LootMessage != -1 {
		t.Errorf("defaults: %+v", d)
	}
	d, _ = monOne(t, ``, ``)
	if d.Health != 100 || d.HealthMax != 100 {
		t.Errorf("without <health> default the is 100/100: %d/%d", d.Health, d.HealthMax)
	}
}

func TestMonsterFlagsAndSections(t *testing.T) {
	m, w := monOne(t, ``, `<health now="10" max="20"/>
	<flags>
		<flag summonable="yes" attackable="0" hostile="false"/>
		<flag illusionable="TRUE" convinceable="1" pushable="1" canpushitems="1" canpushcreatures="1"/>
		<flag hidename="1" hidehealth="2" lureable="1" walkable="1"/>
		<flag lootmessage="3" lightlevel="7" lightcolor="215" runonhealth="40" targetdistance="0" staticattack="55"/>
		<flag skull="white" shield="yellow" emblem="red"/>
		<other summonable="0"/>
	</flags>
	<targetchange speed="0" interval="9" chance="12"/>
	<look typeex="1234" corpse="99" corpseUid="7" corpseAid="8"/>
	<defenses defense="3" armor="4"/>
	<voices speed="1000" interval="2" chance="3"><voice sentence="Hi" yell="yes"/><voice sentence="Yo" yell="0"/><noise/></voices>
	<summons max="5"><summon speed="10" interval="20" chance="30" amount="4" max="9" name="Rat"/><summon name="Bat"/></summons>
	<script><event name="a"/><event name="b"/></script>
	<elements><element firePercent="1" icePercent="2"/><element poisonPercent="3"/><element earthPercent="4"/><element lifeDrainPercent="5"/>
		<element manaDrainPercent="6"/><element healingPercent="7"/><element undefinedPercent="8"/><element drownPercent="9"/><element physicalPercent="10"/>
		<element holyPercent="11" energyPercent="1"/><element deathPercent="12"/><element energyPercent="13"/><element earthpercent="14"/></elements>
	<immunities><immunity physical="0" fire="1"/><immunity poison="1"/><immunity energy="no"/><immunity manadrain="1"/><immunity ICE="1"/>
		<immunity ice="true"/><immunity holy="1" death="1"/><immunity drown="yes" drunk="1"/><immunity outfit="2"/></immunities>`)
	if len(w) != 0 {
		t.Fatalf("warnings: %v", w)
	}
	if !m.IsSummonable || m.IsAttackable || m.IsHostile || !m.IsIllusionable || !m.IsConvinceable || m.Pushable || !m.CanPushItems ||
		!m.CanPushCreatures || !m.HideName || !m.HideHealth || !m.IsLureable || !m.IsWalkable {
		t.Errorf("flags: %+v", m)
	}
	if m.LootMessage != 3 || m.LightLevel != 7 || m.LightColor != 215 || m.RunAwayHealth != 40 || m.TargetDistance != 1 || m.StaticAttackChance != 55 ||
		m.Skull != enums.SKULL_WHITE || m.PartyShield != enums.SHIELD_YELLOW || m.GuildEmblem != enums.EMBLEM_RED {
		t.Errorf("numeric flags: %+v", m)
	}
	if m.ChangeTargetSpeed != 1 || m.ChangeTargetChance != 12 {
		t.Errorf("targetchange %d/%d", m.ChangeTargetSpeed, m.ChangeTargetChance)
	}
	if m.Outfit != (enums.Outfit{LookTypeEx: 1234}) || m.LookCorpse != 99 || m.CorpseUnique != 7 || m.CorpseAction != 8 {
		t.Errorf("look %+v %d %d %d", m.Outfit, m.LookCorpse, m.CorpseUnique, m.CorpseAction)
	}
	if m.Defense != 3 || m.Armor != 4 {
		t.Errorf("defenses %d/%d", m.Defense, m.Armor)
	}
	monEq(t, "voices", m.Voices, []MonsterVoice{{"Hi", true}, {"Yo", false}})
	if m.YellSpeedTicks != 1000 || m.YellChance != 3 {
		t.Errorf("voices %d/%d", m.YellSpeedTicks, m.YellChance)
	}
	monEq(t, "summons", m.Summons, []MonsterSummon{{Name: "Rat", Chance: 30, Interval: 10, Amount: 4}, {Name: "Bat", Chance: 100, Interval: 1000, Amount: 1}})
	if m.MaxSummons != 5 {
		t.Errorf("MaxSummons %d", m.MaxSummons)
	}
	monEq(t, "scripts", m.Scripts, []string{"a", "b"})
	monEq(t, "elementos", m.Elements, map[enums.CombatType]int32{
		enums.COMBAT_FIREDAMAGE: 1, enums.COMBAT_EARTHDAMAGE: 4, enums.COMBAT_LIFEDRAIN: 5, enums.COMBAT_MANADRAIN: 6, enums.COMBAT_HEALING: 7,
		enums.COMBAT_UNDEFINEDDAMAGE: 8, enums.COMBAT_DROWNDAMAGE: 9, enums.COMBAT_PHYSICALDAMAGE: 10,
		enums.COMBAT_DEATHDAMAGE: 12, enums.COMBAT_ENERGYDAMAGE: 13})

	wantD := int32(enums.COMBAT_FIREDAMAGE | enums.COMBAT_EARTHDAMAGE | enums.COMBAT_MANADRAIN | enums.COMBAT_ICEDAMAGE |
		enums.COMBAT_HOLYDAMAGE | enums.COMBAT_DROWNDAMAGE)
	wantC := int32(1<<1 | 1<<0 | 1<<18 | 1<<19 | 1<<15 | 1<<6)
	if m.DamageImmunities != wantD || m.ConditionImmunities != wantC {
		t.Errorf("immunities %d/%d, expected %d/%d", m.DamageImmunities, m.ConditionImmunities, wantD, wantC)
	}
}

func TestMonsterImmunityByName(t *testing.T) {
	cases := map[string][2]int32{
		"physical": {1, 1 << 3}, "energy": {2, 1 << 2}, "fire": {8, 1 << 1}, "poison": {4, 1 << 0}, "earth": {4, 1 << 0},
		"ice": {512, 1 << 18}, "holy": {1024, 1 << 19}, "death": {2048, 1 << 20}, "drown": {256, 1 << 15},
		"lifedrain": {32, 0}, "manadrain": {64, 0}, "paralyze": {0, 1 << 5}, "outfit": {0, 1 << 6}, "drunk": {0, 1 << 11}, "invisible": {0, 1 << 7},
	}
	for name, want := range cases {
		m, w := monOne(t, ``, `<health now="1" max="1"/><immunities><immunity name="`+strings.ToUpper(name)+`"/></immunities>`)
		if len(w) != 0 || m.DamageImmunities != want[0] || m.ConditionImmunities != want[1] {
			t.Errorf("%s: %d/%d %v, expected %v", name, m.DamageImmunities, m.ConditionImmunities, w, want)
		}
	}
}

func TestMonsterLoot(t *testing.T) {
	monReal(t)
	gold := uint16(monShared.cat.IDByName("gold coin"))
	if gold != 2148 || monShared.cat.IDByName("bag") != 1987 {
		t.Fatalf("catalog: gold coin = %d, bag = %d", gold, monShared.cat.IDByName("bag"))
	}
	m, w := monOne(t, ``, `<health now="1" max="1"/><loot>
		<item id="2148"/>
		<item ids="2148;2152;2160-2162" count="500" chance="200000" subtype="3" actionId="5" uid="9" text="hello"/>
		<item id="2148" count="0" chance1="7" subType="4" aid="6" uniqueid="10"/>
		<item id="2148" countmax="-5" chance="-1" actionid="12" uniqueId="11"/>
		<item name="Gold Coin" count="12"/>
		<item names="Gold Coin;Platinum Coin"/>
		<item name="no such item at all"/>
		<item id="abc;xyz"/>
		<item id="70000"/>
		<item id="1987"><inside><item id="2148"/><item id="1988"><inside><item id="2152" chance="5"/></inside></item></inside></item>
		<item id="1987"><item id="2148"/><!-- comment --> text <item/></item>
		<item id="1987;1988"><inside><item id="2148"/></inside></item>
		<item id="2148"><inside><item id="2152"/></inside></item>
	</loot>`)

	monEq(t, "warnings", w, []string{"[Warning - Monsters::loadMonster] Cannot load loot. (D/t.xml)"})
	ids := func(l MonsterLoot) []uint16 { return l.IDs }
	if len(m.Loot) != 12 {
		t.Fatalf("loot blocks = %d: %+v", len(m.Loot), m.Loot)
	}
	monEq(t, "0", m.Loot[0], monLoot(2148, 1, 100000))
	monEq(t, "1", m.Loot[1], MonsterLoot{IDs: []uint16{2148, 2152, 2160, 2161, 2162}, Count: 100, Chance: 100000, SubType: 3, ActionID: 5, UniqueID: 9, Text: "hello"})
	monEq(t, "2", m.Loot[2], MonsterLoot{IDs: []uint16{2148}, Count: 1, Chance: 7, SubType: 4, ActionID: 6, UniqueID: 10})
	monEq(t, "3", m.Loot[3], MonsterLoot{IDs: []uint16{2148}, Count: 1, Chance: 4294967295, SubType: -1, ActionID: 12, UniqueID: 11})
	monEq(t, "4 by name", m.Loot[4], monLoot(2148, 12, 100000))

	monEq(t, "5 names", ids(m.Loot[5]), []uint16{65535, 65535})
	monEq(t, "6 unknown name", ids(m.Loot[6]), []uint16{65535})
	monEq(t, "7 ID truncated to uint16", ids(m.Loot[7]), []uint16{70000 & 0xFFFF})

	monEq(t, "8", m.Loot[8], monLoot(1987, 1, 100000, monLoot(2148, 1, 100000), monLoot(1988, 1, 100000, monLoot(2152, 1, 5))))

	monEq(t, "9", m.Loot[9], monLoot(1987, 1, 100000, monLoot(2148, 1, 100000)))

	monEq(t, "10", m.Loot[10], MonsterLoot{IDs: []uint16{1987, 1988}, Count: 1, Chance: 100000, SubType: -1, ActionID: -1, UniqueID: -1,
		Children: []MonsterLoot{monLoot(2148, 1, 100000), monLoot(2148, 1, 100000)}})

	monEq(t, "11", m.Loot[11], monLoot(2148, 1, 100000))
}

func TestMonsterConcurrentReads(t *testing.T) {
	monReal(t)
	ms := monShared.hookM
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				n := 0
				for mt := range ms.All() {
					n += len(mt.Loot) + len(mt.Attacks) + len(mt.Elements)
					if ms.Get(strings.ToUpper(mt.RegisteredName)) != mt {
						t.Error("Get")
						return
					}
				}
				if n == 0 {
					t.Error("empty")
					return
				}
			}
		}()
	}
	wg.Wait()
}

func parseFixtureXML(t *testing.T, path, body string) *tools.XMLNode {
	t.Helper()
	doc, err := tools.ParseXML(path, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Root
}

func TestMonsterReloadKeepsIDsAndPartialTypes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("old.xml", `<monster name="Old" nameDescription="old name"><health now="20" max="30"/></monster>`)
	partial := write("partial.xml", `<monster name="Partial">
		<attacks><attack name="fire"/></attacks>
		<health now="11"/>
		<voices><voice sentence="unreached"/></voices>
	</monster>`)
	newFile := write("new.xml", `<monster name="New"><health now="40" max="50"/><attacks><attack name="custom"/></attacks></monster>`)
	index := write("monsters.xml", `<monsters><monster name="A" file="old.xml"/><monster name="B" file="old.xml"/></monsters>`)
	cat := &items.Catalog{}
	old, warnings, err := LoadMonsters(index, cat)
	if err != nil || len(warnings) != 0 || old.Len() != 2 {
		t.Fatalf("initial load: %v %v %v", old, warnings, err)
	}
	modded, warnings, ok := old.LoadMonster(partial, "a", cat, MonsterOptions{})
	if ok || len(warnings) != 1 {
		t.Fatalf("invalid mod: ok=%v, warnings=%v", ok, warnings)
	}
	if a := modded.Get("A"); a.ID != 1 || a.RegisteredName != "A" || a.Name != "Partial" || a.Health != 11 || a.HealthMax != 100 || len(a.Voices) != 0 {
		t.Fatalf("type partially read: %+v", a)
	}
	index = write("monsters.xml", `<monsters>
		<monster name="b" file="new.xml"/><monster name="B" file="missing.xml"/>
		<monster name="D" file="missing.xml"/><monster name="E" file="partial.xml"/>
		<monster name="C" file="new.xml"/>
	</monsters>`)
	fresh, warnings, err := modded.Reload(index, cat, MonsterOptions{SpellExists: func(name string) bool { return name == "custom" }})
	if err != nil || len(warnings) != 5 || fresh.Len() != 3 || fresh.Get("D") != nil || fresh.Get("E") != nil {
		t.Fatalf("reload: %v %v %v", fresh, warnings, err)
	}
	if b := fresh.ByID(2); b != fresh.Get("b") || b.RegisteredName != "B" || b.Name != "New" || b.NameDescription != "a new" || b.Health != 100 || len(b.Attacks) != 0 {
		t.Fatalf("reset type after missing file: %+v", b)
	}
	if c := fresh.Get("C"); c.ID != 3 || c.Health != 40 || len(c.Attacks) != 1 || c.Attacks[0].Kind != MonsterSpellRegistered {
		t.Fatalf("new type with active spell: %+v", c)
	}
	a := fresh.Get("A")
	if a == nil || a != modded.Get("A") || len(a.Attacks) != 1 || a.Attacks[0].Kind != MonsterSpellFire {
		t.Fatalf("type omitted or its attack was changed: %+v", a)
	}
	if old.Get("a").Health != 20 || old.ByID(2).Name != "Old" {
		t.Fatal("previous snapshot was changed")
	}
	typesBefore := slices.Clone(fresh.types)
	if out, _, err := fresh.Reload(write("monsters.xml", `<wrong/>`), cat, MonsterOptions{}); err == nil || out != nil {
		t.Fatalf("invalid index: %v %v", out, err)
	}
	if !slices.Equal(fresh.types, typesBefore) || fresh.Get("A") != a || fresh.Get("B") != typesBefore[1] || fresh.Get("C") != typesBefore[2] {
		t.Fatal("invalid index changed the active catalog")
	}
	if out, warnings, ok := (*Monsters)(nil).LoadMonster(newFile, "Mod", cat, MonsterOptions{SpellExists: func(string) bool { return true }}); !ok || len(warnings) != 0 || out.Get("MOD").ID != 1 {
		t.Fatalf("first type of mod: %v %v %v", out, warnings, ok)
	}
}

func TestMonsterScriptLoadDuringRegistration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "caster.xml")
	const attack = `<attack script="attack.lua" name="ignored" direction="yes" target="1" min="-40" max="-10"/>`
	body := `<monster name="Caster">
		<attacks>` + attack + attack + `<attack script="broken.lua"/></attacks>
		<defenses><defense script="missing.lua"/></defenses>
	</monster>`
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var seen []MonsterSpell
	opt := MonsterOptions{LoadSpellScript: func(sp *MonsterSpell) (bool, []Warning) {
		sp.ScriptRef = uint64(len(seen) + 1)
		seen = append(seen, *sp)
		switch sp.Script {
		case "attack.lua":
			return true, nil
		case "broken.lua":
			return false, []Warning{
				{Msg: "[Warning - Event::loadScript] Cannot load script (spells/scripts/broken.lua)"},
				{Msg: "spells/scripts/broken.lua:1: unexpected symbol"},
			}
		default:
			return false, []Warning{{Msg: "[Warning - Event::loadScript] Event onCastSpell not found (spells/scripts/missing.lua)"}}
		}
	}}
	ms, warnings, ok := (*Monsters)(nil).LoadMonster(file, "caster", &items.Catalog{}, opt)
	if !ok {
		t.Fatalf("the monster must be registered: %v", warnings)
	}
	xmlWarning := Warning{Msg: "[Warning - Monsters::loadMonster] Cannot load spell. (" + file + ")"}
	wantWarnings := []Warning{
		{Msg: "[Warning - Event::loadScript] Cannot load script (spells/scripts/broken.lua)"},
		{Msg: "spells/scripts/broken.lua:1: unexpected symbol"},
		xmlWarning,
		{Msg: "[Warning - Event::loadScript] Event onCastSpell not found (spells/scripts/missing.lua)"},
		xmlWarning,
	}
	if !slices.Equal(warnings, wantWarnings) {
		t.Fatalf("order of the warnings:\ngot %q\nexpected %q", warnings, wantWarnings)
	}
	if len(seen) != 4 || seen[0].Script != "attack.lua" || seen[1].Script != "attack.lua" || seen[2].Script != "broken.lua" || seen[3].Script != "missing.lua" {
		t.Fatalf("order XML in the callback: %+v", seen)
	}
	if sp := seen[0]; sp.Kind != MonsterSpellScripted || sp.Name != "" || !sp.NeedDirection || !sp.NeedTarget || sp.MinCombatValue != -10 || sp.MaxCombatValue != -40 {
		t.Fatalf("parameters of the script: %+v", sp)
	}
	if caster := ms.Get("caster"); !slices.Equal(caster.Attacks, seen[:2]) || len(caster.Defenses) != 0 {
		t.Fatalf("ataques e defesas resultantes: %+v %+v", caster.Attacks, caster.Defenses)
	}
}

func TestLoadMonstersWithPrior(t *testing.T) {
	monReal(t)
	modsDir := filepath.Join(refData, "../mods")
	doc, err := tools.ParseXMLFile(filepath.Join(modsDir, "custommonsters.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var prior *Monsters
	opt := MonsterOptions{SpellExists: func(name string) bool { return monShared.spell[tools.AsLowerCaseString(name)] }}
	for _, node := range doc.Root.Children {
		if !node.NameIs("monster") {
			continue
		}
		name, _ := node.ReadString("name")
		file, _ := node.ReadString("file")
		var warnings []Warning
		var ok bool
		prior, warnings, ok = prior.LoadMonster(filepath.Join(modsDir, "monster", file), name, monShared.cat, opt)
		if !ok {
			t.Fatalf("mod %q: %v", name, warnings)
		}
	}
	modNames := []string{"Bad Bug", "Bad Rabbit", "Hero Hacker", "Training Monk"}
	if prior == nil || prior.Len() != len(modNames) {
		t.Fatalf("initial record of mods: %v", prior)
	}
	opt.Prior = prior
	stock, warnings, err := LoadMonstersWith(filepath.Join(refData, "monster/monsters.xml"), monShared.cat, opt)
	if err != nil {
		t.Fatalf("original index: %v %v", err, warnings)
	}
	if stock.Len() != prior.Len()+monShared.hookM.Len() {
		t.Fatalf("original index with mods: %d", stock.Len())
	}
	for i, name := range modNames {
		if got := stock.ByID(uint32(i + 1)); got == nil || got != prior.Get(name) || got.RegisteredName != name {
			t.Fatalf("mod monster with ID %d: %+v", i+1, got)
		}
	}
	if got, want := stock.IDByName("Rat"), monShared.hookM.IDByName("Rat")+uint32(prior.Len()); got != want {
		t.Fatalf("ID of the Rat = %d, expected %d", got, want)
	}
	mixed, w, err := monRun(t, `<monsters><monster name="bAD bUG" file="missing.xml"/><monster name="Base" file="base.xml"/></monsters>`,
		map[string]string{"base.xml": `<monster name="Base"/>`}, opt)
	wantWarnings := []string{"[Warning - Monsters::loadMonster] Duplicate registered monster with name: bAD bUG"}
	if err != nil || !slices.Equal(w, wantWarnings) {
		t.Fatalf("collision of name: %v %v", err, w)
	}
	if mixed.Get("Bad Bug") != prior.Get("Bad Bug") || mixed.IDByName("Base") != 5 || prior.IDByName("Base") != 0 || prior.Len() != 4 {
		t.Fatal("the index must keep the definition of the mod and append the new type to the published catalog")
	}
}
