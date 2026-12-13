// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

const antiPushTestConfig = "antiPushDelay = 500"

func antiPushScenario(t *testing.T) (*scenario, map[string]*recClient) {
	t.Helper()
	const itemXML = `<items>
		<item id="1988" name="backpack"><attribute key="slotType" value="backpack"/></item>
		<item id="2195" name="boots"><attribute key="slotType" value="feet"/></item>
		<item id="2376" name="sword"><attribute key="weaponType" value="sword"/></item>
		<item id="2544" name="arrow"><attribute key="weaponType" value="ammunition"/></item>
		<item id="2589" name="locker"><attribute key="type" value="depot"/></item>
		<item id="2594" name="depot chest"><attribute key="containerSize" value="30"/></item>
	</items>`
	xml := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(xml, []byte(itemXML), 0600); err != nil {
		t.Fatal(err)
	}
	itemDir := filepath.Join("..", "..", "data", "items")
	catalog, _, err := items.Load(filepath.Join(itemDir, "items.otb"), xml, items.Options{
		RandomizationPath: filepath.Join(itemDir, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := NewGame(catalog, nil)
	g.Config = testConfig(t, combatCfg+useCfg)
	s := &scenario{t: t, g: g, scripts: &recScripts{}, q: dispatch.New(dispatch.Options{})}
	s.ids.ground = find(t, g, "walkable ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && !it.BlockSolid && it.Speed > 0
	})
	for _, y := range []uint16{105, 115} {
		for x := uint16(110); x <= 114; x++ {
			s.tile(x, y, 7, s.ids.ground)
		}
	}
	g.Scripts = s.scripts
	wireActions(s)
	clients := make(map[string]*recClient, 2)
	for i, name := range []string{"Alice", "Bob"} {
		client := &recClient{name: name}
		p := barePlayer(g, name, uint32(i+1), 0, 0)
		p.setClient(client)
		p.baseSpeed, p.lastStepCost, p.capacity = 220, 1, 500
		at := pos(110+uint16(i)*2, 105, 7)
		if !g.internalPlaceCreature(&p.Creature, at, false) || p.Position() != at {
			t.Fatalf("could not place %s at %v", name, at)
		}
		clients[name] = client
	}
	g.Attach(s.q)
	go s.q.Run()
	t.Cleanup(s.q.Shutdown)
	return s, clients
}

// Fixture failures panic so scenario.must reports them without stopping the game queue.
func newAntiPushItem(g *Game, id, count uint16) *Item {
	item := g.CreateItem(id, count)
	if item == nil {
		panic(fmt.Sprintf("CreateItem(%d) = nil", id))
	}
	return item
}

func placeAntiPushItem(g *Game, at position.Position, id uint16) *Item {
	item := newAntiPushItem(g, id, 0)
	g.Map.TileAt(at).InternalAddItem(item)
	return item
}

func equipAntiPushItem(g *Game, p *Player, slot Slot, id, count uint16) *Item {
	item := newAntiPushItem(g, id, count)
	if rv, _ := g.AddPlayerItem(p, item, false, slot); rv != enums.RET_NOERROR {
		panic(fmt.Sprintf("equip item %d in slot %d: %v", id, slot, rv))
	}
	return item
}

func TestAntiPushDeadlineIsPerPlayer(t *testing.T) {
	s, clients := antiPushScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.Config = on
		now := clockAt(g, 10000)
		from, to, bobFrom := pos(111, 105, 7), alice.Position(), pos(113, 105, 7)
		boots := placeAntiPushItem(g, from, bootsID)
		other := placeAntiPushItem(g, bobFrom, bootsID)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		start := mark(clients["Alice"])
		g.PlayerMoveThing(alice.id, from, bootsSpr, 1, to, 1)
		if boots.Position() != to || alice.antiPushUntilMS != 10500 {
			t.Errorf("first move: position=%v, deadline=%d", boots.Position(), alice.antiPushUntilMS)
			return
		}
		*now = 10499
		g.PlayerMoveThing(alice.id, to, bootsSpr, 1, from, 1)
		if boots.Position() != to || calls != 1 || alice.antiPushUntilMS != 10500 {
			t.Error("the blocked move reached the script, moved the item or changed the deadline")
			return
		}
		wantEvents(t, "active window", only(since(clients["Alice"], start), "cancel:"), []string{"cancel:You are exhausted."})
		g.PlayerMoveThing(bob.id, bobFrom, bootsSpr, 1, bob.Position(), 1)
		if other.Position() != bob.Position() || bob.antiPushUntilMS != 10999 {
			t.Errorf("other player: position=%v, deadline=%d", other.Position(), bob.antiPushUntilMS)
			return
		}
		*now = 10500
		if !g.playerMoveItem(alice.id, to, bootsSpr, 1, from, 1) || boots.Position() != from || alice.antiPushUntilMS != 11000 {
			t.Errorf("at the exact deadline: position=%v, deadline=%d", boots.Position(), alice.antiPushUntilMS)
		}
	})
}

