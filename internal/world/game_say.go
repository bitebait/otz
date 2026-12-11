// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

const channelDefault uint16 = 0xFFFE

const advertisingBlocked = "You can't send this message, advertising is blocked."

var forbiddenWords = [...]string{"servegame", "no-ip", ".net", ".com", ".org", "biz", ".br", "sytes", ".info"}

func hasForbiddenWords(text string) bool {
	low := tools.AsLowerCaseString(text)
	b := make([]byte, 0, len(low))
	for i := 0; i < len(low); i++ {
		c := low[i]
		if c == '-' || c == '.' || (c >= 'a' && c <= 'z') {
			b = append(b, c)
		}
	}
	t := string(b)
	for _, w := range forbiddenWords {
		if idx := indexOf(t, w); idx > 0 || t == w {
			return true
		}
	}
	return false
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// PlayerSay handles a speech request from the player.
func (g *Game) PlayerSay(playerID uint32, channelID uint16, t enums.SpeakClasses, receiver, text string) {
	g.PlayerSayFrom(playerID, channelID, t, receiver, text, tools.NameSourceInternal)
}

// PlayerSayFrom carries the client encoding into recipient and talk-action lookups.
func (g *Game) PlayerSayFrom(playerID uint32, channelID uint16, t enums.SpeakClasses, receiver, text string, source tools.NameSource) {
	p := g.livePlayer(playerID)
	if p == nil {
		return
	}
	muted, mute := p.isMuted(channelID, t)
	if muted > 0 && mute {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "You are still muted for "+strconv.FormatUint(uint64(muted), 10)+" seconds.")
		return
	}
	var blocked bool
	if g.cfg().WorldShield().AntiAdvertisingNormalize {
		blocked = config.MatchesAdvertising(text, forbiddenWords[:], true)
	} else {
		blocked = hasForbiddenWords(text)
	}
	if blocked {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "You can't send this message, forbidden words.")
		return
	}
	if p.IsAccountManager() {
		if mute {
			p.removeMessageBuffer()
		}
		g.internalCreatureSay(&p.Creature, enums.SPEAK_SAY, text, false)
		return
	}
	ch := channelID
	if t == enums.SPEAK_SAY {
		ch = channelDefault
	}
	if g.Scripts != nil {
		talkHandled := false
		if scripts, ok := g.Scripts.(TalkActionSourceScripts); ok {
			talkHandled = scripts.OnTalkActionFrom(p, ch, text, false, source)
		} else {
			talkHandled = g.Scripts.OnTalkAction(p, ch, text, false)
		}
		if talkHandled {
			return
		}
	}
	ret := enums.RET_NOERROR
	if muted == 0 && g.Scripts != nil {
		ret = g.Scripts.OnSpellSay(p, text)
		if ret == enums.RET_NOERROR || (ret == enums.RET_NEEDEXCHANGE && !g.cfgBool(config.BufferSpellFailure)) {
			return
		}
	}
	if mute {
		p.removeMessageBuffer()
	}
	if ret == enums.RET_NEEDEXCHANGE {
		return
	}
	chat := g.cfg().ChatCast()
	switch t {
	case enums.SPEAK_SAY:
		if chat.BlocksSpeech(text) {
			p.replyToBlockedSpeech(chat.ShadowMute, text)
			return
		}
		g.internalCreatureSay(&p.Creature, enums.SPEAK_SAY, text, false)
	case enums.SPEAK_WHISPER:
		if chat.BlocksSpeech(text) {
			p.replyToBlockedSpeech(chat.ShadowMute, text)
			return
		}
		g.playerWhisper(p, text)
	case enums.SPEAK_YELL:
		g.playerYell(p, text)
	case enums.SPEAK_PRIVATE, enums.SPEAK_PRIVATE_RED, enums.SPEAK_RVR_ANSWER:
		to, _ := g.resolveOnlineName(receiver, source, nil)
		if chat.BlocksSpeech(text) {
			if to != nil && !to.IsRemoved() && (!to.HasCondition(conditionGamemaster, 1) || p.HasFlag(enums.PlayerFlag_CannotBeMuted)) {
				if p.CanSeeCreature(&to.Creature) {
					p.replyToBlockedSpeech(chat.ShadowMute, text)
				} else if p.client != nil {
					p.client.SendTextMessage(enums.MSG_STATUS_SMALL, "A player with this name is not online.")
				}
				return
			}
		}
		g.playerSpeakTo(p, t, to, text)
	case enums.SPEAK_CHANNEL_O, enums.SPEAK_CHANNEL_Y, enums.SPEAK_CHANNEL_RN, enums.SPEAK_CHANNEL_RA, enums.SPEAK_CHANNEL_W:
		guildCommand := channelID == channelGuildID && len(text) != 0 && (text[0] == '!' || text[0] == '/') && g.cfgBool(config.IngameGuildManagement)
		if !guildCommand && chat.BlocksSpeech(text) {
			if c := g.chatGetChannel(p, channelID); c == nil || c.canTalk(p) {
				p.replyToBlockedSpeech(chat.ShadowMute, text)
			}
			return
		}
		channelType := g.channelSpeakClass(p, t, channelID, false)
		if !g.chatTalkToChannel(p, channelType, text, channelID) {
			g.PlayerSayFrom(playerID, 0, enums.SPEAK_SAY, receiver, text, source)
		}
	case enums.SPEAK_PRIVATE_PN:
		var spectators []*Creature
		g.getSpectators(&spectators, p.Position(), false, false, 0, 0, 0, 0)
		for _, c := range spectators {
			if c.npc != nil {
				g.npcHear(c.npc, &p.Creature, t, text, p.Position())
			}
		}
	case enums.SPEAK_BROADCAST:
		g.playerBroadcastMessage(p, enums.SPEAK_BROADCAST, text)
	case enums.SPEAK_RVR_CHANNEL:
		g.playerReportRuleViolation(p, text)
	case enums.SPEAK_RVR_CONTINUE:
		g.playerContinueReport(p, text)
	}
}

