// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func (it *Item) setID(newID uint16) {
	nt, pt := it.g.Items.Get(int32(newID)), it.Type()
	it.ID = newID
	newDuration := nt.DecayTime * 1000
	if newDuration == 0 && !nt.StopTime && nt.DecayTo == -1 {
		it.attrs.Erase("decaying")
		it.attrs.Erase("duration")
	}
	it.attrs.Erase("corpseowner")
	if newDuration > 0 && (!pt.StopTime || !it.attrs.HasInt("duration")) {
		it.SetDecaying(DECAYING_FALSE)
		it.SetDuration(int32(newDuration))
	}
}

func (it *Item) canTransform() bool { return it.flags&itemCannotTransform == 0 }

func (it *Item) setDefaultSubtype() {
	it.SetItemCount(1)
	typ := it.Type()
	switch {
	case typ.IsFluidContainer() || typ.IsSplash():
		it.SetFluidType(0)
	case typ.Charges != 0:
		it.SetCharges(uint16(typ.Charges))
	}
}

func (it *Item) copyAttributes(from *Item) {
	if from != nil && from.attrs.Len() != 0 {
		it.attrs = from.attrs.clone()
	}
	it.attrs.Erase("decaying")
	it.attrs.Erase("duration")
	if it.IsDoor() && from != nil && from.IsDoor() {
		if raw, ok := from.getDoorAccessList(); ok {
			it.setDoorAccessList(raw, it.g.houseLookup())
		}
	}
}

func (g *Game) updateThing(d cyl, it *Item, id uint16, count int32, resetSubtype bool) {
	update := func() {
		it.setID(id)
		if resetSubtype {
			it.setDefaultSubtype()
		}
		if count != -1 {
			it.SetSubType(uint16(count))
		}
	}
	switch {
	case d.p != nil:
		slot := d.p.slotOf(it)
		update()
		if slot != SLOT_WHEREEVER {
			d.p.sendInventoryToCast(func(c InventoryClient) { c.SendUpdateInventoryItem(slot, it) })
		}
		g.checkTradeState(d.p, it)
	case d.c != nil:
		before := it.Weight()
		update()
		diff := it.Weight() - before
		for a := d.c; a != nil; a = a.parentContainer() {
			if a.ext != nil {
				a.ext.totalWeight += diff
			}
		}
		if hasParent(d.c) {
			g.onUpdateContainerItem(d.c, g.indexOfThing(d, it), it, it)
		}
	case d.t != nil:
		oldType := it.Type()
		d.t.updateTileFlagsRemove(it)
		update()
		d.t.updateTileFlags(it)
		g.sendUpdateTileItem(d.t, it, it, oldType)
	}
}

func (g *Game) sendUpdateTileItem(t *Tile, old, it *Item, oldType *items.ItemType) {
	list := g.spectators(t.pos)
	for _, s := range list {
		if p := s.player; p != nil {
			if stack := t.clientIndexOfItem(it, p); stack >= 0 {
				p.sendMapToCast(func(c MapCreatureClient) { c.SendUpdateTileItem(t, t.pos, uint32(stack), it) })
			}
		}
	}
	newType := it.Type()
	cacheChanged := oldType.BlockSolid || oldType.BlockPathFind || newType.BlockSolid || newType.BlockPathFind
	for _, s := range list {
		if cacheChanged {
			s.monster.cacheWalkTile(t)
		}
		if p := s.player; p != nil {
			if old != it {
				g.checkTileRemovalTrade(p, old)
			}
			if p.trade.item == old && p.trade.phase != tradeTransfer {
				g.closeTrade(p)
			}
		}
	}
}

