// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestLibmGlibcEdges(t *testing.T) {
	in, _ := newTestInterface(t, "")
	L := in.State()
	m := L.GetGlobal("math").(*lua.LTable)

	cases := []struct {
		name string
		x    uint64
		want uint64
	}{
		{"asin", 0x3feffffcd7b287d0, 0x3ff91adfc4387366},
		{"acos", 0x3fefff804477fc1c, 0x3f869a97d6edd649},
		{"asin", 0x3feffffffffffffe, 0x3ff921fb4e9c057f},
		{"acos", 0x3feffffffffffffe, 0x3e56a09e667f3bcd},
		{"asin", 0xbfeffffffffffffe, 0xbff921fb4e9c057f},
		{"acos", 0xbfeffffffffffffe, 0x400921fb5170194b},
		{"asin", 0x3ff0000000000000, 0x3ff921fb54442d18},
		{"acos", 0x3ff0000000000000, 0x0000000000000000},
		{"asin", 0x8000000000000000, 0x8000000000000000},
		{"asin", 0x8000000000000001, 0x8000000000000001},
		{"acos", 0x8000000000000000, 0x3ff921fb54442d18},
		{"asin", 0x3ff0000000000001, 0x7ff8000000000000},
		{"acos", 0xbff0000000000001, 0x7ff8000000000000},
		{"asin", 0x7ff0000000000000, 0x7ff8000000000000},
		{"acos", 0x7ff8000000000000, 0x7ff8000000000000},
	}
	for _, c := range cases {
		got := libmCall(t, L, m, c.name, c.x)
		if d := libmULP(got, c.want); d > 2 {
			t.Errorf("%s(%016x) = %016x, glibc %016x (%d ULP)", c.name, c.x, got, c.want, d)
		}
	}
	if err := L.DoString(`
		assert(math.asin("0.5") == math.asin(0.5))
		assert(math.acos("0.5") == math.acos(0.5))
		assert(not pcall(math.asin, false))
		assert(not pcall(math.acos))
	`); err != nil {
		t.Fatal(err)
	}
}

func TestLibmGlibcOracle(t *testing.T) {
	path := os.Getenv("LIBM_ORACLE")
	if path == "" {
		t.Skip("LIBM_ORACLE is unset. See TestLibmReport")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	in, _ := newTestInterface(t, "")
	L := in.State()
	m := L.GetGlobal("math").(*lua.LTable)
	count := map[string]int{}
	worst := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, values, _ := strings.Cut(sc.Text(), " ")
		if name != "asin" && name != "acos" {
			continue
		}
		input, result, _ := strings.Cut(values, " ")
		x, inputErr := strconv.ParseUint(input, 16, 64)
		want, resultErr := strconv.ParseUint(result, 16, 64)
		if inputErr != nil || resultErr != nil {
			t.Fatalf("invalid oracle line %q", sc.Text())
		}
		got := libmCall(t, L, m, name, x)
		d := libmULP(got, want)
		if d > 2 {
			t.Fatalf("%s(%016x) = %016x, glibc %016x (%d ULP)", name, x, got, want, d)
		}
		worst[name] = max(worst[name], d)
		count[name]++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"asin", "acos"} {
		if count[name] == 0 {
			t.Fatalf("oracle lacks %s", name)
		}
		t.Logf("%s: %d cases, maximum of %d ULP", name, count[name], worst[name])
	}
}

func libmCall(t *testing.T, L *lua.LState, m *lua.LTable, name string, input uint64) uint64 {
	t.Helper()
	L.Push(m.RawGetString(name))
	L.Push(lua.LNumber(math.Float64frombits(input)))
	if err := L.PCall(1, 1, nil); err != nil {
		t.Fatal(err)
	}
	got := float64(L.Get(-1).(lua.LNumber))
	L.Pop(1)
	return math.Float64bits(got)
}

func libmULP(got, want uint64) uint64 {
	x, y := math.Float64frombits(got), math.Float64frombits(want)
	if got == want || math.IsNaN(x) && math.IsNaN(y) {
		return 0
	}
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) ||
		x == 0 || y == 0 || math.Signbit(x) != math.Signbit(y) {
		return math.MaxUint64
	}
	return max(got, want) - min(got, want)
}
