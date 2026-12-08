// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"fmt"
	"math"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

func (s *Session) parseExtra(c *server.Conn, m *netmsg.NetworkMessage, pid uint32, op uint8) {
	if op == 0xE8 {
		s.parseDebugAssertion(c, m)
		return
	}
	task := s.decodeExtraTask(m, pid, op)
	if m.Overrun() {
		c.CloseWith(server.CloseDecodeInvalid)
		return
	}
	if task != nil {
		s.postPlayerTask(pid, op == 0x85, task)
	}
}

func (s *Session) decodeExtraTask(m *netmsg.NetworkMessage, pid uint32, op uint8) dispatch.Task {
	cmds := s.d.Cmds
	switch op {
	case 0x85:
		pos, sprite, stack := m.GetPosition(), m.GetU16(), int16(m.GetI8())
		return func() { cmds.PlayerRotateItem(pid, pos, sprite, stack) }
	case 0xA2, 0xA3, 0xA4, 0xA5, 0xA6, 0xA7, 0xA8:
		return s.decodePartyTask(m, pid, op)
	case 0xC9:
		m.GetPosition()
	case 0xD2:
		return s.outfitTask(pid, true, enums.Outfit{})
	case 0xD3:
		o := enums.Outfit{LookType: m.GetU16(), LookHead: m.GetU8(), LookBody: m.GetU8(),
			LookLegs: m.GetU8(), LookFeet: m.GetU8(), LookAddons: m.GetU8()}
		return s.outfitTask(pid, false, o)
	case 0xDC:
		name := m.GetString()
		if len(name) <= 32 { // A VIP name is limited to 32 bytes.
			source := s.nameSource()
			return func() { cmds.PlayerAddVIPFrom(pid, name, source) }
		}
	case 0xDD:
		guid := m.GetU32()
		return func() { cmds.PlayerRemoveVIP(pid, guid) }
	case 0xE7:
		req := world.RuleViolationRequest{Target: m.GetString(), Reason: m.GetU8(), Action: m.GetU8(),
			Comment: m.GetString(), Statement: m.GetString(), StatementID: m.GetU16(), IPBan: m.GetU8() != 0}
		source := s.nameSource()
		return func() { cmds.PlayerViolationWindowFrom(pid, s, req, source) }
	case 0xF0:
		return func() { cmds.PlayerQuestLog(pid) }
	case 0xF1:
		quest := m.GetU16()
		return func() { cmds.PlayerQuestLine(pid, quest) }
	}
	return nil
}

func (s *Session) decodePartyTask(m *netmsg.NetworkMessage, pid uint32, op uint8) dispatch.Task {
	cmds := s.d.Cmds
	switch op {
	case 0xA2:
		target := m.GetU32()
		return func() { cmds.PlayerFollow(pid, target) }
	case 0xA3:
		target := m.GetU32()
		return func() { cmds.PlayerInviteToParty(pid, target) }
	case 0xA4:
		target := m.GetU32()
		return func() { cmds.PlayerJoinParty(pid, target) }
	case 0xA5:
		target := m.GetU32()
		return func() { cmds.PlayerRevokePartyInvitation(pid, target) }
	case 0xA6:
		target := m.GetU32()
		return func() { cmds.PlayerPassPartyLeadership(pid, target) }
	case 0xA7:
		return func() { cmds.PlayerLeaveParty(pid) }
	case 0xA8:
		// The second byte is read but ignored by r3777.
		active := m.GetU8() != 0
		if m.Remaining() >= 1 {
			m.GetU8()
		}
		return func() { cmds.PlayerSharePartyExperience(pid, active) }
	}
	return nil
}

func (s *Session) outfitTask(pid uint32, request bool, received enums.Outfit) dispatch.Task {
	return func() {
		p := s.player
		cfg := s.d.Config.Load()
		if p == nil || p.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) && cfg.Bool(config.DisableOutfitsPrivileged) {
			return
		}
		look, colors, addons := cfg.Bool(config.AllowChangeoutfit), cfg.Bool(config.AllowChangecolors), cfg.Bool(config.AllowChangeaddons)
		if request {
			if look || colors || addons {
				s.d.Cmds.PlayerRequestOutfit(pid)
			}
			return
		}
		if !look && !colors {
			return
		}
		o := p.DefaultOutfit()
		if look {
			o.LookType = received.LookType
		}
		if colors {
			const maxOutfitColor = 132
			if cfg.NetworkShieldOptIn().EnforceOutfitColorMax &&
				max(received.LookHead, received.LookBody, received.LookLegs, received.LookFeet) > maxOutfitColor {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				return
			}
			o.LookHead, o.LookBody, o.LookLegs, o.LookFeet = received.LookHead, received.LookBody, received.LookLegs, received.LookFeet
		}
		if addons {
			o.LookAddons = received.LookAddons
		}
		s.d.Cmds.PlayerChangeOutfit(pid, o)
	}
}

func (s *Session) parseDebugAssertion(c *server.Conn, m *netmsg.NetworkMessage) {
	if s.debugAssertSent {
		return
	}
	var lines [4]string
	for i := range lines {
		lines[i] = m.GetString()
	}
	if m.Overrun() {
		c.CloseWith(server.CloseDecodeInvalid)
		return
	}
	s.debugAssertSent = true
	when, loginName := textlog.FormatDate(s.d.Now()), s.charName
	s.post(func() {
		name := loginName
		if s.player != nil {
			name = s.player.Name()
		}
		c.Log().IFile(textlog.LogFileAssertions, fmt.Sprintf("----- %s - %s (%s) -----\n%s\n\n",
			when, name, server.IPString(c.IP()), strings.Join(lines[:], "\n")), false)
	})
}

