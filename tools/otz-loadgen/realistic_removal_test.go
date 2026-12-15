// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
)

type failWriteConn struct {
	net.Conn
	session  *removalSession
	fail     atomic.Bool
	writes   atomic.Int32
	mu       sync.Mutex
	reads    *[]time.Duration
	writeErr error
	onFail   func()
}

func (c *failWriteConn) SetReadDeadline(at time.Time) error {
	wait := time.Until(at)
	c.mu.Lock()
	if c.reads != nil {
		*c.reads = append(*c.reads, wait)
	}
	c.mu.Unlock()
	return c.Conn.SetReadDeadline(at)
}

func (c *failWriteConn) Write(p []byte) (int, error) {
	if c.fail.Load() {
		c.writes.Add(1)
		if c.onFail != nil {
			c.onFail()
		}
		err := c.writeErr
		if err == nil {
			err = syscall.EPIPE
		}
		return 0, &net.OpError{Op: "write", Net: "tcp", Err: err}
	}
	s := c.session
	var waiter chan observedWrite
	if s != nil {
		s.mu.Lock()
		if s.armed != nil {
			waiter = make(chan observedWrite, 1)
			s.waiter = waiter
		}
		s.mu.Unlock()
	}
	n, err := c.Conn.Write(p)
	if err != nil || n == 0 || waiter == nil {
		if s != nil && waiter != nil {
			s.mu.Lock()
			if s.waiter == waiter {
				s.waiter = nil
			}
			s.mu.Unlock()
		}
		return n, err
	}
	select {
	case got := <-waiter:
		if got.tap == nil {
			return n, nil
		}
		select {
		case <-got.tap:
			return n, nil
		case <-time.After(2 * time.Second):
			s.t.Fatal("frame was not written")
			return n, err
		}
	case <-time.After(2 * time.Second):
		s.t.Fatal("opcode was not observed")
		return n, err
	}
}

func (c *failWriteConn) SyscallConn() (syscall.RawConn, error) { return forwardSyscall(c.Conn) }

func (c *failWriteConn) Underlying() net.Conn { return c.Conn }

func forwardSyscall(c net.Conn) (syscall.RawConn, error) {
	sc, ok := c.(syscall.Conn)
	if !ok || c == nil {
		return nil, syscall.EINVAL
	}
	return sc.SyscallConn()
}

// expireShortRead expires an idle poll after the probe is armed.
// Bytes already queued on the in-memory peer keep the caller's deadline,
// so a late schedule cannot turn the drain read into an idle timeout.
type expireShortRead struct {
	net.Conn
	sets    atomic.Int32
	atWrite atomic.Int32
	armed   atomic.Bool
	snap    atomic.Bool
}

func (c *expireShortRead) SetReadDeadline(t time.Time) error {
	c.sets.Add(1)
	if c.armed.Load() && !t.IsZero() {
		if n, ok := peerBacklog(c.Conn); ok && n == 0 {
			t = time.Unix(0, 1)
		}
	}
	return c.Conn.SetReadDeadline(t)
}

func (c *expireShortRead) SyscallConn() (syscall.RawConn, error) { return forwardSyscall(c.Conn) }

func (c *expireShortRead) Underlying() net.Conn { return c.Conn }

func peerBacklog(c net.Conn) (int, bool) {
	type queuer interface{ Queued() int }
	type layer interface{ Underlying() net.Conn }
	for range 8 {
		if c == nil {
			return 0, false
		}
		if q, ok := c.(queuer); ok {
			return q.Queued(), true
		}
		next, ok := c.(layer)
		if !ok {
			return 0, false
		}
		c = next.Underlying()
	}
	return 0, false
}

func (c *expireShortRead) Write(p []byte) (int, error) {
	if c.armed.Load() && c.snap.CompareAndSwap(false, true) {
		c.atWrite.Store(c.sets.Load())
	}
	return c.Conn.Write(p)
}

type tapConn struct {
	net.Conn
	mu    sync.Mutex
	armed bool
	done  chan struct{}
}

func (c *tapConn) arm() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.done = make(chan struct{})
	c.armed = true
	return c.done
}

func (c *tapConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.mu.Lock()
	if c.armed && err == nil && n > 0 {
		c.armed = false
		close(c.done)
	}
	c.mu.Unlock()
	return n, err
}

