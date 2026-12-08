// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/world"
)

// decryptGameFrames decodes the encrypted game frames the server wrote after the first packet.
func decryptGameFrames(t *testing.T, raw []byte) [][]byte {
	t.Helper()
	var payloads [][]byte
	for len(raw) > 0 {
		if len(raw) < 2 || int(binary.LittleEndian.Uint16(raw)) > len(raw)-2 {
			t.Fatalf("inconsistent frame length in %x", raw)
		}
		n := int(binary.LittleEndian.Uint16(raw))
		m := netmsg.NewNetworkMessage()
		copy(m.BodyBuffer(), raw[2:2+n])
		m.SetReceived(n)
		if n < 4 || m.PeekU32() != netmsg.AdlerChecksum(raw[2+4:2+n]) {
			t.Fatalf("bad checksum in frame %x", raw[:2+n])
		}
		m.Skip(4)
		if err := m.XTEADecrypt(testKey); err != nil {
			t.Fatalf("undecryptable frame %x: %v", raw[:2+n], err)
		}
		payloads = append(payloads, []byte(m.GetRaw()))
		raw = raw[2+n:]
	}
	return payloads
}

// plainUp is the plain-password fold: ASCII a-z and bytes 0xE0-0xFF drop by 32.
// Unicode case pairs stay put, so a long s does not match "secret".
func plainUp(c byte) byte {
	if (c >= 'a' && c <= 'z') || c >= 0xE0 {
		return c - 32
	}
	return c
}

func plainPasswordEqual(got, want string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := 0; i < len(got); i++ {
		if plainUp(got[i]) != plainUp(want[i]) {
			return false
		}
	}
	return true
}

