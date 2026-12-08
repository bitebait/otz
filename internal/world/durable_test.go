// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"math/bits"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// Two sessions of one GUID: the orphan photo must not duplicate the global save
// or replace the inventory of the session that is still on the map.
func TestRetainedOrphanDoesNotReplaceLiveSession(t *testing.T) {
	g, _ := newTestGame(t)
	g.Now = func() int64 { return 9_000_000 }
	store := newFakeStore()
	g.Players = store
	g.saves.transfer = store

	const guid uint32 = 7
	g.saves.durable.debt = map[durableKey]uint64{{id: guid}: 1}
	first := placeSameGUID(t, g, guid, 100, goldCoin)
	second := placeSameGUID(t, g, guid, 101, crystalCoin)
	g.keepOrphan(first, first.transferRecord(true))
	if g.saves.durable.orphans[guid].tp.Record.GUID != guid {
		t.Fatal("keepOrphan did not keep the first session")
	}
	detachSession(t, g, first)

	batch, _ := g.snapshotWorld(false)
	var saved persist.PlayerRecord
	n := 0
	for _, rec := range batch.Players {
		if rec.GUID != guid {
			continue
		}
		n++
		saved = rec
	}
	// persist.WorldSaveBatch.validate is unexported. One row is that duplicate-GUID check.
	if n != 1 {
		t.Fatalf("snapshot rows for GUID %d = %d, want 1", guid, n)
	}
	if !recordHasItem(saved, crystalCoin) || recordHasItem(saved, goldCoin) {
		t.Fatalf("snapshot stored the orphan inventory: %+v", saved.Inventory)
	}
	if !second.saveForLogout() {
		t.Fatal("remaining session did not save")
	}
	got := store.get(guid)
	if !recordHasItem(got, crystalCoin) || recordHasItem(got, goldCoin) {
		t.Fatalf("logout stored the orphan inventory: %+v", got.Inventory)
	}
	if _, ok := g.saves.durable.orphans[guid]; ok {
		t.Fatal("logout of the last session kept the orphan photo")
	}
}

// A live clone can trade. That full commit drops the orphan and the debt.
// Admission while the clone is on the map still must not write the photo.
func TestLiveCloneCanTradeWhileOrphanRetained(t *testing.T) {
	g, _ := newTestGame(t)
	g.Now = func() int64 { return 9_000_000 }
	store := newFakeStore()
	g.Players = store
	g.saves.transfer = store

	const guid uint32 = 7
	g.saves.durable.debt = map[durableKey]uint64{{id: guid}: 1}
	first := placeSameGUID(t, g, guid, 100, goldCoin)
	second := placeSameGUID(t, g, guid, 101, crystalCoin)
	carol := placeSameGUID(t, g, 8, 102, goldCoin)
	g.keepOrphan(first, first.transferRecord(true))
	photo := g.saves.durable.orphans[guid]
	photo.tp.Record.LoginPos = position.Position{X: 1, Y: 2, Z: 3}
	g.saves.durable.orphans[guid] = photo
	detachSession(t, g, first)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &recClient{name: "Twin"}
	attempt := &admissionAttempt{
		req: LoginRequest{
			Name: "Twin", AccountID: 70, Ctx: ctx,
			Identity: persist.AdmissionRequest{GUID: guid, AccountID: 70, Name: "Twin"},
		},
		client: client, phase: admissionPreload, cancel: cancel,
		stopWatch: func() bool { return false },
		result: &admissionJob{result: admissionResult{
			found: true, record: persist.PlayerRecord{GUID: guid, AccountID: 70},
		}},
	}
	g.admissions = &admissionQueue{
		pending: map[SessionClient]*admissionAttempt{client: attempt},
		order:   []*admissionAttempt{attempt}, active: map[*admissionAttempt]*admissionJob{},
		guidWrites: map[uint32]uint64{},
	}
	g.putState(GAMESTATE_CLOSED)
	saves := store.saves
	g.advanceAdmission(attempt, true)
	if store.saves != saves || g.saves.durable.debt[durableKey{id: guid}] == 0 {
		t.Fatal("admission stored the orphan or cleared the debt of the live session")
	}
	if got := g.saves.durable.orphans[guid].tp.Record.LoginPos; got != photo.tp.Record.LoginPos {
		t.Fatalf("admission replaced the orphan photo: %+v", got)
	}

	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		return g.stageTrade(st, second, carol)
	})
	if err != nil || outcome != persist.WorldSaveCommitted {
		t.Fatalf("trade while the orphan is retained: %v (%s)", err, outcome)
	}
	got := store.get(guid)
	if got.LoginPos == photo.tp.Record.LoginPos || !recordHasItem(got, crystalCoin) || recordHasItem(got, goldCoin) {
		t.Fatalf("trade stored the orphan image: login %+v inventory %+v", got.LoginPos, got.Inventory)
	}
	if _, ok := g.saves.durable.orphans[guid]; ok {
		t.Fatal("trade kept the orphan after a full commit")
	}
	if g.saves.durable.debt[durableKey{id: guid}] != 0 {
		t.Fatal("trade kept the debt after a full commit")
	}
}

