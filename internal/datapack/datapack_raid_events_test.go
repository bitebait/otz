// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"reflect"
	"strings"
	"testing"
)

func raidLoadEvents(t *testing.T, body string, opt RaidOptions, extra map[string]string) ([]RaidEvent, []Warning, string, *Raids) {
	t.Helper()
	files := map[string]string{
		"raids.xml": `<raids><raid name="T" interval2="1" file="r.xml" margin="0"/></raids>`,
		"r.xml":     "<raid>" + body + "</raid>",
	}
	for k, v := range extra {
		files[k] = v
	}
	p, prefix := raidTree(t, files)
	rs, w, err := LoadRaidsWith(p, opt)
	if err != nil {
		t.Fatal(err)
	}
	if rs.Len() != 1 {
		t.Fatalf("Len = %d", rs.Len())
	}
	return rs.At(0).Events(), w, prefix, rs
}

type raidNames map[string]int32

func (m raidNames) IDByName(name string) int32 {
	if id, ok := m[strings.ToLower(name)]; ok {
		return id
	}
	return -1
}

func TestRaidEventsOK(t *testing.T) {
	b := RaidEventBase{Delay: 100}
	pos := func(x, y, z uint16) position.Position { return position.Position{X: x, Y: y, Z: z} }
	names := raidNames{"sword": 2376, "dragon ham": 2672}
	cases := []struct {
		name string
		xml  string
		want RaidEvent
		warn []string
	}{
		{"announce warning", `<announce message="Olá" type="warning" delay="1500"/>`,
			RaidAnnounceEvent{RaidEventBase{1500, false}, "Ol\xe1", enums.MSG_STATUS_WARNING}, nil},
		{"announce event", `<announce message="m" type="EVENT"/>`, RaidAnnounceEvent{b, "m", enums.MSG_EVENT_ADVANCE}, nil},
		{"announce default", `<announce message="m" type="Default"/>`, RaidAnnounceEvent{b, "m", enums.MSG_EVENT_DEFAULT}, nil},
		{"announce description", `<announce message="m" type="description"/>`, RaidAnnounceEvent{b, "m", enums.MSG_INFO_DESCR}, nil},
		{"announce status", `<announce message="m" type="status"/>`, RaidAnnounceEvent{b, "m", enums.MSG_STATUS_SMALL}, nil},
		{"announce blue", `<announce message="m" type="blue"/>`, RaidAnnounceEvent{b, "m", enums.MSG_STATUS_CONSOLE_BLUE}, nil},
		{"announce red", `<announce message="" type="red"/>`, RaidAnnounceEvent{b, "", enums.MSG_STATUS_CONSOLE_RED}, nil},
		{"announce unknown type", `<announce message="m" type="loud"/>`, RaidAnnounceEvent{b, "m", enums.MSG_EVENT_ADVANCE},
			[]string{"[Notice - AnnounceEvent::configureRaidEvent] Unknown type tag for announce event, using default: 22"}},
		{"announce no type", `<announce message="m"/>`, RaidAnnounceEvent{b, "m", enums.MSG_EVENT_ADVANCE},
			[]string{"[Notice - AnnounceEvent::configureRaidEvent] Missing type tag for announce event. Using default: 22"}},

		{"effect id pos", `<effect delay="500" id="7" pos="10;20;30"/>`, RaidEffectEvent{RaidEventBase{500, false}, 7, pos(10, 20, 30)}, nil},
		{"effect name xyz", `<effect name="BigClouds" x="1" y="2" z="3"/>`, RaidEffectEvent{b, 0x28, pos(1, 2, 3)}, nil},
		{"effect unknown name", `<effect name="nothing" pos="1;2;3;4"/>`, RaidEffectEvent{b, enums.MAGIC_EFFECT_UNKNOWN, pos(1, 2, 3)}, nil},
		{"effect id wins over name", `<effect id="3" name="poff" x="1" y="2" z="3"/>`, RaidEffectEvent{b, 3, pos(1, 2, 3)}, nil},
		{"effect pos wins over xyz", `<effect id="1" pos=" 1 ; 2 ;3" x="9" y="9" z="9"/>`, RaidEffectEvent{b, 1, pos(1, 2, 3)}, nil},
		{"effect pos wraps 16 bits", `<effect id="1" pos="70000;-1;65536"/>`, RaidEffectEvent{b, 1, pos(4464, 65535, 0)}, nil},
		{"effect pos garbage", `<effect id="1" pos="a;b;c"/>`, RaidEffectEvent{b, 1, pos(0, 0, 0)}, nil},
		{"effect id garbage", `<effect id="zz" pos="1;2;3"/>`, RaidEffectEvent{b, 0, pos(1, 2, 3)}, nil},

		{"itemspawn id", `<itemspawn id="2464" chance="50" subType="3" x="1" y="2" z="3"/>`,
			RaidItemSpawnEvent{b, 2464, "", true, 3, 50, pos(1, 2, 3)}, nil},
		{"itemspawn defaults", `<itemspawn id="2464" pos="4;5;6"/>`,
			RaidItemSpawnEvent{b, 2464, "", true, -1, RaidMaxItemChance, pos(4, 5, 6)}, nil},
		{"itemspawn id as int16", `<itemspawn id="40000" chance="-1" pos="4;5;6"/>`,
			RaidItemSpawnEvent{b, -25536, "", true, -1, 4294967295, pos(4, 5, 6)}, nil},
		{"itemspawn name found", `<itemspawn name="Sword" pos="4;5;6"/>`,
			RaidItemSpawnEvent{b, 2376, "Sword", true, -1, RaidMaxItemChance, pos(4, 5, 6)}, nil},
		{"itemspawn name not found", `<itemspawn name="zzz" pos="4;5;6"/>`,
			RaidItemSpawnEvent{b, -1, "zzz", true, -1, RaidMaxItemChance, pos(4, 5, 6)}, nil},

		{"singlespawn xyz", `<singlespawn name="Rat" x="95" y="117" z="7"/>`, RaidSingleSpawnEvent{b, "Rat", pos(95, 117, 7)}, nil},
		{"singlespawn pos", `<singlespawn name="Cave Rat" pos="1;2;3"/>`, RaidSingleSpawnEvent{b, "Cave Rat", pos(1, 2, 3)}, nil},

		{"areaspawn radius centerPosition", `<areaspawn radius="5" centerPosition="100;200;7"><monster name="Rat" min="1" max="3"/></areaspawn>`,
			RaidAreaSpawnEvent{b, pos(95, 195, 7), pos(105, 205, 7), []RaidMonsterSpawn{{"Rat", 1, 3}}}, nil},
		{"areaspawn radius centerpos", `<areaspawn radius="2" centerpos="10;10;8"/>`,
			RaidAreaSpawnEvent{b, pos(8, 8, 8), pos(12, 12, 8), nil}, nil},
		{"areaspawn center pos wins over xyz", `<areaspawn radius="1" centerpos="10;10;5" centerx="99" centery="99" centerz="99"/>`,
			RaidAreaSpawnEvent{b, pos(9, 9, 5), pos(11, 11, 5), nil}, nil},
		{"areaspawn radius centerxyz", `<areaspawn radius="10" centerx="5" centery="65530" centerz="9"/>`,
			RaidAreaSpawnEvent{b, pos(65531, 65520, 9), pos(15, 4, 9), nil}, nil},
		{"areaspawn radius negative", `<areaspawn radius="-3" centerx="10" centery="10" centerz="7"/>`,
			RaidAreaSpawnEvent{b, pos(13, 13, 7), pos(7, 7, 7), nil}, nil},
		{"areaspawn from/to pos", `<areaspawn fromPosition="1;2;3" toPosition="4;5;6"><monster name="A" amount="2"/><monster name="B" minamount="1" maxamount="4"/><monster name="C" min="0" max="3"/></areaspawn>`,
			RaidAreaSpawnEvent{b, pos(1, 2, 3), pos(4, 5, 6), []RaidMonsterSpawn{{"A", 2, 2}, {"B", 1, 4}, {"C", 0, 3}}}, nil},
		{"areaspawn from/to short", `<areaspawn frompos="1;2;3" topos="4;5;6"><monster name="A" min="2" amount="9"/></areaspawn>`,
			RaidAreaSpawnEvent{b, pos(1, 2, 3), pos(4, 5, 6), []RaidMonsterSpawn{{"A", 2, 0}}}, nil},
		{"areaspawn from/to xyz", `<areaspawn fromx="1" fromy="2" fromz="3" tox="4" toy="5" toz="6"/>`,
			RaidAreaSpawnEvent{b, pos(1, 2, 3), pos(4, 5, 6), nil}, nil},
		{"areaspawn mixed", `<areaspawn fromx="1" fromy="2" fromz="3" topos="4;5;6"><!-- c --><monster name="A" min="-1" max="2"/><other/></areaspawn>`,
			RaidAreaSpawnEvent{b, pos(1, 2, 3), pos(4, 5, 6), []RaidMonsterSpawn{{"A", 4294967295, 2}}}, nil},

		{"script buffer", "<script>\r\n  \n  _result = true\n</script>", RaidScriptEvent{RaidEventBase: b, Buffer: "\n  _result = true\n"}, nil},
		{"script delay", `<script delay="900">print(1)</script>`, RaidScriptEvent{RaidEventBase: RaidEventBase{900, false}, Buffer: "print(1)"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			evs, w, _, _ := raidLoadEvents(t, c.xml, RaidOptions{Items: names}, map[string]string{"lib/raids.lua": ""})
			var ws []string
			for _, x := range w {
				ws = append(ws, x.Msg)
			}
			if !reflect.DeepEqual(ws, c.warn) {
				t.Errorf("warnings %q, want %q", ws, c.warn)
			}
			if len(evs) != 1 || !reflect.DeepEqual(evs[0], c.want) {
				t.Errorf("got  %#v\nwant %#v", evs, c.want)
			}
		})
	}
}

