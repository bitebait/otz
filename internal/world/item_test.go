// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestContainerAndDepotInitialCharges(t *testing.T) {
	requireReference(t)
	xml := filepath.Join(t.TempDir(), "items.xml")
	data := `<items>
		<item id="1987"><attribute key="type" value="container"/>
			<attribute key="containerSize" value="12"/><attribute key="charges" value="301"/></item>
		<item id="2594"><attribute key="type" value="depot"/>
			<attribute key="containerSize" value="19"/><attribute key="charges" value="419"/></item>
		<item id="2164"><attribute key="charges" value="607"/></item>
	</items>`
	if err := os.WriteFile(xml, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, _, err := items.Load(filepath.Join(refData, "items.otb"), xml, items.Options{
		SkipItemsVersion:  true,
		RandomizationPath: filepath.Join(refData, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGame(catalog, nil)

	const explicit, replacement uint16 = 513, 769
	for _, tc := range []struct {
		name     string
		id       uint16
		charges  uint16
		capacity uint32
		depot    bool
	}{
		{"container", 1987, 301, 12, false},
		{"depot", 2594, 419, 30, true},
		{"item comum", 2164, 607, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, amount := range []uint16{explicit, 0} {
				it := mustItem(t, g, tc.id, amount)
				if it.IsContainer() != (tc.capacity != 0) || it.IsDepot() != tc.depot || it.ContainerCapacity() != tc.capacity {
					t.Errorf("amount=%d: container=%t, depot=%t, capacidade=%d", amount, it.IsContainer(), it.IsDepot(), it.ContainerCapacity())
				}
				want := tc.charges
				if tc.capacity == 0 && amount != 0 {
					want = amount
				}
				if charges, subtype := it.Charges(), it.SubType(); charges != want || subtype != want {
					t.Errorf("amount=%d: loads=%d, subtype=%d, expected %d in both", amount, charges, subtype, want)
				}
				it.SetSubType(replacement)
				if charges, subtype := it.Charges(), it.SubType(); charges != replacement || subtype != replacement {
					t.Errorf("amount=%d: after SetSubType, loads=%d, subtype=%d, expected %d in both", amount, charges, subtype, replacement)
				}
			}
		})
	}
}

func TestOrderAndNestedWeightAfterLoginAndReload(t *testing.T) {
	arrows := uint16(10)
	s, c := dfScenario(t, itemRec(int32(SLOT_BACKPACK), bagID, 1,
		itemRec(0, bootsID, 1),
		itemRec(0, 2376, 1),
		itemRec(0, 1987, 1, itemRec(0, arrowsID, arrows)),
	))
	want := fmt.Sprint([]uint16{bootsID, 2376, 1987})
	check := func(label string, c *recClient) {
		s.must(func() {
			g := s.g
			p := s.pl("Alice")
			bag := p.inventory[SLOT_BACKPACK]
			if bag == nil || contentIDs(bag) != want {
				t.Fatalf("%s: order %v, expected %s", label, bag, want)
			}
			inner := bag.Contents()[2]
			arrowW := float64(g.Items.Get(arrowsID).Weight * float32(arrows))
			if inner.ext.totalWeight != arrowW {
				t.Errorf("%s: weight of bag %v, expected %v (10 arrows)", label, inner.ext.totalWeight, arrowW)
			}
			sum := 7.5 + 35 + inner.Weight()
			if bag.ext.totalWeight != sum {
				t.Errorf("%s: backpack weight %v, expected %v", label, bag.ext.totalWeight, sum)
			}
			if free := p.FreeCapacity(); free != 400-18-sum {
				t.Errorf("%s: free capacity %v, expected %v", label, free, 400-18-sum)
			}
			mark := len(c.events())
			p.nextAction = 0
			g.PlayerUseItem(p.id, slotPos(SLOT_BACKPACK), 0, 3, bagSpr, false)
			wantEvents(t, label+" 0x6E", only(since(c, mark), "contents:"), []string{"contents:3:" + "2195,2376,1987"})
			p.nextAction = 0
			g.PlayerUseItem(p.id, slotPos(SLOT_BACKPACK), 0, 3, bagSpr, false)
		})
	}
	check("login", c)

	var id uint32
	s.must(func() { id = s.pl("Alice").id })
	s.do(func() { s.g.PlayerLogout(id) })
	if rec := s.store.get(1); len(rec.Inventory) == 0 || len(rec.Inventory[0].Items) != 3 || rec.Inventory[0].Items[0].ID != bootsID || rec.Inventory[0].Items[2].ID != 1987 {
		t.Fatalf("record saved: %+v", rec.Inventory)
	}
	c2 := s.login("Alice", 10)
	if c2.accepted == 0 {
		t.Fatalf("new login: %v", c2.events())
	}
	check("reload", c2)
	_ = position.Position{}
}

func TestContainerItemCounts(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Alice", 1, 0, 0)
	const bag, bucket, gold = 1988, 2005, 2148
	root, child, grandchild := mustItem(t, g, bag, 0), mustItem(t, g, bag, 0), mustItem(t, g, bag, 0)
	root.AddItem(child)
	root.AddItem(mustItem(t, g, gold, 263))
	root.AddItem(mustItem(t, g, bucket, 2))
	child.AddItem(grandchild)
	grandchild.AddItem(mustItem(t, g, gold, 16))
	grandchild.AddItem(mustItem(t, g, bucket, 3))
	p.inventory[SLOT_BACKPACK] = root
	p.inventory[SLOT_AMMO] = mustItem(t, g, gold, 11)

	for _, tc := range []struct {
		id      uint16
		subtype int32
		want    uint32
	}{
		{gold, -1, 34}, {gold, 7, 7},
		{bucket, -1, 2}, {bucket, 2, 1}, {bucket, 3, 1}, {bucket, 258, 0},
		{bag, -1, 3},
	} {
		if got := p.itemTypeCount(tc.id, tc.subtype); got != tc.want {
			t.Errorf("ID %d, subtype %d: %d, expected %d", tc.id, tc.subtype, got, tc.want)
		}
	}

	offers := []ShopOffer{{ItemID: bag}, {ItemID: bucket, SubType: 2}, {ItemID: gold}, {SellPrice: -1}}
	if got, want := p.shopGoods(offers), []ShopGoods{{bag, 3}, {bucket, 1}, {gold, 34}}; !slices.Equal(got, want) {
		t.Errorf("4 offers: %v, expected %v", got, want)
	}
	offers = append(offers, ShopOffer{SellPrice: -1})
	if got, want := p.shopGoods(offers), []ShopGoods{{bag, 3}, {bucket, 1}, {gold, 34}}; !slices.Equal(got, want) {
		t.Errorf("5 offers: %v, expected %v", got, want)
	}
}

func TestItemPersistContainerPrepend(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		outer := mustItem(t, g, s.ids.container, 0)
		bag := mustItem(t, g, s.ids.container, 0)
		outer.internalAddThing(bag)
		wantWeight := outer.Weight()
		items := make([]*Item, 65)
		backingChanges := 0
		for i := range items {
			items[i] = mustItem(t, g, s.ids.stack, uint16(i+1))
			before := bag.Contents()
			bag.internalAddThing(items[i])
			if len(before) != 0 && &bag.Contents()[1] != &before[0] {
				backingChanges++
			}
			wantWeight += items[i].Weight()
		}
		if backingChanges > 7 {
			t.Errorf("65 prepends moved existing children %d times", backingChanges)
		}
		for i, child := range bag.Contents() {
			if child != items[len(items)-1-i] || child.parentContainer() != bag {
				t.Fatalf("child %d has the wrong order or parent", i)
			}
		}
		if got := outer.Weight(); math.Abs(got-wantWeight) > 1e-9 {
			t.Errorf("outer weight = %v, want %v", got, wantWeight)
		}

		last := mustItem(t, g, s.ids.plain, 0)
		bag.AddItem(last)
		first := mustItem(t, g, s.ids.plain, 0)
		bag.internalAddThing(first)
		replacement := mustItem(t, g, s.ids.plain, 0)
		g.replaceThing(cyl{c: bag}, first, replacement)
		first = mustItem(t, g, s.ids.plain, 0)
		bag.internalAddThing(first)
		got := bag.Contents()
		if len(got) != len(items)+3 || got[0] != first || got[1] != replacement || got[len(got)-1] != last {
			t.Error("append or replacement corrupted the children on the next prepend")
		}
	})
}

