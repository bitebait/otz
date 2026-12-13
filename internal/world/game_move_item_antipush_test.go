// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

const antiPushTestConfig = "antiPushDelay = 500"

func TestAntiPushDeadlineIsPerPlayer(t *testing.T) {
	s, clients := moveScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.Config = on
		now := clockAt(g, 10000)
		from, to, bobFrom := pos(111, 105, 7), alice.Position(), pos(113, 105, 7)
		boots := placeItem(t, g, from, bootsID)
		other := placeItem(t, g, bobFrom, bootsID)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		start := mark(clients["Alice"])
		g.PlayerMoveThing(alice.id, from, bootsSpr, 1, to, 1)
		if boots.Position() != to || alice.antiPushUntilMS != 10500 {
			t.Fatalf("first move: position=%v, deadline=%d", boots.Position(), alice.antiPushUntilMS)
		}
		*now = 10499
		g.PlayerMoveThing(alice.id, to, bootsSpr, 1, from, 1)
		if boots.Position() != to || calls != 1 || alice.antiPushUntilMS != 10500 {
			t.Fatal("the blocked move reached the script, moved the item or changed the deadline")
		}
		wantEvents(t, "active window", only(since(clients["Alice"], start), "cancel:"), []string{"cancel:You are exhausted."})
		g.PlayerMoveThing(bob.id, bobFrom, bootsSpr, 1, bob.Position(), 1)
		if other.Position() != bob.Position() || bob.antiPushUntilMS != 10999 {
			t.Fatalf("other player: position=%v, deadline=%d", other.Position(), bob.antiPushUntilMS)
		}
		*now = 10500
		if !g.playerMoveItem(alice.id, to, bootsSpr, 1, from, 1) || boots.Position() != from || alice.antiPushUntilMS != 11000 {
			t.Fatalf("at the exact deadline: position=%v, deadline=%d", boots.Position(), alice.antiPushUntilMS)
		}
	})
}

func TestAntiPushBetweenSlotAndOwnTile(t *testing.T) {
	s, clients := moveScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		now := clockAt(g, 10000)
		tile, slot := p.Position(), slotPos(SLOT_FEET)
		boots := placeItem(t, g, tile, bootsID)
		if !g.playerMoveItem(p.id, tile, bootsSpr, 1, slot, 1) || p.inventory[SLOT_FEET] != boots || p.antiPushUntilMS != 10500 {
			t.Fatal("taking the item from the player's tile did not start a window")
		}
		start := mark(clients["Alice"])
		if g.playerMoveItem(p.id, slot, bootsSpr, 0, tile, 1) || p.inventory[SLOT_FEET] != boots {
			t.Fatal("the item left its slot during the window")
		}
		wantEvents(t, "slot to ground refusal", only(since(clients["Alice"], start), "cancel:"), []string{"cancel:You are exhausted."})
		*now = 10500
		if !g.playerMoveItem(p.id, slot, bootsSpr, 0, tile, 1) || boots.tile != p.tile || p.antiPushUntilMS != 11000 {
			t.Fatal("dropping the item on the player's tile did not start a new window")
		}
	})
}

