// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

const indexWhereever int32 = -1

type cyl struct {
	p       *Player
	c       *Item
	t       *Tile
	virtual bool
}

func (d cyl) ok() bool { return d.p != nil || d.c != nil || d.t != nil }

func isTeleportOrTrashHolder(it *Item) bool {
	return it != nil && (it.IsTeleport() || it.IsTrashHolder())
}

func (d cyl) notificationParent() cyl {
	if d.c != nil {
		top := rootItem(d.c)
		return cyl{p: top.parentPlayer(), t: top.tile}
	}
	return d
}

func (d cyl) depotLinkParent() bool {
	for c := d.c; c != nil && c.IsDepot(); c = c.parentContainer() {
		if c.parentPlayer() != nil {
			return true
		}
	}
	return false
}

// ContainerCapacity returns the number of slots available in the item's container.
func (c *Item) ContainerCapacity() uint32 {
	if !c.IsContainer() {
		return 0
	}
	if n := c.ext.containerLimit; n != 0 {
		return n
	}
	return uint32(min(255, len(c.Contents())+1))
}

func containerFull(c *Item) bool {
	if c.ext.containerLimit == 0 {
		return true
	}
	return len(c.Contents()) >= int(c.ext.containerLimit)
}

func (it *Item) slotPos() uint16 { return it.Type().SlotPosition }

func (it *Item) isWeapon() bool { return it.Type().WeaponType != enums.WEAPON_NONE }

func (p *Player) hasCapacity(it *Item, count uint32) bool {
	if p.HasFlag(enums.PlayerFlag_CannotPickupItem) {
		return false
	}
	if !p.g.useCapacity() || p.HasFlag(enums.PlayerFlag_HasInfiniteCapacity) || rootItem(it).parentPlayer() == p {
		return true
	}
	var w float64
	if it.IsStackable() {
		// Multiply stack weight in float32 ounces before widening.
		w = float64(it.Type().Weight * float32(count))
	} else {
		w = it.Weight()
	}
	return w < p.FreeCapacity()
}

// The weight limit defaults to enabled when no configuration is available.
func (g *Game) useCapacity() bool {
	cfg := g.cfg()
	return cfg == nil || cfg.Bool(config.UseCapacity)
}

