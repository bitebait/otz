// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

// ChannelEntry describes an open chat channel.
type ChannelEntry struct {
	ID   uint16
	Name string
}

// ChatObserver receives updates about channel activity.
type ChatObserver interface {
	AddUser(playerID uint32, channelID uint16)
	RemoveUser(playerID uint32, channelID uint16)
	Talk(playerID uint32, channelID uint16, t enums.SpeakClasses, text string)
}

// SetChatObserver sets the recipient of channel activity updates.
func (g *Game) SetChatObserver(o ChatObserver) { g.chat.observer = o }

const (
	channelGuildID   uint16 = datapack.ChannelGuild
	channelPartyID   uint16 = datapack.ChannelParty
	channelRVRID     uint16 = datapack.ChannelRVR
	channelHelpID    uint16 = datapack.ChannelHelp
	channelPrivateID uint16 = datapack.ChannelPrivate

	chanFlagEnabled = datapack.ChannelFlagEnabled
	chanFlagActive  = datapack.ChannelFlagActive
	chanFlagLogged  = datapack.ChannelFlagLogged

	chatStaticFlags = chanFlagEnabled | chanFlagActive
)

type chatChannel struct {
	g                *Game
	id               uint16
	name             string
	flags            uint16
	access, level    uint32 // Signed 32-bit XML values are compared as unsigned.
	conditionID      int32  // Negative condition IDs never block speech.
	conditionMessage string
	condition        *ConditionSpec
	vocations        map[int32]bool
	users            map[uint32]*Player
	file             *os.File

	private bool
	owner   uint32
	invites []uint32
}

type chatState struct {
	normal    map[uint16]*chatChannel
	private   map[uint16]*chatChannel
	guild     map[uint32]*chatChannel
	dummy     *chatChannel
	partyName string
	reports   map[uint32]*ruleViolation
	observer  ChatObserver
}

func (g *Game) cs() *chatState {
	s := &g.chat
	if s.normal == nil {
		s.partyName = "Party"
		s.normal = map[uint16]*chatChannel{}
		s.private = map[uint16]*chatChannel{}
		s.guild = map[uint32]*chatChannel{}
		s.reports = map[uint32]*ruleViolation{}
	}
	return s
}

