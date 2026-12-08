// SPDX-License-Identifier: GPL-3.0-or-later

package script

import lua "github.com/yuin/gopher-lua"

// PlayerPartyHost exposes party queries and operations for the Lua API.
type PlayerPartyHost interface {
	PartyLeader(Player) Player
	PlayerJoinParty(pid, leaderID uint32)
	PlayerLeaveParty(pid uint32, forced bool)
}

// CastingPlayersHost lists active casts in ascending creature ID order.
type CastingPlayersHost interface {
	CastingPlayers() []Player
}

func (a *luaAPI) registerPartyCastAPI() {
	b := a.d.Binder
	if host := a.d.PlayerParty; host != nil {
		_ = b.Set("", "getPlayerParty", func(L *lua.LState) int {
			p := a.popPlayer(L, newPopper(L), "luaGetPlayerParty")
			if p == nil {
				return pushBool(L, false)
			}
			if leader := host.PartyLeader(p); leader != nil && !leader.LoggingOut() {
				uid := a.env(L).addThing(creatureThing(leader))
				return pushNum(L, float64(uid))
			}
			L.Push(lua.LNil)
			return 1
		})
		_ = b.Set("", "doPlayerJoinParty", func(L *lua.LState) int {
			args := newPopper(L)
			const fn = "luaDoPlayerJoinParty"
			leader := a.popPlayer(L, args, fn)
			if leader == nil {
				return pushBool(L, false)
			}
			p := a.popPlayer(L, args, fn)
			if p == nil {
				return pushBool(L, false)
			}
			host.PlayerJoinParty(p.ID(), leader.ID())
			return pushBool(L, true)
		})
		_ = b.Set("", "doPlayerLeaveParty", func(L *lua.LState) int {
			args := newPopper(L)
			forced := L.GetTop() > 1 && args.number() != 0
			p := a.popPlayer(L, args, "luaDoPlayerLeaveParty")
			if p == nil {
				return pushBool(L, false)
			}
			host.PlayerLeaveParty(p.ID(), forced)
			return pushBool(L, true)
		})
	}
	if host := a.d.CastingPlayers; host != nil {
		_ = b.Set("", "getCastsOnline", func(L *lua.LState) int {
			players := host.CastingPlayers()
			env := a.env(L)
			list := L.CreateTable(len(players), 0)
			for _, p := range players {
				if !p.LoggingOut() {
					list.Append(lua.LNumber(env.addThing(creatureThing(p))))
				}
			}
			L.Push(list)
			return 1
		})
	}
}
