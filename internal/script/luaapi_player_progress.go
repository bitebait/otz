// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
)

func (a *luaAPI) doCreatureAddHealth(L *lua.LState) int {
	p := newPopper(L)
	args := L.GetTop()
	force := args > 4 && p.number() != 0
	color := enums.COLOR_UNKNOWN
	if args > 3 {
		color = enums.Color(p.number())
	}
	effect := enums.MAGIC_EFFECT_UNKNOWN
	if args > 2 {
		effect = enums.MagicEffect(p.number())
	}
	change := int32(p.number())
	c := a.popCreature(L, p, "luaDoCreatureAddHealth")
	if c == nil {
		return pushBool(L, false)
	}
	if change != 0 {
		a.d.Combat.CreatureAddHealth(c, change, effect, color, force)
	}
	return pushBool(L, true)
}

func (a *luaAPI) doCreatureAddMana(L *lua.LState) int {
	p := newPopper(L)
	aggressive := L.GetTop() <= 2 || p.number() != 0
	change := int32(p.number())
	c := a.popCreature(L, p, "luaDoCreatureAddMana")
	if c == nil {
		return pushBool(L, false)
	}
	a.d.Combat.CreatureAddMana(c, change, aggressive)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerAddSoul(L *lua.LState) int {
	p := newPopper(L)
	change := int32(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerAddSoul")
	if player == nil {
		return pushBool(L, false)
	}
	player.ChangeSoul(change)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerAddSpentMana(L *lua.LState) int {
	p := newPopper(L)
	multiplier := L.GetTop() <= 2 || p.number() != 0
	amount := p.uid()
	player := a.popPlayer(L, p, "luaDoPlayerAddSpentMana")
	if player == nil {
		return pushBool(L, false)
	}
	player.AddSpentMana(amount, multiplier)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerAddSkillTry(L *lua.LState) int {
	p := newPopper(L)
	multiplier := L.GetTop() <= 3 || p.number() != 0
	amount, skill := p.uid(), p.uid()
	player := a.popPlayer(L, p, "luaDoPlayerAddSkillTry")
	if player == nil {
		return pushBool(L, false)
	}
	player.AddSkillTry(skill, amount, multiplier)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerAddExperience(L *lua.LState) int {
	p := newPopper(L)
	amount := p.number()
	player := a.popPlayer(L, p, "luaDoPlayerAddExperience")
	return pushBool(L, player != nil && player.AddExperienceFromScript(amount))
}

func (a *luaAPI) getPlayerSkillTries(L *lua.LState) int {
	p := newPopper(L)
	skill := p.uid()
	if player := a.popPlayer(L, p, "luaGetPlayerSkillTries"); player != nil {
		if tries, ok := player.SkillTries(skill); ok {
			return pushNum(L, float64(tries))
		}
	}
	return pushBool(L, false)
}

func (a *luaAPI) getPlayerRequiredMana(L *lua.LState) int {
	p := newPopper(L)
	level := p.uid()
	if player := a.popPlayer(L, p, "luaGetPlayerRequiredMana"); player != nil {
		return pushNum(L, float64(player.RequiredMana(level)))
	}
	return pushBool(L, false)
}

func (a *luaAPI) getPlayerRequiredSkillTries(L *lua.LState) int {
	p := newPopper(L)
	level, skill := int32(p.number()), int32(p.number())
	if player := a.popPlayer(L, p, "luaGetPlayerRequiredSkillTries"); player != nil {
		return pushNum(L, float64(player.RequiredSkillTries(skill, level)))
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerSetRate(L *lua.LState) int {
	p := newPopper(L)
	rate := float32(luavm.ToFloat(p.value()))
	skill := p.uid()
	player := a.popPlayer(L, p, "luaDoPlayerSetRate")
	return pushBool(L, player != nil && player.SetRate(skill, rate))
}

func (a *luaAPI) doPlayerSetStamina(L *lua.LState) int {
	p := newPopper(L)
	minutes := p.uid()
	player := a.popPlayer(L, p, "luaDoPlayerSetStamina")
	if player == nil {
		return pushBool(L, false)
	}
	player.SetStaminaMinutes(minutes)
	return pushBool(L, true)
}
