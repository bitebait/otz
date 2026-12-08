// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

func (g *Game) addThing(actor *Creature, d cyl, index int32, it *Item) bool {
	switch {
	case d.p != nil:
		if index <= 0 || index > 11 {
			return false
		}
		p := d.p
		it.setWorldParent(nil, nil, p)
		p.inventory[index] = it
		p.sendInventoryToCast(func(c InventoryClient) { c.SendAddInventoryItem(Slot(index), it) })
	case d.c != nil && d.c.IsTrashHolder():
		g.addItemToTrashHolder(actor, d.c, it)
		return false
	case d.c != nil && d.c.IsMailbox():
		g.sendAtMailbox(actor, it)
		return false
	case d.c != nil:
		c := d.c
		if index >= int32(c.ContainerCapacity()) {
			return false
		}
		c.internalAddThing(it)
		if hasParent(c) {
			g.onAddContainerItem(c, it)
		}
	case d.t != nil:
		tile := d.t
		if len(tile.items) >= maxTileItems {
			return false
		}
		if g.cfgBool(config.StoreTrash) && !tile.HasFlag(TILESTATE_TRASHED) {
			g.trashTiles = append(g.trashTiles, tile.pos)
			tile.SetFlag(TILESTATE_TRASHED)
		}
		if old := tile.ground; it.IsGroundTile() && old != nil {
			g.replaceThing(d, old, it)
			g.postRemove(actor, d, cyl{}, old, SLOT_WHEREEVER, true)
			g.onUpdateTile(tile)
			if house := tile.House(); house != nil {
				house.registerHouseItem(tile, it, true)
			}
			return true
		}
		if it.IsMagicField() && g.addFieldReplacing(actor, d.t) {
			return false
		}
		if it.Type().IsSplash() && it.Type().AlwaysOnTop {
			for _, o := range d.t.TopItems() {
				if !o.Type().IsSplash() {
					continue
				}
				g.removeThing(d, o, 1)
				o.tile = nil
				g.postRemove(actor, d, cyl{}, o, SLOT_WHEREEVER, true)
				break
			}
		}
		if !it.IsAlwaysOnTop() && it.ID == uint16(enums.ITEM_WATERBALL_SPLASH) && !tile.HasFlag(TILESTATE_TRASHHOLDER) {
			it.setID(uint16(enums.ITEM_WATERBALL))
		}
		tile.addItem(it, true)
		pos := d.t.pos
		list := g.spectators(pos)
		for _, s := range list {
			if p := s.player; p != nil {
				p.sendMapToCast(func(c MapCreatureClient) { c.SendAddTileItem(d.t, pos, uint32(d.t.clientIndexOfItem(it, p)), it) })
			}
		}
		for _, s := range list {
			s.monster.cacheWalkTile(tile)
		}
	}
	return true
}

func (g *Game) addItemToTrashHolder(actor *Creature, holder, it *Item) {
	if it == holder || !it.IsMoveable() {
		return
	}
	effect := holder.trashEffect()
	if tile := holder.Tile(); effect == enums.MAGIC_EFFECT_LOSE_ENERGY && tile != nil &&
		(tile.HasFlag(TILESTATE_PROTECTIONZONE) || tile.HasFlag(TILESTATE_OPTIONALZONE)) {
		switch it.ID {
		case uint16(enums.ITEM_WATERBALL_SPLASH):
			return
		case uint16(enums.ITEM_WATERBALL):
			g.transformItem(it, uint16(enums.ITEM_WATERBALL_SPLASH), -1)
			return
		}
	}
	g.removeItemWithActor(actor, it, -1)
	if tile := holder.Tile(); effect != enums.MAGIC_EFFECT_NONE && tile != nil {
		g.addMagicEffect(tile.pos, uint8(effect))
	}
}

func (g *Game) slotBefore(d cyl, it *Item) Slot {
	if d.p != nil {
		return d.p.slotOf(it)
	}
	return SLOT_WHEREEVER
}

func (g *Game) postAdd(actor *Creature, d, oldParent cyl, it *Item) {
	g.postAddOnTrajectory(actor, d, oldParent, it, nil)
}

