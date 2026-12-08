// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	lua "github.com/yuin/gopher-lua"
)

// BitNames follows the original registration order.
var BitNames = []string{
	"bnot", "band", "bor", "bxor", "lshift", "rshift",
	"ubnot", "uband", "ubor", "ubxor", "ulshift", "urshift",
}

// BitFuncs returns the Lua bindings for the bitwise operations.
func BitFuncs() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"bnot":   bitNot,
		"band":   bitMulti(func(a, b int32) int32 { return a & b }),
		"bor":    bitMulti(func(a, b int32) int32 { return a | b }),
		"bxor":   bitMulti(func(a, b int32) int32 { return a ^ b }),
		"lshift": bitShift(func(v1, v2 int32) int32 { return v1 << (uint32(v2) & 31) }),
		"rshift": bitShift(func(v1, v2 int32) int32 { return v1 >> (uint32(v2) & 31) }),

		"ubnot":   bitUNot,
		"uband":   bitUMulti(func(a, b uint32) uint32 { return a & b }),
		"ubor":    bitUMulti(func(a, b uint32) uint32 { return a | b }),
		"ubxor":   bitUMulti(func(a, b uint32) uint32 { return a ^ b }),
		"ulshift": bitUShift(func(v1, v2 uint32) uint32 { return v1 << (v2 & 31) }),
		"urshift": bitUShift(func(v1, v2 uint32) uint32 { return v1 >> (v2 & 31) }),
	}
}

func topNumber(L *lua.LState, n int) int64 { return ToNumber(ArgFromTop(L, n)) }

func bitNot(L *lua.LState) int {
	L.Push(lua.LNumber(^int32(topNumber(L, 1))))
	return 1
}

func bitUNot(L *lua.LState) int {
	L.Push(lua.LNumber(^uint32(topNumber(L, 1))))
	return 1
}

func bitMulti(op func(a, b int32) int32) lua.LGFunction {
	return func(L *lua.LState) int {
		params := L.GetTop()
		value := int32(topNumber(L, 1))
		for i := 2; i <= params; i++ {
			value = op(value, int32(topNumber(L, i)))
		}
		L.Push(lua.LNumber(value))
		return 1
	}
}

func bitUMulti(op func(a, b uint32) uint32) lua.LGFunction {
	return func(L *lua.LState) int {
		params := L.GetTop()
		value := uint32(topNumber(L, 1))
		for i := 2; i <= params; i++ {
			value = op(value, uint32(topNumber(L, i)))
		}
		L.Push(lua.LNumber(value))
		return 1
	}
}

func bitShift(op func(v1, v2 int32) int32) lua.LGFunction {
	return func(L *lua.LState) int {
		v2, v1 := int32(topNumber(L, 1)), int32(topNumber(L, 2))
		L.Push(lua.LNumber(op(v1, v2)))
		return 1
	}
}

func bitUShift(op func(v1, v2 uint32) uint32) lua.LGFunction {
	return func(L *lua.LState) int {
		v2, v1 := uint32(topNumber(L, 1)), uint32(topNumber(L, 2))
		L.Push(lua.LNumber(op(v1, v2)))
		return 1
	}
}
