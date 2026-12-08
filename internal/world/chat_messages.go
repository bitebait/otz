// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

// SendToChannel sends a channel speech packet to the player's client.
func (p *Player) SendToChannel(from *Creature, t enums.SpeakClasses, text string, ch uint16, rvrTime uint32) {
	if p.client != nil {
		p.client.SendToChannel(from, t, text, ch, rvrTime)
	}
	for _, viewer := range p.cast.viewers {
		viewer.client.SendToChannel(from, t, text, ch, rvrTime)
	}
}

// Keep the full 16-bit channel ID on the wire.
func (p *Player) SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16) {
	if p.client != nil {
		p.client.SendChannelMessage(author, text, t, ch)
	}
	for _, viewer := range p.cast.viewers {
		viewer.client.SendChannelMessage(author, text, t, ch)
	}
}

// Remove guild or party membership before sending opcode 0xB3.
func (p *Player) sendClosePrivate(id uint16) {
	if p.client == nil {
		return
	}
	if id == channelGuildID || id == channelPartyID {
		p.g.chatRemoveUserFromChannel(p, id)
	}
	p.sendChannelToCast(func(c ChannelClient) { c.SendClosePrivate(id) })
}

func (p *Player) sendCreatePrivateChannel(id uint16, name string) {
	p.sendChannelToCast(func(c ChannelClient) { c.SendCreatePrivateChannel(id, name) })
}

func (p *Player) sendChannelsDialog() {
	if p.client == nil {
		return
	}
	var entries []ChannelEntry
	for _, c := range p.g.chatChannelList(p) {
		entries = append(entries, ChannelEntry{ID: c.id, Name: c.name})
	}
	p.client.SendChannelsDialog(entries)
}

// PlayerRequestChannels sends the list of channels available to a player.
func (g *Game) PlayerRequestChannels(pid uint32) {
	g.assertOnQueue("PlayerRequestChannels")
	if p := g.livePlayer(pid); p != nil {
		p.sendChannelsDialog()
	}
}

// PlayerOpenChannel opens a channel if the player can join it.
func (g *Game) PlayerOpenChannel(pid uint32, ch uint16) {
	g.assertOnQueue("PlayerOpenChannel")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	c := g.chatAddUserToChannel(p, ch)
	if c == nil {
		return
	}
	if c.id != channelRVRID {
		p.sendChannelToCast(func(client ChannelClient) { client.SendChannel(c.id, c.name) })
	} else {
		p.sendRuleViolationsChannel(c.id)
	}
}

// PlayerCloseChannel removes the player from an open channel.
func (g *Game) PlayerCloseChannel(pid uint32, ch uint16) {
	g.assertOnQueue("PlayerCloseChannel")
	if p := g.livePlayer(pid); p != nil {
		if c := g.chatGetPrivateChannel(p); c != nil && c.id == ch {
			p.castSay("The cast owner turned communication off.")
		}
		g.chatRemoveUserFromChannel(p, ch)
	}
}

// PlayerOpenPrivateChannel opens a private conversation with the named player.
func (g *Game) PlayerOpenPrivateChannel(pid uint32, name string) {
	g.PlayerOpenPrivateChannelFrom(pid, name, tools.NameSourceInternal)
}

// PlayerOpenPrivateChannelFrom opens a conversation with the character selected by the client.
func (g *Game) PlayerOpenPrivateChannelFrom(pid uint32, name string, source tools.NameSource) {
	g.assertOnQueue("PlayerOpenPrivateChannel")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	if len(name) > 32 {
		p.SendCancel("A player with this name does not exist.")
		return
	}
	if !g.takeNameLookup(p) {
		p.SendCancelMessage(enums.RET_YOUAREEXHAUSTED)
		return
	}
	if g.Directory != nil {
		var canonical string
		var ok bool
		if _, typed := g.Directory.(persist.PlayerNameResolver); typed {
			hit, status, err := g.resolveDirectoryName(name, source, false)
			canonical, ok = hit.Canonical, err == nil && status == tools.NameFound
		} else {
			canonical, ok = g.Directory.PlayerExistsByName(name, false, true)
		}
		if ok {
			if p.client != nil {
				p.client.SendOpenPrivateChannel(canonical)
			}
			return
		}
	}
	p.SendCancel("A player with this name does not exist.")
}

// PlayerCreatePrivateChannel creates a channel owned by the requesting player.
func (g *Game) PlayerCreatePrivateChannel(pid uint32) {
	g.assertOnQueue("PlayerCreatePrivateChannel")
	p := g.livePlayer(pid)
	if p == nil || !p.IsPremium() {
		return
	}
	c := g.chatCreateChannel(p, channelPrivateID)
	if c == nil || !c.addUser(p) {
		return
	}
	p.castSay("The cast owner turned communication on.")
	p.sendCreatePrivateChannel(c.id, c.name)
}

