// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// ToBoolean converts the value using Lua's truthiness rules.
func ToBoolean(v lua.LValue) bool { return lua.LVAsBool(v) }

// ToNumber follows popNumber: booleans become 0 or 1 before integer conversion.
func ToNumber(v lua.LValue) int64 {
	if b, ok := v.(lua.LBool); ok {
		if b {
			return 1
		}
		return 0
	}
	return int64(ToFloat(v))
}

// IsNumber reports whether the value is a number or a string that parses as a number.
func IsNumber(v lua.LValue) bool {
	switch x := v.(type) {
	case lua.LNumber:
		return true
	case lua.LString:
		_, ok := stringToNumber(string(x))
		return ok
	}
	return false
}

// ToFloat converts a Lua number or numeric string to a float, returning zero on failure.
func ToFloat(v lua.LValue) float64 {
	switch x := v.(type) {
	case lua.LNumber:
		return float64(x)
	case lua.LString:
		if n, ok := stringToNumber(string(x)); ok {
			return n
		}
	}
	return 0
}

// ToString truncates at the first NUL, matching popString.
func ToString(v lua.LValue) string {
	switch x := v.(type) {
	case lua.LString:
		prefix, _, _ := strings.Cut(string(x), "\x00")
		return prefix
	case lua.LNumber:
		return FormatNumber(float64(x))
	}
	return ""
}

// FormatNumber uses Lua 5.1's %.14g with C spellings for nonfinite values and signed zero.
func FormatNumber(f float64) string { return lua.LNumber(f).String() }

// ArgFromTop returns the argument at a one-based offset from the top of the Lua stack.
func ArgFromTop(L *lua.LState, n int) lua.LValue {
	i := L.GetTop() - n + 1
	if i < 1 {
		return lua.LNil
	}
	return L.Get(i)
}