func TestAntiPushExemptMoves(t *testing.T) {
	type moveSetup func(*testing.T, *Game, *Player, position.Position, position.Position) (position.Position, position.Position, *Item, cyl)
	staff := func(flag enums.PlayerCustomFlags) moveSetup {
		return func(t *testing.T, g *Game, p *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			p.group = &datapack.Group{CustomFlags: 1 << uint(flag)}
			return from, to, placeItem(t, g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}
	}
	for _, tc := range []struct {
		name  string
		setup moveSetup
	}{
		{"same tile", func(t *testing.T, g *Game, _ *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			return from, from, placeItem(t, g, from, bootsID), cyl{t: g.Map.TileAt(from)}
		}},
		{"inventory to inventory", func(t *testing.T, g *Game, p *Player, _, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			item := equip(t, g, p, SLOT_LEFT, 2376, 1)
			return slotPos(SLOT_LEFT), slotPos(SLOT_RIGHT), item, cyl{p: p}
		}},
		{"inventory to adjacent tile", func(t *testing.T, g *Game, p *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			return slotPos(SLOT_FEET), from, equip(t, g, p, SLOT_FEET, bootsID, 1), cyl{t: g.Map.TileAt(from)}
		}},
		{"adjacent tile to inventory", func(t *testing.T, g *Game, p *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			return from, slotPos(SLOT_FEET), placeItem(t, g, from, bootsID), cyl{p: p}
		}},
		{"open backpack source", func(t *testing.T, g *Game, p *Player, _, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
			p.addContainer(3, bag)
			item := mustItem(t, g, bootsID, 1)
			bag.internalAddThing(item)
			return pos(0xFFFF, 0x43, 0), to, item, cyl{t: g.Map.TileAt(to)}
		}},
		{"container on the ground", func(t *testing.T, g *Game, p *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := placeItem(t, g, from, bagID)
			p.addContainer(3, bag)
			return to, pos(0xFFFF, 0x43, 0), placeItem(t, g, to, bootsID), cyl{c: bag}
		}},
		{"equipped backpack destination", func(t *testing.T, g *Game, p *Player, _, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
			return to, slotPos(SLOT_BACKPACK), placeItem(t, g, to, bootsID), cyl{c: bag}
		}},
		{"automatic inventory destination", func(t *testing.T, g *Game, p *Player, _, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
			for _, slot := range []Slot{SLOT_LEFT, SLOT_RIGHT, SLOT_FEET} {
				equip(t, g, p, slot, bootsID, 1)
			}
			equip(t, g, p, SLOT_AMMO, arrowsID, 1)
			return to, slotPos(SLOT_WHEREEVER), placeItem(t, g, to, bootsID), cyl{c: bag}
		}},
		{"open depot destination", func(t *testing.T, g *Game, p *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			depot := p.depot(1)
			if depot == nil {
				t.Fatal("could not create the depot")
			}
			depot.setParentPlayer(p)
			chest := depot.Contents()[0]
			p.addContainer(3, chest)
			return from, pos(0xFFFF, 0x43, 0), placeItem(t, g, from, bootsID), cyl{c: chest}
		}},
		{"house source", func(t *testing.T, g *Game, _ *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			setAntiPushTestHouse(g, from)
			return from, to, placeItem(t, g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}},
		{"house destination", func(t *testing.T, g *Game, _ *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			setAntiPushTestHouse(g, to)
			return from, to, placeItem(t, g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}},
		{"house after two floor changes", func(t *testing.T, g *Game, _ *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			middle := newTile(pos(to.X, to.Y-1, to.Z-1), true, nil)
			dest := newTile(pos(to.X, to.Y-2, to.Z-2), true, g.Houses.Get(1, true))
			for _, tile := range []*Tile{middle, dest} {
				tile.InternalAddItem(mustItem(t, g, g.Map.TileAt(to).ground.ID, 0))
				replaceTile(g, tile)
			}
			for _, tile := range []*Tile{g.Map.TileAt(to), middle} {
				tile.SetFlag(TILESTATE_FLOORCHANGE | TILESTATE_FLOORCHANGE_NORTH)
			}
			return from, to, placeItem(t, g, from, bootsID), cyl{t: dest}
		}},
		{"active trade", func(t *testing.T, g *Game, p *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			p.trade.phase = tradeInitiated
			return from, to, placeItem(t, g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}},
		{"push all items", staff(enums.PlayerCustomFlag_CanPushAllItems)},
		{"throw anywhere", staff(enums.PlayerCustomFlag_CanThrowAnywhere)},
		{"move from far", staff(enums.PlayerCustomFlag_CanMoveFromFar)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			on := testConfig(t, antiPushTestConfig)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.Config = on
				clockAt(g, 10000)
				p.antiPushUntilMS = 10500
				from, to, item, want := tc.setup(t, g, p, pos(111, 105, 7), p.Position())
				srcStack := g.indexOfThing(g.internalGetCylinder(p, from), item)
				start := mark(clients["Alice"])
				ok := g.playerMoveItem(p.id, from, item.Type().ClientID, int16(srcStack), to, 1)
				got, _ := itemCyl(item)
				if !ok || got != want || p.antiPushUntilMS != 10500 {
					t.Errorf("exempt move: accepted=%v, destination reached=%v, deadline=%d, packets=%v",
						ok, got == want, p.antiPushUntilMS, since(clients["Alice"], start))
				}
				wantEvents(t, "exempt move packets", only(since(clients["Alice"], start), "cancel:"), nil)
			})
		})
	}
}

func setAntiPushTestHouse(g *Game, at position.Position) {
	tile := g.Map.TileAt(at)
	if tile.ext == nil {
		tile.ext = new(tileExt)
	}
	house := g.Houses.Get(1, true)
	tile.ext.house = house
	tile.SetFlag(TILESTATE_HOUSE)
	house.AddTile(tile)
}

func TestAntiPushChargesOnlyEffectiveMoves(t *testing.T) {
	for _, tc := range []struct {
		name          string
		veto, fail    bool
		partial, zero bool
		wantCancel    []string
		wantDeadline  int64
	}{
		{name: "script veto", veto: true},
		{name: "cannot wear the item", fail: true, wantCancel: []string{"cancel:You cannot dress this object there."}},
		{name: "partial stack", partial: true, wantCancel: []string{"cancel:There is not enough room."}, wantDeadline: 10500},
		{name: "partial stack with zero", partial: true, zero: true, wantCancel: []string{"cancel:There is not enough room."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			setting := antiPushTestConfig
			if tc.zero {
				setting = "antiPushDelay = 0"
			}
			cfg := testConfig(t, setting)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.Config = cfg
				clockAt(g, 10000)
				from, to := p.Position(), slotPos(SLOT_FEET)
				item := placeItem(t, g, from, bootsID)
				var pile *Item
				if tc.fail {
					to = slotPos(SLOT_HEAD)
				}
				if tc.partial {
					item = mustItem(t, g, 2148, 20)
					p.tile.InternalAddItem(item)
					pile = equip(t, g, p, SLOT_LEFT, 2148, 90)
					to = slotPos(SLOT_LEFT)
				}
				s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { return !tc.veto }
				start := mark(clients["Alice"])
				if g.playerMoveItem(p.id, from, item.Type().ClientID, 1, to, uint8(item.ItemCount())) || p.antiPushUntilMS != tc.wantDeadline || item.tile != p.tile {
					t.Errorf("move result or source changed incorrectly: deadline=%d, source on tile=%v", p.antiPushUntilMS, item.tile == p.tile)
				}
				if pile != nil && (pile.ItemCount() != 100 || item.ItemCount() != 10) {
					t.Errorf("partial transfer: destination=%d, source=%d", pile.ItemCount(), item.ItemCount())
				}
				wantEvents(t, "returned cancellation", only(since(clients["Alice"], start), "cancel:"), tc.wantCancel)
			})
		})
	}
}

