// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"path/filepath"

	"github.com/bitebait/otz/internal/tools"
)

// RaidMinTicks is the minimum event delay in milliseconds.
const RaidMinTicks = 100

// RaidRefType identifies whether a raid uses no reference, a single reference, or a block reference.
type RaidRefType uint8

const (
	RaidRefNone RaidRefType = iota
	RaidRefSingle
	RaidRefBlock
)

// RaidItemNames resolves the item names used in item-spawn events.
type RaidItemNames interface {
	IDByName(name string) int32
}

// RaidOptions supplies the XML loader, prior definitions, item lookup, and script configuration hook.
type RaidOptions struct {
	ReadXML XMLLoader
	Items   RaidItemNames

	Prior *Raids

	ConfigureScript func(RaidScriptSource) (ok bool, warnings []Warning)
}

// RaidScriptSource identifies a raid script body or file and the directories available to it.
type RaidScriptSource struct {
	XMLFile, NodeName  string
	File, Buffer       string
	HasFile            bool
	LibDir, ScriptsDir string
}

// Raid represents a named event schedule and its repetition settings.
type Raid struct {
	name     string
	file     string
	interval uint32
	margin   uint64
	refType  RaidRefType
	ref      bool
	enabled  bool
	events   []RaidEvent
}

// Name returns the name used to identify the raid.
func (r *Raid) Name() string { return r.name }

// File returns the XML file containing the raid's events.
func (r *Raid) File() string { return r.file }

// Interval converts XML minutes to seconds.
func (r *Raid) Interval() uint32 { return r.interval }

// Margin converts XML minutes to milliseconds.
func (r *Raid) Margin() uint64 { return r.margin }

// RefType returns the reference mode selected for the raid definition.
func (r *Raid) RefType() RaidRefType { return r.refType }

// UsesRef reports whether the raid selected a reference mode.
func (r *Raid) UsesRef() bool { return r.refType != RaidRefNone }

// Ref returns the default reference flag inherited by the raid's events.
func (r *Raid) Ref() bool { return r.ref }

// Enabled reports whether the raid is eligible to run.
func (r *Raid) Enabled() bool { return r.enabled }

// Events returns a copy of the configured event sequence.
func (r *Raid) Events() []RaidEvent { return append([]RaidEvent(nil), r.events...) }

// Raids holds raid definitions and the script paths they share.
type Raids struct {
	list    []*Raid
	libDir  string
	libLua  []string
	scripts string
}

// Len counts the registered raids.
func (rs *Raids) Len() int { return len(rs.list) }

// At returns the entry at the zero-based index and panics if it is out of range.
func (rs *Raids) At(i int) *Raid { return rs.list[i] }

// All returns a copy of the raid definitions in registry order.
func (rs *Raids) All() []*Raid {
	if rs == nil {
		return nil
	}
	return append([]*Raid(nil), rs.list...)
}

// WithRaid returns a new list and the entries displaced when replacement is requested.
func (rs *Raids) WithRaid(raid *Raid, replace bool) (*Raids, []*Raid) {
	if raid == nil {
		return rs, nil
	}
	out := &Raids{}
	var removed []*Raid
	if rs != nil {
		*out = *rs
		out.list = nil
		for _, old := range rs.list {
			if replace && old.name == raid.name {
				removed = append(removed, old)
			} else {
				out.list = append(out.list, old)
			}
		}
	}
	out.list = append(out.list, raid)
	return out, removed
}

// ByName returns the first case-insensitive name match, or nil if none matches.
func (rs *Raids) ByName(name string) *Raid {
	for _, r := range rs.list {
		if raidEqualFold(r.name, name) {
			return r
		}
	}
	return nil
}

// ScriptLibFiles returns a copy of the Lua library paths in load order.
func (rs *Raids) ScriptLibFiles() []string { return append([]string(nil), rs.libLua...) }

// ScriptsDir returns the base directory used to resolve event script files.
func (rs *Raids) ScriptsDir() string { return rs.scripts }

func raidEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

type raidLoader struct {
	warner
	opt RaidOptions
	dir string
	rs  *Raids
}

// LoadRaids reads the raid index and its events with default loader settings.
func LoadRaids(raidsXMLPath string) (*Raids, []Warning, error) {
	return LoadRaidsWith(raidsXMLPath, RaidOptions{})
}

