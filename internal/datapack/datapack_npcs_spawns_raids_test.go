// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const npcRefData = "../../reference/3777/data/"

func npcRealOpt(t *testing.T) NpcOptions {
	t.Helper()
	needRef(t)
	return NpcOptions{DataDir: npcRefData}
}

func npcWrite(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func npcLoadOne(t *testing.T, body string) (*NpcType, []Warning) {
	t.Helper()
	p := npcWrite(t, t.TempDir(), "x.xml", body)
	nt, w, err := LoadNpc(p, NpcOptions{})
	if err != nil {
		t.Fatalf("LoadNpc: %v", err)
	}
	return nt, w
}

func npcMsgs(w []Warning) []string {
	out := make([]string, len(w))
	for i, x := range w {
		out[i] = x.Msg
	}
	return out
}

func TestNpcRealCounts(t *testing.T) {
	opt := npcRealOpt(t)
	dir := filepath.Join(npcRefData, "npc")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	var dirs []string
	for _, e := range entries {
		switch {
		case e.IsDir():
			dirs = append(dirs, e.Name())
		case strings.HasSuffix(e.Name(), ".xml"):
			files = append(files, e.Name())
		}
	}
	if len(files) != 25 {
		t.Fatalf("*.xml files in data/npc = %d, want 25", len(files))
	}
	if !reflect.DeepEqual(dirs, []string{"lib", "scripts"}) {
		t.Fatalf("subdirectories = %v", dirs)
	}

	reRoot := regexp.MustCompile(`<npc[\s>]`)
	reParam := regexp.MustCompile(`<parameter\s`)
	reInter := regexp.MustCompile(`<interaction[\s>]`)
	reScript := regexp.MustCompile(`<npc\s[^>]*\sscript="`)
	var nRoot, nParam, nInter, nScript int
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		nRoot += len(reRoot.FindAllString(s, -1))
		nParam += len(reParam.FindAllString(s, -1))
		nInter += len(reInter.FindAllString(s, -1))
		nScript += len(reScript.FindAllString(s, -1))
	}
	if nRoot != 25 || nParam != 37 || nInter != 8 || nScript != 19 {
		t.Fatalf("regex scan: npc=%d parameter=%d interaction=%d script=%d", nRoot, nParam, nInter, nScript)
	}

	set, w, err := LoadNpcs(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(w) != 0 {
		t.Errorf("unexpected warnings: %v", npcMsgs(w))
	}
	if f := set.Failed(); len(f) != 0 {
		t.Fatalf("NPCs that failed to load: %+v", f)
	}
	if set.Len() != 25 {
		t.Fatalf("Len = %d", set.Len())
	}
	var params, inter, scripts int
	for i, nt := range set.All() {
		if want := strings.TrimSuffix(files[i], ".xml"); nt.Key() != want {
			t.Errorf("All()[%d].Key = %q, want %q", i, nt.Key(), want)
		}
		if set.Get(nt.Key()) != nt {
			t.Errorf("Get(%q) did not return the same value", nt.Key())
		}
		params += nt.NumParams()
		if nt.HasInteraction() {
			inter++
		}
		if nt.HasScript() {
			scripts++
			if _, err := os.Stat(nt.Script()); err != nil {
				t.Errorf("%s: script %s does not exist: %v", nt.Key(), nt.Script(), err)
			}
		}
		if nt.Name() == "" {
			t.Errorf("%s: missing name", nt.Key())
		}
	}
	if params != nParam || inter != nInter || scripts != nScript {
		t.Errorf("params=%d interactions=%d scripts=%d, want %d %d %d", params, inter, scripts, nParam, nInter, nScript)
	}

	spawn, err := os.ReadFile(filepath.Join(npcRefData, "world", "forgotten-spawn.xml"))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, m := range regexp.MustCompile(`<npc\s+name="([^"]*)"`).FindAllStringSubmatch(string(spawn), -1) {
		names[m[1]] = true
	}
	if len(names) != 11 {
		t.Errorf("distinct NPC names in spawns = %d, want 11", len(names))
	}
	for n := range names {
		nt, _, err := LoadNpcByName(n, opt)
		if err != nil {
			t.Errorf("LoadNpcByName(%q): %v", n, err)
			continue
		}
		if nt.Key() != n || set.Get(n) == nil {
			t.Errorf("%q: key %q", n, nt.Key())
		}
	}
}

type npcWant struct {
	key, name, nameDesc, script string
	walkTicks                   uint32
	speed                       uint32
	health, healthMax           int32
	outfit                      enums.Outfit
	skull                       enums.Skulls
	params                      []NpcParam
	inter                       bool
	radius, idleTime, idleIv    int32
	public                      bool
}

func TestNpcRealSamples(t *testing.T) {
	opt := npcRealOpt(t)
	sc := func(n string) string { return npcRefData + "npc/scripts/" + n }
	oc := func(typ uint16, h, b, l, f, a uint8) enums.Outfit {
		return enums.Outfit{LookType: typ, LookHead: h, LookBody: b, LookLegs: l, LookFeet: f, LookAddons: a}
	}
	tests := []npcWant{
		{key: "Aldo", name: "Aldo", nameDesc: "Aldo", script: sc("bootmaker.lua"), walkTicks: 2000, speed: 110,
			health: 100, healthMax: 100, outfit: oc(128, 17, 54, 114, 0, 2),
			params: []NpcParam{{"message_greet", "Hello |PLAYERNAME|, I am a bootmaker."}},
			radius: 2, idleIv: 300, public: true},
		{key: "Alice", name: "Alice", nameDesc: "Alice", script: sc("bless.lua"), walkTicks: 2000, speed: 110,
			health: 100, healthMax: 100, outfit: oc(139, 20, 39, 45, 7, 0), radius: 2, idleIv: 300, public: true},
		{key: "Eryn", name: "Eryn", nameDesc: "Eryn, the rune vendor", script: sc("runes.lua"), walkTicks: 2000, speed: 110,
			health: 100, healthMax: 100, outfit: oc(130, 39, 122, 125, 57, 0), skull: enums.SKULL_GREEN,
			params: []NpcParam{
				{"message_greet", "Hello |PLAYERNAME|. I sell runes, potions, wands and rods."},
				{"message_decline", "Is |TOTALCOST| gold coins too much for you? Get out of here!"},
			}, radius: 2, idleIv: 300, public: true},
		{key: "cityguard", name: "Cityguard", nameDesc: "Cityguard", script: sc("cityguard.lua"), walkTicks: 0, speed: 900,
			health: 150, healthMax: 150, outfit: oc(131, 19, 19, 19, 19, 0),
			inter: true, radius: 2, idleTime: 60, idleIv: 300, public: true},
		{key: "bankman billy", name: "Bankman Billy", nameDesc: "Bankman Billy", walkTicks: 4000, speed: 110,
			health: 150, healthMax: 150, outfit: oc(133, 10, 122, 19, 10, 0),
			inter: true, radius: 2, idleTime: 30, idleIv: 300, public: false},
		{key: "merchant glut", name: "Merchant Glut", nameDesc: "Merchant Glut", walkTicks: 4000, speed: 220,
			health: 150, healthMax: 150, outfit: oc(100, 0, 0, 0, 0, 0),
			inter: true, radius: 2, idleTime: 0, idleIv: 300, public: false},
		{key: "The Oracle", name: "The Oracle", nameDesc: "The Oracle", script: sc("oracle.lua"), walkTicks: 0, speed: 110,
			health: 100, healthMax: 100, outfit: enums.Outfit{LookTypeEx: 1448},
			radius: 2, idleIv: 300, public: true},
		{key: "oracle", name: "The Oracle", nameDesc: "The Oracle", walkTicks: 0, speed: 110,
			health: 150, healthMax: 150, outfit: enums.Outfit{LookTypeEx: 1448},
			inter: true, radius: 2, idleTime: 30, idleIv: 300, public: true},
		{key: "Dimral", name: "Dimral", nameDesc: "Dimral", script: sc("default.lua"), walkTicks: 0, speed: 110,
			health: 150, healthMax: 150, outfit: oc(129, 114, 119, 114, 114, 0),
			params: []NpcParam{
				{"module_travel", "1"},
				{"message_greet", "Hello |PLAYERNAME|. If you don't know where to flow, say {travel}."},
				{"travel_destinations", "varak,331,509,10,50;jorvik,420,256,6,50;"},
			}, radius: 2, idleIv: 300, public: true},
		{key: "Varkhal", name: "Varkhal", nameDesc: "Varkhal", script: sc("default.lua"), walkTicks: 2000, speed: 110,
			health: 100, healthMax: 100, outfit: oc(134, 78, 88, 0, 88, 3),
			params: []NpcParam{
				{"module_outfit", "1"},
				{"outfits", "druid paws,druid bear paws,druid wolf paws"},
				{"outfit1", "10,1,yes;5897,50,wolf paws;5896,50,bear paws"},
			}, radius: 2, idleIv: 300, public: true},
		{key: "XML82Example", name: "XML82Example Merchant", nameDesc: "XML82Example Merchant", script: sc("default.lua"),
			walkTicks: 2000, speed: 110, health: 150, healthMax: 150, outfit: oc(134, 57, 59, 40, 76, 0),
			params: []NpcParam{
				{"module_shop", "1"},
				{"shop_sellable", "crossbow,2455,150;bow,2456,130"},
				{"shop_buyable", "crossbow,2455,360;bow,2456,200;spear,2389,20;power bolt,2547,200;burst arrow,2546,56;poison arrow,2545,18;bolt,2543,3;arrow,2544,2"},
				{"message_greet", "Hello |PLAYERNAME|. Please, take a look at my {offer}, you'll surely like it!"},
				{"message_sendtrade", "I buy and sell various kind of distance equipment. Take a look at the list."},
				{"message_oncloseshop", "Good luck while running and hitting!"},
			}, radius: 2, idleIv: 300, public: true},
		{key: "helmut", name: "Helmut", nameDesc: "Helmut", walkTicks: 7500, speed: 110,
			health: 150, healthMax: 150, outfit: oc(133, 20, 120, 75, 13, 0),
			inter: true, radius: 2, idleTime: 30, idleIv: 300, public: true},
	}

	for _, w := range tests {
		nt, warns, err := LoadNpc(filepath.Join(npcRefData, "npc", w.key+".xml"), opt)
		if err != nil {
			t.Errorf("%s: %v", w.key, err)
			continue
		}
		if len(warns) != 0 {
			t.Errorf("%s: warnings %v", w.key, npcMsgs(warns))
		}
		eq := func(field string, got, want any) {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s = %#v, want %#v", w.key, field, got, want)
			}
		}
		eq("Key", nt.Key(), w.key)
		eq("Name", nt.Name(), w.name)
		eq("NameDescription", nt.NameDescription(), w.nameDesc)
		eq("Script", nt.Script(), w.script)
		eq("HasScript", nt.HasScript(), w.script != "")
		eq("WalkTicks", nt.WalkTicks(), w.walkTicks)
		eq("BaseSpeed", nt.BaseSpeed(), w.speed)
		eq("Health", nt.Health(), w.health)
		eq("HealthMax", nt.HealthMax(), w.healthMax)
		eq("Outfit", nt.Outfit(), w.outfit)
		eq("Skull", nt.Skull(), w.skull)
		eq("Shield", nt.Shield(), enums.SHIELD_NONE)
		eq("Emblem", nt.Emblem(), enums.EMBLEM_NONE)
		eq("FloorChange", nt.FloorChange(), false)
		eq("Attackable", nt.Attackable(), false)
		eq("Walkable", nt.Walkable(), false)
		eq("HideName", nt.HideName(), false)
		eq("HideHealth", nt.HideHealth(), false)
		eq("Voices", len(nt.Voices()), 0)
		eq("NumParams", nt.NumParams(), len(w.params))
		eq("Params", nt.Params(), append([]NpcParam(nil), w.params...))
		eq("HasInteraction", nt.HasInteraction(), w.inter)
		eq("TalkRadius", nt.TalkRadius(), w.radius)
		eq("IdleTime", nt.IdleTime(), w.idleTime)
		eq("IdleInterval", nt.IdleInterval(), w.idleIv)
		eq("DefaultPublic", nt.DefaultPublic(), w.public)
		for _, p := range w.params {
			if v, ok := nt.Param(p.Key); !ok || v != p.Value {
				t.Errorf("%s: Param(%q) = %q, %v", w.key, p.Key, v, ok)
			}
		}
		if _, ok := nt.Param("nao_existe"); ok {
			t.Errorf("%s: Param found a missing parameter", w.key)
		}
		if !reflect.DeepEqual(nt.File(), filepath.Join(npcRefData, "npc", w.key+".xml")) {
			t.Errorf("%s: File = %q", w.key, nt.File())
		}
	}
}

