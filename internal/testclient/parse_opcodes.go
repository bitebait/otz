// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "github.com/bitebait/otz/internal/position"

func (p *parser) sessionOpcode(op byte) {
	m, v := p.m, p.v
	switch op {
	case 0x1F:
		m.GetU16()
		m.GetU16()
		m.GetU8()
		p.add(Event{Op: op})
	case 0x1E:
		p.add(Event{Op: op})
	case 0x14:
		p.add(Event{Op: op, Text: m.GetString()})
	case 0x32:
		opc := m.GetU8()
		p.add(Event{Op: op, Dir: opc, Text: m.GetString()})
	case 0x0A:
		e := Event{Op: op, ID: m.GetU32()}
		m.GetU16() // 0x0032
		e.Flag = m.GetU8() != 0
		if m.Remaining() > 0 && m.PeekU8() == 0x0B { // Group rule violation flags.
			m.GetU8()
			m.Skip(20)
		}
		v.Self = e.ID
		p.add(e)
	case 0x16:
		p.add(Event{Op: op, Text: m.GetString(), Value: uint32(m.GetU8())})
	case 0x28: // No payload. The session now accepts only logout.
		v.Removed = true
		p.add(Event{Op: op})
	case 0x15:
		p.add(Event{Op: op, Text: m.GetString()})
	}
}

func (p *parser) mapOpcode(op byte) {
	m, v := p.m, p.v
	switch op {
	case 0x64:
		pos := m.GetPosition()
		v.Pos = pos
		v.Tiles = map[position.Position][]Thing{}
		v.CreaturePos = map[uint32]position.Position{}
		p.add(Event{Op: op, Pos: pos})
		p.mapDesc(int(pos.X)-8, int(pos.Y)-6, int(pos.Z), 18, 14)
	case 0x65, 0x66, 0x67, 0x68:
		p.add(Event{Op: op})
		p.slice(op)
	case 0xBE:
		p.add(Event{Op: op})
		p.floorUp()
	case 0xBF:
		p.add(Event{Op: op})
		p.floorDown()
	case 0x6A:
		e := Event{Op: op, Pos: m.GetPosition(), Stack: int(m.GetU8())}
		t := p.thing()
		e.Thing = &t
		v.insert(e.Pos, e.Stack, t)
		p.add(e)
	case 0x6B:
		e := Event{Op: op, Pos: m.GetPosition(), Stack: int(m.GetU8())}
		if m.PeekU16() == 0x0063 { // Creature turn.
			m.GetU16()
			e.ID = m.GetU32()
			e.Dir = m.GetU8()
			if c := v.Creatures[e.ID]; c != nil {
				c.Dir = e.Dir
			}
		} else {
			it := p.item()
			e.Thing = &Thing{Item: &it}
			v.replace(e.Pos, e.Stack, *e.Thing)
		}
		p.add(e)
	case 0x6C:
		e := Event{Op: op, Pos: m.GetPosition(), Stack: int(m.GetU8())}
		if t, ok := v.remove(e.Pos, e.Stack); ok && t.Creature != 0 {
			e.ID = t.Creature
			delete(v.CreaturePos, t.Creature)
		}
		p.add(e)
	case 0x6D:
		e := Event{Op: op, Old: m.GetPosition(), Stack: int(m.GetU8()), Pos: m.GetPosition()}
		p.move(&e)
		p.add(e)
	case 0x69:
		p.updateTile()
	}
}

