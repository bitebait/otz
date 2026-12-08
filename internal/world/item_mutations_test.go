// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestContainerCleanupDetachesDecayingChild(t *testing.T) {
	g, _ := newTestGame(t)
	tile := newTile(pos(110, 105, 7), true, nil)
	g.SetTile(tile.pos.X, tile.pos.Y, tile.pos.Z, tile)
	bag := mustItem(t, g, 1987, 1)
	torch := mustItem(t, g, 2051, 1)
	tile.InternalAddItem(bag)
	bag.internalAddThing(torch)
	torch.SetDuration(500)
	g.StartDecay(torch)
	g.cleanup()
	bucket := (g.lastBucket + 1) % decayBuckets
	if torch.parentContainer() != bag || !torch.HasParent() || torch.IsRemoved() || torch.UniqueID() != 0 ||
		torch.Decaying() != DECAYING_TRUE || !slices.Equal(g.decayItems[bucket], []*Item{torch}) {
		t.Fatal("the dynamic torch should be inside the placed bag and retained by the decay queue")
	}

	raid := &raidRun{refs: 2}
	torch.ensureExt().raid = raid
	var notified []*Item
	g.Scripts = &recScripts{onItemMove: func(_ *Creature, it *Item, _ *Tile, add bool) uint32 {
		if !add {
			notified = append(notified, it)
		}
		return 1
	}}
	if rv := g.RemoveItem(bag, -1); rv != enums.RET_NOERROR {
		t.Fatalf("bag removal: %v", rv)
	}
	if !bag.IsRemoved() || torch.parentContainer() != bag || !torch.HasParent() || !torch.IsRemoved() ||
		!slices.Equal(bag.Contents(), []*Item{torch}) {
		t.Error("before cleanup, the child must keep the parent and be removed by the ancestor")
	}

	for i := range 2 {
		g.cleanup()
		if torch.parentContainer() != nil || torch.HasParent() || !torch.IsRemoved() || len(bag.Contents()) != 0 {
			t.Errorf("cleanup %d: maintained parent=%t removed=%t children=%d", i+1, torch.HasParent(), torch.IsRemoved(), len(bag.Contents()))
		}
		if torch.Decaying() != DECAYING_TRUE || !slices.Equal(g.decayItems[bucket], []*Item{torch}) {
			t.Errorf("cleanup %d released the own decay reference", i+1)
		}
	}
	g.checkDecay()
	if torch.ID != 2051 || torch.Duration() != 0 || torch.Decaying() != DECAYING_FALSE ||
		torch.HasParent() || !torch.IsRemoved() || len(g.decayItems[bucket]) != 0 {
		t.Error("the bucket must release the torch removed without turning it")
	}
	if !slices.Equal(notified, []*Item{bag}) {
		t.Error("the disposal should notify only the removal of the pouch")
	}
	if torch.raidRun() != nil || raid.refs != 1 {
		t.Error("the discard should release exactly the torch raid reference")
	}
}

