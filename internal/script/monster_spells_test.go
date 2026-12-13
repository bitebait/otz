// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
	lua "github.com/yuin/gopher-lua"
)

func TestMonsterSpellWarningsInXMLOrder(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "-- fixture")
	writeFixture(t, root, "spells/scripts/invalid1.lua", "invalid1 = true")
	writeFixture(t, root, "spells/scripts/invalid2.lua", "invalid2 = true")
	writeFixture(t, root, "monster/monsters.xml",
		"<monsters><monster name=\"Probe\" file=\"probe.xml\"/></monsters>")
	writeFixture(t, root, "monster/probe.xml",
		"<monster name=\"Probe\"><health now=\"1\" max=\"1\"/><attacks>"+
			"<attack script=\"invalid1.lua\"/><attack script=\"invalid2.lua\"/>"+
			"</attacks></monster>")
	m, _, log := newMonsterSpellManager(root)
	log.Reset()
	monsters, warnings, err := datapack.LoadMonstersWith(root+"/monster/monsters.xml", nil, datapack.MonsterOptions{
		SpellExists: m.Spells.SpellExists, LoadSpellScript: m.Spells.LoadMonsterSpellScript,
	})
	if err != nil {
		t.Fatal(err)
	}
	probe := monsters.Get("Probe")
	if probe == nil || len(probe.Attacks) != 0 || log.Len() != 0 {
		t.Fatalf("warning outside the loader or invalid spells accepted: %s, %v", log, probe)
	}
	var observed []string
	for _, warning := range warnings {
		if strings.Contains(warning.Msg, "Event::loadScript") || strings.Contains(warning.Msg, "Cannot load spell") {
			observed = append(observed, warning.Msg)
		}
	}
	wantVM := func(file string) string {
		return "[Warning - Event::loadScript] Event onCastSpell not found (" + root + "/spells/scripts/" + file + ")"
	}
	if len(observed) != 4 || observed[0] != wantVM("invalid1.lua") || observed[2] != wantVM("invalid2.lua") ||
		!strings.Contains(observed[1], "Cannot load spell") || !strings.Contains(observed[3], "Cannot load spell") {
		t.Fatalf("warning order: %v", observed)
	}
}

func TestMonsterInstant(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "-- fixture")
	var log bytes.Buffer
	host := newFakeHost(nil)
	d := &Deps{DataDir: root + "/", Stack: luavm.NewEnvStack(&log)}
	setTestPorts(d, host)
	m := NewScriptRuntime(d)
	m.Spells, m.CreatureEvents = NewSpells(d), NewCreatureEvents(d)
	t.Cleanup(m.Spells.Close)
	t.Cleanup(m.CreatureEvents.Close)
	w := &testWorld{m: m, log: &log}
	w.loadSpells(t, `<spells>
		<instant name="Native" words="fixture native" function="levitate"/>
		<instant name="Targeted Native" words="fixture targeted native" needtarget="1" function="levitate"/>
		<instant name="Targeted Script" words="fixture target" needtarget="1" script="cdata"><![CDATA[
			return var.number == 268435457
		]]></instant>
		<instant name="Position Script" words="fixture position" script="cdata"><![CDATA[
			return var.pos.x == 100 and var.pos.y == 100 and var.pos.z == 7
		]]></instant>
		<conjure name="Conjure Fixture" words="fixture conjure" script="cdata"><![CDATA[
			conjureRan = true
			return true
		]]></conjure>
	</spells>`)
	loadNodes(t, w, `<creaturescripts><event type="cast" name="LuaL2" event="buffer"><![CDATA[
		trace = trace .. (target and 'target,' or 'none,')
		_result = not (vetoWithoutTarget and target == nil)
	]]></event></creaturescripts>`, func(node *tools.XMLNode) bool {
		return m.CreatureEvents.ParseEventNode(node, "", false)
	})
	caster := host.add(newFakePlayer(0x40000001, "Caster", testPos))
	caster.RegisterEvent("LuaL2")
	target := host.add(newFakePlayer(0x10000001, "Target", testPos))
	castState := m.CreatureEvents.Interface().State()
	spellState := m.Spells.Interface().State()
	h := NewHooks(m)
	for _, tt := range []struct {
		name, spell, trace string
		target             Creature
		veto, ok           bool
	}{
		{name: "native delegates", spell: "Native", trace: "target,none,", target: target},
		{name: "native without target", spell: "Native", trace: "none,"},
		{name: "native with needTarget", spell: "Targeted Native", trace: "target,", target: target},
		{name: "script receives target", spell: "Targeted Script", trace: "target,", target: target, ok: true},
		{name: "script receives position", spell: "Position Script", trace: "target,none,", target: target, ok: true},
		{name: "second onCast may veto", spell: "Position Script", trace: "target,none,", target: target, veto: true},
		{name: "conjure with target", spell: "Conjure Fixture", target: target},
		{name: "conjure without target", spell: "Conjure Fixture"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			castState.SetGlobal("trace", lua.LString(""))
			castState.SetGlobal("vetoWithoutTarget", lua.LBool(tt.veto))
			spellState.SetGlobal("conjureRan", lua.LNil)
			spell := datapack.MonsterSpell{Kind: datapack.MonsterSpellRegistered, Name: tt.spell}
			ok := h.castMonsterSpell(caster, tt.target, spell)
			if trace := castState.GetGlobal("trace"); ok != tt.ok || trace != lua.LString(tt.trace) ||
				spellState.GetGlobal("conjureRan") != lua.LNil {
				t.Fatalf("cast = %v, onCast = %q, conjureRan = %v; want %v, %q, nil", ok, trace,
					spellState.GetGlobal("conjureRan"), tt.ok, tt.trace)
			}
		})
	}
}