// LoadRaidsWith reads raids using the supplied item, script, and XML hooks.
func LoadRaidsWith(raidsXMLPath string, opt RaidOptions) (*Raids, []Warning, error) {
	dir, _ := filepath.Split(raidsXMLPath)
	l := &raidLoader{warner: warner{xml: opt.ReadXML}, opt: opt, dir: dir}
	l.rs = &Raids{libDir: l.dir + "lib/", scripts: l.dir + "scripts/"}

	l.rs.list = opt.Prior.All()

	root, err := l.openDoc(raidsXMLPath,
		"[Warning - Raids::loadFromXml] Could not load raids file.",
		"[Error - Raids::loadFromXml] Malformed raids file.", "raids")
	if err != nil {
		return nil, l.list, err
	}

	for _, n := range root.Children {
		l.parseRaidNode(n)
	}
	return l.rs, l.list, nil
}

// ParseRaidNode loads a single mod raid with the shared data script directories.
func ParseRaidNode(node *tools.XMLNode, modsDir, dataDir string, opt RaidOptions) (*Raid, []Warning) {
	dir := npcDir(dataDir, "data/") + "raids/"
	l := &raidLoader{warner: warner{xml: opt.ReadXML}, opt: opt, dir: npcDir(modsDir, "mods/") + "raids/"}
	l.rs = &Raids{libDir: dir + "lib/", scripts: dir + "scripts/"}
	if !l.parseRaidNode(node) {
		return nil, l.list
	}
	return l.rs.At(0), l.list
}

func (l *raidLoader) parseRaidNode(n *tools.XMLNode) bool {
	if !n.NameIs("raid") {
		return false
	}

	name, ok := n.ReadString("name")
	if !ok {
		l.warn("[Error - Raids::parseRaidNode] name tag missing for raid.")
		return false
	}

	intValue, ok := n.ReadInteger("interval2")
	if !ok || intValue <= 0 {
		l.warn("[Error - Raids::parseRaidNode] interval2 tag missing or divided by 0 for raid %s", name)
		return false
	}

	interval := uint32(intValue * 60)
	file, ok := n.ReadString("file")
	if !ok {
		file = name + ".xml"
		l.warn("[Warning - Raids::parseRaidNode] file tag missing for raid %s, using default: %s", name, file)
	}

	file = l.dir + file
	var margin uint64
	if v, ok := n.ReadInteger("margin"); !ok {
		l.warn("[Warning - Raids::parseRaidNode] margin tag missing for raid %s, using default: %d", name, margin)
	} else {
		margin = uint64(int64(v * 60 * 1000))
	}

	refType := RaidRefNone
	strValue, ok := n.ReadString("reftype")
	if !ok {
		strValue, ok = n.ReadString("refType")
	}
	if ok {
		switch tools.AsLowerCaseString(strValue) {
		case "single":
			refType = RaidRefSingle
		case "block":
			refType = RaidRefBlock
		case "none":
		default:
			l.warn("[Warning - Raids::parseRaidNode] Unknown reftype \"%s\" for raid %s", strValue, name)
		}
	}

	ref := false
	if v, ok := n.ReadString("ref"); ok {
		ref = tools.BooleanString(v)
	}

	enabled := true
	if v, ok := n.ReadString("enabled"); ok {
		enabled = tools.BooleanString(v)
	}

	raid := &Raid{name: name, file: file, interval: interval, margin: margin, refType: refType, ref: ref, enabled: enabled}
	if !l.loadRaidFile(raid, file) {
		l.warn("[Fatal - Raids::parseRaidNode] failed to load raid %s", name)
		return false
	}

	l.rs.list = append(l.rs.list, raid)
	return true
}

func (l *raidLoader) loadRaidFile(raid *Raid, filename string) bool {
	root, err := l.openDoc(filename,
		"[Error - Raid::loadFromXml] Could not load raid file ("+filename+").",
		"[Error - Raid::loadFromXml] Malformed raid file ("+filename+").", "raid")
	if err != nil {
		return false
	}

	for _, n := range root.Children {
		var configure func(base RaidEventBase, n *tools.XMLNode) (RaidEvent, bool)
		switch {
		case n.NameIs("announce"):
			configure = l.configureAnnounce
		case n.NameIs("effect"):
			configure = l.configureEffect
		case n.NameIs("itemspawn"):
			configure = l.configureItemSpawn
		case n.NameIs("singlespawn"):
			configure = l.configureSingleSpawn
		case n.NameIs("areaspawn"):
			configure = l.configureAreaSpawn
		case n.NameIs("script"):
			configure = func(base RaidEventBase, node *tools.XMLNode) (RaidEvent, bool) {
				return l.configureScript(base, node, filename)
			}
		default:
			continue
		}

		ev, ok := configure(l.configureBase(n, raid.ref), n)
		if !ok {
			l.warn("[Error - Raid::loadFromXml] Could not configure raid in file: %s, eventNode: %s", filename, n.Name)
		} else {
			raid.events = append(raid.events, ev)
		}
	}

	raidStdSort(raid.events, func(a, b RaidEvent) bool { return a.Base().Delay < b.Base().Delay })
	return true
}
