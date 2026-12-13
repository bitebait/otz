// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
)

func TestLoadgenLoopbackAndAccounts(t *testing.T) {
	for in, want := range map[string]string{
		"127.1.2.3:7171": "127.1.2.3:7171", "localhost:7171": "127.0.0.1:7171", "[::1]:7171": "[::1]:7171",
		"[::ffff:127.0.0.1]:7171": "127.0.0.1:7171", "192.0.2.1:7171": "", "localhost:0": "",
		"[::]:7171": "", "other.test:7171": "", "127.0.0.1:65536": "",
	} {
		got, _ := loopbackAddress(in)
		if got != want {
			t.Errorf("%q resolved to %q, want %q", in, got, want)
		}
	}
	path := filepath.Join(t.TempDir(), "accounts.csv")
	write := func(rows string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("account,password,character\n"+rows), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("account1,\"dummy,one\",Alice\naccount2,dummy,Bob\n")
	if rows, err := readAccounts(path, 2); err != nil || len(rows) != 2 || rows[0].password != "dummy,one" {
		t.Fatal("valid CSV was rejected")
	}
	for _, rows := range []string{"acc,example-secret,Alice\nACC,example-secret,Bob\n",
		"acc,example-secret,Alice\nnext,example-secret,ALICE\n", "acc,example-secret,Alice\n",
		"acc,\"example-secret,Alice\n"} {
		write(rows)
		if _, err := readAccounts(path, 2); err == nil || strings.Contains(err.Error(), "example-secret") {
			t.Fatal("invalid CSV was accepted or leaked a password")
		}
	}
}

func TestLoadgenItemsClientVersion(t *testing.T) {
	for _, c := range []struct {
		name             string
		minor            uint32
		skipFlag         string
		wantVersionError bool
	}{
		{name: "minor 21 default", minor: 21, wantVersionError: false},
		{name: "minor 21 with skip", minor: 21, skipFlag: "true", wantVersionError: false},
		{name: "minor 21 without skip", minor: 21, skipFlag: "false", wantVersionError: true},
		{name: "minor 22 with skip", minor: 22, skipFlag: "true", wantVersionError: false},
		{name: "minor 22 without skip", minor: 22, skipFlag: "false", wantVersionError: true},
		{name: "minor 20 without skip", minor: 20, skipFlag: "false", wantVersionError: false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := writeLoadgenItems(t, c.minor)
			csv := filepath.Join(dir, "accounts.csv")
			if err := os.WriteFile(csv, []byte("account,password,character\nacc,dummy,Alice\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--login", "127.0.0.1:7171", "--accounts", csv, "--data", dir,
				"--duration", "1ms", "--timeout", "1ms"}
			if c.skipFlag != "" {
				args = append(args, "--skip-items-version="+c.skipFlag)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			var stdout, stderr strings.Builder
			code := run(ctx, args, &stdout, &stderr)
			gotErr := strings.Contains(stderr.String(), "Another (client) version of items.otb is required.")
			if gotErr != c.wantVersionError {
				t.Fatalf("exit=%d stderr=%q", code, stderr.String())
			}
			if c.wantVersionError && code != 2 {
				t.Fatalf("exit=%d, want 2", code)
			}
			if !c.wantVersionError && strings.Contains(stderr.String(), "--data:") {
				t.Fatalf("items load failed: %s", stderr.String())
			}
		})
	}
}

func writeLoadgenItems(t *testing.T, minor uint32) string {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "items")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	body := []byte{0, 0, 0, 0, 0xFE, 0, 0, 0, 0, 0, 1, 140, 0}
	body = binary.LittleEndian.AppendUint32(body, 3)
	body = binary.LittleEndian.AppendUint32(body, minor)
	body = append(body, make([]byte, 132)...)
	body = append(body, 0xFE, 0, 0, 0, 0, 0, 0x10, 2, 0)
	body = binary.LittleEndian.AppendUint16(body, 100)
	body = append(body, 0x11, 2, 0)
	body = binary.LittleEndian.AppendUint16(body, 1)
	body = append(body, 0xFF, 0xFF)
	xml := []byte(`<?xml version="1.0"?><items><item id="100" name="thing"/></items>`)
	for name, data := range map[string][]byte{
		"items.otb": body, "items.xml": xml, "randomization.xml": []byte(`<randomization/>`),
	} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadgenRoundWire(t *testing.T) {
	normal := account{"example", "dummy", "Alice"}
	for _, name := range []string{"refused", "external-game", "cancelled", "ramp-eof"} {
		t.Run(name, func(t *testing.T) {
			var logouts atomic.Int32
			addr := loadgenFixture(t, name, normal, &logouts)
			o := options{login: addr, ramp: 8, seed: 1, target: "Training Monk",
				spell: "utevo lux", duration: 5 * time.Second, timeout: time.Second}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if name == "cancelled" {
				cancel()
			}
			accounts := []account{normal}
			if name == "ramp-eof" {
				accounts = append(accounts, normal)
			}
			o.bots = len(accounts)
			got := runRound(ctx, o, accounts, nil)
			if name == "ramp-eof" {
				if got.Complete || got.Admitted != 1 || got.Losses != 1 || got.Failures["game_transport"] != 1 {
					t.Fatalf("report = %+v", got)
				}
				data, err := json.Marshal(got)
				const detail = `"first_failure":{"category":"game_transport","phase":"ramp","error":"receive game event: EOF"}`
				if err != nil || !strings.Contains(string(data), detail) {
					t.Fatalf("report JSON = %s, error = %v", data, err)
				}
				return
			}
			if got.Complete || got.Admitted != 0 || got.DurationSeconds != 0 || got.Failures["admission_incomplete"] != 1 {
				t.Fatalf("expected incomplete round, got %+v", got)
			}
			switch name {
			case "refused":
				if got.Refusals != 1 {
					t.Fatalf("refusals = %d", got.Refusals)
				}
			case "external-game":
				if got.Failures["non_loopback_game"] != 1 {
					t.Fatalf("failures = %v", got.Failures)
				}
			case "cancelled":
				if got.Failures["round_cancelled"] != 1 {
					t.Fatalf("failures = %v", got.Failures)
				}
			}
		})
	}
}

// loadgenLogoutNotes delivers 0x14 to a stress test. The key is the counter
// pointer passed into the fixture. A buffered send cannot replace the logout.
var loadgenLogoutNotes sync.Map

func loadgenFixture(t *testing.T, mode string, a account, logouts *atomic.Int32, packets ...func(*server.Conn, byte)) string {
	t.Helper()
	return loadgenListen(t, nil, mode, a, logouts, packets...)
}

func loadgenListen(t *testing.T, netw *servertest.Network, mode string, a account, logouts *atomic.Int32, packets ...func(*server.Conn, byte)) string {
	t.Helper()
	loop := netip.MustParseAddr("127.0.0.1")
	listen := func() net.Listener {
		if netw != nil {
			l, err := netw.Listen(loop)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			return l
		}
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	login, game := listen(), listen()
	lp, gp := login.Addr().(*net.TCPAddr).AddrPort().Port(), game.Addr().(*net.TCPAddr).AddrPort().Port()
	m := server.NewManager(server.Options{Listen: func(addr netip.AddrPort) (net.Listener, error) {
		if addr.Port() == lp {
			return login, nil
		}
		return game, nil
	}})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	err := m.Add(server.Service{ID: 0x01, Checksum: true, New: func(*server.Conn) server.Protocol {
		return &wireFixture{first: func(c *server.Conn, msg *netmsg.NetworkMessage) {
			if !fixtureKey(c, msg, 16) || msg.GetString() != a.name || msg.GetString() != a.password {
				c.Abort()
				return
			}
			put(c, func(o *netmsg.OutputMessage) {
				if mode == "refused" || mode == "login-refused-0b" {
					code := byte(0x0A)
					if mode == "login-refused-0b" {
						code = 0x0B
					}
					o.PutU8(code)
					o.PutString("fixture refused")
					return
				}
				o.PutU8(0x14)
				o.PutString("1\nfixture")
				o.PutU8(0x64)
				o.PutU8(1)
				o.PutString(a.character)
				o.PutString("fixture")
				if mode == "external-game" {
					o.PutU32(0x010200C0)
				} else {
					o.PutU32(0x0100007F)
				}
				o.PutU16(gp)
				o.PutU16(0)
			})
			c.Close()
		}}
	}}, lp, []netip.Addr{loop})
	if err != nil {
		t.Fatal(err)
	}
	var gameEntries atomic.Int32
	targetName, targetDescription := "Training Monk", "a training monk"
	if mode == "xlog-named" {
		targetName, targetDescription = "The Old Widow", "The Old Widow"
	}
	err = m.Add(server.Service{ID: 0x0A, Checksum: true, SingleSocket: true, New: func(*server.Conn) server.Protocol {
		pos := position.New(100, 100, 7)
		var realistic *realisticWire
		if mode == "realistic" || mode == "realistic-loss" {
			realistic = &realisticWire{pos: pos, injectedLoss: mode == "realistic-loss"}
		}
		return &wireFixture{
			connect: func(c *server.Conn) {
				c.EnableChecksum()
				put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x1F); o.PutU32(0); o.PutU8(0) })
			},
			first: func(c *server.Conn, msg *netmsg.NetworkMessage) {
				if !fixtureKey(c, msg, 4) || msg.GetU8() != 0 || msg.GetString() != a.name ||
					msg.GetString() != a.character || msg.GetString() != a.password {
					c.Abort()
					return
				}
				if mode == "game-refused" || mode == "game-queued" {
					put(c, func(o *netmsg.OutputMessage) {
						if mode == "game-queued" {
							o.PutU8(0x16)
							o.PutString("fixture queued")
							o.PutU8(1)
						} else {
							o.PutU8(0x14)
							o.PutString("fixture refused")
						}
					})
					c.Close()
					return
				}
				if mode == "ramp-eof" && gameEntries.Add(1) > 1 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					fixtureMapTarget(o, pos, targetName)
					if realistic != nil {
						realistic.enter(o, gameEntries.Add(1))
					}
				})
				switch mode {
				case "queue-pace":
					put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x1E) })
				case "queue-rush":
					put(c, func(o *netmsg.OutputMessage) { fixtureRelocate(o, pos, targetName) })
				}
				if mode == "ramp-eof" {
					c.Close()
				}
			},
			packet: func(c *server.Conn, msg *netmsg.NetworkMessage) {
				op := msg.GetU8()
				if len(packets) != 0 {
					packets[0](c, op)
					return
				}
				if realistic != nil && op != 0x14 {
					realistic.handle(c, op, msg)
					return
				}
				switch op {
				case 0x14:
					logouts.Add(1)
					if note, ok := loadgenLogoutNotes.Load(logouts); ok {
						select {
						case note.(chan struct{}) <- struct{}{}:
						default:
						}
					}
					c.Close()
				case 0x65, 0x66, 0x67, 0x68:
					offset := [...]position.Position{{Y: 0xffff}, {X: 1}, {Y: 1}, {X: 0xffff}}
					dest := pos.Add(offset[op-0x65])
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x6D)
						o.PutPosition(pos)
						o.PutU8(9)
						o.PutPosition(dest)
					})
					pos = dest
				case 0x96:
					class, text := msg.GetU8(), msg.GetString()
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0xAA)
						o.PutU32(1)
						o.PutString(a.character)
						o.PutU16(20)
						o.PutU8(class)
						o.PutPosition(pos)
						o.PutString(text)
						if text == "utevo lux" {
							o.PutU8(0x8D)
							o.PutU32(1)
							o.PutU8(6)
							o.PutU8(215)
						}
					})
				case 0xA1:
					if msg.GetU32() == 0x40000001 {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xB4)
							o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
							o.PutString("You deal 3 damage to " + targetDescription + ".")
						})
					}
				}
			},
		}
	}}, gp, []netip.Addr{loop})
	if err != nil {
		t.Fatal(err)
	}
	return login.Addr().String()
}

