// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

// The starter bag is given after the backpack slot is already taken.
// It must stay equipped through a confirmed trade, a logout save and shutdown.
func TestStarterBagStaysThroughTradeLogoutAndShutdown(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Beto", pos(111, 105, 7), 1})
	for _, c := range clients {
		c.verbose = true
	}
	var aliceBag, betoBag *Item
	var betoID uint32
	s.must(func() {
		g := s.g
		alice, beto := s.pl("Alice"), s.pl("Beto")
		betoID = beto.id
		alice.capacity, beto.capacity = 40000, 40000
		for _, p := range []*Player{alice, beto} {
			equip(t, g, p, SLOT_BACKPACK, 1988, 1)
			for _, id := range []uint16{2050, 2382, 2651, 1987} {
				it := mustItem(t, g, id, 1)
				if rv, _ := g.AddPlayerItem(p, it, false, SLOT_WHEREEVER); rv != enums.RET_NOERROR {
					t.Fatalf("%s add %d: %d, slots %s", p.Name(), id, rv, slotList(p))
				}
			}
			bag := p.inventory[SLOT_AMMO]
			if bag == nil || bag.ID != 1987 {
				t.Fatalf("%s ammo = %s, slots %s", p.Name(), itemLabel(bag), slotList(p))
			}
			apple := mustItem(t, g, 2674, 1)
			if rv, ok := g.AddContainerItem(bag, apple); rv != enums.RET_NOERROR || !ok || !appleInside(bag) {
				t.Fatalf("%s apple: rv=%d ok=%v contents=%s", p.Name(), rv, ok, bagContentIDs(bag))
			}
		}
		aliceBag, betoBag = alice.inventory[SLOT_AMMO], beto.inventory[SLOT_AMMO]
		for _, p := range []*Player{alice, beto} {
			bag := p.inventory[SLOT_BACKPACK]
			g.PlayerUseItem(p.id, slotPos(SLOT_BACKPACK), 0, 0, uint16(bag.Type().ClientID), false)
			if p.openContainers[0] != bag {
				t.Fatalf("%s open backpack = %s", p.Name(), itemLabel(p.openContainers[0]))
			}
		}
		offerA := mustItem(t, g, 2383, 1)
		offerB := mustItem(t, g, 2459, 1)
		if rv, ok := g.AddContainerItem(alice.inventory[SLOT_BACKPACK], offerA); rv != enums.RET_NOERROR || !ok {
			t.Fatalf("alice offer: %d", rv)
		}
		if rv, ok := g.AddContainerItem(beto.inventory[SLOT_BACKPACK], offerB); rv != enums.RET_NOERROR || !ok {
			t.Fatalf("beto offer: %d", rv)
		}
		markA, markB := len(clients["Alice"].events()), len(clients["Beto"].events())
		if !g.startTrade(alice, beto, offerA, nil) || !g.startTrade(beto, alice, offerB, nil) {
			t.Fatal("trade did not open")
		}
		g.PlayerAcceptTrade(beto.id)
		g.PlayerAcceptTrade(alice.id)
		if offerA.HoldingPlayer() != beto || offerB.HoldingPlayer() != alice {
			t.Fatalf("offers landed on %s and %s", holderName(offerA), holderName(offerB))
		}
		if alice.inventory[SLOT_AMMO] != aliceBag || beto.inventory[SLOT_AMMO] != betoBag || !appleInside(aliceBag) || !appleInside(betoBag) {
			t.Fatalf("ammo alice %s beto %s", itemLabel(alice.inventory[SLOT_AMMO]), itemLabel(beto.inventory[SLOT_AMMO]))
		}
		for name, mark := range map[string]int{"Alice": markA, "Beto": markB} {
			for _, ev := range since(clients[name], mark) {
				if ev == "reminv:10" || ev == "addcont:0:1987" || ev == "addinv:10:1987" {
					t.Errorf("%s trade told the client to move the starter bag: %s", name, ev)
				}
			}
		}
		g.PlayerLogout(alice.id)
		if g.PlayerByID(alice.id) != nil {
			t.Fatal("logout left Alice online")
		}
	})
	saved, ok := s.store.LoadPlayer("Alice", false)
	if !ok || !recordKeepsStarterBag(saved.Inventory) {
		t.Fatalf("logout record lost the starter bag: ok=%v %+v", ok, saved.Inventory)
	}
	s.must(func() {
		if err := s.g.ShutdownPlayers(); err != nil {
			t.Fatal(err)
		}
		if s.g.PlayerByID(betoID) != nil {
			t.Fatal("shutdown left Beto online")
		}
	})
	saved, ok = s.store.LoadPlayer("Beto", false)
	if !ok || !recordKeepsStarterBag(saved.Inventory) {
		t.Fatalf("shutdown record lost the starter bag: ok=%v %+v", ok, saved.Inventory)
	}
}

func itemLabel(it *Item) string {
	if it == nil {
		return "nil"
	}
	return strconv.Itoa(int(it.ID))
}

func holderName(it *Item) string {
	if p := it.HoldingPlayer(); p != nil {
		return p.Name()
	}
	return "none"
}

func appleInside(it *Item) bool {
	return it != nil && len(it.Contents()) == 1 && it.Contents()[0].ID == 2674
}

func bagContentIDs(it *Item) string {
	if it == nil {
		return "nil"
	}
	out := ""
	for _, c := range it.Contents() {
		if out != "" {
			out += ","
		}
		out += strconv.Itoa(int(c.ID))
	}
	return out
}

func slotList(p *Player) string {
	out := ""
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		it := p.inventory[s]
		if it == nil {
			continue
		}
		if out != "" {
			out += " "
		}
		out += strconv.Itoa(int(s)) + ":" + strconv.Itoa(int(it.ID))
	}
	return out
}

func recordKeepsStarterBag(items []persist.ItemRecord) bool {
	for _, it := range items {
		if it.Slot == int32(SLOT_AMMO) && it.ID == 1987 && len(it.Items) == 1 && it.Items[0].ID == 2674 {
			return true
		}
	}
	return false
}
