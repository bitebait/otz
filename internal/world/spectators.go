// SPDX-License-Identifier: GPL-3.0-or-later

// Keep arrival order within each 8×8 leaf and scan leaves in original order for packet delivery.

package world

import (
	"cmp"
	"slices"
	"sync"

	"github.com/bitebait/otz/internal/position"
)

const (
	maxViewportX       = 11
	maxViewportY       = 11
	maxClientViewportX = 8
	maxClientViewportY = 6
	floorShift         = 3
)

func leafKey(x, y int32) uint64 {
	return uint64(uint32(x)>>floorShift)<<32 | uint64(uint32(y)>>floorShift)
}

func (g *Game) leafAdd(c *Creature, pos position.Position) {
	k := leafKey(int32(pos.X), int32(pos.Y))
	g.leaves[k] = append(g.leaves[k], c)
}

func (g *Game) leafRemove(c *Creature, pos position.Position) {
	k := leafKey(int32(pos.X), int32(pos.Y))
	l := g.leaves[k]
	for i, o := range l {
		if o == c {
			l = slices.Delete(l, i, i+1)
			break
		}
	}
	if len(l) == 0 {
		delete(g.leaves, k)
	} else {
		g.leaves[k] = l
	}
}

func clampI(v, lo, hi int32) int32 { return min(hi, max(lo, v)) }

func (g *Game) spectatorsInternal(list []*Creature, center position.Position, checkDup bool,
	minX, maxX, minY, maxY, minZ, maxZ int32) []*Creature {
	if len(g.leaves) == 0 {
		return list
	}
	cz := int32(center.Z)
	cx, cy := int32(center.X), int32(center.Y)
	minX, maxX = cx+minX, cx+maxX
	minY, maxY = cy+minY, cy+maxY
	minOff, maxOff := cz-maxZ, cz-minZ
	x1 := clampI(minX+minOff, 0, 0xFFFF)
	y1 := clampI(minY+minOff, 0, 0xFFFF)
	x2 := clampI(maxX+maxOff, 0, 0xFFFF)
	y2 := clampI(maxY+maxOff, 0, 0xFFFF)
	sx, sy := x1>>floorShift, y1>>floorShift
	ex, ey := x2>>floorShift, y2>>floorShift
	if sx > ex || sy > ey {
		return list
	}
	visit := func(leaf []*Creature) {
		for _, c := range leaf {
			pos := c.Position()
			pz := int32(pos.Z)
			offZ := cz - pz
			if pz < minZ || pz > maxZ {
				continue
			}
			if int32(pos.Y) < minY+offZ || int32(pos.Y) > maxY+offZ {
				continue
			}
			if int32(pos.X) < minX+offZ || int32(pos.X) > maxX+offZ {
				continue
			}
			if checkDup && containsCreature(list, c) {
				continue
			}
			list = append(list, c)
		}
	}
	if int64(ex-sx+1)*int64(ey-sy+1) > int64(len(g.leaves)) {
		var nearby [32]uint64
		keys := nearby[:0]
		for key := range g.leaves {
			x, y := int32(key>>32), int32(uint32(key))
			if x >= sx && x <= ex && y >= sy && y <= ey {
				keys = append(keys, key)
			}
		}
		slices.SortFunc(keys, func(a, b uint64) int {
			if y := cmp.Compare(uint32(a), uint32(b)); y != 0 {
				return y
			}
			return cmp.Compare(a>>32, b>>32)
		})
		for _, key := range keys {
			visit(g.leaves[key])
		}
		return list
	}
	for y := sy; y <= ey; y++ {
		for x := sx; x <= ex; x++ {
			visit(g.leaves[leafKey(x<<floorShift, y<<floorShift)])
		}
	}
	return list
}

func containsCreature(l []*Creature, c *Creature) bool {
	for _, o := range l {
		if o == c {
			return true
		}
	}
	return false
}

func (g *Game) getSpectators(list *[]*Creature, center position.Position, checkDup, multifloor bool,
	minRangeX, maxRangeX, minRangeY, maxRangeY int32) {
	*list = g.collectSpectators(*list, center, checkDup, multifloor, minRangeX, maxRangeX, minRangeY, maxRangeY)
}

func (g *Game) collectSpectators(list []*Creature, center position.Position, checkDup, multifloor bool,
	minRangeX, maxRangeX, minRangeY, maxRangeY int32) []*Creature {
	if center.Z >= MapMaxLayers {
		return list
	}
	pick := func(v, def, sign int32) int32 {
		if v == 0 {
			return sign * def
		}
		return sign * v
	}
	minX := pick(minRangeX, maxViewportX, -1)
	maxX := pick(maxRangeX, maxViewportX, 1)
	minY := pick(minRangeY, maxViewportY, -1)
	maxY := pick(maxRangeY, maxViewportY, 1)
	cz := int32(center.Z)
	minZ, maxZ := cz, cz
	if multifloor {
		switch {
		case cz > 7:
			minZ, maxZ = max(cz-2, 0), min(cz+2, MapMaxLayers-1)
		case cz == 6:
			minZ, maxZ = 0, 8
		case cz == 7:
			minZ, maxZ = 0, 9
		default:
			minZ, maxZ = 0, 7
		}
	}
	return g.spectatorsInternal(list, center, checkDup, minX, maxX, minY, maxY, minZ, maxZ)
}

var spectatorBuffers = sync.Pool{New: func() any {
	list := make([]*Creature, 0, 16)
	return &list
}}

// The borrowed snapshot survives reentrant queries until its caller releases it.
func (g *Game) borrowSpectators(center position.Position) *[]*Creature {
	list := spectatorBuffers.Get().(*[]*Creature)
	g.getSpectators(list, center, false, true, 0, 0, 0, 0)
	return list
}

func releaseSpectators(list *[]*Creature) {
	clear(*list)
	*list = (*list)[:0]
	spectatorBuffers.Put(list)
}

func (g *Game) spectators(center position.Position) []*Creature {
	// Callers that consume the snapshot locally can keep it on their stack.
	var nearby [16]*Creature
	return g.collectNearbySpectators(nearby[:0], center)
}

// Keep spectators small enough to inline at its callers.
//
//go:noinline
func (g *Game) collectNearbySpectators(list []*Creature, center position.Position) []*Creature {
	list = g.collectSpectators(list, center, false, true, 0, 0, 0, 0)
	if len(list) == 0 {
		return nil
	}
	return list
}

// AddCreatureSquare sends a colored square around the target creature.
func (g *Game) AddCreatureSquare(target *Creature, color uint8, to *Creature) {
	g.assertOnQueue("AddCreatureSquare")
	if target == nil || target.IsRemoved() {
		return
	}
	list := []*Creature{to}
	if to == nil {
		snapshot := g.borrowSpectators(target.Position())
		defer releaseSpectators(snapshot)
		list = *snapshot
	}
	for _, spectator := range list {
		if p := spectator.player; p != nil {
			p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureSquare(target, color) })
		}
	}
}