func (g *Game) replaceThing(d cyl, old, nu *Item) {
	switch {
	case d.p != nil:
		slot := d.p.slotOf(old)
		if slot == SLOT_WHEREEVER {
			return
		}
		d.p.sendInventoryToCast(func(c InventoryClient) { c.SendUpdateInventoryItem(slot, nu) })
		if old != nu {
			g.checkRemovedItemTrade(d.p, old)
		}
		g.checkTradeState(d.p, old)
		nu.setWorldParent(nil, nil, d.p)
		d.p.inventory[slot] = nu
	case d.c != nil:
		c := d.c
		i := slices.Index(c.Contents(), old)
		if i < 0 {
			return
		}
		c.updateItemWeight(nu.Weight() - old.Weight())
		c.ext.contentsPrefix = nil
		c.ext.contents = slices.Insert(c.ext.contents, i, nu)
		nu.setWorldParent(nil, c, nil)
		if hasParent(c) {
			g.onUpdateContainerItem(c, int32(i), old, nu)
		}
		if i = slices.Index(c.Contents(), old); i >= 0 {
			old.clearParentContainer()
			c.ext.contents = slices.Delete(c.ext.contents, i, i+1)
		}
		return
	case d.t != nil:
		t := d.t
		switch {
		case t.ground == old:
			t.ground = nu
		default:
			for i, o := range t.items {
				if o == old {
					t.items[i] = nu
					break
				}
			}
		}
		nu.setWorldParent(t, nil, nil)
		t.updateTileFlagsRemove(old)
		t.updateTileFlags(nu)
		g.sendUpdateTileItem(t, old, nu, old.Type())
	}
	old.setParent(nil, nil, nil)
}

func (g *Game) removeThing(d cyl, it *Item, count uint32) {
	partial := it.IsStackable() && count != uint32(it.ItemCount())
	switch {
	case d.p != nil:
		slot := d.p.slotOf(it)
		if slot == SLOT_WHEREEVER {
			return
		}
		if partial {
			it.SetItemCount(uint16(max(0, int32(it.ItemCount())-int32(count))))
			d.p.sendInventoryToCast(func(c InventoryClient) { c.SendUpdateInventoryItem(slot, it) })
			g.checkTradeState(d.p, it)
			return
		}
		d.p.sendInventoryToCast(func(c InventoryClient) { c.SendRemoveInventoryItem(slot) })
		g.checkRemovedItemTrade(d.p, it)
		it.setParentPlayer(nil)
		d.p.inventory[slot] = nil
	case d.c != nil:
		c := d.c
		if partial {
			before := it.Weight()
			it.SetItemCount(uint16(max(0, int32(it.ItemCount())-int32(count))))
			diff := it.Weight() - before
			for a := c; a != nil; a = a.parentContainer() {
				if a.ext != nil {
					a.ext.totalWeight += diff
				}
			}
			if hasParent(c) {
				g.onUpdateContainerItem(c, g.indexOfThing(d, it), it, it)
			}
			return
		}
		i := slices.Index(c.Contents(), it)
		if i < 0 {
			return
		}
		if hasParent(c) {
			if c.parentContainer() != nil {
				c.parentContainer().updateItemWeight(-it.Weight())
			}
			g.onRemoveContainerItem(c, int32(i), it)
		}
		if i = slices.Index(c.Contents(), it); i >= 0 {
			c.ext.totalWeight -= it.Weight()
			it.clearParentContainer()
			c.ext.contents = slices.Delete(c.ext.contents, i, i+1)
		}
	case d.t != nil:
		t := d.t
		if partial {
			t.updateTileFlagsRemove(it)
			it.SetItemCount(uint16(max(0, int32(it.ItemCount())-int32(count))))
			t.updateTileFlags(it)
			g.sendUpdateTileItem(t, it, it, it.Type())
			return
		}
		list := g.spectators(t.pos)
		stackpos := make([]int32, len(list))
		for i, s := range list {
			if p := s.player; p != nil && p.client != nil {
				stackpos[i] = t.clientIndexOfItem(it, p)
			}
		}
		if !t.removeItem(it) {
			return
		}
		for i, s := range list {
			if p := s.player; p != nil {
				p.sendMapToCast(func(c MapCreatureClient) { c.SendRemoveTileItem(t, t.pos, uint32(stackpos[i])) })
			}
		}
		typ := it.Type()
		for _, s := range list {
			if typ.BlockSolid || typ.BlockPathFind || typ.IsGroundTile() {
				s.monster.cacheWalkTile(t)
			}
			if p := s.player; p != nil {
				g.checkTileRemovalTrade(p, it)
			}
		}
	}
}

