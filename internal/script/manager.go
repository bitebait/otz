// SPDX-License-Identifier: GPL-3.0-or-later

package script

// InitManager keeps its Lua interface for subsequent reloads.
func (m *ScriptManager) InitManager() {
	if m.managerVM == nil {
		m.managerVM = m.deps.newInterface("Manager Interface")
		m.managerVM.InitState()
	}
}

// ExecManagerLua runs a Lua script through the manager VM.
func (m *ScriptManager) ExecManagerLua(code string) bool {
	in := m.managerVM
	if in == nil || !in.ReserveEnv() {
		return false
	}
	defer in.ReleaseEnv()

	in.LoadBuffer(code)
	return true
}

// CloseManager closes the manager VM and releases its Lua state.
func (m *ScriptManager) CloseManager() {
	if m.managerVM != nil {
		m.managerVM.Close()
		m.managerVM = nil
	}
}
