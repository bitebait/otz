// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func init() {
	registerTalkNative("banishmentInfo", nativeBanishmentInfo)
	registerTalkNative("diagnostics", nativeDiagnostics)
	registerNamedTalkNative("addSkill", nativeAddSkill)
	registerTalkNative("ghost", nativeGhost)
	registerTalkNative("software", nativeSoftware)
}

// Ban values use unsigned 32 bits even though atoi returns signed 32 bits.
func (g *Game) banValueFromName(text string, player bool) uint32 {
	value := uint32(tools.Atoi(text))
	if value != 0 || g.Accounts == nil || g.Directory == nil {
		return value
	}
	if player {
		if guid, _, ok := g.Directory.GetGUIDByName(text, true); ok {
			value = guid
		}
	} else if id, ok := g.Accounts.GetAccountID(text); ok {
		value = id
	}
	if value == 0 {
		value = g.offlineAccountIDByName(text)
	}
	return value
}

func nativeBanishmentInfo(g *Game, c *Creature, words, param string) bool {
	player := c.player
	if player == nil {
		return false
	}
	params := tools.ExplodeString(param, ",")
	what := "Account"
	params[0] = tools.TrimString(params[0])

	ban := persist.BanRecord{Type: persist.BanAccount}
	switch {
	case len(params) > 1:
		params[1] = tools.TrimString(params[1])
		if len(params[0]) > 0 && params[0][0] == 'p' {
			what = "Character"
			ban.Type = persist.BanPlayer
			ban.Param = uint32(persist.PlayerBanBanishment)
			ban.Value = g.banValueFromName(params[1], true)
		} else {
			ban.Value = g.banValueFromName(params[1], false)
		}
	default:
		ban.Value = g.banValueFromName(params[0], false)
	}
	if ban.Value == 0 {
		player.SendCancel("Invalid " + tools.ToLower(what) + " name or id.")
		return true
	}
	if g.Moderation == nil || g.Directory == nil {
		player.SendCancel("That player or account is not banished or deleted.")
		return true
	}
	data, ok := g.Moderation.GetBanData(ban)
	if !ok {
		player.SendCancel("That player or account is not banished or deleted.")
		return true
	}
	ban = data

	deletion := ban.Expires < 0 // A negative signed expiry marks a deletion.
	admin := "Automatic "
	if ban.AdminID == 0 {
		if deletion {
			admin += "deletion"
		} else {
			admin += "banishment"
		}
	} else if name, ok := g.Directory.GetNameByGUID(ban.AdminID, true); ok {
		admin = name
	}
	end := "Banishment will be lifted at:\n"
	if deletion {
		end = what + " won't be undeleted"
	}
	now := time.Unix(g.nowSeconds(), 0)
	// Added and expiry are Unix seconds with unsigned and signed 32-bit widths respectively.
	text := what + " has been "
	if deletion {
		text += "deleted"
	} else {
		text += "banished"
	}
	text += " at:\n" + tools.FormatDateEx(int64(ban.Added), tools.DefaultDateFormat, now) + " by: " + admin +
		",\nfor the following reason:\n" + tools.GetReason(int32(ban.Reason)) + ".\nThe action taken was:\n" +
		tools.GetAction(ban.Action, false) + ".\nThe comment given was:\n" + ban.Comment + ".\n" + end
	if deletion {
		text += "."
	} else {
		text += tools.FormatDateEx(int64(ban.Expires), tools.DefaultDateFormat, now)
	}
	text += "."
	player.SendFYIBox(text)
	return true
}

func nativeDiagnostics(g *Game, c *Creature, words, param string) bool {
	player := c.player
	if player == nil {
		return false
	}
	var npcs, monsters uint32
	if g.Status != nil {
		npcs, monsters = g.Status.NpcsOnline(), g.Status.MonstersOnline()
	}
	online := uint32(len(g.playerOrder))
	var sessions uint32
	for _, p := range g.playerOrder {
		if p.client != nil {
			sessions++
		}
	}
	send := func(s string) { player.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, s) }
	send("Server diagonostic:\n")
	send(fmt.Sprintf("World:\n--------------------\nPlayer: %d (%d)\nNpc: %d (%d)\nMonster: %d (%d)\n\n",
		online, online, npcs, npcs, monsters, monsters))
	send(fmt.Sprintf("Protocols:\n--------------------\nProtocolGame: %d\nProtocolLogin: 0\nProtocolManager: 0\nProtocolStatus: 0\n"+
		"ProtocolOld: 0\n\n", sessions))
	send(fmt.Sprintf("Connections:\n--------------------\nActive connections: %d\nTotal message pool: 0\nAuto message pool: 0\n"+
		"Queued message pool: 0\nFree message pool: 0\n", sessions))
	return true
}

