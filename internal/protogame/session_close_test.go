// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unsafe"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type immediatePoster struct{}

func (immediatePoster) Post(task dispatch.Task) bool {
	task()
	return true
}

// The dispatcher accepts the task and recovers a panic inside it.
type recoveringPoster struct {
	recovered any
}

func (p *recoveringPoster) Post(task dispatch.Task) bool {
	func() {
		defer func() {
			if r := recover(); r != nil {
				p.recovered = r
			}
		}()
		task()
	}()
	return true
}

type fullGameQueue struct{}

func (fullGameQueue) Post(dispatch.Task) bool { return false }

type failAfter struct{ n, at int }

func (p *failAfter) Post(task dispatch.Task) bool {
	p.n++
	if p.n >= p.at {
		return false
	}
	task()
	return true
}

func markPlayerRemoved(t *testing.T, p *world.Player) {
	t.Helper()
	field := reflect.ValueOf(p).Elem().FieldByName("removed")
	if !field.IsValid() {
		t.Fatal("player removed flag is unavailable")
	}
	*(*bool)(unsafe.Pointer(field.UnsafeAddr())) = true
}

func expectGameClose(t *testing.T, s *Session, reason string) {
	t.Helper()
	totals := s.conn.Manager().CloseTotals()
	if len(totals) != 1 || totals[0].Protocol != "game" || totals[0].Reason != reason || totals[0].Total != 1 {
		t.Fatalf("totals = %+v, want one game/%s", totals, reason)
	}
}

func TestSessionCloseReason(t *testing.T) {
	t.Run("game_queue_full", func(t *testing.T) {
		s, _ := sessionForLimits(t, fullGameQueue{}, nil, nil)
		s.post(func() {})
		expectGameClose(t, s, "game_queue_full")
	})

	t.Run("decode_invalid", func(t *testing.T) {
		s, _ := sessionForLimits(t, immediatePoster{}, nil, nil)
		s.parseFightModes(s.conn, netmsg.NewNetworkMessage(), 1)
		expectGameClose(t, s, "decode_invalid")
	})

	t.Run("oversized_say", func(t *testing.T) {
		s, _ := sessionForLimits(t, immediatePoster{}, nil, nil)
		for range 7 {
			s.rejectOversizedSay(s.conn, 300)
		}
		if totals := s.conn.Manager().CloseTotals(); len(totals) != 0 {
			t.Fatalf("early oversized messages closed the connection: %+v", totals)
		}
		s.rejectOversizedSay(s.conn, 300)
		expectGameClose(t, s, "decode_invalid")
	})

	t.Run("session_removed", func(t *testing.T) {
		s, _ := sessionForLimits(t, immediatePoster{}, nil, nil)
		player := &world.Player{}
		s.player = player
		markPlayerRemoved(t, player)
		s.parseLogout(1)
		expectGameClose(t, s, "session_removed")
	})

	t.Run("relogin_window", func(t *testing.T) {
		s, _ := sessionForLimits(t, immediatePoster{}, nil, nil)
		s.SendReLoginWindow()
		if s.conn.Closing() || len(s.conn.Manager().CloseTotals()) != 0 {
			t.Fatal("relogin notice closed the connection")
		}
		s.parseLogout(1)
		expectGameClose(t, s, "relogin_window")
	})

	t.Run("logout", func(t *testing.T) {
		cmds := newFakeCmds()
		s, _ := sessionForLimits(t, immediatePoster{}, cmds, nil)
		cmds.currentClient = s
		cmds.onPlayerLogout = func(uint32) { s.Disconnect() }
		s.parseLogout(9)
		expectGameClose(t, s, "logout")
		if got := s.conn.Manager().CloseCount("game", "requested"); got != 0 {
			t.Fatalf("requested = %d", got)
		}
	})

	t.Run("logout_without_disconnect", func(t *testing.T) {
		cmds := newFakeCmds()
		s, _ := sessionForLimits(t, immediatePoster{}, cmds, nil)
		player := &world.Player{}
		s.player = player
		cmds.currentClient = s
		cmds.onPlayerLogout = func(uint32) { markPlayerRemoved(t, player) }
		s.parseLogout(9)
		expectGameClose(t, s, "logout")
	})

	t.Run("logout_refused", func(t *testing.T) {
		cmds := newFakeCmds()
		s, _ := sessionForLimits(t, immediatePoster{}, cmds, nil)
		cmds.currentClient = s
		cmds.onPlayerLogout = func(uint32) {}
		s.parseLogout(9)
		if totals := s.conn.Manager().CloseTotals(); len(totals) != 0 {
			t.Fatalf("refused logout recorded %+v", totals)
		}
		s.Disconnect()
		expectGameClose(t, s, "server_disconnect")
		if got := s.conn.Manager().CloseCount("game", "logout"); got != 0 {
			t.Fatalf("logout = %d", got)
		}
	})

	t.Run("logout_panic", func(t *testing.T) {
		cmds := newFakeCmds()
		poster := &recoveringPoster{}
		s, _ := sessionForLimits(t, poster, cmds, nil)
		cmds.currentClient = s
		cmds.onPlayerLogout = func(uint32) { panic("logout") }
		s.parseLogout(9)
		if poster.recovered != "logout" {
			t.Fatalf("recovered = %v", poster.recovered)
		}
		s.Disconnect()
		expectGameClose(t, s, "server_disconnect")
		if got := s.conn.Manager().CloseCount("game", "logout"); got != 0 {
			t.Fatalf("logout = %d", got)
		}
	})

	t.Run("server_disconnect", func(t *testing.T) {
		s, _ := sessionForLimits(t, immediatePoster{}, newFakeCmds(), nil)
		s.Disconnect()
		expectGameClose(t, s, "server_disconnect")
		if got := s.conn.Manager().CloseCount("game", "requested"); got != 0 {
			t.Fatalf("requested = %d", got)
		}
	})

	t.Run("labeled_close", func(t *testing.T) {
		cases := []struct {
			name, reason string
			fire         func(t *testing.T, s *Session)
		}{
			{"extra_overrun", "decode_invalid", func(t *testing.T, s *Session) {
				s.parseExtra(s.conn, netmsg.NewNetworkMessage(), 1, 0x85)
			}},
			{"debug_overrun", "decode_invalid", func(t *testing.T, s *Session) {
				s.parseExtra(s.conn, netmsg.NewNetworkMessage(), 1, 0xE8)
			}},
			{"waiting_list", "login_reject", func(t *testing.T, s *Session) {
				s.SendWaitingList(1, 2)
			}},
			{"login_refusal", "login_reject", func(t *testing.T, s *Session) {
				s.DisconnectClient(0x14, "no")
			}},
			{"shutdown", "server_stop", func(t *testing.T, s *Session) {
				s.d.Status.(*world.StatusBoard).SetState(world.GAMESTATE_SHUTDOWN)
				s.parseFirstPacket(s.conn, netmsg.NewNetworkMessage())
			}},
			{"bad_rsa", "decode_invalid", func(t *testing.T, s *Session) {
				s.d.RSA = netmsg.DefaultRSA()
				s.charName = "unset"
				s.parseFirstPacket(s.conn, loginCloseMessage(t, "acc", "Hero", "secret", false, false))
				if s.charName != "unset" {
					t.Fatalf("rejected block parsed a character %q", s.charName)
				}
			}},
			{"login_overrun", "decode_invalid", func(t *testing.T, s *Session) {
				s.d.RSA = netmsg.DefaultRSA()
				s.charName = "unset"
				s.parseFirstPacket(s.conn, loginCloseMessage(t, "acc", "Hero", "secret", true, true))
				if s.charName != "Hero" {
					t.Fatalf("overrun stopped before the character, name %q", s.charName)
				}
			}},
			{"cast_queue_full", "game_queue_full", func(t *testing.T, s *Session) {
				if got := postLoginClose(t, s, "enableCast = true\n", &failAfter{at: 1}, ""); got != 0 {
					t.Fatalf("authenticate calls = %d, want 0", got)
				}
			}},
			{"cast_login_queue_full", "game_queue_full", func(t *testing.T, s *Session) {
				if got := postLoginClose(t, s, "enableCast = true\n", &failAfter{at: 2}, ""); got != 1 {
					t.Fatalf("authenticate calls = %d, want 1", got)
				}
			}},
			{"character_queue_full", "game_queue_full", func(t *testing.T, s *Session) {
				if got := postLoginClose(t, s, "enableCast = false\n", &failAfter{at: 1}, "acc"); got != 0 {
					t.Fatalf("authenticate calls = %d, want 0", got)
				}
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s, _ := sessionForLimits(t, immediatePoster{}, newFakeCmds(), nil)
				tc.fire(t, s)
				expectGameClose(t, s, tc.reason)
			})
		}
	})
}

