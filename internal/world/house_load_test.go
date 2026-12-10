// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseListBootSaveKeepsFullText(t *testing.T) {
	g := NewGame(nil, nil)
	store := &houseListBootStore{newHouseStore(newFakeStore())}
	g.SetPersistence(store)
	h := g.Houses.Get(17, true)
	for i := 1; i <= 150; i++ {
		store.add(fmt.Sprintf("x%d", i), persist.PlayerRecord{GUID: uint32(i)})
	}
	raw := numberedHouseList("x%d", 150)
	store.houseRows = []persist.HouseState{{ID: h.id, Owner: 151}}
	store.houseLists = map[uint32][]persist.HouseAccessList{h.id: {{ListID: GuestList, Text: raw}}}
	if err := g.LoadHouseStateAtBoot(); err != nil {
		t.Fatal(err)
	}
	if len(h.guestList.players) != 100 || h.guestList.raw != raw {
		t.Errorf("boot list has %d effective entries, full text preserved = %t", len(h.guestList.players), h.guestList.raw == raw)
	}
	if !g.saveHouses() || len(store.saveHouses) != 1 || len(store.saveHouses[0]) != 1 {
		t.Fatal("expected one saved house record")
	}
	if got := store.saveHouses[0][0].Lists; !slices.Equal(got, store.houseLists[h.id]) {
		t.Error("save did not retain the full stored house list")
	}
}

func TestDiscardedHouseItems(t *testing.T) {
	const uid, bedID = 41012, 1756
	at, next := pos(111, 106, 7), pos(112, 106, 7)
	t.Run("relational unique ID", func(t *testing.T) {
		s, _, store, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
		s.must(func() {
			g := s.g
			scripts := &fakeScripts{}
			g.Scripts = scripts
			attrs := (&blob{}).u8(uint8(ATTR_UNIQUE_ID)).u16(uid).u8(0).bytes()
			store.tiles[h.id] = []persist.TileRow{{ID: 1, Pos: at}, {ID: 2, Pos: next}}
			store.tileItems[1] = []persist.TileItemRow{{SID: 1, ItemType: int32(s.ids.door), Attrs: attrs}}
			store.tileItems[2] = []persist.TileItemRow{{SID: 1, ItemType: int32(s.ids.plain), Attrs: attrs}}
			g.LoadHouseItems()
			loaded := g.Map.TileAt(next).Items()
			if len(loaded) != 1 || loaded[0].UniqueID() != uid || !slices.Equal(scripts.added, loaded) {
				t.Fatal("only the installed item should publish the UID")
			}
		})
	})
	t.Run("binary bed sleeper", func(t *testing.T) {
		s, _, store, h, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
		s.must(func() {
			g := s.g
			p := s.pl("Bob")
			existing := placeItem(t, g, next, bedID)
			g.setSleeper(existing, p)
			g.bedSleepers[p.guid] = existing
			header := func(w *blob, p position.Position, n uint32) *blob {
				return w.u16(p.X).u16(p.Y).u8(uint8(p.Z)).u32(n)
			}
			writeBed := func(w *blob, guid uint32) {
				w.u16(bedID).u8(uint8(ATTR_SLEEPERGUID)).u32(guid).u8(0)
			}
			data := header(&blob{}, at, 2)
			writeBed(data, p.guid)
			writeBed(data, s.pl("Alice").guid)
			store.blobs = []persist.HouseBlob{{HouseID: h.id, Data: data.bytes()}}
			store.blobsOK = true
			g.LoadHouseItems()
			if len(g.bedSleepers) != 1 || g.bedSleepers[p.guid] != existing {
				t.Fatal("discarded beds changed the sleeper index")
			}
		})
	})
}

type houseItemBatchStore struct {
	*houseStore
	batchOK               bool
	batches, tiles, items int
	positions             int
	worldID, lastHouseID  uint32
}

func (s *houseItemBatchStore) LoadHouseTileItems(world, house uint32) ([]persist.TileRow, map[uint32][]persist.TileItemRow, bool) {
	s.batches++
	s.worldID, s.lastHouseID = world, house
	tiles := s.houseStore.tiles[house]
	if len(tiles) == 0 {
		return nil, nil, s.batchOK
	}
	return tiles, s.tileItems, s.batchOK
}

