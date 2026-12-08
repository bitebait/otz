// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type party struct {
	leader           *Player
	members, invites []*Player
	memberIndex      map[*Player]struct{}
	channel          *chatChannel
	active, enabled  bool
	activity         map[*Player]int64
	iconHighestLevel *uint32
}

func (p *Player) isPartner(other *Player) bool {
	return other != nil && other.party != nil && other.party == p.party
}

// PartyLeader returns the leader of the player's party.
func (p *Player) PartyLeader() *Player {
	if p.party != nil {
		return p.party.leader
	}
	return nil
}

// PartyMembers returns the members of the player's party.
func (p *Player) PartyMembers() []*Player {
	if p.party == nil {
		return nil
	}
	return append(slices.Clone(p.party.members), p.party.leader)
}

func (p *Player) inviting(target *Player) bool {
	return target != nil && !target.IsRemoved() && p.party != nil && p.party.leader == p && slices.Contains(p.party.invites, target)
}

func (s *party) hasMember(p *Player) bool {
	_, ok := s.memberIndex[p]
	return ok && !p.IsRemoved()
}

func (p *Player) partyIcons(target *Player) {
	if p.client != nil {
		p.client.SendCreatureShield(&target.Creature)
		for _, viewer := range p.cast.viewers {
			viewer.client.SendCreatureShield(&target.Creature)
		}
	}
	p.sendCreatureSkull(&target.Creature)
}

func (s *party) updateIcons(p *Player) {
	for _, list := range [][]*Player{s.members, s.invites} {
		for _, target := range list {
			target.partyIcons(p)
			p.partyIcons(target)
		}
	}
	s.leader.partyIcons(p)
	p.partyIcons(s.leader)
}

func (s *party) updateAllIcons() {
	if s.active && !s.enabled {
		prev, highest := s.iconHighestLevel, s.highestLevel()
		s.iconHighestLevel = &highest
		defer func() { s.iconHighestLevel = prev }()
	}
	for _, p := range s.members {
		for _, target := range s.members {
			p.partyIcons(target)
		}
		p.partyIcons(s.leader)
		s.leader.partyIcons(p)
	}
	s.leader.partyIcons(s.leader)
	for _, p := range s.invites {
		p.partyIcons(s.leader)
	}
}

func (s *party) broadcast(class enums.MessageClasses, text string, invitees bool) {
	for _, p := range s.members {
		p.SendTextMessage(class, text)
	}
	s.leader.SendTextMessage(class, text)
	if invitees {
		for _, p := range s.invites {
			p.SendTextMessage(class, text)
		}
	}
}

func (s *party) removeInvite(p *Player) {
	if p == nil || p.IsRemoved() {
		return
	}
	index := slices.Index(s.invites, p)
	if index < 0 {
		return
	}
	s.invites = slices.Delete(s.invites, index, index+1)
	s.leader.partyIcons(p)
	p.partyIcons(s.leader)
	p.partyInvitations = slices.DeleteFunc(p.partyInvitations, func(candidate *party) bool { return candidate == s })
	if len(s.members) == 0 && len(s.invites) == 0 {
		s.disband()
	}
}

func (s *party) disband() {
	const text = "Your party has been disbanded."
	leader := s.leader
	s.closeFor(leader)
	leader.party = nil
	leader.SendTextMessage(enums.MSG_INFO_DESCR, text)
	leader.partyIcons(leader)
	for _, invited := range s.invites {
		invited.partyInvitations = slices.DeleteFunc(invited.partyInvitations, func(candidate *party) bool { return candidate == s })
		invited.partyIcons(leader)
		invited.partyIcons(invited)
		leader.partyIcons(invited)
	}
	for _, member := range s.members {
		s.closeFor(member)
		member.party = nil
		member.SendTextMessage(enums.MSG_INFO_DESCR, text)
		member.partyIcons(member)
		member.partyIcons(leader)
		leader.partyIcons(member)
	}
	if s.channel != nil {
		s.channel.closeFile()
	}
	s.members, s.invites, s.memberIndex, s.activity = nil, nil, nil, nil
}

func (s *party) closeFor(p *Player) {
	if s.channel != nil {
		s.channel.removeUser(p)
	}
	p.sendChannelToCast(func(c ChannelClient) { c.SendClosePrivate(channelPartyID) })
}

func (s *party) pass(p *Player) {
	old := s.leader
	s.members = slices.DeleteFunc(s.members, func(member *Player) bool { return member == p })
	s.leader = p
	s.members = slices.Insert(s.members, 0, old)
	delete(s.memberIndex, p)
	s.memberIndex[old] = struct{}{}
	s.broadcast(enums.MSG_INFO_DESCR, p.name+" is now the leader of the party.", true)
	p.SendTextMessage(enums.MSG_INFO_DESCR, "You are now the leader of the party.")
	s.updateShared()
	s.updateIcons(old)
	s.updateIcons(p)
}

