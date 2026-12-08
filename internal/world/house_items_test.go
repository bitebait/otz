// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseDepotAtomicTransfer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		owner   uint32
		writeOK bool
		noSave  bool
	}{
		{name: "write rejected", owner: 3},
		{name: "write committed", owner: 3, writeOK: true},
		{name: "saving disabled in database", owner: 1, writeOK: true, noSave: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			d, store := newSQLiteWorldFixtureStore(t)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name, clear) VALUES (1, ?, 'House', 1), (2, 0, 'Other', 0)", tc.owner)
			if tc.noSave {
				execWorldFixtureSQL(t, d, "UPDATE players SET save = 0 WHERE id = ?", tc.owner)
			}
			if !tc.writeOK {
				execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_depot BEFORE INSERT ON player_depotitems BEGIN SELECT RAISE(ABORT, 'depot write rejected'); END")
			}
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.saves.transfer = fixtureTransfer(d, false, tc.writeOK)
				h.owner, h.pending = tc.owner, true
				at := pos(111, 106, 7)
				coins := placeItem(t, g, at, goldCoin)
				coins.SetItemCount(25)
				other := g.Houses.Get(2, true)
				otherTile := newTile(pos(112, 107, 7), true, other)
				otherTile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
				replaceTile(g, otherTile)
				other.AddTile(otherTile)
				otherCoins := placeItem(t, g, otherTile.pos, goldCoin)
				otherCoins.SetItemCount(7)
				if !g.saveHouseItems() {
					t.Fatal("could not seed both houses")
				}
				otherCoins.SetItemCount(99)
				wantOK := tc.writeOK && !tc.noSave
				if got := h.SetOwnerEx(0, true); got != wantOK {
					t.Errorf("ownership change = %t, want %t", got, wantOK)
				}
				wantOwner, wantTile, wantDepot, wantClear := int64(tc.owner), int64(25), int64(0), int64(1)
				if wantOK {
					wantOwner, wantTile, wantDepot, wantClear = 0, 0, 25, 0
				} else if coins.tile != g.Map.TileAt(at) {
					t.Error("rollback did not return coins to the tile in memory")
				}
				for _, check := range []struct {
					query string
					want  int64
				}{
					{"SELECT owner AS n FROM houses WHERE id = 1", wantOwner},
					{"SELECT clear AS n FROM houses WHERE id = 1", wantClear},
					{"SELECT COALESCE(SUM(i.count), 0) AS n FROM tile_items i JOIN tiles t ON t.id = i.tile_id WHERE t.house_id = 1 AND i.itemtype = 2148", wantTile},
					{"SELECT COALESCE(SUM(count), 0) AS n FROM player_depotitems WHERE itemtype = 2148", wantDepot},
					{"SELECT COALESCE(SUM(i.count), 0) AS n FROM tile_items i JOIN tiles t ON t.id = i.tile_id WHERE t.house_id = 2 AND i.itemtype = 2148", 7},
				} {
					if got := dbtest.Count(t, d, check.query); got != check.want {
						t.Errorf("%s: got %d, want %d", check.query, got, check.want)
					}
				}
				if int64(h.owner) != wantOwner {
					t.Errorf("owner in memory = %d, want %d", h.owner, wantOwner)
				}
				if h.pending == wantOK {
					t.Error("pending transfer in memory must match the durable clear flag")
				}
			})
		})
	}
}

func TestHouseDepotKeepsOversizedStack(t *testing.T) {
	s, _, _, _, _ := newHouseScenario(t, "")
	s.must(func() {
		g := s.g
		coins := placeItem(t, g, pos(111, 106, 7), goldCoin)
		coins.SetItemCount(110)
		depot := s.pl("Alice").depot(2)
		stack := mustItem(t, g, goldCoin, 150)
		depot.internalAddThing(stack)
		move, ok := g.stageHouseMove(coins, depot)
		if !ok || stack.ItemCount() != 150 || move.moved == nil || move.moved.ItemCount() != 110 {
			t.Fatalf("staging changed the oversized stack or lost items: stack=%d, move=%+v", stack.ItemCount(), move)
		}
		g.undoTradeMove(move)
		if stack.ItemCount() != 150 || coins.tile == nil || coins.ItemCount() != 110 {
			t.Error("undo changed the existing stack or left coins off the house tile")
		}
	})
}

func TestCrashRecoveryLegacyRowClear(t *testing.T) { sweepCrashes(t, crashLegacyRowClear) }

func seedHouseTileWithNestedItems(t *testing.T, s *scenario) (a, bag, x, y *Item) {
	t.Helper()
	g, at := s.g, pos(111, 106, 7)
	a = placeItem(t, g, at, s.ids.plain)
	bag = placeItem(t, g, at, bagID)
	x, y = mustItem(t, g, s.ids.plain, 0), mustItem(t, g, s.ids.stack, 7)
	bag.internalAddThing(x)
	bag.internalAddThing(y)
	return
}

func serializableHouseTileSnapshot(tl *Tile) string {
	var parts []string
	for i := uint32(0); i < tl.ThingCount(); i++ {
		it, _ := tl.GetThing(i)
		if it == nil || !serializable(it) {
			continue
		}
		d := fmt.Sprintf("%d×%d", it.ID, it.ItemCount())
		if it.IsContainer() {
			var kids []string
			for _, c := range it.Contents() {
				kids = append(kids, fmt.Sprintf("%d×%d", c.ID, c.ItemCount()))
			}
			d += "[" + strings.Join(kids, ",") + "]"
		}
		parts = append(parts, d)
	}
	slices.Sort(parts)
	return strings.Join(parts, " ")
}

func clearSerializableHouseTileItems(g *Game, tl *Tile) {
	for _, it := range slices.Clone(tl.Items()) {
		if serializable(it) {
			g.internalRemoveItem(it, -1)
		}
	}
}

