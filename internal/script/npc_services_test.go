// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

func TestNPCServiceBindings(t *testing.T) {
	w, base, a, _, _, _ := newNPCFixture(t)
	host := &npcServiceTestHost{npcTestHost: base}
	w.host.testNPCHost = host
	runNPCProbe(t, w, a, `
		local p = 268435457
		assert(not getPlayerBlessing(p, 65536) and not doPlayerAddBlessing(p, 65536))
		assert(not getPlayerBlessing(p, 65539) and doPlayerAddBlessing(p, 65539))
		assert(getPlayerBlessing(p, 3) and not doPlayerAddBlessing(p, 3))
		assert(getPlayerPromotionLevel(p) == 0 and setPlayerPromotionLevel(p, -1))
		assert(getPlayerPromotionLevel(p) == 4294967295)
		assert(doPlayerSetVocation(p, 4294967300) and getPlayerVocation(p) == 4)
		assert(not doPlayerSetTown(p, -1) and doPlayerSetTown(p, 4294967297) and getPlayerTown(p) == 1)
		assert(canPlayerWearOutfitId(p, 10) and canPlayerWearOutfit(p, 149))
		assert(not canPlayerWearOutfitId(p, 10, 1) and not canPlayerWearOutfit(p, 149, 2))
		assert(not doPlayerAddOutfitId(p, 149, 1) and not doPlayerAddOutfit(p, 10, 2))
		assert(doPlayerAddOutfitId(p, 4294967306, 4294967297) and canPlayerWearOutfit(p, 149, 1))
		assert(doPlayerAddOutfit(p, 4294967445, 2) and canPlayerWearOutfitId(p, 10, 3))
	`)
	if host.blessing != 3 || host.promoted != ^uint32(0) || host.addons != 3 {
		t.Fatalf("received values: blessing %d, promotion %d, addons %d", host.blessing, host.promoted, host.addons)
	}
}

func TestNPCOriginalServices(t *testing.T) {
	w, base, npc, _, p, _ := newNPCFixture(t)
	host := &npcServiceTestHost{npcTestHost: base, defs: make(map[*world.NPC]*datapack.NpcType)}
	w.host.testNPCHost = host
	w.p.level = 20
	w.p.premiumDays = 10
	w.p.itemCount = map[uint16]uint32{5897: 50, 5896: 50}
	w.p.pos = position.Position{X: 1}
	w.host.removeMoneyOK = true
	w.host.spectators = []Creature{w.host.wrapped[&npc.Creature], w.p}
	opts := datapack.NpcOptions{DataDir: w.d.DataDir, ModsDir: w.d.ModsDir}
	talk := func(key string, words ...string) {
		t.Helper()
		def, _, err := datapack.LoadNpcByName(key, opts)
		if err != nil {
			t.Fatal(err)
		}
		w.log.Reset()
		host.defs[npc] = def
		if !w.hooks.LoadNPC(npc, def) {
			t.Fatal(w.log.String())
		}
		for _, word := range words {
			w.hooks.OnNPCSay(npc, &p.Creature, enums.SPEAK_PRIVATE_PN, word)
		}
		if w.log.Len() != 0 {
			t.Fatalf("%s: %s", key, w.log.String())
		}
	}
	talk("Alice", "hi", "first bless", "yes")
	if host.blessing != 1 || !slices.Contains(w.host.calls, "RemoveMoney(268435457,2000)") {
		t.Fatalf("Alice: blessing %d, operations %v, speech %v", host.blessing, w.host.calls, host.speech)
	}
	talk("The Forgotten King", "hi", "promot", "yes")
	if host.promoted != 1 || !slices.Contains(w.host.calls, "RemoveMoney(268435457,20000)") {
		t.Fatalf("The Forgotten King: promotion %d, operations %v, speech %v", host.promoted, w.host.calls, host.speech)
	}
	talk("Varkhal", "hi", "druid paws", "yes")
	if host.addons != 1 || !slices.Contains(host.remove, npcTestRemove{5897, 50, -1, false}) ||
		!slices.Contains(host.remove, npcTestRemove{5896, 50, -1, false}) {
		t.Fatalf("Varkhal: addons %d, removals %v, speech %v", host.addons, host.remove, host.speech)
	}
	talk("The Oracle", "hi", "yes", "varak", "druid", "yes")
	if w.p.vocation != 2 || w.p.town != 1 || len(w.host.teleports) != 1 {
		t.Fatalf("The Oracle: vocation %d, town %d, teleport %v, speech %v", w.p.vocation, w.p.town, w.host.teleports, host.speech)
	}

	talk("XML82Example", "hi", "trade")
	shop := host.shops[w.p.ID()]
	if !slices.ContainsFunc(shop.offers, func(offer world.ShopOffer) bool {
		return offer.ItemID == 2455 && offer.BuyPrice == 360 && offer.SellPrice == 150
	}) {
		t.Fatalf("XML82Example: offer = %+v", shop.offers)
	}
	w.p.money = 360
	w.hooks.OnNPCShop(npc, shop.buy, p, 2455, 1, 1, false, false)
	w.hooks.OnNPCShop(npc, shop.sell, p, 2455, 1, 1, false, false)
	if !slices.Contains(w.host.calls, "RemoveMoney(268435457,360)") ||
		!slices.Contains(w.host.calls, "AddMoney(268435457,150)") ||
		!slices.Contains(host.remove, npcTestRemove{2455, 1, 1, false}) ||
		!slices.ContainsFunc(w.host.added, func(item addedItem) bool { return item.id == 2455 && item.count == 1 }) ||
		w.log.Len() != 0 {
		t.Fatalf("XML82Example: items %v, removals %v, operations %v\n%s", w.host.added, host.remove, w.host.calls, w.log.String())
	}
}
