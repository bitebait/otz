// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Action describes a scripted or native handler for using an item.
type Action struct {
	Event
	allowFarUse      bool
	checkLineOfSight bool
	function         string
}

func newAction(d *Deps, iface *luavm.Interface) *Action {
	return &Action{Event: newEvent(d, iface), checkLineOfSight: true}
}

func (a *Action) clone() *Action {
	copy := *a
	return &copy
}

// AllowFarUse reports whether the action permits a distant target.
func (a *Action) AllowFarUse() bool { return a.allowFarUse }

// CheckLineOfSight reports whether the action requires a clear line to the target.
func (a *Action) CheckLineOfSight() bool { return a.checkLineOfSight }

// Function returns the name of the native action handler.
func (a *Action) Function() string { return a.function }

func (a *Action) scriptEventName() string   { return "onUse" }
func (a *Action) scriptEventParams() string { return "cid, item, fromPosition, itemEx, toPosition" }

func (a *Action) configureEvent(p *tools.XMLNode) bool {
	if v, ok := p.ReadString("allowfaruse"); ok {
		a.allowFarUse = tools.BooleanString(v)
	} else if v, ok := p.ReadString("allowFarUse"); ok {
		a.allowFarUse = tools.BooleanString(v)
	}
	if v, ok := p.ReadString("blockwalls"); ok {
		a.checkLineOfSight = tools.BooleanString(v)
	} else if v, ok := p.ReadString("blockWalls"); ok {
		a.checkLineOfSight = tools.BooleanString(v)
	}
	return true
}

func (a *Action) loadFunction(functionName string) bool {
	switch f := tools.AsLowerCaseString(functionName); f {
	case "increaseitemid", "decreaseitemid":
		a.function = f
	default:
		a.logf("[Warning - Action::loadFunction] Function \"" + functionName + "\" does not exist.\n")
		return false
	}
	a.scripted = eventScriptFalse
	return true
}

// Actions indexes item actions by item ID, unique ID and action ID.
type Actions struct {
	baseEvents
	iface *luavm.Interface

	useItemMap    map[uint16]*Action
	uniqueItemMap map[uint16]*Action
	actionItemMap map[uint16]*Action
	defaultAction *Action
	spells        *Spells
}

// NewActions creates an action registry with its own Lua interface.
func NewActions(d *Deps) *Actions {
	a := &Actions{baseEvents: baseEvents{deps: d}}
	a.iface = d.newInterface("Action Interface")
	a.iface.InitState()
	a.initMaps()
	return a
}

func (a *Actions) initMaps() {
	a.useItemMap, a.uniqueItemMap, a.actionItemMap = map[uint16]*Action{}, map[uint16]*Action{}, map[uint16]*Action{}
	a.defaultAction = nil
}

// LoadFromXml loads action registrations from the datapack.
func (a *Actions) LoadFromXml() bool { return a.loadFromXml(a) }

// Reload replaces the action registrations from the datapack.
func (a *Actions) Reload() bool { return a.reload(a) }

// ParseEventNode registers one action from its XML definition.
func (a *Actions) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(a, p, scriptsPath, override)
}

// Interface returns the Lua interface owned by the action registry.
func (a *Actions) Interface() *luavm.Interface { return a.iface }

// Counts returns the number of registrations in each index and whether a fallback exists.
func (a *Actions) Counts() (items, uniques, actionIDs int, hasDefault bool) {
	return len(a.useItemMap), len(a.uniqueItemMap), len(a.actionItemMap), a.defaultAction != nil
}

// ByItemID returns the action registered for an item type.
func (a *Actions) ByItemID(id uint16) *Action { return a.useItemMap[id] }

// ByUniqueID returns the action registered for a unique item ID.
func (a *Actions) ByUniqueID(id uint16) *Action { return a.uniqueItemMap[id] }

// ByActionID returns the action registered for an item action ID.
func (a *Actions) ByActionID(id uint16) *Action { return a.actionItemMap[id] }

