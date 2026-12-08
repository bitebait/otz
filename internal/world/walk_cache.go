// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

const walkQueryFlags = FLAG_PATHFINDING | FLAG_IGNOREFIELDDAMAGE

func walkCacheIndex(center, at position.Position) (x, y int32, within bool) {
	x = int32(at.X) - int32(center.X) + maxViewportX
	y = int32(at.Y) - int32(center.Y) + maxViewportY
	return x, y, at.Z == center.Z && x >= 0 && x <= 2*maxViewportX && y >= 0 && y <= 2*maxViewportY
}

func (m *monster) cachedWalkable(at position.Position) (walkable, known bool) {
	center := m.c.Position()
	if at.Z != center.Z {
		return false, true
	}
	if at == center {
		return true, true
	}
	if x, y, within := walkCacheIndex(center, at); within {
		return m.walkCache[y][x], true
	}
	return false, false
}

func (m *monster) cacheWalkTile(tile *Tile) {
	if m == nil || !m.walkCacheLoaded {
		return
	}
	if x, y, within := walkCacheIndex(m.c.Position(), tile.pos); within {
		m.walkCache[y][x] = tile.queryAddCreature(m.c, walkQueryFlags) == enums.RET_NOERROR
	}
}

func (m *monster) refreshWalkCache() {
	if m.c.tile == nil {
		return
	}
	center, gameMap := m.c.Position(), m.c.g.Map
	for y := range m.walkCache {
		for x := range m.walkCache[y] {
			tile := gameMap.GetTile(int32(center.X)+int32(x)-maxViewportX, int32(center.Y)+int32(y)-maxViewportY, int32(center.Z))
			m.walkCache[y][x] = tile != nil && tile.queryAddCreature(m.c, walkQueryFlags) == enums.RET_NOERROR
		}
	}
}

func (m *monster) moveWalkCache(mover *Creature, from, to *Tile, teleport bool) {
	if !m.walkCacheLoaded {
		return
	}
	if m.c != mover {
		m.cacheWalkTile(to)
		m.cacheWalkTile(from)
		return
	}
	if teleport || from.pos.Z != to.pos.Z {
		m.refreshWalkCache()
		return
	}

	previous := m.walkCache
	dx := int(to.pos.X) - int(from.pos.X)
	dy := int(to.pos.Y) - int(from.pos.Y)
	for y := range m.walkCache {
		for x := range m.walkCache[y] {
			px, py := x+dx, y+dy
			if px >= 0 && px <= 2*maxViewportX && py >= 0 && py <= 2*maxViewportY {
				m.walkCache[y][x] = previous[py][px]
				continue
			}
			tile := m.c.g.Map.GetTile(int32(to.pos.X)+int32(x)-maxViewportX, int32(to.pos.Y)+int32(y)-maxViewportY, int32(to.pos.Z))
			m.walkCache[y][x] = tile != nil && tile.queryAddCreature(m.c, walkQueryFlags) == enums.RET_NOERROR
		}
	}
	m.cacheWalkTile(from)
}