func placeSameGUID(t *testing.T, g *Game, guid uint32, x uint16, itemID uint16) *Player {
	t.Helper()
	p := g.newPlayer("Twin", nil)
	p.guid = guid
	p.health, p.healthMax = 150, 150
	p.mana, p.manaMax = 40, 40
	at := position.New(x, 100, 7)
	worldBenchTile(g, at)
	if !g.internalPlaceCreature(&p.Creature, at, true) {
		t.Fatalf("could not place session at %d", x)
	}
	p.inventory[SLOT_BACKPACK] = mustItem(t, g, itemID, 1)
	return p
}

func detachSession(t *testing.T, g *Game, p *Player) {
	t.Helper()
	if p.tile == nil || !p.tile.removeCreature(&p.Creature) {
		t.Fatal("could not detach the first session")
	}
	delete(g.creatures, p.id)
	p.onRemovedCreature()
	p.tile = nil
}

func recordHasItem(rec persist.PlayerRecord, id uint16) bool {
	for _, it := range rec.Inventory {
		if it.ID == id {
			return true
		}
	}
	return false
}

// A confirmed item image retires every older orphan of that GUID, even while
// another session of the GUID is still on the map.
func TestFullSaveSettlesOrphanBeforeFailedDeathSave(t *testing.T) {
	g, store, guid, live := newOrphanWithLiveClone(t)
	batch, owners := g.snapshotWorld(false)
	var saved persist.PlayerRecord
	found := false
	for _, rec := range batch.Players {
		if rec.GUID != guid {
			continue
		}
		found = true
		saved = rec
	}
	if !found || !recordHasItem(saved, crystalCoin) || recordHasItem(saved, goldCoin) {
		t.Fatalf("snapshot image: found %t inventory %+v", found, saved.Inventory)
	}
	store.add("Twin", saved)
	g.settleSaved(owners, batch.HouseItems)
	assertNoSettledOrphanWithoutDebt(t, g, owners.epoch)
	if _, ok := g.saves.durable.orphans[guid]; ok || g.saves.durable.debt[durableKey{id: guid}] != 0 {
		t.Fatal("confirmed full save kept the orphan or the debt")
	}

	store.failSaves = 9
	g.removeCreatureDeath(live)
	if _, ok := g.saves.durable.orphans[guid]; ok {
		t.Fatal("failed death stored an orphan after the debt was retired")
	}
	next, _ := g.snapshotWorld(false)
	for _, rec := range next.Players {
		if rec.GUID == guid {
			t.Fatal("snapshot wrote a guid row after the live session was removed")
		}
	}
	got := store.get(guid)
	if !recordHasItem(got, crystalCoin) || recordHasItem(got, goldCoin) {
		t.Fatalf("store image after the rollback: %+v", got.Inventory)
	}
}

func TestLogoutSaveSettlesOrphanWhileCloneRemains(t *testing.T) {
	g, store, guid := newOrphanSaveGame(t)
	g.saves.durable.debt = map[durableKey]uint64{{id: guid}: 1}
	first := placeSameGUID(t, g, guid, 100, goldCoin)
	placeSameGUID(t, g, guid, 101, crystalCoin)
	placeSameGUID(t, g, guid, 102, crystalCoin)
	g.keepOrphan(first, first.transferRecord(true))
	first.inventory[SLOT_BACKPACK] = mustItem(t, g, crystalCoin, 1)
	if !first.saveForLogout() {
		t.Fatal("logout of the first clone failed")
	}
	if _, ok := g.saves.durable.orphans[guid]; ok || g.saves.durable.debt[durableKey{id: guid}] != 0 {
		t.Fatal("successful logout kept the orphan or the debt while another clone is on the map")
	}
	store.failSaves = 9
	g.removeCreatureDeath(findLiveClone(g, guid))
	if _, ok := g.saves.durable.orphans[guid]; ok {
		t.Fatal("failed death of a remaining clone restored the old photo")
	}
	batch, owners := g.snapshotWorld(false)
	for _, rec := range batch.Players {
		if rec.GUID == guid && recordHasItem(rec, goldCoin) {
			t.Fatal("next save wrote the retired gold photo")
		}
	}
	assertNoSettledOrphanWithoutDebt(t, g, owners.epoch)
}

func TestShallowSaveKeepsOrphanAndDebt(t *testing.T) {
	g, _, guid, live := newOrphanWithLiveClone(t)
	live.saving = false
	k := durableKey{id: guid}
	batch, owners := g.snapshotWorld(true)
	if owners.keys[k] {
		t.Fatal("shallow row of a player that is not saving recorded an item write")
	}
	g.settleSaved(owners, batch.HouseItems)
	if _, ok := g.saves.durable.orphans[guid]; !ok || g.saves.durable.debt[k] == 0 {
		t.Fatal("shallow save dropped the orphan or the debt")
	}
	assertNoSettledOrphanWithoutDebt(t, g, owners.epoch)
}

func TestFullSaveCommitKeepsNewerOrphan(t *testing.T) {
	g, _, guid, _ := newOrphanWithLiveClone(t)
	k := durableKey{id: guid}
	batch, owners := g.snapshotWorld(false)
	if !owners.keys[k] {
		t.Fatal("full save did not record an item write")
	}
	photo := g.saves.durable.orphans[guid]
	photo.epoch = owners.orphanEpoch + 1
	g.saves.durable.orphans[guid] = photo
	g.settleSaved(owners, batch.HouseItems)
	if got := g.saves.durable.orphans[guid].epoch; got != owners.orphanEpoch+1 || g.saves.durable.debt[k] == 0 {
		t.Fatalf("newer orphan epoch %d debt %d", got, g.saves.durable.debt[k])
	}
	assertNoSettledOrphanWithoutDebt(t, g, owners.epoch)
}