type tapListener struct {
	net.Listener
	conn atomic.Pointer[tapConn]
}

func (l *tapListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wrapped := &tapConn{Conn: c}
	l.conn.Store(wrapped)
	return wrapped, nil
}

type observedWrite struct {
	tap <-chan struct{}
}

type armedReply struct {
	want   byte
	encode func(*netmsg.OutputMessage)
}

type removalSession struct {
	t           *testing.T
	p           *realPlayer
	logouts     atomic.Int32
	replies     atomic.Int32
	logout      chan struct{}
	game        atomic.Pointer[server.Conn]
	client      atomic.Pointer[failWriteConn]
	pipe        net.Conn
	server      *tapListener
	mu          sync.Mutex
	armed       *armedReply
	waiter      chan observedWrite
	expireShort bool
	probe       *expireShortRead
}

func (s *removalSession) push(t *testing.T, write func(*netmsg.OutputMessage)) {
	t.Helper()
	c := s.game.Load()
	tap := s.server.conn.Load()
	if c == nil || tap == nil {
		t.Fatal("game connection is not up")
	}
	done := tap.arm()
	o := netmsg.GetOutputMessage()
	write(o)
	if !c.Send(o) {
		t.Fatal("frame was not queued")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("frame was not written")
	}
}

// armReply registers one frame for the next matching opcode.
// packet consumes it once. The client write waits for that frame, and a
// different opcode returns without a response or a second frame.
func (s *removalSession) armReply(t *testing.T, want byte, encode func(*netmsg.OutputMessage)) {
	t.Helper()
	if s.game.Load() == nil || s.server.conn.Load() == nil || encode == nil {
		t.Fatal("game connection is not up")
	}
	s.mu.Lock()
	s.armed = &armedReply{want: want, encode: encode}
	s.mu.Unlock()
	stopIdle(t, s)
}

func (s *removalSession) deliver(c *server.Conn, op byte) {
	s.mu.Lock()
	var encode func(*netmsg.OutputMessage)
	if s.armed != nil && s.armed.want == op {
		encode = s.armed.encode
		s.armed = nil
	}
	waiter := s.waiter
	s.waiter = nil
	s.mu.Unlock()
	var tap <-chan struct{}
	if encode != nil {
		if conn := s.server.conn.Load(); conn != nil {
			tap = conn.arm()
		}
		put(c, encode)
		s.replies.Add(1)
	}
	if waiter != nil {
		waiter <- observedWrite{tap: tap}
	}
}