func (g *Game) postAddOnTrajectory(actor *Creature, d, oldParent cyl, it *Item, active teleportTrajectory) {
	if g.staging() {
		g.deferFx(func() { g.postAddOnTrajectory(actor, d, oldParent, it, active) })
		return
	}
	parent := d.notificationParent()
	if p := parent.p; p != nil {
		if d.p != nil {
			if slot := p.slotOf(it); slot != SLOT_WHEREEVER {
				g.playerEquipEvent(p, it, slot, false)
			}
		}
		updateGoods := true
		if !d.depotLinkParent() {
			updateGoods = oldParent.notificationParent().p != p
			p.afterInventoryChange()
		}
		p.windowAfterAdd(it)
		if updateGoods {
			p.notifyShopGoods(it)
		}
		return
	}
	if t := parent.t; t != nil {
		for _, s := range g.spectators(t.pos) {
			if p := s.player; p != nil {
				p.windowAfterAdd(it)
			}
		}
		if d.t != nil {
			g.tileItemMoved(actor, it, t, true)
			g.tileRedirect(actor, t, nil, it, active)
		}
	}
}

func (g *Game) postRemove(actor *Creature, d, _ cyl, it *Item, slot Slot, complete bool) {
	if g.staging() {
		g.deferFx(func() { g.postRemove(actor, d, cyl{}, it, slot, complete) })
		return
	}
	parent := d.notificationParent()
	if p := parent.p; p != nil {
		if d.p != nil && slot != SLOT_WHEREEVER {
			g.playerDeEquipEvent(p, it, slot, complete)
		}
		if !d.depotLinkParent() {
			p.afterInventoryChange()
		}
		p.windowAfterRemove(it)
		p.notifyShopGoods(it)
		return
	}
	if t := parent.t; t != nil {
		if t.ThingCount() > 8 {
			g.onUpdateTile(t)
		}
		for _, s := range g.spectators(t.pos) {
			if p := s.player; p != nil {
				p.windowAfterRemove(it)
			}
		}
		g.tileItemMoved(actor, it, t, false)
	}
}

func (p *Player) afterInventoryChange() {
	p.updateInventoryWeight()
	p.updateItemsLight(false)
	p.updateWeapon()
	p.sendStatusToCast(PlayerStatusClient.SendStats)
}

func (t *Tile) clientIndexOfItem(it *Item, p *Player) int32 {
	if t.ground == it {
		return 0
	}
	n := int32(0)
	if t.ground == nil {
		n--
	}
	for _, o := range t.TopItems() {
		n++
		if o == it {
			return n
		}
	}
	for _, c := range t.Creatures() {
		if p.CanSeeCreature(c) {
			n++
		}
	}
	for _, o := range t.DownItems() {
		n++
		if o == it {
			return n
		}
	}
	return -1
}

func (g *Game) internalAddItem(dest cyl, it *Item, index int32, flags uint32, remainder *uint32, stack **Item) enums.ReturnValue {
	*stack = nil
	return g.addItemWithActor(nil, dest, it, index, flags, remainder, stack)
}

func (g *Game) addItemWithActor(actor *Creature, dest cyl, it *Item, index int32, flags uint32, remainder *uint32, stack **Item) enums.ReturnValue {
	*remainder = 0
	if !dest.ok() || it == nil {
		return enums.RET_NOTPOSSIBLE
	}
	from, attached := itemCyl(it)
	if !g.waitRentMove(from, dest, it, nil) || attached && !from.present(it) {
		return enums.RET_NOTPOSSIBLE
	}
	target := g.queryDestination(dest, &index, it, stack, &flags)
	if ret := g.queryAdd(target, index, it, uint32(it.ItemCount()), flags); ret != enums.RET_NOERROR {
		return ret
	}
	maxQ, ret := g.queryMaxCount(dest, indexWhereever, it, uint32(it.ItemCount()), flags)
	if ret != enums.RET_NOERROR {
		return ret
	}
	if toItem := *stack; it.IsStackable() && toItem != nil {
		m := min(uint32(it.ItemCount()), maxQ)
		var n uint32
		if toItem.ID == it.ID {
			n = min(100-uint32(toItem.ItemCount()), m)
			g.updateStack(target, toItem, uint16(uint32(toItem.ItemCount())+n))
		}
		if count := m - n; count > 0 {
			if uint32(it.ItemCount()) != count {
				rest := g.CreateItem(it.ID, uint16(count))
				var r uint32
				var st *Item
				ret := g.addItemWithActor(nil, dest, rest, indexWhereever, flags, &r, &st)
				if ret != enums.RET_NOERROR {
					*remainder = count
				}
				return ret
			}
		} else {
			return enums.RET_NOERROR
		}
	}
	if g.addThing(actor, target, index, it) {
		g.postAdd(actor, target, cyl{}, it)
	}
	return enums.RET_NOERROR
}