func TestItemClonePreservesMetadata(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	outer := mustItem(t, g, id.container, 0)
	inner := mustItem(t, g, id.container, 0)
	leaf := mustItem(t, g, id.stack, 9)
	inner.internalAddThing(leaf)
	outer.internalAddThing(inner)

	clonedOuter := outer.Clone()
	if clonedOuter == nil || len(clonedOuter.Contents()) != 1 || len(clonedOuter.Contents()[0].Contents()) != 1 {
		t.Fatal("clone lost nested content")
	}
	clonedInner := clonedOuter.Contents()[0]
	clonedLeaf := clonedInner.Contents()[0]
	if clonedInner == inner || clonedLeaf == leaf || clonedLeaf.parentContainer() != clonedInner ||
		clonedInner.parentContainer() != clonedOuter || clonedOuter.Weight() != outer.Weight() ||
		clonedInner.Weight() != inner.Weight() {
		t.Fatalf("clone lost content, kinship or weight: external %v/%v, internal %v/%v",
			clonedOuter.Weight(), outer.Weight(), clonedInner.Weight(), inner.Weight())
	}

	teleport := mustItem(t, g, id.teleport, 0)
	teleport.ext.dest = pos(101, 102, 7)
	clonedTeleport := teleport.Clone()
	if clonedTeleport.ext == teleport.ext || clonedTeleport.ext.dest != teleport.ext.dest {
		t.Fatal("teleport clone lost its destination")
	}
}

