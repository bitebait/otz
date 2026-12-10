// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/world"
)

// setI32 narrows Lua integer fields to signed int32, including values derived from unsigned inputs.
func setI32(t *lua.LTable, key string, v int64) { t.RawSetStringNumber(key, lua.LNumber(int32(v))) }

func setStr(t *lua.LTable, key, v string)       { t.RawSetStringText(key, lua.LString(cString(v))) }
func setBool(t *lua.LTable, key string, v bool) { t.RawSetStringBool(key, lua.LBool(v)) }
func setFloat(t *lua.LTable, key string, v float64) {
	t.RawSetStringNumber(key, lua.LNumber(v))
}

func pushOutfit(L *lua.LState, o enums.Outfit) *lua.LTable {
	t := L.CreateStringMapTable(8)
	t.RawSetString("lookType", lua.LNumber(int32(o.LookType)))
	t.RawSetString("lookTypeEx", lua.LNumber(int32(o.LookTypeEx)))
	t.RawSetString("lookHead", lua.LNumber(int32(o.LookHead)))
	t.RawSetString("lookBody", lua.LNumber(int32(o.LookBody)))
	t.RawSetString("lookLegs", lua.LNumber(int32(o.LookLegs)))
	t.RawSetString("lookFeet", lua.LNumber(int32(o.LookFeet)))
	t.RawSetString("lookAddons", lua.LNumber(int32(o.LookAddons)))
	return t
}

func readOutfit(L *lua.LState, table lua.LValue) enums.Outfit {
	field := func(name string) int64 { return int64(luavm.ToFloat(L.GetField(table, name))) }
	return enums.Outfit{
		LookAddons: uint8(field("lookAddons")),
		LookFeet:   uint8(field("lookFeet")), LookLegs: uint8(field("lookLegs")),
		LookBody: uint8(field("lookBody")), LookHead: uint8(field("lookHead")),
		LookTypeEx: uint16(field("lookTypeEx")), LookType: uint16(field("lookType")),
	}
}

func (a *luaAPI) popPlayer(L *lua.LState, p *popper, fn string) Player {
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound(fn, luaErrPlayerNotFound)
	}
	return player
}

func (a *luaAPI) popCreature(L *lua.LState, p *popper, fn string) Creature {
	c := a.env(L).getCreatureByUID(p.uid())
	if c == nil {
		a.notFound(fn, luaErrCreatureNotFound)
	}
	return c
}

