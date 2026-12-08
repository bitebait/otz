// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

const (
	knownCreatureLimit = 250
	mapMaxLayers       = 16
)

// The 8.60 viewport is 18 by 14 tiles.
func (s *Session) canSeePos(pos position.Position) bool { return viewCanSee(s.player.Position(), pos) }

// Surface and underground floors use different visibility ranges. Z offsets shift the viewport.
func viewCanSee(my, pos position.Position) bool {
	off := int32(my.Z) - int32(pos.Z)
	if my.Z <= 7 {
		if pos.Z > 7 {
			return false
		}
	} else if off < -2 || off > 2 {
		return false
	}
	x, y := int32(pos.X), int32(pos.Y)
	return x >= int32(my.X)-8+off && x <= int32(my.X)+9+off && y >= int32(my.Y)-6+off && y <= int32(my.Y)+7+off
}

func (s *Session) canSeeCreature(c *world.Creature) bool {
	return !c.IsRemoved() && s.player.CanSeeCreature(c) && s.canSeePos(c.Position())
}

// checkKnown may return a creature ID to forget. Zero means none.
func (s *Session) checkKnown(id uint32) (known bool, removed uint32) {
	for i, k := range s.known {
		if k == id {
			copy(s.known[i:], s.known[i+1:])
			s.known[len(s.known)-1] = id
			return true, 0
		}
	}
	if len(s.known) < knownCreatureLimit {
		s.known = append(s.known, id)
		return false, 0
	}
	for i, candidate := range s.known {
		removed = candidate
		if c := s.d.Game.CreatureByID(candidate); c != nil && s.canSeeCreature(c) {
			continue
		}

		// The visible prefix moves behind the new ID, as in checkCreatureAsKnown.
		var prefix [knownCreatureLimit]uint32
		copy(prefix[:], s.known[:i])
		n := copy(s.known, s.known[i+1:])
		s.known[n] = id
		copy(s.known[n+1:], prefix[:i])
		return false, removed
	}
	// r3777 rotates all 250 visible IDs, then drops the new ID and reports the last visible ID.
	return false, removed
}

func (s *Session) creatureView(cr *world.Creature) creatureView {
	p := &s.player.Creature
	light := cr.CreatureLight()
	level := uint8(light.Level)
	if s.fullLight() {
		level = 0xFF
	}
	return creatureView{
		ID: cr.ID(), Name: cr.Name(), HideName: cr.HideName(), HideHealth: cr.HideHealth(),
		Health: cr.Health(), MaxHealth: cr.MaxHealth(), Direction: uint8(cr.Direction()),
		Outfit:     s.outfitView(cr, cr.CurrentOutfit(), false),
		LightLevel: level, LightColor: uint8(light.Color), StepSpeed: uint16(cr.StepSpeed()),
		Skull: uint8(p.SkullType(cr)), Shield: uint8(p.PartyShield(cr)), Emblem: uint8(s.player.GuildEmblemFor(cr)),
		Blocking: !p.CanWalkthrough(cr),
	}
}

func (s *Session) outfitView(cr *world.Creature, o enums.Outfit, outfitWindow bool) outfitView {
	show := outfitWindow || cr.Player() == nil ||
		(!cr.IsInvisible() && (!cr.IsGhost() || !s.d.Config.Load().Bool(config.GhostInvisibleEffect)))
	v := outfitView{Show: show, Outfit: o}
	if o.LookType == 0 && o.LookTypeEx != 0 && s.d.Game != nil {
		v.ExClient = s.d.Game.Items.Get(int32(o.LookTypeEx)).ClientID
	}
	return v
}

func (s *Session) putTileDescription(m *netmsg.OutputMessage, t *world.Tile) {
	if t == nil {
		return
	}
	count := 0
	if g := t.Ground(); g != nil {
		putItem(m, g)
		count++
	}
	for _, it := range t.TopItems() {
		if count >= 10 {
			break
		}
		putItem(m, it)
		count++
	}
	crs := t.Creatures()
	for i := len(crs) - 1; i >= 0 && count < 10; i-- {
		cr := crs[i]
		if !s.player.CanSeeCreature(cr) {
			continue
		}
		known, removed := s.checkKnown(cr.ID())
		putCreature(m, s.creatureView(cr), known, removed)
		count++
	}
	for _, it := range t.DownItems() {
		if count >= 10 {
			break
		}
		putItem(m, it)
		count++
	}
}

