// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func placeShopNPC(t *testing.T, g *Game, def *datapack.NpcType) *NPC {
	t.Helper()
	g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
	id, _ := g.CreateNPC(def.Key(), pos(109, 105, 7))
	if id == 0 {
		t.Error("NPC placement failed")
		return nil
	}
	npc := g.CreatureByID(id).npc
	if npc == nil {
		t.Error("NPC placement returned a non-NPC creature")
	}
	return npc
}

func TestNPCShopClosesBeforeNestedReload(t *testing.T) {
	s, players, _ := newNearbyPlayerScenario(t, 8)
	def := loadCommerceNPC(t)
	s.must(func() {
		g := s.g
		n := placeShopNPC(t, g, def)
		if n == nil {
			return
		}
		var order []*Player
		for _, fx := range slices.Backward(players) {
			p := s.pl(fx.name)
			order = append(order, p)
			if !g.OpenShop(n, p.id, nil, ShopRef{ID: int32(p.id)}, ShopRef{ID: -1}) {
				t.Errorf("shop open failed for %s", p.name)
				return
			}
		}
		var released, closed []uint32
		reset := false
		g.Scripts = npcLifecycleHooks{
			commerceHooks: commerceHooks{
				recScripts: s.scripts,
				close:      func(_ *NPC, buy, _ ShopRef) { released = append(released, uint32(buy.ID)) },
				end: func(_ *NPC, p *Player) {
					closed = append(closed, p.id)
					if p == order[0] {
						g.reloadNPCs()
					}
				},
			},
			reset: func() {
				reset = true
				if len(closed) != len(order) {
					t.Errorf("NPC VM reset with shops still open: %v", closed)
				}
			},
		}
		if !g.RemoveCreature(&n.Creature) || !reset {
			t.Error("NPC removal or nested reload failed")
		}
		var want []uint32
		for _, p := range order {
			want = append(want, p.id)
			if p.shop != nil {
				t.Errorf("shop for %s stayed open", p.name)
			}
		}
		if !slices.Equal(released, want) || !slices.Equal(closed, want) {
			t.Errorf("released %v, closed %v, opening order %v", released, closed, want)
		}
	})
}

type shopGoodsCaptureClient struct {
	*recClient
	packets []struct {
		money uint32
		goods []ShopGoods
	}
}

func (c *shopGoodsCaptureClient) SendGoods(money uint32, goods []ShopGoods) {
	c.packets = append(c.packets, struct {
		money uint32
		goods []ShopGoods
	}{money, goods})
}

func TestShopPurchasePublishesOnce(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		client := &shopGoodsCaptureClient{recClient: &recClient{}}
		p.client = client
		const swordID, goldID = 2376, 2148
		bag := mustItem(t, g, 1988, 1)
		if rv, ok := g.AddPlayerItem(p, bag, false, SLOT_BACKPACK); rv != enums.RET_NOERROR || !ok {
			t.Errorf("fixture backpack: %v, %t", rv, ok)
			return
		}
		npc := &NPC{states: make(map[uint32]*npcInteraction)}
		npc.tile = g.Map.TileAt(pos(111, 105, 7))
		offers := []ShopOffer{
			{ItemID: swordID, BuyPrice: 1, SellPrice: 1}, {ItemID: goldID, SellPrice: 1},
		}
		if !g.OpenShop(npc, p.id, offers, ShopRef{}, ShopRef{}) {
			t.Error("store window opening")
			return
		}
		g.Scripts = shopEquipHooks{s.scripts, func(p *Player, _ uint32, _, amount uint8, _, _ bool) {
			for range amount {
				if rv, ok := g.AddContainerItem(bag, mustItem(t, g, swordID, 1)); rv != enums.RET_NOERROR || !ok {
					t.Errorf("purchase of swords: %v, %t", rv, ok)
					return
				}
			}
			if rv, ok := g.AddContainerItem(bag, mustItem(t, g, goldID, 17)); rv != enums.RET_NOERROR || !ok {
				t.Errorf("Currency insertion: %v, %t", rv, ok)
			}
		}}
		g.PlayerPurchaseItem(p.id, g.Items.Get(swordID).ClientID, 0, 10, false, false)
		if got := len(client.packets); got != 2 {
			t.Errorf("opening and buying should send two packets, sent %d", got)
			return
		}
		initial, final := client.packets[0], client.packets[1]
		if initial.money != 0 || !slices.Equal(initial.goods, []ShopGoods{{goldID, 0}, {swordID, 0}}) {
			t.Errorf("initial packet changed: %+v", initial)
		}
		if final.money != 17 || !slices.Equal(final.goods, []ShopGoods{{goldID, 17}, {swordID, 10}}) {
			t.Errorf("final packet with wrong balance or stock: %+v", final)
		}
	})
}

