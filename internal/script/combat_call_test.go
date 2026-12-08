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
)

func TestDirectCombatFunctions(t *testing.T) {
	w := newTestWorld(t)
	w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(101, 100, 7)))
	w.assemble(t, `directArea = createCombatArea({{1, 1}, {0, 3}})`)
	area := w.d.runtime().areas[w.globalNum(t, "directArea")]
	w.mustCast(t, `
		local pos = {x = 120, y = 121, z = 7}
		assert(doTargetCombatHealth(cid, 0x10000002, COMBAT_FIREDAMAGE, -10, -20, 255))
		assert(doTargetCombatHealth(0, 0x10000002, COMBAT_HEALING, 10, 30, CONST_ME_POFF))
		assert(doTargetCombatMana(cid, 0x10000002, -5, -6, 12))
		assert(doCombatAreaHealth(cid, COMBAT_ICEDAMAGE, pos, directArea, -3, -7, 14))
		assert(doCombatAreaHealth(0, COMBAT_HEALING, pos, 0, 1, 2, 255))
		assert(doCombatAreaMana(cid, pos, directArea, -8, -9, 15))
	`)
	base := world.NewCombatParams()
	params := func(kind enums.CombatType, impact uint8) world.CombatParams {
		p := base
		p.Type, p.Impact = kind, impact
		return p
	}
	cid, pos := w.p.id, position.New(120, 121, 7)
	want := []combatCall{
		{op: "health", caster: cid, target: 0x10000002, min: -10, max: -20, params: params(enums.COMBAT_FIREDAMAGE, 255)},
		{op: "health", caster: 0, target: 0x10000002, min: 10, max: 30, params: params(enums.COMBAT_HEALING, uint8(enums.MAGIC_EFFECT_POFF))},
		{op: "mana", caster: cid, target: 0x10000002, min: -5, max: -6, params: params(enums.COMBAT_NONE, 12)},
		{op: "areaHealth", caster: cid, pos: pos, area: area, min: -3, max: -7, params: params(enums.COMBAT_ICEDAMAGE, 14)},
		{op: "areaHealth", caster: 0, pos: pos, area: nil, min: 1, max: 2, params: params(enums.COMBAT_HEALING, 255)},
		{op: "areaMana", caster: cid, pos: pos, area: area, min: -8, max: -9, params: params(enums.COMBAT_NONE, 15)},
	}
	if len(w.host.combats) != len(want) {
		t.Fatalf("%d calls, want %d", len(w.host.combats), len(want))
	}
	for i, c := range want {
		if got := w.host.combats[i]; !reflect.DeepEqual(got, c) {
			t.Errorf("call %d:\n got  %+v\n want %+v", i, got, c)
		}
	}

	if got := w.castBody(t, `
		local pos = {x = 120, y = 121, z = 7}
		assert(not doTargetCombatHealth(0x10000077, 0x10000002, COMBAT_FIREDAMAGE, -1, -1, 1))
		assert(not doTargetCombatHealth(cid, 0x10000077, COMBAT_FIREDAMAGE, -1, -1, 1))
		assert(not doTargetCombatMana(cid, 0x10000077, -1, -1, 1))
		assert(not doCombatAreaHealth(cid, COMBAT_FIREDAMAGE, pos, 987654, -1, -1, 1))
		assert(not doCombatAreaMana(0x10000077, pos, 0, -1, -1, 1))
	`); got != enums.RET_NOERROR {
		t.Fatalf("errors: %v, log: %s", got, w.log.String())
	}
	if len(w.host.combats) != 0 || strings.Count(w.log.String(), "Creature not found") != 4 ||
		strings.Count(w.log.String(), "Area not found") != 1 {
		t.Fatalf("errors: %d combats, log: %s", len(w.host.combats), w.log.String())
	}
}

func TestDirectCombatNeedsHost(t *testing.T) {
	d, _ := realDeps(t)
	_ = NewScriptManager(d)
	for _, name := range []string{"doCombatAreaHealth", "doCombatAreaMana", "doTargetCombatHealth", "doTargetCombatMana"} {
		if !slices.Contains(d.Binder.Pending(), name) {
			t.Errorf("%s should remain pending without a Host", name)
		}
	}
}

