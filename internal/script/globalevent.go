// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"sort"
	"strconv"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// GlobalEventType identifies the schedule or server lifecycle event for a global script.
type GlobalEventType int

const (
	GlobalEventNone GlobalEventType = iota
	GlobalEventTimer
	GlobalEventStartup
	GlobalEventShutdown
	GlobalEventGlobalSave
	GlobalEventRecord
)

// GlobalEvent binds a named global script to a schedule or server event.
type GlobalEvent struct {
	Event
	name      string
	eventType GlobalEventType
	interval  int32 // Milliseconds for think events. Packed local hour, minute, and second for timers.
	// Last execution time in Unix milliseconds, initialized when the event is loaded.
	last int64
}

func newGlobalEvent(d *Deps, iface *luavm.Interface) *GlobalEvent {
	return &GlobalEvent{Event: newEvent(d, iface), last: d.nowMS()}
}

// Name returns the global event registration name.
func (g *GlobalEvent) Name() string { return g.name }

// Type returns the schedule or lifecycle type of the global event.
func (g *GlobalEvent) Type() GlobalEventType { return g.eventType }

// Interval returns the think interval in milliseconds or the packed local time of a timer.
func (g *GlobalEvent) Interval() int32 { return g.interval }

func (g *GlobalEvent) scriptEventName() string {
	switch g.eventType {
	case GlobalEventStartup:
		return "onStartup"
	case GlobalEventShutdown:
		return "onShutdown"
	case GlobalEventGlobalSave:
		return "onGlobalSave"
	case GlobalEventRecord:
		return "onRecord"
	case GlobalEventTimer:
		return "onTime"
	}
	return "onThink"
}

func (g *GlobalEvent) scriptEventParams() string {
	switch g.eventType {
	case GlobalEventRecord:
		return "current, old, cid"
	case GlobalEventNone:
		return "interval"
	case GlobalEventTimer:
		return "time"
	}
	return ""
}

func (g *GlobalEvent) loadFunction(string) bool { return false }

func (g *GlobalEvent) configureEvent(p *tools.XMLNode) bool {
	name, ok := p.ReadString("name")
	if !ok {
		g.logf("[Error - GlobalEvent::configureEvent] No name for a globalevent.\n")
		return false
	}
	g.name = name
	g.eventType = GlobalEventNone

	if v, ok := p.ReadString("type"); ok {
		switch tools.AsLowerCaseString(v) {
		case "startup", "start", "load":
			g.eventType = GlobalEventStartup
		case "shutdown", "quit", "exit":
			g.eventType = GlobalEventShutdown
		case "globalsave", "global":
			g.eventType = GlobalEventGlobalSave
		case "record", "playersrecord":
			g.eventType = GlobalEventRecord
		default:
			g.logf("[Error - GlobalEvent::configureEvent] No valid type \"" + v + "\" for globalevent with name " + g.name + "\n")
			return false
		}
		return true
	}

	tm, ok := p.ReadString("time")
	if !ok {
		tm, ok = p.ReadString("at")
	}
	if ok {
		params := tools.VectorAtoi(tools.ExplodeString(tm, ":"))
		if params[0] > 23 || params[0] < 0 {
			g.logf("[Error - GlobalEvent::configureEvent] No valid hour \"" + tm + "\" for globalevent with name " + g.name + "\n")
			return false
		}
		g.interval |= params[0] << 16
		if len(params) > 1 {
			if params[1] > 59 || params[1] < 0 {
				g.logf("[Error - GlobalEvent::configureEvent] No valid minute \"" + tm + "\" for globalevent with name " + g.name + "\n")
				return false
			}
			g.interval |= params[1] << 8
			if len(params) > 2 {
				if params[2] > 59 || params[2] < 0 {
					g.logf("[Error - GlobalEvent::configureEvent] No valid second \"" + tm + "\" for globalevent with name " + g.name + "\n")
					return false
				}
				g.interval |= params[2]
			}
		}
		g.eventType = GlobalEventTimer
		return true
	}

	if v, ok := p.ReadInteger("interval"); ok {
		g.interval = max(int32(dispatch.MinTicks.Milliseconds()), v)
		return true
	}
	g.logf("[Error - GlobalEvent::configureEvent] No interval for globalevent with name " + g.name + "\n")
	return false
}

// GlobalEvents stores server-wide script registrations and their Lua interface.
type GlobalEvents struct {
	baseEvents
	iface *luavm.Interface

	thinkMap, serverMap, timerMap map[string]*GlobalEvent
	lastTimerTick                 time.Time
}