func TestContainerCleanupWaitsForContainerDecay(t *testing.T) {
	g, _ := newTestGame(t)
	tile := newTile(pos(110, 105, 7), true, nil)
	g.SetTile(tile.pos.X, tile.pos.Y, tile.pos.Z, tile)
	bag := mustItem(t, g, 1987, 1)
	corpse := mustItem(t, g, 5964, 1)
	torch := mustItem(t, g, 2051, 1)
	tile.InternalAddItem(bag)
	bag.internalAddThing(corpse)
	corpse.internalAddThing(torch)
	corpse.SetDuration(500)
	torch.SetDuration(1500)
	g.StartDecay(corpse)
	g.StartDecay(torch)
	g.cleanup()

	if bag.Type().AlwaysOnTop != torch.Type().AlwaysOnTop || bag.Type().Type == torch.Type().Type {
		t.Fatal("exchange needs to replace the bag with item of another type at the same level")
	}
	replacement := g.transformItem(bag, torch.ID, -1)
	if replacement == nil || replacement == bag || replacement.Tile() != tile || !bag.IsRemoved() || corpse.parentContainer() != bag {
		t.Fatal("the replacement bag must keep the corpse until the cleanup")
	}
	g.cleanup()
	if len(bag.Contents()) != 0 || corpse.HasParent() || !corpse.IsRemoved() ||
		corpse.Decaying() != DECAYING_TRUE || torch.parentContainer() != corpse || !slices.Equal(corpse.Contents(), []*Item{torch}) {
		t.Fatal("the loose corpse must keep the torch while the decay itself retains it")
	}

	g.checkDecay()
	if corpse.ID != 5964 || corpse.Decaying() != DECAYING_FALSE || len(corpse.Contents()) != 0 ||
		torch.HasParent() || !torch.IsRemoved() || torch.Decaying() != DECAYING_TRUE {
		t.Fatal("the bucket of the corpse must release the torch before her bucket")
	}
	g.checkDecay()
	if torch.ID != 2051 || torch.Duration() != 0 || torch.Decaying() != DECAYING_FALSE || torch.HasParent() {
		t.Fatal("the bucket of the torch should release it without turning it")
	}
}

func TestTransformSubtype(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		id := pick(t, g)
		bag := mustItem(t, g, id.container, 0)
		emptyWeight := bag.Weight()
		item := mustItem(t, g, id.stack, 9)
		bag.internalAddThing(item)
		for _, tc := range []struct {
			id    uint16
			count int32
			want  uint16
		}{
			{id.fluid, -1, 0},
			{id.charged, -1, uint16(g.Items.Get(int32(id.charged)).Charges)},
			{id.fluid, 7, 7},
		} {
			got := g.transformItem(item, tc.id, tc.count)
			if got != item || item.ID != tc.id || item.SubType() != tc.want || item.count != 1 {
				t.Fatalf("%d item: item=%v subtype=%d count=%d, expected subtype=%d", tc.id, got, item.SubType(), item.count, tc.want)
			}
			if want := emptyWeight + item.Weight(); bag.Weight() != want {
				t.Fatalf("weight after transform for %d: %v, expected %v", tc.id, bag.Weight(), want)
			}
		}
	})
}

func TestItemCanTransformByType(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	tile := newTile(pos(100, 100, 7), true, nil)
	tile.InternalAddItem(mustItem(t, g, id.ground, 0))
	g.SetTile(100, 100, 7, tile)
	it := mustItem(t, g, id.plain, 0)
	tile.InternalAddItem(it)
	it.setFlag(itemCannotTransform, true)
	if got := g.transformItem(it, id.plain+1, -1); got != it || it.ID != id.plain {
		t.Errorf("item that does not transform must return intact: %v id %d", got, it.ID)
	}
	it.setFlag(itemCannotTransform, false)
	if got := g.transformItem(it, id.charged, -1); got == nil {
		t.Error("with real canTransform the exchange happens")
	}
}

