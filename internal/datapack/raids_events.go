// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"errors"
	"io/fs"
	"os"
	"sort"
	"strings"
	"syscall"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// RaidMaxItemChance represents certainty on the raid item-spawn probability scale.
const RaidMaxItemChance = 100000

// RaidEventKind identifies the action specified by a raid event.
type RaidEventKind string

const (
	RaidEventAnnounce    RaidEventKind = "announce"
	RaidEventEffect      RaidEventKind = "effect"
	RaidEventItemSpawn   RaidEventKind = "itemspawn"
	RaidEventSingleSpawn RaidEventKind = "singlespawn"
	RaidEventAreaSpawn   RaidEventKind = "areaspawn"
	RaidEventScript      RaidEventKind = "script"
)

// RaidEvent exposes the schedule and action type shared by all raid events.
type RaidEvent interface {
	Kind() RaidEventKind
	Base() RaidEventBase
}

// RaidEventBase holds the start-relative delay and reference flag common to raid actions.
type RaidEventBase struct {
	// Delay is in milliseconds from the start of the raid.
	Delay uint32

	Ref bool
}

// Base returns the schedule and reference data for the event.
func (b RaidEventBase) Base() RaidEventBase { return b }

// RaidAnnounceEvent broadcasts a message using the configured message class.
type RaidAnnounceEvent struct {
	RaidEventBase
	Message     string
	MessageType enums.MessageClasses
}

// Kind identifies the event as a broadcast.
func (RaidAnnounceEvent) Kind() RaidEventKind { return RaidEventAnnounce }

// RaidEffectEvent applies a magic effect at a fixed map position.
type RaidEffectEvent struct {
	RaidEventBase

	Effect   enums.MagicEffect
	Position position.Position
}

// Kind identifies the event as a magic effect.
func (RaidEffectEvent) Kind() RaidEventKind { return RaidEventEffect }

// RaidItemSpawnEvent describes the item, position, quantity, and chance for an item spawn.
type RaidItemSpawnEvent struct {
	RaidEventBase

	ItemID int16

	ItemName string
	// Without a catalog, an unresolved item keeps its name for later lookup.

	ItemResolved bool
	SubType      int32
	Chance       uint32
	Position     position.Position
}

// Kind identifies the event as an item spawn.
func (RaidItemSpawnEvent) Kind() RaidEventKind { return RaidEventItemSpawn }

// ResolveItemID fills in the item ID from its name only if it has not been resolved.
func (e RaidItemSpawnEvent) ResolveItemID(names RaidItemNames) RaidItemSpawnEvent {
	if !e.ItemResolved {
		e.ItemID = int16(names.IDByName(e.ItemName))
		e.ItemResolved = true
	}
	return e
}

// RaidSingleSpawnEvent places one named monster at a fixed position.
type RaidSingleSpawnEvent struct {
	RaidEventBase
	MonsterName string
	Position    position.Position
}

// Kind identifies the event as a fixed-position monster spawn.
func (RaidSingleSpawnEvent) Kind() RaidEventKind { return RaidEventSingleSpawn }

// RaidMonsterSpawn names a monster and the inclusive range of counts to spawn.
type RaidMonsterSpawn struct {
	Name     string
	Min, Max uint32
}

// RaidAreaSpawnEvent describes monster populations to spawn inside a rectangular area.
type RaidAreaSpawnEvent struct {
	RaidEventBase

	From, To position.Position
	monsters []RaidMonsterSpawn
}

// Kind identifies the event as an area monster spawn.
func (RaidAreaSpawnEvent) Kind() RaidEventKind { return RaidEventAreaSpawn }

// Monsters returns a copy of the configured monster populations.
func (e RaidAreaSpawnEvent) Monsters() []RaidMonsterSpawn {
	return append([]RaidMonsterSpawn(nil), e.monsters...)
}

// RaidScriptEvent executes Lua from either inline text or a script file.
type RaidScriptEvent struct {
	RaidEventBase
	Buffer string
	File   string
}

