// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestCapacityAndWideID(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		item := mustItem(t, g, 2677, 1)
		count := uint32(1<<24 + 1)
		p.capacity, p.inventoryWt = math.Nextafter(float64(item.Type().Weight*float32(count)), math.Inf(1)), 0
		if !p.hasCapacity(item, count) {
			t.Error("the product was promoted before rounding in float")
		}
		missing := pos(1, 1, 7)
		if _, res := g.CreateItemAtWide(1<<16+uint32(s.ids.ground), 1, missing); res != CreateItemMissingTile || g.Map.TileAt(missing) != nil {
			t.Errorf("Wide ID consulted truncated ground type: %v", res)
		}
		if it, res := g.CreateItemAtWide(uint32(s.ids.ground), 1, missing); it == nil || res != CreateItemPlaced || g.Map.TileAt(missing).ground != it {
			t.Errorf("ground creation in missing tile: %v %v", it, res)
		}
	})
}

func TestContainerViewersAndDestinations(t *testing.T) {
	at := pos(110, 105, 7)
	s, cl := combatScenario(t, "", cfx{"Alice", at, 4}, cfx{"Bob", pos(112, 105, 7), 4},
		cfx{"Carol", pos(113, 105, 7), 4}, cfx{"Dora", pos(110, 105, 6), 4})
	s.must(func() {
		g := s.g
		bag := placeItem(t, g, at, bagID)
		marks := make(map[string]int, len(cl))
		for name, c := range cl {
			s.pl(name).addContainer(1, bag)
			marks[name] = len(c.events())
		}
		coin := mustItem(t, g, 2148, 3)
		if rv, _ := g.AddContainerItem(bag, coin); rv != enums.RET_NOERROR {
			t.Fatalf("add: %v", rv)
		}
		g.updateStack(cyl{c: bag}, coin, 2)
		g.internalRemoveItem(coin, -1)
		for name, c := range cl {
			var want []string
			if name == "Alice" || name == "Bob" {
				want = []string{"addcont:1:2148", "updcont:1:0:2148", "remcont:1:0"}
			}
			wantEvents(t, name, only(since(c, marks[name]), "addcont:", "updcont:", "remcont:"), want)
		}

		a, b := mustItem(t, g, 2148, 10), mustItem(t, g, 2148, 20)
		bag.AddItem(a)
		bag.AddItem(b)
		if rv, _ := g.internalMoveItem(nil, cyl{c: bag}, cyl{c: bag}, a, 5, 5, 0); rv != enums.RET_NOERROR {
			t.Fatalf("empty index in parent: %v", rv)
		}
		if a.ItemCount() != 5 || b.ItemCount() != 20 || len(bag.ext.contents) != 3 {
			t.Fatal("empty index in the bag itself does not stack")
		}
		other := placeItem(t, g, pos(111, 105, 7), bagID)
		c := mustItem(t, g, 2148, 30)
		other.AddItem(c)
		rv, moved := g.internalMoveItem(nil, cyl{c: other}, cyl{c: bag}, c, indexWhereever, 30, FLAG_IGNOREAUTOSTACK)
		if rv != enums.RET_NOERROR {
			t.Fatalf("IGNOREAUTOSTACK: %v", rv)
		}
		if moved == nil || moved.parentContainer() != bag || moved.ItemCount() != 30 || len(bag.ext.contents) != 4 {
			t.Fatal("IGNOREAUTOSTACK should keep the stack of another parent separate")
		}
		inner := mustItem(t, g, bagID, 1)
		bag.AddItem(inner)
		first, second := mustItem(t, g, 2376, 1), mustItem(t, g, 2376, 1)
		other.AddItem(first)
		other.AddItem(second)
		if rv, _ := g.internalMoveItem(nil, cyl{c: other}, cyl{c: bag}, first, indexWhereever, 1, 0); rv != enums.RET_NOERROR || first.parentContainer() != bag {
			t.Fatal("WHEREEVER must insert into the external container")
		}
		innerSlot := g.indexOfThing(cyl{c: bag}, inner)
		if rv, _ := g.internalMoveItem(nil, cyl{c: other}, cyl{c: bag}, second, innerSlot, 1, 0); rv != enums.RET_NOERROR || second.parentContainer() != inner {
			t.Fatal("explicit submachilla index should redirect")
		}
	})
}

