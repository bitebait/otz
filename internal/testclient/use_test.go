// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"bytes"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

type packetCase struct {
	name string
	got  []byte
	want []byte
}

func checkPacketBytes(t *testing.T, cases []packetCase) {
	t.Helper()
	for _, c := range cases {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s\n got % x\nwant % x", c.name, c.got, c.want)
		}
	}
}

func TestUsePackets(t *testing.T) {
	pos := position.Position{X: 32000, Y: 31000, Z: 7}
	checkPacketBytes(t, []packetCase{
		{"0x82 map, stackpos -1", useItemPacket(pos, 1387, -1, 9),
			[]byte{0x82, 0x00, 0x7D, 0x18, 0x79, 7, 0x6B, 0x05, 0xFF, 9}},
		{"0x82 stackpos 2, index 0", useItemPacket(pos, 1387, 2, 0),
			[]byte{0x82, 0x00, 0x7D, 0x18, 0x79, 7, 0x6B, 0x05, 2, 0}},
		{"0x82 hotkey", useItemPacket(HotkeyPos, 2273, 0, 0),
			[]byte{0x82, 0xFF, 0xFF, 0, 0, 0, 0xE1, 0x08, 0, 0}},
		{"0x82 inventory slot 6", useItemPacket(InventoryPos(6), 2376, 0, 0),
			[]byte{0x82, 0xFF, 0xFF, 6, 0, 0, 0x48, 0x09, 0, 0}},
		{"0x83", useItemExPacket(InventoryPos(6), 2268, 3, position.Position{X: 101, Y: 199, Z: 7}, 1387, -1),
			[]byte{0x83, 0xFF, 0xFF, 6, 0, 0, 0xDC, 0x08, 3, 101, 0, 199, 0, 7, 0x6B, 0x05, 0xFF}},
		{"0x83 hotkey", useItemExPacket(HotkeyPos, 2268, 0, pos, 0, 0),
			[]byte{0x83, 0xFF, 0xFF, 0, 0, 0, 0xDC, 0x08, 0, 0x00, 0x7D, 0x18, 0x79, 7, 0, 0, 0}},
		{"0x84", battleWindowPacket(InventoryPos(6), 2268, 0, 0x12345678),
			[]byte{0x84, 0xFF, 0xFF, 6, 0, 0, 0xDC, 0x08, 0, 0x78, 0x56, 0x34, 0x12}},
	})
	if InventoryPos(6) != (position.Position{X: 0xFFFF, Y: 6, Z: 0}) || HotkeyPos != (position.Position{X: 0xFFFF}) {
		t.Errorf("HotkeyPos %v, InventoryPos(6) %v", HotkeyPos, InventoryPos(6))
	}
}

const (
	cidDoorClosed = 0x04B9
	cidDoorOpen   = 0x04BA
	cidLeverLeft  = 0x0791
	cidLeverRight = 0x0792
	cidGround     = 0x0067
)

func tileAt(v *View, pos position.Position, cids ...uint16) {
	for _, c := range cids {
		v.Tiles[pos] = append(v.Tiles[pos], Thing{Item: &Item{ClientID: c}})
	}
}

func clientIDs(v *View, pos position.Position) (out []uint16) {
	for _, t := range v.Tiles[pos] {
		if t.Item != nil {
			out = append(out, t.Item.ClientID)
		}
	}
	return
}

