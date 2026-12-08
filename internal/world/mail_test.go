// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"context"
	"reflect"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

type mailSaveProbe struct {
	testStore
	writer   worldTransferWriter
	attempts int
	reject   bool
}

func (s *mailSaveProbe) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	s.attempts++
	if s.reject {
		return transferResult(batch.ID, false)
	}
	return s.writer.Transfer(ctx, batch)
}

func TestOfflineMailPublicTile(t *testing.T) {
	for _, tc := range []struct {
		name      string
		disabled  bool
		reject    bool
		wantSaves int
	}{
		{name: "disabled", disabled: true},
		{name: "failed save", reject: true, wantSaves: 1},
		{name: "committed", wantSaves: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			db, store := newSQLiteWorldFixtureStore(t)
			if tc.disabled {
				execWorldFixtureSQL(t, db, "UPDATE players SET save = 0 WHERE id = 3")
			}
			probe := &mailSaveProbe{testStore: store, writer: fixtureTransfer(db, false, false), reject: tc.reject}
			s.must(func() {
				g, sender := s.g, s.pl("Alice")
				g.SetPersistence(probe)
				tile := g.Map.TileAt(pos(111, 105, 7))
				parcel := mailItem(t, g, uint16(enums.ITEM_PARCEL), "")
				label := mailItem(t, g, uint16(enums.ITEM_LABEL), "Carol")
				parcel.internalAddThing(label)
				tile.InternalAddItem(parcel)
				var receives, sends int
				g.Scripts = &mailHooks{
					recScripts: s.scripts,
					receive: func(*Player, *Player, *Item, bool) bool {
						receives++
						rec := loadWorldFixturePlayer(t, store, "Carol")
						if len(rec.Depots) != 1 || len(rec.Depots[0].Items) < 1 ||
							rec.Depots[0].Items[0].ID != uint16(enums.ITEM_PARCEL_STAMPED) {
							t.Error("receive hook ran before the delivery committed")
						}
						return true
					},
					send: func(*Player, *Player, *Item, bool) bool {
						sends++
						return true
					},
				}
				wantSent := !tc.disabled && !tc.reject
				if sent := g.PlayerMail(&sender.Creature, "Carol", 2, parcel); sent != wantSent {
					t.Errorf("sent = %t, want %t", sent, wantSent)
				}
				if probe.attempts != tc.wantSaves {
					t.Errorf("save attempts = %d, want %d", probe.attempts, tc.wantSaves)
				}
				if wantSent {
					if receives != 1 || sends != 1 || parcel.Tile() == tile {
						t.Errorf("committed delivery: receive = %d, send = %d, on source = %t", receives, sends, parcel.Tile() == tile)
					}
				} else if receives != 0 || sends != 0 || parcel.Tile() != tile ||
					parcel.ID != uint16(enums.ITEM_PARCEL) || label.parentContainer() != parcel {
					t.Errorf("failed delivery: receive = %d, send = %d, parcel and contents restored = %t",
						receives, sends, parcel.Tile() == tile && label.parentContainer() == parcel)
				}
			})
		})
	}
}

func TestOfflineMailRestoresPublicStack(t *testing.T) {
	s, _ := moveScenario(t)
	_, store := newSQLiteWorldFixtureStore(t)
	s.must(func() {
		g := s.g
		g.SetPersistence(&mailSaveProbe{testStore: store, reject: true})
		tile := g.Map.TileAt(pos(111, 105, 7))
		coins := mustItem(t, g, goldCoin, 37)
		tile.InternalAddItem(coins)
		if g.PlayerMail(nil, "Carol", 2, coins) {
			t.Fatal("delivery succeeded despite a failed save")
		}
		if coins.Tile() != tile || coins.ItemCount() != 37 {
			t.Fatalf("the original stack was not restored: count = %d", coins.ItemCount())
		}
	})
}