func TestShopNotificationsFollowInventory(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		const sword = 2376
		alice.shop = &shopWindow{offers: []ShopOffer{{ItemID: sword}}}
		bob.shop = &shopWindow{offers: []ShopOffer{{ItemID: sword}}}
		tile := g.Map.TileAt(pos(111, 105, 7))
		bag := mustItem(t, g, 1988, 1)
		if !g.addThing(nil, cyl{p: alice}, int32(SLOT_BACKPACK), bag) {
			t.Error("player without test backpack")
			return
		}
		it := mustItem(t, g, sword, 1)
		a, b := clients["Alice"], clients["Bob"]
		check := func(label string, wantAlice []string, operation func()) {
			am, bm := len(a.events()), len(b.events())
			operation()
			wantEvents(t, label+" Alice", only(since(a, am), "SendGoods"), wantAlice)
			wantEvents(t, label+" Bob", only(since(b, bm), "SendGoods"), nil)
		}
		check("addition on the ground", nil, func() {
			var remainder uint32
			var stack *Item
			if rv := g.internalAddItem(cyl{t: tile}, it, indexWhereever, 0, &remainder, &stack); rv != enums.RET_NOERROR || it.tile != tile {
				t.Errorf("addition on the floor: %v", rv)
			}
		})
		check("pick up item", []string{"SendGoods"}, func() {
			if rv, _ := g.internalMoveItem(nil, cyl{t: tile}, cyl{c: bag}, it, indexWhereever, 1, 0); rv != enums.RET_NOERROR {
				t.Errorf("pick up item: %v", rv)
			}
		})
		check("drop item", []string{"SendGoods"}, func() {
			if rv, _ := g.internalMoveItem(nil, cyl{c: bag}, cyl{t: tile}, it, indexWhereever, 1, 0); rv != enums.RET_NOERROR {
				t.Errorf("drop item: %v", rv)
			}
		})
		check("removal on the ground", nil, func() {
			if rv := g.internalRemoveItem(it, -1); rv != enums.RET_NOERROR {
				t.Errorf("floor removal: %v", rv)
			}
		})
	})
}

func TestCloseShopWithoutOwner(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Scripts = commerceHooks{
			recScripts: s.scripts,
			close:      func(*NPC, ShopRef, ShopRef) { t.Error("ownerless window released refs") },
			end:        func(*NPC, *Player) { t.Error("ownerless window shot EndTrade") },
		}
		p.shop = &shopWindow{
			offers: []ShopOffer{{ItemID: 2376, BuyPrice: 10}},
			buy:    ShopRef{Generation: 1, ID: 1},
			sell:   ShopRef{Generation: 1, ID: 2},
		}
		client := clients["Alice"]
		mark := len(client.events())
		g.PlayerCloseShop(p.id)
		if p.shop != nil || p.shopClosing {
			t.Error("the ownerless window must be discarded and the slot released")
		}
		if got := only(since(client, mark), "SendCloseShop"); len(got) != 0 {
			t.Error("ownerless window sent 0x7C")
		}
	})
}

func TestNPCShopCloseOrder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reopen bool
		remove bool
	}{
		{name: "reload"},
		{name: "removal", remove: true},
		{name: "reopening", reopen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			def := loadCommerceNPC(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				if alice.id >= bob.id {
					t.Error("ID's Alice must be smaller than Bob's")
					return
				}
				g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
				id, _ := g.CreateNPC(def.Key(), pos(109, 105, 7))
				if id == 0 {
					t.Error("creation of NPC")
					return
				}
				npc := g.CreatureByID(id).npc
				type event struct {
					name string
					pid  uint32
				}
				var events []event
				g.Scripts = npcLifecycleHooks{
					commerceHooks: commerceHooks{
						recScripts: s.scripts,
						close:      func(_ *NPC, buy, _ ShopRef) { events = append(events, event{"unref", uint32(buy.ID)}) },
						end:        func(_ *NPC, p *Player) { events = append(events, event{"end trade", p.id}) },
					},
					reset:   func() { events = append(events, event{"reset VM", 0}) },
					discard: func(*NPC) { events = append(events, event{"descarte", 0}) },
				}
				open := func(p *Player) bool {
					return g.OpenShop(npc, p.id, nil, ShopRef{Generation: 1, ID: int32(p.id)}, ShopRef{ID: -1})
				}
				if tc.reopen {
					if !open(alice) || !open(bob) || !g.CloseShop(npc, alice.id) || !open(alice) {
						t.Error("shop open, close, and reopen")
						return
					}
					if want := []event{{"unref", alice.id}, {"end trade", alice.id}}; !slices.Equal(events, want) {
						t.Errorf("Individual closing callbacks: %v, Expected %v", events, want)
					}
					events = nil
				} else if !open(bob) || !open(alice) {
					t.Error("opening of stores in reverse order to IDs")
					return
				}

				want := []event{{"unref", bob.id}, {"end trade", bob.id}, {"unref", alice.id}, {"end trade", alice.id}}
				if tc.remove {
					if !g.RemoveCreature(&npc.Creature) {
						t.Error("NPC removal")
					}
					want = append(want, event{"descarte", 0})
				} else {
					g.reloadNPCs()
					want = append(want, event{"reset VM", 0})
				}
				if !slices.Equal(events, want) {
					t.Errorf("callback order: %v, expected %v", events, want)
				}
				if alice.shop != nil || bob.shop != nil {
					t.Error("store window still open")
				}
			})
		})
	}
}

