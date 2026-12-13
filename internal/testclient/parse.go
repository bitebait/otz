// SPDX-License-Identifier: GPL-3.0-or-later

// An empty-tile marker covers n tiles after a tile or n+1 at the start of a description.

package testclient

import (
	"fmt"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
)

const tileStackLimit = 10

// ItemKind supplies metadata from Tibia.dat that is absent from the wire.
type ItemKind struct{ HasCount, Ground, OnTop bool }

// A nil ItemInfo treats all items as having no count byte.
type ItemInfo func(clientID uint16) ItemKind

// View is the decoded map, inventory, and status.
type View struct {
	Self        uint32
	Pos         position.Position
	Creatures   map[uint32]*Creature
	CreaturePos map[uint32]position.Position
	Tiles       map[position.Position][]Thing
	Inventory   [13]*Item // Slot indices range from 1 to 10.
	Stats       Stats
	Skills      Skills
	Icons       uint16
	LightLevel  uint8
	LightColor  uint8
	VIP         map[uint32]VIPEntry
	Outfit      *Outfit
	Containers  map[uint8]*Container
	Removed     bool // After 0x28, the server accepts only logout.
	Channels    map[uint16]string

	moveFrom   position.Position
	moved      bool
	shiftPos   bool    // A floor opcode in this packet changed Z, so a later row is another step.
	specials   int     // Map edges that still use the old origin after 0xBE or 0xBF.
	specialOps [2]byte // West and north after ascending. East and south after descending.
}

// VIPEntry is one VIP name and online flag.
type VIPEntry struct {
	Name   string
	Online bool
}

func newView() *View {
	return &View{
		Creatures:   map[uint32]*Creature{},
		CreaturePos: map[uint32]position.Position{},
		Tiles:       map[position.Position][]Thing{},
		VIP:         map[uint32]VIPEntry{},
		Containers:  map[uint8]*Container{},
		Channels:    map[uint16]string{},
	}
}

// ThingsAt returns a copy of the tile stack.
func (v *View) ThingsAt(p position.Position) []Thing { return append([]Thing(nil), v.Tiles[p]...) }

type parser struct {
	m    *netmsg.NetworkMessage
	v    *View
	info ItemInfo
	skip int // Empty tiles remaining in the current map run.
	err  error
	evs  []Event
}

func (p *parser) kind(cid uint16) ItemKind {
	if p.info == nil {
		return ItemKind{}
	}
	return p.info(cid)
}

func (p *parser) fail(format string, a ...any) {
	if p.err == nil {
		p.err = fmt.Errorf("testclient: "+format, a...)
	}
}

func parsePayload(payload []byte, v *View, info ItemInfo) ([]Event, error) {
	p := &parser{m: netmsg.NewNetworkMessage(), v: v, info: info}
	copy(p.m.BodyBuffer(), payload)
	p.m.SetReceived(len(payload))
	v.moved, v.specials, v.shiftPos = false, 0, false
	for p.m.Remaining() > 0 && p.err == nil {
		op := p.m.PeekU8() // A failed read can occur before an event is emitted.
		if !p.opcode() {
			break
		}
		if p.m.Overrun() {
			p.fail("packet truncated at opcode 0x%02X", op)
		}
	}
	return p.evs, p.err
}

func (p *parser) add(e Event) *Event {
	p.evs = append(p.evs, e)
	return &p.evs[len(p.evs)-1]
}

func (p *parser) opcode() bool {
	op := p.m.GetU8()
	switch op {
	case 0x1F, 0x1E, 0x14, 0x32, 0x0A, 0x16, 0x28, 0x15:
		p.sessionOpcode(op)
	case 0x64, 0x65, 0x66, 0x67, 0x68, 0xBE, 0xBF, 0x6A, 0x6B, 0x6C, 0x6D, 0x69:
		p.mapOpcode(op)
	case 0x6E, 0x6F, 0x70, 0x71, 0x72, 0x78, 0x79, 0x7A, 0x7B, 0x7C, 0x7D, 0x7E, 0x7F:
		p.inventoryOpcode(op)
	case 0x8E, 0x82, 0x83, 0x84, 0x85, 0x86, 0x8C, 0x8D, 0x8F, 0x90, 0x91, 0x92:
		p.effectOpcode(op)
	case 0xA0, 0xA1, 0xA2, 0xA3, 0xB5, 0xC8, 0xDC, 0xDD, 0xF0, 0xF1:
		p.playerOpcode(op)
	case 0xAA, 0xAB, 0xAC, 0xB2, 0xAD, 0xAF, 0xB0, 0xAE, 0xB1, 0xB3, 0x96, 0x97, 0xB4, 0xD2, 0xD3, 0xD4:
		p.socialOpcode(op)
	default:
		p.add(Event{Op: op, Raw: []byte(p.m.GetRaw())})
		p.fail("unknown outgoing opcode: 0x%02X", op)
		return false
	}
	return true
}

