// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strconv"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type moveEventList struct {
	moveEvent [moveEventLast + 1][]*MoveEvent
}

func (m *MoveEvents) initMaps() {
	m.itemIDMap, m.actionIDMap, m.uniqueIDMap = map[int32]*moveEventList{}, map[int32]*moveEventList{}, map[int32]*moveEventList{}
	m.positionMap = map[position.Position]*moveEventList{}
}

// Counts returns the total registrations and the number of keys in each movement event index.
func (m *MoveEvents) Counts() (events int, byItem, byAction, byUnique, byPos int) {
	count := func(l *moveEventList) {
		for _, list := range l.moveEvent {
			events += len(list)
		}
	}
	for _, l := range m.itemIDMap {
		count(l)
	}
	for _, l := range m.actionIDMap {
		count(l)
	}
	for _, l := range m.uniqueIDMap {
		count(l)
	}
	for _, l := range m.positionMap {
		count(l)
	}
	return events, len(m.itemIDMap), len(m.actionIDMap), len(m.uniqueIDMap), len(m.positionMap)
}

// ByItemID returns the movement events of the given type for the item ID.
func (m *MoveEvents) ByItemID(id int32, t MoveEventType) []*MoveEvent {
	if l, ok := m.itemIDMap[id]; ok && t <= moveEventLast {
		return l.moveEvent[t]
	}
	return nil
}

func (m *MoveEvents) setEquipInfo(mv *MoveEvent, id int32) {
	if t := m.deps.itemType(id); t != nil {
		t.WieldInfo = mv.wieldInfo
		t.MinReqLevel = uint32(mv.reqLevel)
		t.MinReqMagicLevel = uint32(mv.reqMagLevel)
		t.VocationString = mv.vocationString
	}
}

func (m *MoveEvents) registerEvent(ev event, p *tools.XMLNode, override bool) bool {
	mv, ok := ev.(*MoveEvent)
	if !ok {
		return false
	}
	if mv.eventType == MoveEventAddItem || mv.eventType == MoveEventRemoveItem {
		if v, ok := p.ReadString("tileitem"); ok && tools.BooleanString(v) {
			if mv.eventType == MoveEventAddItem {
				mv.eventType = MoveEventAddTileItem
			} else {
				mv.eventType = MoveEventRemoveTileItem
			}
		}
	}

	log := m.deps.log
	success := true
	if v, ok := p.ReadString("itemid"); ok {
		for _, part := range tools.ExplodeString(v, ";") {
			ids := tools.VectorAtoi(tools.ExplodeString(part, "-"))
			if ids[0] == 0 {
				continue
			}
			equip := mv.eventType == MoveEventEquip
			m.addEvent(mv, ids[0], m.itemIDMap, override)
			if equip {
				m.setEquipInfo(mv, ids[0])
			}
			if len(ids) > 1 {
				for ids[0] < ids[1] {
					ids[0]++
					m.addEvent(mv.clone(), ids[0], m.itemIDMap, override)
					if equip {
						m.setEquipInfo(mv, ids[0])
					}
				}
			}
		}
	}

	if from, ok := p.ReadString("fromid"); ok {
		if to, ok := p.ReadString("toid"); ok {
			start, end := tools.VectorAtoi(tools.ExplodeString(from, ";")), tools.VectorAtoi(tools.ExplodeString(to, ";"))
			if start[0] != 0 && end[0] != 0 && len(start) == len(end) {
				for i := range start {
					equip := mv.eventType == MoveEventEquip
					m.addEvent(mv, start[i], m.itemIDMap, override)
					if equip {
						m.setEquipInfo(mv, start[i])
					}
					for start[i] < end[i] {
						start[i]++
						m.addEvent(mv.clone(), start[i], m.itemIDMap, override)
						if equip {
							m.setEquipInfo(mv, start[i])
						}
					}
				}
			} else {
				log("[Warning - MoveEvents::registerEvent] Malformed entry (from item: \"" + from + "\", to item: \"" + to + "\")\n")
			}
		}
	}

	m.registerSimpleIDs(p, mv, override, "uniqueid", "fromuid", "touid", "unique", m.uniqueIDMap)
	m.registerSimpleIDs(p, mv, override, "actionid", "fromaid", "toaid", "action", m.actionIDMap)

	if v, ok := p.ReadString("pos"); ok {
		success = m.registerPositions(v, mv, override, success)
	} else if v, ok := p.ReadString("position"); ok {
		success = m.registerPositions(v, mv, override, success)
	}
	return success
}

