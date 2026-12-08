// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

type ipBanFixture struct {
	*fakeStore
}

func (s ipBanFixture) IsIPBanished(ip, _ uint32) bool { return ip == 0x0C0200C0 }

func shieldProxyV2(last byte) string {
	return "\r\n\r\n\x00\r\nQUIT\n\x21\x11\x00\x0c\xc0\x00\x02" + string([]byte{last}) +
		"\x7f\x00\x00\x01\x00\x01\x1c\x04"
}

func TestShieldGameProxyOnlinePlayerIP(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		ip           uint32
	}{
		{"v1", "PROXY TCP4 192.0.2.10 127.0.0.1 1 7172\r\n", 0x0A0200C0},
		{"v2", shieldProxyV2(11), 0x0B0200C0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := position.New(100, 200, 7)
			h := loginHeroWith(t, envOpts{proxyHeader: tc.header}, nil, pos, pos.X, pos.X, pos.Y, pos.Y)
			var ip uint32
			h.onQueue(func() {
				if players := h.game.OnlinePlayers(); len(players) == 1 {
					ip = players[0].IP()
				}
			})
			if ip != tc.ip {
				t.Fatalf("online player IP = %#x, want %#x", ip, tc.ip)
			}
		})
	}
}

func TestShieldGameProxyIdentity(t *testing.T) {
	pos := position.New(100, 200, 7)
	h := loginHeroWith(t, envOpts{lua: "enableCast = true\n"}, nil, pos, 100, 100, 200, 200)
	h.e.srv.d.Store = ipBanFixture{h.e.store}
	h.onQueue(func() {
		h.game.ConfigHolder = h.e.srv.d.Config
		h.game.PlayerByID(h.pid).SetCasting(true)
		h.e.cmds.onAuthenticateCast = h.game.AuthenticateCastFrom
		h.e.cmds.onLogin = h.game.Login
	})
	m := server.NewManager(server.Options{
		ProxyTrustedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		Listen:            func(netip.AddrPort) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") },
	})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	svc := h.e.srv.Service()
	svc.ProxyProtocol = true
	if err := m.Add(svc, 7172, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	connect := func(header string) *tclient {
		t.Helper()
		nc, err := net.DialTimeout("tcp", m.Addrs()[0].String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = nc.Close() })
		_ = nc.SetWriteDeadline(time.Now().Add(time.Second))
		if _, err := nc.Write([]byte(header)); err != nil {
			t.Fatal(err)
		}
		c := &tclient{t: t, nc: nc, flag: netmsg.SendFlags{Checksum: true}}
		if challenge := c.readPayload(); len(challenge) != 6 || challenge[0] != 0x1F {
			t.Fatal("missing 8.60 challenge after the preamble")
		}
		c.sendFirst(2, 860, false, "", "Hero", "")
		return c
	}
	request := func(ip uint32) {
		t.Helper()
		select {
		case req := <-h.e.cmds.reqs:
			if req.IP != ip || req.Mode != world.LoginViewer {
				t.Fatalf("cast request = %+v", req)
			}
		case <-testWaitDeadline(t):
			t.Fatal("cast request did not reach World")
		}
	}
	first := connect("PROXY TCP4 192.0.2.10 127.0.0.1 1 7172\r\n")
	request(0x0A0200C0)
	if p := first.readPayload(); p[0] != 0x0A {
		t.Fatal("PROXY v1 viewer did not enter")
	}
	identified := false
	h.onQueue(func() {
		owner := h.game.PlayerByID(h.pid)
		viewers := owner.CastViewers()
		identified = len(viewers) == 1 && viewers[0].IP == 0x0A0200C0 &&
			owner.SetCastAccess(viewers[0].Name, false, true) &&
			owner.CastAccess(false)[0].IP == 0x0A0200C0 &&
			owner.SetCastAccess(viewers[0].Name, true, true)
	})
	if !identified {
		t.Fatal("cast viewer, mute and ban did not use the effective IP")
	}
	checkRefusal := func(c *tclient, want string) {
		t.Helper()
		b := c.readPayload()
		if len(b) < 3 || b[0] != 0x14 || string(b[3:]) != want {
			t.Fatalf("refusal = %q, expected %q", b, want)
		}
	}
	banned := connect(shieldProxyV2(10))
	request(0x0A0200C0)
	checkRefusal(banned, "You are banned from this cast.")
	other := connect(shieldProxyV2(11))
	request(0x0B0200C0)
	if p := other.readPayload(); p[0] != 0x0A {
		t.Fatal("second effective IP could not enter the cast")
	}
	checkRefusal(connect(shieldProxyV2(12)), "Your IP is banished!")
}