func TestRaidItemSpawnWithoutResolver(t *testing.T) {
	evs, w, _, _ := raidLoadEvents(t, `<itemspawn name="Dragon Ham" pos="1;2;3"/><itemspawn id="5" x="1" y="2" z="3"/>`, RaidOptions{}, nil)
	raidCheckWarnings(t, w)
	if len(evs) != 2 {
		t.Fatal(len(evs))
	}
	a, b := evs[0].(RaidItemSpawnEvent), evs[1].(RaidItemSpawnEvent)
	if a.ItemResolved || a.ItemID != 0 || a.ItemName != "Dragon Ham" || !b.ItemResolved || b.ItemID != 5 {
		t.Fatalf("%+v %+v", a, b)
	}
	r := a.ResolveItemID(raidNames{"dragon ham": 2672})
	if !r.ItemResolved || r.ItemID != 2672 || a.ItemResolved {
		t.Errorf("ResolveItemID: %+v (original %+v)", r, a)
	}
	if b.ResolveItemID(raidNames{}) != b {
		t.Error("An already resolved event should stay unchanged")
	}
}

func TestRaidEventErrors(t *testing.T) {
	prefixA := "[Error - AnnounceEvent::configureRaidEvent] "
	cases := []struct {
		name, elem, xml string
		want            []string
	}{
		{"announce no message", "announce", `<announce type="blue"/>`, []string{prefixA + "Message tag missing for announce event."}},

		{"effect no id/name", "effect", `<effect pos="1;2;3"/>`, []string{"[Error - EffectEvent::configureRaidEvent] id (or name) tag missing for effect event."}},
		{"effect no x", "effect", `<effect id="1" y="1" z="1"/>`, []string{"[Error - EffectEvent::configureRaidEvent] x tag missing for effect event."}},
		{"effect no y", "effect", `<effect id="1" x="1" z="1"/>`, []string{"[Error - EffectEvent::configureRaidEvent] y tag missing for effect event."}},
		{"effect no z", "effect", `<effect id="1" x="1" y="1"/>`, []string{"[Error - EffectEvent::configureRaidEvent] z tag missing for effect event."}},
		{"effect short pos", "effect", `<effect id="1" pos="1;2" x="1" y="1" z="1"/>`, []string{"[Error - EffectEvent::configureRaidEvent] Malformed pos tag for effect event."}},
		{"effect empty pos", "effect", `<effect id="1" pos=""/>`, []string{"[Error - EffectEvent::configureRaidEvent] Malformed pos tag for effect event."}},

		{"itemspawn no id/name", "itemspawn", `<itemspawn pos="1;2;3"/>`, []string{"[Error - ItemSpawnEvent::configureRaidEvent] id (or name) tag missing for itemspawn event."}},
		{"itemspawn no x", "itemspawn", `<itemspawn id="1"/>`, []string{"[Error - ItemSpawnEvent::configureRaidEvent] x tag missing for itemspawn event."}},
		{"itemspawn no y", "itemspawn", `<itemspawn id="1" x="1"/>`, []string{"[Error - ItemSpawnEvent::configureRaidEvent] y tag missing for itemspawn event."}},
		{"itemspawn no z", "itemspawn", `<itemspawn id="1" x="1" y="1"/>`, []string{"[Error - ItemSpawnEvent::configureRaidEvent] z tag missing for itemspawn event."}},
		{"itemspawn short pos", "itemspawn", `<itemspawn id="1" pos="1;2"/>`, []string{"[Error - ItemSpawnEvent::configureRaidEvent] Malformed pos tag for itemspawn event."}},

		{"singlespawn no name", "singlespawn", `<singlespawn x="1" y="1" z="1"/>`, []string{"[Error - SingleSpawnEvent::configureRaidEvent] name tag missing for singlespawn event."}},
		{"singlespawn no x", "singlespawn", `<singlespawn name="A"/>`, []string{"[Error - SingleSpawnEvent::configureRaidEvent] x tag missing for singlespawn event."}},
		{"singlespawn no y", "singlespawn", `<singlespawn name="A" x="1"/>`, []string{"[Error - SingleSpawnEvent::configureRaidEvent] y tag missing for singlespawn event."}},
		{"singlespawn no z", "singlespawn", `<singlespawn name="A" x="1" y="1"/>`, []string{"[Error - SingleSpawnEvent::configureRaidEvent] z tag missing for singlespawn event."}},
		{"singlespawn short pos", "singlespawn", `<singlespawn name="A" pos="1"/>`, []string{"[Error - SingleSpawnEvent::configureRaidEvent] Malformed pos tag for singlespawn event."}},

		{"area center malformed", "areaspawn", `<areaspawn radius="1" centerPosition="1;2"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] Malformed centerPosition tag for areaspawn event."}},
		{"area centerpos malformed", "areaspawn", `<areaspawn radius="1" centerpos="1;2"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] Malformed centerPosition tag for areaspawn event."}},
		{"area no centerx", "areaspawn", `<areaspawn radius="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] centerx tag missing for areaspawn event."}},
		{"area no centery", "areaspawn", `<areaspawn radius="1" centerx="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] centery tag missing for areaspawn event."}},
		{"area no centerz", "areaspawn", `<areaspawn radius="1" centerx="1" centery="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] centerz tag missing for areaspawn event."}},
		{"area from malformed", "areaspawn", `<areaspawn fromPosition="1;2" tox="1" toy="1" toz="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] Malformed fromPosition tag for areaspawn event."}},
		{"area no fromx", "areaspawn", `<areaspawn/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] fromx tag missing for areaspawn event."}},
		{"area no fromy", "areaspawn", `<areaspawn fromx="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] fromy tag missing for areaspawn event."}},
		{"area no fromz", "areaspawn", `<areaspawn fromx="1" fromy="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] fromz tag missing for areaspawn event."}},
		{"area to malformed", "areaspawn", `<areaspawn frompos="1;2;3" toPosition="1;2"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] Malformed toPosition tag for areaspawn event."}},
		{"area no tox", "areaspawn", `<areaspawn frompos="1;2;3"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] tox tag missing for areaspawn event."}},
		{"area no toy", "areaspawn", `<areaspawn frompos="1;2;3" tox="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] toy tag missing for areaspawn event."}},
		{"area no toz", "areaspawn", `<areaspawn frompos="1;2;3" tox="1" toy="1"/>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] toz tag missing for areaspawn event."}},
		{"area monster no name", "areaspawn", `<areaspawn frompos="1;2;3" topos="1;2;3"><monster amount="1"/></areaspawn>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] name tag missing for monster node."}},
		{"area monster no amount", "areaspawn", `<areaspawn frompos="1;2;3" topos="1;2;3"><monster name="A"/></areaspawn>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] amount tag missing for monster node."}},
		{"area monster zero min/max needs amount", "areaspawn", `<areaspawn frompos="1;2;3" topos="1;2;3"><monster name="A" min="0" max="0"/></areaspawn>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] amount tag missing for monster node."}},
		{"area second monster fails", "areaspawn", `<areaspawn frompos="1;2;3" topos="1;2;3"><monster name="A" amount="1"/><monster name="B"/></areaspawn>`, []string{"[Error - AreaSpawnEvent::configureRaidEvent] amount tag missing for monster node."}},

		{"script empty", "script", `<script>  </script>`, []string{
			"[Warning - ScriptEvent::configureRaidEvent] Cannot load raids/lib/",
			"[Error - ScriptEvent::configureRaidEvent] Cannot load raid script buffer."}},
		{"script no content", "script", `<script/>`, []string{
			"[Warning - ScriptEvent::configureRaidEvent] Cannot load raids/lib/",
			"[Error - ScriptEvent::configureRaidEvent] Cannot load raid script buffer."}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			evs, w, prefix, _ := raidLoadEvents(t, c.xml, RaidOptions{}, nil)
			want := append(append([]string(nil), c.want...),
				"[Error - Raid::loadFromXml] Could not configure raid in file: "+prefix+"r.xml, eventNode: "+c.elem)
			raidCheckWarnings(t, w, want...)
			if len(evs) != 0 {
				t.Errorf("event should have been discarded: %#v", evs)
			}
		})
	}
}

