// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func pos5(x, y uint16, z byte) []byte { return []byte{byte(x), byte(x >> 8), byte(y), byte(y >> 8), z} }

func le16(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func statsBytes(hp, maxHP uint16, mana, maxMana uint16) []byte {
	return []byte{byte(hp), byte(hp >> 8), byte(maxHP), byte(maxHP >> 8), 0x10, 0x27, 0, 0, 0x40, 0x1F, 0, 0,
		20, 0, 0, byte(mana), byte(mana >> 8), byte(maxMana), byte(maxMana >> 8), 10, 0, 100, 0xD8, 0x09}
}

const (
	cidArrow  = 0x0BD7
	cidSplash = 0x0800
	cidSword  = 0x0900
)

func testInfo(cid uint16) ItemKind {
	switch cid {
	case cidArrow, cidSplash:
		return ItemKind{HasCount: true}
	}
	return ItemKind{}
}

func decode(t *testing.T, payload []byte) []Event {
	t.Helper()
	evs, err := parsePayload(payload, newView(), testInfo)
	if err != nil {
		t.Fatalf("parsePayload: %v", err)
	}
	return evs
}

func TestParseOpcodeFamilyBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, wantError string
		tail, raw       []byte
		op              byte
	}{
		{"unknown stops", "testclient: unknown outgoing opcode: 0xFF", []byte{0xFF, 0x28}, []byte{0x28}, 0xFF},
		{"known truncation", "testclient: packet truncated at opcode 0xA2", []byte{0xA2, 1}, nil, 0xA2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &View{}
			events, err := parsePayload(append([]byte{0x6F, 2, 0x1E}, tc.tail...), v, nil)
			if err == nil || err.Error() != tc.wantError {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if len(events) != 3 || events[0].Op != 0x6F || events[0].CID != 2 || events[1].Op != 0x1E ||
				events[2].Op != tc.op || string(events[2].Raw) != string(tc.raw) || v.Removed {
				t.Fatalf("unexpected events: %+v, removed=%v", events, v.Removed)
			}
		})
	}
}

func TestParseDistanceShoot(t *testing.T) {
	from, to := position.Position{X: 100, Y: 200, Z: 7}, position.Position{X: 102, Y: 200, Z: 7}
	// The damage number precedes the projectile. Arrow effect 2 is encoded as 3.
	evs := decode(t, cat([]byte{0x84}, pos5(102, 200, 7), []byte{180, 2, 0, '1', '5'},
		[]byte{0x85}, pos5(100, 200, 7), pos5(102, 200, 7), []byte{3}))
	if len(evs) != 2 || evs[0].Op != 0x84 || evs[1].Op != 0x85 {
		t.Fatalf("events = %+v", evs)
	}
	if e := evs[0]; e.Color != 180 || e.Text != "15" || e.Pos != to {
		t.Errorf("0x84 = %+v", e)
	}
	if e := evs[1]; e.Old != from || e.Pos != to || e.Value != 2 {
		t.Errorf("0x85 = %+v, expected Old=%v Put=%v Value=2 (byte 3 on the wire)", e, from, to)
	}
	// Wire projectile IDs are one higher than the server effect IDs.
	for _, c := range []struct{ wire, value byte }{{5, 4}, {1, 0}, {42, 41}} {
		evs = decode(t, cat([]byte{0x85}, pos5(1, 2, 3), pos5(4, 5, 6), []byte{c.wire}))
		if len(evs) != 1 || evs[0].Value != uint32(c.value) || evs[0].Old != (position.Position{X: 1, Y: 2, Z: 3}) ||
			evs[0].Pos != (position.Position{X: 4, Y: 5, Z: 6}) {
			t.Errorf("wire %d: %+v, expected Value=%d", c.wire, evs, c.value)
		}
	}
}

func TestParseDistanceShootMalformed(t *testing.T) {
	good := cat([]byte{0x85}, pos5(1, 2, 3), pos5(4, 5, 6), []byte{3})
	for n := 1; n < len(good); n++ {
		if _, err := parsePayload(good[:n], newView(), testInfo); err == nil {
			t.Errorf("cut 0x85 in %d bytes did not fail", n)
		}
	}
	zero := cat([]byte{0x85}, pos5(1, 2, 3), pos5(4, 5, 6), []byte{0})
	if _, err := parsePayload(zero, newView(), testInfo); err == nil || !strings.Contains(err.Error(), "effect 0") {
		t.Errorf("effect 0 on the wire: err = %v", err)
	}
}

