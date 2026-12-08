// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"testing"
)

// cppInt32 truncates toward zero and returns INT_MIN for NaN or out-of-range values.
func TestFloatToInt32ConversionMatchesPlatformOverflow(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want int32
	}{
		{0.9, 0}, {-0.9, 0}, {12.7, 12}, {-12.7, -12},
		{2147483647.9, math.MaxInt32}, {-2147483648.0, math.MinInt32}, {-2147483648.9, math.MinInt32},
		{2147483648.0, math.MinInt32}, {4294967296.0, math.MinInt32}, {1e18, math.MinInt32}, {-1e18, math.MinInt32},
		{math.Inf(1), math.MinInt32}, {math.Inf(-1), math.MinInt32}, {math.NaN(), math.MinInt32},
	} {
		if got := cppInt32(c.in); got != c.want {
			t.Errorf("cppInt32(%v) = %d, expected %d", c.in, got, c.want)
		}
	}
}