func (s *houseItemBatchStore) LoadHouseTiles(world, house uint32) ([]persist.TileRow, bool) {
	s.tiles++
	return s.houseStore.LoadHouseTiles(world, house)
}

func (s *houseItemBatchStore) LoadTileItems(world, tile uint32) ([]persist.TileItemRow, bool) {
	s.items++
	return s.houseStore.LoadTileItems(world, tile)
}

func (s *houseItemBatchStore) TileIDAt(world uint32, at position.Position) (uint32, bool) {
	s.positions++
	return s.houseStore.TileIDAt(world, at)
}

func TestHouseItemsBatch(t *testing.T) {
	for _, tc := range []struct {
		name            string
		batchOK         bool
		legacyPositions bool
	}{
		{name: "batch", batchOK: true},
		{name: "batch error"},
		{name: "legacy positions", batchOK: true, legacyPositions: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, store, h, _ := newHouseScenario(t, "useHouseDataStorage = false\nworldId = 7\n")
			s.must(func() {
				g := s.g
				batch := &houseItemBatchStore{houseStore: store, batchOK: tc.batchOK}
				g.SetPersistence(batch)
				for i := uint32(0); i < 16; i++ {
					at := pos(130+uint16(i), 106, 7)
					tile := newTile(at, true, h)
					replaceTile(g, tile)
					h.AddTile(tile)
					if tc.legacyPositions {
						store.oldTiles[at] = i
					} else {
						store.tiles[h.id] = append(store.tiles[h.id], persist.TileRow{ID: i, Pos: at})
					}
					if i != 0 {
						store.tileItems[i] = []persist.TileItemRow{{SID: 1, ItemType: goldCoin, Count: int32(i)}}
					}
				}
				// A duplicate child is visited once. The factory's remapped ID survives loading.
				store.tileItems[1] = []persist.TileItemRow{
					{SID: 1, ItemType: bagID, Count: 1},
					{SID: 3, PID: 1, ItemType: goldCoin, Count: 4},
					{SID: 2, PID: 1, ItemType: 2640, Count: 1},
					{SID: 2, PID: 1, ItemType: goldCoin, Count: 5},
				}
				if !g.LoadHouseItems() || batch.batches != 1 || batch.worldID != g.houseWorldID() || batch.lastHouseID != h.id {
					t.Fatalf("batch calls=%d, world=%d, house=%d", batch.batches, batch.worldID, batch.lastHouseID)
				}
				switch {
				case tc.legacyPositions:
					if batch.tiles != 0 || batch.items != 16 || batch.positions != len(h.tiles) {
						t.Fatal("missing house rows did not use the positional lookup")
					}
				case tc.batchOK:
					if batch.tiles != 0 || batch.items != 0 || batch.positions != 0 {
						t.Fatal("batch took the per-tile path")
					}
				default:
					if batch.tiles != 1 || batch.items != 16 || batch.positions != 0 {
						t.Fatal("failed batch did not use the house lookup")
					}
				}
				if len(g.Map.TileAt(pos(130, 106, 7)).Items()) != 0 {
					t.Fatal("empty tile gained items")
				}
				got := g.Map.TileAt(pos(131, 106, 7)).Items()
				if len(got) != 1 || got[0].ID != bagID {
					t.Fatal("missing backpack")
				}
				children := got[0].Contents()
				if len(children) != 2 || children[0].ID != 6132 || children[1].ID != goldCoin || children[1].SubType() != 4 {
					t.Fatal("wrong child order, duplicate SID, or missing remapped item")
				}
				for i := uint16(2); i < 16; i++ {
					got := g.Map.TileAt(pos(130+i, 106, 7)).Items()
					if len(got) != 1 || got[0].ID != goldCoin || got[0].SubType() != i {
						t.Fatalf("wrong tile association for tile %d", i)
					}
				}
			})
		})
	}
}

type houseBatchCaptureStore struct {
	*houseStore
	batchOK              bool
	listRead, idRead     int
	batchLists, batchIDs int
}

func (s *houseBatchCaptureStore) LoadAllHouseLists(world uint32) (map[uint32][]persist.HouseAccessList, bool) {
	s.batchLists++
	return s.fakeStore.houseLists, s.batchOK
}

func (s *houseBatchCaptureStore) LoadAccountGUIDs(account uint32) ([]uint32, bool) {
	s.batchIDs++
	if account != 10 {
		return nil, s.batchOK
	}
	return []uint32{1, 2, 42}, s.batchOK
}

