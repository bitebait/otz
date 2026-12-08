// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestMRShopEquipNativeSell(t *testing.T) {
	const swordID = 2376
	for _, tc := range []struct {
		name                    string
		amount                  int32
		ignore                  bool
		wantEquipped, wantInBag bool
		wantMoney               uint64
	}{
		{"insufficient", 2, true, true, true, 0},
		{"only backpack", 1, true, true, false, 17},
		{"slots first", 1, false, false, true, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := newTestGame(t)
			p := barePlayer(g, "Alice", 1, 0, 0)
			bag, equipped, inBag := shopEquipStock(t, g, p, swordID, SLOT_LEFT, 1, 1)
			if tc.wantMoney == 0 {
				if g.RemoveItemOfType(p, swordID, uint32(tc.amount), -1, tc.ignore) {
					t.Error("removal with insufficient stock returned true")
				}
				if p.inventory[SLOT_LEFT] != equipped || inBag.parentContainer() != bag {
					t.Error("removal with insufficient stock changed inventory")
				}
			}
			a := datapack.NpcAction{Kind: datapack.NpcActionSellItem, IntValue: 17}
			s := &npcInteraction{NPCState: NPCState{ItemID: swordID, Amount: tc.amount, Ignore: tc.ignore}}
			g.npcItemAction(nil, p, s, a)
			if (p.inventory[SLOT_LEFT] == equipped) != tc.wantEquipped || (inBag.parentContainer() == bag) != tc.wantInBag {
				t.Errorf("sale left equipped=%t, in backpack=%t", p.inventory[SLOT_LEFT] == equipped, inBag.parentContainer() == bag)
			}
			if got := g.getMoney(cyl{p: p}); got != tc.wantMoney {
				t.Errorf("%d balance, expected %d", got, tc.wantMoney)
			}
		})
	}
}

type shopEquipHooks struct {
	*recScripts
	trade func(*Player, uint32, uint8, uint8, bool, bool)
}

func (h shopEquipHooks) OnNPCShop(_ *NPC, _ ShopRef, p *Player, id uint32, sub, amount uint8, ignore, backpacks bool) {
	h.trade(p, id, sub, amount, ignore, backpacks)
}

func TestMRShopEquipCallbacks(t *testing.T) {
	const swordID, arrowID, bucketID = 2376, 2544, 2005
	for _, tc := range []struct {
		name                   string
		id                     uint16
		slot                   Slot
		equipSub, bagSub       uint16
		clientSub, request     uint8
		checkbox, removeIgnore bool
		wantSuccess, keepSlot  bool
		wantBagCount           int
	}{
		{"4 args inherit checked", swordID, SLOT_LEFT, 1, 1, 0, 1, true, true, true, true, 0},
		{"4 args insufficient", swordID, SLOT_LEFT, 1, 1, 0, 2, true, true, false, true, 1},
		{"5 args explicit true with unchecked box", swordID, SLOT_LEFT, 1, 1, 0, 1, false, true, true, true, 0},
		{"5 args explicit false with checked box", swordID, SLOT_LEFT, 1, 1, 0, 1, true, false, true, false, 1},
		{"4 args inherit unchecked", swordID, SLOT_LEFT, 1, 1, 0, 1, false, false, true, false, 1},
		{"stack", arrowID, SLOT_AMMO, 7, 5, 0, 3, true, true, true, true, 2},
		{"fluid subtype absent from bag", bucketID, SLOT_LEFT, uint16(enums.FLUID_WATER), uint16(enums.FLUID_BEER), uint8(enums.CLIENTFLUID_BLUE), 1, true, true, false, true, 1},
		{"fluid subtype in bag", bucketID, SLOT_LEFT, uint16(enums.FLUID_WATER), uint16(enums.FLUID_WATER), uint8(enums.CLIENTFLUID_BLUE), 1, true, true, true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				bag, equipped, inBag := shopEquipStock(t, g, p, tc.id, tc.slot, tc.equipSub, tc.bagSub)
				p.shop = &shopWindow{npc: &NPC{states: make(map[uint32]*npcInteraction)}, offers: []ShopOffer{{ItemID: uint32(tc.id), SellPrice: 1}}}
				calls := 0
				g.Scripts = shopEquipHooks{s.scripts, func(seller *Player, id uint32, sub, amount uint8, ignore, backpacks bool) {
					calls++
					if seller != p || id != uint32(tc.id) || amount != tc.request || ignore != tc.checkbox || backpacks {
						t.Error("Unexpected arguments in sales callback")
					}
					subType := int32(-1)
					if tc.id == bucketID {
						subType = int32(sub)
						if subType != int32(enums.FLUID_WATER) {
							t.Errorf("%d fluid subtype, expected water", subType)
						}
					}
					// The Lua binder supplies the inherited option for four arguments and honors an explicit fifth.
					if got := g.RemoveItemOfType(p, uint16(id), uint32(amount), subType, tc.removeIgnore); got != tc.wantSuccess {
						t.Errorf("removal returned %t, expected %t", got, tc.wantSuccess)
					}
				}}
				g.PlayerSellItem(p.id, equipped.Type().ClientID, tc.clientSub, tc.request, tc.checkbox)
				bagCount := 0
				if inBag.parentContainer() == bag {
					bagCount = int(inBag.ItemCount())
				}
				if calls != 1 || (p.inventory[tc.slot] == equipped) != tc.keepSlot || bagCount != tc.wantBagCount {
					t.Errorf("Callback=%d, equipped=%t, backpack=%d", calls, p.inventory[tc.slot] == equipped, bagCount)
				}
				if tc.id == arrowID && equipped.ItemCount() != tc.equipSub {
					t.Errorf("equipped stack changed to %d", equipped.ItemCount())
				}
				if tc.checkbox && tc.keepSlot && !g.RemoveItemOfType(p, tc.id, 1, -1, false) {
					t.Error("deletion out of callback failed")
				} else if tc.checkbox && tc.keepSlot && tc.id != arrowID && p.inventory[tc.slot] != nil {
					t.Error("ignoreEquipped leaked out of callback")
				}
			})
		})
	}
}