func TestStackJoinAndLimit(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		ground := placeItem(t, g, pos(111, 105, 7), arrowsID)
		ground.SetItemCount(5)
		inv := mustItem(t, g, arrowsID, 3)
		g.AddPlayerItem(alice, inv, false, SLOT_AMMO)
		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(111, 105, 7), arrowSpr, 1, slotPos(SLOT_AMMO), 2)
		if ground.ItemCount() != 3 || inv.ItemCount() != 5 {
			t.Errorf("batteries: ground %d (3), slot %d (5)", ground.ItemCount(), inv.ItemCount())
		}
		wantEvents(t, "junction", only(since(cl["Alice"], am), "updtile", "updinv", "stats"),
			[]string{"updtile:2544@111,105,7#1:3", "updinv:10:2544:5", "stats"})

		inv.SetItemCount(99)
		ground.SetItemCount(5)
		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(111, 105, 7), arrowSpr, 1, slotPos(SLOT_AMMO), 5)
		if ground.ItemCount() != 4 || inv.ItemCount() != 100 {
			t.Errorf("limit: %d (4), %d (100) slot", ground.ItemCount(), inv.ItemCount())
		}
		got := only(since(cl["Alice"], am), "stats", "cancel:")
		wantEvents(t, "limit", got, []string{"stats", "cancel:There is not enough room."})
	})
}

func TestSpecialOriginNotDirectChild(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		bag := mustItem(t, g, bagID, 1)
		g.AddPlayerItem(alice, bag, false, SLOT_BACKPACK)
		boots := mustItem(t, g, bootsID, 1)
		g.AddContainerItem(bag, boots)
		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, position.New(0xFFFF, 0, 0), bootsSpr, 0, pos(111, 105, 7), 1)
		wantEvents(t, "refusal", only(since(cl["Alice"], am), "cancel:", "remcont", "addtile"), []string{"cancel:Sorry, not possible."})
		if boots.parentContainer() != bag {
			t.Error("the boot should remain in the backpack")
		}
	})
}

func TestZeroCapacityContainerInsertion(t *testing.T) {
	g, _ := newTestGame(t)
	const amulet = 2198
	for _, tc := range []struct {
		name  string
		id    uint16
		index int32
		flags uint32
		want  enums.ReturnValue
	}{
		{"zero/automatic", 10015, indexWhereever, 0, enums.RET_CONTAINERNOTENOUGHROOM},
		{"zero/slot", 10015, 0, 0, enums.RET_NOERROR},
		{"zero/no limit", 10015, indexWhereever, FLAG_NOLIMIT, enums.RET_NOERROR},
		{"eight/automatic", 1987, indexWhereever, 0, enums.RET_NOERROR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bag := mustItem(t, g, tc.id, 1)
			wantCap := 8
			if tc.id == 10015 {
				wantCap = 1
			}
			if !bag.IsContainer() || int(bag.ContainerCapacity()) != wantCap || containerFull(bag) != (tc.id == 10015) {
				t.Fatalf("%d container: capacity=%d full=%v", tc.id, int(bag.ContainerCapacity()), containerFull(bag))
			}
			child := mustItem(t, g, amulet, 1)
			var remainder uint32
			var stack *Item
			if got := g.internalAddItem(cyl{c: bag}, child, tc.index, tc.flags, &remainder, &stack); got != tc.want ||
				(child.parentContainer() == bag) != (tc.want == enums.RET_NOERROR) {
				t.Fatalf("insertion: return=%v size=%d", got, len(bag.Contents()))
			}
			if tc.id == 10015 && tc.want == enums.RET_NOERROR && (int(bag.ContainerCapacity()) != 2 || !containerFull(bag)) {
				t.Error("capacity must grow without losing fullness")
			}
		})
	}
	fixed := mustItem(t, g, 1987, 1)
	for i := 0; i < 8; i++ {
		fixed.internalAddThing(mustItem(t, g, amulet, 1))
	}
	var remainder uint32
	var stack *Item
	if !containerFull(fixed) || g.internalAddItem(cyl{c: fixed}, mustItem(t, g, amulet, 1), indexWhereever, 0, &remainder, &stack) != enums.RET_CONTAINERNOTENOUGHROOM {
		t.Error("the fixed backpack shall refuse the ninth automatic insertion")
	}
}

