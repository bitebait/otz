// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestHouseSellNegativeMinimumLevel(t *testing.T) {
	s, cl, _, h, _ := newHouseScenario(t, "buyableAndSellableHouses = true\nhouseRentPeriod = 'never'\nhousesPerAccount = 0\nlevelToBuyHouse = -1\n")
	s.must(func() {
		seller, buyer := s.pl("Alice"), s.pl("Bob")
		h.setOwner(seller.guid)
		buyer.premiumDays = 1

		mark := len(cl["Alice"].events())
		s.g.HouseSell(seller, buyer.name)

		wantEvents(t, "negative minimum level", only(since(cl["Alice"], mark), "cancel:"),
			[]string{"cancel:Trade player has to be at least Level -1 to buy house."})
		if seller.trade.item != nil {
			t.Error("refused sale opened a trade")
		}
	})
}

type houseOfferClient struct {
	*recClient
	items []*Item
}

func (c *houseOfferClient) SendTradeItem(_ string, items []*Item, _ bool) {
	c.items = slices.Clone(items)
}

func TestDoorIDIsAnAttribute(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)

	dr := mustItem(t, g, id.door, 0)
	if !dr.UnserializeAttr(ps([]byte{uint8(ATTR_HOUSEDOORID), 12})) {
		t.Fatal("ATTR_HOUSEDOORID")
	}
	if v, ok := dr.attrs.Int("doorid"); !ok || v != 12 || dr.DoorID() != 12 {
		t.Errorf("doorid no mapa = %d,%v; DoorID = %d", v, ok, dr.DoorID())
	}
	w := &otb.PropWriteStream{}
	dr.SerializeAttr(w)
	b := w.Bytes()
	if len(b) == 0 || AttrType(b[0]) != ATTR_ATTRIBUTE_MAP {
		t.Fatalf("door blob = %v", b)
	}
	dr2 := mustItem(t, g, id.door, 0)
	if !dr2.UnserializeAttr(ps(b)) || dr2.DoorID() != 12 {
		t.Errorf("round-trip: DoorID = %d", dr2.DoorID())
	}
	// The stored door ID is a uint32 even though map door IDs fit in a byte.
	dr3 := mustItem(t, g, id.door, 0)
	dr3.SetDoorID(300)
	if dr3.DoorID() != 300 {
		t.Errorf("DoorID = %d, expected 300", dr3.DoorID())
	}
	dr4 := mustItem(t, g, id.door, 0)
	w = &otb.PropWriteStream{}
	dr4.SerializeAttr(w)
	if dr4.DoorID() != 0 || w.Len() != 0 {
		t.Errorf("door without id: DoorID = %d, blob = %v", dr4.DoorID(), w.Bytes())
	}
}

func TestBedSerializeSleeper(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)

	bd := mustItem(t, g, id.bed, 0)
	w := &otb.PropWriteStream{}
	bd.SerializeAttr(w)
	empty := w.Bytes()
	plain := mustItem(t, g, id.bed, 0)
	plain.attrs.Erase("description")
	if len(empty) == 0 || AttrType(empty[0]) != ATTR_ATTRIBUTE_MAP ||
		!plain.UnserializeAttr(ps(empty)) || plain.Sleeper() != 0 ||
		plain.specialDescription() != "Nobody is sleeping there." ||
		bd.specialDescription() != plain.specialDescription() {
		t.Errorf("free bed: description %q, blob %v", bd.specialDescription(), empty)
	}

	bd.ext.sleeper = 42
	bd.attrs.SetInt("sleepstart", 1700000000)
	w = &otb.PropWriteStream{}
	bd.SerializeAttr(w)
	b := w.Bytes()
	// The sleeper GUID follows the base item attributes.
	tail := (&blob{}).u8(uint8(ATTR_SLEEPERGUID)).u32(42).bytes()
	if len(b) < len(tail)+1 || AttrType(b[0]) != ATTR_ATTRIBUTE_MAP || string(b[len(b)-len(tail):]) != string(tail) {
		t.Fatalf("bed blob = %v", b)
	}
	bd2 := mustItem(t, g, id.bed, 0)
	if !bd2.UnserializeAttr(ps(b)) || bd2.Sleeper() != 42 {
		t.Errorf("round-trip: Sleeper = %d", bd2.Sleeper())
	}
	if v, _ := bd2.attrs.Int("sleepstart"); v != 1700000000 {
		t.Errorf("sleepstart = %d", v)
	}
}

type guildNameStore struct{ testStore }

func (guildNameStore) GetGuildByID(id uint32) (string, bool) {
	if id == 77 {
		return "Clan", true
	}
	return "", false
}

