// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseSaveSelectiveDomains(t *testing.T) {
	g, coins := newHouseSaveFixture(t, 2)
	d := newAccountVIPFixture(t)
	for _, id := range []uint32{1, 2} {
		execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (?, 0, 'House')", id)
	}
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, world_id, owner, name) VALUES (1, 1, 99, 'Other world')")
	execWorldFixtureSQL(t, d, "INSERT INTO tiles (id, world_id, house_id, x, y, z) VALUES (0, 1, 1, 100, 100, 7)")
	execWorldFixtureSQL(t, d, "INSERT INTO tile_items (tile_id, world_id, sid, itemtype, count, attributes) VALUES (0, 1, 1, ?, 42, X'')", goldCoin)

	store := persist.New(d, persist.Config{})
	g.SetPersistence(store)
	spy := &houseSaveSQLSource{ContextSource: d}
	g.SetWorldSaveWriter(persist.NewWorldSaveWriter(spy, persist.Config{}), nil)
	save := func(wantMeta, wantItems bool) {
		t.Helper()
		spy.meta, spy.items = 0, 0
		if err := g.saveWorldNow(false); err != nil {
			t.Fatal(err)
		}
		if (spy.meta != 0) != wantMeta || (spy.items != 0) != wantItems {
			t.Fatalf("house SQL metadata=%d, items=%d. Expected writes metadata=%t, items=%t", spy.meta, spy.items, wantMeta, wantItems)
		}
	}
	g.Houses.Get(1, false).guestList.raw = "Guest"
	save(true, true)
	saved := g.Houses.Get(1, false).lastSaved
	save(false, false)

	h := g.Houses.Get(1, false)
	h.guestList.raw = ""
	save(true, false)
	if h.lastSaved.metaHash == saved.metaHash || h.lastSaved.itemsHash != saved.itemsHash {
		t.Fatal("access list change did not update only the metadata digest")
	}
	if lists, err := store.ReadAllHouseLists(0); err != nil || len(lists[h.id]) != 0 {
		t.Fatalf("deleted house list was retained: %v, %v", lists[h.id], err)
	}

	coins[0].SetItemCount(17)
	if !h.tiles[0].removeItem(coins[0]) {
		t.Fatal("could not move the stack to the second house")
	}
	other := g.Houses.Get(2, false)
	other.tiles[0].InternalAddItem(coins[0])
	batch, owners := g.snapshotWorld(false)
	if len(batch.Houses) != 0 || len(batch.HouseItemUpdates.Houses) != 2 ||
		!owners.keys[durableKey{house: true, id: h.id}] || !owners.keys[durableKey{house: true, id: other.id}] ||
		len(batch.Tiles)+len(batch.TileItems)+len(batch.HouseBlobs) != 0 {
		t.Fatal("moving an item did not select both item images independently of their metadata")
	}
	save(false, true)
	save(false, false)
	rows, found, err := store.ReadHouseTiles(0, h.id)
	if err != nil || found || len(rows) != 0 {
		t.Fatalf("empty image did not clear the house tiles: %v, %v", rows, err)
	}
	otherStore := persist.New(d, persist.Config{WorldID: 1})
	rows, ok := otherStore.LoadHouseTiles(1, h.id)
	if !ok || len(rows) != 1 {
		t.Fatalf("another world's house was modified: %v", rows)
	}
	items, ok := otherStore.LoadTileItems(1, rows[0].ID)
	if !ok || len(items) != 1 || items[0].Count != 42 {
		t.Fatalf("another world's tile items were modified: %v", items)
	}
}