func TestParcelConservesContentsAfterRejectedSave(t *testing.T) {
	s, store, _ := newItemConservationScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		parcel := equip(t, g, p, SLOT_LEFT, uint16(enums.ITEM_PARCEL), 1)
		parcel.internalAddThing(mustItem(t, g, 2148, 17))
		if !p.Save(false) {
			t.Fatal("could not save the initial parcel")
		}
		want := snapshotWorldItemLedger(t, g, "before mail failure")
		store.failGUID, store.rejectPlayer = 3, 1
		if ok := g.PlayerMail(&p.Creature, "Carol", 1, parcel); ok || store.playerFailures != 1 {
			t.Fatalf("mail result %t with %d rejected writes", ok, store.playerFailures)
		}
		got := snapshotWorldItemLedger(t, g, "after mail failure")
		offline := store.get(3)
		got.addRecord(g, offline.Depots)
		if !got.equal(want) {
			t.Fatalf("parcel quantities and gold = %v / %d; want %v / %d", got.units, got.gold, want.units, want.gold)
		}
	})
}

func TestOfflineMailWritesOnlyOriginHouse(t *testing.T) {
	for _, tc := range []struct {
		name             string
		houseDataStorage bool
		tileBased        bool
	}{
		{name: "relational"},
		{name: "binary", houseDataStorage: true},
		{name: "tile store", houseDataStorage: true, tileBased: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, _, _ := newHouseScenario(t, "useHouseDataStorage = "+strconv.FormatBool(tc.houseDataStorage)+"\n")
			d, store := newSQLiteWorldFixtureStore(t)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 0, 'Source'), (2, 0, 'Other')")
			if tc.tileBased {
				execWorldFixtureSQL(t, d, "CREATE TABLE tile_store (house_id INTEGER, world_id INTEGER, data BLOB NOT NULL)")
				store = persist.New(d, persist.Config{TileBasedHouseStorage: true})
			}
			sourceAt, otherAt := pos(111, 106, 7), pos(112, 107, 7)
			var otherRows []persist.TileItemRow
			var otherBlob []byte
			var sourceBlobs [][]byte
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.saves.transfer = fixtureTransfer(d, tc.tileBased, false)
				other := g.Houses.Get(2, true)
				tile := newTile(otherAt, true, other)
				tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
				replaceTile(g, tile)
				other.AddTile(tile)
				placeItem(t, g, otherAt, bagID)
				letter := placeItem(t, g, sourceAt, uint16(enums.ITEM_LETTER))
				if !g.saveHouseItems() {
					t.Fatal("initial house save failed")
				}
				if !tc.houseDataStorage {
					id, ok := store.TileIDAt(0, otherAt)
					if !ok {
						t.Fatal("other house tile was not saved")
					}
					otherRows, _ = store.LoadTileItems(0, id)
					if len(otherRows) != 1 {
						t.Fatal("other house state was not seeded")
					}
				} else {
					blobs, _ := store.LoadHouseData(0)
					for _, b := range blobs {
						if b.HouseID == 2 {
							otherBlob = b.Data
						}
						if b.HouseID == 1 {
							sourceBlobs = append(sourceBlobs, b.Data)
						}
					}
					if len(otherBlob) == 0 || len(sourceBlobs) == 0 {
						t.Fatal("house blobs were not seeded")
					}
				}
				placeItem(t, g, otherAt, bagID)
				if !g.PlayerMail(nil, "Carol", 2, letter) {
					t.Fatal("house mail delivery failed")
				}
			})
			rec := loadWorldFixturePlayer(t, store, "Carol")
			if len(rec.Depots) != 1 || len(rec.Depots[0].Items) != 2 ||
				rec.Depots[0].Items[0].ID != uint16(enums.ITEM_LETTER_STAMPED) {
				t.Fatal("recipient depot did not persist the delivery")
			}
			if !tc.houseDataStorage {
				if _, ok := store.TileIDAt(0, sourceAt); ok {
					t.Error("cleared source tile remained in storage")
				}
				id, ok := store.TileIDAt(0, otherAt)
				rows, _ := store.LoadTileItems(0, id)
				if !ok || !reflect.DeepEqual(rows, otherRows) {
					t.Error("mail delivery changed the other house")
				}
				return
			}
			blobs, _ := store.LoadHouseData(0)
			var otherUnchanged bool
			var savedSource [][]byte
			for _, b := range blobs {
				if b.HouseID == 2 && bytes.Equal(b.Data, otherBlob) {
					otherUnchanged = true
				}
				if b.HouseID == 1 {
					savedSource = append(savedSource, b.Data)
				}
			}
			if !otherUnchanged || reflect.DeepEqual(savedSource, sourceBlobs) {
				t.Error("mail delivery did not selectively change the source house")
			}
		})
	}
}

