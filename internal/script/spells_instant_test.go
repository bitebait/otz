// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func FuzzSpellSpeech(f *testing.F) {
	f.Add(byte(' '), "")
	f.Add(byte(' '), "  a\r\nb\x00c  ")
	f.Add(byte(' '), "a\"b")
	f.Add(byte('\r'), "a")
	f.Add(byte('\n'), "b")
	f.Add(byte(0), "c")
	f.Add(byte('"'), "d")

	f.Fuzz(func(t *testing.T, separator byte, param string) {
		host := &fakeHost{}
		deps := &Deps{Spell: host, Monster: host}
		p := newFakePlayer(0x10000001, "Tester", testPos)
		short := newInstantSpell(deps, nil)
		short.words, short.function, short.hasParam = "exura", "searchplayer", true
		long := newInstantSpell(deps, nil)
		long.words, long.function, long.hasParam = "exura sio", "searchplayer", true
		spells := Spells{
			baseEvents: baseEvents{deps: deps},
			instants:   map[string]*InstantSpell{short.words: short, long.words: long},
		}
		words := "ExUrA SiO" + string([]byte{separator}) + `"` + param

		matched := spells.getInstantSpell(words)
		result := spells.onPlayerSay(p, "  "+words+"  ")
		if separator != ' ' {
			if matched != nil || result != enums.RET_NOTPOSSIBLE || len(host.spellCalls) != 0 {
				t.Fatalf("invalid separator %q selected or cast a spell: matched=%v, result=%v", separator, matched != nil, result)
			}
			return
		}
		if matched != long || result != enums.RET_NOERROR {
			t.Fatalf("expected the longest spell to cast: matched=%v, result=%v", matched == long, result)
		}
		want, _, _ := strings.Cut(param, `"`)
		want = strings.Trim(want, " ")
		if host.nativeParam != want {
			t.Errorf("spell parameter = %q, want %q", host.nativeParam, want)
		}
		if want := strings.Trim(words, " "); len(host.spoken) != 1 || host.spoken[0].text != want {
			t.Errorf("spell speech = %+v, want %q", host.spoken, want)
		}
	})
}

func TestSpellOnPlayerSay(t *testing.T) {
	w := newTestWorld(t)
	w.loadXML(t, `<spells>
	<instant name="Light Healing" words="exura" lvl="8" mana="20" casterTargetOrDirection="1" event="buffer"><![CDATA[ return true ]]></instant>
	<instant name="Heal Friend" words="exura sio" lvl="18" mana="140" params="1" event="buffer"><![CDATA[ return true ]]></instant>
</spells>`, w.m.Spells.clear, func(n *tools.XMLNode) { w.m.Spells.ParseEventNode(n, "", false) })
	w.log.Reset()

	cases := []struct {
		words string
		want  enums.ReturnValue
		logs  bool
	}{
		{"hello", enums.RET_NOTPOSSIBLE, false},
		{"exura", enums.RET_NOERROR, false},
		{"  EXURA  ", enums.RET_NOERROR, false},
		{"exura vita", enums.RET_NOTPOSSIBLE, false},
		{"exura sio", enums.RET_NOERROR, false},
		{`exura sio "Bob"`, enums.RET_NOERROR, false},
		{"exura sio Bob Smith", enums.RET_NOTPOSSIBLE, false},
		{"exurax", enums.RET_NOTPOSSIBLE, false},
		{"", enums.RET_NOTPOSSIBLE, false},
	}
	for _, c := range cases {
		w.log.Reset()
		got := w.hooks.OnSpellSay(nil, c.words)
		if got != c.want || (w.log.Len() != 0) != c.logs {
			t.Errorf("%q → %v, log=%q; want %v, log=%v", c.words, got, w.log.String(), c.want, c.logs)
		}
	}
	if w.m.Spells.getInstantSpell("exura sio \"Bob\"").words != "exura sio" || w.m.Spells.getInstantSpell("exura vita") != nil ||
		w.m.Spells.getInstantSpell("exura").words != "exura" {
		t.Error("getInstantSpell picked the wrong spell")
	}
}