func shopEquipStock(t *testing.T, g *Game, p *Player, id uint16, slot Slot, equippedSub, bagSub uint16) (bag, equipped, inBag *Item) {
	t.Helper()
	bag, equipped, inBag = mustItem(t, g, 1988, 1), mustItem(t, g, id, equippedSub), mustItem(t, g, id, bagSub)
	g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), bag)
	g.addThing(nil, cyl{p: p}, int32(slot), equipped)
	bag.internalAddThing(inBag)
	return bag, equipped, inBag
}

func TestMRShopEquipNestedSameItem(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Alice", 1, 0, 0)
	const id = 1988
	outer, middle, inner := mustItem(t, g, id, 1), mustItem(t, g, id, 1), mustItem(t, g, id, 1)
	g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), outer)
	outer.internalAddThing(middle)
	middle.internalAddThing(inner)
	if got := p.itemTypeCount(id, -1); got != 3 {
		t.Errorf("backpacks in inventory=%d, expected 3", got)
	}
	if g.RemoveItemOfType(p, id, 3, -1, true) || inner.parentContainer() != middle || middle.parentContainer() != outer {
		t.Fatal("insufficient removal changed the backpacks")
	}
	if !g.RemoveItemOfType(p, id, 1, -1, false) || inner.parentContainer() != nil || middle.parentContainer() != outer || outer.parentPlayer() != p {
		t.Fatal("the innermost backpack must leave first even without ignoring the slots")
	}
	if !g.RemoveItemOfType(p, id, 1, -1, true) || middle.parentContainer() != nil || outer.parentPlayer() != p {
		t.Fatal("the protected removal should leave only the backpack equipped")
	}
}

func TestMRShopEquipGoodsSubtypes(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Alice", 1, 0, 0)
	const bucket, absent = 2005, 2016
	bag := mustItem(t, g, 1988, 1)
	g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), bag)
	for _, sub := range []uint16{uint16(enums.FLUID_WATER), uint16(enums.FLUID_MANA), uint16(enums.FLUID_MANA), uint16(enums.FLUID_BEER)} {
		bag.internalAddThing(mustItem(t, g, bucket, sub))
	}
	water := ShopOffer{ItemID: bucket, SubType: int32(enums.FLUID_WATER), SellPrice: 1}
	mana := ShopOffer{ItemID: bucket, SubType: int32(enums.FLUID_MANA), SellPrice: 1}
	missing := ShopOffer{ItemID: absent, SubType: int32(enums.FLUID_MANA), SellPrice: 1}
	short := []ShopOffer{water, mana, mana, missing}
	long := append(slices.Clone(short), ShopOffer{SellPrice: -1})
	wildcard := append(slices.Clone(long), ShopOffer{ItemID: bucket, SellPrice: 1})
	for _, tc := range []struct {
		name   string
		offers []ShopOffer
		want   []ShopGoods
	}{
		{"short", short, []ShopGoods{{bucket, 3}, {absent, 0}}},
		{"long", long, []ShopGoods{{bucket, 3}}},
		{"wildcard", wildcard, []ShopGoods{{bucket, 4}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.shopGoods(tc.offers); !slices.Equal(got, tc.want) {
				t.Errorf("Stock=%v, expected %v", got, tc.want)
			}
		})
	}
}

