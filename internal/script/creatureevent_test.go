// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestCreatureEventReloadClearsRemovedBuffer(t *testing.T) {
	f := newFixture(t)
	f.write("data/creaturescripts/lib/empty.lua", "")
	const xml = "data/creaturescripts/creaturescripts.xml"
	f.write(xml, `<creaturescripts><event type="login" name="Removed" buffer="cdata"><![CDATA[
		_result = true
	]]></event></creaturescripts>`)
	events := NewCreatureEvents(f.d)
	t.Cleanup(events.Close)
	if !events.LoadFromXml() {
		t.Fatal(f.log.String())
	}
	event := events.GetEventByName("Removed")
	if event == nil || !event.IsLoaded() || event.ScriptData() == "" {
		t.Fatal("buffer event was not loaded")
	}

	f.write(xml, "<creaturescripts/>")
	if !events.Reload() {
		t.Fatal(f.log.String())
	}
	if got := events.GetEventByName("Removed"); got != event {
		t.Fatal("reload did not retain the event reference")
	}
	if event.IsLoaded() || event.ScriptData() != "" {
		t.Errorf("removed event: loaded=%t, buffer=%q", event.IsLoaded(), event.ScriptData())
	}
}

func FuzzCreatureEventsXML(f *testing.F) {
	const seed = `<creaturescripts>
		<event type="login" name="enter" script="cdata"><![CDATA[return true]]></event>
		<event type="logout" name="leave" script="cdata"><![CDATA[return true]]></event>
		<event type="login" name="enter" buffer="return false"/>
		<event type="login" buffer="return true"/>
		<event name="missing-type" buffer="return true"/>
	</creaturescripts>`
	f.Add(seed)
	const invalidType = `<creaturescripts><event type="unknown" name="invalid" buffer="return true"/></creaturescripts>`
	f.Add(invalidType)
	f.Add(`<creaturescripts><event`)
	f.Add(`<event/>`)
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > maxXML {
			t.Skip()
		}
		d := fuzzDeps(t)
		c := NewCreatureEvents(d)
		loaded := fuzzEvents(t, source, d, c)
		for _, ev := range c.Events() {
			if !ev.IsLoaded() || ev.Type() == CreatureEventNone || c.GetEventByName(ev.Name()) == nil {
				t.Fatal("invalid registered creature event")
			}
		}
		if source == seed {
			enter, leave := c.GetEventByName("enter"), c.GetEventByName("leave")
			if !loaded || len(c.Events()) != 2 || enter == nil || leave == nil ||
				enter.Type() != CreatureEventLogin || leave.Type() != CreatureEventLogout || enter.ScriptID() == 0 {
				t.Fatal("expected the first login and the logout events")
			}
		}
		if source == invalidType && (!loaded || len(c.Events()) != 0) {
			t.Fatal("unexpected registration for the unknown creature event type")
		}
	})
}