func (g *Game) updateStack(target cyl, item *Item, count uint16) {
	if target.t != nil {
		item.SetItemCount(count)
		g.sendUpdateTileItem(target.t, item, item, item.Type())
		return
	}
	old := item.Weight()
	item.SetItemCount(count)
	diff := item.Weight() - old
	if target.c != nil {
		for a := target.c; a != nil; a = a.parentContainer() {
			if a.ext != nil {
				a.ext.totalWeight += diff
			}
		}
		if hasParent(target.c) {
			g.onUpdateContainerItem(target.c, g.indexOfThing(target, item), item, item)
		}
	}
	if p := target.p; p != nil {
		if slot := p.slotOf(item); slot != SLOT_WHEREEVER {
			p.sendInventoryToCast(func(c InventoryClient) { c.SendUpdateInventoryItem(slot, item) })
			g.checkTradeState(p, item)
		}
	}
}

// AddPlayerItem attempts to place an item in the player's inventory.
func (g *Game) AddPlayerItem(p *Player, item *Item, dropOnMap bool, slot Slot) (enums.ReturnValue, bool) {
	return g.addPlayerItem(nil, p, item, dropOnMap, slot)
}

func (g *Game) addPlayerItem(actor *Creature, p *Player, item *Item, dropOnMap bool, slot Slot) (enums.ReturnValue, bool) {
	var toItem *Item
	var remainder uint32
	count := uint32(item.ItemCount())
	ret := g.addItemWithActor(actor, cyl{p: p}, item, int32(slot), 0, &remainder, &toItem)
	if ret != enums.RET_NOERROR && dropOnMap && p.tile != nil {
		if remainder == 0 {
			var r uint32
			var st *Item
			ret = g.addItemWithActor(actor, cyl{t: p.tile}, item, int32(slot), FLAG_NOLIMIT, &r, &st)
		} else if rest := g.CreateItem(item.ID, uint16(remainder)); rest != nil {
			var r uint32
			var st *Item
			if g.addItemWithActor(actor, cyl{t: p.tile}, rest, indexWhereever, FLAG_NOLIMIT, &r, &st) == enums.RET_NOERROR {
				ret = enums.RET_NOERROR
			}
		}
	}
	if ret != enums.RET_NOERROR && remainder != 0 && toItem != nil {
		g.transformItem(toItem, toItem.ID, int32(uint32(toItem.ItemCount())-(count-remainder)))
	}
	return ret, hasParent(item)
}

// AddContainerItem attempts to insert an item into a container.
func (g *Game) AddContainerItem(container, item *Item) (enums.ReturnValue, bool) {
	var remainder uint32
	var st *Item
	ret := g.internalAddItem(cyl{c: container}, item, indexWhereever, 0, &remainder, &st)
	return ret, hasParent(item)
}

func hasParent(it *Item) bool {
	return it.tile != nil || it.parentContainer() != nil || it.parentPlayer() != nil
}

func itemCyl(it *Item) (cyl, bool) {
	switch {
	case it.tile != nil:
		return cyl{t: it.tile}, true
	case it.parentContainer() != nil:
		return cyl{c: it.parentContainer()}, true
	case it.parentPlayer() != nil:
		return cyl{p: it.parentPlayer()}, true
	}
	return cyl{}, false
}

func (p *Player) slotOf(it *Item) Slot {
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		if p.inventory[s] == it {
			return s
		}
	}
	return SLOT_WHEREEVER
}

func (d cyl) present(it *Item) bool {
	switch {
	case d.p != nil:
		return d.p.slotOf(it) != SLOT_WHEREEVER
	case d.c != nil:
		for _, o := range d.c.Contents() {
			if o == it {
				return true
			}
		}
	case d.t != nil:
		if d.t.ground == it {
			return true
		}
		for _, o := range d.t.items {
			if o == it {
				return true
			}
		}
	}
	return false
}

func (g *Game) internalRemoveItem(it *Item, count int32) enums.ReturnValue {
	return g.removeItemWithActor(nil, it, count)
}

func (g *Game) removeItemWithActor(actor *Creature, it *Item, count int32) enums.ReturnValue {
	if it == nil {
		return enums.RET_NOTPOSSIBLE
	}
	if it.isVirtual() {
		if !it.canRemove() {
			return enums.RET_NOTPOSSIBLE
		}
		// A virtual cylinder keeps the item's parent and count.
		g.itemOnRemoved(it)
		return enums.RET_NOERROR
	}
	d, ok := itemCyl(it)
	if !ok || !g.waitRentMove(d, cyl{}, it, nil) || !d.present(it) {
		return enums.RET_NOTPOSSIBLE
	}
	if count == -1 {
		count = int32(it.ItemCount())
	}
	removeCount := uint32(count) // Preserve the unsigned count passed to item queries and removal.
	if removeCount == 0 || (it.IsStackable() && removeCount > uint32(it.ItemCount())) {
		return enums.RET_NOTPOSSIBLE
	}
	if !it.canRemove() {
		return enums.RET_NOTPOSSIBLE
	}
	slot := g.slotBefore(d, it)
	g.removeThing(d, it, removeCount)
	g.postRemove(actor, d, cyl{}, it, slot, it.IsRemoved())
	if it.IsRemoved() {
		g.deferContainerRelease(it)
	}
	g.itemOnRemoved(it) // Also runs after reducing a stack that stays in place.
	return enums.RET_NOERROR
}

