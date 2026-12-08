// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/luavm"
)

// ConfigReader gives Lua code access to raw and typed settings.
type ConfigReader interface {
	Raw(key string) config.Value
	Bool(key config.BoolKey) bool
	Double(key config.DoubleKey) float64
	Number(key config.NumberKey) int32
	String(key config.StringKey) string
}

func pushConfigValue(L *lua.LState, v config.Value) lua.LValue {
	switch t := v.(type) {
	case bool:
		return lua.LBool(t)
	case float64:
		return lua.LNumber(t)
	case string:
		return lua.LString(t)
	case *config.Table:
		tbl := L.NewTable()
		for _, p := range t.Pairs {
			k, val := pushConfigValue(L, p.Key), pushConfigValue(L, p.Val)
			if k != lua.LNil {
				L.RawSet(tbl, k, val)
			}
		}
		return tbl
	}
	return lua.LNil
}

func getConfigValue(d *Deps) lua.LGFunction {
	return func(L *lua.LState) int {
		key := luavm.ToString(luavm.ArgFromTop(L, 1))
		L.Push(pushConfigValue(L, d.cfg().Raw(key)))
		return 1
	}
}
