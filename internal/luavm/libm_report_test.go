// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"bufio"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestLibmReport compares Lua math with glibc. sqrt and fmod must match bit for bit.
//
//	d=$(mktemp -d -p ~)
//	gcc -O2 -o "$d/oracle" internal/luavm/testdata/libm_oracle.c -lm
//	"$d/oracle" > "$d/libm.txt"
//	LIBM_ORACLE="$d/libm.txt" go test ./internal/luavm -run LibmReport -v
func TestLibmReport(t *testing.T) {
	path := os.Getenv("LIBM_ORACLE")
	if path == "" {
		t.Skip("LIBM_ORACLE is unset. See the instructions in the test comment")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in, _ := newTestInterface(t, "")
	L := in.State()
	mathTable := L.GetGlobal("math").(*lua.LTable)
	total, diff, maxULP := map[string]int{}, map[string]int{}, map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		name := fields[0]
		var args []float64
		for _, h := range fields[1 : len(fields)-1] {
			u, _ := strconv.ParseUint(h, 16, 64)
			args = append(args, math.Float64frombits(u))
		}
		wantBits, _ := strconv.ParseUint(fields[len(fields)-1], 16, 64)
		want := math.Float64frombits(wantBits)
		L.Push(mathTable.RawGetString(name))
		for _, a := range args {
			L.Push(lua.LNumber(a))
		}
		if err := L.PCall(len(args), 1, nil); err != nil {
			t.Fatal(err)
		}
		got := float64(L.Get(-1).(lua.LNumber))
		L.Pop(1)
		total[name]++
		if math.Float64bits(got) == wantBits || math.IsNaN(got) && math.IsNaN(want) {
			continue
		}
		diff[name]++
		d := math.Float64bits(got) - wantBits
		if math.Float64bits(got) < wantBits {
			d = wantBits - math.Float64bits(got)
		}
		maxULP[name] = max(maxULP[name], d)
	}
	var names []string
	for n := range total {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("%-6s %7d cases, %6d differ (%.2f%%), maximum %d ULP", n, total[n], diff[n], 100*float64(diff[n])/float64(total[n]), maxULP[n])
	}
	for _, n := range []string{"sqrt", "fmod"} {
		if total[n] == 0 || diff[n] != 0 {
			t.Errorf("math.%s should match libm exactly: %d of %d differ", n, diff[n], total[n])
		}
	}
}
