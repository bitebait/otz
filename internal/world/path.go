// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"sync"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

const (
	pathMaxNodes     = 512
	pathNormalCost   = 10
	pathDiagonalCost = 25
)

type findPathParams struct {
	fullPathSearch, clearSight, allowDiagonal, keepDistance bool
	maxSearchDist, minTargetDist, maxTargetDist             int32
}

func newFindPathParams() findPathParams {
	return findPathParams{fullPathSearch: true, clearSight: true, allowDiagonal: true, maxSearchDist: -1, minTargetDist: -1, maxTargetDist: -1}
}

type aNode struct {
	x, y      uint16
	parent    int
	f, g      int32
	heapIndex int
}

type aStarNodes struct {
	nodes          [pathMaxNodes]aNode
	byPosition     map[uint32]uint16
	open           [pathMaxNodes]uint16
	count, openLen int
}

var pathNodePool = sync.Pool{New: func() any {
	return &aStarNodes{byPosition: make(map[uint32]uint16, pathMaxNodes)}
}}

func (a *aStarNodes) release() {
	clear(a.byPosition)
	a.count, a.openLen = 0, 0
	pathNodePool.Put(a)
}

func pathNodeKey(x, y uint16) uint32 { return uint32(x)<<16 | uint32(y) }

func (a *aStarNodes) inList(x, y uint16) int {
	if n, ok := a.byPosition[pathNodeKey(x, y)]; ok {
		return int(n)
	}
	return -1
}

func (a *aStarNodes) countClosed() int { return a.count - a.openLen }

// Break equal-cost ties in node creation order.
func (a *aStarNodes) less(i, j int) bool {
	x, y := a.open[i], a.open[j]
	return a.nodes[x].f < a.nodes[y].f || (a.nodes[x].f == a.nodes[y].f && x < y)
}

func (a *aStarNodes) swap(i, j int) {
	a.open[i], a.open[j] = a.open[j], a.open[i]
	a.nodes[a.open[i]].heapIndex = i
	a.nodes[a.open[j]].heapIndex = j
}

func (a *aStarNodes) putNode(n int, x, y uint16, parent int, f, g int32) bool {
	i := -1
	if n < 0 {
		if a.count == pathMaxNodes {
			return false
		}
		n = a.count
		a.count++
		a.byPosition[pathNodeKey(x, y)] = uint16(n)
	} else {
		i = a.nodes[n].heapIndex
	}
	if i < 0 {
		i = a.openLen
		a.openLen++
		a.open[i] = uint16(n)
	}
	a.nodes[n] = aNode{x: x, y: y, parent: parent, f: f, g: g, heapIndex: i}
	for i > 0 {
		parent := (i - 1) / 2
		if !a.less(i, parent) {
			break
		}
		a.swap(i, parent)
		i = parent
	}
	return true
}

func (a *aStarNodes) popBest() int {
	if a.openLen == 0 || a.nodes[a.open[0]].f >= 100000 {
		return -1
	}
	n := a.open[0]
	a.openLen--
	a.swap(0, a.openLen)
	a.nodes[n].heapIndex = -1
	for i := 0; 2*i+1 < a.openLen; {
		child := 2*i + 1
		if right := child + 1; right < a.openLen && a.less(right, child) {
			child = right
		}
		if !a.less(child, i) {
			break
		}
		a.swap(i, child)
		i = child
	}
	return int(n)
}

// Check west, south, east and north before the diagonal neighbors.
var pathNeighbours = [8][2]int32{{-1, 0}, {0, 1}, {1, 0}, {0, -1}, {-1, -1}, {1, -1}, {1, 1}, {-1, 1}}

func mapWalkCost(n *aNode, x, y int32) int32 {
	if abs32(int32(n.x)-x) == abs32(int32(n.y)-y) {
		return pathDiagonalCost
	}
	return pathNormalCost
}

func (c *Creature) tileWalkCost(t *Tile) int32 {
	var cost int32
	if t.topVisibleCreature(c) != nil {
		cost += pathNormalCost * 3
	}
	if f := t.FieldItem(); f != nil && !c.isImmuneCombat(f.Type().CombatType) {
		cost += pathNormalCost * 3
	}
	return cost
}

func estimatedDistance(x, y, gx, gy int32) int32 {
	diagonal := min(abs32(x-gx), abs32(y-gy))
	return pathDiagonalCost*diagonal + pathNormalCost*((abs32(x-gx)+abs32(y-gy))-2*diagonal)
}

