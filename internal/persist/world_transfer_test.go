// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func transferCoinBatch(from, to uint64) TransferBatch {
	return TransferBatch{ID: 9, Players: []TransferPlayer{
		{Record: PlayerRecord{GUID: 100, AccountID: 10, Saving: true, Balance: from}},
		{Record: PlayerRecord{GUID: 101, AccountID: 10, Saving: true, Balance: to}},
	}}
}

func TestWorldTransferHouseRescue(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, storage := range []struct {
			name   string
			format HouseItemsFormat
		}{
			{name: "binary", format: HouseItemsBinary},
			{name: "relational", format: HouseItemsRelational},
		} {
			t.Run(storage.name, func(t *testing.T) {
				for _, tc := range []struct {
					name          string
					outcome       WorldSaveOutcome
					stage         WorldSaveStage
					disableOwner  bool
					failWrite     bool
					loseCommit    bool
					didCommit     bool
					failReconcile bool
				}{
					{name: "destination unavailable", outcome: WorldSaveRolledBack, stage: WorldSavePlayers, disableOwner: true},
					{name: "write fails after depot update", outcome: WorldSaveRolledBack, stage: WorldSaveMarker, failWrite: true},
					{name: "lost commit response reconciled", outcome: WorldSaveCommitted, stage: WorldSaveCommit, loseCommit: true, didCommit: true},
					{name: "unconfirmed rollback", outcome: WorldSaveIndeterminate, stage: WorldSaveCommit, loseCommit: true, failReconcile: true},
					{name: "unconfirmed commit", outcome: WorldSaveIndeterminate, stage: WorldSaveCommit, loseCommit: true, didCommit: true, failReconcile: true},
				} {
					t.Run(tc.name, func(t *testing.T) {
						d := worldSaveFixture(t, env)
						w := NewWorldSaveWriter(d, Config{})
						after := seedHouseRescue(t, d, storage.format)
						batch := newHouseRescue(t, w, storage.format, nil, after)
						neighbor := loadRescueHouse(t, w, 0, 2, storage.format, nil)
						otherWorld := loadRescueHouse(t, w, 1, 1, storage.format, nil)
						fault := errors.New("lost database response")
						src := &worldSaveSource{ContextSource: d,
							begin: func(_ context.Context, attempt int) error {
								if attempt == 2 && tc.failReconcile {
									return fault
								}
								return nil
							},
							exec: func(_ int, query string, _ db.Tx) error {
								if tc.failWrite && strings.HasPrefix(query, "UPDATE `world_save_commits`") {
									return fault
								}
								return nil
							},
							end: func(tx db.Tx) error {
								if !tc.loseCommit {
									return tx.Commit()
								}
								if tc.didCommit {
									if err := tx.Commit(); err != nil {
										t.Fatal(err)
									}
								}
								return fault
							},
						}
						wantErr := fault
						if tc.disableOwner {
							mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
							wantErr = ErrHouseRentChanged
						}
						got := NewWorldSaveWriter(src, Config{}).Transfer(t.Context(), batch)
						if got.Outcome != tc.outcome || got.Stage != tc.stage || !errors.Is(got.Err, wantErr) {
							t.Fatalf("house rescue = %+v", got)
						}

						if d.Engine() == db.EngineSQLite {
							d = openOtherWorldSaveSQLite(t, d).(db.ContextSource)
						}
						restarted := NewWorldSaveWriter(d, Config{})
						if !tc.didCommit {
							assertRescueState(t, restarted, batch, batch.Rescue.Before.Items, batch.Rescue.Depot.Before)
							if tc.disableOwner {
								mustExec(t, d, "UPDATE `players` SET `save` = 1 WHERE `id` = 100")
							}
							fresh := newHouseRescue(t, restarted, storage.format, nil, after)
							if result := restarted.Transfer(t.Context(), fresh); result.Outcome != WorldSaveCommitted {
								t.Fatalf("rescue after restart = %+v", result)
							}
						}
						if result := restarted.Transfer(t.Context(), batch); result.Outcome != WorldSaveRolledBack ||
							result.Stage != WorldSaveHouses || !errors.Is(result.Err, ErrHouseRentChanged) {
							t.Fatalf("repeated rescue = %+v", result)
						}
						assertRescueState(t, restarted, batch, after.Items, batch.Rescue.Depot.After)
						assertSameRescueHouse(t, loadRescueHouse(t, restarted, 0, 2, storage.format, nil), neighbor)
						assertSameRescueHouse(t, loadRescueHouse(t, restarted, 1, 1, storage.format, nil), otherWorld)
						wantRows(t, "unrelated depot rows", rows(t, d, "SELECT `player_id`, `sid`, `pid`, `itemtype`, `count` FROM `player_depotitems` WHERE `player_id` = 101 OR `pid` = 2 ORDER BY `player_id`",
							"player_id", "sid", "pid", "itemtype", "count"), "player_id=100|sid=102|pid=2|itemtype=2152|count=4", "player_id=101|sid=101|pid=1|itemtype=2152|count=5")
					})
				}
			})
		}
	})
}

