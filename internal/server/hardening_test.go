// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func TestShieldGlobalConnectionsAcrossPorts(t *testing.T) {
	watch := newAdmissionWatch()
	m, direct := start(t, proxyOpts(func(o *Options) {
		o.MaxConns = 1
		o.Listen = listenNotingAdmission(o.Listen, watch)
	}), echo("d", nil))
	watch.bind(m)
	svc := echo("p", nil)
	svc.ProxyProtocol = true
	if err := m.Add(svc, 7172, []netip.Addr{ipv4Loopback}); err != nil {
		t.Fatal(err)
	}
	proxied := m.ports[7172].listeners[0].Addr().String()
	pending := func() int {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.preambles)
	}
	rejected := func(addr string) {
		t.Helper()
		c := dial(t, addr)
		var b [1]byte
		n, err := readUntilContext(t, c, b[:])
		if n != 0 || err == nil || isNetworkTimeout(err) {
			t.Fatalf("connection on %s was not rejected on accept: %d bytes, %v", addr, n, err)
		}
	}

	stalled := dial(t, proxied)
	watch.wait(t, "pending PROXY slot", func() bool { return pending() == 1 })
	rejected(direct)
	rejected(proxied)
	writeShield(t, stalled, []byte("invalid preamble"))
	expectClosed(t, stalled)
	waitProxyReaders(t, m, 0)
	if pending() != 0 {
		t.Fatalf("released preamble slot = %d", pending())
	}

	hello := frame([]byte{0x42, 'x'}, netmsg.SendFlags{})
	forwarded := dial(t, proxied)
	writeShield(t, forwarded, append([]byte("PROXY TCP4 192.0.2.7 127.0.0.1 123 7172\r\n"), hello...))
	checkEcho(t, forwarded, "p1:x")
	rejected(direct)
	_ = forwarded.Close()
	waitConns(t, m, 0)

	c := dial(t, direct)
	writeShield(t, c, hello)
	checkEcho(t, c, "d1:x")
	rejected(proxied)
}

func TestShieldReservesLastDirectSlotAcrossPorts(t *testing.T) {
	pause := make(chan struct{}, 1)
	checkingIP, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	watch := newAdmissionWatch()
	m, first := start(t, loopbackOpts(func(o *Options) {
		o.MaxConns = 2
		o.Listen = listenNotingAdmission(o.Listen, watch)
		o.Now = func() time.Time {
			select {
			case <-pause:
				close(checkingIP)
				<-resume
			default:
			}
			return time.Now()
		}
	}), echo("a", nil))
	watch.bind(m)
	defer release()
	if err := m.AddLoopback(echo("b", nil), 7172); err != nil {
		t.Fatal(err)
	}
	second := m.ports[7172].listeners[0].Addr().String()
	dial(t, first)
	watch.wait(t, "one established connection", func() bool { return m.Conns() == 1 })

	pause <- struct{}{}
	winner := dial(t, first)
	awaitTCPEvent(t, checkingIP)
	expectClosed(t, dial(t, second))
	if got := m.Conns(); got != 1 {
		t.Fatalf("registered connections while checking IP = %d, want 1", got)
	}

	release()
	hello := frame([]byte{0x42, 'x'}, netmsg.SendFlags{})
	writeShield(t, winner, hello)
	checkEcho(t, winner, "a1:x")
	expectClosed(t, dial(t, second))
	_ = winner.Close()
	waitConns(t, m, 1)
	next := dial(t, second)
	writeShield(t, next, hello)
	checkEcho(t, next, "b1:x")
}

func TestFirstPacketTimeout(t *testing.T) {
	opts := Options{FirstPacketTimeout: 750 * time.Millisecond, ReadTimeout: 3 * time.Second}
	t.Run("partial frame", func(t *testing.T) {
		probe := &readDeadlineProbe{timedOut: make(chan int32, 1), deadlines: make(chan time.Time, 4)}
		before := time.Now()
		m, c, client, closed := openObservedTCPConnection(t, opts, observedTCPSocket{readProbe: probe}, &proto{
			onFirst: func(*Conn, *netmsg.NetworkMessage) { t.Error("partial first frame reached the protocol") },
		})
		header := awaitTCPEvent(t, probe.deadlines)
		if header.Before(before.Add(opts.FirstPacketTimeout)) || header.After(time.Now().Add(opts.FirstPacketTimeout)) {
			t.Fatalf("header deadline %v does not match the configured first packet timeout", header)
		}
		writeTCPBytes(t, client, []byte{8, 0, 0x42, 'x'})
		if body := awaitTCPEvent(t, probe.deadlines); !body.Equal(header) {
			t.Fatalf("first body deadline %v differs from header deadline %v", body, header)
		}
		if phase := awaitTCPEvent(t, probe.timedOut); phase != 2 {
			t.Fatalf("read timed out in phase %d, want body", phase)
		}
		requireTCPEOF(t, client)
		requireConnectionClosedOnce(t, m, c, closed)
	})
	t.Run("subsequent frame", func(t *testing.T) {
		probe := &readDeadlineProbe{deadlines: make(chan time.Time, 4)}
		_, _, client, _ := openObservedTCPConnection(t, opts, observedTCPSocket{readProbe: probe}, &proto{})
		first := awaitTCPEvent(t, probe.deadlines)
		writeTCPBytes(t, client, frame([]byte{0x42, 'x'}, netmsg.SendFlags{}))
		awaitTCPEvent(t, probe.deadlines) // First body.
		if next := awaitTCPEvent(t, probe.deadlines); next.Sub(first) < opts.ReadTimeout-opts.FirstPacketTimeout {
			t.Fatalf("next header still uses first packet deadline: first %v, next %v", first, next)
		}
	})
}

func TestShieldFirstPacketTimeoutIncludesProxy(t *testing.T) {
	probe := &readDeadlineProbe{deadlines: make(chan time.Time, 4)}
	opts := proxyOpts(func(o *Options) {
		o.FirstPacketTimeout = 750 * time.Millisecond
		o.ReadTimeout = 3 * time.Second
		listen := o.Listen
		o.Listen = func(addr netip.AddrPort) (net.Listener, error) {
			ln, err := listen(addr)
			if err != nil {
				return nil, err
			}
			return observedTCPListener{Listener: ln, socket: observedTCPSocket{readProbe: probe}}, nil
		}
	})
	svc := echo("p", nil)
	svc.ProxyProtocol = true
	_, addr := start(t, opts, svc)
	c := dial(t, addr)
	preamble := awaitTCPEvent(t, probe.deadlines)
	writeShield(t, c, []byte("PROXY TCP4 192.0.2.7 127.0.0.1 123 7171\r\n\x08\x00\x42"))
	for _, phase := range []string{"header", "body"} {
		if deadline := awaitTCPEvent(t, probe.deadlines); !deadline.Equal(preamble) {
			t.Fatalf("%s deadline %v differs from PROXY deadline %v", phase, deadline, preamble)
		}
	}
	requireTCPEOF(t, c)
}
