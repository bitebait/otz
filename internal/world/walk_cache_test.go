// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestWalkCacheTileRemoval(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		start, east, below := pos(200, 200, 7), pos(201, 200, 7), pos(201, 200, 8)
		for _, at := range []position.Position{start, east, below} {
			s.tile(at.X, at.Y, at.Z, s.ids.ground)
		}
		walker := placeWalkCacheRat(t, g, start)
		blocker := placeWalkCacheRat(t, g, east)
		otherFloor := placeWalkCacheRat(t, g, below)
		if _, ok := g.getPathTo(walker, east, -1); ok {
			t.Fatal("Occupant should block the route")
		}
		if !g.RemoveCreature(otherFloor) || g.canWalkTo(walker, east) != nil {
			t.Error("removal on the other floor changed the occupation of the corridor")
		}
		if !g.RemoveCreature(blocker) {
			t.Fatal("removal of the occupant")
		}
		if route, ok := g.getPathTo(walker, east, -1); !ok || len(route) != 1 || route[0] != position.EAST {
			t.Errorf("route after vacancy=%v, %v", route, ok)
		}
	})
}

func TestWalkCacheMapEdge(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		start, across, diagonal := pos(0, 200, 7), pos(65535, 200, 7), pos(65535, 201, 7)
		for _, at := range []position.Position{start, across, diagonal} {
			s.tile(at.X, at.Y, at.Z, s.ids.ground)
		}
		walker := placeWalkCacheRat(t, g, start)
		if _, known := walker.monster.cachedWalkable(across); known || g.canWalkTo(walker, across) == nil {
			t.Fatal("Tile from the other border should fall into query outside the cache")
		}
		params := newFindPathParams()
		params.maxSearchDist, params.minTargetDist, params.maxTargetDist = -1, 0, 0
		params.clearSight = false

		// The exact A* search stops at an initial estimate of at least 100000.
		if route, ok := g.getPathTo(walker, across, 1); ok || len(route) != 0 {
			t.Errorf("exact search in horizontal jump: route=%v, found=%t, expected empty list and false", route, ok)
		}
		if route, ok := g.getPathTo(walker, diagonal, 1); ok || len(route) != 0 {
			t.Errorf("exact search in diagonal jump: route=%v, found=%t, expected empty list and false", route, ok)
		}
		// Coordinates wrap as uint16 in search. Reconstruction accepts one-step differences in int32.
		if route, ok := g.getPathToEx(walker, across, params); !ok || len(route) != 0 {
			t.Errorf("search for position in horizontal jump: route=%v, found=%t, expected empty list and true", route, ok)
		}
		if route, ok := g.getPathToEx(walker, diagonal, params); !ok || len(route) != 1 || route[0] != position.SOUTH {
			t.Errorf("search for position in diagonal jump: route=%v, found=%t, expected a south step", route, ok)
		}
	})
}

