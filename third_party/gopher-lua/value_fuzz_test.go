package lua

import (
	"fmt"
	"math"
	"strconv"
	"testing"
)

func FuzzLNumberFormat(f *testing.F) {
	for _, n := range []float64{
		0, math.Copysign(0, -1), 42, -1.25, 1e14,
		math.SmallestNonzeroFloat64, math.MaxFloat64,
		math.Inf(1), math.Inf(-1), math.NaN(), math.Copysign(math.NaN(), -1),
	} {
		f.Add(math.Float64bits(n))
	}
	f.Fuzz(func(t *testing.T, bits uint64) {
		n := math.Float64frombits(bits)
		value := LNumber(n)
		luaText := value.String()
		for _, tc := range []struct {
			format string
			want   string
		}{
			{"%s", luaText},
			{"%v", luaText},
			{"%q", strconv.Quote(luaText)},
			{"%+18.6g", fmt.Sprintf("%+18.6g", n)},
			{"%d", fmt.Sprintf("%d", int64(n))},
			{"%i", fmt.Sprintf("%d", int64(n))},
		} {
			if got := fmt.Sprintf(tc.format, value); got != tc.want {
				t.Errorf("format %q for bits %016x = %q, want %q", tc.format, bits, got, tc.want)
			}
		}
	})
}