func seedHouseRescue(t *testing.T, d db.DB, format HouseItemsFormat) TransferHouse {
	t.Helper()
	mustExec(t, d, "INSERT INTO `player_depotitems` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+
		"(100, 101, 1, 2152, 3, ''), (100, 102, 2, 2152, 4, ''), (101, 101, 1, 2152, 5, '')")
	after := TransferHouse{ID: 1, Items: TransferHouseItems{Format: format}}
	if format == HouseItemsBinary {
		mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 0, 'source'), (2, 0, 'neighbor')")
		after.Items.HouseBlobs = []HouseBlob{{HouseID: 1, Data: []byte("remaining")}}
		return after
	}
	mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES "+
		"(0, 0, 1, 10, 10, 7), (1, 0, 2, 20, 20, 7), (0, 1, 1, 10, 10, 7)")
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+
		"(0, 0, 3, 2, 2148, 2, 'coin'), (0, 0, 2, 0, 2594, 1, ''), (0, 0, 1, 0, 2152, 4, 'remaining'), "+
		"(1, 0, 1, 0, 2152, 5, 'neighbor'), (0, 1, 1, 0, 2152, 6, 'other world')")
	after.Items.Tiles = []TileRow{{ID: 0, HouseID: 1, Pos: position.New(10, 10, 7)}}
	after.Items.TileItems = []TileItemRow{{TileID: 0, SID: 1, ItemType: 2152, Count: 4, Attrs: []byte("remaining")}}
	return after
}

func newHouseRescue(t *testing.T, w WorldSaveStore, format HouseItemsFormat, fallback []uint32, after TransferHouse) TransferBatch {
	t.Helper()
	house := loadRescueHouse(t, w, 0, 1, format, fallback)
	key := HouseRentOwnerKey{ID: house.State.Owner}
	owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
	if err != nil {
		t.Fatal(err)
	}
	owner := owners[key]
	depot, err := w.LoadHouseRentDepot(t.Context(), owner.GUID, 1)
	if err != nil {
		t.Fatal(err)
	}
	return TransferBatch{ID: 1, Houses: []TransferHouse{after}, Rescue: &HouseRescue{
		Before: house, Owner: owner, Depot: HouseRentDepot{Slot: 1, Before: depot, After: append(slices.Clone(depot), item(1, 2148, 2, []byte("coin")))},
	}}
}

func loadRescueHouse(t *testing.T, w WorldSaveStore, world int32, house uint32, format HouseItemsFormat, fallback []uint32) HouseRentHouse {
	t.Helper()
	before, err := w.LoadHouseRentHouse(t.Context(), world, house, format, fallback)
	if err != nil {
		t.Fatal(err)
	}
	return before
}

func assertSameRescueHouse(t *testing.T, got, want HouseRentHouse) {
	t.Helper()
	if got.State != want.State || !slices.Equal(got.Lists, want.Lists) || !sameRentHouseItems(got.Items, want.Items) {
		t.Fatalf("house = %+v, want %+v", got, want)
	}
}

func assertRescueState(t *testing.T, w WorldSaveStore, batch TransferBatch, items TransferHouseItems, depot []ItemRecord) {
	t.Helper()
	want := batch.Rescue.Before
	want.Items = items
	assertSameRescueHouse(t, loadRescueHouse(t, w, batch.WorldID, batch.Houses[0].ID, items.Format, want.FallbackTiles), want)
	got, err := w.LoadHouseRentDepot(t.Context(), batch.Rescue.Owner.GUID, batch.Rescue.Depot.Slot)
	if err != nil || !sameRentDepot(got, depot) {
		t.Fatalf("depot = %+v, %v, want %+v", got, err, depot)
	}
}

