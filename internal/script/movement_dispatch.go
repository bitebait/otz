// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func (m *MoveEvents) onCreatureMove(actor, creature Creature, current *world.Creature, from, to *world.Tile, stepping bool) uint32 {
	t, tile := MoveEventStepOut, from
	if stepping {
		t, tile = MoveEventStepIn, to
	}
	if tile == nil {
		return 1
	}
	var fromPos, toPos position.Position
	if from != nil {
		fromPos = from.Position()
	}
	if to != nil {
		toPos = to.Position()
	}

	result := uint32(1)
	fireItem := func(e *MoveEvent, item *world.Item, pos position.Position, key AuditSelector) {
		result &= e.fireStep(actor, creature, item, pos, current.LastPosition(), fromPos, toPos, key)
	}
	if e := m.positionMap[tile.Position()].first(t); e != nil {
		fireItem(e, nil, position.Position{}, AuditSelector{Kind: "position", Position: tile.Position()})
	}
	fire := func(e *MoveEvent, tileItem *world.Item, key AuditSelector) {
		fireItem(e, tileItem, tile.Position(), key)
	}
	if m.lastCacheTile == tile {
		m.replayCache(t, nil, fire)
		return result
	}
	m.scanTile(tile, t, nil, fire)
	return result
}

func (m *MoveEvent) fireStep(actor, creature Creature, item *world.Item, pos, lastPos, fromPos, toPos position.Position, key AuditSelector) uint32 {
	key = m.auditSelector(key)
	if !m.IsScripted() {
		if m.stepFunction != "onstepinfield" {
			name := m.stepFunction
			if name == "" {
				name = m.scriptEventName()
			}
			m.logf("[Error - MoveEvent::fireStepEvent] " + luavm.NotImplementedText(name) + "\n")
			return 0
		}
		return auditNative(&m.Event, key, pos, func() uint32 { return m.stepInField(creature, item) })
	}
	if m.executeStep(actor, creature, item, pos, lastPos, fromPos, toPos, key) {
		return 1
	}
	return 0
}

func (m *MoveEvent) stepInField(creature Creature, item *world.Item) uint32 {
	if item == nil || !item.IsMagicField() {
		return uint32(luaErrItemNotFound)
	}
	m.deps.Combat.StepInField(creature.ID(), item, creature.AsPlayer() != nil)
	return 1
}

func (m *MoveEvents) onPlayerEquip(p Player, item *world.Item, slot world.Slot, isCheck bool) bool {
	if e := m.eventBySlot(item, MoveEventEquip, slot); e != nil {
		return e.fireEquip(p, item, slot, isCheck)
	}
	return true
}

func (m *MoveEvents) onPlayerDeEquip(p Player, item *world.Item, slot world.Slot, isRemoval bool) bool {
	if e := m.eventBySlot(item, MoveEventDeEquip, slot); e != nil {
		return e.fireEquip(p, item, slot, isRemoval)
	}
	return true
}

func (m *MoveEvent) wieldReq() world.WieldReq {
	return world.WieldReq{Level: m.reqLevel, MagLevel: m.reqMagLevel, Premium: m.premium, Vocations: m.vocEquipMap}
}

func (m *MoveEvent) fireEquip(p Player, item *world.Item, slot world.Slot, boolean bool) bool {
	key := m.auditSelector(AuditSelector{Kind: "itemid", ID: int32(item.ID)})
	if m.IsScripted() {
		return m.executeEquip(p, item, slot, boolean, key)
	}
	switch m.equipFunction {
	case "onequipitem":
		return auditNative(&m.Event, key, p.Position(), func() bool {
			return m.deps.WorldItems.EquipItem(p.ID(), item, slot, boolean, m.wieldReq())
		})
	case "ondeequipitem":
		return auditNative(&m.Event, key, p.Position(), func() bool {
			return m.deps.WorldItems.DeEquipItem(p.ID(), item, slot, boolean)
		})
	}
	m.logf("[Error - MoveEvent::fireEquip] " + luavm.NotImplementedText(m.scriptEventName()) + "\n")
	return false
}

func (m *MoveEvents) onItemMove(actor Creature, item *world.Item, tile *world.Tile, isAdd bool) uint32 {
	eventType, tileEventType := MoveEventRemoveItem, MoveEventRemoveTileItem
	if isAdd {
		eventType, tileEventType = MoveEventAddItem, MoveEventAddTileItem
	} else {
		// Action ID changes invalidate the cache without removing items from active replays.
		for replay := m.activeReplay; replay != nil; replay = replay.parent {
			if replay.tile == tile {
				if replay.removed == nil {
					replay.removed = make(map[*world.Item]struct{})
				}
				replay.removed[item] = struct{}{}
			}
		}
	}
	ret := uint32(1)
	pos := tile.Position()
	fire := func(e *MoveEvent, tileItem *world.Item, key AuditSelector) {
		m.itemMoveCallbacks++
		ret &= e.fireAddRemItem(actor, item, tileItem, pos, key)
	}
	if e := m.positionMap[pos].first(eventType); e != nil {
		fire(e, nil, AuditSelector{Kind: "position", Position: pos})
	}
	if e, key := m.findStepItemEvent(item, eventType); e != nil {
		fire(e, nil, key)
	}
	if m.lastCacheTile == tile {
		m.replayCache(tileEventType, item, fire)
		return ret
	}
	m.scanTile(tile, tileEventType, item, fire)
	return ret
}

func (m *MoveEvent) fireAddRemItem(actor Creature, item, tileItem *world.Item, pos position.Position, key AuditSelector) uint32 {
	key = m.auditSelector(key)
	if m.IsScripted() {
		if m.executeAddRemItem(actor, item, tileItem, pos, key) {
			return 1
		}
		return 0
	}
	if m.moveFunction != "onaddfield" {
		m.logf("[Error - MoveEvent::fireAddRemItem] " + luavm.NotImplementedText(m.scriptEventName()) + "\n")
		return 0
	}
	return auditNative(&m.Event, key, pos, func() uint32 { return m.addItemField(item) })
}

func (m *MoveEvent) addItemField(item *world.Item) uint32 {
	if item == nil || !item.IsMagicField() {
		return uint32(luaErrItemNotFound)
	}
	if tile := item.Tile(); tile != nil {
		for _, c := range slices.Clone(tile.Creatures()) {
			m.deps.Combat.StepInField(c.ID(), item, true)
		}
	}
	return 1
}
