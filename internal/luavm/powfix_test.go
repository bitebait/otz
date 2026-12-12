// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/ast"
	"github.com/yuin/gopher-lua/parse"

	"github.com/bitebait/otz/internal/tools"
)

func powPairs(t *testing.T) [][2]float64 {
	t.Helper()
	var out [][2]float64
	for _, x := range []float64{0.9, 1.1, 1.3, 1.7, 2.3, 3.1, 5.7, 0.35, 7.9} {
		for y := 2.0; y <= 30; y++ {
			if math.Pow(x, y) != tools.PowGlibc(x, y) {
				out = append(out, [2]float64{x, y})
			}
		}
	}
	if len(out) < 100 {
		t.Fatalf("only %d pairs where math.Pow differs from glibc; test would be empty", len(out))
	}
	return out
}

func sameBits(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

func TestPowOperatorAndMathPowUseGlibc(t *testing.T) {
	in, log := newTestInterface(t, "")
	L := in.State()
	for _, p := range powPairs(t) {
		want := tools.PowGlibc(p[0], p[1])
		L.SetGlobal("x", lua.LNumber(p[0]))
		L.SetGlobal("y", lua.LNumber(p[1]))
		for _, expr := range []string{"x ^ y", "math.pow(x, y)", "(x) ^ (y)"} {
			if got := evalNumber(t, in, expr); !sameBits(got, want) {
				t.Fatalf("%s with x=%v y=%v: %.17g [%016x], glibc %.17g [%016x]", expr, p[0], p[1], got, math.Float64bits(got), want, math.Float64bits(want))
			}
		}
		lit := func(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
		if got := evalNumber(t, in, lit(p[0])+" ^ "+lit(p[1])); !sameBits(got, want) {
			t.Fatalf("literal %s ^ %s: %.17g, glibc %.17g", lit(p[0]), lit(p[1]), got, want)
		}
	}
	if log.Len() != 0 {
		t.Errorf("log: %s", log.String())
	}
}

func TestPowOperatorShapes(t *testing.T) {
	in, log := newTestInterface(t, "")
	pow := tools.PowGlibc
	cases := []struct {
		code string
		want float64
	}{
		{"x = 2 ^ 3 ^ 2", pow(2, pow(3, 2))},
		{"x = -2 ^ 2", -pow(2, 2)},
		{"x = 2 ^ -2", pow(2, -2)},
		{"x = 2 * 3 ^ 2 + 1", 2*pow(3, 2) + 1},
		{"x = ('2') ^ '3'", 8},
		{"x = ' 0x10 ' ^ 0.5", 4},
		{"local t = {0.9 ^ 5, k = 0.9 ^ 6, [0.9 ^ 7] = 1} x = t[1] + t.k", pow(0.9, 5) + pow(0.9, 6)},
		{"local t = {} t[0.9 ^ 2] = 7 x = t[0.9 ^ 2]", 7},
		{"local function f(a, b) return a, b end x = select(2, f(1, 0.9 ^ 5))", pow(0.9, 5)},
		{"local function f() return 0.9 ^ 5 end x = f()", pow(0.9, 5)},
		{"local function f(n) return 0.9 ^ n end x = f(5)", pow(0.9, 5)},
		{"x = 0 for i = 1, 3 do x = x + 0.9 ^ i end", pow(0.9, 1) + pow(0.9, 2) + pow(0.9, 3)},
		{"x = 0 for i = 1, 2 ^ 2 do x = x + 1 end", 4},
		{"x = 0 for i = 1, 3, 2 ^ 0 do x = x + 0.9 ^ i end", pow(0.9, 1) + pow(0.9, 2) + pow(0.9, 3)},
		{"x = 0 local i = 0 while 0.9 ^ i > 0.5 do i = i + 1 end x = i", 7},
		{"x = 0 local i = 0 repeat i = i + 1 until 0.9 ^ i < 0.5 x = i", 7},
		{"x = (#{1, 2}) ^ 2", 4},
		{"local a = 2 x = a ^ a ^ a", pow(2, pow(2, 2))},
		{"x = (function(...) return select('#', ...) ^ 2 end)(1, 2, 3)", 9},
		{"x = 0 do local y = 3 ^ 2 x = y end", 9},
		{"function g(n) return 1.1 ^ n end x = g(10)", pow(1.1, 10)},
		{"local s = {} function s.m(self, n) return n ^ 2 end x = s:m(3)", 9},
		{"x = 1 if 2 ^ 3 == 8 then x = 0.9 ^ 4 else x = 0 end", pow(0.9, 4)},
	}
	for _, c := range cases {
		if !in.LoadBuffer(c.code) {
			t.Fatalf("%q: %s", c.code, in.LastError())
		}
		if got := in.GlobalDouble("x", -12345); !sameBits(got, c.want) {
			t.Errorf("%q = %.17g, want %.17g", c.code, got, c.want)
		}
	}
	if log.Len() != 0 {
		t.Errorf("log: %s", log.String())
	}
}

func TestPowOperatorMetamethodAndErrors(t *testing.T) {
	in, _ := newTestInterface(t, "")
	if !in.LoadBuffer(`
		local mt = {__pow = function(a, b) return "mm" end}
		viaLeft = setmetatable({}, mt) ^ 2
		viaRight = 2 ^ setmetatable({}, mt)
		ok1, err1 = pcall(function() return nil ^ 2 end)
		ok2, err2 = pcall(function()
			local v = {}
			return 2 ^ v
		end)
		ok3, err3 = pcall(function() return "abc" ^ 2 end)
		ok4, err4 = pcall(math.pow, "x", 2)
	`) {
		t.Fatal(in.LastError())
	}
	g := in.State().GetGlobal
	if g("viaLeft").String() != "mm" || g("viaRight").String() != "mm" {
		t.Errorf("__pow: %v %v", g("viaLeft"), g("viaRight"))
	}
	for _, c := range []struct{ ok, err, typ, line string }{
		{"ok1", "err1", "nil", ":5:"}, {"ok2", "err2", "table", ":8:"}, {"ok3", "err3", "string", ":10:"},
	} {
		if g(c.ok) != lua.LFalse || !strings.Contains(g(c.err).String(), "attempt to perform arithmetic on a "+c.typ+" value") ||
			!strings.Contains(g(c.err).String(), c.line) {
			t.Errorf("%s: %v %v", c.ok, g(c.ok), g(c.err))
		}
	}
	if g("ok4") != lua.LFalse || !strings.Contains(g("err4").String(), "number expected") {
		t.Errorf("math.pow(\"x\", 2): %v %v", g("ok4"), g("err4"))
	}
}

func TestPowLoadersUseGlibc(t *testing.T) {
	in, _ := newTestInterface(t, "")
	want := tools.PowGlibc(0.9, 5)
	dir := t.TempDir()
	file := filepath.Join(dir, "p.lua")
	if err := os.WriteFile(file, []byte("#!/usr/bin/lua\nreturn 0.9 ^ 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.lua")
	if err := os.WriteFile(bad, []byte("x = = 1"), 0o600); err != nil {
		t.Fatal(err)
	}
	in.State().SetGlobal("file", lua.LString(file))
	in.State().SetGlobal("bad", lua.LString(bad))
	in.State().SetGlobal("missing", lua.LString(filepath.Join(dir, "missing file.lua")))
	if !in.LoadBuffer(`
		a = loadstring("return 0.9 ^ 5")()
		local parts = {"return 0.9 ", "^ 5", nil}
		local i = 0
		b = load(function() i = i + 1 return parts[i] end)()
		c = loadfile(file)()
		d = dofile(file)
		e1, e2 = loadstring("x = = 1", "chunk")
		f1, f2 = loadfile(missing)
		g1, g2 = loadfile(bad)
		ok, err = pcall(dofile, missing)
		h = loadstring("return 1 ^ 2 + 0.9 ^ 5")()
	`) {
		t.Fatal(in.LastError())
	}
	g := in.State().GetGlobal
	for _, name := range []string{"a", "b", "c", "d"} {
		if got := float64(g(name).(lua.LNumber)); !sameBits(got, want) {
			t.Errorf("%s = %.17g, want %.17g", name, got, want)
		}
	}
	if got := float64(g("h").(lua.LNumber)); !sameBits(got, 1+want) {
		t.Errorf("h = %.17g", got)
	}
	if g("e1") != lua.LNil || !strings.HasPrefix(g("e2").String(), "chunk line:1") {
		t.Errorf("loadstring with an error: %v %v", g("e1"), g("e2"))
	}
	if g("f1") != lua.LNil || !strings.HasPrefix(g("f2").String(), "can not open file: ") {
		t.Errorf("loadfile with a missing file: %v %v", g("f1"), g("f2"))
	}
	if g("g1") != lua.LNil || !strings.Contains(g("g2").String(), "bad.lua line:1") {
		t.Errorf("loadfile with an error: %v %v", g("g1"), g("g2"))
	}
	if g("ok") != lua.LFalse {
		t.Errorf("dofile should fail for a missing file: %v %v", g("ok"), g("err"))
	}
}

func TestPowPartySpellsManaFormula(t *testing.T) {
	partyDir := filepath.Join(requireReference3777(t), "data", "spells", "scripts", "party")
	re := regexp.MustCompile(`local mana = (math\.ceil\(\(0\.9 \^ \(tmp - 1\) \* config\.baseMana\) \* tmp\))`)
	in, log := newTestInterface(t, "")
	n, differing := 0, 0
	for _, name := range []string{"heal", "train", "protect", "enchant"} {
		src, err := os.ReadFile(filepath.Join(partyDir, name+".lua"))
		if err != nil {
			t.Fatal(err)
		}
		m := re.FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s.lua: formula changed", name)
		}
		base := regexp.MustCompile(`baseMana = (\d+)`).FindSubmatch(src)
		baseMana, _ := strconv.ParseFloat(string(base[1]), 64)
		for tmp := 2.0; tmp <= 40; tmp++ {
			in.State().SetGlobal("tmp", lua.LNumber(tmp))
			in.State().SetGlobal("config", func() *lua.LTable {
				c := in.State().NewTable()
				c.RawSetString("baseMana", lua.LNumber(baseMana))
				return c
			}())
			got := evalNumber(t, in, string(m[1]))
			want := math.Ceil((tools.PowGlibc(0.9, tmp-1) * baseMana) * tmp)
			if got != want {
				t.Errorf("%s tmp=%v: %v, glibc %v", name, tmp, got, want)
			}
			if raw := evalNumber(t, in, "0.9 ^ (tmp - 1)"); !sameBits(raw, tools.PowGlibc(0.9, tmp-1)) {
				t.Errorf("%s tmp=%v: 0.9 ^ (tmp - 1) = %.17g, glibc %.17g", name, tmp, raw, tools.PowGlibc(0.9, tmp-1))
			}
			if name == "heal" && math.Pow(0.9, tmp-1) != tools.PowGlibc(0.9, tmp-1) {
				differing++
			}
			n++
		}
	}
	if differing < 30 {
		t.Errorf("math.Pow should differ from glibc for almost every group size: %d", differing)
	}
	if n != 4*39 || log.Len() != 0 {
		t.Errorf("cases %d, log %s", n, log.String())
	}
}

func TestRewritePowCountsEveryOperator(t *testing.T) {
	for _, c := range []struct {
		src string
		n   int
	}{
		{"x = 1 + 2", 0},
		{"x = a ^ b", 1},
		{"x = a ^ b ^ c", 2},
		{"x = {a ^ 2, [b ^ 3] = c ^ 4}", 3},
		{"local function f() return a ^ 2 end return f(b ^ 3)", 2},
		{"for i = a ^ 1, b ^ 2, c ^ 3 do end", 3},
		{"x = '^'  y = [[a ^ b]]  -- a ^ b", 0},
	} {
		chunk, err := parseForTest(c.src)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, got := rewriteBufferConstants(chunk, 0); got != c.n {
			t.Errorf("%q: %d replacements, want %d", c.src, got, c.n)
		}
	}
}

func parseForTest(src string) ([]ast.Stmt, error) { return parse.Parse(strings.NewReader(src), "test") }

func TestPowLua51VisibilityAndErrors(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadFile("testdata/pow_lua51.lua") {
		t.Fatalf("%s\n%s", in.LastError(), log)
	}
}

func TestLuaPopStringCutsAtNUL(t *testing.T) {
	if s := ToString(lua.LString("antes\x00depois")); s != "antes" {
		t.Fatalf("popString = %q", s)
	}
	in, log := newTestInterface(t, "")
	if in.LoadBuffer(`error("antes\000depois", 0)`) || !strings.HasSuffix(log.String(), "Description: \nantes\n") {
		t.Fatalf("Lua error: %q", log)
	}
}