func TestWorldTransferAtomic(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		var observer db.DB = d
		if d.Engine() == db.EngineSQLite {
			observer = openOtherWorldSaveSQLite(t, d)
		}
		layout := prepareStorageTestLayout(t, d)
		cfg := Config{StorageLayout: &layout}
		w := NewWorldSaveWriter(d, cfg)
		before, after := transferCoinBatch(25, 0), transferCoinBatch(0, 25)
		before.Players[0].Record.Storage = []StorageEntry{{"1", "old"}, {"before", "old"}}
		after.Players[0].Record.Storage = []StorageEntry{{"2", "new"}, {"after", "new"}}
		after.Houses = []TransferHouse{{
			ID: 1, Record: &HouseRecord{ID: 1, Owner: 101, Lists: []HouseAccessList{{ListID: 256, Text: "new"}}},
			Items: TransferHouseItems{Format: HouseItemsRelational},
		}}
		after.Players[1].Record.Depots = []ItemRecord{item(0, 2148, 1, nil)}
		fault := errors.New("injected transfer failure")
		assertState := func(t *testing.T, batch TransferBatch, owner int64, operation string) {
			t.Helper()
			for _, p := range batch.Players {
				if got := dbtest.Count(t, observer, "SELECT `balance` AS n FROM `players` WHERE `id` = "+u(p.Record.GUID)); uint64(got) != p.Record.Balance {
					t.Fatalf("player %d balance = %d, want %d", p.Record.GUID, got, p.Record.Balance)
				}
				want := make(map[StorageKey]string, len(p.Record.Storage))
				for _, entry := range p.Record.Storage {
					want[entry.Key] = entry.Value
				}
				got, err := layout.player.load(observer, int64(p.Record.GUID))
				if err != nil || !maps.Equal(got, want) {
					t.Fatalf("player %d storage = %v, err = %v, want %v", p.Record.GUID, got, err, want)
				}
			}
			if got := dbtest.Count(t, observer, "SELECT `owner` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0"); got != owner {
				t.Fatalf("house owner = %d, want %d", got, owner)
			}
			wantHouse, wantDepot := int64(1), int64(0)
			if owner == 101 {
				wantHouse, wantDepot = 0, 1
			}
			if got := dbtest.Count(t, observer, "SELECT COALESCE(SUM(`count`), 0) AS n FROM `tile_items` WHERE `world_id` = 0"); got != wantHouse {
				t.Fatalf("house items = %d, want %d", got, wantHouse)
			}
			if got := dbtest.Count(t, observer, "SELECT COALESCE(SUM(`count`), 0) AS n FROM `player_depotitems` WHERE `player_id` = 101"); got != wantDepot {
				t.Fatalf("depot items = %d, want %d", got, wantDepot)
			}
			wantRows(t, "marker", rows(t, observer, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id"),
				"operation_id="+operation)
		}
		for _, test := range []struct {
			name      string
			prefix    string
			stage     WorldSaveStage
			committed bool
			unknown   bool
		}{
			{name: "begin", stage: WorldSaveBegin},
			{name: "marker lock", stage: WorldSaveMarker, prefix: "INSERT INTO `world_save_commits`"},
			{name: "player", stage: WorldSavePlayers, prefix: "DELETE FROM `player_items`"},
			{name: "house", stage: WorldSaveHouses, prefix: "INSERT INTO `house_lists`"},
			{name: "items", stage: WorldSaveItems, prefix: "DELETE FROM `tiles`"},
			{name: "marker update", stage: WorldSaveMarker, prefix: "UPDATE `world_save_commits`"},
			{name: "commit response lost before commit", stage: WorldSaveCommit},
			{name: "commit response lost after commit", stage: WorldSaveCommit, committed: true},
			{name: "reconciliation unavailable", stage: WorldSaveCommit, committed: true, unknown: true},
		} {
			t.Run(test.name, func(t *testing.T) {
				before.Houses = []TransferHouse{{ID: 1, Record: &HouseRecord{ID: 1, Owner: 100},
					Items: TransferHouseItems{Format: HouseItemsRelational, Tiles: []TileRow{{ID: 1, HouseID: 1}},
						TileItems: []TileItemRow{{TileID: 1, SID: 1, ItemType: 2148, Count: 1}}}}}
				baseline := w.Transfer(t.Context(), before)
				if baseline.Outcome != WorldSaveCommitted {
					t.Fatalf("seed transfer = %+v", baseline)
				}
				src := &worldSaveSource{ContextSource: d,
					begin: func(_ context.Context, attempt int) error {
						if (test.stage == WorldSaveBegin && attempt == 1) || (test.unknown && attempt == 2) {
							return fault
						}
						return nil
					},
					exec: func(attempt int, query string, _ db.Tx) error {
						if attempt == 1 {
							assertState(t, before, 100, baseline.OperationID)
							if test.prefix != "" && strings.HasPrefix(query, test.prefix) {
								return fault
							}
						}
						return nil
					},
					end: func(tx db.Tx) error {
						if test.committed {
							if err := tx.Commit(); err != nil {
								t.Fatal(err)
							}
						}
						return fault
					},
				}
				want := WorldSaveRolledBack
				if test.committed {
					want = WorldSaveCommitted
				}
				if test.unknown {
					want = WorldSaveIndeterminate
				}
				got := NewWorldSaveWriter(src, cfg).Transfer(t.Context(), after)
				if got.ID != after.ID || got.Outcome != want || got.Stage != test.stage || got.Attempts != 1 ||
					!errors.Is(got.Err, fault) || (got.CleanupErr != nil) != test.unknown {
					t.Fatalf("transfer = %+v", got)
				}
				if test.committed {
					assertState(t, after, 101, got.OperationID)
				} else {
					assertState(t, before, 100, baseline.OperationID)
				}
			})
		}
	})
}

