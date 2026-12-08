// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestAddPlayerItemAndContainerItem(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	ca := s.login("Alice", 10)
	var p *Player
	s.do(func() { p = s.g.PlayerByName("Alice") })

	add := func(id uint16, count uint16) (*Item, enums.ReturnValue, bool) {
		var it *Item
		var ret enums.ReturnValue
		var kept bool
		s.do(func() {
			it = s.g.CreateItem(id, count)
			ret, kept = s.g.AddPlayerItem(p, it, true, SLOT_WHEREEVER)
		})
		return it, ret, kept
	}
	for _, id := range []uint16{2050, 2382, 2650} {
		if it, ret, kept := add(id, 1); ret != enums.RET_NOERROR || !kept || it.IsRemoved() {
			t.Fatalf("item %d: ret=%v kept=%v removed=%v", id, ret, kept, it.IsRemoved())
		}
	}
	bag, ret, kept := add(1987, 1)
	if ret != enums.RET_NOERROR || !kept {
		t.Fatalf("backpack: %v %v", ret, kept)
	}
	var slots string
	s.do(func() {
		for sl := SLOT_FIRST; sl < SLOT_LAST; sl++ {
			if it := p.InventoryItem(sl); it != nil {
				slots += fmt.Sprintf("%d=%d ", sl, it.ID)
			}
		}
	})
	if !strings.Contains(slots, "3=1987") || !strings.Contains(slots, "4=2650") {
		t.Errorf("slots: %s", slots)
	}
	for _, want := range []string{"addinv:3:1987", "addinv:4:2650"} {
		if !ca.has(want) {
			t.Errorf("missed %s: %v", want, ca.events())
		}
	}

	var apple *Item
	var inBag bool
	s.do(func() {
		apple = s.g.CreateItem(2674, 1)
		ret, inBag = s.g.AddContainerItem(bag, apple)
	})
	if ret != enums.RET_NOERROR || !inBag || len(bag.Contents()) != 1 || bag.Contents()[0] != apple {
		t.Fatalf("apple in backpack: ret=%v inBag=%v content=%v", ret, inBag, bag.Contents())
	}
	if apple.IsRemoved() || bag.IsRemoved() {
		t.Error("inventory item (and inside backpack) is not removed")
	}
	// Position and tile resolve to the player carrying the backpack.
	if apple.Position() != p.Position() || bag.Position() != p.Position() || apple.Tile() != p.Tile() {
		t.Errorf("item position in inventory: %v (%v player)", apple.Position(), p.Position())
	}
	if !mustItemFresh(t, s).IsRemoved() {
		t.Error("fatherless item is removed")
	}
	if !ca.has("stats") {
		t.Error("no SendStats after picking up item")
	}
}

func mustItemFresh(t *testing.T, s *scenario) *Item { return mustItem(t, s.g, s.ids.plain, 0) }

func TestContainerStackingAndRemainder(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.login("Alice", 10)
	var bag *Item
	s.do(func() {
		p := s.g.PlayerByName("Alice")
		bag = s.g.CreateItem(1987, 1)
		if ret, _ := s.g.AddPlayerItem(p, bag, true, SLOT_WHEREEVER); ret != enums.RET_NOERROR {
			t.Fatalf("backpack: %v", ret)
		}
	})
	stack := s.ids.stack
	var counts []uint16
	s.do(func() {
		for _, n := range []uint16{60, 70} {
			it := s.g.CreateItem(stack, n)
			if ret, _ := s.g.AddContainerItem(bag, it); ret != enums.RET_NOERROR {
				t.Fatalf("stackable %d: %v", n, ret)
			}
		}
		for _, c := range bag.Contents() {
			counts = append(counts, c.ItemCount())
		}
	})
	mustEq(t, "batteries", counts, []uint16{30, 100})
	if w := bag.Weight(); w <= 0 {
		t.Errorf("backpack weight = %v", w)
	}
}

func TestInventoryRoundTripThroughRecord(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	bag := mustItem(t, s.g, s.ids.container, 0)
	bag.AddItem(mustItem(t, s.g, s.ids.stack, 7))
	rec.Inventory = []persist.ItemRecord{itemToRecord(int32(SLOT_BACKPACK), bag)}
	s.store.add("Alice", rec)
	s.login("Alice", 10)
	var id uint32
	s.do(func() { id = s.g.PlayerByName("Alice").ID() })
	s.do(func() { s.g.PlayerLogout(id) })
	got := s.store.get(1)
	if len(got.Inventory) != 1 || got.Inventory[0].Slot != int32(SLOT_BACKPACK) || len(got.Inventory[0].Items) != 1 ||
		got.Inventory[0].Items[0].Count != 7 || got.Inventory[0].Items[0].ID != s.ids.stack {
		t.Errorf("inventory saved: %+v", got.Inventory)
	}
}