func sortedChanIDs(m map[uint16]*chatChannel) []uint16 {
	ids := make([]uint16, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedGuildIDs(m map[uint32]*chatChannel) []uint32 {
	ids := make([]uint32, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (g *Game) newChatChannel(id uint16, name string, flags uint16) *chatChannel {
	c := &chatChannel{g: g, id: id, name: name, flags: flags, level: 1, conditionID: -1, users: map[uint32]*Player{}}
	if c.hasFlag(chanFlagLogged) {
		var dir, prefix string
		if cfg := g.cfg(); cfg != nil {
			dir, prefix = cfg.String(config.LogsDirectory), cfg.String(config.PrefixChannelLogs)
		}
		f, err := os.OpenFile(dir+"chat/"+prefix+name+".log", os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
		if err != nil {
			c.flags &^= chanFlagLogged
		} else {
			c.file = f
		}
	}
	return c
}

func (c *chatChannel) closeFile() {
	if c.file != nil {
		c.file.Close()
		c.file = nil
	}
}

func (c *chatChannel) hasFlag(v uint16) bool { return c.flags&v == v }

func (c *chatChannel) checkVocation(vocationID uint32) bool {
	if len(c.vocations) == 0 {
		return true
	}
	_, ok := c.vocations[int32(vocationID)]
	return ok
}

// Return channel members in ascending creature ID order.
func (c *chatChannel) userList() []*Player {
	out := make([]*Player, 0, len(c.users))
	for _, u := range c.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

func (c *chatChannel) addUser(p *Player) bool {
	if _, in := c.users[p.id]; in {
		return false
	}
	if c.g.chatGetChannel(p, c.id) == nil {
		return false
	}
	c.users[p.id] = p
	if c.g.Scripts != nil {
		c.g.Scripts.OnJoinChannel(p, c.id, c.userList())
	}
	if o := c.g.chat.observer; o != nil && c.g.chatIsPublic(c.id) {
		o.AddUser(p.id, c.id)
	}
	return true
}

func (c *chatChannel) removeUser(p *Player) bool {
	if p == nil || p.IsRemoved() {
		return false
	}
	if _, in := c.users[p.id]; !in {
		return false
	}
	delete(c.users, p.id)
	if c.g.Scripts != nil {
		c.g.Scripts.OnLeaveChannel(p, c.id, c.userList())
	}
	if o := c.g.chat.observer; o != nil && c.g.chatIsPublic(c.id) {
		o.RemoveUser(p.id, c.id)
	}
	return true
}

func (c *chatChannel) talk(g *Game, p *Player, t enums.SpeakClasses, text string) bool {
	if _, in := c.users[p.id]; !in {
		return false
	}
	if c.condition != nil && !p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		p.addCondition(*c.condition)
	}
	for _, u := range c.userList() {
		u.SendToChannel(&p.Creature, t, text, c.id, 0)
	}
	c.logLine(p.name, text)
	return true
}

func (c *chatChannel) talkNick(nick string, t enums.SpeakClasses, text string) bool {
	for _, u := range c.userList() {
		u.SendChannelMessage(nick, text, t, c.id)
	}
	c.logLine(nick, text)
	return true
}

func (c *chatChannel) logLine(nick, text string) {
	if c.hasFlag(chanFlagLogged) && c.file != nil {
		c.file.WriteString("[" + formatDate(c.g.nowSeconds()) + "] " + nick + ": " + text + "\n")
	}
}

func formatDate(t int64) string {
	tm := time.Unix(t, 0).Local()
	return strconv.Itoa(tm.Day()) + "/" + strconv.Itoa(int(tm.Month())) + "/" + strconv.Itoa(tm.Year()) + " " +
		strconv.Itoa(tm.Hour()) + ":" + strconv.Itoa(tm.Minute()) + ":" + strconv.Itoa(tm.Second())
}

func (c *chatChannel) isInvited(p *Player) bool {
	if p.guid == c.owner {
		return true
	}
	for _, g := range c.invites {
		if g == p.guid {
			return true
		}
	}
	return false
}

func (c *chatChannel) addInvited(p *Player) bool {
	for _, g := range c.invites {
		if g == p.guid {
			return false
		}
	}
	c.invites = append(c.invites, p.guid)
	return true
}

func (c *chatChannel) removeInvited(p *Player) bool {
	for i, g := range c.invites {
		if g == p.guid {
			c.invites = append(c.invites[:i], c.invites[i+1:]...)
			return true
		}
	}
	return false
}

func (c *chatChannel) invitePlayer(p, invited *Player) {
	if p == invited || !c.addInvited(invited) {
		return
	}
	pronoun := "her"
	if p.Sex(false) != 0 {
		pronoun = "his"
	}
	invited.SendTextMessage(enums.MSG_INFO_DESCR, p.name+" invites you to "+pronoun+" private chat channel.")
	p.SendTextMessage(enums.MSG_INFO_DESCR, invited.name+" has been invited.")
}

func (c *chatChannel) excludePlayer(p, excluded *Player) {
	if p == excluded || !c.removeInvited(excluded) {
		return
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, excluded.name+" has been excluded.")
	c.removeUser(excluded)
	excluded.sendClosePrivate(c.id)
}

func (c *chatChannel) closeChannel() {
	for _, u := range c.userList() {
		u.sendClosePrivate(c.id)
	}
}

// InitChat initializes channels from the datapack definitions.
func (g *Game) InitChat(defs *datapack.Channels) {
	g.assertOnQueue("InitChat")
	g.chatLoad(defs)
}

// CloseChat closes the world's chat channels.
func (g *Game) CloseChat() {
	for _, c := range g.chat.guild {
		c.closeFile()
	}
	g.chat.closeNonGuildFiles()
}

func (s *chatState) closeNonGuildFiles() {
	for _, c := range s.normal {
		c.closeFile()
	}
	for _, c := range s.private {
		c.closeFile()
	}
	if s.dummy != nil {
		s.dummy.closeFile()
	}
}

func (g *Game) chatLoad(defs *datapack.Channels) {
	s := g.cs()
	if defs == nil {
		return
	}
	for _, d := range defs.All() {
		c := g.newChatChannel(d.ID, d.Name, d.Flags)
		c.access, c.level = d.Access, d.Level
		c.conditionID, c.conditionMessage = d.ConditionID, d.ConditionMessage
		if d.ConditionID != -1 || d.MutedTicks != 0 {
			// Mute intervals use signed 32-bit milliseconds. Sub-IDs use unsigned 32 bits.
			c.condition = &ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: d.MutedTicks, SubID: uint32(d.ConditionID)}
		}
		if len(d.Vocations) != 0 {
			c.vocations = d.Vocations
		}
		if old := s.normal[d.ID]; old != nil {
			old.closeFile()
		}
		s.normal[d.ID] = c
	}
	if defs.PartyNameDefined {
		s.partyName = defs.PartyName
	}
	if defs.Private != nil {
		if s.dummy != nil {
			s.dummy.closeFile()
		}
		s.dummy = g.newChatChannel(channelPrivateID, defs.Private.Name, defs.Private.Flags)
		s.dummy.private = true
	}
}

func (g *Game) reloadChat(defs *datapack.Channels, ok bool) bool {
	g.assertOnQueue("reloadChat")
	s := g.cs()
	s.closeNonGuildFiles()
	for _, p := range g.playerOrder {
		if party := p.party; party != nil && party.channel != nil {
			party.channel.closeFile()
			party.channel = nil
		}
	}
	s.normal, s.private, s.dummy = map[uint16]*chatChannel{}, map[uint16]*chatChannel{}, nil
	if !ok || defs == nil {
		return false
	}
	g.chatLoad(defs)
	return true
}

// ChannelUsers returns the players currently in a channel.
func (g *Game) ChannelUsers(ch uint16) ([]*Player, bool) {
	g.assertOnQueue("ChannelUsers")
	c := g.cs().normal[ch]
	if c == nil {
		return nil, false
	}
	return c.userList(), true
}

func (g *Game) chatIsPrivate(id uint16) bool {
	_, ok := g.cs().private[id]
	return ok
}

func (g *Game) chatIsPublic(id uint16) bool {
	return id != channelGuildID && id != channelPartyID && id != channelRVRID && !g.chatIsPrivate(id)
}

func (p *Player) chatGuildName() string { return p.GuildName() }

func (g *Game) chatGetChannel(p *Player, id uint16) *chatChannel {
	if p == nil || p.IsRemoved() {
		return nil
	}
	s := g.cs()
	switch id {
	case channelGuildID:
		return s.guild[p.guildID]
	case channelPartyID:
		if p.party != nil {
			return p.party.channel
		}
		return nil
	}
	if c, ok := s.normal[id]; ok {
		if c == nil || !c.hasFlag(chanFlagEnabled) || uint32(p.Access()) < c.access ||
			(!p.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) && !c.checkVocation(p.vocationID)) {
			return nil
		}
		if id == channelRVRID && !p.HasFlag(enums.PlayerFlag_CanAnswerRuleViolations) {
			return nil
		}
		return c
	}
	if c, ok := s.private[id]; ok && c.isInvited(p) {
		return c
	}
	return nil
}

func (g *Game) chatGetPrivateChannel(p *Player) *chatChannel {
	if p == nil || p.IsRemoved() {
		return nil
	}
	s := g.cs()
	for _, id := range sortedChanIDs(s.private) {
		if c := s.private[id]; c != nil && c.owner == p.guid {
			return c
		}
	}
	return nil
}

func (g *Game) chatCreateChannel(p *Player, id uint16) *chatChannel {
	if p == nil || p.IsRemoved() || g.chatGetChannel(p, id) != nil {
		return nil
	}
	s := g.cs()
	switch id {
	case channelGuildID:
		c := g.newChatChannel(id, p.chatGuildName(), chatStaticFlags)
		s.guild[p.guildID] = c
		return c
	case channelPartyID:
		if p.party == nil {
			return nil
		}
		c := g.newChatChannel(id, s.partyName, chatStaticFlags)
		p.party.channel = c
		return c
	case channelPrivateID:
		if !p.IsPremium() || g.chatGetPrivateChannel(p) != nil {
			return nil
		}
		for i := uint16(100); i < 10000; i++ {
			if _, used := s.private[i]; used {
				continue
			}
			var flags uint16
			if s.dummy != nil {
				flags = s.dummy.flags
			}
			c := g.newChatChannel(i, p.name+"'s Channel", flags)
			c.private, c.owner = true, p.guid
			s.private[i] = c
			return c
		}
	}
	return nil
}

func (s *chatState) deleteGuildChannel(guildID uint32) bool {
	c, ok := s.guild[guildID]
	if !ok {
		return false
	}
	c.closeFile()
	delete(s.guild, guildID)
	return true
}

func (g *Game) chatDeleteChannel(p *Player, id uint16) bool {
	s := g.cs()
	switch id {
	case channelGuildID:
		return s.deleteGuildChannel(p.guildID)
	case channelPartyID:
		return false
	}
	c, ok := s.private[id]
	if !ok {
		return false
	}
	c.closeChannel()
	c.closeFile()
	delete(s.private, id)
	return true
}

func (g *Game) chatAddUserToChannel(p *Player, id uint16) *chatChannel {
	if c := g.chatGetChannel(p, id); c != nil && c.addUser(p) {
		return c
	}
	return nil
}

func (g *Game) chatRemoveUserFromChannel(p *Player, id uint16) bool {
	c := g.chatGetChannel(p, id)
	if c == nil || !c.removeUser(p) {
		return false
	}
	if c.owner == p.guid {
		g.chatDeleteChannel(p, id)
	}
	return true
}

func (g *Game) chatRemoveUserFromAllChannels(p *Player) {
	if p == nil || p.IsRemoved() {
		return
	}
	s := g.cs()
	for _, id := range sortedChanIDs(s.normal) {
		s.normal[id].removeUser(p)
	}
	if p.party != nil && p.party.channel != nil {
		p.party.channel.removeUser(p)
	}
	for _, gid := range sortedGuildIDs(s.guild) {
		s.guild[gid].removeUser(p)
	}
	for _, id := range sortedChanIDs(s.private) {
		c := s.private[id]
		if c == nil {
			continue
		}
		c.removeUser(p)
		if c.owner == p.guid {
			g.chatDeleteChannel(p, c.id)
		}
	}
}

func (g *Game) chatChannelList(p *Player) []*chatChannel {
	var list []*chatChannel
	if p == nil || p.IsRemoved() {
		return list
	}
	s := g.cs()
	if p.party != nil {
		c := p.party.channel
		if c == nil {
			c = g.chatCreateChannel(p, channelPartyID)
		}
		if c != nil {
			list = append(list, c)
		}
	}
	if p.guildID != 0 && p.chatGuildName() != "" {
		c := g.chatGetChannel(p, channelGuildID)
		if c == nil {
			c = g.chatCreateChannel(p, channelGuildID)
		}
		if c != nil {
			list = append(list, c)
		}
	}
	for _, id := range sortedChanIDs(s.normal) {
		if g.chatGetChannel(p, id) != nil {
			list = append(list, s.normal[id])
		}
	}
	hasPrivate := false
	for _, id := range sortedChanIDs(s.private) {
		c := s.private[id]
		if c == nil {
			continue
		}
		if c.isInvited(p) {
			list = append(list, c)
		}
		if c.owner == p.guid {
			hasPrivate = true
		}
	}
	// The client's create-channel entry must come first.
	if !hasPrivate && p.IsPremium() && s.dummy != nil {
		list = append([]*chatChannel{s.dummy}, list...)
	}
	return list
}

func (g *Game) chatTalkToChannel(p *Player, t enums.SpeakClasses, text string, id uint16) bool {
	if text == "" {
		return false
	}
	c := g.chatGetChannel(p, id)
	if c == nil {
		return false
	}
	if !c.canTalk(p) {
		return true
	}
	if o := g.cs().observer; o != nil && g.chatIsPublic(id) {
		o.Talk(p.id, id, t, text)
	}
	if id != channelGuildID || !g.cfgBool(config.IngameGuildManagement) || (text[0] != '!' && text[0] != '/') {
		if id == channelGuildID {
			switch p.guildLevel {
			case enums.GUILDLEVEL_VICE:
				return c.talk(g, p, enums.SPEAK_CHANNEL_O, text)
			case enums.GUILDLEVEL_LEADER:
				return c.talk(g, p, enums.SPEAK_CHANNEL_RN, text)
			}
		}
		return c.talk(g, p, t, text)
	}
	return g.guildChannelCommand(p, c, text)
}

func (c *chatChannel) canTalk(p *Player) bool {
	if !p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		if !c.hasFlag(chanFlagActive) {
			p.SendTextMessage(enums.MSG_STATUS_SMALL, "You may not speak into this channel.")
			return false
		}
		if p.level < c.level {
			// Format the unsigned XML level as signed for the original %d message.
			p.SendCancel("You may not speak into this channel as long as you are on level " + strconv.FormatInt(int64(int32(c.level)), 10) + ".")
			return false
		}
		if c.conditionID >= 0 && p.HasCondition(conditionMuted, uint32(c.conditionID)) {
			p.SendCancel(c.conditionMessage)
			return false
		}
	}
	return true
}

func (g *Game) chatOnLogout(p *Player) {
	g.cancelRuleViolation(p)
	var closing []*Player
	for _, id := range g.ruleViolationIDs() {
		if r := g.cs().reports[id]; r.gamemaster == p {
			closing = append(closing, r.reporter)
		}
	}
	for _, r := range closing {
		g.closeRuleViolation(r)
	}
	g.chatRemoveUserFromAllChannels(p)
}