func replaceTile(g *Game, t *Tile) {
	p := t.pos
	if c := g.Map.chunks[chunkKey(p.X, p.Y, p.Z)]; c != nil {
		c.tiles[p.X&chunkMask][p.Y&chunkMask] = nil
	}
	g.SetTile(p.X, p.Y, p.Z, t)
}

type houseCase struct {
	name       string
	guid       uint32
	guildID    uint32
	rankID     uint32
	guildLevel enums.GuildLevel
}

var h11a = []houseCase{
	{"Dono", 100, 0, 0, 0},
	{"Visitante", 101, 0, 0, 0},
	{"Excluido", 102, 0, 0, 0},
	{"Membro", 103, 1, 11, enums.GUILDLEVEL_MEMBER},
	{"Forasteiro", 104, 2, 21, enums.GUILDLEVEL_MEMBER},
	{"Chefe", 105, 1, 12, enums.GUILDLEVEL_LEADER},
}

// houseTrial places each player beside a house tile.
func houseTrial(t *testing.T, cfg string, owner uint32, guild bool, guest, sub string, ownerState bool) (map[string]bool, map[string]*recClient, *scenario) {
	t.Helper()
	s := newScenario(t, "loginProtectionPeriod = 0\n"+cfg)
	for i, c := range h11a {
		rec := s.record(c.guid, pos(100, uint16(100+i), 7))
		rec.Level = 8
		rec.GuildID, rec.RankID, rec.GuildLevel = c.guildID, c.rankID, c.guildLevel
		s.store.add(c.name, rec)
	}
	s.store.guildIDs = map[string]uint32{"clan": 1}
	s.store.rankIDs = map[string]uint32{"1:member": 11, "1:leader": 12, "1:vice-leader": 13}
	clients := map[string]*recClient{}
	s.must(func() {
		g := s.g
		h := g.Houses.Get(1, true)
		h.SetStatic(HouseStatic{Name: "House", Entry: pos(100, 100, 7), Guild: guild})
		for i := range h11a {
			y := uint16(100 + i)
			s.tile(100, y, 7, s.ids.ground)
			tl := newTile(pos(101, y, 7), true, h)
			tl.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
			replaceTile(g, tl)
			h.AddTile(tl)
		}
		if ownerState {
			h.ApplyState(persist.HouseState{ID: 1, Owner: owner})
			h.SetAccessList(GuestList, guest, g.houseLookup())
			h.SetAccessList(SubOwnerList, sub, g.houseLookup())
		}
	})
	for i, c := range h11a {
		clients[c.name] = s.login(c.name, uint32(c.guid*10))
		if clients[c.name].accepted == 0 {
			t.Fatalf("%s login: %v", c.name, clients[c.name].events())
		}
		_ = i
	}
	passed := map[string]bool{}
	for i, c := range h11a {
		name, y := c.name, uint16(100+i)
		s.must(func() { s.g.PlayerMove(s.pl(name).id, position.EAST) })
		s.advance(2000)
		s.must(func() {})
		passed[name] = s.pl(name).Position() == pos(101, y, 7)
	}
	return passed, clients, s
}

func (c *recClient) SendHouseWindow(id uint32, text string) { c.rec("housewin:%d:%s", id, text) }
func (c *recClient) SendCreatureEmblem(cr *Creature, pos position.Position, stackpos uint32) {
	c.rec("emblem:%s:%d,%d,%d#%d", cr.Name(), pos.X, pos.Y, pos.Z, stackpos)
}
func (f *fakeClient) SendHouseWindow(uint32, string) { f.rec("SendHouseWindow") }
func (f *fakeClient) SendCreatureEmblem(*Creature, position.Position, uint32) {
	f.rec("SendCreatureEmblem")
}

type houseStore struct {
	*fakeStore
	hmu sync.Mutex

	saveHouse     []persist.HouseRecord
	saveHouses    [][]persist.HouseRecord
	saveHousesF   []bool
	saveHouseFail bool

	auctions   []persist.Auction
	auctionsOK bool
	settled    []persist.Auction

	changed   []bool
	syncs     []persist.HouseSync
	updateOK  bool
	worldSeen []uint32

	guildNames  map[uint32]string
	guildOwners map[uint32]uint32
	accounts    map[uint32]persist.Account

	blobs      []persist.HouseBlob
	blobsOK    bool
	savedBlobs []persist.HouseBlob
	tiles      map[uint32][]persist.TileRow
	tileItems  map[uint32][]persist.TileItemRow
	oldTiles   map[position.Position]uint32
	savedTiles []persist.TileRow
	savedItems []persist.TileItemRow
	saveTilesN int
	saveDataN  int
}

