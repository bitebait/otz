// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"

	lua "github.com/yuin/gopher-lua"
)

func (a *luaAPI) doPlayerLearnInstantSpell(L *lua.LState) int {
	args := newPopper(L)
	name := args.str()
	player := a.env(L).getPlayerByUID(args.uid())
	if player == nil {
		a.notFound("luaDoPlayerLearnInstantSpell", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	if a.m.Spells == nil {
		return pushBool(L, false)
	}
	spell := a.m.Spells.GetInstantSpellByName(name)
	if spell == nil {
		return pushBool(L, false)
	}
	player.LearnInstantSpell(spell.name)
	return pushBool(L, true)
}

func (a *luaAPI) getPlayerLearnedInstantSpell(L *lua.LState) int {
	args := newPopper(L)
	name := args.str()
	player := a.env(L).getPlayerByUID(args.uid())
	if player == nil {
		a.notFound("luaGetPlayerLearnedInstantSpell", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, a.m.Spells != nil && a.m.Spells.GetInstantSpellByName(name) != nil && player.LearnedSpell(name))
}

func (a *luaAPI) getPlayerInstantSpellCount(L *lua.LState) int {
	player := a.env(L).getPlayerByUID(newPopper(L).uid())
	if player == nil {
		a.notFound("luaGetPlayerInstantSpellCount", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	return pushNum(L, float64(a.m.Spells.instantCount(player)))
}

func (a *luaAPI) getPlayerInstantSpellInfo(L *lua.LState) int {
	args := newPopper(L)
	index := uint32(args.number()) // The spell index is zero-based and unsigned.
	player := a.env(L).getPlayerByUID(args.uid())
	if player == nil {
		a.notFound("luaGetPlayerInstantSpellInfo", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	spell := a.m.Spells.instantByIndex(player, index)
	if spell == nil {
		a.notFound("luaGetPlayerInstantSpellInfo", luaErrSpellNotFound)
		return pushBool(L, false)
	}
	mana := spell.mana
	if spell.manaPercent != 0 {
		mana = int32(math.Floor(float64(player.MaxMana()*spell.manaPercent) / 100))
	}
	return pushInstantSpellInfo(L, spell, mana)
}