func (p *parser) speech() {
	m := p.m
	e := Event{Op: 0xAA, ID: m.GetU32(), Name: m.GetString(), Level: m.GetU16(), Class: m.GetU8()}
	switch e.Class {
	case 1, 2, 3, 0x13, 0x14, 5: // Speech classes that carry a position.
		e.Pos = m.GetPosition()
	case 7, 8, 0x0F, 0x0D, 0x11:
		e.Channel = m.GetU16()
	case 9: // Rule-violation speech carries a statement id.
		e.Value = m.GetU32()
	}
	e.Text = m.GetString()
	p.add(e)
}

func (p *parser) outfit() Outfit {
	m := p.m
	o := Outfit{LookType: m.GetU16()}
	if o.LookType != 0 {
		o.Head, o.Body, o.Legs, o.Feet, o.Addons = m.GetU8(), m.GetU8(), m.GetU8(), m.GetU8(), m.GetU8()
	} else {
		o.LookTypeEx = m.GetU16()
	}
	return o
}

func (p *parser) item() Item {
	cid := p.m.GetU16()
	return p.itemOf(cid)
}

func (p *parser) itemOf(cid uint16) Item {
	it := Item{ClientID: cid}
	if p.kind(cid).HasCount {
		it.HasCount = true
		it.Count = p.m.GetU8()
	}
	return it
}

func (p *parser) thing() Thing {
	m, v := p.m, p.v
	id := m.GetU16()
	switch id {
	case 0x61, 0x62:
		var c *Creature
		if id == 0x61 {
			m.GetU32() // Evicted creature ID.
			cid := m.GetU32()
			c = &Creature{ID: cid, Name: m.GetString()}
			v.Creatures[cid] = c
		} else {
			cid := m.GetU32()
			if c = v.Creatures[cid]; c == nil {
				c = &Creature{ID: cid}
				v.Creatures[cid] = c
			}
		}
		c.Health, c.Dir = m.GetU8(), m.GetU8()
		c.Outfit = p.outfit()
		c.LightLevel, c.LightColor = m.GetU8(), m.GetU8()
		c.Speed = m.GetU16()
		c.Skull, c.Shield = m.GetU8(), m.GetU8()
		if id == 0x61 {
			c.Emblem = m.GetU8()
		}
		c.Blocking = m.GetU8() != 0
		return Thing{Creature: c.ID}
	}
	it := p.itemOf(id)
	return Thing{Item: &it}
}

func (p *parser) mapDesc(x, y, z, w, h int) {
	p.skip = 0
	startz, endz, zstep := 7, 0, -1
	if z > 7 {
		startz, endz, zstep = z-2, min(15, z+2), 1
	}
	for nz := startz; nz != endz+zstep; nz += zstep {
		p.floor(x, y, nz, w, h, z-nz)
	}
}

func (p *parser) floor(x, y, nz, w, h, off int) {
	m, v := p.m, p.v
	for nx := 0; nx < w; nx++ {
		for ny := 0; ny < h; ny++ {
			if p.err != nil {
				return
			}
			pos := position.Position{X: uint16(x + nx + off), Y: uint16(y + ny + off), Z: uint16(nz)}
			if p.skip > 0 {
				p.skip--
				delete(v.Tiles, pos)
				continue
			}
			if m.PeekU16() >= 0xFF00 { // The marker covers this tile and the next n tiles.
				p.skip = int(m.GetU16() & 0xFF)
				delete(v.Tiles, pos)
				continue
			}
			var things []Thing
			for m.Remaining() >= 2 && m.PeekU16() < 0xFF00 {
				t := p.thing()
				things = append(things, t)
				if t.Creature != 0 {
					v.CreaturePos[t.Creature] = pos
				}
				if len(things) > tileStackLimit || m.Overrun() {
					p.fail("too many things on tile %v", pos)
					return
				}
			}
			v.Tiles[pos] = things
			if m.Remaining() < 2 {
				p.fail("map description truncated at %v", pos)
				return
			}
			p.skip = int(m.GetU16() & 0xFF)
		}
	}
}

