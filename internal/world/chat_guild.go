// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func (g *Game) guildChatChannel(p *Player) *chatChannel { return g.chatGetChannel(p, channelGuildID) }

func (g *Game) guildTalk(ch *chatChannel, p *Player, t enums.SpeakClasses, text string) bool {
	return ch != nil && ch.talk(g, p, t, text)
}

func (g *Game) guildTalkNick(ch *chatChannel, nick string, t enums.SpeakClasses, text string) bool {
	return ch != nil && ch.talkNick(nick, t, text)
}

func (p *Player) closeGuildChannel() { p.sendClosePrivate(channelGuildID) }

func cstr(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

func substr(s string, pos, n int) string {
	if pos > len(s) {
		return ""
	}
	end := len(s)
	if n >= 0 && pos+n < end {
		end = pos + n
	}
	return s[pos:end]
}

func (g *Game) guildWildcard(s string) (*Player, enums.ReturnValue) {
	if s == "" {
		return nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
	}
	if last := s[len(s)-1]; last != '~' && last != '*' {
		p := g.PlayerByName(s)
		if p == nil {
			return nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
		}
		return p, enums.RET_NOERROR
	}
	prefix := tools.AsLowerCaseString(s[:len(s)-1])
	var found *Player
	for _, o := range g.OnlinePlayers() {
		if o.IsRemoved() || !strings.HasPrefix(tools.AsLowerCaseString(o.name), prefix) {
			continue
		}
		if found != nil {
			return nil, enums.RET_NAMEISTOOAMBIGUOUS
		}
		found = o
	}
	if found == nil {
		return nil, enums.RET_PLAYERWITHTHISNAMEISNOTONLINE
	}
	return found, enums.RET_NOERROR
}

func (g *Game) offlineGuid(name string) (guid uint32, canonical string, ok bool) {
	if g.Directory == nil {
		return 0, name, false
	}
	canon, ok := g.Directory.PlayerExistsByName(name, false, true)
	if !ok {
		return 0, name, false
	}
	if guid, c, found := g.Directory.GetGUIDByName(canon, false); found {
		return guid, c, true
	}
	return 0, canon, true
}

func (g *Game) guildChannelCommand(p *Player, ch *chatChannel, text string) bool {
	if p.guildID == 0 {
		p.SendCancel("You are not in a guild.")
		return true
	}
	if g.GuildRecords == nil || !g.GuildRecords.GuildExists(p.guildID) {
		p.SendCancel("It seems like your guild does not exist anymore.")
		return true
	}
	talkW := func(msg string) { g.guildTalk(ch, p, enums.SPEAK_CHANNEL_W, msg) }
	switch {
	case substr(text, 1, -1) == "disband":
		if p.guildLevel == enums.GUILDLEVEL_LEADER {
			if !g.disbandGuild(p.guildID) {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				return true
			}
			talkW("The guild has been disbanded.")
		} else {
			p.SendCancel("You are not the leader of your guild.")
		}
	case substr(text, 1, 6) == "invite":
		g.guildInvite(p, text, talkW)
	case substr(text, 1, 5) == "leave":
		if p.guildLevel < enums.GUILDLEVEL_LEADER {
			if !p.hasEnemy() {
				talkW(p.name + " has left the guild.")
				p.leaveGuild()
			} else {
				p.SendCancel("Your guild is currently at war, you cannot leave it right now.")
			}
		} else {
			p.SendCancel("You cannot leave your guild because you are the leader of it, you have to pass the leadership to another member of your guild or disband the guild.")
		}
	case substr(text, 1, 6) == "revoke":
		g.guildRevoke(p, text, talkW)
	case substr(text, 1, 7) == "promote" || substr(text, 1, 6) == "demote" || substr(text, 1, 14) == "passleadership" || substr(text, 1, 4) == "kick":
		g.guildRankCommand(p, text, talkW)
	case substr(text, 1, 4) == "nick" && len(text) > 5:
		g.guildNickCommand(p, text, talkW)
	case substr(text, 1, 11) == "setrankname" && len(text) > 12:
		g.guildSetRankName(p, text, talkW)
	case substr(text, 1, 7) == "setmotd":
		g.guildSetMotd(p, text, talkW)
	case substr(text, 1, 9) == "cleanmotd":
		if p.guildLevel == enums.GUILDLEVEL_LEADER {
			if !g.GuildRecords.SetMotd(p.guildID, "") {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				return true
			}
			talkW(p.name + " has cleaned the Message of the Day.")
		} else {
			p.SendCancel("Only the leader of your guild can clean the guild motd.")
		}
	case substr(text, 1, 8) == "commands":
		if p.client != nil {
			p.SendToChannel(&p.Creature, enums.SPEAK_CHANNEL_W, "Guild commands with parameters: disband, invite[name], leave, kick[name], revoke[name], demote[name], promote[name], passleadership[name], nick[name, nick], setrankname[oldName, newName], setmotd[text] and cleanmotd.", channelGuildID, 0)
		}
	default:
		return false
	}
	return true
}

func (g *Game) guildInvite(p *Player, text string, talkW func(string)) {
	if p.guildLevel <= enums.GUILDLEVEL_MEMBER {
		p.SendCancel("You don't have rights to invite players to your guild.")
		return
	}
	if len(text) <= 7 {
		p.SendCancel("Invalid guildcommand parameters.")
		return
	}
	param := tools.TrimString(substr(text, 8, -1))
	if other, rv := g.guildWildcard(param); rv == enums.RET_NOERROR {
		switch {
		case other.guildID != 0:
			p.SendCancel("A player with that name is already in a guild.")
		case other.isGuildInvited(p.guildID):
			p.SendCancel("A player with that name has already been invited to your guild.")
		default:
			if p.inviteBlocked() {
				return
			}
			other.SendTextMessage(enums.MSG_INFO_DESCR, p.name+" has invited you to join the guild, "+p.guild.name+". You may join this guild by writing: !joinguild "+p.guild.name)
			talkW(p.name + " has invited " + other.name + " to the guild.")
			other.guild.invites = append(other.guild.invites, p.guildID)
			p.markInvite()
		}
		return
	}
	guid, name, ok := g.offlineGuid(param)
	if !ok {
		p.SendCancel("A player with that name does not exist.")
		return
	}
	switch {
	case g.GuildRecords.HasGuild(guid):
		p.SendCancel("A player with that name is already in a guild.")
	case g.GuildRecords.IsInvited(p.guildID, guid):
		p.SendCancel("A player with that name has already been invited to your guild.")
	case !g.GuildRecords.GuildExists(p.guildID):
		p.SendCancel("Your guild does not exist anymore.")
	default:
		if p.inviteBlocked() {
			return
		}
		if !g.GuildRecords.InvitePlayer(p.guildID, guid) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return
		}
		p.markInvite()
		talkW(p.name + " has invited " + cstr(name) + " to the guild.")
	}
}