func TestRaidEventErrorKeepsNeighbors(t *testing.T) {
	evs, w, prefix, _ := raidLoadEvents(t,
		`<announce message="b" type="blue" delay="300"/><singlespawn name="A"/><announce message="a" type="red" delay="200"/>`, RaidOptions{}, nil)
	raidCheckWarnings(t, w,
		"[Error - SingleSpawnEvent::configureRaidEvent] x tag missing for singlespawn event.",
		"[Error - Raid::loadFromXml] Could not configure raid in file: "+prefix+"r.xml, eventNode: singlespawn")
	if len(evs) != 2 || evs[0].(RaidAnnounceEvent).Message != "a" || evs[1].(RaidAnnounceEvent).Message != "b" {
		t.Errorf("%#v", evs)
	}
}

func TestRaidScriptEvent(t *testing.T) {
	files := map[string]string{
		"lib/raids.lua":      "",
		"lib/b.lua":          "x = 1",
		"lib/A.lua":          "y = 2",
		"lib/notes.txt":      "ignored",
		"lib/lua":            "no extension",
		"lib/.lua":           "filename is only four bytes",
		"lib/dir.lua/in.lua": "nested file",
		"scripts/ok.lua":     "function onRaid() return true end",
		"scripts/dir.lua/x":  "x",
	}

	evs, w, prefix, rs := raidLoadEvents(t, `<script>doBroadcastMessage("x")</script>`, RaidOptions{}, files)
	raidCheckWarnings(t, w)
	if len(evs) != 1 || evs[0].(RaidScriptEvent).Buffer != `doBroadcastMessage("x")` {
		t.Fatalf("%#v", evs)
	}
	wantLib := []string{prefix + "lib/A.lua", prefix + "lib/b.lua", prefix + "lib/raids.lua"}
	if got := rs.ScriptLibFiles(); !reflect.DeepEqual(got, wantLib) {
		t.Errorf("ScriptLibFiles = %v, want %v", got, wantLib)
	}
	if rs.ScriptsDir() != prefix+"scripts/" {
		t.Errorf("ScriptsDir = %q", rs.ScriptsDir())
	}

	evs, w, prefix, rs = raidLoadEvents(t, `<script file="ok.lua"/>`, RaidOptions{}, files)
	raidCheckWarnings(t, w)
	if len(evs) != 1 || evs[0] != (RaidScriptEvent{RaidEventBase: RaidEventBase{Delay: RaidMinTicks}, File: prefix + "scripts/ok.lua"}) ||
		len(rs.ScriptLibFiles()) != 3 {
		t.Errorf("events=%v lib=%v", evs, rs.ScriptLibFiles())
	}

	for _, tc := range []struct {
		name      string
		file      string
		allowRead bool
	}{
		{name: "missing file", file: "nope.lua"},
		{name: "directory", file: "dir.lua", allowRead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events, warnings, prefix, _ := raidLoadEvents(t, `<script file="`+tc.file+`"/>`, RaidOptions{}, files)
			if len(events) != 0 || len(warnings) != 5 {
				t.Fatalf("events=%v warnings=%v", events, warnings)
			}
			path := prefix + "scripts/" + tc.file
			msg := warnings[2].Msg
			op, reason, found := strings.Cut(msg, " "+path+": ")
			if !found || reason == "" || (op != "cannot open" && !(tc.allowRead && op == "cannot read")) {
				t.Fatalf("expected a filesystem error for %q, got %q", path, msg)
			}
			raidCheckWarnings(t, warnings,
				"[Error - LuaInterface::loadFile] "+msg,
				"[Warning - Event::loadScript] Cannot load script ("+path+")",
				msg,
				"[Error - ScriptEvent::configureRaidEvent] Cannot load raid script file ("+tc.file+").",
				"[Error - Raid::loadFromXml] Could not configure raid in file: "+prefix+"r.xml, eventNode: script")
		})
	}

	evs, w, prefix, _ = raidLoadEvents(t, `<script file="ok.lua">x</script>`, RaidOptions{}, files)
	if len(evs) != 1 || len(w) != 0 ||
		evs[0] != (RaidScriptEvent{RaidEventBase: RaidEventBase{Delay: RaidMinTicks}, File: prefix + "scripts/ok.lua"}) {
		t.Errorf("events=%v warnings=%v", evs, w)
	}
}