func TestMonsterWalkCacheItemNotifications(t *testing.T) {
	s, _ := moveScenario(t)
	catalog := loadIsolatedTestCatalog(t)
	for _, id := range []int32{293, 294} {
		typ := catalog.Get(id)
		typ.BlockSolid, typ.BlockPathFind = false, false
	}
	s.must(func() {
		g := s.g
		g.Items = catalog
		floorBlock := find(t, g, "floor with BlockPathFind", func(typ *items.ItemType) bool {
			return typ.IsGroundTile() && typ.BlockPathFind && !typ.BlockSolid
		})
		blockID := find(t, g, "solid obstacle", func(typ *items.ItemType) bool {
			return typ.BlockSolid && !typ.IsGroundTile() && !typ.IsMagicField()
		})
		start, east, south := pos(108, 105, 7), pos(109, 105, 7), pos(108, 106, 7)
		s.tile(east.X, east.Y, east.Z, 293)
		s.tile(south.X, south.Y, south.Z, 293)
		eastGround := g.Map.TileAt(east).ground
		field := placeItem(t, g, south, findNonBlockingFireField(t, g))
		stack := placeItem(t, g, south, arrowsID)
		stack.SetItemCount(5)
		under := pos(south.X, south.Y, south.Z+1)
		s.tile(under.X, under.Y, under.Z, 293)
		underBlock := placeItem(t, g, under, blockID)
		rat := placeWalkCacheRat(t, g, start)

		expect := func(label string, at position.Position, dir position.Direction, want bool) {
			t.Helper()
			route, found := g.getPathTo(rat, at, -1)
			if found != want || found && !slices.Equal(route, []position.Direction{dir}) {
				t.Errorf("%s: route=%v, found=%t, expected=%t", label, route, found, want)
			}
			if rat.Position() != start {
				t.Errorf("%s: Monster left %v for %v", label, start, rat.Position())
			}
		}
		remove := func(it *Item, count int32) {
			t.Helper()
			if rv := g.internalRemoveItem(it, count); rv != enums.RET_NOERROR {
				t.Fatalf("Removal of %d: %v", it.ID, rv)
			}
		}
		add := func(at position.Position, id uint16) *Item {
			t.Helper()
			it := mustItem(t, g, id, 1)
			if !g.addThing(nil, cyl{t: g.Map.TileAt(at)}, indexWhereever, it) {
				t.Fatalf("addition of %d in %v", id, at)
			}
			return it
		}

		expect("initial ground", east, position.EAST, true)
		eastGround = g.TransformItem(eastGround, 294, -1)
		expect("old bit 1 after a floor change", east, position.EAST, true)
		if rat.monster.canWalkTo(position.EAST) || g.MoveCreature(rat, position.EAST, FLAG_PATHFINDING) == enums.RET_NOERROR {
			t.Error("Step accepted change of pace")
		}
		eastGround = g.TransformItem(eastGround, 293, -1)
		eastGround = g.TransformItem(eastGround, floorBlock, -1)
		expect("update with BlockPathFind on the new type", east, position.EAST, false)
		eastGround = g.TransformItem(eastGround, 293, -1)
		expect("update with BlockPathFind on the previous type", east, position.EAST, true)
		remove(eastGround, 1)
		expect("ground removal", east, position.EAST, false)
		add(east, 293)
		expect("ground addition", east, position.EAST, true)

		expect("field before it becomes visible", south, position.SOUTH, false)
		remove(field, 1)
		expect("old bit 0 after removing the field", south, position.SOUTH, false)
		if rat.monster.canWalkTo(position.SOUTH) {
			t.Error("local step ignored bit 0")
		}
		remove(underBlock, 1)
		if g.canWalkTo(rat, under) != nil {
			t.Error("cache accepted another floor")
		}
		expect("solid removal on another floor", south, position.SOUTH, false)
		remove(stack, 1)
		if stack.ItemCount() != 4 {
			t.Errorf("partial stack: %d", stack.ItemCount())
		}
		expect("partial reduction without flags", south, position.SOUTH, false)
		add(south, uint16(arrowsID))
		expect("addition of an item without flags", south, position.SOUTH, true)
		block := add(south, blockID)
		expect("addition of a solid obstacle", south, position.SOUTH, false)
		remove(block, 1)
		expect("removal of a solid obstacle", south, position.SOUTH, true)
		if !rat.monster.canWalkTo(position.SOUTH) {
			t.Error("local step refused revalidated tile")
		}
	})
}

