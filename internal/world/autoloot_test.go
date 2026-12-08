// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
)

const autolootEnabledConfig = "autoLootEnabled = true\nfreePremium = false\n"
const autolootStorageKey = 9000000

func TestAutoLootConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.lua")
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ key, value string }{
		{"autoLootMoneyIds", `"0"`}, {"autoLootMoneyIds", `"65536"`}, {"autoLootMaxItems", "41"},
		{"autoLootMaxItemsPremium", "9"}, {"autoLootStorageKey", "10000000"},
		{"autoLootStorageKey", "2147483648"}, {"maxAbsorbPercent", "1.5"},
		{"forbiddenNames", "true"}, {"modifyDamageInK", "1"},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			write(autolootEnabledConfig + "useMaxAbsorbAll = true\n" + tc.key + " = " + tc.value)
			if _, err := config.Load(path); err == nil || !strings.Contains(err.(*config.LoadError).Detail(), tc.key) {
				t.Fatalf("expected an error identifying %s, got %v", tc.key, err)
			}
		})
	}
	write(`autoLootMoneyIds = 42
maxAbsorbPercent = -4`)
	stock, err := config.Load(path)
	if err != nil || stock.AutoLootEnabled() || stock.AutoLoot().MaxItems != 10 || stock.AutoLoot().MaxItemsPremium != 20 {
		t.Fatalf("stock config: %v %v", stock, err)
	}
	write(autolootEnabledConfig + `autoLootMoneyIds = " 2148,, 2152, 2148 "
autoLootMaxItems = 10
autoLootMaxItemsPremium = 20
autoLootStorageKey = 9000000
forbiddenNames = " StaFF, staff,  "
maxAbsorbPercent = 0
useMaxAbsorbAll = true`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range config.Validate(cfg) {
		if strings.HasPrefix(diagnostic.Key, "autoLoot") {
			t.Errorf("unexpected config diagnostic: %+v", diagnostic)
		}
	}
	opts := cfg.AutoLoot()
	if !slices.Equal(opts.MoneyIDs, []uint16{2148, 2152}) || !slices.Equal(opts.ForbiddenNames, []string{"staff"}) {
		t.Errorf("parsed config: %+v", opts)
	}
	opts.MoneyIDs[0] = 1
	write("autoLootEnabled = false")
	reloaded, err := cfg.Reload()
	if err != nil || !reloaded.AutoLootEnabled() || !slices.Equal(reloaded.AutoLoot().MoneyIDs, []uint16{2148, 2152}) {
		t.Fatalf("reload did not retain the startup options: %v", err)
	}
	g := &Game{Config: cfg, Items: realCatalog(t)}
	if err := g.ValidateAutoLootConfig(); err != nil {
		t.Fatal(err)
	}
	g.Config = testConfig(t, autolootEnabledConfig+`autoLootMoneyIds = "65535"`)
	if err := g.ValidateAutoLootConfig(); err == nil || !strings.Contains(err.Error(), "autoLootMoneyIds") {
		t.Fatalf("catalog validation: %v", err)
	}
}

func TestAutoLootMaximumList(t *testing.T) {
	s, _ := combatScenario(t, autolootEnabledConfig+"autoLootMaxItems = 40\nautoLootMaxItemsPremium = 40", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		var candidates []uint16
		g.Items.ForEach(func(item *items.ItemType) {
			if item.ID >= 100 && len(candidates) < 41 {
				candidates = append(candidates, item.ID)
			}
		})
		if len(candidates) != 41 {
			t.Errorf("fixture supplies %d item IDs", len(candidates))
			return
		}
		for _, id := range candidates[:40] {
			if !p.AutoLootAdd(id) {
				t.Errorf("could not add item %d", id)
			}
		}
		if !p.AutoLootSetEnabled(true) || p.AutoLootAdd(candidates[40]) || !p.AutoLootAdd(candidates[0]) {
			t.Error("maximum list allowed a new entry or rejected an idempotent change")
		}
		active, ids, ok := p.AutoLootGet()
		raw, exists := p.Storage(autolootStorageKey)
		if !ok || !active || !slices.Equal(ids, candidates[:40]) || !exists || len(raw) > 255 {
			t.Errorf("stored profile: enabled=%t list=%v storage=%q", active, ids, raw)
		}
	})
}