func newOrphanSaveGame(t *testing.T) (*Game, *fakeStore, uint32) {
	t.Helper()
	g, _ := newTestGame(t)
	g.Now = func() int64 { return 9_000_000 }
	store := newFakeStore()
	g.Players = store
	g.saves.transfer = store
	return g, store, 7
}

func newOrphanWithLiveClone(t *testing.T) (*Game, *fakeStore, uint32, *Player) {
	t.Helper()
	g, store, guid := newOrphanSaveGame(t)
	g.saves.durable.debt = map[durableKey]uint64{{id: guid}: 1}
	first := placeSameGUID(t, g, guid, 100, goldCoin)
	live := placeSameGUID(t, g, guid, 101, crystalCoin)
	g.keepOrphan(first, first.transferRecord(true))
	detachSession(t, g, first)
	return g, store, guid, live
}

func findLiveClone(g *Game, guid uint32) *Player {
	var live *Player
	for _, p := range g.playerOrder {
		if p.guid == guid && p.tile != nil && !p.IsRemoved() {
			live = p
		}
	}
	return live
}

func assertNoSettledOrphanWithoutDebt(t *testing.T, g *Game, settled uint64) {
	t.Helper()
	d := &g.saves.durable
	for guid, orphan := range d.orphans {
		if orphan.epoch > settled {
			continue
		}
		if !d.needsItemSave(durableKey{id: guid}) {
			t.Fatalf("orphan %d epoch %d survived settle %d without item debt", guid, orphan.epoch, settled)
		}
	}
}

func newGroundSaveStore(t *testing.T, cut *crashAt) (*scenario, db.Source, testStore) {
	t.Helper()
	s, _, _, _, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store, writer := crashStore(t, cut, false)
	s.must(func() {
		s.g.SetPersistence(store)
		s.g.SetWorldSaveWriter(writer, nil)
		s.g.Houses.Get(1, false).owner = s.pl("Alice").guid
	})
	return s, d, store
}

func moveItemForDurableSave(t *testing.T, g *Game, from, to cyl, item *Item, index int32, count uint32) *Item {
	t.Helper()
	rv, moved := g.internalMoveItem(nil, from, to, item, index, count, FLAG_NOLIMIT)
	if rv != enums.RET_NOERROR {
		t.Fatalf("move item %d: %v", item.ID, rv)
	}
	return moved
}

func seedSavedPlayer(t *testing.T, store testStore, p *Player) {
	t.Helper()
	rec := p.toRecord()
	if !store.SavePlayer(&rec, false, false) {
		t.Fatalf("could not seed %s", p.name)
	}
}

func assertLinkedDurableOwners(t *testing.T, g *Game, owner durableKey, want ...durableKey) {
	t.Helper()
	if got := g.saves.durable.links.component(owner); !slices.Equal(got, want) {
		t.Fatalf("component = %v, want %v", got, want)
	}
}

func newGroundOrphanScenario(t *testing.T, cut *crashAt, remove func(*Game, *Player), bobTakes bool) (*scenario, db.Source, testStore) {
	t.Helper()
	s, d, store := newGroundSaveStore(t, cut)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		coin := mustItem(t, g, crystalCoin, 1)
		bag := giveBackpackWithItems(t, g, alice, coin)
		seedSavedPlayer(t, store, alice)
		house := cyl{t: g.Map.TileAt(pos(111, 106, 7))}
		coin = moveItemForDurableSave(t, g, cyl{c: bag}, house, coin, indexWhereever, 1)
		if bobTakes {
			moveItemForDurableSave(t, g, house, cyl{c: giveBackpackWithItems(t, g, bob)}, coin, indexWhereever, 1)
		}
		cut.fail = 1
		remove(g, alice)
		if !alice.IsRemoved() || g.saves.durable.orphans[alice.guid].tp.Record.GUID != alice.guid {
			t.Fatal("rollback did not remove Alice and retain her record")
		}
		*cut = crashAt{}
	})
	if rows := storedCoins(t, d); rows.alice != 10000 || rows.total() != 10000 {
		t.Fatalf("rollback changed the stored coins: %+v", rows)
	}
	return s, d, store
}

func assertGroundOrphanPersisted(t *testing.T, s *scenario, d db.Source, house, bob int64) {
	t.Helper()
	if rows := storedCoins(t, d); rows.alice != 0 || rows.bob != bob || rows.tile != house || rows.total() != 10000 {
		t.Fatalf("stored coins: %+v", rows)
	}
	s.must(func() {
		if len(s.g.saves.durable.orphans)+len(s.g.saves.durable.links.edges) != 0 {
			t.Fatal("committed save left the orphan or its links")
		}
	})
}

type orphanAdmissionClient struct {
	*recClient
	result chan string
}

func (c *orphanAdmissionClient) Accept(id uint32, manager bool) {
	c.recClient.Accept(id, manager)
	c.result <- ""
}

func (c *orphanAdmissionClient) DisconnectClient(code uint8, text string) {
	c.recClient.DisconnectClient(code, text)
	c.result <- text
}

