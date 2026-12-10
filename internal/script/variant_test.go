// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestVariantStringStopsAtNUL(t *testing.T) {
	L := lua.NewState()
	defer L.Close()

	for _, tc := range []struct{ text, want string }{
		{"abc", "abc"},
		{"a\x00b\x00c", "a"},
		{"\x00abc", ""},
	} {
		pushVariant(L, luaVariant{kind: variantString, text: tc.text})
		got := L.GetField(L.Get(-1), "string")
		L.Pop(1)
		if got != lua.LString(tc.want) {
			t.Errorf("var.string for %q = %q, want %q", tc.text, got.String(), tc.want)
		}
	}
}

type luaTableField struct {
	key   lua.LString
	value lua.LValue
}

func assertLuaTableFields(t *testing.T, table *lua.LTable, fields ...luaTableField) {
	t.Helper()
	var key lua.LValue = lua.LNil
	for _, field := range fields {
		var value lua.LValue
		key, value = table.Next(key)
		if key != field.key || value != field.value {
			t.Fatalf("field %s = %v (%T), want %s = %v (%T)", key, value, value, field.key, field.value, field.value)
		}
	}
	if key, _ := table.Next(key); key != lua.LNil {
		t.Errorf("unexpected field %s", key)
	}
}

func TestPushVariantFields(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)

	for _, tc := range []struct {
		name     string
		variant  luaVariant
		fields   []luaTableField
		position []luaTableField
	}{
		{name: "none", variant: luaVariant{kind: variantNone}},
		{
			name:    "number",
			variant: luaVariant{kind: variantNumber, number: 42},
			fields:  []luaTableField{{"number", lua.LNumber(42)}},
		},
		{
			name:    "zero number",
			variant: luaVariant{kind: variantNumber},
			fields:  []luaTableField{{"number", lua.LNumber(0)}},
		},
		{
			name:    "string",
			variant: luaVariant{kind: variantString, text: "name\x00suffix"},
			fields:  []luaTableField{{"string", lua.LString("name")}},
		},
		{
			name:     "position",
			variant:  luaVariant{kind: variantPosition, pos: position.New(100, 0, 7), stackpos: -1},
			position: []luaTableField{{"x", lua.LNumber(100)}, {"y", lua.LNumber(0)}, {"z", lua.LNumber(7)}, {"stackpos", lua.LNumber(-1)}},
		},
		{
			name:     "zero target position",
			variant:  luaVariant{kind: variantTargetPosition},
			position: []luaTableField{{"x", lua.LNumber(0)}, {"y", lua.LNumber(0)}, {"z", lua.LNumber(0)}, {"stackpos", lua.LNumber(0)}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer L.SetTop(0)
			if count := pushVariant(L, tc.variant); count != 1 {
				t.Fatalf("result count = %d, want 1", count)
			}
			pushVariant(L, tc.variant)
			if depth := L.GetTop(); depth != 2 {
				t.Fatalf("stack depth = %d, want 2", depth)
			}
			first, firstOK := L.Get(-2).(*lua.LTable)
			second, secondOK := L.Get(-1).(*lua.LTable)
			if !firstOK || !secondOK || first == second {
				t.Fatal("expected a separate variant table for each call")
			}

			fields := append([]luaTableField{{"type", lua.LNumber(tc.variant.kind)}}, tc.fields...)
			if tc.position != nil {
				pos, firstOK := first.RawGetString("pos").(*lua.LTable)
				other, secondOK := second.RawGetString("pos").(*lua.LTable)
				if !firstOK || !secondOK || pos == other {
					t.Fatal("expected a separate position table for each call")
				}
				assertLuaTableFields(t, pos, tc.position...)
				fields = append(fields, luaTableField{"pos", pos})
			}
			assertLuaTableFields(t, first, fields...)
		})
	}
}

