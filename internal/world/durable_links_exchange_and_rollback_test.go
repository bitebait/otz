// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// A linked save can recover an orphan even after its player leaves the world.
func orphanLinkScenario(t *testing.T, remove func(*Game, *Player)) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		h.owner = alice.guid
		take := func(p *Player, at position.Position) {
			bag := giveBackpackWithItems(t, g, p)
			coin := placeItem(t, g, at, goldCoin)
			if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(at)}, cyl{c: bag}, coin, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
				t.Fatalf("%s takes the coin: %v", p.name, rv)
			}
		}
		take(alice, pos(111, 106, 7))
		take(bob, pos(112, 106, 7))
		store.decide = func(persist.TransferBatch) persist.WorldSaveOutcome { return persist.WorldSaveRolledBack }
		remove(g, alice)
		store.decide = nil
		if !alice.IsRemoved() {
			t.Fatal("the player stayed in the world")
		}
		if !g.linkedOwners()[durableKey{id: alice.guid}] || g.saves.durable.orphans[alice.guid].tp.Record.GUID != alice.guid {
			t.Error("the removed player lost its links or its retained record")
		}
		if !g.linkedOwners()[durableKey{id: bob.guid}] || !g.linkedOwners()[durableKey{house: true, id: h.id}] {
			t.Errorf("the links between the other owners were lost: %v", g.linkedOwners())
		}
		if !bob.saveForLogout() {
			t.Error("a linked third player cannot log out")
		}
		if len(g.saves.durable.orphans) != 0 || !hasPlayer(store.batches[len(store.batches)-1], alice.guid) {
			t.Error("the linked save did not settle the orphan")
		}
		if !h.SetOwnerEx(0, true) {
			t.Error("the house cannot be cleaned")
		}
	})
}
