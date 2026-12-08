// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
)

const (
	sleeperDepotRows  = "SELECT `sid`, `pid`, `count` FROM `player_depotitems` WHERE `player_id` = 100 ORDER BY `sid`"
	sleeperItemRows   = "SELECT `player_id`, `sid`, `count` FROM `player_items` ORDER BY `player_id`, `sid`"
	sleeperHouseOwner = "SELECT `owner` AS n FROM `houses` WHERE `id` = 1 AND `world_id` = 0"
)

const (
	sleeperUntouched = "50|150|20|90|100|30|11|12|0|010203"
	sleeperEvicted   = "120|150|80|90|101|30|11|12|0|0909"
)

func sleeperState(t *testing.T, d db.DB, id uint32) string {
	t.Helper()
	got := readRows(t, d, "SELECT `health`, `healthmax`, `mana`, `manamax`, `soul`, `level`, `lastlogin`, `lastlogout`, `skull`, HEX(`conditions`) AS `conditions` FROM `players` WHERE `id` = "+u(id),
		false, "health", "healthmax", "mana", "manamax", "soul", "level", "lastlogin", "lastlogout", "skull", "conditions")
	if len(got) != 1 {
		t.Fatalf("player %d rows = %v", id, got)
	}
	return got[0]
}

func sleeperFixture(t *testing.T, env envFunc, mod ...func(*Config)) (*store, db.ContextSource) {
	t.Helper()
	s, src := env(t, mod...)
	if err := db.EnsureWorldSaveSchema(src); err != nil {
		t.Fatal(err)
	}
	houseWorld(t, src)
	mustExec(t, src, "UPDATE `players` SET `health` = 50, `healthmax` = 150, `mana` = 20, `manamax` = 90, `soul` = 100, `level` = 30, `lastlogin` = 11, `lastlogout` = 12, `conditions` = ? WHERE `id` IN (100, 101)", []byte{1, 2, 3})
	mustExec(t, src, "INSERT INTO `player_items` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (101, 1, 3, 2148, 19, 'inventory'), (100, 2, 3, 2148, 7, 'inventory')")
	mustExec(t, src, "INSERT INTO `player_depotitems` (`player_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (100, 101, 2, 2594, 1, 'target'), (100, 102, 101, 2148, 9, 'coins')")
	mustExec(t, src, "INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES (101, 5, 'five')")
	mustExec(t, src, "INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (8, 0, 1, 100, 100, 7)")
	mustExec(t, src, "INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`) VALUES (8, 0, 1, 0, 2148, 4, 'house')")
	return s, src.(db.ContextSource)
}

// sleeperPlan builds an eviction guarded by every listed sleeper, with the
// vitals the world would write after regeneration.
func sleeperPlan(t *testing.T, w WorldSaveStore, withDepot bool, guids ...uint32) HouseRentBatch {
	t.Helper()
	key := HouseRentOwnerKey{ID: 100}
	owners, err := w.LoadHouseRentOwners(t.Context(), 0, []HouseRentOwnerKey{key})
	if err != nil {
		t.Fatal(err)
	}
	house, err := w.LoadHouseRentHouse(t.Context(), 0, 1, HouseItemsRelational, nil)
	if err != nil {
		t.Fatal(err)
	}
	owner := owners[key]
	plan := HouseRentBatch{ID: 1, HouseID: 1, Before: house, Owner: &owner,
		Eviction: &TransferHouse{ID: 1, Record: &HouseRecord{ID: 1}, Items: TransferHouseItems{Format: HouseItemsRelational}}}
	if withDepot {
		before, err := w.LoadHouseRentDepot(t.Context(), 100, 2)
		if err != nil {
			t.Fatal(err)
		}
		plan.Depot = &HouseRentDepot{Slot: 2, Before: before, After: append(slices.Clone(before), item(2, 2148, 4, []byte("house")))}
	}
	sources, err := w.LoadHouseRentSleepers(t.Context(), 0, guids)
	if err != nil {
		t.Fatal(err)
	}
	for _, guid := range guids {
		src := sources[guid]
		if !src.Found {
			t.Fatalf("sleeper %d not found", guid)
		}
		sleeper := HouseRentSleeper{GUID: guid, Before: src.Image}
		if src.Image.Save {
			sleeper.After = &HouseRentSleeperVitals{Health: 120, Mana: 80, Soul: 101, Conditions: []byte{9, 9}}
		}
		plan.Sleepers = append(plan.Sleepers, sleeper)
	}
	return plan
}

