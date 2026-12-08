// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestDurableGroundLogoutConservesCoins(t *testing.T) {
	sweepCrashes(t, func(t *testing.T, cut *crashAt) (db.DB, int64, func(coinRows) bool) {
		s, d, store := newGroundSaveStore(t, cut)
		s.must(func() {
			g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
			coin := mustItem(t, g, crystalCoin, 1)
			aliceBag := giveBackpackWithItems(t, g, alice, coin)
			bobBag := giveBackpackWithItems(t, g, bob)
			seedSavedPlayer(t, store, alice)
			road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
			coin = moveItemForDurableSave(t, g, cyl{c: aliceBag}, road, coin, indexWhereever, 1)
			moveItemForDurableSave(t, g, road, cyl{c: bobBag}, coin, indexWhereever, 1)
			loggedOut := g.removeCreature(&bob.Creature, false)
			if cut.fail == 0 && !cut.commit && !loggedOut {
				t.Error("Bob could not log out")
			}
		})
		return d, 10000, func(r coinRows) bool { return r.alice == 10000 || r.bob == 10000 }
	})
}

func TestDurableGroundPickupFromContainerUsesRoot(t *testing.T) {
	s, _, _ := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		coin := mustItem(t, g, crystalCoin, 1)
		bag := giveBackpackWithItems(t, g, alice, coin)
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		moveItemForDurableSave(t, g, cyl{p: alice}, road, bag, indexWhereever, 1)
		moveItemForDurableSave(t, g, cyl{c: bag}, cyl{c: giveBackpackWithItems(t, g, bob)}, coin, indexWhereever, 1)
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: alice.guid}, durableKey{id: bob.guid})
	})
}

func TestDurableGroundPickupAfterOriginSave(t *testing.T) {
	for _, mode := range []string{"logout", "global shallow", "player shallow"} {
		t.Run(mode, func(t *testing.T) {
			s, d, store := newGroundSaveStore(t, &crashAt{})
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				coin := mustItem(t, g, crystalCoin, 1)
				bag := giveBackpackWithItems(t, g, alice, coin)
				seedSavedPlayer(t, store, alice)
				road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
				coin = moveItemForDurableSave(t, g, cyl{c: bag}, road, coin, indexWhereever, 1)
				switch mode {
				case "logout":
					if !g.removeCreature(&alice.Creature, false) {
						t.Fatal("Alice could not log out")
					}
				case "global shallow":
					if err := g.saveWorldNow(true); err != nil {
						t.Fatal(err)
					}
				case "player shallow":
					if !alice.Save(true) {
						t.Fatal("Alice could not save")
					}
				}
				moveItemForDurableSave(t, g, road, cyl{c: giveBackpackWithItems(t, g, bob)}, coin, indexWhereever, 1)
				assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: bob.guid})
				if !bob.saveForLogout() {
					t.Fatal("Bob could not save")
				}
			})
			if rows := storedCoins(t, d); rows.alice != 0 || rows.bob != 10000 {
				t.Fatalf("stored coins: %+v", rows)
			}
		})
	}
}

func TestDurableGroundMergedStackKeepsBothOrigins(t *testing.T) {
	s, _ := moveScenario(t)
	s.store.add("Carol", s.record(3, pos(109, 105, 7)))
	if client := s.login("Carol", 30); client.accepted == 0 {
		t.Fatalf("Carol could not log in: %v", client.events())
	}
	newDurableSaveStore(s, newHouseStore(s.store))
	s.must(func() {
		g, alice, bob, carol := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		a, c := mustItem(t, g, goldCoin, 90), mustItem(t, g, goldCoin, 20)
		aBag, cBag := giveBackpackWithItems(t, g, alice, a), giveBackpackWithItems(t, g, carol, c)
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		stack := moveItemForDurableSave(t, g, cyl{c: aBag}, road, a, indexWhereever, 90)
		rest := moveItemForDurableSave(t, g, cyl{c: cBag}, road, c, g.indexOfThing(road, stack), 20)
		if stack.ItemCount() != 100 || rest.ItemCount() != 10 {
			t.Fatalf("ground stacks: %d and %d", stack.ItemCount(), rest.ItemCount())
		}
		if mark := g.saves.durable.ground[rest]; mark.n != 1 || mark.from[0].id != carol.guid {
			t.Fatalf("the unmerged remainder lost its origin: %+v", mark)
		}
		moveItemForDurableSave(t, g, road, cyl{c: giveBackpackWithItems(t, g, bob)}, stack, indexWhereever, 1)
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: alice.guid}, durableKey{id: bob.guid}, durableKey{id: carol.guid})
	})
}