func TestRaidMixedFileCounts(t *testing.T) {
	body := `
	<announce message="a" type="blue" delay="1000"/>
	<announce message="b" delay="2000"/>
	<effect id="1" pos="1;2;3" delay="3000"/>
	<itemspawn id="2" pos="1;2;3" delay="4000"/>
	<singlespawn name="s" pos="1;2;3" delay="5000"/>
	<areaspawn radius="1" centerpos="1;2;3" delay="6000"><monster name="m" amount="1"/></areaspawn>
	<script delay="7000">return true</script>
	<announce delay="8000"/>
	<foo/>
`
	evs, w, prefix, _ := raidLoadEvents(t, body, RaidOptions{}, map[string]string{"lib/raids.lua": ""})
	raidCheckWarnings(t, w,
		"[Notice - AnnounceEvent::configureRaidEvent] Missing type tag for announce event. Using default: 22",
		"[Error - AnnounceEvent::configureRaidEvent] Message tag missing for announce event.",
		"[Error - Raid::loadFromXml] Could not configure raid in file: "+prefix+"r.xml, eventNode: announce")
	_, by := raidXMLCount(t, prefix+"r.xml")
	if by["announce"] != 3 || by["foo"] != 1 {
		t.Fatalf("encoding/xml: %v", by)
	}
	k := raidKinds(evs)
	if k["announce"] != 2 || k["effect"] != 1 || k["itemspawn"] != 1 || k["singlespawn"] != 1 || k["areaspawn"] != 1 || k["script"] != 1 || len(evs) != 7 {
		t.Errorf("types: %v", k)
	}
	for i, e := range evs {
		if e.Base().Delay != uint32(1000*(i+1)) {
			t.Errorf("event %d: delay %d", i, e.Base().Delay)
		}
	}
}