// Kind identifies the event as a Lua script.
func (RaidScriptEvent) Kind() RaidEventKind { return RaidEventScript }

func (l *raidLoader) configureBase(n *tools.XMLNode, raidRef bool) RaidEventBase {
	b := RaidEventBase{Delay: RaidMinTicks, Ref: raidRef}
	if v, ok := n.ReadString("ref"); ok {
		b.Ref = tools.BooleanString(v)
	}
	if v, ok := n.ReadInteger("delay"); ok {
		b.Delay = uint32(max(int32(b.Delay), v))
	}
	return b
}

func (l *raidLoader) configureAnnounce(base RaidEventBase, n *tools.XMLNode) (RaidEvent, bool) {
	msg, ok := n.ReadString("message")
	if !ok {
		l.warn("[Error - AnnounceEvent::configureRaidEvent] Message tag missing for announce event.")
		return nil, false
	}

	ev := RaidAnnounceEvent{RaidEventBase: base, Message: msg, MessageType: enums.MSG_EVENT_ADVANCE}
	if v, ok := n.ReadString("type"); ok {
		switch tools.AsLowerCaseString(v) {
		case "warning":
			ev.MessageType = enums.MSG_STATUS_WARNING
		case "event":
			ev.MessageType = enums.MSG_EVENT_ADVANCE
		case "default":
			ev.MessageType = enums.MSG_EVENT_DEFAULT
		case "description":
			ev.MessageType = enums.MSG_INFO_DESCR
		case "status":
			ev.MessageType = enums.MSG_STATUS_SMALL
		case "blue":
			ev.MessageType = enums.MSG_STATUS_CONSOLE_BLUE
		case "red":
			ev.MessageType = enums.MSG_STATUS_CONSOLE_RED
		default:
			l.warn("[Notice - AnnounceEvent::configureRaidEvent] Unknown type tag for announce event, using default: %d", int32(ev.MessageType))
		}
	} else {
		l.warn("[Notice - AnnounceEvent::configureRaidEvent] Missing type tag for announce event. Using default: %d", int32(ev.MessageType))
	}
	return ev, true
}

func (l *raidLoader) configureEffect(base RaidEventBase, n *tools.XMLNode) (RaidEvent, bool) {
	ev := RaidEffectEvent{RaidEventBase: base, Effect: enums.MAGIC_EFFECT_NONE}
	if v, ok := n.ReadInteger("id"); !ok {
		name, ok := n.ReadString("name")
		if !ok {
			l.warn("[Error - EffectEvent::configureRaidEvent] id (or name) tag missing for effect event.")
			return nil, false
		}
		ev.Effect = tools.GetMagicEffect(name)
	} else {
		ev.Effect = enums.MagicEffect(v)
	}

	pos, ok := l.readEventPosition(n, "EffectEvent", "effect", []string{"pos"}, "pos", [3]string{"x", "y", "z"})
	if !ok {
		return nil, false
	}
	ev.Position = pos
	return ev, true
}

func (l *raidLoader) configureItemSpawn(base RaidEventBase, n *tools.XMLNode) (RaidEvent, bool) {
	ev := RaidItemSpawnEvent{RaidEventBase: base, SubType: -1, Chance: RaidMaxItemChance, ItemResolved: true}
	if v, ok := n.ReadInteger("id"); !ok {
		name, ok := n.ReadString("name")
		if !ok {
			l.warn("[Error - ItemSpawnEvent::configureRaidEvent] id (or name) tag missing for itemspawn event.")
			return nil, false
		}
		ev.ItemName = name
		if l.opt.Items != nil {
			ev.ItemID = int16(l.opt.Items.IDByName(name))
		} else {
			ev.ItemResolved = false
		}
	} else {
		ev.ItemID = int16(v)
	}

	if v, ok := n.ReadInteger("chance"); ok {
		ev.Chance = uint32(v)
	}
	if v, ok := n.ReadInteger("subType"); ok {
		ev.SubType = v
	}

	pos, ok := l.readEventPosition(n, "ItemSpawnEvent", "itemspawn", []string{"pos"}, "pos", [3]string{"x", "y", "z"})
	if !ok {
		return nil, false
	}
	ev.Position = pos
	return ev, true
}

