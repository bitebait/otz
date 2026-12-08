// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseWindowCooldown(t *testing.T) {
	s, clients, _, house, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		now := clockAt(g, 10000)
		house.setOwner(alice.guid)
		update := func(list uint32, text string) {
			g.openHouseList(alice, house, list)
			_, window, _ := alice.getEditHouse()
			g.PlayerUpdateHouseWindow(alice.id, 0, window, text)
		}
		client := clients["Alice"]
		mark := len(client.events())
		update(GuestList, "Bob")
		*now += 1000
		update(SubOwnerList, "Bob")
		if house.guestList.raw != "Bob" || house.subOwnerList.raw != "" {
			t.Errorf("lists after cooldown rejection = %q, %q", house.guestList.raw, house.subOwnerList.raw)
		}
		*now += 1000
		update(SubOwnerList, "Bob")
		if house.subOwnerList.raw != "Bob" {
			t.Errorf("subowner list after two seconds = %q", house.subOwnerList.raw)
		}
		wantEvents(t, "client cooldown", only(since(client, mark), "cancel:"), []string{"cancel:You are exhausted."})
	})
}

func TestHouseWindowRequiresCurrentPermission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		listID uint32
	}{
		{"former subowner", GuestList},
		{"former owner", SubOwnerList},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, house, _ := newHouseScenario(t, "")
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				house.setOwner(alice.guid)
				if tc.listID == GuestList {
					house.setOwner(bob.guid)
					house.SetAccessList(SubOwnerList, alice.name, g.houseLookup())
				}
				if !house.canEditAccessList(tc.listID, alice) {
					t.Fatal("fixture must grant initial edit permission")
				}
				g.openHouseList(alice, house, tc.listID)
				_, window, _ := alice.getEditHouse()
				house.setOwner(bob.guid)
				house.SetAccessList(SubOwnerList, "", g.houseLookup())
				g.PlayerUpdateHouseWindow(alice.id, 0, window, alice.name)
				if text, _ := house.AccessList(tc.listID); text != "" {
					t.Errorf("list after revocation = %q, want empty", text)
				}
				if editing, _, _ := alice.getEditHouse(); editing != nil {
					t.Error("revoked edit window remained open")
				}
			})
		})
	}
}

func TestHouseSalePremiumRequirement(t *testing.T) {
	for _, required := range []bool{false, true} {
		t.Run(fmt.Sprint(required), func(t *testing.T) {
			cfg := fmt.Sprintf("buyableAndSellableHouses = true\nhouseRentPeriod = 'never'\nhouseNeedPremium = %t\n", required)
			s, clients, _, house, _ := newHouseScenario(t, cfg)
			s.must(func() {
				g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
				house.setOwner(seller.guid)
				buyer.premiumDays = 0
				start := mark(clients["Alice"])
				g.HouseSell(seller, buyer.name)
				var want []string
				if required {
					want = []string{"cancel:Trade player does not have a premium account."}
				}
				wantEvents(t, "sale", only(since(clients["Alice"], start), "cancel:"), want)
				if offered := seller.trade.item != nil; offered == required {
					t.Errorf("transfer offered = %t with houseNeedPremium = %t", offered, required)
				}
			})
		})
	}
}

func TestHouseAccountWidth(t *testing.T) {
	for _, tc := range []struct {
		config, held int
		buyCancel    string
		sellCancel   string
	}{
		{0, 1, "", ""},
		{65535, 65535, "You may own only 65535 houses per account.", "Trade player has reached limit of 65535 houses per account."},
		{65536, 1, "", ""},
		{65537, 1, "You may own only 1 house per account.", "Trade player has reached limit of 1 house per account."},
	} {
		t.Run(fmt.Sprint(tc.config), func(t *testing.T) {
			s, cl, store, h, _ := newHouseScenario(t, fmt.Sprintf("buyableAndSellableHouses = true\nhouseRentPeriod = 'never'\nhousesPerAccount = %d\n", tc.config))
			s.store.add("Carol", s.record(3, pos(110, 105, 7)))
			s.must(func() {
				g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
				buyer.premiumDays = 1
				g.Houses.Get(2, true).setOwner(3)
				// Use a synthetic list to reach the limit without allocating 65535 houses.
				holders := slices.Repeat([]string{"Carol"}, tc.held)
				for _, p := range []*Player{seller, buyer} {
					store.accounts[p.accountID] = persist.Account{Number: p.accountID, Characters: holders}
				}
				giveBackpackWithItems(t, g, seller, mustItem(t, g, crystalCoin, 1))
				mark := len(cl["Alice"].events())
				g.TalkFunction("housebuy", &seller.Creature, "alana res", "")
				if tc.buyCancel == "" {
					mustEq(t, "owner after purchase", h.owner, seller.guid)
					wantEvents(t, "compra permitida", only(since(cl["Alice"], mark), "cancel:"), nil)
				} else {
					mustEq(t, "owner after refusal", h.owner, 0)
					wantEvents(t, "compra recusada", only(since(cl["Alice"], mark), "cancel:"), []string{"cancel:" + tc.buyCancel})
					h.setOwner(seller.guid)
				}

				h.paidUntil = 1
				mark = len(cl["Alice"].events())
				g.HouseSell(seller, buyer.name)
				if tc.sellCancel == "" {
					if seller.trade.item == nil || seller.trade.item.ID != uint16(enums.ITEM_HOUSE_TRANSFER) {
						t.Error("transfer allowed without exchange document")
					}
					wantEvents(t, "transfer allowed", only(since(cl["Alice"], mark), "cancel:"), nil)
				} else {
					if seller.trade.item != nil {
						t.Error("refused transfer created exchange document")
					}
					wantEvents(t, "transfer refused", only(since(cl["Alice"], mark), "cancel:"), []string{"cancel:" + tc.sellCancel})
				}
			})
		})
	}
}

