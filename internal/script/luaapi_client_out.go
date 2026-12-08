// SPDX-License-Identifier: GPL-3.0-or-later

package script

import lua "github.com/yuin/gopher-lua"

func (a *luaAPI) doPlayerSendTutorial(L *lua.LState) int {
	p := newPopper(L)
	id := uint8(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerSendTutorial")
	if player == nil {
		return pushBool(L, false)
	}
	player.SendTutorial(id)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerAddMapMark(L *lua.LState) int {
	p := newPopper(L)
	var description string
	if L.GetTop() > 3 {
		description = p.str()
	}
	mark := uint8(p.number())
	pos, _ := p.position()
	player := a.popPlayer(L, p, "luaDoPlayerAddMapMark")
	if player == nil {
		return pushBool(L, false)
	}
	player.SendMapMarker(pos, mark, description)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerSendExtendedOpcode(L *lua.LState) int {
	p := newPopper(L)
	buffer := p.str()
	opcode := int32(p.number()) // r3777 converts through int32 before narrowing the opcode to uint8.
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		return pushBool(L, false)
	}
	player.SendExtendedOpcode(uint8(opcode), buffer)
	return pushBool(L, true)
}
