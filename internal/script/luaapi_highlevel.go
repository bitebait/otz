// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) registerHighLevelAPI(b *Binder) {
	_ = b.Set("", "getTileItemById", a.getTileItemById)
	_ = b.Set("", "getContainerCap", a.getContainerCap)
	_ = b.Set("", "getInstantSpellInfo", a.getInstantSpellInfo)
}

func (a *luaAPI) getTileItemById(L *lua.LState) int {
	p := newPopper(L)
	subType := int32(-1)
	if L.GetTop() > 2 {
		subType = int32(p.number())
	}
	itemID := uint16(p.number()) // Game::findItemOfType narrows the item ID to uint16.
	pos, _ := p.position()
	env := a.env(L)

	var found *world.Item
	if tile := a.d.Map.Tile(pos); tile != nil {
		for index := uint32(0); ; index++ {
			item, creature := tile.GetThing(index)
			if item == nil && creature == nil {
				break
			}
			if item != nil && item.ID == itemID && (subType == -1 || int32(item.SubType()) == subType) {
				found = item
				break
			}
		}
	}
	L.Push(pushThing(L, itemOrNil(found), env, 0))
	return 1
}

func (a *luaAPI) getContainerCap(L *lua.LState) int {
	container := a.env(L).getContainerByUID(newPopper(L).uid())
	if container == nil {
		a.notFound("luaGetContainerCap", luaErrContainerNotFound)
		return pushBool(L, false)
	}
	return pushNum(L, float64(container.ContainerCapacity()))
}

func (a *luaAPI) getInstantSpellInfo(L *lua.LState) int {
	var spell *InstantSpell
	if a.m.Spells != nil {
		spell = a.m.Spells.GetInstantSpellByName(newPopper(L).str())
	}
	if spell == nil {
		a.notFound("luaGetInstantSpellInfo", luaErrSpellNotFound)
		return pushBool(L, false)
	}
	return pushInstantSpellInfo(L, spell, spell.mana)
}

func pushInstantSpellInfo(L *lua.LState, spell *InstantSpell, mana int32) int {
	tbl := L.NewTable()
	setStr(tbl, "name", spell.name)
	setStr(tbl, "words", spell.Words())
	setI32(tbl, "level", int64(spell.level))
	setI32(tbl, "mlevel", int64(spell.magLevel))
	setI32(tbl, "mana", int64(mana))
	setI32(tbl, "manapercent", int64(spell.manaPercent))
	L.Push(tbl)
	return 1
}
