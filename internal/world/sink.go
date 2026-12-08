// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"runtime/debug"

	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

// MapSink adapts decoded map records to world state.
type MapSink struct{ g *Game }

var _ otbm.TileSink = (*MapSink)(nil)

// MapSink returns the receiver used to apply decoded map records to this world.
func (g *Game) MapSink() *MapSink { return &MapSink{g} }

// Check queue ownership before loading. The private sink lives only for the load.
func (g *Game) LoadMapOTBM(path string) (otbm.Header, error) {
	g.assertOnQueue("LoadMapOTBM")
	header, err := otbm.Load(path, g.Items, &mapLoadSink{MapSink: MapSink{g}})
	if err == nil {
		// Release the parser's file buffer and temporary allocations before boot continues.
		debug.FreeOSMemory()
	}
	return header, err
}

// LoadPreparedMapOTBM loads decoded map data through the world's map receiver.
func (g *Game) LoadPreparedMapOTBM(path string, m *otbm.PreparedMap) (otbm.Header, error) {
	g.assertOnQueue("LoadPreparedMapOTBM")
	return m.Load(path, g.Items, &mapLoadSink{MapSink: MapSink{g}})
}

type mapLoadSink struct {
	MapSink
	storage mapLoadStorage
}

// Tile loads a decoded tile using storage shared by the current map load.
func (s *mapLoadSink) Tile(pos position.Position, flags uint32, isHouse bool, houseID uint32, items []otbm.ItemData) error {
	return s.g.loadTile(pos, flags, isHouse, houseID, items, &s.storage)
}

// Tile applies the decoded tile and its items to the world.
func (s *MapSink) Tile(pos position.Position, flags uint32, isHouse bool, houseID uint32, items []otbm.ItemData) error {
	s.g.assertOnQueue("LoadTile")
	return s.g.loadTile(pos, flags, isHouse, houseID, items, nil)
}

// ValidateItem checks whether a decoded item can be loaded into this world.
func (s *MapSink) ValidateItem(data *otbm.ItemData) bool {
	isolated := Game{Items: s.g.Items}
	_, err := isolated.loadItem(data, nil)
	return err == nil
}

// Town registers a decoded town in the world.
func (s *MapSink) Town(id uint32, name string, temple position.Position) error {
	s.g.AddTown(id, name, temple)
	return nil
}

// Waypoint registers a decoded waypoint in the world.
func (s *MapSink) Waypoint(name string, pos position.Position) error {
	s.g.AddWaypoint(name, pos)
	return nil
}

// SetMapHeader applies basic metadata from an OTBM map header.
func (g *Game) SetMapHeader(h otbm.Header) {
	m := g.Map
	m.Width, m.Height = h.Width, h.Height
	m.Descriptions = append(m.Descriptions[:0], h.Description...)
	m.SpawnFile, m.HouseFile = h.SpawnFile, h.HouseFile
}