func TestDurableGroundRelocateKeepsOrigin(t *testing.T) {
	s, _, _ := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		bag := giveBackpackWithItems(t, g, alice, mustItem(t, g, crystalCoin, 1))
		from, to := pos(109, 105, 7), pos(110, 105, 7)
		moveItemForDurableSave(t, g, cyl{p: alice}, cyl{t: g.Map.TileAt(from)}, bag, indexWhereever, 1)
		if !g.Relocate(from, to, false, false) || bag.tile != g.Map.TileAt(to) {
			t.Fatal("Relocate did not move the marked bag")
		}
		moveItemForDurableSave(t, g, cyl{t: bag.tile}, cyl{c: giveBackpackWithItems(t, g, bob)}, bag, indexWhereever, 1)
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: alice.guid}, durableKey{id: bob.guid})
	})
}

func TestDurableGroundHouseOriginJoinsLogout(t *testing.T) {
	s, d, _ := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		coin := placeItem(t, g, pos(111, 106, 7), crystalCoin)
		if !g.saveHouseItems() {
			t.Fatal("could not seed the house")
		}
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		coin = moveItemForDurableSave(t, g, cyl{t: coin.tile}, road, coin, indexWhereever, 1)
		moveItemForDurableSave(t, g, road, cyl{c: giveBackpackWithItems(t, g, bob)}, coin, indexWhereever, 1)
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: bob.guid}, durableKey{house: true, id: 1})
		if !g.removeCreature(&bob.Creature, false) {
			t.Fatal("Bob could not log out")
		}
	})
	if rows := storedCoins(t, d); rows.tile != 0 || rows.bob != 10000 {
		t.Fatalf("stored coins: %+v", rows)
	}
}

func TestDurableGroundFreezeSavesOrigin(t *testing.T) {
	s, d, store := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		coin := mustItem(t, g, crystalCoin, 1)
		bag := giveBackpackWithItems(t, g, alice, coin)
		seedSavedPlayer(t, store, alice)
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		coin = moveItemForDurableSave(t, g, cyl{c: bag}, road, coin, indexWhereever, 1)
		alice.SwitchSaving()
		bob.SwitchSaving()
		if !alice.frozen() || !bob.frozen() || len(g.saves.durable.debt) != 0 {
			t.Fatal("switching saving did not settle the ground debt and freeze both players")
		}
		bobBag := giveBackpackWithItems(t, g, bob)
		moveItemForDurableSave(t, g, road, cyl{c: bobBag}, coin, indexWhereever, 1)
		marked := placeItem(t, g, pos(111, 106, 7), crystalCoin)
		marked = moveItemForDurableSave(t, g, cyl{t: marked.tile}, road, marked, indexWhereever, 1)
		if g.saves.durable.ground[marked].n != 1 {
			t.Fatal("the second drop was not marked")
		}
		moveItemForDurableSave(t, g, road, cyl{c: bobBag}, marked, indexWhereever, 1)
		if len(g.saves.durable.ground) != 0 {
			t.Error("the frozen pickup left a ground mark")
		}
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: bob.guid})
	})
	if rows := storedCoins(t, d); rows.alice != 0 || rows.bob != 0 {
		t.Fatalf("stored coins: %+v", rows)
	}
}