func (l *raidLoader) configureSingleSpawn(base RaidEventBase, n *tools.XMLNode) (RaidEvent, bool) {
	name, ok := n.ReadString("name")
	if !ok {
		l.warn("[Error - SingleSpawnEvent::configureRaidEvent] name tag missing for singlespawn event.")
		return nil, false
	}

	pos, ok := l.readEventPosition(n, "SingleSpawnEvent", "singlespawn", []string{"pos"}, "pos", [3]string{"x", "y", "z"})
	if !ok {
		return nil, false
	}
	return RaidSingleSpawnEvent{RaidEventBase: base, MonsterName: name, Position: pos}, true
}

func (l *raidLoader) configureAreaSpawn(base RaidEventBase, n *tools.XMLNode) (RaidEvent, bool) {
	const class, event = "AreaSpawnEvent", "areaspawn"
	ev := RaidAreaSpawnEvent{RaidEventBase: base}
	if radius, ok := n.ReadInteger("radius"); ok {
		center, ok := l.readEventPosition(n, class, event, []string{"centerPosition", "centerpos"}, "centerPosition",
			[3]string{"centerx", "centery", "centerz"})
		if !ok {
			return nil, false
		}

		ev.From = position.Position{X: uint16(int32(center.X) - radius), Y: uint16(int32(center.Y) - radius), Z: center.Z}
		ev.To = position.Position{X: uint16(int32(center.X) + radius), Y: uint16(int32(center.Y) + radius), Z: center.Z}
	} else {
		from, ok := l.readEventPosition(n, class, event, []string{"fromPosition", "frompos"}, "fromPosition",
			[3]string{"fromx", "fromy", "fromz"})
		if !ok {
			return nil, false
		}
		ev.From = from

		to, ok := l.readEventPosition(n, class, event, []string{"toPosition", "topos"}, "toPosition",
			[3]string{"tox", "toy", "toz"})
		if !ok {
			return nil, false
		}
		ev.To = to
	}

	for _, m := range n.Children {
		if !m.NameIs("monster") {
			continue
		}

		name, ok := m.ReadString("name")
		if !ok {
			l.warn("[Error - AreaSpawnEvent::configureRaidEvent] name tag missing for monster node.")
			return nil, false
		}

		var min, max int32
		if v, ok := m.ReadInteger("min"); ok {
			min = v
		} else if v, ok := m.ReadInteger("minamount"); ok {
			min = v
		}
		if v, ok := m.ReadInteger("max"); ok {
			max = v
		} else if v, ok := m.ReadInteger("maxamount"); ok {
			max = v
		}

		if min == 0 && max == 0 {
			v, ok := m.ReadInteger("amount")
			if !ok {
				l.warn("[Error - AreaSpawnEvent::configureRaidEvent] amount tag missing for monster node.")
				return nil, false
			}
			min, max = v, v
		}

		ev.monsters = append(ev.monsters, RaidMonsterSpawn{Name: name, Min: uint32(min), Max: uint32(max)})
	}
	return ev, true
}

func (l *raidLoader) readEventPosition(n *tools.XMLNode, class, event string, posNames []string, malformed string,
	xyz [3]string) (position.Position, bool) {
	var strValue string
	found := false
	for _, name := range posNames {
		if strValue, found = n.ReadString(name); found {
			break
		}
	}

	var pos position.Position
	if !found {
		var comp [3]uint16
		for i, tag := range xyz {
			v, ok := n.ReadInteger(tag)
			if !ok {
				l.warn("[Error - %s::configureRaidEvent] %s tag missing for %s event.", class, tag, event)
				return pos, false
			}
			comp[i] = uint16(v)
		}
		return position.Position{X: comp[0], Y: comp[1], Z: comp[2]}, true
	}

	posList := tools.VectorAtoi(tools.ExplodeString(strValue, ";"))
	if len(posList) < 3 {
		l.warn("[Error - %s::configureRaidEvent] Malformed %s tag for %s event.", class, malformed, event)
		return pos, false
	}
	return position.Position{X: uint16(posList[0]), Y: uint16(posList[1]), Z: uint16(posList[2])}, true
}