func TestGetInstantSpellMatchesFullScan(t *testing.T) {
	spells := Spells{instants: make(map[string]*InstantSpell)}
	for _, words := range []string{"e", "E", "ex", "exura", "exura gran", "exura vita", "Exura Vita", "exura sio", "a\xc9", "a\xe9", "\xc9cho", "\xe9cho"} {
		spell := newInstantSpell(nil, nil)
		spell.words, spell.hasParam = words, words == "exura sio" || words == "exura"
		spells.instants[words] = spell
	}
	keys := slices.Sorted(maps.Keys(spells.instants))
	for _, tc := range []struct {
		name, words string
	}{
		{"empty speech", ""},
		{"ordinary speech", "hello there"},
		{"speech sharing a first byte", "everyone ready?"},
		{"single byte case tie", "e"},
		{"single byte with quoted suffix", `e "Bob"`},
		{"two byte incantation", "eX"},
		{"two byte invalid suffix cannot fall back", "ex!"},
		{"short incantation", "exura"},
		{"mixed case", "eXuRa GrAn"},
		{"byte order breaks case ties", "EXURA VITA"},
		{"single word parameter", "Exura Sio Bob"},
		{"quoted parameter", `exura sio "Bob Smith"`},
		{"unquoted multiword parameter", "exura sio Bob Smith"},
		{"invalid separator", "exura sio\tBob"},
		{"invalid longest prefix cannot fall back", "exura vitaX"},
		{"trailing separator", "exura gran "},
		{"quoted suffix on a spell without parameters", `exura gran "Bob"`},
		{"uppercase non-ASCII second byte", "A\xc9"},
		{"lowercase non-ASCII second byte", "A\xe9"},
		{"uppercase non-ASCII byte", "\xc9CHO"},
		{"lowercase non-ASCII byte", "\xe9CHO"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want *InstantSpell
			for _, key := range keys {
				spell := spells.instants[key]
				n := len(spell.words)
				if (want == nil || n > len(want.words)) && len(tc.words) >= n && equalASCIIFold(tc.words[:n], spell.words) {
					want = spell
				}
			}
			if want != nil && len(tc.words) > len(want.words) {
				param := tc.words[len(want.words):]
				if param[0] != ' ' || (len(param) > 1 && (!want.hasParam || strings.Contains(param[1:], " ")) && param[1] != '"') {
					want = nil
				}
			}
			if got := spells.getInstantSpell(tc.words); got != want {
				t.Errorf("spell for %q = %p, want %p", tc.words, got, want)
			}
		})
	}
}

func TestGetInstantSpellAfterReload(t *testing.T) {
	f := newFixture(t)
	spells := NewSpells(f.d)
	t.Cleanup(spells.Close)
	f.write("data/spells/lib/empty.lua", "")
	const spellsXML = "data/spells/spells.xml"
	f.write(spellsXML, `<spells>
		<instant name="Old Spell" words="exura old" event="buffer"><![CDATA[return true]]></instant>
		<instant name="Shared Spell" words="exura" event="buffer"><![CDATA[return true]]></instant>
		<instant name="Empty Words" words="" event="buffer"><![CDATA[return true]]></instant>
	</spells>`)
	if !spells.LoadFromXml() {
		t.Fatalf("load spells: %s", f.log)
	}
	old := spells.getInstantSpell("EXURA")
	if old == nil || spells.getInstantSpell("EXURA OLD") == nil {
		t.Fatal("initial registrations were not found")
	}
	empty := spells.GetInstantSpellByWords("")
	if empty == nil || spells.getInstantSpell("") != empty || spells.getInstantSpell(` "Bob"`) != empty {
		t.Fatal("registered empty incantation did not match")
	}

	f.write(spellsXML, `<spells>
		<instant name="New Spell" words="exura new" event="buffer"><![CDATA[return true]]></instant>
		<instant name="Shared Spell" words="exura" param="1" event="buffer"><![CDATA[return true]]></instant>
	</spells>`)
	if !spells.Reload() {
		t.Fatalf("reload spells: %s", f.log)
	}
	shared, added := spells.GetInstantSpellByWords("exura"), spells.GetInstantSpellByWords("exura new")
	if shared == nil || shared == old || added == nil {
		t.Fatal("reload did not replace the spell registrations")
	}
	for _, tc := range []struct {
		name, words string
		want        *InstantSpell
	}{
		{"removed prefix", "EXURA OLD", shared},
		{"updated parameter rule", "EXURA Bob", shared},
		{"new longest prefix", "EXURA NEW", added},
		{"removed empty words", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := spells.getInstantSpell(tc.words); got != tc.want {
				t.Errorf("spell for %q after reload = %p, want %p", tc.words, got, tc.want)
			}
		})
	}
}

