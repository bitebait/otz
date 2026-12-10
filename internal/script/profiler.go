// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bitebait/otz/internal/luavm"
)

const luaProfileLimit = 10

var luaProfileFamilies = [...]string{"actions", "movements", "creaturescripts", "globalevents", "spells", "npc"}

// LuaProfileEntry records the source and peak duration of a profiled Lua callback.
type LuaProfileEntry struct {
	File, Event string
	Peak        time.Duration
}

// LuaProfileStats summarizes slow Lua calls for one script system.
type LuaProfileStats struct {
	Type      string
	SlowCalls uint64
	Max       time.Duration
	Top       []LuaProfileEntry
}

type luaProfileFamily struct {
	count uint64
	size  int
	top   [luaProfileLimit]LuaProfileEntry
}

type luaProfiler struct {
	threshold time.Duration
	now       func() time.Time
	mu        sync.Mutex
	families  [len(luaProfileFamilies)]luaProfileFamily
}

// SetSlowScriptThreshold configures the detector before the runtime accepts work.
func (m *ScriptManager) SetSlowScriptThreshold(threshold time.Duration) {
	m.deps.profiler = nil
	if threshold > 0 {
		m.deps.profiler = &luaProfiler{threshold: threshold, now: time.Now}
	}
}

// LuaProfileSnapshot returns the current profiling statistics for each script system.
func (m *ScriptManager) LuaProfileSnapshot() [len(luaProfileFamilies)]LuaProfileStats {
	var snapshot [len(luaProfileFamilies)]LuaProfileStats
	for i, name := range luaProfileFamilies {
		snapshot[i].Type = name
	}
	if p := m.deps.profiler; p != nil {
		p.mu.Lock()
		for i := range p.families {
			family := &p.families[i]
			snapshot[i].SlowCalls = family.count
			snapshot[i].Max = family.top[0].Peak
			snapshot[i].Top = slices.Clone(family.top[:family.size])
		}
		p.mu.Unlock()
	}
	return snapshot
}

func (m *ScriptManager) dumpLuaProfile() {
	if m.deps.profiler == nil {
		return
	}
	for _, family := range m.LuaProfileSnapshot() {
		for i, entry := range family.Top {
			m.deps.log(fmt.Sprintf("[TOP-LUA] %s %d %s:%s %dms\n", family.Type, i+1,
				luaLogField.Replace(entry.File), luaLogField.Replace(entry.Event), entry.Peak.Milliseconds()))
		}
	}
}

func (d *Deps) callLua(in *luavm.Interface, params int, reg *AuditRegistration) bool {
	p := d.profiler
	if p == nil {
		return in.CallFunction(params)
	}
	family := slices.Index(luaProfileFamilies[:], reg.Mechanism)
	if family == -1 {
		return in.CallFunction(params)
	}
	start := p.now()
	result := in.CallFunction(params)
	p.finish(d, family, reg, start)
	return result
}

func (d *Deps) loadLuaBuffer(in *luavm.Interface, code string, setup func(*luavm.Env), reg *AuditRegistration) bool {
	return d.profileLuaBuffer(func(setup func(*luavm.Env)) bool {
		return in.LoadBufferWith(code, setup)
	}, setup, reg)
}

func (d *Deps) profileLuaBuffer(run func(func(*luavm.Env)) bool, setup func(*luavm.Env), reg *AuditRegistration) bool {
	p := d.profiler
	if p == nil {
		return run(setup)
	}
	family := slices.Index(luaProfileFamilies[:], reg.Mechanism)
	if family == -1 {
		return run(setup)
	}
	var start time.Time
	entered := false
	result := run(func(env *luavm.Env) {
		setup(env)
		start, entered = p.now(), true
	})
	if entered {
		p.finish(d, family, reg, start)
	}
	return result
}

var luaLogField = strings.NewReplacer("\r", `\r`, "\n", `\n`)

func (p *luaProfiler) finish(d *Deps, family int, reg *AuditRegistration, start time.Time) {
	peak := p.now().Sub(start)
	if peak < p.threshold {
		return
	}
	file := reg.ScriptFile
	line := 0
	if reg.Mode == AuditBuffer || file == "" {
		file, line = reg.XMLFile, reg.XMLLine
	}
	if file != "" {
		file = luaProfilePath(d.DataDir, file)
		if line > 0 {
			file += ":" + strconv.Itoa(line)
		}
	}
	entry := LuaProfileEntry{File: file, Event: reg.Callback, Peak: peak}
	p.mu.Lock()
	p.families[family].record(entry)
	p.mu.Unlock()
	d.log(fmt.Sprintf("[SLOW-LUA] %s:%s %dms\n", luaLogField.Replace(entry.File),
		luaLogField.Replace(entry.Event), entry.Peak.Milliseconds()))
}

func luaProfilePath(root, file string) string {
	if rel, err := filepath.Rel(root, file); err == nil {
		return filepath.ToSlash(rel)
	}
	absRoot, rootErr := filepath.Abs(root)
	absFile, fileErr := filepath.Abs(file)
	if rootErr == nil && fileErr == nil {
		if rel, err := filepath.Rel(absRoot, absFile); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(file)
}

func (f *luaProfileFamily) record(entry LuaProfileEntry) {
	f.count++
	i := slices.IndexFunc(f.top[:f.size], func(old LuaProfileEntry) bool {
		return old.File == entry.File && old.Event == entry.Event
	})
	switch {
	case i >= 0:
		if entry.Peak <= f.top[i].Peak {
			return
		}
	case f.size < len(f.top):
		i = f.size
		f.size++
	default:
		i = f.size - 1
		if compareLuaProfileEntries(entry, f.top[i]) >= 0 {
			return
		}
	}
	f.top[i] = entry
	slices.SortFunc(f.top[:f.size], compareLuaProfileEntries)
}

func compareLuaProfileEntries(a, b LuaProfileEntry) int {
	if n := cmp.Compare(b.Peak, a.Peak); n != 0 {
		return n
	}
	if n := cmp.Compare(a.File, b.File); n != 0 {
		return n
	}
	return cmp.Compare(a.Event, b.Event)
}
