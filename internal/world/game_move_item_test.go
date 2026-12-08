// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestStairhopExhaustsAndPacifiesAfterTeleportOrFloorChange(t *testing.T) {
	flag := func(f enums.PlayerCustomFlags) func(*Player) {
		return func(p *Player) { p.group = &datapack.Group{CustomFlags: 1 << uint(f)} }
	}
	for _, tc := range []struct {
		name   string
		cfg    string
		setup  func(*Player)
		move   func(g *Game, p *Player)
		wantOn bool
	}{
		{"teleporte", "", nil, func(g *Game, p *Player) {
			g.internalTeleport(&p.Creature, nil, pos(112, 106, 7), true, FLAG_NOLIMIT, false)
		}, true},
		{"floor change without a teleport event", "", nil, func(g *Game, p *Player) {
			from, to := p.tile, g.Map.TileAt(pos(110, 105, 6))
			p.onCreatureMoveEvent(&p.Creature, to, to.pos, from, from.pos, false)
		}, true},
		{"passo comum no mesmo andar", "", nil, func(g *Game, p *Player) {
			g.MoveCreature(&p.Creature, position.SOUTH, 0)
		}, false},
		{"same floor without a teleport event", "", nil, func(g *Game, p *Player) {
			from, to := p.tile, g.Map.TileAt(pos(110, 106, 7))
			p.onCreatureMoveEvent(&p.Creature, to, to.pos, from, from.pos, false)
		}, false},
		{"with CanStairhop", "", flag(enums.PlayerCustomFlag_CanStairhop), func(g *Game, p *Player) {
			g.internalTeleport(&p.Creature, nil, pos(112, 106, 7), true, FLAG_NOLIMIT, false)
		}, false},
		{"stairhopDelay = 0", "stairhopDelay = 0", nil, func(g *Game, p *Player) {
			g.internalTeleport(&p.Creature, nil, pos(112, 106, 7), true, FLAG_NOLIMIT, false)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, tc.cfg, time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				if tc.setup != nil {
					tc.setup(alice)
				}
				tc.move(g, alice)
				ex := alice.getCondition(conditionExhaust, enums.CONDITIONID_DEFAULT, exhaustCombat)
				pac := alice.getCondition(conditionPacified, enums.CONDITIONID_DEFAULT, 0)
				if (ex != nil) != tc.wantOn || (pac != nil) != tc.wantOn {
					t.Fatalf("combat exhaustion=%v pacified=%v, expected the two %v", ex != nil, pac != nil, tc.wantOn)
				}
				if tc.wantOn && (ex.end != g.now()+2000 || pac.end != g.now()+2000) {
					t.Errorf("the two last stairhopDelay (2000 ms): exhaustion until %d, pacified up to %d, now %d", ex.end, pac.end, g.now())
				}
			})
		})
	}
}

func TestItemFollowsFloorChange(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		start, stairs, dest := pos(111, 105, 7), pos(111, 106, 7), pos(111, 105, 6)
		s.tile(dest.X, dest.Y, dest.Z, s.ids.ground)
		tile := g.Map.TileAt(stairs)
		tile.SetFlag(TILESTATE_FLOORCHANGE | TILESTATE_FLOORCHANGE_NORTH)
		sword := placeItem(t, g, start, 2376)
		if ret := g.internalMoveItemToTile(sword, tile, 1); ret != enums.RET_NOERROR || sword.Position() != dest {
			t.Fatalf("step: %v on %v", ret, sword.Position())
		}
	})
}

func TestCloseContainerBetweenSteps(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := placeItem(t, g, pos(109, 105, 7), bagID)
		p.addContainer(8, bag)
		client := cl["Alice"]
		s.scripts.onMove = func(_, c *Creature, _, _ *Tile, in bool) uint32 {
			if c == &p.Creature {
				client.rec("step:%t", in)
			}
			return 1
		}
		mark := len(client.events())
		g.PlayerMove(p.id, position.EAST)
		wantEvents(t, "step events", only(since(client, mark), "step:", "closecont:"), []string{"step:false", "closecont:8", "step:true"})
	})
}