func postLoginClose(t *testing.T, s *Session, lua string, queue *failAfter, account string) int {
	t.Helper()
	var authenticated int
	cmds := newFakeCmds()
	cmds.onAuthenticateCast = func(string, string, tools.NameSource) (world.CastTicket, string) {
		authenticated++
		return world.CastTicket{}, ""
	}
	s.d.Cmds = cmds
	s.d.Queue = queue
	useCloseConfig(t, s, "encryptionType = \"plain\"\naccountManager = false\n"+lua)
	s.d.Store = newFakeStore()
	s.d.RSA = netmsg.DefaultRSA()
	s.d.Status.(*world.StatusBoard).SetState(world.GAMESTATE_NORMAL)
	s.parseFirstPacket(s.conn, loginCloseMessage(t, account, "Hero", "secret", false, true))
	return authenticated
}

func useCloseConfig(t *testing.T, s *Session, lua string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte(lua), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s.d.Config = config.NewHolder(cfg)
}

func loginCloseMessage(t *testing.T, account, character, password string, overrun, encrypt bool) *netmsg.NetworkMessage {
	t.Helper()
	blk := make([]byte, netmsg.RSABlockSize)
	if encrypt {
		for i, k := range testKey {
			binary.LittleEndian.PutUint32(blk[1+4*i:], k)
		}
		p := 18
		passwordAt := p
		for i, text := range []string{account, character, password} {
			if i == 2 {
				passwordAt = p
			}
			binary.LittleEndian.PutUint16(blk[p:], uint16(len(text)))
			p += 2 + copy(blk[p+2:], text)
		}
		if overrun {
			binary.LittleEndian.PutUint16(blk[passwordAt:], 0xFFFF)
		}
		netmsg.DefaultRSA().EncryptPublic(blk)
	} else {
		for i := range blk {
			blk[i] = 0xFF
		}
	}
	body := append([]byte{2, 0, 0x5C, 0x03}, blk...)
	msg := netmsg.NewNetworkMessage()
	copy(msg.BodyBuffer(), body)
	msg.SetReceived(len(body))
	return msg
}