func TestItemPositionWidths(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		child := mustItem(t, g, goldCoin, 1)
		filler := mustItem(t, g, goldCoin, 1)
		bag := giveBackpackWithItems(t, g, p, filler, child)
		p.addContainer(15, bag)
		check := func(label string, it *Item, wantPos position.Position, wantStack int16) {
			t.Helper()
			gotPos, gotStack := g.itemPosition(it)
			if gotPos != wantPos || gotStack != wantStack {
				t.Errorf("%s: position %v, stackpos %d, expected %v and %d", label, gotPos, gotStack, wantPos, wantStack)
			}
		}
		check("slot", bag, position.New(65_535, 3, 0), 3)
		check("window 15", child, position.New(65_535, 79, 0), 0)
		// A synthetic container isolates the signed 32-bit index conversion.
		contents := bag.ext.contents
		bag.ext.contents = append(slices.Repeat([]*Item{filler}, 32_768), child)
		check("index with signal bit", child, position.New(65_535, 79, 32_768), -32_768)
		bag.ext.contents = contents

		p.closeContainer(15)
		check("window closed", child, position.New(65_535, 65_535, 0), 0)

		tilePos := pos(111, 105, 7)
		floorBag := placeItem(t, g, tilePos, bagID)
		nested := mustItem(t, g, goldCoin, 1)
		floorBag.internalAddThing(nested)
		check("inside the bag on the ground", nested, tilePos, -1)
	})
}

func TestItemRecordWidthsAndOrder(t *testing.T) {
	s, _ := dfScenario(t, itemRec(int32(SLOT_BACKPACK), bagID, 1,
		itemRec(-2, goldCoin, 65_535),
		itemRec(1, arrowsID, 256),
	))
	s.must(func() {
		p := s.pl("Alice")
		bag := p.inventory[SLOT_BACKPACK]
		if bag == nil || len(bag.Contents()) != 2 {
			t.Error("the cargo did not restore the backpack with two items")
			return
		}
		first, second := bag.Contents()[0], bag.Contents()[1]
		if first.ID != goldCoin || first.ItemCount() != 255 || second.ID != arrowsID || second.ItemCount() != 0 {
			t.Errorf("loaded content: %d×%d, %d×%d; expected currency×255 and arrow×0",
				first.ID, first.ItemCount(), second.ID, second.ItemCount())
		}
		saved := itemToRecord(int32(SLOT_BACKPACK), bag)
		if len(saved.Items) != 2 || saved.Items[0].Count != 255 || saved.Items[1].Count != 0 {
			t.Errorf("saved counts: %+v", saved.Items)
		}
	})
}

