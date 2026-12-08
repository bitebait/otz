// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

// PlayerStateHost exposes player state needed by script queries.
type PlayerStateHost interface {
	// SetPlayerPzLocked sends new icons only when the lock changes.
	SetPlayerPzLocked(p Player, locked bool)
	PlayerTradeState(p Player) uint8
	PlayerModes(p Player) (chase world.ChaseMode, fight world.FightMode, secure world.SecureMode)
	PlayerPartner(p Player) uint32
}

// ExperienceStageListHost provides the configured experience stages to scripts.
type ExperienceStageListHost interface {
	ExperienceStageList() ([]world.ExperienceStageEntry, bool)
}

// CreaturePathHost supplies path queries for creatures.
type CreaturePathHost interface {
	CreaturePathTo(c Creature, to position.Position, maxSearchDist int32) ([]position.Direction, bool)
	IsSightClear(from, to position.Position, floorCheck bool) bool
}

// PlayerFollowHost supplies the player follow operation to scripts.
type PlayerFollowHost interface {
	PlayerFollowCreature(playerID, targetID uint32) bool
}

func registerPlayerStatePathAPI(a *luaAPI) {
	b := a.d.Binder
	if host := a.d.PlayerState; host != nil {
		_ = b.Set("", "doPlayerSetPzLocked", func(L *lua.LState) int {
			args := newPopper(L)
			locked := args.number() != 0
			p := a.popPlayer(L, args, "luaDoPlayerSetPzLocked")
			if p == nil {
				return pushBool(L, false)
			}
			if p.IsPzLocked() != locked {
				host.SetPlayerPzLocked(p, locked)
			}
			return pushBool(L, true)
		})
		_ = b.Set("", "getPlayerTradeState", func(L *lua.LState) int {
			const playerInfoTradeState = 38
			p := a.playerForInfo(L, playerInfoTradeState)
			if p == nil {
				return pushBool(L, false)
			}
			return pushNum(L, float64(host.PlayerTradeState(p)))
		})
		_ = b.Set("", "getPlayerModes", func(L *lua.LState) int {
			p := a.popPlayer(L, newPopper(L), "luaGetPlayerModes")
			if p == nil {
				return pushBool(L, false)
			}
			chase, fight, secure := host.PlayerModes(p)
			modes := L.NewTable()
			modes.RawSetString("chase", lua.LNumber(chase))
			modes.RawSetString("fight", lua.LNumber(fight))
			modes.RawSetString("secure", lua.LNumber(secure))
			L.Push(modes)
			return 1
		})
		_ = b.Set("", "getPlayerPartner", func(L *lua.LState) int {
			const playerInfoMarriage = 25
			p := a.playerForInfo(L, playerInfoMarriage)
			if p == nil {
				return pushBool(L, false)
			}
			return pushNum(L, float64(host.PlayerPartner(p)))
		})
	}
	if host := a.d.ExperienceStageList; host != nil {
		_ = b.Set("", "getExperienceStageList", func(L *lua.LState) int {
			entries, enabled := host.ExperienceStageList()
			if !enabled {
				return pushBool(L, false)
			}
			stages := L.CreateTable(len(entries), 0)
			for i, entry := range entries {
				stage := L.CreateTable(0, 2)
				stage.RawSetString("level", lua.LNumber(entry.Level))
				stage.RawSetString("multiplier", lua.LNumber(entry.Multiplier))
				stages.RawSetInt(i+1, stage)
			}
			L.Push(stages)
			return 1
		})
	}
	if host := a.d.CreaturePath; host != nil {
		_ = b.Set("", "getCreaturePathTo", func(L *lua.LState) int {
			args := newPopper(L)
			maxSearchDist := int32(args.number())
			to, _ := args.position()
			c := a.env(L).getCreatureByUID(args.uid())
			if c == nil {
				L.Push(lua.LNil)
				return 1
			}
			path, found := host.CreaturePathTo(c, to, maxSearchDist)
			if !found {
				return pushBool(L, false)
			}
			result := L.CreateTable(len(path), 0)
			for i, dir := range path {
				result.RawSetInt(i+1, lua.LNumber(dir))
			}
			L.Push(result)
			return 1
		})
		_ = b.Set("", "isSightClear", func(L *lua.LState) int {
			args := newPopper(L)
			floorCheck := args.number() != 0
			to, _ := args.position()
			from, _ := args.position()
			return pushBool(L, host.IsSightClear(from, to, floorCheck))
		})
	}
	if host := a.d.PlayerFollow; host != nil {
		_ = b.Set("", "doPlayerFollowCreature", func(L *lua.LState) int {
			const fn = "luaDoPlayerFollowCreature"
			args := newPopper(L)
			target := a.popCreature(L, args, fn)
			if target == nil {
				return pushBool(L, false)
			}
			p := a.popPlayer(L, args, fn)
			if p == nil {
				return pushBool(L, false)
			}
			return pushBool(L, host.PlayerFollowCreature(p.ID(), target.ID()))
		})
	}
}