func TestAntiPushBetweenSlotAndOwnTile(t *testing.T) {
	s, clients := antiPushScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		now := clockAt(g, 10000)
		tile, slot := p.Position(), slotPos(SLOT_FEET)
		boots := placeAntiPushItem(g, tile, bootsID)
		if !g.playerMoveItem(p.id, tile, bootsSpr, 1, slot, 1) || p.inventory[SLOT_FEET] != boots || p.antiPushUntilMS != 10500 {
			t.Error("taking the item from the player's tile did not start a window")
			return
		}
		start := mark(clients["Alice"])
		if g.playerMoveItem(p.id, slot, bootsSpr, 0, tile, 1) || p.inventory[SLOT_FEET] != boots {
			t.Error("the item left its slot during the window")
			return
		}
		wantEvents(t, "slot to ground refusal", only(since(clients["Alice"], start), "cancel:"), []string{"cancel:You are exhausted."})
		*now = 10500
		if !g.playerMoveItem(p.id, slot, bootsSpr, 0, tile, 1) || boots.tile != p.tile || p.antiPushUntilMS != 11000 {
			t.Error("dropping the item on the player's tile did not start a new window")
		}
	})
}

func TestAntiPushExemptMoves(t *testing.T) {
	type moveSetup func(*Game, *Player, position.Position, position.Position) (position.Position, position.Position, *Item, cyl)
	staff := func(flag enums.PlayerCustomFlags) moveSetup {
		return func(g *Game, p *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			p.group = &datapack.Group{CustomFlags: 1 << uint(flag)}
			return from, to, placeAntiPushItem(g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}
	}
	for _, tc := range []struct {
		name  string
		setup moveSetup
	}{
		{"same tile", func(g *Game, _ *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			return from, from, placeAntiPushItem(g, from, bootsID), cyl{t: g.Map.TileAt(from)}
		}},
		{"inventory to inventory", func(g *Game, p *Player, _, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			item := equipAntiPushItem(g, p, SLOT_LEFT, 2376, 1)
			return slotPos(SLOT_LEFT), slotPos(SLOT_RIGHT), item, cyl{p: p}
		}},
		{"inventory to adjacent tile", func(g *Game, p *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			return slotPos(SLOT_FEET), from, equipAntiPushItem(g, p, SLOT_FEET, bootsID, 1), cyl{t: g.Map.TileAt(from)}
		}},
		{"adjacent tile to inventory", func(g *Game, p *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			return from, slotPos(SLOT_FEET), placeAntiPushItem(g, from, bootsID), cyl{p: p}
		}},
		{"open backpack source", func(g *Game, p *Player, _, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := equipAntiPushItem(g, p, SLOT_BACKPACK, bagID, 1)
			p.addContainer(3, bag)
			item := newAntiPushItem(g, bootsID, 1)
			bag.internalAddThing(item)
			return pos(0xFFFF, 0x43, 0), to, item, cyl{t: g.Map.TileAt(to)}
		}},
		{"container on the ground", func(g *Game, p *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := placeAntiPushItem(g, from, bagID)
			p.addContainer(3, bag)
			return to, pos(0xFFFF, 0x43, 0), placeAntiPushItem(g, to, bootsID), cyl{c: bag}
		}},
		{"equipped backpack destination", func(g *Game, p *Player, _, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := equipAntiPushItem(g, p, SLOT_BACKPACK, bagID, 1)
			return to, slotPos(SLOT_BACKPACK), placeAntiPushItem(g, to, bootsID), cyl{c: bag}
		}},
		{"automatic inventory destination", func(g *Game, p *Player, _, to position.Position) (position.Position, position.Position, *Item, cyl) {
			bag := equipAntiPushItem(g, p, SLOT_BACKPACK, bagID, 1)
			for _, slot := range []Slot{SLOT_LEFT, SLOT_RIGHT, SLOT_FEET} {
				equipAntiPushItem(g, p, slot, bootsID, 1)
			}
			equipAntiPushItem(g, p, SLOT_AMMO, arrowsID, 1)
			return to, slotPos(SLOT_WHEREEVER), placeAntiPushItem(g, to, bootsID), cyl{c: bag}
		}},
		{"open depot destination", func(g *Game, p *Player, from, _ position.Position) (position.Position, position.Position, *Item, cyl) {
			depot := p.depot(1)
			if depot == nil {
				panic("could not create the depot")
			}
			depot.setParentPlayer(p)
			chest := depot.Contents()[0]
			p.addContainer(3, chest)
			return from, pos(0xFFFF, 0x43, 0), placeAntiPushItem(g, from, bootsID), cyl{c: chest}
		}},
		{"house source", func(g *Game, _ *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			setAntiPushTestHouse(g, from)
			return from, to, placeAntiPushItem(g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}},
		{"house destination", func(g *Game, _ *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			setAntiPushTestHouse(g, to)
			return from, to, placeAntiPushItem(g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}},
		{"house after two floor changes", func(g *Game, _ *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			middle := newTile(pos(to.X, to.Y-1, to.Z-1), true, nil)
			dest := newTile(pos(to.X, to.Y-2, to.Z-2), true, g.Houses.Get(1, true))
			for _, tile := range []*Tile{middle, dest} {
				tile.InternalAddItem(newAntiPushItem(g, g.Map.TileAt(to).ground.ID, 0))
				replaceTile(g, tile)
			}
			for _, tile := range []*Tile{g.Map.TileAt(to), middle} {
				tile.SetFlag(TILESTATE_FLOORCHANGE | TILESTATE_FLOORCHANGE_NORTH)
			}
			return from, to, placeAntiPushItem(g, from, bootsID), cyl{t: dest}
		}},
		{"active trade", func(g *Game, p *Player, from, to position.Position) (position.Position, position.Position, *Item, cyl) {
			p.trade.phase = tradeInitiated
			return from, to, placeAntiPushItem(g, from, bootsID), cyl{t: g.Map.TileAt(to)}
		}},
		{"push all items", staff(enums.PlayerCustomFlag_CanPushAllItems)},
		{"throw anywhere", staff(enums.PlayerCustomFlag_CanThrowAnywhere)},
		{"move from far", staff(enums.PlayerCustomFlag_CanMoveFromFar)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := antiPushScenario(t)
			on := testConfig(t, antiPushTestConfig)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.Config = on
				clockAt(g, 10000)
				p.antiPushUntilMS = 10500
				from, to, item, want := tc.setup(g, p, pos(111, 105, 7), p.Position())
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
			s, clients := antiPushScenario(t)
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
				item := placeAntiPushItem(g, from, bootsID)
				var pile *Item
				if tc.fail {
					to = slotPos(SLOT_HEAD)
				}
				if tc.partial {
					item = newAntiPushItem(g, 2148, 20)
					p.tile.InternalAddItem(item)
					pile = equipAntiPushItem(g, p, SLOT_LEFT, 2148, 90)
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
	s, clients := antiPushScenario(t)
	on := testConfig(t, antiPushTestConfig)
	off := testConfig(t, "antiPushDelay = 0")
	longer := testConfig(t, "antiPushDelay = 900")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		now := clockAt(g, 10000)
		a, b := p.Position(), pos(111, 105, 7)
		item := placeAntiPushItem(g, a, bootsID)
		if !g.playerMoveItem(p.id, a, bootsSpr, 1, b, 1) || p.antiPushUntilMS != 10500 {
			t.Error("first move did not establish the deadline")
			return
		}
		g.Config = off
		*now = 10100
		start := mark(clients["Alice"])
		if !g.playerMoveItem(p.id, b, bootsSpr, 1, a, 1) || item.tile != p.tile || p.antiPushUntilMS != 10500 {
			t.Error("zero did not bypass and preserve the current window")
			return
		}
		wantEvents(t, "disabled packets", only(since(clients["Alice"], start), "cancel:"), nil)
		g.Config = longer
		if g.playerMoveItem(p.id, a, bootsSpr, 1, b, 1) || p.antiPushUntilMS != 10500 {
			t.Error("reenabling the option did not restore the unexpired window")
			return
		}
		*now = 10500
		if !g.playerMoveItem(p.id, a, bootsSpr, 1, b, 1) || p.antiPushUntilMS != 11400 {
			t.Error("first move after expiry did not apply the new delay")
		}
	})
}

func TestAntiPushCoversGroundContainerButNotEngineMoves(t *testing.T) {
	s, _ := antiPushScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		clockAt(g, 10000)
		from, to := p.Position(), pos(111, 105, 7)
		bag := placeAntiPushItem(g, from, bagID)
		if !g.playerMoveItem(p.id, from, bagSpr, 1, to, 1) || bag.Position() != to || p.antiPushUntilMS != 10500 {
			t.Error("moving a container as a ground item did not start the window")
			return
		}
		if rv := g.internalMoveItemToTile(bag, p.tile, 1); rv != enums.RET_NOERROR || bag.tile != p.tile || p.antiPushUntilMS != 10500 {
			t.Errorf("engine move: return=%v, item moved=%v, deadline=%d", rv, bag.tile == p.tile, p.antiPushUntilMS)
		}
	})
}

func TestAntiPushWalkRetryChecksWindowBeforeScripts(t *testing.T) {
	s, clients := antiPushScenario(t)
	on := testConfig(t, antiPushTestConfig)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = on
		clockAt(g, 10000)
		from, to := pos(114, 105, 7), pos(113, 105, 7)
		item := placeAntiPushItem(g, from, bootsID)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		start := mark(clients["Alice"])
		p.antiPushUntilMS = 10500
		if g.playerMoveItem(p.id, from, bootsSpr, 1, to, 1) || p.walkTask != nil {
			t.Error("blocked request scheduled a walk")
			return
		}
		p.antiPushUntilMS = 0
		if !g.playerMoveItem(p.id, from, bootsSpr, 1, to, 1) || p.walkTask == nil || p.antiPushUntilMS != 0 {
			t.Error("walking without moving the item changed the window")
			return
		}
		p.antiPushUntilMS = 10500
		retry := p.walkTask.fn
		p.setNextWalkActionTask(nil)
		retry()
		if calls != 0 || item.Position() != from || p.walkTask != nil {
			t.Error("cooldown on the retry did not stop the script and the movement")
			return
		}
		wantEvents(t, "separate attempts", only(since(clients["Alice"], start), "cancel:"),
			[]string{"cancel:You are exhausted.", "cancel:You are exhausted."})
	})
}

