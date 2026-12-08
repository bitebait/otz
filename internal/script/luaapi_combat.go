// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
)

func (a *luaAPI) getCreatureHideHealth(L *lua.LState) int {
	c := a.popCreature(L, newPopper(L), "luaGetCreatureHideHealth")
	return pushBool(L, c != nil && c.HideHealth())
}

func (a *luaAPI) getCreatureSpeakType(L *lua.LState) int {
	c := a.popCreature(L, newPopper(L), "luaGetCreatureSpeakType")
	if c == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(c.SpeakType()))
}

func (a *luaAPI) doCreatureSetSpeakType(L *lua.LState) int {
	const fn = "luaDoCreatureSetSpeakType"
	p := newPopper(L)
	class := enums.SpeakClasses(p.number())
	c := a.popCreature(L, p, fn)
	if c == nil {
		return pushBool(L, false)
	}
	if class < enums.SPEAK_CLASS_FIRST || class > enums.SPEAK_CLASS_LAST {
		a.errorEx(fn, "Invalid speak type!")
		return pushBool(L, false)
	}
	c.SetSpeakType(class)
	return pushBool(L, true)
}

func (a *luaAPI) setCreatureMaxHealth(L *lua.LState) int {
	p := newPopper(L)
	limit := p.uid() // The world stores the uint32 bit pattern in an int32 field.
	if c := a.popCreature(L, p, "luaSetCreatureMaxHealth"); c != nil {
		c.SetMaxHealth(limit)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) setCreatureMaxMana(L *lua.LState) int {
	p := newPopper(L)
	limit := p.uid() // The world stores the uint32 bit pattern in an int32 field.
	if c := a.popCreature(L, p, "luaSetCreatureMaxMana"); c != nil {
		c.SetMaxMana(limit)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doCreatureSetDropLoot(L *lua.LState) int {
	p := newPopper(L)
	drop := p.number() != 0
	if c := a.popCreature(L, p, "luaDoCreatureSetDropLoot"); c != nil {
		c.SetDropLoot(drop)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) getCreatureBaseSpeed(L *lua.LState) int {
	c := a.popCreature(L, newPopper(L), "luaGetCreatureBaseSpeed")
	if c == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(int32(c.BaseSpeed())))
}

func (a *luaAPI) doCreatureSetHideHealth(L *lua.LState) int {
	p := newPopper(L)
	hide := p.number() != 0
	if c := a.popCreature(L, p, "luaDoCreatureSetHideHealth"); c != nil {
		a.d.CreatureAppearance.SetHideHealth(c, hide)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doMonsterSetTarget(L *lua.LState) int {
	const fn = "luaDoMonsterSetTarget"
	p := newPopper(L)
	targetUID := p.uid()
	m := a.popCreature(L, p, fn)
	if m == nil {
		return pushBool(L, false)
	}
	if !m.IsMonster() {
		a.notFound(fn, luaErrMonsterNotFound)
		return pushBool(L, false)
	}
	target := a.env(L).getCreatureByUID(targetUID)
	if target == nil {
		a.notFound(fn, luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, a.d.Monster.MonsterSetTarget(m, target))
}

func (a *luaAPI) doMonsterChangeTarget(L *lua.LState) int {
	const fn = "luaDoMonsterChangeTarget"
	m := a.popCreature(L, newPopper(L), fn)
	if m == nil {
		return pushBool(L, false)
	}
	if !m.IsMonster() {
		a.notFound(fn, luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	a.d.Monster.MonsterChangeTarget(m)
	return pushBool(L, true)
}

func (a *luaAPI) doTargetCombatDispel(L *lua.LState) int {
	const fn = "luaDoTargetCombatDispel"
	p := newPopper(L)
	effect, dispel, targetUID := p.uid(), p.uid(), p.uid()
	caster, ok := a.combatCaster(L, fn, p.uid())
	if !ok {
		return pushBool(L, false)
	}
	target, ok := a.combatTarget(L, fn, targetUID)
	if !ok {
		return pushBool(L, false)
	}
	params := effectParams(enums.COMBAT_NONE, effect)
	params.Dispel = dispel
	a.d.Combat.CombatDispel(caster, target, params)
	return pushBool(L, true)
}

func (a *luaAPI) doChangeSpeed(L *lua.LState) int {
	p := newPopper(L)
	delta := int32(p.number())
	if c := a.popCreature(L, p, "luaDoChangeSpeed"); c != nil {
		a.d.Combat.ChangeSpeed(c, delta)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}
