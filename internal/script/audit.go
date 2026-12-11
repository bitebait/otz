// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"strings"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

// AuditMode identifies the kind of handler recorded in an audit.
type AuditMode string

const (
	AuditScript AuditMode = "script"
	AuditBuffer AuditMode = "buffer"
	AuditNative AuditMode = "native"
)

// AuditSelector identifies the event to which a registration applies.
type AuditSelector struct {
	Kind       string
	Name       string
	MoveType   MoveEventType
	Generation uint64
	ID         int32
	SlotMask   uint32
	Position   position.Position
}

// AuditRegistration describes an event registration and its source location.
type AuditRegistration struct {
	Mechanism  string
	Selector   AuditSelector
	XMLFile    string
	XMLLine    int
	XMLIndex   int
	ScriptFile string
	Callback   string
	Mode       AuditMode
}

// AuditPhase identifies the stage of an observed call.
type AuditPhase string

const (
	AuditEnter AuditPhase = "enter"
	AuditExit  AuditPhase = "exit"
)

// AuditCall records one phase of an execution of a registered handler.
type AuditCall struct {
	Registration AuditRegistration
	ID           uint64
	Phase        AuditPhase
	Position     position.Position
	NPCID        uint32
	TimerVM      string
	TimerID      uint32
	ScheduledBy  uint64
	TimerSource  string
	Result       any
	Error        string
}

// SetAuditObserver installs the callback that receives script execution records.
func (m *ScriptManager) SetAuditObserver(observer func(AuditCall)) {
	m.deps.auditObserver = observer
}

type auditCall struct {
	deps     *Deps
	observer func(AuditCall)
	call     AuditCall
	previous func(string, string)
	parent   *auditCall
	errors   strings.Builder
}

func (d *Deps) beginAudit(reg AuditRegistration, pos position.Position) *auditCall {
	if d.auditObserver == nil || reg.Mechanism == "" {
		return nil
	}
	d.auditSequence++
	a := &auditCall{
		deps: d, observer: d.auditObserver, previous: d.Stack.ObserveError,
		call:   AuditCall{Registration: reg, Position: pos, ID: d.auditSequence},
		parent: d.auditCurrent,
	}
	d.auditCurrent = a
	d.Stack.ObserveError = a.addError
	return a
}

func (a *auditCall) addError(function, description string) {
	if a == nil {
		return
	}
	if a.errors.Len() != 0 {
		a.errors.WriteByte('\n')
	}
	if function != "" {
		a.errors.WriteString(function)
		a.errors.WriteString(": ")
	}
	a.errors.WriteString(description)
}

func (a *auditCall) ensureError(function, description string) {
	if a != nil && a.errors.Len() == 0 {
		a.addError(function, description)
	}
}

func (a *auditCall) enter() {
	if a != nil {
		a.call.Phase = AuditEnter
		a.observer(a.call)
	}
}

func (a *auditCall) exit(result any) {
	if a != nil {
		a.call.Phase, a.call.Result, a.call.Error = AuditExit, result, a.errors.String()
		a.observer(a.call)
	}
}

func (a *auditCall) restore() {
	if a != nil {
		a.deps.auditCurrent = a.parent
		a.deps.Stack.ObserveError = a.previous
	}
}

func (d *Deps) executeTimer(in *luavm.Interface, id uint32, origin *AuditCall) {
	timer := in.Timers[id]
	if d.auditObserver == nil || timer == nil {
		in.ExecuteTimer(id)
		return
	}
	var source string
	if proto := timer.Function.Proto; proto != nil {
		source = proto.SourceName
	}
	reg := AuditRegistration{
		Mechanism: "timer", Selector: AuditSelector{Kind: "vm", Name: in.Name},
		Mode: AuditScript, Callback: "addEvent", ScriptFile: source,
	}
	if origin != nil {
		reg = origin.Registration
	}
	a := d.beginAudit(reg, position.Position{})
	defer a.restore()
	a.call.TimerVM, a.call.TimerID, a.call.TimerSource = in.Name, id, source
	if origin != nil {
		a.call.ScheduledBy, a.call.NPCID = origin.ID, origin.NPCID
	}
	result, executed := in.ExecuteTimerObserved(id, a.enter)
	if !executed {
		a.addError("LuaInterface::executeTimer", "Call stack overflow.")
		a.exit(nil)
		return
	}
	a.exit(result)
}

func (e *Event) auditRegistration(selector AuditSelector) AuditRegistration {
	reg := e.audit
	if selector.Kind != "" {
		reg.Selector = selector
	}
	return reg
}

