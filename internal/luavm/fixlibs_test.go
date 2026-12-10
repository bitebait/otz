// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"runtime"
	"runtime/metrics"
	"strconv"
	"testing"
)

func evalString(t *testing.T, in *Interface, expr string) string {
	t.Helper()
	if !in.LoadBuffer("_r = tostring(" + expr + ")") {
		t.Fatalf("LoadBuffer(%q): %s", expr, in.LastError())
	}
	return in.GlobalString("_r", "?")
}

func TestStdlibFixes(t *testing.T) {
	in, _ := newTestInterface(t, "")
	maxHex, maxUnsigned, negativeFF := "ffffffffffffffff", "1.844674407371e+19", "1.844674407371e+19"
	if runtime.GOOS == "windows" || strconv.IntSize == 32 {
		maxHex, maxUnsigned, negativeFF = "ffffffff", "4294967295", "4294967041"
	}
	cases := []struct{ expr, want string }{
		{`string.upper("\233a") == "\233A"`, "true"},
		{`string.lower("\201A") == "\201a"`, "true"},
		{`#string.upper("a\233\255")`, "3"},
		{`("abc"):upper() .. ("ABC"):lower()`, "ABCabc"},
		{`tonumber("1e2")`, "100"},
		{`tonumber("  12  ")`, "12"},
		{`tonumber("0x10")`, "16"},
		{`tonumber("5.")`, "5"},
		{`tonumber(".5")`, "0.5"},
		{`tonumber("12abc")`, "nil"},
		{`tonumber("")`, "nil"},
		{`tonumber(nil)`, "nil"},
		{`tonumber("1e2", 10)`, "100"},
		{`tonumber("1.5", 10)`, "1.5"},
		{`tonumber("1.5", "1e1")`, "1.5"},
		{`tonumber(1.5, 10)`, "1.5"},
		{`tonumber(false, 10)`, "nil"},
		{`tonumber("ff", 16)`, "255"},
		{`tonumber("1_000")`, "nil"},
		{`tonumber("-0x10")`, "-16"},
		{`tonumber("0x1p4")`, "16"},
		{`tonumber("0x1.8")`, "1.5"},
		{`tonumber("0x")`, "nil"},
		{`tonumber("--1")`, "nil"},
		{`tonumber("\194\1605")`, "nil"},
		{`tonumber("\v5\f")`, "5"},
		{`tonumber("-ff", 16)`, negativeFF},
		{`tonumber("\v+ff\f", 16)`, "255"},
		{`tonumber("0xff", 16)`, "255"},
		{`tonumber("+0Xff", 16)`, "255"},
		{`tonumber("0x", 16)`, "nil"},
		{`tonumber("ff\000tail", 16)`, "255"},
		{`tonumber("\194\160ff", 16)`, "nil"},
		{`tonumber("-` + maxHex + `", 16)`, "1"},
		{`tonumber("-10000000000000000", 16)`, maxUnsigned},
		{`tonumber("10000000000000000z", 16)`, "nil"},
		{`tonumber("z", 36)`, "35"},
		{`tonumber("2", 2)`, "nil"},
		{`tonumber("10", 2)`, "2"},
		{`tonumber(7)`, "7"},
		{`collectgarbage("count") > 0`, "true"},
		{`collectgarbage("collect")`, "0"},
		{`collectgarbage()`, "0"},
	}
	for _, c := range cases {
		if got := evalString(t, in, c.expr); got != c.want {
			t.Errorf("%s = %q, want %q", c.expr, got, c.want)
		}
	}
	if in.LoadBuffer(`collectgarbage("nope")`) {
		t.Error("collectgarbage should reject an invalid option")
	}
}

func TestStringGsubNumericReplacement(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer(`
local text, count = string.gsub("x, x", "x", 360)
assert(text == "360, 360" and count == 2)
text, count = ("xx"):gsub("x", -1.2345678901234567, 1)
assert(text == "-1.2345678901235x" and count == 1)
text, count = string.gsub("xx", "y", 0)
assert(text == "xx" and count == 0)
text, count = string.gsub("xxy", "x", {x = "z"})
assert(text == "zzy" and count == 2)
text, count = ("xy"):gsub("(.)", function(c) return c:upper() end)
assert(text == "XY" and count == 2)
`) {
		t.Fatal(log.String())
	}
}