func sameIDs(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Opening the door removes the old stack entry before inserting the new one.
func TestParseDoorOpensAndCloses(t *testing.T) {
	door := position.Position{X: 100, Y: 200, Z: 7}
	v := newView()
	tileAt(v, door, cidGround, cidDoorClosed)
	evs, err := parsePayload(cat([]byte{0x6C}, pos5(100, 200, 7), []byte{1},
		[]byte{0x6A}, pos5(100, 200, 7), []byte{1}, le16(cidDoorOpen)), v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Op != 0x6C || evs[0].Pos != door || evs[0].Stack != 1 ||
		evs[1].Op != 0x6A || evs[1].Pos != door || evs[1].Stack != 1 ||
		evs[1].Thing == nil || evs[1].Thing.Item == nil || evs[1].Thing.Item.ClientID != cidDoorOpen {
		t.Fatalf("events = %+v", evs)
	}
	if got := clientIDs(v, door); !sameIDs(got, []uint16{cidGround, cidDoorOpen}) {
		t.Errorf("tile after open = %v", got)
	}
	if _, err := parsePayload(cat([]byte{0x6C}, pos5(100, 200, 7), []byte{1},
		[]byte{0x6A}, pos5(100, 200, 7), []byte{1}, le16(cidDoorClosed)), v, testInfo); err != nil {
		t.Fatal(err)
	}
	if got := clientIDs(v, door); !sameIDs(got, []uint16{cidGround, cidDoorClosed}) {
		t.Errorf("tile after close = %v", got)
	}
	// Removing an unknown stack position leaves the tile unchanged.
	if _, err := parsePayload(cat([]byte{0x6C}, pos5(100, 200, 7), []byte{5}), v, testInfo); err != nil {
		t.Fatal(err)
	}
	if got := clientIDs(v, door); !sameIDs(got, []uint16{cidGround, cidDoorClosed}) {
		t.Errorf("tile after remove one stackpos that does not exist = %v", got)
	}
}

func TestParseLeverUpdate(t *testing.T) {
	lever := position.Position{X: 100, Y: 199, Z: 7}
	v := newView()
	tileAt(v, lever, cidGround, cidLeverLeft)
	evs, err := parsePayload(cat([]byte{0x6B}, pos5(100, 199, 7), []byte{1}, le16(cidLeverRight)), v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Op != 0x6B || evs[0].Pos != lever || evs[0].Stack != 1 || evs[0].Thing == nil ||
		evs[0].Thing.Item == nil || evs[0].Thing.Item.ClientID != cidLeverRight || evs[0].ID != 0 {
		t.Fatalf("events = %+v", evs)
	}
	if got := clientIDs(v, lever); !sameIDs(got, []uint16{cidGround, cidLeverRight}) {
		t.Errorf("tile = %v", got)
	}
	// The 0x0063 creature turn marker is not an item update.
	v.Creatures[0x10000001] = &Creature{ID: 0x10000001}
	evs, err = parsePayload(cat([]byte{0x6B}, pos5(100, 199, 7), []byte{2}, le16(0x63), []byte{1, 0, 0, 0x10, 3}), v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].ID != 0x10000001 || evs[0].Dir != 3 || v.Creatures[0x10000001].Dir != 3 {
		t.Fatalf("virar: %+v %v", evs, err)
	}
	if got := clientIDs(v, lever); !sameIDs(got, []uint16{cidGround, cidLeverRight}) {
		t.Errorf("tile after become = %v", got)
	}
}

func TestParseEquipSpeed(t *testing.T) {
	const self = 0x10000001
	v := newView()
	v.Self = self
	v.Creatures[self] = &Creature{ID: self, Speed: 234}
	evs, err := parsePayload(cat(
		[]byte{0x78, 8}, le16(cidSword),
		[]byte{0x8F, 0x01, 0x00, 0x00, 0x10, 0x12, 0x01},
		[]byte{0xA0}, statsBytes(150, 185, 50, 50),
	), v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || evs[0].Op != 0x78 || evs[0].Slot != 8 || evs[1].Op != 0x8F || evs[1].ID != self ||
		evs[1].Value != 274 || evs[2].Op != 0xA0 {
		t.Fatalf("events = %+v", evs)
	}
	if v.Creatures[self].Speed != 274 || v.Inventory[8] == nil || v.Inventory[8].ClientID != cidSword {
		t.Errorf("velocidade %d, slot 8 %+v", v.Creatures[self].Speed, v.Inventory[8])
	}
	evs, err = parsePayload(cat(
		[]byte{0x79, 8},
		[]byte{0x8F, 0x01, 0x00, 0x00, 0x10, 0xEA, 0x00},
		[]byte{0xA0}, statsBytes(150, 185, 50, 50),
	), v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 || evs[1].Value != 234 || v.Creatures[self].Speed != 234 || v.Inventory[8] != nil {
		t.Errorf("tirar: %+v, velocidade %d, slot 8 %+v", evs, v.Creatures[self].Speed, v.Inventory[8])
	}
	// An update for an unknown creature emits an event without altering state.
	evs, err = parsePayload(cat([]byte{0x8F, 0x09, 0x00, 0x00, 0x20, 0x2C, 0x01}), v, testInfo)
	if err != nil || len(evs) != 1 || evs[0].ID != 0x20000009 || evs[0].Value != 300 || v.Creatures[0x20000009] != nil {
		t.Errorf("unknown creature: %+v %v", evs, err)
	}
}

func TestFindItem(t *testing.T) {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	v := newView()
	v.Tiles[pos] = []Thing{{Item: &Item{ClientID: cidGround}}, {Creature: 0x10000001}, {Item: &Item{ClientID: cidDoorClosed}}}
	if st, ok := v.FindItem(pos, cidDoorClosed); !ok || st != 2 {
		t.Errorf("FindItem(door) = %d, %v; expected 2 (the creature account in the stackpos)", st, ok)
	}
	if st, ok := v.FindItem(pos, cidGround); !ok || st != 0 {
		t.Errorf("FindItem(ground) = %d, %v", st, ok)
	}
	if _, ok := v.FindItem(pos, cidLeverLeft); ok {
		t.Error("found item that is not on the tile")
	}
	if _, ok := v.FindItem(position.Position{X: 1, Y: 1, Z: 7}, cidGround); ok {
		t.Error("found item in unknown tile")
	}
}
