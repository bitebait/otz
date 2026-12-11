// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"math"
	"reflect"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

// MySQL sends the world-scoped save flag read as fixed text; SQLite keeps bound values.
func TestPlayerSaveFlagWorldRead(t *testing.T) {
	const head = "SELECT `save` FROM `players` WHERE `id` = "
	cases := []struct {
		name     string
		mysql    bool
		guid     uint32
		world    *int32
		lock     bool
		wantSQL  string
		wantArgs []any
		wantSave bool
	}{
		{"mysql world zero", true, 100, ptr(int32(0)), false,
			head + "100 AND `world_id` = 0 LIMIT 1", nil, true},
		{"mysql world zero locked", true, 100, ptr(int32(0)), true,
			head + "100 AND `world_id` = 0 LIMIT 1 FOR UPDATE", nil, true},
		{"mysql maximum guid and negative world", true, math.MaxUint32, ptr(int32(-5)), true,
			head + "4294967295 AND `world_id` = -5 LIMIT 1 FOR UPDATE", nil, false},
		{"mysql minimum world", true, 101, ptr(int32(math.MinInt32)), false,
			head + "101 AND `world_id` = -2147483648 LIMIT 1", nil, true},
		{"mysql maximum world", true, 102, ptr(int32(math.MaxInt32)), false,
			head + "102 AND `world_id` = 2147483647 LIMIT 1", nil, true},
		{"mysql without world is unchanged", true, 100, nil, true,
			head + "100 LIMIT 1 FOR UPDATE", nil, true},
		{"sqlite world zero keeps bound values", false, 100, ptr(int32(0)), false,
			head + "? AND `world_id` = ? LIMIT 1", []any{uint32(100), int32(0)}, true},
		{"sqlite maximum guid and negative world keep bound values", false, math.MaxUint32, ptr(int32(-5)), false,
			head + "? AND `world_id` = ? LIMIT 1", []any{uint32(math.MaxUint32), int32(-5)}, false},
		{"sqlite without world is unchanged", false, 100, nil, false,
			head + "100 LIMIT 1", nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			real := dbtest.New(t)
			dbtest.AddAccount(t, real, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw"})
			dbtest.AddPlayer(t, real, dbtest.Player{ID: 100, Name: "A", AccountID: 10})
			dbtest.AddPlayer(t, real, dbtest.Player{ID: 101, Name: "B", AccountID: 10, WorldID: math.MinInt32})
			dbtest.AddPlayer(t, real, dbtest.Player{ID: 102, Name: "C", AccountID: 10, WorldID: math.MaxInt32})
			dbtest.AddPlayer(t, real, dbtest.Player{ID: math.MaxUint32, Name: "D", AccountID: 10, WorldID: -5})
			if _, err := real.Exec("UPDATE `players` SET `save` = 0 WHERE `id` = 4294967295"); err != nil {
				t.Fatal(err)
			}
			var base db.Source = real
			if c.mysql {
				base = mysqlish{real}
			}
			spy := dbtest.NewSpy(base)
			tx, err := spy.NewScope().Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			spy.Reset()
			save, err := playerSaveFlag(tx, c.guid, c.world, c.lock)
			if err != nil {
				t.Fatal(err)
			}
			if save != c.wantSave {
				t.Errorf("save = %t, want %t", save, c.wantSave)
			}
			got := spy.Statements()
			if len(got) != 1 || got[0].Kind != "store" || !got[0].InTx {
				t.Fatalf("statements = %v", got)
			}
			if got[0].SQL != c.wantSQL {
				t.Errorf("SQL = %q, want %q", got[0].SQL, c.wantSQL)
			}
			if !reflect.DeepEqual(got[0].Args, c.wantArgs) {
				t.Errorf("args = %#v, want %#v", got[0].Args, c.wantArgs)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
