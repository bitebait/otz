// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"cmp"
	"slices"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

// lookPositions returns n squares the player can see. Known tiles are real
// map squares. Without one, the targets stay on the same floor, at most
// 8 steps east or west and 6 north or south of the player.
func lookPositions(v *testclient.View, n int) []position.Position {
	origin := position.Position{}
	var known []position.Position
	if v != nil {
		origin = v.Pos
		for pos := range v.Tiles {
			if inClientWindow(origin, pos) {
				known = append(known, pos)
			}
		}
		slices.SortFunc(known, func(a, b position.Position) int {
			if c := cmp.Compare(a.X, b.X); c != 0 {
				return c
			}
			if c := cmp.Compare(a.Y, b.Y); c != 0 {
				return c
			}
			return cmp.Compare(a.Z, b.Z)
		})
	}
	out := make([]position.Position, 0, n)
	if len(known) > 0 {
		for len(out) < n {
			out = append(out, known[len(out)%len(known)])
		}
		return out
	}
	for dy := -6; dy <= 6 && len(out) < n; dy++ {
		for dx := -8; dx <= 8 && len(out) < n; dx++ {
			x, y := int(origin.X)+dx, int(origin.Y)+dy
			if x < 0 || y < 0 || x > 0xFFFF || y > 0xFFFF {
				continue
			}
			out = append(out, position.Position{X: uint16(x), Y: uint16(y), Z: origin.Z})
		}
	}
	return out
}

func inClientWindow(origin, pos position.Position) bool {
	if pos.Z != origin.Z {
		return false
	}
	dx := int(pos.X) - int(origin.X)
	dy := int(pos.Y) - int(origin.Y)
	return dx >= -8 && dx <= 8 && dy >= -6 && dy <= 6
}
