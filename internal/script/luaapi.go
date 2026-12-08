// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
)

// popper reads Lua arguments from the top of the stack, as r3777 does.
type popper struct {
	L *lua.LState
	i int
}

func newPopper(L *lua.LState) *popper { return &popper{L: L, i: L.GetTop()} }

func (p *popper) value() lua.LValue {
	v := lua.LValue(lua.LNil)
	if p.i >= 1 {
		v = p.L.Get(p.i)
	}
	p.i--
	return v
}

func (p *popper) top() lua.LValue {
	if p.i >= 1 {
		return p.L.Get(p.i)
	}
	return lua.LNil
}

func (p *popper) number() int64  { return luavm.ToNumber(p.value()) }
func (p *popper) str() string    { return luavm.ToString(p.value()) }
func (p *popper) boolean() bool  { return luavm.ToBoolean(p.value()) }
func (p *popper) uid() uint32    { return uint32(p.number()) }
func (p *popper) discard()       { p.i-- }
func (p *popper) isNilTop() bool { return p.top() == lua.LNil }

// A boolean Lua position maps to the zero position.
func (p *popper) position() (pos position.Position, stackpos uint32) {
	return readPosition(p.L, p.value())
}

func readPosition(L *lua.LState, v lua.LValue) (pos position.Position, stackpos uint32) {
	if _, isBool := v.(lua.LBool); isBool {
		return
	}
	field := func(k string) int64 { return int64(luavm.ToFloat(L.GetField(v, k))) }
	pos.X, pos.Y, pos.Z = uint16(field("x")), uint16(field("y")), uint16(field("z"))
	return pos, uint32(field("stackpos"))
}

type luaAPI struct {
	d *Deps
	m *ScriptManager
}

func (a *luaAPI) env(L *lua.LState) *scriptEnv {
	e := a.d.currentEnv()
	if e == nil {
		L.RaiseError("no script environment reserved")
	}
	return e
}

func (a *luaAPI) errorEx(function, text string) { a.d.Stack.Error(function, text) }

func (a *luaAPI) notFound(function string, code luaError) {
	a.errorEx(function, code.String())
}

func pushBool(L *lua.LState, b bool) int { L.Push(lua.LBool(b)); return 1 }

// Box common integers once. LNumber values are immutable and can be shared across VMs.
var luaSmallIntegers = func() [257]lua.LValue {
	var numbers [257]lua.LValue
	for i := range numbers {
		numbers[i] = lua.LNumber(i - 1)
	}
	return numbers
}()

func luaInt(n int32) lua.LValue {
	if i := uint32(n + 1); i < uint32(len(luaSmallIntegers)) {
		return luaSmallIntegers[i]
	}
	return lua.LNumber(n)
}

func pushNum(L *lua.LState, n float64) int {
	if n >= -1 && n < float64(len(luaSmallIntegers)-1) {
		if i := int(n); float64(i) == n && (i != 0 || !math.Signbit(n)) {
			L.Push(luaSmallIntegers[i+1])
			return 1
		}
	}
	L.Push(lua.LNumber(n))
	return 1
}

