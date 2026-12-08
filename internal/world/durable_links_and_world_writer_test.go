// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

// recordingTransferStore records every batch the world sends and can decide its outcome.
type recordingTransferStore struct {
	*houseStore
	batches    []persist.TransferBatch
	decide     func(persist.TransferBatch) persist.WorldSaveOutcome
	onTransfer func(persist.TransferBatch)
	attempts   int
}

func (s *recordingTransferStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	s.batches = append(s.batches, batch)
	if s.onTransfer != nil {
		s.onTransfer(batch)
	}
	if s.decide != nil {
		if outcome := s.decide(batch); outcome != persist.WorldSaveCommitted {
			return persist.WorldSaveResult{ID: batch.ID, Outcome: outcome, Attempts: s.attempts}
		}
	}
	return s.houseStore.Transfer(ctx, batch)
}

func (b *recordingTransferStore) houseBatch(id uint32) *persist.TransferHouse {
	for _, batch := range b.batches {
		for i := range batch.Houses {
			if batch.Houses[i].ID == id {
				return &batch.Houses[i]
			}
		}
	}
	return nil
}

func hasPlayer(b persist.TransferBatch, guid uint32) bool {
	return slices.ContainsFunc(b.Players, func(p persist.TransferPlayer) bool { return p.Record.GUID == guid })
}

// A deed sale is one transaction for both players, the house and its depot.
func TestDeedSaleIsOneCommit(t *testing.T) {
	s, _, hs, _, _ := newHouseScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
		teleportHouseScenarioPlayer(t, g, buyer, pos(109, 105, 7))
		h := g.Houses.Get(95, true)
		h.setOwner(seller.guid)
		coin := mustItem(t, g, goldCoin, 1)
		giveBackpackWithItems(t, g, seller)
		giveBackpackWithItems(t, g, buyer, coin)
		g.HouseSell(seller, buyer.name)
		doc := seller.trade.item
		if doc == nil || !g.startTrade(buyer, seller, coin, nil) {
			t.Fatal("could not start the house trade")
		}
		g.PlayerAcceptTrade(seller.id)
		g.PlayerAcceptTrade(buyer.id)
		if h.owner != buyer.guid || !doc.IsRemoved() || seller.itemTypeCount(goldCoin, -1) != 1 {
			t.Fatalf("sale did not complete: owner %d, deed removed %t", h.owner, doc.IsRemoved())
		}
		if len(store.batches) != 1 {
			t.Fatalf("a deed sale used %d commits, want 1", len(store.batches))
		}
		batch := store.batches[0]
		if !hasPlayer(batch, seller.guid) || !hasPlayer(batch, buyer.guid) || len(batch.Players) != 2 ||
			len(batch.Houses) != 1 || batch.Houses[0].Record == nil || batch.Houses[0].Record.Owner != buyer.guid {
			t.Errorf("the commit lacks a participant: %d players, %d houses", len(batch.Players), len(batch.Houses))
		}
	})
}

func TestDurableMoveLinkedBeforeRemoveEvent(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		bag := giveBackpackWithItems(t, g, alice)
		at := pos(111, 106, 7)
		item := placeItem(t, g, at, goldCoin)
		tile := g.Map.TileAt(at)
		g.Scripts = &recScripts{onItemMove: func(_ *Creature, it *Item, from *Tile, add bool) uint32 {
			if it == item && from == tile && !add && !alice.Save(false) {
				t.Error("save from the remove event failed")
			}
			return 1
		}}

		if rv, _ := g.internalMoveItem(nil, cyl{t: tile}, cyl{c: bag}, item, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
			t.Fatalf("move from the house: %v", rv)
		}
		if len(store.batches) != 1 || !hasPlayer(store.batches[0], alice.guid) || store.houseBatch(h.id) == nil {
			t.Errorf("the remove event save did not store the player and house together: %d batches", len(store.batches))
		}
		if len(g.saves.durable.links.edges) != 0 {
			t.Error("the move left a link after its owners were saved")
		}
	})
}

func BenchmarkDurableLinksRenew(b *testing.B) {
	for _, count := range []uint32{256, 4096} {
		b.Run(strconv.Itoa(int(count)), func(b *testing.B) {
			var l durableLinks
			house := durableKey{house: true, id: 1}
			for id := uint32(1); id <= count; id++ {
				l.union(durableKey{id: id}, house)
			}
			player := durableKey{id: count}
			b.ReportAllocs()
			for b.Loop() {
				l.union(house, player)
			}
		})
	}
}

func BenchmarkDurableLinksReleaseAfterPeak(b *testing.B) {
	for _, count := range []uint32{256, 4096, 65536} {
		b.Run(strconv.Itoa(int(count)), func(b *testing.B) {
			var l durableLinks
			house := durableKey{house: true, id: 1}
			peakCoverage := make(map[durableKey]bool, int(count)+1)
			peakCoverage[house] = true
			for id := uint32(1); id <= count; id++ {
				player := durableKey{id: id}
				l.union(player, house)
				peakCoverage[player] = true
			}
			l.release(peakCoverage, l.epoch)
			player := durableKey{id: 1}
			covered := map[durableKey]bool{player: true, house: true}
			b.ReportAllocs()
			for b.Loop() {
				l.union(player, house)
				l.release(covered, l.epoch)
			}
		})
	}
}