func TestContainerCapacityIsPerInstance(t *testing.T) {
	g, _ := newTestGame(t)
	bag, parent := mustItem(t, g, 1987, 1), mustItem(t, g, 1988, 1)
	parent.SetVirtualParent()
	parent.AddItem(bag)
	for i := 0; i < 8; i++ {
		if rv, moved := g.AddContainerItem(bag, mustItem(t, g, 2198, 1)); rv != enums.RET_NOERROR || !moved {
			t.Fatalf("%d insertion: return %v, inserted=%v", i+1, rv, moved)
		}
	}
	if got := g.TransformItem(bag, 1988, -1); got != bag || bag.ID != 1988 || bag.ContainerCapacity() != 8 {
		t.Fatalf("in-place transformation: id=%d, capacity=%d, same instance=%v", bag.ID, bag.ContainerCapacity(), got == bag)
	}
	if rv, moved := g.AddContainerItem(bag, mustItem(t, g, 2198, 1)); rv != enums.RET_CONTAINERNOTENOUGHROOM || moved {
		t.Errorf("ninth insertion: return %v, inserted=%v", rv, moved)
	}
	if parent.ContainerCapacity() != 20 || mustItem(t, g, 2589, 1).ContainerCapacity() != 30 {
		t.Error("capacity of a new backpack or depot")
	}
}

func TestContainerCapacityAndHoldingCount(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Alice", 1, 0, 0)
	root, left, right, deep := mustItem(t, g, 1988, 0), mustItem(t, g, 1988, 0),
		mustItem(t, g, 1988, 0), mustItem(t, g, 1988, 0)
	other := mustItem(t, g, 1988, 0)
	root.ext.containerLimit = 3
	left.ext.containerLimit = 2
	right.ext.containerLimit = 4
	deep.ext.containerLimit = 3
	other.ext.containerLimit = 5
	root.AddItem(left)
	root.AddItem(right)
	left.AddItem(deep)
	deep.AddItem(mustItem(t, g, 2148, 37))

	incoming := mustItem(t, g, 2467, 0)
	for slot := SLOT_FIRST; slot < SLOT_LAST; slot++ {
		p.inventory[slot] = mustItem(t, g, 2467, 0)
	}
	for _, tc := range []struct {
		bag     *Item
		objects uint32
		slots   uint32
	}{{root, 4, 8}, {other, 0, 5}, {root, 4, 8}} {
		p.inventory[SLOT_BACKPACK] = tc.bag
		if got := itemHoldingCount(tc.bag); got != tc.objects {
			t.Errorf("objects in container: %d, expected %d", got, tc.objects)
		}
		for _, query := range []struct {
			count uint32
			ret   enums.ReturnValue
		}{{tc.slots, enums.RET_NOERROR}, {tc.slots + 1, enums.RET_NOTENOUGHROOM}} {
			if got, ret := p.playerQueryMaxCount(indexWhereever, incoming, query.count, 0); got != tc.slots || ret != query.ret {
				t.Errorf("capacity for %d: (%d, %v), expected (%d, %v)", query.count, got, ret, tc.slots, query.ret)
			}
		}
	}
}

func nestedAutoStackBags(tb testing.TB, depth int) (p *Player, root, leaf, incoming *Item) {
	tb.Helper()
	g, _ := newTestGame(tb)
	p = g.newPlayer("Stack search", nil)
	for _, slot := range []Slot{SLOT_RIGHT, SLOT_LEFT, SLOT_AMMO} {
		g.addThing(nil, cyl{p: p}, int32(slot), g.CreateItem(2152, 1))
	}
	root = g.CreateItem(1987, 1)
	g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), root)
	leaf = root
	for range depth - 1 {
		child := g.CreateItem(1987, 1)
		g.addThing(nil, cyl{c: leaf}, 0, child)
		leaf = child
	}
	g.addThing(nil, cyl{c: leaf}, 0, g.CreateItem(2152, 1))
	return p, root, leaf, g.CreateItem(2148, 1)
}

