// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

type eventScript uint8

const (
	eventScriptFalse eventScript = iota
	eventScriptBuffer
	eventScriptTrue
)

// Event holds the Lua binding or metadata for a configured event.
type Event struct {
	deps       *Deps
	iface      *luavm.Interface
	scripted   eventScript
	scriptID   int32
	scriptData string
	audit      AuditRegistration
	resources  *eventResources
	buffer     *eventBuffer
}

func newEvent(d *Deps, iface *luavm.Interface) Event { return Event{deps: d, iface: iface} }

func (e *Event) core() *Event { return e }

// Interface returns the Lua interface associated with the event.
func (e *Event) Interface() *luavm.Interface { return e.iface }

// IsScripted reports whether the event runs Lua code.
func (e *Event) IsScripted() bool { return e.scripted != eventScriptFalse }

// ScriptID returns the event's reference in its Lua interface.
func (e *Event) ScriptID() int32 { return e.scriptID }

// ScriptData returns the script text or event binding data.
func (e *Event) ScriptData() string { return e.scriptData }

func (e *Event) logf(s string) { e.deps.Stack.Logf(s) }

func bindEvent[K comparable, T event](entries map[K]T, key K, next T) {
	next.core().resources.retain()
	if old, ok := entries[key]; ok {
		old.core().resources.release()
	}
	entries[key] = next
}

type event interface {
	core() *Event
	configureEvent(p *tools.XMLNode) bool
	scriptEventName() string
	scriptEventParams() string
	loadFunction(functionName string) bool
}

func (e *Event) loadBuffer(buffer string) bool {
	if e.iface == nil || e.scriptData != "" {
		e.logf("[Error - Event::loadScriptFile] m_interface == NULL, scriptData != \"\"\n")
		return false
	}
	e.scripted = eventScriptBuffer
	e.scriptData = buffer
	e.buffer = &eventBuffer{}
	return true
}

func loadScript(h event, script string, file bool) bool {
	return loadScriptWith(h, script, file, nil)
}

// Inline scripts without an event function are wrapped before loading.
func loadScriptWith(h event, script string, file bool, loadFile func(func(*luavm.Env)) bool) bool {
	e := h.core()
	if e.iface == nil || e.scriptID != 0 {
		e.logf("[Error - Event::loadScript] m_interface == NULL, scriptId = " + strconv.Itoa(int(e.scriptID)) + "\n")
		return false
	}

	name := h.scriptEventName()
	var setup func(*luavm.Env)
	if e.resources != nil {
		setup = func(env *luavm.Env) { e.deps.envOf(env).resources = e.resources }
	}
	var result bool
	if !file {
		buffer, function := script, "function "+name
		buffer = tools.TrimString(buffer)
		if !strings.Contains(buffer, function) {
			buffer = function + "(" + h.scriptEventParams() + ")\n" + buffer + "\nend"
		}
		result = e.iface.LoadBufferWith(buffer, setup)
	} else if loadFile == nil {
		result = e.iface.LoadFileWith(script, setup)
	} else {
		result = loadFile(setup)
	}
	if !result {
		e.logf("[Warning - Event::loadScript] Cannot load script (" + script + ")\n")
		e.logf(e.iface.LastError() + "\n")
		return false
	}

	id := e.iface.GetEvent(name)
	if id == -1 {
		e.logf("[Warning - Event::loadScript] Event " + name + " not found (" + script + ")\n")
		return false
	}
	e.scripted = eventScriptTrue
	e.scriptID = id
	if e.resources != nil {
		e.resources.cast = id
	}
	if file {
		e.audit.ScriptFile = script
	}
	return true
}

type eventSystem interface {
	scriptBaseName() string
	clear()
	registerEvent(ev event, p *tools.XMLNode, override bool) bool
	getEvent(nodeName string) event
	getInterface() *luavm.Interface
	eventStats() *EventStats
}

// EventStats counts the loading stages for an event registry.
type EventStats struct {
	Nodes, Configured, Loaded, Registered, Failed int
}

type baseEvents struct {
	deps     *Deps
	loaded   bool
	stats    EventStats
	lastGood map[string][]byte
}

func (b *baseEvents) eventStats() *EventStats { return &b.stats }

// Stats returns the event loader's counters.
func (b *baseEvents) Stats() EventStats { return b.stats }

// IsLoaded reports whether the event registry has been loaded.
func (b *baseEvents) IsLoaded() bool { return b.loaded }

