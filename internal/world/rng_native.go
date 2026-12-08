// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !tfsdiff

package world

func (g *Game) randRange(lo, hi int32) int32 {
	return lo + int32(g.rnd.IntN(int(hi-lo+1)))
}

func (g *Game) randShuffle(n int, swap func(i, j int)) {
	g.rnd.Shuffle(n, swap)
}

func (g *Game) randPerm(n int) []int { return g.rnd.Perm(n) }