func TestPushOutfitFields(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)

	for _, tc := range []struct {
		name   string
		outfit enums.Outfit
	}{
		{
			name:   "populated",
			outfit: enums.Outfit{LookType: 128, LookTypeEx: 512, LookHead: 3, LookBody: 4, LookLegs: 5, LookFeet: 6, LookAddons: 2},
		},
		{
			name:   "max fields",
			outfit: enums.Outfit{LookType: 65535, LookTypeEx: 65535, LookHead: 255, LookBody: 255, LookLegs: 255, LookFeet: 255, LookAddons: 255},
		},
		{name: "zero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outfit := pushOutfit(L, tc.outfit)
			other := pushOutfit(L, tc.outfit)
			if outfit == other {
				t.Fatal("expected a separate outfit table for each call")
			}
			assertLuaTableFields(t, outfit,
				luaTableField{"lookType", lua.LNumber(tc.outfit.LookType)},
				luaTableField{"lookTypeEx", lua.LNumber(tc.outfit.LookTypeEx)},
				luaTableField{"lookHead", lua.LNumber(tc.outfit.LookHead)},
				luaTableField{"lookBody", lua.LNumber(tc.outfit.LookBody)},
				luaTableField{"lookLegs", lua.LNumber(tc.outfit.LookLegs)},
				luaTableField{"lookFeet", lua.LNumber(tc.outfit.LookFeet)},
				luaTableField{"lookAddons", lua.LNumber(tc.outfit.LookAddons)},
			)
			if got := outfit.RawGetString("absent"); got != lua.LNil {
				t.Fatalf("absent field = %v, want nil", got)
			}
			outfit.RawSetString("lookType", lua.LNumber(-1))
			if got := other.RawGetString("lookType"); got != lua.LNumber(tc.outfit.LookType) {
				t.Fatalf("lookType of separate outfit = %v, want %d", got, tc.outfit.LookType)
			}
		})
	}
}

func BenchmarkPushVariant(b *testing.B) {
	for _, tc := range []struct {
		name    string
		variant luaVariant
	}{
		{name: "number", variant: luaVariant{kind: variantNumber, number: 42}},
		{name: "position", variant: luaVariant{kind: variantPosition, pos: position.New(100, 200, 7), stackpos: 2}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			L := lua.NewState()
			b.Cleanup(L.Close)
			b.ReportAllocs()
			for b.Loop() {
				pushVariant(L, tc.variant)
				L.Pop(1)
			}
		})
	}
}

func BenchmarkPushOutfit(b *testing.B) {
	L := lua.NewState()
	b.Cleanup(L.Close)
	outfit := enums.Outfit{LookType: 128, LookTypeEx: 512, LookHead: 3, LookBody: 4, LookLegs: 5, LookFeet: 6, LookAddons: 2}
	b.ReportAllocs()
	for b.Loop() {
		pushOutfit(L, outfit)
	}
}