func (s *removalSession) queueBeforeRemoval(t *testing.T, n int) {
	t.Helper()
	for range n {
		s.push(t, func(o *netmsg.OutputMessage) {
			o.PutU8(0xB4)
			o.PutU8(byte(enums.MSG_STATUS_CONSOLE_BLUE))
			o.PutString("queued")
		})
	}
	s.push(t, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
}

func (s *removalSession) grant(n int) {
	for range n {
		s.p.r.pacer.grants <- struct{}{}
	}
}

func startRemovalSession(t *testing.T) *removalSession {
	t.Helper()
	return startRemovalSessionOpt(t, false)
}

func startRemovalSessionOpt(t *testing.T, expireShort bool) *removalSession {
	t.Helper()
	netw := servertest.New()
	listen := func() net.Listener {
		t.Helper()
		ln, err := netw.Listen(netip.MustParseAddr("127.0.0.1"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		return ln
	}
	loginLn := listen()
	gameBase := listen()
	gameLn := &tapListener{Listener: gameBase}
	s := &removalSession{t: t, server: gameLn, logout: make(chan struct{}, 1), expireShort: expireShort}
	lp := loginLn.Addr().(*net.TCPAddr).Port
	gp := gameLn.Addr().(*net.TCPAddr).Port
	gameAddr := gameLn.Addr().String()
	a := account{name: "removal-account", password: "removal-password", character: "Removal Hunter"}
	m := server.NewManager(server.Options{Listen: func(addr netip.AddrPort) (net.Listener, error) {
		if int(addr.Port()) == lp {
			return loginLn, nil
		}
		return gameLn, nil
	}})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	err := m.Add(server.Service{ID: 0x01, Checksum: true, New: func(*server.Conn) server.Protocol {
		return &wireFixture{first: func(c *server.Conn, msg *netmsg.NetworkMessage) {
			if !fixtureKey(c, msg, 16) || msg.GetString() != a.name || msg.GetString() != a.password {
				c.Abort()
				return
			}
			put(c, func(o *netmsg.OutputMessage) {
				o.PutU8(0x14)
				o.PutString("1\nfixture")
				o.PutU8(0x64)
				o.PutU8(1)
				o.PutString(a.character)
				o.PutString("fixture")
				o.PutU32(0x0100007F)
				o.PutU16(uint16(gp))
				o.PutU16(0)
			})
			c.Close()
		}}
	}}, uint16(lp), []netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	err = m.Add(server.Service{ID: 0x0A, Checksum: true, SingleSocket: true, New: func(*server.Conn) server.Protocol {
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
				s.game.Store(c)
				put(c, func(o *netmsg.OutputMessage) { fixtureMap(o, position.New(100, 100, 7)) })
			},
			packet: func(c *server.Conn, msg *netmsg.NetworkMessage) {
				op := msg.GetU8()
				if op == 0x14 {
					s.logouts.Add(1)
					select {
					case s.logout <- struct{}{}:
					default:
					}
				}
				s.deliver(c, op)
			},
		}
	}}, uint16(gp), []netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	p := realisticFixturePlayer(t, loginLn.Addr().String(), a, realisticCatalog(t))
	p.profile = hunter
	// A coarse clock can report zero for work that finishes inside one tick.
	p.r.start = time.Now().Add(-time.Second)
	p.r.pacer.ctx = testclient.WithConnDial(t.Context(), func(addr string, src net.IP) (net.Conn, error) {
		c, err := netw.Dial(addr, src)
		if err != nil || addr != gameAddr {
			return c, err
		}
		s.pipe = c
		w := &failWriteConn{Conn: c, session: s}
		s.client.Store(w)
		if s.expireShort {
			probe := &expireShortRead{Conn: w}
			s.probe = probe
			return probe, nil
		}
		return w, nil
	})
	p.r.pacer.grants = make(chan struct{}, 8)
	s.p = p
	s.grant(2)
	p.login()
	if p.game == nil {
		t.Fatalf("login failed: %v", p.r.result.Failures)
	}
	t.Cleanup(func() {
		if p.game != nil {
			_ = p.game.Close()
		}
	})
	return s
}

func removalTest(t *testing.T, fn func(t *testing.T, s *removalSession)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		fn(t, startRemovalSession(t))
	})
}

func TestLogoutRetryResetWithPendingEOFConfirms(t *testing.T) {
	cases := []struct {
		name           string
		err            error
		closePeer      bool
		wantConfirmed  bool
		wantDisconnect bool
	}{
		{name: "pipe and eof", err: syscall.EPIPE, closePeer: true, wantConfirmed: true},
		{name: "reset and eof", err: syscall.ECONNRESET, closePeer: true, wantConfirmed: true},
		{name: "pipe without eof", err: syscall.EPIPE, wantDisconnect: true},
		{name: "other error with eof", err: syscall.ECONNABORTED, closePeer: true, wantDisconnect: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			removalTest(t, func(t *testing.T, s *removalSession) {
				p := s.p
				p.logoutPending = true
				p.hunterLogoutAt = time.Now().Add(-time.Second)
				s.push(t, func(o *netmsg.OutputMessage) {
					o.PutU8(0x83)
					o.PutPosition(position.New(100, 100, 7))
					o.PutU8(1)
				})
				client := s.client.Load()
				if client == nil {
					t.Fatal("client socket is not up")
				}
				client.writeErr = tc.err
				if tc.closePeer {
					client.onFail = func() {
						if game := s.game.Load(); game != nil {
							game.Close()
						}
					}
				}
				client.fail.Store(true)
				if !p.hunterLogout() {
					t.Fatal("logout retry returned")
				}
				confirmed := p.r.result.Actions["logout"].Confirmed == 1
				disconnect := p.r.result.Failures["unexpected_disconnect"] != 0
				if confirmed != tc.wantConfirmed || disconnect != tc.wantDisconnect || (tc.wantConfirmed && p.logoutPending) || p.game == nil || p.game.V.Removed {
					t.Fatalf("confirmed=%v disconnect=%v pending=%v removed=%v actions=%v failures=%v",
						confirmed, disconnect, p.logoutPending, p.game != nil && p.game.V.Removed, p.r.result.Actions, p.r.result.Failures)
				}
			})
		})
	}
}

