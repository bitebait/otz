// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/world"
)

// spectatorCmds records the spectator commands that the shared fake leaves unimplemented.
type spectatorCmds struct{ *fakeCmds }

func (c spectatorCmds) ViewerLogout(world.SessionClient) { c.rec("ViewerLogout()") }

func (c spectatorCmds) ViewerRequestChannels(world.SessionClient) { c.rec("ViewerChannels()") }

func (c spectatorCmds) ViewerOpenChannel(world.SessionClient) { c.rec("ViewerOpenChannel()") }

// sessionMode selects which gate of ParsePacket a fuzz input exercises.
type sessionMode uint8

const (
	sessionRemoved sessionMode = iota // The player died: only logout is accepted.
	sessionAccountManager
	sessionViewer
)

func sessionForMode(t *testing.T, mode sessionMode) (*env, *Session) {
	t.Helper()
	e, c := acceptedEnv(t, mode == sessionAccountManager)
	s := c.session
	switch mode {
	case sessionRemoved:
		s.removed.Store(true)
	case sessionViewer:
		e.srv.d.Cmds = spectatorCmds{e.cmds}
		s.viewer.Store(true)
	}
	return e, s
}

// drainGameCalls returns the commands that reached the fake game, after the dispatcher went idle.
func drainGameCalls(e *env) []string {
	e.sync()
	var calls []string
	for {
		select {
		case c := <-e.cmds.calls:
			calls = append(calls, c)
		default:
			return calls
		}
	}
}

func callsHavePrefixes(calls []string, prefixes ...string) bool {
	return !slices.ContainsFunc(calls, func(call string) bool {
		return !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(call, p) })
	})
}

// FuzzParsePacketModes covers the three restricted dispatch gates of ParsePacket: a removed player,
// an account manager and a cast spectator. None of them may reach the commands of a normal player.
func FuzzParsePacketModes(f *testing.F) {
	for mode := byte(0); mode < 3; mode++ {
		f.Add(mode, []byte{0x14})
		f.Add(mode, []byte{0x1E})
		f.Add(mode, []byte{0x96, byte(enums.SPEAK_SAY), 1, 0, 'a'})
		f.Add(mode, []byte{0x96, byte(enums.SPEAK_PRIVATE), 1, 0, 'b', 1, 0, 'a'})
		f.Add(mode, []byte{0x97})
		f.Add(mode, []byte{0xAA})
		f.Add(mode, []byte{0x64, 2, 1, 2})
		f.Add(mode, []byte{0x82, 0, 0, 0, 0, 0, 0, 0, 0, 0})
		f.Add(mode, []byte{0x96})
		f.Add(mode, []byte{})
	}
	f.Fuzz(func(t *testing.T, mode byte, packet []byte) {
		if len(packet) > netmsg.MaxSize-netmsg.HeaderSize {
			t.Skip()
		}
		m := sessionMode(mode % 3)
		e, s := sessionForMode(t, m)
		if parsePostAcceptTestPacket(s, packet) {
			expectPostAcceptReadError(t, e, s)
			return
		}
		// Logout of a removed player closes the socket. OnClose posts the detach
		// after the reader observes Close, so drain only once that post exists.
		if m == sessionRemoved && len(packet) > 0 && packet[0] == 0x14 {
			if err := e.syncErr(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-s.conn.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("removed logout did not close the session")
			}
		}
		calls := drainGameCalls(e)
		posts := e.post.take()
		var op byte
		if len(packet) > 0 {
			op = packet[0]
		}
		switch {
		case len(packet) == 0:
			if len(posts) != 0 || len(calls) != 0 {
				t.Fatalf("empty packet dispatched posts %v calls %v", posts, calls)
			}
		case m == sessionRemoved && op == 0x14:
			// Close does not call PlayerLogout. The only command is the detach from OnClose.
			if len(posts) != 2 || len(calls) != 1 || calls[0] != "Detached(5)" {
				t.Fatalf("removed player, op %#x: posts %v calls %v", op, posts, calls)
			}
		case m == sessionRemoved:
			if len(calls) != 0 || len(posts) != 0 {
				t.Fatalf("removed player, op %#x: posts %v calls %v", op, posts, calls)
			}
		case m == sessionAccountManager && op == 0x14:
			if len(posts) != 1 || !callsHavePrefixes(calls, "Logout(") {
				t.Fatalf("account manager logout: posts %v calls %v", posts, calls)
			}
		case m == sessionAccountManager && op == 0x96:
			if len(posts) > 1 || !callsHavePrefixes(calls, "Say(") {
				t.Fatalf("account manager speech: posts %v calls %v", posts, calls)
			}
		case m == sessionViewer && op == 0x96:
			if len(posts) > 1 || !callsHavePrefixes(calls, "ViewerSay(") {
				t.Fatalf("viewer speech: posts %v calls %v", posts, calls)
			}
		case m == sessionViewer && (op == 0x14 || op == 0x1E || op == 0x97 || op == 0xAA):
			if len(posts) != 1 || !callsHavePrefixes(calls, "Viewer") {
				t.Fatalf("viewer op %#x: posts %v calls %v", op, posts, calls)
			}
		default:
			// Everything else only answers with Cancel Walk and never reaches a command.
			if len(posts) != 1 || len(calls) != 0 {
				t.Fatalf("mode %d op %#x: posts %v calls %v, want one Cancel Walk", m, op, posts, calls)
			}
		}
		if s.conn.Closing() && m != sessionRemoved {
			t.Fatalf("well-formed packet %#x closed the session", op)
		}
		if strings.Contains(e.console.String(), "panicked:") {
			t.Fatal(e.console.String())
		}
	})
}