func TestCreaturePushHonorsMoveVeto(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		sword := placeItem(t, g, pos(111, 105, 7), 2376)
		calls := 0
		s.scripts.onMoveItem = func(actor *Creature, it *Item, from, to position.Position) bool {
			calls++
			actor.player.SendCancel("veto")
			return false
		}
		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(111, 105, 7), 3264, 1, pos(110, 106, 7), 1)
		wantEvents(t, "veto", only(since(cl["Alice"], am), "cancel:", "remtile", "addtile"), []string{"cancel:veto"})
		if calls != 1 || sword.tile == nil || sword.Position() != pos(111, 105, 7) {
			t.Errorf("veto: %d calls, sword on %v", calls, sword.Position())
		}
		s.scripts.onMoveItem = nil

		bob.cannotMove = true
		alice.nextAction = 0
		am = len(cl["Alice"].events())
		g.playerMoveCreature(alice.id, bob.id, bob.Position(), pos(113, 105, 7))
		if bob.Position() != pos(112, 105, 7) || len(only(since(cl["Alice"], am), "cancel:")) != 0 {
			t.Errorf("noMove: bob on %v, %v events", bob.Position(), since(cl["Alice"], am))
		}
		bob.cannotMove = false

		bob.lastStep, bob.lastStepCost = g.now(), 1
		if bob.IsPushable() {
			t.Error("creature that just walked is not pushable")
		}
		bob.lastStep = 0
		if !bob.IsPushable() {
			t.Error("stopping creature is pushable")
		}
	})
}

func TestFrozenGroundBridgeIsRefused(t *testing.T) {
	s, _, store, _ := newFrozenSaveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		coin := mustItem(t, g, goldCoin, 1)
		purse := mustItem(t, g, 1987, 1)
		bag := giveBackpackWithItems(t, g, alice, purse, coin)
		bobBag := giveBackpackWithItems(t, g, bob)
		shield := equip(t, g, alice, SLOT_LEFT, 2512, 1)
		if !alice.Save(false) {
			t.Fatal("could not store Alice's inventory")
		}
		alice.SwitchSaving()
		bob.SwitchSaving()
		if alice.saving || bob.saving {
			t.Fatal("could not stop saving the players")
		}

		at := pos(110, 106, 7)
		ground := g.Map.TileAt(at)
		for _, dst := range []cyl{{t: ground}, {c: bobBag}} {
			if rv, _ := g.internalMoveItem(nil, cyl{c: bag}, dst, coin, indexWhereever, 1, 0); rv != enums.RET_NOTPOSSIBLE {
				t.Fatalf("move out of a frozen inventory = %v, want RET_NOTPOSSIBLE", rv)
			}
		}
		sword := placeItem(t, g, at, 2376)
		if rv, _ := g.internalMoveItem(nil, cyl{t: ground}, cyl{p: alice}, sword, int32(SLOT_LEFT), 1, 0); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("exchange with a frozen inventory = %v, want RET_NOTPOSSIBLE", rv)
		}
		if alice.inventory[SLOT_LEFT] != shield || sword.tile != ground {
			t.Fatal("the rejected exchange moved an item")
		}
		if rv, _ := g.internalMoveItem(nil, cyl{c: bag}, cyl{c: purse}, coin, indexWhereever, 1, 0); rv != enums.RET_NOERROR {
			t.Fatalf("move within a frozen inventory = %v, want RET_NOERROR", rv)
		}

		bob.SwitchSaving()
		g.PlayerLogout(bob.id)
		g.PlayerLogout(alice.id)
		if !alice.IsRemoved() || !bob.IsRemoved() {
			t.Fatal("the players did not log out")
		}
	})
	assertFrozenSavePreservesCoin(t, s, store)
}

func TestSaveDisabledGroundBridgeIsRefused(t *testing.T) {
	s, d, store, _ := newFrozenSaveScenario(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		giveBackpackWithItems(t, g, alice, mustItem(t, g, goldCoin, 1))
		g.PlayerLogout(alice.id)
		if !alice.IsRemoved() {
			t.Fatal("could not log Alice out to store her inventory")
		}
	})
	assertFrozenSavePreservesCoin(t, s, store)
	execWorldFixtureSQL(t, d, "UPDATE players SET save = 0 WHERE id = ?", 1)
	client := s.login("Alice", 10)
	if client.accepted == 0 {
		t.Fatalf("could not log Alice back in: %v", client.events())
	}
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		bag := alice.InventoryItem(SLOT_BACKPACK)
		if bag == nil {
			t.Fatal("Alice did not load her backpack")
		}
		items := bag.Contents()
		if len(items) != 1 || items[0].ID != goldCoin {
			t.Fatal("Alice did not load her stored coin")
		}
		ground := g.Map.TileAt(pos(110, 106, 7))
		if rv, _ := g.internalMoveItem(nil, cyl{c: bag}, cyl{t: ground}, items[0], indexWhereever, 1, 0); rv != enums.RET_NOTPOSSIBLE {
			t.Errorf("move out of a save-disabled inventory = %v, want RET_NOTPOSSIBLE", rv)
		}
	})
	assertFrozenSaveBlocksDeath(t, s, client)
	assertFrozenSavePreservesCoin(t, s, store)
}