func armLogoutReset(t *testing.T, s *removalSession, err error, onFail func()) {
	t.Helper()
	client := s.client.Load()
	if client == nil {
		t.Fatal("client socket is not up")
	}
	client.writeErr = err
	client.onFail = onFail
	client.fail.Store(true)
}

func TestLogoutResetDuringRemovalIsDeath(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.logoutPending = true
		p.hunterLogoutAt = time.Now().Add(-time.Second)
		armLogoutReset(t, s, syscall.EPIPE, func() {
			s.push(t, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
		})
		if !p.hunterLogout() {
			t.Fatal("logout retry returned")
		}
		logout := p.r.result.Actions["logout"]
		if logout.Sent != 1 || logout.Confirmed != 0 || !p.dead || p.logoutPending ||
			p.r.result.Actions["death"].Confirmed != 1 || p.r.result.Failures["unexpected_disconnect"] != 0 ||
			p.game == nil || !p.game.V.Removed {
			t.Fatalf("logout=%+v death=%+v pending=%v dead=%v removed=%v failures=%v",
				logout, p.r.result.Actions["death"], p.logoutPending, p.dead,
				p.game != nil && p.game.V.Removed, p.r.result.Failures)
		}
	})
}

func TestNextSessionResetWithEOFIsUnexpectedDisconnect(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.logoutPending = true
		p.hunterLogoutAt = time.Now().Add(-time.Second)
		armLogoutReset(t, s, syscall.EPIPE, nil)
		p.disconnect("logout")
		if p.logoutPending || p.game != nil || p.r.result.Actions["logout"].Confirmed != 0 ||
			p.r.result.Failures["unexpected_disconnect"] != 1 {
			t.Fatalf("pending=%v game=%v actions=%v failures=%v",
				p.logoutPending, p.game != nil, p.r.result.Actions["logout"], p.r.result.Failures)
		}
		s.grant(2)
		p.login()
		if p.game == nil || p.logoutPending || !p.hunterLogoutAt.IsZero() {
			t.Fatalf("relogin pending=%v logoutAt=%v game=%v failures=%v",
				p.logoutPending, p.hunterLogoutAt, p.game != nil, p.r.result.Failures)
		}
		armLogoutReset(t, s, syscall.EPIPE, func() {
			if game := s.game.Load(); game != nil {
				game.Close()
			}
		})
		if !p.hunterLogout() {
			t.Fatal("first logout returned")
		}
		if p.logoutPending || p.r.result.Actions["logout"].Confirmed != 0 ||
			p.r.result.Failures["unexpected_disconnect"] != 2 {
			t.Fatalf("pending=%v actions=%+v failures=%v",
				p.logoutPending, p.r.result.Actions["logout"], p.r.result.Failures)
		}
	})
}

func TestLogoutRetryReadsRemovalBeforeWrite(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 300, Count: 2}}}
		p.checkHunter("idle", "", nil)
		if err := p.game.Logout(); err != nil {
			t.Fatal(err)
		}
		p.hunterLogoutAt = time.Now().Add(-time.Second)
		select {
		case <-s.logout:
		case <-time.After(2 * time.Second):
			t.Fatal("first logout was not received")
		}
		if s.logouts.Load() != 1 {
			t.Fatalf("logouts=%d", s.logouts.Load())
		}
		s.push(t, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
		p.disconnect("logout")
		if s.logouts.Load() != 1 || p.game != nil || !p.dead || p.r.result.Actions["death"].Confirmed != 1 || p.r.result.Losses != 0 {
			t.Fatalf("retry wrote or skipped death: logouts=%d dead=%v losses=%d actions=%v failures=%v",
				s.logouts.Load(), p.dead, p.r.result.Losses, p.r.result.Actions["death"], p.r.result.Failures)
		}
		s.grant(2)
		p.login()
		if p.game == nil || p.dead || p.r.result.Actions["return"].Confirmed != 1 {
			t.Fatalf("relogin: game=%v dead=%v return=%v failures=%v",
				p.game != nil, p.dead, p.r.result.Actions["return"], p.r.result.Failures)
		}
		p.hunterBaseline()
		p.checkHunter("idle", "unexpected carried stock change", nil)
		report := p.r.finishReport(context.Background(), false)
		l := report.Conservation
		if report.Losses != 0 || report.Failures["unexpected_disconnect"] != 0 || l.HunterMismatch != 0 ||
			len(l.Mismatches) != 0 || l.MismatchesOmitted != 0 || l.DeathGold != 2 ||
			report.Actions["death"].Confirmed != 1 || report.Actions["return"].Confirmed != 1 {
			t.Fatalf("relogin ledger: losses=%d mismatches=%d gold=%d actions=%v failures=%v",
				report.Losses, len(l.Mismatches), l.DeathGold, report.Actions, report.Failures)
		}
	})
}