func TestNpcDefaults(t *testing.T) {
	nt, w := npcLoadOne(t, `<npc/>`)
	if len(w) != 0 {
		t.Fatalf("warnings: %v", npcMsgs(w))
	}
	want := &NpcType{
		key: "x", file: nt.file, baseSpeed: 110, walkTicks: 1500, health: 1000, healthMax: 1000,
		talkRadius: 2, idleInterval: 300, defaultPublic: true, paramMap: map[string]string{},
	}
	if !reflect.DeepEqual(nt, want) {
		t.Errorf("defaults:\n got %+v\nwant %+v", nt, want)
	}
}

func TestNpcRootAttributes(t *testing.T) {
	nt, w := npcLoadOne(t, `<npc name="Bob" nameDescription="Bob, the builder" namedescription="lower wins" script=""
		hideName="yes" hidehealth="TRUE" speed="-1" attackable="1" walkable="0" walkinterval="-1" floorchange="true"
		skull="black" shield="blueshareon" emblem="red"/>`)
	if len(w) != 0 {
		t.Fatalf("warnings: %v", npcMsgs(w))
	}
	if nt.Name() != "Bob" || nt.NameDescription() != "lower wins" {
		t.Errorf("names %q %q", nt.Name(), nt.NameDescription())
	}
	if nt.HasScript() || nt.Script() != "" {
		t.Errorf("empty script resolved to %q", nt.Script())
	}
	if !nt.HideName() || !nt.HideHealth() || !nt.Attackable() || nt.Walkable() || !nt.FloorChange() {
		t.Errorf("flags: %v %v %v %v %v", nt.HideName(), nt.HideHealth(), nt.Attackable(), nt.Walkable(), nt.FloorChange())
	}
	if nt.BaseSpeed() != 0xFFFFFFFF || nt.WalkTicks() != 0xFFFFFFFF {
		t.Errorf("speed %d walkTicks %d", nt.BaseSpeed(), nt.WalkTicks())
	}
	if nt.Skull() != enums.SKULL_BLACK || nt.Shield() != enums.SHIELD_BLUE_SHAREDEXP || nt.Emblem() != enums.EMBLEM_RED {
		t.Errorf("skull/shield/emblem: %v %v %v", nt.Skull(), nt.Shield(), nt.Emblem())
	}

	nt, _ = npcLoadOne(t, `<npc name="B" hidename="no" hideHealth="1" walkable="yes" attackable="no" floorchange="0" skull="9" shield="x" emblem="3"/>`)
	if nt.HideName() || !nt.HideHealth() || !nt.Walkable() || nt.Attackable() || nt.FloorChange() {
		t.Errorf("flags 2: %v %v %v %v %v", nt.HideName(), nt.HideHealth(), nt.Walkable(), nt.Attackable(), nt.FloorChange())
	}
	if nt.Skull() != enums.SKULL_NONE || nt.Shield() != enums.SHIELD_NONE || nt.Emblem() != enums.EMBLEM_BLUE {
		t.Errorf("skull/shield/emblem 2: %v %v %v", nt.Skull(), nt.Shield(), nt.Emblem())
	}
	nt, _ = npcLoadOne(t, `<npc name="B" hideName="1" nameDescription="D"/>`)
	if !nt.HideName() || nt.NameDescription() != "D" {
		t.Errorf("alternate spellings: %v %q", nt.HideName(), nt.NameDescription())
	}
}

