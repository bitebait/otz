// SPDX-License-Identifier: GPL-3.0-or-later

package world

// ChannelInfo describes a channel offered to a player.
type ChannelInfo struct {
	ID, Flags     uint16
	Name          string
	Level, Access uint32
}

// ChannelList returns the public channels in numeric ID order.
func (g *Game) ChannelList() []ChannelInfo {
	g.assertOnQueue("ChannelList")
	channels := g.cs().normal
	var list []ChannelInfo
	for _, id := range sortedChanIDs(channels) {
		if g.chatIsPublic(id) {
			c := channels[id]
			list = append(list, ChannelInfo{ID: id, Name: c.name, Flags: c.flags, Level: c.level, Access: c.access})
		}
	}
	return list
}

// OpenChannel opens the channel through the same path as opcode 0x98 and reports whether the player joined.
func (g *Game) OpenChannel(pid uint32, channelID uint16) bool {
	g.assertOnQueue("OpenChannel")
	c := g.chatGetChannel(g.livePlayer(pid), channelID)
	if c == nil {
		return false
	}
	if _, joined := c.users[pid]; joined {
		return false
	}
	g.PlayerOpenChannel(pid, channelID)
	return true
}
