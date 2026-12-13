// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func (g *Game) walkToHangItem(p *Player, move playerItemMove, spriteID uint16, fromStack int16, fromTile, toTile *Tile, count uint8, antiPushDelayMS int64, antiPushCharged bool) bool {
	walkPos := toTile.pos
	if toTile.hasProperty(ISVERTICAL) {
		walkPos.X++
	}
	if toTile.hasProperty(ISHORIZONTAL) {
		walkPos.Y++
	}
	itemPos, itemStack := move.fromPos, fromStack
	if itemPos.X != 0xFFFF && position.AreInRange3(1, 1, 0, fromTile.pos, p.Position()) && !position.AreInRange3(1, 1, 0, fromTile.pos, walkPos) {
		var beforeCount uint16
		if antiPushDelayMS > 0 {
			beforeCount = move.item.ItemCount()
		}
		rv, moved := g.internalMoveItem(&p.Creature, move.from, cyl{p: p}, move.item, indexWhereever, uint32(count), 0)
		if antiPushDelayMS > 0 {
			antiPushCharged = g.chargeAntiPush(p, move.item, move.from, beforeCount, antiPushDelayMS)
		}
		if rv != enums.RET_NOERROR {
			p.SendCancelMessage(rv)
			return false
		}
		itemPos, itemStack = g.itemPosition(moved)
	}
	path, ok := g.getPathTo(&p.Creature, walkPos, -1)
	if !ok {
		p.SendCancelMessage(enums.RET_THEREISNOWAY)
		return false
	}
	pid, toPos := p.id, move.toPos
	g.postTask(func() { g.PlayerAutoWalk(pid, path) })
	p.setNextWalkActionTask(&walkTask{delay: time.Duration(p.stepDuration()) * time.Millisecond,
		fn: func() { g.continuePlayerItemMove(pid, itemPos, spriteID, itemStack, toPos, count, antiPushCharged) }})
	return true
}
