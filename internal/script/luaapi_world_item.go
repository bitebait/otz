// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

// WorldQueryHost supplies information about the game world to scripts.
type WorldQueryHost interface {
	WorldLight() enums.LightInfo
	WorldCreatureCount(kind uint32) uint32
}

// TeleportItemHost lets scripts query and set the destination of a teleport item.
type TeleportItemHost interface {
	// AddTeleport sets the destination before insertion. The second result reports whether it has a parent.
	AddTeleport(tile *world.Tile, teleport *world.Item, destination position.Position) (enums.ReturnValue, bool)
}

// ItemRelationsHost exposes relationships between items and their holding cylinders.
type ItemRelationsHost interface {
	ItemParent(*world.Item) *world.Item
	ItemRaidUnref(*world.Item) bool
}

// SearchStringHost supplies text lookups used by the script API.
type SearchStringHost interface {
	SearchString(from, to position.Position, fromIsCreature, toIsCreature bool) string
}

func (a *luaAPI) registerWorldItemAPI() {
	b := a.d.Binder
	if host := a.d.WorldQuery; host != nil {
		_ = b.Set("", "getWorldLight", func(L *lua.LState) int {
			light := host.WorldLight()
			L.Push(lua.LNumber(light.Level))
			L.Push(lua.LNumber(light.Color))
			return 2
		})
		_ = b.Set("", "getWorldCreatures", func(L *lua.LState) int {
			kind := newPopper(L).uid()
			if kind > 3 {
				return pushBool(L, false)
			}
			return pushNum(L, float64(host.WorldCreatureCount(kind)))
		})
	}
	if host := a.d.TeleportItem; host != nil {
		_ = b.Set("", "doCreateTeleport", func(L *lua.LState) int {
			args := newPopper(L)
			at, _ := args.position()
			to, _ := args.position()
			id := uint16(args.uid()) // Item::CreateItem narrows the item ID from uint32.
			tile := a.d.Map.Tile(at)
			if tile == nil {
				a.notFound("luaDoCreateTeleport", luaErrTileNotFound)
				return pushBool(L, false)
			}
			item := a.d.WorldItems.CreateItem(id, 0)
			if item == nil || !item.IsTeleport() {
				return pushBool(L, false)
			}
			ret, hasParent := host.AddTeleport(tile, item, to)
			if ret != enums.RET_NOERROR {
				return pushBool(L, false)
			}
			if hasParent {
				return pushNum(L, float64(a.env(L).addThing(itemThing(item))))
			}
			L.Push(lua.LNil)
			return 1
		})
	}
	if host := a.d.ItemRelations; host != nil {
		_ = b.Set("", "doItemRaidUnref", func(L *lua.LState) int {
			item := a.env(L).getItemByUID(newPopper(L).uid())
			if item == nil {
				a.notFound("luaDoItemRaidUnref", luaErrItemNotFound)
				return pushBool(L, false)
			}
			return pushBool(L, host.ItemRaidUnref(item))
		})
		_ = b.Set("", "getItemParent", func(L *lua.LState) int {
			env := a.env(L)
			item := env.getItemByUID(newPopper(L).uid())
			if item == nil {
				a.notFound("luaGetItemParent", luaErrItemNotFound)
				L.Push(lua.LNil)
				return 1
			}
			L.Push(pushThing(L, itemOrNil(host.ItemParent(item)), env, 0))
			return 1
		})
	}
	if host := a.d.SearchString; host != nil {
		_ = b.Set("", "getSearchString", func(L *lua.LState) int {
			args := newPopper(L)
			toIsCreature := L.GetTop() > 3 && args.number() != 0
			fromIsCreature := L.GetTop() > 2 && args.number() != 0
			to, _ := args.position()
			from, _ := args.position()
			if to.X == 0 || to.Y == 0 || from.X == 0 || from.Y == 0 {
				a.errorEx("luaGetSearchString", "wrong position(s) specified.")
				return pushBool(L, false)
			}
			L.Push(lua.LString(host.SearchString(from, to, fromIsCreature, toIsCreature)))
			return 1
		})
	}
}
