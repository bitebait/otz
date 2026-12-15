// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type teleportEdge struct {
	tile     *Tile
	teleport *Item
	dest     *Tile
}

type teleportTrajectory map[teleportEdge]struct{}

func (g *Game) tileRedirect(actor *Creature, tile *Tile, creature *Creature, item *Item, active teleportTrajectory) {
	switch {
	case tile.HasFlag(TILESTATE_TELEPORT):
		teleport := tile.redirectItem(kindTeleport)
		if teleport == nil || creature != nil && (creature.IsRemoved() || creature.tile == nil) ||
			item != nil && item.IsRemoved() {
			return
		}
		dest := g.Map.TileAt(teleport.Destination())
		if dest == nil {
			return
		}
		edge := teleportEdge{tile, teleport, dest}
		if _, seen := active[edge]; seen {
			// The portal was already used in this move. Stop before the next hop.
			g.warnTeleportLoop(tile.pos)
			return
		}
		if active == nil {
			active = make(teleportTrajectory)
		}
		active[edge] = struct{}{}
		defer delete(active, edge)
		if creature != nil {
			from := creature.tile
			if !creature.IsGhost() {
				g.addMagicEffect(from.pos, uint8(enums.MAGIC_EFFECT_TELEPORT))
			}
			g.moveCreatureOnTrajectory(actor, creature, from, dest, false, active)
		} else if item != nil {
			g.addMagicEffect(item.Position(), uint8(enums.MAGIC_EFFECT_TELEPORT))
			g.moveItemOnTrajectory(actor, cyl{t: item.Tile()}, cyl{t: dest}, item, indexWhereever, uint32(item.ItemCount()), 0, active)
		}
		if creature == nil || !creature.IsGhost() {
			g.addMagicEffect(dest.pos, uint8(enums.MAGIC_EFFECT_TELEPORT))
		}
	case tile.HasFlag(TILESTATE_TRASHHOLDER):
		holder := tile.redirectItem(kindTrashHolder)
		if holder == nil {
			return
		}
		effect := holder.trashEffect()
		pool := effect == enums.MAGIC_EFFECT_LOSE_ENERGY
		if item == nil {
			if pool && creature != nil && creature.player != nil && creature.lastPos == creature.Position() {
				creature.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_COMBAT, Ticks: -1,
					Outfits: []enums.Outfit{{LookType: 267}}})
			}
			return
		}
		if item == holder || !item.IsMoveable() {
			return
		}
		if pool && (tile.HasFlag(TILESTATE_PROTECTIONZONE) || tile.HasFlag(TILESTATE_OPTIONALZONE)) {
			switch item.ID {
			case uint16(enums.ITEM_WATERBALL_SPLASH):
				return
			case uint16(enums.ITEM_WATERBALL):
				g.transformItem(item, uint16(enums.ITEM_WATERBALL_SPLASH), -1)
				return
			}
		}
		g.removeItemWithActor(actor, item, -1)
		if holderTile := holder.Tile(); effect != enums.MAGIC_EFFECT_NONE && holderTile != nil {
			g.addMagicEffect(holderTile.pos, uint8(effect))
		}
	case tile.HasFlag(TILESTATE_MAILBOX):
		if tile.redirectItem(kindMailbox) != nil {
			g.sendAtMailbox(actor, item)
		}
	}
}

func (t *Tile) redirectItem(kind itemKind) *Item {
	if t.ground != nil && t.ground.kind == kind {
		return t.ground
	}
	for i := len(t.items) - 1; i >= 0; i-- {
		if t.items[i].kind == kind {
			return t.items[i]
		}
	}
	return nil
}

// maxTeleportDepth is the number of nested teleports one creature or item may take.
// The next call fails instead of growing the stack.
const maxTeleportDepth = 64

// One warning per minute. The first one is immediate. A clock step backward warns again.
const teleportLoopWarnGap = int64(60_000)

// teleportDepthFrame counts nested teleports of one creature or one item.
// The frame lives on Game, so Creature, Item and Tile keep their size.
type teleportDepthFrame struct {
	creature *Creature
	item     *Item
	depth    uint8
}

func teleportLoopWarning(at position.Position) string {
	return fmt.Sprintf("[Warning - Teleport] Loop detected at %s.", at)
}

func (g *Game) warnTeleportLoop(at position.Position) {
	now := g.now()
	if g.teleportLoopLogged && now >= g.teleportLoopAt && now-g.teleportLoopAt < teleportLoopWarnGap {
		return
	}
	g.teleportLoopLogged = true
	g.teleportLoopAt = now
	g.warn(teleportLoopWarning(at))
}

func teleportSubjectAt(c *Creature, it *Item) position.Position {
	if c != nil {
		return c.Position()
	}
	if it != nil {
		return it.Position()
	}
	return position.Position{}
}

// beginTeleport records one nested teleport of this creature or item.
// A different creature or item on the same call stack has its own count.
// The fixed buffer never allocates. When it is full, the call fails.
func (g *Game) beginTeleport(c *Creature, it *Item) bool {
	if c == nil && it == nil {
		return true
	}
	for i := range g.teleportDepthN {
		frame := &g.teleportDepth[i]
		if frame.creature != c || frame.item != it {
			continue
		}
		if frame.depth >= maxTeleportDepth {
			g.warnTeleportLoop(teleportSubjectAt(c, it))
			return false
		}
		frame.depth++
		return true
	}
	if g.teleportDepthN >= len(g.teleportDepth) {
		g.warnTeleportLoop(teleportSubjectAt(c, it))
		return false
	}
	g.teleportDepth[g.teleportDepthN] = teleportDepthFrame{creature: c, item: it, depth: 1}
	g.teleportDepthN++
	return true
}

func (g *Game) endTeleport(c *Creature, it *Item) {
	if c == nil && it == nil {
		return
	}
	for i := g.teleportDepthN - 1; i >= 0; i-- {
		frame := &g.teleportDepth[i]
		if frame.creature != c || frame.item != it {
			continue
		}
		frame.depth--
		if frame.depth == 0 {
			last := g.teleportDepthN - 1
			g.teleportDepth[i] = g.teleportDepth[last]
			g.teleportDepth[last] = teleportDepthFrame{}
			g.teleportDepthN = last
		}
		return
	}
}
