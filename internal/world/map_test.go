// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func TestGroundReplacement(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g := s.g
		tile := g.Map.TileAt(pos(111, 105, 7))
		old := tile.ground
		ground := mustItem(t, g, old.ID, 1)
		ac, bc := clients["Alice"], clients["Bob"]
		ac.verbose, bc.verbose = true, true
		am, bm := len(ac.events()), len(bc.events())
		if !g.addThing(nil, cyl{t: tile}, indexWhereever, ground) || tile.ground != ground || old.tile != nil {
			t.Fatal("replacement did not change the ground")
		}
		want := []string{fmt.Sprintf("updtile:%d@111,105,7#0:1", ground.ID), "updtile@111,105,7"}
		wantEvents(t, "Alice", only(since(ac, am), "updtile"), want)
		wantEvents(t, "Bob", only(since(bc, bm), "updtile"), want)
	})
}

func TestSparseMapFloorsAndEdges(t *testing.T) {
	g, _ := newTestGame(t)
	for _, xy := range []uint16{0, 7, 8, 31, 32, 0xFFFF} {
		a, b := pos(xy, 0xFFFF-xy, 0), pos(xy, 0xFFFF-xy, 15)
		for _, at := range []position.Position{a, b} {
			tile := newTile(at, true, nil)
			g.SetTile(at.X, at.Y, at.Z, tile)
			if g.Map.TileAt(at) != tile {
				t.Fatalf("tile %v missing after writing", at)
			}
		}
		if g.Map.TileAt(a) == g.Map.TileAt(b) || g.Map.GetTile(int32(a.X), int32(a.Y), 1) != nil {
			t.Errorf("%v coordinate floors are not isolated", a)
		}
	}
	if n := len(g.Map.chunks); n != 6 {
		t.Errorf("allocated blocks = %d, expected 6 (three regions, two floors)", n)
	}
	if g.Map.GetTile(1, 0xFFFE, 0) != nil || g.Map.GetTile(0x10000, 0, 0) != nil {
		t.Error("empty slot or out of u16 returned tile")
	}
}
