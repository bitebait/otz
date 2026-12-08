// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestContainerUpdateHook(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		id := pick(t, g)
		backpack := find(t, g, "backpack", func(it *items.ItemType) bool { return it.Name == "backpack" && it.IsContainer() })
		bag := mustItem(t, g, backpack, 0)
		g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(bag)
		stack := mustItem(t, g, id.stack, 5)
		if rv, _ := g.AddContainerItem(bag, stack); rv != enums.RET_NOERROR {
			t.Fatalf("AddContainerItem: %d", rv)
		}
		type call struct {
			window   uint8
			old, nu  *Item
			receiver string
		}
		var calls []call
		g.containerUpdated = func(p *Player, w uint8, c, o, n *Item) {
			if c != bag {
				t.Error("wrong container")
			}
			calls = append(calls, call{w, o, n, p.name})
		}
		g.transformItem(stack, stack.ID, 3)
		if len(calls) != 0 {
			t.Fatal("no one has the container open")
		}
		alice.addContainer(2, bag)
		g.transformItem(stack, stack.ID, 4)
		if len(calls) != 1 || calls[0].window != 2 || calls[0].old != stack || calls[0].nu != stack || calls[0].receiver != "Alice" {
			t.Fatalf("update: %+v", calls)
		}
		other := find(t, g, "different type without alwaysOnTop", func(it *items.ItemType) bool {
			return it.Type != items.TypeNone && !it.AlwaysOnTop && it.Group == items.GroupNone && !it.IsContainer()
		})
		pick1 := find(t, g, "common catchable item", func(it *items.ItemType) bool {
			return it.Group == items.GroupNone && it.Type == items.TypeNone && !it.Stackable && it.Charges == 0 && it.Pickupable && !it.AlwaysOnTop && it.DecayTime == 0
		})
		fresh := mustItem(t, g, pick1, 0)
		if rv, _ := g.AddContainerItem(bag, fresh); rv != enums.RET_NOERROR || fresh.parentContainer() != bag {
			t.Fatalf("AddContainerItem(fresh): %d", rv)
		}
		calls = nil
		repl := g.transformItem(fresh, other, -1)
		if repl == nil || repl == fresh || repl.parentContainer() != bag {
			t.Fatalf("transformItem: %v (type %d → %d)", repl, g.Items.Get(int32(id.plain)).Type, g.Items.Get(int32(other)).Type)
		}
		if len(calls) != 1 || calls[0].old != fresh || calls[0].nu != repl {
			t.Fatalf("replace: %+v", calls)
		}
		alice.addContainer(2, bag)
		calls = nil
		g.Map.TileAt(pos(111, 105, 7)).removeItem(bag)
		g.Map.TileAt(pos(120, 105, 7)).InternalAddItem(bag)
		g.transformItem(stack, stack.ID, 2)
		if len(calls) != 0 {
			t.Errorf("outside the 2 places: %+v", calls)
		}
	})
}

// The backpack and its boots both contribute to the capacity sent on login.
func TestLoginContainerWeight(t *testing.T) {
	s, _ := dfScenario(t, itemRec(int32(SLOT_BACKPACK), bagID, 1, itemRec(0, bootsID, 1)))
	s.must(func() {
		p := s.pl("Alice")
		bag := p.inventory[SLOT_BACKPACK]
		if bag == nil || len(bag.Contents()) != 1 {
			t.Fatalf("backpack: %v", bag)
		}
		if bag.ext.totalWeight != 7.5 || bag.Weight() != 25.5 {
			t.Errorf("totalWeight %v and Weight %v, expected 7.5 and 25.5", bag.ext.totalWeight, bag.Weight())
		}
		if got := uint32(p.FreeCapacity() * 100); got != 37450 {
			t.Errorf("free capacity in 0xA0: %d, expected 37450", got)
		}
	})
	s2, _ := dfScenario(t, itemRec(int32(SLOT_BACKPACK), bagID, 1))
	s2.must(func() {
		if got := uint32(s2.pl("Alice").FreeCapacity() * 100); got != 38200 {
			t.Errorf("without boot: %d, expected 38200", got)
		}
	})
}