type wireFixture struct {
	connect       func(*server.Conn)
	first, packet func(*server.Conn, *netmsg.NetworkMessage)
}

func (p *wireFixture) OnConnect(c *server.Conn) {
	if p.connect != nil {
		p.connect(c)
	}
}
func (p *wireFixture) OnRecvFirstMessage(c *server.Conn, msg *netmsg.NetworkMessage) { p.first(c, msg) }
func (p *wireFixture) ParsePacket(c *server.Conn, msg *netmsg.NetworkMessage)        { p.packet(c, msg) }
func (*wireFixture) OnClose(*server.Conn)                                            {}

func fixtureKey(c *server.Conn, msg *netmsg.NetworkMessage, skip int) bool {
	msg.Skip(skip)
	if msg.RSADecrypt(netmsg.DefaultRSA()) != nil {
		return false
	}
	c.EnableChecksum()
	c.EnableXTEA([4]uint32{msg.GetU32(), msg.GetU32(), msg.GetU32(), msg.GetU32()})
	return !msg.Overrun()
}

func put(c *server.Conn, write func(*netmsg.OutputMessage)) {
	o := netmsg.GetOutputMessage()
	write(o)
	c.Send(o)
}

func fixtureMap(o *netmsg.OutputMessage, pos position.Position) {
	fixtureMapTarget(o, pos, "Training Monk")
}

func fixtureMapTarget(o *netmsg.OutputMessage, pos position.Position, targetName string) {
	o.PutU8(0x0A)
	o.PutU32(1)
	o.PutU16(0x0032)
	o.PutU8(0)
	fixtureRelocate(o, pos, targetName)
}

// fixtureRelocate moves the view to pos. A floor change is this full map, not a step.
func fixtureRelocate(o *netmsg.OutputMessage, pos position.Position, targetName string) {
	o.PutU8(0x64)
	o.PutPosition(pos)
	const tile = 8*14 + 6
	o.PutU16(0xFF00 | (tile - 1))
	o.PutU16(0x61)
	o.PutU32(0)
	o.PutU32(0x40000001)
	o.PutString(targetName)
	o.PutU8(100)
	o.PutU8(0)
	o.PutU16(0)
	o.PutU16(0)
	o.PutU8(0)
	o.PutU8(0)
	o.PutU16(220)
	o.PutU8(0)
	o.PutU8(0)
	o.PutU8(0)
	o.PutU8(1)
	for left := 18*14*8 - tile; left > 0; {
		n := min(left, 256)
		o.PutU16(0xFF00 | uint16(n-1))
		left -= n
	}
}