func TestAutoStackNestedDestination(t *testing.T) {
	p, root, leaf, incoming := nestedAutoStackBags(t, 16)
	check := func(want cyl, wantIndex int32, wantStack *Item) {
		t.Helper()
		index, flags := indexWhereever, uint32(0)
		var stack *Item
		if got := p.playerQueryDestination(&index, incoming, &stack, &flags); got != want || index != wantIndex || stack != wantStack {
			t.Fatalf("destination = %v index %d stack %p, want %v index %d stack %p", got, index, stack, want, wantIndex, wantStack)
		}
	}
	check(cyl{c: root}, 1, nil)
	pile := mustItem(t, p.g, 2148, 99)
	p.g.addThing(nil, cyl{c: leaf}, 0, pile)
	check(cyl{c: leaf}, 0, pile)
	pile.SetItemCount(100)
	check(cyl{c: root}, 1, nil)
	pile.SetItemCount(99)
	p.capacity = 0
	check(cyl{p: p}, indexWhereever, nil)
}

func BenchmarkAutoStackNestedDestination(b *testing.B) {
	for _, depth := range []int{8, 16, 32} {
		b.Run(strconv.Itoa(depth), func(b *testing.B) {
			p, root, _, incoming := nestedAutoStackBags(b, depth)
			b.ReportAllocs()
			for b.Loop() {
				index, flags := indexWhereever, uint32(0)
				var stack *Item
				if got := p.playerQueryDestination(&index, incoming, &stack, &flags); got.c != root || index != 1 || stack != nil {
					b.Fatal("unexpected free slot after nested stack search")
				}
			}
		})
	}
}

func TestContainerAutoStackCapacity(t *testing.T) {
	for _, id := range []uint16{goldCoin, 2666} {
		for _, tc := range []struct {
			name     string
			occupied int
			incoming uint16
			left     uint16
			newStack uint16
			want     enums.ReturnValue
		}{
			{"full_exact_fit", 20, 10, 0, 0, enums.RET_NOERROR},
			{"full_overflow", 20, 15, 5, 0, enums.RET_CONTAINERNOTENOUGHROOM},
			{"free_slot", 19, 15, 0, 5, enums.RET_NOERROR},
		} {
			t.Run(fmt.Sprintf("%d/%s", id, tc.name), func(t *testing.T) {
				g, _ := newTestGame(t)
				source := mustItem(t, g, bagID, 1)
				bag := mustItem(t, g, bagID, 1)
				if got := bag.ContainerCapacity(); got != 20 {
					t.Fatalf("backpack capacity = %d, expected 20", got)
				}

				incoming := mustItem(t, g, id, tc.incoming)
				source.internalAddThing(incoming)
				partial := mustItem(t, g, id, 90)
				bag.internalAddThing(partial)
				for i := 1; i < tc.occupied; i++ {
					bag.internalAddThing(mustItem(t, g, 2198, 1))
				}

				rv, _ := g.internalMoveItem(nil, cyl{c: source}, cyl{c: bag}, incoming, indexWhereever, uint32(tc.incoming), 0)
				if rv != tc.want {
					t.Errorf("return = %v, expected %v", rv, tc.want)
				}
				contents := bag.Contents()
				if len(contents) != 20 || contents[19] != partial || partial.ItemCount() != 100 {
					t.Fatalf("destination with %d items and stack of %d, expected 20 items and stack of 100 in last slot", len(contents), partial.ItemCount())
				}
				if tc.newStack != 0 && (contents[0].ID != id || contents[0].ItemCount() != tc.newStack) {
					t.Errorf("new stack = %d×%d, expected %d×%d", contents[0].ItemCount(), contents[0].ID, tc.newStack, id)
				}
				remaining := source.Contents()
				if tc.left == 0 {
					if len(remaining) != 0 || incoming.HasParent() {
						t.Error("the origin should be empty")
					}
				} else if len(remaining) != 1 || remaining[0] != incoming || incoming.ItemCount() != tc.left {
					t.Errorf("origin with %d items and stack of %d, expected 1 item and stack of %d", len(remaining), incoming.ItemCount(), tc.left)
				}
			})
		}
	}
}

