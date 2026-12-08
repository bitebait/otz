// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
)

func TestIdleDialSlotsStayInsideAdmissionWindow(t *testing.T) {
	const interval = 125 * time.Millisecond
	const dials = 20
	origin := time.Unix(1_700_000_000, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newEngine(ctx, cancel, resConfig{
		scenario:     "idle-sessions",
		ips:          1,
		duration:     time.Second,
		workers:      dials,
		maxConns:     dials,
		seed:         1,
		sources:      mustSources(t, 1, 0),
		dialInterval: interval,
	}, nil)
	e.now = func() time.Time { return origin }
	e.paceTimer = func(time.Duration) (<-chan time.Time, func()) {
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch, func() {}
	}
	var mu sync.Mutex
	grants := make([]time.Time, 0, dials)
	e.onDialSlot = func(at time.Time) {
		mu.Lock()
		grants = append(grants, at)
		mu.Unlock()
	}
	var wg sync.WaitGroup
	wg.Add(dials)
	for range dials {
		go func() {
			defer wg.Done()
			if !e.waitDialTurn() {
				t.Error("dial slot cancelled")
			}
		}()
	}
	wg.Wait()
	if len(grants) != dials {
		t.Fatalf("slots = %d, want %d", len(grants), dials)
	}
	slices.SortFunc(grants, func(a, b time.Time) int { return a.Compare(b) })
	for i := 1; i < len(grants); i++ {
		if grants[i].Sub(grants[i-1]) != interval {
			t.Fatalf("slot %d spaced by %s", i, grants[i].Sub(grants[i-1]))
		}
	}
	if got := firstRefusedDial(t, grants); got >= 0 {
		t.Fatalf("spaced dial %d refused", got+1)
	}

	bunched := make([]time.Time, 12)
	for i := range 11 {
		bunched[i] = origin
	}
	bunched[11] = origin.Add(1001 * time.Millisecond)
	if got := firstRefusedDial(t, bunched); got != 11 {
		t.Fatalf("bunched dial %d refused, want the one that closes the window", got+1)
	}
}

func TestIdleSessionsWaitForTheNextDialSlot(t *testing.T) {
	ln := listenTCP(t)
	accepted := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
		close(accepted)
	}()
	release := make(chan time.Time)
	deadline := make(chan time.Time, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newEngine(ctx, cancel, resConfig{
		scenario:     "idle-sessions",
		login:        ln.Addr().String(),
		game:         ln.Addr().String(),
		ips:          1,
		duration:     time.Minute,
		workers:      4,
		maxConns:     4,
		seed:         1,
		timeout:      time.Second,
		sources:      []net.IP{dialIP(t)},
		dialInterval: 125 * time.Millisecond,
	}, []account{{"a1", "pw", "c1"}})
	e.newTimer = func(d time.Duration) (<-chan time.Time, func()) {
		if d != time.Minute {
			t.Errorf("window duration = %s", d)
		}
		return deadline, func() {}
	}
	e.paceTimer = func(time.Duration) (<-chan time.Time, func()) {
		return release, func() {}
	}
	done := make(chan resilienceReport, 1)
	go func() { done <- e.execute(time.Now()) }()
	guard := time.NewTimer(5 * time.Second)
	t.Cleanup(func() { guard.Stop() })
	select {
	case <-accepted:
	case <-guard.C:
		t.Fatal("first dial did not arrive")
	}
	deadline <- time.Unix(0, 0)
	var rep resilienceReport
	select {
	case rep = <-done:
	case <-guard.C:
		t.Fatal("window did not finish")
	}
	// The first slot does not wait. Later slots stay on the gate, so the window ends after one dial.
	if !rep.Complete || rep.Attempts != 1 || rep.ConnectionsOpened != 0 || rep.Errors == nil {
		t.Fatalf("complete=%v attempts=%d opened=%d errors=%v",
			rep.Complete, rep.Attempts, rep.ConnectionsOpened, rep.Errors)
	}
}

func TestCostlyOpsWaitsForTheNextDialSlot(t *testing.T) {
	ln := listenTCP(t)
	accepted := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
		close(accepted)
	}()
	release := make(chan time.Time)
	deadline := make(chan time.Time, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newEngine(ctx, cancel, resConfig{
		scenario:     "costly-ops",
		login:        ln.Addr().String(),
		game:         ln.Addr().String(),
		ips:          1,
		duration:     time.Minute,
		workers:      4,
		maxConns:     4,
		seed:         1,
		timeout:      time.Second,
		sources:      []net.IP{dialIP(t)},
		dialInterval: 125 * time.Millisecond,
	}, []account{{"a1", "pw", "c1"}})
	e.newTimer = func(d time.Duration) (<-chan time.Time, func()) {
		if d != time.Minute {
			t.Errorf("window duration = %s", d)
		}
		return deadline, func() {}
	}
	e.paceTimer = func(time.Duration) (<-chan time.Time, func()) {
		return release, func() {}
	}
	done := make(chan resilienceReport, 1)
	go func() { done <- e.execute(time.Now()) }()
	guard := time.NewTimer(5 * time.Second)
	t.Cleanup(func() { guard.Stop() })
	select {
	case <-accepted:
	case <-guard.C:
		t.Fatal("first dial did not arrive")
	}
	deadline <- time.Unix(0, 0)
	var rep resilienceReport
	select {
	case rep = <-done:
	case <-guard.C:
		t.Fatal("window did not finish")
	}
	// The first slot does not wait. The retry stays on the gate, so the window ends after one dial.
	if !rep.Complete || rep.Attempts != 1 || rep.ConnectionsOpened != 0 || rep.Actions != 0 || rep.Errors == nil {
		t.Fatalf("complete=%v attempts=%d opened=%d actions=%d errors=%v",
			rep.Complete, rep.Attempts, rep.ConnectionsOpened, rep.Actions, rep.Errors)
	}
}

// Replay each stamp through admission. A refused dial never reaches OnConnect.
func firstRefusedDial(t *testing.T, stamps []time.Time) int {
	t.Helper()
	ck := &stampClock{}
	var dec dialDecision
	mgr := server.NewManager(server.Options{
		Now: ck.now,
		Listen: func(netip.AddrPort) (net.Listener, error) {
			return net.Listen("tcp4", "127.0.0.1:0")
		},
	})
	if err := mgr.Add(server.Service{
		ID: 1, Name: "game", SingleSocket: true,
		New: func(*server.Conn) server.Protocol {
			return admitProto{onConnect: func(*server.Conn) { dec.admit() }}
		},
	}, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Stop(); mgr.Wait() })
	addrs := mgr.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("listeners = %d", len(addrs))
	}
	addr := addrs[0].String()
	for i, ts := range stamps {
		if !dialAdmitted(t, &dec, ck, addr, ts) {
			return i
		}
	}
	return -1
}