func TestRaidImmutable(t *testing.T) {
	_, _, _, rs := raidLoadEvents(t, `<areaspawn fromx="1" fromy="2" fromz="3" tox="4" toy="5" toz="6"><monster name="A" amount="2"/></areaspawn><announce message="a" type="blue" delay="200"/>`, RaidOptions{}, nil)
	r := rs.At(0)
	evs := r.Events()
	evs[1] = nil
	evs[0].(RaidAreaSpawnEvent).Monsters()[0].Name = "X"
	list := rs.All()
	list[0] = nil
	if rs.At(0) == nil || r.Events()[1] == nil || r.Events()[0].(RaidAreaSpawnEvent).Monsters()[0].Name != "A" {
		t.Error("Loaded value was modified")
	}
}

func TestRaidFileXMLError(t *testing.T) {
	p, prefix := raidTree(t, map[string]string{
		"raids.xml": `<raids><raid name="A" interval2="1" file="a.xml" margin="0"/><raid name="B" interval2="1" file="b.xml" margin="0"/></raids>`,
		"a.xml":     `<raid><announce></raid>`,
		"b.xml":     raidOneEvent,
	})
	rs, w, err := LoadRaids(p)
	if err != nil {
		t.Fatal(err)
	}
	raidCheckWarnings(t, w,
		"[Error - Raid::loadFromXml] Could not load raid file ("+prefix+"a.xml).", "*",
		"[Fatal - Raids::parseRaidNode] failed to load raid A")
	if rs.Len() != 1 || rs.At(0).Name() != "B" {
		t.Errorf("Len=%d", rs.Len())
	}
}

