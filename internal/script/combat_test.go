// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestFireWaveAssembly(t *testing.T) {
	w := newTestWorld(t)
	if got := w.hooks.OnSpellSay(nil, "exevo flam hur"); got != enums.RET_NOERROR {
		t.Fatalf("Fire Wave: %v, log: %s", got, w.log.String())
	}
	if !slices.Equal(w.host.spellCalls, []string{"checkpos", "combat", "post", "say"}) {
		t.Fatalf("order: %v", w.host.spellCalls)
	}
	rules := w.host.rules[len(w.host.rules)-1]
	if rules.Name != "Fire Wave" || !rules.NeedDirection || rules.NeedTarget || rules.Level != 18 || rules.Mana != 25 || !rules.Aggressive {
		t.Fatalf("rules: %+v", rules)
	}
	got := w.lastCombat(t)
	front := position.New(testPos.X, testPos.Y-1, testPos.Z)
	if got.caster != w.p.id || got.variant != (world.CombatVariant{Kind: world.VARIANT_POSITION, Pos: front}) {
		t.Fatalf("variant: %+v", got)
	}
	params := world.NewCombatParams()
	params.Type, params.Impact, params.Distance = enums.COMBAT_FIREDAMAGE, uint8(enums.MAGIC_EFFECT_HITBY_FIRE), uint8(enums.SHOOT_EFFECT_FIRE)
	if !reflect.DeepEqual(got.combat.Params, params) {
		t.Fatalf("params:\n got  %+v\n want %+v", got.combat.Params, params)
	}
	wantFormula := world.CombatFormula{Type: world.FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MinL: 5, MaxL: 5, MinM: 1.2, MaxM: 2}
	if got.combat.Formula != wantFormula {
		t.Fatalf("formula: %+v", got.combat.Formula)
	}
	wave := world.NewCombatArea(
		[][]uint32{{1, 1, 1, 1, 1}, {0, 1, 1, 1, 0}, {0, 1, 1, 1, 0}, {0, 0, 3, 0, 0}},
		[][]uint32{{0, 0, 0, 0, 1, 0}, {0, 0, 0, 1, 1, 0}, {0, 0, 1, 1, 1, 0}, {0, 1, 1, 1, 1, 0}, {1, 1, 1, 1, 1, 0}, {0, 0, 0, 0, 0, 3}})
	if !reflect.DeepEqual(got.combat.Area, wave) {
		t.Fatal("Fire Wave area differs from AREA_WAVE4 + AREADIAGONAL_WAVE4")
	}
}

func TestSkillValueCallbacksOfDatapack(t *testing.T) {
	w := newTestWorld(t)
	w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(103, 100, 7)))
	w.host.targetID = 0x10000002
	for _, c := range []struct {
		words    string
		args     []float64
		r1, r2   float64
		wantArea bool
	}{
		{"exori", []float64{35, 10, 14, 1}, -19, -43, true},
		{"exori hur", []float64{35, 10, 14, 1}, -15, -31, false},
		{"exori con", []float64{30, 10, 25, 1}, -17, -41, false},
	} {
		combat := w.castCombatSpell(t, c.words).combat
		params := combat.Params
		if params.Value == nil || params.Value.Formula() != world.FORMULA_SKILL {
			t.Fatalf("%q: missing SKILL ValueCallback", c.words)
		}
		if r1, r2, ok := params.Value.Call(nil, c.args); !ok || r1 != c.r1 || r2 != c.r2 {
			t.Errorf("%q: callback(%v) = %v, %v, %v; want %v, %v", c.words, c.args, r1, r2, ok, c.r1, c.r2)
		}
		if (combat.Area != nil) != c.wantArea {
			t.Errorf("%q: area %v", c.words, combat.Area)
		}
	}
}