func TestAntiPushHangablePickupChargesOnceAcrossActionRetry(t *testing.T) {
	s, clients := antiPushScenario(t)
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
		wall.InternalAddItem(newAntiPushItem(g, s.ids.ground, 0))
		wall.InternalAddItem(newAntiPushItem(g, wallID, 0))
		replaceTile(g, wall)
		g.teleportForTest(p, pos(112, 115, 7))
		pic := placeAntiPushItem(g, pos(113, 115, 7), 1852)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		start := mark(clients["Alice"])
		if !g.playerMoveItem(p.id, pic.Position(), pic.Type().ClientID, 1, wall.pos, 1) ||
			pic.parentPlayer() != p || p.antiPushUntilMS != 10500 || p.walkTask == nil || calls != 0 {
			t.Errorf("wall pickup: holder=%v, deadline=%d, pending walk=%v, hooks=%d",
				pic.parentPlayer() == p, p.antiPushUntilMS, p.walkTask != nil, calls)
			return
		}
		retry := p.walkTask.fn
		p.setNextWalkActionTask(nil)
		g.teleportForTest(p, wall.pos)
		if p.tile != wall {
			t.Error("could not place player at the eligible retry destination")
			return
		}
		p.nextAction = v.now + 150
		retry()
		if p.actionTask == 0 || calls != 0 {
			t.Error("walk retry did not defer until the player could act")
			return
		}
		v.advance(250)
		if pic.tile != wall || calls != 1 || p.antiPushUntilMS != 10500 {
			t.Errorf("follow-up: item mounted=%v, hooks=%d, deadline=%d", pic.tile == wall, calls, p.antiPushUntilMS)
			return
		}
		wantEvents(t, "charged continuation", only(since(clients["Alice"], start), "cancel:"), nil)
	})
}
