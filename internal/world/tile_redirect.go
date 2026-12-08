// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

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
