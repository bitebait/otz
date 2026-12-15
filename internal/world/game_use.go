// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type stackposKind uint8

const (
	stackposNormal stackposKind = iota
	stackposMove
	stackposUse
	stackposUseItem
	stackposLook
)

var reverseFluidMap = [...]enums.FluidTypes{
	enums.FLUID_NONE, enums.FLUID_WATER, enums.FLUID_MANA, enums.FLUID_BEER, enums.FLUID_NONE,
	enums.FLUID_BLOOD, enums.FLUID_SLIME, enums.FLUID_NONE, enums.FLUID_LEMONADE, enums.FLUID_MILK,
}

func (t *Tile) itemByTopOrder(order int32) *Item {
	top := t.TopItems()
	for i := len(top) - 1; i >= 0; i-- {
		if top[i].Type().AlwaysOnTopOrder == order {
			return top[i]
		}
	}
	return nil
}

// FindItemOfType searches for a matching item in the supplied item holder.
func (g *Game) FindItemOfType(p *Player, id uint16, deep bool, subType int32) *Item {
	g.assertOnQueue("FindItemOfType")
	if p == nil {
		return nil
	}
	return g.findItemOfType(p, id, deep, subType)
}

func (g *Game) findItemOfType(p *Player, id uint16, depthSearch bool, subType int32) *Item {
	match := func(it *Item) bool { return it.ID == id && (subType == -1 || subType == int32(it.SubType())) }
	var queue []*Item
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		it := p.inventory[s]
		if it == nil {
			continue
		}
		if match(it) {
			return it
		}
		if depthSearch && it.IsContainer() {
			queue = append(queue, it)
		}
	}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		for _, it := range c.Contents() {
			if match(it) {
				return it
			}
			if it.IsContainer() {
				queue = append(queue, it)
			}
		}
	}
	return nil
}

