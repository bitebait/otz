// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"

	lua "github.com/yuin/gopher-lua"
)

// ConfigureRaidScript loads a raid script and returns any load warnings.
func (m *ScriptManager) ConfigureRaidScript(source datapack.RaidScriptSource) (bool, []datapack.Warning) {
	return m.deps.captureLoadWarnings(func() bool { return m.configureRaidScript(source) })
}

func (m *ScriptManager) configureRaidScript(source datapack.RaidScriptSource) bool {
	// A registered file must keep its Lua state until the raid catalog is cleared.
	if len(m.raidFiles) == 0 {
		m.ResetRaidVM()
		if !m.raidVM.LoadDirectory(source.LibDir) {
			m.deps.log("[Warning - ScriptEvent::configureRaidEvent] Cannot load raids/lib/\n")
		}
	}
	if !source.HasFile {
		return source.Buffer != ""
	}

	path := source.ScriptsDir + source.File
	if _, registered := m.raidFiles[path]; registered {
		return true
	}
	in := m.raidVM
	in.State().SetGlobal("onRaid", lua.LNil)
	if !in.LoadFile(path) {
		m.deps.log("[Warning - Event::loadScript] Cannot load script (" + path + ")\n")
		m.deps.log(in.LastError() + "\n")
		return false
	}
	id := in.GetEvent("onRaid")
	if id == -1 {
		m.deps.log("[Warning - Event::loadScript] Event onRaid not found (" + path + ")\n")
		return false
	}
	if m.raidFiles == nil {
		m.raidFiles = make(map[string]int32)
	}
	m.raidFiles[path] = id
	return true
}

// RunRaidScriptFile runs the raid callback registered for the given path.
func (m *ScriptManager) RunRaidScriptFile(path string) bool {
	id, ok := m.raidFiles[path]
	if !ok {
		return false
	}
	in := m.raidVM
	if !in.ReserveEnv() {
		m.deps.log("[Error - ScriptEvent::executeEvent] Call stack overflow.\n")
		return false
	}
	defer in.ReleaseEnv()

	in.Env().SetScriptID(id, in)
	return in.PushFunction(id) && in.CallFunction(0)
}

// RunRaidScript runs the supplied Lua source in the raid VM.
func (m *ScriptManager) RunRaidScript(buffer string) bool {
	return m.runRaidBuffer(func(in *luavm.Interface) bool { return in.LoadBuffer(buffer) })
}

func (m *ScriptManager) runRegisteredRaidBuffer(raid *datapack.Raid, index int, source string) bool {
	return m.runRaidBuffer(func(in *luavm.Interface) bool {
		if source == "" {
			return false
		}
		if m.raidBuffers == nil {
			m.raidBuffers = make(map[*datapack.Raid]map[int]*eventBuffer)
		}
		events := m.raidBuffers[raid]
		if events == nil {
			events = make(map[int]*eventBuffer)
			m.raidBuffers[raid] = events
		}
		cell := events[index]
		generation := in.StateGeneration()
		if cell == nil || cell.generation != generation {
			cell = &eventBuffer{
				bound:      in.BindBuffer(m.deps.compileBuffer(source, 0)),
				generation: generation,
			}
			events[index] = cell
		}
		return in.RunBuffer(cell.bound, luavm.BufferInvocation{LoadingText: source}, nil)
	})
}

func (m *ScriptManager) runRaidBuffer(run func(*luavm.Interface) bool) bool {
	in := m.raidVM
	if in == nil || !in.ReserveEnv() {
		m.deps.log("[Error - ScriptEvent::executeEvent] Call stack overflow.\n")
		return false
	}
	defer in.ReleaseEnv()

	if run(in) {
		return in.GlobalBool("_result", true)
	}
	return true
}

// ResetRaidVM discards the raid VM and creates a fresh Lua interface.
func (m *ScriptManager) ResetRaidVM() {
	m.CloseRaidVM()
	m.raidVM = m.deps.newInterface("Raid Interface")
	m.raidVM.InitState()
}

// RaidInterface returns the Lua interface used by raid scripts.
func (m *ScriptManager) RaidInterface() *luavm.Interface { return m.raidVM }

// CloseRaidVM cancels pending Lua timers before releasing the state.
func (m *ScriptManager) CloseRaidVM() {
	m.raidFiles = nil
	m.raidBuffers = nil
	if m.raidVM != nil {
		m.raidVM.Close()
		m.raidVM = nil
	}
}

// ConfigureRaidScript registers the raid script with the script manager and returns its load warnings.
func (h *Hooks) ConfigureRaidScript(source datapack.RaidScriptSource) (bool, []datapack.Warning) {
	return h.m.ConfigureRaidScript(source)
}

// RunRaidScript runs the supplied Lua source through the script manager's raid VM.
func (h *Hooks) RunRaidScript(buffer string) bool { return h.m.RunRaidScript(buffer) }

// RunRegisteredRaidBuffer runs the cached chunk belonging to a raid event.
func (h *Hooks) RunRegisteredRaidBuffer(raid *datapack.Raid, index int, source string) bool {
	return h.m.runRegisteredRaidBuffer(raid, index, source)
}

// RetainRaidBuffers removes cached chunks for definitions outside the catalog.
func (h *Hooks) RetainRaidBuffers(catalog *datapack.Raids) {
	buffers := h.m.raidBuffers
	if len(buffers) == 0 {
		return
	}
	live := make(map[*datapack.Raid]bool)
	for _, raid := range catalog.All() {
		live[raid] = true
	}
	for raid := range buffers {
		if !live[raid] {
			delete(buffers, raid)
		}
	}
}

// RunRaidScriptFile runs the raid callback that the script manager registered for the path.
func (h *Hooks) RunRaidScriptFile(path string) bool { return h.m.RunRaidScriptFile(path) }

// ResetRaidVM resets the script manager's raid VM.
func (h *Hooks) ResetRaidVM() { h.m.ResetRaidVM() }
