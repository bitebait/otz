// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
)

// A failed read aborts the transfer instead of discarding the items.
func TestOwnerReadErrorAbortsClear(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	readers := &durableSnapshotReaders{recordingTransferStore: newDurableSaveStore(s, hs), nameErr: errors.New("injected read failure")}
	s.must(func() {
		g := s.g
		g.SetPersistence(readers)
		h.owner = 3
		coin := placeItem(t, g, pos(111, 106, 7), goldCoin)
		if h.SetOwnerEx(0, true) || h.owner != 3 || coin.tile == nil || len(readers.batches) != 0 {
			t.Error("a failed owner read still changed the house")
		}
		readers.nameErr = nil
		if !h.SetOwnerEx(0, true) || coin.tile != nil {
			t.Error("a confirmed missing owner must discard the items and free the house")
		}
	})
}

func TestHouseOwnerSaveFailurePreservesHouse(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store := newSQLiteWorldFixtureStore(t)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 3, 'House')")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.SetPersistence(store)
		g.saves.transfer = fixtureTransfer(d, false, false)
		h.owner, h.warnings, h.paidUntil, h.lastWarning = 3, 2, houseScenarioEpoch+20, houseScenarioEpoch-10
		h.SetAccessList(GuestList, "Alice", store)
		h.SetAccessList(SubOwnerList, "Carol", store)
		h.SetAccessList(1, "Alice", store)
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		coins := placeItem(t, g, alice.Position(), goldCoin)
		coins.SetItemCount(17)
		before := h.record()
		if !store.SaveHouse(before) || !seedHouseTiles(g, h) {
			t.Fatal("could not seed the house")
		}
		execWorldFixtureSQL(t, d, "UPDATE houses SET clear = 1 WHERE id = 1")
		h.pending = true
		execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_house BEFORE UPDATE OF owner ON houses BEGIN SELECT RAISE(ROLLBACK, 'owner write rejected'); END")
		if h.SetOwnerEx(1, true) {
			t.Fatal("reported a successful ownership change after the rollback")
		}
		if got := h.record(); !reflect.DeepEqual(got, before) {
			t.Errorf("house after rollback = %+v, want %+v", got, before)
		}
		if alice.tile.House() != h || coins.tile != alice.tile {
			t.Error("failed ownership change ejected a guest or moved their items")
		}
		rows, ok := store.LoadHouseState(0)
		if !ok || len(rows) != 1 || rows[0].Owner != before.Owner || rows[0].PaidUntil != before.Paid ||
			rows[0].Warnings != before.Warnings || rows[0].LastWarning != before.LastWarning || !rows[0].Clear || !h.pending {
			t.Errorf("reloaded house = %+v, want metadata from %+v", rows, before)
		}
		lists, ok := store.LoadHouseLists(0, h.id)
		if !ok || len(lists) != len(before.Lists) {
			t.Fatalf("reloaded lists = %+v, want %+v", lists, before.Lists)
		}
		for _, list := range lists {
			if got, _ := h.AccessList(list.ListID); got != list.Text {
				t.Errorf("reloaded list %d = %q, want %q", list.ListID, list.Text, got)
			}
		}
		if count := dbtest.Count(t, d, "SELECT COALESCE(SUM(count), 0) AS n FROM tile_items WHERE itemtype = 2148"); count != 17 {
			t.Errorf("persisted house coins = %d, want 17", count)
		}
		if count := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM player_depotitems"); count != 0 {
			t.Errorf("persisted depot items = %d, want 0", count)
		}
	})
}

func TestHouseEvictionTeleportsPZLockedPlayer(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		h.owner = alice.guid
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		entry := g.Map.TileAt(h.entry)
		entry.SetFlag(TILESTATE_PROTECTIONZONE)
		alice.pzLocked = true
		if got := entry.queryAddCreature(&alice.Creature, 0); got != enums.RET_PLAYERISPZLOCKED {
			t.Fatalf("entry without teleport flags = %v", got)
		}
		if !h.SetOwnerEx(0, true) || alice.Position() != h.entry {
			t.Errorf("evicted player position = %v, want %v", alice.Position(), h.entry)
		}
	})
}

func TestCrashRecoveryOwnerClear(t *testing.T) { sweepCrashes(t, crashOwnerClear) }

