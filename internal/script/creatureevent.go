// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

// CreatureEventType identifies the game event that dispatches a creature script.
type CreatureEventType int

const (
	CreatureEventNone CreatureEventType = iota
	CreatureEventLogin
	CreatureEventLogout
	CreatureEventChannelJoin
	CreatureEventChannelLeave
	CreatureEventAdvance
	CreatureEventLook
	CreatureEventDirection
	CreatureEventOutfit
	CreatureEventMailSend
	CreatureEventMailReceive
	CreatureEventTradeRequest
	CreatureEventTradeAccept
	CreatureEventTextEdit
	CreatureEventReportBug
	CreatureEventThink
	CreatureEventStatsChange
	CreatureEventCombatArea
	CreatureEventPush
	CreatureEventTarget
	CreatureEventFollow
	CreatureEventCombat
	CreatureEventAttack
	CreatureEventCast
	CreatureEventKill
	CreatureEventDeath
	CreatureEventPrepareDeath
	CreatureEventMoveItem
	CreatureEventExtendedOpcode
)

var creatureEventTypes = map[string]CreatureEventType{
	"login": CreatureEventLogin, "logout": CreatureEventLogout, "joinchannel": CreatureEventChannelJoin,
	"leavechannel": CreatureEventChannelLeave, "advance": CreatureEventAdvance, "sendmail": CreatureEventMailSend,
	"receivemail": CreatureEventMailReceive, "traderequest": CreatureEventTradeRequest,
	"tradeaccept": CreatureEventTradeAccept, "textedit": CreatureEventTextEdit, "reportbug": CreatureEventReportBug,
	"look": CreatureEventLook, "think": CreatureEventThink, "direction": CreatureEventDirection,
	"outfit": CreatureEventOutfit, "statschange": CreatureEventStatsChange, "areacombat": CreatureEventCombatArea,
	"push": CreatureEventPush, "target": CreatureEventTarget, "follow": CreatureEventFollow,
	"combat": CreatureEventCombat, "attack": CreatureEventAttack, "cast": CreatureEventCast, "kill": CreatureEventKill,
	"death": CreatureEventDeath, "preparedeath": CreatureEventPrepareDeath, "moveitem": CreatureEventMoveItem,
	"extendedopcode": CreatureEventExtendedOpcode,
	"channeljoin":    CreatureEventChannelJoin, "channelleave": CreatureEventChannelLeave,
	"mailreceive": CreatureEventMailReceive, "mailsend": CreatureEventMailSend,
}

var creatureEventScript = map[CreatureEventType][2]string{
	CreatureEventLogin:          {"onLogin", "cid"},
	CreatureEventLogout:         {"onLogout", "cid, forceLogout"},
	CreatureEventChannelJoin:    {"onJoinChannel", "cid, channel, users"},
	CreatureEventChannelLeave:   {"onLeaveChannel", "cid, channel, users"},
	CreatureEventThink:          {"onThink", "cid, interval"},
	CreatureEventAdvance:        {"onAdvance", "cid, skill, oldLevel, newLevel"},
	CreatureEventLook:           {"onLook", "cid, thing, position, lookDistance"},
	CreatureEventDirection:      {"onDirection", "cid, old, current"},
	CreatureEventOutfit:         {"onOutfit", "cid, old, current"},
	CreatureEventMailSend:       {"onSendMail", "cid, receiver, item, openBox"},
	CreatureEventMailReceive:    {"onReceiveMail", "cid, sender, item, openBox"},
	CreatureEventTradeRequest:   {"onTradeRequest", "cid, target, item"},
	CreatureEventTradeAccept:    {"onTradeAccept", "cid, target, item"},
	CreatureEventTextEdit:       {"onTextEdit", "cid, item, newText"},
	CreatureEventReportBug:      {"onReportBug", "cid, comment"},
	CreatureEventStatsChange:    {"onStatsChange", "cid, attacker, type, combat, value"},
	CreatureEventCombatArea:     {"onAreaCombat", "cid, ground, position, aggressive"},
	CreatureEventPush:           {"onPush", "cid, target"},
	CreatureEventTarget:         {"onTarget", "cid, target"},
	CreatureEventFollow:         {"onFollow", "cid, target"},
	CreatureEventCombat:         {"onCombat", "cid, target"},
	CreatureEventAttack:         {"onAttack", "cid, target"},
	CreatureEventCast:           {"onCast", "cid, target"},
	CreatureEventKill:           {"onKill", "cid, target, damage, flags, war"},
	CreatureEventDeath:          {"onDeath", "cid, corpse, deathList"},
	CreatureEventPrepareDeath:   {"onPrepareDeath", "cid, deathList"},
	CreatureEventMoveItem:       {"onMoveItem", "moveItem, frompos, topos, cid"},
	CreatureEventExtendedOpcode: {"onExtendedOpcode", "cid, opcode, buffer"},
}

// CreatureEvent binds a named script to a creature event type.
type CreatureEvent struct {
	Event
	eventName string
	eventType CreatureEventType
	isLoaded  bool
}

func newCreatureEvent(d *Deps, iface *luavm.Interface) *CreatureEvent {
	return &CreatureEvent{Event: newEvent(d, iface), eventType: CreatureEventNone}
}

// Name returns the event registration name.
func (c *CreatureEvent) Name() string { return c.eventName }