func (t *Tile) removeItem(it *Item) bool {
	if t.ground == it {
		t.ground = nil
		t.thingCount--
	} else {
		found := false
		for i, o := range t.items {
			if o == it {
				if i < int(t.downItemCount) {
					t.downItemCount--
				}
				t.items = slices.Delete(t.items, i, i+1)
				t.thingCount--
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	it.tile = nil
	t.updateTileFlagsRemove(it)
	return true
}

func (t *Tile) updateTileFlagsRemove(item *Item) {
	var removedDirection, hasDirection bool
	for i, bit := range floorChangeFlags {
		if !t.HasFlag(bit) {
			continue
		}
		if item.FloorChange(i) && t.findItemExcept(item, func(other *Item) bool { return other.FloorChange(i) }) == nil {
			t.ResetFlag(bit)
			removedDirection = true
		} else {
			hasDirection = true
		}
	}
	if removedDirection && !hasDirection {
		// Only the first floor-changing item sets the directions when inserted.
		t.ResetFlag(TILESTATE_FLOORCHANGE)
		if other := t.findItemExcept(item, func(other *Item) bool { return itemFloorChangeFlags(other) != 0 }); other != nil {
			t.SetFlag(TILESTATE_FLOORCHANGE | itemFloorChangeFlags(other))
		}
	}
	var flag TileFlags
	switch item.kind {
	case kindTeleport:
		flag = TILESTATE_TELEPORT
	case kindMagicField:
		flag = TILESTATE_MAGICFIELD
	case kindMailbox:
		flag = TILESTATE_MAILBOX
	case kindTrashHolder:
		flag = TILESTATE_TRASHHOLDER
	case kindBed:
		flag = TILESTATE_BED
	case kindDepot:
		flag = TILESTATE_DEPOT
	}
	if flag != 0 && t.findItemExcept(item, func(other *Item) bool { return other.kind == item.kind }) == nil {
		t.ResetFlag(flag)
	}
	for _, f := range [...]struct {
		prop ItemProperty
		flag TileFlags
	}{
		{BLOCKSOLID, TILESTATE_BLOCKSOLID}, {IMMOVABLEBLOCKSOLID, TILESTATE_IMMOVABLEBLOCKSOLID},
		{BLOCKPATH, TILESTATE_BLOCKPATH}, {NOFIELDBLOCKPATH, TILESTATE_NOFIELDBLOCKPATH},
		{IMMOVABLENOFIELDBLOCKPATH, TILESTATE_IMMOVABLENOFIELDBLOCKPATH},
	} {
		if item.HasProperty(f.prop) && t.findItemExcept(item, func(other *Item) bool { return other.HasProperty(f.prop) }) == nil {
			t.ResetFlag(f.flag)
		}
	}
}

func itemFloorChangeFlags(item *Item) (flags TileFlags) {
	for i, bit := range floorChangeFlags {
		if item.FloorChange(i) {
			flags |= bit
		}
	}
	return flags
}

func (t *Tile) findItemExcept(except *Item, matches func(*Item) bool) *Item {
	if t.ground != nil && t.ground != except && matches(t.ground) {
		return t.ground
	}
	for _, o := range t.items {
		if o != except && matches(o) {
			return o
		}
	}
	return nil
}

// PrepareMutation checks that script code can edit an item without changing a pending write.
func (it *Item) PrepareMutation() bool {
	d, attached := itemCyl(it)
	if !attached || it.g == nil {
		return true
	}
	g := it.g
	s := &g.saves.session
	if !g.rentReserved() && len(s.owners)+len(s.departures) == 0 {
		return true
	}
	return g.waitRentCylinder(d) && d.present(it)
}

// LinkScriptGroundMutation records the origin before a callback can consume a marked item
// and give its value to a player.
func (it *Item) LinkScriptGroundMutation(playerID uint32) {
	g := it.g
	if g == nil || !g.durableLinksOn() {
		return
	}
	from, attached := itemCyl(it)
	if !attached {
		return
	}
	if _, state := g.durableOwner(from); state != ownerNone {
		return
	}
	p := g.livePlayer(playerID)
	key, state := g.durableOwner(cyl{p: p})
	if state == ownerDurable {
		d := &g.saves.durable
		d.visitGroundOrigins(from, it, func(origin durableKey) { d.linkGroundOwner(origin, key) })
	}
}

func (g *Game) replaceGroundMark(from, replacement, merged *Item) {
	d := &g.saves.durable
	mark := d.ground[from]
	if mark.n == 0 || g.staging() {
		return
	}
	d.forgetGround(from)
	marks := []groundMark{mark}
	g.markGround(replacement, marks)
	g.markGround(merged, marks)
}

// A new count of -1 keeps the subtype unless the item changes groups.
func (g *Game) transformItem(item *Item, newID uint16, newCount int32) *Item {
	if item.ID == newID && (newCount == -1 || (newCount == int32(item.SubType()) && newCount != 0)) {
		return item
	}
	d, ok := itemCyl(item)
	if !ok || !g.waitRentCylinder(d) {
		return nil
	}
	if !d.present(item) {
		return item
	}
	if !item.canTransform() {
		return item
	}
	cur, nu := item.Type(), g.Items.Get(int32(newID))
	create := func() *Item {
		if newCount == -1 {
			return g.CreateItem(newID, 0)
		}
		return g.CreateItem(newID, uint16(newCount))
	}
	if cur.AlwaysOnTop != nu.AlwaysOnTop {
		if g.internalRemoveItem(item, -1) != enums.RET_NOERROR {
			return item
		}
		ni := create()
		if ni == nil {
			return nil
		}
		ni.copyAttributes(item)
		var remainder uint32
		var stack *Item
		ret := g.internalAddItem(d, ni, indexWhereever, FLAG_NOLIMIT, &remainder, &stack)
		g.replaceGroundMark(item, ni, stack)
		if ret == enums.RET_NOERROR {
			return ni
		}
		return nil
	}
	if cur.Type == nu.Type {
		if newCount == 0 && (item.IsStackable() || cur.Charges > 0) {
			if !item.IsStackable() && (item.DefaultDuration() == 0 || item.Duration() <= 0) {
				tmp := int32(newID)
				if cur.ID == nu.ID {
					tmp = cur.DecayTo
				}
				if tmp != -1 {
					return g.transformItem(item, uint16(tmp), -1)
				}
			}
			g.internalRemoveItem(item, -1)
			return nil
		}
		id, count := item.ID, int32(item.SubType())
		g.postRemove(nil, d, d, item, g.slotBefore(d, item), false)
		resetSubtype := cur.ID != nu.ID && cur.Group != nu.Group
		if cur.ID != nu.ID {
			id = newID
		}
		if resetSubtype {
			count = -1
		}
		if newCount != -1 && nu.HasSubType() {
			count = newCount
		}
		g.updateThing(d, item, id, count, resetSubtype)
		g.postAdd(nil, d, d, item)
		return item
	}
	ni := create()
	if ni == nil {
		return nil
	}
	slot := g.slotBefore(d, item)
	g.replaceThing(d, item, ni)
	g.replaceGroundMark(item, ni, nil)
	g.postAdd(nil, d, d, ni)
	g.postRemove(nil, d, d, item, slot, true)
	g.releaseItemRaidRef(item)
	g.deferContainerRelease(item)
	return ni
}
