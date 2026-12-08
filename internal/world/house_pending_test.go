// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

type pendingHouseTransferStore struct {
	*houseStore
	loads, saves int
	saveOK       bool
	lastSave     persist.PlayerRecord
}

func (s *pendingHouseTransferStore) LoadPlayer(name string, preLoad bool) (persist.PlayerRecord, bool) {
	s.loads++
	return s.houseStore.LoadPlayer(name, preLoad)
}

func (s *pendingHouseTransferStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	if len(batch.Players) != 0 {
		s.saves++
		s.lastSave = batch.Players[0].Record
		if !s.saveOK {
			return transferResult(batch.ID, false)
		}
	}
	return s.houseStore.Transfer(ctx, batch)
}

func TestPendingHouseTransfer(t *testing.T) {
	for _, binary := range []bool{false, true} {
		t.Run(fmt.Sprintf("binary=%t", binary), func(t *testing.T) {
			s, _, store, h, _ := newHouseScenario(t, fmt.Sprintf("useHouseDataStorage = %t\n", binary))
			s.must(func() {
				g := s.g
				spy := &pendingHouseTransferStore{houseStore: store}
				g.SetPersistence(spy)
				scripts := &fakeScripts{}
				g.Scripts = scripts
				rec := s.record(3, pos(110, 106, 7))
				rec.Saving = true
				s.store.add("Carol", rec)
				h.owner, h.pending = rec.GUID, true
				data := &blob{}
				for i := uint16(1); i <= 3; i++ {
					at := pos(110+i, 106, 7)
					data.u16(at.X).u16(at.Y).u8(uint8(at.Z)).u32(1).
						u16(goldCoin).u8(uint8(ATTR_COUNT), uint8(i), uint8(ATTR_UNIQUE_ID)).u16(41040 + i).u8(0)
					store.tiles[h.id] = append(store.tiles[h.id], persist.TileRow{ID: uint32(i), Pos: at})
					attrs := (&blob{}).u8(uint8(ATTR_UNIQUE_ID)).u16(41040 + i).u8(0).bytes()
					store.tileItems[uint32(i)] = []persist.TileItemRow{{SID: 1, ItemType: goldCoin, Count: int32(i), Attrs: attrs}}
				}
				store.blobs, store.blobsOK = []persist.HouseBlob{{HouseID: h.id, Data: data.bytes()}}, true

				g.LoadHouseItems()
				if spy.loads != 1 || spy.saves != 1 || !h.pending {
					t.Fatal("failed save must keep the transfer pending after one owner load and save")
				}
				if len(scripts.added) != 3 {
					t.Fatal("failed save must register the three items restored to the tiles")
				}
				if persisted, _ := store.LoadPlayer("Carol", false); len(persisted.Depots) != 0 {
					t.Fatal("failed save changed the persisted depot")
				}
				for _, tile := range h.tiles {
					clearSerializableHouseTileItems(g, tile)
				}
				spy.saveOK = true
				g.LoadHouseItems()
				if spy.loads != 2 || spy.saves != 2 || !spy.lastSave.RequireItemSave || len(scripts.added) != 3 {
					t.Fatal("retry did not perform one full depot save without publishing virtual items")
				}
				wantTown := int32(h.townID)
				if binary {
					wantTown = int32(rec.TownID)
				}
				persisted, _ := store.LoadPlayer("Carol", false)
				if len(persisted.Depots) != 1 || persisted.Depots[0].Slot != wantTown {
					t.Fatal("wrong depot town or missing depot")
				}
				children := persisted.Depots[0].Items
				if len(children) != 4 || children[3].ID != uint16(enums.ITEM_DEPOT) {
					t.Fatal("depot did not receive the three house items")
				}
				for i, want := range []uint16{3, 2, 1} {
					if children[i].ID != goldCoin || children[i].Count != want {
						t.Fatalf("wrong order or count at depot index %d", i)
					}
				}
			})
		})
	}
}

