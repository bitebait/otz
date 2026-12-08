// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"unsafe"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestMapChunkPageBoundaries(t *testing.T) {
	g := NewGame(nil, nil)
	g.Map.Width, g.Map.Height = 65000, 65000
	// Reverse insertion order also checks that iteration stays in z, y, x order.
	ordered := [...]position.Position{
		position.New(255, 255, 7),
		position.New(256, 255, 7),
		position.New(255, 256, 7),
		position.New(256, 256, 7),
		position.New(32511, 32511, 7),
		position.New(255, 255, 8),
	}
	for i := len(ordered) - 1; i >= 0; i-- {
		at := ordered[i]
		if got := g.Map.TileAt(at); got != nil {
			t.Fatalf("unexpected tile at %v before insertion", at)
		}
		g.SetTile(at.X, at.Y, at.Z, newTile(at, false, nil))
	}
	for _, at := range ordered {
		if got := g.Map.TileAt(at); got == nil || got.Position() != at {
			t.Fatalf("wrong tile at %v: %v", at, got)
		}
	}
	i := 0
	g.eachTileRowMajor(func(tile *Tile) {
		if i >= len(ordered) || tile.Position() != ordered[i] {
			t.Fatalf("tile out of order: %v (index %d)", tile.Position(), i)
		}
		i++
	})
	if i != len(ordered) {
		t.Fatalf("visited %d tiles, want %d", i, len(ordered))
	}
}

func TestMapTileItemListStorage(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	tile := newTile(position.New(1, 1, 7), false, nil)
	ground := mustItem(t, g, id.ground, 1)
	tile.addItem(ground, true)
	if tile.hasItemList() {
		t.Fatal("runtime ground allocated the item list")
	}
	loadedGround := mustItem(t, g, id.ground, 1)
	tile.InternalAddItem(loadedGround)
	if tile.hasItemList() || tile.Ground() != ground || loadedGround.tile != nil {
		t.Fatal("rejecting a duplicate ground changed the tile or the rejected item")
	}
	tile = newTile(position.New(1, 1, 7), false, nil)
	tile.InternalAddItem(loadedGround)
	if tile.Ground() != loadedGround || !tile.hasItemList() || tile.Items() != nil || tile.DownItems() != nil || tile.TopItems() != nil {
		t.Fatal("loading ground should initialize an empty item list")
	}
	it := mustItem(t, g, id.plain, 1)
	tile.InternalAddItem(it)
	if !tile.removeItem(it) || !tile.hasItemList() || tile.Items() == nil || len(tile.Items()) != 0 {
		t.Fatal("removing the last item should preserve the allocated list")
	}
}

func TestMapBulkLoadSlabIdentity(t *testing.T) {
	if size := unsafe.Sizeof(Item{}); size > 48 {
		t.Fatalf("Item occupies %d bytes, want at most 48", size)
	}
	g, _ := newTestGame(t)
	ground := find(t, g, "static ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && !it.Moveable && it.DecayTime == 0 && it.Charges == 0
	})
	sink := mapLoadSink{MapSink: MapSink{g}}
	specs := []otbm.ItemData{{ID: ground}}
	load := func(x uint16) *Tile {
		at := position.New(x, 1, 7)
		if err := sink.Tile(at, 0, false, 0, specs); err != nil {
			t.Fatal(err)
		}
		return g.Map.TileAt(at)
	}

	first := load(1)
	item := first.Ground()
	for x := uint16(2); x <= mapLoadSlabSize+1; x++ {
		if next := load(x); next == first || next.Ground() == item {
			t.Fatalf("tile or item reused at x=%d", x)
		}
	}
	if first.Ground() != item || item.Tile() != first || !item.IsLoadedFromMap() || item.ext != nil {
		t.Fatal("loading a new slab changed the first tile or made its ground allocate extra state")
	}
	if !first.removeItem(item) || !item.IsRemoved() {
		t.Fatal("slab item did not detach")
	}
	last := g.Map.TileAt(position.New(mapLoadSlabSize+1, 1, 7))
	if last.Ground().ID != ground || last.Ground().Tile() != last {
		t.Fatal("changing an item affected another tile")
	}
}

func BenchmarkMapTileMemory(b *testing.B) {
	const width = 50
	const tileCount = 5 * 4 * width * width
	catalog := realCatalog(b)
	fixture := NewGame(catalog, nil)
	ground := find(b, fixture, "non-decaying ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && !it.BlockSolid && it.DecayTime == 0
	})
	wall := find(b, fixture, "non-decaying wall", func(it *items.ItemType) bool {
		return it.Group == items.GroupNone && it.Type == items.TypeNone && it.BlockSolid && it.DecayTime == 0
	})
	specs := [...]otbm.ItemData{{ID: ground}, {ID: wall}}
	var positions [tileCount]position.Position
	for i := range positions {
		area := i / (width * width)
		x := (area%2)*64000 + i%width
		y := (area/2%2)*64000 + i/width%width
		positions[i] = position.New(uint16(x), uint16(y), uint16(5+area/4))
	}
	load := func(b *testing.B) *Map {
		g := NewGame(catalog, nil)
		g.Map.Width, g.Map.Height = 65000, 65000
		sink := mapLoadSink{MapSink: MapSink{g}}
		for i, at := range positions {
			n := 1
			if i%4 == 0 {
				n = 2 // Static tile with an extra, blocking item.
			}
			if err := sink.Tile(at, 0, false, 0, specs[:n]); err != nil {
				b.Fatal(err)
			}
		}
		if g.Map.TileCount() != tileCount {
			b.Fatal("wrong tile count")
		}
		return g.Map
	}
	b.Run("load", func(b *testing.B) {
		for b.Loop() {
			load(b)
		}
	})
	b.Run("lookup", func(b *testing.B) {
		m := load(b)
		i := 0
		for b.Loop() {
			at := positions[i]
			if tile := m.TileAt(at); tile == nil || tile.Position() != at {
				b.Fatal("wrong tile")
			}
			i = (i + 7919) % tileCount
		}
	})
	b.Run("miss", func(b *testing.B) {
		m := load(b)
		i := 0
		for b.Loop() {
			at := positions[i]
			at.X += 128 // No chunk here, even though the floor exists.
			if m.TileAt(at) != nil {
				b.Fatal("unexpected tile")
			}
			i = (i + 7919) % tileCount
		}
	})
}
