// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

type numfmtRow struct{ lit, want string }

func readNumfmtGolden(t *testing.T) []numfmtRow {
	t.Helper()
	raw, err := os.ReadFile("testdata/numfmt_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	var rows []numfmtRow
	for _, line := range strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 2 {
			t.Fatalf("invalid line %q", line)
		}
		rows = append(rows, numfmtRow{f[0], f[1]})
	}
	return rows
}

func parseNumfmtLiteral(t *testing.T, lit string) float64 {
	t.Helper()
	switch lit {
	case "inf":
		return math.Inf(1)
	case "-inf":
		return math.Inf(-1)
	case "nan":
		return math.NaN()
	}
	f, err := strconv.ParseFloat(lit, 64)
	if err != nil {
		t.Fatalf("literal %q: %v", lit, err)
	}
	return f
}

func TestNumberToTextMatchesLua51(t *testing.T) {
	rows := readNumfmtGolden(t)
	if len(rows) < 500 {
		t.Fatalf("golden file is too short: %d lines", len(rows))
	}
	in, _ := newTestInterface(t, "")
	L := in.L
	for _, r := range rows {
		f := parseNumfmtLiteral(t, r.lit)
		if got := lua.LNumber(f).String(); got != r.want {
			t.Errorf("LNumber(%s).String() = %q, Lua 5.1 returns %q", r.lit, got, r.want)
		}
		if got := FormatNumber(f); got != r.want {
			t.Errorf("FormatNumber(%s) = %q, Lua 5.1 returns %q", r.lit, got, r.want)
		}
		if got := fmt.Sprint(lua.LNumber(f)); got != r.want {
			t.Errorf("fmt.Sprint(LNumber(%s)) = %q, Lua 5.1 returns %q", r.lit, got, r.want)
		}
		if got := lua.LVAsString(lua.LNumber(f)); got != r.want {
			t.Errorf("LVAsString(%s) = %q, Lua 5.1 returns %q", r.lit, got, r.want)
		}
	}

	L.SetGlobal("rows", lua.LNil)
	tbl := L.NewTable()
	for _, r := range rows {
		f := parseNumfmtLiteral(t, r.lit)
		row := L.NewTable()
		row.Append(lua.LNumber(f))
		row.Append(lua.LString(r.want))
		row.Append(lua.LString(r.lit))
		tbl.Append(row)
	}
	L.SetGlobal("rows", tbl)
	if !in.LoadBuffer(`
local bad = {}
for i, row in ipairs(rows) do
  local n, want, lit = row[1], row[2], row[3]
  local got = { tostring(n), n .. "", string.format("%s", n), table.concat({n}), string.rep(n, 1), (string.gsub("a", "a", n)) }
  for k = 1, #got do
    if got[k] ~= want then bad[#bad + 1] = lit .. "#" .. k .. ": " .. got[k] .. " (5.1: " .. want .. ")" end
  end
end
_bad = table.concat(bad, "\n")
`) {
		t.Fatal(in.LastError())
	}
	if bad := in.GlobalString("_bad", "?"); bad != "" {
		t.Fatalf("Lua paths differ from 5.1.5:\n%s", bad)
	}
}

func TestNumberToTextNaNAndZeroSign(t *testing.T) {
	neg := math.Copysign(math.NaN(), -1)
	cases := []struct {
		f    float64
		want string
	}{
		{math.NaN(), "nan"}, {neg, "-nan"}, {math.Inf(1), "inf"}, {math.Inf(-1), "-inf"},
		{math.Copysign(0, -1), "-0"}, {0, "0"}, {1e14, "1e+14"}, {99999999999999, "99999999999999"},
		{10.0 / 3, "3.3333333333333"}, {1e-5, "1e-05"}, {2.5, "2.5"}, {-7, "-7"},
	}
	for _, c := range cases {
		if got := lua.LNumber(c.f).String(); got != c.want {
			t.Errorf("String(%v) = %q, want %q", c.f, got, c.want)
		}
		if got := FormatNumber(c.f); got != c.want {
			t.Errorf("FormatNumber(%v) = %q, want %q", c.f, got, c.want)
		}
	}
	in, _ := newTestInterface(t, "")
	for _, expr := range []string{
		`(function() local z = 0 return z / z end)()`,
		`(function() local h = 1 / 0 return h - h end)()`,
	} {
		got := evalString(t, in, `(function(n) return tostring(n) .. "|" .. tostring(-n) end)(`+expr+`)`)
		if got != "nan|-nan" && got != "-nan|nan" {
			t.Errorf("%s and its negation = %q, want NaNs with opposite signs", expr, got)
		}
	}
	for expr, want := range map[string]string{
		`(function() local z = 0 return -z end)()`:                 "-0",
		`(function() local h = 1 / 0 return h .. "|" .. -h end)()`: "inf|-inf",
		`1e15 .. ""`: "1e+15",
		`(function() local n = 10 / 3 return n .. "" end)()`: "3.3333333333333",
		`table.concat({1e14, 1e13, 123456789012345}, " ")`:   "1e+14 10000000000000 1.2345678901234e+14",
		`string.format("%s %s", 2 ^ 53, 1 / 3)`:              "9.007199254741e+15 0.33333333333333",
		`tostring(2147483648) .. tostring(-2147483649)`:      "2147483648-2147483649",
		`tostring(268435456) .. "," .. tostring(4294967295)`: "268435456,4294967295",
	} {
		if got := evalString(t, in, expr); got != want {
			t.Errorf("%s = %q, want %q", expr, got, want)
		}
	}
}

func TestNumberFormatVerbsUnchanged(t *testing.T) {
	n := lua.LNumber(10.0 / 3)
	for format, want := range map[string]string{
		"%s": "3.3333333333333", "%v": "3.3333333333333", "%.3f": "3.333", "%d": "3", "%8.2f": "    3.33", "%g": "3.3333333333333335",
	} {
		if got := fmt.Sprintf(format, n); got != want {
			t.Errorf("Sprintf(%q) = %q, want %q", format, got, want)
		}
	}
	if got := fmt.Sprintf("%5v|%v", lua.LNumber(7), lua.LNumber(7)); got != "    7|7" {
		t.Errorf("%%5v and %%v = %q", got)
	}
}