func TestNPCRemovalClosesShopBeforeDiscard(t *testing.T) {
	s, clients := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		client := clients["Alice"]
		generation := uint64(1)
		bindings := make(map[*NPC]uint64)
		var a, b *NPC
		var discarded []*NPC
		checkShopCallback := func(n *NPC) {
			if n.IsRemoved() || g.CreatureByID(n.id) != &n.Creature || n.tile.indexOfCreature(&n.Creature) < 0 ||
				bindings[n] != generation {
				t.Error("close without NPC on the map or without active generation")
			}
		}
		g.Scripts = npcRemovalHooks{
			npcLifecycleHooks: npcLifecycleHooks{
				commerceHooks: commerceHooks{
					recScripts: s.scripts,
					load: func(n *NPC) bool {
						bindings[n] = generation
						return true
					},
					close: func(n *NPC, buy, sell ShopRef) {
						checkShopCallback(n)
						if buy.Generation != generation || sell.Generation != generation || buy.ID != 1 || sell.ID != 2 {
							t.Errorf("buy/sell refs: %v, %v", buy, sell)
						}
						client.rec("refs")
					},
					end: func(n *NPC, _ *Player) {
						checkShopCallback(n)
						client.rec("end-trade")
					},
				},
				discard: func(n *NPC) {
					if !n.IsRemoved() || g.CreatureByID(n.id) != nil || bindings[n] != generation {
						t.Error("discard before removal or repeated")
					}
					discarded = append(discarded, n)
					delete(bindings, n)
					client.rec("discard")
				},
				reset: func() {
					if alice.shop != nil || bob.shop != nil {
						t.Error("VM reset with open window")
					}
					clear(bindings)
					generation++
				},
			},
			disappear: func(n *NPC, c *Creature) {
				if n == a && c == &a.Creature {
					t.Error("Callback from the disappearance of NPC itself")
				}
			},
			response: func(n *NPC, p *Player, ctx NPCActionContext) {
				checkShopCallback(n)
				if n != a || p != alice || ctx.Code != "close" || alice.shop != nil {
					t.Error("Close response with incorrect status")
				}
				client.rec("response")
			},
			say: func(n *NPC) {
				if n != b || bindings[n] != generation {
					t.Error("conversation has reached the wrong instance or generation")
				}
				client.rec("say:%d", bindings[n])
			},
		}
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		idA, _ := g.CreateNPC(def.Key(), pos(109, 105, 7))
		idB, _ := g.CreateNPC(def.Key(), pos(109, 106, 7))
		if idA == 0 || idB == 0 {
			t.Error("creation of NPCs")
			return
		}
		a, b = g.CreatureByID(idA).npc, g.CreatureByID(idB).npc
		a.responses = []datapack.NpcResponse{{
			Event: true, Inputs: []string{"onplayershopclose"}, Focus: -1, Topic: -1, StorageID: -1,
			Function: true, Output: "close",
		}}
		a.waiting = []uint32{alice.id}
		buy, sell := ShopRef{Generation: 1, ID: 1}, ShopRef{Generation: 1, ID: 2}
		if !g.OpenShop(a, alice.id, nil, buy, sell) || !g.OpenShop(b, bob.id, nil, buy, sell) {
			t.Error("the shops opened")
			return
		}

		s.scripts.onMove = func(_ *Creature, c *Creature, _, to *Tile, _ bool) uint32 {
			if c == &a.Creature && to == nil {
				client.rec("move-event")
			}
			return 1
		}
		mark := len(client.events())
		if !g.RemoveCreature(&a.Creature) || g.RemoveCreature(&a.Creature) {
			t.Error("removal should occur exactly once")
		}
		g.PlayerCloseShop(alice.id)
		events := only(since(client, mark), "refs", "response", "end-trade", "SendCloseShop", "remove:", "move-event", "discard")
		if len(events) != 7 || !slices.Equal(events[:4], []string{"refs", "response", "end-trade", "SendCloseShop"}) ||
			len(only(events[4:5], "remove:")) != 1 || !slices.Equal(events[5:], []string{"move-event", "discard"}) {
			t.Errorf("closing order, disappearance and disposal: %v", events)
		}
		if len(bindings) != 1 || bindings[b] != 1 || !slices.Equal(discarded, []*NPC{a}) ||
			len(a.states)+len(a.responses)+len(a.stateOrder)+len(a.waiting) != 0 {
			t.Error("disposal should release only the deleted instance data")
		}
		if alice.shop != nil || bob.shop == nil || bob.shop.npc != b {
			t.Error("closing must keep the store of the other instance")
		}

		mark = len(client.events())
		g.PlayerSay(alice.id, 0, enums.SPEAK_SAY, "", "hello")
		g.reloadNPCs()
		g.PlayerSay(alice.id, 0, enums.SPEAK_SAY, "", "hello")
		wantEvents(t, "handler before and after reload", only(since(client, mark), "say:1", "say:2"), []string{"say:1", "say:2"})
		if bob.shop != nil || bindings[b] != 2 || len(discarded) != 1 {
			t.Error("reload left a shop or changed the per-instance discard")
		}
	})
}