func (s *houseBatchCaptureStore) LoadHouseLists(world, house uint32) ([]persist.HouseAccessList, bool) {
	s.listRead++
	return s.houseStore.LoadHouseLists(world, house)
}

func (s *houseBatchCaptureStore) LoadAccount(id uint32, preload bool) persist.Account {
	s.idRead++
	return s.houseStore.LoadAccount(id, preload)
}

func TestHouseBatchLoadAndCount(t *testing.T) {
	for _, tc := range []struct {
		name    string
		batchOK bool
	}{
		{name: "batch", batchOK: true},
		{name: "fallback after a batch error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, store, h, _ := newHouseScenario(t, "")
			s.must(func() {
				g := s.g
				batch := &houseBatchCaptureStore{houseStore: store, batchOK: tc.batchOK}
				g.SetPersistence(batch)
				store.houseRows = []persist.HouseState{{ID: 1, Owner: 1}, {ID: 2, Owner: 2}, {ID: 3, Owner: 1}}
				store.houseLists = map[uint32][]persist.HouseAccessList{
					1: {{ListID: GuestList, Text: "*"}},
					2: {{ListID: SubOwnerList, Text: "*"}},
				}
				store.accounts[10] = persist.Account{Number: 10, Characters: []string{"Alice", "Bob"}}
				other := g.Houses.Get(2, true)
				g.Houses.Get(3, true)
				if !g.LoadHouseState() {
					t.Fatal("could not reload houses")
				}
				if a, _ := h.AccessList(GuestList); a != "*" {
					t.Errorf("guest list = %q", a)
				}
				if a, _ := other.AccessList(SubOwnerList); a != "*" {
					t.Errorf("subowner list = %q", a)
				}
				if got := g.housesCount(10); got != 2 {
					t.Errorf("account house count = %d, want one per character", got)
				}
				wantLists, wantIDs := 0, 0
				if !tc.batchOK {
					wantLists, wantIDs = 3, 1
				}
				if batch.batchLists != 1 || batch.batchIDs != 1 || batch.listRead != wantLists || batch.idRead != wantIDs {
					t.Errorf("batch calls lists=%d ids=%d, legacy calls lists=%d accounts=%d", batch.batchLists, batch.batchIDs, batch.listRead, batch.idRead)
				}
			})
		})
	}
}

func TestTruncatedHouseData(t *testing.T) {
	at, next := pos(111, 106, 7), pos(112, 106, 7)
	header := func(p position.Position, n uint32) *blob {
		return (&blob{}).u16(p.X).u16(p.Y).u8(uint8(p.Z)).u32(n)
	}
	for _, tc := range []struct {
		name     string
		bad      func(uint16) []byte
		kept     uint32
		transfer bool
	}{
		{name: "header", bad: func(_ uint16) []byte {
			return header(at, 2).bytes()[:8]
		}},
		{name: "id", bad: func(id uint16) []byte {
			return header(at, 1).u8(uint8(id)).bytes()
		}},
		{name: "attribute", bad: func(id uint16) []byte {
			return header(at, 1).u16(id).u8(uint8(ATTR_ACTION_ID), 1).bytes()
		}},
		{name: "end of item", bad: func(id uint16) []byte {
			return header(at, 1).u16(id).bytes()
		}},
		{name: "end of container", bad: func(_ uint16) []byte {
			return header(at, 1).u16(bagID).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(0).bytes()
		}},
		{name: "valid prefix", bad: func(id uint16) []byte {
			return header(at, 2).u16(id).u8(uint8(ATTR_END)).bytes()
		}, kept: 1},
		{name: "maximum count", bad: func(id uint16) []byte {
			return header(at, math.MaxUint32).u16(id).u8(uint8(ATTR_END)).bytes()
		}, kept: 1},
		{name: "pending transfer", bad: func(id uint16) []byte {
			return header(at, math.MaxUint32).u16(id).u8(uint8(ATTR_END)).bytes()
		}, kept: 1, transfer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, store, house, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
			s.must(func() {
				g := s.g
				var logs bytes.Buffer
				g.log = slog.New(slog.NewTextHandler(&logs, nil))
				id := s.ids.plain
				var depot *Item
				var beforeDepot int
				if tc.transfer {
					owner := s.pl("Bob")
					house.owner, house.pending = owner.guid, true
					depot = owner.depot(owner.town)
					beforeDepot = len(depot.Contents())
				}
				store.blobsOK = true
				store.blobs = []persist.HouseBlob{
					{HouseID: house.id, Data: tc.bad(id)},
					{HouseID: house.id + 1, Data: header(next, 1).u16(id).u8(uint8(ATTR_END)).bytes()},
				}
				badTile, goodTile := g.Map.TileAt(at), g.Map.TileAt(next)
				beforeBad, beforeGood := badTile.ThingCount(), goodTile.ThingCount()
				if !g.LoadHouseItems() {
					t.Error("the load must continue with the next line of house_data")
				}
				badDelta, kept := badTile.ThingCount()-beforeBad, tc.kept
				if depot != nil {
					kept = 0
					if got := len(depot.Contents()) - beforeDepot; got != 0 {
						t.Errorf("quarantined house sent %d partial items to the depot", got)
					}
				}
				if badDelta != kept || goodTile.ThingCount() != beforeGood+1 {
					t.Errorf("items loaded in truncated blob: %d, expected %d; next line: %d, expected 1",
						badDelta, kept, goodTile.ThingCount()-beforeGood)
				}
				if strings.Count(logs.String(), "Invalid or truncated house data") != 1 {
					t.Error("there must be a diagnosis of truncated blob")
				}
				if !house.quarantined {
					t.Error("truncated blob should quarantine the house")
				}
			})
		})
	}
}