func TestCrashRecoveryBuyHouse(t *testing.T) { sweepCrashes(t, crashBuyHouse) }

// A read error aborts the clear; the items stay where the database has them.
func TestCrashRecoveryClearWithReadError(t *testing.T) {
	var c crashAt
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store, writer := crashStore(t, &c, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 3 WHERE id = 1")
	s.must(func() {
		g := s.g
		reads := failingReads{testStore: store, PlayerSnapshotReader: store.(persist.PlayerSnapshotReader), HouseItemReader: store.(persist.HouseItemReader)}
		g.SetPersistence(store)
		g.saves.transfer = writer
		h.owner = 3
		coin := placeItem(t, g, pos(111, 106, 7), goldCoin)
		coin.SetItemCount(25)
		if !g.saveHouseItems() {
			t.Fatal("could not seed the house")
		}
		g.SetPersistence(reads)
		g.saves.transfer = writer
		if h.SetOwnerEx(0, true) || h.owner != 3 || coin.tile == nil {
			t.Error("a failed owner read still changed the house")
		}
	})
	if got := storedCoins(t, d); got.tile != 25 || got.depot != 0 || got.owner != 3 {
		t.Errorf("stored %+v after the failed read, want the 25 coins in the house of owner 3", got)
	}
}

func grantHouseEditPermission(t *testing.T, g *Game, p *Player) {
	t.Helper()
	p.groupID = 6
	p.group = g.Groups.Get(6)
	if !p.HasFlag(enums.PlayerFlag_CanEditHouses) {
		t.Fatal("group 6 without CanEditHouses")
	}
}

func TestHouseOwnerChangeClearsAccessAndRemovesOccupants(t *testing.T) {
	s, cl, hs, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		h.owner, h.warnings, h.paidUntil = 2, 3, houseScenarioEpoch+5
		h.SetAccessList(GuestList, "Alice", g.houseLookup())
		h.SetAccessList(SubOwnerList, "Alice", g.houseLookup())
		h.SetAccessList(1, "Bob", g.houseLookup())
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		if alice.tile.House() != h {
			t.Fatal("Alice should be in the house")
		}
		am := len(cl["Alice"].events())
		if !h.SetOwnerEx(0, false) {
			t.Fatal("SetOwnerEx must return the Store commit (true)")
		}
		if h.owner != 0 || h.warnings != 0 || h.paidUntil != 0 || h.lastWarning != 0 {
			t.Errorf("status after dump: %s", houseDesc(h))
		}
		for _, id := range []uint32{GuestList, SubOwnerList, 1} {
			if l, ok := h.AccessList(id); !ok || l != "" {
				t.Errorf("list %#x should be empty: %q %v", id, l, ok)
			}
		}
		if alice.tile.House() == h || alice.Position() != pos(109, 105, 7) {
			t.Errorf("without transfer, who lost the invitation exits (removePlayers(false)): %v", alice.Position())
		}
		wantEvents(t, "effects", only(since(cl["Alice"], am), "effect:"), []string{
			recordedMagicEffect(enums.MAGIC_EFFECT_POFF, pos(111, 106, 7)), recordedMagicEffect(enums.MAGIC_EFFECT_TELEPORT, pos(109, 105, 7)),
		})
		if len(hs.saveHouse) != 1 || hs.saveHouse[0].Owner != 0 || len(hs.saveHouse[0].Lists) != 0 || hs.saveHouse[0].LastWarning != 0 {
			t.Errorf("Store.SaveHouse = %+v", hs.saveHouse)
		}
		if !h.SetOwnerEx(0, true) || len(hs.saveHouse) != 1 {
			t.Error("setOwnerEx with current owner returns true and does not record")
		}
		hs.saveHouseFail = true
		if h.SetOwnerEx(1, true) || h.owner != 0 || h.lastWarning != 0 {
			t.Errorf("new owner: %s", houseDesc(h))
		}
	})
}