// NewGlobalEvents creates a registry for global events.
func NewGlobalEvents(d *Deps) *GlobalEvents {
	g := &GlobalEvents{baseEvents: baseEvents{deps: d}}
	g.iface = d.newInterface("GlobalEvent Interface")
	g.iface.InitState()
	g.initMaps()
	return g
}

func (g *GlobalEvents) initMaps() {
	g.thinkMap, g.serverMap, g.timerMap = map[string]*GlobalEvent{}, map[string]*GlobalEvent{}, map[string]*GlobalEvent{}
}

// LoadFromXml loads global events from the datapack.
func (g *GlobalEvents) LoadFromXml() bool { return g.loadFromXml(g) }

// Reload replaces the global event registrations from the datapack.
func (g *GlobalEvents) Reload() bool { return g.reload(g) }

// ParseEventNode registers a global event from its XML definition.
func (g *GlobalEvents) ParseEventNode(p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNode(g, p, scriptsPath, override)
}

// Interface returns the Lua interface that owns the global events.
func (g *GlobalEvents) Interface() *luavm.Interface { return g.iface }

// Close clears the global event registrations and closes their Lua state.
func (g *GlobalEvents) Close() {
	g.thinkMap, g.serverMap, g.timerMap = nil, nil, nil
	if g.iface != nil && g.iface.State() != nil {
		g.iface.Close()
	}
}

// Counts returns the number of think, server and timer events, in that order.
func (g *GlobalEvents) Counts() (think, server, timer int) {
	return len(g.thinkMap), len(g.serverMap), len(g.timerMap)
}

// Names lists registrations in the requested think, server or timer group.
func (g *GlobalEvents) Names(which string) []string {
	m := map[string]map[string]*GlobalEvent{"think": g.thinkMap, "server": g.serverMap, "timer": g.timerMap}[which]
	return namesOf(m)
}

func (g *GlobalEvents) scriptBaseName() string { return "globalevents" }

func (g *GlobalEvents) clear() {
	g.initMaps()
	g.iface.ReInitState()
}

func (g *GlobalEvents) getInterface() *luavm.Interface { return g.iface }

func (g *GlobalEvents) getEvent(nodeName string) event {
	if tools.AsLowerCaseString(nodeName) == "globalevent" {
		return newGlobalEvent(g.deps, g.iface)
	}
	return nil
}

func (g *GlobalEvents) registerEvent(ev event, _ *tools.XMLNode, override bool) bool {
	ge, ok := ev.(*GlobalEvent)
	if !ok {
		return false
	}
	m := g.thinkMap
	if ge.eventType == GlobalEventTimer {
		m = g.timerMap
	} else if ge.eventType != GlobalEventNone {
		m = g.serverMap
	}
	if _, dup := m[ge.name]; !dup || override {
		bindEvent(m, ge.name, ge)
		return true
	}
	g.deps.log("[Warning - GlobalEvents::configureEvent] Duplicate registered globalevent with name: " + ge.name + "\n")
	return false
}

