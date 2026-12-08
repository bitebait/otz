// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func slotMask(name string) (uint32, bool) {
	switch name {
	case "any", "wherever":
		return items.SlotpWhereever, true
	case "head":
		return uint32(items.SlotpHead), true
	case "necklace":
		return uint32(items.SlotpNecklace), true
	case "backpack":
		return uint32(items.SlotpBackpack), true
	case "armor":
		return uint32(items.SlotpArmor), true
	case "left-hand":
		return uint32(items.SlotpLeft), true
	case "right-hand":
		return uint32(items.SlotpRight), true
	case "hands", "two-handed":
		return uint32(items.SlotpTwoHand), true
	case "hand", "shield":
		return uint32(items.SlotpRight | items.SlotpLeft), true
	case "legs":
		return uint32(items.SlotpLegs), true
	case "feet":
		return uint32(items.SlotpFeet), true
	case "ring":
		return uint32(items.SlotpRing), true
	case "ammo", "ammunition":
		return uint32(items.SlotpAmmo), true
	case "pickupable":
		return uint32(items.SlotpRight | items.SlotpLeft | items.SlotpAmmo), true
	}
	return 0, false
}

func (m *MoveEvent) configureEvent(p *tools.XMLNode) bool {
	d := m.deps
	typ, ok := p.ReadString("type")
	if !ok {
		typ, ok = p.ReadString("event")
	}
	if !ok {
		m.logf("[Error - MoveEvent::configureMoveEvent] No event found.\n")
		return false
	}
	switch tools.AsLowerCaseString(typ) {
	case "stepin":
		m.eventType = MoveEventStepIn
	case "stepout":
		m.eventType = MoveEventStepOut
	case "equip":
		m.eventType = MoveEventEquip
	case "deequip":
		m.eventType = MoveEventDeEquip
	case "additem":
		m.eventType = MoveEventAddItem
	case "removeitem":
		m.eventType = MoveEventRemoveItem
	default:
		m.logf("[Error - MoveEvent::configureMoveEvent] Unknown event type \"" + typ + "\"\n")
		return false
	}

	if m.eventType == MoveEventEquip || m.eventType == MoveEventDeEquip {
		if s, ok := p.ReadString("slot"); ok {
			if mask, known := slotMask(tools.AsLowerCaseString(s)); known {
				m.slot = mask
			} else {
				m.logf("[Warning - MoveEvent::configureMoveEvent] Unknown slot type \"" + s + "\"\n")
			}
		}

		m.wieldInfo = 0
		if v, ok := p.ReadInteger("lvl"); ok {
			m.setReqLevel(v)
		} else if v, ok := p.ReadInteger("level"); ok {
			m.setReqLevel(v)
		}
		if v, ok := p.ReadInteger("maglv"); ok {
			m.setReqMagLevel(v)
		} else if v, ok := p.ReadInteger("maglevel"); ok {
			m.setReqMagLevel(v)
		}
		if s, ok := p.ReadString("prem"); ok {
			m.setPremium(s)
		} else if s, ok := p.ReadString("premium"); ok {
			m.setPremium(s)
		}

		var vocStrings []string
		m.vocEquipMap = map[int32]bool{}
		d.parseVocations(p, m.vocEquipMap, &vocStrings, "[Warning - MoveEvent::configureEvent] ")
		if len(m.vocEquipMap) != 0 {
			m.wieldInfo |= uint32(enums.WIELDINFO_VOCREQ)
		}
		m.vocationString = parseVocationString(vocStrings)
	}
	return true
}

func (m *MoveEvent) setReqLevel(v int32) {
	m.reqLevel = v
	if m.reqLevel > 0 {
		m.wieldInfo |= uint32(enums.WIELDINFO_LEVEL)
	}
}

func (m *MoveEvent) setReqMagLevel(v int32) {
	m.reqMagLevel = v
	if m.reqMagLevel > 0 {
		m.wieldInfo |= uint32(enums.WIELDINFO_MAGLV)
	}
}

func (m *MoveEvent) setPremium(s string) {
	m.premium = tools.BooleanString(s)
	if m.premium {
		m.wieldInfo |= uint32(enums.WIELDINFO_PREMIUM)
	}
}

func (m *MoveEvent) loadFunction(functionName string) bool {
	switch f := tools.AsLowerCaseString(functionName); f {
	case "onstepinfield":
		m.stepFunction = f
	case "onaddfield":
		m.moveFunction = f
	case "onequipitem", "ondeequipitem":
		m.equipFunction = f
	default:
		m.logf("[Warning - MoveEvent::loadFunction] Function \"" + functionName + "\" does not exist.\n")
		return false
	}
	m.scripted = eventScriptFalse
	return true
}

func (m *MoveEvents) getEvent(nodeName string) event {
	switch tools.AsLowerCaseString(nodeName) {
	case "movevent", "moveevent", "movement":
		ev := newMoveEvent(m.deps, m.iface)
		ev.owner = m
		return ev
	}
	return nil
}
