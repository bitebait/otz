// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

const (
	castMissing       = "Cast not found.\nPlease refresh your login list."
	castPasswordWrong = "Wrong password to protected cast."
)

type castState struct {
	active                bool
	revision              uint64
	next                  uint16
	password, description string
	viewers               []*castViewer
	bans, muted           []castAccess
}

type castAccess struct {
	name string
	ip   uint32
}

type castViewer struct {
	id       uint32
	owner    *Player
	client   GameClient
	name     string
	ip       uint32
	muted    bool
	lastChat time.Time
}

// CastDetails describes a broadcast and its viewer settings.
type CastDetails struct {
	Active                bool
	Password, Description string
}

// CastDetails returns the player's current broadcast settings.
func (p *Player) CastDetails() CastDetails {
	return CastDetails{p.cast.active, p.cast.password, p.cast.description}
}

// CastAccessEntry describes a viewer access rule.
type CastAccessEntry struct {
	Name string
	IP   uint32
}

// CastViewerEntry describes a viewer attached to a broadcast.
type CastViewerEntry struct {
	ID, IP uint32
	Name   string
}

// Legacy access lists keep insertion order and duplicate IP addresses.
func (p *Player) CastAccess(ban bool) []CastAccessEntry {
	p.g.assertOnQueue("CastAccess")
	if !ban && p.g.cfg().ChatCast().StableModeration {
		entries := make([]CastAccessEntry, 0, len(p.cast.viewers))
		for _, v := range p.cast.viewers {
			if v.muted {
				entries = append(entries, CastAccessEntry{Name: v.name, IP: v.ip})
			}
		}
		return entries
	}
	list := p.cast.muted
	if ban {
		list = p.cast.bans
	}
	entries := make([]CastAccessEntry, 0, len(list))
	for _, entry := range list {
		entries = append(entries, CastAccessEntry{Name: entry.name, IP: entry.ip})
	}
	return entries
}

// CastViewers returns the viewers currently attached to the player's broadcast.
func (p *Player) CastViewers() []CastViewerEntry {
	p.g.assertOnQueue("CastViewers")
	entries := make([]CastViewerEntry, 0, len(p.cast.viewers))
	for _, v := range p.cast.viewers {
		entries = append(entries, CastViewerEntry{ID: v.id, IP: v.ip, Name: v.name})
	}
	return entries
}

// CastList lists casts visible without a password.
func (g *Game) CastList() []CastInfo {
	list := g.castList.Load()
	if list == nil {
		return nil
	}
	return slices.Clone(*list)
}

// CastListForPassword lists casts visible with the supplied password.
func (g *Game) CastListForPassword(password string) []CastInfo {
	g.assertOnQueue("CastListForPassword")
	return g.castEntries(&password)
}

func (g *Game) castEntries(password *string) []CastInfo {
	var players []*Player
	for _, p := range g.playerOrder {
		if p.cast.active && !p.IsRemoved() {
			players = append(players, p)
		}
	}
	sort.Slice(players, func(i, j int) bool { return players[i].id < players[j].id })
	list := make([]CastInfo, len(players))
	for i, p := range players {
		protected := p.cast.password != "" && (password == nil || *password != p.cast.password)
		list[i] = CastInfo{p.name, uint8(len(p.cast.viewers)), protected}
	}
	return list
}

func (g *Game) publishCasts() {
	list := g.castEntries(nil)
	g.castList.Store(&list)
}

// CastingPlayers returns online players with an active broadcast.
func (g *Game) CastingPlayers() []*Player {
	g.assertOnQueue("CastingPlayers")
	var list []*Player
	for _, p := range g.playerOrder {
		if p.cast.active && !p.IsRemoved() {
			list = append(list, p)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].id < list[j].id })
	return list
}

// AuthenticateCast validates viewer credentials and issues a ticket for attachment.
func (g *Game) AuthenticateCast(name, password string) (CastTicket, string) {
	return g.AuthenticateCastFrom(name, password, tools.NameSourceInternal)
}

