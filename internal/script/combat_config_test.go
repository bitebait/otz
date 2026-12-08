// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestMonsterSpellRebindRejectsStaleCallback(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "-- fixture")
	writeFixture(t, root, "spells/spells.xml", "<spells/>")
	for _, file := range []string{"a", "b", "c"} {
		writeFixture(t, root, "spells/scripts/"+file+".lua",
			"local model = createCombatObject(); function onCastSpell(cid, var) return true end")
	}
	writeFixture(t, root, "monster/monsters.xml", `<monsters><monster name="Probe" file="probe.xml"/></monsters>`)
	writeFixture(t, root, "monster/probe.xml", `<monster name="Probe"><attacks>
		<attack script="a.lua"/><attack script="b.lua"/><attack script="c.lua"/>
	</attacks></monster>`)

	m, host, log := newMonsterSpellManager(root)
	spells, hooks := m.Spells, NewHooks(m)
	in := spells.Interface()
	t.Cleanup(spells.Close)
	caster := host.add(newFakePlayer(0x40000001, "Monster", testPos))
	catalog, warnings, err := datapack.LoadMonstersWith(root+"/monster/monsters.xml", &items.Catalog{},
		datapack.MonsterOptions{LoadSpellScript: spells.LoadMonsterSpellScript})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("initial catalog: %v (%v)", err, warnings)
	}
	probe := catalog.Get("Probe")
	if probe == nil || len(probe.Attacks) != 3 {
		t.Fatal("initial catalog should publish A, B, and C")
	}
	attacks := probe.Attacks

	writeFixture(t, root, "spells/scripts/a.lua", `
		local model = createCombatObject()
		function onCastSpell(cid, var) calledA = true; return true end
		error("fixture: failed to load A")
	`)
	writeFixture(t, root, "spells/scripts/b.lua", "local model = createCombatObject()")
	writeFixture(t, root, "spells/scripts/c.lua", `
		local model = createCombatObject()
		function onCastSpell(cid, var) calledC = true; return true end
	`)
	generation := in.StateGeneration()
	if !spells.Reload() || in.StateGeneration() == generation {
		t.Fatal("valid spells.xml should recreate the VM before rebinding")
	}
	warnings = spells.SyncMonsterSpellScripts(catalog)
	var rejected []string
	for _, warning := range warnings {
		if strings.HasPrefix(warning.Msg, "Cannot rebind monster spell ") {
			rejected = append(rejected, warning.Msg)
		}
	}
	if len(rejected) != 2 || !strings.Contains(rejected[0], "a.lua") || !strings.Contains(rejected[1], "b.lua") {
		t.Errorf("rebinding should reject A and B in that order: %v", warnings)
	}
	if hooks.castMonsterSpell(caster, nil, attacks[0]) {
		t.Error("A remained callable after failing to load")
	}
	if hooks.castMonsterSpell(caster, nil, attacks[1]) {
		t.Error("B had no onCastSpell and captured A's callback")
	}
	if !hooks.castMonsterSpell(caster, nil, attacks[2]) ||
		!in.LoadBuffer("assert(calledA == nil and calledC == true)") {
		t.Errorf("only C's valid callback should run: %s", log)
	}

	a := datapack.MonsterSpell{Kind: datapack.MonsterSpellScripted, Script: "a.lua"}
	if ok, _ := spells.LoadMonsterSpellScript(&a); ok || a.ScriptRef != 0 ||
		!in.LoadBuffer("assert(onCastSpell == nil)") {
		t.Error("direct load should reject A and remove the handler left behind by the failure")
	}
	if !in.LoadBuffer("function onCastSpell() return true end") {
		t.Fatal("fixture for the leftover handler")
	}
	b := datapack.MonsterSpell{Kind: datapack.MonsterSpellScripted, Script: "b.lua"}
	if ok, _ := spells.LoadMonsterSpellScript(&b); ok || b.ScriptRef != 0 {
		t.Error("loading B directly should reject the leftover handler in the VM")
	}
}

