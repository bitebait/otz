// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestInventoryDepotRecords(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, pos(110, 105, 7))
	rec.Balance = 500
	rec.Spells = []string{"Light"}
	inventory := persist.ItemRecord{ID: s.ids.container, Slot: int32(SLOT_BACKPACK), Items: []persist.ItemRecord{
		{ID: s.ids.container, Items: []persist.ItemRecord{{ID: s.ids.stack, Count: 7}}},
	}}
	depot := persist.ItemRecord{ID: s.ids.depot, Slot: 1, Items: []persist.ItemRecord{
		{ID: s.ids.container, Items: []persist.ItemRecord{{ID: s.ids.stack, Count: 11}}},
	}}
	rec.Inventory, rec.Depots = []persist.ItemRecord{inventory}, []persist.ItemRecord{depot}
	s.store.add("Alice", rec)
	check := func() {
		p := s.pl("Alice")
		if p.rec.Inventory != nil || p.rec.Depots != nil {
			t.Error("the player kept the items records after materializing them")
		}
		if p.rec.Balance != 500 || !slices.Equal(p.rec.Spells, rec.Spells) {
			t.Error("the record balance or spells were lost")
		}
		bag := p.InventoryItem(SLOT_BACKPACK)
		locker := p.depots[1].locker
		for i, target := range []*Item{bag, locker} {
			want := []uint16{7, 11}[i]
			if target == nil || len(target.Contents()) != 1 || len(target.Contents()[0].Contents()) != 1 {
				t.Errorf("the %d tree was not materialized", i)
				continue
			}
			if child := target.Contents()[0].Contents()[0]; child.ID != s.ids.stack || child.ItemCount() != want {
				t.Errorf("%d tree with %d item of %d quantity, expected %d × %d", i, child.ID, child.ItemCount(), s.ids.stack, want)
			}
		}
	}
	s.login("Alice", 10)
	s.must(func() {
		check()
		s.g.PlayerLogout(s.pl("Alice").id)
	})
	s.login("Alice", 10)
	s.must(check)
}

func TestInventoryThingIndex(t *testing.T) {
	g, _ := newTestGame(t)
	p := &Player{}
	bag := mustItem(t, g, 1987, 0)
	coin := mustItem(t, g, 2148, 1)
	for _, hand := range []Slot{SLOT_LEFT, SLOT_RIGHT} {
		p.inventory[hand] = bag
		if p.InventoryItem(SLOT_HAND) != bag {
			t.Fatalf("getInventoryItem (SLOT_HAND) must recognize the %d hand", hand)
		}
		var dest *Item
		var flags uint32
		index := int32(SLOT_HAND)
		if target := p.playerQueryDestination(&index, coin, &dest, &flags); target.p != p || index != int32(SLOT_HAND) || dest != nil {
			t.Errorf("12 index solved as container=%v index=%d stack=%v", target.c == bag, index, dest != nil)
		}
		index = int32(hand)
		if target := p.playerQueryDestination(&index, coin, &dest, &flags); target.c != bag || index != indexWhereever {
			t.Errorf("explicit slot %d did not resolve for the bag", hand)
		}
		p.inventory[hand] = nil
	}

	p.inventory[SLOT_LEFT] = mustItem(t, g, 2148, 93)
	if count, rv := p.playerQueryMaxCount(int32(SLOT_HAND), coin, 5, 0); count != 0 || rv != enums.RET_NOTENOUGHROOM {
		t.Errorf("maximum for 12 index=%d, ret=%v, expected 0 and RET_NOTENOUGHROOM", count, rv)
	}
	if count, rv := p.playerQueryMaxCount(int32(SLOT_LEFT), coin, 5, 0); count != 7 || rv != enums.RET_NOERROR {
		t.Errorf("maximum for left hand=%d, ret=%v, expected 7 and RET_NOERROR", count, rv)
	}
}

func TestInventoryRootOrder(t *testing.T) {
	s, _ := dfScenario(t,
		itemRec(int32(SLOT_AMMO), arrowsID, 3),
		itemRec(int32(SLOT_BACKPACK), bagID, 1, itemRec(0, bootsID, 1)),
		itemRec(int32(SLOT_AMMO), arrowsID, 7),
		itemRec(int32(SLOT_BACKPACK), 0, 1),
		itemRec(int32(SLOT_WHEREEVER), bootsID, 1),
		itemRec(int32(SLOT_DEPOT), bagID, 1),
	)
	s.must(func() {
		p := s.pl("Alice")
		ammo := p.InventoryItem(SLOT_AMMO)
		if ammo == nil || ammo.ID != arrowsID {
			t.Fatal("Played slot must receive arrows")
		}
		if got := ammo.ItemCount(); got != 7 {
			t.Errorf("amount in the slot played=%d, expected 7 from the biggest SID", got)
		}
		bag := p.InventoryItem(SLOT_BACKPACK)
		if bag == nil || bag.ID != bagID || bag.parentPlayer() != p {
			t.Fatalf("Invalid root should leave the slot for the backpack, got %v", bag)
		}
		children := bag.Contents()
		if len(children) != 1 || children[0].ID != bootsID || children[0].parentContainer() != bag {
			t.Errorf("the backpack should keep the boot attached, obtained %v", children)
		}
		if p.inventory[SLOT_WHEREEVER] != nil || p.inventory[SLOT_DEPOT] != nil {
			t.Error("zero and depot indices should stay out of the inventory")
		}
	})
}

func TestPlayerIPFallsBackToLastIPAndModerationUsesIt(t *testing.T) {
	const lastIP = 0x0100007F
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		spy := &ipBanSpyStore{spyStore: e.store}
		g.SetPersistence(spy)
		grp := *alice.group
		grp.ViolationReasons, grp.NameViolationFlags, grp.StatementViolationFlags = 255, 0x7FFF, 0x7FFF
		alice.group = &grp
		ban := func(target string) {
			g.PlayerViolationWindow(alice.id, e.cl["Alice"], RuleViolationRequest{Target: target, Action: uint8(enums.ACTION_NOTATION), IPBan: true, Comment: "x"})
		}

		bob.ip = lastIP
		if bob.IP() != lastIP {
			t.Errorf("with IP session is the connection: %#x", bob.IP())
		}
		bob.client = nil
		if bob.IP() != lastIP {
			t.Errorf("without session IP is lastIP: %#x, expected %#x", bob.IP(), uint32(lastIP))
		}
		ban("Bob")
		if !slices.Equal(spy.ipBans, []uint32{lastIP}) {
			t.Errorf("target online without session: IP bans %v, expected [ %#x ]", spy.ipBans, uint32(lastIP))
		}

		offline := e.s.record(7, pos(105, 105, 7))
		offline.LastIP = 0x0200007F
		e.s.store.add("Cris", offline)
		spy.ipBans = nil
		ban("Cris")
		if !slices.Equal(spy.ipBans, []uint32{0x0200007F}) {
			t.Errorf("Offline target: IP %v bans, expected bank lastip [ %#x]", spy.ipBans, uint32(0x0200007F))
		}
	})
}