func registerPlayerAPI(a *luaAPI) {
	b := a.d.Binder
	_ = b.Set("", "doCreatureAddHealth", a.doCreatureAddHealth)
	_ = b.Set("", "doCreatureAddMana", a.doCreatureAddMana)
	_ = b.Set("", "doPlayerAddSoul", a.doPlayerAddSoul)
	_ = b.Set("", "doPlayerAddSpentMana", a.doPlayerAddSpentMana)
	_ = b.Set("", "doPlayerAddSkillTry", a.doPlayerAddSkillTry)
	_ = b.Set("", "doPlayerAddExperience", a.doPlayerAddExperience)
	_ = b.Set("", "getPlayerExperience", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoExperience) })
	_ = b.Set("", "getPlayerSoul", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoSoul) })
	_ = b.Set("", "getPlayerStamina", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoStamina) })
	_ = b.Set("", "getPlayerSpentMana", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoManaSpent) })
	_ = b.Set("", "getPlayerSkillTries", a.getPlayerSkillTries)
	_ = b.Set("", "getPlayerRequiredMana", a.getPlayerRequiredMana)
	_ = b.Set("", "getPlayerRequiredSkillTries", a.getPlayerRequiredSkillTries)
	_ = b.Set("", "doPlayerSetRate", a.doPlayerSetRate)
	_ = b.Set("", "doPlayerSetStamina", a.doPlayerSetStamina)
	_ = b.Set("", "getPartyMembers", a.getPartyMembers)
	_ = b.Set("", "getPlayerAccess", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoAccess) })
	_ = b.Set("", "getPlayerGhostAccess", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGhostAccess) })
	_ = b.Set("", "getPlayerAccountId", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoAccountID) })
	_ = b.Set("", "getPlayerAccount", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoAccount) })
	_ = b.Set("", "getPlayerPremiumDays", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoPremiumDays) })
	_ = b.Set("", "getPlayerBalance", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoBalance) })
	_ = b.Set("", "getPlayerIp", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoIP) })
	_ = b.Set("", "getPlayerGuildId", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGuildID) })
	_ = b.Set("", "getPlayerGuildName", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGuildName) })
	_ = b.Set("", "getPlayerGuildRankId", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGuildRankID) })
	_ = b.Set("", "getPlayerGuildRank", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGuildRank) })
	_ = b.Set("", "getPlayerGuildNick", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGuildNick) })
	_ = b.Set("", "getPlayerGuildLevel", func(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGuildLevel) })
	_ = b.Set("", "getPlayerMoney", a.getPlayerMoney)
	_ = b.Set("", "getPlayerItemCount", a.getPlayerItemCount)
	_ = b.Set("", "getPlayerMagLevel", a.getPlayerMagLevel)
	_ = b.Set("", "getPlayerSkillLevel", a.getPlayerSkillLevel)
	_ = b.Set("", "doPlayerPopupFYI", a.doPlayerPopupFYI)
	_ = b.Set("", "doShowTextDialog", a.doShowTextDialog)
	_ = b.Set("", "doPlayerAddMoney", a.doPlayerAddMoney)
	_ = b.Set("", "doPlayerRemoveMoney", a.doPlayerRemoveMoney)
	_ = b.Set("", "doPlayerSetBalance", a.doPlayerSetBalance)
	_ = b.Set("", "doPlayerTransferMoneyTo", a.doPlayerTransferMoneyTo)
	_ = b.Set("", "doPlayerSetSex", a.doPlayerSetSex)
	_ = b.Set("", "doPlayerAddPremiumDays", a.doPlayerAddPremiumDays)
	_ = b.Set("", "doPlayerSave", a.doPlayerSave)
	_ = b.Set("", "doPlayerAddItemEx", a.doPlayerAddItemEx)
	_ = b.Set("", "doPlayerSetGroupId", a.doPlayerSetGroupID)
	_ = b.Set("", "getCreatureHealth", a.creatureNumber("luaGetCreatureHealth", func(c Creature) int64 { return int64(c.Health()) }))
	_ = b.Set("", "getCreatureMaxHealth", a.creatureMaximum("luaGetCreatureMaxHealth", Creature.MaxHealth, Creature.BaseMaxHealth))
	_ = b.Set("", "getCreatureMana", a.creatureNumber("luaGetCreatureMana", func(c Creature) int64 { return int64(c.Mana()) }))
	_ = b.Set("", "getCreatureMaxMana", a.creatureMaximum("luaGetCreatureMaxMana", Creature.MaxMana, Creature.BaseMaxMana))
	_ = b.Set("", "getCreatureSpeed", a.creatureNumber("luaGetCreatureSpeed", func(c Creature) int64 { return int64(c.Speed()) }))
	_ = b.Set("", "getCreatureLookDirection", a.creatureNumber("luaGetCreatureLookDirection", func(c Creature) int64 { return int64(c.Direction()) }))
	_ = b.Set("", "getCreatureTarget", a.getCreatureTarget)
	_ = b.Set("", "getCreatureLastPosition", a.getCreatureLastPosition)
	_ = b.Set("", "getCreatureOutfit", a.getCreatureOutfit)
	_ = b.Set("", "getClosestFreeTile", a.getClosestFreeTile)
	_ = b.Set("", "doCreatureChangeOutfit", a.doCreatureChangeOutfit)
	_ = b.Set("", "doSetItemOutfit", a.doSetItemOutfit)
	_ = b.Set("", "doSetMonsterOutfit", a.doSetMonsterOutfit)
	_ = b.Set("", "doSummonMonster", a.doSummonMonster)
}