func (g *Game) guildRevoke(p *Player, text string, talkW func(string)) {
	if p.guildLevel <= enums.GUILDLEVEL_MEMBER {
		p.SendCancel("You don't have rights to revoke an invite of someone in your guild.")
		return
	}
	if len(text) <= 7 {
		p.SendCancel("Invalid guildcommand parameters.")
		return
	}
	param := tools.TrimString(substr(text, 8, -1))
	if other, rv := g.guildWildcard(param); rv == enums.RET_NOERROR {
		if other.guildID != 0 {
			p.SendCancel("A player with that name is already in a guild.")
			return
		}
		i := indexOfU32(other.guild.invites, p.guildID)
		if i < 0 {
			p.SendCancel("A player with that name is not invited to your guild.")
			return
		}
		pron := "her"
		if p.Sex(false) != 0 {
			pron = "his"
		}
		other.SendTextMessage(enums.MSG_INFO_DESCR, p.name+" has revoked your invite to "+pron+" guild.")
		talkW(p.name + " has revoked the guildinvite of " + other.name + ".")
		other.guild.invites = append(other.guild.invites[:i], other.guild.invites[i+1:]...)
		return
	}
	guid, name, ok := g.offlineGuid(param)
	if !ok {
		p.SendCancel("A player with that name does not exist.")
		return
	}
	if !g.GuildRecords.IsInvited(p.guildID, guid) {
		p.SendCancel("A player with that name is not invited to your guild.")
		return
	}
	if !g.GuildRecords.GuildExists(p.guildID) {
		p.SendCancel("It seems like your guild does not exist anymore.")
		return
	}
	if !g.GuildRecords.RevokeInvite(p.guildID, guid) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	talkW(p.name + " has revoked the guildinvite of " + cstr(name) + ".")
}

func indexOfU32(l []uint32, v uint32) int {
	for i, x := range l {
		if x == v {
			return i
		}
	}
	return -1
}

