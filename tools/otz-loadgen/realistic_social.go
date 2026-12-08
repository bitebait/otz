// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

func (p *realPlayer) socialTurn(peer *realPlayer) {
	switch p.step % 5 {
	case 0:
		p.speak()
	case 1:
		p.channels(false)
	case 2:
		p.channels(true)
	case 3:
		if peer != nil {
			p.private(peer)
		}
	case 4:
		if peer != nil && position.AreInRange3(7, 5, 0, p.game.V.Pos, peer.game.V.Pos) {
			p.party(peer)
		}
	}
}

func (p *realPlayer) private(peer *realPlayer) {
	p.do("open_private", func() error { return p.game.OpenPrivate(peer.account.character) }, p, func(e testclient.Event) bool {
		return e.Op == 0xAD && strings.EqualFold(e.Name, peer.account.character)
	})
	const text = "how is the soak?"
	p.do("private", func() error { return p.game.SayPrivate(peer.account.character, text) }, peer, func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == text && strings.EqualFold(e.Name, p.account.character)
	})
}

func (p *realPlayer) channels(guild bool) {
	var channels []testclient.ChannelInfo
	if !p.do("list_channels", p.game.RequestChannels, p, func(e testclient.Event) bool {
		if e.Op != 0xAB {
			return false
		}
		channels = e.Channels
		return true
	}) {
		return
	}
	for _, channel := range channels {
		if guild != (channel.ID == uint16(enums.CHANNEL_GUILD)) || channel.ID == uint16(enums.CHANNEL_PARTY) || channel.Name == "" {
			continue
		}
		if _, opened := p.game.V.Channels[channel.ID]; !opened {
			if !p.do("open_channel", func() error { return p.game.OpenChannel(channel.ID) }, p, func(e testclient.Event) bool {
				return e.Op == 0xAC && e.Channel == channel.ID
			}) {
				continue
			}
		}
		name, text := "channel_chat", "hello channel"
		if guild {
			name, text = "guild_chat", "hello guild"
		}
		p.do(name, func() error { return p.game.SayChannel(channel.ID, text) }, p, func(e testclient.Event) bool {
			return e.Op == 0xAA && e.Channel == channel.ID && e.Text == text && strings.EqualFold(e.Name, p.account.character)
		})
		if guild {
			p.do("guild_commands", func() error { return p.game.SayChannel(channel.ID, "!commands") }, p, func(e testclient.Event) bool {
				return e.Op == 0x96 && strings.Contains(e.Text, "!commands")
			})
		}
		return
	}
}

func (p *realPlayer) party(peer *realPlayer) {
	shield := func(id uint32, match func(uint32) bool) confirmation {
		return func(e testclient.Event) bool { return e.Op == 0x91 && e.ID == id && match(e.Value) }
	}
	myID, theirID := p.game.V.Self, peer.game.V.Self
	if !p.do("party_invite", func() error { return p.game.InviteParty(theirID) }, peer, shield(myID, func(value uint32) bool {
		return value == uint32(enums.SHIELD_WHITEYELLOW)
	})) {
		return
	}
	peer.do("party_join", func() error { return peer.game.JoinParty(myID) }, p, shield(theirID, func(value uint32) bool {
		return value >= uint32(enums.SHIELD_BLUE)
	}))
	peer.do("party_leave", peer.game.LeaveParty, p, shield(theirID, func(value uint32) bool {
		return value == uint32(enums.SHIELD_NONE)
	}))
}
