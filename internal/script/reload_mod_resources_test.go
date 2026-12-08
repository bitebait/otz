// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
)

func assertRegisteredEvents(t *testing.T, in *luavm.Interface, last int32, want int) {
	t.Helper()
	functions, sources := 0, 0
	for id := luavm.EventIDUser; id <= last; id++ {
		if in.PushFunction(id) {
			in.State().Pop(1)
			functions++
		}
		if in.GetScript(id) != "(Unknown script file)" {
			sources++
		}
	}
	if functions != want || sources != want {
		t.Fatalf("%s: functions=%d, sources=%d, want %d each", in.Name, functions, sources, want)
	}
}

func TestReloadModsSpellResources(t *testing.T) {
	f := newFixture(t)
	host, scheduler := newFakeHost(nil), newFakeScheduler()
	host.add(newFakePlayer(0x10000001, "Tester", testPos))
	setTestPorts(f.d, host)
	f.d.Scheduler = scheduler
	f.write("data/lib/combat.lua", fmt.Sprintf("CONDITION_HASTE = %d; CALLBACK_PARAM_LEVELMAGICVALUE = %d", conditionHaste, callbackLevelMagic))
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	const script = `
		local combat = createCombatObject()
		local area = createCombatArea({{3}})
		local condition = createConditionObject(CONDITION_HASTE, 500)
		currentCombat = combat
		assert(setCombatArea(combat, area))
		assert(setCombatCondition(combat, condition))
		local function hit()
			assert(doCombat(0, combat, positionToVariant({x = 100, y = 100, z = 7})))
		end
		local function first()
			hit()
			addEvent(hit, 50)
		end
		function damage()
			if armCallback then callbackTimer = addEvent(hit, 50) end
			return 10, 11
		end
		assert(setCombatCallback(combat, CALLBACK_PARAM_LEVELMAGICVALUE, "damage"))
		if armLoad then loadTimer = addEvent(hit, 50) end
		function onCastSpell()
			if armCast then castTimer = addEvent(first, 50) end
			hit()
			return true
		end`
	f.write("mods/scripts/spell.lua", script)
	m := NewScriptManager(f.d)
	in := m.Spells.Interface()
	t.Cleanup(in.Close)
	loaded := func() *InstantSpell {
		t.Helper()
		if !m.ReloadMods() {
			t.Fatal(f.takeLog())
		}
		spell := m.Spells.GetInstantSpellByWords("reload")
		if spell == nil {
			t.Fatal(f.takeLog())
		}
		return spell
	}
	cast := func(spell *InstantSpell) {
		t.Helper()
		if !spell.execEvent("onCastSpell", testPos, nil, func(*lua.LState, *scriptEnv) int { return 0 }) {
			t.Fatal(f.takeLog())
		}
	}
	rt := f.d.runtime()
	check := func(last int32, versions int) {
		t.Helper()
		assertRegisteredEvents(t, in, last, 2*versions)
		if len(rt.combats) != versions || len(rt.areas) != versions || len(rt.conditions) != versions {
			t.Fatalf("combat=%d, area=%d, condition=%d, want %d each", len(rt.combats), len(rt.areas), len(rt.conditions), versions)
		}
	}
	run := func(id uint64) {
		t.Helper()
		fn := scheduler.pending[id]
		if fn == nil {
			t.Fatalf("missing scheduled callback %d", id)
		}
		delete(scheduler.pending, id)
		fn()
	}

	old := loaded()
	in.State().SetGlobal("armCast", lua.LTrue)
	cast(old)
	in.State().SetGlobal("armCast", lua.LFalse)
	oldCombatID := uint32(in.State().GetGlobal("currentCombat").(lua.LNumber))
	oldCallback := rt.combats[oldCombatID].combat.Params.Value.(*valueCallback)
	in.State().SetGlobal("armCallback", lua.LTrue)
	if min, max, ok := oldCallback.Call(nil, nil); !ok || min != 10 || max != 11 {
		t.Fatalf("combat callback: %v, %v, %v", min, max, ok)
	}
	in.State().SetGlobal("armCallback", lua.LFalse)
	check(old.scriptID, 1)

	in.State().SetGlobal("armLoad", lua.LTrue)
	spell := loaded()
	in.State().SetGlobal("armLoad", lua.LFalse)
	cast(spell)
	spell = loaded()
	check(spell.scriptID, 3)
	if _, _, ok := oldCallback.Call(nil, nil); !ok {
		t.Fatal("combat callback released before pending timers")
	}
	if !in.LoadBuffer("assert(stopEvent(callbackTimer))") {
		t.Fatal(f.takeLog())
	}
	run(1)
	check(spell.scriptID, 3)
	run(3)
	check(spell.scriptID, 2)
	run(4)
	check(spell.scriptID, 1)
	if _, _, ok := oldCallback.Call(nil, nil); ok {
		t.Fatal("combat callback survived the last pending timer")
	}
	if rt.combats[oldCombatID] != nil || len(host.combats) != 5 || len(in.Timers) != 0 {
		t.Fatalf("old combat=%v, combat calls=%d, timers=%d", rt.combats[oldCombatID], len(host.combats), len(in.Timers))
	}

	for range 6 {
		spell = loaded()
		cast(spell)
		check(spell.scriptID, 1)
	}
	f.write("mods/scripts/spell.lua", "createCombatObject(); createCombatArea({{3}}); error('rejected')")
	if got := loaded(); got != spell {
		t.Fatal("failed replacement changed the live spell")
	}
	cast(spell)
	check(spell.scriptID, 1)

	in.State().SetGlobal("armCast", lua.LTrue)
	cast(spell)
	f.write("mods/scripts/spell.lua", script)
	spell = loaded()
	check(spell.scriptID, 2)
	in.Close()
	if len(scheduler.pending) != 0 || len(rt.combats)+len(rt.areas)+len(rt.conditions) != 0 {
		t.Fatal("Close retained a timer or combat object")
	}
}