func (g *Game) guildRankCommand(p *Player, text string, talkW func(string)) {
	if p.guildLevel != enums.GUILDLEVEL_LEADER {
		p.SendCancel("You are not the leader of your guild.")
		return
	}
	var action byte
	if len(text) > 2 {
		action = text[2]
	}
	length := 6
	switch action {
	case 'r':
		length = 9
	case 'e':
		length = 7
	case 'a':
		length = 16
	}
	if len(text) < length {
		p.SendCancel("Invalid guildcommand parameters.")
		return
	}
	param := tools.TrimString(substr(text, length, -1))
	levelToFormGuild := uint32(g.cfgNum(config.LevelToFormGuild))
	if other, rv := g.guildWildcard(param); rv == enums.RET_NOERROR {
		g.guildRankOnline(p, other, action, levelToFormGuild, talkW)
		return
	}
	guid, name, ok := g.offlineGuid(param)
	if !ok {
		p.SendCancel("A player with that name does not exist.")
		return
	}
	if !g.GuildRecords.HasGuild(guid) {
		p.SendCancel("A player with that name is not in a guild.")
		return
	}
	if p.guildID != g.GuildRecords.GetGuildIDByGUID(guid) {
		return
	}
	switch action {
	case 'r':
		if g.GuildRecords.GetGuildLevel(guid) != enums.GUILDLEVEL_MEMBER {
			p.SendCancel("You can only promote Members to Vice-Leaders.")
		} else if !g.Directory.IsPremium(guid) {
			p.SendCancel("A player with that name does not have a premium account.")
		} else if !g.GuildRecords.SetGuildLevel(guid, enums.GUILDLEVEL_VICE) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		} else {
			talkW(p.name + " has promoted " + cstr(name) + " to " + g.GuildRecords.GetRank(guid) + ".")
		}
	case 'e':
		if g.GuildRecords.GetGuildLevel(guid) != enums.GUILDLEVEL_VICE {
			p.SendCancel("You can only demote Vice-Leaders to Members.")
		} else if !g.GuildRecords.SetGuildLevel(guid, enums.GUILDLEVEL_MEMBER) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		} else {
			talkW(p.name + " has demoted " + cstr(name) + " to " + g.GuildRecords.GetRank(guid) + ".")
		}
	case 'a':
		if g.GuildRecords.GetGuildLevel(guid) != enums.GUILDLEVEL_VICE {
			p.SendCancel("A player with that name is not a Vice-Leader.")
		} else if g.Directory.GetLevel(guid) < levelToFormGuild {
			p.SendCancel("The new guild leader has to be at least Level " + strconv.FormatInt(int64(int32(levelToFormGuild)), 10) + ".")
		} else if !g.guildPassLeadership(p, nil, guid) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		} else {
			talkW(p.name + " has passed the guild leadership to " + cstr(name) + ".")
		}
	default:
		if !g.GuildRecords.ResetGuildInformation(guid) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return
		}
		talkW(cstr(name) + " has been kicked from the guild by " + p.name + ".")
	}
}

func (g *Game) guildPassLeadership(p, other *Player, guid uint32) bool {
	viceRank, viceName, ok := g.GuildRecords.GetRankEx(0, p.guildID, enums.GUILDLEVEL_VICE)
	if !ok {
		return false
	}
	var leaderRank uint32
	var leaderName string
	if other != nil {
		leaderRank, leaderName, ok = g.GuildRecords.GetRankEx(0, p.guildID, enums.GUILDLEVEL_LEADER)
		if !ok {
			return false
		}
	} else if !g.GuildRecords.SetGuildLevel(guid, enums.GUILDLEVEL_LEADER) {
		return false
	}
	if !g.GuildRecords.UpdateOwnerID(p.guildID, guid) {
		if other == nil && !g.GuildRecords.SetGuildLevel(guid, enums.GUILDLEVEL_VICE) {
			g.warn("Failed to restore the guild rank after a leadership transfer failed.")
		}
		return false
	}
	p.guildLevel, p.rankID, p.guild.rankName = enums.GUILDLEVEL_VICE, viceRank, viceName
	if other != nil {
		other.guildLevel, other.rankID, other.guild.rankName = enums.GUILDLEVEL_LEADER, leaderRank, leaderName
	}
	return true
}