func TestHouseSaveConfirmsTheCut(t *testing.T) {
	g, coins := newHouseSaveFixture(t, 1)
	d := newAccountVIPFixture(t)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 0, 'House')")
	g.SetPersistence(persist.New(d, persist.Config{}))
	writer := persist.NewWorldSaveWriter(lostTransferCommit{ContextSource: d}, persist.Config{})

	batch, owners := g.snapshotWorld(false)
	h := g.Houses.Get(1, false)
	coins[0].SetItemCount(12)
	if h.lastSaved.valid != 0 || batch.HouseItemUpdates.Houses[0].Items.TileItems[0].Count != 1 {
		t.Fatal("uncommitted cut was sealed or live mutation changed the writer image")
	}
	result := writer.SaveWorld(t.Context(), batch)
	if result.Outcome != persist.WorldSaveCommitted || result.Timings[persist.SavePhaseReconcile].Runs == 0 {
		t.Fatalf("commit marker did not reconcile the transaction: %+v", result)
	}
	if err := completeHouseSave(g, batch, owners, result); err != nil {
		t.Fatal(err)
	}
	delta, _ := g.snapshotWorld(false)
	if len(delta.Houses) != 0 || len(delta.HouseItemUpdates.Houses) != 1 ||
		delta.HouseItemUpdates.Houses[0].Items.TileItems[0].Count != 12 {
		t.Fatal("settlement used live items in place of the committed cut")
	}
}

func TestHouseSaveRejectsStaleGeneration(t *testing.T) {
	g, _ := newHouseSaveFixture(t, 1)
	h := g.Houses.Get(1, false)
	at := h.tiles[0].pos
	h.legacyTiles = map[uint32]position.Position{7: at}
	stale, owners := g.snapshotWorld(false)
	update := stale.HouseItemUpdates.Houses[0]
	if update.LegacyTileIDs[7] != at {
		t.Fatal("relational migration was not included")
	}
	h.ApplyState(persist.HouseState{ID: h.id, Clear: true})
	h.legacyTiles[8] = at
	delete(h.legacyTiles, 7)
	if update.LegacyTileIDs[7] != at || update.LegacyTileIDs[8] != (position.Position{}) {
		t.Fatal("writer shares the live legacy tile map")
	}
	if err := completeHouseSave(g, stale, owners, transferResult(stale.ID, true)); err != nil {
		t.Fatal(err)
	}
	if h.lastSaved.valid != 0 || h.legacyTiles[8] != at {
		t.Fatal("settlement sealed or cleared legacy tiles from a newer generation")
	}
	batch, owners := g.snapshotWorld(false)
	if len(batch.Houses) != 0 || len(batch.HouseItemUpdates.Houses) != 1 {
		t.Fatal("pending house did not preserve metadata while writing items")
	}
	if err := completeHouseSave(g, batch, owners, transferResult(batch.ID, true)); err != nil {
		t.Fatal(err)
	}
	if h.lastSaved.valid != houseSaveItems || len(h.legacyTiles) != 0 {
		t.Fatal("pending house did not seal only items and retire the confirmed migration")
	}
	h.setPending(false)
	batch, _ = g.snapshotWorld(false)
	if len(batch.Houses) != 1 || len(batch.HouseItemUpdates.Houses) != 1 {
		t.Fatal("leaving pending did not invalidate both digests")
	}
	g.quarantine(h, errors.New("incomplete house load"))
	batch, owners = g.snapshotWorld(false)
	if len(batch.Houses) != 0 || len(batch.HouseItemUpdates.Houses) != 0 || len(batch.PreserveHouses) != 1 ||
		len(owners.houseCuts) != 0 || h.lastSaved.valid != 0 {
		t.Fatal("quarantined house was not preserved")
	}
}

func TestHouseSaveInvalidatesOnFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		outcome    persist.WorldSaveOutcome
		wantStop   bool
		wantResave bool
	}{
		{name: "rollback schedules a full retry", outcome: persist.WorldSaveRolledBack, wantResave: true},
		{name: "indeterminate commit stops persistence", outcome: persist.WorldSaveIndeterminate, wantStop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, coins := newHouseSaveFixture(t, 2)
			batch, owners := g.snapshotWorld(false)
			if err := completeHouseSave(g, batch, owners, transferResult(batch.ID, true)); err != nil {
				t.Fatal(err)
			}
			coins[0].SetItemCount(5)
			batch, owners = g.snapshotWorld(false)
			result := persist.WorldSaveResult{ID: batch.ID, Outcome: tc.outcome, Err: errors.New("injected write failure")}
			if err := completeHouseSave(g, batch, owners, result); err == nil {
				t.Fatal("save failure was suppressed")
			}
			for _, id := range g.Houses.IDs() {
				if g.Houses.Get(id, false).lastSaved.valid != 0 {
					t.Fatalf("house %d retained a digest after a failed world save", id)
				}
			}
			if tc.wantStop && (g.saves.failure == nil || g.curState() != GAMESTATE_SHUTDOWN) {
				t.Fatal("indeterminate save did not stop persistence")
			}
			if tc.wantResave {
				next, _ := g.snapshotWorld(false)
				if len(next.Houses) != 2 || len(next.HouseItemUpdates.Houses) != 2 {
					t.Fatal("rollback did not schedule full house images on retry")
				}
			}
		})
	}
}

func TestHouseSaveSelectsInitialScope(t *testing.T) {
	g, _ := newHouseSaveFixture(t, 2)
	batch, _ := g.snapshotWorld(false)
	if batch.WorldID != 0 || batch.HouseItems != persist.HouseItemsRelational ||
		len(batch.Houses) != 2 || len(batch.HouseItemUpdates.Houses) != 2 {
		t.Fatal("initial save did not select both domains in the default relational scope")
	}
}

func TestHouseSaveInvalidatesScope(t *testing.T) {
	const relational = "useHouseDataStorage = false"
	const binary = "useHouseDataStorage = true"
	const otherWorld = relational + "\nworldId = 2"
	for _, cfg := range []struct {
		name, from, to string
		world          int32
		format         persist.HouseItemsFormat
	}{
		{name: "relational to binary", from: relational, to: binary, format: persist.HouseItemsBinary},
		{name: "binary to relational", from: binary, to: relational, format: persist.HouseItemsRelational},
		{name: "default to world two", from: relational, to: otherWorld, world: 2, format: persist.HouseItemsRelational},
		{name: "world two to default", from: otherWorld, to: relational, format: persist.HouseItemsRelational},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			g, _ := newHouseSaveFixture(t, 2)
			g.Config = testConfig(t, cfg.from+"\n")
			before, owners := g.snapshotWorld(false)
			if err := completeHouseSave(g, before, owners, transferResult(before.ID, true)); err != nil {
				t.Fatal(err)
			}
			unchanged, _ := g.snapshotWorld(false)
			if len(unchanged.Houses) != 0 || len(unchanged.HouseItemUpdates.Houses) != 0 {
				t.Fatal("unchanged source scope did not omit both domains")
			}
			g.Config = testConfig(t, cfg.to+"\n")
			batch, _ := g.snapshotWorld(false)
			if batch.WorldID != cfg.world || batch.HouseItems != cfg.format ||
				len(batch.Houses) != 2 || len(batch.HouseItemUpdates.Houses) != 2 {
				t.Fatalf("effective scope change did not select both domains in world %d", cfg.world)
			}
			for i, update := range batch.HouseItemUpdates.Houses {
				id := uint32(i + 1)
				if batch.Houses[i].ID != id || update.ID != id || update.Items.Format != cfg.format {
					t.Fatalf("destination scope selected the wrong house or item format: %+v", update)
				}
			}
		})
	}
}

