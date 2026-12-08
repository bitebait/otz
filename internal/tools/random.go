// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"math"
	"math/rand/v2"
)

// Distribution selects how values are sampled within a random range.
type Distribution int

const (
	DistroUniform Distribution = iota
	DistroSquare
	DistroNormal
)

// Rand24b returns an unsigned random value with 24 bits.
func Rand24b() uint32 { return rand.Uint32() & 0xFFFFFF }

func boxMuller(m, s float32) float32 {
	for {
		x1 := 2.0*rand.Float64() - 1.0
		x2 := 2.0*rand.Float64() - 1.0
		w := x1*x1 + x2*x2
		if w >= 1.0 || w == 0 {
			continue
		}
		w = math.Sqrt((-2.0 * math.Log(w)) / w)
		return m + float32(x1*w)*s
	}
}

// RandomRange samples an integer between the inclusive bounds using the selected distribution.
func RandomRange(lowest, highest int32, kind Distribution) int32 {
	if value, ok := diffRange(lowest, highest, kind); ok {
		return value
	}
	if highest == lowest {
		return lowest
	}
	if lowest > highest {
		lowest, highest = highest, lowest
	}
	switch kind {
	case DistroUniform:
		return lowest + int32(Rand24b())%(highest-lowest+1)
	case DistroNormal:
		v := boxMuller(0.5, 0.25)
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		return lowest + int32(float32(highest-lowest)*v)
	}
	const randMax = 16777216
	return lowest + int32(float32(highest-lowest)*float32(1.0-math.Sqrt(float64(float32(Rand24b())/randMax))))
}