// Encode floors in view order, carrying the empty-tile run between them.
func (s *Session) putMapDescription(m *netmsg.OutputMessage, x, y, z, width, height int32) {
	skip := int32(-1)
	var startz, endz, zstep int32
	if z > 7 {
		startz, endz, zstep = z-2, min(mapMaxLayers-1, z+2), 1
	} else {
		startz, endz, zstep = 7, 0, -1
	}
	for nz := startz; nz != endz+zstep; nz += zstep {
		s.putFloorDescription(m, x, y, nz, width, height, z-nz, &skip)
	}
	if skip >= 0 {
		m.PutU8(uint8(skip))
		m.PutU8(0xFF)
	}
}

func (s *Session) putFloorDescription(m *netmsg.OutputMessage, x, y, z, width, height, offset int32, skip *int32) {
	if width <= 0 || height <= 0 {
		return
	}
	tiles := s.d.Game.Map
	if tiles.FloorEmpty(z) {
		// A pending skip counts from -1 and rolls over after 256 entries.
		run := int64(*skip) + 1 + int64(width)*int64(height)
		for ; run >= 256; run -= 256 {
			m.PutU8(0xFF)
			m.PutU8(0xFF)
		}
		*skip = int32(run) - 1
		return
	}
	cursor := tiles.FloorCursor(z)
	for nx := int32(0); nx < width; nx++ {
		for ny := int32(0); ny < height; ny++ {
			// The r3777 Position constructor wraps the coordinates before lookup.
			tileX, tileY := uint16(x+nx+offset), uint16(y+ny+offset)
			if t := cursor.TileAt(tileX, tileY); t != nil {
				if *skip >= 0 {
					m.PutU8(uint8(*skip))
					m.PutU8(0xFF)
				}
				*skip = 0
				s.putTileDescription(m, t)
			} else {
				*skip++
				if *skip == 0xFF {
					m.PutU8(0xFF)
					m.PutU8(0xFF)
					*skip = -1
				}
			}
		}
	}
}

func (s *Session) putAddMapDescription(m *netmsg.OutputMessage, my, pos position.Position) {
	m.PutU8(0x64)
	m.PutPosition(my)
	s.putMapDescription(m, int32(pos.X)-8, int32(pos.Y)-6, int32(pos.Z), 18, 14)
}

func (s *Session) putTileCreature(m *netmsg.OutputMessage, pos position.Position, stackpos uint32, cr *world.Creature) {
	if stackpos >= 10 {
		return
	}
	m.PutU8(0x6A)
	m.PutPosition(pos)
	m.PutU8(uint8(stackpos))
	known, removed := s.checkKnown(cr.ID())
	putCreature(m, s.creatureView(cr), known, removed)
}

func (s *Session) finishFloor(m *netmsg.OutputMessage, skip int32) {
	if skip >= 0 {
		m.PutU8(uint8(skip))
		m.PutU8(0xFF)
	}
}

func (s *Session) moveUp(m *netmsg.OutputMessage, newPos, oldPos position.Position) {
	ox, oy, oz := int32(oldPos.X), int32(oldPos.Y), int32(oldPos.Z)
	m.PutU8(0xBE)      // floor change up
	if newPos.Z == 7 { // going to surface
		skip := int32(-1)
		for _, f := range [][2]int32{{5, 3}, {4, 4}, {3, 5}, {2, 6}, {1, 7}, {0, 8}} {
			s.putFloorDescription(m, ox-8, oy-6, f[0], 18, 14, f[1], &skip)
		}
		s.finishFloor(m, skip)
	} else if newPos.Z > 7 { // underground, going one floor up (still underground)
		skip := int32(-1)
		s.putFloorDescription(m, ox-8, oy-6, oz-3, 18, 14, 3, &skip)
		s.finishFloor(m, skip)
	}
	// moving up a floor makes us out of sync: west, then north
	m.PutU8(0x68)
	s.putMapDescription(m, ox-8, oy+1-6, int32(newPos.Z), 1, 14)
	m.PutU8(0x65)
	s.putMapDescription(m, ox-8, oy-6, int32(newPos.Z), 18, 1)
}