func TestContainerParentAndPosition(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		inner := mustItem(t, g, bagID, 1)
		bag.AddItem(inner)
		for i := 0; i <= 128; i++ {
			inner.AddItem(mustItem(t, g, 2376, 1))
		}
		p.addContainer(9, inner)
		p.addContainer(2, inner)
		last := inner.Contents()[128]
		at := pos(0xffff, 0x49, 0xff80)
		if got, _ := g.internalGetThing(p, at, 0, 0, stackposMove); got != last {
			t.Errorf("Z with signal extension: %p, expected %p", got, last)
		}
		if got, idx := g.itemPosition(last); got != pos(0xffff, 0x49, 128) || idx != 128 {
			t.Errorf("item position in container: %v [%d]", got, idx)
		}
		if got, idx := g.itemPosition(bag); got != pos(0xffff, uint16(SLOT_BACKPACK), 0) || idx != int16(SLOT_BACKPACK) {
			t.Errorf("backpack slot position: %v [%d]", got, idx)
		}
		index, flags := int32(254), uint32(0)
		var target *Item
		if got := g.queryDestination(cyl{c: inner}, &index, last, &target, &flags); got.c != bag || index != -1 {
			t.Errorf("index 254 did not go up: %v, %d", got, index)
		}
	})
}

func TestGroundBagWindowsAndRemovalActor(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		p.addContainer(9, bag)
		p.addContainer(2, bag)
		tile := g.Map.TileAt(pos(111, 105, 7))
		mark := len(cl["Alice"].events())
		if ret, _ := g.internalMoveItem(&p.Creature, cyl{p: p}, cyl{t: tile}, bag, -1, 1, 0); ret != enums.RET_NOERROR {
			t.Fatal(ret)
		}
		wantEvents(t, "container on the ground", only(since(cl["Alice"], mark), "container:", "closecont:"),
			[]string{fmt.Sprintf("container:9:%d:false", bagID), fmt.Sprintf("container:2:%d:false", bagID),
				fmt.Sprintf("container:9:%d:false", bagID), fmt.Sprintf("container:2:%d:false", bagID)})
		sword := mustItem(t, g, 2376, 1)
		bag.AddItem(sword)
		calls := 0
		s.scripts.onItemMove = func(actor *Creature, item *Item, at *Tile, add bool) uint32 {
			if item == sword && !add && at == tile && actor == &p.Creature {
				calls++
			}
			return 1
		}
		g.internalMoveItem(&p.Creature, cyl{c: bag}, cyl{t: p.tile}, sword, -1, 1, 0)
		if calls != 1 {
			t.Errorf("bag removal on the ground: %d events with actor", calls)
		}
	})
}

func TestBackpackWindow(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		bag := mustItem(t, g, bagID, 1)
		g.AddPlayerItem(alice, bag, false, SLOT_BACKPACK)
		boots := placeItem(t, g, pos(111, 105, 7), bootsID)

		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(111, 105, 7), bootsSpr, 1, slotPos(SLOT_BACKPACK), 1)
		if boots.parentContainer() != bag || len(bag.Contents()) != 1 {
			t.Fatalf("boots didn't get into the backpack: %v", cl["Alice"].events()[am:])
		}
		if n := len(only(since(cl["Alice"], am), "addcont")); n != 0 {
			t.Errorf("closed backpack received 0x70: %d", n)
		}

		am = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, slotPos(SLOT_BACKPACK), 0, 3, bagSpr, false)
		wantEvents(t, "0x6E", only(since(cl["Alice"], am), "container:", "closecont"), []string{"container:3:1988:false"})
		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, slotPos(SLOT_BACKPACK), 0, 3, bagSpr, false)
		wantEvents(t, "0x6F", only(since(cl["Alice"], am), "container:", "closecont"), []string{"closecont:3"})
		alice.nextAction = 0
		g.PlayerUseItem(alice.id, slotPos(SLOT_BACKPACK), 0, 3, bagSpr, false)

		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, position.New(0xFFFF, 0x40|3, 0), bootsSpr, 0, pos(111, 105, 7), 1)
		wantEvents(t, "0x72", only(since(cl["Alice"], am), "remcont", "addtile", "stats"),
			[]string{"remcont:3:0", "addtile:2195@111,105,7#1", "stats"})

		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(111, 105, 7), bootsSpr, 1, position.New(0xFFFF, 0x40|3, 0), 1)
		wantEvents(t, "0x70", only(since(cl["Alice"], am), "remtile", "addcont", "stats"),
			[]string{"remtile@111,105,7#1", "addcont:3:2195", "stats"})

		alice.nextAction = 0
		g.PlayerUseItem(alice.id, slotPos(SLOT_BACKPACK), 0, 3, bagSpr, false)
		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, slotPos(SLOT_BACKPACK), 0, 16, bagSpr, false)
		if n := len(only(since(cl["Alice"], am), "container:")); n != 0 {
			t.Errorf("cid 16 opened: %d", n)
		}
		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.PlayerUseItem(alice.id, slotPos(SLOT_BACKPACK), 0, 15, bagSpr, false)
		wantEvents(t, "cid 15", only(since(cl["Alice"], am), "container:"), []string{"container:15:1988:false"})
	})
}