func (g *Game) guildRankOnline(p, o *Player, action byte, levelToFormGuild uint32, talkW func(string)) {
	switch {
	case o.guildID == 0:
		p.SendCancel("A player with that name is not in a guild.")
		return
	case g.GuildRecords == nil || !g.GuildRecords.GuildExists(o.guildID):
		p.SendCancel("Could not find the guild of a player with that name.")
		return
	case p.guildID != o.guildID:
		p.SendCancel("You are not in the same guild as a player with that name.")
		return
	}
	switch action {
	case 'r':
		if o.guildLevel != enums.GUILDLEVEL_MEMBER {
			p.SendCancel("You can only promote Members to Vice-Leaders.")
		} else if !o.IsPremium() {
			p.SendCancel("A player with that name does not have a premium account.")
		} else if !o.setGuildLevel(enums.GUILDLEVEL_VICE, 0) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		} else {
			talkW(p.name + " has promoted " + o.name + " to " + o.guild.rankName + ".")
		}
	case 'e':
		if o.guildLevel != enums.GUILDLEVEL_VICE {
			p.SendCancel("You can only demote Vice-Leaders to Members.")
		} else if !o.setGuildLevel(enums.GUILDLEVEL_MEMBER, 0) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		} else {
			talkW(p.name + " has demoted " + o.name + " to " + o.guild.rankName + ".")
		}
	case 'a':
		if o.guildLevel != enums.GUILDLEVEL_VICE {
			p.SendCancel("A player with that name is not a Vice-Leader.")
		} else if o.level < levelToFormGuild {
			p.SendCancel("The new guild leader has to be at least Level " + strconv.FormatInt(int64(int32(levelToFormGuild)), 10) + ".")
		} else if !g.guildPassLeadership(p, o, o.guid) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		} else {
			talkW(p.name + " has passed the guild leadership to " + o.name + ".")
		}
	default:
		if p.guildLevel <= o.guildLevel {
			p.SendCancel("You may only kick players with a guild rank below your.")
		} else if p.hasEnemy() {
			p.SendCancel("Your guild is currently at war, you cannot kick right now.")
		} else {
			talkW(o.name + " has been kicked from the guild by " + p.name + ".")
			o.leaveGuild()
		}
	}
}

func validGuildText(s, tooShort, tooLong, invalid string) string {
	switch {
	case len(s) <= 2:
		return tooShort
	case len(s) >= 21:
		return tooLong
	case !isValidName(s, false):
		return invalid
	}
	return ""
}

func (g *Game) guildNickCommand(p *Player, text string, talkW func(string)) {
	params := tools.ExplodeString(substr(text, 6, -1), ",")
	if len(params) < 2 {
		p.SendCancel("Invalid guildcommand parameters.")
		return
	}
	param1, param2 := tools.TrimString(params[0]), tools.TrimString(params[1])
	const (
		short   = "That guildnick is too short, please select a longer one."
		long    = "That guildnick is too long, please select a shorter one."
		invalid = "That guildnick is not valid."
	)
	if o, rv := g.guildWildcard(param1); rv == enums.RET_NOERROR {
		if o.guildID == 0 {
			p.SendCancel("A player with that name is not in a guild.")
			return
		}
		if msg := validGuildText(param2, short, long, invalid); msg != "" {
			p.SendCancel(msg)
			return
		}
		switch {
		case !g.GuildRecords.GuildExists(o.guildID):
			p.SendCancel("A player with that name's guild could not be found.")
		case p.guildID != o.guildID:
			p.SendCancel("A player with that name is not in your guild.")
		case o.guildLevel < p.guildLevel || (p == o && p.guildLevel > enums.GUILDLEVEL_MEMBER):
			o.guild.nick = param2
			if p != o {
				talkW(p.name + " has set the guildnick of " + o.name + " to \"" + cstr(param2) + "\".")
			} else {
				pron := "her"
				if p.Sex(false) != 0 {
					pron = "his"
				}
				talkW(p.name + " has set " + pron + " guildnick to \"" + cstr(param2) + "\".")
			}
		default:
			p.SendCancel("You may only change the guild nick of players that have a lower rank than you.")
		}
		return
	}
	guid, name, ok := g.offlineGuid(param1)
	if !ok {
		p.SendCancel("A player with that name does not exist.")
		return
	}
	if !g.GuildRecords.HasGuild(guid) {
		p.SendCancel("A player with that name is not in any guild.")
		return
	}
	if msg := validGuildText(param2, short, long, invalid); msg != "" {
		p.SendCancel(msg)
		return
	}
	guildID := g.GuildRecords.GetGuildIDByGUID(guid)
	switch {
	case guildID == 0 || !g.GuildRecords.GuildExists(guildID):
		p.SendCancel("A player with that name's guild could not be found.")
	case p.guildID != guildID:
		p.SendCancel("A player with that name is not in your guild.")
	case g.GuildRecords.GetGuildLevel(guid) < p.guildLevel:
		if !g.GuildRecords.SetGuildNick(guid, param2) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return
		}
		talkW(p.name + " has set the guildnick of " + cstr(name) + " to \"" + cstr(param2) + "\".")
	default:
		p.SendCancel("You may only change the guild nick of players that have a lower rank than you.")
	}
}

