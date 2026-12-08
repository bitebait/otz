// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"
)

func newLinkedBankTransferPlayers(t testing.TB, linkCount int) (*Game, *Player, *Player) {
	t.Helper()
	g := NewGame(nil, nil)
	g.Config = testConfig(t, "bankSystem = true\n")
	g.SetPersistence(newFakeStore())
	addPlayer := func(name string, guid uint32, balance uint64) *Player {
		p := g.newPlayer(name, nil)
		p.guid = guid
		p.setID()
		g.creatures[p.id] = &p.Creature
		p.addList()
		p.SetBalance(balance)
		return p
	}
	for i := 0; i < linkCount; i++ {
		g.saves.durable.links.union(durableKey{id: uint32(i) + 3}, durableKey{house: true, id: 1})
	}
	return g, addPlayer("Alice", 1, 100), addPlayer("Bob", 2, 200)
}

func TestRemoveMoneyPreservesReservedCoins(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reserve func(*Game, *Player)
	}{
		{
			name: "departing player",
			reserve: func(g *Game, p *Player) {
				g.saves.session.departures = map[uint32][]*Player{p.guid: {p}}
			},
		},
		{
			name: "pending rent payment",
			reserve: func(g *Game, p *Player) {
				g.saves.ordered = &orderedWorldWrites{}
				g.saves.rentRound = &rentRound{commit: &rentCommit{
					job:     &saveJob{done: make(chan struct{})},
					players: map[uint32]string{p.guid: p.name},
				}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
				gold := mustItem(t, g, 2148, 100)
				bag.internalAddThing(gold)
				tc.reserve(g, p)
				defer func() {
					g.saves.session.departures = nil
					g.saves.ordered, g.saves.rentRound = nil, nil
				}()
				if g.RemoveMoney(p, 100) {
					t.Error("payment succeeded while the coins were reserved")
				}
				if !slices.Equal(bag.Contents(), []*Item{gold}) || gold.ItemCount() != 100 {
					t.Error("refused payment changed the reserved coins")
				}
			})
		})
	}
}

func TestRemoveMoneyRefusedChangePreservesAllCoins(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bag := equip(t, g, p, SLOT_BACKPACK, bagID, 1)
		gold := mustItem(t, g, 2148, 10)
		protected := g.newItem(2152, 1, kindBed)
		bag.internalAddThing(gold)
		bag.internalAddThing(protected)
		before := p.tile.ThingCount()
		if g.RemoveMoney(p, 30) {
			t.Error("payment succeeded with an item that cannot be removed")
		}
		if !slices.Equal(bag.Contents(), []*Item{protected, gold}) || gold.ItemCount() != 10 || protected.ItemCount() != 1 {
			t.Error("refused payment changed the original coin stacks")
		}
		if p.Money() != 110 || p.tile.ThingCount() != before {
			t.Error("refused payment changed the player's money or dropped change")
		}
	})
}