func TestMonsterSpellVariants(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "lib/base.lua", "VARIANT_NUMBER = 1; VARIANT_POSITION = 2")
	writeFixture(t, root, "spells/scripts/combat.lua",
		"serial = (serial or 0) + 1; local id = serial; local combat = createCombatObject(); "+
			"function onCastSpell(cid, var) seen = {cid, var.type, var.number, id}; return true end")
	writeFixture(t, root, "spells/scripts/area.lua",
		"local combat = createCombatObject(); setCombatArea(combat, createCombatArea({{3}})); "+
			"function onCastSpell(cid, var) area = var.pos; return true end")
	m, host, log := newMonsterSpellManager(root)
	hooks := NewHooks(m)
	in := m.Spells.Interface()
	caster := host.add(newFakePlayer(0x40000001, "Monster", position.New(0, 100, 7)))
	caster.dir = position.WEST
	target := host.add(newFakePlayer(0x10000001, "Player", testPos))
	first := datapack.MonsterSpell{Kind: datapack.MonsterSpellScripted, Script: "combat.lua", MinCombatValue: -7, MaxCombatValue: -17}
	second := first
	ok1, warnings1 := m.Spells.LoadMonsterSpellScript(&first)
	ok2, warnings2 := m.Spells.LoadMonsterSpellScript(&second)
	if !ok1 || len(warnings1) != 0 || !ok2 || len(warnings2) != 0 || first.ScriptRef == second.ScriptRef {
		t.Fatalf("loading two definitions: %v, %v", warnings1, warnings2)
	}
	if got := m.Spells.monsterScripts[first.ScriptRef].combat.combat.Formula; got != (world.CombatFormula{
		Type: world.FORMULA_VALUE, MinA: -7, MaxA: -17,
	}) {
		t.Fatalf("loaded combat formula: %+v", got)
	}
	if !hooks.castMonsterSpell(caster, target, first) ||
		!in.LoadBuffer("assert(seen[1] == 1073741825 and seen[2] == VARIANT_NUMBER and seen[3] == 268435457 and seen[4] == 1)") ||
		!hooks.castMonsterSpell(caster, target, second) || !in.LoadBuffer("assert(seen[4] == 2)") {
		t.Fatalf("variants and unique references: %s", log)
	}
	area := datapack.MonsterSpell{Kind: datapack.MonsterSpellScripted, Script: "area.lua", NeedDirection: true}
	ok, warnings := m.Spells.LoadMonsterSpellScript(&area)
	if !ok || len(warnings) != 0 || !hooks.castMonsterSpell(caster, target, area) ||
		!in.LoadBuffer("assert(area.x == 65535 and area.y == 100 and area.z == 7)") {
		t.Fatalf("area variant at the edge: %s", log)
	}
	m.Spells.clear()
	if hooks.castMonsterSpell(caster, target, first) {
		t.Fatal("reference from the previous VM was accepted after reload")
	}

	doc, err := tools.ParseXML("cast.xml", []byte("<event type=\"cast\" name=\"Veto\" event=\"buffer\"><![CDATA[_result = false]]></event>"))
	if err != nil || !m.CreatureEvents.ParseEventNode(doc.Root, root+"/", false) {
		t.Fatalf("onCast event: %v, %s", err, log)
	}
	caster.RegisterEvent("Veto")
	if hooks.castMonsterSpell(caster, target, datapack.MonsterSpell{Kind: datapack.MonsterSpellMelee, IsCombatSpell: true}) {
		t.Fatal("onCast allowed a vetoed native spell")
	}
}

