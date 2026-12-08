// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"encoding/binary"

	"github.com/bitebait/otz/internal/position"
)

// Attack uses ID zero to clear the target.
func (g *Game) Attack(id uint32) error { return g.target(0xA1, id) }

// Follow sends the 0xA2 follow request.
func (g *Game) Follow(id uint32) error { return g.target(0xA2, id) }

// InviteParty sends the 0xA3 party invite.
func (g *Game) InviteParty(id uint32) error { return g.target(0xA3, id) }

// JoinParty sends the 0xA4 party join.
func (g *Game) JoinParty(id uint32) error { return g.target(0xA4, id) }

// RevokeParty sends the 0xA5 party revoke.
func (g *Game) RevokeParty(id uint32) error { return g.target(0xA5, id) }

// PassParty sends the 0xA6 party leadership pass.
func (g *Game) PassParty(id uint32) error { return g.target(0xA6, id) }

// LeaveParty sends the 0xA7 request to leave the party.
func (g *Game) LeaveParty() error { return g.Raw(0xA7) }

// RemoveVIP sends the 0xDD request to remove one VIP entry.
func (g *Game) RemoveVIP(guid uint32) error { return g.target(0xDD, guid) }

// RequestQuests sends the 0xF0 quest-list request.
func (g *Game) RequestQuests() error { return g.Raw(0xF0) }

// RequestOutfit sends the 0xD2 outfit-window request.
func (g *Game) RequestOutfit() error { return g.Raw(0xD2) }

func (g *Game) target(op byte, id uint32) error {
	return g.Raw(binary.LittleEndian.AppendUint32([]byte{op}, id)...)
}

// SharePartyExperience sends the 0xA8 shared-experience switch.
func (g *Game) SharePartyExperience(on bool) error {
	return g.Raw(0xA8, boolByte(on), 0)
}

// AddVIP sends the 0xDC request to add a player to the VIP list.
func (g *Game) AddVIP(name string) error {
	return g.Raw(append([]byte{0xDC}, str(name)...)...)
}

// RotateItem sends the 0x85 rotate request.
func (g *Game) RotateItem(pos position.Position, sprite uint16, stack int8) error {
	b := binary.LittleEndian.AppendUint16(putPos([]byte{0x85}, pos), sprite)
	return g.Raw(append(b, byte(stack))...)
}

// SetOutfit sends the 0xD3 outfit selection.
func (g *Game) SetOutfit(o Outfit) error {
	b := binary.LittleEndian.AppendUint16([]byte{0xD3}, o.LookType)
	return g.Raw(append(b, o.Head, o.Body, o.Legs, o.Feet, o.Addons)...)
}

// RequestQuest sends the 0xF1 request for one quest.
func (g *Game) RequestQuest(id uint16) error {
	return g.Raw(binary.LittleEndian.AppendUint16([]byte{0xF1}, id)...)
}

// RuleViolation sends the 0xE7 gamemaster report.
func (g *Game) RuleViolation(target string, reason, action uint8, comment, statement string, id uint16, ipBan bool) error {
	b := append([]byte{0xE7}, str(target)...)
	b = append(b, reason, action)
	b = append(b, str(comment)...)
	b = append(b, str(statement)...)
	b = binary.LittleEndian.AppendUint16(b, id)
	return g.Raw(append(b, boolByte(ipBan))...)
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// QuestEntry is one row of the quest list.
type QuestEntry struct {
	ID       uint16
	Name     string
	Complete bool
}

// QuestMission is one mission name and description.
type QuestMission struct {
	Name, Description string
}