func TestLegacyRelationalHouseLoadRestoresStationaryItemAttributes(t *testing.T) {
	s, _, hs, h, door := newHouseScenario(t, "useHouseDataStorage = false\n")
	s.must(func() {
		g := s.g
		tmpl := mustItem(t, g, s.ids.door, 0)
		tmpl.attrs.SetInt("aid", 77)
		var w otb.PropWriteStream
		tmpl.SerializeAttr(&w)
		hs.oldTiles[pos(111, 105, 7)] = 5
		hs.tileItems[5] = []persist.TileItemRow{{TileID: 5, SID: 1, ItemType: int32(s.ids.door), Count: 1, Attrs: w.Bytes()}}
		if !g.LoadHouseItems() {
			t.Fatal("load")
		}
		if aid, _ := door.attrs.Int("aid"); aid != 77 || door.doorHouse() != h {
			t.Errorf("the stationary door receives attributes from the database (aid=%d)", aid)
		}
		hs.tiles[1] = []persist.TileRow{{ID: 9, HouseID: 1, Pos: pos(60000, 60000, 7)}, {ID: 10, HouseID: 1, Pos: pos(111, 106, 7)}}
		x := mustItem(t, g, s.ids.plain, 0)
		var w2 otb.PropWriteStream
		x.SerializeAttr(&w2)
		hs.tileItems[9] = []persist.TileItemRow{{TileID: 9, SID: 1, ItemType: int32(s.ids.plain), Count: 1, Attrs: w2.Bytes()}}
		hs.tileItems[10] = []persist.TileItemRow{{TileID: 10, SID: 1, ItemType: int32(s.ids.plain), Count: 1, Attrs: w2.Bytes()}}
		if !g.LoadHouseItems() {
			t.Fatal("load")
		}
		if serializableHouseTileSnapshot(g.Map.TileAt(pos(111, 106, 7))) != fmt.Sprintf("%d×1", s.ids.plain) {
			t.Errorf("the valid after invalid tile receives the item: %s", serializableHouseTileSnapshot(g.Map.TileAt(pos(111, 106, 7))))
		}
	})
}

func TestHouseMapSaveRetriesBeforeSavingTileItems(t *testing.T) {
	for _, tc := range []struct {
		name         string
		saves        []bool
		want         bool
		items        int
		wantAttempts int
	}{
		{name: "all attempts fail", saves: []bool{false, false, false}, wantAttempts: 3},
		{name: "second attempt succeeds", saves: []bool{false, true}, want: true, items: 1, wantAttempts: 2},
		{name: "first attempt succeeds", want: true, items: 1, wantAttempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, hs, _, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			s.must(func() {
				hs.saveHousesF = tc.saves
				if got := s.g.saveMap(); got != tc.want || hs.saveTilesN != tc.items {
					t.Errorf("saveMap=%v SaveTiles=%d, expected %v and %d", got, hs.saveTilesN, tc.want, tc.items)
				}
				if got := len(hs.saveHouses); got != tc.wantAttempts {
					t.Errorf("%d attempts, expected %d", got, tc.wantAttempts)
				}
			})
		})
	}
	s, _, hs, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g := s.g
		g.Houses.Get(2, true)
		h.owner = 1
		h.SetAccessList(GuestList, "Alice", g.houseLookup())
		h.SetAccessList(1, "Bob", g.houseLookup())
		g.saveHouses()
		recs := hs.saveHouses[0]
		if len(recs) != 2 || recs[0].ID != 1 || recs[1].ID != 2 || len(recs[0].Lists) != 2 ||
			recs[0].Lists[0].ListID != GuestList || recs[0].Lists[1].ListID != 1 || len(recs[1].Lists) != 0 {
			t.Errorf("SaveHouses: %+v", recs)
		}
	})
}

func TestBinaryHouseLoadRestoresTileItemsWhenHouseIsUnknown(t *testing.T) {
	s, _, hs, _, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	s.must(func() {
		g := s.g
		seedHouseTileWithNestedItems(t, s)
		tl := g.Map.TileAt(pos(111, 106, 7))
		before := serializableHouseTileSnapshot(tl)
		var w otb.PropWriteStream
		saveTile(&w, tl)
		hs.blobs, hs.blobsOK = []persist.HouseBlob{{HouseID: 99, Data: w.Bytes()}}, true
		clearSerializableHouseTileItems(g, tl)
		if !g.LoadHouseItems() || serializableHouseTileSnapshot(tl) != before {
			t.Errorf("house outside XML: %q, expected %q", serializableHouseTileSnapshot(tl), before)
		}
	})
}

