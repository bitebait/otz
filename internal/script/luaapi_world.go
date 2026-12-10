// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

const channelDefault = 0xFFFE

func registerWorldAPI(a *luaAPI) {
	b := a.d.Binder
	_ = b.Set("", "getCreatureByName", a.getCreatureByName)
	_ = b.Set("", "getPlayerByNameWildcard", a.getPlayerByNameWildcard)
	_ = b.Set("", "getPlayerGUIDByName", a.getPlayerGUIDByName)
	_ = b.Set("", "getPlayerNameByGUID", a.getPlayerNameByGUID)
	_ = b.Set("", "getIpByName", a.getIpByName)
	_ = b.Set("", "getAccountIdByName", a.getAccountIdByName)
	_ = b.Set("", "getAccountIdByAccount", a.getAccountIdByAccount)
	_ = b.Set("", "getGroupInfo", a.getGroupInfo)
	_ = b.Set("", "getVocationInfo", a.getVocationInfo)
	_ = b.Set("", "getMonsterInfo", a.getMonsterInfo)
	_ = b.Set("", "getItemIdByName", a.getItemIdByName)
	_ = b.Set("", "getWaypointPosition", a.getWaypointPosition)
	_ = b.Set("", "getWaypointList", a.getWaypointList)
	_ = b.Set("", "doWaypointAddTemporial", a.doWaypointAddTemporial)
	_ = b.Set("", "getExperienceStage", a.getExperienceStage)
	_ = b.Set("", "doSendCreatureSquare", a.doSendCreatureSquare)
	_ = b.Set("", "doSendAnimatedText", a.doSendAnimatedText)
	_ = b.Set("", "doSendDistanceShoot", a.doSendDistanceShoot)
	_ = b.Set("", "getSpectators", a.getSpectators)
	_ = b.Set("", "doCleanTile", a.doCleanTile)
	_ = b.Set("", "doTileAddItemEx", a.doTileAddItemEx)
	_ = b.Set("", "doTileQueryAdd", a.doTileQueryAdd)
	_ = b.Set("", "doMoveCreature", a.doMoveCreature)
	_ = b.Set("", "doRemoveConditions", a.doRemoveConditions)
	_ = b.Set("", "doSetCreatureOutfit", a.doSetCreatureOutfit)
	_ = b.Set("", "doCreatureSetNoMove", a.doCreatureSetNoMove)
	_ = b.Set("", "doCreatureSetLookDirection", a.doCreatureSetLookDirection)
	_ = b.Set("", "unregisterCreatureEvent", a.unregisterCreatureEvent)
	_ = b.Set("", "getTalkActionList", a.getTalkActionList)
	_ = b.Set("", "doCreatureExecuteTalkAction", a.doCreatureExecuteTalkAction)
	_ = b.Set("", "doSaveServer", a.doSaveServer)
	_ = b.Set("", "doCleanMap", a.doCleanMap)
	_ = b.Set("", "doSetGameState", a.doSetGameState)
	_ = b.Set("", "getGameState", a.getGameState)
	_ = b.Set("", "doReloadInfo", a.doReloadInfo)
	_ = b.Set("", "getWorldUpTime", a.getWorldUpTime)
	_ = b.Set("", "getWorldType", a.getWorldType)
	_ = b.Set("", "setWorldType", a.setWorldType)
	_ = b.Set("", "getChannelUsers", a.getChannelUsers)
	_ = b.Set("", "doPlayerSendChannelMessage", a.doPlayerSendChannelMessage)
	_ = b.Set("", "doPlayerSendToChannel", a.doPlayerSendToChannel)
	_ = b.Set("", "getTownId", a.getTownID)
	_ = b.Set("", "getTownName", a.getTownName)
	_ = b.Set("", "getTownList", a.getTownList)
}

