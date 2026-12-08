// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "math"

// cppInt32 matches x86 conversion, rounding toward zero and returning INT_MIN for NaN or overflow.
func cppInt32(f float64) int32 {
	if f != f || f >= 2147483648.0 || f < -2147483648.0 {
		return math.MinInt32
	}
	return int32(f)
}

// cppUint32 takes the low 32 bits of the x86 signed 64-bit conversion, including zero for NaN or overflow.
func cppUint32(f float64) uint32 {
	if f != f || f >= 9223372036854775808.0 || f < -9223372036854775808.0 {
		return 0
	}
	return uint32(int64(f))
}
