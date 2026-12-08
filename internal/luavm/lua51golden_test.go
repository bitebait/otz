// SPDX-License-Identifier: GPL-3.0-or-later

// Generate the golden file from this package directory with lua5.1 testdata/lua51_probes.lua > testdata/lua51_golden.txt.
// The test rejects both new divergences and stale entries in lua51_known_diffs.txt.

package luavm

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

var reAddr = regexp.MustCompile(`0x[0-9a-f]+`)
var reNaNSign = regexp.MustCompile(`^(OK (?:number|string):)-nan$`)

type probeRow struct{ src, result string }

func readRows(t *testing.T, path string) []probeRow {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []probeRow
	for _, line := range strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			t.Fatalf("%s: invalid line %q", path, line)
		}
		rows = append(rows, probeRow{src: f[1], result: reAddr.ReplaceAllString(f[2], "0xADDR")})
	}
	return rows
}

func TestLua51Golden(t *testing.T) {
	golden := readRows(t, "testdata/lua51_golden.txt")

	known := map[string]string{}
	raw, err := os.ReadFile("testdata/lua51_known_diffs.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.SplitN(line, "\t", 2)
		if len(f) != 2 {
			t.Fatalf("known_diffs: invalid line %q", line)
		}
		known[f[1]] = f[0]
	}

	in, log := newTestInterface(t, "")
	var out strings.Builder
	in.L.SetGlobal("print", in.L.NewFunction(func(L *lua.LState) int {
		parts := make([]string, 0, L.GetTop())
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, L.ToStringMeta(L.Get(i)).String())
		}
		out.WriteString(strings.Join(parts, "\t") + "\n")
		return 0
	}))
	if !in.LoadFile("testdata/lua51_probes.lua") {
		t.Fatalf("%s\n%s", in.LastError(), log.String())
	}
	got := readRowsFromString(t, out.String())
	if len(got) != len(golden) {
		t.Fatalf("gopher-lua ran %d probes, golden file has %d", len(got), len(golden))
	}

	var fresh, fixed []string
	seen := map[string]bool{}
	for i, g := range golden {
		if got[i].src != g.src {
			t.Fatalf("probe %d: different source (%q × %q), regenerate the golden file", i+1, got[i].src, g.src)
		}
		seen[g.src] = true
		// The sign of a NaN produced by arithmetic can vary by architecture.
		same := reNaNSign.ReplaceAllString(got[i].result, "${1}nan") == reNaNSign.ReplaceAllString(g.result, "${1}nan")
		cat, isKnown := known[g.src]
		switch {
		case !same && !isKnown:
			fresh = append(fresh, "?\t"+g.src+"\n\t\t5.1:    "+g.result+"\n\t\tgopher: "+got[i].result)
		case same && isKnown:
			fixed = append(fixed, cat+"\t"+g.src)
		}
	}
	for src := range known {
		if !seen[src] {
			fixed = append(fixed, "(sonda inexistente)\t"+src)
		}
	}
	sort.Strings(fixed)
	if len(fresh) > 0 {
		t.Errorf("%d new differences from Lua 5.1 (add them to the list with a category):\n%s", len(fresh), strings.Join(fresh, "\n"))
	}
	if len(fixed) > 0 {
		t.Errorf("%d listed differences no longer occur (remove them from testdata/lua51_known_diffs.txt):\n%s", len(fixed), strings.Join(fixed, "\n"))
	}
}

func readRowsFromString(t *testing.T, s string) []probeRow {
	t.Helper()
	dir := t.TempDir()
	p := dir + "/got.txt"
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	return readRows(t, p)
}