func (p *parser) inventoryOpcode(op byte) {
	m, v := p.m, p.v
	switch op {
	case 0x6E:
		c := Container{ID: m.GetU8(), ClientID: m.GetU16(), Name: m.GetString(), Capacity: m.GetU8()}
		c.HasParent = m.GetU8() != 0
		n := int(m.GetU8())
		for i := 0; i < n && !m.Overrun(); i++ {
			c.Items = append(c.Items, p.item())
		}
		v.Containers[c.ID] = &c
		cp := c
		cp.Items = append([]Item(nil), c.Items...)
		p.add(Event{Op: op, CID: c.ID, Container: &cp})
	case 0x6F:
		e := Event{Op: op, CID: m.GetU8()}
		delete(v.Containers, e.CID)
		p.add(e)
	case 0x70: // New container items arrive at the front.
		e := Event{Op: op, CID: m.GetU8()}
		it := p.item()
		e.Item = &it
		if c := v.Containers[e.CID]; c != nil {
			c.Items = append([]Item{it}, c.Items...)
		}
		p.add(e)
	case 0x71:
		e := Event{Op: op, CID: m.GetU8(), Slot: int(m.GetU8())}
		it := p.item()
		e.Item = &it
		if c := v.Containers[e.CID]; c != nil && e.Slot < len(c.Items) {
			c.Items[e.Slot] = it
		}
		p.add(e)
	case 0x72:
		e := Event{Op: op, CID: m.GetU8(), Slot: int(m.GetU8())}
		if c := v.Containers[e.CID]; c != nil && e.Slot < len(c.Items) {
			c.Items = append(c.Items[:e.Slot:e.Slot], c.Items[e.Slot+1:]...)
		}
		p.add(e)
	case 0x78:
		e := Event{Op: op, Slot: int(m.GetU8())}
		it := p.item()
		e.Item = &it
		if e.Slot >= 0 && e.Slot < len(v.Inventory) {
			v.Inventory[e.Slot] = &it
		}
		p.add(e)
	case 0x79:
		e := Event{Op: op, Slot: int(m.GetU8())}
		if e.Slot >= 0 && e.Slot < len(v.Inventory) {
			v.Inventory[e.Slot] = nil
		}
		p.add(e)
	case 0x7A, 0x7B, 0x7C, 0x7D, 0x7E, 0x7F:
		p.commerce(op)
	}
}

func (p *parser) effectOpcode(op byte) {
	m, v := p.m, p.v
	switch op {
	case 0x8E: // Four zero bytes represent an invisible outfit.
		e := Event{Op: op, ID: m.GetU32()}
		o := p.outfit()
		e.Current = &o
		e.Flag = o == Outfit{}
		if c := v.Creatures[e.ID]; c != nil {
			c.Outfit = o
		}
		p.add(e)
	case 0x82:
		e := Event{Op: op, Value: uint32(m.GetU8()), Color: m.GetU8()}
		v.LightLevel, v.LightColor = uint8(e.Value), e.Color
		p.add(e)
	case 0x83:
		p.add(Event{Op: op, Pos: m.GetPosition(), Value: uint32(m.GetU8()) - 1})
	case 0x84:
		p.add(Event{Op: op, Pos: m.GetPosition(), Color: m.GetU8(), Text: m.GetString()})
	case 0x85: // Subtract one from the wire effect to recover the effect ID.
		e := Event{Op: op, Old: m.GetPosition(), Pos: m.GetPosition()}
		wire := m.GetU8()
		if wire == 0 && !m.Overrun() {
			p.fail("0x85 has effect 0 on the wire: the server always adds 1")
		}
		e.Value = uint32(wire) - 1
		p.add(e)
	case 0x86:
		p.add(Event{Op: op, ID: m.GetU32(), Color: m.GetU8()})
	case 0x8C:
		e := Event{Op: op, ID: m.GetU32(), Value: uint32(m.GetU8())}
		if c := v.Creatures[e.ID]; c != nil {
			c.Health = uint8(e.Value)
		}
		p.add(e)
	case 0x8D:
		p.add(Event{Op: op, ID: m.GetU32(), Value: uint32(m.GetU8()), Color: m.GetU8()})
	case 0x8F:
		e := Event{Op: op, ID: m.GetU32(), Value: uint32(m.GetU16())}
		if c := v.Creatures[e.ID]; c != nil {
			c.Speed = uint16(e.Value)
		}
		p.add(e)
	case 0x90:
		e := Event{Op: op, ID: m.GetU32(), Value: uint32(m.GetU8())}
		if c := v.Creatures[e.ID]; c != nil {
			c.Skull = uint8(e.Value)
		}
		p.add(e)
	case 0x91, 0x92:
		e := Event{Op: op, ID: m.GetU32(), Value: uint32(m.GetU8())}
		if c := v.Creatures[e.ID]; c != nil {
			if op == 0x91 {
				c.Shield = uint8(e.Value)
			} else {
				c.Blocking = e.Value != 0
			}
		}
		p.add(e)
	}
}