func (m *MoveEvents) registerSimpleIDs(p *tools.XMLNode, mv *MoveEvent, override bool, attr, fromAttr, toAttr, word string, dst map[int32]*moveEventList) {
	if v, ok := readScriptID(p, attr); ok {
		for _, part := range tools.ExplodeString(v, ";") {
			ids := tools.VectorAtoi(tools.ExplodeString(part, "-"))
			if ids[0] == 0 {
				continue
			}
			m.addEvent(mv, ids[0], dst, override)
			if len(ids) > 1 {
				for ids[0] < ids[1] {
					ids[0]++
					m.addEvent(mv.clone(), ids[0], dst, override)
				}
			}
		}
	}
	if from, ok := p.ReadString(fromAttr); ok {
		if to, ok := p.ReadString(toAttr); ok {
			start, end := tools.VectorAtoi(tools.ExplodeString(from, ";")), tools.VectorAtoi(tools.ExplodeString(to, ";"))
			if start[0] != 0 && end[0] != 0 && len(start) == len(end) {
				for i := range start {
					m.addEvent(mv, start[i], dst, override)
					for start[i] < end[i] {
						start[i]++
						m.addEvent(mv.clone(), start[i], dst, override)
					}
				}
			} else {
				m.deps.log("[Warning - MoveEvents::registerEvent] Malformed entry (from " + word + ": \"" + from + "\", to " + word + ": \"" + to + "\")\n")
			}
		}
	}
}

func (m *MoveEvents) registerPositions(value string, mv *MoveEvent, override, success bool) bool {
	for _, part := range tools.ExplodeString(value, ";") {
		v := tools.VectorAtoi(tools.ExplodeString(part, ","))
		if len(v) > 2 {
			m.addEventPos(mv, position.New(uint16(v[0]), uint16(v[1]), uint16(v[2])), override)
		} else {
			success = false
		}
	}
	return success
}

func (m *MoveEvents) addEvent(mv *MoveEvent, id int32, dst map[int32]*moveEventList, override bool) {
	l := dst[id]
	if l == nil {
		l = &moveEventList{}
		dst[id] = l
	}
	list := l.moveEvent[mv.eventType]
	for i, other := range list {
		if other.slot != mv.slot {
			continue
		}
		if override {
			mv.resources.retain()
			other.resources.release()
			list[i] = mv
		} else {
			m.deps.log("[Warning - MoveEvents::addEvent] Duplicate move event found: " + strconv.Itoa(int(id)) + "\n")
		}
		return
	}
	mv.resources.retain()
	l.moveEvent[mv.eventType] = append(list, mv)
}

func (m *MoveEvents) addEventPos(mv *MoveEvent, pos position.Position, override bool) {
	l := m.positionMap[pos]
	if l == nil {
		l = &moveEventList{}
		m.positionMap[pos] = l
	}
	list := l.moveEvent[mv.eventType]
	if len(list) != 0 && !override {
		m.deps.log("[Warning - MoveEvents::addEvent] Duplicate move event found: " + pos.String() + "\n")
		return
	}
	mv.resources.retain()
	for _, old := range list {
		old.resources.release()
	}
	l.moveEvent[mv.eventType] = []*MoveEvent{mv}
}

func (l *moveEventList) first(t MoveEventType) *MoveEvent {
	if l != nil && len(l.moveEvent[t]) != 0 {
		return l.moveEvent[t][0]
	}
	return nil
}

func (m *MoveEvents) stepItemEvent(item *world.Item, t MoveEventType) *MoveEvent {
	event, _ := m.findStepItemEvent(item, t)
	return event
}

func (m *MoveEvents) findStepItemEvent(item *world.Item, t MoveEventType) (*MoveEvent, AuditSelector) {
	if uid := item.UniqueID(); uid != 0 {
		if event := m.uniqueIDMap[uid].first(t); event != nil {
			return event, AuditSelector{Kind: "uniqueid", ID: uid}
		}
	}
	if aid := item.ActionID(); aid != 0 {
		if event := m.actionIDMap[aid].first(t); event != nil {
			return event, AuditSelector{Kind: "actionid", ID: aid}
		}
	}
	id := int32(item.ID)
	return m.itemIDMap[id].first(t), AuditSelector{Kind: "itemid", ID: id}
}

func (m *MoveEvent) auditSelector(key AuditSelector) AuditSelector {
	key.MoveType = m.eventType
	if m.eventType == MoveEventEquip || m.eventType == MoveEventDeEquip {
		key.SlotMask = m.slot
	}
	return key
}

func slotMaskOf(slot world.Slot) uint32 {
	switch slot {
	case world.SLOT_HEAD:
		return uint32(items.SlotpHead)
	case world.SLOT_NECKLACE:
		return uint32(items.SlotpNecklace)
	case world.SLOT_BACKPACK:
		return uint32(items.SlotpBackpack)
	case world.SLOT_ARMOR:
		return uint32(items.SlotpArmor)
	case world.SLOT_RIGHT:
		return uint32(items.SlotpRight)
	case world.SLOT_LEFT:
		return uint32(items.SlotpLeft)
	case world.SLOT_LEGS:
		return uint32(items.SlotpLegs)
	case world.SLOT_FEET:
		return uint32(items.SlotpFeet)
	case world.SLOT_AMMO:
		return uint32(items.SlotpAmmo)
	case world.SLOT_RING:
		return uint32(items.SlotpRing)
	}
	return 0
}

func (m *MoveEvents) eventBySlot(item *world.Item, t MoveEventType, slot world.Slot) *MoveEvent {
	l := m.itemIDMap[int32(item.ID)]
	if l == nil {
		return nil
	}
	mask := slotMaskOf(slot)
	for _, e := range l.moveEvent[t] {
		if e.slot&mask != 0 {
			return e
		}
	}
	return nil
}