func TestStringGsubExplicitLimit(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer(`
local function check(name, text, count, ...)
  local t, c = string.gsub(...)
  assert(t == text and c == count, name .. ": " .. tostring(t) .. ", " .. tostring(c))
end
check("zero", "abc", 0, "abc", "%w", "X", 0)
check("zero limit without a match", "abc", 0, "abc", "y", "X", 0)
check("negative", "abc", 0, "abc", "%w", "X", -1)
check("large negative", "abc", 0, "abc", "%w", "X", -100)
check("positive fraction below one", "abc", 0, "abc", "%w", "X", 0.9)
check("negative fraction", "abc", 0, "abc", "%w", "X", -0.9)
check("zero as a string", "abc", 0, "abc", "%w", "X", "0")
check("one", "Xbc", 1, "abc", "%w", "X", 1)
check("truncated fraction", "Xbc", 1, "abc", "%w", "X", 1.9)
check("two", "XXc", 2, "abc", "%w", "X", 2)
check("two as a string", "XXc", 2, "abc", "%w", "X", "2")
check("more than the total", "XXX", 3, "abc", "%w", "X", 100)
check("nil limit allows all matches", "XXX", 3, "abc", "%w", "X", nil)
check("omitted limit allows all matches", "XXX", 3, "abc", "%w", "X")
check("table replacement with zero limit", "abc", 0, "abc", "%w", {a = "1"}, 0)
check("table replacement with limit one", "1bc", 1, "abc", "%w", {a = "1"}, 1)
check("anchor with zero limit", "abc", 0, "abc", "^a", "X", 0)
check("empty pattern with zero limit", "abc", 0, "abc", "", "-", 0)
check("empty pattern with limit two", "-a-bc", 2, "abc", "", "-", 2)
check("numeric input with zero limit", "123", 0, 123, "2", "X", 0)
check("numeric replacement with zero limit", "abc", 0, "abc", "b", 5, 0)
do local t, c = ("abc"):gsub("b", "X", 0) assert(t == "abc" and c == 0) end
-- Lua 5.1.5 on x86-64 narrows luaL_optint from 64-bit lua_Integer to 32-bit int.
check("2^31 wraps to -2^31", "abc", 0, "abc", "%w", "X", 2^31)
check("2^31-1 is the largest 32-bit integer", "XXX", 3, "abc", "%w", "X", 2^31 - 1)
check("-2^31", "abc", 0, "abc", "%w", "X", -2^31)
check("2^32 wraps to 0", "abc", 0, "abc", "%w", "X", 2^32)
check("1e10 wraps to 1410065408", "XXX", 3, "abc", "%w", "X", 1e10)
check("2^32+1 wraps to 1", "Xbc", 1, "abc", "%w", "X", 2^32 + 1)
check("2^33+3 wraps to 3", "XXX", 3, "abc", "%w", "X", 2^33 + 3)
check("3000000000 wraps to a negative value", "abc", 0, "abc", "%w", "X", 3000000000)
check("2^63 is outside the signed 64-bit range", "abc", 0, "abc", "%w", "X", 2^63)
check("-2^63", "abc", 0, "abc", "%w", "X", -2^63)
check("1e19 is outside the signed 64-bit range", "abc", 0, "abc", "%w", "X", 1e19)
check("inf", "abc", 0, "abc", "%w", "X", 1 / 0)
check("-inf", "abc", 0, "abc", "%w", "X", -1 / 0)
check("nan", "abc", 0, "abc", "%w", "X", 0 / 0)
check("2^31+0.5 truncates to 2^31", "abc", 0, "abc", "%w", "X", 2^31 + 0.5)
check("2^31-0.5 truncates to 2^31-1", "XXX", 3, "abc", "%w", "X", 2^31 - 0.5)
check("2147483648 as a string", "abc", 0, "abc", "%w", "X", "2147483648")
check("2^32+1 as a hexadecimal string", "Xbc", 1, "abc", "%w", "X", "0x100000001")
check("numeric string with surrounding spaces", "XXc", 2, "abc", "%w", "X", " 2 ")
-- A zero limit skips replacement and pattern compilation, so an open "(" is accepted.
local calls = 0
check("function replacement with zero limit", "abc", 0, "abc", "%w", function() calls = calls + 1 return "Z" end, 0)
assert(calls == 0)
check("unclosed pattern with zero limit", "abc", 0, "abc", "(", "X", 0)
check("function replacement with limit two", "ZZc", 2, "abc", "%w", function() calls = calls + 1 return "Z" end, 2)
assert(calls == 2)
-- A zero limit still validates arguments 1–3. An invalid fourth argument still fails.
assert(not pcall(string.gsub, "abc", "b", true, 0))
assert(not pcall(string.gsub, "abc", "b", nil, 0))
assert(not pcall(string.gsub, "abc"))
assert(not pcall(string.gsub, "abc", "b", "X", "x"))
assert(not pcall(string.gsub, "abc", "b", "X", {}))
assert(select("#", string.gsub("abc", "b", "X", 0)) == 2)
`) {
		t.Fatalf("%s\n%s", in.LastError(), log.String())
	}
}

func TestCollectGarbageDoesNotForceGoGC(t *testing.T) {
	in := New(Options{Stack: NewEnvStack(nil)})
	if !in.InitState() {
		t.Fatal("InitState failed")
	}
	t.Cleanup(in.Close)
	sample := []metrics.Sample{{Name: "/gc/cycles/forced:gc-cycles"}}
	metrics.Read(sample)
	before := sample[0].Value.Uint64()
	if err := in.L.DoString(`
		assert(collectgarbage() == 0)
		assert(collectgarbage("collect") == 0)
		assert(collectgarbage("count") > 0)
	`); err != nil {
		t.Fatal(err)
	}
	metrics.Read(sample)
	if got := sample[0].Value.Uint64(); got != before {
		t.Errorf("forced GC cycle count went from %d to %d", before, got)
	}
}
