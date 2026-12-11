// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"sort"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func (a *luaAPI) getPlayerDepotItems(L *lua.LState) int {
	p := newPopper(L)
	depotID := p.uid()
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaGetPlayerDepotItems", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	count, ok := a.d.MailDepot.PlayerDepotItems(player, depotID)
	if !ok {
		return pushBool(L, false)
	}
	return pushNum(L, float64(count))
}

func (a *luaAPI) doPlayerSendMailByName(L *lua.LState) int {
	p := newPopper(L)
	env := a.env(L)
	var actor Creature
	if L.GetTop() > 3 {
		actor = env.getCreatureByUID(p.uid())
	}
	var townID uint32 // Town ID zero uses the recipient's town.
	if L.GetTop() > 2 {
		townID = p.uid()
	}
	item := env.getItemByUID(p.uid())
	if item == nil {
		a.notFound("luaDoPlayerSendMailByName", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if _, virtual := env.virtual[item]; !virtual || item.HasParent() {
		return pushBool(L, false)
	}
	sent := a.d.MailDepot.PlayerMail(actor, p.str(), townID, item)
	if sent || item.HasParent() {
		delete(env.virtual, item)
	}
	return pushBool(L, sent)
}

func luaCreatureStorageKey(value lua.LValue) (uint32, persist.StorageKey, bool) {
	if key, ok := value.(lua.LNumber); ok {
		number, valid := luaStorageNumber(key)
		return number, "", valid
	}
	text, valid := luaStorageKey(value)
	if !valid {
		return 0, "", false
	}
	if number, ok := text.Uint32(); ok {
		return number, "", true
	}
	return 0, text, true
}

func (a *luaAPI) getCreatureStorage(L *lua.LState) int {
	number, text, ok := luaCreatureStorageKey(L.Get(2))
	if !ok {
		return pushBool(L, false)
	}
	c := a.env(L).getCreatureByUID(uint32(luavm.ToNumber(L.Get(1))))
	if c == nil {
		a.notFound("luaGetCreatureStorage", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	var value string
	if text == "" {
		value, ok = c.Storage(number)
	} else {
		value, ok = c.StorageByKey(text)
	}
	if !ok {
		return pushNum(L, -1)
	}
	if n := tools.Atoi(value); n != 0 || value == "0" {
		return pushNum(L, float64(n))
	}
	L.Push(lua.LString(cString(value)))
	return 1
}

func (a *luaAPI) doCreatureSetStorage(L *lua.LState) int {
	number, text, ok := luaCreatureStorageKey(L.Get(2))
	if !ok {
		return pushBool(L, false)
	}
	c := a.env(L).getCreatureByUID(uint32(luavm.ToNumber(L.Get(1))))
	if c == nil {
		a.notFound("luaDoCreatureSetStorage", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	value := L.Get(3)
	if text == "" {
		if value == lua.LNil {
			c.EraseStorage(number)
			return pushBool(L, true)
		}
		return pushBool(L, c.SetStorage(number, luavm.ToString(value)))
	}
	if a.d.PlayerTextStorageDisabled && c.AsPlayer() != nil {
		return pushBool(L, false)
	}
	if value == lua.LNil {
		c.EraseStorageByKey(text)
		return pushBool(L, true)
	}
	return pushBool(L, c.SetStorageByKey(text, luavm.ToString(value)))
}

func (a *luaAPI) registerCreatureEvent(L *lua.LState) int {
	p := newPopper(L)
	name := p.str()
	c := a.env(L).getCreatureByUID(p.uid())
	if c == nil {
		a.notFound("luaRegisterCreatureEvent", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	ev := a.m.CreatureEvents.GetEventByName(name)
	if ev == nil || !ev.isLoaded {
		return pushBool(L, false)
	}
	return pushBool(L, c.RegisterEvent(ev.eventName))
}

const (
	playerInfoFood           = 0
	playerInfoAccess         = 1
	playerInfoGhostAccess    = 2
	playerInfoLevel          = 3
	playerInfoExperience     = 4
	playerInfoManaSpent      = 5
	playerInfoVocation       = 6
	playerInfoTown           = 7
	playerInfoPromotionLevel = 8
	playerInfoSoul           = 9
	playerInfoFreeCap        = 10
	playerInfoGuildID        = 11
	playerInfoGuildName      = 12
	playerInfoGuildRankID    = 13
	playerInfoGuildRank      = 14
	playerInfoGuildLevel     = 15
	playerInfoGuildNick      = 16
	playerInfoGroupID        = 17
	playerInfoGUID           = 18
	playerInfoAccountID      = 19
	playerInfoAccount        = 20
	playerInfoPremiumDays    = 21
	playerInfoBalance        = 22
	playerInfoStamina        = 23
	playerInfoLossSkill      = 24
	playerInfoSaving         = 27
	playerInfoIP             = 28
	playerInfoSkullEnd       = 29
	playerInfoOutfitWindow   = 30
	playerInfoNameDesc       = 31
	playerInfoSpecialDesc    = 32
	playerInfoIdleTime       = 33
	playerInfoClient         = 34
	playerInfoLastLoad       = 35
	playerInfoLastLogin      = 36
	playerInfoAccountManager = 37
)

func (a *luaAPI) playerForInfo(L *lua.LState, info int) Player {
	p := newPopper(L)
	if info == playerInfoSoul {
		p.i = 1
	}
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.errorEx("internalGetPlayerInfo", luaErrPlayerNotFound.String()+" when requesting player info #"+strconv.Itoa(info))
	}
	return player
}

func (a *luaAPI) internalGetPlayerInfo(L *lua.LState, info int) int {
	player := a.playerForInfo(L, info)
	if player == nil {
		return pushBool(L, false)
	}
	var value int64
	switch info {
	case playerInfoAccess:
		value = int64(player.Access())
	case playerInfoGhostAccess:
		value = int64(player.GhostAccess())
	case playerInfoAccountID:
		value = int64(player.AccountID())
	case playerInfoAccount:
		L.Push(lua.LString(cString(player.AccountName())))
		return 1
	case playerInfoPremiumDays:
		value = int64(player.PremiumDays())
	case playerInfoBalance:
		if a.bankSystem() { // A disabled bank system reports a zero balance.
			return pushNum(L, float64(player.Balance()))
		}
		return pushNum(L, 0)
	case playerInfoIP:
		value = int64(player.IP())
	case playerInfoGuildID:
		value = int64(player.GuildID())
	case playerInfoGuildName:
		L.Push(lua.LString(cString(player.GuildName())))
		return 1
	case playerInfoGuildRankID:
		value = int64(player.RankID())
	case playerInfoGuildRank:
		L.Push(lua.LString(cString(player.RankName())))
		return 1
	case playerInfoGuildLevel:
		value = int64(player.GuildLevel())
	case playerInfoGuildNick:
		L.Push(lua.LString(cString(player.GuildNick())))
		return 1
	case playerInfoFood:
		value = int64(player.Food())
	case playerInfoLevel:
		value = int64(player.Level())
	case playerInfoExperience:
		value = int64(player.Experience())
	case playerInfoManaSpent:
		value = int64(player.SpentMana())
	case playerInfoSoul:
		if lua.LVAsBool(L.Get(2)) {
			value = int64(player.BaseSoul())
		} else {
			value = int64(player.Soul())
		}
	case playerInfoStamina:
		value = int64(player.StaminaMinutes())
	case playerInfoVocation:
		value = int64(player.VocationID())
	case playerInfoTown:
		value = int64(player.Town())
	case playerInfoPromotionLevel:
		value = int64(a.d.NPCPlayerServices.PromotionLevel(player))
	case playerInfoGroupID:
		value = int64(player.GroupID())
	case playerInfoGUID:
		value = int64(player.GUID())
	case playerInfoSkullEnd:
		value = player.SkullEnd()
	case playerInfoOutfitWindow:
		player.SendOutfitWindow()
		return pushBool(L, true)
	case playerInfoFreeCap:
		value = int64(player.FreeCapacity())
	case playerInfoNameDesc:
		L.Push(lua.LString(cString(player.NameDescription())))
		return 1
	case playerInfoSpecialDesc:
		L.Push(lua.LString(cString(player.SpecialDescription())))
		return 1
	case playerInfoLossSkill:
		return pushBool(L, player.LossSkill())
	case playerInfoSaving:
		return pushBool(L, player.IsSaving())
	case playerInfoLastLoad:
		value = player.LastLoad() // Milliseconds at full width.
	case playerInfoIdleTime:
		value = int64(player.IdleTime())
	case playerInfoClient:
		return pushBool(L, player.HasClient())
	case playerInfoLastLogin:
		value = player.LastLogin()
	case playerInfoAccountManager:
		value = int64(player.AccountManager())
	}
	return pushNum(L, float64(value))
}

func (a *luaAPI) getPlayerFood(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoFood) }
func (a *luaAPI) getPlayerLevel(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoLevel)
}
func (a *luaAPI) getPlayerVocation(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoVocation)
}
func (a *luaAPI) getPlayerTown(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoTown) }
func (a *luaAPI) getPlayerGroupId(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoGroupID)
}
func (a *luaAPI) getPlayerGUID(L *lua.LState) int { return a.internalGetPlayerInfo(L, playerInfoGUID) }

func (a *luaAPI) getCreatureName(L *lua.LState) int {
	c := a.env(L).getCreatureByUID(newPopper(L).uid())
	if c == nil {
		a.notFound("luaGetCreatureName", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	L.Push(lua.LString(c.Name()))
	return 1
}

// The world adds 3000 ms of regeneration per Lua food unit.
func (a *luaAPI) doPlayerFeed(L *lua.LState) int {
	p := newPopper(L)
	food := int32(p.number())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerFeed", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	player.Feed(food)
	return pushBool(L, true)
}

func (a *luaAPI) doCreatureSay(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	var pos position.Position
	if params > 5 {
		pos, _ = p.position()
	}
	var targetUID uint32
	if params > 4 {
		targetUID = p.uid()
	}
	ghost := false
	if params > 3 {
		ghost = p.number() != 0
	}
	class := enums.SPEAK_SAY
	if params > 2 {
		class = enums.SpeakClasses(p.number())
	}
	text := p.str()
	uid := p.uid()
	if params > 5 && (pos.X == 0 || pos.Y == 0) {
		a.errorEx("luaDoCreatureSay", "Invalid position specified.")
		return pushBool(L, false)
	}
	env := a.env(L)
	creature := env.getCreatureByUID(uid)
	if creature == nil {
		a.notFound("luaDoCreatureSay", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	var targetID uint32
	if targetUID != 0 {
		target := env.getCreatureByUID(targetUID)
		if target == nil {
			a.notFound("luaDoCreatureSay", luaErrCreatureNotFound)
			return pushBool(L, false)
		}
		targetID = target.ID()
	}
	var at *position.Position
	if params > 5 {
		at = &pos
	}
	return pushBool(L, a.d.Effects.SayAt(creature.ID(), class, text, ghost, targetID, at))
}

func (a *luaAPI) getPlayerAccountManager(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoAccountManager)
}
func (a *luaAPI) getPlayerLastLogin(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoLastLogin)
}
func (a *luaAPI) getPlayerIdleTime(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoIdleTime)
}
func (a *luaAPI) getPlayerSkullEnd(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoSkullEnd)
}
func (a *luaAPI) doPlayerSendOutfitWindow(L *lua.LState) int {
	return a.internalGetPlayerInfo(L, playerInfoOutfitWindow)
}

func (a *luaAPI) doPlayerSetLossPercent(L *lua.LState) int {
	p := newPopper(L)
	percent := uint32(p.number())
	lossType := uint8(p.number())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerSetLossPercent", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	if lossType <= uint8(enums.LOSS_LAST) {
		player.SetLossPercent(enums.LossTypes(lossType), percent)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) doPlayerSendTextMessage(L *lua.LState) int {
	p := newPopper(L)
	text := p.str()
	class := uint32(p.number())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerSendTextMessage", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	player.SendTextMessage(enums.MessageClasses(class), text)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerSetIdleTime(L *lua.LState) int {
	p := newPopper(L)
	amount := p.number()
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerSetIdleTime", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	player.SetIdleTime(uint32(amount))
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerSetSkullEnd(L *lua.LState) int {
	p := newPopper(L)
	skull := enums.Skulls(p.number())
	t := max(0, p.number())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaDoPlayerSetSkullEnd", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	player.SetSkullEnd(t, false, skull)
	return pushBool(L, true)
}

func (a *luaAPI) getPlayerSex(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	full := false
	if params > 1 {
		full = p.number() != 0
	}
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaGetPlayerSex", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	return pushNum(L, float64(player.Sex(full)))
}

func (a *luaAPI) getPlayerFlagValue(L *lua.LState) int {
	p := newPopper(L)
	index := uint32(p.number())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaGetPlayerFlagValue", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	if index < uint32(enums.PlayerFlag_LastFlag) {
		return pushBool(L, player.HasFlag(enums.PlayerFlags(index)))
	}
	a.errorEx("luaGetPlayerFlagValue", "No valid flag index - "+strconv.Itoa(int(index)))
	return pushBool(L, false)
}

func (a *luaAPI) getPlayerCustomFlagValue(L *lua.LState) int {
	p := newPopper(L)
	index := uint32(p.number())
	player := a.env(L).getPlayerByUID(p.uid())
	if player == nil {
		a.notFound("luaGetPlayerCustomFlagValue", luaErrPlayerNotFound)
		return pushBool(L, false)
	}
	if index < uint32(enums.PlayerCustomFlag_LastFlag) {
		return pushBool(L, player.HasCustomFlag(enums.PlayerCustomFlags(index)))
	}
	a.errorEx("luaGetPlayerCustomFlagValue", "No valid flag index - "+strconv.Itoa(int(index)))
	return pushBool(L, false)
}

func (a *luaAPI) isCreature(L *lua.LState) int {
	return pushBool(L, a.env(L).getCreatureByUID(newPopper(L).uid()) != nil)
}

func (a *luaAPI) getCreatureNoMove(L *lua.LState) int {
	if c := a.env(L).getCreatureByUID(newPopper(L).uid()); c != nil {
		return pushBool(L, c.NoMove())
	}
	a.notFound("luaGetCreatureNoMove", luaErrCreatureNotFound)
	return pushBool(L, false)
}

func (a *luaAPI) getCreatureCondition(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	// A fourth argument names one condition slot. Shorter calls stay slot-agnostic,
	// so the extra value has to be taken before the type and the sub-id.
	var slot int32
	useSlot := params > 3
	if useSlot {
		slot = int32(p.number())
	}
	var subID uint32
	if params > 2 {
		subID = uint32(p.number())
	}
	condition := uint32(p.number())
	if c := a.env(L).getCreatureByUID(p.uid()); c != nil {
		if useSlot {
			return pushBool(L, c.HasConditionSlot(condition, subID, slot))
		}
		return pushBool(L, c.HasCondition(condition, subID))
	}
	a.notFound("luaGetCreatureCondition", luaErrCreatureNotFound)
	return pushBool(L, false)
}

func (a *luaAPI) getCreatureSkullType(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	var tid uint32
	if params > 1 {
		tid = p.uid()
	}
	env := a.env(L)
	c := env.getCreatureByUID(p.uid())
	if c == nil {
		a.notFound("luaGetCreatureSkullType", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	if tid == 0 {
		return pushNum(L, float64(c.Skull()))
	}
	if target := env.getCreatureByUID(tid); target != nil {
		return pushNum(L, float64(c.SkullType(target)))
	}
	a.notFound("luaGetCreatureSkullType", luaErrCreatureNotFound)
	return pushBool(L, false)
}

func (a *luaAPI) doRemoveCreature(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	forceLogout := true
	if params > 1 {
		forceLogout = p.number() != 0
	}
	c := a.env(L).getCreatureByUID(p.uid())
	if c == nil {
		a.notFound("luaDoRemoveCreature", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	if player := c.AsPlayer(); player != nil {
		player.Kick(true, forceLogout)
	} else {
		a.d.EntityLookup.RemoveCreature(c)
	}
	return pushBool(L, true)
}

// Online players are listed in ascending ID order, as in Player::autoList.
func (a *luaAPI) getPlayersOnline(L *lua.LState) int {
	return a.pushOnlinePlayers(L, nil)
}

func (a *luaAPI) getPlayersByIp(L *lua.LState) int {
	args := newPopper(L)
	mask := uint32(0xFFFFFFFF)
	if L.GetTop() > 1 {
		mask = uint32(args.number())
	}
	// The first IPv4 octet is the low byte of the Lua value.
	ip := uint32(args.number()) & mask
	return a.pushOnlinePlayers(L, func(p Player) bool {
		return !p.IsRemoved() && (p.IP()&mask) == ip
	})
}

func (a *luaAPI) pushOnlinePlayers(L *lua.LState, include func(Player) bool) int {
	env := a.env(L)
	players := a.d.EntityLookup.OnlinePlayers()
	sort.Slice(players, func(i, j int) bool { return players[i].ID() < players[j].ID() })
	tbl := L.NewTable()
	for _, p := range players {
		if !p.LoggingOut() && (include == nil || include(p)) {
			tbl.Append(lua.LNumber(env.addThing(creatureThing(p))))
		}
	}
	L.Push(tbl)
	return 1
}
