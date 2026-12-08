// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestRuneCanExecuteAction(t *testing.T) {
	w := newTestWorld(t)
	sd, gfb := w.host.CreateItem(2268, 3), w.host.CreateItem(2304, 4)
	inventory := position.NewEx(0xFFFF, 5, 0, 0)

	if ret := w.hooks.UseItemEx(nil, sd, runeFrom, inventory, false, 0); ret != enums.RET_CANONLYUSETHISRUNEONCREATURES {
		t.Errorf("SD in inventory: %v", ret)
	}
	if ret := w.hooks.UseItemEx(nil, gfb, runeFrom, inventory, false, 0); ret != enums.RET_NOTENOUGHROOM {
		t.Errorf("GFB in inventory: %v", ret)
	}
	if slices.Contains(w.host.spellCalls, "checkrune") || len(w.host.combats) != 0 {
		t.Errorf("canExecuteAction should reject before checkRuneSpell: %v", w.host.spellCalls)
	}

	w.host.useRet = enums.RET_TOOFARAWAY
	if ret := w.hooks.UseItemEx(nil, sd, runeFrom, runeTarget, false, 0); ret != enums.RET_TOOFARAWAY {
		t.Errorf("canUseFar: %v", ret)
	}
	w.host.useRet = enums.RET_NOERROR

	w.host.spellCalls = nil
	w.p.flags[enums.PlayerFlag_CannotUseSpells] = true
	if ret := w.hooks.UseItemEx(nil, sd, runeFrom, runeTarget, false, 0); ret != enums.RET_CANNOTUSETHISOBJECT || len(w.host.spellCalls) != 0 {
		t.Errorf("CannotUseSpells: %v, %v", ret, w.host.spellCalls)
	}
	w.p.flags[enums.PlayerFlag_CannotUseSpells] = false

	if ret := w.hooks.CanUseItem(nil, sd, inventory.Position); ret != enums.RET_CANONLYUSETHISRUNEONCREATURES {
		t.Errorf("CanUseItem(sd): %v", ret)
	}
	if ret := w.hooks.CanUseItem(nil, w.host.CreateItem(2376, 1), runeTarget.Position); ret != enums.RET_NOERROR {
		t.Errorf("CanUseItem without an action or a default: %v", ret)
	}
}

func TestActionDispatchOrder(t *testing.T) {
	w := newTestWorld(t)
	order := setGlobalTable(t, w.m.Actions.Interface(), "order")
	w.m.Actions.defaultAction = nil
	w.loadActions(t, `<actions>
		<action uniqueid="9001" allowfaruse="1" script="cdata"><![CDATA[ order[#order + 1] = "uid" return false ]]></action>
		<action actionid="9002" script="cdata"><![CDATA[ order[#order + 1] = "aid" return ANSWER_AID ]]></action>
		<action itemid="2400" blockwalls="0" allowfaruse="1" script="cdata"><![CDATA[ order[#order + 1] = "itemid" return false ]]></action>
		<action default="yes" script="cdata"><![CDATA[ order[#order + 1] = "default" return true ]]></action>
	</actions>`)
	w.m.Actions.Interface().State().SetGlobal("ANSWER_AID", lua.LFalse)
	item := w.host.CreateItem(2400, 1)
	item.SetUniqueID(9001)
	setAID(item, 9002)
	pos := position.NewEx(100, 100, 7, 1)

	if !w.hooks.UseItem(nil, item, pos, 0) || !slices.Equal(luaStrings(order), []string{"uid", "aid", "itemid", "default"}) {
		t.Fatalf("0x82: %v", luaStrings(order))
	}
	setGlobalTable(t, w.m.Actions.Interface(), "order")
	w.m.Actions.Interface().State().SetGlobal("ANSWER_AID", lua.LTrue)
	order = w.m.Actions.Interface().State().GetGlobal("order").(*lua.LTable)
	if !w.hooks.UseItem(nil, item, pos, 0) || !slices.Equal(luaStrings(order), []string{"uid", "aid"}) {
		t.Fatalf("aid returns true: %v", luaStrings(order))
	}

	if !w.hooks.HasAction(item) || w.hooks.HasAction(w.host.CreateItem(2376, 1)) {
		t.Error("HasAction")
	}

	w.m.Actions.Interface().State().SetGlobal("ANSWER_AID", lua.LFalse)
	order = setGlobalTable(t, w.m.Actions.Interface(), "order")
	w.host.spellCalls = nil
	if ret := w.hooks.UseItemEx(nil, item, pos, pos, false, 0); ret != enums.RET_NOERROR ||
		!slices.Equal(w.host.spellCalls, []string{"canusefar:true", "canuse", "canusefar:false", "canuse"}) ||
		!slices.Equal(luaStrings(order), []string{"uid", "aid", "itemid", "default"}) {
		t.Fatalf("0x83: %v, %v, %v", ret, w.host.spellCalls, luaStrings(order))
	}
	w.host.useRet = enums.RET_TOOFARAWAY
	order = setGlobalTable(t, w.m.Actions.Interface(), "order")
	if ret := w.hooks.UseItemEx(nil, item, pos, pos, false, 0); ret != enums.RET_TOOFARAWAY || order.Len() != 0 {
		t.Errorf("canExecuteAction with an error: %v, %v", ret, luaStrings(order))
	}
	w.host.useRet = enums.RET_NOERROR

	w.m.Actions.defaultAction = nil
	if ret := w.hooks.UseItemEx(nil, item, pos, pos, false, 0); ret != enums.RET_CANNOTUSETHISOBJECT {
		t.Errorf("no action accepted the item: %v", ret)
	}
}

