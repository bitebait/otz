// SPDX-License-Identifier: GPL-3.0-or-later

package otbm

import (
	"fmt"
	"path/filepath"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/position"
)

const (
	AttrDescription  = 1
	AttrExtFile      = 2
	AttrTileFlags    = 3
	AttrItem         = 9
	AttrExtSpawnFile = 11
	AttrExtHouseFile = 13
)

const (
	NodeRootV2     = 1
	NodeMapData    = 2
	NodeItemDef    = 3
	NodeTileArea   = 4
	NodeTile       = 5
	NodeItem       = 6
	NodeTileSquare = 7
	NodeTileRef    = 8
	NodeSpawns     = 9
	NodeSpawnArea  = 10
	NodeMonster    = 11
	NodeTowns      = 12
	NodeTown       = 13
	NodeHouseTile  = 14
	NodeWaypoints  = 15
	NodeWaypoint   = 16
)

const (
	TileStateProtectionZone uint32 = 1 << 0
	TileStateOptionalZone   uint32 = 1 << 2
	TileStateNoLogout       uint32 = 1 << 3
	TileStateHardcoreZone   uint32 = 1 << 4
	TileStateRefresh        uint32 = 1 << 5
)

const clientVersion810 = 8

// ItemData holds a map item's resolved catalog ID, attributes, and nested items.
type ItemData struct {
	ID          uint16
	LegacyRemap bool   // Remapped legacy IDs produce plain items regardless of their target type.
	Props       []byte // The caller decodes raw item attributes.
	Children    []ItemData
}

// TileSink borrows slices only for the duration of each call.
type TileSink interface {
	// Tile receives final stack order: ground first on regular tiles, file order on house tiles.

	Tile(pos position.Position, flags uint32, isHouse bool, houseID uint32, items []ItemData) error

	Town(id uint32, name string, temple position.Position) error

	Waypoint(name string, pos position.Position) error
}

// ItemError identifies an item ID that the map loader could not resolve.
type ItemError struct{ ID uint16 }

// Error formats the failed item ID for the map load diagnostic.
func (e *ItemError) Error() string { return fmt.Sprintf("failed to load item %d", e.ID) }

// Header holds map dimensions, format versions, auxiliary files, and load warnings.
type Header struct {
	Version, Width, Height uint32
	ItemsMajor, ItemsMinor uint32
	Description            []string
	SpawnFile, HouseFile   string
	Warnings               []string
}

// DefaultSpawnFile appends the suffix to the full map name, including its extension.
func DefaultSpawnFile(mapName string) string { return mapName + "-spawn.xml" }

// DefaultHouseFile appends the suffix to the full map name, including its extension.
func DefaultHouseFile(mapName string) string { return mapName + "-house.xml" }

// MapError records the map path, node offset, and cause of a load failure.
type MapError struct {
	Path   string
	Offset int
	Msg    string
	Err    error
}

