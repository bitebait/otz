// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"testing"

	"github.com/bitebait/otz/internal/position"
)

const cidBag = 0x0B5E

func openBag(v *View) {
	pkt := cat([]byte{0x6E, 3}, le16(cidBag), []byte{8, 0}, []byte("backpack"), []byte{20, 0, 2}, le16(cidSword), le16(cidArrow), []byte{4})
	if _, err := parsePayload(pkt, v, testInfo); err != nil {
		panic(err)
	}
}

func bagIDs(v *View, cid uint8) (out []uint16) {
	if c := v.Containers[cid]; c != nil {
		for _, it := range c.Items {
			out = append(out, it.ClientID)
		}
	}
	return
}

func TestParseContainerOpen(t *testing.T) {
	v := newView()
	pkt := cat([]byte{0x6E, 3}, le16(cidBag), []byte{8, 0}, []byte("backpack"), []byte{20, 0, 2}, le16(cidSword), le16(cidArrow), []byte{4})
	evs, err := parsePayload(pkt, v, testInfo)
	if err != nil || len(evs) != 1 {
		t.Fatalf("%+v %v", evs, err)
	}
	e := evs[0]
	if e.Op != 0x6E || e.CID != 3 || e.Container == nil || e.Container.ID != 3 || e.Container.ClientID != cidBag ||
		e.Container.Name != "backpack" || e.Container.Capacity != 20 || e.Container.HasParent || len(e.Container.Items) != 2 {
		t.Fatalf("event = %+v / %+v", e, e.Container)
	}
	if it := e.Container.Items[0]; it.ClientID != cidSword || it.HasCount {
		t.Errorf("item 0 = %+v", it)
	}
	if it := e.Container.Items[1]; it.ClientID != cidArrow || !it.HasCount || it.Count != 4 {
		t.Errorf("item 1 = %+v", it)
	}
	if c := v.Containers[3]; c == nil || c.Name != "backpack" || len(c.Items) != 2 {
		t.Fatalf("state = %+v", c)
	}
	// The event has a snapshot independent of the stored window.
	e.Container.Items[0].ClientID = 1
	if v.Containers[3].Items[0].ClientID != cidSword {
		t.Error("the event divide the list of items with the state")
	}

	// Reopening the same container ID replaces the window.
	evs, err = parsePayload([]byte{0x6E, 3, 0x5E, 0x0B, 0, 0, 8, 1, 0}, v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	if c := v.Containers[3]; c == nil || c.Name != "" || !c.HasParent || len(c.Items) != 0 || c.Capacity != 8 {
		t.Errorf("reopened = %+v", c)
	}
	if !evs[0].Container.HasParent {
		t.Error("hasParent did not arrive at the event")
	}
	if len(v.Containers) != 1 {
		t.Errorf("windows = %d", len(v.Containers))
	}
}

func TestParseContainerItems(t *testing.T) {
	v := newView()
	openBag(v)
	want := func(step string, ids ...uint16) {
		t.Helper()
		if got := bagIDs(v, 3); !sameIDs(got, ids) {
			t.Errorf("%s: window = %v, expected %v", step, got, ids)
		}
	}
	want("open", cidSword, cidArrow)

	evs, err := parsePayload(cat([]byte{0x70, 3}, le16(cidArrow), []byte{7}), v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x70 || evs[0].CID != 3 || evs[0].Item == nil || evs[0].Item.Count != 7 {
		t.Fatalf("0x70: %+v %v", evs, err)
	}
	want("0x70 inserts at the front", cidArrow, cidSword, cidArrow)
	if v.Containers[3].Items[0].Count != 7 {
		t.Errorf("count new of the = %d", v.Containers[3].Items[0].Count)
	}

	evs, err = parsePayload(cat([]byte{0x71, 3, 2}, le16(cidSword)), v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x71 || evs[0].CID != 3 || evs[0].Slot != 2 || evs[0].Item.ClientID != cidSword {
		t.Fatalf("0x71: %+v %v", evs, err)
	}
	want("0x71 replaces slot 2", cidArrow, cidSword, cidSword)

	evs, err = parsePayload([]byte{0x72, 3, 0}, v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x72 || evs[0].CID != 3 || evs[0].Slot != 0 {
		t.Fatalf("0x72: %+v %v", evs, err)
	}
	want("0x72 removes slot 0", cidSword, cidSword)
	if _, err := parsePayload([]byte{0x72, 3, 1}, v, testInfo); err != nil {
		t.Fatal(err)
	}
	want("0x72 removes slot 1", cidSword)

	// An unknown slot or window emits an event without altering state.
	for _, pkt := range [][]byte{{0x72, 3, 9}, cat([]byte{0x71, 3, 9}, le16(cidSword)), {0x72, 8, 0}, cat([]byte{0x70, 8}, le16(cidSword))} {
		evs, err := parsePayload(pkt, v, testInfo)
		if err != nil || len(evs) != 1 {
			t.Errorf("% x: %+v %v", pkt, evs, err)
		}
	}
	want("after out-of-range updates", cidSword)
	if v.Containers[8] != nil {
		t.Error("0x70 in a closed window opened the window")
	}

	evs, err = parsePayload([]byte{0x6F, 3}, v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x6F || evs[0].CID != 3 || v.Containers[3] != nil {
		t.Fatalf("0x6F: %+v %v, window %+v", evs, err, v.Containers[3])
	}
}

func TestParseUpdateTile(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	v := newView()
	tileAt(v, pos, cidGround, cidDoorClosed, cidLeverLeft)

	evs, err := parsePayload(cat([]byte{0x69}, pos5(100, 200, 7), le16(cidGround), le16(cidDoorOpen), []byte{0x00, 0xFF}), v, testInfo)
	if err != nil || len(evs) != 1 {
		t.Fatalf("%+v %v", evs, err)
	}
	if e := evs[0]; e.Op != 0x69 || e.Pos != pos || e.Flag || len(e.Things) != 2 || e.Things[1].Item == nil || e.Things[1].Item.ClientID != cidDoorOpen {
		t.Errorf("event = %+v", e)
	}
	if got := clientIDs(v, pos); !sameIDs(got, []uint16{cidGround, cidDoorOpen}) {
		t.Errorf("tile = %v, expected the new tile in place of the old one", got)
	}

	const cr = 0x10000001
	withCreature := cat([]byte{0x69}, pos5(100, 200, 7), le16(cidGround),
		le16(0x62), []byte{0x01, 0x00, 0x00, 0x10, 90, 2, 0x80, 0x00, 1, 2, 3, 4, 3, 7, 0xD7, 0xDC, 0x00, 0, 0, 1}, []byte{0x00, 0xFF})
	evs, err = parsePayload(withCreature, v, testInfo)
	if err != nil || len(evs) != 1 || len(evs[0].Things) != 2 || evs[0].Things[1].Creature != cr {
		t.Fatalf("with creature: %+v %v", evs, err)
	}
	if v.CreaturePos[cr] != pos || v.Creatures[cr] == nil || v.Creatures[cr].Health != 90 || v.Creatures[cr].Speed != 220 {
		t.Errorf("creature: put %v, %+v", v.CreaturePos[cr], v.Creatures[cr])
	}
	if _, err := parsePayload(cat([]byte{0x69}, pos5(100, 200, 7), le16(cidGround), []byte{0x00, 0xFF}), v, testInfo); err != nil {
		t.Fatal(err)
	}
	if p, ok := v.CreaturePos[cr]; ok {
		t.Errorf("the creature left the tile but remained in %v", p)
	}

	// 00 FF can represent a present tile with no entries.
	evs, err = parsePayload(cat([]byte{0x69}, pos5(101, 200, 7), []byte{0x00, 0xFF}), v, testInfo)
	if err != nil || evs[0].Flag || len(evs[0].Things) != 0 {
		t.Fatalf("empty tile: %+v %v", evs, err)
	}
	if _, ok := v.Tiles[position.Position{X: 101, Y: 200, Z: 7}]; !ok {
		t.Error("the empty tile and present did not enter the state")
	}

	// 01 FF removes a missing tile from the view.
	evs, err = parsePayload(cat([]byte{0x69}, pos5(100, 200, 7), []byte{0x01, 0xFF}), v, testInfo)
	if err != nil || len(evs) != 1 || !evs[0].Flag || len(evs[0].Things) != 0 {
		t.Fatalf("missing tile: %+v %v", evs, err)
	}
	if _, ok := v.Tiles[pos]; ok {
		t.Error("the missing tile still in the state")
	}
}

func TestParseCreatureOutfit(t *testing.T) {
	const id = 0x10000001
	idb := []byte{0x01, 0x00, 0x00, 0x10}
	v := newView()
	v.Creatures[id] = &Creature{ID: id, Outfit: Outfit{LookType: 128}}

	evs, err := parsePayload(cat([]byte{0x8E}, idb, []byte{0x0B, 0x01, 10, 20, 30, 40, 3}), v, testInfo)
	if err != nil || len(evs) != 1 {
		t.Fatalf("%+v %v", evs, err)
	}
	want := Outfit{LookType: 267, Head: 10, Body: 20, Legs: 30, Feet: 40, Addons: 3}
	if e := evs[0]; e.Op != 0x8E || e.ID != id || e.Current == nil || *e.Current != want || e.Flag {
		t.Errorf("regular outfit = %+v / %+v", e, e.Current)
	}
	if v.Creatures[id].Outfit != want {
		t.Errorf("the creature of the state was left with %+v", v.Creatures[id].Outfit)
	}

	evs, err = parsePayload(cat([]byte{0x8E}, idb, []byte{0x00, 0x00, 0xD7, 0x0B}), v, testInfo)
	if err != nil || *evs[0].Current != (Outfit{LookTypeEx: 0x0BD7}) || evs[0].Flag {
		t.Errorf("lookTypeEx = %+v %v", evs, err)
	}

	evs, err = parsePayload(cat([]byte{0x8E}, idb, []byte{0, 0, 0, 0}), v, testInfo)
	if err != nil || len(evs) != 1 || !evs[0].Flag || *evs[0].Current != (Outfit{}) {
		t.Fatalf("invisible = %+v %v", evs, err)
	}
	if v.Creatures[id].Outfit != (Outfit{}) {
		t.Errorf("the invisible creature was left with %+v", v.Creatures[id].Outfit)
	}

	evs, err = parsePayload(cat([]byte{0x8E, 0x09, 0x00, 0x00, 0x20}, []byte{0, 0, 0, 0}), v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].ID != 0x20000009 || v.Creatures[0x20000009] != nil {
		t.Errorf("unknown = %+v %v", evs, err)
	}
}

func TestParseReLoginAndFYI(t *testing.T) {
	v := newView()
	if v.Removed {
		t.Fatal("new View starts marked as removed")
	}
	evs, err := parsePayload([]byte{0x28}, v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x28 || !v.Removed {
		t.Fatalf("0x28: %+v %v removed=%v", evs, err, v.Removed)
	}

	evs, err = parsePayload(cat([]byte{0x15, 2, 0}, []byte("oi")), newView(), testInfo)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x15 || evs[0].Text != "oi" {
		t.Fatalf("0x15: %+v %v", evs, err)
	}

	// Container close precedes the death notification in the same frame.
	v = newView()
	openBag(v)
	evs, err = parsePayload([]byte{0x6F, 3, 0x28}, v, testInfo)
	if err != nil || len(evs) != 2 || evs[0].Op != 0x6F || evs[1].Op != 0x28 || !v.Removed || v.Containers[3] != nil {
		t.Fatalf("frame: %+v %v", evs, err)
	}
}

func TestThrowPackets(t *testing.T) {
	tile := position.Position{X: 100, Y: 200, Z: 7}
	checkPacketBytes(t, []packetCase{
		{"0x78 tile → slot 8", throwPacket(tile, 3079, 1, InventoryPos(8), 1),
			[]byte{0x78, 0x64, 0x00, 0xC8, 0x00, 0x07, 0x07, 0x0C, 0x01, 0xFF, 0xFF, 0x08, 0x00, 0x00, 0x01}},
		{"0x78 stackpos -1, count 100, tile to tile", throwPacket(tile, 2639, -1, position.Position{X: 101, Y: 200, Z: 7}, 100),
			[]byte{0x78, 0x64, 0x00, 0xC8, 0x00, 0x07, 0x4F, 0x0A, 0xFF, 0x65, 0x00, 0xC8, 0x00, 0x07, 0x64}},
		{"0x78 window 3, index 1 to tile", throwPacket(ContainerPos(3, 1), 3079, 1, tile, 1),
			[]byte{0x78, 0xFF, 0xFF, 0x43, 0x00, 0x01, 0x07, 0x0C, 0x01, 0x64, 0x00, 0xC8, 0x00, 0x07, 0x01}},
		{"0x78 slot to window 15, index 255", throwPacket(InventoryPos(6), 3079, 0, ContainerPos(15, 255), 1),
			[]byte{0x78, 0xFF, 0xFF, 0x06, 0x00, 0x00, 0x07, 0x0C, 0x00, 0xFF, 0xFF, 0x4F, 0x00, 0xFF, 0x01}},
		{"0x82 with window 15", useItemPacket(tile, 2854, 2, 15),
			[]byte{0x82, 0x64, 0x00, 0xC8, 0x00, 0x07, 0x26, 0x0B, 0x02, 0x0F}},
	})
	if p := ContainerPos(3, 1); p != (position.Position{X: 0xFFFF, Y: 0x43, Z: 1}) {
		t.Errorf("ContainerPos(3, 1) = %v", p)
	}
}

func TestThrowHelpersRefuseMissingThings(t *testing.T) {
	g := &Game{V: newView()}
	to := position.Position{X: 101, Y: 200, Z: 7}
	if err := g.ThrowFromSlot(8, to, 1); err == nil {
		t.Error("ThrowFromSlot with the empty slot did not fail")
	}
	if err := g.ThrowFromSlot(99, to, 1); err == nil {
		t.Error("ThrowFromSlot with slot outside of the range did not fail")
	}
	if err := g.ThrowFromContainer(3, 0, to, 1); err == nil {
		t.Error("ThrowFromContainer with the closed window did not fail")
	}
	openBag(g.V)
	if err := g.ThrowFromContainer(3, 2, to, 1); err == nil {
		t.Error("ThrowFromContainer with index outside of the window did not fail")
	}
	if err := g.ThrowFromTile(to, cidDoorClosed, to, 1); err == nil {
		t.Error("ThrowFromTile with the item outside of the tile did not fail")
	}
	if err := g.UseAt(to, cidDoorClosed, 0); err == nil {
		t.Error("UseAt with the item outside of the tile did not fail")
	}
}
