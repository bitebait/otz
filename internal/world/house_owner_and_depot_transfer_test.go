// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/persist"
)

func TestBinaryPendingHouseWithoutBlobs(t *testing.T) {
	for _, table := range []string{"house_data", "tile_store"} {
		t.Run(table, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
			d, store := newSQLiteWorldFixtureStore(t)
			if table == "tile_store" {
				execWorldFixtureSQL(t, d, "CREATE TABLE tile_store (house_id INTEGER, world_id INTEGER, data BLOB NOT NULL)")
				store = persist.New(d, persist.Config{TileBasedHouseStorage: true})
			}
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name, clear) VALUES (1, 3, 'Empty', 1), (2, 0, 'Other', 0)")
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.saves.transfer = fixtureTransfer(d, table == "tile_store", false)
				other := g.Houses.Get(2, true)
				at := pos(112, 107, 7)
				tile := newTile(at, true, other)
				tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
				replaceTile(g, tile)
				other.AddTile(tile)
				data := (&blob{}).u16(at.X).u16(at.Y).u8(uint8(at.Z)).u32(1).
					u16(s.ids.plain).u8(uint8(ATTR_END)).bytes()
				if !store.SaveHouseData(0, []persist.HouseBlob{{HouseID: other.id, Data: data}}) || !g.LoadHouseState() || !h.pending {
					t.Fatal("could not seed the pending house and the other house's blob")
				}
				before := tile.ThingCount()
				if !g.LoadHouseItems() || h.pending || tile.ThingCount() != before+1 {
					t.Fatal("load must clear the empty house's pending flag and load the other house's item")
				}
				if dbtest.Count(t, d, "SELECT clear AS n FROM houses WHERE id = 1") != 0 {
					t.Fatal("boot transfer must clear the durable flag")
				}
			})
		})
	}
}