func TestReplacementUpdatesVisibleStack(t *testing.T) {
	at := pos(111, 105, 7)
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, alice, client := s.g, s.pl("Alice"), clients["Alice"]
		client.verbose = true
		tile := g.Map.TileAt(at)
		id := pick(t, g)
		old := mustItem(t, g, id.plain, 0)
		tile.InternalAddItem(old)
		stack := tile.clientIndexOfItem(old, alice)
		mark := len(client.events())
		replacement := g.transformItem(old, id.magicField, -1)
		if replacement == nil || replacement == old || replacement.Tile() != tile || !old.IsRemoved() {
			t.Fatal("the transformation did not replace the item in the tile")
		}
		want := fmt.Sprintf("updtile:%d@111,105,7#%d:%d", replacement.ID, stack, replacement.SubType())
		wantEvents(t, "visible stack update", only(since(client, mark), "updtile:"), []string{want})
	})
}

func TestCreateItemWide(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		at := pos(111, 105, 7)
		if item, result := g.CreateItemAtWide(65_536+goldCoin, 0, at); result != CreateItemPlaced || item == nil || item.ID != goldCoin || item.ItemCount() != 1 {
			t.Errorf("wide type with zero quantity: item %v, result %v", item, result)
		}
		for _, count := range []uint32{2_147_483_648, 4_294_967_295} {
			tile := g.Map.TileAt(at)
			before := tile.ThingCount()
			item, result := g.CreateItemAtWide(65_536+goldCoin, count, at)
			if result != CreateItemPlaced || item != nil || tile.ThingCount() != before {
				t.Errorf("quantity %#x must give zero iterations: item %v, result %v, tile %d → %d",
					count, item, result, before, tile.ThingCount())
			}
		}
	})
}

func TestPlayerAddItemToExplicitRedirect(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		kind                    itemKind
		backpack, drop, virtual bool
		slot                    Slot
		ret                     enums.ReturnValue
		placement               string
		effect                  bool
	}{
		{name: "teleport-rejected", kind: kindTeleport, backpack: true, slot: SLOT_FEET, ret: enums.RET_NOTPOSSIBLE},
		{name: "teleport-rejected-before-capacity", kind: kindTeleport, slot: SLOT_FEET, ret: enums.RET_NOTPOSSIBLE},
		{name: "teleport-drop-fallback", kind: kindTeleport, drop: true, slot: SLOT_FEET, ret: enums.RET_NOERROR, placement: "tile"},
		{name: "trash-with-backpack-room", kind: kindTrashHolder, backpack: true, slot: SLOT_FEET, ret: enums.RET_NOERROR, effect: true},
		{name: "trash-with-virtual-item", kind: kindTrashHolder, backpack: true, virtual: true, slot: SLOT_FEET, ret: enums.RET_NOERROR, effect: true},
		{name: "trash-without-inventory-room", kind: kindTrashHolder, slot: SLOT_FEET, ret: enums.RET_NOTENOUGHROOM},
		{name: "trash-drop-fallback", kind: kindTrashHolder, drop: true, slot: SLOT_FEET, ret: enums.RET_NOERROR, placement: "tile"},
		{name: "without-slot", kind: kindTrashHolder, backpack: true, slot: SLOT_WHEREEVER, ret: enums.RET_NOERROR, placement: "backpack"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, p, client := s.g, s.pl("Alice"), clients["Alice"]
				// Only the optional backpack has room for this query.
				for slot := SLOT_FIRST; slot < SLOT_LAST; slot++ {
					if slot != SLOT_FEET && (slot != SLOT_BACKPACK || !tc.backpack) {
						g.addThing(nil, cyl{p: p}, int32(slot), mustItem(t, g, 2050, 1))
					}
				}
				holder := g.newItem(bootsID, 1, tc.kind)
				if holder.IsTeleport() {
					holder.ext.dest = pos(111, 106, 7)
				} else {
					holder.ensureExt().trashEffect = enums.MAGIC_EFFECT_LOSE_ENERGY
				}
				if !g.addThing(nil, cyl{p: p}, int32(SLOT_FEET), holder) {
					t.Fatal("did not prepare the explicit slot")
				}
				var backpack *Item
				if tc.backpack {
					backpack = equip(t, g, p, SLOT_BACKPACK, bagID, 1)
				}
				item := mustItem(t, g, bootsID, 1)
				if tc.virtual {
					item.SetVirtualParent()
				}
				mark := len(client.events())
				ret, parented := g.AddPlayerItem(p, item, tc.drop, tc.slot)
				if parented != (tc.placement != "") || ret != tc.ret {
					t.Errorf("AddPlayerItem returned (%v, %t), expected (%v, %t)", ret, parented, tc.ret, tc.placement != "")
				}
				if p.InventoryItem(SLOT_FEET) != holder || holder.parentPlayer() != p {
					t.Error("the addition changed the item that occupies the explicit slot")
				}
				switch tc.placement {
				case "tile":
					if item.tile != p.tile || item.indexInParent() < 0 {
						t.Error("fallback did not put the item on the tile")
					}
				case "backpack":
					if item.parentContainer() != backpack || len(backpack.Contents()) != 1 || backpack.Contents()[0] != item {
						t.Error("addition without slot did not put the item in the backpack")
					}
				default:
					if item.HasParent() || item.isVirtual() != tc.virtual || backpack != nil && len(backpack.Contents()) != 0 {
						t.Error("the addition changed the parent, virtual status or contents of the backpack")
					}
				}
				var want []string
				if tc.effect {
					want = []string{"effect:1@110,105,7"}
				}
				wantEvents(t, "effect of addition", only(since(client, mark), "effect:"), want)
			})
		})
	}
}