func TestPendingHouseNilDepot(t *testing.T) {
	s, _, store, h, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	noLocker := houseDoorCatalog(t, `<item id="2589"><attribute key="type" value="door"/></item>`)
	s.must(func() {
		g := s.g
		g.Items = noLocker
		spy := &pendingHouseTransferStore{houseStore: store, saveOK: true}
		g.SetPersistence(spy)
		rec := s.record(3, pos(110, 106, 7))
		rec.Saving = true
		s.store.add("Carol", rec)
		h.owner, h.pending = rec.GUID, true
		at := pos(111, 106, 7)
		data := (&blob{}).u16(at.X).u16(at.Y).u8(uint8(at.Z)).u32(1).
			u16(goldCoin).u8(uint8(ATTR_COUNT), 1, uint8(ATTR_END))
		store.blobs, store.blobsOK = []persist.HouseBlob{{HouseID: h.id, Data: data.bytes()}}, true
		if !g.LoadHouseItems() || spy.loads != 1 || spy.saves != 0 || !h.pending {
			t.Fatal("missing depot must keep the transfer pending without saving the virtual player")
		}
		if got := serializableHouseTileSnapshot(g.Map.TileAt(at)); got != fmt.Sprintf("%d×1", goldCoin) {
			t.Fatalf("missing depot did not restore the item to its tile: %q", got)
		}
	})
}

func TestPendingHouseTransferUsesDepotInHouseTown(t *testing.T) {
	for _, mode := range []string{"binary", "relational"} {
		s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = "+map[string]string{"binary": "true", "relational": "false"}[mode]+"\n")
		s.must(func() {
			g, bob := s.g, s.pl("Bob")
			clearSerializableHouseTileItems(g, g.Map.TileAt(pos(111, 105, 7)))
			a, _, _, _ := seedHouseTileWithNestedItems(t, s)
			tl := g.Map.TileAt(pos(111, 106, 7))
			g.saveHouseItems()
			if mode == "binary" {
				hs.blobs, hs.blobsOK = hs.savedBlobs, true
			} else {
				hs.tiles[1], hs.tileItems[0] = hs.savedTiles, hs.savedItems
			}
			clearSerializableHouseTileItems(g, tl)
			_ = a
			h.owner, h.pending = 2, true
			bob.town = 1
			if !g.LoadHouseItems() {
				t.Fatal("load")
			}
			wantTown, otherTown := uint32(2), uint32(1)
			if mode == "binary" {
				wantTown, otherTown = 1, 2
			}
			if got := len(bob.depot(wantTown).Contents()); got < 3 {
				t.Errorf("%s: town %d locker received %d items (expected ≥3: chest + A + backpack)", mode, wantTown, got)
			}
			if got := len(bob.depot(otherTown).Contents()); got != 1 {
				t.Errorf("%s: the other town's locker should contain only the chest: %d", mode, got)
			}
			if serializableHouseTileSnapshot(tl) != "" {
				t.Errorf("%s: Nothing returns to the tile of a house with pending transfer: %s", mode, serializableHouseTileSnapshot(tl))
			}
			h.owner, h.pending = 99, true
			if !g.LoadHouseItems() || serializableHouseTileSnapshot(tl) != "" {
				t.Errorf("%s: missing owner discards the whole house", mode)
			}
		})
	}
}

func TestItemPersistPrependAfterHouseTransfer(t *testing.T) {
	for _, tc := range []struct {
		name        string
		removeChild bool
	}{
		{name: "stale prefix too short"},
		{name: "stale prefix still fits", removeChild: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "")
			s.must(func() {
				g := s.g
				owner := s.pl("Alice")
				h.owner = owner.GUID()
				depot := owner.depot(h.townID)
				depot.internalAddThing(mustItem(t, g, s.ids.plain, 0))
				depot.internalAddThing(mustItem(t, g, s.ids.plain, 0))
				if tc.removeChild {
					g.removeThing(cyl{c: depot}, depot.Contents()[0], 1)
				}
				before := slices.Clone(depot.Contents())
				transferred := mustItem(t, g, s.ids.plain, 0)
				if err := g.loadPendingHouseDepot(h, false, false, func(l *houseItemLoad) {
					l.staged.internalAddThing(transferred)
				}); err != nil {
					t.Error(err)
					return
				}
				newChild := mustItem(t, g, s.ids.plain, 0)
				wantWeight := depot.Weight() + newChild.Weight()
				depot.internalAddThing(newChild)
				want := append([]*Item{newChild, transferred}, before...)
				if got := depot.Contents(); !slices.Equal(got, want) {
					t.Errorf("depot items = %v, want %v in prepend order", got, want)
				}
				if transferred.parentContainer() != depot || newChild.parentContainer() != depot || math.Abs(depot.Weight()-wantWeight) > 1e-9 {
					t.Error("depot lost a parent link or changed item weight")
				}
			})
		})
	}
}