func (p *Player) playerQueryAdd(index int32, it *Item, count uint32, flags uint32) enums.ReturnValue {
	if flags&FLAG_CHILDISOWNER != 0 {
		if flags&FLAG_NOLIMIT != 0 || p.hasCapacity(it, count) {
			return enums.RET_NOERROR
		}
		return enums.RET_NOTENOUGHCAPACITY
	}
	if !it.Type().Pickupable {
		return enums.RET_CANNOTPICKUP
	}
	sp := it.slotPos()
	ret := enums.RET_NOERROR
	switch {
	case sp&(items.SlotpHead|items.SlotpNecklace|items.SlotpBackpack|items.SlotpArmor|items.SlotpLegs|items.SlotpFeet|items.SlotpRing) != 0:
		ret = enums.RET_CANNOTBEDRESSED
	case sp&items.SlotpTwoHand != 0:
		ret = enums.RET_PUTTHISOBJECTINBOTHHANDS
	case sp&(items.SlotpRight|items.SlotpLeft) != 0:
		ret = enums.RET_PUTTHISOBJECTINYOURHAND
	}
	hand := func(self, other Slot, selfBit uint16) enums.ReturnValue {
		if sp&selfBit == 0 {
			return ret
		}
		o := p.inventory[other]
		switch {
		case sp&items.SlotpTwoHand != 0:
			if o != nil && o != it {
				return enums.RET_BOTHHANDSNEEDTOBEFREE
			}
			return enums.RET_NOERROR
		case o != nil:
			ty, oty := it.Type().WeaponType, o.Type().WeaponType
			switch {
			case o.slotPos()&items.SlotpTwoHand != 0:
				return enums.RET_DROPTWOHANDEDITEM
			case it == o && uint32(it.ItemCount()) == count:
				return enums.RET_NOERROR
			case oty == enums.WEAPON_SHIELD && ty == enums.WEAPON_SHIELD:
				return enums.RET_CANONLYUSEONESHIELD
			case !o.isWeapon() || !it.isWeapon() || oty == enums.WEAPON_AMMO || ty == enums.WEAPON_AMMO ||
				oty == enums.WEAPON_SHIELD || ty == enums.WEAPON_SHIELD || (o.isDualWield() && it.isDualWield()):
				return enums.RET_NOERROR
			}
			return enums.RET_CANONLYUSEONEWEAPON
		}
		return enums.RET_NOERROR
	}
	slotOK := func(bit uint16) {
		if sp&bit != 0 {
			ret = enums.RET_NOERROR
		}
	}
	switch Slot(index) {
	case SLOT_HEAD:
		slotOK(items.SlotpHead)
	case SLOT_NECKLACE:
		slotOK(items.SlotpNecklace)
	case SLOT_BACKPACK:
		slotOK(items.SlotpBackpack)
	case SLOT_ARMOR:
		slotOK(items.SlotpArmor)
	case SLOT_RIGHT:
		ret = hand(SLOT_RIGHT, SLOT_LEFT, items.SlotpRight)
	case SLOT_LEFT:
		ret = hand(SLOT_LEFT, SLOT_RIGHT, items.SlotpLeft)
	case SLOT_LEGS:
		slotOK(items.SlotpLegs)
	case SLOT_FEET:
		slotOK(items.SlotpFeet)
	case SLOT_RING:
		slotOK(items.SlotpRing)
	case SLOT_AMMO:
		slotOK(items.SlotpAmmo)
	default:
		if index == int32(SLOT_WHEREEVER) || index == -1 {
			ret = enums.RET_NOTENOUGHROOM
		} else {
			ret = enums.RET_NOTPOSSIBLE
		}
	}
	if ret == enums.RET_NOERROR || ret == enums.RET_NOTENOUGHROOM {
		if cur := p.InventoryItem(Slot(index)); cur != nil && (!cur.IsStackable() || cur.ID != it.ID) {
			return enums.RET_NEEDEXCHANGE
		}
		if p.g.Scripts != nil && !p.g.Scripts.OnPlayerEquip(p, it, Slot(index), true) {
			return enums.RET_CANNOTBEDRESSED
		}
		if !p.hasCapacity(it, count) {
			return enums.RET_NOTENOUGHCAPACITY
		}
	}
	return ret
}

func (p *Player) inventoryThing(index int32) *Item {
	if index < int32(SLOT_FIRST) || index >= int32(SLOT_LAST) {
		return nil
	}
	return p.inventory[index]
}

func (p *Player) playerQueryMaxCount(index int32, it *Item, count uint32, flags uint32) (uint32, enums.ReturnValue) {
	var maxQ uint32
	if index == indexWhereever {
		for s := SLOT_FIRST; s < SLOT_LAST; s++ {
			inv := p.inventory[s]
			switch {
			case inv != nil && inv.IsContainer():
				q, _ := containerQueryMaxCount(inv, indexWhereever, it, uint32(it.ItemCount()), flags)
				maxQ += q
				walkContainers(inv, func(sub *Item) {
					q, _ := containerQueryMaxCount(sub, indexWhereever, it, uint32(it.ItemCount()), flags)
					maxQ += q
				})
			case inv != nil:
				if inv.IsStackable() && it.ID == inv.ID && inv.ItemCount() < 100 {
					rem := 100 - uint32(inv.ItemCount())
					if p.playerQueryAdd(int32(s), it, rem, flags) == enums.RET_NOERROR {
						maxQ += rem
					}
				}
			default:
				if p.playerQueryAdd(int32(s), it, uint32(it.ItemCount()), flags) == enums.RET_NOERROR {
					if it.IsStackable() {
						maxQ += 100
					} else {
						maxQ++
					}
				}
			}
		}
	} else {
		dest := p.inventoryThing(index)
		if dest != nil {
			if dest.IsStackable() && it.ID == dest.ID && dest.ItemCount() < 100 {
				maxQ = 100 - uint32(dest.ItemCount())
			}
		} else {
			addCount := uint32(it.ItemCount())
			if flags&flagMoveLoot != 0 {
				addCount = count
			}
			if p.playerQueryAdd(index, it, addCount, flags) == enums.RET_NOERROR {
				if it.IsStackable() {
					maxQ = 100
				} else {
					maxQ = 1
				}
				return maxQ, enums.RET_NOERROR
			}
		}
	}
	if maxQ < count {
		return maxQ, enums.RET_NOTENOUGHROOM
	}
	return maxQ, enums.RET_NOERROR
}