func TestTruncatedHouseDataDoesNotRegisterUIDs(t *testing.T) {
	at, next := pos(111, 106, 7), pos(112, 106, 7)
	const keptUID, outerUID, childUID = 41000, 41001, 41002
	header := func(p position.Position, n uint32) *blob {
		return (&blob{}).u16(p.X).u16(p.Y).u8(uint8(p.Z)).u32(n)
	}
	legacyUID := func(b *blob, id, uid uint16) *blob {
		return b.u16(id).u8(uint8(ATTR_UNIQUE_ID)).u16(uid)
	}
	mapUID := func(b *blob, id uint16, uid uint32) *blob {
		return b.u16(id).u8(uint8(ATTR_ATTRIBUTE_MAP)).u16(1).str("uid").u8(uint8(attrInteger)).u32(uid)
	}

	for _, nested := range []bool{false, true} {
		name := "item without terminator"
		if nested {
			name = "container missing terminator after complete children"
		}
		t.Run(name, func(t *testing.T) {
			s, _, store, house, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
			s.must(func() {
				g := s.g
				scripts := &fakeScripts{}
				g.Scripts = scripts
				id := s.ids.plain
				end := uint8(ATTR_END)
				bad := legacyUID(header(at, 2), id, keptUID).u8(end)
				good := header(next, 1)
				if nested {
					legacyUID(bad, bagID, outerUID).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(2)
					mapUID(bad, id, childUID).u8(end)
					legacyUID(bad, id, keptUID).u8(end)
					legacyUID(good, bagID, outerUID).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(1)
					mapUID(good, id, childUID).u8(end, end)
				} else {
					legacyUID(bad, id, outerUID)
					legacyUID(good, id, outerUID).u8(end)
				}
				store.blobsOK = true
				store.blobs = []persist.HouseBlob{
					{HouseID: house.id, Data: bad.bytes()},
					{HouseID: house.id + 1, Data: good.bytes()},
				}
				if !g.LoadHouseItems() {
					t.Error("the load must continue on the next line of house_data")
					return
				}
				prefix := g.Map.TileAt(at).Items()
				nextItems := g.Map.TileAt(next).Items()
				if len(prefix) != 1 || prefix[0].UniqueID() != keptUID || len(nextItems) != 1 || nextItems[0].UniqueID() != outerUID {
					t.Errorf("expected prefix and next line item with its UIDs: prefix=%v, next=%v", prefix, nextItems)
					return
				}
				want := []*Item{prefix[0], nextItems[0]}
				if nested {
					children := nextItems[0].Contents()
					if len(children) != 1 || children[0].UniqueID() != childUID {
						t.Errorf("son of the following line with UID %d missing: %v", childUID, children)
						return
					}
					want = append(want, children[0])
				}
				if !slices.Equal(scripts.added, want) || len(scripts.removed) != 0 {
					t.Errorf("Lua registrations do not match the accepted items: %d registrations, expected %d, and %d unregistrations, expected 0", len(scripts.added), len(want), len(scripts.removed))
				}
			})
		})
	}
}

