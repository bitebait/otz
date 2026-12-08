// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/world"
)

func TestClient_ListFitsFrame(t *testing.T) {
	h, _ := hero4b(t, time.Unix(1_700_000_100, 0))
	longName := strings.Repeat("x", netmsg.MaxStringSize)
	t.Run("channels", func(t *testing.T) {
		h.onQueue(func() {
			h.client.SendChannelsDialog([]world.ChannelEntry{{ID: 10, Name: longName}, {ID: 11, Name: longName}})
		})
		want := join([]byte{0xAB, 1}, le16(10), lstr(longName))
		if got := h.c.readPayload(); string(got) != string(want) {
			t.Fatalf("frame of channels: %d bytes, expected %d", len(got), len(want))
		}
	})
	t.Run("quests", func(t *testing.T) {
		quests := make([]world.QuestEntry, math.MaxUint16+1)
		for i := range quests[:math.MaxUint16] {
			quests[i] = world.QuestEntry{ID: uint16(i), Complete: i%2 != 0}
		}
		h.onQueue(func() { h.client.SendQuestLog(quests) })
		got := readL6GamePayload(h)
		op, count := got.GetU8(), int(got.GetU16())
		if op != 0xF0 || count <= 0 || count >= len(quests) || got.Remaining() != 5*count {
			t.Fatalf("quests: opcode %#x, count %d, body %d bytes", op, count, got.Remaining())
		}
		for i := range quests[:count] {
			id, name, complete := got.GetU16(), got.GetString(), got.GetU8()
			if id != quests[i].ID || name != "" || complete != b2u(quests[i].Complete) {
				t.Fatalf("quest %d: id %d, name %q, state %d", i, id, name, complete)
			}
		}
	})
	t.Run("missions", func(t *testing.T) {
		missions := make([]world.QuestMission, math.MaxUint8+1)
		for i := range missions {
			missions[i].Name = fmt.Sprintf("Mission %d", i)
		}
		h.onQueue(func() { h.client.SendQuestLine(42, missions) })
		got := readL6GamePayload(h)
		if op, id, count := got.GetU8(), got.GetU16(), got.GetU8(); op != 0xF1 || id != 42 || count != math.MaxUint8 {
			t.Fatalf("missions: opcode %#x, quest %d, count %d", op, id, count)
		}
		for i, mission := range missions[:math.MaxUint8] {
			if name, desc := got.GetString(), got.GetString(); name != mission.Name || desc != "" {
				t.Fatalf("mission %d: name %q, description %q", i, name, desc)
			}
		}
		if got.Overrun() || got.Remaining() != 0 {
			t.Fatalf("framing of the missions: overrun=%v, remain %d bytes", got.Overrun(), got.Remaining())
		}

		missions[0].Description = longName
		missions[1].Description = longName
		h.onQueue(func() { h.client.SendQuestLine(42, missions[:2]) })
		want := join([]byte{0xF1}, le16(42), []byte{1}, lstr(missions[0].Name), lstr(longName))
		if got := h.c.readPayload(); string(got) != string(want) {
			t.Fatalf("frame of missions: %d bytes, expected %d", len(got), len(want))
		}
	})
}

func TestExtraCommandsPreserveFieldWidthsAndUseUntimedQueue(t *testing.T) {
	e, c := acceptedEnv(t, false)
	// 0xD2/0xD3 return before the command when the session has no player.
	if !e.q.Post(func() { c.session.player = &world.Player{} }) {
		t.Fatal("dispatcher refused the player bind")
	}
	e.sync()
	for _, tc := range []struct {
		packet     []byte
		call, post string
	}{
		{[]byte{0x85, 0x34, 0x12, 0x78, 0x56, 0x80, 0x23, 0x81, 0xFF}, "Rotate(5,4660/22136/65408,33059,-1)", "post"},
		{[]byte{0xA3, 0x34, 0x12, 0, 0xFF}, "InviteParty(5,4278194740)", "post"},
		{[]byte{0xA4, 0x34, 0x12, 0, 0xFF}, "JoinParty(5,4278194740)", "post"},
		{[]byte{0xA5, 0x34, 0x12, 0, 0xFF}, "RevokeParty(5,4278194740)", "post"},
		{[]byte{0xA6, 0x34, 0x12, 0, 0xFF}, "PassParty(5,4278194740)", "post"},
		{[]byte{0xA7}, "LeaveParty(5)", "post"},
		{[]byte{0xA8, 0x80, 0}, "ShareExperience(5,true)", "post"},
		{[]byte{0xA8, 0, 0x80}, "ShareExperience(5,false)", "post"},
		{[]byte{0xD2}, "RequestOutfit(5)", "post"},
		{[]byte{0xD3, 0x34, 0x12, 1, 2, 3, 4, 0}, "ChangeOutfit(5,4660)", "post"},
		{append([]byte{0xDC, 32, 0}, strings.Repeat("a", 32)...), `AddVIP(5,"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")`, "post"},
		{[]byte{0xDD, 0x34, 0x12, 0, 0xFF}, "RemoveVIP(5,4278194740)", "post"},
		{violationPacket, `Violation(5,true,"B",128,255,"c","s",65534,true)`, "post"},
		{[]byte{0xF0}, "QuestLog(5)", "post"},
		{[]byte{0xF1, 0xFE, 0xFF}, "QuestLine(5,65534)", "post"},
	} {
		c.sendOp(tc.packet...)
		if got := e.next(); got != tc.call {
			t.Fatalf("%x: %s, expected %s", tc.packet, got, tc.call)
		}
		if got := e.post.take(); !slices.Equal(got, []string{tc.post}) {
			t.Fatalf("%x: tasks %v, expected %s", tc.packet, got, tc.post)
		}
	}
	c.sendOp(append([]byte{0xDC, 33, 0}, strings.Repeat("a", 33)...)...)
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("VIP of 33 accepted bytes: %s", got)
	}
	c.sendOp(violationPacket[:len(violationPacket)-1]...)
	c.expectClosed()
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("truncated 0xE7 arrived at the queue: %s", got)
	}
}

func TestDebugAssertionIsLoggedOncePerSession(t *testing.T) {
	e, c := acceptedEnv(t, false)
	first := []byte{0xE8, 1, 0, 'A', 1, 0, 'B', 1, 0, 'C', 1, 0, 'D'}
	c.sendOp(first...)
	c.sendOp(0xE8, 1, 0, 'x')
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("the second assertion stopped the session: %s", got)
	}
	data, err := os.ReadFile(filepath.Join(e.logs, "client_assertions.log"))
	if err != nil || !strings.HasSuffix(string(data), " - Hero (127.0.0.1) -----\nA\nB\nC\nD\n\n") ||
		strings.Count(string(data), "----- ") != 1 {
		t.Fatalf("log of assertion %q, %v", data, err)
	}
}