// dialIP is the generator's first source when this host can bind it.
// A host that assigns only 127.0.0.1 cannot bind 127.0.0.2.
func dialIP(t *testing.T) net.IP {
	t.Helper()
	return boundLoopback(mustSources(t, 1, 0)[0])
}

func dialAdmitted(t *testing.T, dec *dialDecision, ck *stampClock, addr string, at time.Time) bool {
	t.Helper()
	ck.set(at)
	ch := dec.arm()
	dialer := net.Dialer{
		LocalAddr: &net.TCPAddr{IP: dialIP(t)},
		Timeout:   2 * time.Second,
	}
	conn, err := dialer.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		var buf [1]byte
		if _, err := conn.Read(buf[:]); err != nil {
			select {
			case ch <- false:
			default:
			}
		}
	}()
	// Bound a stuck accept. The decision itself is the admission callback or the peer close.
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case ok := <-ch:
		return ok
	case <-timer.C:
		t.Fatal("admission did not decide")
		return false
	}
}

type dialDecision struct {
	mu sync.Mutex
	ch chan bool
}

func (d *dialDecision) arm() chan bool {
	ch := make(chan bool, 2)
	d.mu.Lock()
	d.ch = ch
	d.mu.Unlock()
	return ch
}

func (d *dialDecision) admit() {
	d.mu.Lock()
	ch := d.ch
	d.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- true:
	default:
	}
}

type admitProto struct {
	onConnect func(*server.Conn)
}

func (p admitProto) OnConnect(c *server.Conn) {
	if p.onConnect != nil {
		p.onConnect(c)
	}
}

func (admitProto) OnRecvFirstMessage(*server.Conn, *netmsg.NetworkMessage) {}
func (admitProto) ParsePacket(*server.Conn, *netmsg.NetworkMessage)        {}
func (admitProto) OnClose(*server.Conn)                                    {}

type stampClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *stampClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stampClock) set(at time.Time) {
	c.mu.Lock()
	c.t = at
	c.mu.Unlock()
}