// Error formats the available source location and failure details.
func (e *MapError) Error() string {
	s := e.Path + ": " + e.Msg
	if e.Offset >= 0 {
		s += fmt.Sprintf(" (node offset 0x%X)", e.Offset)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Unwrap exposes the underlying load error.
func (e *MapError) Unwrap() error { return e.Err }

type loader struct {
	path string
	cat  *items.Catalog
	sink TileSink
	hdr  Header

	prepared   bool
	headerOnly bool

	scratch      []ItemData
	areaChildren otb.Children
	tileChildren otb.Children
}

func (l *loader) fail(off int, msg string) error {
	return &MapError{Path: l.path, Offset: off, Msg: msg}
}

func (l *loader) failf(off int, format string, a ...any) error {
	return l.fail(off, fmt.Sprintf(format, a...))
}

func (l *loader) warn(format string, a ...any) {
	l.hdr.Warnings = append(l.hdr.Warnings, fmt.Sprintf(format, a...))
}

// Load reads a map and streams decoded records to the sink.
func Load(path string, cat *items.Catalog, sink TileSink) (Header, error) {
	l := &loader{path: path, cat: cat, sink: sink}
	return l.loadFile()
}

// Inspect checks a map without building a world. A nil catalog limits the check to the tree and header.
func Inspect(path string, cat *items.Catalog) (Header, error) {
	l := &loader{path: path, cat: cat, sink: inspectionSink{}, headerOnly: cat == nil}
	return l.loadFile()
}

type inspectionSink struct{}

// Tile discards a tile after the loader validates it.
func (inspectionSink) Tile(position.Position, uint32, bool, uint32, []ItemData) error { return nil }

// Town discards a town after the loader validates it.
func (inspectionSink) Town(uint32, string, position.Position) error { return nil }

// Waypoint discards a waypoint after the loader validates it.
func (inspectionSink) Waypoint(string, position.Position) error { return nil }

func (l *loader) loadFile() (Header, error) {
	r, err := otb.Load(l.path, 0)
	if err != nil {
		return l.hdr, l.wrap(-1, "Could not open the file "+l.path+".", err)
	}
	err = l.loadTree(r.Root())
	return l.hdr, err
}

// PreparedMap holds the decoded map tree before applying the world's item catalog.
type PreparedMap struct{ tree *otb.Reader }

// PrepareMap decodes the node tree once for reuse across map loads.
func PrepareMap(path string) (*PreparedMap, error) {
	r, err := otb.Load(path, 0)
	if err != nil {
		return nil, err
	}
	tree, err := r.Decode()
	if err != nil {
		return nil, err
	}
	return &PreparedMap{tree: tree}, nil
}

// Load walks the prepared tree using path for diagnostics and auxiliary file names.
func (m *PreparedMap) Load(path string, cat *items.Catalog, sink TileSink) (Header, error) {
	l := &loader{path: path, cat: cat, sink: sink, prepared: true}
	err := l.loadTree(m.tree.Root())
	return l.hdr, err
}

func (l *loader) loadTree(root otb.Node) error {
	ps := root.PropStream()
	raw, ok := ps.Bytes(16)
	if !ok {
		return l.fail(-1, "Could not read header.")
	}
	h := &l.hdr
	h.Version = le32(raw[0:])
	h.Width = uint32(le16(raw[4:]))
	h.Height = uint32(le16(raw[6:]))
	h.ItemsMajor = le32(raw[8:])
	h.ItemsMinor = le32(raw[12:])

	if h.Version == 0 {
		return l.fail(-1, "This map needs to be upgraded by using the latest map editor version to be able to load correctly.")
	}
	if h.Version > 3 {
		return l.fail(-1, "Unknown OTBM version detected.")
	}
	if h.ItemsMajor < 3 {
		return l.fail(-1, "This map needs to be upgraded by using the latest map editor version to be able to load correctly.")
	}
	if !l.headerOnly && h.ItemsMajor > l.cat.Version().Major {
		return l.fail(-1, "The map was saved with a different items.otb version, an upgraded items.otb is required.")
	}
	if h.ItemsMinor < clientVersion810 {
		return l.fail(-1, "This map needs an updated items.otb.")
	}
	// IOMap sets this warning as its last error until a fatal error replaces it.

	children := root.Children()
	nodeMap, ok, err := children.Next()
	if err != nil {
		return l.wrap(-1, "Could not read data node.", err)
	}
	if !ok || nodeMap.Type() != NodeMapData {
		return l.fail(-1, "Could not read data node.")
	}

	mps := nodeMap.PropStream()
	for {
		attr, ok := mps.Byte()
		if !ok {
			break
		}
		switch attr {
		case AttrDescription:
			s, ok := mps.String()
			if !ok {
				return l.fail(nodeMap.Offset(), "Invalid description tag.")
			}
			h.Description = append(h.Description, s)
		case AttrExtSpawnFile:
			s, ok := mps.String()
			if !ok {
				return l.fail(nodeMap.Offset(), "Invalid spawnfile tag.")
			}
			h.SpawnFile = mapDir(l.path) + s
		case AttrExtHouseFile:
			s, ok := mps.String()
			if !ok {
				return l.fail(nodeMap.Offset(), "Invalid housefile tag.")
			}
			h.HouseFile = mapDir(l.path) + s
		default:
			return l.fail(nodeMap.Offset(), "Unknown header node.")
		}
	}
	if l.headerOnly {
		return nil
	}

	it := nodeMap.Children()
	for {
		n, ok, err := it.Next()
		if err != nil {
			return l.wrap(-1, "Invalid map node.", err)
		}
		if !ok {
			return nil
		}
		switch {
		case n.Type() == NodeTileArea:
			if err := l.tileArea(n); err != nil {
				return err
			}
		case n.Type() == NodeTowns:
			if err := l.towns(n); err != nil {
				return err
			}
		case n.Type() == NodeWaypoints && h.Version > 1:
			if err := l.waypoints(n); err != nil {
				return err
			}
		default:
			return l.fail(n.Offset(), "Unknown map node.")
		}
	}
}

func (l *loader) wrap(off int, msg string, err error) error {
	return &MapError{Path: l.path, Offset: off, Msg: msg, Err: err}
}

func mapDir(p string) string {
	dir, _ := filepath.Split(p)
	return dir
}

func le16(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }
func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func (l *loader) towns(n otb.Node) error {
	it := n.Children()
	for {
		t, ok, err := it.Next()
		if err != nil {
			return l.wrap(n.Offset(), "Unknown town node.", err)
		}
		if !ok {
			return nil
		}
		if t.Type() != NodeTown {
			return l.fail(t.Offset(), "Unknown town node.")
		}
		ps := t.PropStream()
		id, ok := ps.Long()
		if !ok {
			return l.fail(t.Offset(), "Could not read town id.")
		}
		name, ok := ps.String()
		if !ok {
			return l.fail(t.Offset(), "Could not read town name.")
		}
		c, ok := ps.Bytes(5)
		if !ok {
			return l.fail(t.Offset(), "Could not read town coordinates.")
		}
		if err := l.sink.Town(id, name, position.Position{X: le16(c[0:]), Y: le16(c[2:]), Z: uint16(c[4])}); err != nil {
			return l.wrap(t.Offset(), "Could not add town "+fmt.Sprint(id)+".", err)
		}
	}
}

func (l *loader) waypoints(n otb.Node) error {
	it := n.Children()
	for {
		w, ok, err := it.Next()
		if err != nil {
			return l.wrap(n.Offset(), "Unknown waypoint node.", err)
		}
		if !ok {
			return nil
		}
		if w.Type() != NodeWaypoint {
			return l.fail(w.Offset(), "Unknown waypoint node.")
		}
		ps := w.PropStream()
		name, ok := ps.String()
		if !ok {
			return l.fail(w.Offset(), "Could not read waypoint name.")
		}
		c, ok := ps.Bytes(5)
		if !ok {
			return l.fail(w.Offset(), "Could not read waypoint coordinates.")
		}
		if err := l.sink.Waypoint(name, position.Position{X: le16(c[0:]), Y: le16(c[2:]), Z: uint16(c[4])}); err != nil {
			return l.wrap(w.Offset(), "Could not add waypoint "+name+".", err)
		}
	}
}
