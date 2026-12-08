// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"bytes"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func s16(s string) []byte { return append(le16(uint16(len(s))), s...) }

func u32b(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }

func TestParseChannelsDialog(t *testing.T) {
	v := newView()
	pkt := cat([]byte{0xAB, 3}, le16(0xFFFF), s16("Private Chat Channel"), le16(5), s16("Game-Chat"), le16(9), s16("Help"))
	evs, err := parsePayload(pkt, v, nil)
	if err != nil || len(evs) != 1 || evs[0].Op != 0xAB {
		t.Fatalf("%+v %v", evs, err)
	}
	want := []ChannelInfo{{0xFFFF, "Private Chat Channel"}, {5, "Game-Chat"}, {9, "Help"}}
	if len(evs[0].Channels) != 3 || evs[0].Channels[0] != want[0] || evs[0].Channels[1] != want[1] || evs[0].Channels[2] != want[2] {
		t.Fatalf("canais = %+v", evs[0].Channels)
	}
	// A channel listing does not open a window.
	if len(v.Channels) != 0 {
		t.Errorf("0xAB opened channels: %v", v.Channels)
	}
	if evs, err = parsePayload([]byte{0xAB, 0}, v, nil); err != nil || len(evs) != 1 || len(evs[0].Channels) != 0 {
		t.Errorf("empty list: %+v %v", evs, err)
	}
}