func registerLuaAPI(d *Deps, m *ScriptManager) *luaAPI {
	a := &luaAPI{d: d, m: m}
	b := d.Binder
	a.registerNPCAPI(b)
	a.registerMonsterAndWorldActionsAPI(b)
	a.registerHighLevelAPI(b)
	a.registerPartyCastAPI()
	_ = b.Set("", "doPlayerLearnInstantSpell", a.doPlayerLearnInstantSpell)
	_ = b.Set("", "getPlayerLearnedInstantSpell", a.getPlayerLearnedInstantSpell)
	_ = b.Set("", "getPlayerInstantSpellCount", a.getPlayerInstantSpellCount)
	_ = b.Set("", "getPlayerInstantSpellInfo", a.getPlayerInstantSpellInfo)
	_ = b.Set("", "doPlayerUnlearnInstantSpell", a.doPlayerUnlearnInstantSpell)
	_ = b.Set("", "doPlayerRemoveOutfit", a.doPlayerRemoveOutfit)
	_ = b.Set("", "doPlayerRemoveOutfitId", a.doPlayerRemoveOutfitId)
	_ = b.Set("", "doPlayerSetMaxCapacity", a.doPlayerSetMaxCapacity)
	_ = b.Set("", "doPlayerSetMagicLevel", a.doPlayerSetMagicLevel)
	_ = b.Set("", "doPlayerSetSkillLevel", a.doPlayerSetSkillLevel)
	// Keep literal binding names for scripts/compat.
	_ = b.Set("", "getCreatureStorage", a.getCreatureStorage)
	_ = b.Set("", "doCreatureSetStorage", a.doCreatureSetStorage)
	_ = b.Set("", "registerCreatureEvent", a.registerCreatureEvent)
	_ = b.Set("", "getPlayerFreeCap", a.getPlayerFreeCap)
	_ = b.Set("", "getPlayerLight", a.getPlayerLight)
	_ = b.Set("", "getPlayerWeapon", a.getPlayerWeapon)
	a.registerWorldItemAPI()
	_ = b.Set("", "getPlayerNameDescription", a.getPlayerNameDescription)
	_ = b.Set("", "doPlayerSetNameDescription", a.doPlayerSetNameDescription)
	_ = b.Set("", "getPlayerSpecialDescription", a.getPlayerSpecialDescription)
	_ = b.Set("", "doPlayerSetSpecialDescription", a.doPlayerSetSpecialDescription)
	_ = b.Set("", "getPlayerLossPercent", a.getPlayerLossPercent)
	_ = b.Set("", "doPlayerSetLossSkill", a.doPlayerSetLossSkill)
	_ = b.Set("", "getPlayerLossSkill", a.getPlayerLossSkill)
	_ = b.Set("", "doPlayerSwitchSaving", a.doPlayerSwitchSaving)
	_ = b.Set("", "isPlayerSaving", a.isPlayerSaving)
	_ = b.Set("", "getPlayerLastLoad", a.getPlayerLastLoad)
	_ = b.Set("", "getPlayerRates", a.getPlayerRates)
	_ = b.Set("", "doPlayerSetLossPercent", a.doPlayerSetLossPercent)
	_ = b.Set("", "getPlayerAccountManager", a.getPlayerAccountManager)
	_ = b.Set("", "getPlayerLastLogin", a.getPlayerLastLogin)
	_ = b.Set("", "getPlayerIdleTime", a.getPlayerIdleTime)
	_ = b.Set("", "hasPlayerClient", a.hasPlayerClient)
	_ = b.Set("", "isPlayerUsingOtclient", a.isPlayerUsingOtclient)
	_ = b.Set("", "doPlayerSendTutorial", a.doPlayerSendTutorial)
	_ = b.Set("", "doPlayerAddMapMark", a.doPlayerAddMapMark)
	_ = b.Set("", "doPlayerSendExtendedOpcode", a.doPlayerSendExtendedOpcode)
	_ = b.Set("", "getPlayerSkullEnd", a.getPlayerSkullEnd)
	_ = b.Set("", "doPlayerSendOutfitWindow", a.doPlayerSendOutfitWindow)
	_ = b.Set("", "doPlayerSendTextMessage", a.doPlayerSendTextMessage)
	_ = b.Set("", "doSendMagicEffect", a.doSendMagicEffect)
	_ = b.Set("", "getThingPosition", a.getThingPosition)
	_ = b.Set("", "getTileInfo", a.getTileInfo)
	_ = b.Set("", "getCreatureNoMove", a.getCreatureNoMove)
	_ = b.Set("", "getPlayerCustomFlagValue", a.getPlayerCustomFlagValue)
	_ = b.Set("", "getPlayerFlagValue", a.getPlayerFlagValue)
	_ = b.Set("", "doPlayerSetIdleTime", a.doPlayerSetIdleTime)
	_ = b.Set("", "doRemoveCreature", a.doRemoveCreature)
	_ = b.Set("", "isCreature", a.isCreature)
	_ = b.Set("", "getCreatureSkullType", a.getCreatureSkullType)
	_ = b.Set("", "doPlayerSetSkullEnd", a.doPlayerSetSkullEnd)
	_ = b.Set("", "getCreatureCondition", a.getCreatureCondition)
	_ = b.Set("", "getPlayerSex", a.getPlayerSex)
	_ = b.Set("", "doPlayerAddItem", a.doPlayerAddItem)
	_ = b.Set("", "doAddContainerItem", a.doAddContainerItem)
	_ = b.Set("", "domodlib", a.domodlib)
	_ = b.Set("", "getPlayersOnline", a.getPlayersOnline)
	_ = b.Set("", "getPlayersByIp", a.getPlayersByIp)
	_ = b.Set("", "getPlayerFood", a.getPlayerFood)
	_ = b.Set("", "getPlayerLevel", a.getPlayerLevel)
	_ = b.Set("", "getPlayerVocation", a.getPlayerVocation)
	_ = b.Set("", "getPlayerTown", a.getPlayerTown)
	_ = b.Set("", "getPlayerDepotItems", a.getPlayerDepotItems)
	_ = b.Set("", "doPlayerSendMailByName", a.doPlayerSendMailByName)
	_ = b.Set("", "getPlayerGroupId", a.getPlayerGroupId)
	_ = b.Set("", "getPlayerGUID", a.getPlayerGUID)
	_ = b.Set("", "getCreatureName", a.getCreatureName)
	_ = b.Set("", "doPlayerFeed", a.doPlayerFeed)
	_ = b.Set("", "doCreatureSay", a.doCreatureSay)
	_ = b.Set("", "getCreatureHideHealth", a.getCreatureHideHealth)
	_ = b.Set("", "getCreatureSpeakType", a.getCreatureSpeakType)
	_ = b.Set("", "doCreatureSetSpeakType", a.doCreatureSetSpeakType)
	_ = b.Set("", "setCreatureMaxHealth", a.setCreatureMaxHealth)
	_ = b.Set("", "setCreatureMaxMana", a.setCreatureMaxMana)
	_ = b.Set("", "doCreatureSetDropLoot", a.doCreatureSetDropLoot)
	_ = b.Set("", "getCreatureBaseSpeed", a.getCreatureBaseSpeed)
	_ = b.Set("", "doCreatureSetHideHealth", a.doCreatureSetHideHealth)
	_ = b.Set("", "doMonsterSetTarget", a.doMonsterSetTarget)
	_ = b.Set("", "doMonsterChangeTarget", a.doMonsterChangeTarget)
	_ = b.Set("", "doTargetCombatDispel", a.doTargetCombatDispel)
	_ = b.Set("", "doChangeSpeed", a.doChangeSpeed)
	registerItemAPI(a)
	registerPlayerAPI(a)
	registerWorldAPI(a)
	registerWorldTimePartnerAPI(a)
	registerPlayerStatePathAPI(a)
	registerCreatureIconsAPI(a)
	registerHouseAPI(a)
	registerBanAndDBAPI(a)
	registerAdminAPI(a)
	registerCastAPI(a)
	if d.Scheduler != nil {
		_ = b.Set("", "addEvent", a.addEvent)
		_ = b.Set("", "stopEvent", a.stopEvent)
	}
	return a
}

