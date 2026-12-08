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
	in := m.raidVM
	if in == nil || !in.ReserveEnv() {
		m.deps.log("[Error - ScriptEvent::executeEvent] Call stack overflow.\n")
		return false
	}
	defer in.ReleaseEnv()

	if in.LoadBuffer(buffer) {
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

// RunRaidScriptFile runs the raid callback that the script manager registered for the path.
func (h *Hooks) RunRaidScriptFile(path string) bool { return h.m.RunRaidScriptFile(path) }

// ResetRaidVM resets the script manager's raid VM.
func (h *Hooks) ResetRaidVM() { h.m.ResetRaidVM() }