// visitInventoryItems walks slots first and then their contents in breadth-first order.
func (p *Player) visitInventoryItems(ignoreEquipped bool, visit func(*Item)) {
	var queue []*Item
	for _, it := range p.inventory[SLOT_FIRST:SLOT_LAST] {
		if it == nil {
			continue
		}
		if !ignoreEquipped {
			visit(it)
		}
		if len(it.Contents()) > 0 {
			queue = append(queue, it)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, it := range queue[i].Contents() {
			visit(it)
			if len(it.Contents()) > 0 {
				queue = append(queue, it)
			}
		}
	}
}

func (p *Player) itemTypeCount(id uint16, subType int32) uint32 {
	var count uint32
	p.visitInventoryItems(false, func(it *Item) {
		if it.ID == id && (subType == -1 || subType == int32(it.SubType())) {
			count += uint32(it.ItemCount())
		}
	})
	return count
}

func (g *Game) internalGetThing(p *Player, pos position.Position, index int32, spriteID uint32, kind stackposKind) (*Item, *Creature) {
	if pos.X != 0xFFFF {
		tile := g.Map.TileAt(pos)
		if tile == nil {
			return nil, nil
		}
		var thing *Item
		var creature *Creature
		switch kind {
		case stackposLook:
			th := tile.topVisibleThing(p)
			return th.it, th.c
		case stackposMove:
			if it := tile.TopDownItem(); it != nil && it.IsMoveable() {
				thing = it
			} else {
				creature = tile.topVisibleCreature(&p.Creature)
			}
		case stackposUse:
			thing = tile.TopDownItem()
		case stackposUseItem:
			down := tile.TopDownItem()
			if it := tile.itemByTopOrder(2); it != nil && g.Scripts != nil && g.Scripts.HasAction(it) {
				if t := it.Type(); down == nil || (!t.HasHeight && !t.AllowPickupable) {
					thing = it
				}
			}
			if thing == nil {
				thing = down
			}
			if thing == nil {
				thing = tile.TopTopItem()
			}
			if thing == nil {
				thing = tile.ground
			}
		default:
			thing, creature = tile.GetThing(uint32(index))
		}
		if p != nil && thing != nil {
			if tile.hasProperty(ISVERTICAL) {
				if p.Position().X+1 == tile.pos.X {
					thing = nil
				}
			} else if tile.hasProperty(ISHORIZONTAL) && p.Position().Y+1 == tile.pos.Y {
				thing = nil
			}
		}
		return thing, creature
	}
	if p == nil {
		return nil, nil
	}
	if pos.Y&0x40 != 0 {
		slot := uint8(pos.Z)
		if c := p.openContainers[uint8(pos.Y&0x0F)]; c != nil && int(slot) < len(c.Contents()) {
			return c.Contents()[slot], nil
		}
		return nil, nil
	}
	if pos.Y == 0 && pos.Z == 0 {
		t := g.Items.ByClientID(int32(spriteID))
		if t == nil || t.ID == 0 {
			return nil, nil
		}
		subType := int32(-1)
		if t.IsFluidContainer() && int(index) >= 0 && int(index) < len(reverseFluidMap) {
			subType = int32(reverseFluidMap[index])
		}
		return g.findItemOfType(p, t.ID, true, subType), nil
	}
	if slot := Slot(uint8(pos.Y)); slot >= SLOT_FIRST && slot < SLOT_LAST {
		return p.inventory[slot], nil
	}
	return nil, nil
}

// InternalGetThing resolves a client stack position to an item or a creature.
func (g *Game) InternalGetThing(pid uint32, pos position.Position, stackpos int32) (*Item, *Creature) {
	g.assertOnQueue("InternalGetThing")
	return g.internalGetThing(g.livePlayer(pid), pos, stackpos, 0, stackposNormal)
}

func (it *Item) indexInParent() int16 {
	switch {
	case it.tile != nil:
		t := it.tile
		for i := uint32(0); ; i++ {
			x, c := t.GetThing(i)
			if x == it {
				return int16(i)
			}
			if x == nil && c == nil {
				return -1
			}
		}
	case it.parentContainer() != nil:
		for i, o := range it.parentContainer().Contents() {
			if o == it {
				return int16(i)
			}
		}
		return -1
	case it.parentPlayer() != nil:
		return int16(it.parentPlayer().slotOf(it))
	}
	return 0
}

// CanUse checks whether the player is close enough to use something at the position.
func (g *Game) CanUse(pid uint32, pos position.Position) enums.ReturnValue {
	g.assertOnQueue("CanUse")
	p := g.livePlayer(pid)
	if p == nil {
		return enums.RET_NOTPOSSIBLE
	}
	return g.canUse(p, pos)
}

func (g *Game) canUse(p *Player, pos position.Position) enums.ReturnValue {
	if pos.X == 0xFFFF {
		return enums.RET_NOERROR
	}
	pp := p.Position()
	switch {
	case pp.Z > pos.Z:
		return enums.RET_FIRSTGOUPSTAIRS
	case pp.Z < pos.Z:
		return enums.RET_FIRSTGODOWNSTAIRS
	case !position.AreInRange3(1, 1, 0, pp, pos):
		return enums.RET_TOOFARAWAY
	}
	return enums.RET_NOERROR
}

// CanUseFar checks whether the player can use something at range, with optional line of sight.
func (g *Game) CanUseFar(pid uint32, pos position.Position, sight bool) enums.ReturnValue {
	g.assertOnQueue("CanUseFar")
	p := g.livePlayer(pid)
	if p == nil {
		return enums.RET_NOTPOSSIBLE
	}
	if pos.X == 0xFFFF {
		return enums.RET_NOERROR
	}
	pp := p.Position()
	switch {
	case pp.Z > pos.Z:
		return enums.RET_FIRSTGOUPSTAIRS
	case pp.Z < pos.Z:
		return enums.RET_FIRSTGODOWNSTAIRS
	case !position.AreInRange3(7, 5, 0, pos, pp):
		return enums.RET_TOOFARAWAY
	case sight && !g.canThrowObjectTo(pp, pos, true, maxClientRangeX, maxClientRangeY):
		return enums.RET_CANNOTTHROW
	}
	return enums.RET_NOERROR
}

type walkTask struct {
	delay time.Duration
	fn    func()
}

func (p *Player) setNextAction(t int64) {
	if t > p.nextAction {
		p.nextAction = t
	}
}

func (p *Player) setNextWalkActionTask(t *walkTask) {
	if p.walkTaskEvent != 0 {
		p.g.stopEvent(p.walkTaskEvent)
		p.walkTaskEvent = 0
	}
	p.walkTask = t
	p.idleTime = 0
}

func (p *Player) onWalkComplete() {
	if p.walkTask == nil {
		return
	}
	t := p.walkTask
	p.walkTask = nil
	var id dispatch.EventID
	id = p.g.addEvent(t.delay, func() {
		if p.walkTaskEvent != id {
			return
		}
		p.walkTaskEvent = 0
		t.fn()
	})
	p.walkTaskEvent = id
}

func (p *Player) onWalkAborted() {
	p.setNextWalkActionTask(nil)
	p.sendCancelWalk()
}

func (p *Player) setActionTask(delay time.Duration, f func()) {
	var id dispatch.EventID
	id = p.g.addEvent(delay, func() {
		if p.actionTask != id {
			return
		}
		p.actionTask = 0
		f()
	})
	p.setNextActionTask(id)
}

func (g *Game) postTask(f func()) {
	switch {
	case g.sched != nil:
		g.sched.Post(f)
	case g.queue != nil:
		g.queue.Post(f)
	default:
		f()
	}
}

// Retry the action 400 ms after walking into range.
func (g *Game) walkTo(p *Player, to position.Position, maxSearchDist int32, repeat func()) bool {
	fpp := newFindPathParams()
	fpp.minTargetDist, fpp.maxTargetDist, fpp.maxSearchDist = 0, 1, maxSearchDist
	path, ok := g.getPathToEx(&p.Creature, to, fpp)
	if !ok {
		return false
	}
	pid := p.id
	g.postTask(func() { g.PlayerAutoWalk(pid, path) })
	p.setNextWalkActionTask(&walkTask{delay: 400 * time.Millisecond, fn: repeat})
	return true
}

func (g *Game) showHotkeyUseMessage(p *Player, it *Item) {
	t := it.Type()
	sub := int32(-1)
	if t.IsFluidContainer() {
		sub = int32(it.FluidType())
	}
	count := p.itemTypeCount(it.ID, sub)
	var msg string
	if count == 1 {
		msg = fmt.Sprintf("Using the last %s...", t.Name)
	} else {
		msg = fmt.Sprintf("Using one of %d %s...", count, t.PluralName)
	}
	p.SendTextMessage(enums.MSG_INFO_DESCR, msg)
}

func (g *Game) actionsUseItem(p *Player, pos position.Position, index uint8, it *Item) bool {
	if !p.canDoAction() {
		return false
	}
	p.setNextActionTask(0)
	p.cancelNextWalk = true
	// Preserve the 50 ms grace period in the action cooldown.
	p.setNextAction(g.now() + int64(g.cfgNum(config.ActionsDelayInterval)) - 50)
	rv := g.internalUseItem(p, pos, index, it, 0)
	if rv == enums.RET_NOERROR {
		return true
	}
	p.SendCancelMessage(rv)
	return false
}

func (g *Game) internalUseItem(p *Player, pos position.Position, index uint8, it *Item, creatureID uint32) enums.ReturnValue {
	if house := it.doorHouse(); it.kind == kindDoor && house != nil && !house.canUseDoor(it, p) {
		return enums.RET_CANNOTUSETHISOBJECT
	}
	posEx := position.FromPosition(pos, int16(it.indexInParent()))
	if g.Scripts != nil && g.Scripts.UseItem(p, it, posEx, creatureID) {
		return enums.RET_NOERROR
	}
	if it.IsBed() {
		tile := it.tile
		if tile == nil || !g.waitRentCylinder(cyl{t: tile}) || !g.waitRentPlayer(p.guid, "") ||
			it.tile != tile || !position.AreInRange3(1, 1, 0, p.Position(), tile.pos) ||
			!g.canUseBed(it, p) {
			return enums.RET_CANNOTUSETHISOBJECT
		}
		g.sleepInBed(it, p)
		return enums.RET_NOERROR
	}
	if it.IsContainer() {
		if v, _ := it.attrs.Int("corpseowner"); v != 0 && g.cfgBool(config.CheckCorpseOwner) && !p.canOpenCorpse(uint32(v)) {
			return enums.RET_YOUARENOTTHEOWNER
		}
		return g.useContainer(p, index, it)
	}
	if it.Type().CanReadText {
		return g.useReadableItem(p, it)
	}
	return enums.RET_CANNOTUSETHISOBJECT
}

func (g *Game) actionsUseItemEx(p *Player, from, to position.Position, toStack uint8, it *Item, isHotkey bool, creatureID uint32) bool {
	if !p.canDoAction() {
		return false
	}
	p.setNextActionTask(0)
	p.cancelNextWalk = true
	p.setNextAction(g.now() + int64(g.cfgNum(config.ExActionsDelayInterval)) - 50)
	if g.Scripts == nil || !g.Scripts.HasAction(it) {
		p.SendCancelMessage(enums.RET_CANNOTUSETHISOBJECT)
		return false
	}
	fromEx := position.FromPosition(from, int16(it.indexInParent()))
	toEx := position.FromPosition(to, int16(toStack))
	rv := g.Scripts.UseItemEx(p, it, fromEx, toEx, isHotkey, creatureID)
	if rv == enums.RET_NOERROR {
		return true
	}
	p.SendCancelMessage(rv)
	return false
}

// PlayerUseItem handles a player's request to use an item without a separate target.
func (g *Game) PlayerUseItem(pid uint32, pos position.Position, stackpos int16, index uint8, spriteID uint16, isHotkey bool) {
	g.assertOnQueue("PlayerUseItem")
	p := g.livePlayer(pid)
	if p == nil || (isHotkey && !g.cfgBool(config.AimbotHotkeyEnabled)) {
		return
	}
	it, _ := g.internalGetThing(p, pos, int32(stackpos), uint32(spriteID), stackposUseItem)
	if it == nil {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	// Opcode 0x82 refuses items that require a target.
	if it.Type().Useable {
		p.SendCancelMessage(enums.RET_CANNOTUSETHISOBJECT)
		return
	}
	if rv := g.canUse(p, pos); rv != enums.RET_NOERROR {
		if rv == enums.RET_TOOFARAWAY {
			if g.walkTo(p, pos, -1, func() { g.PlayerUseItem(pid, pos, stackpos, index, spriteID, isHotkey) }) {
				return
			}
			rv = enums.RET_THEREISNOWAY
		}
		p.SendCancelMessage(rv)
		return
	}
	if isHotkey {
		g.showHotkeyUseMessage(p, it)
	}
	if !p.canDoAction() {
		p.setActionTask(time.Duration(p.nextActionTime())*time.Millisecond, func() { g.PlayerUseItem(pid, pos, stackpos, index, spriteID, isHotkey) })
		return
	}
	p.idleTime = 0
	p.setNextActionTask(0)
	g.actionsUseItem(p, pos, index, it)
}

// PlayerUseItemEx handles a player's request to use an item on another position.
func (g *Game) PlayerUseItemEx(pid uint32, from position.Position, fromStack int16, fromSprite uint16,
	to position.Position, toStack int16, toSprite uint16, isHotkey bool) {
	g.assertOnQueue("PlayerUseItemEx")
	p := g.livePlayer(pid)
	if p == nil || (isHotkey && !g.cfgBool(config.AimbotHotkeyEnabled)) {
		return
	}
	it, _ := g.internalGetThing(p, from, int32(fromStack), uint32(fromSprite), stackposUseItem)
	if it == nil {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if !it.Type().Useable {
		p.SendCancelMessage(enums.RET_CANNOTUSETHISOBJECT)
		return
	}
	walkToPos := from
	rv := g.canUse(p, from)
	if rv == enums.RET_NOERROR {
		if g.Scripts != nil {
			rv = g.Scripts.CanUseItem(p, it, to)
		}
		if rv == enums.RET_TOOFARAWAY {
			walkToPos = to
		}
	}
	if rv != enums.RET_NOERROR {
		if rv == enums.RET_TOOFARAWAY {
			itemPos, itemStack := from, fromStack
			if from.X != 0xFFFF && to.X != 0xFFFF && position.AreInRange3(1, 1, 0, from, p.Position()) && !position.AreInRange3(1, 1, 0, from, to) {
				from, _ := itemCyl(it)
				mrv, moved := g.internalMoveItem(&p.Creature, from, cyl{p: p}, it, indexWhereever, uint32(it.ItemCount()), 0)
				if mrv != enums.RET_NOERROR {
					p.SendCancelMessage(mrv)
					return
				}
				itemPos, itemStack = g.itemPosition(moved)
			}
			if g.walkTo(p, walkToPos, 10, func() {
				g.PlayerUseItemEx(pid, itemPos, itemStack, fromSprite, to, toStack, toSprite, isHotkey)
			}) {
				return
			}
			rv = enums.RET_THEREISNOWAY
		}
		p.SendCancelMessage(rv)
		return
	}
	if isHotkey {
		g.showHotkeyUseMessage(p, it)
	}
	if !p.canDoAction() {
		p.setActionTask(time.Duration(p.nextActionTime())*time.Millisecond, func() {
			g.PlayerUseItemEx(pid, from, fromStack, fromSprite, to, toStack, toSprite, isHotkey)
		})
		return
	}
	p.idleTime = 0
	p.setNextActionTask(0)
	g.actionsUseItemEx(p, from, to, uint8(toStack), it, isHotkey, 0)
}

// PlayerUseBattleWindow handles item use on a creature selected in the battle list.
func (g *Game) PlayerUseBattleWindow(pid uint32, from position.Position, fromStack int16, creatureID uint32,
	spriteID uint16, isHotkey bool) {
	g.assertOnQueue("PlayerUseBattleWindow")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	c := g.CreatureByID(creatureID)
	if c == nil || c.tile == nil || g.sessionPlayerReserved(c.player) || !p.CanSeeCreature(c) {
		return
	}
	if !position.AreInRange3(7, 5, 0, c.Position(), p.Position()) {
		return
	}
	if !g.cfgBool(config.AimbotHotkeyEnabled) && (c.player != nil || isHotkey) {
		p.SendCancelMessage(enums.RET_DIRECTPLAYERSHOOT)
		return
	}
	it, _ := g.internalGetThing(p, from, int32(fromStack), uint32(spriteID), stackposUse)
	if it == nil {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if it.Type().ClientID != spriteID {
		p.SendCancelMessage(enums.RET_CANNOTUSETHISOBJECT)
		return
	}
	if rv := g.canUse(p, from); rv != enums.RET_NOERROR {
		if rv == enums.RET_TOOFARAWAY {
			if g.walkTo(p, it.Position(), -1, func() { g.PlayerUseBattleWindow(pid, from, fromStack, creatureID, spriteID, isHotkey) }) {
				return
			}
			rv = enums.RET_THEREISNOWAY
		}
		p.SendCancelMessage(rv)
		return
	}
	if isHotkey {
		g.showHotkeyUseMessage(p, it)
	}
	if !p.canDoAction() {
		p.setActionTask(time.Duration(p.nextActionTime())*time.Millisecond, func() {
			g.PlayerUseBattleWindow(pid, from, fromStack, creatureID, spriteID, isHotkey)
		})
		return
	}
	p.idleTime = 0
	p.setNextActionTask(0)
	g.actionsUseItemEx(p, from, c.Position(), uint8(c.tile.indexOfCreature(c)), it, isHotkey, creatureID)
}

func (g *Game) itemPosition(it *Item) (position.Position, int16) {
	root := rootItem(it)
	if owner := root.parentPlayer(); owner != nil {
		if it.parentContainer() == nil {
			slot := owner.slotOf(it)
			return position.Position{X: 0xFFFF, Y: uint16(slot)}, int16(slot)
		}
		index := uint16(it.indexInParent())
		return position.Position{X: 0xFFFF, Y: 0x40 | uint16(owner.containerID(it.parentContainer())), Z: index}, int16(index)
	}
	if root.tile != nil {
		if it.parentContainer() != nil {
			return root.tile.pos, -1
		}
		return root.tile.pos, it.indexInParent()
	}
	return position.Position{}, 0
}

// TransformItem changes an item's type or subtype and returns the resulting item.
func (g *Game) TransformItem(it *Item, id uint16, count int32) *Item {
	g.assertOnQueue("TransformItem")
	return g.transformItem(it, id, count)
}

// RemoveItem attempts to remove the requested quantity and returns the game result code.
func (g *Game) RemoveItem(it *Item, count int32) enums.ReturnValue {
	g.assertOnQueue("RemoveItem")
	return g.internalRemoveItem(it, count)
}

// IsPzLocked reports whether the player's protection-zone lock is set.
func (p *Player) IsPzLocked() bool { return p.pzLocked }

// CheckSpell checks the player against the supplied spell rules.
func (g *Game) CheckSpell(pid uint32, r SpellRules) bool {
	g.assertOnQueue("CheckSpell")
	p := g.livePlayer(pid)
	return p != nil && g.checkSpell(p, r)
}

// TeleportThing moves an item or creature without taking intermediate steps.
func (g *Game) TeleportThing(c *Creature, it *Item, to position.Position, pushMove, fullTeleport bool) enums.ReturnValue {
	g.assertOnQueue("TeleportThing")
	// doTeleportThing enters here and does not call internalTeleport.
	// Both entries share one nested-teleport count.
	if !g.beginTeleport(c, it) {
		return enums.RET_NOTPOSSIBLE
	}
	defer g.endTeleport(c, it)
	force := !pushMove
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
		if fullTeleport {
			return g.internalMoveCreatureTo(nil, c, c.tile, dest, FLAG_NOLIMIT, force)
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
		return g.internalMoveItemToTile(it, dest, uint32(it.ItemCount()))
	}
	return enums.RET_NOTPOSSIBLE
}