// Match std::map's byte order when dispatching by name.
func namesOf(m map[string]*GlobalEvent) []string {
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (g *GlobalEvents) execute(t GlobalEventType) {
	for _, n := range namesOf(g.serverMap) {
		if ev := g.serverMap[n]; ev.eventType == t {
			ev.executeEvent()
		}
	}
}

// Update the last execution time before invoking the think callback.
func (g *GlobalEvents) think(now int64) {
	for _, n := range namesOf(g.thinkMap) {
		ev := g.thinkMap[n]
		if ev.last+int64(ev.interval) > now {
			continue
		}
		ev.last = now
		if !ev.executeEvent() {
			g.deps.log("[Error - GlobalEvents::think] Couldn't execute event: " + ev.name + "\n")
		}
	}
}

func (g *GlobalEvents) timer(now time.Time) {
	year, month, day := now.Date()
	// Compare civil seconds without timezone transitions so a skipped hour
	// remains due and a repeated hour is processed only once.
	now = time.Date(year, month, day, now.Hour(), now.Minute(), now.Second(), 0, time.UTC)
	last := g.lastTimerTick
	if last.IsZero() {
		last = now.Add(-time.Second)
	}
	if !now.After(last) {
		return
	}
	g.lastTimerTick = now
	for _, n := range namesOf(g.timerMap) {
		ev := g.timerMap[n]
		if ev == nil {
			continue
		}
		tmp := ev.interval
		h, m, s := int(tmp>>16), int((tmp>>8)&0xFF), int(tmp&0xFF)
		due := time.Date(year, month, day, h, m, s, 0, time.UTC)
		if due.After(now) {
			due = due.AddDate(0, 0, -1)
		}
		if !due.After(last) {
			continue
		}
		if !ev.executeEvent() {
			g.deps.log("[Error - GlobalEvents::timer] Couldn't execute event: " + ev.name + "\n")
		}
	}
}

func (g *GlobalEvent) executeEvent() bool {
	return g.execEvent("GlobalEvent::executeEvent", position.Position{},
		func(*scriptEnv) string {
			switch g.eventType {
			case GlobalEventNone:
				return "local interval = " + strconv.FormatInt(int64(g.interval), 10) + "\n"
			case GlobalEventTimer:
				return "local time = " + strconv.FormatInt(int64(g.interval), 10) + "\n"
			}
			return ""
		},
		func(L *lua.LState, _ *scriptEnv) int {
			if g.eventType == GlobalEventNone || g.eventType == GlobalEventTimer {
				L.Push(lua.LNumber(g.interval))
				return 1
			}
			return 0
		})
}

// GlobalStartup runs the scripts registered for server startup.
func (h *Hooks) GlobalStartup() { h.m.GlobalEvents.execute(GlobalEventStartup) }

// GlobalShutdown runs the scripts registered for server shutdown.
func (h *Hooks) GlobalShutdown() { h.m.GlobalEvents.execute(GlobalEventShutdown) }

// GlobalSave runs the scripts registered for a global save.
func (h *Hooks) GlobalSave() { h.m.GlobalEvents.execute(GlobalEventGlobalSave) }

// GlobalThink runs the global interval events due at the given time.
func (h *Hooks) GlobalThink(now int64) {
	h.m.GlobalEvents.think(now)
}

// GlobalTimer runs the wall-clock global events due at the given local time.
func (h *Hooks) GlobalTimer(now time.Time) { h.m.GlobalEvents.timer(now) }

func (g *GlobalEvents) getEventMap(t GlobalEventType) []*GlobalEvent {
	var out []*GlobalEvent
	for _, n := range g.Names("server") {
		if ev := g.serverMap[n]; ev.eventType == t {
			out = append(out, ev)
		}
	}
	return out
}

func (g *GlobalEvents) record(current, old uint32, p Player) {
	for _, ev := range g.getEventMap(GlobalEventRecord) {
		ev.executeRecord(current, old, p)
	}
}

func (g *GlobalEvent) executeRecord(current, old uint32, p Player) bool {
	const global = "storeOnlineRecord"
	in := g.iface
	if L := in.State(); L != nil && g.deps.StoreOnlineRecord != nil {
		previous := L.GetGlobal(global)
		accepting := true
		defer func() {
			accepting = false
			if in.State() == L {
				L.SetGlobal(global, previous)
			}
		}()
		L.SetGlobal(global, L.NewFunction(func(L *lua.LState) int {
			if !accepting {
				return pushBool(L, false)
			}
			timestamp, fn := L.CheckInt64(1), L.CheckFunction(2)
			generation := in.StateGeneration()
			origin := g.deps.auditCurrent
			resources := g.resources
			resources.retain()
			accepted := g.deps.StoreOnlineRecord(persist.RecordWrite{Count: current, Timestamp: timestamp}, func() {
				defer resources.release()
				if in.StateGeneration() != generation || !in.ReserveEnv() {
					return
				}
				defer in.ReleaseEnv()
				in.Env().SetScriptID(g.scriptID, in)
				g.deps.envOf(in.Env()).resources = resources
				previous := g.deps.auditCurrent
				g.deps.auditCurrent = origin
				defer func() { g.deps.auditCurrent = previous }()
				L.Push(fn)
				if write := g.deps.LogOnlineRecord; write != nil {
					L.Push(L.NewFunction(func(L *lua.LState) int {
						write(L.CheckString(1))
						return 0
					}))
				} else {
					L.Push(L.GetGlobal("print"))
				}
				g.deps.callLua(in, 1, &g.audit)
			})
			if !accepted {
				resources.release()
			}
			return pushBool(L, accepted)
		}))
	}
	return g.execEvent("GlobalEvent::executeRecord", position.Position{},
		func(env *scriptEnv) string {
			return "local current = " + strconv.FormatUint(uint64(current), 10) + "\n" +
				"local old = " + strconv.FormatUint(uint64(old), 10) + "\n" +
				"local cid = " + strconv.FormatUint(uint64(env.addThing(creatureThing(p))), 10) + "\n"
		},
		func(L *lua.LState, env *scriptEnv) int {
			L.Push(lua.LNumber(current))
			L.Push(lua.LNumber(old))
			L.Push(lua.LNumber(env.addThing(creatureThing(p))))
			return 3
		})
}
