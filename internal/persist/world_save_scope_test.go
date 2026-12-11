// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/position"
)

func TestWorldSaveMixedPlayerModes(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		if got := w.SaveWorld(t.Context(), worldSaveRecords(false)); got.Outcome != WorldSaveCommitted {
			t.Fatalf("baseline = %+v", got)
		}
		batch := worldSaveRecords(true)
		batch.Shallow = true
		batch.Players[0].RequireItemSave = false
		batch.Players[1].Mode = PlayerSaveFull
		if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("mixed modes = %+v", got)
		}
		const playerItems = "SELECT `player_id`, `count` FROM `player_items` ORDER BY `player_id`"
		wantRows(t, "player inventories", rows(t, d, playerItems, "player_id", "count"), "player_id=100|count=5", "player_id=101|count=4")
	})
}

func TestWorldSaveMixedPlayerModeDurabilityMariaDB(t *testing.T) {
	d := worldSaveFixture(t, mysqlEnv)
	mustExec(t, d, "ALTER TABLE `player_items` DROP FOREIGN KEY `player_items_ibfk_1`")
	mustExec(t, d, "ALTER TABLE `player_items` ENGINE=MyISAM")
	w := NewWorldSaveWriter(d, Config{})
	batch := worldSaveRecords(true)
	batch.Players[0].Mode = PlayerSaveShallow
	batch.Players[0].RequireItemSave = false
	batch.Players[1].Mode = PlayerSaveFull
	got := w.SaveWorld(t.Context(), batch)
	if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil {
		t.Fatalf("mixed modes with nontransactional full-save table = %+v", got)
	}
	wantRows(t, "no item writes", rows(t, d, "SELECT `player_id` FROM `player_items`", "player_id"))
}

