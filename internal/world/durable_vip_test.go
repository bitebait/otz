// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestRetainedPlayerSavePreservesOnlineAccountVIP(t *testing.T) {
	const (
		accountID = 10
		latestID  = 101
		orphanID  = 102
		earlierID = 103
	)
	for _, tc := range []struct {
		name         string
		transfer     bool
		includeStale bool
		stageOrphan  bool
	}{
		{name: "world"},
		{name: "linked transfer", transfer: true},
		{name: "retry with stale record", transfer: true, includeStale: true},
		{name: "staged retained player", transfer: true, stageOrphan: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := worldBenchGame()
			d := newAccountVIPFixture(t)
			dbtest.AddAccount(t, d, dbtest.Account{ID: accountID, Name: "account", Password: "pw"})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: latestID, AccountID: accountID, Name: "Alice", Vocation: 4})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: orphanID, AccountID: accountID, Name: "Bob", Vocation: 4})
			dbtest.AddPlayer(t, d, dbtest.Player{ID: earlierID, AccountID: accountID, Name: "Carol", Vocation: 4})
			store := persist.New(d, persist.Config{})
			writer := persist.NewWorldSaveWriter(d, persist.Config{})
			g.Players, g.saves.transfer = store, writer
			place := func(name string, guid uint32, x uint16, vip []uint32) *Player {
				p := g.newPlayer(name, nil)
				p.guid, p.accountID, p.vipList = guid, accountID, vip
				p.health, p.healthMax = 150, 150
				at := position.New(x, 100, 7)
				worldBenchTile(g, at)
				if !g.internalPlaceCreature(&p.Creature, at, true) {
					t.Fatalf("could not place %s", name)
				}
				return p
			}

			orphan := place("Bob", orphanID, 100, []uint32{earlierID})
			lastRecord := orphan.transferRecord(false)
			g.saves.durable.links.union(durableKey{id: orphanID}, durableKey{id: latestID})
			g.keepOrphan(orphan, lastRecord)
			detachSession(t, g, orphan)

			earlier := place("Carol", earlierID, 101, nil)
			latest := place("Alice", latestID, 102, []uint32{orphanID})

			var result persist.WorldSaveResult
			if tc.transfer {
				batch := persist.TransferBatch{Players: []persist.TransferPlayer{
					earlier.transferRecord(false), latest.transferRecord(false),
				}}
				var st *stage
				if tc.includeStale {
					batch.Players = append(batch.Players, lastRecord)
				}
				if tc.stageOrphan {
					st = &stage{g: g}
					retained := g.saves.durable.orphans[orphan.guid]
					offline := g.offlinePlayer(retained.name, &retained.tp.Record, retained.epoch)
					for _, p := range []*Player{earlier, latest, offline} {
						st.player(p, false, nil)
					}
					var err error
					batch, err = st.build()
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := g.closeBatch(&batch, st); err != nil {
					t.Fatal(err)
				}
				result = writer.Transfer(t.Context(), batch)
			} else {
				batch, _ := g.snapshotWorld(false)
				result = writer.SaveWorld(t.Context(), batch)
			}
			if result.Outcome != persist.WorldSaveCommitted || result.Err != nil {
				t.Fatalf("save did not commit: %+v", result)
			}
			want := []uint32{orphanID}
			if got := loadWorldFixturePlayer(t, store, "Alice").VIP; !slices.Equal(got, want) {
				t.Fatalf("account VIP list = %v, want %v", got, want)
			}
		})
	}
}

func newAccountVIPFixture(t *testing.T) db.Handle {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "..", "schemas", "sqlite.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "world.s3db")
	installer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = installer.ExecContext(t.Context(), string(schema))
	if err := errors.Join(err, installer.Close()); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(db.Options{Type: "sqlite", File: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	return d
}