func TestHousePurchaseChargesBuyerAndTransfersOwnership(t *testing.T) {
	s, cl, hs, h, _ := newHouseScenario(t, "houseBuyAndSell = true\nlevelToBuyHouse = 8\nhousesPerAccount = 1\nbankSystem = false\n")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		giveBackpackWithItems(t, g, alice, mustItem(t, g, crystalCoin, 1))
		am := len(cl["Alice"].events())
		if g.TalkFunction("housebuy", &alice.Creature, "alana res", "") {
			t.Error("houseBuy always returns false: speech also comes out")
		}
		if h.owner != 1 || h.lastWarning != houseScenarioEpoch || h.paidUntil != 0 || h.warnings != 0 {
			t.Errorf("setOwnerEx(guid, true): %s", houseDesc(h))
		}
		if got := g.getMoney(cyl{p: alice}); got != 6000 {
			t.Errorf("money after purchase=%d, expected 6000", got)
		}
		wantEvents(t, "compra", only(since(cl["Alice"], am), "text:", "cancel:", "effect:"), []string{
			recordedTextMessage(enums.MSG_INFO_DESCR, "You have successfully bought this house, remember to leave money at depot of this town for rent."),
			recordedMagicEffect(enums.MAGIC_EFFECT_WRAPS_BLUE, alice.Position()),
		})
		if len(hs.saveHouse) != 1 || hs.saveHouse[0].Owner != 1 || hs.saveHouse[0].LastWarning != houseScenarioEpoch || hs.saveHouse[0].ID != 1 {
			t.Errorf("Store.SaveHouse = %+v", hs.saveHouse)
		}
		if d, _ := h.doors[0].item.attrs.String("description"); !strings.Contains(d, "owns this house") {
			t.Errorf("Door description: %q", d)
		}
	})
}

func TestHousePurchaseRejectsIneligibleBuyers(t *testing.T) {
	s, cl, hs, h, _ := newHouseScenario(t, "houseBuyAndSell = true\nlevelToBuyHouse = 8\nhousesPerAccount = 2\nhouseNeedPremium = true\nbankSystem = true\n")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		buy := func() []string {
			am := len(cl["Alice"].events())
			g.TalkFunction("houseBuy", &alice.Creature, "alana res", "")
			return only(since(cl["Alice"], am), "text:", "cancel:", "effect:")
		}
		fail := func(msg string) []string {
			return []string{"cancel:" + msg, recordedMagicEffect(enums.MAGIC_EFFECT_POFF, alice.Position())}
		}
		alice.direction = position.NORTH
		wantEvents(t, "no door", buy(), fail("You have to be looking at door of flat you would like to purchase."))
		alice.direction = position.EAST
		other := g.Houses.Get(2, true)
		other.owner = 1
		wantEvents(t, "outra casa", buy(), fail("You already rent another house."))
		other.owner = 0
		other.owner = 2
		hs.accounts[10] = persist.Account{Number: 10, Characters: []string{"Bob", "Bob"}}
		wantEvents(t, "houses per account", buy(), fail("You may own only 2 houses per account."))
		other.owner = 0
		delete(hs.accounts, 10)
		alice.premiumDays = 0
		text, _ := CancelMessage(enums.RET_YOUNEEDPREMIUMACCOUNT)
		wantEvents(t, "premium", buy(), fail(text))
		alice.premiumDays = 10
		alice.level = 7
		wantEvents(t, "level", buy(), fail("You have to be at least Level 8 to purchase a house."))
		alice.level = 20
		h.owner = 2
		wantEvents(t, "owner", buy(), fail("This flat is already owned by someone else."))
		h.owner = 0
		giveBackpackWithItems(t, g, alice)
		alice.depot(2).internalAddThing(mustItem(t, g, crystalCoin, 1))
		wantEvents(t, "money only in the depot", buy(), fail("You do not have enough money."))
		if h.owner != 0 {
			t.Error("the refused purchase does not change the owner")
		}
		giveBackpackWithItems(t, g, alice, mustItem(t, g, platinumCoin, 39), mustItem(t, g, goldCoin, 99))
		wantEvents(t, "3999", buy(), fail("You do not have enough money."))
	})
}