func TestMonsterWalkCacheMovement(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		start, next := pos(200, 200, 7), pos(201, 201, 7)
		stale := pos(200, 201, 7)
		entering := []position.Position{pos(212, 201, 7), pos(201, 212, 7), pos(212, 212, 7)}
		for _, at := range append([]position.Position{start, next, stale}, entering...) {
			s.tile(at.X, at.Y, at.Z, s.ids.ground)
		}
		floor := pos(201, 201, 8)
		floorNext := pos(202, 201, 8)
		s.tile(floor.X, floor.Y, floor.Z, s.ids.ground)
		s.tile(floorNext.X, floorNext.Y, floorNext.Z, s.ids.ground)
		id := findNonBlockingFireField(t, g)
		field := placeItem(t, g, stale, id)
		rat := placeWalkCacheRat(t, g, start)
		fieldAtStart := mustItem(t, g, id, 1)
		if !g.addThing(nil, cyl{t: rat.tile}, indexWhereever, fieldAtStart) {
			t.Fatal("field in source tile")
		}
		for _, item := range []*Item{field, fieldAtStart} {
			if rv := g.internalRemoveItem(item, 1); rv != enums.RET_NOERROR {
				t.Fatalf("Field removal: %v", rv)
			}
		}

		for _, at := range entering {
			if _, known := rat.monster.cachedWalkable(at); known || g.canWalkTo(rat, at) == nil {
				t.Errorf("in the 12 distance, expected to correct the direct query in %v", at)
			}
		}
		if rv := g.MoveCreature(rat, position.SOUTHEAST, FLAG_PATHFINDING); rv != enums.RET_NOERROR || rat.Position() != next {
			t.Fatalf("diagonal step: %v in %v", rv, rat.Position())
		}
		if g.canWalkTo(rat, stale) != nil || g.canWalkTo(rat, start) == nil {
			t.Error("step should preserve the overlap and revalidate the unoccupied tile")
		}
		for _, at := range entering {
			if free, known := rat.monster.cachedWalkable(at); !known || !free {
				t.Errorf("in 11 distance, expected 1 bit of the new track in %v", at)
			}
		}
		other := placeWalkCacheRat(t, g, start)
		if g.canWalkTo(rat, start) != nil {
			t.Error("appearance did not mark the busy tile")
		}
		if rv := g.MoveCreature(other, position.SOUTH, FLAG_PATHFINDING); rv != enums.RET_NOERROR {
			t.Fatalf("Other monster movement: %v", rv)
		}
		if g.canWalkTo(rat, start) == nil || g.canWalkTo(rat, stale) != nil {
			t.Error("observed movement did not update the two tiles")
		}
		if !g.removeCreature(other, false) || g.canWalkTo(rat, stale) == nil {
			t.Error("Missing did not release the tile")
		}
		if rv := g.internalTeleport(rat, nil, floor, true, 0, false); rv != enums.RET_NOERROR || rat.Position() != floor ||
			g.canWalkTo(rat, next) != nil || g.canWalkTo(rat, floorNext) == nil {
			t.Errorf("Teleporte did not reconstruct the cache on the new floor: %v in %v", rv, rat.Position())
		}
	})
}

func findNonBlockingFireField(t *testing.T, g *Game) uint16 {
	t.Helper()
	return find(t, g, "fire field without blocking flags", func(typ *items.ItemType) bool {
		return typ.IsMagicField() && typ.Condition != nil && uint32(typ.Condition.Type) == conditionFire &&
			!typ.BlockSolid && !typ.BlockPathFind && !typ.IsGroundTile()
	})
}

func placeWalkCacheRat(t *testing.T, g *Game, at position.Position) *Creature {
	t.Helper()
	rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20})
	if !g.placeCreature(rat, at, false) || rat.Position() != at {
		t.Fatalf("monster not put in %v", at)
	}
	return rat
}

func TestMonsterConditionRefreshesWalkCache(t *testing.T) {
	s, _ := combatScenario(t, "")
	s.must(func() {
		g := s.g
		at := pos(109, 105, 7)
		placeItem(t, g, at, findNonBlockingFireField(t, g))
		c := placeWalkCacheRat(t, g, pos(108, 105, 7))
		m := c.monster
		check := func(stage string, walkable, idle bool) {
			t.Helper()
			got, known := m.cachedWalkable(at)
			if !known || got != walkable || m.idle != idle {
				t.Errorf("%s: cache=(%t, %t) idle=%t, expected free=%t idle=%t", stage, got, known, m.idle, walkable, idle)
			}
		}
		check("before adding the condition", false, true)
		spec := ConditionSpec{Type: conditionFire, Ticks: 4000, Delayed: true, Damage: &DamageSpec{Period: -5, TickInterval: 2000}}
		if _, ok := c.addCondition(spec); !ok {
			t.Fatal("condition of fire refused")
		}
		check("with fire", true, false)
		c.removeConditions(conditionFire)
		check("after removing the condition", false, true)
	})
}

func TestWalkCacheTeleport(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		start, before, after := pos(200, 200, 7), pos(201, 200, 7), pos(200, 200, 8)
		for _, at := range []position.Position{start, before, after} {
			s.tile(at.X, at.Y, at.Z, s.ids.ground)
		}
		rat := placeWalkCacheRat(t, s.g, start)
		if free, known := rat.monster.cachedWalkable(before); !known || !free {
			t.Fatal("walkable neighbor missing from the original cache")
		}
		if rv := s.g.internalTeleport(rat, nil, after, true, 0, false); rv != enums.RET_NOERROR {
			t.Fatalf("teleport: %v", rv)
		}
		if free, known := rat.monster.cachedWalkable(pos(201, 200, 8)); !known || free {
			t.Errorf("absent neighbor: walkable=%t, known=%t", free, known)
		}
	})
}