func TestMRShopEquipFluidPurchase(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		const bucket = 2005
		npc := &NPC{states: make(map[uint32]*npcInteraction)}
		p.shop = &shopWindow{npc: npc, offers: []ShopOffer{
			{ItemID: bucket, SubType: int32(enums.FLUID_WATER), BuyPrice: 1},
			{ItemID: bucket, SubType: int32(enums.FLUID_MANA), BuyPrice: 1},
		}}
		calls := 0
		g.Scripts = shopEquipHooks{s.scripts, func(buyer *Player, id uint32, sub, amount uint8, ignoreCap, inBackpacks bool) {
			calls++
			if buyer != p || id != bucket || sub != uint8(enums.FLUID_MANA) || amount != 1 || !ignoreCap || !inBackpacks {
				t.Error("the purchase did not give the arguments to callback")
			}
		}}
		sprite := g.Items.Get(bucket).ClientID
		g.PlayerPurchaseItem(p.id, sprite, uint8(enums.CLIENTFLUID_BROWN_1), 1, false, false)
		if calls != 0 {
			t.Fatal("the store accepted unannounced fluid")
		}
		g.PlayerPurchaseItem(p.id, sprite, uint8(enums.CLIENTFLUID_PURPLE), 0, true, true)
		state := npc.states[p.id]
		if calls != 1 || state == nil || !state.Ignore || !state.InBackpacks {
			t.Fatalf("callbacks = %d, estado = %+v", calls, state)
		}
	})
}

func TestMRShopEquipXMLStackPurchase(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		const arrow = 2544
		bag := mustItem(t, g, 1988, 1)
		g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), bag)
		bag.internalAddThing(mustItem(t, g, 2152, 4))
		state := &npcInteraction{NPCState: NPCState{ItemID: arrow, Amount: 130, Price: 2}}
		g.npcItemAction(nil, p, state, datapack.NpcAction{Kind: datapack.NpcActionBuyItem, StrValue: "|PRICE|"})
		if count, money := p.itemTypeCount(arrow, -1), g.getMoney(cyl{p: p}); count != 130 || money != 140 {
			t.Errorf("Buy XML resulted in %d arrows and %d gold, expected 130 and 140", count, money)
		}
	})
}

func TestMRShopEquipChangeFullBag(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := mustItem(t, g, 1988, 1)
		g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), bag)
		for range bag.ContainerCapacity() - 1 {
			bag.internalAddThing(mustItem(t, g, 2376, 1))
		}
		bag.internalAddThing(mustItem(t, g, 2160, 1))
		p.updateInventoryWeight()
		p.capacity = p.inventoryWt + 5000
		d := cyl{c: bag}
		if g.removeMoney(d, 10001, 0) || g.getMoney(d) != 10000 {
			t.Fatal("an insufficient balance consumed money")
		}
		paid := g.removeMoney(d, 1, 0)
		var floorWorth int64
		for _, it := range p.tile.Items() {
			floorWorth += itemWorth(it)
		}
		if !paid || g.getMoney(d) != 9900 || floorWorth != 99 {
			t.Errorf("Change in backpack=%d, on the floor=%d", g.getMoney(d), floorWorth)
		}
	})
}

func TestMRShopEquipHotkeyTypes(t *testing.T) {
	g, _ := newTestGame(t)
	p := barePlayer(g, "Alice", 1, 0, 0)
	const bucket = 2005
	bag := mustItem(t, g, 1988, 1)
	g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), bag)
	water, mana := mustItem(t, g, bucket, uint16(enums.FLUID_WATER)), mustItem(t, g, bucket, uint16(enums.FLUID_MANA))
	bag.internalAddThing(water)
	bag.internalAddThing(mana)
	rune, ring := mustItem(t, g, 2268, 3), mustItem(t, g, 2164, 1)
	bag.internalAddThing(rune)
	bag.internalAddThing(ring)
	for _, tc := range []struct {
		name  string
		index int32
		want  *Item
	}{{"water", 1, water}, {"mana", 2, mana}, {"rune", 0, rune}, {"ring", 0, ring}} {
		t.Run(tc.name, func(t *testing.T) {
			got, creature := g.internalGetThing(p, pos(0xFFFF, 0, 0), tc.index, uint32(tc.want.Type().ClientID), stackposUse)
			if got != tc.want || creature != nil {
				t.Errorf("Hotkey selected %p, expected %p", got, tc.want)
			}
		})
	}
}