func walkContainers(c *Item, f func(sub *Item)) {
	queue := []*Item{c}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range cur.Contents() {
			if ch.IsContainer() {
				f(ch)
				queue = append(queue, ch)
			}
		}
	}
}

func containerQueryAdd(c *Item, index int32, it *Item, count uint32, flags uint32) enums.ReturnValue {
	if c.IsDepot() && flags&FLAG_NOLIMIT == 0 {
		var extra uint32
		switch {
		case rootItem(it) != c:
			extra = 1 + itemHoldingCount(it)
		case it.IsStackable() && uint32(it.ItemCount()) != count:
			extra = 1
		}
		if itemHoldingCount(c)+extra > c.ext.depotLimit {
			return enums.RET_DEPOTISFULL
		}
	}
	if flags&FLAG_CHILDISOWNER != 0 {
		return enums.RET_NOERROR
	}
	if !it.Type().Pickupable {
		return enums.RET_CANNOTPICKUP
	}
	if it == c {
		return enums.RET_THISISIMPOSSIBLE
	}
	if it.IsContainer() {
		for anc := c.parentContainer(); anc != nil; anc = anc.parentContainer() {
			if anc == it {
				return enums.RET_THISISIMPOSSIBLE
			}
		}
	}
	if index == indexWhereever && flags&FLAG_NOLIMIT == 0 && containerFull(c) {
		return enums.RET_CONTAINERNOTENOUGHROOM
	}
	if top := rootItem(c); top != c {
		if top.IsDepot() {
			return containerQueryAdd(top, indexWhereever, it, count, flags|FLAG_CHILDISOWNER)
		}
		if top.parentPlayer() != nil {
			return top.parentPlayer().playerQueryAdd(indexWhereever, it, count, flags|FLAG_CHILDISOWNER)
		}
	} else if c.parentPlayer() != nil {
		return c.parentPlayer().playerQueryAdd(indexWhereever, it, count, flags|FLAG_CHILDISOWNER)
	}
	return enums.RET_NOERROR
}

func containerQueryMaxCount(c *Item, index int32, it *Item, count uint32, flags uint32) (uint32, enums.ReturnValue) {
	if flags&FLAG_NOLIMIT != 0 {
		return max(1, count), enums.RET_NOERROR
	}
	free := max(int(c.ContainerCapacity())-len(c.Contents()), 0)
	if it.IsStackable() {
		var n uint32
		if index == indexWhereever {
			for i, ch := range c.Contents() {
				if ch != it && ch.ID == it.ID && ch.ItemCount() < 100 {
					rem := 100 - uint32(ch.ItemCount())
					if containerQueryAdd(c, int32(i), it, min(rem, count), flags) == enums.RET_NOERROR {
						n += rem
					}
				}
			}
		} else if index >= 0 && int(index) < len(c.Contents()) {
			if d := c.Contents()[index]; d.ID == it.ID && d.ItemCount() < 100 {
				rem := 100 - uint32(d.ItemCount())
				if containerQueryAdd(c, index, it, min(rem, count), flags) == enums.RET_NOERROR {
					n = rem
				}
			}
		}
		maxQ := uint32(free)*100 + n
		if maxQ < count {
			return maxQ, enums.RET_CONTAINERNOTENOUGHROOM
		}
		return maxQ, enums.RET_NOERROR
	}
	if free == 0 {
		return 0, enums.RET_CONTAINERNOTENOUGHROOM
	}
	return uint32(free), enums.RET_NOERROR
}

