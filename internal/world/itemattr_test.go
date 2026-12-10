// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/otb"
)

func TestLegacyAttributes(t *testing.T) {
	g, _ := newTestGame(t)
	id := pick(t, g)
	item := mustItem(t, g, id.plain, 0)
	data := (&blob{}).u8(uint8(ATTR_SHOOTRANGE)).u32(0xfffffffd).
		u8(uint8(ATTR_ACTION_ID)).u16(100).u8(uint8(ATTR_END))
	if !item.UnserializeAttr(ps(data.bytes())) || item.shootRangeValue() != -3 || item.ActionID() != 100 {
		t.Fatal("32 bits shootrange attribute untangled the next attribute")
	}
	truncated := (&blob{}).u8(uint8(ATTR_SHOOTRANGE), 0, 0, 0)
	if item.UnserializeAttr(ps(truncated.bytes())) {
		t.Fatal("accepted an incomplete shootrange attribute")
	}

	depot := mustItem(t, g, id.depot, 0)
	depot.attrs.SetInt("depotid", 17)
	depot.internalAddThing(mustItem(t, g, id.plain, 0))
	var writer otb.PropWriteStream
	saveItem(&writer, depot)
	parent := mustItem(t, g, id.container, 0)
	if !g.loadHouseItem(ps(writer.Bytes()), cyl{c: parent}, false, true) || len(parent.Contents()) != 1 {
		t.Fatal("serialized depot not loaded")
	}
	loaded := parent.Contents()[0]
	if loaded.kind != kindDepot || loaded.intAttr("depotid", 0) != 17 ||
		len(loaded.Contents()) != 1 || loaded.Contents()[0].ID != id.plain {
		t.Fatal("serialized depot lost its content")
	}
}

func FuzzItemUnserializeAttr(f *testing.F) {
	g, _ := newTestGame(f)
	id := pick(f, g)
	for _, data := range [][]byte{
		{}, {byte(ATTR_END)}, {byte(ATTR_COUNT), 17},
		{byte(ATTR_TEXT), 1, 0, 'x'}, {byte(ATTR_TEXT), 2, 0, 'x'},
		{byte(ATTR_TELE_DEST), 4, 0, 5, 0, 7},
		{byte(ATTR_CONTAINER_ITEMS), 1, 0, 0, 0},
		{byte(ATTR_ATTRIBUTE_MAP), 1, 0},
	} {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, itemID := range []uint16{id.plain, id.stack, id.fluid, id.container, id.depot, id.teleport, id.door, id.bed} {
			mustItem(t, g, itemID, 0).UnserializeAttr(ps(data))
		}
	})
}