func assertFrozenSavePreservesCoin(t *testing.T, s *scenario, store testStore) {
	t.Helper()
	for name, want := range map[string]uint64{"Alice": 1, "Bob": 0} {
		ledger := worldItemLedger{units: make(map[uint16]uint64)}
		ledger.addRecord(s.g, loadWorldFixturePlayer(t, store, name).Inventory)
		if ledger.gold != want {
			t.Errorf("%s has %d stored gold, want %d", name, ledger.gold, want)
		}
	}
}

func TestItemAddFieldOverCreatureUsesCreatureBlocking(t *testing.T) {
	const safeWall, solid = uint16(enums.ITEM_MAGICWALL_SAFE), uint16(1493)
	cat := houseDoorCatalog(t, `<item id="11098" name="safe wall"><attribute key="type" value="magicfield"/></item>
		<item id="1493" name="solid field"><attribute key="field" value="fire"><attribute key="ticks" value="1000"/>
			<attribute key="count" value="1"/><attribute key="start" value="1"/><attribute key="damage" value="10"/></attribute></item>`)
	cat.Get(int32(solid)).BlockSolid = true
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		g.Items = cat
		alice, bob := s.pl("Alice"), s.pl("Bob")
		tile := g.Map.TileAt(bob.Position())
		for _, tc := range []struct {
			name  string
			field uint16
			setup func()
			want  enums.ReturnValue
		}{
			{"ownerless safe field on the player", safeWall, nil, enums.RET_NOERROR},
			{"owned safe field on the player with a guild emblem", safeWall, func() { alice.guildEmblem = enums.EMBLEM_BLUE }, enums.RET_NOTENOUGHROOM},
			{"solid blocking field on the player", solid, nil, enums.RET_NOTENOUGHROOM},
		} {
			alice.guildEmblem = enums.EMBLEM_NONE
			if tc.setup != nil {
				tc.setup()
			}
			field := mustItem(t, g, tc.field, 0)
			field.setOwner(alice.id)
			if tc.field == solid {
				field.setOwner(0)
			}
			if rv := g.tileQueryAddItem(tile, field, 0); rv != tc.want {
				t.Errorf("%s: item queryAdd = %d, expected %d", tc.name, rv, tc.want)
			}
		}
	})
}

func TestDeferredPushChecksCurrentPosition(t *testing.T) {
	actorPos, movingPos := pos(110, 105, 7), pos(111, 105, 7)
	for _, tc := range []struct {
		name     string
		current  position.Position
		dest     position.Position
		fromFar  bool
		wantPush bool
		cancel   []string
	}{
		{name: "M1a moved out of reach", current: pos(112, 105, 7), dest: pos(113, 105, 7),
			cancel: []string{"cancel:Sorry, not possible."}},
		{name: "M1b moved but still adjacent", current: pos(111, 106, 7), dest: pos(112, 106, 7), wantPush: true},
		{name: "M1d changed floors", current: pos(111, 105, 6), dest: pos(112, 105, 6),
			cancel: []string{"cancel:Sorry, not possible."}},
		{name: "M1e far push outside view", current: pos(120, 105, 7), dest: pos(121, 105, 7), fromFar: true,
			cancel: []string{"cancel:You cannot move this object."}},
		{name: "M1f far push inside view", current: pos(115, 105, 7), dest: pos(116, 105, 7), fromFar: true, wantPush: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "", cfx{"Alice", actorPos, 4}, cfx{"Bob", movingPos, 4})
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				clockAt(g, 10000)
				if tc.fromFar {
					alice.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_CanMoveFromFar}
				}
				g.moveCreatureTile(nil, &bob.Creature, bob.tile, g.Map.TileAt(tc.current), false)
				bob.lastStep = 0
				client := clients["Alice"]
				mark := len(client.events())
				if got := g.playerMoveCreature(alice.id, bob.id, movingPos, tc.dest); got != tc.wantPush {
					t.Errorf("push returned %t, want %t", got, tc.wantPush)
				}
				want := tc.current
				if tc.wantPush {
					want = tc.dest
				}
				if bob.Position() != want || alice.Position() != actorPos || alice.walkTask != nil {
					t.Errorf("after push Bob = %v, want %v, Alice = %v, walk retry = %t",
						bob.Position(), want, alice.Position(), alice.walkTask != nil)
				}
				wantEvents(t, "push cancellation", only(since(client, mark), "cancel:"), tc.cancel)
			})
		})
	}
}