func TestNpcLatin1Strings(t *testing.T) {
	nt, _ := npcLoadOne(t, `<npc name="A&#231;&#227;o" script="a&#231;.lua"><parameters><parameter key="k&#233;" value="v&#233;"/></parameters></npc>`)
	if nt.Name() != "A\xe7\xe3o" || nt.NameDescription() != "A\xe7\xe3o" {
		t.Errorf("name %q", nt.Name())
	}
	if v, ok := nt.Param("k\xe9"); !ok || v != "v\xe9" {
		t.Errorf("param %q %v", v, ok)
	}
	if nt.Script() != "data/npc/scripts/a\xe7.lua" {
		t.Errorf("script %q", nt.Script())
	}
}

func TestNpcAutowalkNotice(t *testing.T) {
	cases := []struct {
		label, xml        string
		liveName, xmlName string
		namePresent       bool
		noticeName        string
		walkTicks         uint32
	}{
		{"load with a name", `<npc name="Bob" autowalk="1"/>`, "", "Bob", true, "Bob", 2000},
		{"load without a name", `<npc autowalk="1"/>`, "", "", false, "", 2000},
		{"reload without a name", `<npc autowalk="1"/>`, "Guard", "", false, "Guard", 2000},
		{"reload with a name", `<npc walkinterval="500" autowalk="0" name="Bob"/>`, "Guard", "Bob", true, "Bob", 500},
		{"reload with an empty name", `<npc autowalk="1" name=""/>`, "Guard", "", true, "", 2000},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			file := npcWrite(t, t.TempDir(), "guard.xml", tc.xml)
			nt, w, err := LoadNpc(file, NpcOptions{LiveName: tc.liveName})
			if err != nil {
				t.Fatal(err)
			}
			want := "[Notice - Npc::Npc] NPC Name: " + tc.noticeName + " - autowalk has been deprecated, use walkinterval."
			if got := npcMsgs(w); !reflect.DeepEqual(got, []string{want}) {
				t.Errorf("warnings %q, want %q", got, want)
			}
			if nt.Name() != tc.xmlName || nt.HasRootAttribute(NpcNameAttribute) != tc.namePresent {
				t.Errorf("definition: name=%q, present=%t", nt.Name(), nt.HasRootAttribute(NpcNameAttribute))
			}
			if nt.WalkTicks() != tc.walkTicks {
				t.Errorf("walkTicks %d, want %d", nt.WalkTicks(), tc.walkTicks)
			}
		})
	}
}