func TestVariantsAndCombatReload(t *testing.T) {
	w := newTestWorld(t)
	act := w.m.Actions.Interface()
	s := w.m.Spells
	dir := t.TempDir() + "/"
	if err := os.MkdirAll(dir+"spells", 0o755); err != nil {
		t.Fatal(err)
	}
	w.d.DataDir = dir
	load := func(ticks int32) lua.LValue {
		t.Helper()
		xml := fmt.Sprintf(`<spells><instant name="Fixture" words="fixture" selftarget="1" script="cdata"><![CDATA[
			local c = createCombatObject()
			local cond = createConditionObject(CONDITION_LIGHT, %d, true, 17)
			areaID = createCombatArea({{3}})
			conditionID = cond
			assert(setConditionParam(cond, CONDITION_PARAM_LIGHT_LEVEL, 4))
			assert(setCombatCondition(c, cond))
			assert(setConditionParam(cond, CONDITION_PARAM_TICKS, 99))
			model = c
			function onCastSpell(cid, var) return doCombat(cid, c, var) end
		]]></instant></spells>`, ticks)
		if err := os.WriteFile(dir+"spells/spells.xml", []byte(xml), 0o644); err != nil {
			t.Fatal(err)
		}
		if !s.Reload() || s.Stats().Loaded != 1 {
			t.Fatalf("reload: %s", w.log.String())
		}
		id := s.Interface().State().GetGlobal("model")
		if _, ok := id.(lua.LNumber); !ok {
			t.Fatalf("template: %v", id)
		}
		if got := w.hooks.OnSpellSay(nil, "fixture"); got != enums.RET_NOERROR {
			t.Fatalf("cast after reload: %v, %s", got, w.log.String())
		}
		return id
	}

	if !act.LoadBuffer(`actionCombat = createCombatObject()`) {
		t.Fatal(w.log.String())
	}
	actionCombat := uint32(act.State().GetGlobal("actionCombat").(lua.LNumber))
	rt := w.d.runtime()
	old := load(1500)
	oldArea := w.globalNum(t, "areaID")
	oldCondition := w.globalNum(t, "conditionID")
	act.State().SetGlobal("oldCombat", old)
	if rt.combats[uint32(old.(lua.LNumber))] == nil || rt.areas[oldArea] == nil || rt.conditions[oldCondition].spec.Ticks != 99 {
		t.Fatal("first-generation templates are missing")
	}
	recent := load(2500)
	if old == recent || oldArea == w.globalNum(t, "areaID") || oldCondition == w.globalNum(t, "conditionID") {
		t.Fatal("ID reused after reload")
	}
	if _, exists := rt.conditions[oldCondition]; exists || rt.combats[uint32(old.(lua.LNumber))] != nil || rt.areas[oldArea] != nil || rt.combats[actionCombat] == nil {
		t.Fatal("reload should clear only the closed interface's objects")
	}
	act.State().SetGlobal("activeCombat", recent)

	if !act.LoadBuffer(`
		local n = numberToVariant(0x10000001)
		local txt = stringToVariant("ñ foo")
		local p = positionToVariant({x=321, y=654, z=7, stackpos=9})
		local target = targetPositionToVariant(p.pos)
		assert(n.type == 1 and n.number == 0x10000001 and variantToNumber(n) == n.number)
		assert(p.type == 2 and target.type == 3 and p.pos.stackpos == 9)
		assert(txt.type == 4 and txt.string == "ñ foo")
		assert(variantToString(txt) == "ñ foo" and variantToString({type = 4, string = 65}) == "65")
		assert(variantToPosition(target).stackpos == 9 and variantToPosition(p).x == 321)
		assert(variantToPosition(positionToVariant({x=321, stackpos=-1})).stackpos == -1)
		assert(variantToNumber(p) == 0 and variantToString(n) == "")
		local zero = variantToPosition({type=83, pos=p.pos})
		assert(zero.x == 0 and zero.y == 0 and zero.z == 0 and zero.stackpos == 0)
		assert(not doCombat(n.number, 999999, n))
		assert(not doCombat(n.number, oldCombat, n))
		assert(not doCombat(n.number, activeCombat, {}))
		assert(not doCombat(n.number, activeCombat, {type=83}))
		assert(not doCombat(0, activeCombat, n))
		assert(doCombat(n.number, activeCombat, n))

		-- The outfit condition is passed to the world with the combat.
		local outfitCombat = createCombatObject()
		assert(setCombatCondition(outfitCombat, createConditionObject(CONDITION_OUTFIT, 1000)))
		assert(doCombat(n.number, outfitCombat, n))

		function checkRuntime()
			assert(createCombatObject() == false)
			assert(setCombatParam(oldCombat, 8, false) == false)
			local temp = createConditionObject(CONDITION_HASTE, 30)
			assert(setConditionFormula(temp, 0.3, -24, 0.3, -24))
			assert(addDamageCondition(temp, 1, 1, 1) == false)
			return true
		end
	`) {
		t.Fatal(w.log.String())
	}
	if !act.ReserveEnv() {
		t.Fatal("reserve checkRuntime")
	}
	id := act.GetEvent("checkRuntime")
	act.Env().SetScriptID(id, act)
	ok := act.PushFunction(id) && act.CallFunction(0)
	act.ReleaseEnv()
	if !ok || strings.Count(w.log.String(), "Variant not found") != 2 || !strings.Contains(w.log.String(), "Combat not found") {
		t.Fatalf("variants, lookups, and scope: %s", w.log.String())
	}
	if got := w.host.combats; len(got) != 5 || got[0].combat.Params.Conditions[0].Ticks != 1500 ||
		got[1].combat.Params.Conditions[0].Ticks != 2500 || got[2].caster != 0 || got[3].combat.Params.Conditions[0].Ticks != 2500 ||
		!got[3].combat.Params.Conditions[0].Buff || got[3].combat.Params.Conditions[0].SubID != 17 {
		t.Fatalf("copy, lifetime, and lookup across interfaces: %+v", got)
	}
}