func containerQueryDestination(c *Item, index *int32, it *Item, dest **Item, flags *uint32, forMove bool) cyl {
	if *index == 254 {
		*index, *dest = indexWhereever, nil
		if c.parentContainer() != nil {
			return cyl{c: c.parentContainer()}
		}
		return cyl{c: c}
	}
	if *index == 255 || *index >= int32(c.ContainerCapacity()) {
		*index, *dest = indexWhereever, nil
	}
	if *flags&FLAG_IGNOREAUTOSTACK == 0 && it.IsStackable() && it.parentContainer() != c {
		cs := c.Contents()
		for i := len(cs) - 1; i >= 0; i-- {
			if cs[i].ID == it.ID && cs[i].ItemCount() < 100 {
				*dest, *index = cs[i], int32(i)
				return cyl{c: c}
			}
		}
	}
	if *index != indexWhereever {
		if *index >= 0 && int(*index) < len(c.Contents()) {
			*dest = c.Contents()[*index]
		}
		if *dest != nil && ((*dest).IsContainer() || (forMove && isTeleportOrTrashHolder(*dest))) {
			sub := *dest
			*index, *dest = indexWhereever, nil
			return cyl{c: sub}
		}
	}
	return cyl{c: c}
}

// FLAG_IGNOREAUTOSTACK tells item queries to skip automatic stack merging.
const FLAG_IGNOREAUTOSTACK uint32 = 128

const flagMoveLoot uint32 = 1 << 31

func canAutoStack(it, dest *Item, flags uint32) bool {
	return dest.ID == it.ID && dest.ItemCount() < 100 &&
		(flags&flagMoveLoot == 0 || (it.attrs.Len() == 0 && dest.attrs.Len() == 0))
}

func (p *Player) playerQueryDestination(index *int32, it *Item, dest **Item, flags *uint32) cyl {
	return p.playerQueryDestinationCount(index, it, dest, flags, uint32(it.ItemCount()))
}

