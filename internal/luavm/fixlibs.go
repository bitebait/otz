// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"math"
	"runtime"
	"runtime/metrics"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

func fixStdlib(L *lua.LState) {
	if s, ok := L.GetGlobal("string").(*lua.LTable); ok {
		L.SetField(s, "upper", L.NewFunction(stringUpper))
		L.SetField(s, "lower", L.NewFunction(stringLower))
		gsub := s.RawGetString("gsub").(*lua.LFunction).GFunction
		L.SetField(s, "gsub", L.NewFunction(func(L *lua.LState) int {
			// Lua 5.1 accepts numeric gsub replacements as strings.
			if n, ok := L.Get(3).(lua.LNumber); ok {
				L.Replace(3, lua.LString(FormatNumber(float64(n))))
			}
			if limit := L.Get(4); limit != lua.LNil {
				// Lua 5.1 uses a signed 32-bit gsub limit. A nonpositive limit disables replacements.
				if f, ok := arithNumber(limit); ok {
					if max := luaOptInt(f); max >= 1 {
						L.Replace(4, lua.LNumber(max))
					} else {
						return gsubNone(L)
					}
				}
			}
			return gsub(L)
		}))
	}
	if t, ok := L.GetGlobal("table").(*lua.LTable); ok {
		L.SetField(t, "sort", L.NewFunction(tableSort))
	}
	if o, ok := L.GetGlobal("os").(*lua.LTable); ok {
		L.SetField(o, "date", L.NewFunction(osDate))
	}
	L.SetGlobal("tonumber", L.NewFunction(baseToNumber))
	L.SetGlobal("collectgarbage", L.NewFunction(baseCollectGarbage))

	installGlibcMath(L)
	FixLoaders(L)
}

// FixLoaders routes Lua's dynamic loaders through the same power implementation as script files.
func FixLoaders(L *lua.LState) {
	if m, ok := L.GetGlobal("math").(*lua.LTable); ok {
		L.SetField(m, "pow", L.NewFunction(mathPow))
	}
	L.SetGlobal("loadstring", L.NewFunction(baseLoadString))
	L.SetGlobal("loadfile", L.NewFunction(baseLoadFile))
	L.SetGlobal("dofile", L.NewFunction(baseDoFile))
	L.SetGlobal("load", L.NewFunction(baseLoad))
	fixPowDebug(L)
}

func chunkSource(source string) string {
	switch {
	case strings.HasPrefix(source, "="):
		return source[1:min(len(source), 60)]
	case strings.HasPrefix(source, "@"):
		return chunkID(source[1:])
	case strings.HasPrefix(source, `[string "`):
		return source
	default:
		line := source
		if i := strings.IndexAny(line, "\r\n"); i >= 0 {
			line = line[:i]
		}
		const max = 60 - len(` [string "..."] `) - 1
		line = line[:min(len(line), max)]
		if len(line) < len(source) {
			line += "..."
		}
		return `[string "` + line + `"]`
	}
}

func chunkErrorText(message string) string {
	where, detail, ok := strings.Cut(message, ": ")
	if !ok {
		return message
	}
	if colon := strings.LastIndexByte(where, ':'); colon >= 0 && strings.HasPrefix(where, "=") {
		where = chunkSource(where[:colon]) + where[colon:]
	}
	return where + ": " + detail
}

// The C locale changes only ASCII letters, leaving Latin-1 bytes intact.
func stringUpper(L *lua.LState) int {
	s := L.CheckString(1)
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	L.Push(lua.LString(b))
	return 1
}

func stringLower(L *lua.LState) int {
	s := L.CheckString(1)
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	L.Push(lua.LString(b))
	return 1
}

func baseToNumber(L *lua.LState) int {
	base := 10
	if v := L.Get(2); v != lua.LNil {
		n, ok := arithNumber(v)
		if !ok {
			L.TypeError(2, lua.LTNumber)
		}
		base = int(luaOptInt(n))
	}
	if base == 10 {
		if L.GetTop() < 1 {
			L.ArgError(1, "value expected")
		}
		if n, ok := arithNumber(L.Get(1)); ok {
			L.Push(lua.LNumber(n))
		} else {
			L.Push(lua.LNil)
		}
		return 1
	}
	s := L.CheckString(1)
	if base < 2 || base > 36 {
		L.ArgError(2, "base out of range")
	}
	str, _, _ := strings.Cut(s, "\x00")
	str = strings.Trim(str, cSpace)
	str, neg := strings.CutPrefix(str, "-")
	if !neg {
		str, _ = strings.CutPrefix(str, "+")
	}
	if base == 16 && (strings.HasPrefix(str, "0x") || strings.HasPrefix(str, "0X")) {
		str = str[2:]
	}
	if str == "" {
		L.Push(lua.LNil)
		return 1
	}

	// strtoul uses a 32-bit unsigned long on Windows, including amd64.
	maxValue := uint64(^uint(0))
	if runtime.GOOS == "windows" {
		maxValue = math.MaxUint32
	}
	radix := uint64(base)
	cutoff, lastDigit := maxValue/radix, maxValue%radix
	var n uint64
	overflow := false
	for i := 0; i < len(str); i++ {
		c := str[i]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'z':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'Z':
			d = int(c-'A') + 10
		default:
			L.Push(lua.LNil)
			return 1
		}
		if d >= base {
			L.Push(lua.LNil)
			return 1
		}
		digit := uint64(d)
		if n > cutoff || (n == cutoff && digit > lastDigit) {
			overflow = true
		} else if !overflow {
			n = n*radix + digit
		}
	}
	if overflow {
		n = maxValue
	} else if neg {
		n = -n & maxValue
	}
	L.Push(lua.LNumber(n))
	return 1
}

// collectgarbage("count") returns KiB. Lua's GC controls return zero under Go's collector.
func baseCollectGarbage(L *lua.LState) int {
	opt := L.OptString(1, "collect")
	switch opt {
	case "count":
		samples := [...]metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		metrics.Read(samples[:])
		L.Push(lua.LNumber(float64(samples[0].Value.Uint64()) / 1024))
	case "collect", "step", "stop", "restart", "setpause", "setstepmul":
		L.Push(lua.LNumber(0))
	default:
		L.ArgError(1, "invalid option '"+opt+"'")
	}
	return 1
}

// Even with a nonpositive limit, Lua validates gsub arguments without compiling the pattern.
func gsubNone(L *lua.LState) int {
	src := L.CheckString(1)
	L.CheckString(2)
	L.CheckTypes(3, lua.LTString, lua.LTTable, lua.LTFunction)
	L.Push(lua.LString(src))
	L.Push(lua.LNumber(0))
	return 2
}

// Lua 5.1 on x86-64 converts the double to a 64-bit integer before narrowing it to int32.
func luaOptInt(f float64) int32 {
	var i int64
	if f != f || f >= 1<<63 || f < -(1<<63) {
		i = math.MinInt64
	} else {
		i = int64(f)
	}
	return int32(i)
}