func newHouseStore(f *fakeStore) *houseStore {
	return &houseStore{fakeStore: f, auctionsOK: true, updateOK: true,
		guildNames: map[uint32]string{}, guildOwners: map[uint32]uint32{}, accounts: map[uint32]persist.Account{},
		tiles: map[uint32][]persist.TileRow{}, tileItems: map[uint32][]persist.TileItemRow{}, oldTiles: map[position.Position]uint32{}}
}

func (s *houseStore) SaveHouse(rec persist.HouseRecord) bool {
	s.hmu.Lock()
	defer s.hmu.Unlock()
	s.saveHouse = append(s.saveHouse, rec)
	return !s.saveHouseFail
}

func (s *houseStore) SaveHouses(recs []persist.HouseRecord) bool {
	s.hmu.Lock()
	defer s.hmu.Unlock()
	s.saveHouses = append(s.saveHouses, append([]persist.HouseRecord(nil), recs...))
	if n := len(s.saveHouses) - 1; n < len(s.saveHousesF) {
		return s.saveHousesF[n]
	}
	return true
}

func (s *houseStore) ExpiredAuctions(int32, int64) ([]persist.Auction, bool) {
	return s.auctions, s.auctionsOK
}

func (s *houseStore) UpdateHouses(world uint32, h []persist.HouseSync) ([]bool, bool) {
	s.syncs = append([]persist.HouseSync(nil), h...)
	s.worldSeen = append(s.worldSeen, world)
	return s.changed, s.updateOK
}

func (s *houseStore) GetGuildByID(id uint32) (string, bool) {
	n, ok := s.guildNames[id]
	return n, ok
}
func (s *houseStore) SwapGuildIDToOwner(id uint32) (uint32, bool) {
	o, ok := s.guildOwners[id]
	return o, ok
}
func (s *houseStore) LoadAccount(id uint32, _ bool) persist.Account { return s.accounts[id] }

func (s *houseStore) LoadHouseData(uint32) ([]persist.HouseBlob, bool) { return s.blobs, s.blobsOK }
func (s *houseStore) SaveHouseData(_ uint32, b []persist.HouseBlob) bool {
	s.saveDataN++
	s.savedBlobs = append([]persist.HouseBlob(nil), b...)
	return true
}
func (s *houseStore) LoadHouseTiles(_ uint32, house uint32) ([]persist.TileRow, bool) {
	t := s.tiles[house]
	return t, len(t) != 0
}
func (s *houseStore) TileIDAt(_ uint32, pos position.Position) (uint32, bool) {
	id, ok := s.oldTiles[pos]
	return id, ok
}
func (s *houseStore) LoadTileItems(_ uint32, tile uint32) ([]persist.TileItemRow, bool) {
	rows := append([]persist.TileItemRow(nil), s.tileItems[tile]...)
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && rows[j-1].SID < rows[j].SID; j-- {
			rows[j-1], rows[j] = rows[j], rows[j-1]
		}
	}
	return rows, len(rows) != 0
}
func (s *houseStore) SaveTiles(_ uint32, t []persist.TileRow, it []persist.TileItemRow) bool {
	s.saveTilesN++
	s.savedTiles = append([]persist.TileRow(nil), t...)
	s.savedItems = append([]persist.TileItemRow(nil), it...)
	return true
}

func houseDesc(h *House) string {
	return fmt.Sprintf("home %d owner=%d paid=%d notices=%d notice=%d", h.id, h.owner, h.paidUntil, h.warnings, h.lastWarning)
}

var _ = enums.RET_NOERROR

const (
	goldCoin     = 2148
	platinumCoin = 2152
	crystalCoin  = 2160
)

func TestHouseItemStorageRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		binary                   bool
		wantSaveTiles, wantBlobs int
	}{
		{"relational", false, 1, 0},
		{"binary", true, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, hs, _, _ := newHouseScenario(t, fmt.Sprintf("useHouseDataStorage = %t\n", tc.binary))
			s.must(func() {
				g := s.g
				clearSerializableHouseTileItems(g, g.Map.TileAt(pos(111, 105, 7)))
				_, _, _, y := seedHouseTileWithNestedItems(t, s)
				tl := g.Map.TileAt(pos(111, 106, 7))
				before := serializableHouseTileSnapshot(tl)
				if !g.saveHouseItems() || hs.saveTilesN != tc.wantSaveTiles || hs.saveDataN != tc.wantBlobs {
					t.Fatalf("SaveTiles=%d SaveHouseData=%d", hs.saveTilesN, hs.saveDataN)
				}
				if tc.binary {
					// The binary header stores x and y as 16-bit unsigned integers, z as an 8-bit unsigned integer, and the item count as a 32-bit unsigned integer.
					if len(hs.savedBlobs) != 1 || hs.savedBlobs[0].HouseID != 1 {
						t.Fatalf("blobs: %+v", hs.savedBlobs)
					}
					d := hs.savedBlobs[0].Data
					if d[0] != 111 || d[1] != 0 || d[2] != 106 || d[3] != 0 || d[4] != 7 || d[5] != 2 || d[6] != 0 || d[7] != 0 || d[8] != 0 {
						t.Errorf("block header (x, y, z, n=2): % x", d[:9])
					}
					hs.blobs, hs.blobsOK = hs.savedBlobs, true
				} else {
					// The relational format stores top-level items first, followed by their children in breadth-first order.
					if len(hs.savedTiles) != 1 || hs.savedTiles[0].HouseID != 1 || hs.savedTiles[0].Pos != pos(111, 106, 7) || hs.savedTiles[0].ID != 0 {
						t.Fatalf("saved tiles: %+v", hs.savedTiles)
					}
					rows := hs.savedItems
					if len(rows) != 4 {
						t.Fatalf("4 lines (A, backpack, Y, X): %+v", rows)
					}
					var bagSid int32
					for i, r := range rows[:2] {
						if r.SID != int32(i+1) || r.PID != 0 || r.TileID != 0 {
							t.Errorf("top: %+v", r)
						}
						if r.ItemType == int32(bagID) {
							bagSid = r.SID
						}
					}
					if rows[2].SID != 3 || rows[2].PID != bagSid || rows[2].ItemType != int32(y.ID) || rows[2].Count != 7 ||
						rows[3].SID != 4 || rows[3].PID != bagSid || rows[3].ItemType != int32(s.ids.plain) {
						t.Errorf("children in width in container order [Y, X]: %+v", rows[2:])
					}
					hs.tiles[1] = hs.savedTiles
					hs.tileItems[0] = rows
				}
				clearSerializableHouseTileItems(g, tl)
				if serializableHouseTileSnapshot(tl) != "" {
					t.Fatal("tile should be empty before loading")
				}
				if !g.LoadHouseItems() {
					t.Fatal("LoadHouseItems failed")
				}
				if after := serializableHouseTileSnapshot(tl); after != before {
					t.Errorf("round trip:\n before %s\n after  %s", before, after)
				}
				if tc.binary {
					hs.blobsOK = false
					if g.LoadHouseItems() {
						t.Error("no lines in house_data, loadMapBinary → false")
					}
					// An unknown tile ends the blob without failing the load.
					hs.blobs, hs.blobsOK = []persist.HouseBlob{{HouseID: 1, Data: []byte{0x10, 0x27, 0x10, 0x27, 7, 1, 0, 0, 0, 0x3c, 0x08, 0, 0}}}, true
					if !g.LoadHouseItems() {
						t.Error("invalid tile only records error")
					}
				}
			})
		})
	}
}