func TestNPCRemovalRejectsShopReopen(t *testing.T) {
	s, clients := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		if alice.id >= bob.id {
			t.Error("Alice should be visited before Bob closes")
			return
		}
		aliceClient, bobClient := clients["Alice"], clients["Bob"]
		var a, b *NPC
		var aliceMark int
		var attempted, reopenedA, openedB bool
		g.Scripts = commerceHooks{
			recScripts: s.scripts,
			end: func(n *NPC, p *Player) {
				if n != a || p != bob {
					return
				}
				attempted = true
				if a.tile == nil || a.IsRemoved() || alice.shop != nil ||
					len(only(since(aliceClient, aliceMark), "SendCloseShop")) != 1 {
					t.Error("Bob callback must run with A on the map and after closing Alice store")
				}
				reopenedA = g.OpenShop(a, alice.id, nil, ShopRef{}, ShopRef{})
				if !reopenedA {
					openedB = g.OpenShop(b, alice.id, nil, ShopRef{}, ShopRef{})
				}
			},
		}
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		idA, _ := g.CreateNPC(def.Key(), pos(109, 105, 7))
		idB, _ := g.CreateNPC(def.Key(), pos(109, 106, 7))
		if idA == 0 || idB == 0 {
			t.Error("creation of NPCs")
			return
		}
		a, b = g.CreatureByID(idA).npc, g.CreatureByID(idB).npc
		if !g.OpenShop(a, alice.id, nil, ShopRef{}, ShopRef{}) ||
			!g.OpenShop(a, bob.id, nil, ShopRef{}, ShopRef{}) {
			t.Error("initial open of both of A's shops")
			return
		}
		aliceMark, bobMark := len(aliceClient.events()), len(bobClient.events())
		if !g.RemoveCreature(&a.Creature) {
			t.Error("removal of A")
		}
		if !attempted || reopenedA || !openedB {
			t.Errorf("Callback run=%t, reopened A=%t, opened B=%t", attempted, reopenedA, openedB)
		}
		if len(only(since(aliceClient, aliceMark), "SendCloseShop")) != 1 ||
			len(only(since(bobClient, bobMark), "SendCloseShop")) != 1 {
			t.Error("each player must receive a store close of A")
		}
		if alice.shop == nil || alice.shop.npc != b || bob.shop != nil || b.IsRemoved() {
			t.Error("only the store open in B must remain")
		}
	})
}

func TestShopReentrantReplacementAndReload(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	s.store.add("Beto", s.record(2, position.New(105, 106, 7)))
	s.login("Alice", 10)
	s.login("Beto", 20)
	s.do(func() {
		g, p, q := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		idA, _ := g.CreateNPC(def.Key(), position.New(106, 105, 7))
		idB, _ := g.CreateNPC(def.Key(), position.New(107, 105, 7))
		if idA == 0 || idB == 0 {
			t.Error("NPC creation")
			return
		}
		a, b := g.CreatureByID(idA).npc, g.CreatureByID(idB).npc
		refA, refB := ShopRef{Generation: 1, ID: 1}, ShopRef{Generation: 1, ID: 2}
		attempt := ShopRef{Generation: 1, ID: 3}
		absent := ShopRef{ID: -1}
		var released []ShopRef
		var ended []*NPC
		resets := 0
		g.Scripts = npcLifecycleHooks{
			commerceHooks: commerceHooks{
				recScripts: s.scripts,
				close:      func(_ *NPC, buy, _ ShopRef) { released = append(released, buy) },
				end: func(n *NPC, _ *Player) {
					ended = append(ended, n)
					if g.OpenShop(a, p.id, nil, attempt, absent) {
						t.Error("callback obtained window for the closing player")
					}
					if n == b && g.OpenShop(a, q.id, nil, attempt, absent) {
						t.Error("callback reopened on an NPC already visited during the reload")
					}
				},
			},
			reset: func() {
				resets++
				if p.shop != nil || q.shop != nil || !slices.Equal(released, []ShopRef{refA, refB}) {
					t.Errorf("VM reset with pending possession or refs: %v", released)
				}
			},
		}
		if !g.OpenShop(a, p.id, nil, refA, absent) || !g.OpenShop(b, p.id, nil, refB, absent) || p.shop.npc != b {
			t.Error("shopkeeper exchange did not publish the new owner")
		}
		if !slices.Equal(released, []ShopRef{refA}) {
			t.Errorf("refs released in exchange: %v", released)
		}
		g.reloadNPCs()
		if resets != 1 || p.shop != nil || q.shop != nil || !slices.Equal(ended, []*NPC{a, b}) {
			t.Error("reload left window or callback duplicate")
		}
		if !g.OpenShop(a, p.id, nil, ShopRef{Generation: 2, ID: 1}, absent) {
			t.Error("reload did not allow the next generation to open")
		}
	})
}

