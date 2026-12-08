// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func init() {
	registerTalkNative("guildJoin", nativeGuildJoin)
	registerTalkNative("guildCreate", nativeGuildCreate)
}

func nativeGuildJoin(g *Game, c *Creature, words, param string) bool {
	p := c.player
	if p == nil || !g.cfgBool(config.IngameGuildManagement) {
		return false
	}
	param = tools.TrimString(param)
	if p.guildID != 0 {
		p.SendCancel("You are already in a guild.")
		return true
	}
	guildID, ok := uint32(0), false
	if g.GuildRecords != nil {
		guildID, ok = g.GuildRecords.GetGuildIDByName(param)
	}
	if !ok {
		p.SendCancel("There's no guild with that name.")
		return true
	}
	if !p.isGuildInvited(guildID) {
		p.SendCancel("You are not invited to that guild.")
		return true
	}
	if !g.joinGuild(p, guildID) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return true
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, "You have joined the guild.")
	if ch := g.guildChatChannel(p); ch != nil {
		g.guildTalk(ch, p, enums.SPEAK_CHANNEL_RA, p.name+" has joined the guild.")
	}
	return true
}

func nativeGuildCreate(g *Game, c *Creature, words, param string) bool {
	p := c.player
	if p == nil || !g.cfgBool(config.IngameGuildManagement) {
		return false
	}
	if p.guildID != 0 {
		p.SendCancel("You are already in a guild.")
		return true
	}
	param = tools.TrimString(param)
	if !isValidName(param, true) {
		p.SendCancel("That guild name contains illegal characters, please choose another name.")
		return true
	}
	minLength, maxLength := uint32(g.cfgNum(config.MinGuildname)), uint32(g.cfgNum(config.MaxGuildname))
	if uint64(len(param)) < uint64(minLength) {
		p.SendCancel("That guild name is too short, please select a longer name.")
		return true
	}
	if uint64(len(param)) > uint64(maxLength) {
		p.SendCancel("That guild name is too long, please select a shorter name.")
		return true
	}
	if g.isReservedName(param) {
		p.SendCancel("That guild name is reserved, please choose another name.")
		return true
	}
	if g.GuildRecords != nil {
		if _, exists := g.GuildRecords.GetGuildIDByName(param); exists {
			p.SendCancel("There is already a guild with that name.")
			return true
		}
	}
	levelToFormGuild := uint32(g.cfgNum(config.LevelToFormGuild))
	if p.level < levelToFormGuild {
		p.SendCancel("You have to be at least Level " + strconv.FormatUint(uint64(levelToFormGuild), 10) + " to form a guild.")
		return true
	}
	premiumDays := g.cfgNum(config.GuildPremiumDays)
	if p.premiumDays < premiumDays && !g.cfgBool(config.FreePremium) {
		p.SendCancel("You need to have at least " + strconv.FormatInt(int64(premiumDays), 10) + " premium days to form a guild.")
		return true
	}
	if !g.createGuild(p, param) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return true
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, "You have formed guild \""+cstr(param)+"\"!")
	return true
}
