// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"slices"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

// CreateItemResult describes the outcome of creating and placing an item.
type CreateItemResult uint8

const (
	CreateItemMissingTile CreateItemResult = iota
	CreateItemUnknownItem
	CreateItemAddRefused
	CreateItemPlaced
)

func (g *Game) tileQueryAddItem(t *Tile, it *Item, flags uint32) enums.ReturnValue {
	if t.House() != nil {
		if limit := uint32(g.cfgNum(config.HouseTileLimit)); limit != 0 && t.ThingCount() > limit {
			return enums.RET_TILEISFULL
		}
	}
	if len(t.items) >= 0xFFFF {
		return enums.RET_NOTPOSSIBLE
	}
	if flags&FLAG_NOLIMIT != 0 {
		return enums.RET_NOERROR
	}
	hangable := it.Type().IsHangable
	if t.ground == nil && !hangable {
		return enums.RET_NOTPOSSIBLE
	}
	if len(t.Creatures()) > 0 && flags&FLAG_IGNOREBLOCKCREATURE == 0 {
		for _, c := range t.Creatures() {
			if !c.IsGhost() && it.isBlockingFor(c) {
				return enums.RET_NOTENOUGHROOM
			}
		}
	}
	limitKey := config.TileLimit
	if t.HasFlag(TILESTATE_PROTECTIONZONE) {
		limitKey = config.ProtectionTileLimit
	}
	if limit := uint32(g.cfgNum(limitKey)); limit != 0 && t.ThingCount() > limit && !it.IsMagicField() {
		return enums.RET_TILEISFULL
	}
	var hasHangable, supportHangable bool
	things := t.items
	if t.ground != nil {
		things = append([]*Item{t.ground}, t.items...)
	}
	if !t.hasItemList() {
		things = nil
	}
	for _, i := range things {
		ty := i.Type()
		if ty.IsHangable {
			hasHangable = true
		}
		if ty.IsHorizontal || ty.IsVertical {
			supportHangable = true
		}
		if hangable && (ty.IsHorizontal || ty.IsVertical) {
			continue
		}
		if i.IsBlocking() {
			if !it.Type().Pickupable {
				return enums.RET_NOTPOSSIBLE
			}
			if ty.AllowPickupable {
				continue
			}
			if !ty.HasHeight || ty.Pickupable || ty.IsBed() {
				return enums.RET_NOTPOSSIBLE
			}
		}
	}
	if hangable && hasHangable && supportHangable {
		return enums.RET_NEEDEXCHANGE
	}
	return enums.RET_NOERROR
}

func (g *Game) indexOfThing(d cyl, it *Item) int32 {
	switch {
	case d.p != nil:
		for s := SLOT_FIRST; s < SLOT_LAST; s++ {
			if d.p.inventory[s] == it {
				return int32(s)
			}
		}
	case d.c != nil:
		for i, o := range d.c.Contents() {
			if o == it {
				return int32(i)
			}
		}
	case d.t != nil:
		if i := it.indexInParent(); i >= 0 && it.tile == d.t {
			return int32(i)
		}
	}
	return -1
}

func (g *Game) internalMoveItemToTile(item *Item, dest *Tile, count uint32) enums.ReturnValue {
	if dest == nil {
		return enums.RET_NOTPOSSIBLE
	}
	from, _ := itemCyl(item)
	rv, _ := g.internalMoveItem(nil, from, cyl{t: dest}, item, indexWhereever, count, FLAG_NOLIMIT)
	return rv
}

func (g *Game) internalMoveItem(actor *Creature, from, to cyl, item *Item, index int32, count uint32, flags uint32) (enums.ReturnValue, *Item) {
	return g.moveItemOnTrajectory(actor, from, to, item, index, count, flags, nil)
}

func (g *Game) moveItemOnTrajectory(actor *Creature, from, to cyl, item *Item, index int32, count uint32, flags uint32, active teleportTrajectory) (enums.ReturnValue, *Item) {
	if !to.ok() || !g.waitRentMove(from, to, item, nil) {
		return enums.RET_NOTPOSSIBLE, nil
	}
	if !hasParent(item) && !from.virtual {
		var remainder uint32
		var stack *Item
		return g.addItemWithActor(actor, to, item, indexWhereever, FLAG_NOLIMIT, &remainder, &stack), item
	}
	var toItem *Item
	for floor := 0; ; floor++ {
		sub := g.resolveItemDestination(to, &index, item, &toItem, &flags, true)
		if sub == to {
			break
		}
		to = sub
		flags = 0
		if floor+1 >= MapMaxLayers {
			break
		}
	}
	return g.moveItemResolved(actor, from, to, item, index, count, flags, toItem, active)
}