// AuthenticateCastFrom resolves the supplied name using its source.
func (g *Game) AuthenticateCastFrom(name, password string, source tools.NameSource) (CastTicket, string) {
	g.assertOnQueue("AuthenticateCast")
	if !g.cfgBool(config.EnableCast) {
		return CastTicket{}, castMissing
	}
	alternative, hasAlternative := alternatePlayerName(name, source)
	eligible := func(p *Player) bool {
		if !p.cast.active || p.client == nil {
			return false
		}
		selector, ok := tools.CandidateSelector(source, p.name)
		return ok && (selector == name || source != tools.NameSourceLatin1 && hasAlternative && selector == alternative)
	}
	selected, _ := g.resolveOnlineName(name, source, eligible)
	if selected == nil {
		return CastTicket{}, castMissing
	}
	var candidates []*Player
	for _, p := range g.playersNamed(selected.name) {
		if p.name != selected.name || p.guid != selected.guid || !eligible(p) {
			continue
		}
		if p.cast.password != "" && p.cast.password != password {
			return CastTicket{}, castPasswordWrong
		}
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 {
		return CastTicket{}, castMissing
	}
	p := candidates[g.roll(0, int32(len(candidates)-1), tools.DistroUniform)]
	return CastTicket{ownerID: p.id, revision: p.cast.revision, client: p.client}, ""
}

func (g *Game) loginViewer(req LoginRequest, client GameClient) {
	if g.castViewers[client] != nil {
		return
	}
	p := g.livePlayer(req.Cast.ownerID)
	if !g.cfgBool(config.EnableCast) || p == nil || !p.cast.active || p.client == nil || p.client != req.Cast.client {
		client.DisconnectClient(0x14, castMissing)
		return
	}
	if p.cast.revision != req.Cast.revision {
		client.DisconnectClient(0x14, castPasswordWrong)
		return
	}
	if slices.ContainsFunc(p.cast.bans, func(entry castAccess) bool { return entry.ip == req.IP }) {
		client.DisconnectClient(0x14, "You are banned from this cast.")
		return
	}
	limit := g.cfg().ChatCast().MaxViewers
	if limit == 0 {
		limit = 50
	}
	if len(p.cast.viewers) >= limit {
		client.DisconnectClient(0x14, fmt.Sprintf("The cast reached the maximum viewer limit (%d).", limit))
		return
	}
	if !g.publicationAllowed(client, nil) {
		client.DisconnectClient(0x14, loginAdmissionClosed)
		return
	}
	if g.castViewers == nil {
		g.castViewers = make(map[SessionClient]*castViewer)
	}
	v := &castViewer{
		id: g.nextCastViewerID, owner: p, client: client,
		name: fmt.Sprintf("Viewer %d", p.cast.next), ip: req.IP,
	}
	g.nextCastViewerID++
	p.cast.next++
	g.castViewers[client] = v
	p.cast.viewers = append(p.cast.viewers, v)
	g.publishCasts()
	g.markConnectionPublished(client)
	client.AcceptViewer(p.id)
	client.SendAddCreature(&p.Creature, p.Position(), uint32(p.tile.clientIndexOfCreature(p, &p.Creature)))
	if c := g.chatGetPrivateChannel(p); c != nil {
		client.SendCreatePrivateChannel(c.id, c.name)
		c.talkNick("", enums.SPEAK_CHANNEL_RN, v.name+" has joined the cast.")
		client.SendCreatureSay(&p.Creature, enums.SPEAK_PRIVATE, "Cast communication is turned on.", nil)
	} else {
		client.SendCreatureSay(&p.Creature, enums.SPEAK_PRIVATE, "Cast communication is turned off.", nil)
	}
}

func (g *Game) detachViewer(v *castViewer, announce bool) {
	if announce {
		if c := g.chatGetPrivateChannel(v.owner); c != nil {
			c.talkNick("", enums.SPEAK_CHANNEL_RN, v.name+" has left the cast.")
		}
	}
	delete(g.statements, v.client)
	delete(g.castViewers, v.client)
	v.owner.cast.viewers = slices.DeleteFunc(v.owner.cast.viewers, func(viewer *castViewer) bool { return viewer == v })
	g.publishCasts()
}

// ViewerLogout detaches the viewer from its broadcast.
func (g *Game) ViewerLogout(client SessionClient) {
	g.assertOnQueue("ViewerLogout")
	if v := g.castViewers[client]; v != nil {
		g.detachViewer(v, true)
		client.Disconnect()
	}
}

// ViewerPing handles a keepalive from a cast viewer.
func (g *Game) ViewerPing(client SessionClient) {
	g.assertOnQueue("ViewerPing")
	if v := g.castViewers[client]; v != nil && v.owner.client != nil {
		g.PlayerReceivePing(v.owner.id)
	}
}

// ViewerRequestChannels sends the viewer's available channels.
func (g *Game) ViewerRequestChannels(client SessionClient) {
	g.assertOnQueue("ViewerRequestChannels")
	if v := g.castViewers[client]; v != nil {
		v.client.SendChannelsDialog([]ChannelEntry{{ID: channelPrivateID, Name: "Cast Channel"}})
	}
}

// ViewerOpenChannel opens a channel for a cast viewer.
func (g *Game) ViewerOpenChannel(client SessionClient) {
	g.assertOnQueue("ViewerOpenChannel")
	if v := g.castViewers[client]; v != nil && v.owner.IsPremium() {
		if c := g.chatGetPrivateChannel(v.owner); c != nil {
			v.client.SendCreatePrivateChannel(c.id, c.name)
		} else {
			v.private("The cast owner disabled communication.")
		}
	}
}

func (v *castViewer) private(text string) {
	v.client.SendCreatureSay(&v.owner.Creature, enums.SPEAK_PRIVATE, text, nil)
}

// ViewerSay handles speech from a cast viewer.
func (g *Game) ViewerSay(client SessionClient, channelID uint16, class enums.SpeakClasses, text string) {
	g.assertOnQueue("ViewerSay")
	v := g.castViewers[client]
	if v == nil || v.owner.IsAccountManager() || text == "" {
		return
	}
	p := v.owner
	chat := g.cfg().ChatCast()
	if chat.ChatIntervalMS == 0 {
		if p.HasCondition(conditionExhaust, 64597) {
			return
		}
		p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: 64597, Ticks: 2000})
	} else {
		now := time.Now()
		if g.Now != nil {
			now = time.UnixMilli(g.Now())
		}
		if !v.lastChat.IsZero() && now.Sub(v.lastChat) < time.Duration(chat.ChatIntervalMS)*time.Millisecond {
			return
		}
		v.lastChat = now
	}
	c := g.chatGetPrivateChannel(p)
	if text[0] == '/' {
		switch {
		case strings.HasPrefix(text, "/nick"):
			if len(text) <= 6 {
				v.private("Invalid param.")
				return
			}
			name := strings.TrimSpace(text[6:])
			switch {
			case len(name) > 10:
				v.private("This name is too long.")
			case len(name) < 3:
				v.private("This name is too short.")
			case !validAccountCharacterName(name, false):
				v.private("This name is invalid.")
			case slices.ContainsFunc(p.cast.viewers, func(other *castViewer) bool { return other.name == name }):
				v.private("This name is already in use.")
			default:
				if c != nil {
					c.talkNick("", enums.SPEAK_CHANNEL_RN, v.name+"'s new name is: "+name)
				}
				v.name = name
				v.private("Your name was set to: " + name)
			}
		case strings.HasPrefix(text, "/info"):
			msg := fmt.Sprintf("%d Viewers: ", len(g.castViewers))
			for i, other := range p.cast.viewers {
				sep := ""
				if i != 0 {
					sep = ", "
				}
				if len(msg)+len(sep)+len(other.name) > 250 {
					msg += "..."
					break
				}
				msg += sep + other.name
			}
			v.private(msg)
		}
		return
	}
	muted := v.muted
	if !chat.StableModeration {
		muted = slices.ContainsFunc(p.cast.muted, func(entry castAccess) bool { return entry.ip == v.ip })
	}
	if muted {
		v.private("You are muted on this cast.")
		return
	}
	if c == nil || channelID != c.id || !c.canTalk(p) {
		return
	}
	if _, member := c.users[p.id]; !member {
		return
	}
	if chat.BlocksSpeech(text) {
		if chat.ShadowMute {
			v.client.SendViewerSay(p, v.name, enums.SPEAK_PRIVATE, text, 0)
		} else {
			v.client.SendTextMessage(enums.MSG_STATUS_SMALL, advertisingBlocked)
		}
		return
	}
	class = g.channelSpeakClass(p, class, c.id, true)
	if c.condition != nil && !p.HasFlag(enums.PlayerFlag_CannotBeMuted) {
		p.addCondition(*c.condition)
	}
	for _, recipient := range c.userList() {
		if recipient.client != nil {
			recipient.client.SendViewerSay(p, v.name, class, text, c.id)
			for _, viewer := range recipient.cast.viewers {
				viewer.client.SendViewerSay(p, v.name, class, text, c.id)
			}
		}
	}
	c.logLine(p.name, text)
}