// FuzzParseSay builds the speech packet from its grammar, so every speak class, over-long text and
// truncated length prefix is exercised instead of one random byte string.
func FuzzParseSay(f *testing.F) {
	f.Add(uint8(enums.SPEAK_SAY), "", uint16(0), "hello", uint8(0))
	f.Add(uint8(enums.SPEAK_PRIVATE), "Bob", uint16(0), "psst", uint8(1))
	f.Add(uint8(enums.SPEAK_CHANNEL_Y), "", uint16(5), "channel", uint8(0))
	f.Add(uint8(enums.SPEAK_SAY), "", uint16(0), strings.Repeat("x", 256), uint8(2))
	f.Add(uint8(enums.SPEAK_SAY), "", uint16(0), strings.Repeat("x", 255), uint8(0))
	f.Add(uint8(enums.SPEAK_PRIVATE_RED), "Bob", uint16(0), "a\x00b", uint8(1))
	f.Add(uint8(enums.SPEAK_SAY), "", uint16(0), "cut", uint8(4))
	f.Add(uint8(0xFF), "r", uint16(7), "", uint8(6))
	f.Fuzz(func(t *testing.T, class uint8, receiver string, channel uint16, text string, mode uint8) {
		if len(receiver) > 300 || len(text) > 600 {
			t.Skip()
		}
		sc := enums.SpeakClasses(class)
		hasReceiver := sc == enums.SPEAK_PRIVATE || sc == enums.SPEAK_PRIVATE_RED || sc == enums.SPEAK_RVR_ANSWER
		hasChannel := sc == enums.SPEAK_CHANNEL_Y || sc == enums.SPEAK_CHANNEL_RN || sc == enums.SPEAK_CHANNEL_RA
		packet := []byte{0x96, class}
		if hasReceiver {
			packet = binary.LittleEndian.AppendUint16(packet, uint16(len(receiver)))
			packet = append(packet, receiver...)
		}
		if hasChannel {
			packet = binary.LittleEndian.AppendUint16(packet, channel)
		}
		packet = binary.LittleEndian.AppendUint16(packet, uint16(len(text)))
		packet = append(packet, text...)
		cut := mode&4 != 0
		if cut {
			packet = packet[:len(packet)-1]
		}

		m := sessionMode(mode % 3)
		if m == sessionRemoved {
			m = sessionAccountManager // A removed player never speaks; FuzzParsePacketModes covers that gate.
		}
		e, s := sessionForMode(t, m)
		if parsePostAcceptTestPacket(s, packet) {
			if !cut {
				t.Fatalf("a well-formed speech packet overran: % x", packet)
			}
			expectPostAcceptReadError(t, e, s)
			return
		}
		if cut {
			t.Fatalf("a truncated speech packet was accepted: % x", packet)
		}
		calls := drainGameCalls(e)
		posts := e.post.take()
		if len(text) > 255 {
			if len(posts) != 0 || len(calls) != 0 {
				t.Fatalf("a %d-byte text was dispatched: posts %v calls %v", len(text), posts, calls)
			}
			return
		}
		wantReceiver, wantChannel := "", uint16(0)
		if hasReceiver {
			wantReceiver = receiver
		}
		if hasChannel {
			wantChannel = channel
		}
		want := fmt.Sprintf("Say(5,%d,%d,%q,%q)", wantChannel, class, wantReceiver, text)
		if m == sessionViewer {
			want = fmt.Sprintf("ViewerSay(true,%d,%d,%q)", wantChannel, class, text)
		}
		if len(posts) != 1 || len(calls) != 1 || calls[0] != want {
			t.Fatalf("posts %v calls %q, want %q", posts, calls, want)
		}
	})
}

