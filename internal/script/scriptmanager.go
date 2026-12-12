// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"sort"
	"strconv"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

// ModBlock records metadata and enabled status for a mod.
type ModBlock struct {
	Name, Description, Author, Version, Contact, File string
	Enabled                                           bool
}

// LibBlock stores the mod filename and the Lua source for its lib or config block.
type LibBlock struct {
	First, Second string
}

// ModHandlers supplies the host callbacks for interpreting mod XML nodes.
type ModHandlers struct {
	Quest    func(p *tools.XMLNode, modsLoaded bool)
	Outfit   func(p *tools.XMLNode)
	Vocation func(p *tools.XMLNode)
	Group    func(p *tools.XMLNode)
	Raid     func(p *tools.XMLNode, modsLoaded bool)
	Spawn    func(p *tools.XMLNode, modsLoaded bool)
	Channel  func(p *tools.XMLNode)
	Monster  func(file, name string)
	Item     func(p *tools.XMLNode, id int32)
}

// ModStats records the outcome of loading mod files and their event registrations.
type ModStats struct {
	Files, Loaded, Failed, Disabled int
	Events                          map[string]int
	Libs                            int
	Handled                         map[string]int
	Unhandled                       map[string]int
}

// ScriptManager owns the Lua runtime and the individual script systems.
type ScriptManager struct {
	deps *Deps

	Weapons        *Weapons
	Spells         *Spells
	Actions        *Actions
	TalkActions    *TalkActions
	MoveEvents     *MoveEvents
	CreatureEvents *CreatureEvents
	GlobalEvents   *GlobalEvents
	npc            npcRuntime
	raidVM         *luavm.Interface
	raidFiles      map[string]int32
	raidBuffers    map[*datapack.Raid]map[int]*eventBuffer
	managerVM      *luavm.Interface

	Handlers ModHandlers

	modsLoaded bool
	libMap     map[string]LibBlock
	modMap     map[string]ModBlock
	stats      ModStats
}

// NewScriptManager constructs a Lua runtime and initializes its script systems.
func NewScriptManager(d *Deps) *ScriptManager {
	m := NewScriptRuntime(d)
	m.InitScriptSystems()
	return m
}

// NewScriptRuntime creates the shared Lua runtime and connects its host dependencies.
func NewScriptRuntime(d *Deps) *ScriptManager {
	if d.Host != nil {
		d.EntityLookup = d.Host
		d.Combat = d.Host
	}
	if d.Binder == nil {
		d.Binder = NewBinder(BinderOptions{Stack: d.Stack})
	}
	if d.ModsDir == "" {
		d.ModsDir = "mods/"
	}
	if d.cfg() != nil {
		_ = d.Binder.Set("", "getConfigValue", getConfigValue(d))
	}
	d.installEnvHook()
	m := &ScriptManager{deps: d, libMap: map[string]LibBlock{}, modMap: map[string]ModBlock{}}
	m.registerEnvironmentAPI()
	registerCombatAPI(d)
	_ = d.Binder.Set("", "getStorage", d.getStorage)
	_ = d.Binder.Set("", "doSetStorage", d.setStorage)
	if d.EntityLookup != nil {
		d.Binder.registerCompat = registerLuaAPI(d, m).registerMultiRev
	} else {
		d.Binder.registerCompat = (&luaAPI{d: d, m: m}).registerMultiRev
	}
	m.resetStats()
	return m
}

// InitScriptSystems initializes the event registries if they have yet to be created.
func (m *ScriptManager) InitScriptSystems() {
	if m.Weapons != nil {
		return
	}
	d := m.deps
	m.Weapons = NewWeapons(d)
	m.Spells = NewSpells(d)
	m.Actions = NewActions(d)
	m.Actions.spells = m.Spells
	m.TalkActions = NewTalkActions(d)
	m.MoveEvents = NewMoveEvents(d)
	m.CreatureEvents = NewCreatureEvents(d)
	m.GlobalEvents = NewGlobalEvents(d)
}

// CloseCreatureAndGlobalEvents closes the Lua interfaces for creature and global events.
func (m *ScriptManager) CloseCreatureAndGlobalEvents() {
	if m.CreatureEvents != nil {
		m.CreatureEvents.Close()
	}
	if m.GlobalEvents != nil {
		m.GlobalEvents.Close()
	}
	m.dumpLuaProfile()
}