func (p *Player) replyToBlockedSpeech(shadowMute bool, text string) {
	// Player output helpers also send to the broadcaster's viewers.
	if p.client == nil {
		return
	}
	if shadowMute {
		p.client.SendCreatureSay(&p.Creature, enums.SPEAK_PRIVATE, text, nil)
	} else {
		p.client.SendTextMessage(enums.MSG_STATUS_SMALL, advertisingBlocked)
	}
}

func (g *Game) playerWhisper(p *Player, text string) {
	var list []*Creature
	g.getSpectators(&list, p.Position(), false, false, maxClientViewportX, maxClientViewportX, maxClientViewportY, maxClientViewportY)
	for _, s := range list {
		if sp := s.player; sp != nil {
			sp.sendCreatureSay(&p.Creature, enums.SPEAK_WHISPER, text, nil)
		}
	}
	for _, s := range list {
		if s.npc != nil {
			g.npcHear(s.npc, &p.Creature, enums.SPEAK_WHISPER, text, p.Position())
		}
	}
}

func (g *Game) playerYell(p *Player, text string) {
	if p.level <= 1 && !p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "You may not yell as long as you are on level 1.")
		return
	}
	if p.HasCondition(conditionMuted, 1) {
		p.SendCancelMessage(enums.RET_YOUAREEXHAUSTED)
		return
	}
	if chat := g.cfg().ChatCast(); chat.BlocksSpeech(text) {
		p.replyToBlockedSpeech(chat.ShadowMute, text)
		return
	}
	if !p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		p.addCondition(ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: 30000, SubID: 1})
	}
	g.internalCreatureSay(&p.Creature, enums.SPEAK_YELL, tools.AsUpperCaseString(text), false)
}

func (g *Game) internalCreatureSay(c *Creature, t enums.SpeakClasses, text string, ghostMode bool) bool {
	return g.creatureSayAt(c, t, text, ghostMode, nil)
}

func (g *Game) creatureSayAt(c *Creature, t enums.SpeakClasses, text string, ghostMode bool, pos *position.Position) bool {
	return g.creatureSayTo(c, t, text, ghostMode, nil, pos)
}

func (g *Game) creatureSayTo(c *Creature, t enums.SpeakClasses, text string, ghostMode bool, spectators []*Creature, pos *position.Position) bool {
	if p := c.player; p != nil && p.IsAccountManager() {
		p.manageAccount(text)
		return true
	}
	dest := c.Position()
	if pos != nil {
		dest = *pos
	}
	list := spectators
	if len(list) == 0 {
		list = nil
		if t != enums.SPEAK_YELL && t != enums.SPEAK_MONSTER_YELL {
			g.getSpectators(&list, dest, false, false, maxClientViewportX, maxClientViewportX, maxClientViewportY, maxClientViewportY)
		} else {
			g.getSpectators(&list, dest, false, true, 18, 18, 14, 14)
		}
	}
	for _, s := range list {
		sp := s.player
		if sp == nil {
			continue
		}
		if !ghostMode || sp.CanSeeCreature(c) {
			d := dest
			sp.sendCreatureSay(c, t, text, &d)
		}
	}
	for _, s := range list {
		if s.npc != nil {
			g.npcHear(s.npc, c, t, text, dest)
		}
	}
	return true
}

// SayAt sends creature speech originating at the supplied position.
func (g *Game) SayAt(cid uint32, class enums.SpeakClasses, text string, ghost bool, targetID uint32, pos *position.Position) bool {
	g.assertOnQueue("SayAt")
	c := g.CreatureByID(cid)
	if c == nil {
		return false
	}
	var list []*Creature
	if targetID != 0 {
		t := g.CreatureByID(targetID)
		if t == nil {
			return false
		}
		list = []*Creature{t}
	}
	return g.creatureSayTo(c, class, text, ghost, list, pos)
}

// CreatureSay sends speech from a creature's current position.
func (g *Game) CreatureSay(c *Creature, t enums.SpeakClasses, text string, ghost bool) bool {
	return g.internalCreatureSay(c, t, text, ghost)
}

func (g *Game) addMagicEffect(pos position.Position, effect uint8) {
	if g.staging() {
		g.deferFx(func() { g.addMagicEffect(pos, effect) })
		return
	}
	for _, s := range g.spectators(pos) {
		if p := s.player; p != nil {
			sendMapToCast(p, mapMagicEffect{pos: pos, effect: effect}, sendMapMagicEffect)
		}
	}
}

// AddMagicEffect sends a visual effect to spectators of the given position.
func (g *Game) AddMagicEffect(pos position.Position, effect uint8) { g.addMagicEffect(pos, effect) }