// The two edges after a floor change still use the old origin.
func (p *parser) slice(op byte) {
	v := p.v
	cur := v.Pos
	z := int(cur.Z)
	ox, oy := int(v.moveFrom.X), int(v.moveFrom.Y)
	if !v.moved { // Without 0x6D, the current position is the origin.
		ox, oy = int(cur.X), int(cur.Y)
	}
	nx, ny := int(cur.X), int(cur.Y)
	special := false
	if v.specials > 0 && op == v.specialOps[2-v.specials] {
		special = true
		v.specials--
	}
	// The pair that repairs the floor change is not a step. A row after that pair is.
	if v.shiftPos && !special {
		switch op {
		case 0x65:
			v.Pos.Y--
		case 0x66:
			v.Pos.X++
		case 0x67:
			v.Pos.Y++
		case 0x68:
			v.Pos.X--
		}
		cur = v.Pos
		z, nx, ny = int(cur.Z), int(cur.X), int(cur.Y)
	}
	switch op {
	case 0x65:
		if special {
			p.mapDesc(ox-8, oy-6, z, 18, 1)
		} else {
			p.mapDesc(ox-8, ny-6, z, 18, 1)
		}
	case 0x67:
		if special {
			p.mapDesc(ox-8, oy+7, z, 18, 1)
		} else {
			p.mapDesc(ox-8, ny+7, z, 18, 1)
		}
	case 0x66:
		if special {
			p.mapDesc(ox+9, oy-1-6, z, 1, 14)
		} else {
			p.mapDesc(nx+9, ny-6, z, 1, 14)
		}
	case 0x68:
		if special {
			p.mapDesc(ox-8, oy+1-6, z, 1, 14)
		} else {
			p.mapDesc(nx-8, ny-6, z, 1, 14)
		}
	}
}

func (p *parser) floorUp() {
	v := p.v
	v.specials, v.specialOps = 2, [2]byte{0x68, 0x65}
	// A step that stays on this floor shares the packet with the stairs.
	// Only a 0x6D that already changed Z accounts for the ascent.
	floorSet := v.moved && v.moveFrom.Z != v.Pos.Z
	newZ := int(v.Pos.Z)
	if !floorSet {
		newZ = int(v.Pos.Z) - 1
		v.Pos.Z = uint16(newZ)
		v.shiftPos = true
	}
	ox, oy := int(v.moveFrom.X), int(v.moveFrom.Y)
	oz := newZ + 1
	if floorSet {
		oz = int(v.moveFrom.Z)
	} else {
		// Rows after this opcode still read moveFrom. They belong to the
		// position before the floor change, not to an earlier step.
		v.moveFrom.X, v.moveFrom.Y = v.Pos.X, v.Pos.Y
		ox, oy = int(v.Pos.X), int(v.Pos.Y)
	}
	p.skip = 0
	switch {
	case newZ == 7: // Arriving at the surface exposes floors 5 through 0.
		for i, nz := 0, 5; nz >= 0; nz, i = nz-1, i+1 {
			p.floor(ox-8, oy-6, nz, 18, 14, 3+i)
		}
	case newZ > 7:
		p.floor(ox-8, oy-6, oz-3, 18, 14, 3)
	}
}

func (p *parser) floorDown() {
	v := p.v
	v.specials, v.specialOps = 2, [2]byte{0x66, 0x67}
	// Descending from 7 to 8 has no 0x6D. A same-floor step earlier in the
	// packet must not hide that change, or the next step never matches.
	floorSet := v.moved && v.moveFrom.Z != v.Pos.Z
	newZ := int(v.Pos.Z)
	var oldZ int
	ox, oy := int(v.moveFrom.X), int(v.moveFrom.Y)
	if floorSet {
		oldZ = int(v.moveFrom.Z)
	} else {
		newZ = int(v.Pos.Z) + 1
		oldZ = int(v.Pos.Z)
		v.Pos.Z = uint16(newZ)
		v.shiftPos = true
		// Rows after this opcode still read moveFrom. They belong to the
		// position before the floor change, not to an earlier step.
		v.moveFrom.X, v.moveFrom.Y = v.Pos.X, v.Pos.Y
		ox, oy = int(v.Pos.X), int(v.Pos.Y)
	}
	p.skip = 0
	switch {
	case newZ == 8:
		for i := 0; i < 3; i++ {
			p.floor(ox-8, oy-6, newZ+i, 18, 14, -1-i)
		}
	case newZ > oldZ && newZ > 8 && newZ < 14:
		p.floor(ox-8, oy-6, newZ+2, 18, 14, -3)
	}
}