func TestMRShopEquipTradeRejectsBoth(t *testing.T) {
	const arrow, sword, helmet = 2544, 2383, 2459
	for _, tc := range []struct {
		name          string
		rejectRemoval bool
	}{
		{"source refusal", true},
		{"crossed capacity of chosen stack", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Beto", pos(111, 105, 7), 1})
			s.must(func() {
				g, a, b := s.g, s.pl("Alice"), s.pl("Beto")
				a.capacity, b.capacity = 40000, 40000
				bagA := equip(t, g, a, SLOT_BACKPACK, 1988, 1)
				bagB := equip(t, g, b, SLOT_BACKPACK, 1988, 1)
				offerA := mustItem(t, g, sword, 1)
				offerA.attrs.SetInt("uid", 65000)
				bagA.internalAddThing(offerA)
				var offerB, almostFull *Item
				if tc.rejectRemoval {
					offerB = mustItem(t, g, helmet, 1)
					offerB.kind, offerB.ext = kindBed, &itemExt{} // A bed without a house refuses removal.
				} else {
					offerB = mustItem(t, g, arrow, 10)
					almostFull = equip(t, g, a, SLOT_AMMO, arrow, 99)
				}
				bagB.internalAddThing(offerB)

				g.startTrade(a, b, offerA, nil)
				g.startTrade(b, a, offerB, nil)
				before := len(s.scripts.uniqueRemoves)
				g.PlayerAcceptTrade(b.id)
				g.PlayerAcceptTrade(a.id)
				if offerA.parentContainer() != bagA || offerB.parentContainer() != bagB || len(s.scripts.uniqueRemoves) != before ||
					a.trade.phase != tradeNone || b.trade.phase != tradeNone {
					t.Error("the refused exchange moved an item, unregistered your UID or left the exchange open")
				}
				if almostFull != nil && (almostFull.ItemCount() != 99 || offerB.ItemCount() != 10) {
					t.Errorf("the partial exchange left %d and %d arrows", almostFull.ItemCount(), offerB.ItemCount())
				}
			})
		})
	}
}

func TestMRShopEquipTradeCallbacksSeeBothTransfers(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Beto", pos(111, 105, 7), 1})
	s.must(func() {
		g, a, b := s.g, s.pl("Alice"), s.pl("Beto")
		a.capacity, b.capacity = 40000, 40000
		equip(t, g, a, SLOT_BACKPACK, 1988, 1)
		bagB := equip(t, g, b, SLOT_BACKPACK, 1988, 1)
		offerA := equip(t, g, a, SLOT_LEFT, 2383, 1)
		offerB := mustItem(t, g, 2459, 1)
		bagB.internalAddThing(offerB)
		calls := 0
		s.scripts.onDeEquip = func(_ *Player, it *Item, _ Slot, _ bool) bool {
			if it == offerA {
				calls++
				if offerA.HoldingPlayer() != b || offerB.HoldingPlayer() != a {
					t.Error("Disequipment callback saw an incomplete exchange.")
				}
			}
			return true
		}
		g.startTrade(a, b, offerA, nil)
		g.startTrade(b, a, offerB, nil)
		g.PlayerAcceptTrade(b.id)
		g.PlayerAcceptTrade(a.id)
		if calls != 1 || offerA.HoldingPlayer() != b || offerB.HoldingPlayer() != a {
			t.Errorf("incorrectly completed swap, callbacks=%d", calls)
		}
	})
}

func TestMRShopEquipDeathLogoutKeepsUID(t *testing.T) {
	for _, protected := range []bool{false, true} {
		name := "ordinary death"
		if protected {
			name = "prevent loss"
		}
		t.Run(name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				if protected {
					equip(t, g, p, SLOT_NECKLACE, 2173, 1)
				}
				p.health = 0
				calls := 0
				s.scripts.logoutOK = func(force bool) bool {
					calls++
					if !force || p.IsRemoved() || g.CreatureByID(p.id) != &p.Creature || g.PlayerByID(p.id) != p {
						t.Error("The victim's UID stopped solving before the forced callback.")
					}
					return false
				}
				if !g.playerOnDeath(p) || calls != 1 || !p.IsRemoved() {
					t.Errorf("Death with forced callback: calls=%d removed=%t", calls, p.IsRemoved())
				}
			})
		})
	}
}

