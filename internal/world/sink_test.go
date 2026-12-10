// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
)

func TestLoadMapLegacyRemapPreservesPlainItems(t *testing.T) {
	const (
		groundID    = 103
		legacyID    = 2640
		finalID     = 6132
		outerBagID  = 1987
		attackValue = 17
	)
	// The catalog lists 6132 as a container, but transforming 2640 produces a base Item.
	cat := houseDoorCatalog(t, `<item id="6132"><attribute key="type" value="container"/><attribute key="containersize" value="4"/></item>`)
	g := houseDoorGame(t, cat)
	if direct := g.CreateItem(finalID, 0); direct == nil || !direct.IsContainer() {
		t.Fatal("the factory must create a container for a direct request from 6132")
	}

	props := (&blob{}).u8(byte(ATTR_CONTAINER_ITEMS)).u32(0).bytes()
	direct := otbm.ItemData{ID: finalID, Props: props}
	remapped := otbm.ItemData{ID: finalID, LegacyRemap: true, Props: props}
	sink := g.MapSink()
	if !sink.ValidateItem(&direct) || sink.ValidateItem(&remapped) {
		t.Error("exclusive container attribute should only validate on direct request")
	}

	path := filepath.Join(t.TempDir(), "bl075.otbm")
	data := (&blob{}).u32(0).u8(otb.NodeStart, otbm.NodeRootV2).
		u32(2).u16(16).u16(16).u32(3).u32(15).
		u8(otb.NodeStart, otbm.NodeMapData, otb.NodeStart, otbm.NodeTileArea).
		u16(10).u16(10).u8(7).
		u8(otb.NodeStart, otbm.NodeTile, 0, 0, otbm.AttrItem).u16(groundID).
		u8(otbm.AttrItem).u16(legacyID).
		u8(otb.NodeStart, otbm.NodeItem).u16(outerBagID).
		u8(otb.NodeStart, otbm.NodeItem).u16(finalID).
		u8(otb.NodeStart, otbm.NodeItem).u16(legacyID).u8(byte(ATTR_ATTACK)).u32(attackValue).
		u8(otb.NodeEnd, otb.NodeEnd, otb.NodeEnd, otb.NodeEnd, otb.NodeEnd, otb.NodeEnd, otb.NodeEnd)
	if err := os.WriteFile(path, data.bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := g.LoadMapOTBM(path); err != nil {
		t.Fatal(err)
	}

	tile := g.Map.TileAt(pos(10, 10, 7))
	if tile == nil || tile.ground == nil || tile.ground.ID != groundID || len(tile.Items()) != 2 {
		t.Fatal("load must publish the floor and the two top items")
	}
	var inline, outer *Item
	for _, it := range tile.Items() {
		switch it.ID {
		case finalID:
			inline = it
		case outerBagID:
			outer = it
		}
	}
	if inline == nil || inline.kind != kindItem || inline.Tile() != tile {
		t.Error("Inline item should publish the final ID as Base Item")
	}
	if outer == nil || !outer.IsContainer() || len(outer.Contents()) != 1 {
		t.Fatal("the outer backpack must retain the inner container")
	}
	inner := outer.Contents()[0]
	if inner.ID != finalID || !inner.IsContainer() || inner.parentContainer() != outer || len(inner.Contents()) != 1 {
		t.Fatal("a direct request for the final ID must keep the child and its parent link")
	}
	leaf := inner.Contents()[0]
	if leaf.ID != finalID || leaf.kind != kindItem || leaf.parentContainer() != inner || leaf.Tile() != tile {
		t.Error("the remapped child must publish the final ID as the base item inside the chain")
	}
	if attack, _ := leaf.attrs.Int("attack"); attack != attackValue {
		t.Errorf("remapped child attack = %d, expected %d", attack, attackValue)
	}
}

func TestMapSinkValidatesDiscardedItemTree(t *testing.T) {
	g, _ := newTestGame(t)
	scripts := &recScripts{}
	g.Scripts = scripts
	data := otbm.ItemData{
		ID:    1987,
		Props: []byte{byte(ATTR_UNIQUE_ID), 0x34, 0x12, 0},
		Children: []otbm.ItemData{
			{ID: 2376, Props: []byte{byte(ATTR_ATTACK), 1}},
		},
	}
	sink := &mapLoadSink{MapSink: MapSink{g}}
	if sink.ValidateItem(&data) {
		t.Error("truncated ATTACK on the child was accepted")
	}
	data.Children[0].Props = []byte{byte(ATTR_ATTACK), 1, 0, 0, 0, 0}
	if !sink.ValidateItem(&data) {
		t.Error("valid tree refused")
	}
	if scripts.uniqueAdds != 0 {
		t.Errorf("the item queued for discard registered %d UID(s)", scripts.uniqueAdds)
	}
	if err := sink.Tile(pos(110, 105, 7), 0, false, 0, []otbm.ItemData{data}); err != nil || scripts.uniqueAdds != 1 {
		t.Errorf("normal load: err=%v, %d UID(s)", err, scripts.uniqueAdds)
	}
}

func TestLoadMapOTBMHouseTileIDs(t *testing.T) {
	g, _ := newTestGame(t)
	const ground, wall, movable uint16 = 103, 386, 1987
	cases := []struct {
		name    string
		node    byte
		houseID uint32
	}{
		{"regular tile", otbm.NodeTile, 0},
		{"house ID zero", otbm.NodeHouseTile, 0},
		{"house at maximum uint32", otbm.NodeHouseTile, 0xffffffff},
	}

	data := (&blob{}).u32(0).u8(otb.NodeStart, otbm.NodeRootV2).
		u32(2).u16(16).u16(16).u32(3).u32(15).
		u8(otb.NodeStart, otbm.NodeMapData, otb.NodeStart, otbm.NodeTileArea).
		u16(10).u16(10).u8(7)
	for x, tc := range cases {
		props := (&blob{}).u8(byte(x), 0)
		if tc.node == otbm.NodeHouseTile {
			props.u32(tc.houseID)
		}
		for _, id := range []uint16{ground, wall, movable} {
			props.u8(otbm.AttrItem).u16(id)
		}
		data.u8(otb.NodeStart, tc.node)
		for _, b := range props.bytes() {
			switch b {
			case otb.EscapeChar, otb.NodeStart, otb.NodeEnd:
				data.u8(otb.EscapeChar)
			}
			data.u8(b)
		}
		data.u8(otb.NodeEnd)
	}
	data.u8(otb.NodeEnd, otb.NodeEnd, otb.NodeEnd)
	path := filepath.Join(t.TempDir(), "bl073.otbm")
	if err := os.WriteFile(path, data.bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	header, err := g.LoadMapOTBM(path)
	if err != nil {
		t.Fatal(err)
	}
	if tiles, houses := g.Map.TileCount(), g.Houses.Len(); tiles != 3 || houses != 2 {
		t.Errorf("map has %d tiles and %d homes, expected 3 and 2", tiles, houses)
	}
	wantWarnings := []string{
		"[Warning - IOMap::loadMap] Movable item in house: 0, item type: 1987, at position 11/10/7",
		"[Warning - IOMap::loadMap] Movable item in house: 4294967295, item type: 1987, at position 12/10/7",
	}
	if !slices.Equal(header.Warnings, wantWarnings) {
		t.Errorf("%q warnings, expected %q", header.Warnings, wantWarnings)
	}

	for x, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tile := g.Map.TileAt(pos(uint16(10+x), 10, 7))
			if tile == nil {
				t.Fatal("missing tile")
			}
			isHouse := tc.node == otbm.NodeHouseTile
			if tile.IsHouseTile() != isHouse || tile.IsDynamic() != isHouse || tile.HasFlag(TILESTATE_PROTECTIONZONE) != isHouse {
				t.Errorf("flags %b, expected a dynamic house tile in a PZ: %v", tile.Flags(), isHouse)
			}
			wantCount := 2
			if isHouse {
				wantCount = 1
				h := g.HouseByID(tc.houseID)
				if h == nil || h.ID() != tc.houseID || tile.House() != h || len(h.Tiles()) != 1 || h.Tiles()[0] != tile {
					t.Errorf("Incorrect connection with the %d house", tc.houseID)
				}
			} else if tile.House() != nil {
				t.Error("a plain tile linked to a house")
			}
			if got := tile.Ground(); got == nil || got.ID != ground {
				t.Errorf("%v floor, expected %d item", got, ground)
			}
			var ids []uint16
			for _, item := range tile.Items() {
				ids = append(ids, item.ID)
			}
			if len(ids) != wantCount || !slices.Contains(ids, wall) || slices.Contains(ids, movable) == isHouse {
				t.Errorf("%v items, expected %d wall and mobile %d only in common tile", ids, wall, movable)
			}
		})
	}
}
