// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"maps"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/testclient"
)

type stock map[uint16]int64

func (s stock) add(other stock, sign int64) {
	for id, n := range other {
		s[id] += n * sign
		if s[id] == 0 {
			delete(s, id)
		}
	}
}

func (s stock) after(before stock) stock {
	out := maps.Clone(s)
	out.add(before, -1)
	return out
}

// lossBeyond reports a carried decrease the action did not expect.
// An extra gain is not a loss: the caller still compares it.
func lossBeyond(got, expected stock) bool {
	for id, n := range got {
		if n < expected[id] {
			return true
		}
	}
	return false
}

// coveredByDeath is a stock change whose only surprise is items that left.
// Those items are the corpse drop, including a deeper loss of an item the
// action already expected to spend. A missing expected gain is still a mismatch.
func coveredByDeath(got, expected stock) bool {
	for id, n := range expected {
		if n > 0 && n > got[id] {
			return false
		}
	}
	for id, n := range got {
		if n > expected[id] {
			return false
		}
	}
	return true
}

func quantity(item testclient.Item, catalog *items.Catalog) int64 {
	if it := itemType(catalog, item.ClientID); it != nil && it.Stackable {
		return int64(item.Count)
	}
	return 1
}

func itemType(c *items.Catalog, id uint16) *items.ItemType {
	if c == nil {
		return nil
	}
	t := c.ByClientID(int32(id))
	if t.ID == 0 {
		return nil
	}
	return t
}

func (p *realPlayer) stock(windows ...int) stock {
	result := make(stock)
	for _, window := range windows {
		if c := p.game.V.Containers[uint8(window)]; c != nil {
			for _, i := range c.Items {
				result[i.ClientID] += quantity(i, p.r.catalog)
			}
		}
	}
	return result
}

func (p *realPlayer) carried() stock {
	out := p.stock(bagWindow)
	for slot, item := range p.game.V.Inventory {
		if slot != backpackSlot && item != nil {
			out[item.ClientID] += quantity(*item, p.r.catalog)
		}
	}
	return out
}

func (s stock) split(catalog *items.Catalog) (int64, stock) {
	var gold int64
	other := make(stock, len(s))
	for id, count := range s {
		if t := itemType(catalog, id); t != nil {
			if t.Worth != 0 {
				gold += int64(t.Worth) * count
				continue
			}
			id = t.ID
		}
		other[id] += count
		if other[id] == 0 {
			delete(other, id)
		}
	}
	return gold, other
}

type ledger struct {
	FirstMismatch     *ledgerMismatch  `json:"first_mismatch,omitempty"`
	GoldMismatch      int              `json:"gold_delta_mismatch"`
	ItemMismatch      int              `json:"item_delta_mismatch"`
	TradeGoldMismatch int              `json:"trade_gold_mismatch"`
	TradeItemMismatch int              `json:"trade_item_mismatch"`
	DepotMismatch     int              `json:"depot_move_mismatch"`
	BankGoldMismatch  int              `json:"bank_gold_mismatch"`
	BankItemMismatch  int              `json:"bank_item_mismatch"`
	NPCMismatch       int              `json:"npc_trade_mismatch"`
	NPCGoldMismatch   int              `json:"npc_gold_mismatch"`
	NPCItemMismatch   int              `json:"npc_item_mismatch"`
	HunterMismatch    int              `json:"hunter_unexpected_mismatch"`
	Mismatches        []ledgerMismatch `json:"mismatches,omitempty"`
	MismatchesOmitted int              `json:"mismatches_omitted,omitempty"`
	NetNPCGold        int64            `json:"net_npc_gold"`
	NetNPCItems       stock            `json:"net_npc_items"`
	LootItems         stock            `json:"loot_items"`
	LootGold          int64            `json:"loot_gold"`
	Potions           int64            `json:"potions_consumed"`
	DeathLosses       stock            `json:"death_losses"`
	DeathGold         int64            `json:"death_gold"`
}

// maxMismatches bounds the diagnostic list. Counters stay complete past the cap.
const maxMismatches = 64