// SetCasting starts or stops the player's broadcast.
func (p *Player) SetCasting(active bool) {
	g := p.g
	g.assertOnQueue("SetCasting")
	if active == p.cast.active {
		return
	}
	if !active {
		p.closeCast()
		return
	}
	p.cast.revision++
	p.cast.active = true
	p.cast.next = 1
	if c := g.chatCreateChannel(p, channelPrivateID); c != nil && c.addUser(p) {
		p.sendCreatePrivateChannel(c.id, c.name)
	}
	g.publishCasts()
}

func (p *Player) castSay(text string) {
	for _, v := range p.cast.viewers {
		v.client.SendCreatureSay(&p.Creature, enums.SPEAK_PRIVATE, text, nil)
	}
}

func (p *Player) closeCast() {
	for _, v := range p.cast.viewers {
		delete(p.g.statements, v.client)
		delete(p.g.castViewers, v.client)
		v.client.Disconnect()
	}
	p.cast = castState{revision: p.cast.revision + 1, next: 1}
	p.g.publishCasts()
}

// SetCastPassword changes the credentials for joining the broadcast.
func (p *Player) SetCastPassword(password string) {
	p.g.assertOnQueue("SetCastPassword")
	if p.cast.password != password {
		p.cast.password = password
		p.cast.revision++
		p.g.publishCasts()
	}
}