func TestAddOutfitCondition(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		outfit = createConditionObject(CONDITION_OUTFIT, 60000)
		okA = addOutfitCondition(outfit, {lookType = 128, lookHead = 1, lookBody = 2, lookLegs = 3, lookFeet = 4, lookAddons = 3})
		okB = addOutfitCondition(outfit, {lookTypeEx = 2160, lookType = 267})
		haste = createConditionObject(CONDITION_HASTE, 1000)
		okSpeed = addOutfitCondition(haste, {lookType = 300})
		damage = createConditionObject(CONDITION_FIRE)
		badClass = addOutfitCondition(damage, {lookType = 1})
		badID = addOutfitCondition(987654, {lookType = 1})
		local combat = createCombatObject()
		setCombatCondition(combat, outfit)
		setCombatCondition(combat, haste)
		addOutfitCondition(outfit, {lookType = 999}) -- The attached copy stays unchanged
		all = combat
	`)
	for _, name := range []string{"okA", "okB", "okSpeed"} {
		if w.global(name) != lua.LTrue {
			t.Errorf("%s = %v, want true", name, w.global(name))
		}
	}
	for _, name := range []string{"badClass", "badID"} {
		if w.global(name) != lua.LFalse {
			t.Errorf("%s = %v, want false", name, w.global(name))
		}
	}
	if strings.Count(w.log.String(), "Condition not found") != 2 {
		t.Errorf("log: %s", w.log.String())
	}
	w.mustCast(t, `assert(doCombat(cid, all, var))`)
	conds := w.lastCombat(t).combat.Params.Conditions
	wantOutfits := []enums.Outfit{
		{LookType: 128, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 3},
		{LookType: 267, LookTypeEx: 2160},
	}
	if !reflect.DeepEqual(conds[0].Outfits, wantOutfits) || !reflect.DeepEqual(conds[1].Outfits, []enums.Outfit{{LookType: 300}}) {
		t.Errorf("outfits: %+v / %+v", conds[0].Outfits, conds[1].Outfits)
	}
}

func TestTemporaryConditionModelsAreReleased(t *testing.T) {
	w := newTestWorld(t)
	scheduler := newFakeScheduler()
	w.d.Scheduler = scheduler
	w.assemble(t, `
		permanent = createConditionObject(CONDITION_DRUNK, 1000)
		addEvent(function()
			local temporary = createConditionObject(CONDITION_DRUNK, 2000)
			assert(doAddCondition(0x10000001, temporary))
		end, 50)
	`)
	persistentCount := len(w.d.runtime().conditions)
	scheduler.runAll()
	if len(w.d.runtime().conditions) != persistentCount || w.log.Len() != 0 || len(w.host.conditions) != 1 || w.host.conditions[0].spec.Ticks != 2000 {
		t.Fatalf("timer started during loading: %v, log: %s", w.host.conditions, w.log.String())
	}
	w.loadSpells(t, `<spells>
		<instant name="Condition script" words="condition script" selftarget="1" script="cdata"><![CDATA[
			previous = createConditionObject(CONDITION_DRUNK, 1000)
			assert(doAddCondition(cid, previous))
			return true
		]]></instant>
		<instant name="Condition buffer" words="condition buffer" selftarget="1" event="buffer"><![CDATA[
			local temporary = createConditionObject(CONDITION_DRUNK, 1000)
			assert(temporary > previous and doAddCondition(cid, temporary))
			previous = temporary
			_result = true
		]]></instant>
	</spells>`)
	for range 8 {
		for _, words := range []string{"condition script", "condition buffer"} {
			if rv := w.hooks.OnSpellSay(nil, words); rv != enums.RET_NOERROR || w.log.Len() != 0 {
				t.Fatalf("%s: %v, log: %s", words, rv, w.log.String())
			}
			if got := len(w.d.runtime().conditions); got != persistentCount {
				t.Fatalf("%s retained temporary conditions: %d templates, want %d", words, got, persistentCount)
			}
		}
	}
	w.mustCast(t, `assert(doAddCondition(cid, permanent))`)
	w.m.InitManager()
	w.m.ResetRaidVM()
	const buffer = `assert(doAddCondition(0x10000001, createConditionObject(CONDITION_DRUNK, 3000)))`
	if !w.m.ExecManagerLua(buffer) || !w.m.RunRaidScript(buffer) || w.log.Len() != 0 {
		t.Fatalf("manager and raid buffers: %s", w.log.String())
	}
	if got := len(w.d.runtime().conditions); got != persistentCount {
		t.Fatalf("manager and raid buffers retained temporary conditions: %d templates, want %d", got, persistentCount)
	}
	if got := len(w.host.conditions); got != 20 || w.host.conditions[1].spec.Ticks != 1000 {
		t.Fatalf("conditions applied in game: %+v", w.host.conditions)
	}
}