func TestPartialRemovalUID(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		const uid = 65000
		g := s.g
		tile := g.Map.TileAt(pos(111, 105, 7))
		item := mustItem(t, g, 2148, 2)
		item.attrs.SetInt("uid", uid)
		tile.InternalAddItem(item)

		before := len(s.scripts.uniqueRemoves)
		if ret := g.internalRemoveItem(item, 1); ret != enums.RET_NOERROR {
			t.Fatalf("partial removal = %v", ret)
		}
		if item.tile != tile || item.IsRemoved() || item.ItemCount() != 1 || item.UniqueID() != uid {
			t.Errorf("invalid balance: correct parent = %t, removed = %t, count = %d, UID = %d",
				item.tile == tile, item.IsRemoved(), item.ItemCount(), item.UniqueID())
		}
		if got := s.scripts.uniqueRemoves[before:]; len(got) != 1 || got[0] != item {
			t.Errorf("partial removal unregistered UID %d times, expected 1 for the remaining stack", len(got))
		}

		before = len(s.scripts.uniqueRemoves)
		for _, count := range []int32{0, 2, -2} {
			if ret := g.internalRemoveItem(item, count); ret != enums.RET_NOTPOSSIBLE {
				t.Errorf("invalid removal of %d units = %v", count, ret)
			}
		}
		if item.ItemCount() != 1 || len(s.scripts.uniqueRemoves) != before {
			t.Error("refused removal changed the stack or unregistered UID")
		}
	})
}

func TestItemPositionWithoutTile(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := mustItem(t, g, bagID, 1)
		nested := mustItem(t, g, arrowsID, 5)
		bag.internalAddThing(nested)
		virtual := mustItem(t, g, arrowsID, 5)
		virtual.SetVirtualParent()
		want := position.New(65535, 65535, 65535)
		for _, it := range []*Item{bag, nested, virtual} {
			if got := it.Position(); it.Tile() != nil || got != want {
				t.Errorf("item %d without tile: position=%v, expected %v", it.ID, got, want)
			}
		}
		if ret, inserted := g.AddPlayerItem(p, bag, false, SLOT_BACKPACK); ret != enums.RET_NOERROR || !inserted {
			t.Errorf("failed to equip container: %v, inserted=%t", ret, inserted)
			return
		}
		if got := nested.Position(); got != p.Position() {
			t.Errorf("item inside the equipped container: %v, expected %v", got, p.Position())
		}
	})
}

func TestDeepItemRecordRoundTrip(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	const depth = 4096
	const slot = int32(SLOT_BACKPACK)
	const actionID = 1000
	attrs := (&blob{}).u8(byte(ATTR_ACTION_ID)).u16(actionID).bytes()
	leaf := persist.ItemRecord{ID: id.stack, Count: 37, Attrs: attrs}
	root := leaf
	for range depth - 1 {
		root = persist.ItemRecord{ID: id.container, Items: []persist.ItemRecord{root}}
	}
	root = persist.ItemRecord{Slot: slot, ID: id.container, Items: []persist.ItemRecord{
		{ID: id.plain, Items: []persist.ItemRecord{leaf}},
		{ID: 0, Items: []persist.ItemRecord{leaf}},
		root,
		{ID: id.container},
	}}

	it := g.itemFromRecord(root)
	if children := it.Contents(); len(children) != 3 || children[0].ID != id.plain || len(children[0].Contents()) != 0 ||
		children[1].ID != id.container || children[2].ID != id.container || len(children[2].Contents()) != 0 {
		t.Fatal("load changed sibling order or retained an invalid subtree")
	}
	record := itemToRecord(slot, it)
	if record.Slot != slot || len(record.Items) != 3 || record.Items[0].ID != id.plain || record.Items[0].Items != nil ||
		record.Items[2].ID != id.container || record.Items[2].Items != nil {
		t.Fatal("save changed root slot, sibling order or empty children")
	}
	child, saved := it.Contents()[1], record.Items[1]
	for level := 1; level < depth; level++ {
		if child.parentContainer() != it || child.ID != id.container || saved.ID != id.container || saved.Slot != 0 ||
			len(child.Contents()) != 1 || len(saved.Items) != 1 {
			t.Fatalf("container at depth %d did not round-trip", level)
		}
		if want := float64(child.Type().Weight) + child.Contents()[0].Weight(); child.Weight() != want {
			t.Fatalf("container weight at depth %d = %v, want %v", level, child.Weight(), want)
		}
		it, child, saved = child, child.Contents()[0], saved.Items[0]
	}
	if child.parentContainer() != it || child.ID != leaf.ID || child.SubType() != leaf.Count || child.ActionID() != actionID {
		t.Fatal("loaded leaf lost its parent, ID, count or attributes")
	}
	if saved.ID != leaf.ID || saved.Count != leaf.Count || saved.Slot != 0 || saved.Items != nil || g.itemFromRecord(saved).ActionID() != actionID {
		t.Fatal("saved leaf lost its ID, count or attributes")
	}
}

