// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) registerNPCAPI(b *Binder) {
	_ = b.Set("", "doCreateNpc", a.doCreateNPC)
	_ = b.Set("", "getDataDir", a.getDataDir)
	_ = b.Set("", "doPlayerRemoveItem", a.doPlayerRemoveItem)
	a.registerNPCServices(b)
	_ = b.Set("npc", "selfFocus", a.npcFocus)
	_ = b.Set("npc", "selfSay", a.npcSay)
	_ = b.Set("npc", "selfTurn", a.npcTurn)
	_ = b.Set("npc", "selfMove", a.npcMove)
	_ = b.Set("npc", "selfMoveTo", a.npcMoveTo)
	_ = b.Set("npc", "selfFollow", a.npcFollow)
	_ = b.Set("npc", "getNpcId", a.getNPCID)
	_ = b.Set("npc", "getNpcDistanceTo", a.getNPCDistance)
	_ = b.Set("npc", "getNpcParameter", a.getNPCParameter)
	_ = b.Set("npc", "getNpcState", a.getNPCState)
	_ = b.Set("npc", "setNpcState", a.setNPCState)
	_ = b.Set("npc", "openShopWindow", a.openShopWindow)
	_ = b.Set("npc", "closeShopWindow", a.closeShopWindow)
}

func (a *luaAPI) doCreateNPC(L *lua.LState) int {
	p := newPopper(L)
	displayError := p.i <= 2 || p.number() != 0
	pos, _ := p.position()
	name := p.str()
	uid, loaded := a.d.NPCControl.CreateNPC(name, pos)
	if !loaded {
		if displayError {
			a.errorEx("luaDoCreateNpc", "Npc with name '"+name+"' not found")
		}
		return pushBool(L, false)
	}
	if uid == 0 {
		if displayError {
			a.errorEx("luaDoCreateNpc", "Cannot create npc: "+name)
		}
		return pushBool(L, true)
	}
	return pushNum(L, float64(uid))
}

func (a *luaAPI) getDataDir(L *lua.LState) int {
	L.Push(lua.LString(cString(a.d.DataDir)))
	return 1
}

func (a *luaAPI) doPlayerRemoveItem(L *lua.LState) int {
	p := newPopper(L)
	env := a.env(L)
	ignore := env.npcSaleIgnoreEquipped
	if p.i > 4 {
		ignore = p.boolean()
	}
	sub := int32(-1)
	if p.i > 3 {
		sub = int32(p.number())
	}
	count := uint32(p.number())
	id := uint16(p.number())
	player := env.getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerRemoveItem", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, a.d.NPCCommerce.RemoveItemOfType(player, id, count, sub, ignore))
}

func (a *luaAPI) npcFocus(L *lua.LState) int {
	env := a.env(L)
	if env.npc != nil {
		var id uint32
		if target := env.getCreatureByUID(newPopper(L).uid()); target != nil {
			id = target.ID()
		}
		a.d.NPCControl.NPCFocus(env.npc, id)
	}
	return 0
}

func (a *luaAPI) npcSay(L *lua.LState) int {
	env := a.env(L)
	if env.npc == nil {
		return 0
	}
	p := newPopper(L)
	var class enums.SpeakClasses
	if p.i > 2 {
		class = enums.SpeakClasses(p.number())
	}
	var targetID uint32
	if p.i > 1 {
		if player := env.getPlayerByUID(p.uid()); player != nil {
			targetID = player.ID()
		}
	}
	if class == enums.SPEAK_CLASS_NONE {
		class = enums.SPEAK_SAY
		if targetID != 0 {
			class = enums.SPEAK_PRIVATE_NP
		}
	}
	a.d.NPCControl.NPCSay(env.npc, p.str(), class, targetID)
	return 0
}

func (a *luaAPI) npcTurn(L *lua.LState) int {
	if npc := a.env(L).npc; npc != nil {
		a.d.NPCControl.NPCTurn(npc, position.Direction(newPopper(L).number()))
	}
	return 0
}

func (a *luaAPI) npcMove(L *lua.LState) int {
	if npc := a.env(L).npc; npc != nil {
		a.d.NPCControl.NPCMove(npc, position.Direction(newPopper(L).number()))
	}
	return 0
}

func (a *luaAPI) npcMoveTo(L *lua.LState) int {
	p := newPopper(L)
	var pos position.Position
	if _, table := p.top().(*lua.LTable); table {
		pos, _ = p.position()
	} else {
		// Pop the original uint16 coordinates in reverse order.
		pos.Z = uint16(p.number())
		pos.Y = uint16(p.number())
		pos.X = uint16(p.number())
	}
	if npc := a.env(L).npc; npc != nil {
		a.d.NPCControl.NPCMoveTo(npc, pos)
	}
	return 0
}