func TestHouseDataStartsDecayInContainerOrder(t *testing.T) {
	s, _, store, house, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	s.must(func() {
		g := s.g
		scripts := &fakeScripts{}
		g.Scripts = scripts
		id := find(t, g, "mobile item that decays", func(typ *items.ItemType) bool {
			return typ.Moveable && !typ.IsContainer() && typ.DecayTime > 0 && typ.DecayTo >= 0
		})
		at := pos(111, 106, 7)
		data := (&blob{}).u16(at.X).u16(at.Y).u8(uint8(at.Z)).u32(1).
			u16(bagID).u8(uint8(ATTR_CONTAINER_ITEMS)).u32(2)
		const firstUID, secondUID = 41001, 41002
		for _, uid := range []uint16{firstUID, secondUID} {
			data.u16(id).u8(uint8(ATTR_UNIQUE_ID)).u16(uid).u8(uint8(ATTR_END))
		}
		data.u8(uint8(ATTR_END))
		store.blobsOK = true
		store.blobs = []persist.HouseBlob{{HouseID: house.id, Data: data.bytes()}}
		mark := len(g.toDecayItems)
		if !g.LoadHouseItems() {
			t.Error("valid house_data did not load")
			return
		}
		bags := g.Map.TileAt(at).Items()
		if len(bags) != 1 || !bags[0].IsContainer() {
			t.Errorf("expected a backpack in the tile: %v", bags)
			return
		}
		children := bags[0].Contents()
		if len(children) != 2 || children[0].UniqueID() != secondUID || children[1].UniqueID() != firstUID {
			t.Errorf("container was not in reverse order to read: %v", children)
			return
		}
		if children[0].Duration() <= 0 || children[0].Duration() != children[1].Duration() {
			t.Error("the probe requires two siblings with the same positive duration")
		}
		if !slices.Equal(scripts.added, []*Item{children[1], children[0]}) {
			t.Error("UIDs should be published in read order")
		}
		if pending := g.toDecayItems[mark:]; !slices.Equal(pending, children) {
			t.Error("decay queue must follow container order")
		}
	})
}

func TestHouseAuctionSettlementChargesWinnerAndRollsBackFailedWrites(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "houseRentPeriod = \"daily\"\nbankSystem = false\n")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		locker := alice.depot(2)
		coins := mustItem(t, g, platinumCoin, 7)
		locker.internalAddThing(coins)
		house := h.record()
		hs.saveHouseFail = true
		hs.auctions = []persist.Auction{{HouseID: 1, PlayerID: 1, Bid: 500}}
		if g.UpdateAuctions(houseScenarioEpoch) || !reflect.DeepEqual(h.record(), house) ||
			alice.depot(2) != locker || locker.Contents()[0] != coins || coins.ItemCount() != 7 {
			t.Fatal("failed auction changed the live house or depot")
		}
		hs.saveHouseFail = false
		hs.saveHouse = nil
		hs.auctions = []persist.Auction{{HouseID: 999, PlayerID: 1, Bid: 500}, {HouseID: 1, PlayerID: 1, Bid: 500}}
		if g.UpdateHouseAuctions() {
			t.Error("the absent 999 house makes the return false")
		}
		if len(hs.saveHouse) != 1 || hs.saveHouse[0].ID != 1 {
			t.Errorf("expected a settlement for house 1: %v", hs.saveHouse)
		}
		if h.owner != 1 || h.paidUntil != houseScenarioEpoch+86400 {
			t.Errorf("setOwner(player_id) and payHouse with the bid: %s", houseDesc(h))
		}
		if g.getMoney(cyl{c: locker}) != 100 {
			t.Error("expected the live depot to retain the change")
		}
		hs.auctions = nil
		hs.auctionsOK = true
		if !g.UpdateAuctions(houseScenarioEpoch) {
			t.Error("empty query returns true")
		}
		hs.auctionsOK = false
		if g.UpdateAuctions(houseScenarioEpoch) {
			t.Error("error while viewing auctions returns false")
		}
	})
}

