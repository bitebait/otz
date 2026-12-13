// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

func (g *Game) antiPushApplies(p *Player, move playerItemMove, fromTile, toTile *Tile) bool {
	from, to := move.from, move.to
	if from.c != nil || to.c != nil || p.trade.phase != tradeNone ||
		p.HasCustomFlag(enums.PlayerCustomFlag_CanPushAllItems) || fromTile.House() != nil || toTile.House() != nil {
		return false
	}
	switch {
	case from.t != nil && to.t != nil:
		return from.t != to.t && !g.itemDestinationCrossesHouse(to.t)
	case from.t != nil && from.t == p.tile && to.p == p:
		if move.toIndex < int32(SLOT_FIRST) || move.toIndex >= int32(SLOT_LAST) {
			return false
		}
		occupant := p.inventoryThing(move.toIndex)
		return occupant == nil || !occupant.IsContainer() && !isTeleportOrTrashHolder(occupant)
	case from.p == p && to.t != nil && to.t == p.tile:
		return !g.itemDestinationCrossesHouse(to.t)
	}
	return false
}

func (g *Game) itemDestinationCrossesHouse(tile *Tile) bool {
	for range MapMaxLayers {
		var flags uint32
		next := tile.queryDestination(g, nil, &flags)
		if next == tile {
			return false
		}
		if next.House() != nil {
			return true
		}
		tile = next
	}
	return false
}

func (g *Game) chargeAntiPush(p *Player, item *Item, before cyl, beforeCount uint16, delayMS int64) bool {
	after, _ := itemCyl(item)
	if after == before && item.ItemCount() == beforeCount {
		return false
	}
	p.antiPushUntilMS = g.now() + delayMS
	return true
}