func TestInternalRemoveItemCanRemove(t *testing.T) {
	g, _ := newTestGame(t)
	sc := &fakeScripts{}
	g.Scripts = sc
	id := pick(t, g)
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	locker := uint16(enums.ITEM_LOCKER)
	if !g.Items.Get(int32(locker)).IsDepot() {
		t.Fatal("stock item 2589 should be a depot")
	}

	at := map[string]position.Position{"bed in house": pos(100, 100, 7), "bed outside house": pos(101, 100, 7), "depot": pos(102, 100, 7),
		"depot in house": pos(103, 100, 7), "ordinary item": pos(104, 100, 7), "container": pos(105, 100, 7)}
	spec := map[string]struct {
		id    uint16
		house uint32
	}{"bed in house": {id.bed, 1}, "bed outside house": {id.bed, 0}, "depot": {locker, 0}, "depot in house": {locker, 1},
		"ordinary item": {id.plain, 0}, "container": {id.container, 0}}
	built := map[string]*Item{}
	for name, p := range at {
		if err := g.LoadTile(p, 0, spec[name].house, []otbm.ItemData{{ID: ground}, {ID: spec[name].id}}); err != nil {
			t.Fatal(err)
		}
		it := g.Map.TileAt(p).Items()[0]
		if it.ID != spec[name].id {
			t.Fatalf("%s: item %d", name, it.ID)
		}
		it.attrs.SetInt("uid", int32(60000+len(built)))
		built[name] = it
	}
	if built["bed in house"].bedHouse() != g.Houses.Get(1, false) || built["bed outside house"].bedHouse() != nil {
		t.Fatalf("House::addBed links the bed to the house tile: inside=%v, outside=%v",
			built["bed in house"].bedHouse() != nil, built["bed outside house"].bedHouse() != nil)
	}

	for _, tc := range []struct {
		name string
		want enums.ReturnValue
	}{
		{"ordinary item", enums.RET_NOERROR}, {"container", enums.RET_NOERROR}, {"bed in house", enums.RET_NOERROR},
		{"bed outside house", enums.RET_NOTPOSSIBLE}, {"depot", enums.RET_NOTPOSSIBLE}, {"depot in house", enums.RET_NOTPOSSIBLE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := built[tc.name]
			tile := it.Tile()
			before, removedBefore := len(tile.Items()), len(sc.removed)
			if rv := g.RemoveItem(it, -1); rv != tc.want {
				t.Errorf("RemoveItem = %d, expected %d", rv, tc.want)
			}
			refused := tc.want != enums.RET_NOERROR
			if refused && (it.IsRemoved() || it.Tile() != tile || len(tile.Items()) != before || len(sc.removed) != removedBefore) {
				t.Errorf("refusal cannot remove or unregister uniqueid: removed=%v items %d→%d unregisters %d→%d",
					it.IsRemoved(), before, len(tile.Items()), removedBefore, len(sc.removed))
			}
			if !refused && (!it.IsRemoved() || len(tile.Items()) != before-1 || len(sc.removed) != removedBefore+1) {
				t.Errorf("removal should remove the item and unregister the uniqueid once: removed=%v items %d→%d unregisters %d→%d",
					it.IsRemoved(), before, len(tile.Items()), removedBefore, len(sc.removed))
			}
		})
	}

	t.Run("trade precheck", func(t *testing.T) {
		for i, name := range []string{"bed outside house", "depot", "depot in house", "bed in house"} {
			p := pos(100+uint16(i), 101, 7)
			if err := g.LoadTile(p, 0, spec[name].house, []otbm.ItemData{{ID: ground}, {ID: spec[name].id}}); err != nil {
				t.Fatal(err)
			}
			it := g.Map.TileAt(p).Items()[0]
			it.attrs.SetInt("uid", int32(62000+i))
			from, ok := itemCyl(it)
			if !ok {
				t.Fatalf("%s has no cylinder", name)
			}
			before := len(sc.removed)
			if rv := g.tradePreRemove(from, it); rv != enums.RET_NOTPOSSIBLE || len(sc.removed) != before || it.IsRemoved() {
				t.Errorf("%s: tradePreRemove = %d (expected %d), unregistrations %d→%d", name, rv, enums.RET_NOTPOSSIBLE, before, len(sc.removed))
			}
		}
		p := pos(106, 100, 7)
		if err := g.LoadTile(p, 0, 0, []otbm.ItemData{{ID: ground}, {ID: id.plain}}); err != nil {
			t.Fatal(err)
		}
		it := g.Map.TileAt(p).Items()[0]
		it.attrs.SetInt("uid", 61000)
		from, _ := itemCyl(it)
		before := len(sc.removed)
		if rv := g.tradePreRemove(from, it); rv != enums.RET_NOERROR || len(sc.removed) != before || it.IsRemoved() {
			t.Errorf("control: tradePreRemove = %d, %d→%d", rv, before, len(sc.removed))
		}
	})
}