func (p *Player) playerQueryDestinationCount(index *int32, it *Item, dest **Item, flags *uint32, count uint32) cyl {
	if *index == 0 || *index == indexWhereever {
		*dest = nil
		type slot struct {
			c cyl
			i int32
		}
		var containers []*Item
		var free []slot
		autoStack := *flags&FLAG_IGNOREAUTOSTACK == 0
		for s := SLOT_FIRST; s < SLOT_LAST; s++ {
			inv := p.inventory[s]
			if inv != nil {
				if inv == it || inv == p.trade.item {
					continue
				}
				if autoStack && it.IsStackable() && p.playerQueryAdd(int32(s), it, count, *flags) == enums.RET_NOERROR &&
					canAutoStack(it, inv, *flags) {
					*dest, *index = inv, int32(s)
					return cyl{p: p}
				}
				if inv.IsContainer() {
					if !autoStack && containerQueryAdd(inv, indexWhereever, it, count, *flags) == enums.RET_NOERROR {
						*index = indexWhereever
						return cyl{c: inv}
					}
					containers = append(containers, inv)
				}
			} else if !autoStack {
				if p.playerQueryAdd(int32(s), it, count, *flags) == enums.RET_NOERROR {
					*index = int32(s)
					return cyl{p: p}
				}
			} else {
				free = append(free, slot{cyl{p: p}, int32(s)})
			}
		}
		for len(containers) > 0 {
			tmp := containers[0]
			containers = containers[1:]
			for n := 0; n < int(tmp.ContainerCapacity()); n++ {
				cs := tmp.Contents()
				if n < len(cs) {
					ti := cs[n]
					if ti == it || ti == p.trade.item {
						continue
					}
					if autoStack && it.IsStackable() && canAutoStack(it, ti, *flags) &&
						containerQueryAdd(tmp, int32(n), it, count, *flags) == enums.RET_NOERROR {
						*index, *dest = int32(n), ti
						return cyl{c: tmp}
					}
					if ti.IsContainer() {
						if !autoStack && containerQueryAdd(ti, indexWhereever, it, count, *flags) == enums.RET_NOERROR {
							*index = indexWhereever
							return cyl{c: ti}
						}
						containers = append(containers, ti)
					}
				} else {
					if *flags&flagMoveLoot != 0 && containerFull(tmp) {
						break
					}
					if !autoStack {
						if containerQueryAdd(tmp, int32(n), it, count, *flags) == enums.RET_NOERROR {
							*index = int32(n)
							return cyl{c: tmp}
						}
					} else {
						free = append(free, slot{cyl{c: tmp}, int32(n)})
					}
					break
				}
			}
		}
		if autoStack {
			for _, f := range free {
				var r enums.ReturnValue
				if f.c.p != nil {
					r = f.c.p.playerQueryAdd(f.i, it, count, *flags)
				} else {
					r = containerQueryAdd(f.c.c, f.i, it, count, *flags)
				}
				if r == enums.RET_NOERROR {
					*index = f.i
					return f.c
				}
			}
		}
		return cyl{p: p}
	}
	if cur := p.inventoryThing(*index); cur != nil {
		*dest = cur
		if cur.IsContainer() || isTeleportOrTrashHolder(cur) {
			*index, *dest = indexWhereever, nil
			return cyl{c: cur}
		}
	}
	return cyl{p: p}
}

func (g *Game) queryDestination(d cyl, index *int32, it *Item, dest **Item, flags *uint32) cyl {
	return g.resolveItemDestination(d, index, it, dest, flags, false)
}

func (g *Game) resolveItemDestination(d cyl, index *int32, it *Item, dest **Item, flags *uint32, forMove bool) cyl {
	switch {
	case d.p != nil:
		return d.p.playerQueryDestination(index, it, dest, flags)
	case d.c != nil && (d.c.IsMailbox() || isTeleportOrTrashHolder(d.c)):
		return d
	case d.c != nil:
		return containerQueryDestination(d.c, index, it, dest, flags, forMove)
	}
	tile := d.t.queryDestination(g, nil, flags)
	*dest = tile.TopDownItem()
	return cyl{t: tile}
}

func (g *Game) queryAdd(d cyl, index int32, it *Item, count uint32, flags uint32) enums.ReturnValue {
	switch {
	case d.p != nil:
		return d.p.playerQueryAdd(index, it, count, flags)
	case d.c != nil && d.c.IsTeleport():
		return enums.RET_NOTPOSSIBLE
	case d.c != nil && d.c.IsTrashHolder():
		return enums.RET_NOERROR
	case d.c != nil && d.c.IsMailbox():
		if canSendMail(it) {
			return enums.RET_NOERROR
		}
		return enums.RET_NOTPOSSIBLE
	case d.c != nil:
		return containerQueryAdd(d.c, index, it, count, flags)
	case d.t != nil:
		return g.tileQueryAddItem(d.t, it, flags)
	}
	return enums.RET_NOTPOSSIBLE
}

func (g *Game) queryMaxCount(d cyl, index int32, it *Item, count uint32, flags uint32) (uint32, enums.ReturnValue) {
	switch {
	case d.p != nil:
		return d.p.playerQueryMaxCount(index, it, count, flags)
	case d.c != nil && d.c.IsTrashHolder():
		return 0, enums.RET_NOERROR
	case d.c != nil && d.c.IsMailbox():
		return max(1, count), enums.RET_NOERROR
	case d.c != nil:
		return containerQueryMaxCount(d.c, index, it, count, flags)
	}
	return max(1, count), enums.RET_NOERROR
}
