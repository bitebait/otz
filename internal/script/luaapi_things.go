// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func luaCachedInt(n int32) lua.LValue {
	if i := uint32(n + 1); i < uint32(len(luaSmallIntegers)) {
		return luaSmallIntegers[i]
	}
	return nil
}

func pushPosition(L *lua.LState, pos position.Position, stackpos int64) lua.LValue {
	t := L.CreateTable(0, 4)
	set := func(key string, n int32) {
		if value := luaCachedInt(n); value != nil {
			t.RawSetString(key, value)
			return
		}
		t.RawSetStringNumber(key, lua.LNumber(n))
	}
	set("x", int32(pos.X))
	set("y", int32(pos.Y))
	set("z", int32(pos.Z))
	// Lua's signed stackpos field exposes the missing stack index as −1.
	set("stackpos", int32(stackpos))
	return t
}

func pushThing(L *lua.LState, t thing, env *scriptEnv, id uint32) *lua.LTable {
	fields := thingTableFields(t, env, id)
	tbl := L.CreateTable(0, 4)
	// The C++ table setter narrows UID and GUID to signed int32.
	tbl.RawSetString("uid", luaInt(int32(fields.uid)))
	tbl.RawSetString("itemid", luaInt(fields.itemID))
	tbl.RawSetString("type", luaInt(fields.kind))
	tbl.RawSetString("actionid", luaInt(int32(fields.actionID)))
	return tbl
}

type luaThingFields struct {
	uid      uint32
	itemID   int32
	kind     int32
	actionID int64
}

func thingTableFields(t thing, env *scriptEnv, id uint32) luaThingFields {
	switch {
	case t.item != nil:
		if id == 0 {
			id = env.addThing(t)
		}
		fields := luaThingFields{uid: id, itemID: int32(t.item.ID), actionID: int64(t.item.ActionID())}
		if t.item.Type().HasSubType() {
			fields.kind = int32(t.item.SubType())
		}
		return fields
	case t.creature != nil:
		if id == 0 {
			id = t.creature.ID()
		}
		if pl := t.creature.AsPlayer(); pl != nil {
			return luaThingFields{uid: id, itemID: 1, kind: 1, actionID: int64(pl.GUID())}
		}
		if t.creature.IsMonster() {
			return luaThingFields{uid: id, itemID: 1, kind: 2}
		}
		return luaThingFields{uid: id, itemID: 1, kind: 3}
	}
	return luaThingFields{}
}

// Unsigned representation of the missing stack index in Tile::__getIndexOfThing.
const noStackPos = ^uint32(0)

func (a *luaAPI) getThingPosition(L *lua.LState) int {
	t, ok := a.env(L).getThingByUID(newPopper(L).uid())
	if !ok {
		a.notFound("luaGetThingPosition", luaErrThingNotFound)
		return pushBool(L, false)
	}
	pos, stackpos := a.thingPosition(t)
	L.Push(pushPosition(L, pos, int64(stackpos)))
	return 1
}

// A nested item inherits its top parent's tile, with stack position −1.
func (a *luaAPI) thingPosition(t thing) (pos position.Position, stackpos uint32) {
	switch {
	case t.creature != nil:
		return t.creature.Position(), t.creature.StackPos()
	case t.item != nil:
		if tile := t.item.Tile(); tile != nil {
			return tile.Position(), itemStackPos(tile, t.item)
		}
		return t.item.Position(), 0
	}
	return position.Position{}, 0
}

func itemStackPos(tile *world.Tile, it *world.Item) uint32 {
	if g := tile.Ground(); g != nil && g == it {
		return 0
	}
	n := int32(0)
	if tile.Ground() == nil {
		n--
	}
	for _, x := range tile.TopItems() {
		n++
		if x == it {
			return uint32(n)
		}
	}
	n += int32(len(tile.Creatures()))
	for _, x := range tile.DownItems() {
		n++
		if x == it {
			return uint32(n)
		}
	}
	return noStackPos
}

func (a *luaAPI) getTileInfo(L *lua.LState) int {
	pos, _ := newPopper(L).position()
	var tile *world.Tile
	if a.d.Map != nil {
		tile = a.d.Map.Tile(pos)
	}
	if tile == nil {
		a.notFound("luaGetTileInfo", luaErrTileNotFound)
		return pushBool(L, false)
	}
	env := a.env(L)
	ground := tile.Ground()
	tbl := pushThing(L, itemOrNil(ground), env, env.addThing(itemOrNil(ground)))
	flag := func(k string, f world.TileFlags) { L.SetField(tbl, k, lua.LBool(tile.HasFlag(f))) }
	flag("protection", world.TILESTATE_PROTECTIONZONE)
	flag("optional", world.TILESTATE_OPTIONALZONE)
	flag("nologout", world.TILESTATE_NOLOGOUT)
	flag("hardcore", world.TILESTATE_HARDCOREZONE)
	flag("refresh", world.TILESTATE_REFRESH)
	flag("trashed", world.TILESTATE_TRASHED)
	flag("house", world.TILESTATE_HOUSE)
	flag("bed", world.TILESTATE_BED)
	flag("depot", world.TILESTATE_DEPOT)
	num := func(k string, v int) { L.SetField(tbl, k, lua.LNumber(v)) }
	num("things", int(tile.ThingCount()))
	num("creatures", len(tile.Creatures()))
	num("items", len(tile.Items()))
	num("topItems", len(tile.TopItems()))
	num("downItems", len(tile.DownItems()))
	L.Push(tbl)
	return 1
}

func itemOrNil(it *world.Item) thing {
	if it == nil {
		return thing{}
	}
	return itemThing(it)
}