func TestWorldSavePreservesHouses(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, storage := range []string{"relational", "house_data", "tile_store"} {
			t.Run(storage, func(t *testing.T) {
				d := worldSaveFixture(t, env)
				const tiles = "SELECT `house_id`, `id`, `x` FROM `tiles` WHERE `world_id` = 0 ORDER BY `house_id`"
				const storedItems = "SELECT `tile_id`, `count` FROM `tile_items` WHERE `world_id` = 0 ORDER BY `tile_id`"
				batch := WorldSaveBatch{
					PreserveHouses: []PreservedHouse{{ID: 2, Positions: []position.Position{position.New(20, 20, 7)}}},
					Houses:         []HouseRecord{{ID: 2, Owner: 101}, {ID: 1, Owner: 101}},
				}
				if storage == "relational" {
					batch.HouseItems = HouseItemsRelational
					batch.Tiles = []TileRow{{ID: 9, HouseID: 1, Pos: position.New(30, 30, 7)}}
					batch.TileItems = []TileItemRow{{TileID: 9, SID: 1, ItemType: 2148, Count: 3}}
					mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (0, 0, 2, 20, 20, 7), (2, 0, 1, 10, 10, 7), (0, 1, 1, 11, 11, 7)")
					mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (0, 0, 1, 2148, 8, 'preserved'), (2, 0, 1, 2148, 2, 'replaced'), (0, 1, 1, 2148, 20, 'other')")
				} else {
					if storage == "tile_store" {
						mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `world_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
						mustExec(t, d, "INSERT INTO `tile_store` VALUES (1, 1, 'other')")
					}
					mustExec(t, d, "INSERT INTO "+storage+" (`house_id`, `world_id`, `data`) VALUES (2, 0, 'preserved'), (1, 0, 'replaced')")
					batch.HouseItems = HouseItemsBinary
					batch.HouseBlobs = []HouseBlob{{HouseID: 1, Data: []byte("new")}}
				}
				w := NewWorldSaveWriter(d, Config{TileBasedHouseStorage: storage == "tile_store"})
				for range 2 {
					if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
						t.Fatalf("save with quarantined house = %+v", got)
					}
				}
				const houses = "SELECT `id`, `owner`, `clear` FROM `houses` WHERE `world_id` = 0 ORDER BY `id`"
				wantRows(t, "house state", rows(t, d, houses, "id", "owner", "clear"), "id=1|owner=101|clear=0", "id=2|owner=0|clear=1")
				if storage == "relational" {
					wantRows(t, "tiles", rows(t, d, tiles, "house_id", "id", "x"), "house_id=1|id=1|x=30", "house_id=2|id=0|x=20")
					wantRows(t, "items", rows(t, d, storedItems, "tile_id", "count"), "tile_id=0|count=8", "tile_id=1|count=3")
					wantRows(t, "other world", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 1", "count"), "count=20")
				} else {
					const blobQuery = "SELECT `world_id`, `house_id`, `data` FROM "
					wantRows(t, "blobs", rows(t, d, blobQuery+storage+" ORDER BY `world_id`, `house_id`", "world_id", "house_id", "data"),
						"world_id=0|house_id=1|data=new", "world_id=0|house_id=2|data=preserved", "world_id=1|house_id=1|data=other")
				}
			})
		}
	})
}

func TestWorldSavePreservesUnresolvedHouseRescue(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, tc := range []struct {
			name   string
			format HouseItemsFormat
			legacy bool
		}{
			{name: "binary", format: HouseItemsBinary},
			{name: "positional relational", format: HouseItemsRelational, legacy: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				d := worldSaveFixture(t, env)
				w := NewWorldSaveWriter(d, Config{})
				after := seedHouseRescue(t, d, tc.format)
				at, neighbor := position.New(10, 10, 7), position.New(20, 20, 7)
				var fallback []uint32
				if tc.legacy {
					mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy')")
					mustExec(t, d, "UPDATE `tiles` SET `house_id` = 0 WHERE `world_id` = 0 AND `id` = 0")
					fallback = []uint32{0}
					after.LegacyTileIDs = map[uint32]position.Position{0: at}
				}
				plan := newHouseRescue(t, w, tc.format, fallback, after)
				stale := *plan.Rescue
				stale.Depot.Before = nil
				failed := TransferBatch{Houses: plan.Houses, Rescue: &stale}
				if got := w.Transfer(t.Context(), failed); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSavePlayers ||
					!errors.Is(got.Err, ErrHouseRentChanged) {
					t.Fatalf("rescue with stale depot = %+v", got)
				}
				save := WorldSaveBatch{HouseItems: tc.format, PreserveHouses: []PreservedHouse{{ID: 1, Positions: []position.Position{at}}},
					Houses: []HouseRecord{{ID: 1, Owner: 101}, {ID: 2, Owner: 101}}}
				if tc.legacy {
					save.Tiles = []TileRow{{ID: 1, HouseID: 2, Pos: neighbor}}
					save.TileItems = []TileItemRow{{TileID: 1, SID: 1, ItemType: 2152, Count: 7}}
				} else {
					save.HouseBlobs = []HouseBlob{{HouseID: 2, Data: []byte("updated neighbor")}}
				}
				for range 2 {
					if got := w.SaveWorld(t.Context(), save); got.Outcome != WorldSaveCommitted {
						t.Fatalf("save with unresolved rescue = %+v", got)
					}
					assertRescueState(t, w, plan, plan.Rescue.Before.Items, plan.Rescue.Depot.Before)
				}

				if d.Engine() == db.EngineSQLite {
					d = openOtherWorldSaveSQLite(t, d).(db.ContextSource)
				}
				restarted := NewWorldSaveWriter(d, Config{})
				neighborAfterSave := loadRescueHouse(t, restarted, 0, 2, tc.format, nil)
				if neighborAfterSave.State.Owner != 101 {
					t.Fatalf("neighbor owner = %d, want 101", neighborAfterSave.State.Owner)
				}
				if got := restarted.Transfer(t.Context(), plan); got.Outcome != WorldSaveCommitted {
					t.Fatalf("rescue after quarantined saves = %+v", got)
				}
				if tc.legacy {
					const atSource = "SELECT t.`house_id`, i.`itemtype`, i.`count` FROM `tiles` t JOIN `tile_items` i ON i.`tile_id` = t.`id` AND i.`world_id` = t.`world_id` WHERE t.`world_id` = 0 AND t.`x` = 10"
					wantRows(t, "position after rescue", rows(t, d, atSource, "house_id", "itemtype", "count"), "house_id=1|itemtype=2152|count=4")
				} else {
					assertRescueState(t, restarted, plan, after.Items, plan.Rescue.Depot.After)
				}
				assertSameRescueHouse(t, loadRescueHouse(t, restarted, 0, 2, tc.format, nil), neighborAfterSave)
			})
		}
	})
}

func TestWorldTransferComponent(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 104, Name: "Terceiro", AccountID: 10})
		batch := transferCoinBatch(20, 30)
		batch.Players = append(batch.Players, TransferPlayer{Record: PlayerRecord{GUID: 104, AccountID: 10, Saving: true, Balance: 50}})
		batch.Houses = []TransferHouse{{ID: 1, Record: &HouseRecord{ID: 1, Owner: 101}}, {ID: 2, Record: &HouseRecord{ID: 2, Owner: 104}}}
		w := NewWorldSaveWriter(d, Config{})
		batch.Houses[1].ID = 1
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Attempts != 0 {
			t.Fatalf("duplicate house = %+v", got)
		}
		batch.Houses[1].ID, batch.Houses[1].Record.ID = 99, 99
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveHouses {
			t.Fatalf("missing second house = %+v", got)
		}
		const balances = "SELECT `balance` FROM `players` WHERE `id` IN (100, 101, 104) ORDER BY `id`"
		const owners = "SELECT `owner` FROM `houses` WHERE `world_id` = 0 ORDER BY `id`"
		wantRows(t, "rolled-back balances", rows(t, d, balances, "balance"), "balance=0", "balance=0", "balance=0")
		wantRows(t, "rolled-back owners", rows(t, d, owners, "owner"), "owner=100", "owner=0")
		batch.Houses[1].ID, batch.Houses[1].Record.ID = 2, 2
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("component transfer = %+v", got)
		}
		wantRows(t, "balances", rows(t, d, balances, "balance"), "balance=20", "balance=30", "balance=50")
		wantRows(t, "owners", rows(t, d, owners, "owner"), "owner=101", "owner=104")
	})
}

func TestWorldTransferIndividualShallow(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		baseline := w.SaveWorld(t.Context(), worldSaveRecords(false))
		if baseline.Outcome != WorldSaveCommitted {
			t.Fatalf("baseline = %+v", baseline)
		}
		p := worldSaveRecords(true).Players[0]
		p.Mode = PlayerSaveShallow
		p.RequireItemSave = false
		batch := TransferBatch{Players: []TransferPlayer{{Record: p}}}
		lost := errors.New("lost commit response")
		source := &worldSaveSource{ContextSource: d, end: func(tx db.Tx) error {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			return lost
		}}
		got := NewWorldSaveWriter(source, Config{}).Transfer(t.Context(), batch)
		if got.Outcome != WorldSaveCommitted || got.Attempts != 1 || got.PreviousOperationID != baseline.OperationID || !errors.Is(got.Err, lost) {
			t.Fatalf("reconciled shallow save = %+v", got)
		}
		const inventory = "SELECT `count` FROM `player_items` WHERE `player_id` = 100"
		wantRows(t, "retained inventory", rows(t, d, inventory, "count"), "count=5")
		const player = "SELECT `balance`, `lastlogin` FROM `players` WHERE `id` = 100"
		wantRows(t, "shallow fields", rows(t, d, player, "balance", "lastlogin"), "balance=30|lastlogin=0")
		mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
		batch.Players[0].Record.LastLogin = 123
		batch.Players[0].Record.Balance = 60
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("login-only save = %+v", got)
		}
		wantRows(t, "login-only fields", rows(t, d, player, "balance", "lastlogin"), "balance=30|lastlogin=123")
	})
}

func TestWorldTransferLegacyTiles(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		s := New(d, Config{})
		mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy'), (0, 1, 0, 'Other legacy')")
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (7, 0, 0, 10, 10, 7), (8, 0, 0, 20, 20, 7), (9, 0, 1, 30, 30, 7), (10, 0, 2, 40, 40, 7), (7, 1, 0, 10, 10, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (7, 0, 1, 2148, 3, 'legacy'), (8, 0, 1, 2148, 4, 'unrelated'), (10, 0, 1, 2148, 5, 'owned'), (7, 1, 1, 2148, 6, 'other')")
		at := position.New(10, 10, 7)
		id, found, err := s.ReadLegacyTileAt(0, at)
		if err != nil || !found || id != 7 {
			t.Fatalf("legacy lookup = %d, %t, %v", id, found, err)
		}
		p := PlayerRecord{GUID: 100, AccountID: 10, Saving: true, Balance: 3}
		house := TransferHouse{ID: 2, ClearOnly: true, Items: TransferHouseItems{Format: HouseItemsRelational},
			LegacyTileIDs: map[uint32]position.Position{id: at}}
		batch := TransferBatch{Players: []TransferPlayer{{Record: p}}, Houses: []TransferHouse{house}}
		w := NewWorldSaveWriter(d, Config{})
		const clear = "SELECT `clear` FROM `houses` WHERE `id` = 2 AND `world_id` = 0"
		for _, query := range []string{
			"UPDATE `tiles` SET `x` = 11 WHERE `id` = 7 AND `world_id` = 0",
			"UPDATE `tiles` SET `x` = 10, `house_id` = 1 WHERE `id` = 7 AND `world_id` = 0",
			"UPDATE `tiles` SET `house_id` = 0 WHERE `id` = 7 AND `world_id` = 0",
		} {
			mustExec(t, d, query)
			if query == "UPDATE `tiles` SET `house_id` = 0 WHERE `id` = 7 AND `world_id` = 0" {
				break
			}
			got := w.Transfer(t.Context(), batch)
			if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil {
				t.Fatalf("stale legacy transfer = %+v", got)
			}
			wantRows(t, "clear retained", rows(t, d, clear, "clear"), "clear=1")
			wantRows(t, "balance retained", rows(t, d, "SELECT `balance` FROM `players` WHERE `id` = 100", "balance"), "balance=0")
		}
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("legacy transfer = %+v", got)
		}
		wantRows(t, "clear committed", rows(t, d, clear, "clear"), "clear=0")
		const remaining = "SELECT `world_id`, `tile_id`, `count` FROM `tile_items` ORDER BY `world_id`, `tile_id`"
		wantRows(t, "remaining rows", rows(t, d, remaining, "world_id", "tile_id", "count"), "world_id=0|tile_id=8|count=4", "world_id=1|tile_id=7|count=6")
	})
}

type playerHouseReadFault struct {
	db.Source
	table string
	err   error
}

func (d *playerHouseReadFault) StoreQuery(query string, args ...any) (db.Result, error) {
	if d.table != "" && strings.Contains(query, "FROM `"+d.table+"`") {
		return nil, d.err
	}
	return d.Source.StoreQuery(query, args...)
}

func TestWorldSaveTypedReads(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (7, 0, 1, 10, 10, 7)")
		fault := &playerHouseReadFault{Source: d, err: errors.New("injected read failure")}
		s := New(fault, Config{})
		check := func(found bool, err error, wantFound bool, wantErr error) {
			t.Helper()
			if found != wantFound || !errors.Is(err, wantErr) {
				t.Fatalf("read = found %t, error %v, want %t, %v", found, err, wantFound, wantErr)
			}
		}

		_, found, err := s.ReadPlayer("Dono", false)
		check(found, err, true, nil)
		_, found, err = s.ReadPlayer("Ausente", false)
		check(found, err, false, nil)
		for _, table := range []string{"accounts", "player_items", "player_storage"} {
			fault.table = table
			_, found, err = s.ReadPlayer("Dono", false)
			check(found, err, true, fault.err)
		}

		fault.table = "players"
		_, found, err = s.ReadNameByGUID(100, false)
		check(found, err, false, fault.err)
		fault.table = "guilds"
		_, found, err = s.ReadGuildOwner(1)
		check(found, err, false, fault.err)
		fault.table = "house_data"
		_, found, err = s.ReadHouseData(0)
		check(found, err, false, fault.err)
		fault.table = "tiles"
		_, found, err = s.ReadHouseTileItems(0, 1)
		check(found, err, false, fault.err)
		fault.table = "tile_items"
		_, found, err = s.ReadHouseTileItems(0, 1)
		check(found, err, true, fault.err)
		_, found, err = s.ReadTileItems(0, 7)
		check(found, err, false, fault.err)

		fault.table = ""
		_, found, err = s.ReadGuildOwner(99)
		check(found, err, false, nil)
		_, found, err = s.ReadNameByGUID(103, false)
		check(found, err, false, nil)
		_, found, err = s.ReadHouseData(0)
		check(found, err, false, nil)
		_, found, err = s.ReadHouseTileItems(0, 2)
		check(found, err, false, nil)
		snapshot, found, err := s.ReadHouseTileItems(0, 1)
		check(found, err, true, nil)
		if len(snapshot.Tiles) != 1 || len(snapshot.Items) != 0 {
			t.Fatalf("tile without items = %+v", snapshot)
		}
	})
}

const preservedLegacyFixture = "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES " +
	"(7, 0, 0, 10, 10, 7), (8, 0, 0, 20, 20, 7), (9, 0, 0, 30, 30, 7), (7, 1, 0, 10, 10, 7)"

func preservedLegacyWorld(t *testing.T, env envFunc) (db.ContextSource, WorldSaveWriter, *store) {
	t.Helper()
	d := worldSaveFixture(t, env)
	mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy'), (0, 1, 0, 'Other legacy')")
	mustExec(t, d, preservedLegacyFixture)
	mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES "+
		"(7, 0, 1, 2148, 100, 'consumed'), (8, 0, 1, 2148, 50, 'quarantined'), (9, 0, 1, 2148, 9, 'unclaimed'), (7, 1, 1, 2148, 6, 'other world')")
	w := NewWorldSaveWriter(d, Config{})
	batch := WorldSaveBatch{ID: 1, HouseItems: HouseItemsRelational,
		PreserveHouses: []PreservedHouse{{ID: 2, Positions: []position.Position{position.New(20, 20, 7)}}},
		Tiles:          []TileRow{{ID: 1, HouseID: 1, Pos: position.New(10, 10, 7)}},
		TileItems:      []TileItemRow{{TileID: 1, SID: 1, ItemType: 2148, Count: 100}}}
	if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
		t.Fatalf("save with quarantined house = %+v", got)
	}
	return d, w, New(d, Config{})
}

func TestWorldSavePreservedLegacyRows(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		const tiles = "SELECT `world_id`, `house_id`, `x` FROM `tiles` ORDER BY `world_id`, `x`, `house_id`"
		const items = "SELECT `world_id`, `count` FROM `tile_items` ORDER BY `world_id`, `count`"
		check := func(t *testing.T, d db.ContextSource) {
			t.Helper()
			wantRows(t, "tiles", rows(t, d, tiles, "world_id", "house_id", "x"),
				"world_id=0|house_id=1|x=10", "world_id=0|house_id=0|x=20", "world_id=1|house_id=0|x=10")
			wantRows(t, "items", rows(t, d, items, "world_id", "count"), "world_id=0|count=50", "world_id=0|count=100", "world_id=1|count=6")
		}
		t.Run("consumed row is gone and transfer confirms", func(t *testing.T) {
			d, w, s := preservedLegacyWorld(t, env)
			check(t, d)
			at := position.New(10, 10, 7)
			house := TransferHouse{ID: 1, Items: TransferHouseItems{Format: HouseItemsRelational,
				Tiles: []TileRow{{ID: 1, HouseID: 1, Pos: at}}, TileItems: []TileItemRow{{TileID: 1, SID: 1, ItemType: 2148, Count: 70}}},
				LegacyTileIDs: map[uint32]position.Position{7: at}}
			if got := w.Transfer(t.Context(), TransferBatch{Houses: []TransferHouse{house}}); got.Outcome != WorldSaveCommitted {
				t.Fatalf("transfer with stale legacy ID = %+v", got)
			}
			snapshot, found, err := s.ReadHouseTileItems(0, 1)
			if err != nil || !found || len(snapshot.Tiles) != 1 {
				t.Fatalf("transferred house = %+v, %t, %v", snapshot, found, err)
			}
			wantRows(t, "quarantined rows", rows(t, d, "SELECT `count` FROM `tile_items` WHERE `world_id` = 0 AND `tile_id` IN (SELECT `id` FROM `tiles` WHERE `house_id` = 0 AND `world_id` = 0)", "count"), "count=50")
		})
		t.Run("clear leaves no legacy row", func(t *testing.T) {
			d, w, s := preservedLegacyWorld(t, env)
			house := TransferHouse{ID: 1, ClearOnly: true, Items: TransferHouseItems{Format: HouseItemsRelational}}
			if got := w.Transfer(t.Context(), TransferBatch{Houses: []TransferHouse{house}}); got.Outcome != WorldSaveCommitted {
				t.Fatalf("clear transfer = %+v", got)
			}
			if id, found, err := s.ReadLegacyTileAt(0, position.New(10, 10, 7)); err != nil || found {
				t.Fatalf("legacy row %d reappeared: %t, %v", id, found, err)
			}
			if _, found, err := s.ReadHouseTileItems(0, 1); err != nil || found {
				t.Fatalf("cleared house found = %t, %v", found, err)
			}
			wantRows(t, "quarantined rows", rows(t, d, "SELECT `x`, `count` FROM `tiles` t JOIN `tile_items` i ON i.`tile_id` = t.`id` AND i.`world_id` = t.`world_id` WHERE t.`world_id` = 0", "x", "count"), "x=20|count=50")
		})
	})
}

func TestWorldSaveRejectsInvalidPreservedHouses(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		at := []position.Position{position.New(20, 20, 7)}
		for name, batch := range map[string]WorldSaveBatch{
			"zero":          {HouseItems: HouseItemsBinary, PreserveHouses: []PreservedHouse{{ID: 0}}},
			"duplicate":     {HouseItems: HouseItemsBinary, PreserveHouses: []PreservedHouse{{ID: 2}, {ID: 2}}},
			"no positions":  {HouseItems: HouseItemsRelational, PreserveHouses: []PreservedHouse{{ID: 2}}},
			"tile in batch": {HouseItems: HouseItemsRelational, PreserveHouses: []PreservedHouse{{ID: 2, Positions: at}}, Tiles: []TileRow{{ID: 1, HouseID: 2}}},
			"blob in batch": {HouseItems: HouseItemsBinary, PreserveHouses: []PreservedHouse{{ID: 2}}, HouseBlobs: []HouseBlob{{HouseID: 2, Data: []byte("x")}}},
		} {
			if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil {
				t.Errorf("%s = %+v", name, got)
			}
		}
		binary := WorldSaveBatch{ID: 5, HouseItems: HouseItemsBinary, PreserveHouses: []PreservedHouse{{ID: 2}}}
		if got := w.SaveWorld(t.Context(), binary); got.Outcome != WorldSaveCommitted {
			t.Errorf("binary preserve without positions = %+v", got)
		}
	})
}

func TestWorldTransferEmptiedLegacyTile(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (0, 0, 0, 'Legacy')")
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (7, 0, 0, 10, 10, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (7, 0, 1, 2148, 100, 'consumed')")
		w := NewWorldSaveWriter(d, Config{})
		emptied := WorldSaveBatch{ID: 1, HouseItems: HouseItemsRelational, Houses: []HouseRecord{{ID: 1, Owner: 100}}}
		if got := w.SaveWorld(t.Context(), emptied); got.Outcome != WorldSaveCommitted {
			t.Fatalf("save of emptied tile = %+v", got)
		}
		wantRows(t, "tiles", rows(t, d, "SELECT `id` FROM `tiles`", "id"))
		at := position.New(10, 10, 7)
		batch := TransferBatch{Houses: []TransferHouse{{ID: 1, ClearOnly: true, Items: TransferHouseItems{Format: HouseItemsRelational},
			LegacyTileIDs: map[uint32]position.Position{7: at}}}}
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (7, 0, 0, 11, 10, 7)")
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil {
			t.Fatalf("legacy ID alive elsewhere = %+v", got)
		}
		mustExec(t, d, "DELETE FROM `tiles` WHERE `id` = 7")
		if got := w.Transfer(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("transfer after the tile was emptied = %+v", got)
		}
		wantRows(t, "clear committed", rows(t, d, "SELECT `clear` FROM `houses` WHERE `id` = 1 AND `world_id` = 0", "clear"), "clear=0")
	})
}

func TestWorldSaveRejectsTileWithoutHouse(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		w := NewWorldSaveWriter(worldSaveFixture(t, env), Config{})
		batch := WorldSaveBatch{HouseItems: HouseItemsRelational, Tiles: []TileRow{{ID: 1, Pos: position.New(10, 10, 7)}}}
		if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveValidate || got.Err == nil {
			t.Fatalf("tile without house = %+v", got)
		}
		house := TransferHouse{ID: 1, Items: TransferHouseItems{Format: HouseItemsRelational, Tiles: batch.Tiles}}
		if got := w.Transfer(t.Context(), TransferBatch{Houses: []TransferHouse{house}}); got.Outcome != WorldSaveRolledBack || got.Err == nil {
			t.Fatalf("transfer tile without house = %+v", got)
		}
	})
}

func TestWorldSaveRelationalMultiworld(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (0, 0, 1, 10, 10, 7), (0, 1, 1, 20, 20, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (0, 0, 1, 2148, 5, ''), (0, 1, 1, 2148, 10, '')")
		for range 2 {
			if err := db.EnsureWorldSaveSchema(d); err != nil {
				t.Fatal(err)
			}
		}
		const counts = "SELECT `world_id`, `count` FROM `tile_items` ORDER BY `world_id`"
		wantRows(t, "existing items after startup", rows(t, d, counts, "world_id", "count"), "world_id=0|count=5", "world_id=1|count=10")
		w := NewWorldSaveWriter(d.(db.ContextSource), Config{})
		batch := WorldSaveBatch{HouseItems: HouseItemsRelational, Tiles: []TileRow{{ID: 0, HouseID: 1}},
			TileItems: []TileItemRow{{TileID: 0, SID: 1, ItemType: 2148, Count: 7}}}
		if got := w.SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("world save = %+v", got)
		}
		wantRows(t, "replace world 0", rows(t, d, counts, "world_id", "count"), "world_id=0|count=7", "world_id=1|count=10")
		s := New(d, Config{})
		if !s.SaveHouseTiles(0, 1, batch.Tiles, batch.TileItems) || !s.SaveTiles(0, nil, nil) {
			t.Fatal("legacy relational save failed")
		}
		wantRows(t, "remove tiles from world 0", rows(t, d, counts, "world_id", "count"), "world_id=1|count=10")
		wantRows(t, "world 1 tile", rows(t, d, "SELECT `world_id`, `x` FROM `tiles`", "world_id", "x"), "world_id=1|x=20")
	})
}

func TestWorldSaveTileStoreMultiworld(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		mustExec(t, d, "CREATE TABLE `tile_store` (`house_id` INTEGER NOT NULL, `data` BLOB NOT NULL)")
		mustExec(t, d, "INSERT INTO `tile_store` (`house_id`, `data`) VALUES (1, 'other')")
		cfg := Config{TileBasedHouseStorage: true}
		batch := WorldSaveBatch{HouseItems: HouseItemsBinary, HouseBlobs: []HouseBlob{{HouseID: 1, Data: []byte("current")}}}
		reject := func(source string) {
			got := NewWorldSaveWriter(d, cfg).SaveWorld(t.Context(), batch)
			if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil || !strings.Contains(got.Err.Error(), "tile_store has no world_id") {
				t.Fatalf("legacy binary save with another world in %s = %+v", source, got)
			}
			wantRows(t, "legacy blob", rows(t, d, "SELECT `data` FROM `tile_store`", "data"), "data=other")
		}
		reject("houses")
		mustExec(t, d, "DELETE FROM `houses` WHERE `world_id` = 1")
		mustExec(t, d, "DELETE FROM `players` WHERE `world_id` = 1")
		reject("global_storage")
		mustExec(t, d, "DELETE FROM `global_storage` WHERE `world_id` = 1")
		mustExec(t, d, "INSERT INTO `otz_global_storage_text` (`world_id`, `key`, `value`) VALUES (?, ?, ?)", 1, []byte("quest"), "other")
		reject("otz_global_storage_text")
		mustExec(t, d, "DELETE FROM `otz_global_storage_text` WHERE `world_id` = 1")
		if d.Engine() == db.EngineMySQL {
			mustExec(t, d, "ALTER TABLE `tiles` DROP FOREIGN KEY `tiles_ibfk_1`")
		}
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (0, 1, 1, 10, 10, 7)")
		reject("tiles")
		mustExec(t, d, "DELETE FROM `tiles` WHERE `world_id` = 1")
		mustExec(t, d, "INSERT INTO `world_save_commits` (`world_id`, `operation_id`) VALUES (1, 'other')")
		reject("world_save_commits")
		mustExec(t, d, "ALTER TABLE `tile_store` ADD `world_id` INTEGER NOT NULL DEFAULT 1")
		if got := NewWorldSaveWriter(d, cfg).SaveWorld(t.Context(), batch); got.Outcome != WorldSaveCommitted {
			t.Fatalf("binary save with world_id = %+v", got)
		}
		q := "SELECT `world_id`, `data` FROM `tile_store` ORDER BY `world_id`"
		wantRows(t, "world blobs", rows(t, d, q, "world_id", "data"), "world_id=0|data=current", "world_id=1|data=other")
	})
}

func TestWorldBlobGuardQueries(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, tc := range []struct {
			name                    string
			auxiliary, scoped, fail bool
			queries                 int
		}{
			{name: "other world only in auxiliary", auxiliary: true, fail: true, queries: 1},
			{name: "no auxiliary", queries: 1},
			{name: "world column", auxiliary: true, scoped: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				d := worldSaveFixture(t, env)
				for _, table := range []string{"players", "houses", "global_storage"} {
					mustExec(t, d, "DELETE FROM `"+table+"` WHERE `world_id` = 1")
				}
				columns := "`house_id` INTEGER NOT NULL, `data` BLOB NOT NULL"
				if tc.scoped {
					columns += ", `world_id` INTEGER NOT NULL DEFAULT 1"
				}
				mustExec(t, d, "CREATE TABLE `tile_store` ("+columns+")")
				if !tc.auxiliary {
					mustExec(t, d, "DROP TABLE IF EXISTS `otz_global_storage_text`")
					mustExec(t, d, "DROP TABLE `global_storage`")
					mustExec(t, d, "CREATE TABLE `global_storage` (`world_id` INTEGER NOT NULL, `key` VARCHAR(255) NOT NULL, `value` VARCHAR(255) NOT NULL, PRIMARY KEY (`world_id`, `key`))")
				}
				layout, warnings, err := PrepareStorage(d)
				if err != nil || len(warnings) != 0 {
					t.Fatalf("PrepareStorage = %v, %v", warnings, err)
				}
				if tc.auxiliary {
					mustExec(t, d, "INSERT INTO `otz_global_storage_text` (`world_id`, `key`, `value`) VALUES (1, 'quest', 'other')")
				}
				var reads int
				observed := &worldSaveSource{ContextSource: d, query: func(q string, args []any) {
					if strings.HasPrefix(q, "SELECT 1 FROM `houses` WHERE `world_id` <> ?") {
						reads++
						want := []any{int64(0), int64(0), int64(0), int64(0), int64(0)}
						if tc.auxiliary {
							want = append(want, int64(0))
						}
						if !reflect.DeepEqual(args, want) || strings.Contains(q, "`otz_global_storage_text`") != tc.auxiliary ||
							!strings.Contains(q, "FROM `world_save_commits`") || strings.Contains(q, "LOCK IN SHARE MODE") != (d.Engine() == db.EngineMySQL) {
							t.Fatalf("guard query = %s, args = %v", q, args)
						}
					}
				}, tableExists: func(name string) { t.Fatalf("unexpected catalog lookup of %s in transaction", name) }}
				w := NewWorldSaveWriter(observed, Config{StorageLayout: &layout, TileBasedHouseStorage: true})
				blobs := []HouseBlob{{HouseID: 1, Data: []byte("blob")}}
				check := func(got WorldSaveResult) {
					t.Helper()
					if tc.fail {
						if got.Outcome != WorldSaveRolledBack || got.Stage != WorldSaveItems || got.Err == nil || !strings.Contains(got.Err.Error(), "no world_id") {
							t.Fatalf("guard result = %+v", got)
						}
					} else if got.Outcome != WorldSaveCommitted {
						t.Fatalf("write result = %+v", got)
					}
					if reads != tc.queries {
						t.Fatalf("guard queries = %d, want %d", reads, tc.queries)
					}
					reads = 0
				}
				check(w.SaveWorld(t.Context(), WorldSaveBatch{HouseItems: HouseItemsBinary, HouseBlobs: blobs}))
				check(w.Transfer(t.Context(), TransferBatch{Houses: []TransferHouse{{ID: 1, ClearOnly: true,
					Items: TransferHouseItems{Format: HouseItemsBinary, HouseBlobs: blobs}}}}))
			})
		}
	})
}