func TestNpcHealthAndLook(t *testing.T) {
	cases := []struct {
		xml          string
		health, hmax int32
		outfit       enums.Outfit
		describe     string
	}{
		{`<npc/>`, 1000, 1000, enums.Outfit{}, "no child elements"},
		{`<npc><health/></npc>`, 100, 100, enums.Outfit{}, "health without attributes"},
		{`<npc><health now="40"/></npc>`, 40, 100, enums.Outfit{}, "now only"},
		{`<npc><health max="9"/></npc>`, 100, 9, enums.Outfit{}, "max only"},
		{`<npc><health now="1" max="2"/><health now="3"/></npc>`, 3, 100, enums.Outfit{}, "last health element wins (max resets to 100)"},
		{`<npc><health now="-5" max="x"/></npc>`, -5, 0, enums.Outfit{}, "atoi"},
		{`<npc><look type="300" head="256" body="-1" legs="7" feet="8" addons="3"/></npc>`, 1000, 1000,
			enums.Outfit{LookType: 300, LookHead: 0, LookBody: 255, LookLegs: 7, LookFeet: 8, LookAddons: 3}, "truncation to uint8"},
		{`<npc><look type="70000" typeex="5"/></npc>`, 1000, 1000, enums.Outfit{LookType: 70000 & 0xFFFF}, "type takes precedence over typeex; uint16"},
		{`<npc><look head="3" typeex="9"/></npc>`, 1000, 1000, enums.Outfit{LookTypeEx: 9}, "head without type is ignored"},
		{`<npc><look head="3"/></npc>`, 1000, 1000, enums.Outfit{}, "head only"},
		{`<npc><look type="1" head="2"/><look typeex="9"/><look type="4" feet="6"/></npc>`, 1000, 1000,
			enums.Outfit{LookType: 4, LookHead: 2, LookFeet: 6, LookTypeEx: 9}, "look elements build on defaultOutfit"},
	}
	for _, c := range cases {
		nt, w := npcLoadOne(t, c.xml)
		if len(w) != 0 {
			t.Errorf("%s: warnings %v", c.describe, npcMsgs(w))
		}
		if nt.Health() != c.health || nt.HealthMax() != c.hmax || nt.Outfit() != c.outfit {
			t.Errorf("%s: health %d/%d outfit %+v, want %d/%d %+v", c.describe, nt.Health(), nt.HealthMax(), nt.Outfit(), c.health, c.hmax, c.outfit)
		}
	}
}