func TestParseChannelWindows(t *testing.T) {
	v := newView()
	evs, err := parsePayload(cat(
		[]byte{0xAC}, le16(6), s16("Trade"),
		[]byte{0xB2}, le16(100), s16("A's Channel"),
		[]byte{0xAD}, s16("Bob"),
		[]byte{0xAF}, s16("B"),
		[]byte{0xB0}, s16("B"),
		[]byte{0xB1},
		[]byte{0xAE}, le16(3),
	), v, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 7 {
		t.Fatalf("%d events: %+v", len(evs), evs)
	}
	if e := evs[0]; e.Op != 0xAC || e.Channel != 6 || e.Name != "Trade" {
		t.Errorf("0xAC = %+v", e)
	}
	if e := evs[1]; e.Op != 0xB2 || e.Channel != 100 || e.Name != "A's Channel" {
		t.Errorf("0xB2 = %+v", e)
	}
	if e := evs[2]; e.Op != 0xAD || e.Name != "Bob" {
		t.Errorf("0xAD = %+v", e)
	}
	if e := evs[3]; e.Op != 0xAF || e.Name != "B" {
		t.Errorf("0xAF = %+v", e)
	}
	if e := evs[4]; e.Op != 0xB0 || e.Name != "B" {
		t.Errorf("0xB0 = %+v", e)
	}
	if e := evs[5]; e.Op != 0xB1 {
		t.Errorf("0xB1 = %+v", e)
	}
	if e := evs[6]; e.Op != 0xAE || e.Channel != 3 {
		t.Errorf("0xAE = %+v", e)
	}
	if len(v.Channels) != 3 || v.Channels[6] != "Trade" || v.Channels[100] != "A's Channel" {
		t.Errorf("View.Channels = %v", v.Channels)
	}
	if name, ok := v.Channels[3]; !ok || name != "" {
		t.Errorf("0xAE should open the channel 3 without a name: %q %v", name, ok)
	}
	// An existing channel keeps its name when reports arrive.
	if _, err = parsePayload(cat([]byte{0xAE}, le16(6)), v, nil); err != nil || v.Channels[6] != "Trade" {
		t.Errorf("0xAE overwrote the name: %v %v", v.Channels, err)
	}
	if evs, err = parsePayload(cat([]byte{0xB3}, le16(100), []byte{0xB3}, le16(7)), v, nil); err != nil || len(evs) != 2 || evs[0].Channel != 100 || evs[1].Channel != 7 {
		t.Fatalf("0xB3 = %+v %v", evs, err)
	}
	if _, ok := v.Channels[100]; ok {
		t.Error("0xB3 did not close the channel 100")
	}
}

func TestParseRuleViolationsChannel(t *testing.T) {
	pkt := cat([]byte{0xAE}, le16(3),
		[]byte{0xAA}, u32b(1), s16("B"), le16(20), []byte{0x09}, u32b(60), s16("socorro"),
		[]byte{0xAA}, u32b(2), s16("C"), le16(0), []byte{0x09}, u32b(0xFFFFFF9C), s16("oi"))
	evs, err := parsePayload(pkt, newView(), nil)
	if err != nil || len(evs) != 3 {
		t.Fatalf("%+v %v", evs, err)
	}
	if e := evs[1]; e.Op != 0xAA || e.ID != 1 || e.Name != "B" || e.Level != 20 || e.Class != 9 || e.Value != 60 || e.Text != "socorro" {
		t.Errorf("1st report = %+v", e)
	}
	if e := evs[2]; e.Class != 9 || e.Value != 0xFFFFFF9C || e.Text != "oi" {
		t.Errorf("2nd report = %+v", e)
	}
}

func TestParseTextAndHouseWindow(t *testing.T) {
	v := newView()
	pkt := cat([]byte{0x96}, u32b(7), le16(0x0A2D), le16(512), s16("Dear Bob"), s16("Ana"), s16("23/11/2026 9:5:7"))
	evs, err := parsePayload(pkt, v, nil)
	if err != nil || len(evs) != 1 {
		t.Fatalf("%+v %v", evs, err)
	}
	e := evs[0]
	if e.Op != 0x96 || e.ID != 7 || e.Item == nil || e.Item.ClientID != 0x0A2D || e.Value != 512 ||
		e.Text != "Dear Bob" || e.Writer != "Ana" || e.Date != "23/11/2026 9:5:7" {
		t.Errorf("0x96 = %+v / %+v", e, e.Item)
	}
	// Raw text dialogs leave both writer and date empty.
	evs, err = parsePayload(cat([]byte{0x96}, u32b(0xFFFFFFFF), le16(1), le16(3), s16("abc"), s16(""), s16("")), v, nil)
	if err != nil || evs[0].ID != 0xFFFFFFFF || evs[0].Value != 3 || evs[0].Writer != "" || evs[0].Date != "" {
		t.Errorf("0x96 raw = %+v %v", evs, err)
	}
	evs, err = parsePayload(cat([]byte{0x97, 0}, u32b(77), s16("Ana\nBob")), v, nil)
	if err != nil || len(evs) != 1 || evs[0].Op != 0x97 || evs[0].Value != 0 || evs[0].ID != 77 || evs[0].Text != "Ana\nBob" {
		t.Errorf("0x97 = %+v %v", evs, err)
	}
}

func TestParseChannelMessage(t *testing.T) {
	pkt := cat([]byte{0xAA}, u32b(0), s16(""), le16(0), []byte{0x08}, le16(0), s16("Message of the Day: Bem-vindos"))
	evs, err := parsePayload(pkt, newView(), nil)
	if err != nil || len(evs) != 1 {
		t.Fatalf("%+v %v", evs, err)
	}
	if e := evs[0]; e.ID != 0 || e.Name != "" || e.Level != 0 || e.Class != 8 || e.Channel != 0 || e.Text != "Message of the Day: Bem-vindos" {
		t.Errorf("0xAA = %+v", e)
	}
}

func TestChatInputPackets(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want []byte
	}{
		{"0x98 open channel 258", channelPacket(0x98, 258), []byte{0x98, 0x02, 0x01}},
		{"0x99 close channel 0xFFFF", channelPacket(0x99, 0xFFFF), []byte{0x99, 0xFF, 0xFF}},
		{"0x9A", namePacket(0x9A, "Bob"), []byte{0x9A, 3, 0, 'B', 'o', 'b'}},
		{"0x9B", namePacket(0x9B, "Bob"), []byte{0x9B, 3, 0, 'B', 'o', 'b'}},
		{"0x9C", namePacket(0x9C, "Bob"), []byte{0x9C, 3, 0, 'B', 'o', 'b'}},
		{"0xAB empty name", namePacket(0xAB, ""), []byte{0xAB, 0, 0}},
		{"0xAC", namePacket(0xAC, "Bob"), []byte{0xAC, 3, 0, 'B', 'o', 'b'}},
		{"0x96 SAY text only", sayPacket(enums.SPEAK_SAY, "", 0, "oi"), []byte{0x96, 1, 2, 0, 'o', 'i'}},
		{"0x96 YELL like Say", sayPacket(enums.SPEAK_YELL, "", 0, "hey"), cat([]byte{0x96, byte(enums.SPEAK_YELL)}, str("hey"))},
		{"0x96 PRIVATE like SayPrivate", sayPacket(enums.SPEAK_PRIVATE, "Bob", 0, "oi"), cat([]byte{0x96, byte(enums.SPEAK_PRIVATE)}, str("Bob"), str("oi"))},
		{"0x96 CHANNEL_Y like SayChannel", sayPacket(enums.SPEAK_CHANNEL_Y, "", 9, "ola"), cat([]byte{0x96, byte(enums.SPEAK_CHANNEL_Y), 9, 0}, str("ola"))},
		{"0x96 report type 9, text only", sayPacket(enums.SPEAK_RVR_CHANNEL, "x", 5, "socorro"),
			cat([]byte{0x96, 9}, s16("socorro"))},
		{"0x96 PRIVATE with addressee", sayPacket(enums.SPEAK_PRIVATE, "bob", 0, "oi"), cat([]byte{0x96, 6}, s16("bob"), s16("oi"))},
		{"0x96 RVR_ANSWER with addressee", sayPacket(enums.SPEAK_RVR_ANSWER, "B", 0, "ok"), cat([]byte{0x96, 0x0A}, s16("B"), s16("ok"))},
		{"0x96 PRIVATE_RED with addressee", sayPacket(enums.SPEAK_PRIVATE_RED, "B", 0, "ok"), cat([]byte{0x96, 0x0E}, s16("B"), s16("ok"))},
		{"0x96 RVR_CONTINUE text only", sayPacket(enums.SPEAK_RVR_CONTINUE, "B", 3, "ok"), cat([]byte{0x96, 0x0B}, s16("ok"))},
		{"0x96 CHANNEL_Y with channel", sayPacket(enums.SPEAK_CHANNEL_Y, "", 0x0102, "vendo"), cat([]byte{0x96, 7, 2, 1}, s16("vendo"))},
		{"0x96 CHANNEL_RN with channel", sayPacket(enums.SPEAK_CHANNEL_RN, "", 3, "x"), cat([]byte{0x96, 0x0D, 3, 0}, s16("x"))},
		{"0x96 CHANNEL_RA with channel", sayPacket(enums.SPEAK_CHANNEL_RA, "", 3, "x"), cat([]byte{0x96, 0x11, 3, 0}, s16("x"))},
		// Y, RN and RA are the modes that carry a channel id.
		{"0x96 CHANNEL_O without channel", sayPacket(enums.SPEAK_CHANNEL_O, "", 3, "x"), cat([]byte{0x96, 0x0F}, s16("x"))},
		{"0x89 text", writePacket(0x12345678, "Fulano\nThais"), cat([]byte{0x89, 0x78, 0x56, 0x34, 0x12}, s16("Fulano\nThais"))},
		{"0x8A list", housePacket(3, 0x01020304, "Visitante"), cat([]byte{0x8A, 3, 4, 3, 2, 1}, s16("Visitante"))},
		{"0x32 extended opcode", extendedPacket(0xFF, "buf"), cat([]byte{0x32, 0xFF}, s16("buf"))},
	} {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s\n got % x\nwant % x", c.name, c.got, c.want)
		}
	}
}