func (s *party) leave(p *Player) {
	missingLeader := false
	if s.leader == p {
		if len(s.members) == 0 || (len(s.members) == 1 && len(s.invites) == 0) {
			missingLeader = true
		} else {
			s.pass(s.members[0])
		}
	}
	s.members = slices.DeleteFunc(s.members, func(member *Player) bool { return member == p })
	delete(s.memberIndex, p)
	p.party = nil
	s.closeFor(p)
	p.SendTextMessage(enums.MSG_INFO_DESCR, "You have left the party.")
	p.partyIcons(p)
	s.updateShared()
	s.updateIcons(p)
	s.clearPlayerPoints(p)
	s.broadcast(enums.MSG_INFO_DESCR, p.name+" has left the party.", false)
	if missingLeader || len(s.members) == 0 && len(s.invites) == 0 {
		s.disband()
	}
}

func (p *Player) clearParty() {
	invitations := p.partyInvitations
	p.partyInvitations = nil
	for _, invite := range invitations {
		invite.removeInvite(p)
	}
	if p.party != nil {
		p.party.leave(p)
	}
}

func (p *Player) partyPronoun() string {
	if p.Sex(false) != 0 {
		return "his"
	}
	return "her"
}

// PlayerInviteToParty invites a player to join the inviter's party.
func (g *Game) PlayerInviteToParty(pid, targetID uint32) {
	g.assertOnQueue("PlayerInviteToParty")
	p, target := g.livePlayer(pid), g.livePlayer(targetID)
	if p == nil || target == nil || !p.CanSeeCreature(&target.Creature) || !p.CanSee(target.Position()) || target.inviting(p) {
		return
	}
	if target.party != nil {
		p.SendTextMessage(enums.MSG_INFO_DESCR, target.name+" is already in a party.")
		return
	}
	if p == target {
		return
	}
	if p.party != nil && (p.party.leader != p || p.inviting(target)) {
		return
	}
	if p.inviteBlocked() {
		return
	}
	if p.party == nil {
		p.party = &party{leader: p, memberIndex: make(map[*Player]struct{})}
		p.partyIcons(p)
	}
	s := p.party
	s.invites = append(s.invites, target)
	target.partyInvitations = append(target.partyInvitations, s)
	p.markInvite()
	text := target.name + " has been invited."
	if len(s.members) == 0 {
		text += " Open the party channel to communicate with your members."
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, text)
	target.SendTextMessage(enums.MSG_INFO_DESCR, p.name+" has invited you to "+p.partyPronoun()+" party.")
	p.partyIcons(target)
	target.partyIcons(p)
}

// PlayerJoinParty accepts the invitation from the selected party leader.
func (g *Game) PlayerJoinParty(pid, leaderID uint32) {
	g.assertOnQueue("PlayerJoinParty")
	p, leader := g.livePlayer(pid), g.livePlayer(leaderID)
	if p == nil || leader == nil || !leader.inviting(p) {
		return
	}
	if p.party != nil {
		p.SendTextMessage(enums.MSG_INFO_DESCR, "You are already in a party.")
		return
	}
	s := leader.party
	p.party = s
	s.members = append(s.members, p)
	s.memberIndex[p] = struct{}{}
	s.invites = slices.DeleteFunc(s.invites, func(target *Player) bool { return target == p })
	p.partyInvitations = slices.DeleteFunc(p.partyInvitations, func(candidate *party) bool { return candidate == s })
	s.broadcast(enums.MSG_INFO_DESCR, p.name+" has joined the party.", false)
	possessive := "'s"
	if strings.HasSuffix(leader.name, "s") {
		possessive = "'"
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, "You have joined "+leader.name+possessive+" party. Open the party channel to communicate with your companions.")
	s.updateShared()
	s.updateIcons(p)
}

// PlayerRevokePartyInvitation withdraws an outstanding party invitation.
func (g *Game) PlayerRevokePartyInvitation(pid, targetID uint32) {
	g.assertOnQueue("PlayerRevokePartyInvitation")
	p, target := g.livePlayer(pid), g.livePlayer(targetID)
	if p == nil || target == nil || !p.inviting(target) {
		return
	}
	target.SendTextMessage(enums.MSG_INFO_DESCR, p.name+" has revoked "+p.partyPronoun()+" invitation.")
	p.SendTextMessage(enums.MSG_INFO_DESCR, "Invitation for "+target.name+" has been revoked.")
	p.party.removeInvite(target)
}

// PlayerPassPartyLeadership transfers party leadership to a member.
func (g *Game) PlayerPassPartyLeadership(pid, targetID uint32) {
	g.assertOnQueue("PlayerPassPartyLeadership")
	p, target := g.livePlayer(pid), g.livePlayer(targetID)
	if p != nil && p != target && p.party != nil && p.party.leader == p && p.party.hasMember(target) {
		p.party.pass(target)
	}
}