func TestHunterLossBeforeRemovalIsADeath(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 300, Count: 1}}}
		p.checkHunter("idle", "", nil)
		p.game.V.Containers[bagWindow].Items = nil
		s.push(t, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
		p.checkHunter("idle", "unexpected carried stock change", nil)
		if p.r.result.Conservation.HunterMismatch != 0 || !p.dead || p.deathStock[300] != 1 {
			t.Fatalf("mismatch=%d dead=%v death=%v failures=%v",
				p.r.result.Conservation.HunterMismatch, p.dead, p.deathStock, p.r.result.Failures)
		}
	})
}

func TestCancelledGMCommandIsNotAnUnconfirmedRaid(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &realPlayer{
		r: &realisticRun{
			pacer: &round{ctx: ctx},
			result: realisticReport{report: report{
				Actions:  map[string]actionCount{},
				Failures: map[string]int{},
			}},
		},
		game: &testclient.Game{V: &testclient.View{}},
	}
	ok := p.confirmGMCommand("raid", "Raid started.", func() error {
		cancel()
		return nil
	})
	if ok || p.r.result.Actions["raid"].Sent != 0 || p.r.result.Failures["ops_command_cancelled"] != 1 {
		t.Fatalf("ok=%v raid=%v failures=%v", ok, p.r.result.Actions["raid"], p.r.result.Failures)
	}
	if len(p.r.result.FailureDetails) != 1 || p.r.result.FailureDetails[0].Detail != "Run ended before the reply could be read." {
		t.Fatalf("details=%+v", p.r.result.FailureDetails)
	}
}

func TestMerchantRemovalDoesNotFailTheAction(t *testing.T) {
	cases := []struct {
		name    string
		effect  string
		prepare func(p, peer *realPlayer) bool
	}{
		{
			name: "depot", effect: "depot_store",
			prepare: func(p, peer *realPlayer) bool {
				p.depotPending = &depotMove{name: "depot_store", before: stock{}, started: time.Now()}
				return p.checkDepot(true)
			},
		},
		{
			name: "shop", effect: "purchase",
			prepare: func(p, peer *realPlayer) bool {
				p.merchantStock = stock{}
				p.shopPending = &shopTrade{name: "purchase", started: time.Now()}
				p.checkShop(true)
				return true
			},
		},
		{
			name: "bank", effect: "deposit",
			prepare: func(p, peer *realPlayer) bool {
				p.reconcileBank("deposit", nil, 0, 1, true, false)
				return true
			},
		},
		{
			name: "trade", effect: "trade",
			prepare: func(p, peer *realPlayer) bool {
				return p.tradeClosedByDeath(peer, nil, nil)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &realisticRun{result: realisticReport{report: report{
				Actions:  map[string]actionCount{},
				Failures: map[string]int{},
			}}}
			view := func() *testclient.View {
				return &testclient.View{
					Removed: true,
					Containers: map[uint8]*testclient.Container{
						bagWindow: {}, depotWindow: {}, lockerWindow: {},
					},
				}
			}
			p := &realPlayer{profile: merchant, r: r, game: &testclient.Game{V: view()}}
			peer := &realPlayer{profile: merchant, r: r, game: &testclient.Game{V: view()}}
			if !tc.prepare(p, peer) {
				t.Fatal("death did not settle")
			}
			if len(r.result.Failures) != 0 || r.result.Actions["death"].Confirmed == 0 || r.result.NoEffect[tc.effect] != 1 {
				t.Fatalf("failures=%v actions=%v noeffect=%v", r.result.Failures, r.result.Actions, r.result.NoEffect)
			}
		})
	}
}

