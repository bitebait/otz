// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func TestShieldCountsCompleteFramesPerSession(t *testing.T) {
	base := time.Now()
	var elapsed atomic.Int64
	_, addr := start(t, loopbackOpts(func(o *Options) {
		o.MaxPacketsPerSecond = 2
		o.Now = func() time.Time { return base.Add(time.Duration(elapsed.Load())) }
	}), echo("e", nil))
	a, b := dial(t, addr), dial(t, addr)
	hello := frame([]byte{0x42, 'x'}, netmsg.SendFlags{})
	next := frame([]byte{'x'}, netmsg.SendFlags{})
	writeShield(t, a, hello[:1])
	writeShield(t, a, hello[1:])
	checkEcho(t, a, "e1:x")
	writeShield(t, a, next)
	checkEcho(t, a, "eN:x")
	elapsed.Store(int64(500 * time.Millisecond))
	writeShield(t, a, next)
	checkEcho(t, a, "eN:x")
	writeShield(t, a, next)
	expectClosed(t, a)
	writeShield(t, b, hello)
	checkEcho(t, b, "e1:x")
}

func TestShieldBucketPreservesFractions(t *testing.T) {
	now := time.Now()
	b := packetBucket{credit: int64(3 * time.Second), last: now}
	for i := 0; i < 3; i++ {
		if !b.take(3, now) {
			t.Fatal("initial credit exhausted")
		}
	}
	for _, elapsed := range []time.Duration{100 * time.Millisecond, time.Second / 3} {
		if b.take(3, now.Add(elapsed)) {
			t.Fatalf("accepted a packet after %v", elapsed)
		}
	}
	if !b.take(3, now.Add(time.Second/3+time.Nanosecond)) {
		t.Fatal("fractional credit was lost")
	}
	b = packetBucket{credit: (1<<31 - 1) * int64(time.Second), last: now}
	if !b.take(1<<31-1, now.Add(time.Hour)) || b.credit != (1<<31-2)*int64(time.Second) {
		t.Fatal("full bucket overflowed on refill")
	}
}

func TestShieldEffectiveIPSlotsAcrossPorts(t *testing.T) {
	svc := echo("e", nil)
	svc.ProxyProtocol = true
	m, a := start(t, proxyOpts(func(o *Options) {
		o.MaxConnectionsPerIP = 1
		o.MaxConns = 2
	}), svc)
	if err := m.Add(svc, 7172, []netip.Addr{ipv4Loopback}); err != nil {
		t.Fatal(err)
	}
	portB := m.ports[7172].listeners[0].Addr().String()
	hello := frame([]byte{0x42, 'x'}, netmsg.SendFlags{})
	dialIP := func(addr, src string) net.Conn {
		c := dial(t, addr)
		writeShield(t, c, append([]byte("PROXY TCP4 "+src+" 127.0.0.1 123 7171\r\n"), hello...))
		return c
	}
	start := make(chan struct{})
	clients := []net.Conn{dial(t, a), dial(t, portB)}
	var writers sync.WaitGroup
	for _, c := range clients {
		writers.Go(func() {
			<-start
			_, _ = c.Write(append([]byte("PROXY TCP4 192.0.2.1 127.0.0.1 123 7171\r\n"), hello...))
		})
	}
	close(start)
	writers.Wait()
	win := -1
	for i, c := range clients {
		timer := time.AfterFunc(testFailureWait(t), func() { _ = c.SetReadDeadline(time.Now()) })
		t.Cleanup(func() { timer.Stop() })
		var h [2]byte
		_, err := io.ReadFull(c, h[:])
		timer.Stop()
		if err == nil {
			if win >= 0 {
				t.Fatal("both clients acquired the last slot")
			}
			win = i
		} else if isNetworkTimeout(err) {
			t.Fatal(err)
		}
	}
	if win < 0 {
		t.Fatal("neither client acquired the last slot")
	}
	// The loser is closed before its preamble slot leaves the map.
	waitProxyReaders(t, m, 0)
	other := dialIP(portB, "192.0.2.2")
	checkEcho(t, other, "e1:x")
	expectClosed(t, dialIP(portB, "192.0.2.3"))
	_ = clients[win].Close()
	waitConns(t, m, 1)
	checkEcho(t, dialIP(portB, "192.0.2.1"), "e1:x")
}

