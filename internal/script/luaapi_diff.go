// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package script

import (
	"math"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/tools"
)

func registerDiffAPI(L *lua.LState) {
	rng, err := tools.DiffRNGFromEnv()
	if err != nil || !rng.Enabled() {
		return
	}

	mathTable := L.GetGlobal("math")
	random := L.NewFunction(func(L *lua.LState) int {
		argc := L.GetTop()
		switch argc {
		case 0:
			value, _ := rng.LuaFloat64()
			return pushNum(L, value)
		case 1, 2:
			lo, hi := int32(1), diffRandomBound(L, 1)
			if argc == 2 {
				lo, hi = hi, diffRandomBound(L, 2)
			}
			if lo > hi {
				L.ArgError(argc, "interval is empty")
			}
			value, _ := rng.LuaRange(lo, hi)
			return pushNum(L, float64(value))
		default:
			L.RaiseError("wrong number of arguments")
			return 0
		}
	})
	L.SetGlobal("diff_random", random)
	L.SetField(mathTable, "random", random)
	L.SetGlobal("diff_rng_reset", L.NewFunction(func(*lua.LState) int {
		rng.Reset()
		return 0
	}))
	if rng.IsSequence() {
		seed := L.NewFunction(func(*lua.LState) int { return 0 })
		L.SetGlobal("diff_randomseed", seed)
		L.SetField(mathTable, "randomseed", seed)
	}
}

func diffRandomBound(L *lua.LState, arg int) int32 {
	n := math.Trunc(float64(L.CheckNumber(arg)))
	if !(n >= math.MinInt32 && n <= math.MaxInt32) {
		L.ArgError(arg, "integer out of range")
	}
	return int32(n)
}
