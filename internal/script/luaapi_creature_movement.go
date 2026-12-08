// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) doTileQueryAdd(L *lua.LState) int {
	p := newPopper(L)
	displayError := true
	if L.GetTop() > 3 {
		displayError = p.number() != 0
	}
	var flags uint32
	if L.GetTop() > 2 {
		flags = p.uid()
	}
	pos, _ := p.position()
	uid := p.uid()
	if a.d.Map.Tile(pos) == nil {
		if displayError {
			a.notFound("luaDoTileQueryAdd", luaErrTileNotFound)
		}
		return pushNum(L, float64(enums.RET_NOTPOSSIBLE))
	}
	t, ok := a.env(L).getThingByUID(uid)
	if !ok {
		if displayError {
			a.notFound("luaDoTileQueryAdd", luaErrThingNotFound)
		}
		return pushNum(L, float64(enums.RET_NOTPOSSIBLE))
	}
	return pushNum(L, float64(a.d.Map.TileQueryAdd(pos, t.item, t.creature, flags)))
}

func (a *luaAPI) doMoveCreature(L *lua.LState) int {
	p := newPopper(L)
	flags := world.FLAG_NOLIMIT
	if L.GetTop() > 2 {
		flags = p.uid()
	}
	dir := position.Direction(p.number())
	if dir < position.NORTH || dir > position.NORTHEAST {
		return pushBool(L, false)
	}
	c := a.env(L).getCreatureByUID(p.uid())
	if c == nil {
		a.notFound("luaDoMoveCreature", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	return pushNum(L, float64(a.d.Map.MoveCreature(c, dir, flags)))
}

func (a *luaAPI) doCreatureSetNoMove(L *lua.LState) int {
	p := newPopper(L)
	block := p.number() != 0
	c := a.env(L).getCreatureByUID(p.uid())
	if c == nil {
		a.notFound("luaDoCreatureSetNoMove", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	c.SetNoMove(block)
	return pushBool(L, true)
}

func (a *luaAPI) doCreatureSetLookDirection(L *lua.LState) int {
	p := newPopper(L)
	dir := position.Direction(p.number())
	c := a.env(L).getCreatureByUID(p.uid())
	if c == nil {
		a.notFound("luaDoCreatureSetLookDir", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	if dir < position.NORTH || dir > position.WEST {
		return pushBool(L, false)
	}
	a.d.Map.TurnCreature(c, dir)
	return pushBool(L, true)
}

func (a *luaAPI) doRemoveConditions(L *lua.LState) int {
	p := newPopper(L)
	onlyPersistent := L.GetTop() <= 1 || p.number() != 0
	c := a.popCreature(L, p, "luaDoRemoveConditions")
	if c == nil {
		return pushBool(L, false)
	}
	a.d.Combat.RemoveConditions(c, onlyPersistent)
	return pushBool(L, true)
}

// Outfit duration is signed milliseconds. A value of −1 is unlimited.
func (a *luaAPI) doSetCreatureOutfit(L *lua.LState) int {
	p := newPopper(L)
	duration := int32(-1)
	if L.GetTop() > 2 {
		duration = int32(p.number())
	}
	outfit := readOutfit(L, p.value())
	c := a.popCreature(L, p, "luaSetCreatureOutfit")
	return pushBool(L, c != nil && a.d.CreatureAppearance.SetCreatureOutfit(c, outfit, duration))
}