func TestCopiesAttributesAfterSynchronousRemoval(t *testing.T) {
	at := pos(111, 105, 7)
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, client := s.g, clients["Alice"]
		client.verbose = true
		tile := g.Map.TileAt(at)
		old := mustItem(t, g, s.ids.plain, 0)
		if old.Type().AlwaysOnTop || !g.Items.Get(int32(s.ids.splash)).AlwaysOnTop {
			t.Error("the scenario needs to change the item layer")
			return
		}
		old.attrs.SetString("description", "antes")
		old.SetDuration(5000)
		old.SetDecaying(DECAYING_PENDING)
		tile.InternalAddItem(old)
		mark := len(client.events())
		var removed int
		s.scripts.onItemMove = func(_ *Creature, it *Item, from *Tile, add bool) uint32 {
			if it == old && !add {
				removed++
				if from != tile || !old.IsRemoved() || contains(tile.DownItems(), old) ||
					len(only(since(client, mark), "remtile@111,105,7#")) != 1 {
					t.Error("callback should see the off item and the posted removal")
				}
				old.attrs.SetString("description", "alterado no callback")
			}
			return 1
		}

		got := g.transformItem(old, s.ids.splash, -1)
		if got == nil || got == old || got.Tile() != tile || !old.IsRemoved() || removed != 1 {
			t.Error("the transformation should remove the old one once and insert the new one")
			return
		}
		desc, _ := got.attrs.String("description")
		if desc != "alterado no callback" || got.attrs.HasInt("duration") || got.Decaying() != DECAYING_FALSE {
			t.Errorf("copy after removal: description=%q decaying=%v", desc, got.Decaying())
		}
		old.attrs.SetString("description", "later change")
		if desc, _ = got.attrs.String("description"); desc != "alterado no callback" {
			t.Error("the attributes of the copy remain linked to those of the removed item")
		}
	})
}

func TestRemoveItemWithVirtualParent(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		item := mustItem(t, g, 2148, 2)
		item.attrs.SetInt("uid", 65000)
		if ret := g.RemoveItem(item, -1); ret != enums.RET_NOTPOSSIBLE {
			t.Errorf("fatherless removal = %v", ret)
		}
		item.SetVirtualParent()
		for _, count := range []int32{-1, 1, 0, 3, -2} {
			before := len(s.scripts.uniqueRemoves)
			if ret := g.RemoveItem(item, count); ret != enums.RET_NOERROR {
				t.Errorf("virtual removal with quantity %d = %v", count, ret)
			}
			if item.IsRemoved() || item.ItemCount() != 2 || item.HasParent() || item.UniqueID() != 65000 {
				t.Errorf("virtual removal with amount %d moved the parent, attribute or balance", count)
			}
			got := s.scripts.uniqueRemoves[before:]
			if len(got) != 1 || got[0] != item {
				t.Errorf("virtual removal with amount %d deregistered UID %d times", count, len(got))
			}
		}
		depot := &Item{kind: kindDepot}
		depot.SetVirtualParent()
		if ret := g.RemoveItem(depot, -1); ret != enums.RET_NOTPOSSIBLE || depot.IsRemoved() {
			t.Errorf("virtual depot removal = %v, removed=%t", ret, depot.IsRemoved())
		}
	})
}