func TestWorldTransferMySQLConcurrentTextStorage(t *testing.T) {
	d := worldSaveFixture(t, mysqlEnv)
	first, second := transferCoinBatch(25, 0), transferCoinBatch(0, 25)
	for i := range first.Players {
		first.Players[i].Record.Storage = []StorageEntry{{"1", "old"}, {"before", "old"}}
		second.Players[i].Record.Storage = []StorageEntry{{"2", "new"}, {"after", "new"}}
	}
	slices.Reverse(second.Players)
	// Independent layouts allow both writers to reach the database marker.
	firstLayout := prepareStorageTestLayout(t, d)
	secondLayout := prepareStorageTestLayout(t, d)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	writing, locking := make(chan struct{}), make(chan struct{})
	var writeOnce, lockOnce sync.Once
	firstSource := textStorageSource(t, d, func(query string) error {
		if strings.HasPrefix(query, "INSERT INTO `otz_player_storage_text`") {
			writeOnce.Do(func() { close(writing) })
			return waitTextStorageEvent(ctx, locking)
		}
		return ctx.Err()
	})
	secondSource := textStorageSource(t, d, func(query string) error {
		if strings.HasPrefix(query, "INSERT INTO `world_save_commits`") {
			lockOnce.Do(func() { close(locking) })
		}
		return ctx.Err()
	})
	firstWriter := NewWorldSaveWriter(firstSource, Config{StorageLayout: &firstLayout})
	secondWriter := NewWorldSaveWriter(secondSource, Config{StorageLayout: &secondLayout})
	firstDone, secondDone := make(chan WorldSaveResult, 1), make(chan WorldSaveResult, 1)
	workers.Go(func() { firstDone <- firstWriter.Transfer(ctx, first) })
	select {
	case <-writing:
	case got := <-firstDone:
		t.Fatalf("first transfer ended before writing text storage: %+v", got)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	workers.Go(func() { secondDone <- secondWriter.Transfer(ctx, second) })
	var results [2]WorldSaveResult
	for i, done := range []<-chan WorldSaveResult{firstDone, secondDone} {
		select {
		case results[i] = <-done:
			got := results[i]
			if got.Outcome != WorldSaveCommitted || got.Attempts != 1 || got.Err != nil || got.CleanupErr != nil {
				t.Fatalf("transfer %d = %+v", i+1, got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	checkTextStorageCommits(t, firstSource, secondSource)
	if results[0].OperationID == "" || results[1].PreviousOperationID != results[0].OperationID {
		t.Fatalf("second transfer marker = %q, want first commit %q", results[1].PreviousOperationID, results[0].OperationID)
	}
	if first.Players[0].Record.GUID != 100 || second.Players[0].Record.GUID != 101 {
		t.Fatal("transfer reordered a caller's snapshot")
	}
	want := map[StorageKey]string{"2": "new", "after": "new"}
	for _, p := range second.Players {
		got, err := secondLayout.player.load(d, int64(p.Record.GUID))
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("player %d storage = %v, err = %v, want %v", p.Record.GUID, got, err, want)
		}
	}
	wantRows(t, "transfer marker", rows(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id"),
		"operation_id="+results[1].OperationID)
}

func TestWorldTransferPlayerRules(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		for _, test := range []struct {
			name   string
			change func(*TransferBatch)
			stage  WorldSaveStage
		}{
			{name: "empty", change: func(b *TransferBatch) { b.Players = nil }, stage: WorldSaveValidate},
			{name: "invalid GUID", change: func(b *TransferBatch) { b.Players = append(b.Players, TransferPlayer{}) }, stage: WorldSaveValidate},
			{name: "duplicate", change: func(b *TransferBatch) { b.Players[1] = b.Players[0] }, stage: WorldSaveValidate},
			{name: "not saving", change: func(b *TransferBatch) { b.Players[1].Record.Saving = false }, stage: WorldSaveValidate},
			{name: "wrong world", change: func(b *TransferBatch) { b.Players[1].Record.GUID = 103 }, stage: WorldSavePlayers},
			{name: "save disabled", change: func(*TransferBatch) {
				mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 101")
			}, stage: WorldSavePlayers},
		} {
			t.Run(test.name, func(t *testing.T) {
				batch := transferCoinBatch(0, 25)
				mustExec(t, d, "UPDATE `players` SET `balance` = 25 WHERE `id` = 100")
				test.change(&batch)
				got := w.Transfer(t.Context(), batch)
				if got.Outcome != WorldSaveRolledBack || got.Stage != test.stage || got.Err == nil {
					t.Fatalf("transfer = %+v", got)
				}
				wantRows(t, "balances", rows(t, d, "SELECT `balance` FROM `players` WHERE `id` IN (100, 101) ORDER BY `id`", "balance"), "balance=25", "balance=0")
			})
		}
		mustExec(t, d, "UPDATE `players` SET `save` = 1 WHERE `id` = 101")
		batch := transferCoinBatch(0, 25)
		batch.Options = WorldSaveOptions{BlackSkullDeathHealth: 40, BlackSkullDeathMana: 5, UseBlackSkull: true}
		for i := range batch.Players {
			p := &batch.Players[i]
			p.PreSave = true
			p.Record.HealthMax, p.Record.ManaMax = 160, 70
			p.Record.Inventory = []ItemRecord{item(1, 2148, 25, nil)}
		}
		batch.Players[0].Record.Skull = enums.SKULL_BLACK
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("transfer = %+v", got)
		}
		wantRows(t, "pre-save resources", rows(t, d, "SELECT `health`, `mana` FROM `players` WHERE `id` IN (100, 101) ORDER BY `id`", "health", "mana"),
			"health=40|mana=5", "health=160|mana=70")
		wantRows(t, "saved items", rows(t, d, "SELECT `count` FROM `player_items` WHERE `player_id` IN (100, 101) ORDER BY `player_id`", "count"),
			"count=25", "count=25")
		if batch.Players[0].Record.Health != 0 || batch.Players[1].Record.Health != 0 {
			t.Fatal("Transfer modified caller snapshots")
		}
	})
}

func TestWorldTransferHouseScope(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		mustExec(t, d, "INSERT INTO `house_lists` (`house_id`, `world_id`, `listid`, `list`) VALUES (2, 0, 256, 'neighbors')")
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (90, 0, 1, 10, 10, 7), (70, 0, 2, 20, 20, 7), (90, 1, 1, 30, 30, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (90, 0, 1, 2148, 8, 'old'), (70, 0, 1, 2148, 10, 'neighbor'), (90, 1, 1, 2148, 20, 'other')")
		mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (1, 0, 'old'), (2, 0, 'neighbor')")
		mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
		mustExec(t, d, "INSERT INTO `tile_store` (`house_id`, `world_id`, `data`) VALUES (1, 0, 'old'), (2, 0, 'neighbor'), (1, 1, 'other')")
		checksum := func(t *testing.T) [sha256.Size]byte {
			t.Helper()
			var unaffected []string
			const otherHouses = " WHERE NOT (`world_id` = 0 AND `house_id` = 1)"
			unaffected = append(unaffected, rows(t, d, "SELECT `id`, `world_id`, `owner`, `clear`, `paid`, `warnings`, `lastwarning`, `name` FROM `houses` WHERE NOT (`world_id` = 0 AND `id` = 1) ORDER BY `world_id`, `id`",
				"id", "world_id", "owner", "clear", "paid", "warnings", "lastwarning", "name")...)
			unaffected = append(unaffected, rows(t, d, "SELECT `house_id`, `world_id`, `listid`, `list` FROM `house_lists`"+otherHouses+" ORDER BY `world_id`, `house_id`, `listid`",
				"house_id", "world_id", "listid", "list")...)
			unaffected = append(unaffected, rows(t, d, "SELECT `id`, `world_id`, `house_id`, `x`, `y`, `z` FROM `tiles`"+otherHouses+" ORDER BY `world_id`, `id`",
				"id", "world_id", "house_id", "x", "y", "z")...)
			unaffected = append(unaffected, rows(t, d, "SELECT i.`tile_id`, i.`world_id`, i.`sid`, i.`pid`, i.`itemtype`, i.`count`, HEX(i.`attributes`) AS attrs FROM `tile_items` i JOIN `tiles` t ON i.`tile_id` = t.`id` AND i.`world_id` = t.`world_id` WHERE NOT (t.`world_id` = 0 AND t.`house_id` = 1) ORDER BY i.`world_id`, i.`tile_id`, i.`sid`",
				"tile_id", "world_id", "sid", "pid", "itemtype", "count", "attrs")...)
			for _, table := range []string{"house_data", "tile_store"} {
				unaffected = append(unaffected, rows(t, d, "SELECT `house_id`, `world_id`, HEX(`data`) AS data FROM `"+table+"`"+otherHouses+" ORDER BY `world_id`, `house_id`, data",
					"house_id", "world_id", "data")...)
			}
			return sha256.Sum256([]byte(strings.Join(unaffected, "\n")))
		}
		before := checksum(t)
		for _, test := range []struct {
			name      string
			items     TransferHouseItems
			tileStore bool
			query     string
			column    string
			want      []string
		}{
			{name: "relational", items: TransferHouseItems{Format: HouseItemsRelational,
				Tiles: []TileRow{{ID: 5, HouseID: 1}, {ID: 6, HouseID: 1}}, TileItems: []TileItemRow{{TileID: 6, SID: 1, ItemType: 2148, Count: 25}}},
				query: "SELECT `id` FROM `tiles` WHERE `world_id` = 0 AND `house_id` = 1 ORDER BY `id`", column: "id", want: []string{"id=90", "id=91"}},
			{name: "house_data", items: TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte("house")}}},
				query: "SELECT `data` FROM `house_data` WHERE `world_id` = 0 AND `house_id` = 1", column: "data", want: []string{"data=house"}},
			{name: "tile_store", tileStore: true, items: TransferHouseItems{Format: HouseItemsBinary,
				HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte("tile1")}, {HouseID: 1, Data: []byte("tile2")}}},
				query: "SELECT `data` FROM `tile_store` WHERE `world_id` = 0 AND `house_id` = 1 ORDER BY `data`", column: "data", want: []string{"data=tile1", "data=tile2"}},
		} {
			t.Run(test.name, func(t *testing.T) {
				mustExec(t, d, "UPDATE `houses` SET `clear` = 1 WHERE `id` = 1 AND `world_id` = 0")
				w := NewWorldSaveWriter(d, Config{TileBasedHouseStorage: test.tileStore})
				batch := TransferBatch{Houses: []TransferHouse{{ID: 1, ClearOnly: true, Items: test.items}}}
				if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveCommitted {
					t.Fatalf("transfer = %+v", got)
				}
				wantRows(t, test.name, rows(t, d, test.query, test.column), test.want...)
				wantRows(t, "cleared flag", rows(t, d, "SELECT `owner`, `clear`, `paid`, `warnings`, `lastwarning` FROM `houses` WHERE `id` = 1 AND `world_id` = 0",
					"owner", "clear", "paid", "warnings", "lastwarning"), "owner=100|clear=0|paid=1700000000|warnings=2|lastwarning=1690000000")
				wantRows(t, "owner list", rows(t, d, "SELECT `list` FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = 0 AND `listid` = 257", "list"),
					"list=Visitante")
				if after := checksum(t); after != before {
					t.Fatalf("unaffected houses checksum = %x, want %x", after, before)
				}
			})
		}
	})
}