func TestCombatAreaReplacement(t *testing.T) {
	type cell = [2]uint16
	directions := []struct {
		dir    position.Direction
		dx, dy int
		center cell
		hits   []cell
	}{
		{position.NORTH, 0, -4, cell{0, 2}, []cell{{0, 0}, {1, 1}, {1, 3}}},
		{position.SOUTH, 0, 4, cell{3, 3}, []cell{{2, 2}, {2, 4}, {3, 5}}},
		{position.EAST, 4, 0, cell{3, 3}, []cell{{1, 3}, {2, 2}, {4, 2}}},
		{position.WEST, -4, 0, cell{3, 3}, []cell{{2, 4}, {4, 4}, {5, 3}}},
		{position.NORTHWEST, -4, -4, cell{0, 2}, []cell{{0, 1}, {0, 3}, {1, 0}, {1, 3}}},
		{position.NORTHEAST, 4, -4, cell{0, 1}, []cell{{0, 0}, {0, 2}, {1, 0}, {1, 3}}},
		{position.SOUTHWEST, -4, 4, cell{1, 2}, []cell{{0, 0}, {0, 3}, {1, 1}, {1, 3}}},
		{position.SOUTHEAST, 4, 4, cell{1, 5}, []cell{{0, 4}, {0, 7}, {1, 4}, {1, 6}}},
	}
	for _, tc := range []struct{ name, diagonal string }{
		{"cardinal directions only", ""}, {"with diagonals", ", {{0,1,2,1},{1,0,0,1}}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(t)
			g := w.host.g
			def := npcProbeDefinition(t, "")
			g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
			caster, loaded := g.CreateNPC(def.Name(), testPos)
			if !loaded || caster == 0 {
				t.Fatal("missing caster on the map")
			}
			w.assemble(t, `shared = createCombatArea({{1,0,2,0},{0,1,0,1}}`+tc.diagonal+`)
				replacement = createCombatArea({{3}})
				first, second = createCombatObject(), createCombatObject()
				assert(setCombatArea(first, shared))
				assert(setCombatArea(second, shared))`)
			rt := w.d.runtime()
			first := &rt.combats[w.globalNum(t, "first")].combat
			second := &rt.combats[w.globalNum(t, "second")].combat
			shared := w.globalNum(t, "shared")
			withDiagonals := tc.diagonal != ""
			checkTiles := func(c world.Combat, target position.Position, want []position.Position) {
				t.Helper()
				var trace combatTileTrace
				c.Params.Tile = &trace
				if !g.DoCombat(caster, &c, world.CombatVariant{Kind: world.VARIANT_POSITION, Pos: target}) || !slices.Equal(trace, want) {
					t.Fatalf("target %v: tiles %v, want %v", target, trace, want)
				}
			}
			checkShared := func(c world.Combat) {
				t.Helper()
				area := reflect.ValueOf(c.Area).Elem()
				matrices := area.FieldByName("areas")
				count := 4
				if withDiagonals {
					count = 8
				}
				if area.FieldByName("hasExtArea").Bool() != withDiagonals || matrices.Len() != count {
					t.Fatalf("extended area=%v, matrices=%d, want %d", withDiagonals, matrices.Len(), count)
				}
				for i, dir := range directions {
					matrix := matrices.MapIndex(reflect.ValueOf(dir.dir))
					want := dir
					if i >= count {
						if matrix.IsValid() {
							t.Fatalf("unexpected diagonal matrix for %v", dir.dir)
						}
						want = directions[2]
						if dir.dx < 0 {
							want = directions[3]
						}
					} else {
						if !matrix.IsValid() || matrix.IsNil() {
							t.Fatalf("missing matrix for %v", dir.dir)
						}
						m := matrix.Elem()
						rows, cols := int(m.FieldByName("rows").Int()), int(m.FieldByName("cols").Int())
						wantRows, wantCols := 8, 8
						if dir.dir == position.NORTH || dir.dir == position.NORTHWEST {
							wantRows, wantCols = 2, 4
						}
						center := cell{uint16(m.FieldByName("centerY").Uint()), uint16(m.FieldByName("centerX").Uint())}
						if rows != wantRows || cols != wantCols || center != want.center {
							t.Fatalf("%v: dimensions %d×%d, center %v; want %d×%d, %v", dir.dir, rows, cols, center, wantRows, wantCols, want.center)
						}
						var hits []cell
						data := m.FieldByName("data")
						for y := range rows {
							for x := range cols {
								if data.Index(y).Index(x).Bool() {
									hits = append(hits, cell{uint16(y), uint16(x)})
								}
							}
						}
						if !slices.Equal(hits, want.hits) {
							t.Fatalf("%v: cells %v, want %v", dir.dir, hits, want.hits)
						}
					}
					target := position.New(uint16(int(testPos.X)+dir.dx), uint16(int(testPos.Y)+dir.dy), testPos.Z)
					var tiles []position.Position
					for _, hit := range want.hits {
						tiles = append(tiles, position.New(target.X-want.center[1]+hit[1], target.Y-want.center[0]+hit[0], target.Z))
					}
					checkTiles(c, target, tiles)
				}
			}

			checkShared(*first)
			checkShared(*second)
			w.assemble(t, `assert(setCombatArea(first, replacement))`)
			for _, dir := range directions {
				target := position.New(uint16(int(testPos.X)+dir.dx), uint16(int(testPos.Y)+dir.dy), testPos.Z)
				checkTiles(*first, target, []position.Position{target})
			}
			checkShared(*second)
			checkShared(world.Combat{Area: rt.areas[shared], Params: world.NewCombatParams()})
			w.assemble(t, `assert(setCombatArea(first, shared))`)
			checkShared(*first)
		})
	}
}

func TestCombatCallbackRegistryLifetime(t *testing.T) {
	w := newTestWorld(t)
	spells := w.m.Spells
	reload := func() {
		t.Helper()
		if !spells.Reload() {
			t.Fatal(w.log.String())
		}
	}
	reload()
	w.assemble(t, `model = createCombatObject()
		area = createCombatArea({{3}})
		condition = createConditionObject(CONDITION_HASTE, 1234)
		function values() return 10, 11 end
		assert(setCombatArea(model, area))
		assert(setCombatCondition(model, condition))
		assert(setCombatCallback(model, CALLBACK_PARAM_LEVELMAGICVALUE, "values"))`)
	modelID, areaID, conditionID := w.globalNum(t, "model"), w.globalNum(t, "area"), w.globalNum(t, "condition")
	rt := w.d.runtime()
	oldModel := rt.combats[modelID]
	old := oldModel.combat.Params.Value.(*valueCallback)
	if a, b, ok := old.Call(nil, []float64{1, 2}); !ok || a != 10 || b != 11 {
		t.Fatalf("original callback: %v, %v, %v", a, b, ok)
	}
	actions := w.m.Actions.Interface()
	actions.State().SetGlobal("oldModel", lua.LNumber(modelID))
	if !actions.LoadBuffer(`assert(doCombat(0, oldModel, positionToVariant({x = 100, y = 100, z = 7})))`) {
		t.Fatal(w.log.String())
	}
	retained := w.lastCombat(t).combat.Params.Value
	if retained != old {
		t.Fatal("loaded template was inaccessible to the Actions VM")
	}

	reload()
	w.assemble(t, `fresh = createCombatObject()
		function values() called = (called or 0) + 1; return 20, 21 end
		assert(setCombatCallback(fresh, CALLBACK_PARAM_LEVELMAGICVALUE, "values"))`)
	fresh := rt.combats[w.globalNum(t, "fresh")].combat.Params.Value.(*valueCallback)
	if old.id != fresh.id || old.iface != fresh.iface || old.generation == 0 ||
		old.generation == fresh.generation || fresh.generation != fresh.iface.StateGeneration() {
		t.Fatalf("fixture ID and generation: old %d/%d, new %d/%d", old.id, old.generation, fresh.id, fresh.generation)
	}
	if _, exists := rt.conditions[conditionID]; exists || rt.combats[modelID] != nil || rt.areas[areaID] != nil {
		t.Fatal("reload retained the previous registration")
	}
	if !actions.LoadBuffer(`assert(not doCombat(0, oldModel, positionToVariant({x = 100, y = 100, z = 7})))`) {
		t.Fatal(w.log.String())
	}
	if a, b, ok := retained.Call(nil, []float64{1, 2}); ok || a != 0 || b != 0 || w.global("called") != lua.LNil || w.d.Stack.Depth() != 0 {
		t.Fatalf("old callback ran in the new VM: %v, %v, %v; calls %v", a, b, ok, w.global("called"))
	}
	if a, b, ok := fresh.Call(nil, []float64{1, 2}); !ok || a != 20 || b != 21 || w.global("called") != lua.LNumber(1) {
		t.Fatalf("current VM callback: %v, %v, %v; calls %v", a, b, ok, w.global("called"))
	}

	fresh.iface.Close()
	if a, b, ok := fresh.Call(nil, []float64{1, 2}); ok || a != 0 || b != 0 ||
		fresh.iface.StateGeneration() != 0 || w.d.Stack.Depth() != 0 {
		t.Fatalf("callback after Close: %v, %v, %v; generation %d", a, b, ok, fresh.iface.StateGeneration())
	}

	w.m.DiscardCombatRegistry()
	w.m.DiscardCombatRegistry()
	if rt.combats != nil || rt.areas != nil || rt.conditions != nil {
		t.Fatalf("registry entries after discard: %d combat objects, %d areas, %d conditions", len(rt.combats), len(rt.areas), len(rt.conditions))
	}
}