func TestShopSignedSubtypeAndListLength(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Alice", 1, 0, 0)
	const bucket, splash = 2005, 2016
	offers := []ShopOffer{{ItemID: bucket, SubType: 258, SellPrice: 1}}
	offers = append(offers, ShopOffer{SellPrice: -1}, ShopOffer{SellPrice: -1}, ShopOffer{SellPrice: -1})
	if got := p.shopGoods(offers); !slices.Equal(got, []ShopGoods{{bucket, 0}}) {
		t.Errorf("4 offers, subtype 258 no stock: %v", got)
	}
	if got := p.shopGoods(append(offers, ShopOffer{SellPrice: -1})); len(got) != 0 {
		t.Errorf("5 offers without copies: %v", got)
	}
	g.addThing(nil, cyl{p: p}, int32(SLOT_LEFT), mustItem(t, g, bucket, 2))
	if got := p.shopGoods(offers); !slices.Equal(got, []ShopGoods{{bucket, 1}}) {
		t.Errorf("4 offers, subtype 258 must count the bucket of subtype 2: %v", got)
	}
	offers[0].SubType = 255
	if got := p.shopGoods(offers); !slices.Equal(got, []ShopGoods{{bucket, 1}}) {
		t.Errorf("i8(-1) usa total agregado: %v", got)
	}
	offers[1] = ShopOffer{ItemID: splash, SubType: 254, SellPrice: 1}
	if got := p.shopGoods(offers); !slices.Equal(got, []ShopGoods{{bucket, 1}, {splash, 0}}) {
		t.Errorf("Subtype i 8 splash (-2) no stock: %v", got)
	}
}

func TestShopReplacementReleasesOnlyOldRefs(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	s.login("Alice", 10)
	s.do(func() {
		g, p := s.g, s.g.PlayerByName("Alice")
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		idA, _ := g.CreateNPC("A", position.New(106, 105, 7))
		idB, _ := g.CreateNPC("B", position.New(107, 105, 7))
		if idA == 0 || idB == 0 {
			t.Error("NPC creation")
			return
		}
		a, b := g.CreatureByID(idA).npc, g.CreatureByID(idB).npc
		refA, refB, absent := ShopRef{Generation: 1, ID: 8}, ShopRef{Generation: 1, ID: 9}, ShopRef{ID: -1}
		var released, bought []ShopRef
		g.Scripts = commerceHooks{
			recScripts: s.scripts,
			close:      func(_ *NPC, buy, _ ShopRef) { released = append(released, buy) },
			end: func(n *NPC, _ *Player) {
				if len(released) == 0 || (n == a && released[0] != refA) {
					t.Error("EndTrade before unref")
				}
			},
			buy: func(n *NPC, ref ShopRef, id uint32, sub, amount uint8) {
				bought = append(bought, ref)
				if n != b || id != 2005 || sub != uint8(enums.FLUID_BEER) || amount != 1 {
					t.Errorf("callback: %d, %d, %d", id, sub, amount)
				}
			},
		}
		offer := []ShopOffer{{ItemID: 2005, SubType: int32(enums.FLUID_BEER), BuyPrice: 1, SellPrice: -1}}
		if !g.OpenShop(a, p.id, offer, refA, absent) || g.OpenShop(nil, p.id, offer, refB, absent) || !g.CloseShop(b, p.id) || p.shop.npc != a {
			t.Error("invalid opening or different shopkeeper changed window")
		}
		if !g.OpenShop(b, p.id, offer, refB, absent) || !slices.Equal(released, []ShopRef{refA}) {
			t.Errorf("old window unref: %v", released)
		}
		g.PlayerPurchaseItem(p.id, 2873, 3, 0, false, false)
		if !slices.Equal(bought, []ShopRef{refB}) {
			t.Errorf("shop callback: %v", bought)
		}
		g.PlayerCloseShop(p.id)
		g.PlayerCloseShop(p.id)
		if !slices.Equal(released, []ShopRef{refA, refB}) || p.shop != nil {
			t.Errorf("unref after closing twice: %v", released)
		}
	})
}

