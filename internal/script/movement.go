// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// MoveEventType identifies the kind of movement that triggers an event.
type MoveEventType int

const (
	MoveEventStepIn MoveEventType = iota
	MoveEventStepOut
	MoveEventEquip
	MoveEventDeEquip
	MoveEventAddItem
	MoveEventRemoveItem
	MoveEventAddTileItem
	MoveEventRemoveTileItem
	MoveEventNone

	moveEventLast = MoveEventRemoveTileItem
)

// MoveEvent describes a registered step, item movement, or equipment event.
type MoveEvent struct {
	Event
	eventType MoveEventType
	owner     *MoveEvents

	stepFunction, moveFunction, equipFunction string

	slot           uint32
	wieldInfo      uint32
	reqLevel       int32
	reqMagLevel    int32
	premium        bool
	vocationString string
	vocEquipMap    map[int32]bool
}

func newMoveEvent(d *Deps, iface *luavm.Interface) *MoveEvent {
	return &MoveEvent{Event: newEvent(d, iface), eventType: MoveEventNone, slot: items.SlotpWhereever}
}

func (m *MoveEvent) clone() *MoveEvent {
	c := &MoveEvent{
		Event:         m.Event,
		eventType:     m.eventType,
		owner:         m.owner,
		stepFunction:  m.stepFunction,
		moveFunction:  m.moveFunction,
		equipFunction: m.equipFunction,
		slot:          m.slot,
	}
	if m.eventType == MoveEventEquip {
		c.wieldInfo, c.reqLevel, c.reqMagLevel = m.wieldInfo, m.reqLevel, m.reqMagLevel
		c.vocationString, c.premium, c.vocEquipMap = m.vocationString, m.premium, m.vocEquipMap
	}
	return c
}

// Type returns the kind of movement that triggers the event.
func (m *MoveEvent) Type() MoveEventType { return m.eventType }

// Slot returns the equipment slot mask for the event.
func (m *MoveEvent) Slot() uint32 { return m.slot }

// WieldInfo returns the flags for the item's wielding requirements.
func (m *MoveEvent) WieldInfo() uint32 { return m.wieldInfo }

// ReqLevel returns the minimum character level for equipping the item.
func (m *MoveEvent) ReqLevel() int32 { return m.reqLevel }

// ReqMagLevel returns the minimum magic level for equipping the item.
func (m *MoveEvent) ReqMagLevel() int32 { return m.reqMagLevel }

// Premium reports whether equipping the item requires premium status.
func (m *MoveEvent) Premium() bool { return m.premium }

// VocationString returns the display text for the vocation requirements.
func (m *MoveEvent) VocationString() string { return m.vocationString }

// VocEquipMap returns the vocation IDs permitted to equip the item.
func (m *MoveEvent) VocEquipMap() map[int32]bool { return m.vocEquipMap }

// Functions returns the native function names for step, item movement, and equipment events.
func (m *MoveEvent) Functions() (step, move, equip string) {
	return m.stepFunction, m.moveFunction, m.equipFunction
}

func (m *MoveEvent) scriptEventName() string {
	switch m.eventType {
	case MoveEventStepIn:
		return "onStepIn"
	case MoveEventStepOut:
		return "onStepOut"
	case MoveEventEquip:
		return "onEquip"
	case MoveEventDeEquip:
		return "onDeEquip"
	case MoveEventAddItem:
		return "onAddItem"
	case MoveEventRemoveItem:
		return "onRemoveItem"
	}
	m.logf("[Error - MoveEvent::getScriptEventName] No valid event type.\n")
	return ""
}

func (m *MoveEvent) scriptEventParams() string {
	switch m.eventType {
	case MoveEventStepIn, MoveEventStepOut:
		return "cid, item, position, lastPosition, fromPosition, toPosition, actor"
	case MoveEventEquip, MoveEventDeEquip:
		return "cid, item, slot, boolean"
	case MoveEventAddItem, MoveEventRemoveItem:
		return "moveItem, tileItem, position, cid"
	}
	m.logf("[Error - MoveEvent::getScriptEventParams] No valid event type.\n")
	return ""
}

// MoveEvents registers movement events and owns their Lua interface.
type MoveEvents struct {
	baseEvents
	iface *luavm.Interface

	itemIDMap, actionIDMap, uniqueIDMap map[int32]*moveEventList
	positionMap                         map[position.Position]*moveEventList
	lastScriptEvent                     *MoveEvent
	itemMoveCallbacks                   uint64

	// Cache the most recently scanned tile's items that can fire movement events.
	lastCacheTile  *world.Tile
	lastCacheItems []*world.Item
	activeReplay   *moveTileReplay
}

// NewMoveEvents initializes the movement event registry and Lua bindings.
func NewMoveEvents(d *Deps) *MoveEvents {
	m := &MoveEvents{baseEvents: baseEvents{deps: d}}
	_ = d.Binder.Set("movements", "callFunction", m.callFunction)
	m.iface = d.newInterface("MoveEvents Interface", "movements")
	m.iface.InitState()
	m.initMaps()
	return m
}

// LoadFromXml loads the movement events from their XML definitions.
func (m *MoveEvents) LoadFromXml() bool { return m.loadFromXml(m) }

// Reload reloads the movement event definitions and scripts.
func (m *MoveEvents) Reload() bool { return m.reload(m) }

// ParseEventNode parses and registers a movement event from an XML node.
func (m *MoveEvents) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(m, p, scriptsPath, override)
}

// Interface returns the Lua interface used by movement events.
func (m *MoveEvents) Interface() *luavm.Interface { return m.iface }

func (m *MoveEvents) scriptBaseName() string { return "movements" }

func (m *MoveEvents) clear() {
	m.initMaps()
	m.lastScriptEvent = nil
	m.iface.ReInitState()
	m.lastCacheTile, m.lastCacheItems = nil, nil
}

func (m *MoveEvents) getInterface() *luavm.Interface { return m.iface }