// An x coordinate of 0xFFFF uses the script environment's real position.
func (a *luaAPI) doSendMagicEffect(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	env := a.env(L)
	var to Creature
	if params > 2 {
		to = env.getCreatureByUID(p.uid())
	}
	effect := uint32(p.number())
	pos, _ := p.position()
	if pos.X == 0xFFFF {
		pos = env.realPos
	}
	a.d.Effects.AddMagicEffect(pos, uint8(effect), to)
	return pushBool(L, true)
}

func ceilDiv100(count uint32) int32 {
	return int32(math.Ceil(float64(float32(count) / 100)))
}

func (a *luaAPI) doPlayerAddItem(L *lua.LState) int {
	params := L.GetTop()
	subType, slot := int32(1), int32(world.SLOT_WHEREEVER)
	p := newPopper(L)
	if params > 5 {
		slot = int32(p.number())
	}
	if params > 4 {
		if params > 5 {
			subType = int32(p.number())
		} else {
			slot = int32(p.number())
		}
	}
	canDropOnMap := true
	if params > 3 {
		canDropOnMap = p.number() != 0
	}
	count := uint32(1)
	if params > 2 {
		count = uint32(p.number())
	}
	itemID := uint32(p.number())
	if slot > int32(world.SLOT_AMMO) {
		a.errorEx("luaDoPlayerAddItem", "Invalid slot.")
		return pushBool(L, false)
	}

	env := a.env(L)
	player := env.getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerAddItem", luaErrPlayerNotFound)
		return pushBool(L, false)
	}

	it := a.d.Items.Get(int32(itemID))
	itemCount := int32(1)
	if params > 4 {
		itemCount = int32(max(uint32(1), count)) // The original unsigned max can narrow to a negative int32 item count.
	} else if it.HasSubType() {
		if it.Stackable {
			itemCount = ceilDiv100(count)
		}
		subType = int32(count)
	}

	for itemCount > 0 {
		stackCount := min(100, subType)
		newItem := a.d.WorldItems.CreateItem(uint16(itemID), uint16(stackCount))
		if newItem == nil {
			a.notFound("luaDoPlayerAddItem", luaErrItemNotFound)
			return pushBool(L, false)
		}
		if it.Stackable {
			subType -= stackCount
		}
		ret, parented := a.d.WorldItems.AddPlayerItem(player, newItem, canDropOnMap, world.Slot(slot))
		if ret != enums.RET_NOERROR {
			return pushBool(L, false)
		}
		itemCount--
		if itemCount > 0 {
			continue
		}
		if parented {
			return pushNum(L, float64(env.addThing(itemThing(newItem))))
		}
		L.Push(lua.LNil)
		return 1
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) doAddContainerItem(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	count := uint32(1)
	if params > 2 {
		count = uint32(p.number())
	}
	itemID := uint16(p.number())
	env := a.env(L)
	container := env.getContainerByUID(p.uid())
	if container == nil {
		a.notFound("luaDoAddContainerItem", luaErrContainerNotFound)
		return pushBool(L, false)
	}

	it := a.d.Items.Get(int32(itemID))
	itemCount, subType := int32(1), int32(1)
	if it.HasSubType() {
		if it.Stackable {
			itemCount = ceilDiv100(count)
		}
		subType = int32(count)
	} else {
		itemCount = int32(max(uint32(1), count))
	}

	for itemCount > 0 {
		stackCount := min(100, subType)
		newItem := a.d.WorldItems.CreateItem(itemID, uint16(stackCount))
		if newItem == nil {
			a.notFound("luaDoAddContainerItem", luaErrItemNotFound)
			return pushBool(L, false)
		}
		if it.Stackable {
			subType -= stackCount
		}
		ret, parented := a.d.WorldItems.AddContainerItem(container, newItem)
		if ret != enums.RET_NOERROR {
			return pushBool(L, false)
		}
		itemCount--
		if itemCount > 0 {
			continue
		}
		if parented {
			return pushNum(L, float64(env.addThing(itemThing(newItem))))
		}
		L.Push(lua.LNil)
		return 1
	}
	L.Push(lua.LNil)
	return 1
}

func streamThing(local string, t thing, env *scriptEnv, id uint32) string {
	fields := thingTableFields(t, env, id)
	return formatThing(local, t, fields)
}

func formatThing(local string, t thing, fields luaThingFields) string {
	var buf [96]byte
	dst := append(buf[:0], "local "...)
	dst = append(dst, local...)
	dst = append(dst, " = {\n"...)
	dst = fields.appendLua(dst, ",\n")
	if t.item == nil && fields.kind == 1 {
		dst = append(dst, ',')
	}
	return string(append(dst, "\n}\n"...))
}

func (f luaThingFields) appendLua(dst []byte, separator string) []byte {
	dst = strconv.AppendUint(append(dst, "uid = "...), uint64(f.uid), 10)
	dst = append(dst, separator...)
	dst = strconv.AppendInt(append(dst, "itemid = "...), int64(f.itemID), 10)
	dst = append(dst, separator...)
	dst = strconv.AppendInt(append(dst, "type = "...), int64(f.kind), 10)
	dst = append(dst, separator...)
	return strconv.AppendInt(append(dst, "actionid = "...), f.actionID, 10)
}

func streamPosition(local string, pos position.Position, stackpos int) string {
	return "local " + local + " = {\nx = " + strconv.Itoa(int(pos.X)) + ",\ny = " + strconv.Itoa(int(pos.Y)) +
		",\nz = " + strconv.Itoa(int(pos.Z)) + ",\nstackpos = " + strconv.FormatUint(uint64(uint32(stackpos)), 10) + "\n}\n"
}
