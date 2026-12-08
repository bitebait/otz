// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

type conditionModel struct {
	spec world.ConditionSpec
}

const (
	conditionHaste        = uint32(enums.ConditionHaste)
	conditionParalyze     = uint32(enums.ConditionParalyze)
	conditionOutfit       = uint32(enums.ConditionOutfit)
	conditionLight        = uint32(enums.ConditionLight)
	conditionRegeneration = uint32(enums.ConditionRegeneration)
	conditionSoul         = uint32(enums.ConditionSoul)
	conditionAttributes   = uint32(enums.ConditionAttributes)
	conditionHunting      = uint32(enums.ConditionHunting)
	damageConditions      = uint32(enums.ConditionPoison | enums.ConditionFire | enums.ConditionEnergy | enums.ConditionPhysical |
		enums.ConditionDrown | enums.ConditionFreezing | enums.ConditionDazzled | enums.ConditionCursed)

	conditionParamOwner           = 1
	conditionParamTicks           = 2
	conditionParamHealthGain      = 4
	conditionParamHealthTicks     = 5
	conditionParamManaGain        = 6
	conditionParamManaTicks       = 7
	conditionParamDelayed         = 8
	conditionParamSpeed           = 9
	conditionParamLightLevel      = 10
	conditionParamLightColor      = 11
	conditionParamSoulGain        = 12
	conditionParamSoulTicks       = 13
	conditionParamMinValue        = 14
	conditionParamMaxValue        = 15
	conditionParamStartValue      = 16
	conditionParamTickInterval    = 17
	conditionParamForceUpdate     = 18
	conditionParamSkillMelee      = 19
	conditionParamSkillFishing    = 26
	conditionParamStatMaxHealth   = 27
	conditionParamStatMagicLevel  = 30
	conditionParamStatPercent     = 31
	conditionParamStatPercentEnd  = 34
	conditionParamSkillPercent    = 35
	conditionParamSkillPercentEnd = 42
	conditionParamPeriodicDamage  = 43
	conditionParamBuff            = 44
	conditionParamSubID           = 45
)

func (a *luaAPI) createConditionObject(L *lua.LState) int {
	p := newPopper(L)
	s := world.ConditionSpec{ID: enums.CONDITIONID_COMBAT}
	if L.GetTop() > 3 {
		s.SubID = p.uid()
	}
	if L.GetTop() > 2 {
		s.Buff = p.number() != 0
	}
	if L.GetTop() > 1 {
		s.Ticks = int32(p.number())
	}
	s.Type = p.uid()
	if s.Type == 0 || s.Type > conditionHunting || s.Type&(s.Type-1) != 0 {
		a.notFound("luaCreateConditionObject", luaErrConditionNotFound)
		return pushBool(L, false)
	}
	c := conditionModel{spec: s}
	switch {
	case s.Type&damageConditions != 0:
		c.spec.Ticks = 0
		c.spec.Damage = &world.DamageSpec{TickInterval: 2000}
	case s.Type == conditionRegeneration:
		c.spec.HealthTicks, c.spec.ManaTicks = 1000, 1000
	}
	rt := a.d.runtime()
	env := a.env(L)
	id := rt.nextObjectID()
	rt.conditions[id] = c
	if a.loading() && !a.d.Stack.Env().TimerEvent && !env.runtimeBuffer {
		env.trackObject(a.d.Stack.Env().Interface, id)
	} else {
		env.tempConditions = append(env.tempConditions, id)
	}
	return pushNum(L, float64(id))
}

func isSpeed(kind uint32) bool { return kind == conditionHaste || kind == conditionParalyze }

func (a *luaAPI) setConditionParam(L *lua.LState) int {
	p := newPopper(L)
	value, key, id := int32(p.number()), p.uid(), p.uid()
	conditions := a.d.runtime().conditions
	c, ok := conditions[id]
	if !ok {
		a.notFound("luaSetConditionParam", luaErrConditionNotFound)
		return pushBool(L, false)
	}
	switch {
	case key == conditionParamTicks:
		c.spec.Ticks = value
	case key == conditionParamBuff:
		c.spec.Buff = value != 0
	case key == conditionParamSubID:
		c.spec.SubID = uint32(value)
	case key == conditionParamSpeed && isSpeed(c.spec.Type):
		c.spec.SpeedDelta = value
		c.spec.Type = conditionParalyze
		if value > 0 {
			c.spec.Type = conditionHaste
		}
	case key == conditionParamLightLevel && c.spec.Type == conditionLight:
		c.spec.LightLevel = uint32(value)
	case key == conditionParamLightColor && c.spec.Type == conditionLight:
		c.spec.LightColor = uint32(value)
	case c.spec.Damage != nil && setDamageParam(&c.spec, key, value):
	case c.spec.Type == conditionAttributes && setAttributesParam(&c.spec, key, value):
	case c.spec.Type == conditionRegeneration && setRegenerationParam(&c.spec, key, value):
	case c.spec.Type == conditionSoul && setSoulParam(&c.spec, key, value):
	}
	conditions[id] = c
	return pushBool(L, true)
}

func skillIndexes(key uint32) []int {
	switch key {
	case conditionParamSkillMelee, conditionParamSkillPercent:
		return []int{int(enums.SKILL_CLUB), int(enums.SKILL_SWORD), int(enums.SKILL_AXE)}
	}
	if key > conditionParamSkillMelee && key <= conditionParamSkillFishing {
		return []int{int(key - conditionParamSkillMelee - 1)}
	}
	if key > conditionParamSkillPercent && key <= conditionParamSkillPercentEnd {
		return []int{int(key - conditionParamSkillPercent - 1)}
	}
	return nil
}