func (b *baseEvents) loadFromXml(sys eventSystem) bool {
	if b.loaded {
		b.deps.Stack.Logf("[Error - BaseEvents::loadFromXml] " + sys.scriptBaseName() + " interface already loaded!\n")
		return false
	}
	b.loadLibrary(sys)
	doc, ok := b.readDoc(sys)
	return ok && b.loadDoc(sys, doc, nil)
}

func (b *baseEvents) readDoc(sys eventSystem) (*tools.XMLDoc, bool) {
	log := b.deps.Stack.Logf
	name := sys.scriptBaseName()
	xmlFile := b.deps.DataDir + name + "/" + name + ".xml"
	doc, err := b.deps.ReadXML.Read(xmlFile)
	if err != nil {
		log("[Warning - BaseEvents::loadFromXml] Cannot open " + name + ".xml file.\n")
		log(tools.LastXMLError(err) + "\n")
		return nil, false
	}
	if doc.Root.Name != name {
		log("[Error - BaseEvents::loadFromXml] Malformed " + name + ".xml file.\n")
		return nil, false
	}
	return doc, true
}

func (b *baseEvents) loadLibrary(sys eventSystem) {
	name := sys.scriptBaseName()
	if !sys.getInterface().LoadDirectory(b.deps.DataDir + name + "/lib/") {
		b.deps.Stack.Logf("[Warning - BaseEvents::loadFromXml] Cannot load " + name + "/lib/\n")
	}
}

func (b *baseEvents) loadDoc(sys eventSystem, doc *tools.XMLDoc, previous map[string][]byte) bool {
	name := sys.scriptBaseName()
	files := eventFiles{previous: previous, current: make(map[string][]byte)}
	xmlFile := b.deps.DataDir + name + "/" + name + ".xml"
	scriptsPath := b.deps.DataDir + name + "/scripts/"
	xmlIndex := 0
	for _, p := range doc.Root.Children {
		if p.Type == tools.ElementNode {
			xmlIndex++
		}
		parseEventNodeWithFiles(sys, p, scriptsPath, false, xmlFile, xmlIndex, &files)
	}
	b.lastGood = files.current
	b.loaded = true
	return true
}

func (b *baseEvents) reload(sys eventSystem) bool {
	doc, ok := b.readDoc(sys)
	if !ok {
		return false
	}
	b.loaded = false
	b.stats = EventStats{}
	sys.clear()
	b.loadLibrary(sys)
	return b.loadDoc(sys, doc, b.lastGood) && b.stats.Failed == 0
}

type eventFiles struct {
	previous, current map[string][]byte
}

func (f *eventFiles) load(ev event, path string) (loaded, failed bool) {
	core := ev.core()
	load := func(data []byte) bool {
		return loadScriptWith(ev, path, true, func(setup func(*luavm.Env)) bool {
			state, name := core.iface.State(), ev.scriptEventName()
			handler := state.GetGlobal(name)
			if core.iface.LoadChunkWith(path, data, setup) {
				return true
			}
			// A chunk that errors after defining the handler must not register it.
			state.SetGlobal(name, handler)
			return false
		})
	}
	data, err := luavm.ReadChunk(path)
	if err != nil {
		core.logf("[Error - LuaInterface::loadFile] " + err.Error() + "\n")
		core.logf("[Warning - Event::loadScript] Cannot load script (" + path + ")\n")
		core.logf(err.Error() + "\n")
	} else if load(data) {
		f.current[path] = data
		return true, false
	}

	data, ok := f.previous[path]
	if !ok {
		return false, true
	}
	if _, saved := f.current[path]; !saved {
		f.current[path] = data
	}
	core.scriptID = 0
	if core.resources != nil {
		core.resources.release()
		core.resources = core.deps.runtime().newEventResources(core.iface)
	}
	if !load(data) {
		return false, true
	}
	core.logf("[Warning - BaseEvents::reload] Keeping previous version of " + path + "\n")
	return true, true
}

// parseEventNode reports whether the script loaded, even if it was not registered.
func parseEventNode(sys eventSystem, p *tools.XMLNode, scriptsPath string, override bool) bool {
	return parseEventNodeAt(sys, p, scriptsPath, override, "", 0)
}

func parseEventNodeAt(sys eventSystem, p *tools.XMLNode, scriptsPath string, override bool, xmlFile string, xmlIndex int) bool {
	return parseEventNodeWithFiles(sys, p, scriptsPath, override, xmlFile, xmlIndex, nil)
}

