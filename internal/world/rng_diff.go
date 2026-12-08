// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsdiff

package world

import "github.com/bitebait/otz/internal/tools"

func (g *Game) randRange(lo, hi int32) int32 {
	if rng, err := tools.DiffRNGFromEnv(); err == nil {
		if value, ok := rng.Range(lo, hi, tools.DistroUniform); ok {
			return value
		}
	}
	return lo + int32(g.rnd.IntN(int(hi-lo+1)))
}

func (g *Game) randShuffle(n int, swap func(i, j int)) {
	if rng, err := tools.DiffRNGFromEnv(); err == nil && rng.Shuffle(n, swap) {
		return
	}
	g.rnd.Shuffle(n, swap)
}

func (g *Game) randPerm(n int) []int {
	rng, err := tools.DiffRNGFromEnv()
	if err != nil || !rng.Enabled() {
		return g.rnd.Perm(n)
	}
	perm := make([]int, n)
	for i := range perm {
		perm[i] = i
	}
	rng.Shuffle(n, func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
	return perm
}