// DiscardCombatRegistry discards the Lua combat objects, areas, and conditions registered in the runtime.
func (m *ScriptManager) DiscardCombatRegistry() {
	if rt := m.deps.rt; rt != nil {
		rt.combats, rt.areas, rt.conditions = nil, nil, nil
	}
}

func (m *ScriptManager) resetStats() {
	m.stats = ModStats{Events: map[string]int{}, Handled: map[string]int{}, Unhandled: map[string]int{}}
}

// LoadSystem follows the original system order and stops at the first load error.
func (m *ScriptManager) LoadSystem() bool {
	log := m.deps.log
	if !m.Weapons.LoadFromXml() {
		log("> ERROR: Unable to load Weapons!\n")
		return false
	}
	m.Weapons.LoadDefaults()
	if !m.Spells.LoadFromXml() {
		log("> ERROR: Unable to load Spells!\n")
		return false
	}
	if !m.Actions.LoadFromXml() {
		log("> ERROR: Unable to load Actions!\n")
		return false
	}
	if !m.TalkActions.LoadFromXml() {
		log("> ERROR: Unable to load TalkActions!\n")
		return false
	}
	if !m.MoveEvents.LoadFromXml() {
		log("> ERROR: Unable to load MoveEvents!\n")
		return false
	}
	if !m.CreatureEvents.LoadFromXml() {
		log("> ERROR: Unable to load CreatureEvents!\n")
		return false
	}
	if !m.GlobalEvents.LoadFromXml() {
		log("> ERROR: Unable to load GlobalEvents!\n")
		return false
	}
	return true
}

// LoadMods loads mod XML files and registers their contents with the script systems.
func (m *ScriptManager) LoadMods() bool {
	log := m.deps.log
	files, err := modFiles(m.deps.ModsDir)
	if err != nil {
		log("[Error - ScriptManager::loadMods] Couldn't locate main directory\n")
		return false
	}

	m.resetStats()
	disabled := 0
	for _, s := range files {
		log("> Loading " + s + "...")
		enabled := false
		if m.loadModFromXml(s, &enabled) {
			log(" done")
			m.stats.Loaded++
			if !enabled {
				disabled++
				log(", but disabled")
			}
			log(".")
		} else {
			m.stats.Failed++
			log(" failed!")
		}
		log("\n")
	}
	m.stats.Files, m.stats.Disabled = len(files), disabled

	msg := "> " + strconv.Itoa(m.stats.Loaded) + " mods were loaded"
	if disabled != 0 {
		msg += " (" + strconv.Itoa(disabled) + " disabled)"
	}
	if m.stats.Failed != 0 {
		msg += " (" + strconv.Itoa(m.stats.Failed) + " failed)"
	}
	log(msg + ".\n")
	m.modsLoaded = true
	return true
}

// ClearMods clears the metadata and library registrations for loaded mods.
func (m *ScriptManager) ClearMods() {
	m.modMap = map[string]ModBlock{}
	m.libMap = map[string]LibBlock{}
}

// ReloadMods reloads mod definitions and removes script objects no longer in use.
func (m *ScriptManager) ReloadMods() bool {
	rt := m.deps.runtime()
	rt.sweepBatches++
	defer func() {
		rt.sweepBatches--
		rt.requestSweep(m.deps.Stack)
	}()
	m.ClearMods()
	return m.LoadMods()
}

// Mods returns the loaded mod metadata sorted by registration key.
func (m *ScriptManager) Mods() []ModBlock {
	keys := make([]string, 0, len(m.modMap))
	for k := range m.modMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ModBlock, 0, len(keys))
	for _, k := range keys {
		out = append(out, m.modMap[k])
	}
	return out
}

// Libs returns a copy of the registered mod library map.
func (m *ScriptManager) Libs() map[string]LibBlock {
	out := make(map[string]LibBlock, len(m.libMap))
	for k, v := range m.libMap {
		out[k] = v
	}
	return out
}

// ModStats returns the statistics from the last mod load.
func (m *ScriptManager) ModStats() ModStats { return m.stats }