func TestShieldProxyVersionsPreserveIdentityAndFrame(t *testing.T) {
	seen := make(chan *Conn, 2)
	svc := Service{ID: 0x42, ProxyProtocol: true, Name: "client", New: func(c *Conn) Protocol {
		seen <- c
		return &proto{onFirst: func(c *Conn, msg *netmsg.NetworkMessage) { reply(c, msg.GetRaw()) }}
	}}
	admin := echo("a", nil)
	admin.ID, admin.LoopbackOnly = 0xFD, true
	m, addr := start(t, proxyOpts(nil), svc, admin)
	hello := frame([]byte{0x42, 'x'}, netmsg.SendFlags{})
	preambles := [][]byte{
		[]byte("PROXY TCP4 192.0.2.7 127.0.0.1 123 7171\r\n"),
		v2Header([4]byte{192, 0, 2, 8}, []byte{4, 0, 2, 1, 2}),
	}
	for i, preamble := range preambles {
		c := dial(t, addr)
		writeShield(t, c, append(preamble, hello...))
		checkEcho(t, c, "x")
		got := <-seen
		want := uint32(7+i)<<24 | 0x000200C0
		if got.IP() != want || got.Addr() != netip.AddrFrom4([4]byte{192, 0, 2, byte(7 + i)}) ||
			got.PeerAddr() != tcpAddr(c.LocalAddr()) {
			t.Fatalf("identity: ip=%#08x addr=%s peer=%s", got.IP(), got.Addr(), got.PeerAddr())
		}
	}
	for i := 0; i < 4; i++ {
		m.AddAttempt(0x070200C0, 1, false)
	}
	if !m.IsDisabled(0x070200C0, 2) || m.IsDisabled(0x080200C0, 2) {
		t.Fatal("first origin's login history did not stay isolated")
	}
	c := dial(t, addr)
	writeShield(t, c, append([]byte("PROXY TCP4 127.0.0.1 127.0.0.1 1 7171\r\n"),
		frame([]byte{0xFD, 'x'}, netmsg.SendFlags{})...))
	expectClosed(t, c)
	if err := m.AddLoopback(admin, 7172); err != nil {
		t.Fatal(err)
	}
	direct := dial(t, m.ports[7172].listeners[0].Addr().String())
	writeShield(t, direct, frame([]byte{0xFD, 'x'}, netmsg.SendFlags{}))
	checkEcho(t, direct, "a1:x")
}

func TestShieldProxyRejectsUntrustedAndMalformed(t *testing.T) {
	svc := echo("e", nil)
	svc.ProxyProtocol = true
	_, other := start(t, proxyOpts(func(o *Options) {
		o.ProxyTrustedCIDRs = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	}), svc)
	expectClosed(t, dial(t, other))
	_, addr := start(t, proxyOpts(nil), svc)
	oversize := v2Header([4]byte{192, 0, 2, 7}, nil)
	binary.BigEndian.PutUint16(oversize[14:16], 513)
	local := v2Header([4]byte{127, 0, 0, 1}, nil)
	local[12] = 0x20
	for _, data := range [][]byte{
		[]byte("PROXY UNKNOWN\r\n"), []byte("PROXY TCP4 192.0.2.7 127.0.0.1 65536 7171\r\n"),
		[]byte("PROXY TCP4 0.0.0.0 127.0.0.1 1 7171\r\n"),
		[]byte("PROXY TCP4 192.0.2.7 127.0.0.1 1 7171\n"),
		[]byte("PROXY " + strings.Repeat("x", 101)),
		local, oversize, v2Header([4]byte{192, 0, 2, 7}, []byte{4, 0, 2, 1}),
		frame([]byte{0x42, 'a', 'b', 'c'}, netmsg.SendFlags{}),
	} {
		c := dial(t, addr)
		writeShield(t, c, data)
		expectClosed(t, c)
	}
	c := dial(t, addr).(*net.TCPConn)
	writeShield(t, c, []byte("PROXY TCP4 "))
	_ = c.CloseWrite()
	expectClosed(t, c)
	srv, cli := net.Pipe()
	defer srv.Close()
	defer cli.Close()
	_, err := readProxy(srv, time.Now().Add(-time.Second))
	if !isNetworkTimeout(err) {
		t.Fatalf("stalled preamble returned %v", err)
	}
}

func TestShieldProxyBoundsPendingAndStops(t *testing.T) {
	watch := newAdmissionWatch()
	svc := echo("e", nil)
	svc.ProxyProtocol = true
	m, addr := start(t, proxyOpts(func(o *Options) {
		o.Listen = listenNotingAdmission(o.Listen, watch)
	}), svc)
	watch.bind(m)
	var sockets []net.Conn
	for i := 0; i < proxyPending; i++ {
		sockets = append(sockets, dial(t, addr))
	}
	pending := func() int {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.preambles)
	}
	watch.wait(t, "64 pending preambles", func() bool { return pending() == 64 })
	expectClosed(t, dial(t, addr))
	_ = sockets[0].Close()
	waitProxyReaders(t, m, proxyPending-1)
	if pending() != proxyPending-1 {
		t.Fatalf("released pending slot = %d", pending())
	}
	sockets[0] = dial(t, addr)
	watch.wait(t, "reused pending slot", func() bool { return pending() == 64 })
	m.Stop()
	m.Wait()
	if pending() != 0 {
		t.Fatalf("pending after stop = %d", pending())
	}
	for _, c := range sockets {
		expectClosed(t, c)
	}
}

func proxyOpts(set func(*Options)) Options {
	return loopbackOpts(func(o *Options) {
		o.ProxyTrustedCIDRs = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
		if set != nil {
			set(o)
		}
	})
}

func v2Header(src [4]byte, tlv []byte) []byte {
	h := append([]byte(proxyV2Sig), 0x21, 0x11, 0, byte(12+len(tlv)))
	h = append(h, src[:]...)
	h = append(h, 127, 0, 0, 1, 0, 123, 0x1C, 0x03)
	return append(h, tlv...)
}

func writeShield(t *testing.T, c net.Conn, data []byte) {
	t.Helper()
	if _, err := c.Write(data); err != nil {
		t.Fatal(err)
	}
}

func checkEcho(t *testing.T, c net.Conn, want string) {
	t.Helper()
	if got := string(readFrame(t, c, netmsg.SendFlags{})); got != want {
		t.Fatalf("frame = %q, want %q", got, want)
	}
}

func isNetworkTimeout(err error) bool {
	var nerr net.Error
	return errors.As(err, &nerr) && nerr.Timeout()
}