func TestHouseTransferLockerIsFixedContainer(t *testing.T) {
	const lockerID, documentID = uint16(enums.ITEM_LOCKER), uint16(enums.ITEM_HOUSE_TRANSFER)
	for _, tc := range []struct {
		name        string
		xml         string
		wantCap     uint32
		wantOrdinal bool
	}{
		{name: "stock", wantCap: 30, wantOrdinal: true},
		{name: "door type without containerSize", wantCap: 8, xml: `<item id="2589"><attribute key="type" value="door"/></item>
			<item id="1968"><attribute key="type" value="depot"/></item>`},
		{name: "type=depot containerSize=5", wantCap: 5, wantOrdinal: true, xml: `<item id="2589"><attribute key="type" value="depot"/>
			<attribute key="containerSize" value="5"/></item>`},
		{name: "type=container containerSize=12", wantCap: 12, xml: `<item id="2589"><attribute key="type" value="container"/>
			<attribute key="containerSize" value="12"/></item>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true")
			catalog := s.g.Items
			if tc.xml != "" {
				xml := filepath.Join(t.TempDir(), "items.xml")
				if err := os.WriteFile(xml, []byte("<items>"+tc.xml+"</items>"), 0o600); err != nil {
					t.Fatal(err)
				}
				var err error
				catalog, _, err = items.Load(filepath.Join(refData, "items.otb"), xml, items.Options{
					SkipItemsVersion: true, RandomizationPath: filepath.Join(refData, "randomization.xml"),
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
			s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
			out := &houseOfferClient{recClient: s.login("Alice", 10)}
			s.login("Beto", 20)
			s.do(func() {
				g, seller, buyer := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
				seller.client = out
				g.Items = catalog
				h := g.Houses.Get(95, true)
				h.name = "Test House"
				h.setOwner(seller.guid)

				ordinary := mustItem(t, g, lockerID, 0)
				if ordinary.IsDepot() != tc.wantOrdinal || (ordinary.IsDepot() && ordinary.ContainerCapacity() != 30) {
					t.Errorf("2589 common: depot=%v capacity=%d, expected depot=%v and 30", ordinary.IsDepot(), ordinary.ContainerCapacity(), tc.wantOrdinal)
				}

				var locker *Item
				for attempt := 1; attempt <= 2; attempt++ {
					out.items = nil
					if g.TalkFunction("housesell", &seller.Creature, "alana grav", buyer.name) {
						t.Error("houseSell consumed the chat message")
					}
					doc := seller.trade.item
					if doc == nil || doc.ID != documentID || doc.kind != kindItem || doc.canTransform() || doc.SubType() != 1 {
						t.Errorf("offer %d: the 1968 document must follow a Common Item with subtype 1 and without transformation", attempt)
						return
					}
					got := seller.transferContainer
					if got == nil || got.ID != lockerID || got.kind != kindContainer || got.IsDepot() || !got.IsContainer() || got.ext == nil {
						t.Errorf("offer %d: the transfer locker must be Container with ID 2589: %+v", attempt, got)
						return
					}
					if locker != nil && got != locker {
						t.Errorf("offer %d: the player's locker must be reused", attempt)
					}
					locker = got
					if got.ContainerCapacity() != tc.wantCap {
						t.Errorf("%d offer: %d locker capacity, expected %d (items[2589].maxItems)", attempt, got.ContainerCapacity(), tc.wantCap)
					}
					if got.parentPlayer() != seller || !slices.Equal(got.Contents(), []*Item{doc}) || doc.parentContainer() != got {
						t.Errorf("offer %d: the document must be left alone in the seller's locker", attempt)
					}
					if !slices.Equal(out.items, []*Item{doc}) {
						t.Errorf("offer %d: the offer should send only the root document", attempt)
					}
					g.PlayerCloseTrade(buyer.id)
					if h.owner != seller.guid || seller.trade.phase != tradeNone || got.parentPlayer() != nil || len(got.Contents()) != 0 || !doc.IsRemoved() {
						t.Errorf("offer %d: cancel must clean the document and locker without transferring the house", attempt)
					}
				}
			})
		})
	}
}

func TestHouseSaveFiltersByTransformedItemType(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "")
	catalog := loadIsolatedTestCatalog(t)
	catalog.Get(1415).Type, catalog.Get(430).Type = items.TypeKey, items.TypeKey
	s.must(func() {
		g := s.g
		g.Items = catalog
		tile := g.Map.TileAt(pos(113, 106, 7))
		bag := placeItem(t, g, tile.pos, 1415)
		bag.internalAddThing(mustItem(t, g, goldCoin, 1))
		var w otb.PropWriteStream
		saveTile(&w, tile)
		r := otb.NewPropStream(w.Bytes())
		_, _ = r.Short()
		_, _ = r.Short()
		_, _ = r.Byte()
		count, _ := r.Long()
		id, _ := r.Short()
		if count != 1 || id != 1415 {
			t.Fatalf("binary control: count=%d, ID=%d", count, id)
		}
		if _, rows, ok := saveItems(1, h.id, tile); !ok || len(rows) != 2 || rows[0].ItemType != 1415 || rows[1].ItemType != goldCoin || rows[1].PID != rows[0].SID {
			t.Fatalf("relational control: %v", rows)
		}
		if got := g.TransformItem(bag, 430, -1); got != bag || bag.ID != 430 || !bag.IsContainer() || bag.Type().IsContainer() {
			t.Fatal("transformation did not preserve the instance and changed the group")
		}
		var after otb.PropWriteStream
		saveTile(&after, tile)
		if len(after.Bytes()) != 0 {
			t.Errorf("binary recorded the transformed property: %x", after.Bytes())
		}
		if _, rows, ok := saveItems(1, h.id, tile); ok || len(rows) != 0 {
			t.Errorf("relational recorded the transformed property: %v", rows)
		}
	})
}

func TestHouseLoadRescuesContentsOfMissingFixtures(t *testing.T) {
	for _, binary := range []bool{true, false} {
		t.Run(fmt.Sprintf("binary storage %t", binary), func(t *testing.T) {
			cfg := fmt.Sprintf("useHouseDataStorage = %t\n", binary)
			d, store := newSQLiteWorldFixtureStore(t)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 0, 'House')")
			at, controls := pos(111, 106, 7), pos(112, 106, 7)
			seed, _, _, _, _ := newHouseScenario(t, cfg)
			fixedID := find(t, seed.g, "fixed container", func(typ *items.ItemType) bool {
				return typ.IsContainer() && !typ.Moveable && !typ.ForceSerialize
			})
			const tapestry, uid = 1855, 41092
			seed.must(func() {
				g := seed.g
				g.SetPersistence(store)
				missing := placeItem(t, g, at, fixedID)
				missing.attrs.SetInt("uid", uid)
				nested := mustItem(t, g, fixedID, 0)
				stack := mustItem(t, g, goldCoin, 37)
				stack.attrs.SetString("description", "saved stack")
				bag := mustItem(t, g, bagID, 0)
				bag.internalAddThing(mustItem(t, g, goldCoin, 9))
				nested.internalAddThing(stack)
				missing.internalAddThing(bag)
				missing.internalAddThing(nested)
				present := placeItem(t, g, controls, fixedID)
				present.attrs.SetString("description", "saved fixture")
				present.internalAddThing(mustItem(t, g, goldCoin, 5))
				placeItem(t, g, controls, tapestry).attrs.SetString("description", "saved tapestry")
				if !g.saveHouseItems() {
					t.Error("could not seed house items")
				}
			})
			for boot := 1; boot <= 2; boot++ {
				fresh, _, _, _, _ := newHouseScenario(t, cfg)
				fresh.must(func() {
					g := fresh.g
					g.SetPersistence(store)
					scripts := &fakeScripts{}
					g.Scripts = scripts
					present := placeItem(t, g, controls, fixedID)
					if err := g.LoadHouseItemsAtBoot(); err != nil {
						t.Errorf("boot %d: %v", boot, err)
						return
					}
					got := g.Map.TileAt(at).DownItems()
					if len(got) != 2 || got[0].ID != goldCoin || got[0].ItemCount() != 37 ||
						got[0].specialDescription() != "saved stack" || got[1].ID != bagID ||
						len(got[1].Contents()) != 1 || got[1].Contents()[0].ID != goldCoin || got[1].Contents()[0].ItemCount() != 9 {
						t.Errorf("boot %d: unexpected rescued contents %s", boot, serializableHouseTileSnapshot(g.Map.TileAt(at)))
					}
					if len(scripts.added) != 0 {
						t.Error("an absent fixture published a unique ID")
					}
					if present.specialDescription() != "saved fixture" || len(present.Contents()) != 1 ||
						present.Contents()[0].ItemCount() != 5 {
						t.Error("the fixture present on the map lost its stored state")
					}
					wall := slices.IndexFunc(g.Map.TileAt(controls).Items(), func(it *Item) bool { return it.ID == tapestry })
					if wall < 0 || g.Map.TileAt(controls).Items()[wall].specialDescription() != "saved tapestry" {
						t.Error("the force-serialized item lost its stored state")
					}
					if boot == 1 && !g.saveHouseItems() {
						t.Error("could not save recovered house items")
					}
				})
			}
		})
	}
}

func TestHouseLoadRoutesRecoveredItemsToDepot(t *testing.T) {
	for _, mode := range []struct {
		name   string
		binary bool
		format persist.HouseItemsFormat
	}{
		{"binary", true, persist.HouseItemsBinary},
		{"relational", false, persist.HouseItemsRelational},
	} {
		for _, tc := range []struct {
			name      string
			pending   bool
			noOwner   bool
			foreign   bool
			looseItem bool
			tileBased bool
			wantDepot bool
		}{
			{name: "pending transfer", pending: true, wantDepot: true},
			{name: "insufficient tile capacity", wantDepot: true},
			{name: "insufficient capacity with one blob per tile", tileBased: true, wantDepot: true},
			{name: "tile belongs to another house", foreign: true, wantDepot: true},
			{name: "foreign tile with unrelated items", foreign: true, looseItem: true, wantDepot: true},
			{name: "no verified owner", noOwner: true},
		} {
			if tc.tileBased && !mode.binary {
				continue
			}
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				cfg := fmt.Sprintf("useHouseDataStorage = %t\nhouseTileLimit = 1\n", mode.binary)
				d, store := newSQLiteWorldFixtureStore(t)
				storeConfig := persist.Config{TileBasedHouseStorage: tc.tileBased}
				if tc.tileBased {
					execWorldFixtureSQL(t, d, "CREATE TABLE tile_store (house_id INTEGER, world_id INTEGER, data BLOB NOT NULL)")
					store = persist.New(d, storeConfig)
				}
				const owner, playerTown, houseTown = 3, 4, 2
				houseOwner := uint32(owner)
				if tc.noOwner {
					houseOwner = 0
				}
				execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, clear, name) VALUES (1, ?, ?, 'House')", houseOwner, tc.pending)
				execWorldFixtureSQL(t, d, "UPDATE players SET town_id = ? WHERE id = ?", playerTown, owner)
				writer := persist.NewWorldSaveWriter(d.(db.ContextSource), storeConfig)
				ctx := context.Background()
				at, nearby := pos(111, 106, 7), pos(112, 106, 7)
				seed, _, _, _, _ := newHouseScenario(t, cfg)
				seed.must(func() {
					g := seed.g
					g.SetPersistence(store)
					fixedID := find(t, g, "fixed container", func(typ *items.ItemType) bool {
						return typ.IsContainer() && !typ.Moveable && !typ.ForceSerialize
					})
					fixture := placeItem(t, g, at, fixedID)
					bag := mustItem(t, g, bagID, 0)
					coins := mustItem(t, g, goldCoin, 23)
					coins.attrs.SetString("description", "saved coins")
					bag.internalAddThing(coins)
					fixture.internalAddThing(bag)
					fixture.internalAddThing(mustItem(t, g, goldCoin, 17))
					if !tc.pending {
						placeItem(t, g, nearby, goldCoin).SetItemCount(7)
					}
					if tc.looseItem {
						placeItem(t, g, at, goldCoin).SetItemCount(31)
					}
					if !g.saveHouseItems() {
						t.Fatal("could not seed house items")
					}
				})
				before, err := writer.LoadHouseRentHouse(ctx, 0, 1, mode.format, nil)
				if err != nil {
					t.Fatal(err)
				}
				wantAfterRescue := before.Items
				if tc.tileBased {
					blobs := before.Items.HouseBlobs
					header := encodeHouseTile(at, 1, nil)
					wantAfterRescue.HouseBlobs = slices.DeleteFunc(slices.Clone(blobs), func(blob persist.HouseBlob) bool {
						return bytes.HasPrefix(blob.Data, header)
					})
					if len(blobs) < 2 || len(wantAfterRescue.HouseBlobs) != len(blobs)-1 {
						t.Fatalf("expected a separate origin blob among %d stored blobs", len(blobs))
					}
				}
				for boot := 1; boot <= 2; boot++ {
					fresh, _, _, h, _ := newHouseScenario(t, cfg)
					fresh.must(func() {
						g := fresh.g
						h.ApplyState(before.State)
						if boot == 2 && tc.pending {
							h.pending = false
						}
						if tc.foreign && boot == 1 {
							tile := g.Map.TileAt(at)
							tile.ext.house = g.Houses.Get(2, true)
						}
						g.SetPersistence(store)
						g.SetWorldSaveWriter(writer, nil)
						g.SetHouseRentStore(writer)
						if err := g.LoadHouseItemsAtBoot(); err != nil {
							t.Fatalf("boot %d: %v", boot, err)
						}
						if tc.tileBased && boot == 1 {
							rescued, err := writer.LoadHouseRentHouse(ctx, 0, 1, mode.format, nil)
							if err != nil {
								t.Fatal(err)
							}
							if !sameRentHouseItems(wantAfterRescue, rescued.Items) {
								t.Errorf("rescue should omit the origin blob and preserve the others, found %d blobs", len(rescued.Items.HouseBlobs))
							}
						}
						wantQuarantine := tc.noOwner || tc.looseItem && boot == 1
						if h.quarantined != wantQuarantine || h.pending || h.owner != houseOwner {
							t.Errorf("boot %d: quarantine=%v, pending=%v, owner=%d", boot, h.quarantined, h.pending, h.owner)
						}
						origin := g.Map.TileAt(at).DownItems()
						if tc.looseItem && boot == 2 {
							if len(origin) != 1 || origin[0].ID != goldCoin || origin[0].ItemCount() != 31 {
								t.Error("boot after repairing the tile did not restore the unrelated item")
							}
						} else if len(origin) != 0 {
							t.Errorf("boot %d: origin has %d loose items", boot, len(origin))
						}
						got := g.Map.TileAt(nearby).DownItems()
						if tc.pending || wantQuarantine {
							if len(got) != 0 {
								t.Errorf("boot %d: staged items were published", boot)
							}
						} else if len(got) != 1 || got[0].ItemCount() != 7 {
							t.Errorf("boot %d: unrelated house item changed", boot)
						}
						if err := g.saveWorldNow(false); err != nil {
							t.Errorf("boot %d: save: %v", boot, err)
						}
					})
					after, err := writer.LoadHouseRentHouse(ctx, 0, 1, mode.format, nil)
					if err != nil {
						t.Fatal(err)
					}
					if tc.noOwner && !sameRentHouseItems(before.Items, after.Items) {
						t.Errorf("boot %d: save overwrote quarantined origin", boot)
					}
					wantSlot := int32(houseTown)
					if mode.binary && tc.pending {
						wantSlot = playerTown
					}
					for _, slot := range []int32{houseTown, playerTown} {
						depot, err := writer.LoadHouseRentDepot(ctx, owner, slot)
						if err != nil {
							t.Fatal(err)
						}
						if !tc.wantDepot || slot != wantSlot {
							if len(depot) != 0 {
								t.Errorf("boot %d: unexpected depot at slot %d", boot, slot)
							}
							continue
						}
						if len(depot) != 1 || len(depot[0].Items) != 3 {
							t.Errorf("boot %d: depot roots: %+v", boot, depot)
							continue
						}
						roots := depot[0].Items
						stack, bag := roots[0], roots[1]
						if mode.binary && tc.pending {
							stack, bag = bag, stack
						}
						if stack.ID != goldCoin || stack.Count != 17 || bag.ID != bagID ||
							len(bag.Items) != 1 || bag.Items[0].ID != goldCoin || bag.Items[0].Count != 23 ||
							!strings.Contains(string(bag.Items[0].Attrs), "saved coins") ||
							roots[2].ID != uint16(enums.ITEM_DEPOT) || len(roots[2].Items) != 0 {
							t.Errorf("boot %d: unexpected depot items: %+v", boot, roots)
						}
					}
				}
			})
		}
	}
}

func TestHouseLoadRejectsMalformedDataBeforePublishing(t *testing.T) {
	const unknownItemID = math.MaxUint16
	for _, tc := range []struct {
		name       string
		binaryItem []byte
		rows       []persist.TileItemRow
		wantError  string
	}{
		{name: "truncated binary item", binaryItem: []byte{0x01}},
		{name: "unknown binary item ID", binaryItem: []byte{0xff, 0xff, byte(ATTR_END)}, wantError: "invalid binary item 65535"},
		{name: "unknown relational item ID", rows: []persist.TileItemRow{{SID: 1, ItemType: unknownItemID}}, wantError: "unknown item 65535"},
		{name: "duplicate row ID", rows: []persist.TileItemRow{{SID: 1, ItemType: bagID}, {SID: 1, ItemType: goldCoin}}},
		{name: "absent parent", rows: []persist.TileItemRow{{SID: 2, PID: 1, ItemType: goldCoin}}},
		{name: "forward parent", rows: []persist.TileItemRow{{SID: 1, PID: 2, ItemType: goldCoin}, {SID: 2, ItemType: bagID}}},
		{name: "parent is not a container", rows: []persist.TileItemRow{{SID: 1, ItemType: goldCoin}, {SID: 2, PID: 1, ItemType: goldCoin}}},
		{name: "truncated attributes", rows: []persist.TileItemRow{{SID: 1, ItemType: bagID, Attrs: []byte{0x04, 0x01}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := tc.binaryItem != nil
			s, _, store, h, _ := newHouseScenario(t, fmt.Sprintf("useHouseDataStorage = %t\n", binary))
			s.must(func() {
				g := s.g
				valid, damaged := pos(111, 106, 7), pos(112, 106, 7)
				item := mustItem(t, g, goldCoin, 5)
				item.attrs.SetInt("uid", 41092)
				if binary {
					var stream otb.PropWriteStream
					saveItem(&stream, item)
					data := encodeHouseTile(valid, 1, stream.Bytes())
					data = append(data, encodeHouseTile(damaged, 1, tc.binaryItem)...)
					store.blobs, store.blobsOK = []persist.HouseBlob{{HouseID: h.id, Data: data}}, true
				} else {
					store.tiles[h.id] = []persist.TileRow{{ID: 1, Pos: valid}, {ID: 2, Pos: damaged}}
					store.tileItems[1] = []persist.TileItemRow{serializeTileItem(item, 1, 1, 0)}
					rows := slices.Clone(tc.rows)
					for i := range rows {
						rows[i].TileID = 2
					}
					store.tileItems[2] = rows
				}
				scripts := &fakeScripts{}
				g.Scripts = scripts
				err := g.LoadHouseItemsAtBoot()
				if err == nil || !strings.Contains(err.Error(), damaged.String()) || !h.quarantined {
					t.Errorf("invalid tile: error=%v quarantine=%v", err, h.quarantined)
				} else if tc.wantError != "" && !strings.Contains(err.Error(), tc.wantError) {
					t.Errorf("invalid tile: error=%v, expected %q", err, tc.wantError)
				}
				if len(g.Map.TileAt(valid).DownItems()) != 0 || len(scripts.added) != 0 {
					t.Error("boot published items from the valid prefix")
				}
			})
		})
	}
}

func TestBinaryHouseStorage(t *testing.T) {
	s, _, _, house, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	d, store := newSQLiteWorldFixtureStore(t)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 0, 'First'), (2, 0, 'Second')")
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		first := g.Map.TileAt(pos(111, 106, 7))
		other := g.Houses.Get(2, true)
		second := newTile(pos(112, 107, 7), true, other)
		second.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		replaceTile(g, second)
		other.AddTile(second)

		coins := placeItem(t, g, first.pos, goldCoin)
		coins.SetItemCount(10)
		otherCoins := placeItem(t, g, second.pos, goldCoin)
		otherCoins.SetItemCount(21)
		if !g.saveHouseItems() {
			t.Error("initial binary house save failed")
			return
		}
		coins.SetItemCount(17)
		otherCoins.SetItemCount(99)
		if !seedHouseTiles(g, house) {
			t.Error("binary save for the first house failed")
			return
		}
		clearSerializableHouseTileItems(g, first)
		clearSerializableHouseTileItems(g, second)
		if !g.LoadHouseItems() {
			t.Error("binary house load failed")
			return
		}
		for _, check := range []struct {
			tile *Tile
			want uint16
		}{{first, 17}, {second, 21}} {
			got := check.tile.DownItems()
			if len(got) != 1 || got[0].ID != goldCoin || got[0].ItemCount() != check.want {
				t.Errorf("tile %v: %s, want %d gold coins", check.tile.pos, serializableHouseTileSnapshot(check.tile), check.want)
			}
		}
	})
}

func TestHouseTransferDurabilitySQLite(t *testing.T) {
	for _, tc := range []struct {
		name      string
		owner     uint32
		failTiles bool
		failDepot bool
		noSave    bool
		depot     uint16
	}{
		{name: "offline seller", owner: 3},
		{name: "online seller with a partial stack", owner: 1, depot: 90},
		{name: "tile write rejected", owner: 1, depot: 90, failTiles: true},
		{name: "depot write rejected", owner: 3, failDepot: true},
		{name: "seller saving disabled", owner: 1, noSave: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			d, store := newSQLiteWorldFixtureStore(t)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, ?, 'House')", tc.owner)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (2, 0, 'Other house')")
			if tc.noSave {
				execWorldFixtureSQL(t, d, "UPDATE players SET save = 0 WHERE id = ?", tc.owner)
			}
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.saves.transfer = fixtureTransfer(d, false, false)
				h.owner = tc.owner
				if tc.depot > 0 {
					seller := s.pl("Alice")
					seller.depot(2).internalAddThing(mustItem(t, g, goldCoin, tc.depot))
					rec := seller.toRecord()
					if !store.SavePlayer(&rec, false, false) {
						t.Fatal("could not seed the seller's depot")
					}
				}
				other := g.Houses.Get(2, true)
				otherTile := newTile(pos(112, 107, 7), true, other)
				otherTile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
				replaceTile(g, otherTile)
				other.AddTile(otherTile)
				at := pos(111, 106, 7)
				coins := placeItem(t, g, at, goldCoin)
				coins.SetItemCount(25)
				if !g.saveHouseItems() {
					t.Fatal("could not seed house items")
				}
				placeItem(t, g, otherTile.pos, bagID)
				if tc.failTiles {
					execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_tiles BEFORE DELETE ON tile_items BEGIN SELECT RAISE(ABORT, 'tile write rejected'); END")
				}
				if tc.failDepot {
					execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_depot BEFORE INSERT ON player_depotitems BEGIN SELECT RAISE(ABORT, 'depot write rejected'); END")
				}
				wantOK := !tc.failTiles && !tc.failDepot && !tc.noSave
				if got := h.SetOwnerEx(0, true); got != wantOK {
					t.Errorf("SetOwnerEx = %t, want %t", got, wantOK)
				}
				wantOwner, wantTile, wantDepot := tc.owner, int64(25), int64(tc.depot)
				if wantOK {
					wantOwner, wantTile, wantDepot = 0, 0, wantDepot+25
				}
				gotTiles := dbtest.Count(t, d, "SELECT COALESCE(SUM(count), 0) AS n FROM tile_items WHERE itemtype = 2148")
				gotDepot := dbtest.Count(t, d, "SELECT COALESCE(SUM(count), 0) AS n FROM player_depotitems WHERE itemtype = 2148")
				gotOwner := dbtest.Count(t, d, "SELECT owner AS n FROM houses WHERE id = 1")
				if gotTiles != wantTile || gotDepot != wantDepot || gotOwner != int64(wantOwner) || h.owner != wantOwner {
					t.Errorf("stored tile = %d, depot = %d, owner = %d (in memory: %d), want %d, %d, %d", gotTiles, gotDepot, gotOwner, h.owner, wantTile, wantDepot, wantOwner)
				}
				if count := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM tiles WHERE house_id = 2"); count != 0 {
					t.Errorf("transfer persisted %d pending tiles from the second house, want 0", count)
				}
				if !wantOK && (coins.tile != g.Map.TileAt(at) || g.getMoney(cyl{c: s.pl("Alice").depot(2)}) != uint64(tc.depot)) {
					t.Error("failed transfer did not restore coins to the house in memory")
				}
			})
		})
	}
}

func TestHouseTileBlobParsing(t *testing.T) {
	const (
		end   = byte(ATTR_END)
		uid   = 19
		count = byte(ATTR_CONTAINER_ITEMS)
	)
	at, next := pos(10, 11, 7), pos(11, 11, 7)
	header := func(p position.Position, n uint32) *blob {
		return (&blob{}).u16(p.X).u16(p.Y).u8(uint8(p.Z)).u32(n)
	}
	plain := func(w *blob, aid uint16) []byte {
		return w.u16(parserFixtureItemID).u8(byte(ATTR_ACTION_ID)).u16(aid).u8(end).bytes()
	}
	nested := header(at, 1).u16(parserFixtureContainerID).u8(count).u32(1).
		u16(parserFixtureItemID).u8(byte(ATTR_UNIQUE_ID)).u16(uid).u8(end, end).bytes()
	load := func(t *testing.T, data []byte, failed bool) (*Tile, *Tile, []*Item) {
		t.Helper()
		g := newItemParserTestGame(t)
		hooks := &fakeScripts{}
		g.Scripts = hooks
		first, second := newTile(at, false, nil), newTile(next, false, nil)
		g.SetTile(at.X, at.Y, at.Z, first)
		g.SetTile(next.X, next.Y, next.Z, second)
		l := houseItemLoad{g: g}
		l.loadBlob(persist.HouseBlob{HouseID: 1, Data: data})
		if (l.failed != nil) != failed {
			t.Fatalf("house tile load error = %v, want failure = %t", l.failed, failed)
		}
		return first, second, hooks.added
	}
	t.Run("all_nested_prefixes", func(t *testing.T) {
		for size := range len(nested) {
			t.Run(fmt.Sprint(size), func(t *testing.T) {
				first, second, published := load(t, nested[:size], size != 0)
				if first.ThingCount() != 0 || second.ThingCount() != 0 || len(published) != 0 {
					t.Fatal("incomplete item modified the map or published a child UID")
				}
			})
		}
	})
	t.Run("complete_nested_item", func(t *testing.T) {
		first, second, published := load(t, nested, false)
		got := first.Items()
		if len(got) != 1 || got[0].ID != parserFixtureContainerID || second.ThingCount() != 0 {
			t.Fatalf("tile items = %v and %v", got, second.Items())
		}
		children := got[0].Contents()
		if len(children) != 1 || children[0].ID != parserFixtureItemID || children[0].UniqueID() != uid ||
			children[0].parentContainer() != got[0] || !slices.Equal(published, children) {
			t.Fatalf("container children = %v, published items = %v", children, published)
		}
	})
	for _, tc := range []struct {
		name   string
		data   []byte
		first  []int32
		second []int32
		failed bool
	}{
		{"zero_item_count", append(header(at, 0).bytes(), plain(header(next, 1), 22)...), nil, []int32{22}, false},
		{"overlapping_tile_records", slices.Concat(plain(header(at, 1), 11), plain(header(at, 1), 12), plain(header(next, 1), 22)), []int32{12, 11}, []int32{22}, false},
		{"count_exceeds_input", plain(header(at, math.MaxUint32), 11), []int32{11}, nil, true},
		{"coordinate_outside_map", slices.Concat(plain(header(at, 1), 11), header(pos(at.X, at.Y, MapMaxLayers), 0).bytes(), plain(header(next, 1), 22)), []int32{11}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second, published := load(t, tc.data, tc.failed)
			for _, tile := range []struct {
				got  *Tile
				want []int32
			}{{first, tc.first}, {second, tc.second}} {
				var aids []int32
				for _, item := range tile.got.Items() {
					aids = append(aids, item.ActionID())
				}
				if !slices.Equal(aids, tile.want) || tile.got.ThingCount() != uint32(len(tile.want)) {
					t.Errorf("tile %v action IDs = %v, want %v", tile.got.pos, aids, tile.want)
				}
			}
			if len(published) != 0 {
				t.Errorf("unexpected unique items: %v", published)
			}
		})
	}
}

func checkPersistedHouseRollback(d db.Source, s testStore, h *House, owner uint32, tile, depot int64) error {
	rows, ok := s.LoadHouseState(0)
	if !ok || len(rows) != 1 {
		return fmt.Errorf("could not reload house ownership: %v", rows)
	}
	r, err := d.StoreQuery("SELECT (SELECT COALESCE(SUM(count),0) FROM tile_items WHERE itemtype = 2148) AS tile, (SELECT COALESCE(SUM(count),0) FROM player_depotitems WHERE player_id = 3 AND itemtype = 2148) AS depot")
	if err != nil || r == nil {
		return fmt.Errorf("could not count housed and deposited gold: %v", err)
	}
	defer r.Close()
	if rows[0].Owner != owner || h.owner != owner || r.Int("tile") != tile || r.Int("depot") != depot {
		return fmt.Errorf("house owner live=%d SQLite=%d; gold tile=%d depot=%d; want owner=%d tile=%d depot=%d",
			h.owner, rows[0].Owner, r.Int("tile"), r.Int("depot"), owner, tile, depot)
	}
	return nil
}

func TestStoreFailureSaveHousesPartialRollback(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "")
	d, store := newPersistenceFaultFixture(t, s)
	loadLists := store.testStore.(interface {
		LoadAllHouseLists(uint32) (map[uint32][]persist.HouseAccessList, bool)
	}).LoadAllHouseLists
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 1, 'First'), (2, 2, 'Second')")
	checkPersistenceFaultCycles(t, s, 1, "house batch rollback", func() error {
		g := s.g
		other := g.Houses.Get(2, true)
		h.owner, other.owner = 1, 2
		h.guestList.raw, other.guestList.raw = "Bob", "Alice"
		if !g.saveHouses() {
			return errors.New("could not seed both house records")
		}
		oldState, stateOK := store.LoadHouseState(0)
		oldLists, listsOK := loadLists(0)
		if !stateOK || !listsOK || len(oldState) != 2 || len(oldLists) != 2 {
			return errors.New("could not reload both house records and access lists")
		}
		h.owner, other.owner = 2, 1
		h.guestList.raw, other.guestList.raw = "Alice", "Bob"
		store.fault = persistenceWriteFault{at: "houses", write: "INSERT INTO `house_lists`", skipExec: 1, left: 1}
		if g.saveHouses() || store.fault.hit != 1 {
			return errors.New("house batch did not reject the second access-list write")
		}
		state, stateOK := store.LoadHouseState(0)
		lists, listsOK := loadLists(0)
		if !stateOK || !listsOK || !slices.Equal(state, oldState) || !reflect.DeepEqual(lists, oldLists) {
			return errors.New("partial house save changed persisted ownership or access lists")
		}
		return nil
	})
}

func TestStoreFailureSaveTilesPartialRollback(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store := newPersistenceFaultFixture(t, s)
	loadItems := store.testStore.(interface {
		LoadHouseTileItems(uint32, uint32) ([]persist.TileRow, map[uint32][]persist.TileItemRow, bool)
	}).LoadHouseTileItems
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 3, 'House')")
	checkPersistenceFaultCycles(t, s, 1, "tile batch rollback", func() error {
		g := s.g
		coins := mustItem(t, g, goldCoin, 17)
		bag := placeItem(t, g, pos(111, 106, 7), bagID)
		nestTestContainers(t, g, bag, 2).internalAddThing(coins)
		otherCoins := placeItem(t, g, pos(112, 106, 7), goldCoin)
		otherCoins.SetItemCount(43)
		if !g.saveHouseItems() {
			return errors.New("could not seed the tile snapshot")
		}
		oldTiles, oldItems, ok := loadItems(0, h.id)
		if !ok || len(oldTiles) < 2 || len(oldItems) < 2 {
			return errors.New("could not reload both tile item trees")
		}
		coins.SetItemCount(43)
		otherCoins.SetItemCount(17)
		store.fault = persistenceWriteFault{at: "tiles", write: "INSERT INTO `tiles`", skipExec: len(oldTiles) - 1, left: 1}
		if g.saveHouseItems() || store.fault.hit != 1 {
			return errors.New("tile batch did not reject the last tile write")
		}
		tiles, items, ok := loadItems(0, h.id)
		if !ok || !slices.Equal(tiles, oldTiles) || !reflect.DeepEqual(items, oldItems) {
			return errors.New("partial tile save changed persisted tiles or nested items")
		}
		return nil
	})
}

func TestHouseTransferConservesDepotContents(t *testing.T) {
	s, _, _, house, _ := newHouseScenario(t, "")
	const depth = 12
	var want map[uint16]uint32
	s.must(func() {
		g, seller, buyer := s.g, s.pl("Bob"), s.pl("Alice")
		if !house.SetOwnerEx(seller.guid, false) {
			t.Error("could not assign house to seller")
			return
		}
		furnitureID := find(t, g, "fixed house container", func(it *items.ItemType) bool {
			return it.IsContainer() && !it.Pickupable && !it.IsDepot() && !it.IsDoor() &&
				!it.IsMailbox() && !it.IsTrashHolder() && !it.IsBed() && !it.IsMagicField() && !it.IsTeleport()
		})
		at := pos(111, 106, 7)
		furniture := placeItem(t, g, at, furnitureID)
		bag := mustItem(t, g, bagID, 1)
		furniture.internalAddThing(bag)
		nested := nestTestContainers(t, g, bag, depth)
		coins := mustItem(t, g, goldCoin, 53)
		nested.internalAddThing(coins)
		assertContainerItemCounts(t, "in the house", furniture, map[uint16]uint32{bagID: depth + 1, goldCoin: 53})

		locker := seller.depot(house.townID)
		chest := locker.Contents()[0]
		existing := mustItem(t, g, platinumCoin, 3)
		chest.internalAddThing(existing)
		want = map[uint16]uint32{chest.ID: 1, bagID: depth + 1, goldCoin: 53, platinumCoin: 3}
		for _, stage := range []string{"transfer", "repeat transfer"} {
			if !house.SetOwnerEx(buyer.guid, true) || house.owner != buyer.guid {
				t.Errorf("%s: house ownership did not transfer", stage)
				return
			}
			if furniture.tile != g.Map.TileAt(at) || len(furniture.Contents()) != 0 || bag.parentContainer() != locker ||
				coins.parentContainer() != nested || existing.parentContainer() != chest {
				t.Errorf("%s: furniture, depot stock or transferred items lost their parent", stage)
			}
			assertContainerItemCounts(t, stage+" seller depot", locker, want)
		}
		if len(buyer.depots) != 0 || len(seller.depots) != 1 {
			t.Error("transfer created a depot for the wrong player or town")
		}
		g.PlayerLogout(seller.id)
		if !seller.IsRemoved() {
			t.Error("seller did not log out")
		}
	})
	if t.Failed() {
		return
	}
	if c := s.login("Bob", 20); c.accepted == 0 {
		t.Fatal("seller could not reload the saved depot")
	}
	s.must(func() {
		seller := s.pl("Bob")
		if len(seller.depots) != 1 {
			t.Errorf("reloaded %d depots, want one", len(seller.depots))
		}
		assertContainerItemCounts(t, "reloaded seller depot", seller.depots[house.townID].locker, want)
	})
}