func TestHouseAuctionKeepsExistingTileItemsAcrossBidOutcomes(t *testing.T) {
	const cfg = "houseRentPeriod = \"daily\"\nhouseNeedPremium = true\nhouseCleanOld = 0\nbankSystem = true\nguildHalls = true\n"
	place := func(t *testing.T, g *Game) (*Item, *Tile) {
		t.Helper()
		tile := g.Map.TileAt(pos(111, 106, 7))
		if tile == nil || tile.House() == nil {
			t.Fatal("absent house tile")
		}
		coin := mustItem(t, g, goldCoin, 7)
		tile.InternalAddItem(coin)
		return coin, tile
	}
	for _, tc := range []struct {
		name    string
		guild   bool
		offline bool
		premium bool
		owner   uint32
	}{
		{name: "ineligible bidder", premium: false, owner: 0},
		{name: "eligible online bidder", premium: true, owner: 1},
		{name: "eligible offline bidder", offline: true, premium: true, owner: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, hs, h, _ := newHouseScenario(t, cfg)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				if !tc.premium {
					alice.premiumDays = 0
				}
				h.guild = tc.guild
				h.owner = bob.guid
				winner := alice.guid
				if tc.offline {
					rec := s.record(3, pos(100, 100, 7))
					rec.PremiumDays = 10
					rec.Balance = 100000
					s.store.add("Carol", rec)
					winner = 3
				} else {
					alice.rec.Balance = 100000
				}
				coin, tile := place(t, g)
				hs.auctions = []persist.Auction{{HouseID: h.id, PlayerID: winner, Bid: 10}}
				if !g.UpdateAuctions(houseScenarioEpoch) {
					t.Fatal("auction hit failed")
				}
				if h.owner != tc.owner {
					t.Fatalf("owner = %d, expected %d", h.owner, tc.owner)
				}
				if coin.tile != tile || coin.IsRemoved() {
					t.Fatal("the previous owner's item was removed from the house")
				}
			})
		})
	}
}