// Type returns the game event that dispatches the script.
func (c *CreatureEvent) Type() CreatureEventType { return c.eventType }

// IsLoaded reports whether the creature event has been loaded.
func (c *CreatureEvent) IsLoaded() bool { return c.isLoaded }

func (c *CreatureEvent) scriptEventName() string   { return creatureEventScript[c.eventType][0] }
func (c *CreatureEvent) scriptEventParams() string { return creatureEventScript[c.eventType][1] }

func (c *CreatureEvent) loadFunction(string) bool { return false }

func (c *CreatureEvent) configureEvent(p *tools.XMLNode) bool {
	name, ok := p.ReadString("name")
	if !ok {
		c.logf("[Error - CreatureEvent::configureEvent] No name for creature event.\n")
		return false
	}
	c.eventName = name

	typ, ok := p.ReadString("type")
	if !ok {
		c.logf("[Error - CreatureEvent::configureEvent] No type for creature event.\n")
		return false
	}
	t, known := creatureEventTypes[tools.AsLowerCaseString(typ)]
	if !known {
		c.logf("[Error - CreatureEvent::configureEvent] No valid type for creature event." + typ + "\n")
		return false
	}
	c.eventType = t
	c.isLoaded = true
	return true
}

func (c *CreatureEvent) copyEvent(o *CreatureEvent) {
	o.resources.retain()
	c.resources.release()
	c.resources = o.resources
	c.scriptID, c.iface, c.scripted, c.isLoaded = o.scriptID, o.iface, o.scripted, o.isLoaded
	c.scriptData = o.scriptData
	c.buffer = o.buffer
	c.audit = o.audit
}

func (c *CreatureEvent) clearEvent() {
	c.resources = nil
	c.scriptID, c.iface, c.scripted, c.isLoaded = 0, nil, eventScriptFalse, false
	c.scriptData = ""
	c.buffer = nil
}

// CreatureEvents keeps creature event registrations and their Lua interface.
type CreatureEvents struct {
	baseEvents
	iface *luavm.Interface

	creatureEvents []*CreatureEvent
	byName         map[string][]*CreatureEvent
}

// NewCreatureEvents creates a registry for creature events.
func NewCreatureEvents(d *Deps) *CreatureEvents {
	c := &CreatureEvents{baseEvents: baseEvents{deps: d}, byName: make(map[string][]*CreatureEvent)}
	c.iface = d.newInterface("CreatureScript Interface")
	c.iface.InitState()
	return c
}

// LoadFromXml loads creature event definitions from the datapack.
func (c *CreatureEvents) LoadFromXml() bool { return c.loadFromXml(c) }

// Reload replaces the creature event definitions from the datapack.
func (c *CreatureEvents) Reload() bool { return c.reload(c) }

// ParseEventNode registers a creature event from its XML definition.
func (c *CreatureEvents) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(c, p, scriptsPath, override)
}

// Interface returns the Lua interface that owns the creature events.
func (c *CreatureEvents) Interface() *luavm.Interface { return c.iface }

// Close discards the creature event scripts and closes their Lua state.
func (c *CreatureEvents) Close() {
	c.clearEventScripts()
	c.creatureEvents = nil
	clear(c.byName)
	if c.iface != nil && c.iface.State() != nil {
		c.iface.Close()
	}
}

// Events returns a copy of the creature event registration slice.
func (c *CreatureEvents) Events() []*CreatureEvent {
	return append([]*CreatureEvent(nil), c.creatureEvents...)
}

// GetEventByName looks up a creature event by name, preferring a loaded registration.
func (c *CreatureEvents) GetEventByName(name string) *CreatureEvent {
	events := c.byName[name]
	for _, e := range events {
		if e.isLoaded {
			return e
		}
	}
	if len(events) != 0 {
		return events[0]
	}
	return nil
}

func (c *CreatureEvents) scriptBaseName() string { return "creaturescripts" }

// Reload keeps object identity because creatures can retain event references.
func (c *CreatureEvents) clear() {
	c.clearEventScripts()
	c.iface.ReInitState()
}

func (c *CreatureEvents) clearEventScripts() {
	for _, e := range c.creatureEvents {
		e.clearEvent()
	}
}

func (c *CreatureEvents) getInterface() *luavm.Interface { return c.iface }

func (c *CreatureEvents) getEvent(nodeName string) event {
	switch tools.AsLowerCaseString(nodeName) {
	case "event", "creaturevent", "creatureevent", "creaturescript":
		return newCreatureEvent(c.deps, c.iface)
	}
	return nil
}

func (c *CreatureEvents) registerEvent(ev event, _ *tools.XMLNode, override bool) bool {
	ce, ok := ev.(*CreatureEvent)
	if !ok {
		return false
	}
	if ce.eventType == CreatureEventNone {
		c.deps.log("[Error - CreatureEvents::registerEvent] Trying to register event without type!\n")
		return false
	}
	for _, old := range c.byName[ce.eventName] {
		if old.eventType != ce.eventType {
			continue
		}
		if !old.isLoaded || override {
			old.copyEvent(ce)
		}
		return override
	}
	ce.resources.retain()
	c.creatureEvents = append(c.creatureEvents, ce)
	c.byName[ce.eventName] = append(c.byName[ce.eventName], ce)
	return true
}
