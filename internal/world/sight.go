// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/position"

// The sight ray excludes its endpoints.
func (g *Game) checkSightLine(from, to position.Position) bool {
	start := [3]int32{int32(from.X), int32(from.Y), int32(from.Z)}
	end := [3]int32{int32(to.X), int32(to.Y), int32(to.Z)}
	dx, dy, dz := abs32(start[0]-end[0]), abs32(start[1]-end[1]), abs32(start[2]-end[2])
	max, dir := dx, 0
	if dy > max {
		max, dir = dy, 1
	}
	if dz > max {
		dir = 2
	}
	switch dir {
	case 1:
		start[0], start[1] = start[1], start[0]
		end[0], end[1] = end[1], end[0]
		dx, dy = dy, dx
	case 2:
		start[0], start[2] = start[2], start[0]
		end[0], end[2] = end[2], end[0]
		dx, dz = dz, dx
	}
	step := func(a, b int32) int32 {
		if a < b {
			return 1
		}
		return -1
	}
	sx, sy, sz := step(start[0], end[0]), step(start[1], end[1]), step(start[2], end[2])
	var ey, ez int32
	x, y, z := start[0], start[1], start[2]
	var lastrx, lastry, lastrz int32
	for ; x != end[0]+sx; x += sx {
		var rx, ry, rz int32
		switch dir {
		case 1:
			rx, ry, rz = y, x, z
		case 2:
			rx, ry, rz = z, y, x
		default:
			rx, ry, rz = x, y, z
		}
		if lastrx == 0 && lastry == 0 && lastrz == 0 {
			lastrx, lastry, lastrz = rx, ry, rz
		}
		atTo := int32(to.X) == rx && int32(to.Y) == ry && int32(to.Z) == rz
		atFrom := int32(from.X) == rx && int32(from.Y) == ry && int32(from.Z) == rz
		if lastrz != rz || (!atTo && !atFrom) {
			if lastrz != rz && g.Map.GetTile(lastrx, lastry, min(lastrz, rz)) != nil {
				return false
			}
			lastrx, lastry, lastrz = rx, ry, rz
			if t := g.Map.GetTile(rx, ry, rz); t != nil && t.hasProperty(BLOCKPROJECTILE) {
				return false
			}
		}
		ey += dy
		ez += dz
		if 2*ey >= dx {
			y += sy
			ey -= dx
		}
		if 2*ez >= dx {
			z += sz
			ez -= dx
		}
	}
	return true
}

func (g *Game) isSightClear(from, to position.Position, floorCheck bool) bool {
	if floorCheck && from.Z != to.Z {
		return false
	}
	return g.checkSightLine(from, to) || g.checkSightLine(to, from)
}

func (g *Game) canThrowObjectTo(from, to position.Position, checkLineOfSight bool, rangeX, rangeY int32) bool {
	if (from.Z >= 8 && to.Z < 8) || (to.Z >= 8 && from.Z < 8) {
		return false
	}
	dx, dy, dz := abs32(int32(from.X)-int32(to.X)), abs32(int32(from.Y)-int32(to.Y)), abs32(int32(from.Z)-int32(to.Z))
	if dz > 2 || dx-dz > rangeX || dy-dz > rangeY {
		return false
	}
	if !checkLineOfSight {
		return true
	}
	return g.isSightClear(from, to, false)
}

const (
	maxClientRangeX = maxClientViewportX
	maxClientRangeY = maxClientViewportY
)