func BenchmarkGetInstantSpell(b *testing.B) {
	spells := Spells{instants: make(map[string]*InstantSpell)}
	for _, prefix := range []string{"exura", "exori", "exevo", "exeta", "utana", "adori"} {
		for n := range 20 {
			words := fmt.Sprintf("%s %02d", prefix, n)
			spell := newInstantSpell(nil, nil)
			spell.words = words
			spells.instants[words] = spell
		}
	}
	spells.instantWords()
	for _, tc := range []struct {
		name, words string
	}{
		{"spell", "EXURA 10"},
		{"ordinary speech", "hello there"},
		{"speech sharing a first byte", "everyone ready?"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				spells.getInstantSpell(tc.words)
			}
		})
	}
}

func TestPositionSpells(t *testing.T) {
	w := newTestWorld(t)
	w.loadSpells(t, `<spells>
		<instant name="Current Position" words="fixture here" mana="10" script="cdata"><![CDATA[
			assert(var.type == 2 and var.pos.x == 100 and var.pos.y == 100 and var.pos.z == 7 and var.pos.stackpos == 0)
			assert(doCombat(cid, nothing, var))
			return true
		]]></instant>
		<instant name="Position in Front" words="fixture front" direction="1" mana="12" script="cdata"><![CDATA[
			assert(var.type == 2 and var.pos.x == 100 and var.pos.y == 99)
			return false
		]]></instant>
		<instant name="Target or Direction" words="fixture target" casterTargetOrDirection="1" mana="1" script="cdata"><![CDATA[
			if var.type == 1 then
				assert(var.number == 0x10000002)
			else
				assert(var.type == 2 and var.pos.x == 100 and var.pos.y == 99)
			end
			gotVariant = var.type
			return true
		]]></instant>
		<instant name="Parameter" words="fixture param" param="1" mana="1" script="cdata"><![CDATA[
			assert(var.type == 4 and var.string == "Target Name")
			return true
		]]>
		</instant>
		<instant name="Target by Name" words="fixture named" needtarget="1" param="1" script="cdata"><![CDATA[
			assert(var.type == 1 and var.number == 0x10000002)
			return true
		]]></instant>
	</spells>`)
	w.assemble(t, `nothing = createCombatObject()`)
	cast := func(words string, want enums.ReturnValue, calls ...string) {
		t.Helper()
		w.host.spellCalls, w.host.combats, w.host.rules = nil, nil, nil
		w.log.Reset()
		if got := w.hooks.OnSpellSay(nil, words); got != want || !slices.Equal(w.host.spellCalls, calls) {
			t.Fatalf("%q: %v, calls %v, log %s", words, got, w.host.spellCalls, w.log.String())
		}
	}
	cast("fixture here", enums.RET_NOERROR, "checkpos", "combat", "post", "say")
	if w.host.rules[0].NeedDirection || w.host.rules[0].Mana != 10 || w.lastCombat(t).variant.Kind != world.VARIANT_POSITION {
		t.Fatalf("position of the player: %+v", w.host.rules[0])
	}
	cast("fixture front", enums.RET_NEEDEXCHANGE, "checkpos")
	if !w.host.rules[0].NeedDirection {
		t.Fatal("direction=1 did not arrive in SpellRules.NeedDirection")
	}
	w.host.refuseSpell = true
	cast("fixture here", enums.RET_NEEDEXCHANGE, "checkpos")
	w.host.refuseSpell = false
	cast("fixture target", enums.RET_NOERROR, "checktarget", "checkpos", "post", "say")
	if w.globalNum(t, "gotVariant") != uint32(variantPosition) || !w.host.rules[1].NeedDirection {
		t.Fatalf("fallback did not point forward: %+v", w.host.rules)
	}
	w.host.targetID = 0x10000002
	cast("fixture target", enums.RET_NOERROR, "checktarget", "post", "say")
	if w.globalNum(t, "gotVariant") != uint32(variantNumber) {
		t.Fatal("result should contain the numeric target")
	}
	cast(`fixture param "Target Name"`, enums.RET_NOERROR, "checkspell", "post", "say")
	cast(`fixture named "Target Name"`, enums.RET_NOERROR, "checktarget", "post", "say")
	if want := (instantTargetCall{"Target Name", true, false}); w.host.instantTarget != want {
		t.Fatalf("parameter of the target = %+v, expected %+v", w.host.instantTarget, want)
	}
}
