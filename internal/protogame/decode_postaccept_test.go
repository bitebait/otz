// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"fmt"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
)

// Complete player packets for ProtocolGame::parsePacket in r3777.
func postAcceptPackets() [][]byte {
	packets := [][]byte{
		{0x14}, {0x1E}, {0x65}, {0x66}, {0x67}, {0x68}, {0x69}, {0x6A}, {0x6B},
		{0x6C}, {0x6D}, {0x6F}, {0x70}, {0x71}, {0x72}, {0x7C}, {0x7F}, {0x80},
		{0x97}, {0x9D}, {0x9E}, {0xA7}, {0xAA}, {0xBE}, {0xD2}, {0xF0},
	}
	for _, tc := range []struct {
		op   byte
		size int
	}{
		{0x78, 14}, {0x79, 3}, {0x7A, 6}, {0x7B, 5}, {0x7D, 12}, {0x7E, 2},
		{0x82, 9}, {0x83, 16}, {0x84, 12}, {0x85, 8}, {0x87, 1}, {0x88, 1}, {0x8C, 8},
		{0x98, 2}, {0x99, 2}, {0xA0, 3}, {0xA1, 4}, {0xA2, 4}, {0xA3, 4}, {0xA4, 4},
		{0xA5, 4}, {0xA6, 4}, {0xA8, 1}, {0xC9, 5}, {0xCA, 1}, {0xD3, 7}, {0xDD, 4}, {0xF1, 2},
	} {
		packet := make([]byte, 1+tc.size)
		packet[0] = tc.op
		if tc.op == 0x78 {
			packet[1] = 1 // Source and destination must differ to dispatch a move.
		}
		packets = append(packets, packet)
	}
	for _, op := range []byte{0x9A, 0x9B, 0x9C, 0xAB, 0xAC, 0xDC, 0xE6} {
		packets = append(packets, []byte{op, 1, 0, 'a'})
	}
	packets = append(packets,
		[]byte{0x32, 1, 1, 0, 'a'},
		[]byte{0x64, 2, 1, 2},
		[]byte{0x89, 0, 0, 0, 0, 1, 0, 'a'},
		[]byte{0x8A, 0, 0, 0, 0, 0, 1, 0, 'a'},
		[]byte{0x96, byte(enums.SPEAK_SAY), 1, 0, 'a'},
		[]byte{0x96, byte(enums.SPEAK_PRIVATE), 1, 0, 'b', 1, 0, 'a'},
		[]byte{0x96, byte(enums.SPEAK_CHANNEL_Y), 1, 0, 1, 0, 'a'},
		[]byte{0xE7, 1, 0, 'a', 0, 0, 1, 0, 'b', 1, 0, 'c', 0, 0, 0},
		[]byte{0xE8, 1, 0, 'a', 1, 0, 'b', 1, 0, 'c', 1, 0, 'd'},
	)
	return packets
}

func parsePostAcceptTestPacket(s *Session, packet []byte) bool {
	msg := netmsg.NewNetworkMessage()
	copy(msg.BodyBuffer(), packet)
	msg.SetReceived(len(packet))
	s.ParsePacket(s.conn, msg)
	return msg.Overrun()
}

func expectPostAcceptReadError(t *testing.T, e *env, s *Session) {
	t.Helper()
	if !s.conn.Closing() {
		t.Fatal("short read did not start closing the connection")
	}
	select {
	case <-s.conn.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("short read did not close the connection")
	}
	// OnClose posts the detach. The decoder itself must not dispatch anything.
	if posts := e.post.take(); len(posts) != 1 || posts[0] != "post" {
		t.Fatalf("dispatcher posts after short read = %v, want only the detach", posts)
	}
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("first command after short read = %q, want detach", got)
	}
}

func TestParsePacketPostAcceptPrefixes(t *testing.T) {
	for _, packet := range postAcceptPackets() {
		op := packet[0]
		name := fmt.Sprintf("0x%02X", op)
		if op == 0x96 {
			name = fmt.Sprintf("%s/class-%d", name, packet[1])
		}
		t.Run(name, func(t *testing.T) {
			for end := 1; end <= len(packet); end++ {
				t.Run(fmt.Sprintf("%d-bytes", end), func(t *testing.T) {
					e, c := acceptedEnv(t, false)
					s := c.session
					wantShort := end < len(packet)
					if got := parsePostAcceptTestPacket(s, packet[:end]); got != wantShort {
						t.Fatalf("short read = %t, want %t", got, wantShort)
					}
					if wantShort {
						expectPostAcceptReadError(t, e, s)
						return
					}
					if s.conn.Closing() {
						t.Fatal("complete packet closed the connection")
					}
					wantPosts := 1
					if op == 0xC9 { // Tile refresh consumes the position without dispatching.
						wantPosts = 0
					}
					if got := len(e.post.take()); got != wantPosts {
						t.Fatalf("complete packet dispatched %d tasks, want %d", got, wantPosts)
					}
				})
			}
		})
	}
}

func TestParsePacketPostAcceptEmpty(t *testing.T) {
	e, c := acceptedEnv(t, false)
	s := c.session
	if parsePostAcceptTestPacket(s, nil) {
		t.Fatal("empty packet triggered a short read")
	}
	if posts := e.post.take(); len(posts) != 0 {
		t.Fatalf("empty packet dispatched tasks: %v", posts)
	}
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("command after empty packet = %q, want ping", got)
	}
}

func FuzzParsePacketPostAccept(f *testing.F) {
	f.Add([]byte{})
	for _, packet := range postAcceptPackets() {
		f.Add(packet)
		if len(packet) > 1 {
			f.Add(packet[:len(packet)-1])
		}
	}
	f.Fuzz(func(t *testing.T, packet []byte) {
		if len(packet) > netmsg.MaxSize-netmsg.HeaderSize {
			t.Skip()
		}
		e, c := acceptedEnv(t, false)
		s := c.session
		if parsePostAcceptTestPacket(s, packet) {
			expectPostAcceptReadError(t, e, s)
		}
	})
}