func (a *luaAPI) npcFollow(L *lua.LState) int {
	env := a.env(L)
	id := newPopper(L).uid()
	if env.npc == nil || id != 0 && env.getCreatureByUID(id) == nil {
		return pushBool(L, false)
	}
	return pushBool(L, a.d.NPCControl.NPCFollow(env.npc, id))
}

func (a *luaAPI) getNPCID(L *lua.LState) int {
	env := a.env(L)
	if env.npc == nil {
		L.Push(lua.LNil)
		return 1
	}
	return pushNum(L, float64(env.addThing(creatureThing(a.d.EntityLookup.WrapCreature(&env.npc.Creature)))))
}

func (a *luaAPI) getNPCDistance(L *lua.LState) int {
	env := a.env(L)
	t, ok := env.getThingByUID(newPopper(L).uid())
	if !ok || env.npc == nil {
		a.notFound("luaGetNpcDistanceTo", luaErrThingNotFound)
		L.Push(lua.LNil)
		return 1
	}
	pos, _ := a.thingPosition(t)
	from := env.npc.Position()
	if pos.Z != from.Z {
		return pushNum(L, -1)
	}
	return pushNum(L, float64(max(absNPCDistance(int(pos.X)-int(from.X)), absNPCDistance(int(pos.Y)-int(from.Y)))))
}

func absNPCDistance(v int) int {
	return max(v, -v)
}

func (a *luaAPI) getNPCParameter(L *lua.LState) int {
	out := lua.LValue(lua.LNil)
	if npc := a.env(L).npc; npc != nil {
		if text, ok := a.d.NPCControl.NPCParameter(npc, newPopper(L).str()); ok {
			out = lua.LString(cString(text))
		}
	}
	L.Push(out)
	return 1
}

func (a *luaAPI) getNPCState(L *lua.LState) int {
	env := a.env(L)
	p := env.getPlayerByUID(newPopper(L).uid())
	if env.npc == nil || p == nil {
		L.Push(lua.LNil)
		return 1
	}
	L.Push(pushNPCState(L, a.d.NPCControl.NPCState(env.npc, p.ID()), false))
	return 1
}

func (a *luaAPI) setNPCState(L *lua.LState) int {
	env, args := a.env(L), newPopper(L)
	p := env.getPlayerByUID(args.uid())
	if env.npc == nil || p == nil {
		return pushBool(L, false)
	}
	popNPCState(L, args.value(), a.d.NPCControl, env.npc, p.ID())
	return pushBool(L, true)
}

func (a *luaAPI) openShopWindow(L *lua.LState) int {
	env, args := a.env(L), newPopper(L)
	if env.npc == nil {
		a.notFound("luaOpenShopWindow", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	sellFn, buyFn := args.value(), args.value()
	offers, table := args.value().(*lua.LTable)
	if !table {
		a.errorEx("luaOpenShopWindow", "item list is not a table.")
		return pushBool(L, false)
	}
	p := env.getPlayerByUID(args.uid())
	if p == nil {
		a.notFound("luaOpenShopWindow", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	var list []world.ShopOffer
	valid := true
	offers.ForEach(func(_, value lua.LValue) {
		if _, table := value.(*lua.LTable); !table {
			valid = false
			return
		}
		number := func(key string) int64 { return int64(luavm.ToFloat(L.GetField(value, key))) }
		list = append(list, world.ShopOffer{
			ItemID:    uint32(number("id")),
			SubType:   int32(number("subType")),
			BuyPrice:  int32(number("buy")),
			SellPrice: int32(number("sell")),
			Name:      luavm.ToString(L.GetField(value, "name")),
		})
	})
	if !valid {
		a.errorEx("luaOpenShopWindow", "item list entry is not a table.")
		return pushBool(L, false)
	}
	rt := &a.m.npc
	sell := rt.reserveShopRef(L, env.npc, sellFn, true)
	buy := rt.reserveShopRef(L, env.npc, buyFn, false)
	ok := a.d.NPCCommerce.OpenShop(env.npc, p.ID(), list, buy, sell)
	if !ok {
		rt.releaseShopRefs(env.npc, buy, sell)
	}
	return pushBool(L, ok)
}

func (a *luaAPI) closeShopWindow(L *lua.LState) int {
	env := a.env(L)
	p := env.getPlayerByUID(newPopper(L).uid())
	if p == nil {
		a.notFound("luaCloseShopWindow", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	if env.npc == nil {
		a.notFound("luaCloseShopWindow", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, a.d.NPCCommerce.CloseShop(env.npc, p.ID()))
}