// A mail photo has no virtual epoch. Saving it while a clone of the same GUID
// is on the map must fail and keep the orphan. The clone's trade then commits
// the live inventory.
func TestStaleMailSaveKeepsOrphanUntilLiveCloneTrade(t *testing.T) {
	g, _ := newTestGame(t)
	g.Now = func() int64 { return 9_000_000 }
	store := newFakeStore()
	g.Players = store
	g.saves.transfer = store

	const guid uint32 = 7
	g.saves.durable.debt = map[durableKey]uint64{{id: guid}: 1}
	first := placeSameGUID(t, g, guid, 100, goldCoin)
	clone := placeSameGUID(t, g, guid, 101, crystalCoin)
	partner := placeSameGUID(t, g, 8, 102, goldCoin)
	g.keepOrphan(first, first.transferRecord(true))
	photo := g.saves.durable.orphans[guid]
	photoWant := position.Position{X: 1, Y: 2, Z: 3}
	photo.tp.Record.LoginPos = photoWant
	g.saves.durable.orphans[guid] = photo
	epoch := photo.epoch
	if epoch == 0 {
		t.Fatal("keepOrphan did not assign an epoch")
	}
	detachSession(t, g, first)

	before := photo.tp.Record
	before.Balance = 999
	stalePos := position.Position{X: 9, Y: 9, Z: 7}
	before.LoginPos = stalePos
	stale := g.loadMailReceiver(first.name, &before)
	defer g.releaseVirtual(stale)
	if stale.guid != guid || g.saves.durable.virtualEpoch[stale] != 0 {
		t.Fatal("loadMailReceiver did not build an epoch-free photo")
	}
	if g.saveVirtual(stale) {
		t.Fatal("stale mail photo was saved over the retained orphan")
	}
	kept, ok := g.saves.durable.orphans[guid]
	if !ok || kept.epoch != epoch || kept.tp.Record.LoginPos != photoWant {
		t.Fatal("stale mail photo replaced the orphan")
	}
	if !g.sessionOnMap(clone) || clone.inventory[SLOT_BACKPACK] == nil || clone.inventory[SLOT_BACKPACK].ID != crystalCoin {
		t.Fatal("stale mail photo disturbed the live clone")
	}
	if store.saves != 0 || store.get(guid).Balance == 999 {
		t.Fatal("stale mail photo was written")
	}

	livePos := clone.Position()
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		return g.stageTrade(st, clone, partner)
	})
	if err != nil || outcome != persist.WorldSaveCommitted {
		t.Fatalf("clone trade: %v (%s)", err, outcome)
	}
	got := store.get(guid)
	if got.LoginPos != livePos || got.Balance == 999 || !recordHasItem(got, crystalCoin) || recordHasItem(got, goldCoin) {
		t.Fatalf("trade stored a photo: login %+v balance %d inventory %+v", got.LoginPos, got.Balance, got.Inventory)
	}
	if _, ok := g.saves.durable.orphans[guid]; ok {
		t.Fatal("clone trade kept the orphan")
	}
}

// offlinePlayer records the orphan epoch on the photo. After that orphan is
// gone and before releaseVirtual, build must refuse the old snapshot.
func TestDurableSaveRejectsOfflineSnapshotWhenOrphanIsMissing(t *testing.T) {
	g, _ := newTestGame(t)
	g.Now = func() int64 { return 9_000_000 }
	store := newFakeStore()
	g.Players = store
	g.saves.transfer = store

	const guid uint32 = 7
	g.saves.durable.debt = map[durableKey]uint64{{id: guid}: 1}
	first := placeSameGUID(t, g, guid, 100, goldCoin)
	g.keepOrphan(first, first.transferRecord(true))
	orphan := g.saves.durable.orphans[guid]
	if orphan.epoch == 0 {
		t.Fatal("keepOrphan did not assign an epoch")
	}
	rec := orphan.tp.Record
	photo := g.offlinePlayer(orphan.name, &rec, orphan.epoch)
	defer g.releaseVirtual(photo)
	if g.saves.durable.virtualEpoch[photo] != orphan.epoch {
		t.Fatal("offlinePlayer did not record the epoch")
	}
	delete(g.saves.durable.orphans, guid)

	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		st.player(photo, true, nil)
		return st.build()
	})
	if err == nil || outcome != persist.WorldSaveRolledBack || !strings.Contains(err.Error(), "needs a newer offline snapshot") {
		t.Fatalf("build with epoch and no orphan: %v (%s)", err, outcome)
	}
	if store.saves != 0 {
		t.Fatal("rejected build wrote the offline photo")
	}
	if g.saves.durable.virtualEpoch[photo] != orphan.epoch {
		t.Fatal("rejected build cleared the epoch")
	}
	if _, ok := g.saves.durable.orphans[guid]; ok {
		t.Fatal("rejected build restored the orphan")
	}
}

func newDurableSaveStore(s *scenario, hs *houseStore) *recordingTransferStore {
	store := &recordingTransferStore{houseStore: hs}
	s.must(func() { s.g.SetPersistence(store) })
	return store
}