// PlayerChannelInvite invites the named player to the requester's private channel.
func (g *Game) PlayerChannelInvite(pid uint32, name string) {
	g.PlayerChannelInviteFrom(pid, name, tools.NameSourceInternal)
}

// PlayerChannelInviteFrom invites an online character to the requester's private channel.
func (g *Game) PlayerChannelInviteFrom(pid uint32, name string, source tools.NameSource) {
	g.assertOnQueue("PlayerChannelInvite")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	c := g.chatGetPrivateChannel(p)
	if c == nil {
		return
	}
	invited, _ := g.resolveOnlineName(name, source, nil)
	if invited == nil || invited == p || !p.CanSeeCreature(&invited.Creature) || c.isInvited(invited) || p.inviteBlocked() {
		return
	}
	c.invitePlayer(p, invited)
	p.markInvite()
}

// PlayerChannelExclude removes the named player from the requester's private channel.
func (g *Game) PlayerChannelExclude(pid uint32, name string) {
	g.PlayerChannelExcludeFrom(pid, name, tools.NameSourceInternal)
}

// PlayerChannelExcludeFrom revokes an online character's access to the requester's private channel.
func (g *Game) PlayerChannelExcludeFrom(pid uint32, name string, source tools.NameSource) {
	g.assertOnQueue("PlayerChannelExclude")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	c := g.chatGetPrivateChannel(p)
	if c == nil {
		return
	}
	if excluded, _ := g.resolveOnlineName(name, source, nil); excluded != nil && p.CanSeeCreature(&excluded.Creature) {
		c.excludePlayer(p, excluded)
	}
}

func (g *Game) playerBroadcastMessage(p *Player, t enums.SpeakClasses, text string) bool {
	if !p.HasFlag(enums.PlayerFlag_CanBroadcast) || t < enums.SPEAK_CLASS_FIRST || t > enums.SPEAK_CLASS_LAST {
		return false
	}
	for _, o := range g.OnlinePlayers() {
		o.sendCreatureSay(&p.Creature, t, text, nil)
	}
	log.Printf("> %s broadcasted: \"%s\".", p.name, text)
	return true
}

func (g *Game) playerSpeakTo(p *Player, t enums.SpeakClasses, to *Player, text string) bool {
	if to == nil || to.IsRemoved() {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "A player with this name is not online.")
		return false
	}
	canSee := p.CanSeeCreature(&to.Creature)
	if to.HasCondition(conditionGamemaster, 1) && !p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		msg := "Sorry, " + to.name + " is currently ignoring private messages."
		if !canSee {
			msg = "A player with this name is not online."
		}
		p.SendTextMessage(enums.MSG_STATUS_SMALL, msg)
		return false
	}
	if t == enums.SPEAK_PRIVATE_RED && !p.HasFlag(enums.PlayerFlag_CanTalkRedPrivate) {
		t = enums.SPEAK_PRIVATE
	}
	if t == enums.SPEAK_RVR_ANSWER && !p.HasFlag(enums.PlayerFlag_CanAnswerRuleViolations) {
		t = enums.SPEAK_PRIVATE
	}
	to.sendCreatureSay(&p.Creature, t, text, nil)
	if !canSee {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "A player with this name is not online.")
		return false
	}
	p.SendTextMessage(enums.MSG_STATUS_SMALL, "Message sent to "+to.name+".")
	return true
}

func (g *Game) channelSpeakClass(p *Player, t enums.SpeakClasses, ch uint16, viewer bool) enums.SpeakClasses {
	switch t {
	case enums.SPEAK_CHANNEL_Y:
		if ch == channelHelpID && p.HasFlag(enums.PlayerFlag_TalkOrangeHelpChannel) {
			t = enums.SPEAK_CHANNEL_O
		}
		if own := g.chatGetPrivateChannel(p); !viewer && own != nil && ch == own.id {
			t = enums.SPEAK_CHANNEL_O
		}
	case enums.SPEAK_CHANNEL_O:
		if ch != channelHelpID || !p.HasFlag(enums.PlayerFlag_TalkOrangeHelpChannel) {
			t = enums.SPEAK_CHANNEL_Y
		}
	case enums.SPEAK_CHANNEL_RN:
		if !p.HasFlag(enums.PlayerFlag_CanTalkRedChannel) {
			t = enums.SPEAK_CHANNEL_Y
		}
	case enums.SPEAK_CHANNEL_RA:
		if !p.HasFlag(enums.PlayerFlag_CanTalkRedChannelAnonymous) {
			t = enums.SPEAK_CHANNEL_Y
		}
	}
	return t
}