func (g *Game) moveItemResolved(actor *Creature, from, to cyl, item *Item, index int32, count uint32, flags uint32, toItem *Item, active teleportTrajectory) (enums.ReturnValue, *Item) {
	if !g.waitRentMove(from, to, item, toItem) {
		return enums.RET_NOTPOSSIBLE, nil
	}
	if item == toItem {
		return enums.RET_NOERROR, item
	}
	if !g.reserveOfflineMailbox(to.t, item) {
		return enums.RET_NOTPOSSIBLE, nil
	}
	rv := g.queryAdd(to, index, item, count, flags)
	if rv == enums.RET_NEEDEXCHANGE && toItem != nil && flags&flagMoveLoot == 0 {
		// The swap moves both items, so check both directions before changing either owner.
		if g.durableMoveCheck(from, to) != enums.RET_NOERROR || g.durableMoveCheck(to, from) != enums.RET_NOERROR {
			return enums.RET_NOTPOSSIBLE, nil
		}
		fromIndex := g.indexOfThing(from, item)
		rv = g.queryAdd(from, fromIndex, toItem, uint32(toItem.ItemCount()), 0)
		if rv == enums.RET_NOERROR {
			maxEx, retEx := g.queryMaxCount(from, -1, toItem, uint32(toItem.ItemCount()), 0)
			if retEx != enums.RET_NOERROR && maxEx == 0 {
				return retEx, nil
			}
			if g.queryRemove(to, toItem, uint32(toItem.ItemCount()), flags) == enums.RET_NOERROR {
				oldIndex := g.indexOfThing(to, toItem)
				oldSlot := g.slotBefore(to, toItem)
				g.removeThing(to, toItem, uint32(toItem.ItemCount()))
				g.addThing(actor, from, 0, toItem)
				if g.indexOfThing(from, toItem) != -1 {
					g.moveDurable(to, from, toItem, toItem, nil, true)
				}
				if oldIndex != -1 {
					g.postRemove(actor, to, from, toItem, oldSlot, true)
				}
				if g.indexOfThing(from, toItem) != -1 {
					g.postAddOnTrajectory(actor, from, to, toItem, active)
				}
				rv = g.queryAdd(to, index, item, count, flags)
				toItem = nil
			}
		}
	}
	if rv != enums.RET_NOERROR {
		return rv, nil
	}
	maxQuery, retMax := g.queryMaxCount(to, index, item, count, flags)
	if retMax != enums.RET_NOERROR && (maxQuery == 0 || flags&flagMoveLoot != 0 && item.attrs.Len() != 0) {
		return retMax, nil
	}
	m := maxQuery
	if item.IsStackable() {
		m = min(count, m)
	}
	if rv = g.queryRemove(from, item, m, flags); rv != enums.RET_NOERROR {
		return rv, nil
	}
	if rv = g.durableMoveCheck(from, to); rv != enums.RET_NOERROR {
		return rv, nil
	}
	itemIndex := g.indexOfThing(from, item)
	if canSendMail(item) {
		// Keep the durable origin across nested tile redirects.
		if _, tracked := g.mailOrigins[item]; !tracked {
			origin := g.newMailOrigin(from, itemIndex, item)
			if origin.owner.ok() || len(origin.ground) != 0 {
				if g.mailOrigins == nil {
					g.mailOrigins = make(map[*Item]mailOrigin)
				}
				g.mailOrigins[item] = origin
				defer delete(g.mailOrigins, item)
			}
		}
	}
	if ret, moved, handled := g.offlineMailMove(actor, from, to, item); handled {
		return ret, moved
	}
	slot := g.slotBefore(from, item)
	g.removeThing(from, item, m)
	complete := item.IsRemoved()
	moveItem := item
	var updateItem *Item
	if item.IsStackable() && !(flags&flagMoveLoot != 0 && complete && toItem == nil) {
		var n uint32
		if toItem != nil && toItem.ID == item.ID {
			n = min(100-uint32(toItem.ItemCount()), m)
			g.updateStack(to, toItem, uint16(uint32(toItem.ItemCount())+n))
			updateItem = toItem
		}
		moveItem = nil
		if m-n > 0 {
			moveItem = g.CreateItem(item.ID, uint16(m-n))
		}
		if complete && !item.HasParent() {
			g.releaseItemRaidRef(item)
		}
	}
	added := moveItem != nil && g.addThing(actor, to, index, moveItem)
	if added || updateItem != nil {
		g.moveDurable(from, to, item, moveItem, updateItem, complete)
	}
	if itemIndex != -1 {
		g.postRemove(actor, from, to, item, slot, complete)
	}
	if added && g.indexOfThing(to, moveItem) != -1 {
		g.postAddOnTrajectory(actor, to, from, moveItem, active)
	}
	if updateItem != nil && g.indexOfThing(to, updateItem) != -1 {
		g.postAddOnTrajectory(actor, to, from, updateItem, active)
	}
	moved := moveItem
	if moved == nil {
		moved = item
	}
	if item.IsStackable() && maxQuery < count {
		return retMax, moved
	}
	return enums.RET_NOERROR, moved
}