func creatureEventHandler(t *testing.T, w *testWorld, name, kind, callback, params, body string) {
	t.Helper()
	xml := fmt.Sprintf(`<event name="%s" type="%s" event="script"><![CDATA[function %s(%s)
%s
end]]></event>`, name, kind, callback, params, body)
	doc, err := tools.ParseXML("creature-event.xml", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if !w.m.CreatureEvents.ParseEventNode(doc.Root, "", false) {
		t.Fatalf("could not register %s: %s", name, w.log)
	}
}

func TestDispatchOrderAndVeto(t *testing.T) {
	w := newTestWorld(t)
	events := w.m.CreatureEvents
	t.Cleanup(events.Close)
	state := events.Interface().State()
	actor, target := new(world.Creature), new(world.Creature)
	other := w.host.add(newFakePlayer(0x10000002, "Other", testPos))
	w.host.wrapped = map[*world.Creature]*fakeUnit{actor: w.p, target: other}
	tile := w.host.g.Map.TileAt(testPos)

	for _, tc := range []struct {
		kind, callback, params, firstCheck, secondCheck string
		before, mutate                                  func()
		invoke                                          func() bool
	}{
		{"direction", "onDirection", "cid, old, current", "old == 0 and current == 0", "old == 3 and current == 0",
			func() { actor.SetDirection(position.NORTH) }, func() { actor.SetDirection(position.WEST) },
			func() bool { return w.hooks.OnDirection(actor, position.NORTH) }},
		{"outfit", "onOutfit", "cid, old, current", "old.lookType == 128 and current.lookType == 128", "old.lookType == 256 and current.lookType == 128",
			func() { w.host.g.ChangeOutfit(actor, enums.Outfit{LookType: 128}) },
			func() { w.host.g.ChangeOutfit(actor, enums.Outfit{LookType: 256}) },
			func() bool { return w.hooks.OnOutfit(actor, enums.Outfit{LookType: 128}) }},
		{"statschange", "onStatsChange", "cid, attacker, kind, combat, value", "attacker == 0 and kind == 3 and combat == 16 and value == -2147483648", "true", nil, nil,
			func() bool { return w.hooks.OnStatsChange(actor, nil, 3, enums.COMBAT_UNDEFINEDDAMAGE, -2147483648) }},
		{"areacombat", "onAreaCombat", "cid, ground, position, aggressive", "ground.itemid == 103 and position.x == 100 and position.z == 7 and aggressive == false", "true", nil, nil,
			func() bool { return w.hooks.OnAreaCombat(actor, tile, false) }},
		{"combat", "onCombat", "cid, target", "target == 268435458", "true", nil, nil,
			func() bool { return w.hooks.OnCombat(actor, target) }},
		{"follow", "onFollow", "cid, target", "target == 268435458", "true", nil, nil,
			func() bool { return w.hooks.OnFollow(actor, target) }},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			first, second, added := tc.kind+"_first", tc.kind+"_second", tc.kind+"_added"
			creatureEventHandler(t, w, second, tc.kind, tc.callback, tc.params,
				`assert(cid == 268435457 and (`+tc.secondCheck+`)); trace = trace .. "2"; return true`)
			creatureEventHandler(t, w, first, tc.kind, tc.callback, tc.params,
				`assert(cid == 268435457 and (`+tc.firstCheck+`)); trace = trace .. "1"; changeEvents(); return allowFirst`)
			creatureEventHandler(t, w, added, tc.kind, tc.callback, tc.params, `trace = trace .. "3"; return true`)
			state.SetGlobal("changeEvents", state.NewFunction(func(*lua.LState) int {
				w.p.UnregisterEvent(second)
				w.p.RegisterEvent(added)
				if tc.mutate != nil {
					tc.mutate()
				}
				return 0
			}))
			other.events = []string{added}
			for _, allowFirst := range []bool{false, true} {
				if tc.before != nil {
					tc.before()
				}
				w.p.events = []string{first, second}
				state.SetGlobal("trace", lua.LString(""))
				state.SetGlobal("allowFirst", lua.LBool(allowFirst))
				w.log.Reset()
				if result, trace := tc.invoke(), state.GetGlobal("trace"); result != allowFirst || trace != lua.LString("12") || w.log.Len() != 0 {
					t.Fatalf("result %t, order %v, expected %t and 12: %s", result, trace, allowFirst, w.log)
				}
			}
			w.p.events = nil
			if !tc.invoke() {
				t.Fatal("empty event list rejected the action")
			}
		})
	}
	w.p.events = []string{"follow_first", "follow_second"}
	state.SetGlobal("trace", lua.LString(""))
	w.log.Reset()
	if !w.hooks.OnFollow(actor, nil) || state.GetGlobal("trace") != lua.LString("") || w.log.Len() != 0 {
		t.Fatalf("follow without target called one handler or rejected: %s", w.log)
	}
}

func TestAttackClearsTargetBeforeNextHandler(t *testing.T) {
	w := newTestWorld(t)
	events := w.m.CreatureEvents
	t.Cleanup(events.Close)
	state := events.Interface().State()
	actor := new(world.Creature)
	target := w.host.add(newFakePlayer(0x10000002, "Target", testPos))
	w.host.wrapped = map[*world.Creature]*fakeUnit{actor: w.p}
	creatureEventHandler(t, w, "attack_first", "attack", "onAttack", "cid, target",
		`assert(cid == 268435457 and target == 268435458); trace = trace .. "1"; return allowFirst`)
	creatureEventHandler(t, w, "attack_second", "attack", "onAttack", "cid, target",
		`assert(cid == 268435457 and target == nextTarget); trace = trace .. "2"; return allowFirst`)
	w.p.events = []string{"attack_first", "attack_second"}
	clearTarget := func() {
		w.p.target = nil
		state.SetGlobal("trace", lua.LString(state.GetGlobal("trace").String()+"c"))
	}

	for _, tc := range []struct {
		name, trace string
		allowFirst  bool
		initial     Creature
		final       Creature
		nextTarget  uint32
	}{
		{"veto", "1c2", false, target, nil, 0},
		{"sem_veto", "12", true, target, target, target.ID()},
		{"sem_alvo", "", true, nil, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.p.target = tc.initial
			state.SetGlobal("trace", lua.LString(""))
			state.SetGlobal("allowFirst", lua.LBool(tc.allowFirst))
			state.SetGlobal("nextTarget", lua.LNumber(tc.nextTarget))
			w.log.Reset()
			w.hooks.OnAttack(actor, clearTarget)
			if trace := state.GetGlobal("trace"); trace != lua.LString(tc.trace) || w.p.Target() != tc.final || w.log.Len() != 0 {
				t.Fatalf("order %v, expected %q, target correct %t: %s", trace, tc.trace, w.p.Target() == tc.final, w.log)
			}
		})
	}
}