func (p *parser) playerOpcode(op byte) {
	m, v := p.m, p.v
	switch op {
	case 0xA0:
		s := Stats{Health: m.GetU16(), MaxHealth: m.GetU16(), Capacity: m.GetU32(), Experience: m.GetU32(),
			Level: m.GetU16(), LevelPercent: m.GetU8(), Mana: m.GetU16(), MaxMana: m.GetU16(),
			MagicLevel: m.GetU8(), MagicPercent: m.GetU8(), Soul: m.GetU8(), Stamina: m.GetU16()}
		v.Stats = s
		p.add(Event{Op: op, Stats: &s})
	case 0xA1:
		var s Skills
		for i := range s {
			s[i][0], s[i][1] = m.GetU8(), m.GetU8()
		}
		v.Skills = s
		p.add(Event{Op: op, Skills: &s})
	case 0xA2:
		e := Event{Op: op, Value: uint32(m.GetU16())}
		v.Icons = uint16(e.Value)
		p.add(e)
	case 0xA3:
		p.add(Event{Op: op, ID: m.GetU32()})
	case 0xB5:
		p.add(Event{Op: op, Dir: m.GetU8()})
	case 0xC8:
		cur := p.outfit()
		v.Outfit = &cur
		e := Event{Op: op, Current: &cur}
		n := int(m.GetU8())
		for i := 0; i < n && !m.Overrun(); i++ {
			e.Outfits = append(e.Outfits, OutfitChoice{LookType: m.GetU16(), Name: m.GetString(), Addons: m.GetU8()})
		}
		p.add(e)
	case 0xDC:
		p.add(Event{Op: op, Value: uint32(m.GetU8())})
	case 0xDD:
		p.add(Event{Op: op, Pos: m.GetPosition(), Value: uint32(m.GetU8()), Text: m.GetString()})
	case 0xF0:
		e := Event{Op: op}
		n := int(m.GetU16())
		for i := 0; i < n && !m.Overrun(); i++ {
			e.Quests = append(e.Quests, QuestEntry{ID: m.GetU16(), Name: m.GetString(), Complete: m.GetU8() != 0})
		}
		p.add(e)
	case 0xF1:
		e := Event{Op: op, ID: uint32(m.GetU16())}
		n := int(m.GetU8())
		for i := 0; i < n && !m.Overrun(); i++ {
			e.Missions = append(e.Missions, QuestMission{Name: m.GetString(), Description: m.GetString()})
		}
		p.add(e)
	}
}

func (p *parser) socialOpcode(op byte) {
	m, v := p.m, p.v
	switch op {
	case 0xAA:
		p.speech()
	case 0xAB:
		e := Event{Op: op}
		n := int(m.GetU8())
		for i := 0; i < n && !m.Overrun(); i++ {
			e.Channels = append(e.Channels, ChannelInfo{ID: m.GetU16(), Name: m.GetString()})
		}
		p.add(e)
	case 0xAC, 0xB2:
		e := Event{Op: op, Channel: m.GetU16(), Name: m.GetString()}
		if !m.Overrun() {
			v.Channels[e.Channel] = e.Name
		}
		p.add(e)
	case 0xAD, 0xAF, 0xB0:
		p.add(Event{Op: op, Name: m.GetString()})
	case 0xAE: // Report speech follows the channel ID in the same frame.
		e := Event{Op: op, Channel: m.GetU16()}
		if _, ok := v.Channels[e.Channel]; !ok && !m.Overrun() {
			v.Channels[e.Channel] = ""
		}
		p.add(e)
	case 0xB1:
		p.add(Event{Op: op})
	case 0xB3:
		e := Event{Op: op, Channel: m.GetU16()}
		if !m.Overrun() {
			delete(v.Channels, e.Channel)
		}
		p.add(e)
	case 0x96: // The u16 is maxLen for writable text or the text length otherwise.
		e := Event{Op: op, ID: m.GetU32()}
		it := Item{ClientID: m.GetU16()}
		e.Item = &it
		e.Value = uint32(m.GetU16())
		e.Text, e.Writer, e.Date = m.GetString(), m.GetString(), m.GetString()
		p.add(e)
	case 0x97: // The list selector is always zero.
		e := Event{Op: op, Value: uint32(m.GetU8())}
		e.ID = m.GetU32()
		e.Text = m.GetString()
		p.add(e)
	case 0xB4:
		p.add(Event{Op: op, Class: m.GetU8(), Text: m.GetString()})
	case 0xD2:
		e := Event{Op: op, ID: m.GetU32(), Name: m.GetString(), Flag: m.GetU8() != 0}
		v.VIP[e.ID] = VIPEntry{Name: e.Name, Online: e.Flag}
		p.add(e)
	case 0xD3, 0xD4:
		e := Event{Op: op, ID: m.GetU32(), Flag: op == 0xD3}
		if entry, exists := v.VIP[e.ID]; exists {
			entry.Online = e.Flag
			v.VIP[e.ID] = entry
		}
		p.add(e)
	}
}