func (s *Session) moveDown(m *netmsg.OutputMessage, newPos, oldPos position.Position) {
	ox, oy := int32(oldPos.X), int32(oldPos.Y)
	nz := int32(newPos.Z)
	m.PutU8(0xBF)      // floor change down
	if newPos.Z == 8 { // going from surface to underground
		skip := int32(-1)
		s.putFloorDescription(m, ox-8, oy-6, nz, 18, 14, -1, &skip)
		s.putFloorDescription(m, ox-8, oy-6, nz+1, 18, 14, -2, &skip)
		s.putFloorDescription(m, ox-8, oy-6, nz+2, 18, 14, -3, &skip)
		s.finishFloor(m, skip)
	} else if newPos.Z > oldPos.Z && newPos.Z > 8 && newPos.Z < 14 { // going further down
		skip := int32(-1)
		s.putFloorDescription(m, ox-8, oy-6, nz+2, 18, 14, -3, &skip)
		s.finishFloor(m, skip)
	}
	// moving down a floor makes us out of sync: east, then south
	m.PutU8(0x66)
	s.putMapDescription(m, ox+9, oy-1-6, nz, 1, 14)
	m.PutU8(0x67)
	s.putMapDescription(m, ox-8, oy+7, nz, 18, 1)
}

// SendRemoveCreature removes a creature from a visible stack position.
func (s *Session) SendRemoveCreature(c *world.Creature, pos position.Position, stackpos uint32) {
	if s.player == nil || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		putRemoveTileItem(m, pos, stackpos)
	}
}

// Teleports and invalid old stack positions refresh the map. Descending from floor 7 removes the old tile entry.
func (s *Session) putSelfMove(m *netmsg.OutputMessage, my, newPos, oldPos position.Position, oldStack uint32, teleport bool) {
	if teleport || oldStack >= 10 {
		putRemoveTileItem(m, oldPos, oldStack)
		s.putAddMapDescription(m, my, newPos)
		return
	}
	if oldPos.Z != 7 || newPos.Z < 8 {
		m.PutU8(0x6D)
		m.PutPosition(oldPos)
		m.PutU8(uint8(oldStack))
		m.PutPosition(newPos)
	} else {
		putRemoveTileItem(m, oldPos, oldStack)
	}
	if newPos.Z > oldPos.Z {
		s.moveDown(m, newPos, oldPos)
	} else if newPos.Z < oldPos.Z {
		s.moveUp(m, newPos, oldPos)
	}
	ox, nx := int32(oldPos.X), int32(newPos.X)
	ny, nz := int32(newPos.Y), int32(newPos.Z)
	if oldPos.Y > newPos.Y { // north, for old x
		m.PutU8(0x65)
		s.putMapDescription(m, ox-8, ny-6, nz, 18, 1)
	} else if oldPos.Y < newPos.Y { // south, for old x
		m.PutU8(0x67)
		s.putMapDescription(m, ox-8, ny+7, nz, 18, 1)
	}
	if oldPos.X < newPos.X { // east, with new y
		m.PutU8(0x66)
		s.putMapDescription(m, nx+9, ny-6, nz, 1, 14)
	} else if oldPos.X > newPos.X { // west, with new y
		m.PutU8(0x68)
		s.putMapDescription(m, nx-8, ny-6, nz, 1, 14)
	}
}