type raidSortElem struct {
	key uint32
	id  int
}

var raidSortGolden = []struct {
	heap bool
	n, m int
	seed uint32
	want []int
}{
	{false, 17, 3, 1, []int{8, 16, 13, 12, 9, 7, 6, 2, 4, 10, 3, 1, 5, 0, 11, 14, 15}},
	{false, 20, 2, 7, []int{1, 19, 18, 17, 15, 13, 12, 7, 6, 3, 2, 0, 8, 9, 10, 11, 5, 14, 4, 16}},
	{false, 33, 4, 42, []int{4, 23, 21, 7, 10, 15, 13, 1, 30, 29, 27, 20, 16, 14, 9, 0, 2, 3, 8, 6, 5, 11, 31, 24, 22, 12, 25, 26, 19, 28, 18, 17, 32}},
	{false, 40, 1, 5, []int{30, 21, 22, 23, 24, 25, 26, 27, 28, 29, 20, 31, 32, 33, 34, 35, 36, 37, 38, 39, 10, 1, 2, 3, 4, 5, 6, 7, 8, 9, 0, 11, 12, 13, 14, 15, 16, 17, 18, 19}},
	{false, 64, 5, 99, []int{59, 49, 18, 17, 22, 58, 12, 11, 9, 26, 28, 34, 43, 3, 30, 44, 25, 32, 50, 23, 53, 55, 38, 40, 60, 61, 2, 47, 41, 46, 35, 33, 45, 31, 27, 20, 56, 15, 14, 8, 7, 62, 0, 51, 52, 63, 1, 5, 36, 29, 21, 42, 19, 4, 6, 10, 13, 57, 16, 54, 24, 37, 48, 39}},
	{false, 100, 10, 12345, []int{65, 96, 55, 73, 57, 8, 74, 58, 86, 31, 85, 24, 22, 20, 18, 28, 49, 76, 33, 9, 6, 92, 47, 35, 26, 40, 43, 17, 80, 90, 10, 7, 45, 62, 16, 30, 48, 36, 37, 51, 41, 67, 60, 50, 91, 94, 99, 27, 29, 34, 46, 21, 14, 82, 64, 88, 59, 52, 42, 5, 97, 19, 77, 79, 70, 23, 25, 93, 38, 32, 2, 81, 13, 4, 44, 54, 68, 75, 63, 87, 1, 0, 3, 56, 89, 12, 83, 66, 69, 72, 15, 84, 61, 11, 71, 53, 78, 95, 39, 98}},
	{false, 100, 1000, 3, []int{30, 50, 25, 70, 92, 17, 75, 44, 1, 53, 93, 58, 99, 20, 78, 33, 28, 6, 72, 87, 39, 95, 69, 9, 18, 88, 45, 86, 71, 43, 82, 84, 76, 90, 3, 21, 29, 22, 73, 2, 47, 67, 80, 8, 31, 10, 57, 36, 46, 51, 16, 60, 63, 7, 52, 65, 77, 68, 41, 42, 19, 55, 4, 49, 97, 13, 91, 89, 24, 34, 61, 40, 66, 38, 14, 35, 0, 98, 23, 94, 81, 27, 59, 5, 54, 83, 56, 62, 15, 74, 26, 64, 37, 85, 12, 48, 79, 32, 96, 11}},
	{false, 25, 25, 8, []int{24, 18, 8, 10, 13, 21, 11, 17, 6, 16, 5, 22, 0, 15, 12, 14, 9, 1, 19, 4, 7, 2, 20, 3, 23}},
	{true, 12, 3, 11, []int{8, 7, 1, 0, 2, 9, 11, 6, 3, 4, 10, 5}},
	{true, 30, 4, 21, []int{2, 19, 0, 20, 7, 3, 12, 8, 10, 4, 6, 13, 29, 15, 17, 18, 9, 1, 21, 5, 25, 26, 28, 14, 16, 22, 23, 11, 24, 27}},
	{true, 31, 6, 77, []int{15, 10, 27, 11, 25, 3, 29, 13, 6, 2, 4, 28, 14, 1, 18, 19, 9, 22, 30, 8, 17, 21, 0, 26, 20, 23, 12, 7, 16, 5, 24}},
	{true, 5, 2, 9, []int{0, 4, 1, 3, 2}},
	{false, 16, 2, 4, []int{1, 5, 6, 8, 0, 2, 3, 4, 7, 9, 10, 11, 12, 13, 14, 15}},
	{false, 10, 2, 6, []int{0, 2, 3, 4, 9, 1, 5, 6, 7, 8}},
}