func TestCombatAreaAPI(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		areaA = createCombatArea({{1, 1, 1}, {0, 3, 0}})
		areaB = createCombatArea({{1, 3}}, {{0, 1}, {3, 0}})
		areaNil = createCombatArea(nil)
		areaBad = createCombatArea({1, 2})
		areaEmpty = createCombatArea({})
		combatA = createCombatObject()
		setOK = setCombatArea(combatA, areaA)
	`)
	a, b := w.globalNum(t, "areaA"), w.globalNum(t, "areaB")
	if b != a+1 {
		t.Fatalf("area IDs: %d and %d, want increasing IDs", a, b)
	}
	for _, name := range []string{"areaNil", "areaBad", "areaEmpty"} {
		if w.global(name) != lua.LFalse {
			t.Errorf("%s = %v, want false", name, w.global(name))
		}
	}
	rt := w.d.runtime()
	if !reflect.DeepEqual(rt.areas[a], world.NewCombatArea([][]uint32{{1, 1, 1}, {0, 3, 0}}, nil)) ||
		!reflect.DeepEqual(rt.areas[b], world.NewCombatArea([][]uint32{{1, 3}}, [][]uint32{{0, 1}, {3, 0}})) {
		t.Fatal("registered geometry differs from NewCombatArea")
	}
	if w.global("setOK") != lua.LTrue {
		t.Fatal("setCombatArea returned false for a valid ID")
	}

	if got := w.castBody(t, `
		assert(createCombatArea({{3}}) == false)
		assert(setCombatArea(combatA, areaA) == false)
		assert(doCombat(cid, combatA, var))
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "This function can only be used while loading the script.") != 2 {
		t.Fatalf("setup at runtime: %v, log: %s", got, w.log.String())
	}
	if w.lastCombat(t).combat.Area != rt.areas[a] {
		t.Fatalf("Combat passed to World has no area: %+v", w.lastCombat(t).combat.Area)
	}

	w.assemble(t, `bad = setCombatArea(combatA, 999999) ; badCombat = setCombatArea(777777, areaA)`)
	if w.global("bad") != lua.LFalse || w.global("badCombat") != lua.LFalse ||
		!strings.Contains(w.log.String(), "Area not found") || !strings.Contains(w.log.String(), "Combat not found") {
		t.Fatalf("invalid ID: %v %v, log: %s", w.global("bad"), w.global("badCombat"), w.log.String())
	}
}