// C1: nothing reaches a client before the commit, and a rollback leaves no trace.
func TestStageEmitsNothingBeforeCommit(t *testing.T) {
	s, cl, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		cl["Alice"].verbose = true
		h.owner = alice.guid
		teleportHouseScenarioPlayer(t, g, alice, pos(110, 105, 7))
		tile := g.Map.TileAt(pos(111, 106, 7))
		coin := placeItem(t, g, tile.pos, goldCoin)
		depotCoins := func() uint64 { return g.getMoney(cyl{c: alice.depot(h.townID)}) }
		tileCoins := func() int {
			n := 0
			for _, it := range tile.Items() {
				if it.ID == goldCoin {
					n++
				}
			}
			return n
		}
		var during int
		store.onTransfer = func(persist.TransferBatch) { during = len(cl["Alice"].events()) }
		store.decide = func(persist.TransferBatch) persist.WorldSaveOutcome { return persist.WorldSaveRolledBack }
		before := len(cl["Alice"].events())
		if h.SetOwnerEx(0, true) {
			t.Fatal("a rolled back transfer reported success")
		}
		if during != before || len(cl["Alice"].events()) != before {
			t.Errorf("packets leaked before or after the rollback: %v", cl["Alice"].events()[before:])
		}
		if tileCoins() != 1 || depotCoins() != 0 || h.owner != alice.guid || coin.tile != tile {
			t.Error("rollback did not restore the house and the depot")
		}
		store.decide = nil
		if !h.SetOwnerEx(0, true) {
			t.Fatal("the transfer should commit")
		}
		if during != before {
			t.Errorf("packets reached the client before the commit: %v", cl["Alice"].events()[before:during])
		}
		if len(cl["Alice"].events()) == before {
			t.Error("effects were not published after the commit")
		}
		if tileCoins() != 0 || depotCoins() != 1 || h.owner != 0 {
			t.Error("the committed transfer did not move the coin to the depot")
		}
	})
}

// Moving an item between owners joins them until a save covers both.
func TestDurableLinks(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		bag := giveBackpackWithItems(t, g, alice)
		bobBag := giveBackpackWithItems(t, g, bob)
		coin := placeItem(t, g, pos(111, 106, 7), goldCoin)
		if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(pos(111, 106, 7))}, cyl{c: bag}, coin, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
			t.Fatalf("move to the bag: %v", rv)
		}
		batch, _ := g.snapshotWorld(true)
		for _, rec := range batch.Players {
			wantFull := rec.GUID == alice.guid
			if (rec.Mode == persist.PlayerSaveFull) != wantFull {
				t.Errorf("player %d mode %d in a shallow save, linked=%t", rec.GUID, rec.Mode, wantFull)
			}
		}
		if outcome := g.storeOwners(1, alice.transferRecord(false)); outcome != persist.WorldSaveCommitted {
			t.Fatalf("player save: %s", outcome)
		}
		last := store.batches[len(store.batches)-1]
		if len(last.Houses) != 1 || last.Houses[0].ID != h.id || last.Players[0].Record.Mode != persist.PlayerSaveFull {
			t.Errorf("a linked player was saved without its house: %d houses", len(last.Houses))
		}
		if len(g.saves.durable.links.edges) != 0 {
			t.Error("a committed batch kept the links it covered")
		}

		// An owner that does not save is frozen: nothing moves between it and a durable owner.
		bob.saving = false
		item := mustItem(t, g, goldCoin, 1)
		bobBag.internalAddThing(item)
		if rv, _ := g.internalMoveItem(nil, cyl{c: bobBag}, cyl{t: g.Map.TileAt(pos(111, 106, 7))}, item, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOTPOSSIBLE {
			t.Errorf("a frozen player moved an item to a durable house: %v", rv)
		}
	})
}

type durableSnapshotReaders struct {
	*recordingTransferStore
	tilesErr    error
	legacy      map[position.Position]uint32
	legacyItems []persist.TileItemRow
	nameErr     error
}

func (r *durableSnapshotReaders) ReadHouseData(uint32) ([]persist.HouseBlob, bool, error) {
	return nil, false, nil
}
func (r *durableSnapshotReaders) ReadHouseTiles(uint32, uint32) ([]persist.TileRow, bool, error) {
	return nil, false, r.tilesErr
}
func (r *durableSnapshotReaders) ReadHouseTileItems(uint32, uint32) (persist.HouseTileSnapshot, bool, error) {
	return persist.HouseTileSnapshot{}, false, r.tilesErr
}
func (r *durableSnapshotReaders) ReadLegacyTileAt(_ uint32, at position.Position) (uint32, bool, error) {
	id, ok := r.legacy[at]
	return id, ok, nil
}
func (r *durableSnapshotReaders) ReadTileItems(uint32, uint32) ([]persist.TileItemRow, bool, error) {
	return r.legacyItems, len(r.legacyItems) != 0, nil
}
func (r *durableSnapshotReaders) ReadPlayer(name string, preLoad bool) (persist.PlayerRecord, bool, error) {
	rec, ok := r.LoadPlayer(name, preLoad)
	return rec, ok, nil
}
func (r *durableSnapshotReaders) ReadNameByGUID(guid uint32, multiworld bool) (string, bool, error) {
	if r.nameErr != nil {
		return "", false, r.nameErr
	}
	name, ok := r.GetNameByGUID(guid, multiworld)
	return name, ok, nil
}
func (r *durableSnapshotReaders) ReadGuildOwner(uint32) (uint32, bool, error) { return 0, false, nil }