func TestWorldTransferReturnToRelational(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		mustExec(t, d, "INSERT INTO houses (id, world_id, owner, name) VALUES (0, 0, 0, 'Legacy'), (0, 1, 0, 'Other legacy')")
		mustExec(t, d, "INSERT INTO tiles (id, world_id, house_id, x, y, z) VALUES "+
			"(7, 0, 0, 10, 10, 7), (8, 0, 0, 20, 20, 7), (9, 0, 2, 30, 30, 7), (7, 1, 0, 10, 10, 7)")
		mustExec(t, d, "INSERT INTO tile_items (tile_id, world_id, sid, pid, itemtype, count, attributes) VALUES "+
			"(7, 0, 1, 0, 1987, 1, 'bag'), (7, 0, 2, 1, 2148, 4, 'child'), "+
			"(8, 0, 1, 0, 2148, 5, 'unclaimed'), (9, 0, 1, 0, 2148, 6, 'neighbor'), (7, 1, 1, 0, 2148, 7, 'other')")
		tiles := func() []string {
			return rows(t, d, "SELECT world_id, id, house_id, x, y, z FROM tiles ORDER BY world_id, id",
				"world_id", "id", "house_id", "x", "y", "z")
		}
		items := func() []string {
			return rows(t, d, "SELECT world_id, tile_id, sid, pid, itemtype, count, attributes FROM tile_items ORDER BY world_id, tile_id, sid",
				"world_id", "tile_id", "sid", "pid", "itemtype", "count", "attributes")
		}
		beforeTiles, beforeItems := tiles(), items()
		w := NewWorldSaveWriter(d, Config{})
		binary := TransferBatch{ID: 1, Houses: []TransferHouse{{ID: 1, Items: TransferHouseItems{
			Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte("binary image")}},
		}}}}
		if got := w.Transfer(t.Context(), binary); got.Outcome != WorldSaveCommitted {
			t.Fatalf("binary transfer = %+v", got)
		}
		wantRows(t, "tiles after binary write", tiles(), beforeTiles...)
		wantRows(t, "items after binary write", items(), beforeItems...)

		at := position.New(10, 10, 7)
		relational := TransferBatch{ID: 2, Houses: []TransferHouse{{
			ID: 1, LegacyTileIDs: map[uint32]position.Position{7: at},
			Items: TransferHouseItems{
				Format: HouseItemsRelational, Tiles: []TileRow{{ID: 1, HouseID: 1, Pos: at}},
				TileItems: []TileItemRow{{TileID: 1, SID: 1, ItemType: 2148, Count: 9, Attrs: []byte("replacement")}},
			},
		}}}
		mustExec(t, d, "UPDATE tiles SET house_id = 2 WHERE id = 7 AND world_id = 0")
		reassignedTiles := tiles()
		if got := w.Transfer(t.Context(), relational); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil {
			t.Fatalf("transfer with reassigned tile = %+v", got)
		}
		wantRows(t, "tiles after reassignment rejection", tiles(), reassignedTiles...)
		wantRows(t, "items after reassignment rejection", items(), beforeItems...)
		mustExec(t, d, "UPDATE tiles SET house_id = 0 WHERE id = 7 AND world_id = 0")

		fault := errors.New("injected marker write failure")
		src := &worldSaveSource{ContextSource: d, exec: func(_ int, query string, _ db.Tx) error {
			if strings.HasPrefix(query, "UPDATE `world_save_commits`") {
				return fault
			}
			return nil
		}}
		if got := NewWorldSaveWriter(src, Config{}).Transfer(t.Context(), relational); got.Outcome != WorldSaveRolledBack ||
			got.Stage != WorldSaveMarker || !errors.Is(got.Err, fault) {
			t.Fatalf("transfer with marker fault = %+v", got)
		}
		wantRows(t, "tiles after rollback", tiles(), beforeTiles...)
		wantRows(t, "items and children after rollback", items(), beforeItems...)
		wantRows(t, "binary image after rollback", rows(t, d, "SELECT data FROM house_data WHERE house_id = 1 AND world_id = 0", "data"), "data=binary image")

		if got := w.Transfer(t.Context(), relational); got.Outcome != WorldSaveCommitted {
			t.Fatalf("relational transfer = %+v", got)
		}
		wantRows(t, "tiles after migration", tiles(), append([]string{"world_id=0|id=7|house_id=1|x=10|y=10|z=7"}, beforeTiles[1:]...)...)
		wantRows(t, "items after migration", items(), append([]string{"world_id=0|tile_id=7|sid=1|pid=0|itemtype=2148|count=9|attributes=replacement"}, beforeItems[2:]...)...)
	})
}

