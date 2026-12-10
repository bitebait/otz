// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"sort"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

func (m *ScriptManager) registerEnvironmentAPI() {
	b := m.deps.Binder
	_ = b.Set("", "getModList", m.getModList)
	_ = b.Set("", "loadmodlib", m.loadModLib)
	_ = b.Set("", "dodirectory", m.doDirectory)
	_ = b.Set("", "errors", luaErrors)
}

func (m *ScriptManager) getModList(L *lua.LState) int {
	list := L.NewTable()
	for i, mod := range m.Mods() {
		entry := L.NewTable()
		entry.RawSetString("name", lua.LString(cString(mod.Name)))
		entry.RawSetString("description", lua.LString(cString(mod.Description)))
		entry.RawSetString("file", lua.LString(cString(mod.File)))
		entry.RawSetString("version", lua.LString(cString(mod.Version)))
		entry.RawSetString("author", lua.LString(cString(mod.Author)))
		entry.RawSetString("contact", lua.LString(cString(mod.Contact)))
		entry.RawSetString("enabled", lua.LBool(mod.Enabled))
		list.RawSetInt(i+1, entry)
	}
	L.Push(list)
	return 1
}

func (m *ScriptManager) loadModLib(L *lua.LState) int {
	args := newPopper(L)
	name := tools.AsLowerCaseString(args.str())
	lib, ok := m.libMap[name]
	if !ok {
		L.Push(args.top())
		return 1
	}
	chunk, err := luavm.LoadCString(L, lib.Second)
	if err != nil {
		L.Push(lua.LString(err.Error()))
	} else {
		L.Push(chunk)
	}
	return 1
}

func (m *ScriptManager) doDirectory(L *lua.LState) int {
	dir, _ := L.Get(1).(lua.LString)
	in := m.deps.Stack.Env().Interface
	if !in.LoadDataDirectory(m.deps.DataDir, string(dir), lua.LVAsBool(L.Get(2))) {
		in.ErrorEx("luaL_dodirectory", "Failed to load directory "+string(dir)+".")
		return pushBool(L, false)
	}
	return pushBool(L, true)
}

func luaErrors(L *lua.LState) int {
	if L.GetTop() == 0 {
		L.Push(lua.LNil)
	}
	return 1
}

func (a *luaAPI) domodlib(L *lua.LState) int {
	name := tools.AsLowerCaseString(newPopper(L).str())
	libs := a.m.Libs()
	keys := make([]string, 0, len(libs))
	for k := range libs {
		keys = append(keys, k)
	}
	sort.Strings(keys) // Match the original std::map iteration order.
	for _, k := range keys {
		if tools.AsLowerCaseString(k) != name {
			continue
		}
		// The chunk shares its caller's script environment and closes only its own transaction.
		a.d.inlineLuaDepth++
		defer func() {
			a.d.rollbackLuaTransaction()
			a.d.inlineLuaDepth--
		}()
		if err := luavm.DoString(L, libs[k].Second); err != nil {
			a.d.Stack.Error("", luavm.ErrText(err))
			return pushBool(L, false)
		}
		return pushBool(L, true)
	}
	L.Push(lua.LNil)
	return 1
}