func TestDoCombatVariants(t *testing.T) {
	w := newTestWorld(t)
	w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(101, 100, 7)))
	w.assemble(t, `
		withArea = createCombatObject()
		setCombatParam(withArea, COMBAT_PARAM_TYPE, COMBAT_FIREDAMAGE)
		setCombatArea(withArea, createCombatArea({{1, 3, 1}}))
	`)
	w.mustCast(t, `
		local pos = {x = 120, y = 121, z = 7, stackpos = 3}
		assert(doCombat(cid, withArea, numberToVariant(0x10000002)))
		assert(doCombat(cid, withArea, positionToVariant(pos)))
		assert(doCombat(cid, withArea, targetPositionToVariant(pos)))
		assert(doCombat(0, withArea, positionToVariant(pos)))
		assert(doCombat(cid, withArea, stringToVariant("Alvo")))
		assert(not doCombat(cid, withArea, numberToVariant(0x10000099)))
	`)
	if !slices.Equal(w.host.hit, []uint32{0x10000002, 0x10000002}) || len(w.host.effects) != 0 {
		t.Fatalf("targets hit %v, effects %v", w.host.hit, w.host.effects)
	}
	cid := w.p.id
	pos := position.New(120, 121, 7)
	want := []struct {
		caster  uint32
		variant world.CombatVariant
	}{
		{cid, world.CombatVariant{Kind: world.VARIANT_NUMBER, Number: 0x10000002}},
		{cid, world.CombatVariant{Kind: world.VARIANT_POSITION, Pos: pos}},
		{cid, world.CombatVariant{Kind: world.VARIANT_TARGETPOSITION, Pos: pos}},
		{0, world.CombatVariant{Kind: world.VARIANT_POSITION, Pos: pos}},
		{cid, world.CombatVariant{Kind: world.VARIANT_STRING, Text: "Alvo"}},
		{cid, world.CombatVariant{Kind: world.VARIANT_NUMBER, Number: 0x10000099}},
	}
	if len(w.host.combats) != len(want) {
		t.Fatalf("%d calls, want %d", len(w.host.combats), len(want))
	}
	for i, c := range want {
		got := w.host.combats[i]
		if got.op != "combat" || got.caster != c.caster || got.variant != c.variant || got.combat.Area == nil ||
			got.combat.Params.Type != enums.COMBAT_FIREDAMAGE {
			t.Errorf("call %d: %+v, want caster %d and %+v", i, got, c.caster, c.variant)
		}
	}

	if got := w.castBody(t, `
		assert(not doCombat(0x10000077, withArea, var))
		assert(not doCombat(cid, 424242, var))
		assert(not doCombat(cid, withArea, {type = 0}))
	`); got != enums.RET_NOERROR {
		t.Fatalf("doCombat errors: %v, log: %s", got, w.log.String())
	}
	for _, text := range []string{"Creature not found", "Combat not found", "Variant not found"} {
		if !strings.Contains(w.log.String(), text) {
			t.Errorf("log missing %q: %s", text, w.log.String())
		}
	}
}