func TestShopGoodsOwnerNotifications(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		const swordID = 2376
		for _, p := range []*Player{alice, bob} {
			p.shop = &shopWindow{offers: []ShopOffer{{ItemID: swordID}}}
			bag := mustItem(t, g, 1988, 1)
			if !g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), bag) {
				t.Errorf("did not equip %s's backpack", p.Name())
				return
			}
		}
		first := alice.inventory[SLOT_BACKPACK]
		second := mustItem(t, g, 1987, 1)
		first.internalAddThing(second)
		other := bob.inventory[SLOT_BACKPACK]
		sword := mustItem(t, g, swordID, 1)
		first.internalAddThing(sword)

		a, b := clients["Alice"], clients["Bob"]
		move := func(label string, from, to cyl, index int32, wantAlice, wantBob []string) {
			t.Helper()
			am, bm := len(a.events()), len(b.events())
			rv, moved := g.internalMoveItem(nil, from, to, sword, index, 1, 0)
			if rv != enums.RET_NOERROR || moved != sword {
				t.Errorf("%s: move = %v, %p", label, rv, moved)
				return
			}
			wantEvents(t, label+" Alice", only(since(a, am), "stats", "SendGoods"), wantAlice)
			wantEvents(t, label+" Bob", only(since(b, bm), "stats", "SendGoods"), wantBob)
		}
		// The 0x7B packet between two 0xA0 packets identifies which step notified the shop.
		sameOwner := []string{"stats", "SendGoods", "stats"}
		move("between bags", cyl{c: first}, cyl{c: second}, indexWhereever, sameOwner, nil)
		move("to an inventory slot", cyl{c: second}, cyl{p: alice}, int32(SLOT_RIGHT), sameOwner, nil)
		move("to another owner", cyl{p: alice}, cyl{c: other}, indexWhereever,
			[]string{"stats", "SendGoods"}, []string{"stats", "SendGoods"})

		mark := len(b.events())
		if rv := g.internalRemoveItem(sword, -1); rv != enums.RET_NOERROR {
			t.Errorf("Untargeted removal: %v", rv)
			return
		}
		wantEvents(t, "removal without a destination", only(since(b, mark), "stats", "SendGoods"), []string{"stats", "SendGoods"})

		// A new bag can trigger 0x7B through items inside it that are on offer.
		bag := mustItem(t, g, 1987, 1)
		bag.internalAddThing(mustItem(t, g, swordID, 1))
		bag.internalAddThing(mustItem(t, g, 2148, 1))
		mark = len(b.events())
		if rv, added := g.AddContainerItem(other, bag); rv != enums.RET_NOERROR || !added {
			t.Errorf("bag insertion: %v, %v", rv, added)
			return
		}
		wantEvents(t, "children without their own notification", only(since(b, mark), "stats", "SendGoods"), []string{"stats"})

		mark = len(b.events())
		if rv, added := g.AddContainerItem(other, mustItem(t, g, 2148, 1)); rv != enums.RET_NOERROR || !added {
			t.Errorf("Currency insertion: %v, %v", rv, added)
			return
		}
		wantEvents(t, "addition without an origin", only(since(b, mark), "stats", "SendGoods"), []string{"stats", "SendGoods"})
	})
}

func TestShopGoodsNearbyNotifications(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g := s.g
		observer, other := clients["Bob"], clients["Alice"]
		s.pl("Bob").shop = &shopWindow{offers: []ShopOffer{{ItemID: 2376}}}
		at := pos(113, 106, 7)
		tile := g.Map.TileAt(at)
		bag := placeItem(t, g, at, 1987)
		for tile.ThingCount() < 8 {
			placeItem(t, g, at, s.ids.plain)
		}
		s.scripts.onItemMove = func(_ *Creature, _ *Item, _ *Tile, add bool) uint32 {
			observer.rec("onItemMove:%t", add)
			return 1
		}
		var remainder uint32
		var stack *Item
		check := func(label string, mark int, want ...string) {
			t.Helper()
			wantEvents(t, label, only(since(observer, mark), "updtile", "SendGoods", "onItemMove:"), want)
		}
		for _, tc := range []struct {
			remaining uint32
			want      []string
		}{
			{8, []string{"onItemMove:false"}},
			{9, []string{fmt.Sprintf("updtile@%d,%d,%d", at.X, at.Y, at.Z), "onItemMove:false"}},
		} {
			for tile.ThingCount() < tc.remaining {
				placeItem(t, g, at, s.ids.plain)
			}
			it := mustItem(t, g, 2376, 1)
			mark := len(observer.events())
			if rv, added := g.AddContainerItem(bag, it); rv != enums.RET_NOERROR || !added {
				t.Errorf("Addition to bag on the floor: %v, %v", rv, added)
				return
			}
			check("addition to the bag on the ground", mark)
			mark = len(observer.events())
			if rv := g.internalRemoveItem(it, -1); rv != enums.RET_NOERROR {
				t.Errorf("Bag removal on the floor: %v", rv)
				return
			}
			check("removal of the bag on the ground", mark, tc.want...)
		}
		it := mustItem(t, g, 2376, 1)
		mark, control := len(observer.events()), len(other.events())
		if rv := g.internalAddItem(cyl{t: tile}, it, indexWhereever, 0, &remainder, &stack); rv != enums.RET_NOERROR || it.tile != tile {
			t.Errorf("addition to the floor: %v", rv)
			return
		}
		check("addition to the ground", mark, "onItemMove:true")
		mark = len(observer.events())
		if rv := g.internalRemoveItem(it, -1); rv != enums.RET_NOERROR {
			t.Errorf("floor removal: %v", rv)
			return
		}
		check("removal from the ground", mark, fmt.Sprintf("updtile@%d,%d,%d", at.X, at.Y, at.Z), "onItemMove:false")
		wantEvents(t, "spectator without a shop", only(since(other, control), "SendGoods"), nil)
	})
}