// SetCastDescription sets the broadcast description shown to viewers.
func (p *Player) SetCastDescription(description string) {
	p.g.assertOnQueue("SetCastDescription")
	p.cast.description = description
}

// CastViewerNames returns the names of viewers attached to the broadcast.
func (p *Player) CastViewerNames() []string {
	names := make([]string, 0, len(p.cast.viewers))
	for _, v := range p.cast.viewers {
		names = append(names, v.name)
	}
	return names
}

// KickCastViewer removes a named viewer from the player's broadcast.
func (p *Player) KickCastViewer(name string) bool {
	p.g.assertOnQueue("KickCastViewer")
	v := p.castViewerNamed(name)
	if v == nil {
		return false
	}
	p.g.detachViewer(v, false)
	v.client.Disconnect()
	return true
}

func (p *Player) castViewerNamed(name string) *castViewer {
	for _, v := range p.cast.viewers {
		if v.name == name {
			return v
		}
	}
	return nil
}

// SetCastAccess changes the viewer access rules for the player's broadcast.
func (p *Player) SetCastAccess(name string, ban, enable bool) bool {
	p.g.assertOnQueue("SetCastAccess")
	if !ban && p.g.cfg().ChatCast().StableModeration {
		v := p.castViewerNamed(name)
		if v == nil || (!enable && !v.muted) {
			return false
		}
		v.muted = enable
		return true
	}
	list := &p.cast.muted
	if ban {
		list = &p.cast.bans
	}
	if !enable {
		for i, entry := range *list {
			if entry.name == name {
				*list = slices.Delete(*list, i, i+1)
				return true
			}
		}
		return false
	}
	for _, v := range p.cast.viewers {
		if v.name == name && v.ip != 0 {
			*list = append(*list, castAccess{name, v.ip})
			if ban {
				p.KickCastViewer(name)
			}
			return true
		}
	}
	return false
}
