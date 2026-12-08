// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/otbm"
)

func TestLoadTileDiscardsDuplicateBeforeAttachingToHouse(t *testing.T) {
	g, _ := newTestGame(t)
	scripts := &fakeScripts{}
	g.Scripts = scripts
	at := pos(12, 14, 7)
	if err := g.LoadTile(at, 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	accepted := g.Map.TileAt(at)
	specs := []otbm.ItemData{{ID: 1987, Props: new(blob).u8(uint8(ATTR_UNIQUE_ID)).u16(4311).bytes()}}
	for _, houseID := range []uint32{1, 2} {
		if err := g.LoadTile(at, 0, houseID, specs); err != nil {
			t.Fatal(err)
		}
	}
	house := g.Houses.Get(1, false)
	if g.Map.TileAt(at) != accepted || len(house.tiles) != 1 || house.tiles[0] != accepted ||
		g.Houses.Get(2, false) != nil || len(scripts.added) != 0 {
		t.Fatal("duplicate tile changed the map, house list or UID index")
	}
}