func setAttributesParam(spec *world.ConditionSpec, key uint32, value int32) bool {
	switch {
	case key >= conditionParamSkillMelee && key <= conditionParamSkillFishing:
		for _, i := range skillIndexes(key) {
			spec.Skills[i] = value
		}
	case key >= conditionParamSkillPercent && key <= conditionParamSkillPercentEnd:
		for _, i := range skillIndexes(key) {
			spec.SkillsPercent[i] = max(0, value)
		}
	case key >= conditionParamStatMaxHealth && key <= conditionParamStatMagicLevel:
		spec.Stats[statIndex(key-conditionParamStatMaxHealth)] = value
	case key >= conditionParamStatPercent && key <= conditionParamStatPercentEnd:
		spec.StatsPercent[statIndex(key-conditionParamStatPercent)] = max(0, value)
	default:
		return false
	}
	return true
}

func statIndex(n uint32) int {
	if n == 3 {
		return int(enums.STAT_MAGICLEVEL)
	}
	return int(n)
}

func setRegenerationParam(spec *world.ConditionSpec, key uint32, value int32) bool {
	switch key {
	case conditionParamHealthGain:
		spec.HealthGain = uint32(value)
	case conditionParamHealthTicks:
		spec.HealthTicks = uint32(value)
	case conditionParamManaGain:
		spec.ManaGain = uint32(value)
	case conditionParamManaTicks:
		spec.ManaTicks = uint32(value)
	default:
		return false
	}
	return true
}

func setSoulParam(spec *world.ConditionSpec, key uint32, value int32) bool {
	switch key {
	case conditionParamSoulGain:
		spec.SoulGain = uint32(value)
	case conditionParamSoulTicks:
		spec.SoulTicks = uint32(value)
	default:
		return false
	}
	return true
}

func setDamageParam(spec *world.ConditionSpec, key uint32, value int32) bool {
	d := spec.Damage
	switch key {
	case conditionParamOwner:
		spec.Owner = uint32(value)
	case conditionParamForceUpdate:
		spec.ForceUpdate = value != 0
	case conditionParamDelayed:
		spec.Delayed = value != 0
	case conditionParamMaxValue:
		d.Max = absInt32(value)
	case conditionParamMinValue:
		d.Min = absInt32(value)
	case conditionParamStartValue:
		d.Start = absInt32(value)
	case conditionParamTickInterval:
		d.TickInterval = absInt32(value)
		d.ZeroTickInterval = value == 0
	case conditionParamPeriodicDamage:
		d.Period = value
	default:
		return false
	}
	return true
}

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func addDamage(spec *world.ConditionSpec, rounds, time, value int32) bool {
	d := spec.Damage
	if rounds == -1 {
		d.TickInterval = absInt32(time)
		d.ZeroTickInterval = time == 0
		spec.Ticks = -1
		d.Period = value
		return true
	}
	if d.Period > 0 {
		return false
	}
	for i := int32(0); i < rounds; i++ {
		d.List = append(d.List, items.DamageInterval{Interval: time, Value: value})
		if spec.Ticks != -1 {
			spec.Ticks += time
		}
	}
	return true
}

func (a *luaAPI) setConditionFormula(L *lua.LState) int {
	p := newPopper(L)
	maxB, maxA := float32(luavm.ToFloat(p.value())), float32(luavm.ToFloat(p.value()))
	minB, minA := float32(luavm.ToFloat(p.value())), float32(luavm.ToFloat(p.value()))
	id := p.uid()
	conditions := a.d.runtime().conditions
	c, ok := conditions[id]
	if !ok || !isSpeed(c.spec.Type) {
		a.notFound("luaSetConditionFormula", luaErrConditionNotFound)
		return pushBool(L, false)
	}
	c.spec.MinA, c.spec.MinB, c.spec.MaxA, c.spec.MaxB = minA, minB, maxA, maxB
	conditions[id] = c
	return pushBool(L, true)
}

func cloneCondition(spec world.ConditionSpec) world.ConditionSpec {
	if spec.Damage != nil {
		damage := *spec.Damage
		damage.List = slices.Clone(damage.List)
		spec.Damage = &damage
	}
	spec.Outfits = slices.Clone(spec.Outfits)
	return spec
}

func (a *luaAPI) addDamageCondition(L *lua.LState) int {
	p := newPopper(L)
	value, time, rounds := int32(p.number()), int32(p.number()), int32(p.number())
	id := p.uid()
	conditions := a.d.runtime().conditions
	c, ok := conditions[id]
	if !ok || c.spec.Damage == nil {
		a.notFound("luaAddDamageCondition", luaErrConditionNotFound)
		return pushBool(L, false)
	}
	addDamage(&c.spec, rounds, time, value)
	conditions[id] = c
	return pushBool(L, true)
}

func (a *luaAPI) addOutfitCondition(L *lua.LState) int {
	p := newPopper(L)
	table := p.value()
	field := func(name string) int64 { return int64(luavm.ToFloat(L.GetField(table, name))) }
	outfit := enums.Outfit{
		LookAddons: uint8(field("lookAddons")),
		LookFeet:   uint8(field("lookFeet")), LookLegs: uint8(field("lookLegs")),
		LookBody: uint8(field("lookBody")), LookHead: uint8(field("lookHead")),
		LookTypeEx: uint16(field("lookTypeEx")), LookType: uint16(field("lookType")),
	}
	conditions := a.d.runtime().conditions
	id := p.uid()
	c, ok := conditions[id]
	if !ok || c.spec.Type&(conditionOutfit|conditionHaste|conditionParalyze) == 0 {
		a.notFound("luaAddOutfitCondition", luaErrConditionNotFound)
		return pushBool(L, false)
	}
	c.spec.Outfits = append(slices.Clip(c.spec.Outfits), outfit)
	conditions[id] = c
	return pushBool(L, true)
}