func TestTransformItem(t *testing.T) {
	g, _ := newTestGame(t)
	ids := pick(t, g)
	tile := newTile(position.New(100, 100, 7), true, nil)
	tile.InternalAddItem(mustItem(t, g, ids.ground, 0))
	g.SetTile(100, 100, 7, tile)
	stack := mustItem(t, g, ids.stack, 5)
	tile.InternalAddItem(stack)
	if got := g.transformItem(stack, stack.ID, 3); got != stack || stack.ItemCount() != 3 {
		t.Errorf("transformation to 3: %v %d", got, stack.ItemCount())
	}
	if got := g.transformItem(stack, stack.ID, 3); got != stack {
		t.Error("same id and same count returns the item itself")
	}
	if got := g.transformItem(stack, stack.ID, 0); got != nil || !stack.IsRemoved() || len(tile.Items()) != 0 {
		t.Errorf("stackable count 0 must remove: %v removed=%v items=%d", got, stack.IsRemoved(), len(tile.Items()))
	}
	orphan := mustItem(t, g, ids.plain, 0)
	if g.transformItem(orphan, ids.plain+1, -1) != nil {
		t.Error("fatherless item should return nil")
	}
	charged := mustItem(t, g, 7869, 0)
	charged.SetCharges(1)
	tile.InternalAddItem(charged)
	if got := g.transformItem(charged, 7869, 0); got != charged || charged.ID != 2383 {
		t.Errorf("7869 load-free should turn 2383: %v id %d", got, charged.ID)
	}
	pile := mustItem(t, g, ids.stack, 10)
	tile.InternalAddItem(pile)
	if g.internalRemoveItem(pile, 4) != enums.RET_NOERROR || pile.ItemCount() != 6 {
		t.Errorf("partial removal: %d", pile.ItemCount())
	}
	if g.internalRemoveItem(pile, 7) == enums.RET_NOERROR {
		t.Error("remove more than the stack should fail")
	}
	if g.internalRemoveItem(pile, -1) != enums.RET_NOERROR || !pile.IsRemoved() {
		t.Error("remove all")
	}
	_ = items.ChangeNone
}

func TestTransformItemTypeBranches(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		id := pick(t, g)
		tile := g.Map.TileAt(pos(111, 105, 7))
		if g.Items.Get(int32(id.plain)).AlwaysOnTop || g.Items.Get(int32(id.magicField)).AlwaysOnTop || !g.Items.Get(int32(id.splash)).AlwaysOnTop {
			t.Fatal("catalog pre-condition: plain and magic field are not alwaysOnTop; splash is")
		}
		old := mustItem(t, g, id.plain, 0)
		tile.InternalAddItem(old)
		stack := tile.clientIndexOfItem(old, alice)
		tileMark := len(cl["Alice"].events())
		got := g.transformItem(old, id.magicField, -1)
		if got == nil || got == old || got.ID != id.magicField || !old.IsRemoved() || got.Tile() != tile || !tile.HasFlag(TILESTATE_MAGICFIELD) {
			t.Fatalf("different type: %v removed=%v", got, old.IsRemoved())
		}
		wantEvents(t, "replacement on the tile", only(since(cl["Alice"], tileMark), "updtile:"),
			[]string{fmt.Sprintf("updtile:%d@111,105,7#%d:%d", got.ID, stack, got.SubType())})
		if g.internalRemoveItem(got, -1) != enums.RET_NOERROR || tile.HasFlag(TILESTATE_MAGICFIELD) {
			t.Error("removing the field should clear TILESTATE_MAGICFIELD")
		}
		down := mustItem(t, g, id.plain, 0)
		down.attrs.SetString("description", "marcado")
		down.attrs.SetInt("duration", 5000)
		tile.InternalAddItem(down)
		top := g.transformItem(down, id.splash, -1)
		if top == nil || top == down || !down.IsRemoved() || !contains(tile.TopItems(), top) || contains(tile.DownItems(), down) {
			t.Fatalf("alwaysOnTop: %v", top)
		}
		if d, _ := top.attrs.String("description"); d != "marcado" || top.attrs.HasInt("duration") {
			t.Error("copyAttributes: keeps attributes and erases duration/decaying")
		}
		if top.FluidType() != 0 {
			t.Errorf("new splash fluid = %d, expected 0 (amount 0)", top.FluidType())
		}
		back := g.transformItem(top, id.plain, 1)
		if back == nil || !contains(tile.DownItems(), back) || contains(tile.TopItems(), top) {
			t.Errorf("top to bottom: %v", back)
		}
		keep := mustItem(t, g, id.plain, 0)
		keep.setParentPlayer(alice)
		alice.inventory[SLOT_RING] = keep
		mark := len(cl["Alice"].events())
		other := find(t, g, "different type without alwaysOnTop", func(it *items.ItemType) bool {
			return it.Type != items.TypeNone && !it.AlwaysOnTop && it.Group == items.GroupNone && !it.IsContainer()
		})
		swapped := g.transformItem(keep, other, -1)
		if swapped == nil || alice.inventory[SLOT_RING] != swapped || !keep.IsRemoved() || swapped.parentPlayer() != alice {
			t.Fatalf("slot swap: %v", swapped)
		}
		wantEvents(t, "change in slot", only(since(cl["Alice"], mark), "stats", "updinv:", "reminv:"),
			[]string{fmt.Sprintf("updinv:%d:%d:%d", SLOT_RING, other, swapped.SubType()), "stats", "stats"})
	})
}

