// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
)

func (a *luaAPI) doPlayerUnlearnInstantSpell(L *lua.LState) int {
	p := newPopper(L)
	name := p.str()
	player := a.popPlayer(L, p, "luaDoPlayerUnlearnInstantSpell")
	if player == nil || a.m.Spells == nil {
		return pushBool(L, false)
	}
	spell := a.m.Spells.GetInstantSpellByName(name)
	if spell == nil {
		return pushBool(L, false)
	}
	player.UnlearnInstantSpell(spell.name)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerRemoveOutfit(L *lua.LState) int {
	return a.removePlayerOutfit(L, "luaDoPlayerRemoveOutfit", Player.RemoveOutfitByLookType)
}

func (a *luaAPI) doPlayerRemoveOutfitId(L *lua.LState) int {
	return a.removePlayerOutfit(L, "luaDoPlayerRemoveOutfitId", Player.RemoveOutfit)
}

func (a *luaAPI) removePlayerOutfit(L *lua.LState, fn string, remove func(Player, uint32, uint32) bool) int {
	p := newPopper(L)
	addons := uint32(0xFF)
	if L.GetTop() > 2 {
		addons = p.uid()
	}
	id := p.uid()
	player := a.popPlayer(L, p, fn)
	return pushBool(L, player != nil && remove(player, id, addons))
}

func (a *luaAPI) doPlayerSetMaxCapacity(L *lua.LState) int {
	p := newPopper(L)
	capacity := luavm.ToFloat(p.value())
	if player := a.popPlayer(L, p, "luaDoPlayerSetMaxCapacity"); player != nil {
		player.SetCapacity(capacity)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerSetMagicLevel(L *lua.LState) int {
	p := newPopper(L)
	value := uint64(p.number())
	if player := a.popPlayer(L, p, "luaDoPlayerSetMagicLevel"); player != nil {
		player.SetMagicLevel(value)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerSetSkillLevel(L *lua.LState) int {
	p := newPopper(L)
	value := p.uid()
	skill := enums.Skills(int32(p.number()))
	player := a.popPlayer(L, p, "luaDoPlayerSetSkillLevel")
	if player == nil || skill < enums.SKILL_FIRST || skill > enums.SKILL_LAST {
		return pushBool(L, false)
	}
	return pushBool(L, player.SetSkillLevel(skill, value))
}