var buildTime = func() time.Time {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.time" {
				if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
					return t.Local()
				}
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		if st, err := os.Stat(exe); err == nil {
			return st.ModTime()
		}
	}
	return time.Time{}
}

func nativeSoftware(g *Game, c *Creature, words, param string) bool {
	player := c.player
	if player == nil {
		return false
	}
	player.SendTextMessage(enums.MSG_INFO_DESCR, enums.SoftwareName+", version "+enums.Version()+"\n")
	player.SendTextMessage(enums.MSG_INFO_DESCR, "Compiled at: "+buildTime().Format("Jan _2 2006, 15:04:05")+".\n")
	player.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, "Libraries:\n--------------------\nPlatform: "+runtime.GOOS+"/"+runtime.GOARCH+
		"\nCompiler: "+runtime.Version()+"\nBoost: 0\nASIO: 0\nXML: 1.0\nLua: Lua 5.1\n")
	return true
}

func nativeAddSkill(g *Game, c *Creature, words, param string, source tools.NameSource) bool {
	player := c.player
	if player == nil {
		return false
	}
	params := tools.ExplodeString(param, ",")
	if len(params) < 2 {
		player.SendTextMessage(enums.MSG_STATUS_SMALL, "Command requires at least 2 parameters.")
		return true
	}
	amount := uint64(1)
	if len(params) > 2 {
		amount = uint64(min(math.MaxUint32, max(1, tools.Atoll(tools.TrimString(params[2])))))
	}
	name, skill := tools.TrimString(params[0]), tools.TrimString(params[1])

	target, ret := g.PlayerByNameWildcardFrom(name, source)
	if ret != enums.RET_NOERROR {
		player.SendCancelMessage(ret)
		return true
	}
	var first byte
	if skill != "" {
		first = skill[0]
	}
	switch {
	case first == 'l' || first == 'e':
		level := uint32(min(maxExperienceLevel, uint64(target.level)+amount))
		if want := expForLevel(level); want > target.experience {
			target.addExperience(want - target.experience)
		}
	case first == 'm':
		target.setMagicLevel(min(math.MaxUint32, uint64(target.magLevel)+amount))
	default:
		id := tools.GetSkillID(skill)
		if int(id) < len(target.skills) {
			target.setSkillLevel(id, uint32(min(math.MaxUint32, uint64(target.skills[id][SKILL_LEVEL])+amount)))
		}
	}
	return true
}

const gamemasterInvisible = 0

const gamemasterTeleport = 2

func nativeGhost(g *Game, c *Creature, words, param string) bool {
	player := c.player
	if player == nil {
		return false
	}
	if player.HasFlag(enums.PlayerFlag_CannotBeSeen) {
		player.SendTextMessage(enums.MSG_INFO_DESCR, "Command disabled for players with special, invisibility flag.")
		return true
	}
	list := g.spectators(player.Position())
	pos := player.Position()

	if cond := player.getCondition(conditionGamemaster, enums.CONDITIONID_DEFAULT, gamemasterInvisible); cond != nil {
		player.SendTextMessage(enums.MSG_INFO_DESCR, "You are visible again.")
		player.SendMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
		g.writePlayerPresence(player, true)
		for _, o := range g.OnlinePlayers() {
			if !o.CanSeeCreature(&player.Creature) {
				o.notifyLogIn(player)
			}
		}
		for _, s := range list {
			if sp := s.player; sp != nil && !sp.CanSeeCreature(&player.Creature) {
				sp.SendMagicEffect(pos, uint8(enums.MAGIC_EFFECT_TELEPORT))
			}
		}
		player.removeConditionInstance(cond)
		g.internalCreatureChangeVisible(&player.Creature, visibleGhostAppear)
		return true
	}
	if _, ok := player.addCondition(ConditionSpec{Type: conditionGamemaster, ID: enums.CONDITIONID_DEFAULT, Ticks: -1, SubID: gamemasterInvisible}); ok {
		g.internalCreatureChangeVisible(&player.Creature, visibleGhostDisappear)
		for _, s := range list {
			if sp := s.player; sp != nil && !sp.CanSeeCreature(&player.Creature) {
				sp.SendMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
			}
		}
		for _, o := range g.OnlinePlayers() {
			if !o.CanSeeCreature(&player.Creature) {
				o.notifyLogOut(player)
			}
		}
		g.writePlayerPresence(player, false)
		if player.trade.partner != nil {
			g.closeTrade(player)
		}
		player.clearParty()
		player.SendTextMessage(enums.MSG_INFO_DESCR, "You are now invisible.")
		player.SendMagicEffect(pos, uint8(enums.MAGIC_EFFECT_YALAHARIGHOST))
	}
	return true
}