func TestHouseRentSleepersLoad(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := sleeperFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		mustExec(t, d, "UPDATE `players` SET `online` = 1, `skull` = 4 WHERE `id` = 101")
		mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 100")
		got, err := w.LoadHouseRentSleepers(t.Context(), 0, []uint32{101, 100, 101, 102, 103, 999})
		if err != nil || len(got) != 5 {
			t.Fatalf("sleepers = %d: %v", len(got), err)
		}
		for _, guid := range []uint32{102, 103, 999} {
			if got[guid].Found || got[guid].Record.GUID != 0 {
				t.Fatalf("sleeper %d must be proven absent: %+v", guid, got[guid])
			}
		}
		want := HouseRentSleeperImage{ID: 101, WorldID: 0, Save: true, Online: true, Health: 50, HealthMax: 150, Mana: 20, ManaMax: 90,
			Soul: 100, Skull: enums.Skulls(4), Conditions: []byte{1, 2, 3}, LastLogin: 11, LastLogout: 12}
		if !got[101].Found || !got[101].Image.equal(want) || got[101].Image.Skull != want.Skull {
			t.Fatalf("image = %+v, want %+v", got[101].Image, want)
		}
		if image := got[100].Image; image.Save || image.Online || !got[100].Record.SaveDisabled {
			t.Fatalf("save-disabled image = %+v", image)
		}
		legacy, found := s.LoadPlayer("Visitante", false)
		legacy.Password = ""
		if !found || !reflect.DeepEqual(got[101].Record, legacy) {
			t.Fatalf("record differs from the legacy reader:\n got %+v\nwant %+v", got[101].Record, legacy)
		}
		if len(legacy.Inventory) == 0 || len(legacy.Storage) != 1 {
			t.Fatalf("fixture did not load items or storage: %+v", legacy)
		}
		got[101].Image.Conditions[0] = 0xff
		again, err := w.LoadHouseRentSleepers(t.Context(), 0, []uint32{101})
		if err != nil || again[101].Image.Conditions[0] != 1 {
			t.Fatalf("loaded image shares memory: %+v: %v", again[101].Image, err)
		}
		if none, err := w.LoadHouseRentSleepers(t.Context(), 0, nil); err != nil || len(none) != 0 {
			t.Fatalf("empty request = %v: %v", none, err)
		}
		if _, err := w.LoadHouseRentSleepers(t.Context(), 0, make([]uint32, 0)); err != nil {
			t.Fatal(err)
		}
		tooMany := make([]uint32, rentSleeperLimit+1)
		for i := range tooMany {
			tooMany[i] = uint32(i + 1)
		}
		if _, err := w.LoadHouseRentSleepers(t.Context(), 0, tooMany); err == nil {
			t.Fatal("an unbounded sleeper read was accepted")
		}
	})
}

func TestHouseRentSleepersEvict(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, tc := range []struct {
			name  string
			depot bool
			guids []uint32
		}{
			{"other sleeper", false, []uint32{101}},
			{"owner sleeper", false, []uint32{100}},
			{"owner sleeper with depot", true, []uint32{100}},
			{"both with depot", true, []uint32{100, 101}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, d := sleeperFixture(t, env)
				w := NewWorldSaveWriter(d, Config{})
				plan := sleeperPlan(t, w, tc.depot, tc.guids...)
				itemsBefore := rows(t, d, sleeperItemRows, "player_id", "sid", "count")
				got := w.CommitHouseRent(t.Context(), plan)
				if got.Outcome != WorldSaveCommitted || dbtest.Count(t, d, sleeperHouseOwner) != 0 {
					t.Fatalf("eviction = %+v", got)
				}
				for _, id := range []uint32{100, 101} {
					want := sleeperUntouched
					if slices.Contains(tc.guids, id) {
						want = sleeperEvicted
					}
					if state := sleeperState(t, d, id); state != want {
						t.Fatalf("player %d = %q, want %q", id, state, want)
					}
				}
				if !slices.Equal(itemsBefore, rows(t, d, sleeperItemRows, "player_id", "sid", "count")) {
					t.Fatal("a sleeper update changed player items")
				}
				if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `player_depotitems` WHERE `player_id` = 100"); tc.depot != (n == 3) {
					t.Fatalf("depot rows = %d, depot change = %v", n, tc.depot)
				}
				if dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `player_storage` WHERE `player_id` = 101") != 1 {
					t.Fatal("a sleeper update changed storage")
				}
			})
		}
	})
}