func TestParseSwordHitSequence(t *testing.T) {
	deal := "You deal 10 damage to Bob."
	v := newView()
	evs, err := parsePayload(cat(
		[]byte{0x6A}, pos5(101, 200, 7), []byte{1}, append(le16(cidSplash), 0x05),
		[]byte{0x83}, pos5(101, 200, 7), []byte{2},
		[]byte{0x84}, pos5(101, 200, 7), []byte{180, 2, 0, '1', '0'},
		[]byte{0xB4, 0x16, byte(len(deal)), 0}, []byte(deal),
		[]byte{0x86, 0x78, 0x56, 0x34, 0x12, 0xD4},
		[]byte{0x8C, 0x78, 0x56, 0x34, 0x12, 80},
		[]byte{0xA1}, []byte{10, 0, 10, 0, 11, 6, 10, 0, 10, 0, 10, 0, 10, 0},
	), v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	ops := make([]byte, len(evs))
	for i, e := range evs {
		ops[i] = e.Op
	}
	if string(ops) != string([]byte{0x6A, 0x83, 0x84, 0xB4, 0x86, 0x8C, 0xA1}) {
		t.Fatalf("order of the opcodes = % x", ops)
	}
	if e := evs[0]; e.Pos != (position.Position{X: 101, Y: 200, Z: 7}) || e.Stack != 1 || e.Thing == nil ||
		e.Thing.Item == nil || e.Thing.Item.ClientID != cidSplash || !e.Thing.Item.HasCount || e.Thing.Item.Count != 0x05 {
		t.Errorf("0x6A splash = %+v", e)
	}
	if got := v.ThingsAt(position.Position{X: 101, Y: 200, Z: 7}); len(got) != 1 || got[0].Item == nil || got[0].Item.ClientID != cidSplash {
		t.Errorf("the splash did not enter the tile: %+v", got)
	}
	if e := evs[1]; e.Value != 1 {
		t.Errorf("0x83 Value = %d, expected the effect 1", e.Value)
	}
	if e := evs[2]; e.Color != 180 || e.Text != "10" {
		t.Errorf("0x84 = %+v", e)
	}
	if e := evs[3]; e.Class != 0x16 || e.Text != deal {
		t.Errorf("0xB4 = %+v", e)
	}
	if e := evs[4]; e.ID != 0x12345678 || e.Color != 0xD4 {
		t.Errorf("0x86 = %+v", e)
	}
	if e := evs[5]; e.ID != 0x12345678 || e.Value != 80 {
		t.Errorf("0x8C = %+v", e)
	}
	if s := evs[6].Skills; s == nil || s[2] != [2]uint8{11, 6} || v.Skills[2] != [2]uint8{11, 6} {
		t.Errorf("0xA1 = %+v, expected sword 11 with 6%%", s)
	}
}

func TestParseAmmoAndWeaponSlot(t *testing.T) {
	v := newView()
	evs, err := parsePayload(cat(
		[]byte{0xA0}, statsBytes(150, 185, 50, 50),
		cat([]byte{0x78, 10}, le16(cidArrow), []byte{4}),
		[]byte{0xA0}, statsBytes(150, 185, 48, 50),
		cat([]byte{0x78, 6}, le16(cidSword)),
		[]byte{0x79, 10},
		[]byte{0xA0}, statsBytes(150, 185, 48, 50),
	), v, testInfo)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 6 {
		t.Fatalf("%d events: %+v", len(evs), evs)
	}
	if s := evs[0].Stats; s == nil || s.Mana != 50 || s.MaxMana != 50 || s.Health != 150 || s.Level != 20 || s.MagicLevel != 10 {
		t.Errorf("0xA0 #1 = %+v", s)
	}
	if e := evs[1]; e.Slot != 10 || e.Item == nil || e.Item.ClientID != cidArrow || !e.Item.HasCount || e.Item.Count != 4 {
		t.Errorf("0x78 ammunition = %+v", e)
	}
	if s := evs[2].Stats; s == nil || s.Mana != 48 {
		t.Errorf("0xA0 #2 = %+v", s)
	}
	if e := evs[3]; e.Slot != 6 || e.Item == nil || e.Item.ClientID != cidSword || e.Item.HasCount {
		t.Errorf("0x78 weapon = %+v", e)
	}
	if v.Inventory[6] == nil || v.Inventory[6].ClientID != cidSword {
		t.Errorf("inventory slot 6 = %+v", v.Inventory[6])
	}
	if e := evs[4]; e.Op != 0x79 || e.Slot != 10 || v.Inventory[10] != nil {
		t.Errorf("0x79 = %+v, slot 10 = %+v", e, v.Inventory[10])
	}
	if v.Stats.Mana != 48 {
		t.Errorf("View.Stats.Mana = %d", v.Stats.Mana)
	}
}

// An area effect yields one 0x83 and one 0x84 per victim, in order.
func TestParseAreaFrame(t *testing.T) {
	evs := decode(t, cat(
		[]byte{0x83}, pos5(101, 197, 7), []byte{8},
		[]byte{0x84}, pos5(101, 197, 7), []byte{192, 2, 0, '1', '0'},
		[]byte{0x83}, pos5(100, 199, 7), []byte{8},
		[]byte{0x84}, pos5(100, 199, 7), []byte{192, 2, 0, '1', '0'},
	))
	if len(evs) != 4 {
		t.Fatalf("%d events: %+v", len(evs), evs)
	}
	for i, want := range []struct {
		op  byte
		pos position.Position
	}{{0x83, position.Position{X: 101, Y: 197, Z: 7}}, {0x84, position.Position{X: 101, Y: 197, Z: 7}},
		{0x83, position.Position{X: 100, Y: 199, Z: 7}}, {0x84, position.Position{X: 100, Y: 199, Z: 7}}} {
		if evs[i].Op != want.op || evs[i].Pos != want.pos {
			t.Errorf("event %d = %+v, expected 0x%02X in %v", i, evs[i], want.op, want.pos)
		}
	}
	if evs[0].Value != 7 || evs[1].Color != 192 || evs[1].Text != "10" {
		t.Errorf("values: %+v %+v", evs[0], evs[1])
	}
}

func TestParsePayloadRejectsTruncatedSocialPackets(t *testing.T) {
	full := map[string][]byte{
		"0xAB": cat([]byte{0xAB, 2}, le16(5), s16("Game-Chat"), le16(9), s16("Help")),
		"0xAC": cat([]byte{0xAC}, le16(6), s16("Trade")),
		"0xAD": cat([]byte{0xAD}, s16("Bob")),
		"0xAE": cat([]byte{0xAE}, le16(3)),
		"0xAF": cat([]byte{0xAF}, s16("B")),
		"0xB0": cat([]byte{0xB0}, s16("B")),
		"0xB2": cat([]byte{0xB2}, le16(100), s16("A's Channel")),
		"0xB3": cat([]byte{0xB3}, le16(100)),
		"0x96": cat([]byte{0x96}, u32b(7), le16(0x0A2D), le16(512), s16("Dear"), s16("Ana"), s16("1/1/2026 0:0:0")),
		"0x97": cat([]byte{0x97, 0}, u32b(77), s16("Ana")),
	}
	for name, pkt := range full {
		if _, err := parsePayload(pkt, newView(), nil); err != nil {
			t.Errorf("%s whole returned error: %v", name, err)
		}
		for n := 1; n < len(pkt); n++ {
			if _, err := parsePayload(pkt[:n], newView(), nil); err == nil {
				t.Errorf("%s truncated in %d bytes did not fail", name, n)
			}
		}
	}
	if evs, err := parsePayload([]byte{0xB1}, newView(), nil); err != nil || len(evs) != 1 {
		t.Errorf("0xB1: %+v %v", evs, err)
	}
	// A truncated channel packet leaves the channel state untouched.
	v := newView()
	if _, err := parsePayload(cat([]byte{0xAC}, le16(6), []byte{9, 0, 'T'}), v, nil); err == nil || len(v.Channels) != 0 {
		t.Errorf("0xAC truncated: err=%v channels=%v", err, v.Channels)
	}
}

func TestParsePayloadAppliesChannelEventsInOrder(t *testing.T) {
	v := newView()
	pkt := cat(
		[]byte{0xB2}, le16(100), s16("A's Channel"),
		[]byte{0xB4, 0x13}, s16("B has been invited."),
		[]byte{0xAC}, le16(9), s16("Help"),
		[]byte{0xB3}, le16(100),
	)
	evs, err := parsePayload(pkt, v, nil)
	if err != nil {
		t.Fatal(err)
	}
	ops := []byte{}
	for _, e := range evs {
		ops = append(ops, e.Op)
	}
	if !bytes.Equal(ops, []byte{0xB2, 0xB4, 0xAC, 0xB3}) {
		t.Fatalf("ops = % x", ops)
	}
	if len(v.Channels) != 1 || v.Channels[9] != "Help" {
		t.Errorf("View.Channels = %v", v.Channels)
	}
}

func TestParsePayloadDecodesWaitingAndPlayerUpdates(t *testing.T) {
	v := newView()
	id := uint32(0xFEDCBA98)
	v.Creatures[id] = &Creature{ID: id}
	v.VIP[id] = VIPEntry{Name: "Bob"}
	for _, tc := range []struct {
		frame []byte
		check func(Event) bool
	}{
		{[]byte{0x16, 1, 0, 'W', 120}, func(e Event) bool { return e.Text == "W" && e.Value == 120 }},
		{[]byte{0x91, 0x98, 0xBA, 0xDC, 0xFE, 10}, func(e Event) bool {
			return e.ID == id && e.Value == 10 && v.Creatures[id].Shield == 10
		}},
		{[]byte{0x92, 0x98, 0xBA, 0xDC, 0xFE, 1}, func(e Event) bool {
			return e.ID == id && e.Value == 1 && v.Creatures[id].Blocking
		}},
		{[]byte{0xD3, 0x98, 0xBA, 0xDC, 0xFE}, func(e Event) bool {
			return e.ID == id && e.Flag && v.VIP[id] == (VIPEntry{Name: "Bob", Online: true})
		}},
		{[]byte{0xD4, 0x98, 0xBA, 0xDC, 0xFE}, func(e Event) bool {
			return e.ID == id && !e.Flag && v.VIP[id] == (VIPEntry{Name: "Bob"})
		}},
		{[]byte{0xDC, 0x80}, func(e Event) bool { return e.Value == 128 }},
		{[]byte{0xDD, 0xFF, 0xFF, 0x40, 0, 0x80, 0xFF, 1, 0, 'M'}, func(e Event) bool {
			return e.Pos == (position.Position{X: 65535, Y: 64, Z: 65408}) && e.Value == 255 && e.Text == "M"
		}},
		{[]byte{0xF0, 1, 0, 0x65, 0x87, 1, 0, 'A', 1}, func(e Event) bool {
			return slices.Equal(e.Quests, []QuestEntry{{ID: 0x8765, Name: "A", Complete: true}})
		}},
		{[]byte{0xF1, 0x65, 0x87, 1, 1, 0, 'B', 1, 0, 'C'}, func(e Event) bool {
			return e.ID == 0x8765 && slices.Equal(e.Missions, []QuestMission{{Name: "B", Description: "C"}})
		}},
	} {
		events, err := parsePayload(tc.frame, v, nil)
		if err != nil || len(events) != 1 || events[0].Op != tc.frame[0] || !tc.check(events[0]) {
			t.Fatalf("%x: %+v, %v", tc.frame, events, err)
		}
		for cut := 1; cut < len(tc.frame); cut++ {
			if _, err := parsePayload(tc.frame[:cut], newView(), nil); err == nil {
				t.Fatalf("opcode %02x with %d accepted bytes", tc.frame[0], cut)
			}
		}
	}
}

func TestParsePayloadRejectsTruncatedWorldUpdatesAndInvalidTileMarkers(t *testing.T) {
	full := map[string][]byte{
		"0x6E": cat([]byte{0x6E, 3}, le16(cidBag), []byte{8, 0}, []byte("backpack"), []byte{20, 0, 2}, le16(cidSword), le16(cidArrow), []byte{4}),
		"0x6F": {0x6F, 3},
		"0x70": cat([]byte{0x70, 3}, le16(cidArrow), []byte{7}),
		"0x71": cat([]byte{0x71, 3, 1}, le16(cidArrow), []byte{7}),
		"0x72": {0x72, 3, 0},
		"0x69": cat([]byte{0x69}, pos5(100, 200, 7), le16(cidGround), le16(cidDoorOpen), []byte{0x00, 0xFF}),
		"0x8E": cat([]byte{0x8E, 1, 0, 0, 0x10}, []byte{0x0B, 0x01, 10, 20, 30, 40, 3}),
		"0x15": cat([]byte{0x15, 2, 0}, []byte("oi")),
	}
	for name, pkt := range full {
		if _, err := parsePayload(pkt, newView(), testInfo); err != nil {
			t.Errorf("%s whole returned error: %v", name, err)
		}
		for n := 1; n < len(pkt); n++ {
			if _, err := parsePayload(pkt[:n], newView(), testInfo); err == nil {
				t.Errorf("%s truncated in %d bytes did not fail", name, n)
			}
		}
	}
	for name, pkt := range map[string][]byte{
		"0x69 marker 05 FF":         cat([]byte{0x69}, pos5(1, 2, 7), []byte{0x05, 0xFF}),
		"0x69 01 FF after things":   cat([]byte{0x69}, pos5(1, 2, 7), le16(cidGround), []byte{0x01, 0xFF}),
		"0x69 no thing and no mark": cat([]byte{0x69}, pos5(1, 2, 7)),
	} {
		if _, err := parsePayload(pkt, newView(), testInfo); err == nil {
			t.Errorf("%s did not fail", name)
		}
	}
}

// mapSkip is one map-row opcode plus a skip marker that covers every floor
// of that row. The player's own tiles sit outside the row, so they stay.
func mapSkip(op byte, z uint16) []byte {
	w, h := 18, 1
	if op == 0x66 || op == 0x68 {
		w, h = 1, 14
	}
	floors := 8
	if z > 7 {
		floors = min(15, int(z)+2) - int(z) + 3
	}
	return []byte{op, byte(w*h*floors - 1), 0xFF}
}

func TestMoveFollowsPlayerWhenTheMapOpcodeFollows(t *testing.T) {
	const (
		self  uint32 = 42
		other uint32 = 77
	)
	item := func(id uint16) Thing { return Thing{Item: &Item{ClientID: id}} }
	cr := func(id uint32) Thing { return Thing{Creature: id} }
	items := func(n int) []Thing {
		out := make([]Thing, n)
		for i := range out {
			out[i] = item(uint16(0x200 + i))
		}
		return out
	}
	fullDrift := append(append([]Thing{item(1), cr(other)}, items(7)...), cr(self))
	fullSelf := append([]Thing{item(1), cr(self)}, items(8)...)
	fullOther := append([]Thing{item(1), cr(other)}, items(8)...)
	shortDrift := []Thing{item(1), cr(other), cr(self)}
	for _, tc := range []struct {
		name      string
		tile      []Thing
		stack     int
		z         uint16
		dx, dy    int
		dz        int
		follow    byte
		wantMoved bool
		oldIDs    []uint32
		newIDs    []uint32
	}{
		{
			name:      "named slot is the player",
			tile:      fullSelf,
			stack:     1,
			z:         7,
			dx:        1,
			wantMoved: true,
			newIDs:    []uint32{self},
		},
		{
			name:      "named slot is the player and the east row follows",
			tile:      fullSelf,
			stack:     1,
			z:         7,
			dx:        1,
			follow:    0x66,
			wantMoved: true,
			newIDs:    []uint32{self},
		},
		{
			name:   "other creature leaves a full tile",
			tile:   fullDrift,
			stack:  1,
			z:      7,
			dx:     1,
			oldIDs: []uint32{self},
			newIDs: []uint32{other},
		},
		{
			name:      "player leaves a full tile ahead of the east row",
			tile:      fullDrift,
			stack:     1,
			z:         7,
			dx:        1,
			follow:    0x66,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "player leaves a full tile ahead of the north row",
			tile:      fullDrift,
			stack:     1,
			z:         7,
			dy:        -1,
			follow:    0x65,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "player leaves a full tile ahead of the south row",
			tile:      fullDrift,
			stack:     1,
			z:         7,
			dy:        1,
			follow:    0x67,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "player leaves a full tile ahead of the west row",
			tile:      fullDrift,
			stack:     1,
			z:         7,
			dx:        -1,
			follow:    0x68,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "diagonal step starts with the north row",
			tile:      fullDrift,
			stack:     1,
			z:         7,
			dx:        1,
			dy:        -1,
			follow:    0x65,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:   "east row does not mark a north step",
			tile:   fullDrift,
			stack:  1,
			z:      7,
			dy:     -1,
			follow: 0x66,
			oldIDs: []uint32{self},
			newIDs: []uint32{other},
		},
		{
			name:      "player leaves a short drifted tile ahead of the east row",
			tile:      shortDrift,
			stack:     1,
			z:         7,
			dx:        1,
			follow:    0x66,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:   "other creature leaves a short tile",
			tile:   shortDrift,
			stack:  1,
			z:      7,
			dx:     1,
			oldIDs: []uint32{self},
			newIDs: []uint32{other},
		},
		{
			name:      "player is missing from the old tile and the east row follows",
			tile:      fullOther,
			stack:     1,
			z:         7,
			dx:        1,
			follow:    0x66,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:   "player is missing and no map row follows",
			tile:   fullOther,
			stack:  1,
			z:      7,
			dx:     1,
			newIDs: []uint32{other},
		},
		{
			name:      "named index is past the end and the east row follows",
			tile:      fullDrift,
			stack:     15,
			z:         7,
			dx:        1,
			follow:    0x66,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "named index is past the end and no map row follows",
			tile:      fullDrift,
			stack:     15,
			z:         7,
			dx:        1,
			wantMoved: true,
			oldIDs:    []uint32{other, self},
			newIDs:    []uint32{self},
		},
		{
			name:      "player steps down ahead of the floor opcode",
			tile:      fullDrift,
			stack:     1,
			z:         6,
			dz:        1,
			follow:    0xBF,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "player steps up ahead of the floor opcode",
			tile:      fullDrift,
			stack:     1,
			z:         6,
			dz:        -1,
			follow:    0xBE,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:      "floor change wins over the east row",
			tile:      fullDrift,
			stack:     1,
			z:         6,
			dx:        1,
			dz:        1,
			follow:    0xBF,
			wantMoved: true,
			oldIDs:    []uint32{other},
			newIDs:    []uint32{self},
		},
		{
			name:   "east row does not mark a step down",
			tile:   fullDrift,
			stack:  1,
			z:      6,
			dx:     1,
			dz:     1,
			follow: 0x66,
			oldIDs: []uint32{self},
			newIDs: []uint32{other},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.tile) >= tileStackLimit && len(tc.tile) != tileStackLimit {
				t.Fatalf("full tile has %d things", len(tc.tile))
			}
			old := position.Position{X: 100, Y: 200, Z: tc.z}
			next := position.Position{
				X: uint16(int(old.X) + tc.dx),
				Y: uint16(int(old.Y) + tc.dy),
				Z: uint16(int(old.Z) + tc.dz),
			}
			wantPos := old
			if tc.wantMoved {
				wantPos = next
			}
			v := newView()
			v.Self = self
			v.Pos = old
			v.Tiles[old] = append([]Thing(nil), tc.tile...)
			for _, thing := range tc.tile {
				if thing.Creature != 0 {
					v.CreaturePos[thing.Creature] = old
				}
			}
			pkt := cat([]byte{0x6D}, pos5(old.X, old.Y, byte(old.Z)), []byte{byte(tc.stack)}, pos5(next.X, next.Y, byte(next.Z)))
			if tc.follow == 0xBE || tc.follow == 0xBF {
				pkt = append(pkt, tc.follow)
			} else if tc.follow != 0 {
				pkt = cat(pkt, mapSkip(tc.follow, wantPos.Z))
			}
			evs, err := parsePayload(pkt, v, nil)
			if err != nil || len(evs) == 0 || evs[0].Op != 0x6D || evs[0].Stack != tc.stack || evs[0].Old != old || evs[0].Pos != next {
				t.Fatalf("event = %+v, err = %v", evs, err)
			}
			if tc.follow == 0 && len(evs) != 1 {
				t.Fatalf("events = %d, want 1", len(evs))
			}
			if tc.follow != 0 && (len(evs) != 2 || evs[1].Op != tc.follow) {
				t.Fatalf("follow = %+v, want %#x", evs, tc.follow)
			}
			if v.Pos != wantPos || v.moved != tc.wantMoved {
				t.Fatalf("position = %v, moved = %v; want %v, moved %v", v.Pos, v.moved, wantPos, tc.wantMoved)
			}
			if tc.wantMoved && v.moveFrom != old {
				t.Fatalf("moveFrom = %v, want %v", v.moveFrom, old)
			}
			if !slices.Equal(creatureIDs(v, old), tc.oldIDs) || !slices.Equal(creatureIDs(v, next), tc.newIDs) {
				t.Fatalf("old creatures = %v, new creatures = %v", creatureIDs(v, old), creatureIDs(v, next))
			}
			at := map[uint32]position.Position{}
			for _, id := range tc.oldIDs {
				at[id] = old
			}
			for _, id := range tc.newIDs {
				at[id] = next
			}
			for id, pos := range at {
				if v.CreaturePos[id] != pos {
					t.Errorf("creature %d at %v, want %v", id, v.CreaturePos[id], pos)
				}
			}
		})
	}
}

func creatureIDs(v *View, pos position.Position) []uint32 {
	var out []uint32
	for _, t := range v.Tiles[pos] {
		if t.Creature != 0 {
			out = append(out, t.Creature)
		}
	}
	return out
}