func TestDeferredPushWalksToStationaryTarget(t *testing.T) {
	actorPos, movingPos := pos(110, 105, 7), pos(112, 105, 7)
	s, _ := combatScenario(t, "", cfx{"Alice", actorPos, 4}, cfx{"Bob", movingPos, 4})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		clockAt(g, 10000)
		alice.lastStep = 0
		if !g.playerMoveCreature(alice.id, bob.id, movingPos, pos(113, 105, 7)) ||
			alice.walkTask == nil || bob.Position() != movingPos {
			t.Error("push should schedule a walk and retry for the stationary target")
		}
	})
	s.must(func() {
		if at := s.pl("Alice").Position(); at == actorPos || !position.AreInRange3(1, 1, 0, at, movingPos) {
			t.Errorf("Alice at %v, want adjacent to Bob at %v", at, movingPos)
		}
	})
}

func TestMoveItemRechecksParentAfterCallback(t *testing.T) {
	for _, reparent := range []bool{false, true} {
		name := "remove"
		if reparent {
			name = "reparent"
		}
		t.Run(name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				clockAt(g, 10000)
				from, to := pos(111, 105, 7), pos(110, 105, 7)
				boots := placeItem(t, g, from, bootsID)
				bag := mustItem(t, g, bagID, 1)
				g.AddPlayerItem(alice, bag, false, SLOT_BACKPACK)
				var calls int
				s.scripts.onMoveItem = func(actor *Creature, it *Item, _, _ position.Position) bool {
					calls++
					if reparent {
						ret, _ := g.internalMoveItem(actor, cyl{t: g.Map.TileAt(from)}, cyl{c: bag}, it, indexWhereever, 1, 0)
						if ret != enums.RET_NOERROR {
							t.Errorf("callback reparent: %v", ret)
						}
					} else if ret := g.removeItemWithActor(actor, it, -1); ret != enums.RET_NOERROR {
						t.Errorf("callback removal: %v", ret)
					}
					return true
				}
				start := mark(clients["Alice"])
				if g.playerMoveItem(alice.id, from, bootsSpr, 1, to, 1) || calls != 1 {
					t.Fatalf("stale item move was not rejected after one callback: calls=%d", calls)
				}
				wantEvents(t, "stale move", only(since(clients["Alice"], start), "cancel:"), nil)
				if boots.IsRemoved() == reparent || (boots.parentContainer() == bag) != reparent || boots.tile != nil {
					t.Error("move did not preserve the callback's item state")
				}
			})
		})
	}
}

// Item queries apply the blocking ground only when the tile has an item list.
func TestItemQueryAddNeedsAllocatedItemList(t *testing.T) {
	g, _ := newTestGame(t)
	const water = uint16(4608)
	if !g.Items.Get(int32(water)).BlockSolid || g.Items.Get(int32(water)).Pickupable {
		t.Fatal("item 4608 must be blocking ground and cannot be picked up")
	}
	query := func(what string, tile *Tile, want enums.ReturnValue) {
		t.Helper()
		if rv := g.tileQueryAddItem(tile, mustItem(t, g, water, 0), 0); rv != want {
			t.Errorf("%s: item queryAdd = %d, expected %d", what, rv, want)
		}
	}

	// Creating the ground at runtime leaves the item list unallocated.
	inGame := newTile(pos(100, 100, 7), false, nil)
	g.setTile(100, 100, 7, inGame)
	if _, res := g.CreateItemAt(water, 1, pos(100, 100, 7)); res != CreateItemPlaced || inGame.ground == nil || inGame.hasItemList() {
		t.Fatalf("the water created in play turns the ground without allocating the vector: result=%v ground=%v vector=%v", res, inGame.ground != nil, inGame.hasItemList())
	}
	query("water created at stake, without vector", inGame, enums.RET_NOERROR)

	// Loading water from the map allocates an empty item list.
	if err := g.LoadTile(pos(101, 100, 7), 0, 0, []otbm.ItemData{{ID: water}}); err != nil {
		t.Fatal(err)
	}
	loaded := g.Map.TileAt(pos(101, 100, 7))
	if !loaded.hasItemList() || len(loaded.items) != 0 {
		t.Fatalf("the loaded water has the vector allocated and empty: vector=%v items=%d", loaded.hasItemList(), len(loaded.items))
	}
	query("map water", loaded, enums.RET_NOTPOSSIBLE)

	// Adding the first non-ground item makes the blocking ground visible to the query.
	if _, res := g.CreateItemAt(2148, 1, pos(100, 100, 7)); res != CreateItemPlaced || !inGame.hasItemList() {
		t.Fatalf("the first item that is not ground allocates the vector: result=%v vector=%v", res, inGame.hasItemList())
	}
	query("water created at stake after allocating the vector", inGame, enums.RET_NOTPOSSIBLE)
}

