// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestDamageConditionAssembly(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		poison = createConditionObject(CONDITION_POISON, 9999, true, 7) -- Constructor ignores ticks
		setConditionParam(poison, CONDITION_PARAM_DELAYED, 1)
		setConditionParam(poison, CONDITION_PARAM_OWNER, 4242)
		setConditionParam(poison, CONDITION_PARAM_FORCEUPDATE, 1)
		setConditionParam(poison, CONDITION_PARAM_MAXVALUE, -9)
		setConditionParam(poison, CONDITION_PARAM_MINVALUE, -3)
		setConditionParam(poison, CONDITION_PARAM_STARTVALUE, -2)
		setConditionParam(poison, CONDITION_PARAM_TICKINTERVAL, -500)
		addDamageCondition(poison, 3, 2000, -5)
		addDamageCondition(poison, 2, 1000, -2)
		poisonCombat = createCombatObject()
		setCombatCondition(poisonCombat, poison)
		addDamageCondition(poison, 1, 500, -1)           -- The attached copy stays unchanged

		periodic = createConditionObject(CONDITION_FIRE)
		setConditionParam(periodic, CONDITION_PARAM_PERIODICDAMAGE, -4)
		addDamageCondition(periodic, -1, 3000, -4)       -- Rounds -1 selects periodic damage
		periodicCombat = createCombatObject()
		setCombatCondition(periodicCombat, periodic)

		refused = createConditionObject(CONDITION_ENERGY)
		addDamageCondition(refused, -1, 1000, 5)          -- Period > 0
		addDamageCondition(refused, 4, 1000, -1)          -- The list is rejected and the binding returns true
		refusedCombat = createCombatObject()
		setCombatCondition(refusedCombat, refused)

		haste = createConditionObject(CONDITION_HASTE, 1000)
		notDamage = addDamageCondition(haste, 1, 1, 1)    -- Requires ConditionDamage
		unknown = addDamageCondition(987654, 1, 1, 1)
		unknownParam = setConditionParam(987654, CONDITION_PARAM_TICKS, 1)
	`)
	if w.global("notDamage") != lua.LFalse || w.global("unknown") != lua.LFalse || w.global("unknownParam") != lua.LFalse ||
		strings.Count(w.log.String(), "Condition not found") != 3 {
		t.Fatalf("invalid conditions: %v %v %v, log: %s", w.global("notDamage"), w.global("unknown"), w.global("unknownParam"), w.log.String())
	}
	w.mustCast(t, `
		assert(doCombat(cid, poisonCombat, var))
		assert(doCombat(cid, periodicCombat, var))
		assert(doCombat(cid, refusedCombat, var))
	`)
	conditionOf := func(i int) world.ConditionSpec {
		t.Helper()
		return w.host.combats[i].combat.Params.Conditions[0]
	}
	if got, want := conditionOf(0), (world.ConditionSpec{
		Type: uint32(enums.ConditionPoison), SubID: 7, ID: enums.CONDITIONID_COMBAT, Ticks: 8000, Buff: true,
		Owner: 4242, Delayed: true, ForceUpdate: true,
		Damage: &world.DamageSpec{
			List: []items.DamageInterval{{Interval: 2000, Value: -5}, {Interval: 2000, Value: -5}, {Interval: 2000, Value: -5},
				{Interval: 1000, Value: -2}, {Interval: 1000, Value: -2}},
			TickInterval: 500, Min: 3, Max: 9, Start: 2,
		},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("poison with a damage list:\n got  %+v %+v\n want %+v %+v", got, got.Damage, want, want.Damage)
	}
	if got, want := conditionOf(1), (world.ConditionSpec{
		Type: uint32(enums.ConditionFire), ID: enums.CONDITIONID_COMBAT, Ticks: -1,
		Damage: &world.DamageSpec{TickInterval: 3000, Period: -4},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("periodic damage:\n got  %+v %+v\n want %+v %+v", got, got.Damage, want, want.Damage)
	}
	if got, want := conditionOf(2), (world.ConditionSpec{
		Type: uint32(enums.ConditionEnergy), ID: enums.CONDITIONID_COMBAT, Ticks: -1,
		Damage: &world.DamageSpec{TickInterval: 1000, Period: 5},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("damage list rejected with Period > 0:\n got  %+v %+v\n want %+v %+v", got, got.Damage, want, want.Damage)
	}
}

func TestConvConditionParams(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		drunk = createConditionObject(CONDITION_DRUNK, 4294967296 + 7, 0.5, 4294967296 + 3)   -- ticks 7, buff 0.5 -> 0 -> false, subId 3
		drunkBuff = createConditionObject(CONDITION_DRUNK, -1, 2)                                -- ticks -1, buff true
		setConditionParam(drunkBuff, CONDITION_PARAM_TICKS, 4294967296 + 9)                      -- int32_t value: 9
		regen = createConditionObject(CONDITION_REGENERATION, 1000)
		setConditionParam(regen, CONDITION_PARAM_HEALTHGAIN, -1)                                 -- uint32_t: 4294967295
		setConditionParam(regen, CONDITION_PARAM_MANATICKS, 4294967296 + 2000)                   -- int32_t value 2000 -> uint32_t
		attr = createConditionObject(CONDITION_ATTRIBUTES, 1000)
		setConditionParam(attr, CONDITION_PARAM_SKILL_SHIELDPERCENT, -5)                         -- max(0, -5)
		setConditionParam(attr, CONDITION_PARAM_SKILL_SWORD, -5)                                 -- No lower bound
		setConditionParam(attr, CONDITION_PARAM_STAT_MAXMANA, 4294967296 + 6)                    -- int32_t: 6
		outfit = createConditionObject(CONDITION_OUTFIT, 1000)
		addOutfitCondition(outfit, {lookType = 65536 + 128, lookTypeEx = 65536 + 2160, lookHead = 256 + 3, lookBody = -1, lookLegs = 4, lookFeet = 5, lookAddons = 256 + 2})
		local combat = createCombatObject()
		for _, c in ipairs({drunk, drunkBuff, regen, attr, outfit}) do setCombatCondition(combat, c) end
		all = combat
	`)
	w.mustCast(t, `assert(doCombat(cid, all, var))`)
	conds := w.lastCombat(t).combat.Params.Conditions
	if len(conds) != 5 {
		t.Fatalf("conditions: %d", len(conds))
	}
	if d := conds[0]; d.Ticks != 7 || d.Buff || d.SubID != 3 {
		t.Errorf("drunk: %+v", d)
	}
	if d := conds[1]; d.Ticks != 9 || !d.Buff {
		t.Errorf("drunkBuff: ticks %d buff %v", d.Ticks, d.Buff)
	}
	if r := conds[2]; r.HealthGain != 0xFFFFFFFF || r.ManaTicks != 2000 {
		t.Errorf("regen: gain %d, manaTicks %d", r.HealthGain, r.ManaTicks)
	}
	if a := conds[3]; a.SkillsPercent[enums.SKILL_SHIELD] != 0 || a.Skills[enums.SKILL_SWORD] != -5 || a.Stats[enums.STAT_MAXMANA] != 6 {
		t.Errorf("attributes: %+v", a)
	}
	if want := []enums.Outfit{{LookType: 128, LookTypeEx: 2160, LookHead: 3, LookBody: 255, LookLegs: 4, LookFeet: 5, LookAddons: 2}}; !slices.Equal(conds[4].Outfits, want) {
		t.Errorf("outfit: %+v", conds[4].Outfits)
	}
}

