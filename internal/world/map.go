// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"

	"github.com/bitebait/otz/internal/position"
)

const (
	MapMaxLayers = 16

	chunkBits = 5
	chunkSize = 1 << chunkBits
	chunkMask = chunkSize - 1

	chunkPageBits  = 3
	chunkPageSize  = 1 << chunkPageBits
	chunkPageMask  = chunkPageSize - 1
	chunkPageShift = chunkBits + chunkPageBits
	chunkPageCount = 1 << (16 - chunkPageShift)

	floorMask = 1<<3 - 1
)

type chunk struct {
	tiles [chunkSize][chunkSize]*Tile
}

type chunkPage [chunkPageSize][chunkPageSize]*chunk
type chunkBand [chunkPageCount]*chunkPage
type chunkFloor [chunkPageCount]*chunkBand

// Map stores the tiles and metadata of the game world.
type Map struct {
	Width, Height        uint32
	SpawnFile, HouseFile string
	Descriptions         []string
	Waypoints            Waypoints

	floors    [MapMaxLayers]*chunkFloor
	chunks    map[uint64]*chunk // Sparse index for row-major iteration.
	tileCount int
}

const mapLoadSlabSize = 1024

// The loader keeps only unused slots. Published objects retain their slabs.
type mapLoadStorage struct {
	tiles []Tile
	items []Item
}

func (s *mapLoadStorage) newTile(pos position.Position, dynamic bool, house *House) *Tile {
	if s == nil {
		return newTile(pos, dynamic, house)
	}
	if len(s.tiles) == 0 {
		s.tiles = make([]Tile, mapLoadSlabSize)
	}
	t := &s.tiles[0]
	s.tiles = s.tiles[1:]
	t.init(pos, dynamic, house)
	return t
}

func (s *mapLoadStorage) nextItem() *Item {
	if len(s.items) == 0 {
		s.items = make([]Item, mapLoadSlabSize)
	}
	it := &s.items[0]
	s.items = s.items[1:]
	return it
}

func newMap() *Map { return &Map{chunks: make(map[uint64]*chunk)} }

func chunkKey(x, y, z uint16) uint64 {
	return uint64(z)<<32 | uint64(y>>chunkBits)<<16 | uint64(x>>chunkBits)
}

// Only regions containing tiles allocate bands and pages.
func (m *Map) chunkAt(x, y, z uint16) *chunk {
	floor := m.floors[z]
	if floor == nil {
		return nil
	}
	band := floor[y>>chunkPageShift]
	if band == nil {
		return nil
	}
	page := band[x>>chunkPageShift]
	if page == nil {
		return nil
	}
	return page[(x>>chunkBits)&chunkPageMask][(y>>chunkBits)&chunkPageMask]
}

func (m *Map) newChunk(x, y, z uint16) *chunk {
	floor := &m.floors[z]
	if *floor == nil {
		*floor = new(chunkFloor)
	}
	band := &(*floor)[y>>chunkPageShift]
	if *band == nil {
		*band = new(chunkBand)
	}
	page := &(*band)[x>>chunkPageShift]
	if *page == nil {
		*page = new(chunkPage)
	}
	c := new(chunk)
	(*page)[(x>>chunkBits)&chunkPageMask][(y>>chunkBits)&chunkPageMask] = c
	m.chunks[chunkKey(x, y, z)] = c
	return c
}

// GetTile looks up a tile by its coordinates.
func (m *Map) GetTile(x, y, z int32) *Tile {
	if x < 0 || x > 0xFFFF || y < 0 || y > 0xFFFF || z < 0 || z >= MapMaxLayers {
		return nil
	}
	c := m.chunkAt(uint16(x), uint16(y), uint16(z))
	if c == nil {
		return nil
	}
	return c.tiles[x&chunkMask][y&chunkMask]
}

// TileAt looks up the tile at the supplied position.
func (m *Map) TileAt(p position.Position) *Tile {
	return m.GetTile(int32(p.X), int32(p.Y), int32(p.Z))
}

// FloorEmpty reports whether a floor has no tiles.
func (m *Map) FloorEmpty(z int32) bool {
	return z < 0 || z >= MapMaxLayers || m.floors[z] == nil
}

// MapFloorCursor reuses the last chunk lookup while reading an unchanged floor.
type MapFloorCursor struct {
	m      *Map
	chunk  *chunk
	z      uint16
	cx, cy uint16
}

// FloorCursor starts a tile scan on a fixed floor.
func (m *Map) FloorCursor(z int32) MapFloorCursor {
	if z < 0 || z >= MapMaxLayers {
		return MapFloorCursor{}
	}
	return MapFloorCursor{m: m, z: uint16(z), cx: ^uint16(0)}
}

// TileAt returns the tile at the given coordinates on the cursor's floor.
func (c *MapFloorCursor) TileAt(x, y uint16) *Tile {
	cx, cy := x>>chunkBits, y>>chunkBits
	if cx != c.cx || cy != c.cy {
		if c.m == nil {
			return nil
		}
		c.cx, c.cy = cx, cy
		c.chunk = c.m.chunkAt(x, y, c.z)
	}
	if c.chunk == nil {
		return nil
	}
	return c.chunk.tiles[x&chunkMask][y&chunkMask]
}

// TileCount returns the number of stored tiles.
func (m *Map) TileCount() int { return m.tileCount }

// SetTile keeps the first tile at a position. Duplicate diagnostics use 8×8 local offsets.
func (g *Game) SetTile(x, y, z uint16, t *Tile) {
	g.assertOnQueue("Map.SetTile")
	g.setTile(x, y, z, t)
}

func (g *Game) setTile(x, y, z uint16, t *Tile) {
	m := g.Map
	if z >= MapMaxLayers {
		g.fail(fmt.Sprintf("[Error - Map::setTile]: Attempt to set tile on invalid Z coordinate - %d!", z))
		return
	}
	c := m.chunkAt(x, y, z)
	if c == nil {
		c = m.newChunk(x, y, z)
	}
	slot := &c.tiles[x&chunkMask][y&chunkMask]
	if *slot != nil {
		g.fail(fmt.Sprintf("[Error - Map::setTile] Tile already exists - pos %d/%d/%d", x&floorMask, y&floorMask, z))
		return
	}
	*slot = t
	m.tileCount++

	if t.HasFlag(TILESTATE_REFRESH) {
		rb := &RefreshBlock{LastRefresh: g.now()}
		for _, it := range t.DownItems() {
			rb.List = append(rb.List, it.Clone())
		}
		g.addRefreshTile(t, rb)
	}
}