func TestTileTransformFlags(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	g := e.s.g
	blockID := find(t, g, "ground obstacle", func(it *items.ItemType) bool {
		return !it.IsGroundTile() && it.BlockSolid && !it.AlwaysOnTop && it.Type == g.Items.Get(int32(e.s.ids.plain)).Type
	})
	e.s.must(func() {
		p := e.s.pl("Alice")
		at := pos(111, 105, 7)
		tile, lower := e.s.tile(at.X, at.Y, at.Z, 293), e.s.tile(at.X, at.Y, at.Z+1, e.s.ids.ground)
		tile.SetFlag(TILESTATE_NOLOGOUT)
		ground := tile.ground
		flags := uint32(0)
		if tile.queryDestination(g, &p.Creature, &flags) != tile {
			t.Error("the grass should keep the destination on the original floor")
		}
		if g.TransformItem(ground, 294, -1) != ground || !tile.floorChange(items.ChangeDown) {
			t.Error("opening the hole should set FLOORCHANGE_DOWN")
		}
		if dst := tile.queryDestination(g, &p.Creature, &flags); dst != lower || flags&FLAG_NOLIMIT == 0 {
			t.Error("the hole should lead to the floor below")
		}
		flags = 0
		if g.TransformItem(ground, 293, -1) != ground || tile.floorChange(items.ChangeNone) ||
			tile.queryDestination(g, &p.Creature, &flags) != tile || !tile.HasFlag(TILESTATE_NOLOGOUT) {
			t.Error("closing the hole should restore the destination and preserve the flag of the map")
		}

		blocker := mustItem(t, g, blockID, 1)
		other := mustItem(t, g, blockID, 1)
		tile.InternalAddItem(blocker)
		tile.InternalAddItem(other)
		if tile.queryAddCreature(&p.Creature, 0) == enums.RET_NOERROR {
			t.Error("obstacle did not block")
		}
		if g.TransformItem(blocker, e.s.ids.plain, -1) != blocker || !tile.HasFlag(TILESTATE_BLOCKSOLID) {
			t.Error("the other obstacle should still cause BLOCKSOLID")
		}
		if g.TransformItem(other, e.s.ids.plain, -1) != other || tile.HasFlag(TILESTATE_BLOCKSOLID) ||
			tile.queryAddCreature(&p.Creature, 0) != enums.RET_NOERROR {
			t.Error("to transform both obstacles should release the step")
		}
		if g.TransformItem(blocker, blockID, -1) != blocker || !tile.HasFlag(TILESTATE_BLOCKSOLID) ||
			tile.queryAddCreature(&p.Creature, 0) == enums.RET_NOERROR {
			t.Error("restoring the obstacle should block the step")
		}
	})
}