func TestHouseSaveInvalidatesOnlyTransferredHouse(t *testing.T) {
	g, _ := newHouseSaveFixture(t, 2)
	h := g.Houses.Get(1, false)
	other := g.Houses.Get(2, false)
	batch, owners := g.snapshotWorld(false)
	if err := completeHouseSave(g, batch, owners, transferResult(batch.ID, true)); err != nil {
		t.Fatal(err)
	}
	if h.lastSaved.valid != houseSaveMeta|houseSaveItems || other.lastSaved.valid != houseSaveMeta|houseSaveItems {
		t.Fatal("both houses must have both digests before transfer")
	}
	g.saves.transfer = newHouseStore(&fakeStore{})
	rec := h.record()
	if outcome := g.commitTransfer(persist.TransferBatch{Houses: []persist.TransferHouse{{ID: h.id, Record: &rec}}}); outcome != persist.WorldSaveCommitted {
		t.Fatalf("transfer did not commit: %s", outcome)
	}
	if h.lastSaved.valid != 0 || other.lastSaved.valid != houseSaveMeta|houseSaveItems {
		t.Fatal("transfer did not invalidate both domains of just the touched house")
	}
}

func TestHouseSaveSettlesDurableOwnersAcrossScopeChange(t *testing.T) {
	g, _ := newHouseSaveFixture(t, 1)
	h := g.Houses.Get(1, false)
	house := durableKey{house: true, id: h.id}
	covered, omitted, renewed := durableKey{id: 42}, durableKey{id: 43}, durableKey{id: 45}
	omittedPeer, renewedPeer := durableKey{id: 44}, durableKey{id: 46}
	d := &g.saves.durable
	d.debt = make(map[durableKey]uint64)
	d.orphans = make(map[uint32]orphanRecord)
	keep := func(key durableKey, saving bool) {
		d.debt[key] = d.links.epoch
		d.orphans[key.id] = orphanRecord{
			tp:    persist.TransferPlayer{Record: persist.PlayerRecord{GUID: key.id, Saving: saving, Mode: persist.PlayerSaveFull}},
			epoch: d.links.epoch,
		}
	}
	d.links.union(covered, house)
	keep(covered, true)
	d.links.union(omitted, omittedPeer)
	keep(omitted, false)
	d.links.union(renewed, renewedPeer)
	keep(renewed, true)
	keep(renewedPeer, true)
	batch, owners := g.snapshotWorld(false)
	if !owners.keys[covered] || !owners.keys[house] || len(owners.houseCuts) != 1 {
		t.Fatal("cut did not include the player and house item writes")
	}
	if wrote, present := owners.keys[omitted]; !present || wrote || !owners.keys[renewed] || !owners.keys[renewedPeer] {
		t.Fatal("cut did not distinguish the omitted and renewed player items")
	}
	d.links.union(renewed, renewedPeer)
	keep(renewed, true)
	wantDebt := map[durableKey]uint64{omitted: d.debt[omitted], renewed: d.debt[renewed]}
	wantOrphans := map[uint32]uint64{omitted.id: d.orphans[omitted.id].epoch, renewed.id: d.orphans[renewed.id].epoch}
	wantEdges := []durableEdge{{omitted, omittedPeer, wantDebt[omitted]}, {renewed, renewedPeer, wantDebt[renewed]}}
	g.Config = testConfig(t, "worldId = 2\n")
	if err := completeHouseSave(g, batch, owners, transferResult(batch.ID, true)); err != nil {
		t.Fatal(err)
	}
	_, linked := d.links.edgeIndex[orderedDurablePair(covered, house)]
	_, indebted := d.debt[covered]
	_, orphaned := d.orphans[covered.id]
	if linked || indebted || orphaned {
		t.Fatal("world change kept the committed durable link, debt, or orphan")
	}
	if !slices.Equal(d.links.edges, wantEdges) || !maps.Equal(d.debt, wantDebt) ||
		!maps.EqualFunc(d.orphans, wantOrphans, func(orphan orphanRecord, epoch uint64) bool { return orphan.epoch == epoch }) {
		t.Fatal("old world commit did not preserve exactly the omitted and renewed durable state")
	}
	if h.lastSaved.valid != 0 {
		t.Fatal("committed house digest from the old world was sealed")
	}
	next, nextOwners := g.snapshotWorld(false)
	if next.WorldID != 2 || len(next.Houses) != 1 || next.Houses[0].ID != h.id ||
		len(next.HouseItemUpdates.Houses) != 1 || next.HouseItemUpdates.Houses[0].ID != h.id {
		t.Fatal("first cut in the new world did not select both domains")
	}
	if err := completeHouseSave(g, next, nextOwners, transferResult(next.ID, true)); err != nil {
		t.Fatal(err)
	}
	if h.lastSaved.valid != houseSaveMeta|houseSaveItems {
		t.Fatal("new world commit did not seal both house digests")
	}
	unchanged, _ := g.snapshotWorld(false)
	if len(unchanged.Houses) != 0 || len(unchanged.HouseItemUpdates.Houses) != 0 {
		t.Fatal("unchanged house in the new world did not omit both domains")
	}
}

