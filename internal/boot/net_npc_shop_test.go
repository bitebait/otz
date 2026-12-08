// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestClosingNPCChannelEndsDialogue860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	var uid uint32
	w.onQueue(func(g *world.Game) { uid, _ = g.CreateNPC("Lua82Example", tile) })
	if uid == 0 {
		t.Fatal("Lua82Uncreated sample")
	}
	w.settle()
	if err := a.SayToNPC("hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && strings.Contains(e.Text, "Welcome, Alice.") }, 5*time.Second); err != nil {
		t.Fatalf("hi: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	if err := a.SayToNPC("wares"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7A }, 5*time.Second); err != nil {
		t.Fatalf("wares: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	if err := a.CloseNPCChannel(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7C }, 5*time.Second); err != nil {
		t.Fatalf("9E: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	found := false
	for _, e := range a.Hist {
		if e.Op == 0xAA && e.Text == "Hmph!" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Hmph! missing: %s", formatGameEventHistory(a.Hist))
	}
}

func TestShopPacketsEncodeOffersAndSaleList860(t *testing.T) {
	var tile position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	bob := levelEightKnight
	bob.items = [][3]int{{5, 2005, 2}, {6, 2005, 2}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(alice, bob, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	var h *npcShopCallRecorder
	w.onQueue(func(g *world.Game) {
		h = &npcShopCallRecorder{GameScripts: g.Scripts}
		g.Scripts = h
		uid, _ := g.CreateNPC("XML82Example", tile)
		if h.npc == nil || uid != h.npc.ID() {
			t.Error("NPC capture failed")
		}
	})
	w.settle()
	ref := world.ShopRef{ID: 1}
	open := func(offers []world.ShopOffer) (testclient.Event, testclient.Event) {
		t.Helper()
		var ok bool
		w.onQueue(func(g *world.Game) { ok = g.OpenShop(h.npc, g.PlayerByName("Alice").ID(), offers, ref, ref) })
		if !ok {
			t.Fatal("opening failed")
		}
		x, e := a.WaitOp(0x7A, 4*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		y, e := a.WaitOp(0x7B, 4*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		return x, y
	}
	for _, tc := range []struct {
		sub   int32
		n     int
		count int
	}{{258, 4, 0}, {258, 5, -1}, {255, 4, 0}, {254, 4, 0}} {
		offers := []world.ShopOffer{{ItemID: 2005, SubType: tc.sub, Name: "bucket", BuyPrice: 1, SellPrice: 1}}
		for len(offers) < tc.n {
			offers = append(offers, world.ShopOffer{ItemID: 2148, SubType: 1, Name: "coin", BuyPrice: 1, SellPrice: -1})
		}
		_, goods := open(offers)
		got := -1
		for _, v := range goods.ShopGoods {
			if v.ClientID == gameTestItemSprite(w.gameSessionFixture, 2005) {
				got = int(v.Count)
			}
		}
		if got != tc.count {
			t.Errorf("sub=%d offers=%d: %d != %d", tc.sub, tc.n, got, tc.count)
		}
	}
	_, splash := open([]world.ShopOffer{{ItemID: 2016, SubType: 254, Name: "splash", BuyPrice: 1, SellPrice: 1}})
	if len(splash.ShopGoods) != 1 || splash.ShopGoods[0].Count != 0 {
		t.Fatalf("splash 254: %+v", splash.ShopGoods)
	}
	b := w.clients["Bob"]
	var bobOpened bool
	w.onQueue(func(g *world.Game) {
		bobOpened = g.OpenShop(h.npc, g.PlayerByName("Bob").ID(), []world.ShopOffer{{ItemID: 2005, SubType: 255, Name: "bucket", BuyPrice: 1, SellPrice: 1}}, ref, ref)
	})
	if !bobOpened {
		t.Fatal("store of Bob did not open")
	}
	if _, err := b.WaitOp(0x7A, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	positive, err := b.WaitOp(0x7B, 4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(positive.ShopGoods) != 1 || positive.ShopGoods[0].Count != 2 {
		t.Fatalf("Bob's aggregate: %+v", positive.ShopGoods)
	}
	offers := []world.ShopOffer{{ItemID: 2005, SubType: 9, Name: "bucket", BuyPrice: 1, SellPrice: 1}, {ItemID: 2016, SubType: 9, Name: "splash", BuyPrice: 1, SellPrice: 1}, {ItemID: 2005, SubType: -1, Name: "empty bucket", BuyPrice: 1, SellPrice: 1}, {ItemID: 2016, SubType: -1, Name: "empty splash", BuyPrice: 1, SellPrice: 1}}
	x, _ := open(offers)
	if len(x.ShopOffers) != 4 || x.ShopOffers[0].SubType != 1 || x.ShopOffers[1].SubType != 1 || x.ShopOffers[2].SubType != 0 || x.ShopOffers[3].SubType != 0 {
		t.Fatalf("7A: %+v", x.ShopOffers)
	}
	// Use fluid subtypes that the server accepts so the reopened shop can exercise buy and sell matching.
	open([]world.ShopOffer{
		{ItemID: 2005, SubType: 7, Name: "bucket 7", BuyPrice: 1, SellPrice: 1},
		{ItemID: 2005, SubType: 3, Name: "bucket 3", BuyPrice: 1, SellPrice: 1},
		{ItemID: 2005, SubType: 10, Name: "bucket 10", BuyPrice: 1, SellPrice: 1},
		{ItemID: 2016, SubType: 2, Name: "splash 2", BuyPrice: 1, SellPrice: 1},
		{ItemID: 2016, SubType: 3, Name: "splash 3", BuyPrice: 1, SellPrice: 1},
		{ItemID: 2016, SubType: 10, Name: "splash 10", BuyPrice: 1, SellPrice: 1},
	})
	for _, item := range []uint32{2005, 2016} {
		for _, sub := range []uint8{2, 3, 10} {
			for _, buy := range []bool{true, false} {
				w.advance(5000)
				before := len(h.calls)
				var err error
				if buy {
					err = a.PurchaseItem(gameTestItemSprite(w.gameSessionFixture, int32(item)), sub, 1, false, false)
				} else {
					err = a.SellItem(gameTestItemSprite(w.gameSessionFixture, int32(item)), sub, 1, false)
				}
				if err != nil {
					t.Fatal(err)
				}
				if _, err = a.WaitOp(0x7B, 4*time.Second); err != nil {
					t.Fatal(err)
				}
				w.onQueue(func(*world.Game) {})
				if len(h.calls) != before+1 {
					t.Fatalf("callback item=%d sub=%d buy=%v", item, sub, buy)
				}
				want := sub
				if item == 2005 && sub == 2 {
					want = 7
				}
				got := h.calls[before]
				if got.item != item || got.sub != want {
					t.Errorf("callback=%+v expected item=%d sub=%d", got, item, want)
				}
			}
		}
	}
}
