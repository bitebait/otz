// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"math"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/world"
)

const (
	autoLootGlobal      = "autoLoot"
	autoLootRegistryKey = "tfs3777.autoLoot"
)

type autoLootPlayer interface {
	AutoLootGet() (bool, []uint16, bool)
	AutoLootSetEnabled(bool) bool
	AutoLootAdd(uint16) bool
	AutoLootRemove(uint16) bool
}

func (d *Deps) autoLootEnabled() bool {
	cfg, ok := d.cfg().(interface{ AutoLootEnabled() bool })
	return ok && cfg.AutoLootEnabled()
}

func (a *luaAPI) registerAutoLoot(L *lua.LState) {
	if L.G.Global.RawGetString(autoLootGlobal) != lua.LNil {
		a.d.logAutoLootCollision()
		return
	}
	table, bindings := L.NewTable(), L.NewTable()
	bindings.RawSetInt(1, table)
	for name, call := range map[string]lua.LGFunction{
		"get":        a.autoLootGet,
		"setEnabled": a.autoLootSetEnabled,
		"add":        a.autoLootItem(false),
		"remove":     a.autoLootItem(true),
	} {
		fn := L.NewFunction(call)
		table.RawSetString(name, fn)
		bindings.RawSetString(name, fn)
	}
	L.G.Global.RawSetString(autoLootGlobal, table)
	L.Get(lua.RegistryIndex).(*lua.LTable).RawSetString(autoLootRegistryKey, bindings)
}

func (d *Deps) logAutoLootCollision() {
	d.log("[Warning - AutoLoot] Datapack Lua global autoLoot takes precedence.\n")
}

func (d *Deps) checkAutoLootGlobal(L *lua.LState) {
	reg := L.Get(lua.RegistryIndex).(*lua.LTable)
	bindings, ok := reg.RawGetString(autoLootRegistryKey).(*lua.LTable)
	if !ok {
		return
	}
	table := bindings.RawGetInt(1).(*lua.LTable)
	collision := L.G.Global.RawGetString(autoLootGlobal) != table
	if !collision {
		for _, name := range [...]string{"get", "setEnabled", "add", "remove"} {
			collision = collision || table.RawGetString(name) != bindings.RawGetString(name)
		}
	}
	if collision {
		d.logAutoLootCollision()
		reg.RawSetString(autoLootRegistryKey, lua.LNil)
	}
}

func autoLootID(v lua.LValue, max uint32) uint32 {
	n, ok := v.(lua.LNumber)
	if !ok || !(n >= 1 && n <= lua.LNumber(max)) || math.Trunc(float64(n)) != float64(n) {
		return 0
	}
	return uint32(n)
}

func (a *luaAPI) autoLootPlayer(L *lua.LState) autoLootPlayer {
	cid := autoLootID(L.Get(1), math.MaxUint32)
	if cid == 0 {
		return nil
	}
	p, _ := a.env(L).getPlayerByUID(cid).(autoLootPlayer)
	return p
}

func (a *luaAPI) autoLootGet(L *lua.LState) int {
	if p := a.autoLootPlayer(L); p != nil {
		if active, ids, ok := p.AutoLootGet(); ok {
			result := L.CreateTable(len(ids), 0)
			for _, id := range ids {
				result.Append(lua.LNumber(id))
			}
			L.Push(lua.LBool(active))
			L.Push(result)
			return 2
		}
	}
	L.Push(lua.LNil)
	return 1
}

func (a *luaAPI) autoLootSetEnabled(L *lua.LState) int {
	enabled, ok := L.Get(2).(lua.LBool)
	p := a.autoLootPlayer(L)
	return pushBool(L, ok && p != nil && p.AutoLootSetEnabled(bool(enabled)))
}

func (a *luaAPI) autoLootItem(remove bool) lua.LGFunction {
	return func(L *lua.LState) int {
		id := uint16(autoLootID(L.Get(2), math.MaxUint16))
		p := a.autoLootPlayer(L)
		if p == nil || id == 0 {
			return pushBool(L, false)
		}
		if remove {
			return pushBool(L, p.AutoLootRemove(id))
		}
		return pushBool(L, p.AutoLootAdd(id))
	}
}

func isAutoLootTalkCollision(words string, sensitive bool) bool {
	return words == world.AutoLootTalkAction || (!sensitive && equalASCIIFold(words, world.AutoLootTalkAction))
}