func TestShopGoodsEquippedDepotNotifications(t *testing.T) {
	s, clients := moveScenario(t)
	xml := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(xml, []byte(`<items>
		<item id="1987"><attribute key="type" value="depot"/><attribute key="containersize" value="8"/></item>
		<item id="1988"><attribute key="slottype" value="backpack"/><attribute key="containersize" value="20"/></item>
		<item id="2589"><attribute key="type" value="depot"/><attribute key="containersize" value="8"/></item>
	</items>`), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, _, err := items.Load(filepath.Join(refData, "items.otb"), xml, items.Options{
		SkipItemsVersion: true, RandomizationPath: filepath.Join(refData, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.Items = catalog
		const offeredID = 2376
		alice.shop = &shopWindow{offers: []ShopOffer{{ItemID: offeredID}}}
		bob.shop = &shopWindow{offers: []ShopOffer{{ItemID: offeredID}}}
		source := mustItem(t, g, 1987, 1)
		bag := mustItem(t, g, 1988, 1)
		if rv, ok := g.AddPlayerItem(alice, source, false, SLOT_RIGHT); rv != enums.RET_NOERROR || !ok {
			t.Fatalf("equip depot from XML: %v, %t", rv, ok)
		}
		if rv, ok := g.AddPlayerItem(alice, bag, false, SLOT_BACKPACK); rv != enums.RET_NOERROR || !ok {
			t.Fatalf("equipment backpack: %v, %t", rv, ok)
		}
		g.PlayerUseItem(alice.id, slotPos(SLOT_RIGHT), 0, 0, uint16(source.Type().ClientID), false)
		locker := alice.openContainers[0]
		if locker == nil || locker == source || !locker.IsDepot() || locker.parentPlayer() != alice {
			t.Fatalf("Personal locker did not open with Dad Player: %v", locker)
		}

		a, b := clients["Alice"], clients["Bob"]
		check := func(label string, operation func(), wantAlice, wantBob []string) {
			t.Helper()
			am, bm := len(a.events()), len(b.events())
			operation()
			wantEvents(t, label+" Alice", only(since(a, am), "stats", "SendGoods"), wantAlice)
			wantEvents(t, label+" Bob", only(since(b, bm), "stats", "SendGoods"), wantBob)
		}
		insert := func(dest, it *Item) {
			t.Helper()
			if rv, ok := g.AddContainerItem(dest, it); rv != enums.RET_NOERROR || !ok {
				t.Fatalf("insertion: %v, %t", rv, ok)
			}
		}
		remove := func(it *Item) {
			t.Helper()
			if rv := g.internalRemoveItem(it, -1); rv != enums.RET_NOERROR {
				t.Fatalf("removal: %v", rv)
			}
		}
		offered := mustItem(t, g, offeredID, 1)
		goods := []string{"SendGoods"}
		check("addition to the personal locker", func() { insert(locker, offered) }, goods, nil)
		check("removal from the personal locker", func() { remove(offered) }, goods, nil)
		unoffered := mustItem(t, g, 1988, 1)
		unoffered.internalAddThing(mustItem(t, g, offeredID, 1))
		check("addition of a container outside the offer", func() { insert(locker, unoffered) }, nil, nil)
		check("removal of a container outside the offer", func() { remove(unoffered) }, nil, nil)

		offered = mustItem(t, g, offeredID, 1)
		check("addition to the shared backpack", func() { insert(bag, offered) }, []string{"stats", "SendGoods"}, nil)
		check("move from backpack to depot with the same owner", func() {
			rv, moved := g.internalMoveItem(nil, cyl{c: bag}, cyl{c: locker}, offered, indexWhereever, 1, 0)
			if rv != enums.RET_NOERROR || moved != offered || offered.parentContainer() != locker {
				t.Fatalf("movement to the locker: %v, %p", rv, moved)
			}
		}, []string{"stats", "SendGoods", "SendGoods"}, nil)

		tileLocker := placeItem(t, g, pos(113, 106, 7), 2589)
		offered = mustItem(t, g, offeredID, 1)
		check("addition of the locker on the tile", func() { insert(tileLocker, offered) }, nil, nil)
		check("removal of the locker on the tile", func() { remove(offered) }, nil, nil)
	})
}

func TestNPCShopWithoutOwner(t *testing.T) {
	for _, tc := range []struct {
		name string
		buy  bool
	}{
		{name: "buy", buy: true},
		{name: "sell"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				window := &shopWindow{offers: []ShopOffer{{ItemID: 2005, BuyPrice: 1, SellPrice: 1}}}
				p.shop = window
				client := clients["Alice"]
				mark := len(client.events())

				if tc.buy {
					g.PlayerPurchaseItem(p.id, 2873, 3, 1, false, false)
				} else {
					g.PlayerSellItem(p.id, 2873, 3, 1, false)
				}

				if p.shop != window || p.HasCondition(conditionExhaust, exhaustNPC) {
					t.Error("request without shopkeeper changed the window or applied exhaustion")
				}
				if got := since(client, mark); len(got) != 0 {
					t.Errorf("request without shopkeeper sent %v", got)
				}
			})
		})
	}
}