func (e *scriptEnv) talkNameSource(name string) tools.NameSource {
	for env := e; name != "" && env != nil; env = env.bufferParent {
		if env.talkParam == name {
			return env.talkSource
		}
		// Talk actions may split positional parameters before selecting a player.
		for param := range strings.SplitSeq(env.talkParam, ",") {
			if strings.Trim(param, " \t\n\r\v\f") == name {
				return env.talkSource
			}
		}
	}
	return tools.NameSourceInternal
}

func (a *luaAPI) getCreatureByName(L *lua.LState) int {
	name := newPopper(L).str()
	var c Creature
	if lookup, ok := a.d.EntityLookup.(EntityNameSourceHost); ok {
		c = lookup.CreatureByNameFrom(name, a.d.currentEnv().talkNameSource(name))
	} else {
		c = a.d.EntityLookup.CreatureByName(name)
	}
	if c == nil || c.LoggingOut() {
		L.Push(lua.LNil)
		return 1
	}
	return pushNum(L, float64(a.env(L).addThing(creatureThing(c))))
}

func (a *luaAPI) getPlayerByNameWildcard(L *lua.LState) int {
	pushRet := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		pushRet = p.number() != 0
	}
	name := p.str()
	var player Player
	var ret enums.ReturnValue
	if lookup, ok := a.d.EntityLookup.(EntityNameSourceHost); ok {
		player, ret = lookup.PlayerByNameWildcardFrom(name, a.d.currentEnv().talkNameSource(name))
	} else {
		player, ret = a.d.EntityLookup.PlayerByNameWildcard(name)
	}
	if player != nil && player.LoggingOut() {
		player, ret = nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
	}
	switch {
	case ret == enums.RET_NOERROR && player != nil:
		return pushNum(L, float64(a.env(L).addThing(creatureThing(player))))
	case pushRet:
		return pushNum(L, float64(ret))
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) getPlayerGUIDByName(L *lua.LState) int {
	multiworld := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		multiworld = p.number() != 0
	}
	name := p.str()
	var guid uint32
	var ok bool
	if lookup, supported := a.d.PlayerDirectory.(DirectoryNameSourceHost); supported {
		guid, ok = lookup.PlayerGUIDByNameFrom(name, multiworld, a.d.currentEnv().talkNameSource(name))
	} else {
		guid, ok = a.d.PlayerDirectory.PlayerGUIDByName(name, multiworld)
	}
	if !ok {
		L.Push(lua.LNil)
		return 1
	}
	return pushNum(L, float64(guid))
}

func (a *luaAPI) getPlayerNameByGUID(L *lua.LState) int {
	params := L.GetTop()
	multiworld, displayError := false, true
	p := newPopper(L)
	if params > 2 {
		displayError = p.number() != 0
	}
	if params > 1 {
		multiworld = p.number() != 0
	}
	guid := p.uid()
	name, ok := a.d.PlayerDirectory.PlayerNameByGUID(guid, multiworld)
	if !ok {
		if displayError {
			a.notFound("luaGetPlayerNameByGUID", luaErrPlayerNotFound)
		}
		L.Push(lua.LNil)
		return 1
	}
	L.Push(lua.LString(cString(name)))
	return 1
}

func (a *luaAPI) getIpByName(L *lua.LState) int {
	return pushNum(L, float64(a.d.PlayerDirectory.IPByName(newPopper(L).str())))
}

func (a *luaAPI) getAccountIdByName(L *lua.LState) int {
	return pushNum(L, float64(a.d.PlayerDirectory.AccountIDByName(newPopper(L).str())))
}

func (a *luaAPI) getAccountIdByAccount(L *lua.LState) int {
	return pushNum(L, float64(a.d.PlayerDirectory.AccountIDByAccount(newPopper(L).str())))
}