func TestItemStackMergeKeepsRemainder(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		name := "return through nested containers"
		if rollback {
			name = "container rollback"
		}
		t.Run(name, func(t *testing.T) {
			s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				bag := mustItem(t, g, 1987, 0)
				nested := mustItem(t, g, 1987, 0)
				pile := mustItem(t, g, 2148, 90)
				source := mustItem(t, g, 2148, 20)
				nested.internalAddThing(pile)
				bag.internalAddThing(nested)
				if rv, _ := g.AddPlayerItem(p, bag, false, SLOT_BACKPACK); rv != enums.RET_NOERROR {
					t.Errorf("equip backpack: %v", rv)
					return
				}
				if rv, _ := g.AddPlayerItem(p, source, false, SLOT_LEFT); rv != enums.RET_NOERROR {
					t.Errorf("equip source stack: %v", rv)
					return
				}
				p.addContainer(7, nested)
				p.capacity = p.inventoryWt
				initialBag, initialNested := bag.Weight(), nested.Weight()
				var updates []uint16
				g.containerUpdated = func(viewer *Player, window uint8, target, _, changed *Item) {
					if viewer == p && window == 7 && target == nested && changed == pile {
						updates = append(updates, changed.ItemCount())
					}
				}
				if rollback {
					rv, parented := g.AddPlayerItem(p, source, false, SLOT_WHEREEVER)
					if rv != enums.RET_NOTENOUGHCAPACITY || !parented || source.parentContainer() != nil || source.parentPlayer() != p || source.ItemCount() != 20 {
						t.Errorf("reversion: ret=%v relative=%v owner=%v quantity=%d", rv, parented, source.parentPlayer() == p, source.ItemCount())
					}
					if pile.ItemCount() != 90 || math.Abs(bag.Weight()-initialBag) > 1e-6 || math.Abs(nested.Weight()-initialNested) > 1e-6 {
						t.Errorf("reversion: stack=%d external weight=%g/%g internal=%g/%g",
							pile.ItemCount(), bag.Weight(), initialBag, nested.Weight(), initialNested)
					}
					if packets := clients["Alice"].count("updcont:7:0:2148"); packets != 2 || !slices.Equal(updates, []uint16{100, 90}) {
						t.Errorf("updates 0x71 = %d, counts = %v, expected 2 and [100 90]", packets, updates)
					}
				} else {
					var remaining uint32
					var merged *Item
					rv := g.internalAddItem(cyl{p: p}, source, indexWhereever, 0, &remaining, &merged)
					if rv != enums.RET_NOTENOUGHCAPACITY || remaining != 10 || merged != pile || pile.ItemCount() != 100 {
						t.Errorf("partial fusion: ret=%v leftover=%d correct destination=%v count=%d", rv, remaining, merged == pile, pile.ItemCount())
					}
				}
			})
		})
	}
}

func TestInternalMoveItemOrder(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		mark := func(what string) func() {
			return func() { cl["Alice"].rec("hook:%s", what) }
		}
		onRemove, onEquip := mark("tile-remove"), mark("equip")
		s.scripts.onItemMove = func(actor *Creature, it *Item, tile *Tile, add bool) uint32 {
			if !add {
				onRemove()
			}
			return 1
		}
		s.scripts.onEquip = func(p *Player, it *Item, slot Slot, check bool) bool {
			if !check {
				onEquip()
			}
			return true
		}
		at := pos(111, 105, 7)
		item := placeItem(t, g, at, pick(t, g).stack)
		item.SetItemCount(1)
		pickable := find(t, g, "catchable item", func(it *items.ItemType) bool {
			return it.Pickupable && it.Moveable && !it.Stackable && it.Group == items.GroupNone && it.Type == items.TypeNone && it.Weight < 50 && it.WieldPosition == uint16(enums.SLOT_HAND)
		})
		item = placeItem(t, g, at, pickable)
		m := len(cl["Alice"].events())
		from, _ := itemCyl(item)
		rv, moved := g.internalMoveItem(nil, from, cyl{p: alice}, item, indexWhereever, 1, 0)
		if rv != enums.RET_NOERROR || moved == nil {
			t.Fatalf("move: %d", rv)
		}
		wantEvents(t, "move order", only(since(cl["Alice"], m), "remtile", "addinv:", "hook:", "stats"),
			[]string{"remtile@111,105,7#1", fmt.Sprintf("addinv:%d:%d", alice.slotOf(moved), moved.ID), "hook:tile-remove", "hook:equip", "stats"})
	})
}