func TestStatusListsGhostsWithTheFlag(t *testing.T) {
	s := newScenario(t, "")
	gm := s.record(1, position.New(110, 105, 7))
	gm.GroupID = 4
	s.store.add("Ghost", gm)
	s.store.add("Bob", s.record(2, position.New(112, 105, 7)))
	s.login("Ghost", 10)
	s.login("Bob", 20)
	// Enable the ghost flag on group 4 for this fixture.
	s.do(func() {
		p := s.g.PlayerByName("Ghost")
		p.group = &datapack.Group{ID: 4, Flags: 1 << uint(enums.PlayerFlag_CannotBeSeen)}
		s.g.publishPlayers()
	})
	list := s.g.Status.Players()
	mustEq(t, "players in status", len(list), 2)
	byName := map[string]PlayerInfo{}
	for _, pi := range list {
		byName[pi.Name] = pi
	}
	if !byName["Ghost"].Ghost || byName["Bob"].Ghost {
		t.Errorf("flag Ghost: %+v", list)
	}
	if byName["Bob"].Vocation != 4 || byName["Bob"].Level != 20 {
		t.Errorf("PlayerInfo = %+v", byName["Bob"])
	}
	if !s.g.Status.IsOnline("ghost") || s.g.Status.PlayersOnline() != 2 {
		t.Error("IsOnline and PlayersOnline tell the ghost")
	}
}

func TestAcceptOncePerLoginWithAccountManagerFlag(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	s.store.add("Account Manager", rec)
	c := s.login("Account Manager", 10)
	if c.count("accept:") != 1 || !c.has("accept:true") {
		t.Errorf("Accept: %v", c.events())
	}
	s.store.add("Alice", s.record(2, position.New(111, 105, 7)))
	c2 := s.login("Alice", 20)
	mustEq(t, "Single Accept", c2.count("accept:"), 1)
}

func TestOutfitsDefaultsAndReservedStorage(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.login("Alice", 10)
	var p *Player
	s.do(func() { p = s.g.PlayerByName("Alice") })

	var wear []OutfitInfo
	s.do(func() { wear = p.WearableOutfits() })
	if len(wear) == 0 {
		t.Fatal("no default outfit")
	}
	var extra *datapack.Outfit
	for _, o := range s.g.Outfits.ForSex(p.sex) {
		if !o.IsDefault && !o.IsPremium && o.AccessLevel == 0 && o.StorageID == 0 && o.Addons == 0 {
			extra = o
			break
		}
	}
	if extra != nil {
		var ok bool
		s.do(func() { ok = p.SetStorage(storageOutfitsIDStart+1, fmt.Sprint(extra.OutfitID<<16)) })
		var after []OutfitInfo
		s.do(func() { after = p.WearableOutfits() })
		if !ok || len(after) != len(wear)+1 {
			t.Errorf("storage reserved: ok=%v before=%d after=%d", ok, len(wear), len(after))
		}
		var stored string
		s.do(func() { p.generateReservedStorage(); stored = p.storage[storageOutfitsIDStart+1] })
		mustEq(t, "generated storage", stored, fmt.Sprint(extra.OutfitID<<16))
	}
	var ok bool
	s.do(func() { ok = p.SetStorage(10000000+5, "1") })
	if ok {
		t.Error("secret key unknown should fail")
	}
	s.do(func() { p.SetRequestedOutfit(true) })
	var req bool
	s.do(func() { req = p.RequestedOutfit() })
	if !req {
		t.Error("RequestedOutfit")
	}
}

func TestScriptFacingAccessors(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(110, 105, 7)))
	s.login("Alice", 10)
	s.do(func() {
		p := s.g.PlayerByName("Alice")
		if p.StackPos() != 1 || p.HasCondition(1, 0) {
			t.Errorf("StackPos=%d", p.StackPos())
		}
		p.SetIdleTime(900)
		p.SetLossPercent(enums.LOSS_EXPERIENCE, 45)
		p.SetLossPercent(enums.LossTypes(9), 1)
		mustEq(t, "idle", p.IdleTime(), uint32(900))
		mustEq(t, "loss", p.LossPercent(0), uint32(45))
		p.g.SetWorldType(WORLDTYPE_OPEN)
		p.SetSkullEnd(p.g.nowSeconds()+60, false, enums.SKULL_WHITE)
		mustEq(t, "skull", p.Skull(), enums.SKULL_WHITE)
		mustEq(t, "end of skull", p.SkullEnd(), p.g.nowSeconds()+60)
		list := s.g.OnlinePlayers()
		mustEq(t, "OnlinePlayers", len(list), 1)
	})
}
