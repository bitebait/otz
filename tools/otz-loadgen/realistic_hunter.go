// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/testclient"
)

const backpackSlot = 3

func (p *realPlayer) backpack() bool {
	if p.game.V.Containers[bagWindow] != nil {
		return true
	}
	item := p.game.V.Inventory[backpackSlot]
	if item == nil {
		return false
	}
	return p.openContainer(bagWindow, func() error {
		return p.game.UseItem(testclient.InventoryPos(backpackSlot), item.ClientID, 0, bagWindow)
	})
}

func (p *realPlayer) openContainer(window uint8, using func() error) bool {
	return p.do("open_container", using, p, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window })
}

func (p *realPlayer) hunt() {
	if !p.backpack() {
		if !p.game.V.Removed {
			p.checkHunter("idle", "unexpected carried stock change", nil)
			p.walk()
		}
		return
	}
	p.hunterBaseline()
	p.checkHunter("idle", "unexpected carried stock change", nil)
	if p.game.V.Removed {
		return
	}
	stats := p.game.V.Stats
	if stats.MaxHealth != 0 && uint32(stats.Health)*4 < uint32(stats.MaxHealth)*3 {
		if p.step%2 == 0 && p.potion() {
			return
		}
		p.do("heal", func() error { return p.game.Say(enums.SPEAK_SAY, "exura") }, p, func(e testclient.Event) bool {
			return e.Stats != nil && e.Stats.Health > stats.Health && e.Stats.Mana < stats.Mana
		})
		return
	}
	if p.step%4 == 1 && p.loot() {
		return
	}
	if id := p.monster(true); p.step%4 != 0 && id != 0 {
		p.hit(id)
		return
	}
	p.walk()
}

func (p *realPlayer) checkHunter(stage, note string, expected stock) {
	if p.game.V.Containers[bagWindow] == nil {
		if p.game.V.Inventory[backpackSlot] == nil && p.hunterStock != nil {
			gold, items := p.carried().after(p.hunterStock).split(p.r.catalog)
			wantGold, wantItems := expected.split(p.r.catalog)
			p.reconcile(ledgerMismatch{
				Action: "hunter", Stage: stage, Note: "equipped backpack missing",
				GoldDelta: gold, ItemDelta: items, WantGold: wantGold, WantItems: wantItems,
			}, true)
			p.hunterStock = nil
		}
		return
	}
	now := p.carried()
	if p.hunterStock != nil {
		p.compare("hunter", stage, note, now.after(p.hunterStock), expected)
	}
	p.hunterStock = now
}

func (p *realPlayer) hunterDeath() {
	p.r.action("death", false, true, 0)
	p.dead = true
	p.deathStock = p.hunterStock
	p.hunterStock = nil
}

func (p *realPlayer) hunterBaseline() {
	if p.deathStock == nil {
		return
	}
	gold, lost := p.deathStock.after(p.carried()).split(p.r.catalog)
	p.r.mu.Lock()
	l := &p.r.result.Conservation
	unexpectedGain := gold < 0
	l.DeathGold += max(gold, 0)
	delta, want := make(stock, len(lost)), make(stock, len(lost))
	for id, n := range lost {
		delta[id] = -n
		if n < 0 {
			unexpectedGain = true
		} else {
			l.DeathLosses[id] += n
			want[id] = -n
		}
	}
	if unexpectedGain {
		l.HunterMismatch++
		p.setFirstMismatch(l, ledgerMismatch{
			Action: "hunter_respawn", Stage: "backpack", Note: "unexpected gain on respawn",
			GoldDelta: -gold, WantGold: -max(gold, 0), ItemDelta: delta, WantItems: want,
		})
	}
	p.r.mu.Unlock()
	p.deathStock = nil
}

func (p *realPlayer) settleHunter(name string, send func() error, match func(testclient.Event, stock) bool, observe func(), expected func(bool, stock) (stock, string)) bool {
	v := p.game.V
	equipment := v.Inventory
	var observed stock
	capture := func(events []testclient.Event) {
		if observe != nil {
			observe()
		}
		if v.Containers[bagWindow] != nil {
			observed = p.carried()
			if v.Removed {
				// The death frame can clear dropped equipment before 0x28.
				for _, e := range events {
					if e.Op == 0x79 && e.Slot != backpackSlot && e.Slot < len(equipment) {
						if item := equipment[e.Slot]; item != nil && v.Inventory[e.Slot] == nil {
							observed[item.ClientID] += quantity(*item, p.r.catalog)
							equipment[e.Slot] = nil
						}
					}
				}
			}
		} else if slices.ContainsFunc(events, func(e testclient.Event) bool {
			switch e.Op {
			case 0x78:
				return e.Slot != backpackSlot
			case 0x79:
				return e.Slot != backpackSlot && !v.Removed
			default:
				return containerChange(bagWindow)(e)
			}
		}) {
			observed = nil
		}
		equipment = v.Inventory
	}
	capture(nil)
	success := p.do(name, send, p, func(e testclient.Event) bool { return match(e, observed) }, capture)
	p.settle(capture)
	delta, note := expected(success, observed)
	if !p.game.V.Removed {
		if v.Containers[bagWindow] == nil {
			p.failure("hunter_action_stock_unobservable", name, errors.New("carried stock could not be read after the action"))
		}
		p.checkHunter(name, note, delta)
		return success
	}
	if p.hunterStock == nil {
		return success
	}
	if observed == nil {
		p.failure("hunter_death_stock_unobservable", name, errors.New("carried stock at death could not be reconstructed"))
	} else {
		p.compare("hunter", name, note, observed.after(p.hunterStock), delta)
	}
	// Preserve only confirmed action changes in the respawn comparison.
	if success {
		p.hunterStock.add(delta, 1)
	}
	return success
}