func TestInternalMoveItemToTileStackJoin(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		dest := g.Map.TileAt(pos(111, 105, 7))
		pile := mustItem(t, g, 2544, 99)
		dest.InternalAddItem(pile)
		arrows := equip(t, g, alice, SLOT_AMMO, 2544, 5)
		mark := len(cl["Alice"].events())
		if rv := g.internalMoveItemToTile(arrows, dest, 3); rv != enums.RET_NOERROR {
			t.Fatalf("move: %d", rv)
		}
		if pile.ItemCount() != 100 || arrows.ItemCount() != 2 {
			t.Errorf("%d (expected 100), origin %d (expected 2)", pile.ItemCount(), arrows.ItemCount())
		}
		var extra *Item
		for _, it := range dest.DownItems() {
			if it != pile && it.ID == 2544 {
				extra = it
			}
		}
		if extra == nil || extra.ItemCount() != 2 {
			t.Fatalf("new item with leftover: %v", extra)
		}
		wantEvents(t, "junction", only(since(cl["Alice"], mark), "stats", "updinv:", "updtile:", "addtile:"),
			[]string{"updinv:10:2544:2", "updtile:2544@111,105,7#1:100", "addtile:2544@111,105,7#1", "stats"})
		pile2 := mustItem(t, g, 2544, 100)
		dest.InternalAddItem(pile2)
		if g.internalMoveItemToTile(arrows, dest, 1) != enums.RET_NOERROR || pile2.ItemCount() != 100 {
			t.Error("full pile should not receive")
		}
	})
}

func TestInternalMoveItemToTileRefusals(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		arrows := equip(t, g, alice, SLOT_AMMO, 2544, 5)
		mark := len(cl["Alice"].events())
		dest := g.Map.TileAt(pos(111, 105, 7))
		if g.internalMoveItemToTile(arrows, nil, 1) != enums.RET_NOTPOSSIBLE ||
			g.internalMoveItemToTile(arrows, dest, 0) != enums.RET_NOTPOSSIBLE ||
			g.internalMoveItemToTile(arrows, dest, 9) != enums.RET_NOTPOSSIBLE {
			t.Error("expected refusal")
		}
		if arrows.ItemCount() != 5 || alice.inventory[SLOT_AMMO] != arrows || len(since(cl["Alice"], mark)) != 0 {
			t.Errorf("the refusal moved the item: %d %v", arrows.ItemCount(), since(cl["Alice"], mark))
		}
		fixed := find(t, g, "immobile item", func(it *items.ItemType) bool {
			return !it.Moveable && !it.Stackable && it.Group == items.GroupNone && it.Type == items.TypeNone && it.Weight < 100
		})
		it := mustItem(t, g, fixed, 0)
		it.setParentPlayer(alice)
		alice.inventory[SLOT_RING] = it
		if rv := g.internalMoveItemToTile(it, dest, 1); rv != enums.RET_NOTMOVEABLE || alice.inventory[SLOT_RING] != it {
			t.Errorf("property: %d", rv)
		}
		free := mustItem(t, g, pick(t, g).plain, 0)
		if g.internalMoveItemToTile(free, dest, 1) != enums.RET_NOERROR || free.Tile() != dest {
			t.Error("item without a parent should go to the tile")
		}
	})
}

func TestRelocateMovesThingsFromLastToFirst(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		cl["Alice"].verbose = true
		from, to := pos(111, 105, 7), pos(111, 106, 7)
		sword := placeItem(t, g, from, 2376)
		boots := placeItem(t, g, from, bootsID)
		am := len(cl["Alice"].events())
		if g.Relocate(from, pos(1, 1, 7), true, true) {
			t.Error("missing destination tile should give false")
		}
		if !g.Relocate(from, from, true, true) {
			t.Error("same position is true")
		}
		if !g.Relocate(from, to, true, true) {
			t.Fatal("Relocate")
		}
		if sword.Position() != to || boots.Position() != to {
			t.Errorf("items in %v and %v", sword.Position(), boots.Position())
		}
		if n := len(only(since(cl["Alice"], am), "remtile")); n < 2 {
			t.Errorf("0x6C expected: %d", n)
		}
		_ = cl
	})
}

func TestTileEventTrace(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		from, to := pos(111, 105, 7), pos(111, 106, 7)
		placeItem(t, g, from, pick(t, g).plain)
		placeItem(t, g, to, pick(t, g).plain)
		placeItem(t, g, from, 2376)
		note := func(format string, a ...any) { cl["Alice"].rec("hook:"+format, a...) }
		s.scripts.onMoveItem = func(actor *Creature, it *Item, f, d position.Position) bool {
			note("moveitem:%d@%d,%d>%d,%d", it.ID, f.X, f.Y, d.X, d.Y)
			return true
		}
		s.scripts.onItemMove = func(actor *Creature, it *Item, tl *Tile, add bool) uint32 {
			note("itemmove:%d:%v@%d,%d", it.ID, add, tl.pos.X, tl.pos.Y)
			return 1
		}
		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, from, 3264, 1, to, 1)
		want := []string{
			"hook:moveitem:2376@111,105>111,106",
			"remtile@111,105,7#1",
			"addtile:2376@111,106,7#1",
			"hook:itemmove:2376:false@111,105",
			"hook:itemmove:2376:true@111,106",
		}
		wantEvents(t, "trace", only(since(cl["Alice"], am), "hook:", "remtile", "addtile"), want)
	})
}