func TestNativeRuneSkippedOnUse(t *testing.T) {
	w := newTestWorld(t)
	w.m.Actions.defaultAction = nil
	w.loadSpells(t, `<spells><rune name="Native Rune" id="2404" allowfaruse="1" event="function" value="convince"/></spells>`)
	item := w.host.CreateItem(2404, 1)
	w.log.Reset()
	if w.hooks.UseItem(nil, item, position.NewEx(100, 100, 7, 1), 0) || w.log.Len() != 0 || len(w.host.spellCalls) != 0 {
		t.Fatalf("0x82: calls %v, log: %q", w.host.spellCalls, w.log.String())
	}
	if ret := w.hooks.UseItemEx(nil, item, runeFrom, runeTarget, false, 0); ret != enums.RET_NOERROR ||
		!slices.Equal(w.host.spellCalls, []string{"canusefar:true", "checkrune", "convince", "post"}) || w.log.Len() != 0 {
		t.Errorf("0x83: %v, calls %v, log: %q", ret, w.host.spellCalls, w.log.String())
	}
}

func TestBlueberryBush(t *testing.T) {
	w := newTestWorld(t)
	bush := w.host.CreateItem(2785, 1)
	w.host.Tile(testPos).InternalAddItem(bush)
	pos := position.FromPosition(testPos, 1)
	w.host.createItem = func(id uint16, count uint32, p position.Position) (*world.Item, world.CreateItemResult) {
		return nil, world.CreateItemPlaced
	}
	if !w.hooks.UseItem(nil, bush, pos, 0) || w.log.Len() != 0 {
		t.Fatalf("item use: log %s", w.log.String())
	}
	if want := []createCall{{2677, 3, testPos}}; !slices.Equal(w.host.createCalls, want) {
		t.Errorf("CreateItemAt: %+v", w.host.createCalls)
	}
	if len(w.host.transforms) != 1 || w.host.transforms[0] != (transformCall{bush, 2786, -1}) || !slices.Equal(w.host.decays, []*world.Item{bush}) {
		t.Errorf("transformation and decay: %+v %v", w.host.transforms, w.host.decays)
	}
}

func TestCallStackOverflow(t *testing.T) {
	w := newTestWorld(t)
	stack := w.d.Stack
	for i := 0; i < luavm.MaxEnvDepth; i++ {
		if !stack.Reserve() {
			t.Fatalf("Reserve %d", i)
		}
	}
	ok := w.m.CreatureEvents.playerLogin(w.p)
	for i := 0; i < luavm.MaxEnvDepth; i++ {
		stack.Release()
	}
	if ok {
		t.Error("login should fail when the stack is full")
	}
	if n := strings.Count(w.log.String(), "[Error - CreatureEvent::executeLogin] Call stack overflow.\n"); n != 2 {
		t.Errorf("overflow warnings = %d:\n%s", n, w.log.String())
	}
	if stack.Depth() != 0 {
		t.Errorf("depth = %d", stack.Depth())
	}
}