func TestHouseRentSleepersGuard(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		for _, tc := range []struct {
			name   string
			change string
		}{
			{"deleted", "UPDATE `players` SET `deleted` = 1 WHERE `id` = 101"},
			{"moved world", "UPDATE `players` SET `world_id` = 1 WHERE `id` = 101"},
			{"online", "UPDATE `players` SET `online` = 1 WHERE `id` = 101"},
			{"health", "UPDATE `players` SET `health` = 51 WHERE `id` = 101"},
			{"conditions", "UPDATE `players` SET `conditions` = X'0102' WHERE `id` = 101"},
			{"save flag", "UPDATE `players` SET `save` = 0 WHERE `id` = 101"},
			{"last login", "UPDATE `players` SET `lastlogin` = 99 WHERE `id` = 101"},
			{"skull", "UPDATE `players` SET `skull` = 4 WHERE `id` = 101"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, d := sleeperFixture(t, env)
				w := NewWorldSaveWriter(d, Config{})
				plan := sleeperPlan(t, w, true, 100, 101)
				mustExec(t, d, tc.change)
				marker := rows(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id")
				depot := rows(t, d, sleeperDepotRows, "sid", "pid", "count")
				first := sleeperState(t, d, 100)
				got := w.CommitHouseRent(t.Context(), plan)
				if got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, ErrHouseRentChanged) || got.Stage != WorldSavePlayers {
					t.Fatalf("changed sleeper = %+v", got)
				}
				if dbtest.Count(t, d, sleeperHouseOwner) != 100 || sleeperState(t, d, 100) != first ||
					!slices.Equal(depot, rows(t, d, sleeperDepotRows, "sid", "pid", "count")) ||
					!slices.Equal(marker, rows(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id")) {
					t.Fatal("a rejected sleeper guard changed the house, depot, owner sleeper or marker")
				}
			})
		}
	})
}

func TestHouseRentSleeperSaveDisabled(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		t.Run("nothing written", func(t *testing.T) {
			_, d := sleeperFixture(t, env)
			w := NewWorldSaveWriter(d, Config{})
			mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 101")
			plan := sleeperPlan(t, w, false, 101)
			if plan.Sleepers[0].After != nil {
				t.Fatal("a save-disabled sleeper must carry no vitals")
			}
			if got := w.CommitHouseRent(t.Context(), plan); got.Outcome != WorldSaveCommitted || dbtest.Count(t, d, sleeperHouseOwner) != 0 ||
				sleeperState(t, d, 101) != sleeperUntouched {
				t.Fatalf("save-disabled sleeper = %+v, state %q", got, sleeperState(t, d, 101))
			}
		})
		t.Run("enabled after the read", func(t *testing.T) {
			_, d := sleeperFixture(t, env)
			w := NewWorldSaveWriter(d, Config{})
			mustExec(t, d, "UPDATE `players` SET `save` = 0 WHERE `id` = 101")
			plan := sleeperPlan(t, w, false, 101)
			mustExec(t, d, "UPDATE `players` SET `save` = 1 WHERE `id` = 101")
			if got := w.CommitHouseRent(t.Context(), plan); !errors.Is(got.Err, ErrHouseRentChanged) {
				t.Fatalf("save flag enabled after the read = %+v", got)
			}
		})
	})
}

func TestHouseRentSleeperDeathVitals(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		cfg := Config{BlackSkullDeathHealth: 40, BlackSkullDeathMana: 15}
		for _, tc := range []struct {
			name  string
			skull int
			want  string
		}{
			{"no skull", 0, "150|150|90|90|101|30|11|12|0|0909"},
			{"red skull", int(enums.SKULL_RED), "150|150|90|90|101|30|11|12|" + u(uint32(enums.SKULL_RED)) + "|0909"},
			{"black skull", int(enums.SKULL_BLACK), "40|150|15|90|101|30|11|12|" + u(uint32(enums.SKULL_BLACK)) + "|0909"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, d := sleeperFixture(t, env)
				mustExec(t, d, "UPDATE `players` SET `skull` = ? WHERE `id` = 101", tc.skull)
				w := NewWorldSaveWriter(d, cfg)
				plan := sleeperPlan(t, w, false, 101)
				plan.Sleepers[0].After.Health, plan.Sleepers[0].After.Mana = 0, -3
				if got := w.CommitHouseRent(t.Context(), plan); got.Outcome != WorldSaveCommitted {
					t.Fatalf("eviction = %+v", got)
				}
				if state := sleeperState(t, d, 101); state != tc.want {
					t.Fatalf("vitals = %q, want %q", state, tc.want)
				}
			})
		}
	})
}