func TestDurableGroundOverflowSettlesOnWorldSave(t *testing.T) {
	old := maxGroundMarks
	maxGroundMarks = 2
	t.Cleanup(func() { maxGroundMarks = old })
	s, _, _ := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		bag := giveBackpackWithItems(t, g, alice)
		var dropped *Item
		for _, x := range []uint16{109, 110, 112} {
			coin := mustItem(t, g, crystalCoin, 1)
			bag.internalAddThing(coin)
			dropped = moveItemForDurableSave(t, g, cyl{c: bag}, cyl{t: g.Map.TileAt(pos(x, 105, 7))}, coin, indexWhereever, 1)
		}
		d := &g.saves.durable
		if len(d.ground) != 2 || d.ground[dropped].n != 0 || d.overflow[durableKey{id: alice.guid}] == 0 {
			t.Fatal("the third drop did not use the overflow")
		}
		moveItemForDurableSave(t, g, cyl{t: dropped.tile}, cyl{c: giveBackpackWithItems(t, g, bob)}, dropped, indexWhereever, 1)
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: alice.guid}, durableKey{id: bob.guid})
		if err := g.saveWorldNow(true); err != nil {
			t.Fatal(err)
		}
		if len(d.ground)+len(d.debt)+len(d.overflow)+len(d.links.edges) != 0 {
			t.Fatal("committed save left ground dependencies")
		}
	})
}

func TestDurableOrphanSavedWithHouse(t *testing.T) {
	s, d, _ := newGroundOrphanScenario(t, &crashAt{}, (*Game).removeCreatureDeath, false)
	s.must(func() {
		if err := s.g.saveWorldNow(true); err != nil {
			t.Fatal(err)
		}
	})
	assertGroundOrphanPersisted(t, s, d, 10000, 0)
}

func TestDurableOrphanSavedWithOtherLogout(t *testing.T) {
	s, d, _ := newGroundOrphanScenario(t, &crashAt{}, (*Game).removeCreatureDeath, true)
	s.must(func() {
		if !s.g.removeCreature(&s.pl("Bob").Creature, false) {
			t.Fatal("Bob could not log out")
		}
	})
	assertGroundOrphanPersisted(t, s, d, 0, 10000)
}

func TestDurableOrphanRetainedOnRejectedLogin(t *testing.T) {
	s, d, _ := newGroundOrphanScenario(t, &crashAt{}, (*Game).rejectLogin, false)
	s.must(func() {
		if err := s.g.saveWorldNow(false); err != nil {
			t.Fatal(err)
		}
	})
	assertGroundOrphanPersisted(t, s, d, 10000, 0)
}

func TestDurableOrphanSettledBeforeRelogin(t *testing.T) {
	for _, fails := range []bool{false, true} {
		name := "commits"
		if fails {
			name = "rolls back"
		}
		t.Run(name, func(t *testing.T) {
			cut := &crashAt{}
			s, d, store := newGroundOrphanScenario(t, cut, (*Game).removeCreatureDeath, false)
			cut.dead = fails
			var preloads atomic.Int32
			enableTestAdmission(s, admissionTestStore{
				image: func(_ context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
					if preload {
						preloads.Add(1)
					}
					rec, ok := store.LoadPlayer(req.Name, false)
					return rec, ok, nil
				},
			}, 1, 1, nil)
			client := &orphanAdmissionClient{recClient: &recClient{name: "Alice"}, result: make(chan string, 1)}
			s.must(func() {
				id := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
				s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id}, client)
			})
			select {
			case text := <-client.result:
				if (fails && text != loginNotLoaded) || (!fails && text != "") {
					t.Fatalf("relogin response = %q", text)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("relogin did not finish")
			}
			s.must(func() {
				p := s.g.playerByGUID(1)
				_, orphan := s.g.saves.durable.orphans[1]
				if orphan != fails || (p != nil) == fails {
					t.Fatalf("after relogin: orphan=%t, online=%t", orphan, p != nil)
				}
				if p != nil {
					if bag := p.inventory[SLOT_BACKPACK]; bag == nil || len(bag.Contents()) != 0 {
						t.Fatal("relogin loaded the old inventory")
					}
				}
			})
			if !fails {
				if got := preloads.Load(); got != 2 {
					t.Errorf("preloads = %d, want a new one after the commit", got)
				}
				assertGroundOrphanPersisted(t, s, d, 10000, 0)
			}
		})
	}
}