func (g *Game) canWalkTo(c *Creature, pos position.Position) *Tile {
	if m := c.monster; m != nil {
		if walkable, known := m.cachedWalkable(pos); known {
			if walkable {
				return g.Map.TileAt(pos)
			}
			return nil
		}
	}
	t := g.Map.TileAt(pos)
	if c.tile != t && (t == nil || t.queryAddCreature(c, walkQueryFlags) != enums.RET_NOERROR) {
		return nil
	}
	return t
}

func pathDirection(dx, dy int32, reverse bool) (position.Direction, bool) {
	if !reverse { // Matching paths reconstruct in the opposite direction to exact paths.
		dx, dy = -dx, -dy
	}
	switch {
	case dx == -1 && dy == -1:
		return position.NORTHWEST, true
	case dx == 1 && dy == -1:
		return position.NORTHEAST, true
	case dx == -1 && dy == 1:
		return position.SOUTHWEST, true
	case dx == 1 && dy == 1:
		return position.SOUTHEAST, true
	case dx == -1:
		return position.WEST, true
	case dx == 1:
		return position.EAST, true
	case dy == -1:
		return position.NORTH, true
	case dy == 1:
		return position.SOUTH, true
	}
	return 0, false
}

// Narrow the offset X and Y to uint16 before checking the map.
func pathNeighbour(n aNode, offset [2]int32, z uint16) position.Position {
	return position.New(uint16(int32(n.x)+offset[0]), uint16(int32(n.y)+offset[1]), z)
}

func (g *Game) getPathTo(c *Creature, dest position.Position, maxSearchDist int32) ([]position.Direction, bool) {
	if g.canWalkTo(c, dest) == nil {
		return nil, false
	}
	start, end := dest, c.Position()
	if start.Z != end.Z {
		return nil, false
	}
	nodes := pathNodePool.Get().(*aStarNodes)
	defer nodes.release()
	nodes.putNode(-1, start.X, start.Y, -1, estimatedDistance(int32(start.X), int32(start.Y), int32(end.X), int32(end.Y)), 0)
	found := -1
	for maxSearchDist != -1 || nodes.countClosed() < 100 {
		n := nodes.popBest()
		if n < 0 {
			return nil, false
		}
		if nodes.nodes[n].x == end.X && nodes.nodes[n].y == end.Y {
			found = n
			break
		}
		for i := 0; i < 8; i++ {
			cur := &nodes.nodes[n]
			pos := pathNeighbour(*cur, pathNeighbours[i], start.Z)
			px, py := int32(pos.X), int32(pos.Y)
			if maxSearchDist != -1 && (abs32(int32(end.X)-px) > maxSearchDist || abs32(int32(end.Y)-py) > maxSearchDist) {
				continue
			}
			tile := g.canWalkTo(c, pos)
			if tile == nil {
				continue
			}
			newg := cur.g + mapWalkCost(cur, px, py) + c.tileWalkCost(tile)
			nb := nodes.inList(pos.X, pos.Y)
			if nb >= 0 && nodes.nodes[nb].g <= newg {
				continue
			}
			newf := newg + estimatedDistance(px, py, int32(end.X), int32(end.Y))
			if !nodes.putNode(nb, pos.X, pos.Y, n, newf, newg) {
				return nil, false
			}
		}
	}
	var dirs []position.Direction
	prevx, prevy := int32(end.X), int32(end.Y)
	for found >= 0 {
		nd := nodes.nodes[found]
		dx, dy := int32(nd.x)-prevx, int32(nd.y)-prevy
		prevx, prevy = int32(nd.x), int32(nd.y)
		found = nd.parent
		if dir, ok := pathDirection(dx, dy, true); ok {
			dirs = append(dirs, dir)
		}
	}
	return dirs, len(dirs) != 0
}

func pathInRange(start, test, target position.Position, fpp *findPathParams) bool {
	dxMin, dxMax, dyMin, dyMax := int32(0), int32(0), int32(0), int32(0)
	if fpp.fullPathSearch || int32(start.X)-int32(target.X) <= 0 {
		dxMin = fpp.maxTargetDist
	}
	if fpp.fullPathSearch || int32(start.X)-int32(target.X) >= 0 {
		dxMax = fpp.maxTargetDist
	}
	if fpp.fullPathSearch || int32(start.Y)-int32(target.Y) <= 0 {
		dyMin = fpp.maxTargetDist
	}
	if fpp.fullPathSearch || int32(start.Y)-int32(target.Y) >= 0 {
		dyMax = fpp.maxTargetDist
	}
	if int32(test.X) > int32(target.X)+dxMax || int32(test.X) < int32(target.X)-dxMin {
		return false
	}
	return !(int32(test.Y) > int32(target.Y)+dyMax || int32(test.Y) < int32(target.Y)-dyMin)
}

