// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"os"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func runSortProbes(t *testing.T, mutate func(*lua.LState), mustLoad bool) []string {
	t.Helper()
	in, log := newTestInterface(t, "")
	if mutate != nil {
		mutate(in.L)
	}
	var out strings.Builder
	in.L.SetGlobal("print", in.L.NewFunction(func(L *lua.LState) int {
		parts := make([]string, 0, L.GetTop())
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, L.ToStringMeta(L.Get(i)).String())
		}
		out.WriteString(strings.Join(parts, "\t") + "\n")
		return 0
	}))
	if !in.LoadFile("testdata/sort_probes.lua") && mustLoad {
		t.Fatalf("%s\n%s", in.LastError(), log.String())
	}
	_ = log
	return strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
}

func TestTableSortGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/sort_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	got := runSortProbes(t, nil, true)
	if len(got) != len(want) {
		t.Fatalf("%d lines, golden file has %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("probe %d\n  5.1.5: %s\n  port:  %s", i+1, want[i], got[i])
		}
	}
}

func TestTableSortGopherNativeDiffers(t *testing.T) {
	raw, err := os.ReadFile("testdata/sort_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	native := lua.NewState()
	defer native.Close()
	lua.OpenTable(native)
	nativeSort := native.GetField(native.GetGlobal("table"), "sort")
	got := runSortProbes(t, func(L *lua.LState) {
		L.SetField(L.GetGlobal("table"), "sort", L.NewFunction(nativeSort.(*lua.LFunction).GFunction))
	}, false)
	diff := 0
	for i := range want {
		if i < len(got) && got[i] != want[i] {
			diff++
		}
	}
	if diff == 0 && len(got) == len(want) {
		t.Fatal("gopher-lua and Lua 5.1 sorted identically; test cannot distinguish auxsort")
	}
	t.Logf("gopher-lua sort differs from Lua 5.1 in %d of %d probes", diff, len(want))
}

func TestTableSortArgs(t *testing.T) {
	in, log := newTestInterface(t, "")
	if !in.LoadBuffer(`
local ok1 = pcall(table.sort)
local ok2 = pcall(table.sort, 5)
local ok3 = pcall(table.sort, {2, 1}, 5)
local ok4, e4 = pcall(table.sort, {2, 1}, nil)
local t = {3, 1, 2}
local r = table.sort(t, function(a, b) return a > b end)
result = tostring(ok1) .. tostring(ok2) .. tostring(ok3) .. tostring(ok4) .. tostring(r) .. table.concat(t, ",")
`) {
		t.Fatalf("%s\n%s", in.LastError(), log.String())
	}
	if got := lua.LVAsString(in.L.GetGlobal("result")); got != "falsefalsefalsetruenil3,2,1" {
		t.Fatalf("got %q", got)
	}
}