func (a *luaAPI) getPlayerMoney(L *lua.LState) int {
	p := newPopper(L)
	player := a.popPlayer(L, p, "luaGetPlayerMoney")
	if player == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(player.Money()))
}

// Player::__getItemTypeCount narrows the item ID to uint16.
func (a *luaAPI) getPlayerItemCount(L *lua.LState) int {
	subType := int32(-1)
	params := L.GetTop()
	p := newPopper(L)
	if params > 2 {
		subType = int32(p.number())
	}
	itemID := uint32(p.number())
	player := a.popPlayer(L, p, "luaGetPlayerItemCount")
	if player == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(player.ItemCount(uint16(itemID), subType)))
}

func (a *luaAPI) getPlayerMagLevel(L *lua.LState) int {
	ignoreBuffs := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		ignoreBuffs = p.number() != 0
	}
	player := a.popPlayer(L, p, "luaGetPlayerMagLevel")
	if player == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(player.MagLevel(ignoreBuffs)))
}

func (a *luaAPI) getPlayerSkillLevel(L *lua.LState) int {
	p := &popper{L: L, i: 2}
	skillID := uint32(p.number())
	player := a.popPlayer(L, p, "luaGetPlayerSkillLevel")
	if player == nil {
		return pushBool(L, false)
	}
	if skillID > uint32(enums.SKILL_LAST) {
		return pushBool(L, false)
	}
	levelFor := player.SkillLevel
	if L.Get(3) == lua.LFalse {
		levelFor = player.SkillLevelWithModifiers
	}
	if level, ok := levelFor(skillID); ok {
		return pushNum(L, float64(level))
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerPopupFYI(L *lua.LState) int {
	p := newPopper(L)
	message := p.str()
	player := a.popPlayer(L, p, "luaDoPlayerPopupFYI")
	if player == nil {
		return pushBool(L, false)
	}
	player.SendFYIBox(message)
	return pushBool(L, true)
}

// The 0x96 text window encodes the item type's client ID.
func (a *luaAPI) doShowTextDialog(L *lua.LState) int {
	p := newPopper(L)
	text := p.str()
	itemID := uint32(p.number())
	player := a.popPlayer(L, p, "luaDoShowTextDialog")
	if player == nil {
		return pushBool(L, false)
	}
	player.ShowTextDialog(uint16(itemID), text)
	return pushBool(L, true)
}

// Preserve the signed quantity accepted by Game::addMoney, including negative inputs.
func (a *luaAPI) doPlayerAddMoney(L *lua.LState) int {
	p := newPopper(L)
	money := p.number()
	player := a.popPlayer(L, p, "luaDoPlayerAddMoney")
	if player == nil {
		return pushBool(L, false)
	}
	a.d.PlayerEconomy.AddMoney(player, money)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerRemoveMoney(L *lua.LState) int {
	p := newPopper(L)
	money := p.number()
	player := a.popPlayer(L, p, "luaDoPlayerRemoveMoney")
	if player == nil {
		return pushBool(L, false)
	}
	return pushBool(L, a.d.PlayerEconomy.RemoveMoney(player, money))
}

func (a *luaAPI) doPlayerSetBalance(L *lua.LState) int {
	p := newPopper(L)
	balance := uint64(p.number()) // Match the original conversion from signed Lua integer to uint64.
	player := a.popPlayer(L, p, "luaDoPlayerSetBalance")
	if player == nil {
		return pushBool(L, false)
	}
	player.SetBalance(balance)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerTransferMoneyTo(L *lua.LState) int {
	p := newPopper(L)
	amount := uint64(p.number()) // Match the original conversion from signed Lua integer to uint64.
	target := p.str()
	player := a.popPlayer(L, p, "luaDoPlayerTransferMoneyTo")
	if player == nil {
		return pushBool(L, false)
	}
	return pushBool(L, player.TransferMoneyTo(target, amount))
}

// Player::setSex narrows the Lua value to uint16.
func (a *luaAPI) doPlayerSetSex(L *lua.LState) int {
	p := newPopper(L)
	sex := uint32(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerSetSex")
	if player == nil {
		return pushBool(L, false)
	}
	player.SetSex(uint16(sex))
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerAddPremiumDays(L *lua.LState) int {
	p := newPopper(L)
	days := int32(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerAddPremiumDays")
	if player == nil {
		return pushBool(L, false)
	}
	a.d.PlayerEconomy.AddPremiumDays(player, days)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerSave(L *lua.LState) int {
	shallow := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		shallow = p.number() != 0
	}
	player := a.popPlayer(L, p, "luaDoPlayerSave")
	if player == nil {
		return pushBool(L, false)
	}
	return pushBool(L, player.Save(shallow))
}

func (a *luaAPI) doPlayerAddItemEx(L *lua.LState) int {
	params := L.GetTop()
	slot := int32(world.SLOT_WHEREEVER)
	p := newPopper(L)
	if params > 3 {
		slot = int32(p.number())
	}
	canDropOnMap := false
	if params > 2 {
		canDropOnMap = p.number() != 0
	}
	uid := p.uid()
	if slot > int32(world.SLOT_AMMO) {
		a.errorEx("luaDoPlayerAddItemEx", "Invalid slot.")
		return pushBool(L, false)
	}
	env := a.env(L)
	player := a.popPlayer(L, p, "luaDoPlayerAddItemEx")
	if player == nil {
		return pushBool(L, false)
	}
	item := env.getItemByUID(uid)
	if item == nil {
		a.notFound("luaDoPlayerAddItemEx", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if _, virtual := env.virtual[item]; !virtual || item.HasParent() {
		return pushBool(L, false)
	}
	ret, _ := a.d.WorldItems.AddPlayerItem(player, item, canDropOnMap, world.Slot(slot))
	return pushNum(L, float64(ret))
}

func (a *luaAPI) doPlayerSetGroupID(L *lua.LState) int {
	p := newPopper(L)
	groupID := p.uid()
	player := a.popPlayer(L, p, "luaDoPlayerSetGroupId")
	if player == nil {
		return pushBool(L, false)
	}
	player.SetGroup(groupID)
	return pushBool(L, true)
}

func (a *luaAPI) creatureNumber(fn string, get func(Creature) int64) lua.LGFunction {
	return func(L *lua.LState) int {
		p := newPopper(L)
		c := a.popCreature(L, p, fn)
		if c == nil {
			return pushBool(L, false)
		}
		return pushNum(L, float64(get(c)))
	}
}

func (a *luaAPI) creatureMaximum(fn string, effective, base func(Creature) int32) lua.LGFunction {
	return func(L *lua.LState) int {
		c := a.popCreature(L, &popper{L: L, i: 1}, fn)
		if c == nil {
			return pushBool(L, false)
		}
		if c.AsPlayer() != nil && lua.LVAsBool(L.Get(2)) {
			return pushNum(L, float64(base(c)))
		}
		return pushNum(L, float64(effective(c)))
	}
}

func (a *luaAPI) getCreatureTarget(L *lua.LState) int {
	p := newPopper(L)
	c := a.popCreature(L, p, "luaGetCreatureTarget")
	if c == nil {
		return pushBool(L, false)
	}
	target := c.Target()
	if target == nil {
		return pushNum(L, 0)
	}
	return pushNum(L, float64(a.env(L).addThing(creatureThing(target))))
}

func (a *luaAPI) getCreatureLastPosition(L *lua.LState) int {
	p := newPopper(L)
	c := a.popCreature(L, p, "luaGetCreatureLastPosition")
	if c == nil {
		return pushBool(L, false)
	}
	L.Push(pushPosition(L, c.LastPosition(), 0))
	return 1
}

func (a *luaAPI) getCreatureOutfit(L *lua.LState) int {
	p := newPopper(L)
	c := a.popCreature(L, p, "luaGetCreatureOutfit")
	if c == nil {
		return pushBool(L, false)
	}
	L.Push(pushOutfit(L, c.Outfit()))
	return 1
}

func (a *luaAPI) getClosestFreeTile(L *lua.LState) int {
	params := L.GetTop()
	ignoreHouse, extended := true, false
	p := newPopper(L)
	if params > 3 {
		ignoreHouse = p.number() != 0
	}
	if params > 2 {
		extended = p.number() != 0
	}
	pos, _ := p.position()
	c := a.popCreature(L, p, "luaGetClosestFreeTile")
	if c == nil {
		return pushBool(L, false)
	}
	out, ok := a.d.Map.ClosestFreeTile(c, pos, extended, ignoreHouse)
	if !ok || out.X == 0 {
		return pushBool(L, false)
	}
	L.Push(pushPosition(L, out, 0))
	return 1
}

func (a *luaAPI) doCreatureChangeOutfit(L *lua.LState) int {
	p := newPopper(L)
	outfit := readOutfit(L, p.value())
	c := a.popCreature(L, p, "luaDoCreatureChangeOutfit")
	if c == nil {
		return pushBool(L, false)
	}
	a.d.CreatureAppearance.ChangeOutfit(c, outfit)
	return pushBool(L, true)
}

// Outfit durations are signed milliseconds. Out-of-range item IDs have no type.
func (a *luaAPI) doSetItemOutfit(L *lua.LState) int {
	params := L.GetTop()
	time := int32(-1)
	p := newPopper(L)
	if params > 2 {
		time = int32(p.number())
	}
	item := uint32(p.number())
	c := a.popCreature(L, p, "luaSetItemOutfit")
	if c == nil {
		return pushBool(L, false)
	}
	if item > 0xFFFF {
		return pushBool(L, false)
	}
	return pushBool(L, a.d.CreatureAppearance.IllusionItem(c, uint16(item), time) == enums.RET_NOERROR)
}

func (a *luaAPI) doSetMonsterOutfit(L *lua.LState) int {
	params := L.GetTop()
	time := int32(-1)
	p := newPopper(L)
	if params > 2 {
		time = int32(p.number())
	}
	name := p.str()
	c := a.popCreature(L, p, "luaSetMonsterOutfit")
	if c == nil {
		return pushBool(L, false)
	}
	return pushBool(L, a.d.CreatureAppearance.IllusionMonster(c, name, time) == enums.RET_NOERROR)
}

func (a *luaAPI) doSummonMonster(L *lua.LState) int {
	p := newPopper(L)
	name := p.str()
	c := a.popCreature(L, p, "luaDoSummonMonster")
	if c == nil {
		return pushBool(L, false)
	}
	return pushNum(L, float64(a.d.Monster.PlaceSummon(c, name)))
}

func (a *luaAPI) getCreatureGuildEmblem(L *lua.LState) int {
	params := L.GetTop()
	var tid uint32
	p := newPopper(L)
	if params > 1 {
		tid = p.uid()
	}
	env := a.env(L)
	c := a.popCreature(L, p, "luaGetCreatureGuildEmblem")
	if c == nil {
		return pushBool(L, false)
	}
	if tid == 0 {
		return pushNum(L, float64(c.Emblem()))
	}
	target := env.getCreatureByUID(tid)
	if target == nil {
		a.notFound("luaGetCreatureGuildEmblem", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	return pushNum(L, float64(a.d.Guild.GuildEmblemFor(c, target)))
}

func (a *luaAPI) doCreatureSetGuildEmblem(L *lua.LState) int {
	p := newPopper(L)
	emblem := enums.GuildEmblems(p.number())
	c := a.popCreature(L, p, "luaDoCreatureSetGuildEmblem")
	if c == nil {
		return pushBool(L, false)
	}
	a.d.Guild.SetGuildEmblem(c, emblem)
	return pushBool(L, true)
}

func (a *luaAPI) bankSystem() bool {
	cfg := a.d.cfg()
	return cfg != nil && cfg.Bool(config.BankSystem)
}