func TestReloadModsSharedCombatResources(t *testing.T) {
	f := newFixture(t)
	host, scheduler := newFakeHost(nil), newFakeScheduler()
	host.add(newFakePlayer(0x10000001, "Tester", testPos))
	setTestPorts(f.d, host)
	f.d.Scheduler = scheduler
	f.write("data/lib/combat.lua", fmt.Sprintf("CONDITION_HASTE = %d; CALLBACK_PARAM_LEVELMAGICVALUE = %d", conditionHaste, callbackLevelMagic))
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	const reused = `
		sharedCombat = sharedCombat or createCombatObject()
		if not shared then
			shared = {
				area = createCombatArea({{3}}),
				condition = createConditionObject(CONDITION_HASTE, 500)
			}
			local helper = createCombatObject()
			local owner = sharedCombat
			function damage()
				assert(type(owner) == "number")
				assert(doCombat(0, helper, positionToVariant({x = 100, y = 100, z = 7})))
				return 10, 11
			end
			assert(setCombatCallback(sharedCombat, CALLBACK_PARAM_LEVELMAGICVALUE, "damage"))
		end
		assert(setCombatArea(sharedCombat, shared.area))
		assert(setCombatCondition(sharedCombat, shared.condition))
		function onCastSpell()
			return doCombat(0, sharedCombat, positionToVariant({x = 100, y = 100, z = 7}))
		end`
	f.write("mods/scripts/spell.lua", reused)
	m := NewScriptManager(f.d)
	in := m.Spells.Interface()
	t.Cleanup(in.Close)
	rt := f.d.runtime()
	loadAndCast := func() {
		t.Helper()
		if !m.ReloadMods() {
			t.Fatal(f.takeLog())
		}
		spell := m.Spells.GetInstantSpellByWords("reload")
		if spell == nil || !spell.execEvent("onCastSpell", testPos, nil, func(*lua.LState, *scriptEnv) int { return 0 }) {
			t.Fatal(f.takeLog())
		}
	}
	loadAndCast()
	id := uint32(in.State().GetGlobal("sharedCombat").(lua.LNumber))
	callback := rt.combats[id].combat.Params.Value.(*valueCallback)
	loadAndCast()
	if got := in.State().GetGlobal("sharedCombat"); got != lua.LNumber(id) {
		t.Fatalf("shared combat changed to %v", got)
	}
	if !in.LoadBuffer(`
		addEvent(function(combat)
			assert(doCombat(0, combat, positionToVariant({x = 100, y = 100, z = 7})))
		end, 50, sharedCombat)`) {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", `
		local combat, handles = sharedCombat, shared
		sharedCombat, shared = nil, nil
		function onCastSpell()
			assert(setCombatCondition(combat, handles.condition))
			return doCombat(0, combat, positionToVariant({x = 100, y = 100, z = 7}))
		end`)
	loadAndCast()
	if min, max, ok := callback.Call(nil, nil); !ok || min != 10 || max != 11 {
		t.Fatalf("reused callback: %v, %v, %v", min, max, ok)
	}
	if len(rt.combats) != 2 || len(rt.areas) != 1 || len(rt.conditions) != 1 {
		t.Fatalf("combat=%d, area=%d, condition=%d", len(rt.combats), len(rt.areas), len(rt.conditions))
	}
	f.write("mods/scripts/spell.lua", "function onCastSpell() return true end")
	loadAndCast()
	if len(rt.combats) != 2 || len(rt.areas)+len(rt.conditions) != 0 {
		t.Fatal("the timer did not retain only the combat objects it needs")
	}
	f.takeLog()
	run := scheduler.pending[1]
	if run == nil {
		t.Fatal("missing timer for the replaced spell")
	}
	delete(scheduler.pending, 1)
	run()
	if log := f.takeLog(); log != "" {
		t.Fatal(log)
	}
	if len(rt.combats)+len(rt.areas)+len(rt.conditions) != 0 {
		t.Fatal("the replaced spell retained its combat resources")
	}
	if _, _, ok := callback.Call(nil, nil); ok {
		t.Fatal("the replaced spell retained its combat callback")
	}

	f.write("mods/scripts/spell.lua", `
		local function combatFunction()
			local combat = createCombatObject()
			return function()
				return doCombat(0, combat, positionToVariant({x = 100, y = 100, z = 7}))
			end
		end
		pendingCombat = coroutine.create(combatFunction())
		wrappedCombat = coroutine.wrap(combatFunction())
		function onCastSpell() return true end`)
	loadAndCast()
	f.write("mods/scripts/spell.lua", `
		function onCastSpell()
			local ok, cast = coroutine.resume(pendingCombat)
			assert(ok, cast)
			assert(cast)
			return wrappedCombat()
		end`)
	loadAndCast()
	f.write("mods/scripts/spell.lua", `
		pendingCombat, wrappedCombat = nil, nil
		function onCastSpell() return true end`)
	loadAndCast()
	if len(rt.combats) != 0 {
		t.Fatal("the replaced spell retained the coroutine combat resources")
	}

	f.write("mods/scripts/spell.lua", reused)
	loadAndCast()
	loadAndCast()
	in.Close()
	if len(rt.combats)+len(rt.areas)+len(rt.conditions) != 0 {
		t.Fatal("Close retained a shared combat resource")
	}
}

func TestReloadModsSuspendedCombatArguments(t *testing.T) {
	f := newFixture(t)
	setTestPorts(f.d, newFakeHost(nil))
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	f.write("mods/scripts/spell.lua", `
		local function suspend()
			coroutine.yield()
		end
		pending = coroutine.create(function(named, ...)
			suspend()
			local target = positionToVariant({x = 100, y = 100, z = 7})
			assert(doCombat(0, named, target), "named argument")
			assert(doCombat(0, (...), target), "vararg")
			return true
		end)
		assert(coroutine.resume(pending, createCombatObject(), createCombatObject()))
		function onCastSpell() return true end`)
	m := NewScriptManager(f.d)
	t.Cleanup(m.Spells.Interface().Close)
	if !m.LoadMods() {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", `
		function onCastSpell()
			local ok, cast = coroutine.resume(pending)
			assert(ok, cast)
			return cast
		end`)
	if !m.ReloadMods() {
		t.Fatal(f.takeLog())
	}
	if spell := m.Spells.GetInstantSpellByWords("reload"); spell == nil ||
		!spell.execEvent("onCastSpell", testPos, nil, func(*lua.LState, *scriptEnv) int { return 0 }) {
		t.Fatal(f.takeLog())
	}
	if got := f.d.runtime().retired; got != 0 {
		t.Fatalf("completed coroutine kept %d retired objects", got)
	}
}

func TestReloadModsCollectsCombatAfterSpell(t *testing.T) {
	f := newFixture(t)
	scheduler := newFakeScheduler()
	setTestPorts(f.d, newFakeHost(nil))
	f.d.Scheduler = scheduler
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	f.write("mods/scripts/spell.lua", `
		sharedCombat = createCombatObject()
		function onCastSpell() return true end`)
	m := NewScriptManager(f.d)
	spells, creatures := m.Spells.Interface(), m.CreatureEvents.Interface()
	t.Cleanup(spells.Close)
	t.Cleanup(creatures.Close)
	if !m.LoadMods() {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", `
		function onCastSpell(drop)
			if drop then sharedCombat = nil end
			return true
		end`)
	if !m.ReloadMods() {
		t.Fatal(f.takeLog())
	}
	rt := f.d.runtime()
	if len(rt.combats) != 1 || rt.retired != 1 {
		t.Fatalf("after reload: combats=%d retired=%d, want one each", len(rt.combats), rt.retired)
	}
	for _, in := range []*luavm.Interface{creatures, spells} {
		t.Run(in.Name, func(t *testing.T) {
			const count = 1000
			if !in.LoadBuffer(fmt.Sprintf("for i = 1, %d do addEvent(function() end, 50) end", count)) {
				t.Fatal(f.takeLog())
			}
			if len(scheduler.pending) != count {
				t.Fatalf("pending timers=%d, want %d", len(scheduler.pending), count)
			}
			before := rt.sweepCount
			for id, fn := range scheduler.pending {
				delete(scheduler.pending, id)
				fn()
			}
			if len(in.Timers) != 0 {
				t.Fatalf("timers remaining=%d, want zero", len(in.Timers))
			}
			if sweeps := rt.sweepCount - before; sweeps != 0 {
				t.Fatalf("empty timers caused %d sweeps, want zero", sweeps)
			}
		})
	}
	cast := func(drop bool) {
		t.Helper()
		spell := m.Spells.GetInstantSpellByWords("reload")
		if spell == nil || !spell.execEvent("onCastSpell", testPos, nil, func(L *lua.LState, _ *scriptEnv) int {
			L.Push(lua.LBool(drop))
			return 1
		}) {
			t.Fatal(f.takeLog())
		}
	}
	cast(false)
	if len(rt.combats) != 1 || rt.retired != 1 {
		t.Fatal("a spell call collected a still-reachable combat")
	}
	cast(true)
	if len(rt.combats) != 0 || rt.retired != 0 {
		t.Fatalf("after cast: combats=%d retired=%d, want zero", len(rt.combats), rt.retired)
	}
	before := rt.sweepCount
	cast(false)
	if rt.sweepCount != before {
		t.Fatal("a spell call swept with no retired objects")
	}
}

func TestReloadModsChecksNestedNormalWitnesses(t *testing.T) {
	f := newFixture(t)
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	f.write("mods/scripts/spell.lua", `
		held = {combat = createCombatObject()}
		local combat = createCombatObject()
		function dropCombat() combat = nil end
		function onCastSpell() return true end`)
	m := NewScriptManager(f.d)
	spells, creatures := m.Spells.Interface(), m.CreatureEvents.Interface()
	t.Cleanup(spells.Close)
	t.Cleanup(creatures.Close)
	if !m.LoadMods() {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", "function onCastSpell() return true end")
	if !m.ReloadMods() {
		t.Fatal(f.takeLog())
	}
	rt := f.d.runtime()
	if rt.retired != 2 {
		t.Fatalf("retired=%d, want two", rt.retired)
	}
	for i, code := range []string{"held = {}", "dropCombat()"} {
		before := rt.sweepCount
		if !creatures.ReserveEnv() {
			t.Fatal("could not reserve outer environment")
		}
		creatures.Env().SetScriptID(luavm.EventIDUser, creatures)
		ok := spells.LoadBuffer(code)
		sweepsWhileActive := rt.sweepCount - before
		creatures.ReleaseEnv()
		if !ok {
			t.Fatal(f.takeLog())
		}
		if sweepsWhileActive != 0 || rt.sweepCount-before != 1 || rt.retired != 1-i || len(rt.combats) != 1-i {
			t.Fatalf("%s: sweeps while active=%d, total sweeps=%d, retired=%d, combats=%d",
				code, sweepsWhileActive, rt.sweepCount-before, rt.retired, len(rt.combats))
		}
	}
}

func TestReloadModsChecksCallbackReplacedByAnotherVM(t *testing.T) {
	f := newFixture(t)
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	f.write("mods/scripts/spell.lua", fmt.Sprintf(`
		sharedCombat = createCombatObject()
		local helper = createCombatObject()
		function damage() return helper end
		assert(setCombatCallback(sharedCombat, %d, "damage"))
		function onCastSpell() return true end`, callbackLevelMagic))
	m := NewScriptManager(f.d)
	spells, actions := m.Spells.Interface(), m.Actions.Interface()
	t.Cleanup(spells.Close)
	t.Cleanup(actions.Close)
	if !m.LoadMods() {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", "function onCastSpell() return true end")
	if !m.ReloadMods() {
		t.Fatal(f.takeLog())
	}
	rt := f.d.runtime()
	if rt.retired != 2 {
		t.Fatalf("retired=%d, want two", rt.retired)
	}
	before := rt.sweepCount
	shared := spells.State().GetGlobal("sharedCombat")
	actions.State().SetGlobal("sharedCombat", shared)
	if !actions.LoadBuffer(fmt.Sprintf(`
		function replacement() return 0 end
		assert(setCombatCallback(sharedCombat, %d, "replacement"))
		sharedCombat = nil`, callbackLevelMagic)) {
		t.Fatal(f.takeLog())
	}
	if rt.sweepCount-before != 1 || rt.retired != 1 || len(rt.combats) != 1 || rt.combats[uint32(luavm.ToNumber(shared))] == nil {
		t.Fatalf("after callback replacement: sweeps=%d retired=%d combats=%d",
			rt.sweepCount-before, rt.retired, len(rt.combats))
	}
}

func TestReloadModsBatchesCombatCollection(t *testing.T) {
	for _, n := range []int{128, 256} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newFixture(t)
			var mod strings.Builder
			mod.WriteString(`<mod name="reload" enabled="yes">`)
			for i := range n {
				fmt.Fprintf(&mod, `<instant name="Spell %d" words="spell%d" script="spell.lua"/>`, i, i)
			}
			mod.WriteString("</mod>")
			f.write("mods/reload.xml", mod.String())
			f.write("mods/scripts/spell.lua", `
				local combat = createCombatObject()
				function onCastSpell() return combat end`)
			m := NewScriptManager(f.d)
			t.Cleanup(m.Spells.Interface().Close)
			if !m.LoadMods() {
				t.Fatal(f.takeLog())
			}
			rt := f.d.runtime()
			if len(rt.combats) != n {
				t.Fatalf("initial combats=%d, want %d", len(rt.combats), n)
			}
			before := rt.sweepCount
			if !m.ReloadMods() {
				t.Fatal(f.takeLog())
			}
			if sweeps := rt.sweepCount - before; sweeps != 1 || len(rt.combats) != n || rt.retired != 0 {
				t.Fatalf("sweeps=%d, final combats=%d retired=%d, want 1, %d, 0",
					sweeps, len(rt.combats), rt.retired, n)
			}
			if !f.d.Stack.Reserve() {
				t.Fatal("could not reserve outer environment")
			}
			before = rt.sweepCount
			if !m.ReloadMods() {
				t.Fatal(f.takeLog())
			}
			if rt.sweepCount != before || len(rt.combats) != 2*n || rt.retired != n {
				t.Fatalf("with active outer environment: sweeps=%d combats=%d retired=%d",
					rt.sweepCount-before, len(rt.combats), rt.retired)
			}
			f.d.Stack.Release()
			if rt.sweepCount-before != 1 || len(rt.combats) != n || rt.retired != 0 {
				t.Fatalf("after outer release: sweeps=%d combats=%d retired=%d",
					rt.sweepCount-before, len(rt.combats), rt.retired)
			}
		})
	}
}

func TestReloadModsSweepsOnlyForRelevantTimers(t *testing.T) {
	f := newFixture(t)
	scheduler := newFakeScheduler()
	setTestPorts(f.d, newFakeHost(nil))
	f.d.Scheduler = scheduler
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<instant name="Reload" words="reload" script="spell.lua"/>
	</mod>`)
	f.write("mods/scripts/spell.lua", `
		sharedCombat = createCombatObject()
		function onCastSpell() return true end`)
	m := NewScriptManager(f.d)
	spells, actions, creatures := m.Spells.Interface(), m.Actions.Interface(), m.CreatureEvents.Interface()
	t.Cleanup(spells.Close)
	t.Cleanup(actions.Close)
	t.Cleanup(creatures.Close)
	if !m.LoadMods() {
		t.Fatal(f.takeLog())
	}

	actions.State().SetGlobal("sharedCombat", spells.State().GetGlobal("sharedCombat"))
	if !actions.LoadBuffer(`
		local node, root = {combat = sharedCombat}, {}
		root.next, node.next = node, root
		sharedCombat = nil
		addEvent(function() end, 600000, root)
		addEvent(function() end, 600000, node)
		addEvent(function() end, 600000, root)`) {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", `
		local combat = createCombatObject()
		addEvent(function() end, 50, sharedCombat, combat)
		sharedCombat = nil
		function onCastSpell() return combat end`)
	if !m.ReloadMods() {
		t.Fatal(f.takeLog())
	}
	f.write("mods/scripts/spell.lua", "function onCastSpell() return true end")
	if !m.ReloadMods() {
		t.Fatal(f.takeLog())
	}
	rt := f.d.runtime()
	if rt.retired != 1 || len(rt.timerKeepers) != 4 {
		t.Fatalf("retired=%d keepers=%d, want 1, 4", rt.retired, len(rt.timerKeepers))
	}

	run := func(timer *luavm.TimerEvent) {
		t.Helper()
		fn := scheduler.pending[timer.EventID]
		if fn == nil {
			t.Fatal("timer missing from scheduler")
		}
		delete(scheduler.pending, timer.EventID)
		fn()
	}
	if !creatures.LoadBuffer("for i = 1, 1000 do addEvent(function() end, 50) end") || len(creatures.Timers) != 1000 {
		t.Fatal(f.takeLog())
	}
	before := rt.sweepCount
	for id, timer := range creatures.Timers {
		if id%2 == 0 {
			creatures.CancelTimer(id)
		} else {
			run(timer)
		}
	}
	if rt.sweepCount != before {
		t.Fatalf("unrelated timers caused %d sweeps", rt.sweepCount-before)
	}

	run(spells.Timers[spells.LastTimer])
	if rt.sweepCount-before != 1 || len(rt.combats) != 1 || len(rt.timerKeepers) != 3 {
		t.Fatalf("timer with retired resources: sweeps=%d combats=%d keepers=%d",
			rt.sweepCount-before, len(rt.combats), len(rt.timerKeepers))
	}
	before = rt.sweepCount
	run(actions.Timers[actions.LastTimer])
	if rt.sweepCount-before != 1 || len(rt.combats) != 1 || len(rt.timerKeepers) != 2 {
		t.Fatalf("timer with shared roots: sweeps=%d combats=%d keepers=%d",
			rt.sweepCount-before, len(rt.combats), len(rt.timerKeepers))
	}
	if !actions.LoadBuffer("for i = 1, 498 do addEvent(function() end, 50) end") || len(actions.Timers) != 500 {
		t.Fatal(f.takeLog())
	}
	before = rt.sweepCount
	actions.Close()
	if rt.sweepCount-before != 1 || rt.retired != 0 || len(rt.combats)+len(rt.timerKeepers)+len(scheduler.pending) != 0 {
		t.Fatalf("closing 500 timers: sweeps=%d retired=%d combats=%d keepers=%d pending=%d",
			rt.sweepCount-before, rt.retired, len(rt.combats), len(rt.timerKeepers), len(scheduler.pending))
	}
}

func TestReloadModsReplacedEventBindings(t *testing.T) {
	f := newFixture(t)
	f.item(16)
	f.write("mods/scripts/event.lua", `
		local function yes() return true end
		onUse, onStepIn, onSay, onLogin, onThink, onUseWeapon = yes, yes, yes, yes, yes, yes
	`)
	const both = `<mod name="reload" enabled="yes">
		<action itemid="10;11" script="event.lua"/>
		<movevent type="StepIn" itemid="12;13" script="event.lua"/>
		<talkaction words="!x;!y" script="event.lua"/>
		<creatureevent type="login" name="reload" script="event.lua"/>
		<globalevent name="reload" interval="1000" script="event.lua"/>
		<melee id="16" script="event.lua"/>
	</mod>`
	f.write("mods/reload.xml", both)
	m := NewScriptManager(f.d)
	load := func() {
		t.Helper()
		if !m.ReloadMods() {
			t.Fatal(f.takeLog())
		}
	}
	events := func() []*Event {
		t.Helper()
		return []*Event{
			&m.Actions.ByItemID(10).Event,
			&m.MoveEvents.itemIDMap[12].first(MoveEventStepIn).Event,
			&m.TalkActions.ByWords("!x").Event,
			&m.CreatureEvents.GetEventByName("reload").Event,
			&m.GlobalEvents.thinkMap["reload"].Event,
			&m.Weapons.GetWeapon(16).Event,
		}
	}
	load()
	for _, ev := range events() {
		t.Cleanup(ev.iface.Close)
	}
	creature := m.CreatureEvents.GetEventByName("reload")
	f.write("mods/reload.xml", `<mod name="reload" enabled="yes">
		<action itemid="10" script="event.lua"/>
		<movevent type="StepIn" itemid="12" script="event.lua"/>
		<talkaction words="!x" script="event.lua"/>
		<creatureevent type="login" name="reload" script="event.lua"/>
		<globalevent name="reload" interval="1000" script="event.lua"/>
		<melee id="16" script="event.lua"/>
	</mod>`)
	for range 6 {
		load()
		for i, ev := range events() {
			want := 1
			if i < 3 {
				want = 2
			}
			assertRegisteredEvents(t, ev.iface, ev.scriptID, want)
		}
		for _, ev := range []*Event{&m.Actions.ByItemID(11).Event, &m.MoveEvents.itemIDMap[13].first(MoveEventStepIn).Event, &m.TalkActions.ByWords("!y").Event} {
			if !ev.execEvent("alias", testPos, nil, func(*lua.LState, *scriptEnv) int { return 0 }) {
				t.Fatal(f.takeLog())
			}
		}
	}
	f.write("mods/reload.xml", both)
	load()
	for _, ev := range events() {
		assertRegisteredEvents(t, ev.iface, ev.scriptID, 1)
	}
	if m.CreatureEvents.GetEventByName("reload") != creature {
		t.Fatal("replacement changed the creature event identity")
	}
}