func TestCreateItemAtStacksAndResults(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		at := pos(111, 105, 7)
		am := len(cl["Alice"].events())
		last, res := g.CreateItemAt(2677, 3, at)
		if res != CreateItemPlaced || last == nil || last.ItemCount() != 3 {
			t.Fatalf("first creation: %v %v", last, res)
		}
		wantEvents(t, "0x6A", only(since(cl["Alice"], am), "addtile", "updtile"), []string{"addtile:2677@111,105,7#1"})
		am = len(cl["Alice"].events())
		last, res = g.CreateItemAt(2677, 3, at)
		if res != CreateItemPlaced || last != nil {
			t.Errorf("second creation: %v %v, expected nil and Placed", last, res)
		}
		wantEvents(t, "0x6B", only(since(cl["Alice"], am), "addtile", "updtile"), []string{"updtile:2677@111,105,7#1:6"})
		if last, res = g.CreateItemAt(2677, 0, at); last != nil || res != CreateItemPlaced {
			t.Errorf("zero: %v %v", last, res)
		}
		if _, res = g.CreateItemAt(2677, 1, pos(1, 1, 7)); res != CreateItemMissingTile {
			t.Errorf("missing tile: %v", res)
		}
		if _, res = g.CreateItemAt(65000, 1, at); res != CreateItemUnknownItem {
			t.Errorf("unknown item: %v", res)
		}
		at2 := pos(112, 106, 7)
		g.CreateItemAt(2677, 99, at2)
		am = len(cl["Alice"].events())
		last, res = g.CreateItemAt(2677, 3, at2)
		if res != CreateItemPlaced {
			t.Fatalf("99+3: %v", res)
		}
		var counts []int
		for _, it := range g.Map.TileAt(at2).items {
			counts = append(counts, int(it.ItemCount()))
		}
		if fmt.Sprint(counts) != "[2 100]" {
			t.Errorf("99+3 batteries: %v", counts)
		}
		wantEvents(t, "99+3 in game.cpp:1649–1696", only(since(cl["Alice"], am), "updtile:", "addtile:"), []string{"updtile:2677@112,106,7#1:100", "updtile:2677@112,106,7#1:100", "addtile:2677@112,106,7#1"})
		_ = alice
		_ = last
	})
}