func TestPendingHouseTransferKeepsItemsOnDepotSaveFailure(t *testing.T) {
	for _, mode := range []string{"relational", "binary"} {
		for _, town := range []uint32{2, 100} {
			t.Run(fmt.Sprintf("%s/town-%d", mode, town), func(t *testing.T) {
				binary := mode == "binary"
				s, _, store, h, _ := newHouseScenario(t, fmt.Sprintf("useHouseDataStorage = %t\n", binary))
				s.must(func() {
					g := s.g
					first, second := pos(111, 106, 7), pos(112, 106, 7)
					rec := s.record(3, pos(110, 106, 7))
					rec.Saving, rec.TownID = true, town
					store.add("Carol", rec)
					h.owner, h.pending, h.townID = rec.GUID, true, town
					if town < 100 {
						store.failSaves = 1
					}

					if binary {
						for _, at := range []position.Position{first, second} {
							data := (&blob{}).u16(at.X).u16(at.Y).u8(uint8(at.Z)).u32(1).
								u16(s.ids.plain).u8(uint8(ATTR_END)).bytes()
							store.blobs = append(store.blobs, persist.HouseBlob{HouseID: h.id, Data: data})
						}
						store.blobsOK = true
					} else {
						store.tiles[h.id] = []persist.TileRow{{ID: 1, Pos: first}, {ID: 2, Pos: second}}
						for _, tile := range store.tiles[h.id] {
							store.tileItems[tile.ID] = []persist.TileItemRow{{SID: 1, ItemType: int32(s.ids.plain), Count: 1}}
						}
					}

					if !g.LoadHouseItems() || !h.pending {
						t.Fatal("failed transfer must stay pending")
					}
					if persisted, _ := store.LoadPlayer("Carol", false); len(persisted.Depots) != 0 {
						t.Fatal("failed transfer changed the persisted depot")
					}
					tiles := []*Tile{g.Map.TileAt(first), g.Map.TileAt(second)}
					want := fmt.Sprintf("%d×1", s.ids.plain)
					for _, tile := range tiles {
						if got := serializableHouseTileSnapshot(tile); got != want {
							t.Fatalf("tile %s after failed transfer = %q, want %q", tile.pos, got, want)
						}
					}
					g.Houses.Get(2, true)
					if !g.saveMap() || len(store.saveHouses) != 1 || len(store.saveHouses[0]) != 1 || store.saveHouses[0][0].ID != 2 {
						t.Fatal("map save must retain the failed house's transfer flag and save other houses")
					}
					if binary {
						store.blobs = store.savedBlobs
					} else {
						store.tiles[h.id] = store.savedTiles
						store.tileItems = map[uint32][]persist.TileItemRow{}
						for _, row := range store.savedItems {
							store.tileItems[row.TileID] = append(store.tileItems[row.TileID], row)
						}
					}
					for _, tile := range tiles {
						clearSerializableHouseTileItems(g, tile)
					}
					h.townID, rec.TownID = 2, 2
					store.add("Carol", rec)
					if !g.LoadHouseItems() || h.pending {
						t.Fatal("retry must complete the pending transfer")
					}
					persisted, _ := store.LoadPlayer("Carol", false)
					if len(persisted.Depots) != 1 || len(persisted.Depots[0].Items) != 3 {
						t.Fatal("retry must save two items and the depot chest")
					}
					for _, item := range persisted.Depots[0].Items[:2] {
						if item.ID != s.ids.plain || item.Count != 1 {
							t.Fatalf("unexpected transferred item: %v", item)
						}
					}
				})
			})
		}
	}
}

func TestBedUseMovesAndSchedulesLogout(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sex       uint16
		used, end uint16
	}{
		{"male", 1, 1768, 1769},
		{"female", 0, 7783, 7784},
		{"single", 1, 1768, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cl, _, h, _ := newHouseScenario(t, "")
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				h.owner = p.guid
				p.sex = tc.sex
				vs := &vsched{now: 2_147_483_655_999}
				g.sched, g.Now = vs, func() int64 { return vs.now }
				at := pos(111, 106, 7)
				bed := placeItem(t, g, at, 1756)
				halves := []*Item{bed}
				wantIDs := []uint16{tc.used}
				if tc.end != 0 {
					halves = append(halves, placeItem(t, g, pos(112, 106, 7), 1757))
					wantIDs = append(wantIDs, tc.end)
				}
				g.PlayerUseItem(p.id, at, int16(bed.indexInParent()), 0, uint16(bed.Type().ClientID), false)
				if p.Position() != at || g.bedSleepers[p.guid] != bed || !cl["Alice"].has(recordedMagicEffect(enums.MAGIC_EFFECT_SLEEP, at)) {
					t.Errorf("sleep: position=%v, index=%p, events=%v", p.Position(), g.bedSleepers[p.guid], cl["Alice"].events())
				}
				for i, half := range halves {
					start, _ := half.attrs.Int("sleepstart")
					if half.ID != wantIDs[i] || half.Sleeper() != p.guid || start != -2_147_483_641 || half.specialDescription() != "Alice is sleeping there." {
						t.Errorf("half %d: ID=%d GUID=%d start=%d description=%q", i, half.ID, half.Sleeper(), start, half.specialDescription())
					}
				}
				vs.advance(49)
				if g.PlayerByID(p.id) != p || cl["Alice"].has("disconnect") {
					t.Error("disconnected before 50 ms")
				}
				vs.advance(1)
				if g.PlayerByID(p.id) != nil || !cl["Alice"].has("disconnect") || cl["Alice"].has(recordedMagicEffect(enums.MAGIC_EFFECT_POFF, at)) {
					t.Error("the player should disconnect at 50 ms without a logout effect")
				}
			})
		})
	}
}

