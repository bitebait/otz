// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) directCondition(fn string, id, effect uint32) (world.CombatParams, bool) {
	model, ok := a.d.runtime().conditions[id]
	if !ok {
		a.notFound(fn, luaErrConditionNotFound)
		return world.CombatParams{}, false
	}
	params := effectParams(enums.COMBAT_NONE, effect)
	params.Conditions = []world.ConditionSpec{cloneCondition(model.spec)}
	return params, true
}

func (a *luaAPI) doTargetCombatCondition(L *lua.LState) int {
	const fn = "luaDoTargetCombatCondition"
	p := newPopper(L)
	effect, condition, targetUID := p.uid(), p.uid(), p.uid()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	target, ok := a.combatTarget(L, fn, targetUID)
	if !ok {
		return pushBool(L, false)
	}
	params, ok := a.directCondition(fn, condition, effect)
	if !ok {
		return pushBool(L, false)
	}
	a.d.Combat.CombatCondition(caster, target, params)
	return pushBool(L, true)
}

func (a *luaAPI) doCombatAreaCondition(L *lua.LState) int {
	const fn = "luaDoCombatAreaCondition"
	p := newPopper(L)
	effect, condition, areaID := p.uid(), p.uid(), p.uid()
	pos, _ := p.position()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	params, ok := a.directCondition(fn, condition, effect)
	if !ok {
		return pushBool(L, false)
	}
	area, ok := a.combatArea(fn, areaID)
	if !ok {
		return pushBool(L, false)
	}
	a.d.Combat.CombatAreaCondition(caster, pos, area, params)
	return pushBool(L, true)
}

func (a *luaAPI) doCombatAreaDispel(L *lua.LState) int {
	const fn = "luaDoCombatAreaDispel"
	p := newPopper(L)
	effect, dispel, areaID := p.uid(), p.uid(), p.uid()
	pos, _ := p.position()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	area, ok := a.combatArea(fn, areaID)
	if !ok {
		return pushBool(L, false)
	}
	params := effectParams(enums.COMBAT_NONE, effect)
	params.Dispel = dispel
	a.d.Combat.CombatAreaDispel(caster, pos, area, params)
	return pushBool(L, true)
}

func (a *luaAPI) getPartyMembers(L *lua.LState) int {
	player := a.env(L).getPlayerByUID(newPopper(L).uid())
	if player == nil {
		return pushBool(L, false)
	}
	members := player.PartyMembers()
	if len(members) == 0 {
		return pushBool(L, false)
	}
	list := L.CreateTable(len(members), 0)
	for _, member := range members {
		list.Append(lua.LNumber(member.ID()))
	}
	L.Push(list)
	return 1
}