func TestHouseAccessWindowUpdatesListAndRemovesExcludedGuests(t *testing.T) {
	s, cl, _, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		h.owner = 1
		h.SetAccessList(GuestList, "Bob", g.houseLookup())
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		teleportHouseScenarioPlayer(t, g, bob, pos(112, 106, 7))
		if bob.tile.House() != h {
			t.Fatal("Bob convidado fica")
		}
		am := len(cl["Alice"].events())
		g.TalkFunction("houseGuestList", &alice.Creature, "aleta grav", "")
		win := alice.windowTextID
		wantEvents(t, "janela", only(since(cl["Alice"], am), "housewin:", "effect:"), []string{
			fmt.Sprintf("housewin:%d:Bob", win), recordedMagicEffect(enums.MAGIC_EFFECT_WRAPS_BLUE, alice.Position()),
		})
		h2, w, l := alice.getEditHouse()
		if h2 != h || w != win || l != GuestList {
			t.Fatalf("editHouse = %v %d %#x", h2, w, l)
		}
		bm := len(cl["Bob"].events())
		g.PlayerUpdateHouseWindow(alice.id, 0, win, "")
		if got, _ := h.AccessList(GuestList); got != "" {
			t.Errorf("lista = %q", got)
		}
		if bob.tile.House() == h || bob.Position() != pos(109, 105, 7) {
			t.Errorf("Bob uninvited leaves the house: %v", bob.Position())
		}
		wantEvents(t, "Bob", only(since(cl["Bob"], bm), "effect:"), []string{
			recordedMagicEffect(enums.MAGIC_EFFECT_POFF, pos(112, 106, 7)), recordedMagicEffect(enums.MAGIC_EFFECT_TELEPORT, pos(109, 105, 7)),
		})
		if e, _, _ := alice.getEditHouse(); e != nil {
			t.Error("editHouse clean after 0x8A")
		}
		g.PlayerUpdateHouseWindow(alice.id, 0, win, "Alice")
		if got, _ := h.AccessList(GuestList); got != "" {
			t.Errorf("2 0x8A does nothing: %q", got)
		}
		g.TalkFunction("houseGuestList", &alice.Creature, "aleta grav", "")
		g.PlayerUpdateHouseWindow(alice.id, 1, alice.windowTextID, "Alice")
		if got, _ := h.AccessList(GuestList); got != "" {
			t.Errorf("listId 1 ignorado: %q", got)
		}
		am = len(cl["Alice"].events())
		teleportHouseScenarioPlayer(t, g, alice, pos(110, 105, 7))
		g.TalkFunction("houseSubOwnerList", &alice.Creature, "aleta som", "")
		text, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
		wantEvents(t, "outside", only(since(cl["Alice"], am), "cancel:", "effect:", "housewin:"), []string{
			"cancel:" + text, recordedMagicEffect(enums.MAGIC_EFFECT_POFF, alice.Position()),
		})
		h.owner = 2
		h.SetAccessList(SubOwnerList, "Alice", g.houseLookup())
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		if h.canEditAccessList(SubOwnerList, alice) || !h.canEditAccessList(GuestList, alice) {
			t.Error("subdono edits only the guest list (house.cpp: 340 – 354)")
		}
	})
}

func TestHousePurchaseComparesFullUint64Balance(t *testing.T) {
	for _, c := range []struct {
		money uint64
		price uint32
		short bool
	}{{1<<32 + 3999, 4000, false}, {1<<32 + 4000, 4000, false}, {3999, 4000, true}, {4000, 4000, false}, {0, 0, false}} {
		if got := houseMoneyShort(c.money, c.price); got != c.short {
			t.Errorf("houseMoneyShort (%d, %d)=%v, expected %v", c.money, c.price, got, c.short)
		}
	}
}