// SendMoveCreature recenters the map when the player moves. Another creature is moved or teleported when both ends are visible.
func (s *Session) SendMoveCreature(c *world.Creature, newTile *world.Tile, newPos position.Position, newStack uint32,
	oldTile *world.Tile, oldPos position.Position, oldStack uint32, teleport bool) {
	if s.player == nil {
		return
	}
	if s.isSelf(c) {
		if m := s.out(); m != nil {
			s.putSelfMove(m, s.player.Position(), newPos, oldPos, oldStack, teleport)
		}
		return
	}

	switch {
	case s.canSeePos(oldPos) && s.canSeePos(newPos):
		if !s.player.CanSeeCreature(c) {
			return
		}
		m := s.out()
		if m == nil {
			return
		}
		if !teleport && (oldPos.Z != 7 || newPos.Z < 8) && oldStack < 10 {
			m.PutU8(0x6D)
			m.PutPosition(oldPos)
			m.PutU8(uint8(oldStack))
			m.PutPosition(newPos)
		} else {
			putRemoveTileItem(m, oldPos, oldStack)
			s.putTileCreature(m, newPos, newStack, c)
		}
	case s.canSeePos(oldPos):
		if !s.player.CanSeeCreature(c) {
			return
		}
		if m := s.out(); m != nil {
			putRemoveTileItem(m, oldPos, oldStack)
		}
	case s.canSeePos(newPos) && s.player.CanSeeCreature(c):
		if m := s.out(); m != nil {
			s.putTileCreature(m, newPos, newStack, c)
		}
	}
}

// SendCreatureTurn updates the facing of a visible creature.
func (s *Session) SendCreatureTurn(c *world.Creature, stackpos int16) {
	if s.player == nil || stackpos >= 10 || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		m.PutU8(0x6B)
		m.PutPosition(c.Position())
		m.PutU8(uint8(stackpos))
		m.PutU16(0x63) // Creature turn marker 0x63.
		m.PutU32(c.ID())
		m.PutU8(uint8(c.Direction()))
	}
}

// SendAddTileItem inserts an item on a visible tile.
func (s *Session) SendAddTileItem(t *world.Tile, pos position.Position, stackpos uint32, it *world.Item) {
	if s.player == nil || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		putAddTileItem(m, pos, stackpos, it)
	}
}

// SendUpdateTileItem replaces an item on a visible tile.
func (s *Session) SendUpdateTileItem(t *world.Tile, pos position.Position, stackpos uint32, it *world.Item) {
	if s.player == nil || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		putUpdateTileItem(m, pos, stackpos, it)
	}
}

// SendRemoveTileItem removes an item from a visible stack position.
func (s *Session) SendRemoveTileItem(t *world.Tile, pos position.Position, stackpos uint32) {
	if s.player == nil || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		putRemoveTileItem(m, pos, stackpos)
	}
}

// An invisible creature has an all-zero outfit, including when viewed by itself.
func (s *Session) SendCreatureOutfit(c *world.Creature, outfit enums.Outfit) {
	if s.player == nil || !s.canSeeCreature(c) {
		return
	}
	if m := s.out(); m != nil {
		putCreatureOutfit(m, c.ID(), s.outfitView(c, outfit, false))
	}
}

// A missing tile uses the marker 0x01 0xFF.
func (s *Session) SendUpdateTile(t *world.Tile, pos position.Position) {
	if s.player == nil || !s.canSeePos(pos) {
		return
	}
	if m := s.out(); m != nil {
		m.PutU8(0x69)
		m.PutPosition(pos)
		if t != nil {
			s.putTileDescription(m, t)
			m.PutU8(0x00)
		} else {
			m.PutU8(0x01)
		}
		m.PutU8(0xFF)
	}
}

// Membership check leaves the known-creature order intact.
func (s *Session) isKnown(id uint32) bool {
	for _, k := range s.known {
		if k == id {
			return true
		}
	}
	return false
}

// Refresh a known creature by resending its ID as both new and removed without changing the cache.
func (s *Session) SendCreatureEmblem(c *world.Creature, pos position.Position, stackpos uint32) {
	if s.player == nil || !s.canSeeCreature(c) || stackpos >= 10 {
		return
	}
	m := s.out()
	if m == nil {
		return
	}
	if !s.isKnown(c.ID()) {
		s.putTileCreature(m, pos, stackpos, c)
		return
	}
	putRemoveTileItem(m, pos, stackpos)
	m.PutU8(0x6A)
	m.PutPosition(pos)
	m.PutU8(uint8(stackpos))
	putCreature(m, s.creatureView(c), false, c.ID())
}