func TestWorldTransferHouseValidation(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		src := &worldSaveSource{ContextSource: d}
		w := NewWorldSaveWriter(src, Config{})
		for _, house := range []TransferHouse{
			{ID: 1, Record: &HouseRecord{ID: 2}},
			{ID: 1, Record: &HouseRecord{ID: 1}, ClearOnly: true},
			{ID: 1, Items: TransferHouseItems{HouseBlobs: []HouseBlob{{HouseID: 1}}}},
			{ID: 1, Items: TransferHouseItems{Format: HouseItemsRelational, Tiles: []TileRow{{ID: 4, HouseID: 2}}}},
			{ID: 1, Items: TransferHouseItems{Format: HouseItemsRelational, TileItems: []TileItemRow{{TileID: 4}}}},
			{ID: 1, Items: TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 2}}}},
			{ID: 1, Items: TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1}, {HouseID: 1}}}},
		} {
			got := w.Transfer(t.Context(), TransferBatch{Houses: []TransferHouse{house}})
			if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil || src.begun != 0 {
				t.Fatalf("incoherent house %+v: transfer = %+v, began %d times", house, got, src.begun)
			}
		}

		mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
		mustExec(t, d, "INSERT INTO `tile_store` (`house_id`, `data`) VALUES (1, 'old')")
		mustExec(t, d, "DELETE FROM `houses` WHERE `world_id` = 1")
		mustExec(t, d, "DELETE FROM `global_storage` WHERE `world_id` = 1")
		w = NewWorldSaveWriter(d, Config{TileBasedHouseStorage: true})
		batch := TransferBatch{Houses: []TransferHouse{{ID: 1, Items: TransferHouseItems{Format: HouseItemsBinary}}}}
		got := w.Transfer(t.Context(), batch)
		if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil || !strings.Contains(got.Err.Error(), "tile_store has no world_id") {
			t.Fatalf("unsafe transfer = %+v", got)
		}
		wantRows(t, "old blob", rows(t, d, "SELECT `data` FROM `tile_store`", "data"), "data=old")
	})
}