func TestGuildHallAuctionChecksEligibilityAndChargesGuildLeader(t *testing.T) {
	const (
		cfg    = "houseRentPeriod = \"daily\"\nhouseNeedPremium = true\nhouseCleanOld = 0\nbankSystem = true\nguildHalls = true\n"
		guild  = uint32(70)
		future = houseScenarioEpoch + 500000
		bid    = uint32(10)
		rent   = uint64(100)
	)
	place := func(t *testing.T, g *Game) (*Item, *Tile) {
		t.Helper()
		tile := g.Map.TileAt(pos(111, 106, 7))
		coin := mustItem(t, g, goldCoin, 7)
		tile.InternalAddItem(coin)
		return coin, tile
	}
	for _, tc := range []struct {
		name      string
		member    bool
		onFile    bool
		leader    string
		premium   bool
		wantOK    bool
		wantOwner string
		charge    string
	}{
		{name: "winner's guild", member: true, onFile: true, leader: "alice", premium: true, wantOK: true, wantOwner: "guild", charge: "alice"},
		{name: "no guild", premium: true, wantOwner: "previous"},
		{name: "guild without a record", member: true, premium: true, wantOwner: "previous"},
		{name: "different guild leader", member: true, onFile: true, leader: "carol", premium: true, wantOK: true, wantOwner: "guild", charge: "carol"},
		{name: "missing guild leader", member: true, onFile: true, leader: "missing", premium: true, wantOwner: "previous"},
		{name: "ineligible bidder with a guild", member: true, onFile: true, leader: "alice", wantOK: true, wantOwner: "none"},
		{name: "ineligible bidder without a guild", wantOwner: "previous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, hs, h, _ := newHouseScenario(t, cfg)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				h.guild = true
				h.owner, h.paidUntil, h.warnings, h.lastWarning = bob.guid, future, 4, houseScenarioEpoch-50
				if tc.premium {
					alice.premiumDays = 30
				} else {
					alice.premiumDays = 0
				}
				alice.rec.Balance = 1000
				bob.rec.Balance = 5000
				if tc.member {
					alice.guildID = guild
				}
				// A guild whose id equals the bidder must not be charged or stored as the owner.
				hs.guildOwners[alice.guid] = bob.guid
				switch tc.leader {
				case "alice":
					hs.guildOwners[guild] = alice.guid
				case "carol":
					rec := s.record(3, pos(100, 100, 7))
					rec.PremiumDays = 30
					rec.Balance = 1000
					s.store.add("Carol", rec)
					hs.guildOwners[guild] = 3
				case "missing":
					hs.guildOwners[guild] = 99
				}
				if !tc.onFile {
					delete(hs.guildOwners, guild)
				}
				coin, tile := place(t, g)
				hs.auctions = []persist.Auction{{HouseID: h.id, PlayerID: alice.guid, Bid: bid}}
				if got := g.UpdateAuctions(houseScenarioEpoch); got != tc.wantOK {
					t.Fatalf("UpdateAuctions = %v, expected %v", got, tc.wantOK)
				}
				wantOwner := bob.guid
				switch tc.wantOwner {
				case "guild":
					wantOwner = guild
				case "none":
					wantOwner = 0
				}
				if h.owner != wantOwner {
					t.Fatalf("owner = %d, expected %d (%s)", h.owner, wantOwner, houseDesc(h))
				}
				if coin.tile != tile || coin.IsRemoved() {
					t.Fatal("item of the house left the tile")
				}
				wantPaid, wantWarnings, wantLast := future, uint32(4), houseScenarioEpoch-50
				if tc.wantOK && tc.wantOwner == "guild" {
					wantPaid, wantWarnings, wantLast = houseScenarioEpoch+86400, 0, 0
				}
				if tc.wantOwner == "none" {
					wantPaid, wantWarnings, wantLast = 0, 0, 0
				}
				if h.paidUntil != wantPaid || h.warnings != wantWarnings || h.lastWarning != wantLast {
					t.Fatalf("due date and warnings: %s", houseDesc(h))
				}
				aliceLeft, bobLeft, carolLeft := uint64(1000), uint64(5000), uint64(1000)
				switch tc.charge {
				case "alice":
					aliceLeft -= rent + uint64(bid)
				case "carol":
					carolLeft -= rent + uint64(bid)
				}
				if alice.rec.Balance != aliceLeft || bob.rec.Balance != bobLeft {
					t.Fatalf("alice=%d bob=%d, expected %d and %d", alice.rec.Balance, bob.rec.Balance, aliceLeft, bobLeft)
				}
				if tc.leader == "carol" && s.store.get(3).Balance != carolLeft {
					t.Fatalf("leader balance = %d, expected %d", s.store.get(3).Balance, carolLeft)
				}
				if tc.wantOK && len(hs.settled) != 1 {
					t.Fatalf("settled tenders = %d, expected 1", len(hs.settled))
				}
				if !tc.wantOK && len(hs.settled) != 0 {
					t.Fatalf("auction consumed: %+v", hs.settled)
				}
			})
		})
	}
}

func TestHouseLoadRestoresOwnershipAccessAndDoorDescriptions(t *testing.T) {
	s, _, hs, h, door := newHouseScenario(t, "useHouseDataStorage = false\n")
	s.must(func() {
		g := s.g
		hs.changed = []bool{true}
		if !g.UpdateHouses() {
			t.Fatal("UpdateHouses → true")
		}
		want := persist.HouseSync{ID: 1, Name: "Rhyves Flats 14", TownID: 2, Size: 4, Price: 4000, Rent: 100, Doors: 1, Beds: 0, Tiles: 4, Guild: false, Flags: HouseSyncUpdate - 1}
		if len(hs.syncs) != 1 || hs.syncs[0] != want {
			t.Errorf("HouseSync = %+v", hs.syncs)
		}
		if h.syncFlags&HouseSyncUpdate == 0 {
			t.Error("price differs from the database → HOUSE_SYNC_UPDATE")
		}
		hs.updateOK = false
		if g.UpdateHouses() {
			t.Error("the 1st failed command → false")
		}
		if g.LoadHouseState() {
			t.Error("no lines in houses, loadHouses → false")
		}
		s.store.houseRows = []persist.HouseState{{ID: 1, Owner: 2, Warnings: 2, LastWarning: houseScenarioEpoch - 5, PaidUntil: houseScenarioEpoch + 1, Clear: true}, {ID: 77, Owner: 5}}
		s.store.houseLists = map[uint32][]persist.HouseAccessList{1: {{ListID: GuestList, Text: "Alice"}, {ListID: 1, Text: "Bob"}}}
		if !g.LoadHouseState() {
			t.Fatal("LoadHouseState → true")
		}
		if h.owner != 2 || h.warnings != 2 || h.lastWarning != houseScenarioEpoch-5 || h.paidUntil != houseScenarioEpoch+1 || !h.pending {
			t.Errorf("status: %s pending=%v", houseDesc(h), h.pending)
		}
		if h.AccessLevel(s.pl("Alice")) != HouseGuest {
			t.Error("guest list has been read and compiled")
		}
		if l, ok := h.AccessList(1); !ok || l != "Bob" {
			t.Errorf("door list: %q %v", l, ok)
		}
		h.pending = false
		if !g.LoadHouseItems() || h.syncFlags&HouseSyncUpdate != 0 {
			t.Error("loadMap clears HOUSE_SYNC_UPDATE")
		}
		if d := door.specialDescription(); !strings.HasPrefix(d, "It belongs to house 'Rhyves Flats 14'. ") {
			t.Errorf("door description: %q", d)
		}
	})
}

