// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/world"
)

func (a *luaAPI) registerMonsterAndWorldActionsAPI(b *Binder) {
	_ = b.Set("", "doCreateMonster", a.doCreateMonster)
	_ = b.Set("", "doConvinceCreature", a.doConvinceCreature)
	_ = b.Set("", "doChallengeCreature", a.doChallengeCreature)
	_ = b.Set("", "getMonsterTargetList", a.getMonsterTargetList)
	_ = b.Set("", "getMonsterFriendList", a.getMonsterFriendList)
	_ = b.Set("", "getCreatureMaster", a.getCreatureMaster)
	_ = b.Set("", "getCreatureSummons", a.getCreatureSummons)
	_ = b.Set("", "getHighscoreString", a.getHighscoreString)
	_ = b.Set("", "doExecuteRaid", a.doExecuteRaid)
	_ = b.Set("", "doRefreshMap", a.doRefreshMap)
}

func (a *luaAPI) doCreateMonster(L *lua.LState) int {
	const fn = "luaDoCreateMonster"
	p := newPopper(L)
	displayError, force, extend := true, false, false
	if L.GetTop() > 4 {
		displayError = p.number() != 0
	}
	if L.GetTop() > 3 {
		force = p.number() != 0
	}
	if L.GetTop() > 2 {
		extend = p.number() != 0
	}
	pos, _ := p.position()
	name := p.str()
	uid, result := a.d.Monster.CreateMonster(name, pos, extend, force)
	switch result {
	case world.MonsterPlaced:
		env := a.env(L)
		monster := a.d.EntityLookup.CreatureByID(uid)
		return pushNum(L, float64(env.addThing(creatureThing(monster))))
	case world.MonsterPlacementRefused:
		if displayError {
			a.errorEx(fn, "Cannot create monster: "+name)
		}
		return pushBool(L, true)
	default:
		if displayError {
			a.errorEx(fn, "Monster with name '"+name+"' not found")
		}
		return pushBool(L, false)
	}
}

func (a *luaAPI) doConvinceCreature(L *lua.LState) int {
	return a.monsterCreatureAction(L, "luaDoConvinceCreature", a.d.Monster.ConvinceCreature)
}

func (a *luaAPI) doChallengeCreature(L *lua.LState) int {
	return a.monsterCreatureAction(L, "luaDoChallengeCreature", a.d.Monster.ChallengeCreature)
}

func (a *luaAPI) monsterCreatureAction(L *lua.LState, fn string, action func(Creature, Creature) bool) int {
	p := newPopper(L)
	targetUID, cid := p.uid(), p.uid()
	env := a.env(L)
	c := env.getCreatureByUID(cid)
	if c == nil {
		a.notFound(fn, luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	target := env.getCreatureByUID(targetUID)
	if target == nil {
		a.notFound(fn, luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	action(c, target)
	return pushBool(L, true)
}

func (a *luaAPI) getCreatureMaster(L *lua.LState) int {
	env := a.env(L)
	c := env.getCreatureByUID(newPopper(L).uid())
	if c == nil {
		a.notFound("luaGetCreatureMaster", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	if master := c.Master(); master != nil && !master.LoggingOut() {
		return pushNum(L, float64(env.addThing(creatureThing(master))))
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) getCreatureSummons(L *lua.LState) int {
	env := a.env(L)
	c := env.getCreatureByUID(newPopper(L).uid())
	if c == nil {
		a.notFound("luaGetCreatureSummons", luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	list := L.NewTable()
	for i, summon := range c.Summons() {
		list.RawSetInt(i+1, lua.LNumber(env.addThing(creatureThing(summon))))
	}
	L.Push(list)
	return 1
}

func (a *luaAPI) getMonsterTargetList(L *lua.LState) int {
	return a.monsterCreatureList(L, "luaGetMonsterTargetList", Creature.Targets)
}

func (a *luaAPI) getMonsterFriendList(L *lua.LState) int {
	return a.monsterCreatureList(L, "luaGetMonsterFriendList", Creature.Friends)
}

func (a *luaAPI) monsterCreatureList(L *lua.LState, fn string, creatures func(Creature) []Creature) int {
	env := a.env(L)
	c := env.getCreatureByUID(newPopper(L).uid())
	if c == nil || !c.IsMonster() {
		a.notFound(fn, luaErrCreatureNotFound)
		return pushBool(L, false)
	}
	list := L.NewTable()
	for _, other := range creatures(c) {
		if other != nil && !other.IsRemoved() && !other.LoggingOut() && other.Position().Z == c.Position().Z {
			list.Append(lua.LNumber(env.addThing(creatureThing(other))))
		}
	}
	L.Push(list)
	return 1
}