func TestHouseRemovalRespectsEditHousePermission(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		h.owner = 1
		grantHouseEditPermission(t, g, bob)
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		teleportHouseScenarioPlayer(t, g, bob, pos(112, 106, 7))
		h.Clean()
		if alice.tile.House() == h || bob.tile.House() != h {
			t.Errorf("clean: the regular player leaves and GM stays (alice=%v bob=%v)", alice.Position(), bob.Position())
		}
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		if !h.kickPlayer(alice, bob) || bob.tile.House() != h {
			t.Error("kickPlayer returns true and target with flag stays")
		}
		if !h.kickPlayer(bob, bob) || bob.tile.House() == h {
			t.Error("kicking yourself with kickPlayer enables ignoreRights")
		}
		if h.kickPlayer(alice, bob) {
			t.Error("target outside this house → false")
		}
		teleportHouseScenarioPlayer(t, g, bob, pos(112, 106, 7))
		h.owner = 2
		h.SetAccessList(GuestList, "Alice", g.houseLookup())
		bob.group, bob.groupID = nil, 1
		if h.kickPlayer(alice, bob) || bob.tile.House() != h {
			t.Error("guest does not kick the owner (lower level)")
		}
		if h.kickPlayer(nil, nil) {
			t.Error("null target → false")
		}
	})
}

func TestHouseCleanupTransfersMovableItemsToDepot(t *testing.T) {
	s, cl, _, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		pick := find(t, g, "pickupable", func(it *items.ItemType) bool {
			return it.Pickupable && it.Moveable && !it.Stackable && !it.IsContainer() && it.Group == items.GroupNone && it.Type == items.TypeNone
		})
		chest := find(t, g, "fixed container", func(it *items.ItemType) bool {
			return it.IsContainer() && !it.Pickupable && !it.IsDepot() && !it.IsDoor() && !it.IsMailbox() && !it.IsTrashHolder() && !it.IsBed() && !it.IsMagicField() && !it.IsTeleport()
		})
		h.owner = 2
		grantHouseEditPermission(t, g, alice)
		a := placeItem(t, g, pos(111, 106, 7), pick)
		box := placeItem(t, g, pos(112, 106, 7), chest)
		c1, c2 := mustItem(t, g, pick, 0), mustItem(t, g, pick, 0)
		box.internalAddThing(c1)
		box.internalAddThing(c2)
		teleportHouseScenarioPlayer(t, g, bob, pos(113, 106, 7))
		teleportHouseScenarioPlayer(t, g, alice, pos(111, 106, 7))
		am := len(cl["Alice"].events())
		if !g.CleanHouse(1) {
			t.Fatal("doCleanHouse(1) → true")
		}
		locker := bob.depot(2)
		in := func(it *Item) bool { return slices.Contains(locker.Contents(), it) }
		if !in(a) || !in(c1) || !in(c2) {
			t.Errorf("the 3 items go to the city locker 2: %d in the locker", len(locker.Contents()))
		}
		if box.IsRemoved() || box.tile == nil || len(box.Contents()) != 0 {
			t.Error("container not pickupable stays, empty")
		}
		if alice.tile.House() != h {
			t.Error("GM with CanEditHouses stays (removePlayers(false))")
		}
		if bob.tile.House() == h || bob.Position() != pos(109, 105, 7) {
			t.Errorf("the common player goes to the entrance: %v", bob.Position())
		}
		_ = am
		if g.CleanHouse(99) {
			t.Error("non-existent house → false")
		}
		h.townID = 0
		stay := placeItem(t, g, pos(111, 106, 7), pick)
		if transferToDepotForTest(h) || stay.tile == nil {
			t.Error("townId 0: transferToDepot → false and the item stays")
		}
	})
}

func TestGuildHallOwnerChangeRequiresGuildMembership(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "guildHalls = true\n")
	s.must(func() {
		alice, bob := s.pl("Alice"), s.pl("Bob")
		h.guild = true
		h.owner = bob.guid
		alice.guildID = 0
		if h.SetOwnerEx(alice.guid, true) || h.owner != bob.guid {
			t.Fatalf("guildless player cleared the hall: %s", houseDesc(h))
		}
		alice.guildID = 70
		if !h.SetOwnerEx(alice.guid, true) || h.owner != 70 {
			t.Fatalf("owner = %d, expected guild 70 (%s)", h.owner, houseDesc(h))
		}
	})
}