// Default returns the fallback action, if configured.
func (a *Actions) Default() *Action { return a.defaultAction }

func (a *Actions) scriptBaseName() string { return "actions" }

func (a *Actions) clear() {
	a.initMaps()
	a.iface.ReInitState()
}

func (a *Actions) getInterface() *luavm.Interface { return a.iface }

func (a *Actions) getEvent(nodeName string) event {
	if tools.AsLowerCaseString(nodeName) == "action" {
		return newAction(a.deps, a.iface)
	}
	return nil
}

func (a *Actions) registerEvent(ev event, p *tools.XMLNode, override bool) bool {
	action, ok := ev.(*Action)
	if !ok {
		return false
	}
	log := a.deps.log

	if v, ok := p.ReadString("default"); ok && tools.BooleanString(v) {
		switch {
		case a.defaultAction == nil:
			action.resources.retain()
			a.defaultAction = action
		case override:
			action.resources.retain()
			a.defaultAction.resources.release()
			a.defaultAction = action
		default:
			log("[Warning - Actions::registerEvent] You cannot define more than one default action.\n")
		}
		return true
	}

	success := true
	if v, ok := p.ReadString("itemid"); ok {
		var valid bool
		if success, valid = registerIDList(log, v, "itemid", "item id", a.useItemMap, action, override, success); !valid {
			return false
		}
	} else if from, ok := p.ReadString("fromid"); ok {
		if to, ok := p.ReadString("toid"); ok {
			registerIDRange(log, from, to, idLabels{"item with id", "fromid", "toid", "from item", "to item"}, a.useItemMap, action, override)
		}
	}

	if v, ok := p.ReadString("uniqueid"); ok {
		var valid bool
		if success, valid = registerIDList(log, v, "uniqueid", "item uid", a.uniqueItemMap, action, override, success); !valid {
			return false
		}
	} else if from, ok := p.ReadString("fromuid"); ok {
		if to, ok := p.ReadString("touid"); ok {
			registerIDRange(log, from, to, idLabels{"item with uid", "fromuid", "touid", "from unique", "to unique"}, a.uniqueItemMap, action, override)
		}
	}

	if v, ok := readScriptID(p, "actionid"); ok {
		var valid bool
		if success, valid = registerIDList(log, v, "actionid", "item aid", a.actionItemMap, action, override, success); !valid {
			return false
		}
	} else if from, ok := p.ReadString("fromaid"); ok {
		if to, ok := p.ReadString("toaid"); ok {
			registerIDRange(log, from, to, idLabels{"item with aid", "fromaid", "toaid", "from action", "to action"}, a.actionItemMap, action, override)
		}
	}
	return success
}

func readScriptID(p *tools.XMLNode, attr string) (string, bool) {
	id, ok := p.ReadString(attr)
	if !ok && attr == "actionid" {
		return p.ReadString("aid")
	}
	return id, ok
}

type idLabels struct{ dup, fromAttr, toAttr, fromText, toText string }

func registerIDList(log func(string), value, attr, dupText string, m map[uint16]*Action, action *Action, override, success bool) (bool, bool) {
	ids := tools.ParseIntegerVec(value)
	if len(ids) == 0 {
		log("[Warning - Actions::registerEvent] Invalid " + attr + " - '" + value + "'\n")
		return success, false
	}
	if _, dup := m[uint16(ids[0])]; dup {
		if !override {
			log("[Warning - Actions::registerEvent] Duplicate registered " + dupText + ": " + strconv.Itoa(int(ids[0])) + "\n")
			success = false
		}
	}
	if success {
		bindEvent(m, uint16(ids[0]), action)
	}
	for _, id := range ids[1:] {
		if _, dup := m[uint16(id)]; dup && !override {
			log("[Warning - Actions::registerEvent] Duplicate registered " + dupText + ": " + strconv.Itoa(int(id)) + "\n")
			continue
		}
		bindEvent(m, uint16(id), action.clone())
	}
	return success, true
}

