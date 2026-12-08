// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"math"

	lua "github.com/yuin/gopher-lua"
)

func installGlibcMath(L *lua.LState) {
	m := L.GetGlobal("math").(*lua.LTable)
	m.RawSetString("asin", L.NewFunction(mathAsinGlibc))
	m.RawSetString("acos", L.NewFunction(mathAcosGlibc))
}

func mathAsinGlibc(L *lua.LState) int {
	x := float64(L.CheckNumber(1))
	L.Push(lua.LNumber(math.Atan2(x, unitCircleHeight(x))))
	return 1
}

func mathAcosGlibc(L *lua.LState) int {
	x := float64(L.CheckNumber(1))
	L.Push(lua.LNumber(math.Atan2(unitCircleHeight(x), x)))
	return 1
}

// FMA rounds 1−x² once to preserve precision near ±1.
func unitCircleHeight(x float64) float64 {
	return math.Sqrt(math.FMA(-x, x, 1))
}