func TestHasCreatureEventAndReloadSystem(t *testing.T) {
	w := newTestWorld(t)
	w.writeCreatureXML(t, `<creaturescripts><event type="login" name="ExtendedOpcode" event="script"><![CDATA[function onLogin(cid) return true end]]></event></creaturescripts>`)
	if !w.hooks.HasCreatureEvent("ExtendedOpcode") || w.hooks.HasCreatureEvent("nope") {
		t.Error("HasCreatureEvent")
	}
	w.m.CreatureEvents.clear()
	if w.hooks.HasCreatureEvent("ExtendedOpcode") {
		t.Error("event without a script (after the reload) does not count")
	}
	for _, kind := range []world.ReloadKind{world.RELOAD_TALKACTIONS, world.RELOAD_ACTIONS, world.RELOAD_GLOBALEVENTS, world.RELOAD_MOVEEVENTS, world.RELOAD_MODS} {
		if !w.hooks.ReloadSystem(kind) {
			t.Errorf("ReloadSystem(%d) failed:\n%s", kind, w.log.String())
		}
	}
	if w.hooks.ReloadSystem(world.RELOAD_ITEMS) || w.hooks.ReloadSystem(world.RELOAD_CONFIG) {
		t.Error("the that is not of script does not reload here")
	}
}

func TestCreatureCast(t *testing.T) {
	w := newTestWorld(t)
	caster := w.host.add(newFakePlayer(0x40000001, "Caster", position.New(100, 0, 7)))
	caster.isPlayer, caster.monster, caster.dir = false, true, position.NORTH
	target := w.p
	target.health = 100
	loadNodes(t, w, `<creaturescripts>
		<event type="cast" name="parity-cast-a" script="cdata"><![CDATA[
			trace = trace .. "a" .. tostring(target) .. ";"
			return veto ~= target
		]]></event>
		<event type="cast" name="parity-cast-b" event="buffer"><![CDATA[
			trace = trace .. "b" .. tostring(target) .. ";"
			_result = true
		]]></event>
	</creaturescripts>`, func(node *tools.XMLNode) bool { return w.m.CreatureEvents.ParseEventNode(node, "", false) })
	caster.RegisterEvent("parity-cast-a")
	caster.RegisterEvent("parity-cast-b")
	w.loadSpells(t, `<spells>
		<instant name="Parity Direction" words="parity direction" direction="1" script="cdata"><![CDATA[
			cast = {cid, var.type, var.pos.x, var.pos.y, var.pos.z}
			return true
		]]></instant>
		<instant name="Parity Target" words="parity target" needtarget="1" script="cdata"><![CDATA[
			cast = {cid, var.type, var.number}
			return false
		]]></instant>
		<rune name="Parity Rune" id="65000" event="buffer"><![CDATA[
			cast = {cid, var.type, var.number}
			_result = true
		]]></rune>
		<rune name="Parity Native Rune" id="65001" event="function" value="convince"/>
	</spells>`)

	seenTarget := strconv.FormatUint(uint64(target.id), 10)
	withTarget, withoutTarget := "a"+seenTarget+";b"+seenTarget+";", "a0;bnil;"
	casterID := strconv.FormatUint(uint64(caster.id), 10)
	hooks, ce, spells := w.hooks, w.m.CreatureEvents.Interface(), w.m.Spells.Interface()
	registered := func(name string) datapack.MonsterSpell {
		return datapack.MonsterSpell{Kind: datapack.MonsterSpellRegistered, Name: name}
	}
	nativeArea := datapack.MonsterSpell{IsCombatSpell: true, Area: datapack.MonsterSpellArea{Kind: datapack.MonsterAreaRadius}}
	if hooks.CastMonsterSpell(nil, nil, nativeArea, 0, 0) {
		t.Fatal("nil caster accepted")
	}

	for _, tc := range []struct {
		name        string
		spell       datapack.MonsterSpell
		target      Creature
		veto, trace string
		cast        string
		result      bool
	}{
		{"veto preserves order and runs both callbacks", registered("Parity Target"), target, seenTarget, withTarget, "cast == nil", false},
		{"alvo direto e retorno Lua", registered("Parity Target"), target, "nil", withTarget, "cast[2] == 1 and cast[3] == " + seenTarget, false},
		{"fallback uses a position based on facing direction", registered("Parity Direction"), target, "nil", withTarget + withoutTarget, "cast[2] == 2 and cast[3] == 100 and cast[4] == 65535 and cast[5] == 7", true},
		{"rune without a target receives the caster", registered("Parity Rune"), nil, "nil", withoutTarget, "cast[1] == " + casterID + " and cast[2] == 1 and cast[3] == " + casterID, true},
		{"rune with a target receives its ID", registered("Parity Rune"), target, "nil", withTarget, "cast[2] == 1 and cast[3] == " + seenTarget, true},
		{"native creature rune rejects after onCast", registered("Parity Native Rune"), target, "nil", withTarget, "cast == nil", false},
		{"second onCast vetoes native area combat", nativeArea, target, "0", withTarget + withoutTarget, "cast == nil", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !ce.LoadBuffer(`trace = ""; veto = `+tc.veto) || !spells.LoadBuffer("cast = nil") {
				t.Fatalf("preparo: %s", w.log)
			}
			if got := hooks.castMonsterSpell(caster, tc.target, tc.spell); got != tc.result ||
				ce.State().GetGlobal("trace").String() != tc.trace || !spells.LoadBuffer("assert("+tc.cast+")") {
				t.Fatalf("cast=%v, order=%q, log=%s", got, ce.State().GetGlobal("trace"), w.log)
			}
		})
	}
}