func TestDurableUnlinkedDeathRollbackLeavesNoOrphan(t *testing.T) {
	s, _, _ := newGroundSaveStore(t, &crashAt{dead: true})
	s.must(func() {
		alice := s.pl("Alice")
		s.g.removeCreatureDeath(alice)
		if !alice.IsRemoved() || len(s.g.saves.durable.orphans) != 0 {
			t.Fatal("an unlinked player was retained after removal")
		}
	})
}

func TestDurableOrphanSavedOnShutdown(t *testing.T) {
	s, d, _ := newGroundOrphanScenario(t, &crashAt{}, (*Game).removeCreatureDeath, false)
	s.must(func() {
		if err := s.g.ShutdownPersistence(false); err != nil {
			t.Fatal(err)
		}
	})
	assertGroundOrphanPersisted(t, s, d, 10000, 0)
}

func TestDurableGroundOfflineMailSavesContainerOrigin(t *testing.T) {
	cut := &crashAt{}
	s, d, store := newGroundSaveStore(t, cut)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		if !g.removeCreature(&bob.Creature, false) {
			t.Fatal("could not log out the recipient")
		}
		parcel := mailItem(t, g, uint16(enums.ITEM_PARCEL), "Bob\nRhyves")
		parcel.internalAddThing(mustItem(t, g, crystalCoin, 1))
		bag := giveBackpackWithItems(t, g, alice, parcel)
		seedSavedPlayer(t, store, alice)
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		moveItemForDurableSave(t, g, cyl{p: alice}, road, bag, indexWhereever, 1)
		box := cyl{c: placeItem(t, g, pos(109, 105, 7), 2593)}
		*cut = crashAt{fail: 1}
		moveItemForDurableSave(t, g, cyl{c: bag}, box, parcel, indexWhereever, 1)
		if parcel.parentContainer() != bag || g.saves.durable.ground[bag].n != 1 {
			t.Fatal("rolled-back mail did not preserve the source and its mark")
		}
		if rows := storedCoins(t, d); rows.alice != 10000 || rows.depot != 0 {
			t.Fatalf("rolled-back mail: %+v", rows)
		}
		*cut = crashAt{}
		moveItemForDurableSave(t, g, cyl{c: bag}, box, parcel, indexWhereever, 1)
	})
	if rows := storedCoins(t, d); rows.alice != 0 || rows.depot != 10000 || rows.total() != 10000 {
		t.Fatalf("committed mail: %+v", rows)
	}
}

func TestDurableGroundScriptConsumptionSavesOriginWithActor(t *testing.T) {
	s, d, store := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		coins := mustItem(t, g, platinumCoin, 100)
		aliceBag := giveBackpackWithItems(t, g, alice, coins)
		giveBackpackWithItems(t, g, bob)
		seedSavedPlayer(t, store, alice)
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		coins = moveItemForDurableSave(t, g, cyl{c: aliceBag}, road, coins, indexWhereever, 100)
		coins.LinkScriptGroundMutation(bob.id)
		if g.TransformItem(coins, platinumCoin, 0) != nil || !coins.IsRemoved() {
			t.Fatal("transformation did not consume the stack")
		}
		if ret, _ := g.AddPlayerItem(bob, mustItem(t, g, crystalCoin, 1), false, SLOT_WHEREEVER); ret != enums.RET_NOERROR {
			t.Fatalf("add converted coin: %v", ret)
		}
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: alice.guid}, durableKey{id: bob.guid})
		if !g.removeCreature(&bob.Creature, false) {
			t.Fatal("could not log out the script actor")
		}
	})
	if rows := storedCoins(t, d); rows.alice != 0 || rows.bob != 10000 || rows.total() != 10000 {
		t.Fatalf("stored conversion: %+v", rows)
	}
}

