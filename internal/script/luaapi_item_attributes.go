// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) hasItemProperty(L *lua.LState) int {
	p := newPopper(L)
	prop := p.uid() // The original ITEMPROPERTY conversion preserves the full uint32.
	item := a.env(L).getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaHasItemProperty", luaErrItemNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, prop <= uint32(world.SUPPORTHANGABLE) && a.d.WorldItems.ItemHasProperty(item, world.ItemProperty(prop)))
}

func (a *luaAPI) getContainerSize(L *lua.LState) int {
	container := a.env(L).getContainerByUID(newPopper(L).uid())
	if container == nil {
		a.notFound("luaGetContainerSize", luaErrContainerNotFound)
		return pushBool(L, false)
	}
	return pushNum(L, float64(len(container.Contents())))
}

func (a *luaAPI) getContainerItem(L *lua.LState) int {
	p := newPopper(L)
	slot := p.uid()
	env := a.env(L)
	var item *world.Item
	if container := env.getContainerByUID(p.uid()); container == nil {
		a.notFound("luaGetContainerItem", luaErrContainerNotFound)
	} else if slot < uint32(len(container.Contents())) {
		item = container.Contents()[slot]
	}
	L.Push(pushThing(L, itemOrNil(item), env, 0))
	return 1
}

func (a *luaAPI) doAddContainerItemEx(L *lua.LState) int {
	p := newPopper(L)
	uid := p.uid()
	env := a.env(L)
	container := env.getContainerByUID(p.uid())
	if container == nil {
		a.notFound("luaDoAddContainerItemEx", luaErrContainerNotFound)
		return pushBool(L, false)
	}
	item := env.getItemByUID(uid)
	if item == nil {
		a.notFound("luaDoAddContainerItemEx", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if _, virtual := env.virtual[item]; !virtual || item.HasParent() {
		return pushBool(L, false)
	}
	ret, _ := a.d.WorldItems.AddContainerItem(container, item)
	if ret == enums.RET_NOERROR {
		delete(env.virtual, item)
	}
	return pushNum(L, float64(ret))
}

func (a *luaAPI) getTileItemByType(L *lua.LState) int {
	p := newPopper(L)
	raw := p.uid()
	env := a.env(L)
	var item *world.Item
	if raw >= uint32(items.TypeLast) {
		a.errorEx("luaGetTileItemByType", "Not a valid item type")
	} else {
		pos, _ := p.position()
		if tile := a.d.Map.Tile(pos); tile != nil {
			item = tileItemOfType(tile, items.Type(raw))
		}
	}
	L.Push(pushThing(L, itemOrNil(item), env, 0))
	return 1
}

func tileItemOfType(tile *world.Tile, typ items.Type) *world.Item {
	var flag world.TileFlags
	switch typ {
	case items.TypeTeleport:
		flag = world.TILESTATE_TELEPORT
	case items.TypeMagicField:
		flag = world.TILESTATE_MAGICFIELD
	case items.TypeMailbox:
		flag = world.TILESTATE_MAILBOX
	case items.TypeTrashHolder:
		flag = world.TILESTATE_TRASHHOLDER
	case items.TypeBed:
		flag = world.TILESTATE_BED
	case items.TypeDepot:
		flag = world.TILESTATE_DEPOT
	}
	if flag != 0 && !tile.HasFlag(flag) {
		return nil
	}
	for i := uint32(0); i < tile.ThingCount(); i++ {
		item, _ := tile.GetThing(i)
		if item != nil && item.Type().Type == typ {
			return item
		}
	}
	return nil
}

func (a *luaAPI) getTopCreature(L *lua.LState) int {
	pos, _ := newPopper(L).position()
	var t thing
	if tile := a.d.Map.Tile(pos); tile != nil {
		if c := tile.TopCreature(); c != nil {
			t = creatureThing(a.d.EntityLookup.WrapCreature(c))
		}
	}
	L.Push(pushThing(L, t, a.env(L), 0))
	return 1
}

func (a *luaAPI) getPlayerSlotItem(L *lua.LState) int {
	p := newPopper(L)
	slot := p.uid()
	var item *world.Item
	if player := a.popPlayer(L, p, "luaGetPlayerSlotItem"); player != nil {
		item = player.SlotItem(slot)
	}
	L.Push(pushThing(L, itemOrNil(item), a.env(L), 0))
	return 1
}

func (a *luaAPI) getPlayerItemByID(L *lua.LState) int {
	p := newPopper(L)
	subType := int32(-1)
	if L.GetTop() > 3 {
		subType = int32(p.number())
	}
	id := uint16(p.number()) // Game::findItemOfType narrows the item ID to uint16.
	deep := p.number() != 0
	var item *world.Item
	if player := a.popPlayer(L, p, "luaGetPlayerItemById"); player != nil {
		item = a.d.WorldItems.PlayerItemByID(player, id, deep, subType)
	}
	L.Push(pushThing(L, itemOrNil(item), a.env(L), 0))
	return 1
}

func (a *luaAPI) getItemWeight(L *lua.LState) int {
	p := newPopper(L)
	precise := true
	if L.GetTop() > 2 {
		precise = p.number() != 0
	}
	item := a.env(L).getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaGetItemWeight", luaErrItemNotFound)
		return pushBool(L, false)
	}
	weight := item.Weight()
	if precise {
		weight, _ = strconv.ParseFloat(strconv.FormatFloat(weight, 'f', 2, 64), 64)
	}
	return pushNum(L, weight)
}

func (a *luaAPI) doItemSetAttribute(L *lua.LState) int {
	p := newPopper(L)
	value := p.value()
	number := luavm.IsNumber(value)
	if !number && value.Type() != lua.LTBool && value.Type() != lua.LTString {
		a.errorEx("luaDoItemSetAttribute", "Invalid data type")
		return pushBool(L, false)
	}
	key := p.str()
	item := a.env(L).getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaDoItemSetAttribute", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if !item.PrepareMutation() {
		return pushBool(L, false)
	}
	switch {
	case number:
		n := float32(luavm.ToFloat(value))
		if math.Floor(float64(n)) < float64(n) {
			item.Attributes().SetFloat(key, n)
			break
		}
		i := int32(n)
		switch key {
		case "uid":
			if i < 1000 || i > 0xFFFF {
				a.errorEx("luaDoItemSetAttribute", "Value for protected key \"uid\" must be in range of 1000 to 65535")
				return pushBool(L, false)
			}
			item.SetUniqueID(i)
		case "aid":
			a.setActionID(item, i)
		default:
			item.Attributes().SetInt(key, i)
		}
	case value.Type() == lua.LTBool:
		item.Attributes().SetBool(key, luavm.ToBoolean(value))
	default:
		item.Attributes().SetString(key, luavm.ToString(value))
	}
	return pushBool(L, true)
}

func (a *luaAPI) setActionID(item *world.Item, id int32) {
	moves, tile := a.m.MoveEvents, item.Tile()
	if moves != nil && tile != nil && item.ActionID() != 0 {
		moves.onRemoveTileItem(tile, item)
	}
	item.SetActionID(id)
	if moves != nil && tile != nil {
		moves.onAddTileItem(tile, item)
	}
}

func (a *luaAPI) doItemEraseAttribute(L *lua.LState) int {
	p := newPopper(L)
	key := p.str()
	item := a.env(L).getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaDoItemEraseAttribute", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if !item.PrepareMutation() {
		return pushBool(L, false)
	}
	switch key {
	case "uid":
		a.errorEx("luaDoItemEraseAttribute", "Attempt to erase protected key \"uid\".")
		return pushBool(L, false)
	case "aid":
		if item.ActionID() != 0 {
			tile := item.Tile()
			item.ResetActionID()
			if moves := a.m.MoveEvents; moves != nil && tile != nil {
				moves.onAddTileItem(tile, item)
			}
		}
	default:
		item.Attributes().Erase(key)
	}
	return pushBool(L, true)
}