func TestBedUseRejectsModReclassification(t *testing.T) {
	mod, err := tools.ParseXML("mod.xml", []byte(`<item id="1756" override="yes"><attribute key="type" value="key"/></item>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		owner, sleeper uint32
	}{
		{"free bed used by owner", 1, 0},
		{"occupied bed with missing sleeper", 2, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cl, _, h, _ := newHouseScenario(t, "")
			catalog := loadIsolatedTestCatalog(t)
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.Items = catalog
				h.owner = tc.owner
				if h.owner != p.guid {
					h.SetAccessListEx(GuestList, p.name, g.houseLookup(), false)
				}
				vs := &vsched{now: houseScenarioEpoch * 1000}
				g.sched, g.Now = vs, func() int64 { return vs.now }
				at := pos(111, 106, 7)
				bed := placeItem(t, g, at, 1756)
				bed.ext.sleeper = tc.sleeper
				if !bed.Type().IsBed() || !g.canUseBed(bed, p) {
					t.Fatal("the original bed should be usable")
				}
				if warnings := catalog.ParseModItem(mod.Root, uint32(bed.ID)); len(warnings) != 0 {
					t.Fatalf("mod warnings: %v", warnings)
				}
				if !bed.IsBed() || bed.Type().Type != items.TypeKey {
					t.Fatal("the placed bed should keep its class and acquire the key type")
				}
				client := cl["Alice"]
				mark, before := len(client.events()), p.Position()
				g.PlayerUseItem(p.id, at, int16(bed.indexInParent()), 0, uint16(bed.Type().ClientID), false)
				vs.advance(50)
				message, _ := CancelMessage(enums.RET_CANNOTUSETHISOBJECT)
				wantEvents(t, "reclassified bed", only(since(client, mark), "cancel:"), []string{"cancel:" + message})
				if bed.Sleeper() != tc.sleeper || g.bedSleepers[p.guid] != nil || p.Position() != before {
					t.Error("using the reclassified bed changed the sleeper or player position")
				}
				if g.PlayerByID(p.id) != p || client.has("disconnect") {
					t.Error("using the reclassified bed disconnected the player")
				}
			})
		})
	}
}

func TestBedUseChecksHousePremiumFightAndSleeper(t *testing.T) {
	for _, tc := range []struct {
		name, cfg, guests, subowners string
		bedID                        uint16
		owner, sleeper               uint32
		outside, free, fighting      bool
		cancel                       enums.ReturnValue
	}{
		{name: "outside", outside: true, bedID: 1756, cancel: enums.RET_CANNOTUSETHISOBJECT},
		{name: "needs premium", owner: 1, free: true, bedID: 1756, cancel: enums.RET_CANNOTUSETHISOBJECT},
		{name: "in fight", owner: 1, fighting: true, bedID: 1756, cancel: enums.RET_CANNOTUSETHISOBJECT},
		{name: "lower access", owner: 2, guests: "Alice", subowners: "Carol", sleeper: 3, bedID: 1768, cancel: enums.RET_CANNOTUSETHISOBJECT},
		{name: "equal access", owner: 2, guests: "Alice\nCarol", sleeper: 3, bedID: 1768, cancel: enums.RET_NOERROR},
		{name: "greater access", owner: 2, guests: "Carol", subowners: "Alice", sleeper: 3, bedID: 1768, cancel: enums.RET_NOERROR},
		{name: "owner override", owner: 1, subowners: "Carol", sleeper: 3, bedID: 1768, cancel: enums.RET_NOERROR},
		{name: "missing offline character", owner: 2, guests: "Alice", sleeper: 42, bedID: 1768, cancel: enums.RET_NOERROR},
		{name: "premium disabled", cfg: "bedsRequirePremium = false\n", owner: 2, guests: "Alice", free: true, sleeper: 42, bedID: 1768, cancel: enums.RET_NOERROR},
		{name: "occupied without free form", owner: 2, guests: "Alice", sleeper: 42, bedID: 1756, cancel: enums.RET_NOTPOSSIBLE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cl, _, h, _ := newHouseScenario(t, tc.cfg)
			s.store.add("Carol", s.record(3, pos(110, 106, 7)))
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				h.owner = tc.owner
				h.SetAccessListEx(GuestList, tc.guests, g.houseLookup(), false)
				h.SetAccessListEx(SubOwnerList, tc.subowners, g.houseLookup(), false)
				if tc.free {
					p.premiumDays = 0
				}
				if tc.fighting {
					p.addCondition(ConditionSpec{Type: conditionInFight, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000})
				}
				at := pos(111, 106, 7)
				if tc.outside {
					at = pos(110, 106, 7)
				}
				bed := placeItem(t, g, at, tc.bedID)
				bed.ext.sleeper = tc.sleeper
				bed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch))
				client := cl["Alice"]
				mark := len(client.events())
				before := p.Position()
				g.PlayerUseItem(p.id, at, int16(bed.indexInParent()), 0, uint16(bed.Type().ClientID), false)
				if p.Position() != before {
					t.Errorf("player moved to %v", p.Position())
				}
				if tc.cancel == enums.RET_NOERROR {
					if bed.Sleeper() != 0 || bed.ID != 1756 || !client.has(recordedMagicEffect(enums.MAGIC_EFFECT_POFF, before)) {
						t.Error("waking up should free the bed and send POFF at the player's position")
					}
					wantEvents(t, "permitted use", only(since(client, mark), "cancel:"), nil)
					return
				}
				message, _ := CancelMessage(tc.cancel)
				wantEvents(t, "use refused", only(since(client, mark), "cancel:", "effect:"), []string{"cancel:" + message})
				if bed.Sleeper() != tc.sleeper || bed.ID != tc.bedID {
					t.Error("use refused changed the bed")
				}
			})
		})
	}
}

func TestBedLoadedSleeperWakesOnLogin(t *testing.T) {
	for _, source := range []string{"OTBM", "binary", "relational"} {
		t.Run(source, func(t *testing.T) {
			cfg := "useHouseDataStorage = false\n"
			if source == "binary" {
				cfg = "useHouseDataStorage = true\n"
			}
			s, _, hs, h, _ := newHouseScenario(t, cfg)
			rec := s.record(3, pos(110, 106, 7))
			rec.Soul = 50
			regen := activeCondition{ConditionSpec: ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: 90_000}}
			rec.Conditions = regen.appendBlob(nil)
			s.store.add("Carol", rec)
			attrs := (&blob{}).u8(uint8(ATTR_SLEEPERGUID)).u32(rec.GUID).u8(uint8(ATTR_SLEEPSTART)).u32(uint32(houseScenarioEpoch - 900)).u8(0).bytes()
			var halves [2]*Item
			s.must(func() {
				g := s.g
				var data otb.PropWriteStream
				for i := range halves {
					at := pos(111+uint16(i), 106, 7)
					id := uint16(1768 + i)
					switch source {
					case "OTBM":
						at = pos(150+uint16(i), 106, 7)
						if err := g.LoadTile(at, 0, h.id, []otbm.ItemData{{ID: s.ids.ground}, {ID: id, Props: attrs}}); err != nil {
							t.Errorf("LoadTile: %v", err)
							return
						}
					case "binary":
						placeItem(t, g, at, 1756+uint16(i))
						data.AddShort(at.X)
						data.AddShort(at.Y)
						data.AddByte(uint8(at.Z))
						data.AddLong(1)
						data.AddShort(id)
						for _, b := range attrs {
							data.AddByte(b)
						}
					case "relational":
						placeItem(t, g, at, 1756+uint16(i))
						tileID := uint32(i + 1)
						hs.tiles[h.id] = append(hs.tiles[h.id], persist.TileRow{ID: tileID, HouseID: h.id, Pos: at})
						hs.tileItems[tileID] = []persist.TileItemRow{{TileID: tileID, SID: 1, ItemType: int32(id), Count: 1, Attrs: attrs}}
					}
					halves[i] = g.bedAt(g.Map.TileAt(at))
				}
				if source != "OTBM" {
					hs.blobs, hs.blobsOK = []persist.HouseBlob{{HouseID: h.id, Data: data.Bytes()}}, true
					if !g.LoadHouseItems() {
						t.Error("LoadHouseItems failed")
					}
				}
				for i, bed := range halves {
					if bed == nil || bed.ID != uint16(1768+i) || bed.Sleeper() != rec.GUID || bed.specialDescription() != "Carol is sleeping there." {
						t.Errorf("half load %d: %+v", i, bed)
					}
				}
				if g.bedSleepers[rec.GUID] != halves[1] {
					t.Error("the last bed half loaded should be indexed by the sleeper's GUID")
				}
			})
			s.login("Carol", rec.AccountID)
			s.must(func() {
				g, p := s.g, s.pl("Carol")
				if p.health != 303 || p.mana != 53 || p.soul != 51 || p.HasCondition(conditionRegeneration, 0) {
					t.Errorf("awakened with health=%d mana=%d soul=%d regeneration=%v", p.health, p.mana, p.soul, p.HasCondition(conditionRegeneration, 0))
				}
				if g.bedSleepers[rec.GUID] != nil {
					t.Error("wake up left GUID indexed")
				}
				for i, bed := range halves {
					if bed == nil || bed.ID != uint16(1756+i) || bed.Sleeper() != 0 || bed.attrs.HasInt("sleepstart") || bed.specialDescription() != "Nobody is sleeping there." {
						t.Errorf("half %d still occupied: %+v", i, bed)
					}
				}
				g.PlayerLogout(p.id)
			})
			s.login("Carol", rec.AccountID)
			s.must(func() {
				p := s.pl("Carol")
				if p.health != 303 || p.mana != 53 || p.soul != 51 {
					t.Errorf("second login regenerated again: health=%d mana=%d soul=%d", p.health, p.mana, p.soul)
				}
			})
		})
	}
}

func TestStateReloadConfigHousePrice(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	path := t.TempDir() + "/config.lua"
	write := func(lua string) {
		t.Helper()
		if err := osWriteFile(path, lua); err != nil {
			t.Fatal(err)
		}
	}
	write("housePriceEachSquare = 1000\n")
	cfg, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s.must(func() {
		g := s.g
		g.ConfigHolder, g.Config = newConfigHolder(cfg), nil
		mk := func(id uint32, owner uint32, price, rent uint32) *House {
			h := g.Houses.Get(id, true)
			h.tiles = []*Tile{g.Map.TileAt(pos(100, 100, 7)), g.Map.TileAt(pos(101, 100, 7)), g.Map.TileAt(pos(102, 100, 7))}
			h.owner, h.price, h.rent = owner, price, rent
			return h
		}
		h1, h2 := mk(1, 0, 3000, 100), mk(2, 5, 999, 5)

		write("housePriceEachSquare = 1000\nhousePriceAsRent = true\n")
		if !g.reloadInfo(RELOAD_CONFIG, 0) || h1.price != 3000 || h1.rent != 100 {
			t.Errorf("equal price=%d rent=%d", h1.price, h1.rent)
		}
		write("housePriceEachSquare = 500\nhousePriceAsRent = true\n")
		if !g.reloadInfo(RELOAD_CONFIG, 0) || g.cfg().Number(configHousePrice) != 500 {
			t.Fatal("the holder should have the new value")
		}
		if h1.price != 1500 || h1.rent != 1500 || h2.price != 1500 || h2.rent != 1500 {
			t.Errorf("boxes: %d/%d %d/%d, expected 1500/1500 in the two", h1.price, h1.rent, h2.price, h2.rent)
		}
		write("housePriceEachSquare = -1\nhousePriceAsRent = false\n")
		if !g.reloadInfo(RELOAD_CONFIG, 0) || h1.price != 0 || h1.rent != 1500 || h2.price != 0 || h2.rent != 1500 {
			t.Errorf("boxes with negative price: %d/%d %d/%d, expected 0/1500 in both", h1.price, h1.rent, h2.price, h2.rent)
		}
		removeFile(path)
		cur := g.cfg()
		if g.reloadInfo(RELOAD_CONFIG, 0) || g.cfg() != cur || !e.logHas("[Error - Game::reloadInfo] Failed to reload config.") {
			t.Error("reload failure cannot change config")
		}
	})
}

func TestStateShowTextDialogAndEditHouseShareCounter(t *testing.T) {
	e := stateScenario(t, "", time.Date(2026, 11, 23, 6, 0, 0, 0, time.UTC))
	s := e.s
	s.must(func() {
		g := s.g
		alice := g.PlayerByName("Alice")
		mark := len(e.cl["Alice"].events())
		alice.ShowTextDialog(2160, "commands")
		alice.setEditHouse(nil, 0)
		alice.ShowTextDialog(2160, "de novo")
		if got := only(since(e.cl["Alice"], mark), "textraw:"); fmt.Sprint(got) != "[textraw:1:2160:commands textraw:3:2160:de novo]" {
			t.Errorf("0x96 raw and shared counter: %v", got)
		}
		mark = len(e.cl["Alice"].events())
		g.PlayerWriteItem(alice.id, 3, "x")
		if got := only(since(e.cl["Alice"], mark), "cancel:"); len(got) != 0 {
			t.Errorf("text above maxLen is silent: %v", got)
		}
	})
}

func houseDoorCatalog(t *testing.T, xml string) *items.Catalog {
	t.Helper()
	if xml == "" {
		return realCatalog(t)
	}
	realCatalog(t)
	path := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(path, []byte("<items>"+xml+"</items>"), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, _, err := items.Load(filepath.Join(refData, "items.otb"), path, items.Options{
		SkipItemsVersion: true, RandomizationPath: filepath.Join(refData, "randomization.xml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func houseDoorGame(t *testing.T, cat *items.Catalog) *Game {
	t.Helper()
	return NewGame(cat, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func positionsString(ps []position.Position) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return strings.Join(out, " ")
}