func TestHouseCleanupWakesSleepingPlayer(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "")
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		h.owner = 1
		bed := placeItem(t, g, pos(112, 106, 7), s.ids.bed)
		if len(h.beds) != 1 {
			t.Fatalf("the bed joins the house via HouseTile::updateHouse: %v", h.beds)
		}
		bed.ext.sleeper = 2
		bed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch-3600))
		bed.attrs.SetString("description", "Bob is sleeping there.")
		bob.soul = 50
		h.Clean()
		if bed.ext.sleeper != 0 || bed.attrs.HasInt("sleepstart") || bed.specialDescription() != "Nobody is sleeping there." {
			t.Errorf("bed should be free: sleeper=%d desc=%q", bed.ext.sleeper, bed.specialDescription())
		}
		if bob.soul != 54 {
			t.Errorf("soul = %d, expected 54 (50 + 3600/900)", bob.soul)
		}
	})
}

func TestHouseTransferAcceptsConfirmedDepot(t *testing.T) {
	s, _, _, house, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store := newSQLiteWorldFixtureStore(t)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 3, 'House')")
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.saves.transfer = fixtureTransfer(d, false, true)
		house.owner = 3
		coins := placeItem(t, g, pos(111, 106, 7), goldCoin)
		coins.SetItemCount(25)
		if !house.SetOwnerEx(0, true) {
			t.Error("confirmed depot did not allow the house transfer to finish")
		}
		if house.owner != 0 || dbtest.Count(t, d, "SELECT owner AS n FROM houses WHERE id = 1") != 0 {
			t.Error("house ownership was not cleared")
		}
		if got := dbtest.Count(t, d, "SELECT COALESCE(SUM(count), 0) AS n FROM player_depotitems WHERE itemtype = 2148"); got != 25 {
			t.Errorf("stored depot contains %d gold coins, want 25", got)
		}
	})
}

func TestStoreFailureEviction(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store := newPersistenceFaultFixture(t, s)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 3, 'House')")
	rng := rand.New(rand.NewPCG(persistenceFaultSeed, 3))
	at := pos(111, 106, 7)
	checkPersistenceFaultCycles(t, s, persistenceFaultCycles, "eviction", func() error {
		g := s.g
		if h.owner == 0 && !h.SetOwnerEx(3, false) {
			return errors.New("could not reset the fixture owner")
		}
		h.owner = 3
		bag := placeItem(t, g, at, bagID)
		leaf := nestTestContainers(t, g, bag, 2)
		count := uint16(1 + rng.IntN(99))
		leaf.internalAddThing(mustItem(t, g, goldCoin, count))
		if !g.saveHouseItems() {
			return errors.New("could not seed the house snapshot")
		}
		mode := rng.IntN(4)
		switch mode {
		case 1:
			store.fault = persistenceWriteFault{at: "tiles", write: "DELETE FROM `tiles`", left: 1}
		case 2:
			store.fault = persistenceWriteFault{at: "tiles", left: 1}
		case 3:
			store.fault = randomPlayerSaveFault(rng, 3, 1)
		}
		wantBag := itemToRecord(0, bag)
		wantOK := mode == 0
		if got := h.SetOwnerEx(0, true); got != wantOK || (store.fault.hit == 1) != !wantOK {
			return fmt.Errorf("eviction mode=%d returned %t, hits=%d", mode, got, store.fault.hit)
		}
		store.fault = persistenceWriteFault{}
		wantOwner, wantTile, wantDepot := uint32(3), int64(count), int64(0)
		if wantOK {
			wantOwner, wantTile, wantDepot = 0, 0, int64(count)
		}
		if err := checkPersistedHouseRollback(d, store.testStore, h, wantOwner, wantTile, wantDepot); err != nil {
			return err
		}
		if wantOK {
			r, err := loadPlayerForRollbackCheck(store.testStore, "Carol")
			if err != nil {
				return err
			}
			if len(r.Depots) != 1 || !slices.ContainsFunc(r.Depots[0].Items, func(it persist.ItemRecord) bool {
				return samePersistedItem(it, wantBag)
			}) {
				return fmt.Errorf("eviction did not reload the nested bag: %v", r.Depots)
			}
			execWorldFixtureSQL(t, d, "DELETE FROM player_depotitems WHERE player_id = 3")
		} else if bag.tile != g.Map.TileAt(at) || leaf.HoldingPlayer() != nil || !samePersistedItem(itemToRecord(0, bag), wantBag) {
			return errors.New("failed eviction changed the live house item tree")
		} else if g.internalRemoveItem(bag, -1) != enums.RET_NOERROR {
			return errors.New("could not reset the house item fixture")
		}
		return nil
	})
}