func TestDecodeChatAndTextCommandsDispatchWithoutDeadline(t *testing.T) {
	cases := []struct {
		name string
		pkt  []byte
		want string
	}{
		{"0x97 request channels", []byte{0x97}, "RequestChannels(5)"},
		{"0x98 open channel (u16 little-endian)", cat0(0x98, le16(0x0102)), "OpenChannel(5,258)"},
		{"0x98 channel 0xFFFF", cat0(0x98, le16(0xFFFF)), "OpenChannel(5,65535)"},
		{"0x99 close channel", cat0(0x99, le16(9)), "CloseChannel(5,9)"},
		{"0x9A open private", cat0(0x9A, lstr("Bob")), `OpenPrivate(5,"Bob")`},
		{"0x9B process report", cat0(0x9B, lstr("Bob")), `ProcessRVR(5,"Bob")`},
		{"0x9C close report", cat0(0x9C, lstr("Bob")), `CloseRVR(5,"Bob")`},
		{"0x9D cancel report", []byte{0x9D}, "CancelRVR(5)"},
		{"0xAA create private channel", []byte{0xAA}, "CreatePrivate(5)"},
		{"0xAB invite", cat0(0xAB, lstr("Bob")), `Invite(5,"Bob")`},
		{"0xAC exclude", cat0(0xAC, lstr("Bob")), `Exclude(5,"Bob")`},
		{"empty name", cat0(0xAB, lstr("")), `Invite(5,"")`},
		{"name with a byte outside ASCII", cat0(0x9A, lstr("Jo\xe9")), "OpenPrivate(5,\"Jo\\xe9\")"},
		{"0x89 text (u32 + string)", cat0(0x89, le32(0x12345678), lstr("Fulano\nThais")), `WriteItem(5,305419896,"Fulano\nThais")`},
		{"0x89 empty text", cat0(0x89, le32(7), lstr("")), `WriteItem(5,7,"")`},
		{"0x8A list (u8 + u32 + string)", cat0(0x8A, []byte{3}, le32(0x01020304), lstr("Visitante\n*.")),
			`HouseWindow(5,3,16909060,"Visitante\n*.")`},
		{"0x8A list 0", cat0(0x8A, []byte{0}, le32(1), lstr("x")), `HouseWindow(5,0,1,"x")`},
		{"0xE6 report bug", cat0(0xE6, lstr("falha no mapa")), `ReportBug(5,"falha no mapa")`},
		{"0x32 extended opcode", cat0(0x32, []byte{0xFF}, lstr("buf")), `ExtendedOpcode(5,255,"buf")`},
		{"0x32 empty buffer", cat0(0x32, []byte{0x00}, lstr("")), `ExtendedOpcode(5,0,"")`},
		// r3777 ignores trailing bytes after the last field.
		{"0x98 with extra bytes", cat0(0x98, le16(9), []byte{1, 2, 3}), "OpenChannel(5,9)"},
		{"0xAB with extra bytes", cat0(0xAB, lstr("Bob"), []byte{9}), `Invite(5,"Bob")`},
	}
	e, c := acceptedEnv(t, false)
	for _, k := range cases {
		c.sendOp(k.pkt...)
		if got := e.next(); got != k.want {
			t.Errorf("%s: %s, expected %s", k.name, got, k.want)
		}
		if got := e.post.take(); len(got) != 1 || got[0] != "post" {
			t.Errorf("%s: posted task %v, expected [post] (without a deadline)", k.name, got)
		}
	}
	e.none()
}