func TestContainerAutoStackWeight(t *testing.T) {
	for _, tc := range []struct {
		name      string
		move      bool
		count     uint16
		freeCoins float64
		want      enums.ReturnValue
		wantStack uint16
		wantLeft  uint16
	}{
		{"move/one_coin", true, 1, 2.5, enums.RET_NOERROR, 91, 14},
		{"move/overweight", true, 1, 0.5, enums.RET_NOTENOUGHCAPACITY, 90, 15},
		{"move/overflow", true, 15, 15.5, enums.RET_CONTAINERNOTENOUGHROOM, 100, 5},
		{"add/one_coin", false, 1, 2.5, enums.RET_NOERROR, 91, 0},
		{"add/overweight", false, 1, 0.5, enums.RET_NOTENOUGHCAPACITY, 90, 0},
		{"add/overflow", false, 15, 15.5, enums.RET_CONTAINERNOTENOUGHROOM, 90, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := newTestGame(t)
			p := g.newPlayer("Alice", nil)
			partial := mustItem(t, g, goldCoin, 90)
			bag := giveBackpackWithItems(t, g, p, partial)
			for i := 0; i < 19; i++ {
				bag.internalAddThing(mustItem(t, g, 2198, 1))
			}
			p.updateInventoryWeight()
			weight := float64(partial.Type().Weight)
			if weight <= 0 || !containerFull(bag) {
				t.Fatal("the backpack must be full and the coin must have weight")
			}
			p.capacity = p.inventoryWt + tc.freeCoins*weight

			var rv enums.ReturnValue
			if tc.move {
				source := mustItem(t, g, bagID, 1)
				incoming := mustItem(t, g, goldCoin, 15)
				source.internalAddThing(incoming)
				rv, _ = g.internalMoveItem(nil, cyl{c: source}, cyl{c: bag}, incoming, 255, uint32(tc.count), 0)
				if items := source.Contents(); len(items) != 1 || items[0] != incoming || incoming.ItemCount() != tc.wantLeft {
					t.Errorf("origin with %d items and stack of %d, expected 1 item and stack of %d", len(items), incoming.ItemCount(), tc.wantLeft)
				}
			} else {
				rv, _ = g.AddContainerItem(bag, mustItem(t, g, goldCoin, tc.count))
			}
			if rv != tc.want {
				t.Errorf("return = %v, expected %v", rv, tc.want)
			}
			if contents := bag.Contents(); len(contents) != 20 || contents[19] != partial || partial.ItemCount() != tc.wantStack {
				t.Errorf("destination with %d items and stack of %d, expected 20 items and stack of %d in last slot", len(contents), partial.ItemCount(), tc.wantStack)
			}
		})
	}
}

func TestContainerBoundaries(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 10_000)
		root := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		inner := mustItem(t, g, bagID, 1)
		root.internalAddThing(inner)
		p.addContainer(1, root)
		p.addContainer(2, inner)
		container := func(id, index uint16) position.Position { return pos(0xFFFF, id|0x40, index) }
		for _, to := range []position.Position{container(1, 0), container(2, 0)} {
			g.PlayerMoveThing(p.id, slotPos(SLOT_BACKPACK), bagSpr, 0, to, 1)
		}
		g.PlayerMoveThing(p.id, container(1, 255), bagSpr, 0, slotPos(SLOT_LEFT), 1)
		if p.inventory[SLOT_BACKPACK] != root || !slices.Equal(root.Contents(), []*Item{inner}) ||
			len(inner.Contents()) != 0 || p.inventory[SLOT_LEFT] != nil {
			t.Error("cyclic or invalid index move altered the container tree")
		}
		otherFloor := s.tile(110, 105, 6, g.Map.TileAt(p.Position()).ground.ID)
		far := placeItem(t, g, otherFloor.pos, bagID)
		start := mark(cl["Alice"])
		g.PlayerUseItem(p.id, otherFloor.pos, 1, 3, bagSpr, false)
		up, _ := CancelMessage(enums.RET_FIRSTGOUPSTAIRS)
		if got := only(since(cl["Alice"], start), "cancel:"); p.openContainers[3] != nil ||
			far.Position() != otherFloor.pos || !slices.Equal(got, []string{cancelText(up)}) {
			t.Errorf("inaccessible container opened or wrong refusal: %v", got)
		}
		if rv := g.canUse(p, pos(110, 103, 7)); rv != enums.RET_TOOFARAWAY {
			t.Errorf("same-floor use two squares away = %v", rv)
		}
		g.PlayerMoveThing(p.id, container(1, 0), bagSpr, 0, pos(110, 104, 7), 1)
		if len(root.Contents()) != 0 || inner.Position() != pos(110, 104, 7) {
			t.Error("valid index did not move the child intact")
		}
	})
}