func (p *Player) containerID(c *Item) int32 {
	for _, cid := range p.openContainerIDs() {
		if p.openContainers[cid] == c {
			return int32(cid)
		}
	}
	return -1
}

func (p *Player) addContainer(cid uint32, c *Item) {
	if cid > 0xF {
		return
	}
	if p.openContainers == nil {
		p.openContainers = map[uint8]*Item{}
	}
	id := uint8(cid)
	if p.openContainers[id] == nil {
		p.containerOrder = append(p.containerOrder, id)
	}
	p.openContainers[id] = c
}

func (p *Player) closeContainer(cid uint8) {
	delete(p.openContainers, cid)
	if i := slices.Index(p.containerOrder, cid); i >= 0 {
		p.containerOrder = slices.Delete(p.containerOrder, i, i+1)
	}
}

// PlayerCloseContainer closes the specified window for the player.
func (g *Game) PlayerCloseContainer(pid uint32, cid uint8) {
	g.assertOnQueue("PlayerCloseContainer")
	if p := g.PlayerByID(pid); p != nil && !p.IsRemoved() {
		p.closeContainer(cid)
		p.sendInventoryToCast(func(c InventoryClient) { c.SendCloseContainer(cid) })
	}
}

// PlayerMoveUpContainer replaces a container view with its parent.
func (g *Game) PlayerMoveUpContainer(pid uint32, cid uint8) {
	g.assertOnQueue("PlayerMoveUpContainer")
	if p := g.PlayerByID(pid); p != nil && !p.IsRemoved() {
		if c := p.openContainers[cid]; c != nil && c.parentContainer() != nil {
			parent := c.parentContainer()
			p.addContainer(uint32(cid), parent)
			if p.client != nil {
				p.client.SendContainer(cid, parent, parent.parentContainer() != nil)
			}
		}
	}
}

// PlayerUpdateContainer resends the contents of the open container.
func (g *Game) PlayerUpdateContainer(pid uint32, cid uint8) {
	g.assertOnQueue("PlayerUpdateContainer")
	if p := g.PlayerByID(pid); p != nil && !p.IsRemoved() && p.client != nil {
		if c := p.openContainers[cid]; c != nil {
			p.client.SendContainer(cid, c, c.parentContainer() != nil)
		}
	}
}

func (p *Player) onSendContainer(c *Item) {
	if p.client == nil {
		return
	}
	hasParent := c.parentContainer() != nil
	for _, cid := range p.openContainerIDs() {
		if p.openContainers[cid] == c {
			p.sendInventoryToCast(func(client InventoryClient) { client.SendContainer(cid, c, hasParent) })
		}
	}
}

func (p *Player) onCloseContainer(c *Item) {
	if p.client == nil {
		return
	}
	for _, cid := range p.openContainerIDs() {
		if p.openContainers[cid] == c {
			p.sendInventoryToCast(func(client InventoryClient) { client.SendCloseContainer(cid) })
		}
	}
}

func (p *Player) autoCloseContainers(c *Item) {
	var closeList []uint8
	for _, cid := range p.openContainerIDs() {
		for tmp := p.openContainers[cid]; tmp != nil; tmp = tmp.parentContainer() {
			if tmp.IsRemoved() || tmp == c {
				closeList = append(closeList, cid)
				break
			}
		}
	}
	for _, cid := range closeList {
		p.closeContainer(cid)
		p.sendInventoryToCast(func(c InventoryClient) { c.SendCloseContainer(cid) })
	}
}