// An incomplete load keeps the stored rows and freezes the house.
func TestQuarantineKeepsStoredRows(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	readers := &durableSnapshotReaders{recordingTransferStore: newDurableSaveStore(s, hs), tilesErr: errors.New("injected read failure")}
	s.must(func() {
		g := s.g
		g.SetPersistence(readers)
		h.owner = 3
		g.LoadHouseItems()
		if !h.quarantined {
			t.Fatal("a read error did not quarantine the house")
		}
		batch, _ := g.snapshotWorld(false)
		if len(batch.PreserveHouses) != 1 || batch.PreserveHouses[0].ID != h.id || len(batch.PreserveHouses[0].Positions) != 4 ||
			len(batch.Tiles) != 0 || slices.ContainsFunc(batch.Houses, func(r persist.HouseRecord) bool { return r.ID == h.id }) {
			t.Errorf("save did not preserve the quarantined house: %+v", batch.PreserveHouses)
		}
		if h.SetOwnerEx(0, true) || h.clean() || h.owner != 3 {
			t.Error("a quarantined house accepted a transfer")
		}
		coin := mustItem(t, g, goldCoin, 1)
		alice := s.pl("Alice")
		bag := giveBackpackWithItems(t, g, alice, coin)
		if rv, _ := g.internalMoveItem(nil, cyl{c: bag}, cyl{t: g.Map.TileAt(pos(111, 106, 7))}, coin, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOTPOSSIBLE {
			t.Errorf("an item entered a quarantined house: %v", rv)
		}
		if len(readers.batches) != 0 {
			t.Error("a refused transfer reached the store")
		}
	})
}

// Legacy rows without a house are consumed by exactly the first write of the house.
func TestLegacyRowsAreConsumedOnce(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	readers := &durableSnapshotReaders{recordingTransferStore: newDurableSaveStore(s, hs), legacy: map[position.Position]uint32{pos(111, 106, 7): 9},
		legacyItems: []persist.TileItemRow{{SID: 1, ItemType: goldCoin, Count: 5}}}
	s.must(func() {
		g := s.g
		g.SetPersistence(readers)
		g.LoadHouseItems()
		if h.quarantined || h.legacyTiles[9] != pos(111, 106, 7) {
			t.Fatalf("legacy row not remembered: %v", h.legacyTiles)
		}
		if th := g.houseTransfer(h); th.LegacyTileIDs[9] != pos(111, 106, 7) {
			t.Errorf("the transfer does not carry the legacy row: %v", th.LegacyTileIDs)
		}
		if !h.clean() {
			t.Fatal("clean failed")
		}
		if h.legacyTiles != nil || readers.houseBatch(h.id).LegacyTileIDs[9] != pos(111, 106, 7) {
			t.Error("the first commit did not consume the legacy row")
		}
	})
}

// A move after the cut of a save keeps the link, even between owners that were already joined.
func TestLinkRenewedAfterTheCutSurvives(t *testing.T) {
	var l durableLinks
	player, house := durableKey{id: 1}, durableKey{house: true, id: 1}
	other, neighbor := durableKey{id: 2}, durableKey{id: 3}
	covered := map[durableKey]bool{player: true, house: true, other: true, neighbor: true}
	l.union(other, neighbor)
	l.union(player, house)
	cut := l.epoch
	l.union(house, player)
	if len(l.edges) != 2 {
		t.Fatalf("renewing a reversed pair changed the number of edges: %d", len(l.edges))
	}
	l.release(covered, cut)
	if len(l.component(player)) != 2 || len(l.edges) != 1 {
		t.Fatalf("the link renewed after the cut was released: %d edges", len(l.edges))
	}
	l.union(house, player)
	if len(l.edges) != 1 || l.edges[0].epoch != l.epoch {
		t.Fatal("renewing a compacted edge did not update its epoch")
	}
	l.release(covered, l.epoch)
	if len(l.edges) != 0 || len(l.component(player)) != 1 {
		t.Error("a later save did not release the covered link")
	}
	if l.edgeIndex != nil {
		t.Error("releasing all links kept the edge index")
	}
	l.union(player, house)
	if len(l.edges) != 1 {
		t.Error("a released pair could not be linked again")
	}
}

// An exchange against an occupied slot checks the owners before it swaps anything.
func TestExchangeRefusedBeforeSwap(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*House, *Player)
	}{
		"quarantined house": {func(h *House, _ *Player) { h.quarantined = true }},
		"frozen player":     {func(_ *House, p *Player) { p.saving = false }},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			store := newDurableSaveStore(s, hs)
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				h.owner = alice.guid
				from := pos(111, 106, 7)
				sword := placeItem(t, g, from, 2376)
				shield := equip(t, g, alice, SLOT_LEFT, 2512, 1)
				tc.prepare(h, alice)
				rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(from)}, cyl{p: alice}, sword, int32(SLOT_LEFT), 1, 0)
				if rv != enums.RET_NOTPOSSIBLE {
					t.Errorf("exchange = %v, want RET_NOTPOSSIBLE", rv)
				}
				if alice.inventory[SLOT_LEFT] != shield || shield.tile != nil || sword.tile != g.Map.TileAt(from) {
					t.Error("the swap moved an item before the refusal")
				}
				if len(store.batches) != 0 || len(g.saves.durable.links.edges) != 0 {
					t.Error("a refused exchange left links or commits")
				}
			})
		})
	}
}