func registerIDRange(log func(string), from, to string, l idLabels, m map[uint16]*Action, action *Action, override bool) {
	start, end := tools.ExplodeString(from, ";"), tools.ExplodeString(to, ";")
	malformed := func() {
		log("[Warning - Actions::registerEvent] Malformed entry (" + l.fromText + ": \"" + from + "\", " + l.toText + ": \"" + to + "\")\n")
	}
	if len(start) != len(end) {
		malformed()
		return
	}
	for i, raw := range start {
		first, last := tools.Atoll(raw), tools.Atoll(end[i])
		if first <= 0 || first > last || last > math.MaxUint16 {
			malformed()
			continue
		}
		for id := first; id <= last; id++ {
			if _, dup := m[uint16(id)]; dup && !override {
				log("[Warning - Actions::registerEvent] Duplicate registered " + l.dup + ": " + strconv.Itoa(int(id)) +
					", in " + l.fromAttr + ": " + strconv.Itoa(int(first)) + " and " + l.toAttr + ": " + strconv.Itoa(int(last)) + "\n")
				continue
			}
			bindEvent(m, uint16(id), action.clone())
		}
	}
}

type actionEvent interface {
	core() *Event
	IsScripted() bool
	native() string
	canExecuteAction(p Player, to position.Position) enums.ReturnValue
	executeUse(p Player, item *world.Item, from, to position.PositionEx, extended bool, creatureID uint32, selectors ...AuditSelector) bool
	hasOwnErrorHandler() bool
}

type actionType int

const (
	actionAny actionType = iota
	actionUniqueID
	actionActionID
	actionItemID
	actionRuneID
)

func (a *Actions) getAction(item *world.Item, kind actionType) actionEvent {
	if uid := item.UniqueID(); uid != 0 && (kind == actionAny || kind == actionUniqueID) {
		if act := a.uniqueItemMap[uint16(uid)]; act != nil {
			return act
		}
	}
	if aid := item.ActionID(); aid != 0 && (kind == actionAny || kind == actionActionID) {
		if act := a.actionItemMap[uint16(aid)]; act != nil {
			return act
		}
	}
	if kind == actionAny || kind == actionItemID {
		if act := a.useItemMap[item.ID]; act != nil {
			return act
		}
	}
	if kind == actionAny || kind == actionRuneID {
		if a.spells != nil {
			if rune := a.spells.GetRuneSpell(uint32(item.ID)); rune != nil {
				return rune
			}
		}
	}
	return nil
}

var useOrder = [...]actionType{actionUniqueID, actionActionID, actionItemID, actionRuneID}

func actionAuditSelector(kind actionType, item *world.Item) AuditSelector {
	switch kind {
	case actionUniqueID:
		return AuditSelector{Kind: "uniqueid", ID: int32(uint16(item.UniqueID()))}
	case actionActionID:
		return AuditSelector{Kind: "actionid", ID: int32(uint16(item.ActionID()))}
	case actionItemID:
		return AuditSelector{Kind: "itemid", ID: int32(item.ID)}
	case actionRuneID:
		return AuditSelector{Kind: "runeid", ID: int32(item.ID)}
	default:
		return AuditSelector{Kind: "default"}
	}
}

func (a *Actions) canUseItem(p Player, pos position.Position, item *world.Item) enums.ReturnValue {
	for _, kind := range useOrder {
		if act := a.getAction(item, kind); act != nil {
			return act.canExecuteAction(p, pos)
		}
	}
	if a.defaultAction != nil {
		return a.defaultAction.canExecuteAction(p, pos)
	}
	return enums.RET_NOERROR
}