func (e *Event) beginAudit(selector AuditSelector, pos position.Position) *auditCall {
	if e.deps.auditObserver == nil {
		return nil
	}
	return e.deps.beginAudit(e.auditRegistration(selector), pos)
}

func auditSelectorFor(ev event) AuditSelector {
	switch e := ev.(type) {
	case *CreatureEvent:
		return AuditSelector{Kind: "name", Name: e.eventName}
	case *GlobalEvent:
		return AuditSelector{Kind: "name", Name: e.name}
	case *RuneSpell:
		return AuditSelector{Kind: "runeid", ID: int32(e.runeID)}
	case *InstantSpell:
		return AuditSelector{Kind: "words", Name: e.words}
	case *ConjureSpell:
		return AuditSelector{Kind: "words", Name: e.words}
	case *Weapon:
		return AuditSelector{Kind: "itemid", ID: int32(e.id)}
	default:
		return AuditSelector{}
	}
}

func auditNative[T bool | uint32](e *Event, selector AuditSelector, pos position.Position, run func() T) T {
	a := e.beginAudit(selector, pos)
	if a == nil {
		return run()
	}
	defer a.restore()
	a.enter()
	result := run()
	a.exit(result)
	return result
}

// AuditNativeWeapon runs a native weapon handler and reports it when the registration is known.
func (h *Hooks) AuditNativeWeapon(spec *world.WeaponSpec, pos position.Position, run func()) {
	if h.d.auditObserver == nil || spec == nil || spec.Scripted || h.m.Weapons.specs[spec.ID] != spec {
		run()
		return
	}
	weapon := h.m.Weapons.GetWeapon(uint32(spec.ID))
	a := weapon.beginAudit(AuditSelector{}, pos)
	if a == nil {
		run()
		return
	}
	defer a.restore()
	a.enter()
	run()
	a.exit(nil)
}

// AuditRegistrations collects the registrations currently available for script auditing.
func (m *ScriptManager) AuditRegistrations() []AuditRegistration {
	if m.Actions == nil {
		return nil
	}
	var out []AuditRegistration
	add := func(e *Event, key AuditSelector) {
		if e.audit.Mechanism != "" {
			out = append(out, e.auditRegistration(key))
		}
	}
	addActions := func(entries map[uint16]*Action, kind string) {
		for id, e := range entries {
			add(&e.Event, AuditSelector{Kind: kind, ID: int32(id)})
		}
	}
	addActions(m.Actions.useItemMap, "itemid")
	addActions(m.Actions.actionItemMap, "actionid")
	addActions(m.Actions.uniqueItemMap, "uniqueid")
	if e := m.Actions.defaultAction; e != nil {
		add(&e.Event, AuditSelector{Kind: "default"})
	}

	addMoves := func(list *moveEventList, key AuditSelector) {
		for _, events := range list.moveEvent {
			for _, e := range events {
				add(&e.Event, e.auditSelector(key))
			}
		}
	}
	addMoveIDs := func(entries map[int32]*moveEventList, kind string) {
		for id, list := range entries {
			addMoves(list, AuditSelector{Kind: kind, ID: id})
		}
	}
	addMoveIDs(m.MoveEvents.itemIDMap, "itemid")
	addMoveIDs(m.MoveEvents.actionIDMap, "actionid")
	addMoveIDs(m.MoveEvents.uniqueIDMap, "uniqueid")
	for pos, list := range m.MoveEvents.positionMap {
		addMoves(list, AuditSelector{Kind: "position", Position: pos})
	}

	for _, e := range m.Spells.runes {
		add(&e.Event, AuditSelector{})
	}
	for _, e := range m.Spells.instants {
		add(&e.Event, AuditSelector{})
	}
	for _, e := range m.Weapons.weapons {
		add(&e.Event, AuditSelector{})
	}
	for words, e := range m.TalkActions.talksMap {
		add(&e.Event, AuditSelector{Kind: "words", Name: words})
	}
	if e := m.TalkActions.defaultTalkAction; e != nil {
		add(&e.Event, AuditSelector{Kind: "default"})
	}
	for _, e := range m.CreatureEvents.creatureEvents {
		if e.isLoaded {
			add(&e.Event, AuditSelector{})
		}
	}
	for _, entries := range [...]map[string]*GlobalEvent{m.GlobalEvents.serverMap, m.GlobalEvents.thinkMap, m.GlobalEvents.timerMap} {
		for _, e := range entries {
			add(&e.Event, AuditSelector{})
		}
	}
	return m.npc.appendAuditRegistrations(out)
}