func TestRuntimeTileAddAndRedirect(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = testConfig(t, "storeTrash = true\n")
		cl["Alice"].verbose = true
		source, dest := pos(111, 105, 7), pos(111, 106, 7)
		tile := g.Map.TileAt(source)
		oldGround := tile.ground
		mark := len(cl["Alice"].events())
		newGround := mustItem(t, g, oldGround.ID, 1)
		if !g.addThing(&p.Creature, cyl{t: tile}, -1, newGround) || tile.ground != newGround || oldGround.tile != nil {
			t.Fatal("change of ground")
		}
		wantEvents(t, "ground", only(since(cl["Alice"], mark), "updtile"),
			[]string{fmt.Sprintf("updtile:%d@111,105,7#0:1", newGround.ID), "updtile@111,105,7"})
		if !tile.HasFlag(TILESTATE_TRASHED) || len(g.trashTiles) != 1 || g.trashTiles[0] != source {
			t.Fatalf("storeTrash: %v", g.trashTiles)
		}
		item := mustItem(t, g, 1228, 1)
		tile.InternalAddItem(item)
		copy := mustItem(t, g, item.ID, 1)
		g.addThing(nil, cyl{t: tile}, -1, copy)
		if tile.TopItems()[0] != copy {
			t.Fatal("a tie in alwaysOnTopOrder should insert the item before the existing one")
		}
		teleport := placeItem(t, g, source, s.ids.teleport)
		teleport.ext.dest = dest
		sword, result := g.CreateItemAt(2376, 1, source)
		if sword == nil || result != CreateItemPlaced || sword.Position() != dest {
			t.Fatalf("item teleport: %v %v", sword, result)
		}
		water := mustItem(t, g, uint16(enums.ITEM_WATERBALL_SPLASH), 1)
		if !g.addThing(nil, cyl{t: g.Map.TileAt(dest)}, -1, water) || water.ID != uint16(enums.ITEM_WATERBALL) {
			t.Fatal("tile.cpp:1007: splash 7956 should revert to a waterball outside a trash holder")
		}
		placeItem(t, g, dest, 1777) // See items.xml:1156.
		if added, result := g.CreateItemAt(2376, 1, dest); result != CreateItemPlaced || added != nil {
			t.Fatalf("trash: %v, %v", result, g.Map.TileAt(dest).DownItems())
		}
	})
}

func TestTileObserverStackAndPostRemove(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, at := s.g, pos(111, 105, 7)
		tile := g.Map.TileAt(at)
		var filler *Item
		for range 8 {
			filler = mustItem(t, g, 2376, 0)
			tile.InternalAddItem(filler)
		}
		alice, bob := clients["Alice"], clients["Bob"]
		alice.verbose, bob.verbose = true, true
		s.scripts.onItemMove = func(_ *Creature, it *Item, movedTile *Tile, add bool) uint32 {
			for _, client := range []*recClient{alice, bob} {
				client.rec("hook:%d:%t:%d", it.ID, add, movedTile.ThingCount())
			}
			return 1
		}
		aMark, bMark := len(alice.events()), len(bob.events())
		stack, result := g.CreateItemAt(2148, 6, at)
		if result != CreateItemPlaced || stack == nil {
			t.Fatal("failure to create stack in the tile")
		}
		for _, removal := range []struct {
			it    *Item
			count int32
		}{{stack, 2}, {stack, -1}, {filler, -1}} {
			if ret := g.internalRemoveItem(removal.it, removal.count); ret != enums.RET_NOERROR {
				t.Fatalf("withdrawal returned %v", ret)
			}
		}
		want := []string{
			"addtile:2148@111,105,7#1", "hook:2148:true:10",
			"updtile:2148@111,105,7#1:4", "updtile@111,105,7", "hook:2148:false:10",
			"remtile@111,105,7#1", "updtile@111,105,7", "hook:2148:false:9",
			"remtile@111,105,7#1", "hook:2376:false:8",
		}
		wantEvents(t, alice.name, only(since(alice, aMark), "addtile", "updtile", "remtile", "hook:"), want)
		wantEvents(t, bob.name, only(since(bob, bMark), "addtile", "updtile", "remtile", "hook:"), want)
	})
}

func TestTileRemovalClearsItemBackingArray(t *testing.T) {
	g, _ := newTestGame(t)
	tile := newTile(pos(100, 100, 7), false, nil)
	ground := mustItem(t, g, find(t, g, "ground", (*items.ItemType).IsGroundTile), 0)
	tile.InternalAddItem(ground)
	item := mustItem(t, g, 2376, 0)
	tile.InternalAddItem(item)
	if ret := g.internalRemoveItem(item, -1); ret != enums.RET_NOERROR {
		t.Fatalf("remove item: %v", ret)
	}
	if len(tile.items) != 0 || tile.downItemCount != 0 || tile.ThingCount() != 1 || tile.ground != ground || item.tile != nil {
		t.Fatal("removal changed the remaining tile state")
	}
	for _, retained := range tile.items[:cap(tile.items)] {
		if retained != nil {
			t.Fatal("tile backing array retained the removed item")
		}
	}
}