func TestConditionClasses(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		classes = {}
		for bit = 0, 23 do classes[bit] = createConditionObject(2 ^ bit) end
		bad0, bad3, badBig = createConditionObject(0), createConditionObject(3), createConditionObject(2 ^ 24)
	`)
	classes := w.global("classes").(*lua.LTable)
	for bit := 0; bit <= 23; bit++ {
		if _, ok := classes.RawGet(lua.LNumber(bit)).(lua.LNumber); !ok {
			t.Errorf("type 1<<%d did not create a template: %v", bit, classes.RawGet(lua.LNumber(bit)))
		}
	}
	for _, name := range []string{"bad0", "bad3", "badBig"} {
		if w.global(name) != lua.LFalse {
			t.Errorf("%s = %v, want false", name, w.global(name))
		}
	}
	if strings.Count(w.log.String(), "Condition not found") != 3 {
		t.Errorf("log: %s", w.log.String())
	}
}

func TestAttributesRegenerationSoulParams(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		attr = createConditionObject(CONDITION_ATTRIBUTES, 10000, true, 3)
		setConditionParam(attr, CONDITION_PARAM_SKILL_MELEE, 5)
		setConditionParam(attr, CONDITION_PARAM_SKILL_FIST, 6)
		setConditionParam(attr, CONDITION_PARAM_SKILL_DISTANCE, -7)
		setConditionParam(attr, CONDITION_PARAM_SKILL_SHIELD, 8)
		setConditionParam(attr, CONDITION_PARAM_SKILL_FISHING, 9)
		setConditionParam(attr, CONDITION_PARAM_SKILL_SWORD, 11)
		setConditionParam(attr, CONDITION_PARAM_STAT_MAXHEALTH, 100)
		setConditionParam(attr, CONDITION_PARAM_STAT_MAXMANA, -200)
		setConditionParam(attr, CONDITION_PARAM_STAT_SOUL, 3)
		setConditionParam(attr, CONDITION_PARAM_STAT_MAGICLEVEL, 4)
		setConditionParam(attr, CONDITION_PARAM_SKILL_MELEEPERCENT, 135)
		setConditionParam(attr, CONDITION_PARAM_SKILL_AXEPERCENT, -5)
		setConditionParam(attr, CONDITION_PARAM_SKILL_SHIELDPERCENT, -100)
		setConditionParam(attr, CONDITION_PARAM_SKILL_DISTANCEPERCENT, 150)
		setConditionParam(attr, CONDITION_PARAM_STAT_MAXHEALTHPERCENT, 110)
		setConditionParam(attr, CONDITION_PARAM_STAT_MAGICLEVELPERCENT, 120)
		setConditionParam(attr, CONDITION_PARAM_STAT_SOULPERCENT, -1)
		okOther = setConditionParam(attr, CONDITION_PARAM_HEALTHGAIN, 77)   -- A key for another class is ignored and returns true

		regen = createConditionObject(CONDITION_REGENERATION, 450000)
		regenDefault = createConditionObject(CONDITION_REGENERATION)
		setConditionParam(regen, CONDITION_PARAM_HEALTHGAIN, 1)
		setConditionParam(regen, CONDITION_PARAM_HEALTHTICKS, 2000)
		setConditionParam(regen, CONDITION_PARAM_MANAGAIN, 4)
		setConditionParam(regen, CONDITION_PARAM_MANATICKS, 3000)
		soul = createConditionObject(CONDITION_SOUL, 240000)
		setConditionParam(soul, CONDITION_PARAM_SOULGAIN, 1)
		setConditionParam(soul, CONDITION_PARAM_SOULTICKS, 120000)
		local combat = createCombatObject()
		for _, c in ipairs({attr, regen, regenDefault, soul}) do setCombatCondition(combat, c) end
		all = combat
	`)
	if w.global("okOther") != lua.LTrue {
		t.Error("key for a different class returned true")
	}
	w.mustCast(t, `assert(doCombat(cid, all, var))`)
	conds := w.lastCombat(t).combat.Params.Conditions
	if len(conds) != 4 {
		t.Fatalf("conditions: %d", len(conds))
	}
	attr := conds[0]
	if attr.Type != uint32(enums.ConditionAttributes) || attr.Ticks != 10000 || !attr.Buff || attr.SubID != 3 ||
		attr.ID != enums.CONDITIONID_COMBAT {
		t.Errorf("attributes header: %+v", attr)
	}
	if want := [7]int32{6, 5, 11, 5, -7, 8, 9}; attr.Skills != want {
		t.Errorf("skills = %v, want %v", attr.Skills, want)
	}
	if want := [7]int32{0, 135, 135, 0, 150, 0, 0}; attr.SkillsPercent != want {
		t.Errorf("skillsPercent = %v, want %v", attr.SkillsPercent, want)
	}
	if want := [5]int32{100, -200, 3, 0, 4}; attr.Stats != want {
		t.Errorf("stats = %v, want %v", attr.Stats, want)
	}
	if want := [5]int32{110, 0, 0, 0, 120}; attr.StatsPercent != want {
		t.Errorf("statsPercent = %v, want %v", attr.StatsPercent, want)
	}
	if attr.HealthGain != 0 {
		t.Errorf("attributes stored a regeneration key: %+v", attr)
	}
	regen, regenDefault, soul := conds[1], conds[2], conds[3]
	if regen.Type != uint32(enums.ConditionRegeneration) || regen.Ticks != 450000 || regen.HealthGain != 1 || regen.HealthTicks != 2000 ||
		regen.ManaGain != 4 || regen.ManaTicks != 3000 {
		t.Errorf("regeneration: %+v", regen)
	}
	if regenDefault.HealthTicks != 1000 || regenDefault.ManaTicks != 1000 || regenDefault.HealthGain != 0 || regenDefault.ManaGain != 0 {
		t.Errorf("default regeneration: %+v", regenDefault)
	}
	if soul.Type != uint32(enums.ConditionSoul) || soul.Ticks != 240000 || soul.SoulGain != 1 || soul.SoulTicks != 120000 {
		t.Errorf("soul: %+v", soul)
	}
}