func TestSetCombatParam(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		fresh = createCombatObject()
		full = createCombatObject()
		results = {}
		for key, value in pairs({
			[COMBAT_PARAM_TYPE] = COMBAT_FIREDAMAGE, [COMBAT_PARAM_EFFECT] = CONST_ME_HITBYFIRE,
			[COMBAT_PARAM_DISTANCEEFFECT] = CONST_ANI_FIRE, [COMBAT_PARAM_BLOCKSHIELD] = 1,
			[COMBAT_PARAM_BLOCKARMOR] = 1, [COMBAT_PARAM_TARGETCASTERORTOPMOST] = 1,
			[COMBAT_PARAM_AGGRESSIVE] = 0, [COMBAT_PARAM_DISPEL] = CONDITION_PARALYZE,
			[COMBAT_PARAM_USECHARGES] = 0, [COMBAT_PARAM_TARGETPLAYERSORSUMMONS] = 1,
			[COMBAT_PARAM_DIFFERENTAREADAMAGE] = 1, [COMBAT_PARAM_HITEFFECT] = 77, [COMBAT_PARAM_HITCOLOR] = 180,
			[99] = 5,
		}) do
			results[key] = setCombatParam(full, key, value)
		end
		withItem = createCombatObject()
		itemResult = setCombatParam(withItem, COMBAT_PARAM_CREATEITEM, 1487)
	`)
	results := w.global("results").(*lua.LTable)
	for _, key := range []int{1, 2, 3, 4, 5, 6, 8, 9, 10, 11, 12, 13, 14, 99} {
		if results.RawGetInt(key) != lua.LTrue {
			t.Errorf("setCombatParam(key %d) = %v, want true", key, results.RawGetInt(key))
		}
	}
	w.mustCast(t, `
		assert(doCombat(cid, fresh, var))
		assert(doCombat(cid, full, var))
	`)
	want := world.NewCombatParams()
	if got := w.host.combats[0].combat.Params; !reflect.DeepEqual(got, want) {
		t.Fatalf("constructor defaults: %+v", got)
	}
	want.Type, want.Impact, want.Distance = enums.COMBAT_FIREDAMAGE, uint8(enums.MAGIC_EFFECT_HITBY_FIRE), uint8(enums.SHOOT_EFFECT_FIRE)
	want.BlockedByShield, want.BlockedByArmor, want.TargetCasterOrTopMost = true, true, true
	want.Aggressive, want.UseCharges = false, false
	want.Dispel, want.TargetPlayersOrSummons, want.DifferentAreaDamage = 32, true, true
	want.HitEffect, want.HitColor = 77, 180
	if got := w.host.combats[1].combat.Params; !reflect.DeepEqual(got, want) {
		t.Fatalf("14 keys:\n got  %+v\n want %+v", got, want)
	}

	if w.global("itemResult") != lua.LTrue {
		t.Fatal("CREATEITEM should be accepted during load")
	}
	w.host.combats = nil
	if got := w.castBody(t, `assert(doCombat(cid, withItem, var))`); got != enums.RET_NOERROR || len(w.host.combats) != 1 ||
		w.host.combats[0].combat.Params.CreateItem != 1487 {
		t.Fatalf("CREATEITEM: %v, combats %+v, log: %s", got, w.host.combats, w.log.String())
	}

	if got := w.castBody(t, `assert(setCombatParam(full, COMBAT_PARAM_TYPE, COMBAT_ICEDAMAGE) == false) assert(doCombat(cid, full, var))`); got != enums.RET_NOERROR {
		t.Fatalf("setCombatParam at runtime: %v, log: %s", got, w.log.String())
	}
	if w.lastCombat(t).combat.Params.Type != enums.COMBAT_FIREDAMAGE {
		t.Fatal("setCombatParam changed the template outside loading")
	}
}

func TestSetCombatFormula(t *testing.T) {
	w := newTestWorld(t)
	cfg := w.d.Config.(*config.Config)
	level, magic := cfg.Double(config.FormulaLevel), cfg.Double(config.FormulaMagic)
	w.assemble(t, `
		f6, f8, f10, f11, f12, f7, f9 = createCombatObject(), createCombatObject(), createCombatObject(),
			createCombatObject(), createCombatObject(), createCombatObject(), createCombatObject()
		r6 = setCombatFormula(f6, COMBAT_FORMULA_LEVELMAGIC, -1, 2, -3, 4)
		r8 = setCombatFormula(f8, COMBAT_FORMULA_SKILL, 1, 2, 3, 4, 10, 20)
		r10 = setCombatFormula(f10, COMBAT_FORMULA_LEVELMAGIC, -1, 0, -1, 0, 5, 6, 1.2, 2)
		r11 = setCombatFormula(f11, COMBAT_FORMULA_DAMAGE, 1, 2, 3, 4, 5, 6, 7, 8, -9)
		r12 = setCombatFormula(f12, COMBAT_FORMULA_LEVELMAGIC, -1, 0, -1, 0, 5, 6, 1.2, 2, -3, -4)
		r7 = setCombatFormula(f7, COMBAT_FORMULA_LEVELMAGIC, 1, 2, 3, 4, 5)
		r9 = setCombatFormula(f9, COMBAT_FORMULA_LEVELMAGIC, 1, 2, 3, 4, 5, 6, 7)
		rBad = setCombatFormula(98765, COMBAT_FORMULA_SKILL, 1, 2, 3, 4)
	`)
	if !strings.Contains(w.log.String(), "Combat not found") {
		t.Fatalf("nonexistent combat: %s", w.log.String())
	}
	for _, name := range []string{"r6", "r8", "r10", "r11", "r12"} {
		if w.global(name) != lua.LTrue {
			t.Errorf("%s = %v, want true", name, w.global(name))
		}
	}
	for _, name := range []string{"r7", "r9", "rBad"} {
		if w.global(name) != lua.LFalse {
			t.Errorf("%s = %v, want false", name, w.global(name))
		}
	}
	w.mustCast(t, `
		for _, c in ipairs({f6, f8, f10, f11, f12}) do assert(doCombat(cid, c, var)) end
	`)
	want := []world.CombatFormula{
		{Type: 1, MinA: -1, MinB: 2, MaxA: -3, MaxB: 4, MinL: level, MaxL: level, MinM: magic, MaxM: magic},
		{Type: 2, MinA: 1, MinB: 2, MaxA: 3, MaxB: 4, MinL: 10, MaxL: 20, MinM: magic, MaxM: magic},
		{Type: 1, MinA: -1, MinB: 0, MaxA: -1, MaxB: 0, MinL: 5, MaxL: 6, MinM: 1.2, MaxM: 2},
		{Type: 3, MinA: 1, MinB: 2, MaxA: 3, MaxB: 4, MinL: 5, MaxL: 6, MinM: 7, MaxM: 8, MinC: -9},
		{Type: 1, MinA: -1, MinB: 0, MaxA: -1, MaxB: 0, MinL: 5, MaxL: 6, MinM: 1.2, MaxM: 2, MinC: -3, MaxC: -4},
	}
	for i, f := range want {
		if got := w.host.combats[i].combat.Formula; got != f {
			t.Errorf("formula %d:\n got  %+v\n want %+v", i, got, f)
		}
	}
}

func TestHitParamsKeepWholeValue(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		wide, edge, unk = createCombatObject(), createCombatObject(), createCombatObject()
		setCombatParam(wide, COMBAT_PARAM_HITEFFECT, 0x1FFFF)
		setCombatParam(wide, COMBAT_PARAM_HITCOLOR, 0x10100)
		setCombatParam(edge, COMBAT_PARAM_HITEFFECT, 0xFE)
		setCombatParam(edge, COMBAT_PARAM_HITCOLOR, 180)
		setCombatParam(unk, COMBAT_PARAM_HITEFFECT, 0xFFFF)
		setCombatParam(unk, COMBAT_PARAM_HITCOLOR, 256)
	`)
	w.mustCast(t, `assert(doCombat(cid, wide, var)) assert(doCombat(cid, edge, var)) assert(doCombat(cid, unk, var))`)
	emits := func(p world.CombatParams) (effect, color bool) {
		return p.HitEffect != uint16(enums.MAGIC_EFFECT_UNKNOWN) && p.HitEffect < uint16(enums.MAGIC_EFFECT_NONE),
			p.HitColor != uint16(enums.COLOR_UNKNOWN) && p.HitColor < uint16(enums.COLOR_NONE)
	}
	wide, edge, unk := w.host.combats[0].combat.Params, w.host.combats[1].combat.Params, w.host.combats[2].combat.Params
	if e, c := emits(wide); e || c || wide.HitEffect == uint16(enums.MAGIC_EFFECT_UNKNOWN) || wide.HitColor == uint16(enums.COLOR_UNKNOWN) {
		t.Errorf("0x1FFFF and 0x10100 must neither become UNKNOWN nor be emitted: %+v", wide)
	}
	if e, c := emits(edge); !e || !c || edge.HitEffect != 0xFE || edge.HitColor != 180 {
		t.Errorf("values within range pass through unchanged: %+v", edge)
	}
	if e, c := emits(unk); e || c || unk.HitEffect != 0xFFFF || unk.HitColor != 256 {
		t.Errorf("UNKNOWN values stay UNKNOWN and use the default for their type: %+v", unk)
	}
}