func TestNpcVoices(t *testing.T) {
	nt, w := npcLoadOne(t, `<npc><voices>
		<voice text="hello"/>
		<voice margin="3" interval2="30" text="a" yell="yes"/>
		<voice text="b" type="2" yell="yes" randomSpectator="1"/>
		<voice interval2="5" margin="1"/>
		<other text="z"/>
		<voice text="c" yell="no" randomspectator="no" randomSpectator="yes"/>
		<voice text="d" interval2="-1" yell="0"/>
	</voices><voices><voice text="e" type="1" randomSpectator="true"/></voices></npc>`)
	if len(w) != 0 {
		t.Errorf("warnings %v", npcMsgs(w))
	}
	want := []NpcVoice{
		{Text: "hello", Interval: 60, Margin: 0, Type: enums.SPEAK_SAY},
		{Text: "a", Interval: 30, Margin: 3, Type: enums.SPEAK_YELL},
		{Text: "b", Interval: 60, Type: enums.SPEAK_WHISPER, RandomSpectator: true},
		{Text: "c", Interval: 60, Type: enums.SPEAK_SAY},
		{Text: "d", Interval: 0xFFFFFFFF, Type: enums.SPEAK_SAY},
		{Text: "e", Interval: 60, Type: enums.SPEAK_SAY, RandomSpectator: true},
	}
	if got := nt.Voices(); !reflect.DeepEqual(got, want) {
		t.Errorf("voices:\n got %+v\nwant %+v", got, want)
	}
}