func (l *raidLoader) configureScript(base RaidEventBase, n *tools.XMLNode, filename string) (RaidEvent, bool) {
	source := RaidScriptSource{
		XMLFile: filename, NodeName: n.Name, LibDir: l.rs.libDir, ScriptsDir: l.rs.scripts,
	}
	source.File, source.HasFile = n.ReadString("file")
	if !source.HasFile {
		tools.ParseContentString(n.Children, &source.Buffer)
	}

	if configure := l.opt.ConfigureScript; configure != nil {
		ok, warnings := configure(source)
		l.list = append(l.list, warnings...)
		if source.HasFile {
			if !ok {
				l.warn("[Error - ScriptEvent::configureRaidEvent] Cannot load raid script file (%s).", source.File)
				return nil, false
			}
			return RaidScriptEvent{RaidEventBase: base, File: source.ScriptsDir + source.File}, true
		}
		if ok && source.Buffer != "" {
			return RaidScriptEvent{RaidEventBase: base, Buffer: source.Buffer}, true
		}
	} else {
		if !l.loadScriptLib() {
			l.warn("[Warning - ScriptEvent::configureRaidEvent] Cannot load raids/lib/")
		}
		if source.HasFile {
			path := source.ScriptsDir + source.File
			if msg := raidLuaOpenError(path); msg != "" {
				l.warn("[Error - LuaInterface::loadFile] %s", msg)
				l.warn("[Warning - Event::loadScript] Cannot load script (%s)", path)
				l.warn("%s", msg)
				l.warn("[Error - ScriptEvent::configureRaidEvent] Cannot load raid script file (%s).", source.File)
				return nil, false
			}
			return RaidScriptEvent{RaidEventBase: base, File: path}, true
		} else if source.Buffer != "" {
			return RaidScriptEvent{RaidEventBase: base, Buffer: source.Buffer}, true
		}
	}

	l.warn("[Error - ScriptEvent::configureRaidEvent] Cannot load raid script buffer.")
	return nil, false
}

func (l *raidLoader) loadScriptLib() bool {
	entries, err := os.ReadDir(l.rs.libDir)
	if err != nil {
		return false
	}

	var files []string
	for _, e := range entries {
		s := e.Name()
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			if st, err := os.Stat(l.rs.libDir + s); err == nil {
				isDir = st.IsDir()
			}
		}
		if !isDir && len(s) > 4 && s[len(s)-4:] == ".lua" {
			files = append(files, s)
		}
	}

	sort.Strings(files)
	l.rs.libLua = l.rs.libLua[:0]
	for _, f := range files {
		path := l.rs.libDir + f
		if msg := raidLuaOpenError(path); msg != "" {
			l.warn("[Error - LuaInterface::loadFile] %s", msg)
			return false
		}
		l.rs.libLua = append(l.rs.libLua, path)
	}
	return true
}

func raidLuaOpenError(path string) string {
	_, err := os.ReadFile(path)
	if err == nil {
		return ""
	}

	what, reason := "open", err.Error()
	var pe *fs.PathError
	if errors.As(err, &pe) {
		if pe.Op == "read" {
			what = "read"
		}
		reason = pe.Err.Error()
		var errno syscall.Errno
		if errors.As(pe.Err, &errno) && reason != "" {
			reason = strings.ToUpper(reason[:1]) + reason[1:]
		}
	}
	return "cannot " + what + " " + path + ": " + reason
}