// The Lua group table drops the upper 32 bits of its flag masks.
func (a *luaAPI) getGroupInfo(L *lua.LState) int {
	premium := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		premium = p.number() != 0
	}
	g := a.d.PlayerDirectory.Group(p.uid())
	if g == nil {
		return pushBool(L, false)
	}
	var vipDefault, vipDefaultPremium int32
	if cfg := a.d.cfg(); cfg != nil {
		vipDefault, vipDefaultPremium = cfg.Number(config.ViplistDefaultLimit), cfg.Number(config.ViplistDefaultPremiumLimit)
	}
	t := L.NewTable()
	setI32(t, "id", int64(g.ID))
	setStr(t, "name", g.Name)
	setI32(t, "access", int64(g.Access))
	setI32(t, "ghostAccess", int64(g.GhostAccess))
	setI32(t, "violationReasons", int64(g.ViolationReasons))
	setI32(t, "statementViolationFlags", int64(g.StatementViolationFlags))
	setI32(t, "nameViolationFlags", int64(g.NameViolationFlags))
	setI32(t, "flags", int64(g.Flags))
	setI32(t, "customFlags", int64(g.CustomFlags))
	setI32(t, "depotLimit", int64(g.DepotLimit(premium)))
	setI32(t, "maxVips", int64(g.MaxVips(premium, vipDefault, vipDefaultPremium)))
	setI32(t, "outfit", int64(g.Outfit))
	L.Push(t)
	return 1
}

func (a *luaAPI) getVocationInfo(L *lua.LState) int {
	id := newPopper(L).uid()
	v := a.d.PlayerDirectory.Vocation(id)
	if v == nil {
		return pushBool(L, false)
	}
	t := L.NewTable()
	setI32(t, "id", int64(v.ID))
	setStr(t, "name", v.Name)
	setStr(t, "description", v.Description)
	setI32(t, "healthGain", int64(v.Gain[0]))
	setI32(t, "healthGainTicks", int64(v.GainTicks[0]))
	setI32(t, "healthGainAmount", int64(v.GainAmount[0]))
	setI32(t, "manaGain", int64(v.Gain[1]))
	setI32(t, "manaGainTicks", int64(v.GainTicks[1]))
	setI32(t, "manaGainAmount", int64(v.GainAmount[1]))
	setI32(t, "attackSpeed", int64(v.AttackSpeed))
	setI32(t, "baseSpeed", int64(v.BaseSpeed))
	setI32(t, "fromVocation", int64(v.FromVocation))
	setI32(t, "promotedVocation", int64(a.d.PlayerDirectory.PromotedVocation(id)))
	setI32(t, "soul", int64(v.Gain[2]))
	setI32(t, "soulAmount", int64(v.GainAmount[2]))
	setI32(t, "soulTicks", int64(v.GainTicks[2]))
	setI32(t, "capacity", int64(v.GainCap))
	setBool(t, "attackable", v.Attackable)
	setBool(t, "needPremium", v.NeedPremium)
	setFloat(t, "experienceMultiplier", v.ExperienceMultiplier())
	L.Push(t)
	return 1
}