func TestNpcParameters(t *testing.T) {
	nt, w := npcLoadOne(t, `<npc>
		<parameters>
			<parameter key="k" value="1"/>
			<parameter key="nokey_value"/>
			<parameter value="no key"/>
			<parameter key="empty" value=""/>
			<!-- comment -->
			<other key="o" value="o"/>
			<parameter key="k" value="2"/>
		</parameters>
		<parameters><parameter key="z" value="26"/><parameter key="a" value="1"/></parameters>
	</npc>`)
	if len(w) != 0 {
		t.Errorf("warnings %v", npcMsgs(w))
	}
	wantList := []NpcParam{{"k", "1"}, {"empty", ""}, {"k", "2"}, {"z", "26"}, {"a", "1"}}
	if got := nt.Params(); !reflect.DeepEqual(got, wantList) {
		t.Errorf("Params %+v", got)
	}
	wantMap := map[string]string{"k": "2", "empty": "", "z": "26", "a": "1"}
	if got := nt.ParamMap(); !reflect.DeepEqual(got, wantMap) {
		t.Errorf("ParamMap %+v", got)
	}
	if v, ok := nt.Param("empty"); !ok || v != "" {
		t.Errorf("Param(empty) = %q %v", v, ok)
	}
	if v, ok := nt.Param("k"); !ok || v != "2" {
		t.Errorf("Param(k) = %q %v", v, ok)
	}
	if _, ok := nt.Param("nokey_value"); ok {
		t.Error("Parameter without value was accepted")
	}
}