// A known creature is removed then reintroduced as unknown to refresh its emblem.
func TestParseEmblemRefresh(t *testing.T) {
	v := newView()
	at := pos5(100, 200, 7)
	creature := func(emblem byte) []byte {
		return cat(le16(0x61), u32b(0), u32b(0x10000002), s16("A"), []byte{100, 2}, le16(0), le16(0), []byte{0, 0}, le16(220),
			[]byte{0, 0, emblem, 1})
	}
	if _, err := parsePayload(cat([]byte{0x6A}, at, []byte{0}, creature(0)), v, nil); err != nil {
		t.Fatal(err)
	}
	if c := v.Creatures[0x10000002]; c == nil || c.Emblem != 0 || c.Name != "A" {
		t.Fatalf("before = %+v", c)
	}
	evs, err := parsePayload(cat([]byte{0x6C}, at, []byte{0}, []byte{0x6A}, at, []byte{0}, creature(3)), v, nil)
	if err != nil || len(evs) != 2 {
		t.Fatalf("%+v %v", evs, err)
	}
	if evs[0].Op != 0x6C || evs[0].ID != 0x10000002 || evs[1].Op != 0x6A || evs[1].Thing == nil || evs[1].Thing.Creature != 0x10000002 {
		t.Errorf("events = %+v / %+v", evs[0], evs[1])
	}
	if c := v.Creatures[0x10000002]; c == nil || c.Emblem != uint8(enums.EMBLEM_BLUE) {
		t.Errorf("after = %+v, expected emblem 3 (BLUE)", c)
	}
	if th := v.ThingsAt(position.Position{X: 100, Y: 200, Z: 7}); len(th) != 1 || th[0].Creature != 0x10000002 {
		t.Errorf("tile = %+v", th)
	}
}
