// SPDX-License-Identifier: GPL-3.0-or-later

package server_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/protologin"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/world"
)

type shieldLoginStore struct{ persisttest.Stub }

func (shieldLoginStore) GetAccountID(string) (uint32, bool) { return 2, true }

func (shieldLoginStore) LoadAccount(uint32, bool) persist.Account {
	return persist.Account{Number: 2, Password: "secret", Characters: []string{"Hero"}}
}

func (shieldLoginStore) IsIPBanished(ip, mask uint32) bool {
	return ip == 0x0A0200C0 && mask == persist.MaskAll
}

func TestShieldLoginWireAndBanIdentity(t *testing.T) {
	rsa := netmsg.DefaultRSA()
	var block [128]byte
	copy(block[17:], "\x03\x00acc\x06\x00secret")
	rsa.EncryptPublic(block[:])
	body := append([]byte{1, 2, 0, 0x5C, 3}, make([]byte, 12)...)
	body = append(body, block[:]...)
	request := binary.LittleEndian.AppendUint16(nil, uint16(4+len(body)))
	request = binary.LittleEndian.AppendUint32(request, netmsg.AdlerChecksum(body))
	request = append(request, body...)

	var want []byte
	const proxy = `proxyProtocol=true; proxyTrustedCIDRs="127.0.0.1/32"`
	for _, tc := range []struct{ name, lua, header string }{
		{"absent", "", ""},
		{"explicit", `maxPacketsPerSecond=0; maxConnectionsPerIP=0; proxyProtocol=false; proxyTrustedCIDRs=""`, ""},
		{"v1", proxy, "PROXY TCP4 192.0.2.10 127.0.0.1 1 7171\r\n"},
		{"v2", proxy, "\r\n\r\n\x00\r\nQUIT\n\x21\x11\x00\x0c\xc0\x00\x02\x0a\x7f\x00\x00\x01\x00\x01\x1c\x03"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.lua")
			if err := os.WriteFile(path, []byte("encryptionType = 'plain'\n"+tc.lua), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			shield := cfg.NetworkShield()
			m := server.NewManager(server.Options{
				MaxPacketsPerSecond: shield.MaxPacketsPerSecond,
				MaxConnectionsPerIP: shield.MaxConnectionsPerIP,
				ProxyTrustedCIDRs:   shield.ProxyTrustedCIDRs,
				Listen: func(netip.AddrPort) (net.Listener, error) {
					return net.Listen("tcp4", "127.0.0.1:0")
				},
			})
			t.Cleanup(func() { m.Stop(); m.Wait() })
			status := world.NewStatusBoard()
			status.SetState(world.GAMESTATE_NORMAL)
			svc := protologin.NewService(protologin.Deps{
				Status: status, Config: config.NewHolder(cfg), RSA: rsa, Store: shieldLoginStore{},
				ServerIPs: []protologin.IPMask{{IP: 0x0100007F}},
			})
			svc.ProxyProtocol = shield.ProxyProtocol
			if err := m.Add(svc, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
				t.Fatal(err)
			}
			c, err := net.DialTimeout("tcp4", m.Addrs()[0].String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			timer := time.AfterFunc(servertest.FailureWait(t), func() { _ = c.SetDeadline(time.Now()) })
			t.Cleanup(func() { timer.Stop() })
			defer timer.Stop()
			if _, err := c.Write(append([]byte(tc.header), request...)); err != nil {
				t.Fatal(err)
			}
			reply, err := io.ReadAll(c)
			if err != nil || len(reply) < 14 {
				t.Fatalf("incomplete login reply: %d bytes, %v", len(reply), err)
			}
			msg := netmsg.NewNetworkMessage()
			msg.SetReceived(copy(msg.BodyBuffer(), reply[2:]))
			msg.Skip(4)
			if err := msg.XTEADecrypt([4]uint32{}); err != nil {
				t.Fatalf("decrypt login reply: %v", err)
			}
			opcode := msg.GetU8()
			if tc.header != "" {
				if opcode != 0x0A || msg.GetString() != "Your IP is banished!" {
					t.Fatalf("expected the forwarded IP ban, got opcode %#x", opcode)
				}
				return
			}
			if opcode != 0x14 {
				t.Fatalf("expected encrypted character list, got opcode %#x", opcode)
			}
			if want == nil {
				want = reply
			} else if !bytes.Equal(reply, want) {
				t.Fatal("explicit shield defaults changed the 8.60 login frame")
			}
		})
	}
}