func (a *luaAPI) getMonsterInfo(L *lua.LState) int {
	mt, ok := a.d.Monster.MonsterType(newPopper(L).str())
	if !ok || mt == nil {
		a.notFound("luaGetMonsterInfo", luaErrMonsterNotFound)
		return pushBool(L, false)
	}
	t := L.NewTable()
	setStr(t, "name", mt.Name)
	setStr(t, "description", mt.NameDescription)
	setI32(t, "experience", int64(mt.Experience))
	setI32(t, "health", int64(mt.Health))
	setI32(t, "healthMax", int64(mt.HealthMax))
	setI32(t, "manaCost", int64(mt.ManaCost))
	setI32(t, "defense", int64(mt.Defense))
	setI32(t, "armor", int64(mt.Armor))
	setI32(t, "baseSpeed", int64(mt.BaseSpeed))
	setI32(t, "lookCorpse", int64(mt.LookCorpse))
	setI32(t, "race", int64(mt.Race))
	setI32(t, "skull", int64(mt.Skull))
	setI32(t, "partyShield", int64(mt.PartyShield))
	setI32(t, "guildEmblem", int64(mt.GuildEmblem))
	setBool(t, "summonable", mt.IsSummonable)
	setBool(t, "illusionable", mt.IsIllusionable)
	setBool(t, "convinceable", mt.IsConvinceable)
	setBool(t, "attackable", mt.IsAttackable)
	setBool(t, "hostile", mt.IsHostile)
	t.RawSetString("outfit", pushOutfit(L, mt.Outfit))
	spells := func(list []datapack.MonsterSpell) *lua.LTable {
		out := L.NewTable()
		for i, s := range list {
			e := L.NewTable()
			setI32(e, "speed", int64(s.Interval))
			setI32(e, "chance", int64(s.Chance))
			setI32(e, "range", int64(s.Range))
			setI32(e, "minCombatValue", int64(s.MinCombatValue))
			setI32(e, "maxCombatValue", int64(s.MaxCombatValue))
			setBool(e, "isMelee", s.IsMelee)
			out.RawSetInt(i+1, e)
		}
		return out
	}
	t.RawSetString("defenses", spells(mt.Defenses))
	t.RawSetString("attacks", spells(mt.Attacks))
	var loot func(list []datapack.MonsterLoot) *lua.LTable
	loot = func(list []datapack.MonsterLoot) *lua.LTable {
		out := L.NewTable()
		for i, it := range list {
			e := L.NewTable()
			if len(it.IDs) > 1 {
				ids := L.NewTable()
				for j, id := range it.IDs {
					ids.RawSetInt(j+1, lua.LNumber(id))
				}
				e.RawSetString("ids", ids)
			} else if len(it.IDs) == 1 {
				setI32(e, "id", int64(it.IDs[0]))
			}
			setI32(e, "count", int64(it.Count))
			setI32(e, "chance", int64(it.Chance))
			setI32(e, "subType", int64(it.SubType))
			setI32(e, "actionId", int64(it.ActionID))
			setI32(e, "uniqueId", int64(it.UniqueID))
			setStr(e, "text", it.Text)
			if len(it.Children) > 0 {
				e.RawSetString("child", loot(it.Children))
			}
			out.RawSetInt(i+1, e)
		}
		return out
	}
	t.RawSetString("loot", loot(mt.Loot))
	summons := L.NewTable()
	for i, s := range mt.Summons {
		e := L.NewTable()
		setStr(e, "name", s.Name)
		setI32(e, "chance", int64(s.Chance))
		setI32(e, "interval", int64(s.Interval))
		setI32(e, "amount", int64(s.Amount))
		summons.RawSetInt(i+1, e)
	}
	t.RawSetString("summons", summons)
	L.Push(t)
	return 1
}

func (a *luaAPI) getItemIdByName(L *lua.LState) int {
	displayError := true
	params := L.GetTop()
	p := newPopper(L)
	if params >= 2 {
		displayError = p.number() != 0
	}
	id, ok := a.d.WorldItems.ItemIDByName(p.str())
	if !ok {
		if displayError {
			a.notFound("luaGetItemIdByName", luaErrItemNotFound)
		}
		return pushBool(L, false)
	}
	return pushNum(L, float64(id))
}

func (a *luaAPI) getWaypointPosition(L *lua.LState) int {
	pos, ok := a.d.Map.Waypoint(newPopper(L).str())
	if !ok {
		return pushBool(L, false)
	}
	L.Push(pushPosition(L, pos, 0))
	return 1
}

// Keep the legacy numeric pos field alongside the full position.
func (a *luaAPI) getWaypointList(L *lua.LState) int {
	t := L.NewTable()
	for i, w := range a.d.Map.Waypoints() {
		e := L.NewTable()
		setStr(e, "name", w.Name)
		setI32(e, "pos", int64(w.Pos.X))
		pos := L.CreateTable(0, 3)
		setI32(pos, "x", int64(w.Pos.X))
		setI32(pos, "y", int64(w.Pos.Y))
		setI32(pos, "z", int64(w.Pos.Z))
		e.RawSetString("position", pos)
		t.RawSetInt(i+1, e)
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) doWaypointAddTemporial(L *lua.LState) int {
	p := newPopper(L)
	pos, _ := p.position()
	a.d.Map.AddWaypoint(p.str(), pos)
	return pushBool(L, true)
}

func (a *luaAPI) getExperienceStage(L *lua.LState) int {
	divider := 1.0
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		divider = luavm.ToFloat(p.value())
	}
	return pushNum(L, a.d.PlayerDirectory.ExperienceStage(uint32(p.number()), divider))
}

