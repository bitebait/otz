// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestTableSerializeLua51(t *testing.T) {
	path := filepath.Join(requireReference3777(t), "data", "lib", "012-table.lua")
	in, _ := newTestInterface(t, "")
	if !in.LoadFile(path) {
		t.Fatalf("loading 012-table.lua: %s", in.LastError())
	}
	L := in.State()

	check := func(t *testing.T, code, want string) {
		t.Helper()
		if !in.LoadBuffer(code) {
			t.Fatalf("serializing: %s", in.LastError())
		}
		if got := L.GetGlobal("serialized"); got != lua.LString(want) {
			t.Errorf("bytes = % x, Lua 5.1.5 = % x", got.String(), want)
		}
	}

	for _, tc := range []struct{ name, value, want string }{
		{"newline", "a\nb", "\"a\\\nb\""},
		{"quotes", `a"b`, `"a\"b"`},
		{"backslash", `a\b`, `"a\\b"`},
		{"CR", "a\rb", `"a\rb"`},
		{"tab and raw control characters", "\t\v\f", "\"\t\v\f\""},
		{"NUL", "a\x00b", `"a\000b"`},
		{"NUL before a digit and raw bytes", "\x007\t\r\x7f\xff", `"\0007` + "\t" + `\r` + "\x7f\xff\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			L.SetGlobal("value", lua.LString(tc.value))
			check(t, `serialized = table.serialize(value)`, tc.want)
			if !in.LoadBuffer(`assert(table.unserialize(serialized) == value)`) {
				t.Errorf("reading back the string: %s", in.LastError())
			}
		})
	}

	t.Run("nested table", func(t *testing.T) {
		L.SetGlobal("key", lua.LString("k\r\n\"\\"))
		L.SetGlobal("value", lua.LString("a\nb\"c\\d\t"))
		want := `{["outer"] = {["k\r\` + "\n" + `\"\\"] = "a\` + "\n" + `b\"c\\d` + "\t" + `",},}`
		check(t, `serialized = table.serialize({outer = {[key] = value}})`, want)
		if !in.LoadBuffer(`assert(table.unserialize(serialized).outer[key] == value)`) {
			t.Errorf("reading back the table: %s", in.LastError())
		}
	})
}

func TestFormatQuoteMatchesLua51(t *testing.T) {
	dir := filepath.Join("..", "script", "testdata")
	golden, err := os.ReadFile(filepath.Join(dir, "addquoted_golden.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(golden), "\r\n", "\n"), "\n"), "\n")
	in, _ := newTestInterface(t, "")
	L := in.State()
	var got []string
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		got = append(got, L.CheckString(1))
		return 0
	}))
	if !in.LoadFile(filepath.Join(dir, "addquoted_probes.lua")) {
		t.Fatalf("running %%q probes: %s", in.LastError())
	}
	if len(got) != len(want) {
		t.Fatalf("%%q probes: %d lines, want %d", len(got), len(want))
	}
	for i, line := range want {
		if got[i] != line {
			t.Errorf("case %d: %%q = %q, Lua 5.1.5 = %q", i, got[i], line)
		}
	}
}