func TestEditHouseClearedWhenLeavingHouseTile(t *testing.T) {
	for _, tc := range []struct {
		name  string
		to    position.Position
		house bool
		tele  bool
		keeps bool
	}{
		{"step outside the house", pos(110, 106, 7), false, false, false},
		{"passo para outro tile de casa", pos(110, 106, 7), true, false, true},
		{"teleport outside the house", pos(112, 107, 7), false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				h := g.Houses.Get(95, true)
				alice.tile.SetFlag(TILESTATE_HOUSE)
				if tc.house {
					g.Map.TileAt(tc.to).SetFlag(TILESTATE_HOUSE)
				}
				alice.setEditHouse(h, 3)
				_, window, list := alice.getEditHouse()
				if tc.tele {
					g.internalTeleport(&alice.Creature, nil, tc.to, true, FLAG_NOLIMIT, false)
				} else if rv := g.MoveCreature(&alice.Creature, position.SOUTH, 0); rv != enums.RET_NOERROR {
					t.Fatalf("Step: %d", rv)
				}
				got, w2, l2 := alice.getEditHouse()
				if (got != nil) != tc.keeps {
					t.Errorf("editHouse conserved=%v, expected %v", got != nil, tc.keeps)
				}
				if w2 != window || l2 != list {
					t.Errorf("only the pointer is zeroed: %d window → %d, %d list → %d", window, w2, list, l2)
				}
			})
		})
	}
}

func TestHouseSellPreRentUsesZeroTime(t *testing.T) {
	for _, tc := range []struct {
		name      string
		paidUntil func(now int64) int64
		wantOffer bool
	}{
		{"pago uma vez e vencido", func(now int64) int64 { return now - 100 }, true},
		{"nunca pago", func(int64) int64 { return 0 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "houseRentPeriod = 'daily'\nbuyableAndSellableHouses = true")
			s.store.add("Alice", s.record(1, pos(105, 105, 7)))
			s.store.add("Beto", s.record(2, pos(106, 105, 7)))
			out := &houseOfferClient{recClient: s.login("Alice", 10)}
			s.login("Beto", 20)
			s.do(func() {
				g, seller, buyer := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
				seller.client = out
				h := g.Houses.Get(95, true)
				h.name, h.rent = "Test House", 1000
				h.setOwner(seller.guid)
				h.paidUntil = tc.paidUntil(g.nowSeconds())
				seller.setBalance(0)
				mark := len(out.events())
				g.TalkFunction("housesell", &seller.Creature, "alana grav", buyer.name)
				offered := seller.trade.item != nil
				pre := out.has("cancel:You have to pay a pre-rent first.")
				if offered != tc.wantOffer || pre == tc.wantOffer {
					t.Errorf("offer=%v pre-rent charged=%v, expected offer=%v: %v", offered, pre, tc.wantOffer, only(since(out.recClient, mark), "cancel:"))
				}
				g.PlayerCloseTrade(buyer.id)
			})
		})
	}
}

func TestDoorUsesCurrentNumber(t *testing.T) {
	s, _, store, h, first := newHouseScenario(t, "")
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		oldID := first.DoorID()
		const newID = 17
		h.SetAccessList(oldID, "Bob", store)
		second := mustItem(t, g, first.ID, 0)
		second.SetDoorID(oldID)
		g.Map.TileAt(pos(111, 106, 7)).InternalAddItem(second)
		first.SetDoorID(newID)

		if d := h.doorByPosition(first.Position()); d == nil || d.id != newID {
			t.Errorf("Port number used by window: %+v", d)
		}
		if raw, ok := h.AccessList(newID); !ok || raw != "Bob" {
			t.Errorf("list in new number=%q, %v", raw, ok)
		}
		if raw, ok := h.AccessList(oldID); !ok || raw != "" {
			t.Errorf("Second port list=%q, %v", raw, ok)
		}
		h.SetAccessList(oldID, "# segunda", store)
		if !h.canUseDoor(first, bob) || h.canUseDoor(second, bob) {
			t.Error("renumbering the port or editing the sister changed Bob access")
		}
		want := []persist.HouseAccessList{{ListID: newID, Text: "Bob"}, {ListID: oldID, Text: "# segunda"}}
		if got := h.record().Lists; !slices.Equal(got, want) {
			t.Errorf("lists for save=%+v, expected %+v", got, want)
		}
	})
}