func (a *luaAPI) doSendCreatureSquare(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	env := a.env(L)
	var to Creature
	if params > 2 {
		to = env.getCreatureByUID(p.uid())
	}
	color := uint8(uint32(p.number()))
	target := env.getCreatureByUID(p.uid())
	if target == nil {
		a.notFound("luaDoSendCreatureSquare", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	a.d.Effects.AddCreatureSquare(target, color, to)
	return pushBool(L, true)
}

func (a *luaAPI) doSendAnimatedText(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	env := a.env(L)
	var to Creature
	if params > 3 {
		to = env.getCreatureByUID(p.uid())
	}
	color := uint8(p.number())
	text := p.str()
	pos, _ := p.position()
	if pos.X == 0xFFFF {
		pos = env.realPos
	}
	a.d.Effects.AnimatedText(pos, text, color, to)
	return pushBool(L, true)
}

// The distance-effect ID is narrowed to uint8.
func (a *luaAPI) doSendDistanceShoot(L *lua.LState) int {
	params := L.GetTop()
	p := newPopper(L)
	env := a.env(L)
	var to Creature
	if params > 3 {
		to = env.getCreatureByUID(p.uid())
	}
	effect := uint8(uint32(p.number()))
	toPos, _ := p.position()
	fromPos, _ := p.position()
	if fromPos.X == 0xFFFF {
		fromPos = env.realPos
	}
	if toPos.X == 0xFFFF {
		toPos = env.realPos
	}
	a.d.Effects.DistanceShoot(fromPos, toPos, effect, to)
	return pushBool(L, true)
}

// Game::getSpectators receives the unsigned Lua ranges as int32.
func (a *luaAPI) getSpectators(L *lua.LState) int {
	multifloor := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 3 {
		multifloor = p.number() != 0
	}
	rangeY := int32(uint32(p.number()))
	rangeX := int32(uint32(p.number()))
	center, _ := p.position()
	env := a.env(L)
	spectators := a.d.EntityLookup.Spectators(center, rangeX, rangeY, multifloor)
	count := 0
	for _, c := range spectators {
		if !c.LoggingOut() {
			count++
		}
	}
	if count == 0 {
		L.Push(lua.LNil)
		return 1
	}
	t := L.CreateTable(min(count, lua.MaxArrayIndex-1), 0)
	for _, c := range spectators {
		if !c.LoggingOut() {
			t.Append(lua.LNumber(env.addThing(creatureThing(c))))
		}
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) doCleanTile(L *lua.LState) int {
	force := false
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		force = p.number() != 0
	}
	pos, _ := p.position()
	if !a.d.Map.CleanTile(pos, force) {
		a.notFound("luaDoCleanTile", luaErrTileNotFound)
		return pushBool(L, false)
	}
	return pushBool(L, true)
}

func (a *luaAPI) doTileAddItemEx(L *lua.LState) int {
	p := newPopper(L)
	uid := p.uid()
	pos, _ := p.position()
	env := a.env(L)
	if a.d.Map.Tile(pos) == nil {
		a.notFound("luaDoTileAddItemEx", luaErrTileNotFound)
		return pushBool(L, false)
	}
	item := env.getItemByUID(uid)
	if item == nil {
		a.notFound("luaDoTileAddItemEx", luaErrItemNotFound)
		return pushBool(L, false)
	}
	if _, virtual := env.virtual[item]; !virtual || item.HasParent() {
		return pushBool(L, false)
	}
	ret, _ := a.d.Map.TileAddItem(pos, item)
	return pushNum(L, float64(ret))
}

func (a *luaAPI) unregisterCreatureEvent(L *lua.LState) int {
	p := newPopper(L)
	name := p.str()
	c := a.popCreature(L, p, "luaUnregisterCreatureEvent")
	if c == nil {
		return pushBool(L, false)
	}
	ev := a.m.CreatureEvents.GetEventByName(name)
	if ev == nil || !ev.isLoaded {
		return pushBool(L, false)
	}
	return pushBool(L, c.UnregisterEvent(ev.eventName))
}

func (a *luaAPI) getTalkActionList(L *lua.LState) int {
	t := L.NewTable()
	for i, words := range a.m.TalkActions.Words() {
		ta := a.m.TalkActions.ByWords(words)
		e := L.NewTable()
		setStr(e, "words", words)
		setI32(e, "access", int64(ta.access))
		setBool(e, "log", ta.logged)
		setBool(e, "logged", ta.logged)
		setBool(e, "hide", ta.hidden)
		setBool(e, "hidden", ta.hidden)
		setStr(e, "functionName", ta.functionName)
		setI32(e, "channel", int64(ta.channel))
		t.RawSetInt(i+1, e)
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) doCreatureExecuteTalkAction(L *lua.LState) int {
	params := L.GetTop()
	channelID := uint32(channelDefault)
	p := newPopper(L)
	if params > 3 {
		channelID = uint32(p.number())
	}
	ignoreAccess := false
	if params > 2 {
		ignoreAccess = p.number() != 0
	}
	text := p.str()
	c := a.popCreature(L, p, "luaDoCreatureExecuteTalkAction")
	if c == nil {
		return pushBool(L, false)
	}
	return pushBool(L, a.m.TalkActions.onPlayerSay(c, uint16(channelID), text, ignoreAccess))
}

func (a *luaAPI) doSaveServer(L *lua.LState) int {
	const shallowSaveFlag = 1 << 1
	arg := L.Get(-1)
	var shallow bool
	if legacyShallow, ok := arg.(lua.LBool); ok {
		shallow = bool(legacyShallow)
	} else {
		shallow = luavm.ToNumber(arg)&shallowSaveFlag != 0
	}
	a.d.WorldAdmin.SaveServer(shallow)
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) doCleanMap(L *lua.LState) int { return pushNum(L, float64(a.d.WorldAdmin.CleanMap())) }

func (a *luaAPI) doSetGameState(L *lua.LState) int {
	id := uint32(newPopper(L).number())
	if id >= uint32(world.GAMESTATE_STARTUP) && id <= uint32(world.GAMESTATE_SHUTDOWN) {
		a.d.WorldAdmin.SetGameState(world.GameState(id))
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) getGameState(L *lua.LState) int {
	return pushNum(L, float64(a.d.WorldAdmin.GameState()))
}

// Defer reload by 50 ms so the current script can return.
func (a *luaAPI) doReloadInfo(L *lua.LState) int {
	cid := uint32(0)
	params := L.GetTop()
	p := newPopper(L)
	if params > 1 {
		cid = uint32(p.number())
	}
	id := uint32(p.number())
	if id >= uint32(world.RELOAD_ACTIONS) && id <= uint32(world.RELOAD_ALL) {
		a.d.WorldAdmin.ReloadInfo(world.ReloadKind(id), cid)
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) getWorldUpTime(L *lua.LState) int {
	return pushNum(L, float64(a.d.WorldAdmin.WorldUpTime()))
}

func (a *luaAPI) getWorldType(L *lua.LState) int {
	return pushNum(L, float64(a.d.WorldAdmin.WorldType()))
}

func (a *luaAPI) setWorldType(L *lua.LState) int {
	t := uint32(newPopper(L).number())
	if t >= uint32(world.WORLDTYPE_OPTIONAL) && t <= uint32(world.WORLDTYPE_HARDCORE) {
		a.d.WorldAdmin.SetWorldType(uint8(t))
		return pushBool(L, true)
	}
	return pushBool(L, false)
}

func (a *luaAPI) getChannelUsers(L *lua.LState) int {
	channel := uint16(newPopper(L).number())
	users, ok := a.d.Channel.ChannelUsers(channel)
	if !ok {
		return pushBool(L, false)
	}
	env := a.env(L)
	t := L.NewTable()
	for _, u := range users {
		if !u.LoggingOut() {
			t.Append(lua.LNumber(env.addThing(creatureThing(u))))
		}
	}
	L.Push(t)
	return 1
}

// The protocol narrows the channel ID to uint8.
func (a *luaAPI) doPlayerSendChannelMessage(L *lua.LState) int {
	p := newPopper(L)
	channel := uint16(p.number())
	class := uint32(p.number())
	text := p.str()
	name := p.str()
	player := a.popPlayer(L, p, "luaDoPlayerSendChannelMessage")
	if player == nil {
		return pushBool(L, false)
	}
	player.SendChannelMessage(name, text, enums.SpeakClasses(class), channel)
	return pushBool(L, true)
}

func (a *luaAPI) doPlayerSendToChannel(L *lua.LState) int {
	env := a.env(L)
	params := L.GetTop()
	var timestamp uint32
	p := newPopper(L)
	if params > 5 {
		timestamp = uint32(p.number())
	}
	channel := uint16(p.number())
	text := p.str()
	class := uint32(p.number())
	targetID := uint32(p.number())
	player := a.popPlayer(L, p, "luaDoPlayerSendToChannel")
	if player == nil {
		return pushBool(L, false)
	}
	creature := env.getCreatureByUID(targetID)
	if creature == nil {
		a.notFound("luaDoPlayerSendToChannel", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	player.SendToChannel(creature, enums.SpeakClasses(class), text, channel, timestamp)
	return pushBool(L, true)
}

// Town lookup uses case-insensitive C-string comparison in ascending ID order.
func (a *luaAPI) getTownID(L *lua.LState) int {
	name := cString(newPopper(L).str())
	want := tools.ToLower(name)
	for _, t := range a.d.Housing.Towns() {
		if tools.ToLower(cString(t.Name)) == want {
			return pushNum(L, float64(t.ID))
		}
	}
	return pushBool(L, false)
}

func (a *luaAPI) getTownName(L *lua.LState) int {
	id := uint32(newPopper(L).number())
	for _, t := range a.d.Housing.Towns() {
		if t.ID == id {
			L.Push(lua.LString(cString(t.Name)))
			return 1
		}
	}
	return pushBool(L, false)
}

func (a *luaAPI) getTownList(L *lua.LState) int {
	t := L.NewTable()
	for i, town := range a.d.Housing.Towns() {
		e := L.NewTable()
		setI32(e, "id", int64(town.ID))
		setStr(e, "name", town.Name)
		t.RawSetInt(i+1, e)
	}
	L.Push(t)
	return 1
}

func (a *luaAPI) getHighscoreString(L *lua.LState) int {
	// Narrow the ID to uint16 before checking the skill range.
	skill := uint16(newPopper(L).number())
	if skill <= uint16(enums.SKILL__LAST) {
		if rank, ok := a.d.WorldAdmin.HighscoreString(skill); ok {
			L.Push(lua.LString(cString(rank)))
			return 1
		}
	}
	return pushBool(L, false)
}

func (a *luaAPI) doExecuteRaid(L *lua.LState) int {
	name := newPopper(L).str()
	started, missing := a.d.WorldAdmin.ExecuteRaid(name)
	if missing {
		a.errorEx("luaDoExecuteRaid", "Raid with name "+name+" does not exists.")
	}
	return pushBool(L, started)
}

func (a *luaAPI) doRefreshMap(L *lua.LState) int {
	a.d.WorldAdmin.RefreshMap()
	L.Push(lua.LNil)
	return 1
}
