// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestDialGameRejectsNonLoopbackLocalIP(t *testing.T) {
	for _, ip := range []net.IP{net.IPv4(192, 0, 2, 1), net.IPv4zero, net.IPv6zero, {}} {
		t.Run(ip.String(), func(t *testing.T) {
			_, err := DialGame("", GameParams{LocalIP: ip})
			if err == nil || !strings.Contains(err.Error(), "must be loopback") {
				t.Fatalf("IP of origin %v: expected error of loopback, received %v", ip, err)
			}
		})
	}
}

func TestWire860GameFrames(t *testing.T) {
	challenge := []byte{0x0C, 0, 0xC2, 0, 0x94, 2, 6, 0, 0x1F, 0x34, 0x12, 0, 0, 0x56}
	w := wire{nc: frameTestConn{reader: bytes.NewReader(challenge)}, sum: true}
	if got, err := w.readFrame(); err != nil || !bytes.Equal(got, challenge[8:]) {
		t.Fatalf("challenge = %x, err = %v", got, err)
	}

	const spell = "140071071b40b4e26f0e1353b95a6562d361a560a73d"
	sender, receiver := net.Pipe()
	defer sender.Close()
	defer receiver.Close()
	g := Game{w: &wire{nc: sender, key: defaultKey, timeout: time.Second}}
	sent := make(chan error, 1)
	go func() { sent <- g.Say(enums.SPEAK_SAY, "exura") }()
	if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(spell)/2)
	if _, err := io.ReadFull(receiver, got); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(got) != spell {
		t.Fatalf("spell frame = %x, want %s", got, spell)
	}
}

func TestOnFrameReadUsesThisReadLength(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	frames := [][]byte{{0x1E}, {0x14, 2, 0, 'a', 'b'}}
	go func() {
		for _, body := range frames {
			frame := make([]byte, 2+len(body))
			binary.LittleEndian.PutUint16(frame, uint16(len(body)))
			copy(frame[2:], body)
			if _, err := server.Write(frame); err != nil {
				return
			}
		}
	}()
	var wires []uint16
	var empty bool
	g := SessionWith(client, GameParams{Timeout: time.Second, NoPong: true, OnFrameRead: func(wire uint16, evs []Event) {
		if len(evs) == 0 {
			empty = true
		}
		wires = append(wires, wire)
	}})
	for i := 0; i < len(frames); i++ {
		if _, err := g.Recv(); err != nil {
			t.Fatal(err)
		}
	}
	if empty || len(wires) != 2 || wires[0] != 3 || wires[1] != 7 {
		t.Fatalf("wire lengths = %v empty=%v", wires, empty)
	}
}

func TestWire860TileStack(t *testing.T) {
	tile := position.Position{X: 94, Y: 196, Z: 13}
	for _, tc := range []struct {
		name   string
		prefix []byte
		marks  []byte
	}{
		{"map", cat([]byte{0x64}, pos5(100, 200, 15)), []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xF3, 0xFF}},
		{"tile update", cat([]byte{0x69}, pos5(tile.X, tile.Y, byte(tile.Z))), []byte{0, 0xFF}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, n := range []int{10, 11} {
				v := newView()
				pkt := cat(tc.prefix, bytes.Repeat(le16(cidGround), n), tc.marks, []byte{0x1E})
				events, err := parsePayload(pkt, v, testInfo)
				if n == 11 {
					if err == nil {
						t.Fatalf("accepted %d things on one tile", n)
					}
					continue
				}
				if err != nil || len(events) != 2 || events[1].Op != 0x1E || len(v.Tiles[tile]) != n {
					t.Fatalf("tile stack = %d, count of events = %d, err = %v", len(v.Tiles[tile]), len(events), err)
				}
			}
		})
	}
}

func TestWire860DialogLimits(t *testing.T) {
	items := []byte{0x34, 0x12}
	container := cat([]byte{0x6E, 3, 0x02, 0x01, 1, 0, 'x', 44, 1, 255}, bytes.Repeat(items, 255))
	trade := cat([]byte{0x7E, 3, 0, 'B', 'o', 'b', 100}, bytes.Repeat(items, 100))
	outfits := cat([]byte{0xC8, 0x80, 0, 1, 2, 3, 4, 1, 25}, bytes.Repeat([]byte{0x80, 0, 1, 0, 'x', 3}, 25))
	events, err := parsePayload(cat(container, trade, outfits, []byte{0x1E}), newView(), nil)
	if err != nil || len(events) != 4 || events[3].Op != 0x1E {
		t.Fatalf("count of events = %d, err = %v", len(events), err)
	}
	c := events[0].Container
	if c == nil || c.Capacity != 44 || !c.HasParent || len(c.Items) != 255 || c.Items[254].ClientID != 0x1234 {
		t.Fatal("container lost fields at its wire limit")
	}
	e := events[1]
	if e.Op != 0x7E || e.Name != "Bob" || len(e.TradeItems) != 100 || e.TradeItems[99].ClientID != 0x1234 {
		t.Fatal("trade counteroffer lost fields at its wire limit")
	}
	e = events[2]
	if e.Op != 0xC8 || len(e.Outfits) != 25 || e.Outfits[24] != (OutfitChoice{LookType: 128, Name: "x", Addons: 3}) {
		t.Fatal("outfit dialog lost fields at its wire limit")
	}
}

func TestWire860FloorChange(t *testing.T) {
	for _, tc := range []struct {
		name    string
		oldZ    byte
		newZ    byte
		move    []byte
		floors  []byte
		edges   []byte
		exposed position.Position
	}{
		{
			name: "down", oldZ: 7, newZ: 8,
			move:    cat([]byte{0x6C}, pos5(100, 200, 7), []byte{0}),
			floors:  []byte{0xBF, 0x67, 0, 0xFF, 0xFF, 0xFF, 0xFF, 0xF3, 0xFF},
			edges:   []byte{0x66, 0x45, 0xFF, 0x67, 0x59, 0xFF},
			exposed: position.Position{X: 91, Y: 193, Z: 8},
		},
		{
			name: "up", oldZ: 8, newZ: 7,
			move:    cat([]byte{0x6D}, pos5(100, 200, 8), []byte{0}, pos5(100, 200, 7)),
			floors:  cat([]byte{0xBE, 0x67, 0}, bytes.Repeat([]byte{0xFF, 0xFF}, 5), []byte{0xE7, 0xFF}),
			edges:   []byte{0x68, 0x6F, 0xFF, 0x65, 0x8F, 0xFF},
			exposed: position.Position{X: 95, Y: 197, Z: 5},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newView()
			v.Pos = position.Position{X: 100, Y: 200, Z: uint16(tc.oldZ)}
			v.Self = 42
			events, err := parsePayload(cat(tc.move, tc.floors, tc.edges, []byte{0x1E}), v, testInfo)
			if err != nil || len(events) != 5 || events[1].Op != tc.floors[0] || events[4].Op != 0x1E {
				t.Fatalf("count of events = %d, err = %v", len(events), err)
			}
			want := position.Position{X: 100, Y: 200, Z: uint16(tc.newZ)}
			if v.Pos != want || !sameIDs(clientIDs(v, tc.exposed), []uint16{cidGround}) {
				t.Fatalf("position = %v, want %v; exposed tile %v = %v", v.Pos, want, tc.exposed, clientIDs(v, tc.exposed))
			}
		})
	}
}