// When both owners are durable the exchange links them.
func TestExchangeLinksOwners(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		h.owner = alice.guid
		from := pos(111, 106, 7)
		sword := placeItem(t, g, from, 2376)
		equip(t, g, alice, SLOT_LEFT, 2512, 1)
		if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(from)}, cyl{p: alice}, sword, int32(SLOT_LEFT), 1, 0); rv != enums.RET_NOERROR {
			t.Fatalf("exchange = %v", rv)
		}
		if !g.linkedOwners()[durableKey{id: alice.guid}] || !g.linkedOwners()[durableKey{house: true, id: h.id}] {
			t.Errorf("the exchange left no link between the player and the house: %v", g.linkedOwners())
		}
	})
}

// A player that stops saving closes its links first, so the logout still completes.
func TestSwitchSavingClosesLinks(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		h.owner = alice.guid
		bag := giveBackpackWithItems(t, g, alice)
		from := pos(111, 106, 7)
		coin := placeItem(t, g, from, goldCoin)
		if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(from)}, cyl{c: bag}, coin, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
			t.Fatalf("move to the bag: %v", rv)
		}
		store.decide = func(persist.TransferBatch) persist.WorldSaveOutcome { return persist.WorldSaveRolledBack }
		alice.SwitchSaving()
		if !alice.saving || len(g.saves.durable.links.edges) == 0 {
			t.Error("the switch went through although the linked owners could not be stored")
		}
		store.decide = nil
		store.batches = nil
		alice.SwitchSaving()
		if alice.saving || len(g.saves.durable.links.edges) != 0 {
			t.Errorf("saving=%t, links=%d after a stored switch", alice.saving, len(g.saves.durable.links.edges))
		}
		if len(store.batches) != 1 || len(store.batches[0].Houses) != 1 || store.batches[0].Players[0].Record.Mode != persist.PlayerSaveFull {
			t.Errorf("the switch did not store the player with its house: %d commits", len(store.batches))
		}
		store.batches = nil
		if !alice.saveForLogout() && store.batches == nil {
			t.Error("a frozen player without links cannot log out")
		}
		if len(store.batches) != 1 || len(store.batches[0].Houses) != 0 || !hasPlayer(store.batches[0], alice.guid) {
			t.Errorf("the logout batch has %d houses, want a lone player", len(store.batches[0].Houses))
		}
	})
}

func newFrozenSaveScenario(t *testing.T) (*scenario, db.Source, testStore, *recClient) {
	t.Helper()
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	d, store := newTradeSQLiteStore(t)
	s.must(func() {
		s.g.SetPersistence(store)
		s.g.saves.transfer = fixtureTransfer(d, false, false)
	})
	return s, d, store, clients["Alice"]
}

func TestDeathRollbackKeepsOrphanLinks(t *testing.T) {
	orphanLinkScenario(t, func(g *Game, p *Player) { g.removeCreatureDeath(p) })
}

func TestCrashRecoveryHouseToBackpackShallowSave(t *testing.T) {
	sweepCrashes(t, crashHouseToBackpack(func(g *Game, _ *Player) {
		_ = g.saveWorldNow(true) // a crash point makes it fail; the stored rows are what counts
	}))
}

func TestCrashRecoveryHouseToBackpackLogout(t *testing.T) {
	sweepCrashes(t, crashHouseToBackpack(func(_ *Game, p *Player) { p.saveForLogout() }))
}

func TestCrashRecoveryHouseToBackpackDeath(t *testing.T) {
	sweepCrashes(t, crashHouseToBackpack(func(g *Game, p *Player) { g.removeCreatureDeath(p) }))
}

const durableFuzzOwners = 4

// The oracle keeps link generations in an adjacency matrix and computes reachability by scanning edges.
type durableFuzzGraph [durableFuzzOwners][durableFuzzOwners]uint64

func (graph *durableFuzzGraph) component(owner int) uint8 {
	members := uint8(1 << owner)
	for previous := uint8(0); previous != members; {
		previous = members
		for a := range graph {
			for b := a + 1; b < durableFuzzOwners; b++ {
				pair := uint8(1<<a | 1<<b)
				if graph[a][b] != 0 && members&pair != 0 {
					members |= pair
				}
			}
		}
	}
	return members
}

func (graph *durableFuzzGraph) release(covered uint8, cut uint64) {
	for a := range graph {
		for b := a + 1; b < durableFuzzOwners; b++ {
			pair := uint8(1<<a | 1<<b)
			if covered&pair == pair && graph[a][b] <= cut {
				graph[a][b] = 0
			}
		}
	}
}