func (p *Player) closeFarContainers() {
	var far []*Item
	for _, cid := range p.openContainerIDs() {
		c := p.openContainers[cid]
		if !position.AreInRange3(1, 1, 0, c.Position(), p.Position()) {
			far = append(far, c)
		}
	}
	for _, c := range far {
		p.autoCloseContainers(c)
	}
}

func (p *Player) windowAfterAdd(it *Item) {
	if it.IsContainer() {
		p.onSendContainer(it)
	}
}

func (p *Player) windowAfterRemove(it *Item) {
	if !it.IsContainer() {
		return
	}
	top := rootItem(it)
	switch {
	case it.IsRemoved() || !position.AreInRange3(1, 1, 0, p.Position(), it.Position()):
		p.autoCloseContainers(it)
	case top.IsDepot() && top.ext.depotOwner != p:
		p.autoCloseContainers(it)
	case top.parentPlayer() == p || top.tile != nil:
		p.onSendContainer(it)
	default:
		p.autoCloseContainers(it)
	}
}

func (g *Game) onUpdateTile(t *Tile) {
	for _, s := range g.spectators(t.pos) {
		if p := s.player; p != nil {
			p.sendMapToCast(func(c MapCreatureClient) { c.SendUpdateTile(t, t.pos) })
		}
	}
}

func (g *Game) useContainer(p *Player, index uint8, c *Item) enums.ReturnValue {
	if top := rootItem(c); top.IsDepot() && top.ext.depotOwner != nil && top.ext.depotOwner != p {
		return enums.RET_CANNOTUSETHISOBJECT
	}
	if c.IsDepot() {
		if p.HasFlag(enums.PlayerFlag_CannotPickupItem) {
			return enums.RET_CANNOTUSETHISOBJECT
		}
		id := c.depotID()
		if locker := p.depot(id); locker != nil {
			p.depots[id] = playerDepot{locker: locker, used: true}
			locker.setParent(c.tile, c.parentContainer(), c.parentPlayer())
			c = locker
		}
	}
	if oldID := p.containerID(c); oldID != -1 {
		p.onCloseContainer(c)
		p.closeContainer(uint8(oldID))
	} else {
		p.addContainer(uint32(index), c)
		p.onSendContainer(c)
	}
	return enums.RET_NOERROR
}

func (g *Game) internalGetCylinder(p *Player, pos position.Position) cyl {
	if pos.X != 0xFFFF {
		if t := g.Map.TileAt(pos); t != nil {
			return cyl{t: t}
		}
		return cyl{}
	}
	if pos.Y&0x40 != 0 {
		if c := p.openContainers[uint8(pos.Y&0x0F)]; c != nil {
			return cyl{c: c}
		}
		return cyl{}
	}
	return cyl{p: p}
}

func cylinderPosition(d cyl) position.Position {
	switch {
	case d.t != nil:
		return d.t.pos
	case d.p != nil:
		return d.p.Position()
	case d.c != nil:
		return d.c.Position()
	}
	return position.Position{}
}

func cylinderTile(d cyl) *Tile {
	switch {
	case d.t != nil:
		return d.t
	case d.p != nil:
		return d.p.tile
	case d.c != nil:
		if top := rootItem(d.c); top.tile != nil {
			return top.tile
		} else if top.parentPlayer() != nil {
			return top.parentPlayer().tile
		}
	}
	return nil
}

// A wire X coordinate of 0xFFFF denotes inventory or a container. Bit 0x40 selects the container.
func moveIndex(pos position.Position, stack int16) uint8 {
	if pos.X == 0xFFFF {
		if pos.Y&0x40 != 0 {
			return uint8(pos.Z)
		}
		return uint8(pos.Y)
	}
	return uint8(stack)
}