// A present tile ends with 00 FF. An absent tile uses 01 FF.
func (p *parser) updateTile() {
	m, v := p.m, p.v
	e := Event{Op: 0x69, Pos: m.GetPosition()}
	var things []Thing
	for m.Remaining() >= 2 && m.PeekU16() < 0xFF00 && !m.Overrun() {
		t := p.thing()
		things = append(things, t)
		if len(things) > tileStackLimit || m.Overrun() {
			p.fail("too many things in 0x69 at %v", e.Pos)
			return
		}
	}
	if m.Remaining() < 2 {
		p.fail("0x69 truncated at %v", e.Pos)
		return
	}
	switch mark := m.GetU16(); {
	case mark == 0xFF00:
	case mark == 0xFF01 && len(things) == 0:
		e.Flag = true
	default:
		p.fail("0x69 has marker %#04x after %d things at %v", mark, len(things), e.Pos)
		return
	}
	for _, old := range v.Tiles[e.Pos] {
		if old.Creature != 0 && v.CreaturePos[old.Creature] == e.Pos {
			delete(v.CreaturePos, old.Creature)
		}
	}
	if e.Flag {
		delete(v.Tiles, e.Pos)
	} else {
		v.Tiles[e.Pos] = things
		for _, t := range things {
			if t.Creature != 0 {
				v.CreaturePos[t.Creature] = e.Pos
			}
		}
	}
	e.Things = append([]Thing(nil), things...)
	p.add(e)
}

func (v *View) insert(pos position.Position, stack int, t Thing) {
	list := v.Tiles[pos]
	if stack < 0 || stack > len(list) {
		stack = len(list)
	}
	list = append(list, Thing{})
	copy(list[stack+1:], list[stack:])
	list[stack] = t
	v.Tiles[pos] = list
	if t.Creature != 0 {
		v.CreaturePos[t.Creature] = pos
	}
}

func (v *View) replace(pos position.Position, stack int, t Thing) {
	if list := v.Tiles[pos]; stack >= 0 && stack < len(list) {
		list[stack] = t
	}
}

func (v *View) remove(pos position.Position, stack int) (Thing, bool) {
	list := v.Tiles[pos]
	if stack < 0 || stack >= len(list) {
		return Thing{}, false
	}
	t := list[stack]
	v.Tiles[pos] = append(list[:stack:stack], list[stack+1:]...)
	return t, true
}

// selfMoveFollowup is the first opcode after the local player's 0x6D.
// A floor change is written before any row. A diagonal step starts with
// the north or south row. Zero means the position did not change.
func selfMoveFollowup(old, next position.Position) byte {
	switch {
	case next.Z > old.Z:
		return 0xBF
	case next.Z < old.Z:
		return 0xBE
	case old.Y > next.Y:
		return 0x65
	case old.Y < next.Y:
		return 0x67
	case old.X < next.X:
		return 0x66
	case old.X > next.X:
		return 0x68
	default:
		return 0
	}
}

func (p *parser) move(e *Event) {
	v := p.v
	// Peeking with nothing left sets Overrun and rejects a packet that ends on 0x6D.
	selfFollows := p.m.Remaining() > 0 && p.m.PeekU8() == selfMoveFollowup(e.Old, e.Pos)
	var (
		t    Thing
		ok   bool
		self bool
	)
	if selfFollows {
		t, ok, self = v.takeLocalPlayer(e.Old, e.Stack)
	} else {
		t, ok = v.remove(e.Old, e.Stack)
		self = ok && t.Creature != 0 && t.Creature == v.Self
		if !ok && e.Old == v.Pos { // On an unknown tile, only the local player can account for the movement.
			self = true
			t = Thing{Creature: v.Self}
		}
	}
	if !ok && !self {
		return
	}
	if t.Creature != 0 {
		v.insert(e.Pos, p.arrivalIndex(e.Pos), t)
	}
	if self {
		v.moveFrom, v.moved = e.Old, true
		v.Pos = e.Pos
		// 0x6D already places the player. A later row is that step's edge,
		// not another step left over from a floor change earlier in the packet.
		v.shiftPos = false
	}
}

// takeLocalPlayer removes the local player from the tile they stepped off.
// The named index can point at someone else after the stack drifts, whether
// the tile is still full or has since dropped below the visible limit. When
// the player is not on that tile, the named occupant stays put.
func (v *View) takeLocalPlayer(pos position.Position, stack int) (Thing, bool, bool) {
	list := v.Tiles[pos]
	if v.Self == 0 {
		t, ok := v.remove(pos, stack)
		return t, ok, false
	}
	if stack >= 0 && stack < len(list) && list[stack].Creature == v.Self {
		t, ok := v.remove(pos, stack)
		return t, ok, ok
	}
	for i, thing := range list {
		if thing.Creature == v.Self {
			t, ok := v.remove(pos, i)
			return t, ok, ok
		}
	}
	return Thing{Creature: v.Self}, false, true
}

// Insert creatures after ground and top items, before other creatures.
func (p *parser) arrivalIndex(pos position.Position) int {
	i := 0
	for _, t := range p.v.Tiles[pos] {
		if t.Item == nil {
			break
		}
		k := p.kind(t.Item.ClientID)
		if !k.Ground && !k.OnTop {
			break
		}
		i++
	}
	return i
}