func TestTradeClosedByDeathAcceptsOnlyPureLoss(t *testing.T) {
	loss := stock{1987: -2, 2050: -1}
	cases := []struct {
		name                    string
		own, other              stock
		ownRemoved, peerRemoved bool
		accept                  bool
	}{
		{name: "pure loss with death", own: loss, other: stock{1987: -1}, ownRemoved: true, peerRemoved: true, accept: true},
		{name: "pure loss on the removed player", own: loss, ownRemoved: true, accept: true},
		{name: "gain", own: stock{1987: 1}, ownRemoved: true, peerRemoved: true, accept: false},
		{name: "loss without removal", own: loss, accept: false},
		{name: "loss on a living player", own: stock{1987: -1}, peerRemoved: true, accept: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &realisticRun{result: realisticReport{report: report{
				Actions: map[string]actionCount{}, Failures: map[string]int{},
			}}}
			player := func(removed bool) *realPlayer {
				return &realPlayer{profile: merchant, r: r, game: &testclient.Game{V: &testclient.View{Removed: removed}}}
			}
			got := player(tc.ownRemoved).tradeClosedByDeath(player(tc.peerRemoved), tc.own, tc.other)
			wantEffect, wantDeath := 0, 0
			if tc.accept {
				wantEffect, wantDeath = 1, 1
			}
			death := r.result.Actions["death"].Confirmed
			if got != tc.accept || len(r.result.Failures) != 0 || r.result.NoEffect["trade"] != wantEffect || death < wantDeath || (!tc.accept && death != 0) {
				t.Fatalf("closed=%v want %v failures=%v death=%d noeffect=%v", got, tc.accept, r.result.Failures, death, r.result.NoEffect)
			}
		})
	}
}

func TestRemovalBehindLongBacklogIsDeath(t *testing.T) {
	// The removal is past the first buffered frames, on both read paths.
	const framesBeforeRemoval = 33
	t.Run("logout retry", func(t *testing.T) {
		removalTest(t, func(t *testing.T, s *removalSession) {
			p := s.p
			if err := p.game.Logout(); err != nil {
				t.Fatal(err)
			}
			p.hunterLogoutAt = time.Now().Add(-time.Second)
			select {
			case <-s.logout:
			case <-time.After(2 * time.Second):
				t.Fatal("first logout was not received")
			}
			s.queueBeforeRemoval(t, framesBeforeRemoval)
			p.disconnect("logout")
			if s.logouts.Load() != 1 || !p.dead || p.r.result.Losses != 0 ||
				p.r.result.Actions["death"].Confirmed != 1 || p.r.result.Failures["unexpected_disconnect"] != 0 {
				t.Fatalf("retry wrote or skipped death: logouts=%d dead=%v losses=%d actions=%v failures=%v",
					s.logouts.Load(), p.dead, p.r.result.Losses, p.r.result.Actions["death"], p.r.result.Failures)
			}
		})
	})
	t.Run("write error", func(t *testing.T) {
		removalTest(t, func(t *testing.T, s *removalSession) {
			p := s.p
			client := s.client.Load()
			if client == nil {
				t.Fatal("client socket is not up")
			}
			client.fail.Store(true)
			s.push(t, func(o *netmsg.OutputMessage) { o.PutU8(0x1E) })
			s.queueBeforeRemoval(t, framesBeforeRemoval)
			p.poll(time.Second, "idle")
			op, _, ok := p.game.LastInput()
			if !ok || op != 0x28 || !p.dead || client.writes.Load() != 1 || p.r.result.Losses != 0 ||
				p.r.result.Failures["unexpected_disconnect"] != 0 || p.r.result.Actions["death"].Confirmed != 1 {
				t.Fatalf("pong: op=%#x dead=%v writes=%d losses=%d death=%v failures=%v",
					op, p.dead, client.writes.Load(), p.r.result.Losses, p.r.result.Actions["death"], p.r.result.Failures)
			}
		})
	})
}

