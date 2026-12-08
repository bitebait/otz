// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
)

func (a *luaAPI) getPlayerFreeCap(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoFreeCap)
}

func (a *luaAPI) getPlayerNameDescription(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoNameDesc)
}

func (a *luaAPI) getPlayerSpecialDescription(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoSpecialDesc)
}

func (a *luaAPI) getPlayerLossSkill(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoLossSkill)
}

func (a *luaAPI) isPlayerSaving(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoSaving)
}

func (a *luaAPI) getPlayerLastLoad(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoLastLoad)
}

func (a *luaAPI) getPlayerLight(L *lua.LState) int {
	player := a.popPlayer(L, newPopper(L), "luaGetPlayerLight")
	if player == nil {
		return pushBool(L, false)
	}
	light := player.CreatureLight()
	L.Push(lua.LNumber(light.Level))
	L.Push(lua.LNumber(light.Color))
	return 2
}

func (a *luaAPI) getPlayerWeapon(L *lua.LState) int {
	p := newPopper(L)
	ignoreAmmo := L.GetTop() > 1 && p.number() != 0
	player := a.popPlayer(L, p, "luaGetPlayerWeapon")
	if player == nil {
		L.Push(lua.LNil)
		return 1
	}
	L.Push(pushThing(L, thing{item: player.Weapon(ignoreAmmo)}, a.env(L), 0))
	return 1
}

func (a *luaAPI) doPlayerSetNameDescription(L *lua.LState) int {
	p := newPopper(L)
	description := p.str()
	if player := a.popPlayer(L, p, "luaDoPlayerSetNameDescription"); player != nil {
		player.AppendNameDescription(description)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerSetSpecialDescription(L *lua.LState) int {
	p := newPopper(L)
	description := p.str()
	if player := a.popPlayer(L, p, "luaDoPlayerSetSpecialDescription"); player != nil {
		player.SetSpecialDescription(description)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) getPlayerLossPercent(L *lua.LState) int {
	p := newPopper(L)
	kind := uint8(p.number()) // Narrow to uint8 before validating the range.
	player := a.popPlayer(L, p, "luaGetPlayerLossPercent")
	if player == nil || kind > uint8(enums.LOSS_LAST) {
		return pushBool(L, false)
	}
	return pushNum(L, float64(player.LossPercent(int(kind))))
}

func (a *luaAPI) doPlayerSetLossSkill(L *lua.LState) int {
	p := newPopper(L)
	lose := p.number() != 0
	if player := a.popPlayer(L, p, "luaDoPlayerSetLossSkill"); player != nil {
		player.SetLossSkill(lose)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerSwitchSaving(L *lua.LState) int {
	if player := a.popPlayer(L, newPopper(L), "luaDoPlayerSwitchSaving"); player != nil {
		player.SwitchSaving()
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) getPlayerRates(L *lua.LState) int {
	player := a.popPlayer(L, newPopper(L), "luaGetPlayerRates")
	if player == nil {
		return pushBool(L, false)
	}
	rates := L.NewTable()
	for skill, rate := range player.Rates() {
		rates.RawSetInt(skill, lua.LNumber(rate))
	}
	L.Push(rates)
	return 1
}