func TestRaidStdSortGolden(t *testing.T) {
	for _, g := range raidSortGolden {
		st := g.seed
		next := func() uint32 { st = (st*1103515245 + 12345) & 0x7fffffff; return st >> 16 }
		v := make([]raidSortElem, g.n)
		for i := range v {
			v[i] = raidSortElem{next() % uint32(g.m), i}
		}
		less := func(a, b raidSortElem) bool { return a.key < b.key }
		if g.heap {
			raidHeapSort(v, less)
		} else {
			raidStdSort(v, less)
		}
		got := make([]int, len(v))
		for i := range v {
			got[i] = v[i].id
		}
		if !reflect.DeepEqual(got, g.want) {
			t.Errorf("heap=%v n=%d m=%d seed=%d:\n got %v\nwant %v", g.heap, g.n, g.m, g.seed, got, g.want)
		}
	}
}

func TestRaidStdSortSmallIsStable(t *testing.T) {
	raidStdSort([]int(nil), func(a, b int) bool { return a < b })
	for n := 1; n <= 16; n++ {
		v := make([]raidSortElem, n)
		for i := range v {
			v[i] = raidSortElem{uint32((i * 7) % 3), i}
		}
		raidStdSort(v, func(a, b raidSortElem) bool { return a.key < b.key })
		for i := 1; i < n; i++ {
			a, b := v[i-1], v[i]
			if a.key > b.key || (a.key == b.key && a.id > b.id) {
				t.Fatalf("n=%d: unstable at %d: %v", n, i, v)
			}
		}
	}
}

func TestRaidItemSpawn_UnknownNameOnEmptyCatalog(t *testing.T) {
	evs, w, _, _ := raidLoadEvents(t, `<itemspawn name="unknown" pos="100;100;7" delay="100"/>`, RaidOptions{Items: &items.Catalog{}}, nil)
	want := RaidItemSpawnEvent{RaidEventBase{100, false}, -1, "unknown", true, -1, RaidMaxItemChance, position.Position{X: 100, Y: 100, Z: 7}}
	if len(w) != 0 || len(evs) != 1 || !reflect.DeepEqual(evs[0], want) {
		t.Errorf("warnings %v\ngot  %#v\nwant %#v", w, evs, want)
	}
}
