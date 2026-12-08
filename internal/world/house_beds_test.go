// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// The bed image and the offline sleeper are stored together.
func TestBedWakeIsOneImage(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	rec := s.record(3, pos(110, 106, 7))
	rec.Saving = true
	s.store.add("Carol", rec)
	s.must(func() {
		g := s.g
		bed := placeItem(t, g, pos(112, 106, 7), 1756)
		carol, _ := g.playerByNameEx("Carol")
		g.setSleeper(bed, carol)
		g.bedSleepers[carol.guid] = bed
		g.releaseVirtual(carol)
		store.decide = func(persist.TransferBatch) persist.WorldSaveOutcome { return persist.WorldSaveRolledBack }
		if wakeUpBedsForTest(h) {
			t.Fatal("a rolled back wake-up reported success")
		}
		if bed.Sleeper() != carol.guid || g.bedSleepers[carol.guid] != bed {
			t.Error("rollback did not restore the sleeper")
		}
		store.decide = nil
		store.onTransfer = func(b persist.TransferBatch) {
			if !hasPlayer(b, carol.guid) || len(b.Houses) != 1 || bed.Sleeper() != 0 {
				t.Errorf("the wake-up was not one image: players %d, houses %d", len(b.Players), len(b.Houses))
			}
		}
		if !wakeUpBedsForTest(h) || bed.Sleeper() != 0 {
			t.Error("the committed wake-up did not free the bed")
		}
	})
}

func TestCrashRecoveryBedWake(t *testing.T) { sweepCrashes(t, crashBedWake) }

func TestBedPartnerAndHouseCleanup(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g := s.g
		left := placeItem(t, g, pos(111, 106, 7), 1756)
		at := pos(112, 106, 7)
		a := placeItem(t, g, at, 1757)
		b := placeItem(t, g, at, 1757)
		tile := g.Map.TileAt(at)
		want := tile.items[len(tile.items)-1]
		if got := g.nextBedItem(left); got != want || a == b || len(tile.items) != 2 {
			t.Errorf("bed pair: %p, expected vector end %p", got, want)
		}

		at = pos(113, 106, 7)
		a, b = placeItem(t, g, at, 1756), placeItem(t, g, at, 1756)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		g.setSleeper(a, alice)
		g.setSleeper(b, bob)
		g.bedSleepers[alice.guid], g.bedSleepers[bob.guid] = a, b
		wakeUpBedsForTest(h)
		for _, item := range []*Item{a, b} {
			if item.Sleeper() != 0 || item.specialDescription() != "Nobody is sleeping there." {
				t.Errorf("cleanup left bed %p with occupant %d", item, item.Sleeper())
			}
		}
		if g.bedSleepers[alice.guid] != nil || g.bedSleepers[bob.guid] != nil {
			t.Error("cleanup left GUID indexed")
		}
	})
}