func TestSessionClosesOnTruncatedCommand(t *testing.T) {
	cases := map[string][]byte{
		"0x98 without channel":  {0x98},
		"0x98 partial channel":  {0x98, 9},
		"0x99 without channel":  {0x99, 9},
		"0x9A without name":     {0x9A},
		"0x9A length only":      {0x9A, 3},
		"0x9A truncated name":   {0x9A, 3, 0, 'B', 'o'},
		"0x9B truncated name":   {0x9B, 9, 0, 'B'},
		"0x9C without name":     {0x9C},
		"0xAB truncated name":   {0xAB, 4, 0, 'B', 'o', 'b'},
		"0xAC without name":     {0xAC, 1},
		"0x89 without id":       {0x89, 1, 2, 3},
		"0x89 without text":     {0x89, 1, 0, 0, 0},
		"0x89 truncated text":   {0x89, 1, 0, 0, 0, 5, 0, 'a'},
		"0x8A list only":        {0x8A, 0},
		"0x8A without text":     {0x8A, 0, 1, 0, 0, 0},
		"0x8A truncated text":   {0x8A, 0, 1, 0, 0, 0, 5, 0, 'a'},
		"0xE6 without comment":  {0xE6},
		"0xE6 truncated":        {0xE6, 9, 0, 'a'},
		"0x32 with nothing":     {0x32},
		"0x32 without buffer":   {0x32, 7},
		"0x32 truncated buffer": {0x32, 7, 4, 0, 'a'},
	}
	for name, pkt := range cases {
		t.Run(name, func(t *testing.T) {
			e, c := acceptedEnv(t, false)
			c.sendOp(pkt...)
			c.expectClosed()
			if got := e.next(); got != "Detached(5)" {
				t.Fatalf("got %s", got)
			}
			e.none()
		})
	}
}

func TestChatCommandsWithoutArgumentsAreDispatched(t *testing.T) {
	e, c := acceptedEnv(t, false)
	for _, op := range []byte{0x97, 0x9D, 0xAA} {
		c.sendOp(op)
		if got := e.next(); got == "" {
			t.Fatalf("0x%02X did not become command", op)
		}
	}
}

func TestAccountManagerCancelsUnsupportedCommands(t *testing.T) {
	e, c := acceptedEnv(t, true)
	e.post.take()
	c.sendOp(0x97)
	c.sendOp(0x98, 9, 0)
	c.sendOp(0x9A, 3, 0, 'B', 'o', 'b')
	c.sendOp(0xAA)
	c.sendOp(0xAB, 3, 0, 'B', 'o', 'b')
	c.sendOp(0x89, 1, 0, 0, 0, 0, 0)
	c.sendOp(0x8A, 0, 1, 0, 0, 0, 0, 0)
	c.sendOp(0xE6, 0, 0)
	c.sendOp(0x32, 1, 0, 0)
	e.none()
	waitKinds(t, e, 9)
}

func TestSession_UnknownOpcodeLogLimit(t *testing.T) {
	e, c := acceptedEnv(t, false)
	for range 7 {
		c.sendOp(0xF9)
	}
	c.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("before the limit: call = %s", got)
	}

	c.sendOp(0xF9)
	c.expectClosed()
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("on reaching the limit: call = %s", got)
	}

	for _, check := range []struct {
		file    string
		message string
	}{
		{"admin.log", "Hero sent unknown byte: 0xf9"},
		{"admin.log", "Hero disconnected after 8 unknown bytes"},
		{"bots/Hero.log", "Received byte 0xf9"},
	} {
		contents, err := os.ReadFile(filepath.Join(e.logs, check.file))
		if err != nil {
			t.Fatal(err)
		}
		if count := bytes.Count(contents, []byte(check.message)); count != 1 {
			t.Errorf("%s: %q occurred %d time(es), expected 1", check.file, check.message, count)
		}
	}

	fresh := e.dial()
	e.login(fresh)
	e.sync()
	fresh.sendOp(0xF9)
	fresh.sendOp(0x1E)
	if got := e.next(); got != "Ping(5)" {
		t.Fatalf("new in session: call = %s", got)
	}
}

func TestSession_UnknownOpcodeBanAtLogLimit(t *testing.T) {
	e, c := acceptedEnv(t, false)
	cfg, err := e.srv.d.Config.Load().WithBool(config.BanUnknownBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.d.Config.Store(cfg)

	for i := range 8 {
		c.sendOp(0xF9)
		if got := e.next(); got != "UnknownByte(5,true)" {
			t.Fatalf("opcode %d: call = %s", i+1, got)
		}
	}
	c.expectClosed()
	if got := e.next(); got != "Detached(5)" {
		t.Fatalf("on reaching the limit: call = %s", got)
	}
}