func TestMRShopEquipDeathLogoutAfterScriptKick(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		p.health = 0
		s.scripts.onDeath = func(v *Creature, _ *Item, _ []DeathEntry) bool {
			v.player.kickPlayer(true, true) // Simulate doRemoveCreature in the Lua death event.
			return true
		}
		calls := 0
		s.scripts.logoutOK = func(force bool) bool {
			calls++
			if !force || g.PlayerByID(p.id) != p || p.IsRemoved() {
				t.Error("logout callback received invalid UID")
			}
			return true
		}
		if !g.playerOnDeath(p) || calls != 1 || !p.IsRemoved() {
			t.Errorf("script kick death: calls=%d removed=%t", calls, p.IsRemoved())
		}
	})
}

func TestMRShopEquipFragWindows(t *testing.T) {
	for _, tc := range []struct {
		name    string
		config  string
		seconds int64
	}{
		{"day", "dailyFragsToRedSkull = 1\nweeklyFragsToRedSkull = 0\n", 86400},
		{"week", "dailyFragsToRedSkull = 0\nweeklyFragsToRedSkull = 1\n", 7 * 86400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := "useFragHandler = true\nuseBlackSkull = true\nmonthlyFragsToRedSkull = 0\n" + tc.config
			s, _ := combatScenario(t, config, cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Beto", pos(111, 105, 7), 1})
			s.must(func() {
				g, p, victim := s.g, s.pl("Alice"), s.pl("Beto")
				clockAt(g, 2_000_000_000)
				now := g.nowSeconds()
				s.store.unjustified = map[uint32][]int64{p.guid: {now - tc.seconds}}
				if !p.addUnjustifiedKill(victim, false) || p.skull != enums.SKULL_NONE {
					t.Errorf("Frag with %d s should be out of the window by now, skull=%d", tc.seconds, p.skull)
				}
				s.store.unjustified[p.guid] = []int64{now - tc.seconds + 1}
				if !p.addUnjustifiedKill(victim, false) || p.skull != enums.SKULL_RED {
					t.Errorf("Frag with %d s still must count, skull=%d", tc.seconds-1, p.skull)
				}
			})
		})
	}
}

func TestMRShopEquipTradeRestoresFirstWhenSecondFails(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Beto", pos(111, 105, 7), 1})
	s.must(func() {
		g, a, b := s.g, s.pl("Alice"), s.pl("Beto")
		a.capacity, b.capacity = 40000, 40000
		bagA := equip(t, g, a, SLOT_BACKPACK, 1988, 1)
		bagB := equip(t, g, b, SLOT_BACKPACK, 1988, 1)
		const arrow = 2544
		stack := mustItem(t, g, arrow, 50)
		offerA := mustItem(t, g, arrow, 12)
		offerA.attrs.SetInt("uid", 65000)
		offerB := mustItem(t, g, 2459, 1)
		bagB.internalAddThing(offerB)
		bagB.internalAddThing(stack)
		bagA.internalAddThing(offerA)
		bagA.internalAddThing(mustItem(t, g, 2376, 1))
		initialOrder := slices.Clone(bagA.Contents())
		b.addContainer(1, bagB)
		interrupted := false
		g.containerUpdated = func(_ *Player, _ uint8, c, _, changed *Item) {
			if c == bagB && changed == stack && !interrupted {
				interrupted = true
				g.removeThing(cyl{c: bagB}, offerB, 1)
				g.addThing(nil, cyl{p: b}, int32(SLOT_HEAD), offerB)
			}
		}
		g.startTrade(a, b, offerA, nil)
		g.startTrade(b, a, offerB, nil)
		before := len(s.scripts.uniqueRemoves)
		g.PlayerAcceptTrade(b.id)
		g.PlayerAcceptTrade(a.id)
		if !interrupted || offerB.parentPlayer() != b || stack.ItemCount() != 50 || !slices.Equal(bagA.Contents(), initialOrder) ||
			offerA.HoldingPlayer() != a || offerA.ItemCount() != 12 || len(s.scripts.uniqueRemoves) != before {
			t.Error("the failure return on the second side left changes in the first offer")
		}
	})
}