func TestHooksWithoutHost(t *testing.T) {
	d, _ := realDeps(t)
	m := NewScriptManager(d)
	h := NewHooks(m)
	if !h.OnLogin(nil) || !h.OnLogout(nil, true) || h.OnTalkAction(nil, 1, "x", false) || h.OnSpellSay(nil, "x") != enums.RET_NOTPOSSIBLE {
		t.Error("hooks should do nothing without a Host")
	}
	h.OnThink(nil, 1000)
	h.OnRecord(1, 0, nil)
	if got := m.deps.Binder.Pending(); len(got) != 338 {
		t.Errorf("without a Host: %d pending bindings, want 338", len(got))
	}
}

func TestMonsterSpellBindingLifetime(t *testing.T) {
	root := t.TempDir()
	write := func(file, body string) {
		t.Helper()
		writeFixture(t, root, file, body)
	}
	write("lib/base.lua", "-- fixture")
	write("spells/spells.xml", "<spells/>")
	for _, mark := range []string{"old", "new", "omitted", "unpublished"} {
		write("spells/scripts/"+mark+".lua", "local model = createCombatObject(); "+
			"function onCastSpell(cid, var) seen = '"+mark+"'; return true end")
	}
	write("monster/a.xml", `<monster name="A"><attacks><attack script="old.lua"/></attacks></monster>`)
	write("monster/b.xml", `<monster name="B"><defenses><defense script="omitted.lua"/></defenses></monster>`)
	write("monster/monsters.xml", `<monsters><monster name="A" file="a.xml"/><monster name="B" file="b.xml"/></monsters>`)

	m, host, log := newMonsterSpellManager(root)
	spells, hooks := m.Spells, NewHooks(m)
	in := spells.Interface()
	t.Cleanup(spells.Close)
	caster := host.add(newFakePlayer(0x40000001, "Monster", testPos))
	assertCast := func(spell datapack.MonsterSpell, want string) {
		t.Helper()
		if !hooks.castMonsterSpell(caster, nil, spell) || !in.LoadBuffer("assert(seen == '"+want+"')") {
			t.Fatalf("ScriptRef %d should run %s: %s", spell.ScriptRef, want, log)
		}
	}
	assertDiscarded := func(binding monsterScript) {
		t.Helper()
		if in.PushFunction(binding.event.scriptID) {
			in.State().Pop(1)
			t.Fatalf("function is still registered at ID %d", binding.event.scriptID)
		}
		if got := in.GetScript(binding.event.scriptID); got != "(Unknown script file)" {
			t.Fatalf("discarded function's source is still registered: %s", got)
		}
	}
	sync := func(catalog *datapack.Monsters) {
		t.Helper()
		if got := spells.SyncMonsterSpellScripts(catalog); len(got) != 0 {
			t.Fatalf("warnings during synchronization: %v", got)
		}
	}
	index := root + "/monster/monsters.xml"
	itemCatalog := &items.Catalog{}
	opt := datapack.MonsterOptions{SpellExists: spells.SpellExists, LoadSpellScript: spells.LoadMonsterSpellScript}
	catalog, warnings, err := datapack.LoadMonstersWith(index, itemCatalog, opt)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("initial catalog: %v (%v)", err, warnings)
	}
	sync(catalog)
	old, omitted := catalog.Get("A").Attacks[0], catalog.Get("B").Defenses[0]
	oldBinding, omittedBinding := spells.monsterScripts[old.ScriptRef], spells.monsterScripts[omitted.ScriptRef]
	assertCast(old, "old")
	assertCast(omitted, "omitted")

	write("monster/a.xml", `<monster name="A"><attacks><attack script="new.lua"/></attacks></monster>`)
	write("monster/monsters.xml", `<monsters><monster name="A" file="a.xml"/></monsters>`)
	next, warnings, err := catalog.Reload(index, itemCatalog, opt)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("updated catalog: %v (%v)", err, warnings)
	}
	assertCast(old, "old")
	catalog = next
	sync(catalog)
	fresh := catalog.Get("A").Attacks[0]
	if catalog.Get("B").Defenses[0].ScriptRef != omitted.ScriptRef ||
		spells.monsterScripts[omitted.ScriptRef] != omittedBinding ||
		hooks.castMonsterSpell(caster, nil, old) || len(m.deps.runtime().combats) != 3 {
		t.Fatal("reload should keep the defense of the monster omitted from the index and discard only the replaced binding")
	}
	assertDiscarded(oldBinding)
	assertCast(fresh, "new")
	assertCast(omitted, "omitted")

	if !spells.Reload() || !in.LoadBuffer(`function unrelated() wrong = true; return true end`) ||
		in.GetEvent("unrelated") != oldBinding.event.scriptID {
		t.Fatalf("recreated VM should reuse the stale binding's Lua ID: %s", log)
	}
	write("monster/monsters.xml", "<invalid/>")
	if failed, _, err := catalog.Reload(index, itemCatalog, opt); failed != nil || err == nil {
		t.Fatalf("invalid index should preserve the published catalog: %v (%v)", failed, err)
	}
	sync(catalog)
	if hooks.castMonsterSpell(caster, nil, old) || !in.LoadBuffer("assert(wrong == nil)") {
		t.Fatal("stale reference ran the event that reused its Lua ID")
	}
	assertCast(fresh, "new")
	assertCast(omitted, "omitted")

	rebound := spells.monsterScripts[fresh.ScriptRef]
	write("monster/rejected.xml", `<monster name="C"><attacks><attack script="unpublished.lua"/></attacks><health now="10"/></monster>`)
	write("monster/monsters.xml", `<monsters><monster name="A" file="missing.xml"/><monster name="C" file="rejected.xml"/></monsters>`)
	previousRef := spells.lastMonsterScript
	catalog, _, err = catalog.Reload(index, itemCatalog, opt)
	if err != nil || catalog.Get("A") == nil || len(catalog.Get("A").Attacks) != 0 ||
		catalog.Get("C") != nil || spells.lastMonsterScript == previousRef {
		t.Fatalf("fixture should reset A and read a spell from C before rejecting C: %v", err)
	}
	unpublished := spells.monsterScripts[spells.lastMonsterScript]
	sync(catalog)
	if hooks.castMonsterSpell(caster, nil, fresh) || len(spells.monsterScripts) != 1 {
		t.Fatal("bindings without a published type stayed active")
	}
	assertDiscarded(rebound)
	assertDiscarded(unpublished)
	assertCast(omitted, "omitted")

	write("spells/spells.xml", "<invalid/>")
	write("spells/scripts/omitted.lua", "-- Missing onCastSpell")
	generation := in.StateGeneration()
	if spells.Reload() || in.StateGeneration() != generation {
		t.Fatal("invalid spells.xml should preserve the active VM")
	}
	assertCast(omitted, "omitted")

	write("spells/spells.xml", "<spells/>")
	if !spells.Reload() || in.StateGeneration() == generation {
		t.Fatal("valid spells.xml should recreate the VM")
	}
	warnings = spells.SyncMonsterSpellScripts(catalog)
	if len(warnings) == 0 || !strings.Contains(warnings[len(warnings)-1].Msg, "omitted.lua") ||
		hooks.castMonsterSpell(caster, nil, omitted) {
		t.Fatalf("invalid rebinding should warn and reject the reference: %v", warnings)
	}
	write("spells/scripts/omitted.lua", "local model = createCombatObject(); "+
		"function onCastSpell(cid, var) seen = 'omitted'; return true end")
	sync(catalog)
	assertCast(omitted, "omitted")

	spells.Close()
	spells.Close()
	if in.State() != nil || spells.monsterScripts != nil || spells.runes != nil || spells.instants != nil ||
		len(m.deps.runtime().combats) != 0 || hooks.castMonsterSpell(caster, nil, omitted) {
		t.Fatal("Close retained bindings or templates from the Spells VM")
	}
}