func TestSuddenDeathRune(t *testing.T) {
	w := newTestWorld(t)
	target := w.host.add(newFakePlayer(0x10000002, "Alvo", position.New(104, 100, 7)))
	item := w.host.CreateItem(2268, 3)
	if !w.hooks.HasAction(item) || w.hooks.HasAction(w.host.CreateItem(2376, 1)) {
		t.Fatal("HasAction should report an action for the rune only")
	}

	if ret := w.hooks.UseItemEx(nil, item, runeFrom, runeTarget, false, 0); ret != enums.RET_NOERROR || w.log.Len() != 0 {
		t.Fatalf("0x83: %v, log: %s", ret, w.log.String())
	}
	if want := []string{"canusefar:true", "checkrune", "combat", "post"}; !slices.Equal(w.host.spellCalls, want) {
		t.Fatalf("order: %v, want %v", w.host.spellCalls, want)
	}
	rune := w.host.runes[0]
	if rune.pid != w.p.id || rune.to != runeTarget.Position || rune.rules.Name != "Sudden Death" || !rune.rules.Rune ||
		!rune.rules.NeedTarget || !rune.rules.Aggressive || !rune.rules.BlockWalls || !rune.rules.BlockingSolid ||
		rune.rules.Level != 45 || rune.rules.MagicLevel != 15 || rune.rules.Exhaustion != 2000 {
		t.Errorf("rune rules: %+v", rune)
	}
	combat := w.lastCombat(t)
	if combat.caster != w.p.id || combat.variant != (world.CombatVariant{Kind: world.VARIANT_POSITION, Pos: runeTarget.Position}) ||
		combat.combat.Params.Type != enums.COMBAT_DEATHDAMAGE || combat.combat.Params.Impact != 17 || combat.combat.Params.Distance != 31 ||
		combat.combat.Formula != (world.CombatFormula{Type: world.FORMULA_LEVELMAGIC, MinA: -1, MinB: -60, MaxA: -1, MaxB: -60,
			MinL: 5, MaxL: 5, MinM: 4, MaxM: 7}) {
		t.Errorf("combat: %+v", combat)
	}
	if len(w.host.transforms) != 1 || w.host.transforms[0] != (transformCall{item, 2268, 2}) {
		t.Errorf("charges: %+v", w.host.transforms)
	}

	w.host.spellCalls, w.host.combats, w.host.transforms = nil, nil, nil
	if ret := w.hooks.UseItemEx(nil, item, runeFrom, runeTarget, false, target.id); ret != enums.RET_NOERROR {
		t.Fatalf("0x84: %v", ret)
	}
	if got := w.lastCombat(t).variant; got != (world.CombatVariant{Kind: world.VARIANT_NUMBER, Number: target.id}) {
		t.Errorf("0x84: variant %+v", got)
	}

	last := w.host.CreateItem(2268, 1)
	w.host.transforms = nil
	w.hooks.UseItemEx(nil, last, runeFrom, runeTarget, false, 0)
	if len(w.host.transforms) != 1 || w.host.transforms[0] != (transformCall{last, 2268, 0}) {
		t.Errorf("last load: %+v", w.host.transforms)
	}

	w.host.refuseRune = true
	w.host.spellCalls, w.host.combats, w.host.transforms = nil, nil, nil
	if ret := w.hooks.UseItemEx(nil, item, runeFrom, runeTarget, false, 0); ret != enums.RET_NOERROR ||
		!slices.Equal(w.host.spellCalls, []string{"canusefar:true", "checkrune"}) || len(w.host.transforms) != 0 {
		t.Errorf("rejection: %v, %v, %v", ret, w.host.spellCalls, w.host.transforms)
	}
	w.host.refuseRune = false

	w.host.spellCalls, w.host.transforms = nil, nil
	w.hooks.UseItemEx(nil, item, runeFrom, runeTarget, false, 0x10000099)
	if !slices.Equal(w.host.spellCalls, []string{"canusefar:true", "checkrune", "combat"}) || len(w.host.transforms) != 0 {
		t.Errorf("doCombat returned false: %v, %v", w.host.spellCalls, w.host.transforms)
	}
}