func parseEventNodeWithFiles(sys eventSystem, p *tools.XMLNode, scriptsPath string, override bool, xmlFile string, xmlIndex int, files *eventFiles) bool {
	ev := sys.getEvent(p.Name)
	if ev == nil {
		return false
	}
	st := sys.eventStats()
	st.Nodes++
	core := ev.core()
	if !ev.configureEvent(p) {
		core.logf("[Warning - BaseEvents::loadFromXml] Cannot configure an event\n")
		return false
	}
	st.Configured++

	defer func() { core.resources.release() }()
	failed := false
	load := func(source string, file bool) bool {
		if core.iface != nil {
			core.resources = core.deps.runtime().newEventResources(core.iface)
		}
		if file && files != nil {
			var loaded bool
			loaded, failed = files.load(ev, source)
			return loaded
		}
		return loadScript(ev, source, file)
	}
	success := false
	var strValue string
	if s, ok := p.ReadString("event"); ok {
		strValue = s
		switch tools.AsLowerCaseString(strValue) {
		case "script":
			v, file := p.ReadString("value")
			if !file {
				tools.ParseContentString(p.Children, &strValue)
			} else {
				strValue = scriptsPath + v
			}
			success = load(strValue, file)
		case "buffer":
			if v, ok := p.ReadString("value"); ok {
				strValue = v
			} else {
				tools.ParseContentString(p.Children, &strValue)
			}
			success = core.loadBuffer(strValue)
		case "function":
			if v, ok := p.ReadString("value"); ok {
				strValue = v
				success = ev.loadFunction(strValue)
			}
		}
	} else if s, ok := p.ReadString("script"); ok {
		strValue = s
		file := tools.AsLowerCaseString(strValue) != "cdata"
		if !file {
			tools.ParseContentString(p.Children, &strValue)
		} else {
			strValue = scriptsPath + strValue
		}
		success = load(strValue, file)
	} else if s, ok := p.ReadString("buffer"); ok {
		strValue = s
		if tools.AsLowerCaseString(strValue) == "cdata" {
			tools.ParseContentString(p.Children, &strValue)
		}
		success = core.loadBuffer(strValue)
	} else if s, ok := p.ReadString("function"); ok {
		strValue = s
		success = ev.loadFunction(strValue)
	} else if tools.ParseContentString(p.Children, &strValue) {
		success = core.loadBuffer(strValue)
	}

	if !override {
		if v, ok := p.ReadString("override"); ok && tools.BooleanString(v) {
			override = true
		}
	}
	if failed || !success {
		st.Failed++
	}
	if success {
		st.Loaded++
		core.audit.Mechanism = sys.scriptBaseName()
		core.audit.XMLFile, core.audit.XMLLine, core.audit.XMLIndex = xmlFile, p.Line, xmlIndex
		core.audit.Callback = ev.scriptEventName()
		core.audit.Selector = auditSelectorFor(ev)
		switch core.scripted {
		case eventScriptTrue:
			core.audit.Mode = AuditScript
		case eventScriptBuffer:
			core.audit.Mode = AuditBuffer
		default:
			core.audit.Mode = AuditNative
			core.audit.Callback = strValue
		}
		if sys.registerEvent(ev, p, override) {
			st.Registered++
		}
	}
	return success
}

// CallBack holds a named Lua function registered for later invocation.
type CallBack struct {
	scriptID     int32
	iface        *luavm.Interface
	loaded       bool
	callbackName string

	// Log is the fallback when no Lua interface is available. Nil uses stderr.
	Log func(string)
}

// LoadCallBack resolves a named Lua function and stores its reference.
func (c *CallBack) LoadCallBack(iface *luavm.Interface, name string) bool {
	if iface == nil {
		msg := "Failure: [CallBack::loadCallBack] m_interface == NULL\n"
		if c.Log != nil {
			c.Log(msg)
		} else {
			_, _ = io.WriteString(os.Stderr, msg)
		}
		return false
	}
	c.iface = iface
	id := iface.GetCallback(name)
	if id == -1 {
		iface.Stack().Logf("Warning: [CallBack::loadCallBack] Event " + name + " not found.\n")
		return false
	}
	c.callbackName = name
	c.scriptID = id
	c.loaded = true
	return true
}

// Loaded reports whether the callback has a Lua function reference.
func (c *CallBack) Loaded() bool { return c.loaded }

// ScriptID returns the callback's reference in its Lua interface.
func (c *CallBack) ScriptID() int32 { return c.scriptID }

// Name returns the registered Lua callback name.
func (c *CallBack) Name() string { return c.callbackName }

// Interface returns the Lua interface that owns the callback.
func (c *CallBack) Interface() *luavm.Interface { return c.iface }