func TestDurableGroundReplacementKeepsOrigin(t *testing.T) {
	s, _, _ := newGroundSaveStore(t, &crashAt{})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		item := mustItem(t, g, goldCoin, 1)
		bag := giveBackpackWithItems(t, g, alice, item)
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		item = moveItemForDurableSave(t, g, cyl{c: bag}, road, item, indexWhereever, 1)
		for _, id := range []uint16{s.ids.splash, goldCoin, s.ids.magicField, goldCoin} {
			next := g.transformItem(item, id, -1)
			if next == nil || next == item || g.saves.durable.ground[next].n != 1 || g.saves.durable.ground[item].n != 0 {
				t.Fatalf("ground mark did not follow replacement with item %d", id)
			}
			item = next
		}
		moveItemForDurableSave(t, g, road, cyl{c: giveBackpackWithItems(t, g, bob)}, item, indexWhereever, 1)
		assertLinkedDurableOwners(t, g, durableKey{id: bob.guid}, durableKey{id: alice.guid}, durableKey{id: bob.guid})
	})
}

func TestDurableOrphanOfflineMailUsesRetainedRecord(t *testing.T) {
	cut := &crashAt{}
	s, d, store := newGroundOrphanScenario(t, cut, (*Game).removeCreatureDeath, false)
	s.must(func() {
		g := s.g
		letter := mailItem(t, g, uint16(enums.ITEM_LETTER), "Alice\nRhyves")
		*cut = crashAt{fail: 1}
		if g.PlayerMail(nil, "Alice", 2, letter) || len(g.saves.durable.orphans) != 1 {
			t.Fatal("rolled-back mail replaced the orphan")
		}
		*cut = crashAt{}
		if !g.PlayerMail(nil, "Alice", 2, letter) {
			t.Fatal("could not deliver mail to the orphan")
		}
	})
	assertGroundOrphanPersisted(t, s, d, 10000, 0)
	stored, ok := store.LoadPlayer("Alice", false)
	if !ok || len(stored.Depots) != 1 || !slices.ContainsFunc(stored.Depots[0].Items, func(it persist.ItemRecord) bool {
		return it.ID == uint16(enums.ITEM_LETTER_STAMPED)
	}) {
		t.Fatal("the committed orphan has no delivered letter")
	}
}

func TestDurableOrphanOfflineRentRejectsStalePlayer(t *testing.T) {
	s, d, store := newGroundOrphanScenario(t, &crashAt{}, (*Game).removeCreatureDeath, false)
	s.must(func() {
		g := s.g
		before, ok := store.LoadPlayer("Alice", false)
		if !ok {
			t.Fatal("could not load the old stored image")
		}
		stale := g.loadMailReceiver("Alice", &before)
		defer g.releaseVirtual(stale)
		if g.saveOfflineRentPlayer(stale, 2, false) || len(g.saves.durable.orphans) != 1 {
			t.Fatal("an older snapshot was accepted for an orphan")
		}
		current, virtual := g.playerByNameEx("alice")
		if !virtual || current == nil {
			t.Fatal("could not load the retained snapshot by name")
		}
		defer g.releaseVirtual(current)
		current.setBalance(700)
		if !g.saveOfflineRentPlayer(current, 2, true) {
			t.Fatal("could not save rent with the retained snapshot")
		}
	})
	assertGroundOrphanPersisted(t, s, d, 10000, 0)
	stored, ok := store.LoadPlayer("Alice", false)
	if !ok || stored.Balance != 700 {
		t.Fatalf("stored balance = %d, want 700", stored.Balance)
	}
}