func (s *Session) parseViewer(c *server.Conn, msg *netmsg.NetworkMessage, op uint8) {
	switch op {
	case 0x14:
		s.post(func() { s.d.Cmds.ViewerLogout(s) })
	case 0x96:
		s.parseSay(c, msg, s.pid.Load())
	case 0x1E:
		s.post(func() { s.d.Cmds.ViewerPing(s) })
	case 0x97:
		s.post(func() { s.d.Cmds.ViewerRequestChannels(s) })
	case 0xAA:
		s.post(func() { s.d.Cmds.ViewerOpenChannel(s) })
	default:
		s.postCancelWalk()
	}
}

// AcceptViewer marks the session as a cast spectator and attaches it to the owner.
func (s *Session) AcceptViewer(ownerID uint32) {
	s.viewer.Store(true)
	s.Accept(ownerID, false)
}

// SendWaitingList sends the retry delay in seconds before closing.
func (s *Session) SendWaitingList(slot uint32, retry uint8) {
	m := netmsg.GetOutputMessage()
	m.PutU8(0x16)
	switch slot := int32(slot); {
	case slot == 0:
		m.PutString("Too many players online.\nYou are awaiting connection...")
	case slot < 0: // WaitingList::getSlot returns int32 and uses -1 for a missing entry.
		m.PutString("Too many players online.\nYou are at unknown place on the waiting list.")
	default:
		m.PutString(fmt.Sprintf("Too many players online.\nYou are at %d place on the waiting list.", slot))
	}
	m.PutU8(retry)
	s.conn.Send(m)
	s.conn.CloseWith(server.CloseLoginReject)
}

// SendCreatureShield sends the party shield this player assigns to a visible creature.
func (s *Session) SendCreatureShield(c *world.Creature) {
	if s.player != nil && s.canSeeCreature(c) {
		if m := s.out(); m != nil {
			m.PutU8(0x91)
			m.PutU32(c.ID())
			m.PutU8(uint8(s.player.PartyShield(c)))
		}
	}
}

// SendCreatureImpassable tells the client whether a visible creature blocks the player.
func (s *Session) SendCreatureImpassable(c *world.Creature) {
	if s.player != nil && s.canSeeCreature(c) {
		if m := s.out(); m != nil {
			m.PutU8(0x92)
			m.PutU32(c.ID())
			m.PutU8(b2u(!s.player.CanWalkthrough(c)))
		}
	}
}

// SendVIPLogIn marks one VIP entry online.
func (s *Session) SendVIPLogIn(guid uint32) { s.sendVIPPresence(0xD3, guid) }

// SendVIPLogOut marks one VIP entry offline.
func (s *Session) SendVIPLogOut(guid uint32) { s.sendVIPPresence(0xD4, guid) }

func (s *Session) sendVIPPresence(op uint8, guid uint32) {
	if m := s.out(); m != nil {
		m.PutU8(op)
		m.PutU32(guid)
	}
}

// SendQuestLog sends the quest list. Entries that do not fit in the frame are omitted.
func (s *Session) SendQuestLog(quests []world.QuestEntry) {
	if m := s.outWithSpace(3); m != nil {
		quests = netmsg.FittingPrefix(m, quests, math.MaxUint16, 3, func(q world.QuestEntry) (int, bool) {
			return netmsg.StringFieldsSize(3, m.EncodeText(q.Name))
		})
		m.PutU8(0xF0)
		m.PutU16(uint16(len(quests)))
		for _, q := range quests {
			m.PutU16(q.ID)
			m.PutString(m.EncodeText(q.Name))
			m.PutU8(b2u(q.Complete))
		}
	}
}

// SendQuestLine sends the missions of one quest. Entries that do not fit in the frame are omitted.
func (s *Session) SendQuestLine(questID uint16, missions []world.QuestMission) {
	if m := s.outWithSpace(4); m != nil {
		missions = netmsg.FittingPrefix(m, missions, math.MaxUint8, 4, func(q world.QuestMission) (int, bool) {
			return netmsg.StringFieldsSize(0, m.EncodeText(q.Name), m.EncodeText(q.Description))
		})
		m.PutU8(0xF1)
		m.PutU16(questID)
		m.PutU8(uint8(len(missions)))
		for _, q := range missions {
			m.PutString(m.EncodeText(q.Name))
			m.PutString(m.EncodeText(q.Description))
		}
	}
}

// SendTutorial shows one tutorial.
func (s *Session) SendTutorial(id uint8) {
	if m := s.out(); m != nil {
		m.PutU8(0xDC)
		m.PutU8(id)
	}
}

// SendMapMarker adds one mark on the minimap.
func (s *Session) SendMapMarker(pos position.Position, mark uint8, description string) {
	if m := s.out(); m != nil {
		m.PutU8(0xDD)
		m.PutPosition(pos)
		m.PutU8(mark)
		m.PutText(description)
	}
}

func (s *Session) putStatement(m *netmsg.OutputMessage, speaker speakView, class enums.SpeakClasses, text string,
	channel uint16, pos *position.Position, now, since uint32) {
	id, emission, ok := putSpeak(m, speaker, class, text, channel, pos, s.d.Cmds.ReserveStatementID, now, since)
	if ok && speaker.IsPlayer {
		s.statements = append(s.statements, pendingStatement{id: id, emission: emission})
	}
}

// SendViewerSay writes a spectator's speech on the owner's session.
func (s *Session) SendViewerSay(owner *world.Player, name string, class enums.SpeakClasses, text string, channelID uint16) {
	if m := s.out(); m != nil {
		view := speakOf(&owner.Creature)
		view.Name, view.Viewer, view.NoLevel = name, true, true
		s.putStatement(m, view, class, text, channelID, nil, uint32(world.StatusMillis(s.d.Now())/1000), 0)
	}
}
