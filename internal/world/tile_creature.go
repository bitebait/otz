// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"slices"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

const (
	FLAG_NOLIMIT             uint32 = 1
	FLAG_IGNOREBLOCKITEM     uint32 = 2
	FLAG_IGNOREBLOCKCREATURE uint32 = 4
	FLAG_CHILDISOWNER        uint32 = 8
	FLAG_PATHFINDING         uint32 = 16
	FLAG_IGNOREFIELDDAMAGE   uint32 = 32
	FLAG_IGNORENOTMOVEABLE   uint32 = 64
)

func (t *Tile) addCreature(c *Creature) {
	c.tile = t
	if e := t.ext; e != nil {
		creatures := append(e.creatures, nil)
		copy(creatures[1:], creatures)
		creatures[0] = c
		e.creatures = creatures
		e.inline[0] = nil
	} else {
		e = tileExtPool.Get().(*tileExt)
		e.inline[0] = c
		e.creatures = e.inline[:1]
		t.ext = e
	}
	t.thingCount++
}

func (t *Tile) removeCreature(c *Creature) bool {
	for i, o := range t.Creatures() {
		if o == c {
			e := t.ext
			e.creatures = slices.Delete(e.creatures, i, i+1)
			if len(e.creatures) == 0 {
				e.inline[0] = nil
				e.creatures = nil
				if e.house == nil {
					t.ext = nil
					tileExtPool.Put(e)
				}
			}
			t.thingCount--
			return true
		}
	}
	return false
}

func (t *Tile) indexOfCreature(c *Creature) int32 {
	n := int32(0)
	if t.ground == nil {
		n--
	}
	n += int32(len(t.TopItems()))
	for _, o := range t.Creatures() {
		n++
		if o == c {
			return n
		}
	}
	return -1
}

func (t *Tile) clientIndexOfCreature(p *Player, c *Creature) int32 {
	n := int32(0)
	if t.ground == nil {
		n--
	}
	n += int32(len(t.TopItems()))
	for i := len(t.Creatures()) - 1; i >= 0; i-- {
		o := t.Creatures()[i]
		if o == c {
			return n + 1
		}
		if p.CanSeeCreature(o) {
			n++
		}
	}
	return -1
}

func (t *Tile) hasProperty(prop ItemProperty) bool {
	if t.ground != nil && t.ground.HasProperty(prop) {
		return true
	}
	for _, it := range t.items {
		if it.HasProperty(prop) {
			return true
		}
	}
	return false
}

func (t *Tile) hasHeight(n uint32) bool {
	var height uint32
	if t.ground != nil {
		if t.ground.HasProperty(HASHEIGHT) {
			height++
		}
		if n == height {
			return true
		}
	}
	for _, it := range t.items {
		if it.HasProperty(HASHEIGHT) {
			height++
		}
		if n == height {
			return true
		}
	}
	return false
}

func (t *Tile) floorChange(change int) bool {
	if change == items.ChangeNone {
		return t.HasFlag(TILESTATE_FLOORCHANGE)
	}
	if change < 0 || change >= len(floorChangeFlags) {
		return false
	}
	return t.HasFlag(floorChangeFlags[change])
}

func (t *Tile) positionChange() bool { return t.HasFlag(TILESTATE_TELEPORT) }

