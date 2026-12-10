// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestAStarReopensClosedNode(t *testing.T) {
	g, _ := newTestGame(t)
	ground := find(t, g, "walkable ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && it.Speed > 0 && !it.BlockSolid
	})

	for _, at := range []position.Position{
		pos(101, 100, 7), pos(101, 101, 7), pos(101, 103, 7),
		pos(100, 102, 7), pos(100, 103, 7),
		pos(102, 101, 7), pos(102, 102, 7), pos(102, 103, 7),
	} {
		tile := newTile(at, true, nil)
		tile.InternalAddItem(mustItem(t, g, ground, 1))
		g.SetTile(at.X, at.Y, at.Z, tile)
	}
	c := &Creature{g: g, tile: g.Map.TileAt(pos(101, 100, 7))}
	got, ok := g.getPathTo(c, pos(101, 103, 7), -1)
	want := []position.Direction{position.SOUTH, position.EAST, position.SOUTH, position.SOUTH, position.WEST}
	if !ok || !slices.Equal(got, want) {
		t.Fatalf("route after reopening node=%v, %t, expected %v", got, ok, want)
	}
}

func TestPathToExStraightAndCosts(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		fpp := alice.pathSearchParams()
		dirs, ok := g.getPathToEx(&alice.Creature, pos(114, 105, 7), fpp)
		if !ok || fmt.Sprint(dirs) != fmt.Sprint([]position.Direction{position.EAST, position.EAST, position.EAST}) {
			t.Errorf("reta: %v %v", dirs, ok)
		}
		dirs, ok = g.getPathToEx(&alice.Creature, pos(112, 107, 7), fpp)
		if !ok || fmt.Sprint(dirs) != fmt.Sprint([]position.Direction{position.SOUTH, position.EAST}) {
			t.Errorf("Diagonal cost: %v %v (expected S, L)", dirs, ok)
		}
		dirs, ok = g.getPathToEx(&alice.Creature, pos(111, 105, 7), fpp)
		if !ok || len(dirs) != 0 {
			t.Errorf("close by: %v %v", dirs, ok)
		}
		if _, ok := g.getPathToEx(&alice.Creature, pos(114, 105, 6), fpp); ok {
			t.Error("a different floor has no path")
		}
		for _, x := range []uint16{111, 112} {
			f := mustItem(t, g, itemFireField, 0)
			g.Map.TileAt(pos(x, 105, 7)).InternalAddItem(f)
		}
		dirs, ok = g.getPathToEx(&alice.Creature, pos(115, 105, 7), fpp)
		want := []position.Direction{position.NORTH, position.EAST, position.EAST, position.EAST, position.EAST}
		if !ok || fmt.Sprint(dirs) != fmt.Sprint(want) {
			t.Errorf("route with field: %v %v (expected N, L, L, L, L, cost 50)", dirs, ok)
		}
		for _, at := range walk(alice.Position(), dirs) {
			if g.Map.TileAt(at).FieldItem() != nil {
				t.Errorf("the %v path passes through the field in %v", dirs, at)
			}
		}
	})
}

func TestPathToExNodeLimit(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(100, 110, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		fpp := newFindPathParams()
		fpp.minTargetDist, fpp.maxTargetDist = 0, 1
		target := pos(110, 110, 7)
		if _, ok := g.getPathToEx(&alice.Creature, target, fpp); ok {
			t.Error("Without maxSearchDist, 10 houses pass from 100 closed us: no way")
		}
		fpp.maxSearchDist = 12
		if dirs, ok := g.getPathToEx(&alice.Creature, target, fpp); !ok || len(dirs) != 9 {
			t.Errorf("with maxSearchDist 12: %v %v", dirs, ok)
		}
		// The nearby target fits within the 100 closed-node budget.
		if dirs, ok := g.getPathToEx(&alice.Creature, pos(103, 110, 7), fpp); !ok || len(dirs) != 2 {
			t.Errorf("Target close: %v %v", dirs, ok)
		}
	})
}

func TestPathToAStar(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		dirs, ok := g.getPathTo(&alice.Creature, pos(113, 105, 7), -1)
		if !ok || fmt.Sprint(dirs) != fmt.Sprint([]position.Direction{position.EAST, position.EAST, position.EAST}) {
			t.Errorf("A*: %v %v", dirs, ok)
		}
		if _, ok := g.getPathTo(&alice.Creature, pos(300, 300, 7), -1); ok {
			t.Error("destination without tile")
		}
		if _, ok := g.getPathTo(&alice.Creature, pos(113, 105, 6), -1); ok {
			t.Error("different floor")
		}
		dirs, ok = g.getPathTo(&alice.Creature, pos(112, 107, 7), -1)
		if !ok || len(dirs) != 4 {
			t.Errorf("A* a (112,107): %v %v", dirs, ok)
		}
	})
}

func TestPathFloorAndDeathReturn(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		fpp := p.pathSearchParams()
		fpp.clearSight = false
		if dirs, ok := g.getPathToEx(&p.Creature, pos(111, 105, 8), fpp); ok {
			t.Errorf("route between floors without checking vision: %v", dirs)
		}
		p.masterPos = pos(112, 105, 8)
		landing := pos(113, 105, 7)
		step := newTile(p.masterPos, true, nil)
		step.flags |= TILESTATE_FLOORCHANGE | TILESTATE_FLOORCHANGE_EAST
		g.SetTile(p.masterPos.X, p.masterPos.Y, p.masterPos.Z, step)
		p.lootDrop, p.health = lootDropNone, 0
		g.playerDropCorpse(p, nil)
		if p.Position() != landing || p.health != p.healthMax || p.lootDrop != lootDropFull {
			t.Errorf("return without a corpse: position=%v, health=%d, loot=%d", p.Position(), p.health, p.lootDrop)
		}
	})
}

func TestPathNodeOrder(t *testing.T) {
	nodes := pathNodePool.Get().(*aStarNodes)
	defer nodes.release()
	nodes.putNode(-1, 0, 0, -1, 20, 0)
	nodes.putNode(-1, 65535, 0, -1, 20, 0)
	nodes.putNode(-1, 0, 65535, -1, 10, 0)
	if got := nodes.popBest(); got != 2 || nodes.countClosed() != 1 {
		t.Fatalf("lowest cost = %d, closed nodes = %d", got, nodes.countClosed())
	}
	nodes.putNode(nodes.inList(0, 65535), 0, 65535, 1, 5, 0)
	nodes.putNode(nodes.inList(65535, 0), 65535, 0, 0, 5, 0)
	nodes.putNode(-1, 65535, 65535, -1, 100000, 0)
	for _, want := range []int{1, 2, 0, -1} {
		if got := nodes.popBest(); got != want {
			t.Fatalf("Next node=%d, expected %d", got, want)
		}
	}
}