func TestAntiPushReloadRetainsDeadline(t *testing.T) {
	s, clients := moveScenario(t)
	on := testConfig(t, antiPushTestConfig)
	off := testConfig(t, "antiPushDelay = 0")
	longer := testConfig(t, "antiPushDelay = 900")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		now := clockAt(g, 10000)
		a, b := p.Position(), pos(111, 105, 7)
		item := placeItem(t, g, a, bootsID)
		if !g.playerMoveItem(p.id, a, bootsSpr, 1, b, 1) || p.antiPushUntilMS != 10500 {
			t.Fatal("first move did not establish the deadline")
		}
		g.Config = off
		*now = 10100
		start := mark(clients["Alice"])
		if !g.playerMoveItem(p.id, b, bootsSpr, 1, a, 1) || item.tile != p.tile || p.antiPushUntilMS != 10500 {
			t.Fatal("zero did not bypass and preserve the current window")
		}
		wantEvents(t, "disabled packets", only(since(clients["Alice"], start), "cancel:"), nil)
		g.Config = longer
		if g.playerMoveItem(p.id, a, bootsSpr, 1, b, 1) || p.antiPushUntilMS != 10500 {
			t.Fatal("reenabling the option did not restore the unexpired window")
		}
		*now = 10500
		if !g.playerMoveItem(p.id, a, bootsSpr, 1, b, 1) || p.antiPushUntilMS != 11400 {
			t.Fatal("first move after expiry did not apply the new delay")
		}
	})
}

