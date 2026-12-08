// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func FuzzLegacyNumericParsing(f *testing.F) {
	for _, s := range []string{" -017suffix", "+0", "9223372036854775808", "-9223372036854775809",
		"3.5e+2rem", "0x1p+2", "NaN", "-infinity", "İNFINITY", "\v\t"} {
		f.Add(s, int64(14))
	}
	integer := regexp.MustCompile(`^[+-]?[0-9]+`)
	decimal := regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)
	f.Fuzz(func(t *testing.T, input string, n int64) {
		if len(input) > 512 {
			t.Skip()
		}
		s := strings.TrimLeft(input, " \t\n\r\v\f")
		prefix := integer.FindString(s)
		want, _ := strconv.ParseInt(prefix, 10, 64)
		if Atoll(input) != want || Atoi(input) != int32(want) {
			t.Fatalf("integer prefix %q of %q should yield %d", prefix, input, want)
		}
		lower := ToLower(s)
		if strings.HasPrefix(lower, "+") || strings.HasPrefix(lower, "-") {
			lower = lower[1:]
		}
		got := Atof(input)
		switch {
		case strings.HasPrefix(lower, "nan"):
			if !math.IsNaN(got) {
				t.Fatalf("Atof(%q) = %v, want NaN", input, got)
			}
		case strings.HasPrefix(lower, "inf"):
			if !math.IsInf(got, 0) || math.Signbit(got) != strings.HasPrefix(s, "-") {
				t.Fatalf("Atof(%q) = %v, want signed infinity", input, got)
			}
		case !strings.HasPrefix(lower, "0x"):
			want, _ := strconv.ParseFloat(decimal.FindString(s), 64)
			if math.Float64bits(got) != math.Float64bits(want) {
				t.Fatalf("Atof(%q) = %v, want %v", input, got, want)
			}
		}
		canonical := strconv.FormatInt(n, 10)
		if got := Atof("\t" + canonical + ".5e1#"); got != Atof(canonical+".5e1") || Atof("0x1p+2#") != 4 {
			t.Fatalf("numeric suffix changed canonical decimal or hexadecimal value: %v", got)
		}
	})
}
