// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) doAddCondition(L *lua.LState) int {
	p := newPopper(L)
	conditionID := p.uid()
	creature := a.env(L).getCreatureByUID(p.uid())
	if creature == nil {
		a.notFound("luaDoAddCondition", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	model, ok := a.d.runtime().conditions[conditionID]
	if !ok {
		a.notFound("luaDoAddCondition", luaErrConditionNotFound)
		return pushBool(L, false)
	}
	a.d.Combat.ApplyCondition(creature.ID(), cloneCondition(model.spec))
	return pushBool(L, true)
}

func (a *luaAPI) doRemoveCondition(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	subID := uint32(0)
	if params > 2 {
		subID = p.uid()
	}
	kind := p.uid()
	creature := a.env(L).getCreatureByUID(p.uid())
	if creature == nil {
		a.notFound("luaDoRemoveCondition", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	a.d.Combat.RemoveCondition(creature.ID(), kind, subID)
	return pushBool(L, true)
}

func (a *luaAPI) doCombat(L *lua.LState) int {
	const fn = "luaDoCombat"
	p := newPopper(L)
	v := p.variant()
	id, cid := p.uid(), p.uid()
	env := a.env(L)
	var caster Creature
	if cid != 0 {
		caster = env.getCreatureByUID(cid)
		if caster == nil {
			a.notFound(fn, luaErrCreatureNotFound)
			return pushBool(L, false)
		}
	}
	c := a.combat(fn, id)
	if c == nil {
		return pushBool(L, false)
	}
	if v.kind == variantNone {
		a.notFound(fn, luaErrVariantNotFound)
		return pushBool(L, false)
	}
	host := a.d.Combat
	if host == nil {
		return luavm.NotImplemented("doCombat")(L)
	}
	var casterID uint32
	if caster != nil {
		casterID = caster.ID()
	}
	variant := v.combatVariant()
	c.resources.retain()
	defer c.resources.release()
	return pushBool(L, host.DoCombat(casterID, &c.combat, variant))
}

func (a *luaAPI) combatCaster(L *lua.LState, fn string, cid uint32) (id uint32, ok bool) {
	if cid == 0 {
		return 0, true
	}
	c := a.env(L).getCreatureByUID(cid)
	if c == nil {
		a.notFound(fn, luaErrCreatureNotFound)
		return 0, false
	}
	return c.ID(), true
}

func (a *luaAPI) combatTarget(L *lua.LState, fn string, uid uint32) (id uint32, ok bool) {
	c := a.env(L).getCreatureByUID(uid)
	if c == nil {
		a.notFound(fn, luaErrCreatureNotFound)
		return 0, false
	}
	return c.ID(), true
}

func (a *luaAPI) combatArea(fn string, areaID uint32) (area *world.CombatArea, ok bool) {
	if areaID == 0 {
		return nil, true
	}
	if area = a.d.runtime().areas[areaID]; area != nil {
		return area, true
	}
	a.notFound(fn, luaErrAreaNotFound)
	return nil, false
}

func effectParams(kind enums.CombatType, effect uint32) world.CombatParams {
	params := world.NewCombatParams()
	params.Type = kind
	params.Impact = uint8(effect)
	return params
}

func (a *luaAPI) doCombatAreaHealth(L *lua.LState) int {
	const fn = "luaDoCombatAreaHealth"
	p := newPopper(L)
	effect := p.uid()
	maxChange, minChange := int32(p.number()), int32(p.number())
	areaID := p.uid()
	pos, _ := p.position()
	kind := enums.CombatType(int32(p.number()))
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	area, ok := a.combatArea(fn, areaID)
	if !ok {
		return pushBool(L, false)
	}
	a.d.Combat.CombatAreaHealth(caster, pos, area, minChange, maxChange, effectParams(kind, effect))
	return pushBool(L, true)
}

func (a *luaAPI) doTargetCombatHealth(L *lua.LState) int {
	const fn = "luaDoTargetCombatHealth"
	p := newPopper(L)
	effect := p.uid()
	maxChange, minChange := int32(p.number()), int32(p.number())
	kind := enums.CombatType(int32(p.number()))
	targetUID := p.uid()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	target, ok := a.combatTarget(L, fn, targetUID)
	if !ok {
		return pushBool(L, false)
	}
	a.d.Combat.CombatHealth(caster, target, minChange, maxChange, effectParams(kind, effect))
	return pushBool(L, true)
}

func (a *luaAPI) doCombatAreaMana(L *lua.LState) int {
	const fn = "luaDoCombatAreaMana"
	p := newPopper(L)
	effect := p.uid()
	maxChange, minChange := int32(p.number()), int32(p.number())
	areaID := p.uid()
	pos, _ := p.position()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	area, ok := a.combatArea(fn, areaID)
	if !ok {
		return pushBool(L, false)
	}
	a.d.Combat.CombatAreaMana(caster, pos, area, minChange, maxChange, effectParams(enums.COMBAT_NONE, effect))
	return pushBool(L, true)
}

func (a *luaAPI) doTargetCombatMana(L *lua.LState) int {
	const fn = "luaDoTargetCombatMana"
	p := newPopper(L)
	effect := p.uid()
	maxChange, minChange := int32(p.number()), int32(p.number())
	targetUID := p.uid()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	target, ok := a.combatTarget(L, fn, targetUID)
	if !ok {
		return pushBool(L, false)
	}
	a.d.Combat.CombatMana(caster, target, minChange, maxChange, effectParams(enums.COMBAT_NONE, effect))
	return pushBool(L, true)
}