func TestHouseSaveTransferConsumesOnlyCapturedLegacyRows(t *testing.T) {
	for _, tc := range []struct {
		name      string
		format    persist.HouseItemsFormat
		captured  bool
		tileBased bool
		rollback  bool
		wantKeep  bool
	}{
		{name: "relational migration", format: persist.HouseItemsRelational, captured: true},
		{name: "relational without migration", format: persist.HouseItemsRelational, wantKeep: true},
		{name: "binary house blob", format: persist.HouseItemsBinary, wantKeep: true},
		{name: "binary tile blobs", format: persist.HouseItemsBinary, tileBased: true, wantKeep: true},
		{name: "disabled", format: persist.HouseItemsDisabled, wantKeep: true},
		{name: "relational rollback", format: persist.HouseItemsRelational, captured: true, rollback: true, wantKeep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := newHouseSaveFixture(t, 1)
			h := g.Houses.Get(1, false)
			at := h.tiles[0].pos
			d := newAccountVIPFixture(t)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (0, 0, 'Legacy'), (1, 0, 'House')")
			execWorldFixtureSQL(t, d, "INSERT INTO tiles (id, world_id, house_id, x, y, z) VALUES (7, 0, 0, ?, ?, ?)", at.X, at.Y, at.Z)
			execWorldFixtureSQL(t, d, "INSERT INTO tile_items (tile_id, world_id, sid, itemtype, count, attributes) VALUES (7, 0, 1, ?, 9, X'')", goldCoin)
			if tc.tileBased {
				execWorldFixtureSQL(t, d, "CREATE TABLE tile_store (house_id INTEGER, world_id INTEGER, data BLOB NOT NULL)")
			}
			cfg := persist.Config{TileBasedHouseStorage: tc.tileBased}
			g.SetPersistence(persist.New(d, cfg))
			g.SetWorldSaveWriter(persist.NewWorldSaveWriter(d, cfg), nil)
			if tc.format == persist.HouseItemsBinary {
				g.Config = testConfig(t, "useHouseDataStorage = true\n")
			}
			if tc.format == persist.HouseItemsDisabled {
				g.HouseRecords = nil
			}
			wantOutcome := persist.WorldSaveCommitted
			if tc.rollback {
				execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_tiles BEFORE INSERT ON tile_items BEGIN SELECT RAISE(ABORT, 'tile write rejected'); END")
				wantOutcome = persist.WorldSaveRolledBack
			}

			h.legacyTiles = map[uint32]position.Position{7: at}
			before := maps.Clone(h.legacyTiles)
			outcome, err := g.durable(func(*stage) (persist.TransferBatch, error) {
				th := g.houseTransfer(h)
				if !tc.captured {
					th.LegacyTileIDs = nil
				}
				if th.Items.Format != tc.format || (len(th.LegacyTileIDs) != 0) != tc.captured {
					t.Fatalf("unexpected house transfer image: %+v", th)
				}
				th.ClearOnly = true
				return persist.TransferBatch{Houses: []persist.TransferHouse{th}}, nil
			})
			if err != nil || outcome != wantOutcome {
				t.Fatalf("house transfer = %s, %v, want %s", outcome, err, wantOutcome)
			}
			if tc.wantKeep && !maps.Equal(h.legacyTiles, before) || !tc.wantKeep && len(h.legacyTiles) != 0 {
				t.Fatalf("legacy tiles after transfer = %v, want preserved = %t", h.legacyTiles, tc.wantKeep)
			}
		})
	}
}