// FuzzGameFirstPacket sends the first game packet built from its grammar (system, version,
// credentials) with a damaged RSA block, truncation or overrun, in every server state.
func FuzzGameFirstPacket(f *testing.F) {
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(0))
	f.Add(uint16(10), uint16(860), true, "acc", "Hero", "secret", uint8(0))
	f.Add(uint16(2), uint16(859), false, "acc", "Hero", "secret", uint8(0))
	f.Add(uint16(2), uint16(861), false, "acc", "Hero", "secret", uint8(0))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "wrong", uint8(0))
	f.Add(uint16(2), uint16(860), false, "nope", "Hero", "secret", uint8(0))
	f.Add(uint16(2), uint16(860), false, "", "", "", uint8(0x10))
	f.Add(uint16(2), uint16(860), false, "", "", "", uint8(0x20))
	f.Add(uint16(2), uint16(860), false, "1", "Account Manager", "1", uint8(0x10))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(0x04))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(0x08))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(0x0C))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(1))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(2))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(3))
	f.Add(uint16(2), uint16(860), false, "acc", "Hero", "secret", uint8(0x40))
	f.Fuzz(func(t *testing.T, osID, version uint16, gm bool, account, character, password string, mode uint8) {
		if len(account)+len(character)+len(password) > 100 {
			t.Skip()
		}
		damage := mode & 3 // 0 valid, 1 non-zero first plaintext byte, 2 truncated, 3 trailing byte.
		state := []world.GameState{world.GAMESTATE_NORMAL, world.GAMESTATE_STARTUP, world.GAMESTATE_MAINTAIN,
			world.GAMESTATE_SHUTDOWN}[mode>>2&3]
		accountManager, cast := mode&0x10 != 0, mode&0x20 != 0
		overrun := mode&0x40 != 0

		e := newEnv(t, envOpts{lua: fmt.Sprintf("accountManager = %t\nenableCast = %t\n", accountManager, cast)})
		e.status.SetState(state)
		e.cmds.onLogin = func(_ world.LoginRequest, cl world.GameClient) {
			cl.(*Session).conn.Close() // Without Accept the session would stay open: end the exchange.
		}
		c := e.dial()
		c.readPayload()

		blk := make([]byte, netmsg.RSABlockSize)
		for i, k := range testKey {
			binary.LittleEndian.PutUint32(blk[1+4*i:], k)
		}
		p := 17
		if gm {
			blk[p] = 1
		}
		p++
		passwordLength := p
		for i, s := range []string{account, character, password} {
			if i == 2 {
				passwordLength = p
			}
			binary.LittleEndian.PutUint16(blk[p:], uint16(len(s)))
			p += 2 + copy(blk[p+2:], s)
		}
		if overrun {
			binary.LittleEndian.PutUint16(blk[passwordLength:], 0xFFFF)
		}
		if damage == 1 {
			blk[0] = 1
		}
		netmsg.DefaultRSA().EncryptPublic(blk)
		payload := append([]byte{0x0A, byte(osID), byte(osID >> 8), byte(version), byte(version >> 8)}, blk...)
		switch damage {
		case 2:
			payload = payload[:len(payload)-netmsg.RSABlockSize/2]
		case 3:
			payload = append(payload, 0)
		}
		c.writeRaw(payload)

		_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
		raw, err := io.ReadAll(c.nc)
		if err != nil {
			t.Fatalf("the session did not close: %v", err)
		}
		e.sync()
		if strings.Contains(e.console.String(), "panicked:") {
			t.Fatal(e.console.String())
		}

		var refusals []string
		for _, frame := range decryptGameFrames(t, raw) {
			switch {
			case osID >= uint16(enums.CLIENTOS_OTCLIENT_LINUX) && slices.Equal(frame, []byte{0x32, 0, 0, 0}):
			case len(frame) >= 3 && (frame[0] == 0x14 || frame[0] == 0x0A) &&
				int(binary.LittleEndian.Uint16(frame[1:])) == len(frame)-3 && !strings.Contains(string(frame[3:]), "\x00"):
				refusals = append(refusals, string(frame[3:]))
			default:
				t.Fatalf("unexpected frame %x", frame)
			}
		}
		var login []world.LoginRequest
		for len(e.cmds.reqs) > 0 {
			login = append(login, <-e.cmds.reqs)
		}

		switch {
		case damage != 0 || state == world.GAMESTATE_SHUTDOWN:
			if len(refusals) != 0 || len(login) != 0 {
				t.Fatalf("damage %d state %d: refusals %q login %v", damage, state, refusals, login)
			}
			if damage != 0 && state != world.GAMESTATE_SHUTDOWN && !strings.Contains(e.console.String(), "Protocol::RSA_decrypt") {
				t.Fatal("a rejected RSA block was not logged")
			}
		case overrun:
			if len(refusals) != 0 || len(login) != 0 {
				t.Fatalf("an overrun credential block got refusals %q login %v", refusals, login)
			}
		case len(login) > 1 || len(login) == 1 && len(refusals) != 0:
			t.Fatalf("one packet produced login %v and refusals %q", login, refusals)
		case len(login) == 1:
			req := login[0]
			var wantAccountID uint32
			switch {
			case account == "acc" && plainPasswordEqual(password, "secret"):
				wantAccountID = 7
			case account == "1" && password == "1", account == "" && accountManager && !cast:
				wantAccountID = 1
			}
			if wantAccountID == 0 || version != ClientVersionMin || state != world.GAMESTATE_NORMAL || req.Version != version ||
				req.Name != character || req.AccountID != wantAccountID || req.Ctx == nil {
				t.Fatalf("login for account %q, version %d, state %d: %+v, want character %q and account ID %d", account, version, state, req, character, wantAccountID)
			}
		case len(refusals) != 1:
			t.Fatalf("no login and refusals %q", refusals)
		}
	})
}

func TestPlainPasswordKeepsASCIIFold(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password string
		wantID   uint32
	}{
		{name: "seCrEt", password: "seCrEt", wantID: 7},
		{name: "ſecret", password: "ſecret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, envOpts{})
			e.cmds.onLogin = func(_ world.LoginRequest, cl world.GameClient) {
				cl.(*Session).conn.Close()
			}
			c := e.dial()
			c.readPayload()
			c.sendFirst(2, 860, false, "acc", "Hero", tc.password)
			_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
			raw, err := io.ReadAll(c.nc)
			if err != nil {
				t.Fatalf("the session did not close: %v", err)
			}
			var refusals []string
			for _, frame := range decryptGameFrames(t, raw) {
				if len(frame) >= 3 && (frame[0] == 0x14 || frame[0] == 0x0A) &&
					int(binary.LittleEndian.Uint16(frame[1:])) == len(frame)-3 && !strings.Contains(string(frame[3:]), "\x00") {
					refusals = append(refusals, string(frame[3:]))
					continue
				}
				t.Fatalf("unexpected frame %x", frame)
			}
			var login []world.LoginRequest
			for len(e.cmds.reqs) > 0 {
				login = append(login, <-e.cmds.reqs)
			}
			if tc.wantID == 0 {
				if len(login) != 0 || len(refusals) != 1 {
					t.Fatalf("password %q logged in: login %v refusals %q", tc.password, login, refusals)
				}
				return
			}
			if len(login) != 1 || len(refusals) != 0 || login[0].AccountID != tc.wantID || login[0].Name != "Hero" {
				t.Fatalf("password %q: login %v refusals %q, want account %d", tc.password, login, refusals, tc.wantID)
			}
		})
	}
}