func TestNpcInteractionAttributes(t *testing.T) {
	nt, _ := npcLoadOne(t, `<npc><interaction range="9" idletime="5"><interact keywords="hi"/></interaction></npc>`)
	if !nt.HasInteraction() || nt.TalkRadius() != 2 || nt.IdleTime() != 5 || nt.IdleInterval() != 300 || !nt.DefaultPublic() {
		t.Errorf("interaction: %v %d %d %d %v", nt.HasInteraction(), nt.TalkRadius(), nt.IdleTime(), nt.IdleInterval(), nt.DefaultPublic())
	}
	nt, _ = npcLoadOne(t, `<npc><interaction talkradius="7" idleinterval="60" defaultpublic="0"/><interaction idletime="9" defaultpublic="2"/></npc>`)
	if nt.TalkRadius() != 7 || nt.IdleTime() != 9 || nt.IdleInterval() != 60 || !nt.DefaultPublic() {
		t.Errorf("interaction 2: %d %d %d %v", nt.TalkRadius(), nt.IdleTime(), nt.IdleInterval(), nt.DefaultPublic())
	}
	nt, _ = npcLoadOne(t, `<npc><interaction defaultpublic="0"/></npc>`)
	if nt.DefaultPublic() {
		t.Error("defaultpublic=0 should yield false")
	}
	nt, _ = npcLoadOne(t, `<npc/>`)
	if nt.HasInteraction() {
		t.Error("HasInteraction is true without an interaction element")
	}
}

func TestNpcScriptResolution(t *testing.T) {
	opt := NpcOptions{DataDir: "d", ModsDir: "m"}
	cases := []struct{ script, want string }{
		{"x.lua", "d/npc/scripts/x.lua"},
		{"|DATA|/x.lua", "d/npc/scripts/x.lua"},
		{"|MODS|/a.lua", "m/npc/a.lua"},
		{"sub/x.lua", "sub/x.lua"},
		{`sub\x.lua`, `d/npc/scripts/sub\x.lua`},
		{"|DATA|", "d/npc/scripts"},
		{"|DATA|/a/|DATA|.lua", "d/npc/scripts/a/d/npc/scripts.lua"},
		{"|MODS||DATA|", "m/npcd/npc/scripts"},
		{"", ""},
	}
	for _, c := range cases {
		dir := t.TempDir()
		p := npcWrite(t, dir, "s.xml", `<npc script="`+c.script+`"/>`)
		nt, _, err := LoadNpc(p, opt)
		if err != nil {
			t.Fatal(err)
		}
		if nt.Script() != c.want {
			t.Errorf("script %q -> %q, want %q", c.script, nt.Script(), c.want)
		}
		if nt.Key() != "s" {
			t.Errorf("NPC key for %q = %q, want s", p, nt.Key())
		}
	}
	p := npcWrite(t, t.TempDir(), "s.xml", `<npc script="x.lua"/>`)
	nt, _, _ := LoadNpc(p, NpcOptions{})
	if nt.Script() != "data/npc/scripts/x.lua" {
		t.Errorf("default: %q", nt.Script())
	}
	nt, _, _ = LoadNpc(p, NpcOptions{DataDir: "/srv/tfs/data/"})
	if nt.Script() != "/srv/tfs/data/npc/scripts/x.lua" {
		t.Errorf("DataDir with a trailing slash: %q", nt.Script())
	}
}