func (g *Game) pathMatches(start, test, target position.Position, fpp *findPathParams, bestMatch *int32) bool {
	if !pathInRange(start, test, target, fpp) {
		return false
	}
	if fpp.clearSight && !g.isSightClear(test, target, true) {
		return false
	}
	testDist := max(abs32(int32(target.X)-int32(test.X)), abs32(int32(target.Y)-int32(test.Y)))
	if fpp.maxTargetDist == 1 {
		return testDist >= fpp.minTargetDist && testDist <= fpp.maxTargetDist
	}
	if testDist <= fpp.maxTargetDist {
		if testDist < fpp.minTargetDist {
			return false
		}
		if testDist == fpp.maxTargetDist {
			*bestMatch = 0
			return true
		} else if testDist > *bestMatch {
			*bestMatch = testDist
			return true
		}
	}
	return false
}

// A successful empty path means the start already satisfies the range and sight constraints.
func (g *Game) getPathToEx(c *Creature, target position.Position, fpp findPathParams) ([]position.Direction, bool) {
	start := c.Position()
	if start.Z != target.Z {
		return nil, false
	}
	nodes := pathNodePool.Get().(*aStarNodes)
	defer nodes.release()
	nodes.putNode(-1, start.X, start.Y, -1, 0, 0)
	found := -1
	var endX, endY uint16
	var bestMatch int32
search:
	for fpp.maxSearchDist != -1 || nodes.countClosed() < 100 {
		n := nodes.popBest()
		if n < 0 {
			if found >= 0 {
				break
			}
			return nil, false
		}
		cur := nodes.nodes[n]
		if g.pathMatches(start, position.Position{X: cur.x, Y: cur.y, Z: start.Z}, target, &fpp, &bestMatch) {
			found, endX, endY = n, cur.x, cur.y
			if bestMatch == 0 {
				break
			}
		}
		dirCount := 4
		if fpp.allowDiagonal {
			dirCount = 8
		}
		for i := 0; i < dirCount; i++ {
			pos := pathNeighbour(cur, pathNeighbours[i], start.Z)
			px, py := int32(pos.X), int32(pos.Y)
			inRange := true
			if fpp.maxSearchDist != -1 && (abs32(int32(start.X)-px) > fpp.maxSearchDist || abs32(int32(start.Y)-py) > fpp.maxSearchDist) {
				inRange = false
			}
			if fpp.keepDistance && !pathInRange(start, pos, target, &fpp) {
				inRange = false
			}
			if !inRange {
				continue
			}
			tile := g.canWalkTo(c, pos)
			if tile == nil {
				continue
			}
			newf := nodes.nodes[n].f + mapWalkCost(&cur, px, py) + c.tileWalkCost(tile)
			nb := nodes.inList(pos.X, pos.Y)
			if nb >= 0 && nodes.nodes[nb].f <= newf {
				continue
			}
			if !nodes.putNode(nb, pos.X, pos.Y, n, newf, 0) {
				if found >= 0 {
					break search
				}
				return nil, false
			}
		}
	}
	if found < 0 {
		return nil, false
	}
	var dirs []position.Direction
	prevx, prevy := int32(endX), int32(endY)
	for p := nodes.nodes[found].parent; p >= 0; p = nodes.nodes[p].parent {
		nd := nodes.nodes[p]
		dx, dy := int32(nd.x)-prevx, int32(nd.y)-prevy
		prevx, prevy = int32(nd.x), int32(nd.y)
		if dir, ok := pathDirection(dx, dy, false); ok {
			dirs = append(dirs, dir)
		}
	}
	slices.Reverse(dirs)
	return dirs, true
}

func (p *Player) pathSearchParams() findPathParams {
	fpp := newFindPathParams()
	fpp.fullPathSearch = true
	fpp.clearSight = true
	fpp.maxSearchDist = 12
	fpp.minTargetDist, fpp.maxTargetDist = 1, 1
	return fpp
}