func TestAntiPushCoversGroundContainerButNotEngineMoves(t *testing.T) {
	s, _ := moveScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		clockAt(g, 10000)
		from, to := p.Position(), pos(111, 105, 7)
		bag := placeItem(t, g, from, bagID)
		if !g.playerMoveItem(p.id, from, bagSpr, 1, to, 1) || bag.Position() != to || p.antiPushUntilMS != 10500 {
			t.Fatal("moving a container as a ground item did not start the window")
		}
		if rv := g.internalMoveItemToTile(bag, p.tile, 1); rv != enums.RET_NOERROR || bag.tile != p.tile || p.antiPushUntilMS != 10500 {
			t.Fatalf("engine move: return=%v, item moved=%v, deadline=%d", rv, bag.tile == p.tile, p.antiPushUntilMS)
		}
	})
}

func TestAntiPushWalkRetryChecksWindowBeforeScripts(t *testing.T) {
	s, clients := moveScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		clockAt(g, 10000)
		from, to := pos(114, 105, 7), pos(113, 105, 7)
		item := placeItem(t, g, from, bootsID)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		start := mark(clients["Alice"])
		p.antiPushUntilMS = 10500
		if g.playerMoveItem(p.id, from, bootsSpr, 1, to, 1) || p.walkTask != nil {
			t.Fatal("blocked request scheduled a walk")
		}
		p.antiPushUntilMS = 0
		if !g.playerMoveItem(p.id, from, bootsSpr, 1, to, 1) || p.walkTask == nil || p.antiPushUntilMS != 0 {
			t.Fatal("walking without moving the item changed the window")
		}
		p.antiPushUntilMS = 10500
		retry := p.walkTask.fn
		p.setNextWalkActionTask(nil)
		retry()
		if calls != 0 || item.Position() != from || p.walkTask != nil {
			t.Fatal("cooldown on the retry did not stop the script and the movement")
		}
		wantEvents(t, "separate attempts", only(since(clients["Alice"], start), "cancel:"),
			[]string{"cancel:You are exhausted.", "cancel:You are exhausted."})
	})
}

func TestAntiPushHangablePickupChargesOnceAcrossActionRetry(t *testing.T) {
	s, clients := moveScenario(t)
	on := testConfig(t, antiPushTestConfig)
	wallID := find(t, s.g, "vertical wall", func(it *items.ItemType) bool { return it.IsVertical && it.BlockSolid && !it.Pickupable })
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		v := &vsched{now: 10000}
		prev := g.sched
		g.sched, g.Now = v, func() int64 { return v.now }
		defer func() { g.sched = prev }()
		wall := newTile(pos(110, 115, 7), true, nil)
		wall.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		wall.InternalAddItem(mustItem(t, g, wallID, 0))
		replaceTile(g, wall)
		g.teleportForTest(p, pos(112, 115, 7))
		pic := placeItem(t, g, pos(113, 115, 7), 1852)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		start := mark(clients["Alice"])
		if !g.playerMoveItem(p.id, pic.Position(), pic.Type().ClientID, 1, wall.pos, 1) ||
			pic.parentPlayer() != p || p.antiPushUntilMS != 10500 || p.walkTask == nil || calls != 0 {
			t.Fatalf("wall pickup: holder=%v, deadline=%d, pending walk=%v, hooks=%d",
				pic.parentPlayer() == p, p.antiPushUntilMS, p.walkTask != nil, calls)
		}
		retry := p.walkTask.fn
		p.setNextWalkActionTask(nil)
		g.teleportForTest(p, wall.pos)
		if p.tile != wall {
			t.Fatal("could not place player at the eligible retry destination")
		}
		p.nextAction = v.now + 150
		retry()
		if p.actionTask == 0 || calls != 0 {
			t.Fatal("walk retry did not defer until the player could act")
		}
		v.advance(250)
		if pic.tile != wall || calls != 1 || p.antiPushUntilMS != 10500 {
			t.Fatalf("follow-up: item mounted=%v, hooks=%d, deadline=%d", pic.tile == wall, calls, p.antiPushUntilMS)
		}
		wantEvents(t, "charged continuation", only(since(clients["Alice"], start), "cancel:"), nil)
	})
}