func (p *realPlayer) potion() bool {
	for _, pair := range [][2]uint16{{7618, 7636}, {8704, 7636}, {7588, 7634}, {7591, 7635}, {8473, 7635}} {
		potion := p.r.catalog.Get(int32(pair[0]))
		if potion == nil || potion.ID == 0 {
			continue
		}
		id := potion.ClientID
		before := p.carried()
		if before[id] == 0 {
			continue
		}
		empty := p.r.catalog.Get(int32(pair[1]))
		if empty == nil || empty.ID == 0 {
			continue
		}
		return p.settleHunter("potion", func() error {
			return p.game.UseBattleWindow(testclient.HotkeyPos, id, 0, p.game.V.Self)
		}, func(e testclient.Event, observed stock) bool {
			return inventoryChange(e) && observed != nil && observed[id] < before[id] && observed[empty.ClientID] > before[empty.ClientID]
		}, nil, func(success bool, observed stock) (stock, string) {
			if success {
				p.r.mu.Lock()
				p.r.result.Conservation.Potions++
				p.r.mu.Unlock()
			}
			var delta stock
			if observed != nil && observed[id] < before[id] {
				delta = stock{id: -1, empty.ClientID: 1}
			}
			return delta, "potion and empty vial exchange"
		})
	}
	return false
}

func (p *realPlayer) loot() bool {
	c := p.lootContainer()
	if c == nil {
		return false
	}
	for i, it := range c.Items {
		typ := itemType(p.r.catalog, it.ClientID)
		if typ == nil || typ.IsContainer() {
			continue
		}
		return p.takeLoot(c, i, it, typ.ID)
	}
	_ = p.game.CloseContainer(lootWindow)
	return false
}

func (p *realPlayer) lootContainer() *testclient.Container {
	if p.game.V.Containers[lootWindow] == nil {
		spot, sprite, found := p.terrainItem(func(t *testclient.Item) bool {
			desc := itemType(p.r.catalog, t.ClientID)
			return desc != nil && desc.IsContainer() && (desc.CorpseType != enums.RACE_NONE || strings.Contains(strings.ToLower(desc.Name), "dead "))
		})
		if !found || !p.openContainer(lootWindow, func() error { return p.game.UseAt(spot, sprite, lootWindow) }) {
			return nil
		}
	}
	return p.game.V.Containers[lootWindow]
}

func (p *realPlayer) takeLoot(c *testclient.Container, slot int, it testclient.Item, itemID uint16) bool {
	source := p.lootSourceCount(c, it.ClientID)
	count := quantity(it, p.r.catalog)
	before := p.carried()
	var removed int64
	return p.settleHunter("loot", func() error {
		return p.game.ThrowFromContainer(lootWindow, slot, containerAppend(bagWindow), uint8(count))
	}, func(e testclient.Event, observed stock) bool {
		return (containerChange(lootWindow)(e) || inventoryChange(e)) &&
			observed != nil && removed > 0 && observed[it.ClientID] > before[it.ClientID]
	}, func() {
		// A closed window still holds the source changes that preceded its close.
		if current := p.game.V.Containers[lootWindow]; current != nil {
			c = current
		}
		removed = source - p.lootSourceCount(c, it.ClientID)
	}, func(success bool, observed stock) (stock, string) {
		if observed == nil {
			return nil, "carried stock unobservable"
		}
		gained := observed[it.ClientID] - before[it.ClientID]
		allowed := min(max(gained, 0), count, max(removed, 0))
		note := fmt.Sprintf("item %d, requested %d, source decreased by %d", itemID, count, removed)
		if allowed == 0 {
			return nil, note
		}
		expected := stock{it.ClientID: allowed}
		if success {
			gold, other := expected.split(p.r.catalog)
			p.r.mu.Lock()
			p.r.result.Conservation.LootGold += gold
			p.r.result.Conservation.LootItems.add(other, 1)
			p.r.mu.Unlock()
		}
		return expected, note
	})
}

func (p *realPlayer) lootSourceCount(c *testclient.Container, sprite uint16) int64 {
	var total int64
	for _, item := range c.Items {
		if item.ClientID == sprite {
			total += quantity(item, p.r.catalog)
		}
	}
	return total
}