// PlayerLeaveParty handles a player's request to leave the party.
func (g *Game) PlayerLeaveParty(pid uint32) {
	g.PlayerLeavePartyForced(pid, false)
}

// PlayerLeavePartyForced removes the player from the party, bypassing the in-fight check when forced.
func (g *Game) PlayerLeavePartyForced(pid uint32, forced bool) {
	g.assertOnQueue("PlayerLeaveParty")
	if p := g.livePlayer(pid); p != nil && p.party != nil && (!p.HasCondition(conditionInFight, anyConditionSubID) || forced) {
		p.party.leave(p)
	}
}

// PlayerSharePartyExperience lets an eligible party leader change the shared experience setting.
func (g *Game) PlayerSharePartyExperience(pid uint32, active bool) {
	g.assertOnQueue("PlayerSharePartyExperience")
	p := g.livePlayer(pid)
	if p == nil || p.party == nil || p.party.leader != p ||
		(!p.HasFlag(enums.PlayerFlag_NotGainInFight) && p.HasCondition(conditionInFight, anyConditionSubID)) {
		return
	}
	s := p.party
	if s.active == active {
		return
	}
	s.active = active
	if active {
		s.enabled = s.canShare()
		if s.enabled {
			p.SendTextMessage(enums.MSG_INFO_DESCR, "Shared Experience is now active.")
		} else {
			p.SendTextMessage(enums.MSG_INFO_DESCR, "Shared Experience has been activated, but some members of your party are inactive.")
		}
	} else {
		p.SendTextMessage(enums.MSG_INFO_DESCR, "Shared Experience has been deactivated.")
	}
	s.updateAllIcons()
}

func (s *party) highestLevel() uint32 {
	highest := s.leader.level
	for _, p := range s.members {
		highest = max(highest, p.level)
	}
	return highest
}

func (s *party) eligible(p *Player, highest uint32) bool {
	g := p.g
	if p.IsRemoved() || p.level < uint32(math.Ceil(float64(highest)*g.cfgDouble(config.PartyDifference))) ||
		!position.AreInRange3(uint16(g.cfgNum(config.PartyRadiusX)), uint16(g.cfgNum(config.PartyRadiusY)),
			uint16(g.cfgNum(config.PartyRadiusZ)), s.leader.Position(), p.Position()) {
		return false
	}
	ticks, active := s.activity[p]
	return active && g.now()-ticks <= int64(g.cfgNum(config.ExperienceShareActivity))
}

func (s *party) canShare() bool {
	highest := s.highestLevel()
	if len(s.members) == 0 || !s.eligible(s.leader, highest) {
		return false
	}
	for _, p := range s.members {
		if !s.eligible(p, highest) {
			return false
		}
	}
	return true
}

func (s *party) updateShared() {
	if s.active {
		if next := s.canShare(); next != s.enabled {
			s.enabled = next
			s.updateAllIcons()
		}
	}
}

func (s *party) clearPlayerPoints(p *Player) {
	if _, ok := s.activity[p]; !ok {
		return
	}
	delete(s.activity, p)
	s.updateShared()
}

func (p *Player) partyActivity(points int32) {
	if points <= 0 || p.party == nil {
		return
	}
	if p.party.activity == nil {
		p.party.activity = make(map[*Player]int64)
	}
	p.party.activity[p] = p.g.now()
	p.party.updateShared()
}

func (s *party) shieldHighestLevel() uint32 {
	if s.iconHighestLevel != nil {
		return *s.iconHighestLevel
	}
	return s.highestLevel()
}

func (p *Player) partyShieldFor(target *Player) enums.PartyShields {
	s := p.party
	if s != nil && (target == s.leader || s.hasMember(target)) {
		leader := target == s.leader
		switch {
		case !s.active:
			if leader {
				return enums.SHIELD_YELLOW
			}
			return enums.SHIELD_BLUE
		case s.enabled:
			if leader {
				return enums.SHIELD_YELLOW_SHAREDEXP
			}
			return enums.SHIELD_BLUE_SHAREDEXP
		case s.eligible(target, s.shieldHighestLevel()):
			if leader {
				return enums.SHIELD_YELLOW_NOSHAREDEXP
			}
			return enums.SHIELD_BLUE_NOSHAREDEXP
		default:
			if leader {
				return enums.SHIELD_YELLOW_NOSHAREDEXP_BLINK
			}
			return enums.SHIELD_BLUE_NOSHAREDEXP_BLINK
		}
	}
	if p.inviting(target) {
		return enums.SHIELD_WHITEBLUE
	}
	if target.inviting(p) {
		return enums.SHIELD_WHITEYELLOW
	}
	return enums.SHIELD_NONE
}