func (g *Game) unregisterRemovedItem(it *Item) {
	if it.UniqueID() != 0 && g.Scripts != nil {
		if registry, ok := g.Scripts.(interface{ RemoveUniqueThingIfCurrent(*Item) }); ok {
			registry.RemoveUniqueThingIfCurrent(it)
		} else {
			g.Scripts.RemoveUniqueThing(it)
		}
	}
	if house := it.doorHouse(); house != nil {
		house.removeDoor(it)
	}
	if house := it.bedHouse(); house != nil && it.IsRemoved() {
		house.removeBed(it)
		it.ext.bedHouse = nil
	}
}

func (g *Game) itemOnRemoved(it *Item) {
	if g.staging() {
		g.deferFx(func() { g.itemOnRemoved(it) })
		return
	}
	g.releaseItemRaidRef(it)
	g.unregisterRemovedItem(it)
}

// Broadcast once per window that displays this exact container.
func containerViewers(c *Item, spectators []*Creature, send func(p *Player, cid uint8)) {
	for _, s := range spectators {
		p := s.player
		if p == nil {
			continue
		}
		for _, cid := range p.openContainerIDs() {
			if p.openContainers[cid] == c {
				send(p, cid)
			}
		}
	}
}

func (g *Game) containerSpectators(c *Item) []*Creature {
	top := rootItem(c)
	if top.tile == nil && top.parentPlayer() == nil {
		return nil
	}
	var list []*Creature
	g.getSpectators(&list, c.Position(), false, false, 2, 2, 2, 2)
	return list
}

// Container IDs are kept in window opening order.
func (p *Player) openContainerIDs() []uint8 { return p.containerOrder }

func (g *Game) onAddContainerItem(c, item *Item) {
	spectators := g.containerSpectators(c)
	containerViewers(c, spectators, func(p *Player, cid uint8) {
		p.sendInventoryToCast(func(c InventoryClient) { c.SendAddContainerItem(cid, item) })
	})
	for _, spectator := range spectators {
		if p := spectator.player; p != nil {
			g.checkTradeState(p, item)
		}
	}
}

func (g *Game) onUpdateContainerItem(c *Item, index int32, oldItem, newItem *Item) {
	spectators := g.containerSpectators(c)
	containerViewers(c, spectators, func(p *Player, cid uint8) {
		p.sendInventoryToCast(func(c InventoryClient) { c.SendUpdateContainerItem(cid, uint8(index), newItem) })
		if g.containerUpdated != nil {
			g.containerUpdated(p, cid, c, oldItem, newItem)
		}
	})
	for _, spectator := range spectators {
		if p := spectator.player; p != nil {
			if oldItem != newItem {
				g.checkContainerRemovalTrade(p, c, oldItem)
			}
			g.checkTradeState(p, oldItem)
		}
	}
}

func (g *Game) onRemoveContainerItem(c *Item, index int32, item *Item) {
	spectators := g.containerSpectators(c)
	containerViewers(c, spectators, func(p *Player, cid uint8) {
		p.sendInventoryToCast(func(c InventoryClient) { c.SendRemoveContainerItem(cid, uint8(index)) })
	})
	for _, spectator := range spectators {
		if p := spectator.player; p != nil {
			g.checkContainerRemovalTrade(p, c, item)
		}
	}
}

func (g *Game) queryRemove(d cyl, it *Item, count, flags uint32) enums.ReturnValue {
	if d.virtual && it != nil && !hasParent(it) {
		return enums.RET_NOERROR
	}
	if g.indexOfThing(d, it) == -1 {
		return enums.RET_NOTPOSSIBLE
	}
	if it == nil || count == 0 || (it.IsStackable() && count > uint32(it.ItemCount())) {
		return enums.RET_NOTPOSSIBLE
	}
	if !it.IsMoveable() && flags&FLAG_IGNORENOTMOVEABLE == 0 {
		if d.t != nil {
			return enums.RET_NOTPOSSIBLE
		}
		return enums.RET_NOTMOVEABLE
	}
	return enums.RET_NOERROR
}