func TestNPCShopOffer(t *testing.T) {
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		at := pos(111, 105, 7)
		npcID, ok := g.CreateNPC("Mercador", at)
		if !ok || npcID == 0 {
			t.Fatal("creation of NPC")
		}
		npc := g.CreatureByID(npcID).npc
		buy, sell := ShopRef{ID: 1}, ShopRef{ID: 2}
		var traded []ShopRef
		g.Scripts = commerceHooks{
			recScripts: s.scripts,
			buy: func(_ *NPC, ref ShopRef, id uint32, sub, amount uint8) {
				traded = append(traded, ref)
				if id != 2005 || sub != uint8(enums.FLUID_BEER) || amount != 1 {
					t.Errorf("unexpected transaction: item=%d subtype=%d quantity=%d", id, sub, amount)
				}
			},
		}
		clockAt(g, 10000)
		offers := []ShopOffer{
			{ItemID: 2005, SubType: 1, BuyPrice: -1, SellPrice: -1},
			{ItemID: 2005, SubType: 2, BuyPrice: 0, SellPrice: 0},
			{ItemID: 2005, SubType: int32(enums.FLUID_BEER), BuyPrice: 0, SellPrice: 0},
		}
		if !g.OpenShop(npc, p.id, offers, buy, sell) {
			t.Fatal("the shop opened")
		}

		g.PlayerPurchaseItem(p.id, 2873, uint8(enums.CLIENTFLUID_PURPLE), 1, false, false)
		if len(traded) != 0 {
			t.Fatalf("purchase of non-supply fluid: %v", traded)
		}
		g.PlayerPurchaseItem(p.id, 2873, 3, 0, false, false)
		clockAt(g, 11000)
		g.PlayerSellItem(p.id, 2873, 3, 1, false)
		clockAt(g, 12000)
		g.PlayerPurchaseItem(p.id, bagSpr, 0, 1, false, false)
		if !slices.Equal(traded, []ShopRef{buy, sell}) {
			t.Errorf("Callbacks=%v, expected buy and sell only the bucket", traded)
		}
	})
}

func TestShopItemTotals(t *testing.T) {
	const chargedItem = 2161
	s, _ := dfScenario(t,
		itemRec(int32(SLOT_BACKPACK), bagID, 1, itemRec(0, 1987, 1,
			itemRec(0, arrowsID, 5), itemRec(0, chargedItem, 7))),
		itemRec(int32(SLOT_AMMO), arrowsID, 3),
	)
	s.must(func() {
		p := s.pl("Alice")
		got := p.shopGoods([]ShopOffer{
			{ItemID: arrowsID}, {ItemID: chargedItem}, {ItemID: bagID},
		})
		want := []ShopGoods{
			{ItemID: bagID, Count: 1}, {ItemID: chargedItem, Count: 1}, {ItemID: arrowsID, Count: 8},
		}
		if !slices.Equal(got, want) {
			t.Errorf("Store totals=%v, expected %v", got, want)
		}
	})
}

func TestNPCShopAndCoinChange(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		p.capacity = 40_000
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		crystal := mustItem(t, g, 2160, 1)
		bag.internalAddThing(crystal)
		check := func(stage string, arrows uint32, gold uint64) {
			t.Helper()
			if p.ItemCount(arrowsID, -1) != arrows || p.Money() != gold {
				t.Errorf("%s: arrows=%d, money=%d; want %d and %d", stage, p.ItemCount(arrowsID, -1), p.Money(), arrows, gold)
			}
		}
		shop := func(kind datapack.NpcActionKind, amount, price int32) {
			g.npcItemAction(nil, p, &npcInteraction{NPCState: NPCState{
				ItemID: arrowsID, Amount: amount, Price: price, SubType: -1,
			}}, datapack.NpcAction{Kind: kind, StrValue: "|PRICE|"})
		}
		d := cyl{p: p}
		if !g.removeMoney(d, 0, 0) || !g.removeMoney(d, -1, 0) || g.removeMoney(d, 10_001, 0) ||
			!slices.Equal(bag.Contents(), []*Item{crystal}) {
			t.Error("zero, negative or unaffordable payment changed the purse")
		}
		if !g.removeMoney(d, 1, 0) || p.ItemCount(2152, -1) != 99 || p.ItemCount(2148, -1) != 99 {
			t.Error("a crystal did not produce 99 platinum and 99 gold as change")
		}
		check("change", 0, 9_999)
		for _, tc := range []struct {
			name          string
			amount, price int32
		}{
			{"negative quantity", -1, 2},
			{"zero quantity", 0, 2},
			{"signed price overflow", 2, math.MaxInt32},
			{"insufficient funds", 1, 10_000},
		} {
			shop(datapack.NpcActionBuyItem, tc.amount, tc.price)
			check(tc.name, 0, 9_999)
		}
		shop(datapack.NpcActionSellItem, 1, 2)
		check("unowned stock", 0, 9_999)
		shop(datapack.NpcActionBuyItem, 130, 2)
		check("130 bought", 130, 9_739)
		var stacks []uint16
		for _, it := range append(slices.Clone(bag.Contents()), p.inventory[SLOT_AMMO]) {
			if it != nil && it.ID == arrowsID {
				stacks = append(stacks, it.ItemCount())
			}
		}
		slices.Sort(stacks)
		if !slices.Equal(stacks, []uint16{30, 100}) {
			t.Errorf("shop stacks = %v, want [30 100]", stacks)
		}
		shop(datapack.NpcActionSellItem, 0, 2)
		shop(datapack.NpcActionSellItem, 131, 2)
		check("zero and over-stock sales", 130, 9_739)
		shop(datapack.NpcActionSellItem, 130, 2)
		check("round trip", 0, 9_999)
	})
}