func TestHouseBedSaveLoadAndRelog(t *testing.T) {
	for _, mode := range []struct{ name, cfg string }{
		{"binary", "useHouseDataStorage = true\n"},
		{"relational", "useHouseDataStorage = false\n"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			left, right := pos(111, 106, 7), pos(112, 106, 7)
			controls := pos(113, 106, 7)
			const guid = 3
			s, _, store, h, _ := newHouseScenario(t, mode.cfg)
			rec := s.record(guid, pos(110, 106, 7))
			rec.Soul = 50
			regen := activeCondition{ConditionSpec: ConditionSpec{
				Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: 90_000,
			}}
			rec.Conditions = regen.appendBlob(nil)
			s.store.add("Carol", rec)
			s.login("Carol", rec.AccountID)

			type fixedItem struct {
				id    uint16
				saved bool
			}
			containerID := find(t, s.g, "fixed container without forceSerialize", func(typ *items.ItemType) bool {
				return typ.IsContainer() && !typ.Moveable && !typ.ForceSerialize && !typ.CanWriteText
			})
			plainID := find(t, s.g, "fixed common item", func(typ *items.ItemType) bool {
				return typ.Group == items.GroupNone && typ.Type == items.TypeNone &&
					!typ.Moveable && !typ.ForceSerialize && !typ.CanWriteText
			})
			fixed := []fixedItem{{1227, true}, {containerID, true}, {1811, true}, {plainID, false}}
			const tapestry, sword = 1855, 2376
			s.must(func() {
				g, p := s.g, s.pl("Carol")
				h.owner = guid
				bed := placeItem(t, g, left, 1756)
				partner := placeItem(t, g, right, 1757)
				g.PlayerUseItem(p.id, left, int16(bed.indexInParent()), 0, bed.Type().ClientID, false)
				if p.Position() != left || bed.ID != 1768 || partner.ID != 1769 || bed.Sleeper() != guid || partner.Sleeper() != guid {
					t.Errorf("bed use: position %v, halves %d/%d, GUIDs %d/%d", p.Position(), bed.ID, partner.ID, bed.Sleeper(), partner.Sleeper())
					return
				}
				g.KickPlayer(p.id, false)
				for _, control := range fixed {
					item := placeItem(t, g, controls, control.id)
					if item.IsMoveable() || item.Type().ForceSerialize {
						t.Errorf("%d item is not stationary control without flag", item.ID)
						return
					}
					item.attrs.SetString("description", "saved")
				}
				wall := placeItem(t, g, controls, tapestry)
				if !wall.Type().ForceSerialize {
					t.Error("tapestry should use forceSerialize XML")
					return
				}
				wall.attrs.SetString("description", "saved")
				placeItem(t, g, controls, sword)
				if !g.saveHouseItems() {
					t.Error("saveHouseItems failed")
				}
			})
			saved, ok := s.store.LoadPlayer("Carol", false)
			if t.Failed() {
				return
			}
			if !ok || saved.LoginPos != left {
				t.Fatalf("position after kick: %v, expected %v", saved.LoginPos, left)
			}

			s2, _, loadedStore, h2, _ := newHouseScenario(t, mode.cfg)
			s2.store.add("Carol", saved)
			s2.must(func() {
				g := s2.g
				h2.owner = guid
				clockAt(g, (houseScenarioEpoch+900)*1000)
				beds := []*Item{placeItem(t, g, left, 1756), placeItem(t, g, right, 1757)}
				controlsAfter := make(map[uint16]*Item)
				for _, control := range fixed {
					controlsAfter[control.id] = placeItem(t, g, controls, control.id)
				}
				loadedStore.blobs, loadedStore.blobsOK = store.savedBlobs, len(store.savedBlobs) != 0
				loadedStore.tiles[h.id] = store.savedTiles
				for _, row := range store.savedItems {
					loadedStore.tileItems[row.TileID] = append(loadedStore.tileItems[row.TileID], row)
				}
				if err := g.LoadHouseItemsAtBoot(); err != nil {
					t.Errorf("load house items at boot: %v", err)
					return
				}
				for i, bed := range beds {
					at := []position.Position{left, right}[i]
					if g.bedAt(g.Map.TileAt(at)) != bed || bed.ID != uint16(1768+i) || bed.Sleeper() != guid {
						t.Errorf("half load in %v: ID %d, GUID %d", at, bed.ID, bed.Sleeper())
					}
				}
				if g.bedSleepers[guid] != beds[1] {
					t.Error("index does not point to the last half loaded")
				}
				for _, control := range fixed {
					item := controlsAfter[control.id]
					if got := item.specialDescription() == "saved"; got != control.saved {
						t.Errorf("%d = %v, expected %v", item.ID, got, control.saved)
					}
				}
				spawned := map[uint16]int{}
				for _, item := range g.Map.TileAt(controls).items {
					spawned[item.ID]++
				}
				if spawned[tapestry] != 1 || spawned[sword] != 1 {
					t.Errorf("tapestry and sword after load: %v", spawned)
				}
			})

			if t.Failed() {
				return
			}
			for i := 0; i < 2; i++ {
				s2.login("Carol", saved.AccountID)
				s2.must(func() {
					g, p := s2.g, s2.pl("Carol")
					if p.health != 303 || p.mana != 53 || p.soul != 51 || p.HasCondition(conditionRegeneration, 0) {
						t.Errorf("login %d: health %d, mana %d, soul %d", i+1, p.health, p.mana, p.soul)
					}
					if g.bedSleepers[guid] != nil {
						t.Error("GUID remained indexed after waking up")
					}
					for j, at := range []position.Position{left, right} {
						bed := g.bedAt(g.Map.TileAt(at))
						if bed == nil || bed.ID != uint16(1756+j) || bed.Sleeper() != 0 || bed.attrs.HasInt("sleepstart") {
							t.Errorf("half in %v remained occupied", at)
						}
					}
					g.PlayerLogout(p.id)
				})
			}
		})
	}
}