func (a *luaAPI) addEvent(L *lua.LState) int {
	env := a.env(L)
	luaEnv := a.d.Stack.Env()
	in := luaEnv.Interface
	if in == nil {
		a.errorEx("luaAddEvent", "No valid script interface!")
		return pushBool(L, false)
	}
	params := L.GetTop()
	fn, ok := L.Get(1).(*lua.LFunction)
	if !ok {
		a.errorEx("luaAddEvent", "Callback parameter should be a function.")
		return pushBool(L, false)
	}
	var extra []lua.LValue
	for i := 3; i <= params; i++ {
		extra = append(extra, L.Get(i))
	}
	delay := int64(0)
	if params >= 2 {
		delay = luavm.ToNumber(L.Get(2))
	}
	// Apply the 50 ms minimum before narrowing to uint32, as r3777 does.
	delay = int64(uint32(max(50, delay)))

	in.LastTimer++
	index := in.LastTimer
	var origin *AuditCall
	if current := a.d.auditCurrent; current != nil {
		registered := current.call
		origin = &registered
	}
	eventID := a.d.Scheduler.AddEvent(delay, func() { a.d.executeTimer(in, index, origin) })
	timer := &luavm.TimerEvent{ScriptID: luaEnv.ScriptID, Function: fn, Params: extra, EventID: eventID}
	rt := a.d.runtime()
	rt.objectsFor(in)
	resources := env.resources
	if resources != nil {
		resources.retain()
		timer.Setup = func(e *luavm.Env) { a.d.envOf(e).resources = resources }
	}
	timer.Finish = func(closing bool) {
		before := rt.retired
		detached := resources.releaseReference() != nil
		_, keeper := rt.timerKeepers[timer]
		delete(rt.timerKeepers, timer)
		if !closing && (keeper || rt.retired != before || detached && rt.normalKeeps.Lost(in, false)) {
			rt.requestSweep(in.Stack())
		}
	}
	in.Timers[index] = timer
	return pushNum(L, float64(index))
}

func (a *luaAPI) stopEvent(L *lua.LState) int {
	id := uint32(newPopper(L).number())
	a.env(L)
	in := a.d.Stack.Env().Interface
	if in == nil {
		a.errorEx("luaStopEvent", "No valid script interface!")
		return pushBool(L, false)
	}
	return pushBool(L, in.CancelTimer(id))
}