func (t *Tile) queryAddCreature(c *Creature, flags uint32) enums.ReturnValue {
	if house := t.House(); house != nil {
		if p := c.player; p != nil {
			if !house.IsInvited(p) {
				return enums.RET_PLAYERISNOTINVITED
			}
		} else {
			return enums.RET_NOTPOSSIBLE
		}
	}
	if flags&FLAG_NOLIMIT != 0 {
		return enums.RET_NOERROR
	}
	if flags&FLAG_PATHFINDING != 0 && (t.floorChange(items.ChangeNone) || t.positionChange()) {
		return enums.RET_NOTPOSSIBLE
	}
	if t.ground == nil {
		return enums.RET_NOTPOSSIBLE
	}
	if c.monster != nil {
		return t.queryAddMonster(c, flags)
	}
	if len(t.Creatures()) > 0 && flags&FLAG_IGNOREBLOCKCREATURE == 0 {
		for _, o := range t.Creatures() {
			if !c.CanWalkthrough(o) {
				return enums.RET_NOTENOUGHROOM
			}
		}
	}
	if p := c.player; p != nil {
		if p.tile == nil && t.HasFlag(TILESTATE_NOLOGOUT) {
			return enums.RET_NOTPOSSIBLE
		}
		if p.pzLocked && p.tile != nil && !p.tile.HasFlag(TILESTATE_HARDCOREZONE) && t.HasFlag(TILESTATE_HARDCOREZONE) {
			return enums.RET_PLAYERISPZLOCKEDENTERPVPZONE
		}
		if p.pzLocked && p.tile != nil && p.tile.HasFlag(TILESTATE_HARDCOREZONE) && !t.HasFlag(TILESTATE_HARDCOREZONE) {
			return enums.RET_PLAYERISPZLOCKEDLEAVEPVPZONE
		}
		if t.HasFlag(TILESTATE_OPTIONALZONE) && p.pzLocked {
			return enums.RET_PLAYERISPZLOCKED
		}
		if t.HasFlag(TILESTATE_PROTECTIONZONE) && p.pzLocked {
			return enums.RET_PLAYERISPZLOCKED
		}
	}
	if t.hasItemList() {
		if field := t.FieldItem(); field != nil && field.fieldBlocking(c) {
			return enums.RET_NOTPOSSIBLE
		}
		if flags&FLAG_IGNOREBLOCKITEM != 0 {
			g := t.ground
			if g != nil && g.isBlockingFor(c) && blockingFixed(g) {
				return enums.RET_NOTPOSSIBLE
			}
			for _, it := range t.items {
				if it.isBlockingFor(c) && blockingFixed(it) {
					return enums.RET_NOTPOSSIBLE
				}
			}
		} else if t.HasFlag(TILESTATE_BLOCKSOLID) {
			return enums.RET_NOTPOSSIBLE
		}
	}
	return enums.RET_NOERROR
}

func (t *Tile) queryAddMonster(c *Creature, flags uint32) enums.ReturnValue {
	if t.HasFlag(TILESTATE_PROTECTIONZONE) || t.floorChange(items.ChangeNone) || t.positionChange() {
		return enums.RET_NOTPOSSIBLE
	}
	typ := c.monster.typ()
	for _, other := range t.Creatures() {
		if c.CanWalkthrough(other) {
			continue
		}
		if !typ.CanPushCreatures || c.master != nil {
			return enums.RET_NOTENOUGHROOM
		}
		if other.monster == nil || !other.IsPushable() || other.isPlayerSummon() {
			return enums.RET_NOTPOSSIBLE
		}
	}
	pathfinding := flags&FLAG_PATHFINDING != 0
	if t.HasFlag(TILESTATE_IMMOVABLEBLOCKSOLID) ||
		pathfinding && t.HasFlag(TILESTATE_IMMOVABLENOFIELDBLOCKPATH) ||
		(t.HasFlag(TILESTATE_BLOCKSOLID) || pathfinding && t.HasFlag(TILESTATE_NOFIELDBLOCKPATH)) &&
			!typ.CanPushItems && flags&FLAG_IGNOREBLOCKITEM == 0 {
		return enums.RET_NOTPOSSIBLE
	}
	// Only a missing item vector skips these checks. An allocated empty vector still runs them.
	if !t.hasItemList() {
		return enums.RET_NOERROR
	}
	field := t.FieldItem()
	if field == nil {
		return enums.RET_NOERROR
	}
	if field.fieldBlocking(c) {
		return enums.RET_NOTPOSSIBLE
	}
	combat := field.Type().CombatType
	// Immunity is decided first. With monstersCanWalkInFields set, a step is allowed
	// only when path search ignores field damage and the monster can walk that combat
	// type or is ignoring field damage after a hit taken while choosing a random step.
	// monsterWalkFields is a separate bypass and applies only while this key is absent.
	if c.isImmuneCombat(combat) {
		return enums.RET_NOERROR
	}
	if c.g.cfg().MonstersCanWalkInFields() {
		if flags&FLAG_IGNOREFIELDDAMAGE == 0 ||
			(!c.monster.canWalkOnFieldType(combat) && !c.monster.isIgnoringFieldDamage()) {
			return enums.RET_NOTPOSSIBLE
		}
		return enums.RET_NOERROR
	}
	if !c.g.cfg().MonstersWalkFields() && (flags&FLAG_IGNOREFIELDDAMAGE == 0 ||
		!typ.CanPushItems && !c.hasCondition(DamageToConditionType(combat), anyConditionSubID, false)) {
		return enums.RET_NOTPOSSIBLE
	}
	return enums.RET_NOERROR
}