func TestHouseUseAndRegeneration(t *testing.T) {
	s, clients, _, house, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		house.owner = s.pl("Bob").guid
		at := pos(111, 106, 7)
		bed := placeItem(t, g, at, 1756)
		client := clients["Alice"]
		mark := len(client.events())
		g.PlayerUseItem(alice.id, at, int16(bed.indexInParent()), 0, bed.Type().ClientID, false)
		message, _ := CancelMessage(enums.RET_CANNOTUSETHISOBJECT)
		wantEvents(t, "uninvited bed", only(since(client, mark), "cancel:"), []string{"cancel:" + message})
		if bed.Sleeper() != 0 {
			t.Fatal("use refused occupied the bed")
		}
		house.SetAccessListEx(GuestList, "Alice", g.houseLookup(), false)
		if !g.canUseBed(bed, alice) {
			t.Fatal("invitation should allow to use the bed")
		}

		cond, _ := alice.addCondition(ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: 90000})
		health, mana, soul, ticks := alice.health, alice.mana, alice.soul, cond.Ticks
		for _, start := range []int32{g.bedTime() + 60, g.bedTime()} {
			bed.attrs.SetInt("sleepstart", start)
			g.regenerateSleeper(alice, g.sleptSeconds(bed))
			if alice.health != health || alice.mana != mana || alice.soul != soul || cond.Ticks != ticks {
				t.Errorf("sleep started in %d altered attributes or regeneration duration", start)
			}
		}
	})
}

func TestHouseBedRemoval(t *testing.T) {
	g, _ := newTestGame(t)
	bedID := find(t, g, "bed", func(it *items.ItemType) bool { return it.IsBed() })
	removedAt, keptAt, staticAt := pos(100, 100, 7), pos(101, 100, 7), pos(102, 100, 7)
	h := g.Houses.Get(1, true)
	h.AddBed(staticAt)
	for _, at := range []position.Position{removedAt, keptAt} {
		if err := g.LoadTile(at, 0, h.ID(), []otbm.ItemData{{ID: bedID}}); err != nil {
			t.Fatal(err)
		}
	}
	removed := g.Map.TileAt(removedAt).Items()[0]
	kept := g.Map.TileAt(keptAt).Items()[0]
	if rv := g.RemoveItem(removed, -1); rv != enums.RET_NOERROR {
		t.Fatalf("RemoveItem = %v", rv)
	}
	if got := h.BedPositions(); !slices.Equal(got, []position.Position{staticAt, keptAt}) {
		t.Errorf("bed positions after removal: %v", got)
	}
	if len(h.beds) != 2 || h.beds[1].item != kept || removed.bedHouse() != nil {
		t.Error("removal should free the removed bed and preserve the other bed's association")
	}
}

func TestHouseMovedBedRemoval(t *testing.T) {
	const bedID = uint16(1754)
	g := houseDoorGame(t, houseDoorCatalog(t, `<item id="1754"><attribute key="type" value="bed"/><attribute key="moveable" value="1"/></item>`))
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	from, to := pos(100, 100, 7), pos(101, 100, 7)
	if err := g.LoadTile(from, 0, 1, []otbm.ItemData{{ID: ground}, {ID: bedID}}); err != nil {
		t.Fatal(err)
	}
	if err := g.LoadTile(to, 0, 2, []otbm.ItemData{{ID: ground}}); err != nil {
		t.Fatal(err)
	}
	bed := g.Map.TileAt(from).Items()[0]
	if rv := g.internalMoveItemToTile(bed, g.Map.TileAt(to), 1); rv != enums.RET_NOERROR {
		t.Fatalf("move bed to other house: %v", rv)
	}
	source, dest := g.HouseByID(1), g.HouseByID(2)
	if len(source.beds) != 0 || !slices.Equal(dest.BedPositions(), []position.Position{to}) {
		t.Fatalf("record after move: origin %v, destination %v", source.BedPositions(), dest.BedPositions())
	}
	if rv := g.RemoveItem(bed, -1); rv != enums.RET_NOERROR || len(dest.beds) != 0 {
		t.Errorf("unregister after the move: return value %v, destination %v", rv, dest.BedPositions())
	}
}