func TestHouseRentSleeperWriteFailureRollsBack(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := sleeperFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		plan := sleeperPlan(t, w, true, 100, 101)
		fault := errors.New("injected sleeper write failure")
		failing := &worldSaveSource{ContextSource: d, exec: func(_ int, sql string, _ db.Tx) error {
			if strings.HasPrefix(sql, "UPDATE `players` SET `health`") && strings.Contains(sql, "`conditions`") {
				return fault
			}
			return nil
		}}
		depot := rows(t, d, sleeperDepotRows, "sid", "pid", "count")
		got := NewWorldSaveWriter(failing, Config{}).CommitHouseRent(t.Context(), plan)
		if got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, fault) || got.Stage != WorldSavePlayers {
			t.Fatalf("failed sleeper write = %+v", got)
		}
		if dbtest.Count(t, d, sleeperHouseOwner) != 100 || !slices.Equal(depot, rows(t, d, sleeperDepotRows, "sid", "pid", "count")) ||
			sleeperState(t, d, 100) != sleeperUntouched || sleeperState(t, d, 101) != sleeperUntouched ||
			dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM `tile_items` WHERE `world_id` = 0") != 1 {
			t.Fatal("a failed sleeper write left partial state")
		}
		if got := w.CommitHouseRent(t.Context(), plan); got.Outcome != WorldSaveCommitted {
			t.Fatalf("retry = %+v", got)
		}
	})
}

func TestHouseRentSleepersFailSecondWrite(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := sleeperFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		plan := sleeperPlan(t, w, true, 100, 101)
		fault := errors.New("injected second sleeper failure")
		seen := 0
		failing := &worldSaveSource{ContextSource: d, exec: func(_ int, sql string, _ db.Tx) error {
			if strings.HasPrefix(sql, "UPDATE `players` SET `health`") {
				seen++
				if seen == 2 {
					return fault
				}
			}
			return nil
		}}
		got := NewWorldSaveWriter(failing, Config{}).CommitHouseRent(t.Context(), plan)
		if got.Outcome != WorldSaveRolledBack || !errors.Is(got.Err, fault) || seen != 2 ||
			sleeperState(t, d, 100) != sleeperUntouched || sleeperState(t, d, 101) != sleeperUntouched ||
			dbtest.Count(t, d, sleeperHouseOwner) != 100 {
			t.Fatalf("second sleeper failure = %+v (updates %d)", got, seen)
		}
	})
}

func TestHouseRentSleepersValidate(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := sleeperFixture(t, env)
		w := NewWorldSaveWriter(d, Config{})
		base := sleeperPlan(t, w, false, 100, 101)
		for _, tc := range []struct {
			name   string
			mutate func(*HouseRentBatch)
		}{
			{"no eviction", func(b *HouseRentBatch) {
				paid := int64(1)
				b.Eviction, b.PaidUntil = nil, &paid
				b.Before.Items.Format = HouseItemsDisabled
			}},
			{"zero guid", func(b *HouseRentBatch) { b.Sleepers[0].GUID = 0 }},
			{"image of another character", func(b *HouseRentBatch) { b.Sleepers[0].Before.ID = 7 }},
			{"image of another world", func(b *HouseRentBatch) { b.Sleepers[1].Before.WorldID = 1 }},
			{"duplicate", func(b *HouseRentBatch) { b.Sleepers[1] = b.Sleepers[0] }},
			{"descending", func(b *HouseRentBatch) { b.Sleepers[0], b.Sleepers[1] = b.Sleepers[1], b.Sleepers[0] }},
			{"vitals on a save-disabled sleeper", func(b *HouseRentBatch) { b.Sleepers[1].Before.Save = false }},
			{"no vitals on a saving sleeper", func(b *HouseRentBatch) { b.Sleepers[1].After = nil }},
			{"owner disagrees on save", func(b *HouseRentBatch) { b.Owner.Save = false }},
			{"too many", func(b *HouseRentBatch) {
				for i := range rentSleeperLimit {
					guid := uint32(1000 + i)
					b.Sleepers = append(b.Sleepers, HouseRentSleeper{GUID: guid, Before: HouseRentSleeperImage{ID: guid}})
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				plan := base
				plan.Sleepers = slices.Clone(base.Sleepers)
				owner := *base.Owner
				plan.Owner = &owner
				tc.mutate(&plan)
				got := w.CommitHouseRent(t.Context(), plan)
				if got.Outcome == WorldSaveCommitted || got.Stage != WorldSaveValidate {
					t.Fatalf("invalid plan = %+v", got)
				}
				if dbtest.Count(t, d, sleeperHouseOwner) != 100 || sleeperState(t, d, 101) != sleeperUntouched {
					t.Fatal("an invalid plan changed durable state")
				}
			})
		}
		if got := w.CommitHouseRent(t.Context(), base); got.Outcome != WorldSaveCommitted {
			t.Fatalf("valid plan = %+v", got)
		}
	})
}