func TestExplicitRedirectDestination(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind itemKind
	}{
		{"teleport", kindTeleport},
		{"trashholder", kindTrashHolder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, where := range []string{"slot", "container"} {
				t.Run(where, func(t *testing.T) {
					s, clients := moveScenario(t)
					s.must(func() {
						g, alice, client := s.g, s.pl("Alice"), clients["Alice"]
						clockAt(g, 10000)
						client.verbose = true
						from := pos(111, 105, 7)
						incoming := placeItem(t, g, from, bootsID)
						// Use a movable item that fits the slot to isolate destination redirects.
						holder := g.newItem(bootsID, 1, tc.kind)
						if holder.IsTeleport() {
							holder.ext.dest = pos(110, 106, 7)
						}
						to := slotPos(SLOT_FEET)
						target, index := cyl{p: alice}, int32(SLOT_FEET)
						if where == "container" {
							bag := equip(t, g, alice, SLOT_BACKPACK, bagID, 1)
							alice.addContainer(3, bag)
							to = position.New(0xFFFF, 0x40|3, 0)
							target, index = cyl{c: bag}, 0
						}
						if !g.addThing(nil, target, index, holder) {
							t.Fatal("explicit destination preparation failed")
						}
						mark := len(client.events())
						g.PlayerMoveThing(alice.id, from, bootsSpr, 1, to, 1)
						if incoming.tile != g.Map.TileAt(from) || g.indexOfThing(target, holder) != index {
							t.Error("the movement changed the origin item or the occupant of the destination")
						}
						wantEvents(t, "refusal without exchange", only(since(client, mark),
							"cancel:", "effect:", "addtile", "remtile", "addinv", "reminv", "addcont", "remcont"),
							[]string{"cancel:Sorry, not possible."})
					})
				})
			}
		})
	}
}

// The item is picked up before the player walks. The MOVEITEM hook vetoes the retry.
func TestHangableWallPickupWalkAndVeto(t *testing.T) {
	s, cl, _ := hangScenario(t)
	wallID := find(t, s.g, "vertical wall", func(it *items.ItemType) bool { return it.IsVertical && it.BlockSolid && !it.Pickupable })
	var calls int
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		wall := newTile(pos(110, 115, 7), true, nil)
		wall.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		wall.InternalAddItem(mustItem(t, g, wallID, 0))
		replaceTile(g, wall)
		g.teleportForTest(alice, pos(112, 115, 7))
		pic := placeItem(t, g, pos(113, 115, 7), 1852)
		s.scripts.onMoveItem = func(actor *Creature, it *Item, f, d position.Position) bool {
			calls++
			actor.player.SendCancel("veto")
			return false
		}
		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(113, 115, 7), 2639, 1, pos(110, 115, 7), 1)
		wantEvents(t, "picks up the item", only(since(cl["Alice"], am), "remtile", "addinv", "stats", "cancel:"),
			[]string{"remtile@113,115,7#1", "addinv:5:1852", "stats"})
		if pic.parentPlayer() != alice || calls != 0 || alice.walkTask == nil {
			t.Fatalf("after pickup: owner %v, MOVEITEM %d, walk task %v", pic.parentPlayer(), calls, alice.walkTask)
		}
	})
	s.waitFor("MOVEITEM retry", 5*time.Second, func() bool {
		var vetoed bool
		s.must(func() { vetoed = calls > 0 })
		return vetoed
	})
	s.must(func() {
		alice := s.pl("Alice")
		if calls != 1 {
			t.Fatalf("MOVEITEM should run once on retry: %d", calls)
		}
		if alice.Position() != pos(111, 115, 7) {
			t.Errorf("the use tile should be one tile east of the vertical wall: player at %v", alice.Position())
		}
		if got := only(cl["Alice"].events(), "cancel:"); len(got) != 1 || got[0] != "cancel:veto" {
			t.Errorf("veto phase: %v, expected only the test 0xB4", got)
		}
		if alice.inventory[SLOT_RIGHT] == nil && alice.inventory[SLOT_LEFT] == nil && alice.inventory[SLOT_BACKPACK] == nil {
			t.Error("the picture should stay in the player's inventory")
		}
	})
}