func (a *Actions) useItem(p Player, item *world.Item, pos position.PositionEx, creatureID uint32) bool {
	try := func(act actionEvent, selector AuditSelector) bool {
		switch {
		case act.IsScripted():
			return act.executeUse(p, item, pos, pos, false, creatureID, selector)
		case act.native() != "":
			return auditNative(act.core(), selector, pos.Position, func() bool {
				return a.runNative(act.native(), p, item)
			})
		}
		return false
	}
	for _, kind := range useOrder {
		if act := a.getAction(item, kind); act != nil && try(act, actionAuditSelector(kind, item)) {
			return true
		}
	}
	return a.defaultAction != nil && try(a.defaultAction, AuditSelector{Kind: "default"})
}

func (a *Actions) useItemEx(p Player, item *world.Item, from, to position.PositionEx, isHotkey bool, creatureID uint32) enums.ReturnValue {
	try := func(act actionEvent, selector AuditSelector) (enums.ReturnValue, bool) {
		if ret := act.canExecuteAction(p, to.Position); ret != enums.RET_NOERROR {
			return ret, true
		}
		if act.executeUse(p, item, from, to, isHotkey, creatureID, selector) || act.hasOwnErrorHandler() {
			return enums.RET_NOERROR, true
		}
		return 0, false
	}
	for _, kind := range useOrder {
		if act := a.getAction(item, kind); act != nil {
			if ret, done := try(act, actionAuditSelector(kind, item)); done {
				return ret
			}
		}
	}
	if a.defaultAction != nil {
		if ret, done := try(a.defaultAction, AuditSelector{Kind: "default"}); done {
			return ret
		}
	}
	return enums.RET_CANNOTUSETHISOBJECT
}

func (a *Actions) runNative(name string, p Player, item *world.Item) bool {
	host := a.deps.WorldItems
	switch name {
	case "increaseitemid", "decreaseitemid":
		if p == nil || item == nil {
			return false
		}
		id := item.ID + 1
		if name == "decreaseitemid" {
			id = item.ID - 1
		}
		if transformed := host.TransformItem(item, id, -1); transformed != nil {
			host.StartDecay(transformed)
		}
		return true
	}
	a.deps.log("[Error - Actions::internalUseItem] " + luavm.NotImplementedText(name) + "\n")
	return false
}

func (a *Action) native() string           { return a.function }
func (a *Action) hasOwnErrorHandler() bool { return false }

func (a *Action) canExecuteAction(p Player, to position.Position) enums.ReturnValue {
	if !a.allowFarUse {
		return a.deps.WorldItems.CanUse(p.ID(), to)
	}
	return a.deps.WorldItems.CanUseFar(p.ID(), to, a.checkLineOfSight)
}

func (a *Action) executeUse(p Player, item *world.Item, from, to position.PositionEx, extended bool, _ uint32, selectors ...AuditSelector) bool {
	if !a.IsScripted() {
		return false
	}
	var ex thing
	if exItem, exCreature := a.deps.Map.InternalGetThing(p.ID(), to.Position, int32(to.StackPos)); exItem != nil || exCreature != nil {
		if exItem != item || !extended {
			if exItem != nil {
				ex = itemThing(exItem)
			} else {
				ex = creatureThing(exCreature)
			}
		}
	}
	toPos := position.PositionEx{}
	if ex.valid() {
		toPos = to
	}
	return a.execEvent("Action::executeUse:", p.Position(),
		func(env *scriptEnv) string {
			return "local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n" +
				streamThing("item", itemThing(item), env, env.addThing(itemThing(item))) +
				streamPosition("fromPosition", from.Position, int(from.StackPos)) +
				streamThing("itemEx", ex, env, env.addThing(ex)) +
				streamPosition("toPosition", toPos.Position, int(toPos.StackPos))
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			L.Push(pushThing(L, itemThing(item), env, env.addThing(itemThing(item))))
			L.Push(pushPosition(L, from.Position, int64(from.StackPos)))
			L.Push(pushThing(L, ex, env, env.addThing(ex)))
			L.Push(pushPosition(L, toPos.Position, int64(toPos.StackPos)))
			return 5
		}, selectors...)
}