func blockingFixed(it *Item) bool {
	if !it.Type().Moveable {
		return true
	}
	return it.IsLoadedFromMap() && (it.UniqueID() != 0 || (it.ActionID() != 0 && it.IsContainer()))
}

func (t *Tile) queryDestination(g *Game, c *Creature, flags *uint32) *Tile {
	if house := t.House(); house != nil && c != nil && c.player != nil {
		pl := c.player
		if !house.IsInvited(pl) && !pl.HasFlag(enums.PlayerFlag_CanEditHouses) {
			dest := g.Map.TileAt(house.entry)
			if dest == nil {
				log.Printf("[Error - HouseTile::__queryDestination] Tile at house entry position for house: %s (%d) does not exist.", house.name, house.id)
				if dest = g.Map.TileAt(pl.masterPos); dest == nil {
					dest = nullTile
				}
			}
			return dest
		}
	}
	var dest *Tile
	p := t.pos
	if t.floorChange(items.ChangeDown) {
		p.Z++
		for i := items.ChangeNorthEx; i < items.ChangeLast; i++ {
			q := p
			var tmp *Tile
			switch i {
			case items.ChangeNorthEx:
				q.Y++
				if tmp = g.Map.TileAt(q); tmp != nil {
					q.Y++
				}
			case items.ChangeSouthEx:
				q.Y--
				if tmp = g.Map.TileAt(q); tmp != nil {
					q.Y--
				}
			case items.ChangeEastEx:
				q.X--
				if tmp = g.Map.TileAt(q); tmp != nil {
					q.X--
				}
			case items.ChangeWestEx:
				q.X++
				if tmp = g.Map.TileAt(q); tmp != nil {
					q.X++
				}
			}
			if tmp == nil || !tmp.floorChange(i) {
				continue
			}
			dest = g.Map.TileAt(q)
			break
		}
		if dest == nil {
			if down := g.Map.TileAt(p); down != nil {
				if down.floorChange(items.ChangeNorth) || down.floorChange(items.ChangeNorthEx) {
					p.Y++
				}
				if down.floorChange(items.ChangeSouth) || down.floorChange(items.ChangeSouthEx) {
					p.Y--
				}
				if down.floorChange(items.ChangeEast) || down.floorChange(items.ChangeEastEx) {
					p.X--
				}
				if down.floorChange(items.ChangeWest) || down.floorChange(items.ChangeWestEx) {
					p.X++
				}
				dest = g.Map.TileAt(p)
			}
		}
	} else if t.floorChange(items.ChangeNone) {
		p.Z--
		if t.floorChange(items.ChangeNorth) {
			p.Y--
		}
		if t.floorChange(items.ChangeSouth) {
			p.Y++
		}
		if t.floorChange(items.ChangeEast) {
			p.X++
		}
		if t.floorChange(items.ChangeWest) {
			p.X--
		}
		if t.floorChange(items.ChangeNorthEx) {
			p.Y -= 2
		}
		if t.floorChange(items.ChangeSouthEx) {
			p.Y += 2
		}
		if t.floorChange(items.ChangeEastEx) {
			p.X += 2
		}
		if t.floorChange(items.ChangeWestEx) {
			p.X -= 2
		}
		dest = g.Map.TileAt(p)
	}
	if dest == nil {
		return t
	}
	*flags |= FLAG_NOLIMIT
	return dest
}