func TestDoAddAndRemoveCondition(t *testing.T) {
	w := newTestWorld(t)
	w.assemble(t, `
		model = createConditionObject(CONDITION_DRUNK, 60000, false, 4)
		damage = createConditionObject(CONDITION_POISON)
		addDamageCondition(damage, 2, 2000, -3)
		outfit = createConditionObject(CONDITION_OUTFIT, 1000)
		addOutfitCondition(outfit, {lookType = 128})
	`)
	if got := w.castBody(t, `
		assert(doAddCondition(cid, model))
		assert(doAddCondition(cid, damage))
		assert(doAddCondition(cid, outfit))
		addDamageCondition(damage, 1, 500, -9)       -- The applied copy stays unchanged
		addOutfitCondition(outfit, {lookType = 999})
		assert(not doAddCondition(0x10000099, model))  -- Unknown creature
		assert(not doAddCondition(cid, 987654))        -- Unknown model
		assert(doRemoveCondition(cid, CONDITION_DRUNK))
		assert(doRemoveCondition(cid, CONDITION_POISON, 4))
		assert(doRemoveCondition(cid, CONDITION_OUTFIT, 0))
		assert(not doRemoveCondition(0x10000099, CONDITION_DRUNK))
	`); got != enums.RET_NOERROR || strings.Count(w.log.String(), "Creature not found") != 2 || strings.Count(w.log.String(), "Condition not found") != 1 {
		t.Fatalf("doAddCondition: %v, log: %s", got, w.log.String())
	}
	if len(w.host.conditions) != 3 {
		t.Fatalf("ApplyCondition: %+v", w.host.conditions)
	}
	for _, c := range w.host.conditions {
		if c.cid != w.p.id {
			t.Errorf("creature %d", c.cid)
		}
	}
	drunk, poison, outfit := w.host.conditions[0].spec, w.host.conditions[1].spec, w.host.conditions[2].spec
	if drunk.Type != uint32(enums.ConditionDrunk) || drunk.Ticks != 60000 || drunk.SubID != 4 || drunk.ID != enums.CONDITIONID_COMBAT {
		t.Errorf("drunk: %+v", drunk)
	}
	if poison.Damage == nil || len(poison.Damage.List) != 2 || poison.Ticks != 4000 || len(outfit.Outfits) != 1 || outfit.Outfits[0].LookType != 128 {
		t.Errorf("copy passed to World changed with the template: %+v / %+v", poison, outfit)
	}
	if want := []conditionRemoval{{w.p.id, uint32(enums.ConditionDrunk), 0}, {w.p.id, uint32(enums.ConditionPoison), 4}, {w.p.id, conditionOutfit, 0}}; !slices.Equal(w.host.removals4, want) {
		t.Errorf("RemoveCondition: %+v", w.host.removals4)
	}
}
