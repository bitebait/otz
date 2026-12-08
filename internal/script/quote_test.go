// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestAddQuotedMatchesLua51(t *testing.T) {
	raw, err := os.ReadFile("testdata/addquoted_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	cases := addQuotedProbes
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("%d lines in the golden file, %d cases", len(lines), len(cases))
	}
	for i, s := range cases {
		got := ""
		for _, b := range []byte(addQuoted(s)) {
			got += strings.ToLower(string("0123456789abcdef"[b>>4])) + string("0123456789abcdef"[b&15])
		}
		if want := strings.SplitN(lines[i], "\t", 2)[1]; got != want {
			t.Errorf("case %d (%q): addQuoted = %s\n   Lua 5.1 %%q       = %s", i, s, got, want)
		}
	}
}

func TestAddQuotedRoundTripsThroughTheVM(t *testing.T) {
	w := newTestWorld(t)
	vm := w.m.Spells.Interface()
	for i, s := range addQuotedProbes {
		w.log.Reset()
		if !vm.LoadBuffer("rt = " + addQuoted(s)) {
			t.Fatalf("case %d (%q) does not compile: %s", i, s, w.log.String())
		}
		if got := lua.LVAsString(vm.State().GetGlobal("rt")); got != s {
			t.Errorf("case %d: got %q, want %q", i, got, s)
		}
	}
}

func TestStreamVariantQuotesString(t *testing.T) {
	w := newTestWorld(t)
	vm := w.m.Spells.Interface()
	for _, text := range []string{"\"", "\\", "\r", "\x00", "\xE1", "a"} {
		w.log.Reset()
		if !vm.LoadBuffer(streamVariant(luaVariant{kind: variantString, text: text}) + "\nrt = var.string") {
			t.Fatalf("%q does not compile: %s", text, w.log.String())
		}
		if got := lua.LVAsString(vm.State().GetGlobal("rt")); got != text {
			t.Errorf("variant %q returned %q", text, got)
		}
	}
}