func TestOfflineMailConfirmsCommittedDepot(t *testing.T) {
	s, _ := moveScenario(t)
	d, store := newSQLiteWorldFixtureStore(t)
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.saves.transfer = fixtureTransfer(d, false, true)
		parcel := mailItem(t, g, uint16(enums.ITEM_PARCEL), "")
		parcel.internalAddThing(mailItem(t, g, uint16(enums.ITEM_LABEL), "for Carol"))
		if !g.PlayerMail(nil, "Carol", 2, parcel) {
			t.Fatal("mail should succeed when the marker confirms the save")
		}
	})
	rec := loadWorldFixturePlayer(t, store, "Carol")
	if len(rec.Depots) != 1 || len(rec.Depots[0].Items) != 2 ||
		rec.Depots[0].Items[0].ID != uint16(enums.ITEM_PARCEL_STAMPED) {
		t.Fatal("the committed depot could not be read back")
	}
}

func TestOfflineMailKeepsLoadedUIDsPrivate(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		item := mustItem(t, g, bagID, 1)
		item.setUniqueID(1337, false)
		rec := s.record(77, pos(113, 105, 7))
		rec.Inventory = []persist.ItemRecord{itemToRecord(int32(SLOT_BACKPACK), item)}
		s.store.add("Carol", rec)
		hooks := &adminMailHooks{mailHooks: mailHooks{recScripts: s.scripts}}
		hooks.receive = func(to, _ *Player, _ *Item, _ bool) bool {
			bag := to.inventory[SLOT_BACKPACK]
			if bag == nil || bag.UniqueID() != 1337 {
				t.Error("mail receiver did not load the saved inventory item")
			}
			return true
		}
		g.Scripts = hooks
		if !g.PlayerMail(nil, "Carol", 2, mailItem(t, g, uint16(enums.ITEM_LETTER), "")) {
			t.Fatal("mail delivery failed")
		}
		if len(hooks.unique) != 0 {
			t.Error("offline inventory published a UID to the live game")
		}
		saved := s.store.get(77)
		if len(saved.Inventory) != 1 || !bytes.Equal(saved.Inventory[0].Attrs, rec.Inventory[0].Attrs) {
			t.Error("mail delivery changed the saved UID")
		}
	})
}

func TestOfflineMailDeliverySave(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		rec := s.record(77, pos(110, 105, 7))
		rec.TownID = 1
		s.store.add("Bia", rec)
		s.store.failSaves = 1
		if g.PlayerMail(nil, "Bia", 0, mailItem(t, g, uint16(enums.ITEM_LETTER), "primeira carta")) {
			t.Error("the refused save of the recipient returned success")
		}
		if got := s.store.get(77); len(got.Depots) != 0 || s.store.saves != 0 {
			t.Fatalf("the refused save changed the depot: %+v", got.Depots)
		}
		if !g.PlayerMail(nil, "Bia", 0, mailItem(t, g, uint16(enums.ITEM_LETTER), "segunda carta")) || s.store.saves != 1 {
			t.Fatal("a successful new shipment with save must complete")
		}
	})
}