func nestTestContainers(t *testing.T, g *Game, root *Item, depth int) *Item {
	t.Helper()
	for range depth {
		child := mustItem(t, g, bagID, 1)
		root.internalAddThing(child)
		root = child
	}
	return root
}

func assertContainerItemCounts(t *testing.T, stage string, root *Item, want map[uint16]uint32) {
	t.Helper()
	if root == nil {
		t.Errorf("%s: missing root", stage)
		return
	}
	seen := map[*Item]bool{root: true}
	got := make(map[uint16]uint32)
	todo := []*Item{root}
	for len(todo) > 0 {
		parent := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, child := range parent.Contents() {
			if child == nil || seen[child] {
				t.Errorf("%s: container %d has a nil or repeated child", stage, parent.ID)
				continue
			}
			if child.parentContainer() != parent {
				t.Errorf("%s: item %d is detached from its container", stage, child.ID)
			}
			seen[child] = true
			got[child.ID] += uint32(child.ItemCount())
			todo = append(todo, child)
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("%s: contents %v, want %v", stage, got, want)
	}
}

func TestDeepContainerConservation(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 1_700_000_000_000)
		root := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		const depth = 24
		leaf := nestTestContainers(t, g, root, depth)
		coins := mustItem(t, g, goldCoin, 80)
		leaf.internalAddThing(coins)
		sibling := mustItem(t, g, bagID, 1)
		root.internalAddThing(sibling)
		want := map[uint16]uint32{bagID: depth + 1, goldCoin: 80}
		assertContainerItemCounts(t, "initial tree", root, want)

		rv, split := g.internalMoveItem(&p.Creature, cyl{c: leaf}, cyl{c: sibling}, coins, indexWhereever, 35, 0)
		if rv != enums.RET_NOERROR || split == nil || split == coins {
			t.Errorf("split: return %v, separate stack %t", rv, split != nil && split != coins)
			return
		}
		if !slices.Equal(leaf.Contents(), []*Item{coins}) || coins.ItemCount() != 45 ||
			!slices.Equal(sibling.Contents(), []*Item{split}) || split.ItemCount() != 35 {
			t.Error("split: source and destination must hold 45 and 35 coins respectively")
		}
		assertContainerItemCounts(t, "after split", root, want)

		tile := g.Map.TileAt(pos(111, 105, 7))
		tileCount := tile.ThingCount()
		if rv, moved := g.internalMoveItem(&p.Creature, cyl{p: p}, cyl{t: tile}, root, indexWhereever, 1, 0); rv != enums.RET_NOERROR || moved != root {
			t.Errorf("drop backpack: %v", rv)
			return
		}
		if p.inventory[SLOT_BACKPACK] != nil || root.tile != tile || root.parentPlayer() != nil ||
			root.parentContainer() != nil || coins.Position() != tile.pos || split.Position() != tile.pos ||
			tile.ThingCount() != tileCount+1 {
			t.Error("drop backpack: root and deep stacks did not follow the tile")
		}
		assertContainerItemCounts(t, "on the tile", root, want)

		if rv, moved := g.internalMoveItem(&p.Creature, cyl{t: tile}, cyl{p: p}, root, int32(SLOT_BACKPACK), 1, 0); rv != enums.RET_NOERROR || moved != root {
			t.Errorf("pick up backpack: %v", rv)
			return
		}
		if p.inventory[SLOT_BACKPACK] != root || root.parentPlayer() != p || root.tile != nil || root.parentContainer() != nil ||
			coins.HoldingPlayer() != p || split.HoldingPlayer() != p || tile.ThingCount() != tileCount ||
			g.indexOfThing(cyl{t: tile}, root) != -1 {
			t.Error("pick up backpack: root or deep stacks still have the wrong owner")
		}

		rv, _ = g.internalMoveItem(&p.Creature, cyl{c: sibling}, cyl{c: leaf}, split, indexWhereever, 35, 0)
		if rv != enums.RET_NOERROR || !slices.Equal(leaf.Contents(), []*Item{coins}) || coins.ItemCount() != 80 ||
			len(sibling.Contents()) != 0 || !split.IsRemoved() || split.parentContainer() != nil {
			t.Errorf("merge: expected the source stack to retire after rejoining all 80 coins, got %v", rv)
		}
		assertContainerItemCounts(t, "after merge", root, want)
	})
}