func (graph *durableFuzzGraph) check(t *testing.T, step int, links *durableLinks, keys [durableFuzzOwners]durableKey, epoch uint64) {
	t.Helper()
	edgeCount := 0
	for a := range keys {
		for b := a + 1; b < len(keys); b++ {
			want := graph[a][b]
			index, exists := links.edgeIndex[durablePair{keys[a], keys[b]}]
			if want == 0 {
				if exists {
					t.Fatalf("step %d: unexpected link %d–%d", step, a, b)
				}
				continue
			}
			edgeCount++
			if !exists || index < 0 || index >= len(links.edges) {
				t.Fatalf("step %d: link %d–%d has no valid index", step, a, b)
			}
			edge := links.edges[index]
			if edge.epoch != want || !(edge.a == keys[a] && edge.b == keys[b] || edge.a == keys[b] && edge.b == keys[a]) {
				t.Fatalf("step %d: link %d–%d indexed as %+v, want generation %d", step, a, b, edge, want)
			}
		}
		var got uint8
		component := links.component(keys[a])
		for _, member := range component {
			i := slices.Index(keys[:], member)
			if i < 0 {
				t.Fatalf("step %d: unexpected component member %+v", step, member)
			}
			got |= 1 << i
		}
		if want := graph.component(a); got != want || len(component) != bits.OnesCount8(want) {
			t.Fatalf("step %d: owner %d component = %04b (%d members), want %04b", step, a, got, len(component), want)
		}
	}
	if links.epoch != epoch || len(links.edges) != edgeCount || len(links.edgeIndex) != edgeCount {
		t.Fatalf("step %d: links have generation %d, %d edges and %d index entries; want %d, %d and %d",
			step, links.epoch, len(links.edges), len(links.edgeIndex), epoch, edgeCount, edgeCount)
	}
}

func FuzzDurableLinksAcrossTransferOutcomes(f *testing.F) {
	// Three-byte actions select the operation, the participants, and the amount or coverage mask.
	f.Add([]byte{0, 4, 0, 2, 0, 0, 0, 1, 0, 3, 0, 3, 4, 4, 7})
	f.Add([]byte{0, 4, 0, 0, 9, 0, 0, 14, 0, 12, 4, 50, 4, 4, 50})
	f.Add([]byte{0, 4, 0, 0, 14, 0, 4, 4, 255, 5, 4, 0, 1, 2, 0, 4, 4, 25})
	f.Fuzz(func(t *testing.T, ops []byte) {
		g, alice, bob := newLinkedBankTransferPlayers(t, 0)
		g.log = slog.New(slog.NewTextHandler(io.Discard, nil))
		store := g.Players.(*fakeStore)
		players := [durableFuzzOwners]*Player{alice, bob}
		for i, name := range []string{"Carol", "Dave"} {
			p := g.newPlayer(name, nil)
			p.guid = uint32(i + 3)
			p.setID()
			g.creatures[p.id] = &p.Creature
			p.addList()
			p.SetBalance(uint64(i+3) * 100)
			players[i+2] = p
		}

		var keys [durableFuzzOwners]durableKey
		var balances, stored [durableFuzzOwners]uint64
		for i, p := range players {
			keys[i], balances[i] = durableKey{id: p.guid}, p.Balance()
		}

		links := &g.saves.durable.links
		var graph durableFuzzGraph
		var epoch, cut, writes uint64
		saves := 0
		for step := 0; step < min(len(ops)/3, 32); step++ {
			op, pair, arg := ops[3*step], ops[3*step+1], ops[3*step+2]
			from, to := int(pair&3), int(pair>>2&3)
			switch op & 7 {
			case 0:
				if from != to {
					epoch++
					graph[min(from, to)][max(from, to)] = epoch
					links.union(keys[from], keys[to])
				}
			case 1:
				// Edges leave only in release. keepOrphan advances the generation
				// when this owner still has a link or a debt, and it does not cut them.
				key := keys[from]
				if _, linked := links.parent[key]; linked || g.saves.durable.debt[key] != 0 {
					epoch++
					links.epoch++
				}
			case 2:
				cut = epoch
			case 3:
				covered := make(map[durableKey]bool)
				for i, key := range keys {
					if arg&(1<<i) != 0 {
						covered[key] = true
					}
				}
				graph.release(arg, cut)
				links.release(covered, cut)
			default:
				amount := uint64(arg)
				switch op & 7 {
				case 5:
					amount = balances[from]
				case 6:
					amount = balances[from] + 1
				case 7:
					amount = math.MaxUint64
				}
				accepted := amount <= balances[from]
				attemptsWrite := accepted && from != to && amount != 0
				rollback := attemptsWrite && op&8 != 0
				if rollback {
					store.failSaves++
				}
				if want := accepted && !rollback; players[from].TransferMoneyTo(players[to].Name(), amount) != want {
					t.Fatalf("step %d: transfer %d from %d to %d (rollback %t), want accepted %t", step, amount, from, to, rollback, want)
				}
				if attemptsWrite {
					writes++
				}
				if attemptsWrite && !rollback {
					balances[from] -= amount
					balances[to] += amount
					covered := graph.component(from) | graph.component(to)
					for i, balance := range balances {
						if covered&(1<<i) != 0 {
							stored[i] = balance
							saves++
						}
					}
					graph.release(covered, epoch)
				}
			}

			graph.check(t, step, links, keys, epoch)
			if g.saves.sequence != writes || store.saves != saves {
				t.Fatalf("step %d: %d writes and %d snapshots, want %d and %d", step, g.saves.sequence, store.saves, writes, saves)
			}
			for i, p := range players {
				if live, saved := p.Balance(), store.get(p.guid).Balance; live != balances[i] || saved != stored[i] {
					t.Fatalf("step %d: owner %d balances live=%d stored=%d, want live=%d stored=%d",
						step, i, live, saved, balances[i], stored[i])
				}
			}
		}
	})
}