func TestWorldTransferMissingHouseRollsBackPlayers(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
		mustExec(t, d, "INSERT INTO `tile_store` (`house_id`, `world_id`, `data`) VALUES (1, 1, 'other')")
		w := NewWorldSaveWriter(d, Config{TileBasedHouseStorage: true})
		before := transferCoinBatch(25, 0)
		before.Houses = []TransferHouse{{ID: 1, ClearOnly: true}}
		baseline := w.Transfer(t.Context(), before)
		if baseline.Outcome != WorldSaveCommitted {
			t.Fatalf("idempotent clear on an existing house = %+v", baseline)
		}
		mustExec(t, d, "DELETE FROM `houses` WHERE `id` = 1 AND `world_id` = 0")
		for _, test := range []struct {
			name  string
			house TransferHouse
		}{
			{name: "record", house: TransferHouse{ID: 1, Record: &HouseRecord{ID: 1, Owner: 101}}},
			{name: "clear only", house: TransferHouse{ID: 1, ClearOnly: true}},
			{name: "items only", house: TransferHouse{ID: 1, Items: TransferHouseItems{Format: HouseItemsBinary,
				HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte("orphan")}}}}},
		} {
			t.Run(test.name, func(t *testing.T) {
				batch := transferCoinBatch(0, 25)
				batch.Houses = []TransferHouse{test.house}
				got := w.Transfer(t.Context(), batch)
				if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveHouses || got.Err == nil || !strings.Contains(got.Err.Error(), "house 1 not found in world 0") {
					t.Fatalf("transfer with missing house = %+v", got)
				}
				const balances = "SELECT `balance` FROM `players` WHERE `id` IN (100, 101) ORDER BY `id`"
				wantRows(t, "balances", rows(t, d, balances, "balance"), "balance=25", "balance=0")
				const marker = "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0"
				wantRows(t, "marker", rows(t, d, marker, "operation_id"), "operation_id="+baseline.OperationID)
				const house = "SELECT `owner` FROM `houses` WHERE `id` = 1 AND `world_id` = 1"
				wantRows(t, "other world's house", rows(t, d, house, "owner"), "owner=103")
				const blobs = "SELECT `world_id`, `data` FROM `tile_store` ORDER BY `world_id`"
				wantRows(t, "stored blobs", rows(t, d, blobs, "world_id", "data"), "world_id=1|data=other")
			})
		}
	})
}