func TestCombatCallbacks(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		seen = {}
		function onValues(cid, level, magic) seen.values = {cid, level, magic} return level * 2, magic * 3 end
		function onTile(cid, pos) seen.tile = {cid = cid, x = pos.x, y = pos.y, z = pos.z, stackpos = pos.stackpos} end
		function onTarget(cid, target) seen.target = {cid, target} error("target callback return and error are ignored") end
		function onBroken(cid, level, magic) error("script failure") end
		function onSkill(cid, level, skill, attack, factor) return -1.5, -2.5 end

		magicCombat, tileCombat, targetCombat, brokenCombat, skillCombat = createCombatObject(), createCombatObject(),
			createCombatObject(), createCombatObject(), createCombatObject()
		okMagic = setCombatCallback(magicCombat, CALLBACK_PARAM_LEVELMAGICVALUE, "onValues")
		okTile = setCombatCallback(tileCombat, CALLBACK_PARAM_TARGETTILE, "onTile")
		okTarget = setCombatCallback(targetCombat, CALLBACK_PARAM_TARGETCREATURE, "onTarget")
		okBroken = setCombatCallback(brokenCombat, CALLBACK_PARAM_LEVELMAGICVALUE, "onBroken")
		okSkill = setCombatCallback(skillCombat, CALLBACK_PARAM_SKILLVALUE, "onSkill")
		badKey = setCombatCallback(createCombatObject(), 9, "onValues")
		zeroKey = setCombatCallback(createCombatObject(), 0, "onValues")
		noFunction = setCombatCallback(createCombatObject(), 1, "naoExiste")
		noCombat = setCombatCallback(424242, 1, "onValues")
	`)
	for _, name := range []string{"okMagic", "okTile", "okTarget", "okBroken", "okSkill"} {
		if w.global(name) != lua.LTrue {
			t.Errorf("%s = %v, want true", name, w.global(name))
		}
	}
	for _, name := range []string{"badKey", "zeroKey", "noFunction", "noCombat"} {
		if w.global(name) != lua.LFalse {
			t.Errorf("%s = %v, want false", name, w.global(name))
		}
	}
	for _, text := range []string{"Combat::setCallback - Unknown callback type: 9", "9 is not a valid callback key.",
		"0 is not a valid callback key.", "Cannot load callback", "Combat not found"} {
		if !strings.Contains(w.log.String(), text) {
			t.Errorf("log missing %q: %s", text, w.log.String())
		}
	}
	if got := w.castBody(t, `
		assert(doCombat(cid, magicCombat, var)) assert(doCombat(cid, tileCombat, var)) assert(doCombat(cid, targetCombat, var))
		assert(doCombat(cid, brokenCombat, var)) assert(doCombat(cid, skillCombat, var))
		assert(setCombatCallback(magicCombat, 1, "onValues") == false)
	`); got != enums.RET_NOERROR || !strings.Contains(w.log.String(), "This function can only be used while loading the script.") {
		t.Fatalf("callbacks: %v, log: %s", got, w.log.String())
	}
	at := func(i int) world.CombatParams { return w.host.combats[i].combat.Params }
	magic, tile, target, broken, skill := at(0).Value, at(1).Tile, at(2).Target, at(3).Value, at(4).Value
	if magic == nil || magic.Formula() != world.FORMULA_LEVELMAGIC || skill == nil || skill.Formula() != world.FORMULA_SKILL ||
		tile == nil || target == nil || broken == nil {
		t.Fatalf("World did not receive the callbacks: %+v", w.host.combats)
	}

	if r1, r2, ok := magic.Call(nil, []float64{35, 12}); !ok || r1 != 70 || r2 != 36 {
		t.Errorf("ValueCallback = %v, %v, %v", r1, r2, ok)
	}
	if got := w.m.Spells.Interface().State().GetGlobal("seen").(*lua.LTable).RawGetString("values").(*lua.LTable); got.RawGetInt(1) != lua.LNumber(w.p.id) ||
		got.RawGetInt(2) != lua.LNumber(35) || got.RawGetInt(3) != lua.LNumber(12) {
		t.Errorf("ValueCallback arguments: %v", got)
	}
	if r1, r2, ok := skill.Call(nil, []float64{35, 10, 14, 1}); !ok || r1 != -1 || r2 != -2 {
		t.Errorf("SKILL = %v, %v, %v", r1, r2, ok)
	}
	w.log.Reset()
	if _, _, ok := broken.Call(nil, []float64{1, 1}); ok || !strings.Contains(w.log.String(), "script failure") {
		t.Errorf("ValueCallback error: ok=%v, log: %q", ok, w.log.String())
	}

	caster, victim := new(world.Creature), new(world.Creature)
	w.host.wrapped = map[*world.Creature]*fakeUnit{caster: w.p, victim: w.host.add(newFakePlayer(0x10000002, "Alvo", testPos))}
	tile.OnTile(caster, position.New(7, 8, 9))
	seen := w.m.Spells.Interface().State().GetGlobal("seen").(*lua.LTable)
	if got := seen.RawGetString("tile").(*lua.LTable); got.RawGetString("cid") != lua.LNumber(w.p.id) || got.RawGetString("x") != lua.LNumber(7) ||
		got.RawGetString("y") != lua.LNumber(8) || got.RawGetString("z") != lua.LNumber(9) || got.RawGetString("stackpos") != lua.LNumber(0) {
		t.Errorf("TileCallback: %v", got)
	}
	tile.OnTile(nil, position.New(1, 2, 3))
	if got := seen.RawGetString("tile").(*lua.LTable); got.RawGetString("cid") != lua.LNumber(0) {
		t.Errorf("TileCallback without a caster: %v", got)
	}
	w.log.Reset()
	target.OnTarget(caster, victim)
	if got := seen.RawGetString("target").(*lua.LTable); got.RawGetInt(1) != lua.LNumber(w.p.id) || got.RawGetInt(2) != lua.LNumber(0x10000002) {
		t.Errorf("TargetCallback: %v", got)
	}
	if !strings.Contains(w.log.String(), "target callback return and error") {
		t.Errorf("TargetCallback error was missing from the log: %q", w.log.String())
	}

	if !w.m.Spells.Reload() {
		t.Fatal(w.log.String())
	}
	w.log.Reset()
	if _, _, ok := magic.Call(nil, []float64{1, 1}); ok || w.log.Len() != 0 {
		t.Errorf("callback from the reloaded VM: ok=%v, log: %q", ok, w.log.String())
	}
	tile.OnTile(caster, position.New(1, 1, 1))
	target.OnTarget(caster, victim)
	if w.log.Len() != 0 {
		t.Errorf("tile and target callbacks after reload: %q", w.log.String())
	}
}

func TestValueCallbackReturnsPopNumber(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		function onBool() return true, false end
		function onString() return "12.9", "x" end
		function onNothing() end
		function onWrap() return 4294967297, -2147483649 end
		function onNegative() return -3.9, 3.9 end
		bool, text, nothing, wrap, negative = createCombatObject(), createCombatObject(), createCombatObject(), createCombatObject(), createCombatObject()
		setCombatCallback(bool, CALLBACK_PARAM_LEVELMAGICVALUE, "onBool")
		setCombatCallback(text, CALLBACK_PARAM_LEVELMAGICVALUE, "onString")
		setCombatCallback(nothing, CALLBACK_PARAM_LEVELMAGICVALUE, "onNothing")
		setCombatCallback(wrap, CALLBACK_PARAM_LEVELMAGICVALUE, "onWrap")
		setCombatCallback(negative, CALLBACK_PARAM_LEVELMAGICVALUE, "onNegative")
	`)
	w.mustCast(t, `for _, c in ipairs({bool, text, nothing, wrap, negative}) do assert(doCombat(cid, c, var)) end`)
	for i, want := range [][2]float64{{1, 0}, {12, 0}, {0, 0}, {1, 2147483647}, {-3, 3}} {
		r1, r2, ok := w.host.combats[i].combat.Params.Value.Call(nil, []float64{1, 1})
		if !ok || r1 != want[0] || r2 != want[1] {
			t.Errorf("callback %d: %v, %v, %v; want %v", i, r1, r2, ok, want)
		}
	}
}