func TestNpcLoadErrors(t *testing.T) {
	dir := t.TempDir()

	missing := filepath.Join(dir, "missing.xml")
	nt, w, err := LoadNpc(missing, NpcOptions{})
	if err == nil || nt != nil {
		t.Fatalf("missing file: %v %v", nt, err)
	}
	if len(w) != 2 || w[0].Msg != "[Warning - Npc::loadFromXml] Cannot load npc file ("+missing+")." || !strings.Contains(w[1].Msg, missing) {
		t.Errorf("warnings %q", npcMsgs(w))
	}

	broken := npcWrite(t, dir, "broken.xml", `<npc name="a">`)
	nt, w, err = LoadNpc(broken, NpcOptions{})
	if err == nil || nt != nil {
		t.Fatalf("malformed XML: %v %v", nt, err)
	}
	if len(w) != 2 || w[0].Msg != "[Warning - Npc::loadFromXml] Cannot load npc file ("+broken+")." || w[1].Msg != tools.LastXMLError(err) ||
		!strings.HasPrefix(w[1].Msg, "Line: 1, Info: ") || strings.Contains(w[1].Msg, "broken.xml") {
		t.Errorf("warnings %q (error %v)", npcMsgs(w), err)
	}

	wrong := npcWrite(t, dir, "wrong.xml", `<?xml version="1.0"?><monster name="a"/>`)
	nt, w, err = LoadNpc(wrong, NpcOptions{})
	if err == nil || nt != nil {
		t.Fatalf("wrong root element: %v %v", nt, err)
	}
	if got := npcMsgs(w); !reflect.DeepEqual(got, []string{"[Error - Npc::loadFromXml] Malformed npc file (" + wrong + ")."}) {
		t.Errorf("warnings %q", got)
	}

	if _, _, err := LoadNpc(npcWrite(t, dir, "caps.xml", `<NPC/>`), NpcOptions{}); err == nil {
		t.Error("<NPC> should be rejected")
	}
}

func TestNpcFilePath(t *testing.T) {
	root := t.TempDir()
	opt := NpcOptions{DataDir: filepath.Join(root, "data"), ModsDir: filepath.Join(root, "mods")}
	d := func(n string) string { return filepath.Join(root, "data") + "/npc/" + n + ".xml" }
	m := func(n string) string { return filepath.Join(root, "mods") + "/npc/" + n + ".xml" }
	npcWrite(t, root, "data/npc/Both Names.xml", `<npc name="data"/>`)
	npcWrite(t, root, "mods/npc/Both Names.xml", `<npc name="mod"/>`)
	npcWrite(t, root, "mods/npc/OnlyMod.xml", `<npc name="onlymod"/>`)
	npcWrite(t, root, "data/npc/Upper.xml", `<npc name="upper"/>`)

	if got := NpcFilePath("Both Names", opt); got != d("Both Names") {
		t.Errorf("both sources: %q", got)
	}
	if got := NpcFilePath("OnlyMod", opt); got != m("OnlyMod") {
		t.Errorf("mod only: %q", got)
	}
	if got := NpcFilePath("none", opt); got != d("none") {
		t.Errorf("neither source: %q", got)
	}
	if got := NpcFilePath("upper", opt); got != d("upper") {
		t.Errorf("letter case: %q", got)
	}

	nt, _, err := LoadNpcByName("OnlyMod", opt)
	if err != nil || nt.Name() != "onlymod" || nt.Key() != "OnlyMod" {
		t.Errorf("LoadNpcByName mod: %v %v", nt, err)
	}
	nt, _, err = LoadNpcByName("Both Names", opt)
	if err != nil || nt.Name() != "data" {
		t.Errorf("LoadNpcByName data: %v %v", nt, err)
	}
	_, w, err := LoadNpcByName("none", opt)
	if err == nil || len(w) != 2 || w[0].Msg != "[Warning - Npc::loadFromXml] Cannot load npc file ("+d("none")+")." {
		t.Errorf("LoadNpcByName with a missing NPC: %v %q", err, npcMsgs(w))
	}

	if got := NpcFilePath("zz", NpcOptions{}); got != "data/npc/zz.xml" {
		t.Errorf("default: %q", got)
	}
	if o := DefaultNpcOptions(); o.DataDir != "data/" || o.ModsDir != "mods/" {
		t.Errorf("DefaultNpcOptions %+v", o)
	}
}