func (m *ScriptManager) loadModFromXml(file string, enabled *bool) bool {
	log := m.deps.log
	*enabled = false
	modPath := m.deps.ModsDir + file

	doc, err := m.deps.ReadXML.Read(modPath)
	if err != nil {
		log("[Error - ScriptManager::loadFromXml] Cannot load mod " + modPath + "\n")
		log(tools.LastXMLError(err) + "\n")
		return false
	}
	root := doc.Root
	if root.Name != "mod" {
		log("[Error - ScriptManager::loadFromXml] Malformed mod " + modPath + "\n")
		log("\n")
		return false
	}

	var strValue string
	name, ok := root.ReadString("name")
	if !ok {
		log("[Warning - ScriptManager::loadFromXml] Empty name in mod " + modPath + "\n")
		return false
	}
	strValue = name

	mod := ModBlock{}
	if v, ok := root.ReadString("enabled"); ok {
		strValue = v
		if tools.BooleanString(v) {
			mod.Enabled = true
		}
	}
	mod.File = file
	mod.Name = strValue
	if v, ok := root.ReadString("author"); ok {
		strValue, mod.Author = v, v
	}
	if v, ok := root.ReadString("version"); ok {
		strValue, mod.Version = v, v
	}
	if v, ok := root.ReadString("contact"); ok {
		strValue, mod.Contact = v, v
	}

	if mod.Enabled {
		scriptsPath := m.deps.ModsDir + "scripts/"
		h := &m.Handlers
		xmlIndex := 0
		for _, p := range root.Children {
			if p.Type == tools.ElementNode {
				xmlIndex++
			}
			switch p.Name {
			case "quest":
				m.handled("quest", h.Quest != nil, func() { h.Quest(p, m.modsLoaded) })
			case "outfit":
				m.handled("outfit", h.Outfit != nil, func() { h.Outfit(p) })
			case "vocation":
				m.handled("vocation", h.Vocation != nil, func() { h.Vocation(p) })
			case "group":
				m.handled("group", h.Group != nil, func() { h.Group(p) })
			case "raid":
				m.handled("raid", h.Raid != nil, func() { h.Raid(p, m.modsLoaded) })
			case "spawn":
				m.handled("spawn", h.Spawn != nil, func() { h.Spawn(p, m.modsLoaded) })
			case "channel":
				m.handled("channel", h.Channel != nil, func() { h.Channel(p) })
			case "monster":
				if f, ok := p.ReadString("file"); ok {
					if n, ok := p.ReadString("name"); ok {
						m.handled("monster", h.Monster != nil, func() { h.Monster(m.deps.ModsDir+"monster/"+f, n) })
					}
				}
			case "item":
				if id, ok := p.ReadInteger("id"); ok {
					m.handled("item", h.Item != nil, func() { h.Item(p, id) })
				}
			}

			if p.Name == "description" || p.Name == "info" {
				if tools.ParseContentString(p.Children, &strValue) {
					strValue, _ = tools.ReplaceString(strValue, "\t", "")
					mod.Description = strValue
				}
			} else if p.Name == "lib" || p.Name == "config" {
				libName, ok := p.ReadString("name")
				if !ok {
					log("[Warning - ScriptManager::loadFromXml] Lib without name in mod " + strValue + "\n")
					continue
				}
				strValue = tools.AsLowerCaseString(libName)
				key := strValue
				var strLib string
				if tools.ParseContentString(p.Children, &strLib) {
					if old, dup := m.libMap[key]; !dup {
						m.libMap[key] = LibBlock{First: file, Second: strLib}
						m.stats.Libs++
					} else {
						log("[Warning - ScriptManager::loadFromXml] Duplicated lib in mod " + key + ", previously declared in " + old.First + "\n")
					}
				}
			} else {
				m.parseModEvent(p, scriptsPath, modPath, xmlIndex)
			}
		}
	}

	*enabled = mod.Enabled
	m.modMap[mod.Name] = mod
	return true
}

func (m *ScriptManager) handled(kind string, ok bool, call func()) {
	if ok {
		call()
		m.stats.Handled[kind]++
		return
	}
	m.stats.Unhandled[kind]++
}

func (m *ScriptManager) parseModEvent(p *tools.XMLNode, scriptsPath, xmlFile string, xmlIndex int) bool {
	chain := [...]eventSystem{m.Actions, m.TalkActions, m.MoveEvents, m.CreatureEvents, m.GlobalEvents, m.Spells, m.Weapons}
	for _, sys := range chain {
		if parseEventNodeAt(sys, p, scriptsPath, m.modsLoaded, xmlFile, xmlIndex) {
			m.stats.Events[sys.scriptBaseName()]++
			return true
		}
	}
	return false
}