func TestCallbackStackOverflowText(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		function f() end
		value, tile, target = createCombatObject(), createCombatObject(), createCombatObject()
		setCombatCallback(value, CALLBACK_PARAM_LEVELMAGICVALUE, "f")
		setCombatCallback(tile, CALLBACK_PARAM_TARGETTILE, "f")
		setCombatCallback(target, CALLBACK_PARAM_TARGETCREATURE, "f")
	`)
	w.mustCast(t, `for _, c in ipairs({value, tile, target}) do assert(doCombat(cid, c, var)) end`)
	at := func(i int) world.CombatParams { return w.host.combats[i].combat.Params }
	stack := w.d.Stack
	for stack.Reserve() {
	}
	w.log.Reset()
	if _, _, ok := at(0).Value.Call(nil, []float64{1, 1}); ok {
		t.Error("ValueCallback should fail when the stack is full")
	}
	at(1).Tile.OnTile(nil, position.New(1, 1, 1))
	at(2).Target.OnTarget(nil, new(world.Creature))
	for stack.Depth() != 0 {
		stack.Release()
	}
	for _, want := range []string{
		"[Error - ValueCallback::getMinMaxValues] Callstack overflow.",
		"[Error - TileCallback::onTileCombat] Call stack overflow.",
		"[Error - TargetCallback::onTargetCombat] Call stack overflow.",
	} {
		if !strings.Contains(w.log.String(), want) {
			t.Errorf("log missing %q: %s", want, w.log.String())
		}
	}
}

func TestCallbackInstalledBeforeLoad(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		value, tile, target = createCombatObject(), createCombatObject(), createCombatObject()
		setCombatFormula(value, COMBAT_FORMULA_LEVELMAGIC, -1, 0, -1, 0, 5, 5, 1.2, 2)
		rValue = setCombatCallback(value, CALLBACK_PARAM_SKILLVALUE, "naoExiste")
		rTile = setCombatCallback(tile, CALLBACK_PARAM_TARGETTILE, "naoExiste")
		rTarget = setCombatCallback(target, CALLBACK_PARAM_TARGETCREATURE, "naoExiste")
	`)
	for _, name := range []string{"rValue", "rTile", "rTarget"} {
		if w.global(name) != lua.LFalse {
			t.Errorf("%s = %v, want false", name, w.global(name))
		}
	}
	if strings.Count(w.log.String(), "Cannot load callback") != 3 {
		t.Errorf("log: %s", w.log.String())
	}
	w.mustCast(t, `for _, c in ipairs({value, tile, target}) do assert(doCombat(cid, c, var)) end`)
	at := func(i int) world.CombatParams { return w.host.combats[i].combat.Params }
	if at(0).Value == nil || at(0).Value.Formula() != world.FORMULA_SKILL || at(1).Tile == nil || at(2).Target == nil {
		t.Fatalf("callback slots should be installed even when callback lookup fails: %+v", w.host.combats)
	}
	w.log.Reset()
	if _, _, ok := at(0).Value.Call(nil, []float64{1, 1, 1, 1}); ok || !strings.Contains(w.log.String(), "attempt to call a") {
		t.Errorf("ValueCallback outside loading: ok=%v, log: %q", ok, w.log.String())
	}
	w.log.Reset()
	at(1).Tile.OnTile(nil, position.New(1, 1, 1))
	at(2).Target.OnTarget(nil, new(world.Creature))
	if strings.Count(w.log.String(), "attempt to call a") != 2 {
		t.Errorf("Tile and Target callbacks outside loading: %q", w.log.String())
	}
}