func TestAutoLootStorageAndTalkAction(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	on := testConfig(t, autolootEnabledConfig+"autoLootMaxItems = 1\nautoLootMaxItemsPremium = 2")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		if g.TalkFunction("autoloot", &p.Creature, AutoLootTalkAction, "on") || g.AutoLootAdd(p.id, arrowsID) {
			t.Error("stock profile exposed AutoLoot")
		}
		g.Config = on
		start := len(cl["Alice"].events())
		if active, ids, ok := g.AutoLootGet(p.id); !ok || active || len(ids) != 0 {
			t.Errorf("initial state: %v %v %v", active, ids, ok)
		}
		if !g.TalkFunction("autoloot", &p.Creature, AutoLootTalkAction, "on") ||
			!g.TalkFunction("autoloot", &p.Creature, AutoLootTalkAction, "add 2544") ||
			!g.TalkFunction("autoloot", &p.Creature, AutoLootTalkAction, "list") {
			t.Error("enabled native did not handle its command")
		}
		if !g.AutoLootAdd(p.id, bootsID) || g.AutoLootAdd(p.id, 65535) || g.AutoLootAdd(p.id, 0) ||
			!g.AutoLootAdd(p.id, arrowsID) || g.AutoLootAdd(p.id, bagID) {
			t.Error("add did not enforce valid IDs, idempotence and the premium limit")
		}
		_, ids, _ := g.AutoLootGet(p.id)
		if !slices.Equal(ids, []uint16{arrowsID, bootsID}) {
			t.Errorf("insertion order: %v", ids)
		}
		ids[0] = 0
		if value, _ := p.Storage(autolootStorageKey); value != "al1|1|2544,2195" {
			t.Errorf("persistent format: %q", value)
		}
		wantEvents(t, "private feedback", only(since(cl["Alice"], start), "text:"),
			[]string{"text:0x1b:AutoLoot is on.", "text:0x1b:AutoLoot item list updated.", "text:0x1b:AutoLoot is on. Items: 2544."})
		if !g.AutoLootRemove(p.id, arrowsID) {
			t.Error("remove failed")
		}
		if !g.AutoLootRemove(p.id, arrowsID) {
			t.Error("repeat remove failed")
		}
		if !g.AutoLootAdd(p.id, arrowsID) {
			t.Error("re-add failed")
		}
		p.premiumDays = 0
		if g.AutoLootAdd(p.id, bagID) {
			t.Error("downgraded player extended over-limit list")
		}
		if !g.logoutPlayer(p, false, true) {
			t.Error("logout failed")
		}
		if _, _, ok := g.AutoLootGet(p.id); ok {
			t.Error("removed player still readable")
		}
	})
	s.login("Alice", 4)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		if p == nil {
			t.Error("relogin did not restore player")
			return
		}
		if active, ids, ok := g.AutoLootGet(p.id); !ok || !active || !slices.Equal(ids, []uint16{bootsID, arrowsID}) {
			t.Errorf("relogin state: %v %v %v", active, ids, ok)
		}
		for _, raw := range []string{"datapack storage", "al1|2|2544", "al1|1|2544,2544", "al1|0|0", "al1|1|2,"} {
			p.SetStorage(autolootStorageKey, raw)
			if enabled, ids, ok := g.AutoLootGet(p.id); ok || enabled || ids != nil ||
				g.AutoLootSetEnabled(p.id, false) || g.AutoLootAdd(p.id, arrowsID) || g.AutoLootRemove(p.id, arrowsID) {
				t.Errorf("unexpected access to incompatible storage %q", raw)
			}
			if got, _ := p.Storage(autolootStorageKey); got != raw {
				t.Errorf("overwrote incompatible storage %q with %q", raw, got)
			}
		}
	})
}

func makeMonsterLoot(id, amount uint16, children ...datapack.MonsterLoot) datapack.MonsterLoot {
	return datapack.MonsterLoot{IDs: []uint16{id}, Chance: 100000, Count: amount, SubType: -1,
		ActionID: -1, UniqueID: -1, Children: children}
}

func fillInventoryExceptBackpack(t *testing.T, g *Game, p *Player) {
	t.Helper()
	for slot := SLOT_FIRST; slot < SLOT_LAST; slot++ {
		if slot != SLOT_BACKPACK && p.inventory[slot] == nil {
			g.addThing(&p.Creature, cyl{p: p}, int32(slot), mustItem(t, g, bootsID, 0))
		}
	}
}

func TestAutoLootDeathPartialStackAndFullBag(t *testing.T) {
	s, cl := moveScenario(t)
	enabled := testConfig(t, autolootEnabledConfig+`autoLootMoneyIds = "2148"`)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = enabled
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		bag.ext.containerLimit = 1
		inventory := mustItem(t, g, arrowsID, 99)
		bag.internalAddThing(inventory)
		fillInventoryExceptBackpack(t, g, p)
		g.AutoLootAdd(p.id, arrowsID)
		g.AutoLootSetEnabled(p.id, true)
		rolls := 0
		g.MonsterRandom = func(lo, hi int32) int32 {
			rolls++
			if hi == 100000 {
				return 29
			}
			return lo
		}
		typ := &datapack.MonsterType{Name: "Rat", NameDescription: "a rat", LookCorpse: 5964,
			LootMessage: datapack.MonsterLootMsgPlayer, Loot: []datapack.MonsterLoot{
				makeMonsterLoot(arrowsID, 100), makeMonsterLoot(2148, 100),
			}}
		m := g.newMonster(typ)
		corpse := g.monsterCorpse(m, []deathEntry{{killer: &p.Creature}})
		g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(corpse)
		start := len(cl["Alice"].events())
		g.monsterDropLoot(m, corpse)
		if inventory.ItemCount() != 100 || len(corpse.Contents()) != 2 ||
			corpse.Contents()[0].ID != 2148 || corpse.Contents()[0].ItemCount() != 30 ||
			corpse.Contents()[1].ID != arrowsID || corpse.Contents()[1].ItemCount() != 29 || rolls != 2 {
			t.Errorf("inventory=%d corpse=%v rolls=%d", inventory.ItemCount(), corpse.Contents(), rolls)
		}
		wantEvents(t, "loot before collection", only(since(cl["Alice"], start), "text:"),
			[]string{fmt.Sprintf("text:%#x:Loot of a rat: 30 gold coins, 30 arrows.", g.cfgNum(config.LootMessageType))})
	})
}