func TestCloseWithoutRemovalIsUnexpectedDisconnect(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		op, at, ok := p.game.LastInput()
		port := p.game.LocalPort()
		if !ok || op == 0 || at.IsZero() || port == 0 {
			t.Fatalf("session trace op=%#x at=%v port=%d", op, at, port)
		}
		serverConn := s.server.conn.Load()
		if serverConn == nil {
			t.Fatal("server socket is not up")
		}
		// The bubble clock does not move, so the run start must precede the observed opcode.
		p.r.start = time.Now().Add(-time.Second)
		if err := serverConn.Close(); err != nil {
			t.Fatal(err)
		}
		p.poll(time.Second, "idle")
		report := p.r.finishReport(context.Background(), false)
		if report.Losses != 1 || report.Failures["unexpected_disconnect"] != 1 || report.Actions["death"].Confirmed != 0 ||
			len(report.FailureDetails) != 1 {
			t.Fatalf("close: losses=%d actions=%v failures=%v details=%d",
				report.Losses, report.Actions["death"], report.Failures, len(report.FailureDetails))
		}
		d := report.FailureDetails[0]
		if d.Category != "unexpected_disconnect" || d.ErrorClass != "EOF" || d.Operation != "idle" ||
			d.LastOpcode != int(op) || d.LocalPort != port || d.AtSeconds <= 0 || d.LastOpcodeAt <= 0 {
			t.Fatalf("failure detail: %+v", d)
		}
	})
}

func TestPongFailureWithRemovalIsDeath(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		client := s.client.Load()
		if client == nil {
			t.Fatal("client socket is not up")
		}
		client.fail.Store(true)
		s.push(t, func(o *netmsg.OutputMessage) {
			o.PutU8(0x1E)
			o.PutU8(0x28)
		})
		p.poll(time.Second, "idle")
		op, _, ok := p.game.LastInput()
		report := p.r.finishReport(context.Background(), false)
		if !ok || op != 0x28 || !p.dead || client.writes.Load() == 0 || report.Losses != 0 ||
			report.Failures["unexpected_disconnect"] != 0 || report.Actions["death"].Confirmed != 1 ||
			len(report.FailureDetails) != 0 || len(report.Conservation.Mismatches) != 0 {
			t.Fatalf("pong: op=%#x dead=%v writes=%d losses=%d death=%v failures=%v",
				op, p.dead, client.writes.Load(), report.Losses, report.Actions["death"], report.Failures)
		}
	})
}

func TestDrainPendingBeforeRetry(t *testing.T) {
	for _, tc := range []struct {
		name        string
		frames      int
		wantLogouts int32
		wantDead    bool
		wantDeath   int
		failAfter   time.Duration
		countReads  bool
	}{
		{name: "queued removal", frames: 33, wantLogouts: 1, wantDead: true, wantDeath: 1, failAfter: 2 * time.Second},
		{name: "empty queue", wantLogouts: 2, failAfter: 2 * time.Second, countReads: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startRemovalSessionOpt(t, true)
			p := s.p
			if s.probe == nil {
				t.Fatal("read deadline probe is not up")
			}
			if err := p.game.Logout(); err != nil {
				t.Fatal(err)
			}
			p.hunterLogoutAt = time.Now().Add(-time.Second)
			select {
			case <-s.logout:
			case <-time.After(2 * time.Second):
				t.Fatal("first logout was not received")
			}
			if tc.frames > 0 {
				s.queueBeforeRemoval(t, tc.frames)
			}
			if tc.countReads {
				s.probe.sets.Store(0)
				s.probe.snap.Store(false)
			}
			s.probe.armed.Store(true)
			done := make(chan struct{})
			go func() {
				p.disconnect("logout")
				close(done)
			}()
			limit := time.After(tc.failAfter)
			if tc.countReads {
				select {
				case <-s.logout:
				case <-limit:
					t.Fatal("second logout did not arrive")
				}
			}
			select {
			case <-done:
			case <-limit:
				t.Fatal("logout retry did not finish")
			}
			if s.logouts.Load() != tc.wantLogouts || p.dead != tc.wantDead || p.r.result.Losses != 0 ||
				p.r.result.Actions["death"].Confirmed != tc.wantDeath || p.r.result.Failures["unexpected_disconnect"] != 0 {
				t.Fatalf("retry: logouts=%d dead=%v losses=%d actions=%v failures=%v",
					s.logouts.Load(), p.dead, p.r.result.Losses, p.r.result.Actions["death"], p.r.result.Failures)
			}
			if tc.countReads && s.probe.atWrite.Load() != 0 {
				t.Fatalf("read deadlines before the second logout = %d", s.probe.atWrite.Load())
			}
		})
	}
}