func TestHouseSaveDigestEncoding(t *testing.T) {
	meta := persist.HouseRecord{ID: 5, Owner: 4, Warnings: 3, Paid: -2, LastWarning: -1,
		Lists: []persist.HouseAccessList{{ListID: 7, Text: "x\x00"}}}
	metaBytes := encodeHouseMeta(nil, meta)
	if !bytes.HasPrefix(metaBytes, []byte("OTZ/house-save/meta/v1\x00")) {
		t.Fatalf("metadata digest has the wrong prefix: %x", metaBytes)
	}
	encoded := hex.EncodeToString(metaBytes)
	const wantMeta = "4f545a2f686f7573652d736176652f6d6574612f763100050000000400000003000000feffffffffffffffffffffffffffffff01000000000000000700000002000000000000007800"
	if encoded != wantMeta {
		t.Fatalf("metadata encoding = %s, want %s", encoded, wantMeta)
	}

	items := persist.TransferHouseItems{
		Format: persist.HouseItemsRelational,
		Tiles:  []persist.TileRow{{ID: 200, HouseID: 8, Pos: position.New(0x1234, 0x5678, 0x9ABC)}},
		TileItems: []persist.TileItemRow{
			{TileID: 200, SID: 1, ItemType: 1988, Count: 1},
			{TileID: 200, SID: 2, PID: 1, ItemType: 2148, Count: 2, Attrs: []byte{0, 255}},
		},
	}
	baseline := encodeHouseItems(nil, houseRows, items)
	if !bytes.HasPrefix(baseline, []byte("OTZ/house-save/items/v1\x00")) {
		t.Fatalf("item digest has the wrong prefix: %x", baseline)
	}
	items.Tiles[0].ID, items.Tiles[0].HouseID = 123, 9
	items.TileItems[0].TileID, items.TileItems[1].TileID = 123, 123
	if !slices.Equal(baseline, encodeHouseItems(nil, houseRows, items)) {
		t.Fatal("SQL IDs entered the item digest")
	}
	items.TileItems[1].PID = 0
	if slices.Equal(baseline, encodeHouseItems(nil, houseRows, items)) {
		t.Fatal("container membership did not change the item digest")
	}
	items.TileItems[1].PID = 1
	items.TileItems[0], items.TileItems[1] = items.TileItems[1], items.TileItems[0]
	if slices.Equal(baseline, encodeHouseItems(nil, houseRows, items)) {
		t.Fatal("item order did not change the item digest")
	}
	items = persist.TransferHouseItems{Format: persist.HouseItemsBinary}
	if slices.Equal(encodeHouseItems(nil, houseBlob, items), encodeHouseItems(nil, houseTileBlobs, items)) {
		t.Fatal("empty binary formats share the same encoded digest")
	}
}

func completeHouseSave(g *Game, batch persist.WorldSaveBatch, owners savedOwners, result persist.WorldSaveResult) error {
	now := time.Now()
	job := &saveJob{done: make(chan struct{}), id: batch.ID, format: batch.HouseItems, owners: owners,
		start: now, cut: now, ready: now, request: saveRequest{accepted: now}, result: result}
	close(job.done)
	return g.finishWorldSave(job, false)
}

func saveItems(tileID, houseID uint32, t *Tile) (persist.TileRow, []persist.TileItemRow, bool) {
	rows := appendTileItems(nil, tileID, t)
	if len(rows) == 0 {
		return persist.TileRow{}, nil, false
	}
	return persist.TileRow{ID: tileID, HouseID: houseID, Pos: t.pos}, rows, true
}