type ledgerMismatch struct {
	Action       string  `json:"action"`
	Stage        string  `json:"stage"`
	Character    string  `json:"character"`
	Player       string  `json:"player,omitempty"`
	Item         uint16  `json:"item,omitempty"`
	Delta        int64   `json:"delta,omitempty"`
	AtSeconds    float64 `json:"at_seconds"`
	Dead         bool    `json:"dead"`
	SessionLogin int     `json:"session_login,omitempty"`
	GoldDelta    int64   `json:"gold_delta"`
	WantGold     int64   `json:"want_gold"`
	ItemDelta    stock   `json:"item_delta"`
	WantItems    stock   `json:"want_items"`
	Note         string  `json:"note"`
}

func (l *ledger) finish() {
	l.GoldMismatch = l.TradeGoldMismatch + l.BankGoldMismatch + l.NPCGoldMismatch
	l.ItemMismatch = l.TradeItemMismatch + l.DepotMismatch + l.BankItemMismatch + l.NPCItemMismatch + l.HunterMismatch
}

func (l *ledger) clean() bool {
	return l.GoldMismatch == 0 && l.ItemMismatch == 0
}

func (p *realPlayer) compare(action, stage, note string, delta, expected stock) {
	gold, nonGold := delta.split(p.r.catalog)
	wantGold, wantItems := expected.split(p.r.catalog)
	wrongSprite := action == "hunter" && stage == "loot" && !maps.Equal(delta, expected)
	if wrongSprite && gold == wantGold && maps.Equal(nonGold, wantItems) {
		note = fmt.Sprintf("%s (client IDs: got %v, want %v)", note, delta, expected)
	}
	p.reconcile(ledgerMismatch{
		Action: action, Stage: stage, Note: note, GoldDelta: gold, ItemDelta: nonGold, WantGold: wantGold, WantItems: wantItems,
	}, wrongSprite)
}

func (p *realPlayer) setFirstMismatch(l *ledger, m ledgerMismatch) {
	m.Character = p.account.character
	m.Player = p.account.character
	m.AtSeconds = time.Since(p.r.start).Seconds()
	m.Dead = p.dead || p.game != nil && p.game.V.Removed
	m.SessionLogin = p.logins
	m.ItemDelta = maps.Clone(m.ItemDelta)
	m.WantItems = maps.Clone(m.WantItems)
	if len(m.ItemDelta) == 1 {
		for id, n := range m.ItemDelta {
			m.Item = id
			m.Delta = n
		}
	}
	if l.FirstMismatch == nil {
		first := m
		l.FirstMismatch = &first
	}
	if len(l.Mismatches) < maxMismatches {
		l.Mismatches = append(l.Mismatches, m)
	} else {
		l.MismatchesOmitted++
	}
}

func (p *realPlayer) recordMismatch(m ledgerMismatch) {
	p.r.mu.Lock()
	defer p.r.mu.Unlock()
	p.setFirstMismatch(&p.r.result.Conservation, m)
}

func (p *realPlayer) reconcile(m ledgerMismatch, forceMismatch bool) {
	wrongGold, wrongItems := m.GoldDelta != m.WantGold, !maps.Equal(m.ItemDelta, m.WantItems)
	r := p.r
	r.mu.Lock()
	defer r.mu.Unlock()
	l := &r.result.Conservation
	if wrongGold || wrongItems || forceMismatch {
		p.setFirstMismatch(l, m)
	}
	switch m.Action {
	case "trade":
		if wrongGold {
			l.TradeGoldMismatch++
		}
		if wrongItems {
			l.TradeItemMismatch++
		}
	case "depot":
		if wrongGold || wrongItems {
			l.DepotMismatch++
		}
	case "bank":
		if wrongGold {
			l.BankGoldMismatch++
		}
		if wrongItems {
			l.BankItemMismatch++
		}
	case "npc":
		if wrongGold || wrongItems {
			l.NPCMismatch++
		}
		if wrongGold {
			l.NPCGoldMismatch++
		}
		if wrongItems {
			l.NPCItemMismatch++
		}
		l.NetNPCGold += m.WantGold
		l.NetNPCItems.add(m.WantItems, 1)
	case "hunter":
		if wrongGold || wrongItems || forceMismatch {
			l.HunterMismatch++
		}
	}
}