func TestNestedTorchDecaysAfterHouseLoad(t *testing.T) {
	s, _, store, _, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	s.must(func() {
		g := s.g
		clock := &vsched{now: g.now()}
		g.sched, g.Now = clock, func() int64 { return clock.now }
		tile := g.Map.TileAt(pos(111, 106, 7))
		bag := mustItem(t, g, 1987, 1)
		inner := mustItem(t, g, 1987, 1)
		torch := mustItem(t, g, 2051, 1)
		torch.SetDuration(1000)
		inner.internalAddThing(torch)
		bag.internalAddThing(inner)
		tile.InternalAddItem(bag)
		var blob otb.PropWriteStream
		saveTile(&blob, tile)
		store.blobs, store.blobsOK = []persist.HouseBlob{{HouseID: 1, Data: blob.Bytes()}}, true
		if g.RemoveItem(bag, -1) != enums.RET_NOERROR || !g.LoadHouseItems() {
			t.Error("binary house reload failed")
			return
		}
		loaded := tile.items[0].Contents()[0]
		if got := loaded.Contents()[0]; got.ID != 2051 || got.Duration() != 1000 || got.Decaying() != DECAYING_TRUE {
			t.Errorf("house torch: id=%d duration=%d decay=%v", got.ID, got.Duration(), got.Decaying())
			return
		}
		g.cleanup()
		g.addEvent(time.Second, g.checkDecay)
		clock.advance(2000)
		if got := loaded.Contents()[0].ID; got != 2053 {
			t.Errorf("house torch after deadline: ID %d, expected 2053", got)
		}
	})
}

func TestHouseInitReentry(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	e.s.must(func() {
		g := e.s.g
		g.setGameState(GAMESTATE_INIT)
		e.vs.advance(25)
		g.setGameState(GAMESTATE_NORMAL)
		g.setGameState(GAMESTATE_INIT)
		e.vs.advance(2000)
		got := make([]string, 0, 4)
		thinkCount := 0
		for _, call := range e.h.calls {
			if strings.HasPrefix(call, "think:") {
				thinkCount++
			} else {
				got = append(got, call)
			}
		}
		want := []string{"startup", "startup", "timer:06:00:01", "timer:06:00:02"}
		if thinkCount != 40 || !slices.Equal(got, want) {
			t.Errorf("think=%d (expected 40), other events=%v (expected %v)", thinkCount, got, want)
		}
	})
}

func TestHouseTileOrder(t *testing.T) {
	g, _ := newTestGame(t)
	g.Map.Width, g.Map.Height = 2048, 33
	var want []position.Position
	for x := uint16(1); uint32(x) < g.Map.Width; x += chunkSize {
		want = append(want, pos(x, 32, 6))
	}
	want = append(want, pos(1, 33, 6), pos(1, 1, 7), pos(1, 32, 7))
	for _, at := range slices.Backward(want) {
		g.setTile(at.X, at.Y, at.Z, newTile(at, false, nil))
	}
	for _, at := range []position.Position{pos(0, 32, 6), pos(1, 0, 6), pos(2049, 32, 6), pos(1, 34, 6)} {
		g.setTile(at.X, at.Y, at.Z, newTile(at, false, nil))
	}
	var got []position.Position
	g.eachTileRowMajor(func(tile *Tile) { got = append(got, tile.pos) })
	if !slices.Equal(got, want) {
		t.Fatalf("order or limits of visit to the tiles: %v", got)
	}
}