func TestAutoLootCapacityAndStackMetadata(t *testing.T) {
	s, _ := moveScenario(t)
	cfg := testConfig(t, autolootEnabledConfig+"useCapacity = true")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = cfg
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		fillInventoryExceptBackpack(t, g, p)
		p.updateInventoryWeight()
		corpse := mustItem(t, g, 5964, 0)
		g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(corpse)
		plain := mustItem(t, g, arrowsID, 10)
		marked := mustItem(t, g, arrowsID, 10)
		marked.SetActionID(4401)
		marked.SetDuration(500)
		corpse.internalAddThing(plain)
		corpse.internalAddThing(marked)
		weight := float64(plain.Type().Weight)
		if weight == 0 {
			t.Error("capacity fixture requires a stack with weight")
			return
		}
		p.capacity = p.inventoryWt + 3.5*weight
		g.moveAutoLootItem(p, corpse, marked)
		g.moveAutoLootItem(p, corpse, plain)
		if marked.parentContainer() != corpse || marked.ItemCount() != 10 || plain.ItemCount() != 7 ||
			len(bag.Contents()) != 1 || bag.Contents()[0].ItemCount() != 3 {
			t.Error("capacity did not conserve both source stacks")
			return
		}
		p.capacity = p.inventoryWt + 100*weight
		g.moveAutoLootItem(p, corpse, marked)
		if slice := bag.Contents(); len(slice) != 2 || slice[0] != marked || slice[1].ItemCount() != 3 ||
			marked.ActionID() != 4401 || marked.Duration() != 500 || marked.ItemCount() != 10 {
			t.Error("stack lost identity, attributes or duration")
		}
	})
}

func TestAutoLootSilentNestedAndPremiumDowngrade(t *testing.T) {
	s, cl := moveScenario(t)
	cfg := testConfig(t, autolootEnabledConfig+`autoLootMoneyIds = "2148"
autoLootMaxItems = 2
autoLootMaxItemsPremium = 3`)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Config = cfg
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		fillInventoryExceptBackpack(t, g, p)
		g.AutoLootSetEnabled(p.id, true)
		if !g.AutoLootAdd(p.id, arrowsID) || !g.AutoLootAdd(p.id, bagID) || !g.AutoLootAdd(p.id, bootsID) {
			t.Error("premium fixture could not add its list")
			return
		}
		p.premiumDays = 0
		g.MonsterRandom = func(lo, _ int32) int32 { return lo }
		custom := makeMonsterLoot(arrowsID, 100)
		custom.ActionID = 4400
		typ := &datapack.MonsterType{Name: "Rat", LookCorpse: 5964, LootMessage: 0,
			Loot: []datapack.MonsterLoot{makeMonsterLoot(bagID, 1, makeMonsterLoot(2148, 100), custom), makeMonsterLoot(bootsID, 1)}}
		m := g.newMonster(typ)
		corpse := g.monsterCorpse(m, []deathEntry{{killer: &p.Creature}})
		g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(corpse)
		start := len(cl["Alice"].events())
		g.monsterDropLoot(m, corpse)
		if len(bag.Contents()) != 2 || len(corpse.Contents()) != 2 {
			t.Errorf("bag=%v corpse=%v", bag.Contents(), corpse.Contents())
			return
		}
		money, arrow := bag.Contents()[0], bag.Contents()[1]
		if arrow.ID != arrowsID || arrow.ActionID() != 4400 || money.ID != 2148 ||
			corpse.Contents()[0].ID != bootsID || corpse.Contents()[1].ID != bagID ||
			len(corpse.Contents()[1].Contents()) != 0 {
			t.Errorf("unexpected loot transfer: bag=%v corpse=%v", bag.Contents(), corpse.Contents())
		}
		if len(only(since(cl["Alice"], start), "text:")) != 0 {
			t.Error("silent loot emitted text")
		}
		for name, guid := range map[string]uint32{"different owner": s.pl("Bob").guid, "missing owner": 90000, "no owner": 0, "incompatible storage": p.guid} {
			corpse := g.monsterCorpse(m, nil)
			corpse.attrs.SetInt("corpseowner", int32(guid))
			g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(corpse)
			if name == "incompatible storage" {
				p.SetStorage(autolootStorageKey, "other service")
			}
			g.monsterDropLoot(m, corpse)
			if len(corpse.Contents()) != 2 || len(corpse.Contents()[1].Contents()) != 2 || len(bag.Contents()) != 2 {
				t.Errorf("%s caused collection", name)
			}
		}
	})
}