func TestAccountManagerLoginDispatchesManagerMode(t *testing.T) {
	e := newEnv(t, envOpts{lua: "accountManager = true\n"})
	c := e.dial()
	c.readPayload()
	c.sendFirst(2, 860, false, "acc", "Account Manager", "secret")
	select {
	case req := <-e.cmds.reqs:
		if req.Mode != world.LoginManager || req.Name != "Account Manager" || req.AccountID != 7 {
			t.Fatalf("Account Manager request: %+v", req)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing Account Manager request")
	}
}

func TestSession_ClientOSOnLogin(t *testing.T) {
	e := newEnv(t, envOpts{})
	_, game, ground, _, _ := newMapSession(t)
	pos := position.Position{X: 100, Y: 200, Z: 7}
	loadFlat(t, game, ground, pos.X, pos.X, pos.Y, pos.Y, pos.Z)
	game.SetPersistence(combatStore{fakeStore: e.store, heroPos: pos})
	e.srv.d.Game = game
	e.cmds.onLogin = game.Login

	var originalID uint32
	for _, tc := range []struct {
		name string
		os   uint16
	}{
		{name: "OS9", os: 9},
		{name: "relogin_OS10", os: 10},
		{name: "relogin_OS9", os: 9},
	} {
		if !t.Run(tc.name, func(t *testing.T) {
			e.t = t
			c := e.dial()
			c.readPayload()

			login := make(chan struct{})
			resumeLogin := sync.OnceFunc(func() { close(login) })
			defer resumeLogin()
			if !e.q.Post(func() { <-login }) {
				t.Fatal("queue refused the barrier of the login")
			}
			c.sendFirst(tc.os, 860, false, "acc", "Hero", "secret")
			if tc.os == 10 {
				eq(t, "negotiation before login", c.readPayload(), 0x32, 0x00, 0x00, 0x00)
			} else {
				c.expectNothingNow()
			}
			resumeLogin()

			initial := c.readPayload()
			if len(initial) < 5 || initial[0] != 0x0A {
				t.Fatalf("expected 0x0A after the negotiation, received % x", initial)
			}
			id := binary.LittleEndian.Uint32(initial[1:5])
			if id == 0 {
				t.Fatal("login returned id zero")
			}
			if originalID == 0 {
				originalID = id
			} else if id != originalID {
				t.Fatalf("the relogin switched the ID of the player: %d → %d", originalID, id)
			}

			done := make(chan struct{})
			frame := make(chan struct{})
			resumeFrame := sync.OnceFunc(func() { close(frame) })
			defer resumeFrame()
			if !e.q.Post(func() {
				defer func() { close(done); <-frame }()
				s := e.cmds.currentClient.(*Session)
				s.SendExtendedOpcode(0x45, "X")
				if want := tc.os == 10; s.queued != want {
					t.Errorf("OS %d: pending output for 0x32 = %t, expected %t", tc.os, s.queued, want)
				}
				s.SendTutorial(0xF2)
				s.SendMapMarker(pos, 0x83, "")
			}) {
				t.Fatal("queue refused the emit")
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("queue did not run the sends")
			}
			c.expectNothingNow()
			resumeFrame()

			want := []byte{0xDC, 0xF2, 0xDD, 100, 0, 200, 0, 7, 0x83, 0, 0}
			if tc.os == 10 {
				want = append([]byte{0x32, 0x45, 0x01, 0x00, 'X'}, want...)
			}
			eq(t, "frame delivered by EndFrame", c.readPayload(), want...)
			c.expectNothing()
			if err := c.nc.Close(); err != nil {
				t.Fatal(err)
			}
			if got, want := e.next(), fmt.Sprintf("Detached(%d)", id); got != want {
				t.Fatalf("after close: %s, expected %s", got, want)
			}
			e.sync()
		}) {
			break
		}
	}
}