func TestStreamVariant(t *testing.T) {
	cases := []struct {
		v    luaVariant
		want string
	}{
		{luaVariant{kind: variantNumber, number: 268435457}, "local var = {\ntype = 1,\nnumber = 268435457\n}\n"},
		{luaVariant{kind: variantString, text: "Bob"}, "local var = {\ntype = 4,\nstring = \"Bob\"\n}\n"},
		{luaVariant{kind: variantNone}, "local var = {\ntype = 0\n}\n"},
		{luaVariant{kind: variantTargetPosition, pos: position.New(1, 2, 3), stackpos: 9},
			"local var = {\ntype = 3,\npos = {\nx = 1,\ny = 2,\nz = 3,\nstackpos = 9\n}\n\n}\n"},
	}
	for _, c := range cases {
		if got := streamVariant(c.v); got != c.want {
			t.Errorf("streamVariant(%+v):\n got  %q\n want %q", c.v, got, c.want)
		}
	}
}

func TestNoLegacyCombatSpec(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(data); strings.Contains(s, "CombatSpec") || strings.Contains(s, "CombatTarget") {
			t.Errorf("%s still uses CombatSpec/CombatTarget", f)
		}
	}
}

func TestStringVariantPreservesPlayerNames(t *testing.T) {
	w := newTestWorld(t)
	w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(101, 100, 7)))
	w.host.add(newFakePlayer(0x10000003, "65", position.New(102, 100, 7)))
	w.host.add(newFakePlayer(0x10000004, "\xe9", position.New(103, 100, 7)))
	w.assemble(t, `strCombat = createCombatObject()`)
	if got := w.castBody(t, `
		assert(doCombat(cid, strCombat, stringToVariant("Alvo")))
		assert(not doCombat(cid, strCombat, {type = 4}))
		assert(not doCombat(cid, strCombat, {type = 4, string = "zz"}))
		assert(doCombat(cid, strCombat, {type = 4, string = 65}))
		assert(doCombat(cid, strCombat, {type = 4, string = "65"}))
		assert(not doCombat(cid, strCombat, {type = 4, string = 65.9}))
		assert(doCombat(cid, strCombat, {type = 4, string = "\233"}))
		assert(variantToString(stringToVariant("Alvo")) == "Alvo")
		assert(variantToString({type = 4, string = 233}) == "233")
		assert(variantToString({type = 1, string = 65}) == "")
	`); got != enums.RET_NOERROR || w.log.Len() != 0 {
		t.Fatalf("STRING variants: %v, log: %s", got, w.log.String())
	}
	texts := []string{"Alvo", "", "zz", "65", "65", "65.9", "\xe9"}
	if len(w.host.combats) != len(texts) {
		t.Fatalf("%d calls to Host, want %d", len(w.host.combats), len(texts))
	}
	for i, text := range texts {
		if got := w.host.combats[i].variant; got.Kind != world.VARIANT_STRING || got.Text != text {
			t.Errorf("call %d: %+v, want text %q", i, got, text)
		}
	}
	if want := []uint32{0x10000002, 0x10000003, 0x10000003, 0x10000004}; !slices.Equal(w.host.hit, want) || len(w.host.effects) != 0 {
		t.Fatalf("targets hit %v, effects %v", w.host.hit, w.host.effects)
	}
}

func TestVariantUnsignedNumber(t *testing.T) {
	deps, _ := realDeps(t)
	vm := NewScriptManager(deps).Actions.Interface()
	if err := vm.State().DoString(`
		local function check(number, want)
			local got = variantToNumber({type = 1, number = number})
			assert(got == want, string.format("%.17g: got %.0f, expected %.0f", number, got, want))
		end

		check(2^63 + 2048, 2048)
		check(2^64 - 4096, 2^32 - 4096)
		check(2^32 - 1, 2^32 - 1)
		check(2^32, 0)
		check(2^32 + 7.75, 7)
		check(-0.75, 0)
		check(-1.75, 2^32 - 1)
		check(-2^32 - 1, 2^32 - 1)
	`); err != nil {
		t.Fatal(err)
	}
}
