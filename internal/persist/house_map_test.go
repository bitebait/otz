// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/position"
)

func TestHouseListsRollback(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		list := HouseAccessList{ListID: 256, Text: "Novo"}
		failTrigger(t, d, "reject_house_list", "INSERT", "house_lists", "NEW.house_id = 2")
		if s.SaveHouses([]HouseRecord{{ID: 1, Owner: 101, Lists: []HouseAccessList{list}}, {ID: 2, Owner: 101, Lists: []HouseAccessList{list}}}) {
			t.Fatal("save succeeded after a list write failed")
		}
		wantRows(t, "owners", rows(t, d, "SELECT id, owner FROM houses WHERE world_id = 0 ORDER BY id", "id", "owner"),
			"id=1|owner=100", "id=2|owner=0")
		wantRows(t, "lists", rows(t, d, "SELECT listid FROM house_lists WHERE house_id = 1 AND world_id = 0 ORDER BY listid", "listid"),
			"listid=1", "listid=256", "listid=257")
	})
}

func TestTilesRollback(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		tiles := []TileRow{
			{ID: 11, HouseID: 1, Pos: position.New(100, 100, 7)},
			{ID: 22, HouseID: 2, Pos: position.New(101, 100, 7)},
		}
		items := []TileItemRow{{TileID: 11, SID: 1, ItemType: 1111}, {TileID: 22, SID: 1, ItemType: 2222}}
		if !s.SaveTiles(0, tiles, items) {
			t.Fatal("initial save failed")
		}
		failTrigger(t, d, "reject_tile_item", "INSERT", "tile_items", "NEW.itemtype = 9999")
		items[0].ItemType, items[1].ItemType = 1112, 9999
		if s.SaveTiles(0, tiles, items) {
			t.Fatal("save succeeded after a tile item write failed")
		}
		wantRows(t, "items", rows(t, d, "SELECT tile_id, itemtype FROM tile_items ORDER BY tile_id", "tile_id", "itemtype"),
			"tile_id=0|itemtype=1111", "tile_id=1|itemtype=2222")
	})
}

func TestLoadHouseTileItems(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		s, d := env(t)
		houseWorld(t, d)
		var tiles []TileRow
		var items []TileItemRow
		for id := uint32(0); id < 16; id++ {
			tiles = append(tiles, TileRow{ID: id, HouseID: 1, Pos: position.New(uint16(100+id), 100, 7)})
			if id != 15 {
				items = append(items, TileItemRow{TileID: id, SID: 1, ItemType: 1111, Attrs: []byte{0, 1}})
			}
		}
		items = append(items, TileItemRow{TileID: 0, SID: 2, PID: 1, ItemType: 2222, Count: -1})
		if !s.SaveTiles(0, append(tiles, TileRow{ID: 16, HouseID: 2, Pos: position.New(116, 100, 7)}),
			append(items, TileItemRow{TileID: 16, SID: 1, ItemType: 3333})) {
			t.Fatal("could not seed tiles and items")
		}
		mustExec(t, d, "INSERT INTO tiles (id, world_id, house_id, x, y, z) VALUES (0, 1, 1, 100, 100, 7)")
		mustExec(t, d, "INSERT INTO tile_items (tile_id, world_id, sid, itemtype, attributes) VALUES (0, 1, 3, 4444, X'01')")
		wantTiles, ok := s.LoadHouseTiles(0, 1)
		if !ok || len(wantTiles) != len(tiles) {
			t.Fatalf("legacy query loaded %d tiles, ok=%t", len(wantTiles), ok)
		}

		spy := dbtest.NewSpy(d)
		store := New(spy, testConfig())
		spy.Reset()
		gotTiles, gotItems, ok := store.LoadHouseTileItems(0, 1)
		if !ok || !slices.Equal(gotTiles, wantTiles) || len(gotItems) != 15 || len(spy.Statements()) != 2 {
			t.Fatalf("loaded %d tiles and %d item groups in %d queries, ok=%t", len(gotTiles), len(gotItems), len(spy.Statements()), ok)
		}
		if got := gotItems[0]; len(got) != 2 || got[0].SID != 2 || got[0].PID != 1 || got[0].Count != -1 ||
			got[0].ItemType != 2222 || got[1].SID != 1 || !slices.Equal(got[1].Attrs, []byte{0, 1}) || len(gotItems[15]) != 0 {
			t.Fatalf("items for populated and empty tiles: %+v, %+v", got, gotItems[15])
		}
		spy.Reset()
		if tiles, items, ok := store.LoadHouseTileItems(0, 99); !ok || len(tiles) != 0 || len(items) != 0 || len(spy.Statements()) != 1 {
			t.Fatalf("absent tiles: %v, %v, %t", tiles, items, ok)
		}
	})
}