func (g *Game) guildSetRankName(p *Player, text string, talkW func(string)) {
	params := tools.ExplodeString(substr(text, 13, -1), ",")
	if len(params) < 2 {
		p.SendCancel("Invalid guildcommand parameters")
		return
	}
	param1, param2 := tools.TrimString(params[0]), tools.TrimString(params[1])
	if p.guildLevel != enums.GUILDLEVEL_LEADER {
		p.SendCancel("You are not the leader of your guild.")
		return
	}
	if msg := validGuildText(param2, "The new rankname is too short.", "The new rankname is too long.", "The new guildrank contains invalid characters."); msg != "" {
		p.SendCancel(msg)
		return
	}
	switch {
	case g.GuildRecords.GetRankIDByName(p.guildID, param1) == 0:
		p.SendCancel("There is no such rankname in your guild.")
	case g.GuildRecords.GetRankIDByName(p.guildID, param2) != 0:
		p.SendCancel("There is already a rank in your guild with that name.")
	default:
		if !g.changeRank(p.guildID, param1, param2) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return
		}
		talkW(p.name + " has renamed the guildrank: \"" + cstr(param1) + "\", to: \"" + cstr(param2) + "\".")
	}
}

func (g *Game) guildSetMotd(p *Player, text string, talkW func(string)) {
	if p.guildLevel != enums.GUILDLEVEL_LEADER {
		p.SendCancel("Only the leader of your guild can set the guild motd.")
		return
	}
	if len(text) <= 8 {
		p.SendCancel("Invalid guildcommand parameters.")
		return
	}
	param := tools.TrimString(substr(text, 9, -1))
	switch {
	case len(param) <= 2:
		p.SendCancel("That motd is too short.")
	case len(param) >= 225:
		p.SendCancel("That motd is too long.")
	default:
		if !g.GuildRecords.SetMotd(p.guildID, param) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return
		}
		talkW(p.name + " has set the Message of the Day to: " + cstr(param))
	}
}

func isValidName(text string, forceUpper bool) bool {
	isLower := func(c byte) bool { return c >= 97 && c <= 122 }
	isUpper := func(c byte) bool { return c >= 65 && c <= 90 }
	at := func(i int) byte {
		if i < len(text) {
			return text[i]
		}
		return 0
	}
	n := len(text)
	lenBeforeSpace, lenBeforeQuote, lenBeforeDash, repeated := 1, 1, 1, 0
	lastChar := byte(32)
	if forceUpper {
		if !isUpper(at(0)) {
			return false
		}
	} else if !isLower(at(0)) && !isUpper(at(0)) {
		return false
	}
	for size := 1; size < n; size++ {
		c := text[size]
		if c != 32 {
			lenBeforeSpace++
			if c != 39 {
				lenBeforeQuote++
			} else {
				if lenBeforeQuote <= 1 || size == n-1 || at(size+1) == 32 {
					return false
				}
				lenBeforeQuote = 0
			}
			if c != 45 {
				lenBeforeDash++
			} else {
				if lenBeforeDash <= 1 || size == n-1 || at(size+1) == 32 {
					return false
				}
				lenBeforeDash = 0
			}
			if c == lastChar {
				repeated++
				if repeated > 2 {
					return false
				}
			} else {
				repeated = 0
			}
			lastChar = c
		} else {
			if lenBeforeSpace <= 1 || size == n-1 || at(size+1) == 32 {
				return false
			}
			lenBeforeSpace, lenBeforeQuote, lenBeforeDash = 0, 0, 0
		}
		if !(isLower(c) || c == 32 || c == 39 || c == 45 || (isUpper(c) && text[size-1] == 32)) {
			return false
		}
	}
	return true
}
