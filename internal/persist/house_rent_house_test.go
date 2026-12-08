// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestHouseRentSelective(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		mustExec(t, d, "UPDATE `players` SET `balance` = 80 WHERE `id` = 100")
		mustExec(t, d, "INSERT INTO `player_items` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (100, 101, 3, 2148, 19, 'inventory')")
		mustExec(t, d, "INSERT INTO `player_depotitems` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES "+
			"(100, 101, 2, 2594, 1, 'target'), (100, 102, 7, 2594, 1, 'other'), (100, 103, 101, 2148, 9, 'coins'), "+
			"(100, 104, 102, 2152, 7, 'other-child'), (100, 2147483647, 106, 2160, 3, 'orphan')")
		key := HouseRentOwnerKey{ID: 100}
		plan := func(format HouseItemsFormat) HouseRentBatch {
			owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
			if err != nil {
				t.Fatal(err)
			}
			house, err := w.LoadHouseRentHouse(t.Context(), 0, 1, format, nil)
			if err != nil {
				t.Fatal(err)
			}
			owner := owners[key]
			return HouseRentBatch{ID: 1, HouseID: 1, Before: house, Owner: &owner}
		}
		const readPlayer = "SELECT `balance` AS n FROM `players` WHERE `id` = 100"
		const readPaid = "SELECT `paid` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0"
		const readWarning = "SELECT `warnings` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0"
		const readMarker = "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0"
		const readUntouchedDepots = "SELECT `sid`, `pid`, `attributes` FROM `player_depotitems` WHERE `sid` IN (102, 104, 2147483647) ORDER BY `sid`"
		untouched := rows(t, d, readUntouchedDepots, "sid", "pid", "attributes")
		paid := int64(1800000000)
		bank := plan(HouseItemsDisabled)
		bank.PaidUntil, bank.BankDebit = &paid, 25
		result := w.CommitHouseRent(t.Context(), bank)
		if result.Outcome != WorldSaveCommitted || dbtest.Count(t, d, readPlayer) != 55 ||
			dbtest.Count(t, d, readPaid) != paid || dbtest.Count(t, d, readWarning) != 2 {
			t.Fatalf("bank rental = %+v", result)
		}
		marker := rows(t, d, readMarker, "operation_id")
		bank = plan(HouseItemsDisabled)
		bank.PaidUntil, bank.BankDebit = &paid, 56
		if result := w.CommitHouseRent(t.Context(), bank); result.Outcome != WorldSaveRolledBack || !errors.Is(result.Err, ErrHouseRentChanged) {
			t.Fatalf("insufficient durable balance = %+v", result)
		}
		bank.BankDebit = 1
		mustExec(t, d, "UPDATE `accounts` SET `premdays` = 23 WHERE `id` = 10")
		if result := w.CommitHouseRent(t.Context(), bank); result.Outcome != WorldSaveRolledBack || !errors.Is(result.Err, ErrHouseRentChanged) {
			t.Fatalf("changed account = %+v", result)
		}
		if !slices.Equal(marker, rows(t, d, readMarker, "operation_id")) || dbtest.Count(t, d, readPlayer) != 55 {
			t.Fatal("rejected bank rental changed durable state")
		}

		warning := plan(HouseItemsDisabled)
		previous, err := w.LoadHouseRentDepot(t.Context(), 100, 2)
		if err != nil || len(previous) != 1 || len(previous[0].Items) != 1 || previous[0].Items[0].Count != 9 {
			t.Fatalf("old depot = %+v: %v", previous, err)
		}
		after := []ItemRecord{item(2, 2594, 1, []byte("target"), previous[0].Items[0], item(0, 2599, 1, []byte("letter")))}
		warning.Warning = &HouseRentWarning{Count: 3, At: 1800000001}
		warning.Depot = &HouseRentDepot{Slot: 2, Before: previous, After: after}
		mustExec(t, d, "UPDATE `player_depotitems` SET `count` = 10 WHERE `player_id` = 100 AND `sid` = 103")
		if result := w.CommitHouseRent(t.Context(), warning); result.Outcome != WorldSaveRolledBack || !errors.Is(result.Err, ErrHouseRentChanged) {
			t.Fatalf("changed depot = %+v", result)
		}
		mustExec(t, d, "UPDATE `player_depotitems` SET `count` = 9 WHERE `player_id` = 100 AND `sid` = 103")
		fault := errors.New("injected house write failure")
		source := &worldSaveSource{ContextSource: d, exec: func(_ int, sql string, _ db.Tx) error {
			if strings.HasPrefix(sql, "UPDATE `houses` SET `warnings`") {
				return fault
			}
			return nil
		}}
		result = NewWorldSaveWriter(source, Config{}).CommitHouseRent(t.Context(), warning)
		still, err := w.LoadHouseRentDepot(t.Context(), 100, 2)
		if result.Outcome != WorldSaveRolledBack || !errors.Is(result.Err, fault) || err != nil || !sameRentDepot(previous, still) ||
			!slices.Equal(marker, rows(t, d, readMarker, "operation_id")) || dbtest.Count(t, d, readWarning) != 2 {
			t.Fatalf("failed warning changed house, marker or depot: %+v, %+v, %v", result, still, err)
		}
		result = w.CommitHouseRent(t.Context(), warning)
		stored, err := w.LoadHouseRentDepot(t.Context(), 100, 2)
		if result.Outcome != WorldSaveCommitted || err != nil || !sameRentDepot(after, stored) ||
			dbtest.Count(t, d, readWarning) != 3 || dbtest.Count(t, d, readPaid) != paid ||
			!slices.Equal(untouched, rows(t, d, readUntouchedDepots, "sid", "pid", "attributes")) ||
			dbtest.Count(t, d, "SELECT `count` AS n FROM `player_items` WHERE `player_id` = 100 AND `sid` = 101") != 19 {
			t.Fatalf("warning rental = %+v, depot %+v: %v", result, stored, err)
		}

		mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
		disabled := plan(HouseItemsDisabled)
		disabled.Warning, disabled.Depot = &HouseRentWarning{Count: 4, At: 1800000002}, warning.Depot
		if result := w.CommitHouseRent(t.Context(), disabled); !errors.Is(result.Err, ErrHouseRentSaveDisabled) {
			t.Fatalf("disabled asset save = %+v", result)
		}
		disabled.Depot = nil
		if result := w.CommitHouseRent(t.Context(), disabled); result.Outcome != WorldSaveCommitted || dbtest.Count(t, d, readWarning) != 4 {
			t.Fatalf("warning with no asset change = %+v", result)
		}

		mustExec(t, d, "UPDATE `players` SET `save` = 1 WHERE `id` = 100")
		mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (8, 0, 1, 100, 100, 7)")
		mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (8, 0, 1, 0, 2148, 4, 'house')")
		evict := plan(HouseItemsRelational)
		evict.Eviction = &TransferHouse{ID: 1, Record: &HouseRecord{ID: 1}, Items: TransferHouseItems{Format: HouseItemsRelational}}
		evict.Depot = &HouseRentDepot{Slot: 2, Before: stored, After: append(slices.Clone(stored), item(2, 2148, 4, []byte("house")))}
		mustExec(t, d, "UPDATE `tile_items` SET `count` = 5 WHERE `tile_id` = 8 AND `world_id` = 0")
		if result := w.CommitHouseRent(t.Context(), evict); result.Outcome != WorldSaveRolledBack || !errors.Is(result.Err, ErrHouseRentChanged) {
			t.Fatalf("changed eviction source = %+v", result)
		}
		mustExec(t, d, "UPDATE `tile_items` SET `count` = 4 WHERE `tile_id` = 8 AND `world_id` = 0")
		result = w.CommitHouseRent(t.Context(), evict)
		stored, err = w.LoadHouseRentDepot(t.Context(), 100, 2)
		if result.Outcome != WorldSaveCommitted || err != nil || !sameRentDepot(evict.Depot.After, stored) ||
			dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tile_items` WHERE `world_id` = 0") != 0 ||
			dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `house_lists` WHERE `house_id` = 1 AND `world_id` = 0") != 0 ||
			dbtest.Count(t, d, "SELECT `owner` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0") != 0 {
			t.Fatalf("eviction = %+v, depot %+v: %v", result, stored, err)
		}
	})
}

func TestHouseRentPendingClear(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, mode := range []struct {
			name   string
			format HouseItemsFormat
		}{{"positional", HouseItemsRelational}, {"binary", HouseItemsBinary}} {
			t.Run(mode.name, func(t *testing.T) {
				d := worldSaveFixture(t, env)
				w := NewWorldSaveWriter(d, Config{})
				mustExec(t, d, "UPDATE `houses` SET `owner` = 100 WHERE `id` = 2 AND `world_id` = 0")
				var fallback []uint32
				sourceRows := "SELECT COUNT(*) AS n FROM `house_data` WHERE `house_id` = 2 AND `world_id` = 0"
				if mode.format == HouseItemsRelational {
					mustExec(t, d, "INSERT INTO `houses` (`id`, `world_id`, `owner`, `name`) VALUES (3, 0, 0, 'legacy')")
					mustExec(t, d, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (8, 0, 3, 100, 100, 7)")
					mustExec(t, d, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `itemtype`, `count`, `attributes`) VALUES (8, 0, 1, 2148, 4, 'house')")
					fallback = []uint32{8}
					sourceRows = "SELECT COUNT(*) AS n FROM `tile_items` WHERE `tile_id` = 8 AND `world_id` = 0"
				} else {
					mustExec(t, d, "INSERT INTO `house_data` (`house_id`, `world_id`, `data`) VALUES (2, 0, ?)", []byte("house"))
				}
				const clear = "SELECT `clear` AS n FROM `houses` WHERE `id` = 2 AND `world_id` = 0"
				house, err := w.LoadHouseRentHouse(t.Context(), 0, 2, mode.format, fallback)
				if err != nil || !house.State.Clear {
					t.Fatalf("read pending clear: %+v, %v", house, err)
				}
				key := HouseRentOwnerKey{ID: 100}
				owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
				if err != nil {
					t.Fatal(err)
				}
				owner := owners[key]
				plan := HouseRentBatch{HouseID: 2, Before: house, Owner: &owner,
					Eviction: &TransferHouse{ID: 2, ClearOnly: true, Items: TransferHouseItems{Format: mode.format}},
					Depot:    &HouseRentDepot{Slot: 7, After: []ItemRecord{item(7, 2148, 4, []byte("house"))}},
				}
				fault := errors.New("injected clear write failure")
				src := &worldSaveSource{ContextSource: d, exec: func(_ int, sql string, _ db.Tx) error {
					if strings.HasPrefix(sql, "UPDATE `houses` SET `clear`") {
						return fault
					}
					return nil
				}}
				got := NewWorldSaveWriter(src, Config{}).CommitHouseRent(t.Context(), plan)
				depot, err := w.LoadHouseRentDepot(t.Context(), 100, 7)
				if got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, fault) || err != nil || len(depot) != 0 ||
					dbtest.Count(t, d, clear) != 1 || dbtest.Count(t, d, sourceRows) != 1 {
					t.Fatalf("clear rollback = %+v, depot %v: %v", got, depot, err)
				}
				got = w.CommitHouseRent(t.Context(), plan)
				depot, err = w.LoadHouseRentDepot(t.Context(), 100, 7)
				if got.Outcome != WorldSaveCommitted || err != nil || !sameRentDepot(depot, plan.Depot.After) ||
					dbtest.Count(t, d, clear) != 0 || dbtest.Count(t, d, sourceRows) != 0 {
					t.Fatalf("clear commit = %+v, depot %v: %v", got, depot, err)
				}
				if got := w.CommitHouseRent(t.Context(), plan); got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, ErrHouseRentChanged) {
					t.Fatalf("repeated clear = %+v", got)
				}
			})
		}
	})
}
