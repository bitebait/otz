// SPDX-License-Identifier: GPL-3.0-or-later

package script

import lua "github.com/yuin/gopher-lua"

func (a *luaAPI) registerNPCServices(b *Binder) {
	_ = b.Set("", "getPlayerBlessing", func(L *lua.LState) int {
		return a.playerBlessing(L, "luaGetPlayerBlessing", a.d.NPCPlayerServices.HasBlessing)
	})
	_ = b.Set("", "doPlayerAddBlessing", func(L *lua.LState) int {
		return a.playerBlessing(L, "luaDoPlayerAddBlessing", a.d.NPCPlayerServices.AddBlessing)
	})
	_ = b.Set("", "getPlayerPromotionLevel", func(L *lua.LState) int {
		return a.internalGetPlayerInfo(L, playerInfoPromotionLevel)
	})
	_ = b.Set("", "doPlayerSetPromotionLevel", a.setPlayerPromotionLevel)
	_ = b.Set("", "doPlayerSetVocation", a.setPlayerVocation)
	_ = b.Set("", "doPlayerSetTown", a.setPlayerTown)
	_ = b.Set("", "doPlayerAddOutfit", func(L *lua.LState) int {
		return a.playerOutfit(L, "luaDoPlayerAddOutfit", false, a.d.NPCPlayerServices.AddOutfitByLookType)
	})
	_ = b.Set("", "doPlayerAddOutfitId", func(L *lua.LState) int {
		return a.playerOutfit(L, "luaDoPlayerAddOutfitId", false, a.d.NPCPlayerServices.AddOutfit)
	})
	_ = b.Set("", "canPlayerWearOutfit", func(L *lua.LState) int {
		return a.playerOutfit(L, "luaCanPlayerWearOutfit", true, a.d.NPCPlayerServices.CanWearOutfitByLookType)
	})
	_ = b.Set("", "canPlayerWearOutfitId", func(L *lua.LState) int {
		return a.playerOutfit(L, "luaCanPlayerWearOutfitId", true, a.d.NPCPlayerServices.CanWearOutfit)
	})
}

func (a *luaAPI) playerBlessing(L *lua.LState, fn string, handle func(Player, uint32) bool) int {
	args := newPopper(L)
	number := uint32(uint16(args.number()))
	p := a.popPlayer(L, args, fn)
	return pushBool(L, p != nil && handle(p, number))
}

func (a *luaAPI) setPlayerPromotionLevel(L *lua.LState) int {
	args := newPopper(L)
	level := uint32(args.number())
	p := a.popPlayer(L, args, "luaDoPlayerSetPromotionLevel")
	if p == nil {
		return pushBool(L, false)
	}
	a.d.NPCPlayerServices.SetPromotionLevel(p, level)
	return pushBool(L, true)
}

func (a *luaAPI) setPlayerVocation(L *lua.LState) int {
	args := newPopper(L)
	id := uint32(args.number())
	p := a.popPlayer(L, args, "luaDoPlayerSetVocation")
	if p == nil {
		return pushBool(L, false)
	}
	a.d.NPCPlayerServices.SetVocation(p, id)
	return pushBool(L, true)
}

func (a *luaAPI) setPlayerTown(L *lua.LState) int {
	args := newPopper(L)
	id := uint32(args.number())
	p := a.popPlayer(L, args, "luaDoPlayerSetTown")
	return pushBool(L, p != nil && a.d.NPCPlayerServices.SetTown(p, id))
}

func (a *luaAPI) playerOutfit(L *lua.LState, fn string, optional bool, handle func(Player, uint32, uint32) bool) int {
	args := newPopper(L)
	var addons uint32
	if !optional || args.i > 2 {
		addons = uint32(args.number())
	}
	id := uint32(args.number())
	p := a.popPlayer(L, args, fn)
	return pushBool(L, p != nil && handle(p, id, addons))
}