// PlayerMoveThing handles an item move or creature push from a player.
func (g *Game) PlayerMoveThing(pid uint32, from position.Position, spriteID uint16, stack int16, to position.Position, count uint8) {
	g.assertOnQueue("PlayerMoveThing")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	fromIndex := moveIndex(from, stack)
	item, creature := g.internalGetThing(p, from, int32(fromIndex), uint32(spriteID), stackposMove)
	toCyl := g.internalGetCylinder(p, to)
	if (item == nil && creature == nil) || !toCyl.ok() {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	switch {
	case creature != nil:
		toPos := cylinderPosition(toCyl)
		mid, mpos := creature.id, creature.Position()
		// The unsigned push delay in milliseconds wraps negative configuration values.
		delay := uint32(g.cfgNum(config.PushCreatureDelay))
		if position.AreInRange3(1, 1, 0, mpos, p.Position()) && delay > 0 && !p.HasCustomFlag(enums.PlayerCustomFlag_CanThrowAnywhere) {
			p.setActionTask(time.Duration(delay)*time.Millisecond, func() { g.playerMoveCreature(pid, mid, mpos, toPos) })
		} else {
			g.playerMoveCreature(pid, mid, mpos, toPos)
		}
	case item != nil:
		g.playerMoveItem(pid, from, spriteID, stack, to, count)
	}
}

func (g *Game) playerMoveCreature(pid, movingID uint32, movingPos, toPos position.Position) bool {
	p := g.livePlayer(pid)
	if p == nil || p.HasFlag(enums.PlayerFlag_CannotMoveCreatures) {
		return false
	}
	if !p.canDoAction() {
		p.setActionTask(time.Duration(p.nextActionTime())*time.Millisecond, func() { g.playerMoveCreature(pid, movingID, movingPos, toPos) })
		return false
	}
	moving := g.CreatureByID(movingID)
	if moving == nil || moving.cannotMove || g.sessionPlayerReserved(moving.player) {
		return false
	}
	p.setNextActionTask(0)
	cur, playerPos := moving.Position(), p.Position()
	if p.HasCustomFlag(enums.PlayerCustomFlag_CanMoveFromFar) {
		if !viewCanSee(playerPos, cur) {
			p.SendCancelMessage(enums.RET_NOTMOVEABLE)
			return false
		}
	} else if !position.AreInRange3(1, 1, 0, cur, playerPos) {
		if cur != movingPos {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return false
		}
		fpp := newFindPathParams()
		fpp.minTargetDist, fpp.maxTargetDist = 0, 1
		if path, ok := g.getPathToEx(&p.Creature, movingPos, fpp); ok {
			g.postTask(func() { g.PlayerAutoWalk(pid, path) })
			p.setNextWalkActionTask(&walkTask{delay: time.Duration(p.stepDuration()) * time.Millisecond,
				fn: func() { g.playerMoveCreature(pid, movingID, movingPos, toPos) }})
			return true
		}
		p.SendCancelMessage(enums.RET_THEREISNOWAY)
		return false
	}
	toTile := g.Map.TileAt(toPos)
	if toTile == nil {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return false
	}
	if (!moving.IsPushable() && !p.HasFlag(enums.PlayerFlag_CanPushAllCreatures)) || !p.CanSeeCreature(moving) {
		p.SendCancelMessage(enums.RET_NOTMOVEABLE)
		return false
	}
	const throwRange = 1
	if !p.HasCustomFlag(enums.PlayerCustomFlag_CanThrowAnywhere) &&
		(absInt(int32(cur.X)-int32(toPos.X)) > throwRange || absInt(int32(cur.Y)-int32(toPos.Y)) > throwRange ||
			absInt(int32(cur.Z)-int32(toPos.Z))*4 > throwRange) {
		p.SendCancelMessage(enums.RET_DESTINATIONOUTOFREACH)
		return false
	}
	if &p.Creature != moving {
		if toTile.hasProperty(BLOCKPATH) {
			p.SendCancelMessage(enums.RET_NOTENOUGHROOM)
			return false
		}
		z := moving.combatZone()
		if (z == TILESTATE_PROTECTIONZONE || z == TILESTATE_OPTIONALZONE) && !toTile.HasFlag(TILESTATE_OPTIONALZONE) &&
			!toTile.HasFlag(TILESTATE_PROTECTIONZONE) && !p.HasFlag(enums.PlayerFlag_IgnoreProtectionZone) {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return false
		}
		if !p.HasFlag(enums.PlayerFlag_CanPushAllCreatures) {
			if len(toTile.Creatures()) > 0 {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				return false
			}
			level := uint32(g.cfgNum(config.ProtectionLevel))
			if p.level < level && p.vocation != nil && p.vocation.Attackable {
				if mp := moving.player; mp != nil && mp.level >= level && mp.vocation != nil && mp.vocation.Attackable {
					p.SendCancelMessage(enums.RET_PLAYERISNOTREACHABLE)
					return false
				}
			}
		}
	}
	fromTile, actorTile := moving.tile, p.tile
	if g.Scripts != nil && !g.Scripts.OnPush(&p.Creature, moving) {
		return false
	}
	if g.livePlayer(pid) != p || p.tile != actorTile || g.CreatureByID(movingID) != moving || g.sessionPlayerReserved(moving.player) ||
		fromTile == nil || moving.tile != fromTile || !containsCreature(fromTile.Creatures(), moving) ||
		g.Map.TileAt(fromTile.pos) != fromTile || g.Map.TileAt(toPos) != toTile {
		return false
	}
	if ret := g.internalMoveCreatureTo(&p.Creature, moving, fromTile, toTile, 0, false); ret != enums.RET_NOERROR {
		if !p.HasCustomFlag(enums.PlayerCustomFlag_CanMoveFromFar) || !p.HasCustomFlag(enums.PlayerCustomFlag_CanMoveAnywhere) {
			p.SendCancelMessage(ret)
			return false
		}
		if toTile.ground == nil {
			p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
			return true
		}
		g.internalTeleport(moving, nil, toTile.pos, false, FLAG_NOLIMIT, true)
		return true
	}
	if mp := moving.player; mp != nil {
		if delay := g.now() + int64(mp.stepDuration()); delay > mp.nextAction {
			mp.nextAction = delay
		}
	}
	return true
}

func absInt(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func (g *Game) playerMoveItem(pid uint32, fromPos position.Position, spriteID uint16, fromStack int16, toPos position.Position, count uint8) bool {
	p := g.livePlayer(pid)
	if p == nil || p.HasFlag(enums.PlayerFlag_CannotMoveItems) {
		return false
	}
	if !p.canDoAction() {
		p.setActionTask(time.Duration(p.nextActionTime())*time.Millisecond, func() { g.playerMoveItem(pid, fromPos, spriteID, fromStack, toPos, count) })
		return false
	}
	p.setNextActionTask(0)
	move := g.resolvePlayerItemMove(p, fromPos, spriteID, fromStack, toPos)
	if move.item == nil {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return false
	}
	item, fromCyl, toCyl := move.item, move.from, move.to
	if !p.HasCustomFlag(enums.PlayerCustomFlag_CanPushAllItems) && (!item.IsMoveable() ||
		(item.IsLoadedFromMap() && (item.UniqueID() != 0 || (item.ActionID() != 0 && item.IsContainer())))) {
		p.SendCancelMessage(enums.RET_NOTMOVEABLE)
		return false
	}
	toTile, fromTile := cylinderTile(toCyl), cylinderTile(fromCyl)
	if toTile == nil || fromTile == nil {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return false
	}
	mapTo, playerPos, mapFrom := toTile.pos, p.Position(), fromTile.pos
	throwAnywhere := p.HasCustomFlag(enums.PlayerCustomFlag_CanThrowAnywhere)
	if playerPos.Z > mapFrom.Z && !throwAnywhere {
		p.SendCancelMessage(enums.RET_FIRSTGOUPSTAIRS)
		return false
	}
	if playerPos.Z < mapFrom.Z && !throwAnywhere {
		p.SendCancelMessage(enums.RET_FIRSTGODOWNSTAIRS)
		return false
	}
	moveFromFar := p.HasCustomFlag(enums.PlayerCustomFlag_CanMoveFromFar)
	if !position.AreInRange3(1, 1, 0, playerPos, mapFrom) && !moveFromFar {
		fpp := newFindPathParams()
		fpp.minTargetDist, fpp.maxTargetDist = 0, 1
		if path, ok := g.getPathToEx(&p.Creature, item.Position(), fpp); ok {
			g.postTask(func() { g.PlayerAutoWalk(pid, path) })
			p.setNextWalkActionTask(&walkTask{delay: time.Duration(p.stepDuration()) * time.Millisecond,
				fn: func() { g.playerMoveItem(pid, fromPos, spriteID, fromStack, toPos, count) }})
			return true
		}
		p.SendCancelMessage(enums.RET_THEREISNOWAY)
		return false
	}
	if item.Type().IsHangable && toTile.hasProperty(SUPPORTHANGABLE) {
		if toTile.hasProperty(ISVERTICAL) {
			if playerPos.X+1 == mapTo.X {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				return false
			}
		} else if toTile.hasProperty(ISHORIZONTAL) {
			if playerPos.Y+1 == mapTo.Y {
				p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
				return false
			}
		}
		if !position.AreInRange3(1, 1, 0, playerPos, mapTo) && !moveFromFar {
			walkPos := mapTo
			if toTile.hasProperty(ISVERTICAL) {
				walkPos.X++
			}
			if toTile.hasProperty(ISHORIZONTAL) {
				walkPos.Y++
			}
			itemPos, itemStack := fromPos, fromStack
			if fromPos.X != 0xFFFF && position.AreInRange3(1, 1, 0, mapFrom, p.Position()) && !position.AreInRange3(1, 1, 0, mapFrom, walkPos) {
				rv, moved := g.internalMoveItem(&p.Creature, fromCyl, cyl{p: p}, item, indexWhereever, uint32(count), 0)
				if rv != enums.RET_NOERROR {
					p.SendCancelMessage(rv)
					return false
				}
				itemPos, itemStack = g.itemPosition(moved)
			}
			if path, ok := g.getPathTo(&p.Creature, walkPos, -1); ok {
				g.postTask(func() { g.PlayerAutoWalk(pid, path) })
				p.setNextWalkActionTask(&walkTask{delay: time.Duration(p.stepDuration()) * time.Millisecond,
					fn: func() { g.playerMoveItem(pid, itemPos, spriteID, itemStack, toPos, count) }})
				return true
			}
			p.SendCancelMessage(enums.RET_THEREISNOWAY)
			return false
		}
	}
	if !throwAnywhere {
		throw := int32(2)
		if item.Type().Pickupable {
			throw = 15
		}
		if absInt(int32(playerPos.X)-int32(mapTo.X)) > throw || absInt(int32(playerPos.Y)-int32(mapTo.Y)) > throw ||
			absInt(int32(mapFrom.Z)-int32(mapTo.Z))*4 > throw {
			p.SendCancelMessage(enums.RET_DESTINATIONOUTOFREACH)
			return false
		}
		if !g.canThrowObjectTo(mapFrom, mapTo, true, maxClientViewportX, maxClientViewportY) {
			p.SendCancelMessage(enums.RET_CANNOTTHROW)
			return false
		}
	}
	return g.tryPlayerItemMove(p, pid, move, fromTile, toTile, count)
}

type playerItemMove struct {
	fromPos, toPos position.Position
	from, to       cyl
	item           *Item
	toIndex        int32
}

func (g *Game) resolvePlayerItemMove(p *Player, fromPos position.Position, spriteID uint16, fromStack int16, toPos position.Position) playerItemMove {
	from := g.internalGetCylinder(p, fromPos)
	fromIndex := moveIndex(fromPos, fromStack)
	item, _ := g.internalGetThing(p, fromPos, int32(fromIndex), uint32(spriteID), stackposMove)
	if item == nil {
		return playerItemMove{}
	}
	to := g.internalGetCylinder(p, toPos)
	toIndex := int32(moveIndex(toPos, 0))
	if !from.ok() || !to.ok() || item.Type().ClientID != spriteID {
		return playerItemMove{}
	}
	return playerItemMove{fromPos: fromPos, toPos: toPos, from: from, to: to, item: item, toIndex: toIndex}
}

func (g *Game) tryPlayerItemMove(p *Player, pid uint32, move playerItemMove, fromTile, toTile *Tile, count uint8) bool {
	item, fromCyl, toCyl := move.item, move.from, move.to
	actorTile := p.tile
	originalParent, _ := itemCyl(item)
	wasPresent := fromCyl.present(item)
	if g.Scripts != nil && !g.Scripts.OnMoveItem(&p.Creature, item, fromTile.pos, toTile.pos) {
		return false
	}
	currentParent, _ := itemCyl(item)
	if g.livePlayer(pid) != p || p.tile != actorTile || item.IsRemoved() || currentParent != originalParent ||
		wasPresent && !fromCyl.present(item) ||
		g.internalGetCylinder(p, move.fromPos) != fromCyl || cylinderTile(fromCyl) != fromTile || g.Map.TileAt(fromTile.pos) != fromTile ||
		g.internalGetCylinder(p, move.toPos) != toCyl || cylinderTile(toCyl) != toTile || g.Map.TileAt(toTile.pos) != toTile {
		return false
	}
	if !wasPresent {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return false
	}
	rv, _ := g.internalMoveItem(&p.Creature, fromCyl, toCyl, item, move.toIndex, uint32(count), 0)
	if rv == enums.RET_NOERROR {
		return true
	}
	p.SendCancelMessage(rv)
	return false
}

func (g *Game) internalTeleport(c *Creature, it *Item, to position.Position, force bool, flags uint32, full bool) enums.ReturnValue {
	switch {
	case c != nil:
		if to == c.Position() {
			return enums.RET_NOERROR
		}
		if c.IsRemoved() || c.tile == nil || g.sessionPlayerReserved(c.player) {
			return enums.RET_NOTPOSSIBLE
		}
		dest := g.Map.TileAt(to)
		if dest == nil {
			return enums.RET_NOTPOSSIBLE
		}
		if full {
			return g.internalMoveCreatureTo(nil, c, c.tile, dest, flags, force)
		}
		g.moveCreatureTile(nil, c, c.tile, dest, force)
		return enums.RET_NOERROR
	case it != nil:
		if to == it.Position() {
			return enums.RET_NOERROR
		}
		if it.IsRemoved() {
			return enums.RET_NOTPOSSIBLE
		}
		dest := g.Map.TileAt(to)
		if dest == nil {
			return enums.RET_NOTPOSSIBLE
		}
		from, _ := itemCyl(it)
		rv, _ := g.internalMoveItem(nil, from, cyl{t: dest}, it, indexWhereever, uint32(it.ItemCount()), flags)
		return rv
	}
	return enums.RET_NOTPOSSIBLE
}

// CreateItemAt creates and places an item at the requested position.
func (g *Game) CreateItemAt(id uint16, count uint32, pos position.Position) (*Item, CreateItemResult) {
	return g.CreateItemAtWide(uint32(id), count, pos)
}

// CreateItemAtWide validates a wide item ID before creating and placing the item.
func (g *Game) CreateItemAtWide(id uint32, count uint32, pos position.Position) (*Item, CreateItemResult) {
	g.assertOnQueue("CreateItemAt")
	ty := g.Items.Get(int32(id))
	tile := g.Map.TileAt(pos)
	if tile == nil {
		if ty.Group != items.GroupGround {
			return nil, CreateItemMissingTile
		}
		item := g.CreateItem(uint16(id), 0)
		if item == nil {
			return nil, CreateItemUnknownItem
		}
		tile = newTile(pos, false, nil)
		tile.InternalAddItem(item)
		g.SetTile(pos.X, pos.Y, pos.Z, tile)
		return item, CreateItemPlaced
	}
	itemCount, subType := int32(1), int32(count)
	if ty.HasSubType() {
		if ty.Stackable {
			itemCount = cppInt32(math.Ceil(float64(float32(count) / 100)))
		}
	} else {
		itemCount = int32(max(1, count))
		subType = 1
	}
	var last *Item
	for itemCount > 0 {
		stackCount := min(100, subType)
		item := g.CreateItem(uint16(id), uint16(stackCount))
		if item == nil {
			return last, CreateItemUnknownItem
		}
		if ty.Stackable {
			subType -= stackCount
		}
		var remainder uint32
		var stack *Item
		if g.internalAddItem(cyl{t: tile}, item, indexWhereever, FLAG_NOLIMIT, &remainder, &stack) != enums.RET_NOERROR {
			return last, CreateItemAddRefused
		}
		itemCount--
		if itemCount > 0 {
			continue
		}
		if hasParent(item) {
			return item, CreateItemPlaced
		}
		return nil, CreateItemPlaced
	}
	return nil, CreateItemPlaced
}

// Relocate moves selected items and creatures from one tile to another.
func (g *Game) Relocate(from, to position.Position, creatures, unmovable bool) bool {
	g.assertOnQueue("Relocate")
	fromTile, toTile := g.Map.TileAt(from), g.Map.TileAt(to)
	if fromTile == nil || toTile == nil {
		return false
	}
	if fromTile == toTile {
		return true
	}
	for i := int(fromTile.ThingCount()) - 1; i >= 0; i-- {
		it, c := fromTile.GetThing(uint32(i))
		switch {
		case it != nil:
			ty := it.Type()
			if !ty.IsGroundTile() && !ty.AlwaysOnTop && !it.IsMagicField() {
				var flags uint32
				if unmovable {
					flags = FLAG_IGNORENOTMOVEABLE
				}
				g.internalTeleport(nil, it, to, true, flags, true)
			}
		case creatures && c != nil:
			g.internalTeleport(c, nil, to, false, FLAG_NOLIMIT, true)
		}
	}
	return true
}