func TestHangableWallNoWay(t *testing.T) {
	s, cl, _ := hangScenario(t)
	wallID := find(t, s.g, "vertical wall", func(it *items.ItemType) bool { return it.IsVertical && it.BlockSolid && !it.Pickupable })
	solid := find(t, s.g, "blocks", func(it *items.ItemType) bool {
		return it.BlockSolid && it.BlockPathFind && it.Group == items.GroupNone && it.Type == items.TypeNone && !it.AlwaysOnTop && !it.IsVertical && !it.IsHorizontal
	})
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		wall := newTile(pos(110, 115, 7), true, nil)
		wall.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		wall.InternalAddItem(mustItem(t, g, wallID, 0))
		replaceTile(g, wall)
		blocked := newTile(pos(111, 115, 7), true, nil)
		blocked.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		blocked.InternalAddItem(mustItem(t, g, solid, 0))
		replaceTile(g, blocked)
		g.teleportForTest(alice, pos(112, 115, 7))
		pic := placeItem(t, g, pos(113, 115, 7), 1852)
		calls := 0
		s.scripts.onMoveItem = func(*Creature, *Item, position.Position, position.Position) bool { calls++; return true }
		am := len(cl["Alice"].events())
		g.PlayerMoveThing(alice.id, pos(113, 115, 7), 2639, 1, pos(110, 115, 7), 1)
		wantEvents(t, "no path", only(since(cl["Alice"], am), "remtile", "addinv", "cancel:"),
			[]string{"remtile@113,115,7#1", "addinv:5:1852", "cancel:There is no way."})
		if pic.parentPlayer() != alice || calls != 0 || alice.walkTask != nil {
			t.Errorf("owner %v, MOVEITEM %d, %v task", pic.parentPlayer(), calls, alice.walkTask)
		}
	})
}

func TestFullTileAndDepotPreserveSource(t *testing.T) {
	s, _ := combatScenario(t, "tileLimit = 1\n", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 10_000)
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		dest := g.Map.TileAt(pos(110, 104, 7))
		locker := p.depot(1)
		if locker == nil || len(locker.Contents()) != 1 {
			t.Error("depot fixture missing its chest")
			return
		}
		locker.ext.depotLimit = 2
		for _, tc := range []struct {
			name  string
			to    cyl
			full  enums.ReturnValue
			items func() []*Item
		}{
			{"tile", cyl{t: dest}, enums.RET_TILEISFULL, dest.Items},
			{"depot", cyl{c: locker.Contents()[0]}, enums.RET_DEPOTISFULL, locker.Contents()[0].Contents},
		} {
			first, second := mustItem(t, g, 2376, 1), mustItem(t, g, 2376, 1)
			bag.internalAddThing(first)
			bag.internalAddThing(second)
			if rv, _ := g.internalMoveItem(&p.Creature, cyl{c: bag}, tc.to, first, indexWhereever, 1, 0); rv != enums.RET_NOERROR {
				t.Errorf("%s refused its last available slot: %v", tc.name, rv)
				return
			}
			if rv, _ := g.internalMoveItem(&p.Creature, cyl{c: bag}, tc.to, second, indexWhereever, 1, 0); rv != tc.full ||
				second.parentContainer() != bag || !slices.Equal(tc.items(), []*Item{first}) {
				t.Errorf("%s full: returned %v, source or destination changed", tc.name, rv)
			}
		}
	})
}

func TestRejectedTileItems(t *testing.T) {
	g, _ := newTestGame(t)
	good := find(t, g, "walkable ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && !it.BlockSolid
	})
	blocked := find(t, g, "blocking ground", func(it *items.ItemType) bool {
		return it.IsGroundTile() && it.BlockSolid
	})
	bedID := find(t, g, "bed", func(it *items.ItemType) bool { return it.IsBed() })
	house := &House{}
	tile := newTile(pos(100, 100, 7), true, house)
	floor := mustItem(t, g, good, 0)
	rejected := mustItem(t, g, blocked, 0)
	tile.InternalAddItem(floor)
	flags := tile.Flags()
	tile.InternalAddItem(rejected)
	if tile.Ground() != floor || rejected.tile != nil || tile.Flags() != flags || tile.ThingCount() != 1 {
		t.Error("duplicate ground changed the tile or gained a parent")
	}

	full := newTile(pos(101, 100, 7), true, house)
	full.items = make([]*Item, maxTileItems)
	full.thingCount = maxTileItems
	bed := mustItem(t, g, bedID, 0)
	flags = full.Flags()
	full.InternalAddItem(bed)
	if bed.tile != nil || len(house.beds) != 0 || full.Flags() != flags || full.ThingCount() != maxTileItems {
		t.Error("rejected bed changed the tile or house")
	}
	floor = mustItem(t, g, good, 0)
	full.InternalAddItem(floor)
	if full.Ground() != floor || floor.tile != full || full.ThingCount() != maxTileItems+1 {
		t.Error("full item list prevented insertion into the free ground slot")
	}
}
