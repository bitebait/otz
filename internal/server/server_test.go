// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/textlog"
)

var testKey = [4]uint32{0x01020304, 0x05060708, 0x090A0B0C, 0x0D0E0F10}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type proto struct {
	onConnect func(c *Conn)
	onFirst   func(c *Conn, m *netmsg.NetworkMessage)
	onPacket  func(c *Conn, m *netmsg.NetworkMessage)
	closed    *atomic.Int32
	// note is closed from OnClose. Nil when the test does not wait for it.
	note     chan struct{}
	noteOnce sync.Once
}

func (p *proto) OnConnect(c *Conn) {
	if p.onConnect != nil {
		p.onConnect(c)
	}
}
func (p *proto) OnRecvFirstMessage(c *Conn, m *netmsg.NetworkMessage) {
	if p.onFirst != nil {
		p.onFirst(c, m)
	}
}
func (p *proto) ParsePacket(c *Conn, m *netmsg.NetworkMessage) {
	if p.onPacket != nil {
		p.onPacket(c, m)
	}
}
func (p *proto) OnClose(c *Conn) {
	if p.closed != nil {
		p.closed.Add(1)
	}
	if p.note != nil {
		p.noteOnce.Do(func() { close(p.note) })
	}
}

func reply(c *Conn, text string) {
	o := netmsg.GetOutputMessage()
	o.PutStringRaw(text)
	c.Send(o)
}

func echo(tag string, closed *atomic.Int32) Service {
	return Service{ID: 0x42, Name: tag, New: func(c *Conn) Protocol {
		return &proto{
			closed:   closed,
			onFirst:  func(c *Conn, m *netmsg.NetworkMessage) { reply(c, tag+"1:"+m.GetRaw()) },
			onPacket: func(c *Conn, m *netmsg.NetworkMessage) { reply(c, tag+"N:"+m.GetRaw()) },
		}
	}}
}

func loopbackOpts(extra func(*Options)) Options {
	o := Options{
		Listen: func(netip.AddrPort) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") },
	}
	if extra != nil {
		extra(&o)
	}
	return o
}

func start(t *testing.T, opts Options, svcs ...Service) (*Manager, string) {
	t.Helper()
	m := NewManager(opts)
	for _, s := range svcs {
		if err := m.Add(s, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
			t.Fatal(err)
		}
	}
	addrs := m.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("listeners = %d", len(addrs))
	}
	t.Cleanup(func() { m.Stop(); m.Wait() })
	return m, addrs[0].String()
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func frame(payload []byte, f netmsg.SendFlags) []byte {
	if !f.Encrypt { // Clients send the inner length only inside an encrypted block.
		body := payload
		if f.Checksum {
			var a [4]byte
			binary.LittleEndian.PutUint32(a[:], netmsg.AdlerChecksum(payload))
			body = append(a[:], payload...)
		}
		return append([]byte{byte(len(body)), byte(len(body) >> 8)}, body...)
	}
	o := netmsg.GetOutputMessage()
	defer o.Release()
	for _, b := range payload {
		o.PutU8(b)
	}
	return append([]byte(nil), o.Finish(f)...)
}

func readFrame(t *testing.T, c net.Conn, f netmsg.SendFlags) []byte {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var h [2]byte
	if _, err := io.ReadFull(c, h[:]); err != nil {
		t.Fatalf("reading size: %v", err)
	}
	n := int(binary.LittleEndian.Uint16(h[:]))
	m := netmsg.NewNetworkMessage()
	body := m.BodyBuffer()[:n]
	if _, err := io.ReadFull(c, body); err != nil {
		t.Fatalf("reading body: %v", err)
	}
	m.SetReceived(n)
	if f.Checksum {
		if got, want := m.PeekU32(), netmsg.AdlerChecksum(body[4:]); got != want {
			t.Fatalf("Adler %#x, expected %#x", got, want)
		}
		m.Skip(4)
	}
	if f.Encrypt {
		if err := m.XTEADecrypt(f.Key); err != nil {
			t.Fatal(err)
		}
	} else if f.Checksum {
		m.Skip(2) // Skip the inner length after decrypting.
	}
	return []byte(m.GetRaw())
}

func expectClosed(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	for {
		if _, err := c.Read(buf); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("the server did not close the connection")
			}
			return
		}
	}
}

func testFailureWait(t *testing.T) time.Duration {
	t.Helper()
	return servertest.FailureWait(t)
}

func testWaitDeadline(t *testing.T) <-chan time.Time {
	t.Helper()
	return servertest.Deadline(t)
}

// waitConns blocks until the manager tracks exactly want connections.
// A connection that is still tracked publishes completion on Done after it leaves the map.
func waitConns(t *testing.T, m *Manager, want int) {
	t.Helper()
	// The context cancels only after the test returns, so the watchers
	// can leave when the test ends without closing stop. The failure ceiling
	// is the timer below.
	ctx := t.Context()
	deadline := testWaitDeadline(t)
	for {
		m.mu.Lock()
		conns := make([]*Conn, 0, len(m.conns))
		for c := range m.conns {
			conns = append(conns, c)
		}
		m.mu.Unlock()
		if len(conns) == want {
			return
		}
		if len(conns) < want {
			t.Fatalf("connections = %d, want %d", len(conns), want)
		}
		done := make(chan struct{})
		stop := make(chan struct{})
		var once sync.Once
		for _, c := range conns {
			go func(c *Conn) {
				select {
				case <-c.Done():
					once.Do(func() { close(done) })
				case <-stop:
				case <-ctx.Done():
				}
			}(c)
		}
		select {
		case <-done:
			close(stop)
		case <-deadline:
			close(stop)
			t.Fatalf("connections = %d, want %d", m.Conns(), want)
		}
	}
}

func waitNote(t *testing.T, note <-chan struct{}) {
	t.Helper()
	select {
	case <-note:
	case <-testWaitDeadline(t):
		t.Fatal("connection did not finish")
	}
}

// admissionWatch is signaled when an accepted socket enters Read.
// Reservation insert happens before that read, on the same goroutine start.
type admissionWatch struct {
	mu   sync.Mutex
	cond *sync.Cond
	m    *Manager
}

func newAdmissionWatch() *admissionWatch {
	w := &admissionWatch{}
	w.cond = sync.NewCond(&w.mu)
	return w
}

func (w *admissionWatch) bind(m *Manager) { w.m = m }

func (w *admissionWatch) broadcast() {
	w.mu.Lock()
	w.cond.Broadcast()
	w.mu.Unlock()
}

func (w *admissionWatch) wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	var timedOut atomic.Bool
	// Cond.Wait cannot select. The timer broadcasts so a missed condition still returns.
	timer := time.AfterFunc(testFailureWait(t), func() {
		timedOut.Store(true)
		w.broadcast()
	})
	t.Cleanup(func() { timer.Stop() })
	defer timer.Stop()
	w.mu.Lock()
	for {
		if cond() {
			w.mu.Unlock()
			return
		}
		if timedOut.Load() {
			w.mu.Unlock()
			t.Fatalf("timed out waiting: %s", what)
		}
		w.cond.Wait()
	}
}

func listenNotingAdmission(base func(netip.AddrPort) (net.Listener, error), w *admissionWatch) func(netip.AddrPort) (net.Listener, error) {
	if base == nil {
		base = func(a netip.AddrPort) (net.Listener, error) { return net.Listen("tcp4", a.String()) }
	}
	return func(a netip.AddrPort) (net.Listener, error) {
		ln, err := base(a)
		if err != nil {
			return nil, err
		}
		return &admissionListener{Listener: ln, w: w}, nil
	}
}

type admissionListener struct {
	net.Listener
	w *admissionWatch
}

func (l *admissionListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &admissionConn{Conn: c, w: l.w}, nil
}

type admissionConn struct {
	net.Conn
	w    *admissionWatch
	once sync.Once
}

func (c *admissionConn) Read(p []byte) (int, error) {
	c.once.Do(c.w.broadcast)
	return c.Conn.Read(p)
}

// waitProxyReaders blocks until this manager has want PROXY readers.
// rejectConnection releases the slot and wakes this wait before the reader returns.
func waitProxyReaders(t *testing.T, m *Manager, want int) {
	t.Helper()
	deadline := testWaitDeadline(t)
	for {
		m.noteMu.Lock()
		n := m.proxyReaders
		ch := m.noteCh
		m.noteMu.Unlock()
		if n == want {
			return
		}
		select {
		case <-ch:
		case <-deadline:
			m.noteMu.Lock()
			n = m.proxyReaders
			m.noteMu.Unlock()
			t.Fatalf("proxy readers = %d, want %d", n, want)
		}
	}
}

// waitListenerPublished blocks until the deferred accept is parked.
// listenOn stores the listener, then acceptLoop publishes the park on this manager.
func waitListenerPublished(t *testing.T, m *Manager) {
	t.Helper()
	deadline := testWaitDeadline(t)
	for {
		m.noteMu.Lock()
		parked := m.acceptParked
		ch := m.noteCh
		m.noteMu.Unlock()
		if parked > 0 && len(m.Addrs()) == 1 {
			return
		}
		select {
		case <-ch:
		case <-deadline:
			t.Fatal("listener was not published")
		}
	}
}

// readUntilContext blocks until the peer sends or closes.
// On the failure ceiling the read deadline is already in the past.
// The timer stops when Read returns so a later read on this conn stays open.
func readUntilContext(t *testing.T, c net.Conn, buf []byte) (int, error) {
	t.Helper()
	timer := time.AfterFunc(testFailureWait(t), func() { _ = c.SetReadDeadline(time.Now()) })
	t.Cleanup(func() { timer.Stop() })
	defer timer.Stop()
	return c.Read(buf)
}

// An Adler mismatch leaves the four bytes in place for protocol selection.
func TestAdlerChoosesProtocol(t *testing.T) {
	login := Service{ID: 0x01, Checksum: true, Name: "login", New: echo("login", nil).New}
	old := Service{ID: 0x01, Checksum: false, Name: "old", New: echo("old", nil).New}
	_, addr := start(t, loopbackOpts(nil), login, old)

	a := dial(t, addr)
	a.Write(frame([]byte("\x01hello"), netmsg.SendFlags{Checksum: true}))
	if got := readFrame(t, a, netmsg.SendFlags{}); !strings.HasSuffix(string(got), "login1:hello") {
		t.Fatalf("with Adler: %q", got)
	}

	b := dial(t, addr)
	b.Write(frame([]byte("\x01hello"), netmsg.SendFlags{}))
	if got := readFrame(t, b, netmsg.SendFlags{}); !strings.HasSuffix(string(got), "old1:hello") {
		t.Fatalf("without Adler: %q", got)
	}

	c := dial(t, addr)
	bad := frame([]byte("\x01hello"), netmsg.SendFlags{Checksum: true})
	bad[2], bad[3], bad[4], bad[5] = 0x77, 0, 0, 0
	c.Write(bad)
	expectClosed(t, c)
}

func TestUnknownProtocolClosesOnlyThatSession(t *testing.T) {
	m, addr := start(t, loopbackOpts(nil), echo("e", nil))

	good := dial(t, addr)
	good.Write(frame([]byte("\x42a"), netmsg.SendFlags{Checksum: true}))
	readFrame(t, good, netmsg.SendFlags{})

	bad := dial(t, addr)
	bad.Write(frame([]byte("\x99zzz"), netmsg.SendFlags{Checksum: true}))
	expectClosed(t, bad)

	good.Write(frame([]byte("b"), netmsg.SendFlags{Checksum: true}))
	if got := readFrame(t, good, netmsg.SendFlags{}); !strings.HasSuffix(string(got), "eN:b") {
		t.Fatalf("2nd packet: %q", got)
	}
	waitConns(t, m, 1)
}

func TestMalformedHeaderClosesOnlyThatSession(t *testing.T) {
	m, addr := start(t, loopbackOpts(nil), echo("e", nil))
	good := dial(t, addr)
	good.Write(frame([]byte("\x42a"), netmsg.SendFlags{Checksum: true}))
	readFrame(t, good, netmsg.SendFlags{})

	for name, hdr := range map[string][]byte{
		"size 0":          {0, 0},
		"huge size":       {0xFF, 0xFF},
		"limit (15344)":   {0xF0, 0x3B},
		"incomplete body": nil,
	} {
		t.Run(name, func(t *testing.T) {
			c := dial(t, addr)
			if hdr == nil {
				c.Write([]byte{10, 0, 1, 2, 3})
				c.(*net.TCPConn).CloseWrite()
			} else {
				c.Write(hdr)
			}
			expectClosed(t, c)
		})
	}
	good.Write(frame([]byte("b"), netmsg.SendFlags{Checksum: true}))
	if got := readFrame(t, good, netmsg.SendFlags{}); !strings.HasSuffix(string(got), "eN:b") {
		t.Fatalf("the session good broke: %q", got)
	}
	waitConns(t, m, 1)
}

func TestGameServerFlow(t *testing.T) {
	rsa := netmsg.DefaultRSA()
	var key [4]uint32
	var closed atomic.Int32
	closedNote := make(chan struct{})
	svc := Service{ID: 0x0A, SingleSocket: true, Checksum: true, Name: "game", New: func(c *Conn) Protocol {
		return &proto{
			closed: &closed,
			note:   closedNote,
			onConnect: func(c *Conn) {
				c.EnableChecksum()
				o := netmsg.GetOutputMessage()
				o.PutU8(0x1F)
				o.PutU16(0x1234)
				o.PutU16(0)
				o.PutU8(0x56)
				c.Send(o)
			},
			onFirst: func(c *Conn, m *netmsg.NetworkMessage) {
				_ = m.GetU16()
				_ = m.GetU16()
				if err := m.RSADecrypt(rsa); err != nil {
					c.Close()
					return
				}
				for i := range key {
					key[i] = m.GetU32()
				}
				c.EnableXTEA(key)
				reply(c, "ok:"+m.GetString())
			},
			onPacket: func(c *Conn, m *netmsg.NetworkMessage) { reply(c, "pkt:"+m.GetRaw()) },
		}
	}}
	_, addr := start(t, loopbackOpts(nil), svc)
	cl := dial(t, addr)

	// The game challenge arrives before any client write, with Adler and no XTEA.
	ch := readFrame(t, cl, netmsg.SendFlags{Checksum: true})
	if !bytes.Equal(ch, []byte{0x1F, 0x34, 0x12, 0, 0, 0x56}) {
		t.Fatalf("challenge = %x", ch)
	}

	blk := make([]byte, 128)
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint32(blk[1+4*i:], testKey[i])
	}
	binary.LittleEndian.PutUint16(blk[17:], 4)
	copy(blk[19:], "nome")
	rsa.EncryptPublic(blk)
	first := append([]byte{0x0A, 0x02, 0x00, 0x5C, 0x21}, blk...)
	cl.Write(frame(first, netmsg.SendFlags{Checksum: true}))

	enc := netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey}
	if got := readFrame(t, cl, enc); !strings.HasSuffix(string(got), "ok:nome") {
		t.Fatalf("reply to the 1st packet: %q", got)
	}

	for n := 1; n < 20; n++ {
		p := bytes.Repeat([]byte{'x'}, n)
		cl.Write(frame(p, enc))
		if got := readFrame(t, cl, enc); string(got) != "pkt:"+string(p) {
			t.Fatalf("n=%d: %q", n, got)
		}
	}

	bad := []byte{0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7}
	binary.LittleEndian.PutUint32(bad, netmsg.AdlerChecksum(bad[4:]))
	cl.Write(append([]byte{byte(len(bad)), 0}, bad...))
	expectClosed(t, cl)
	waitNote(t, closedNote)
	if closed.Load() != 1 {
		t.Fatalf("OnClose = %d, want 1", closed.Load())
	}
}

func TestEncryptedSessionRejectsBadChecksum(t *testing.T) {
	var closed atomic.Int32
	closedNote := make(chan struct{})
	svc := Service{ID: 0x0A, SingleSocket: true, Checksum: true, Name: "game", New: func(c *Conn) Protocol {
		return &proto{closed: &closed, note: closedNote,
			onFirst: func(c *Conn, m *netmsg.NetworkMessage) { c.EnableChecksum(); c.EnableXTEA(testKey); reply(c, "ok") },
			onPacket: func(c *Conn, m *netmsg.NetworkMessage) {
				reply(c, "pkt")
			}}
	}}
	_, addr := start(t, loopbackOpts(nil), svc)
	cl := dial(t, addr)
	cl.Write(frame([]byte{0x0A, 1}, netmsg.SendFlags{Checksum: true}))
	enc := netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey}
	readFrame(t, cl, enc)
	f := frame([]byte("abc"), enc)
	f[2] ^= 0xFF
	cl.Write(f)
	expectClosed(t, cl)
	waitNote(t, closedNote)
	if closed.Load() != 1 {
		t.Fatalf("OnClose = %d, want 1", closed.Load())
	}
}

func TestReadTimeout(t *testing.T) {
	var closed atomic.Int32
	closedNote := make(chan struct{})
	base := echo("e", &closed)
	orig := base.New
	base.New = func(c *Conn) Protocol {
		p := orig(c).(*proto)
		p.note = closedNote
		return p
	}
	_, addr := start(t, loopbackOpts(func(o *Options) { o.ReadTimeout = 150 * time.Millisecond }), base)
	c := dial(t, addr)
	c.Write(frame([]byte("\x42a"), netmsg.SendFlags{Checksum: true}))
	readFrame(t, c, netmsg.SendFlags{})
	start := time.Now()
	expectClosed(t, c)
	if time.Since(start) > 2*time.Second {
		t.Fatal("deadline of read took too long extra")
	}
	waitNote(t, closedNote)
	if closed.Load() != 1 {
		t.Fatalf("OnClose = %d, want 1", closed.Load())
	}
}

// A refusal sent before Close must drain to the socket.
func TestCloseDeliversQueuedMessage(t *testing.T) {
	svc := Service{ID: 0x42, Name: "d", New: func(c *Conn) Protocol {
		return &proto{onFirst: func(c *Conn, m *netmsg.NetworkMessage) {
			reply(c, "adeus")
			c.Close()
			reply(c, "tarde")
		}}
	}}
	_, addr := start(t, loopbackOpts(nil), svc)
	c := dial(t, addr)
	c.Write(frame([]byte("\x42"), netmsg.SendFlags{Checksum: true}))
	if got := readFrame(t, c, netmsg.SendFlags{}); string(got) != "adeus" {
		t.Fatalf("%q", got)
	}
	expectClosed(t, c)
}

func TestPanicIsContained(t *testing.T) {
	var closed atomic.Int32
	logs := &syncBuf{}
	lg := textlog.New(textlog.Options{LogsDir: t.TempDir() + "/", Console: logs})
	if err := lg.Open(); err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	closedNote := make(chan struct{})
	boom := Service{ID: 0x13, Name: "boom", New: func(c *Conn) Protocol {
		return &proto{closed: &closed, note: closedNote, onFirst: func(c *Conn, m *netmsg.NetworkMessage) { panic("test bug") }}
	}}
	_, addr := start(t, loopbackOpts(func(o *Options) { o.Log = lg }), boom, echo("e", nil))
	a := dial(t, addr)
	a.Write(frame([]byte("\x13"), netmsg.SendFlags{Checksum: true}))
	expectClosed(t, a)
	waitNote(t, closedNote)
	if closed.Load() != 1 {
		t.Fatalf("OnClose = %d, want 1", closed.Load())
	}
	b := dial(t, addr)
	b.Write(frame([]byte("\x42ok"), netmsg.SendFlags{Checksum: true}))
	if got := readFrame(t, b, netmsg.SendFlags{}); !strings.HasSuffix(string(got), "e1:ok") {
		t.Fatalf("server did not survive to the panic: %q", got)
	}
}

type pipeConn struct{ net.Conn }

func (pipeConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4000} }

// stuckWriterConn blocks inside Write until Close. entered closes on the
// first blocking write so the test can Stop only after the writer is stuck.
type stuckWriterConn struct {
	entered   chan struct{}
	closed    chan struct{}
	writeOnce sync.Once
	closeOnce sync.Once
}

func newStuckWriterConn() *stuckWriterConn {
	return &stuckWriterConn{entered: make(chan struct{}), closed: make(chan struct{})}
}

func (c *stuckWriterConn) unblock() {
	c.closeOnce.Do(func() { close(c.closed) })
}

func (c *stuckWriterConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	<-c.closed
	return 0, net.ErrClosed
}

func (c *stuckWriterConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.writeOnce.Do(func() { close(c.entered) })
	<-c.closed
	return 0, net.ErrClosed
}

func (c *stuckWriterConn) Close() error {
	c.unblock()
	return nil
}

func (c *stuckWriterConn) LocalAddr() net.Addr { return pipeConn{}.RemoteAddr() }
func (c *stuckWriterConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4000}
}
func (c *stuckWriterConn) SetDeadline(time.Time) error { return nil }
func (c *stuckWriterConn) SetReadDeadline(t time.Time) error {
	if !t.IsZero() && !time.Now().Before(t) {
		c.unblock()
	}
	return nil
}
func (c *stuckWriterConn) SetWriteDeadline(time.Time) error { return nil }

// A full writer queue closes the slow connection and logs its IP.
func TestSlowClientIsClosed(t *testing.T) {
	logs := &syncBuf{}
	lg := textlog.New(textlog.Options{Console: logs})
	m := NewManager(Options{Log: lg, WriteQueue: 3, WriteTimeout: 300 * time.Millisecond})
	svc := Service{ID: 0x42, Name: "slow", New: func(c *Conn) Protocol { return &proto{} }}
	srv, cli := net.Pipe()
	defer cli.Close()
	p := &port{m: m, number: 1, services: []Service{svc}}
	c := m.createConnection(pipeConn{srv}, p, time.Time{}, nil)
	if c == nil {
		t.Fatal("createConnection")
	}
	c.start()

	refused := false
	for i := 0; i < 50 && !refused; i++ {
		o := netmsg.GetOutputMessage()
		o.PutU32(uint32(i))
		refused = !c.Send(o)
	}
	if !refused {
		t.Fatal("Send never refused with the full queue")
	}
	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("session slow did not finish")
	}
	if !strings.Contains(logs.String(), "NOTICE: Forcing slow connection to disconnect! (IP: 127.0.0.1)") {
		t.Fatalf("log = %q", logs.String())
	}
	if c.Send(netmsg.GetOutputMessage()) {
		t.Fatal("Send after closed should fail")
	}
	m.Stop()
	m.Wait()
}

func TestOutputBufferAndFlush(t *testing.T) {
	var conn *Conn
	got := make(chan *Conn, 1)
	svc := Service{ID: 0x42, Name: "o", New: func(c *Conn) Protocol {
		return &proto{onFirst: func(c *Conn, m *netmsg.NetworkMessage) { got <- c }}
	}}
	_, addr := start(t, loopbackOpts(nil), svc)
	cl := dial(t, addr)
	cl.Write(frame([]byte("\x42"), netmsg.SendFlags{Checksum: true}))
	conn = <-got

	if !conn.Flush() {
		t.Fatal("Flush pending without")
	}
	b := conn.OutputBuffer()
	if b == nil || conn.OutputBuffer() != b {
		t.Fatal("OutputBuffer must return always the same pending message")
	}
	if !conn.Flush() {
		t.Fatal("Empty Flush")
	}
	b = conn.OutputBuffer()
	b.PutStringRaw("um")
	b.PutStringRaw("dois")
	conn.Flush()
	if got := readFrame(t, cl, netmsg.SendFlags{}); string(got) != "umdois" {
		t.Fatalf("frame = %q", got)
	}
	// The frame read returns only after that write. Anything left is already
	// in the kernel buffer; a past deadline never looks there.
	if has, err := bufferedSocketByte(cl); err != nil {
		t.Fatalf("peek: %v", err)
	} else if has {
		t.Fatal("extra bytes after flush")
	}
}

func TestStopIsCleanAndLeaksNothing(t *testing.T) {
	var closed atomic.Int32
	m := NewManager(loopbackOpts(nil))
	if err := m.Add(echo("e", &closed), 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	if ports := m.Ports(); len(ports) != 1 || ports[0] != 7171 {
		t.Fatalf("registered ports = %v, expected [7171]", ports)
	}
	addr := m.Addrs()[0].String()
	var clients []net.Conn
	for i := 0; i < 5; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, c)
		c.Write(frame([]byte("\x42x"), netmsg.SendFlags{Checksum: true}))
		readFrame(t, c, netmsg.SendFlags{})
	}
	if m.Conns() != 5 || !m.Running() {
		t.Fatalf("conns=%d running=%v", m.Conns(), m.Running())
	}

	m.Stop()
	m.Stop()
	done := make(chan struct{})
	go func() { m.Run(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the Stop")
	}
	for _, c := range clients {
		expectClosed(t, c)
		c.Close()
	}
	if closed.Load() != 5 {
		t.Fatalf("OnClose = %d, expected 5", closed.Load())
	}
	if c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("the listener is still open")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatalf("dial timed out; listener may still be open: %v", err)
	}
	if m.Running() || m.Conns() != 0 {
		t.Fatalf("running=%v conns=%d", m.Running(), m.Conns())
	}
	if ports := m.Ports(); len(ports) != 0 {
		t.Errorf("registered ports after Stop = %v", ports)
	}
	if err := m.Add(echo("e", nil), 7172, nil); err != ErrStopped {
		t.Fatalf("Add after Stop = %v", err)
	}
}

// Stop aborts stalled writers after StopGrace.
func TestStopGraceAbortsStuckWriter(t *testing.T) {
	m := NewManager(Options{StopGrace: 100 * time.Millisecond, WriteTimeout: time.Minute, WriteQueue: 8})
	svc := Service{ID: 0x42, Name: "s", New: func(c *Conn) Protocol { return &proto{} }}
	stuck := newStuckWriterConn()
	c := m.createConnection(stuck, &port{m: m, number: 1, services: []Service{svc}}, time.Time{}, nil)
	c.start()
	o := netmsg.GetOutputMessage()
	o.PutU32(1)
	c.Send(o)
	select {
	case <-stuck.entered:
	case <-testWaitDeadline(t):
		t.Fatal("write did not block")
	}
	m.Stop()
	done := make(chan struct{})
	go func() { m.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not abort the stuck writer")
	}
}

func TestAddRules(t *testing.T) {
	logs := &syncBuf{}
	m := NewManager(loopbackOpts(func(o *Options) { o.Log = textlog.New(textlog.Options{Console: logs}) }))
	defer func() { m.Stop(); m.Wait() }()
	ip := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	game := Service{ID: 0x0A, SingleSocket: true, Checksum: true, Name: "game protocol", New: echo("g", nil).New}
	login := Service{ID: 0x01, Checksum: true, Name: "login protocol", New: echo("l", nil).New}
	status := Service{ID: 0xFF, Name: "status protocol", New: echo("s", nil).New}

	if err := m.Add(login, 0, ip); err != ErrNoPort {
		t.Fatalf("port 0: %v", err)
	}
	if !strings.Contains(logs.String(), "> ERROR: No port provided for service login protocol, service disabled.") {
		t.Fatalf("log: %q", logs.String())
	}
	if err := m.Add(game, 7172, ip); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(login, 7172, ip); err != ErrPortInUse {
		t.Fatalf("login in the port of the game: %v", err)
	}
	if !strings.Contains(logs.String(), "> ERROR: login protocol and game protocol cannot use the same port (7172).") {
		t.Fatalf("log: %q", logs.String())
	}
	if err := m.Add(status, 7171, ip); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(login, 7171, ip); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(game, 7171, ip); err != ErrPortInUse {
		t.Fatalf("game on the shared port: %v", err)
	}
	if got := m.Ports(); len(got) != 2 || got[0] != 7171 || got[1] != 7172 {
		t.Fatalf("Ports = %v", got)
	}
	p := m.ports[7171]
	if p.protocolNames() != "status protocol, login protocol" {
		t.Fatalf("names = %q", p.protocolNames())
	}
	if len(m.Addrs()) != 2 {
		t.Fatalf("listeners = %d", len(m.Addrs()))
	}
}

func TestBindOnlyGlobalAddressOpensOne(t *testing.T) {
	var asked []string
	var mu sync.Mutex
	m := NewManager(Options{BindOnlyGlobalAddress: true, Listen: func(a netip.AddrPort) (net.Listener, error) {
		mu.Lock()
		asked = append(asked, a.String())
		mu.Unlock()
		return net.Listen("tcp4", "127.0.0.1:0")
	}})
	defer func() { m.Stop(); m.Wait() }()
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("10.0.0.5")}
	if err := m.Add(echo("e", nil), 7171, ips); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != "0.0.0.0:7171" {
		t.Fatalf("requested listeners = %v", asked)
	}
}

func TestBindRetryLogsOnce(t *testing.T) {
	dir := t.TempDir() + "/"
	lg := textlog.New(textlog.Options{LogsDir: dir, Console: &syncBuf{}})
	if err := lg.Open(); err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	var tries atomic.Int32
	opened := make(chan struct{})
	m := NewManager(Options{Log: lg, BindRetry: 20 * time.Millisecond, DeferAccept: true, Listen: func(a netip.AddrPort) (net.Listener, error) {
		if tries.Add(1) <= 3 {
			return nil, &net.OpError{Op: "listen", Err: os.ErrPermission}
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		close(opened)
		return ln, nil
	}})
	defer func() { m.Stop(); m.Wait() }()
	if err := m.Add(echo("e", nil), 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-testWaitDeadline(t):
		t.Fatal("bind did not recover")
	}
	// Listen returns before listenOn stores the listener. acceptLoop then
	// parks on acceptReady, which is the publication signal.
	waitListenerPublished(t, m)
	if tries.Load() != 4 {
		t.Fatalf("attempts = %d", tries.Load())
	}
	p := m.ports[7171]
	p.mu.RLock()
	pending := len(p.timers)
	p.mu.RUnlock()
	if pending != 0 {
		t.Fatalf("retry timers retained after recovery: %d", pending)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "admin.log"))
	if n := strings.Count(string(b), "NETWORK:"); n != 1 {
		t.Fatalf("error of bind logged in %d times: %q", n, b)
	}
	// A rebound listener accepts TCP while protocol admission remains paused.
	c := dial(t, m.Addrs()[0].String())
	if _, err := c.Write(frame([]byte("\x42z"), netmsg.SendFlags{Checksum: true})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.acceptReady:
		t.Fatal("accept started before StartAccepting")
	default:
	}
	if m.Conns() != 0 {
		t.Fatalf("connections before StartAccepting: %d", m.Conns())
	}
	// Nothing is accepted yet. A past deadline returns before the socket read,
	// so it would miss a reply that is already buffered.
	if has, err := bufferedSocketByte(c); err != nil {
		t.Fatalf("peek: %v", err)
	} else if has {
		t.Fatal("byte before admission")
	}
	m.StartAccepting()
	if got := string(readFrame(t, c, netmsg.SendFlags{})); got != "e1:z" {
		t.Fatalf("reply after StartAccepting: %q", got)
	}
}

type bindRetryListener struct {
	net.Listener
	closed  atomic.Bool
	accepts atomic.Int32
}

func (l *bindRetryListener) Close() error {
	err := l.Listener.Close()
	if err == nil {
		l.closed.Store(true)
	}
	return err
}

func (l *bindRetryListener) Accept() (net.Conn, error) {
	l.accepts.Add(1)
	return l.Listener.Accept()
}

type initialBindListener struct {
	net.Listener
	closed chan struct{}
}

func (l initialBindListener) Close() error {
	close(l.closed)
	return nil
}

func TestWaitForInFlightInitialBind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listening := make(chan struct{})
		resume := make(chan struct{})
		ln := initialBindListener{closed: make(chan struct{})}
		m := NewManager(Options{Listen: func(netip.AddrPort) (net.Listener, error) {
			close(listening)
			<-resume
			return ln, nil
		}})
		added := make(chan error, 1)
		go func() { added <- m.AddLoopback(echo("e", nil), 7171) }()
		<-listening

		m.Stop()
		synctest.Wait()
		select {
		case <-m.done:
			t.Error("Released Wait with the initial opening still in Listen")
		default:
		}
		close(resume)
		m.Wait()
		select {
		case <-ln.closed:
		default:
			t.Error("Released Wait before close the initial listener")
		}
		if err := <-added; err != nil {
			t.Fatal(err)
		}
	})
}

func TestWaitForInFlightBindRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tries atomic.Int32
		bound := make(chan *bindRetryListener, 1)
		resume := make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		m := NewManager(Options{BindRetry: time.Millisecond, Listen: func(netip.AddrPort) (net.Listener, error) {
			if tries.Add(1) != 2 {
				return nil, os.ErrPermission
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			late := &bindRetryListener{Listener: ln}
			bound <- late
			<-resume
			return late, nil
		}})
		defer func() { release(); m.Stop(); m.Wait() }()
		if err := m.AddLoopback(echo("e", nil), 7171); err != nil {
			t.Fatal(err)
		}
		var late *bindRetryListener
		select {
		case late = <-bound:
		case <-time.After(3 * time.Second):
			t.Fatal("retry did not enter Listen")
		}
		defer late.Listener.Close()
		addr := late.Addr().String()
		dial(t, addr)

		stopped := make(chan struct{})
		go func() { m.Stop(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(3 * time.Second):
			t.Fatal("Stop blocked in Listen")
		}
		synctest.Wait()
		select {
		case <-m.done:
			t.Error("Released Wait with the retry still in Listen")
		default:
		}
		release()
		select {
		case <-m.done:
			m.Wait()
		case <-time.After(3 * time.Second):
			t.Fatal("Wait not released after the retry")
		}
		if !late.closed.Load() {
			t.Error("released Wait before the late listener closed")
		}
		if n := late.accepts.Load(); n != 0 || len(m.Addrs()) != 0 || m.Conns() != 0 {
			t.Fatalf("registered listener handled or after Stop: %d Accept, %v, %d connections", n, m.Addrs(), m.Conns())
		}
		if c, err := net.DialTimeout("tcp4", addr, time.Second); err == nil {
			c.Close()
			t.Fatal("late listener is still open")
		} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("dial timed out; listener may still be open: %v", err)
		}
	})
}

func TestStopCancelsPendingBindRetry(t *testing.T) {
	var tries atomic.Int32
	m := NewManager(Options{BindRetry: time.Hour, Listen: func(netip.AddrPort) (net.Listener, error) {
		tries.Add(1)
		return nil, os.ErrPermission
	}})
	defer func() { m.Stop(); m.Wait() }()
	if err := m.AddLoopback(echo("e", nil), 7171); err != nil {
		t.Fatal(err)
	}
	timers := m.ports[7171].timers
	if len(timers) != 1 {
		t.Fatalf("timers of retry after error of bind = %d", len(timers))
	}
	m.Stop()
	m.Wait()
	if timers[0].Stop() || tries.Load() != 1 {
		t.Fatalf("pending retry was not cancelled by Stop: %d attempts", tries.Load())
	}
}

func TestMaxConns(t *testing.T) {
	m, addr := start(t, loopbackOpts(func(o *Options) { o.MaxConns = 2 }), echo("e", nil))
	for i := 0; i < 2; i++ {
		c := dial(t, addr)
		c.Write(frame([]byte("\x42a"), netmsg.SendFlags{Checksum: true}))
		readFrame(t, c, netmsg.SendFlags{})
	}
	c := dial(t, addr)
	expectClosed(t, c)
	if m.Conns() != 2 {
		t.Fatalf("conns = %d", m.Conns())
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestAcceptConnectionFloodLimit(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	ip := uint32(0x0100007F)
	if m.acceptConnection(0) {
		t.Fatal("IP 0 must be refused")
	}
	// Evaluate the connection window on the first connection after it ends.
	for i := 0; i < 11; i++ {
		if !m.acceptConnection(ip) {
			t.Fatalf("connection %d refused inside of the window", i+1)
		}
	}
	ck.t = ck.t.Add(1001 * time.Millisecond)
	if m.acceptConnection(ip) {
		t.Fatal("should block after more than 10 connections in the window")
	}
	ck.t = ck.t.Add(5 * time.Second)
	if m.acceptConnection(ip) {
		t.Fatal("still inside of the block of 10 s")
	}
	ck.t = ck.t.Add(6 * time.Second)
	// The rejected connection counts in the next window.
	if !m.acceptConnection(ip) {
		t.Fatal("should release after the block")
	}
	if !m.acceptConnection(0x0200007F) {
		t.Fatal("other Blocked IP")
	}
}

func TestLoginAttempts(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	ip := uint32(0x0100007F)
	if m.IsDisabled(ip, 1) {
		t.Fatal("New IP blocked")
	}
	for i := 0; i < 4; i++ {
		m.AddAttempt(ip, 1, false)
	}
	if !m.IsDisabled(ip, 2) {
		t.Fatal("should block the other protocol")
	}
	if m.IsDisabled(ip, 1) {
		t.Fatal("blocked the same protocol")
	}
	ck.t = ck.t.Add(6 * time.Second)
	if m.IsDisabled(ip, 2) {
		t.Fatal("the block should expire in loginTimeout")
	}
	m.SetLimits(Limits{LoginTries: 0, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second})
	m.AddAttempt(ip, 1, false)
	if m.IsDisabled(ip, 2) {
		t.Fatal("loginTries 0 should stop blocking")
	}
	m.AddAttempt(0, 1, false)
	if len(m.logins) != 1 {
		t.Fatalf("entries = %d", len(m.logins))
	}
	// A success after retryTimeout resets the attempt count.
	m.SetLimits(DefaultLimits())
	ck.t = ck.t.Add(time.Minute)
	m.AddAttempt(ip, 1, true)
	if m.logins[ip].loginsAmount != 0 {
		t.Fatalf("count = %d", m.logins[ip].loginsAmount)
	}
}

func TestLoginHistoryRespectsLongWindows(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	cur := Limits{LoginTries: 1, RetryTimeout: 2 * time.Hour, LoginTimeout: 2 * time.Hour}
	m := NewManager(Options{Now: ck.now, LimitsFunc: func() Limits { return cur }})
	const blockedIP, retryIP = 1, 2
	m.AddAttempt(blockedIP, 1, false)
	m.AddAttempt(blockedIP, 1, false)
	m.AddAttempt(retryIP, 1, false)
	ck.t = ck.t.Add(61 * time.Minute)
	m.acceptConnection(3)
	if !m.IsDisabled(blockedIP, 2) {
		t.Error("the block of 2h vanished after 61 minutes")
	}
	if m.IsDisabled(blockedIP, 1) {
		t.Error("the same protocol should not be blocked")
	}
	m.AddAttempt(retryIP, 1, true)
	if !m.IsDisabled(retryIP, 2) {
		t.Error("success in retryTimeout did not accumulate with the failure of 61 minutes behind")
	}
	ck.t = ck.t.Add(59 * time.Minute)
	if m.IsDisabled(blockedIP, 2) {
		t.Error("the block should expire on the second exact of loginTimeout")
	}
}

func TestLoginHistoryCapacity(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	for ip := uint32(1); ip <= maxLoginIPs+1; ip++ {
		m.AddAttempt(ip, 1, false)
	}
	const newest = maxLoginIPs + 1
	m.AddAttempt(newest, 1, false)
	if len(m.logins) != maxLoginIPs || m.logins[newest] == nil || m.logins[newest].loginsAmount != 2 {
		t.Fatalf("expected %d entries and two attempts last of the IP", maxLoginIPs)
	}
}

func TestPurgeKeepsWhatCanStillBlock(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	a, b, c := uint32(1), uint32(2), uint32(3)
	m.acceptConnection(a)
	for i := 0; i < 12; i++ {
		m.acceptConnection(b)
	}
	m.acceptConnection(c)
	m.AddAttempt(a, 1, false)
	ck.t = ck.t.Add(2 * time.Hour)
	m.AddAttempt(9, 1, true)
	m.acceptConnection(8)
	if _, ok := m.connects[a]; ok {
		t.Fatal("a harmless old entry should have been discarded")
	}
	if _, ok := m.connects[b]; ok {
		t.Fatal("a stale high count should leave after an hour of silence")
	}
	if _, ok := m.logins[a]; !ok {
		t.Fatal("a login from 2h ago can still be queried after reload")
	}
	if !m.acceptConnection(b) {
		t.Fatal("b should be accepted once the stale count is gone")
	}
	ck.t = ck.t.Add(maxConfigLoginAge - 2*time.Hour)
	m.AddAttempt(9, 1, true)
	if _, ok := m.logins[a]; ok {
		t.Fatal("login should be discarded at the configured maximum")
	}
}

func TestPurgeDropsStaleConnectCounts(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	const staleN = 32
	const staleFirst = uint32(100)
	for ip := staleFirst; ip < staleFirst+staleN; ip++ {
		for i := 0; i < connectMax; i++ {
			if !m.acceptConnection(ip) {
				t.Fatalf("address %d connection %d refused", ip, i+1)
			}
		}
	}
	const blocked = uint32(1)
	purgeAt := ck.now().Add(2 * time.Hour)
	m.connects[blocked] = &connectBlock{
		startTime: ck.now().Add(-2 * time.Hour).UnixMilli(),
		count:     connectMax + 5,
		blockTime: purgeAt.Add(5 * time.Second).UnixMilli(),
	}
	if len(m.connects) != staleN+1 {
		t.Fatalf("entries = %d, want %d", len(m.connects), staleN+1)
	}
	ck.t = purgeAt
	const trigger = uint32(2)
	if !m.acceptConnection(trigger) {
		t.Fatal("trigger connection refused")
	}
	if len(m.connects) != 2 || m.connects[trigger] == nil || m.connects[blocked] == nil {
		t.Fatalf("entries after purge = %d, want the fresh address and the active block", len(m.connects))
	}
	for ip := staleFirst; ip < staleFirst+staleN; ip++ {
		if _, ok := m.connects[ip]; ok {
			t.Fatalf("stale address %d remained", ip)
		}
	}
	if m.acceptConnection(blocked) {
		t.Fatal("active block accepted")
	}
	if !m.acceptConnection(staleFirst) {
		t.Fatal("stale address still refused")
	}
	ck.t = ck.t.Add(purgeEvery)
	const fresh = uint32(3)
	if !m.acceptConnection(fresh) {
		t.Fatal("second trigger refused")
	}
	if _, ok := m.connects[blocked]; ok {
		t.Fatal("expired block stayed after the age limit")
	}
	if m.connects[trigger] == nil || m.connects[staleFirst] == nil || m.connects[fresh] == nil || len(m.connects) != 3 {
		t.Fatalf("entries = %d, want the three addresses that are still inside the age limit", len(m.connects))
	}
}

// fillConnects stores n tracked addresses starting at first, all last seen at
// the injected clock with no active block.
func fillConnects(m *Manager, first uint32, n int, lastSeen time.Time) {
	m.limMu.Lock()
	defer m.limMu.Unlock()
	for i := 0; i < n; i++ {
		m.connects[first+uint32(i)] = &connectBlock{startTime: lastSeen.UnixMilli(), count: 1}
	}
}

func connectCount(m *Manager) int {
	m.limMu.Lock()
	defer m.limMu.Unlock()
	return len(m.connects)
}

func TestAcceptConnectionTableCapacity(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	if !m.acceptConnection(1) {
		t.Fatal("first connection refused")
	}
	fillConnects(m, 2, maxConnectIPs-2, ck.now())
	last := uint32(maxConnectIPs + 10)
	if got := connectCount(m); got != maxConnectIPs-1 {
		t.Fatalf("entries = %d, want %d", got, maxConnectIPs-1)
	}
	if !m.acceptConnection(last) || connectCount(m) != maxConnectIPs {
		t.Fatalf("the address that fills the table was refused, entries = %d", connectCount(m))
	}
	first := m.connects[1]
	for _, ip := range []uint32{maxConnectIPs + 11, maxConnectIPs + 12, 0xFFFFFFFE} {
		if m.acceptConnection(ip) {
			t.Fatalf("new address %#x accepted at capacity", ip)
		}
		if _, ok := m.connects[ip]; ok {
			t.Fatalf("refused address %#x was inserted", ip)
		}
	}
	if connectCount(m) != maxConnectIPs || m.connects[1] != first || m.connects[last] == nil {
		t.Fatalf("a refusal changed the table, entries = %d", connectCount(m))
	}
	if !m.acceptConnection(1) || first.count != 2 {
		t.Fatalf("tracked address refused at capacity, count = %d", first.count)
	}
	if m.acceptConnection(0) {
		t.Fatal("IP 0 must stay refused")
	}
}

func TestAcceptConnectionKnownAddressKeepsItsBlockAtCapacity(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	const flooder = uint32(7)
	for i := 0; i <= connectMax; i++ {
		m.acceptConnection(flooder)
	}
	fillConnects(m, 100, maxConnectIPs-1, ck.now())
	if connectCount(m) != maxConnectIPs {
		t.Fatalf("entries = %d", connectCount(m))
	}
	ck.t = ck.t.Add(connectWindow + time.Millisecond)
	if m.acceptConnection(flooder) {
		t.Fatal("flooding address was not blocked at capacity")
	}
	ck.t = ck.t.Add(connectBlockTime / 2)
	if m.acceptConnection(flooder) {
		t.Fatal("block ended early at capacity")
	}
	if connectCount(m) != maxConnectIPs {
		t.Fatalf("a block check changed the table size to %d", connectCount(m))
	}
	ck.t = ck.t.Add(connectBlockTime)
	if !m.acceptConnection(flooder) {
		t.Fatal("block did not release at capacity")
	}
}

func TestAcceptConnectionPurgeReopensSlots(t *testing.T) {
	tests := []struct {
		name       string
		age        time.Duration // age of the filler entries at the attempt
		sincePurge time.Duration // time since the last purge at the attempt
		sinceSweep time.Duration // time since the last forced sweep, zero when none ran
		active     bool          // fillers carry an unexpired block
		accepted   bool
		entries    int
	}{
		{name: "purge not due and sweep too recent keeps stale entries", age: 2 * time.Hour, sincePurge: purgeEvery - time.Second, sinceSweep: fullSweepEvery - time.Second, entries: maxConnectIPs},
		{name: "purge not due, sweep due and entries stale", age: 2 * time.Hour, sincePurge: purgeEvery - time.Second, sinceSweep: fullSweepEvery, accepted: true, entries: 1},
		{name: "purge not due, first sweep and entries stale", age: 2 * time.Hour, sincePurge: purgeEvery - time.Second, accepted: true, entries: 1},
		{name: "sweep due but entries young", age: connectPurgeAge, sincePurge: purgeEvery - time.Second, sinceSweep: fullSweepEvery, entries: maxConnectIPs},
		{name: "purge due but entries young", age: connectPurgeAge, sincePurge: purgeEvery, entries: maxConnectIPs},
		{name: "purge due and entries stale", age: connectPurgeAge + time.Millisecond, sincePurge: purgeEvery, accepted: true, entries: 1},
		{name: "purge due but blocks active", age: 2 * time.Hour, sincePurge: purgeEvery, active: true, entries: maxConnectIPs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ck := &clock{time.Unix(1_700_000_000, 0)}
			m := NewManager(Options{Now: ck.now})
			m.limMu.Lock()
			m.lastPurge = ck.now().Add(-tt.sincePurge)
			if tt.sinceSweep != 0 {
				m.lastConnectSweep = ck.now().Add(-tt.sinceSweep)
			}
			m.limMu.Unlock()
			fillConnects(m, 100, maxConnectIPs, ck.now().Add(-tt.age))
			if tt.active {
				m.limMu.Lock()
				for _, it := range m.connects {
					it.blockTime = ck.now().Add(time.Second).UnixMilli()
				}
				m.limMu.Unlock()
			}
			if got := m.acceptConnection(1); got != tt.accepted {
				t.Fatalf("accepted = %v, want %v", got, tt.accepted)
			}
			if got := connectCount(m); got != tt.entries {
				t.Fatalf("entries = %d, want %d", got, tt.entries)
			}
			if _, ok := m.connects[1]; ok != tt.accepted {
				t.Fatalf("new address stored = %v, want %v", ok, tt.accepted)
			}
		})
	}
}

func TestAcceptConnectionFullTableSweepsOncePerMinute(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	m.limMu.Lock()
	m.lastPurge = ck.now()
	m.limMu.Unlock()
	fillConnects(m, 100, maxConnectIPs, ck.now())
	if m.acceptConnection(1) {
		t.Fatal("new address accepted while every entry is young")
	}
	// The entries age past the purge age right after the sweep that kept them.
	m.limMu.Lock()
	for _, it := range m.connects {
		it.startTime = ck.now().Add(-2 * connectPurgeAge).UnixMilli()
	}
	m.limMu.Unlock()
	ck.t = ck.t.Add(fullSweepEvery - time.Second)
	if m.acceptConnection(1) || connectCount(m) != maxConnectIPs {
		t.Fatal("a second sweep ran inside the spacing")
	}
	ck.t = ck.t.Add(time.Second)
	if !m.acceptConnection(1) || connectCount(m) != 1 {
		t.Fatalf("the sweep after the spacing did not reopen the table, entries = %d", connectCount(m))
	}
}

func TestAcceptConnectionFullTableWarnsOncePerMinute(t *testing.T) {
	logs := &syncBuf{}
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now, Log: textlog.New(textlog.Options{Console: logs})})
	m.limMu.Lock()
	m.lastPurge = ck.now()
	m.limMu.Unlock()
	fillConnects(m, 100, maxConnectIPs, ck.now())
	const marker = "The connection table is full"
	warnings := func() int { return strings.Count(logs.String(), marker) }
	refuse := func(n int) {
		for i := 0; i < n; i++ {
			if m.acceptConnection(1) {
				t.Fatal("new address accepted at capacity")
			}
		}
	}
	refuse(1)
	if warnings() != 1 || !strings.Contains(logs.String(), "(0 refused since the last warning)") {
		t.Fatalf("first refusal log: %q", logs.String())
	}
	refuse(4)
	ck.t = ck.t.Add(fullSweepEvery - time.Millisecond)
	refuse(1)
	if warnings() != 1 {
		t.Fatalf("a refusal inside the spacing logged again: %q", logs.String())
	}
	ck.t = ck.t.Add(time.Millisecond)
	refuse(1)
	if warnings() != 2 || !strings.Contains(logs.String(), "(5 refused since the last warning)") {
		t.Fatalf("refusal after the spacing: %q", logs.String())
	}
	if m.acceptConnection(100) != true {
		t.Fatal("a tracked address must not be refused by the full table")
	}
	if warnings() != 2 {
		t.Fatal("a tracked address produced the full-table warning")
	}
}

func TestAcceptConnectionCapacityIsHeldUnderConcurrency(t *testing.T) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	m.acceptConnection(1)
	const room, workers, perWorker = 1000, 8, 400
	fillConnects(m, 2, maxConnectIPs-1-room, ck.now())
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				if m.acceptConnection(uint32(1<<20 + w*perWorker + i)) {
					accepted.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != room || connectCount(m) != maxConnectIPs {
		t.Fatalf("accepted = %d, entries = %d, want %d and %d", accepted.Load(), connectCount(m), room, maxConnectIPs)
	}
}

func TestAcceptConnectionCapacityUsesForwardedAddress(t *testing.T) {
	svc := echo("e", nil)
	svc.ProxyProtocol = true
	m, addr := start(t, proxyOpts(nil), svc)
	known := uint32(7)<<24 | 0x000200C0
	fillConnects(m, 100, maxConnectIPs-1, m.now())
	m.limMu.Lock()
	m.connects[known] = &connectBlock{startTime: m.now().UnixMilli(), count: 1}
	m.limMu.Unlock()
	hello := frame([]byte{0x42, 'x'}, netmsg.SendFlags{})
	c := dial(t, addr)
	writeShield(t, c, append([]byte("PROXY TCP4 192.0.2.7 127.0.0.1 123 7171\r\n"), hello...))
	checkEcho(t, c, "e1:x")
	c = dial(t, addr)
	writeShield(t, c, append([]byte("PROXY TCP4 192.0.2.99 127.0.0.1 123 7171\r\n"), hello...))
	expectClosed(t, c)
	if connectCount(m) != maxConnectIPs {
		t.Fatalf("entries = %d, want %d", connectCount(m), maxConnectIPs)
	}
}

func TestIPString(t *testing.T) {
	if got := ipToUint32(net.IPv4(127, 0, 0, 1)); got != 0x0100007F {
		t.Fatalf("ipToUint32 = %#x", got)
	}
	if got := ipToUint32(net.ParseIP("::1")); got != 0 {
		t.Fatalf("IPv6 = %#x", got)
	}
	if got := IPString(0x0403_0201); got != "1.2.3.4" {
		t.Fatalf("IPString = %q", got)
	}
}

// r3777 ignores encrypted frames with an empty inner payload.
func TestEmptyPacketAfterXTEAIsIgnored(t *testing.T) {
	var calls atomic.Int32
	svc := Service{ID: 0x0A, SingleSocket: true, Checksum: true, Name: "game", New: func(c *Conn) Protocol {
		return &proto{
			onFirst: func(c *Conn, m *netmsg.NetworkMessage) { c.EnableChecksum(); c.EnableXTEA(testKey); reply(c, "ok") },
			onPacket: func(c *Conn, m *netmsg.NetworkMessage) {
				calls.Add(1)
				reply(c, "pkt:"+m.GetRaw())
			},
		}
	}}
	m, addr := start(t, loopbackOpts(nil), svc)
	cl := dial(t, addr)
	enc := netmsg.SendFlags{Checksum: true, Encrypt: true, Key: testKey}
	cl.Write(frame([]byte{0x0A, 1}, netmsg.SendFlags{Checksum: true}))
	readFrame(t, cl, enc)

	for i := 0; i < 3; i++ {
		cl.Write(frame(nil, enc))
	}
	cl.Write(frame([]byte("x"), enc))
	if got := readFrame(t, cl, enc); string(got) != "pkt:x" {
		t.Fatalf("reply = %q", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("ParsePacket ran %d times, expected 1 (only the packet with data)", calls.Load())
	}
	if m.Conns() != 1 {
		t.Fatalf("the session was closed: conns = %d", m.Conns())
	}
}

func TestReadLoopCopiesSurviveReuse(t *testing.T) {
	var first string
	res := make(chan [2]string, 1)
	svc := Service{ID: 0x42, Name: "k", New: func(c *Conn) Protocol {
		return &proto{
			onFirst: func(c *Conn, m *netmsg.NetworkMessage) {
				first = m.GetRaw()
			},
			onPacket: func(c *Conn, m *netmsg.NetworkMessage) {
				res <- [2]string{first, m.GetRaw()}
			},
		}
	}}
	_, addr := start(t, loopbackOpts(func(o *Options) { o.PoisonRecv = true }), svc)
	cl := dial(t, addr)
	large := strings.Repeat("world!", netmsg.DefaultSize/6+1)
	packets := append(frame([]byte("\x42hello"), netmsg.SendFlags{}), frame([]byte(large), netmsg.SendFlags{})...)
	if _, err := cl.Write(packets); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-res:
		if r != [2]string{"hello", large} {
			t.Fatalf("pipelined payloads differ: first=%d bytes, second=%d bytes", len(r[0]), len(r[1]))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the 2nd packet did not arrive")
	}
}

type addrConn struct {
	net.Conn
	local, remote net.Addr
}

func (c addrConn) LocalAddr() net.Addr  { return c.local }
func (c addrConn) RemoteAddr() net.Addr { return c.remote }

func TestLoopbackServiceFiltersBeforeFactory(t *testing.T) {
	local := &net.TCPAddr{IP: net.ParseIP("127.0.0.1")}
	otherLoopback := &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}
	external := &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}
	wildcard := &net.TCPAddr{IP: net.IPv4zero}
	for _, tc := range []struct {
		name              string
		local, remote     net.Addr
		shared, dedicated bool
	}{
		{"loopback", local, local, true, true},
		{"other loopback origin", local, otherLoopback, true, true},
		{"other loopback destination", otherLoopback, local, true, false},
		{"external destination", external, local, false, false},
		{"external origin", local, external, false, false},
		{"missing origin", local, nil, false, false},
		{"wildcard destination", wildcard, local, false, false},
		{"missing destination", nil, local, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, ids := range [][]byte{{0xFD}, {0xFD, 0x42}, {0x42, 0xFD}} {
				m := NewManager(Options{})
				var called, rejected int
				dedicated := len(ids) == 1
				p := &port{m: m, bindLoopback: dedicated}
				for _, id := range ids {
					p.services = append(p.services, Service{ID: id, LoopbackOnly: id == 0xFD,
						OnLoopbackRejected: func(*Conn) { rejected++ },
						New:                func(*Conn) Protocol { called++; return &proto{} }})
				}
				for _, op := range ids {
					c := newConn(m, addrConn{local: tc.local, remote: tc.remote}, p)
					packet := netmsg.NewNetworkMessage()
					packet.BodyBuffer()[0] = op
					packet.SetReceived(1)
					called, rejected = 0, 0
					want := op != 0xFD || dedicated && tc.dedicated || !dedicated && tc.shared
					if allowed := c.firstPacket(packet, false); allowed != want || (called == 1) != want || (rejected == 1) == want {
						t.Errorf("order % x opcode %02x: admitted %v factory %d rejection %d, wanted %v", ids, op, allowed, called, rejected, want)
					}
				}
			}
		})
	}
}

func TestAddLoopbackDoesNotBindWildcard(t *testing.T) {
	var bound netip.AddrPort
	m := NewManager(Options{BindOnlyGlobalAddress: true, Listen: func(addr netip.AddrPort) (net.Listener, error) {
		bound = addr
		return net.Listen("tcp4", "127.0.0.1:0")
	}})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	if err := m.AddLoopback(Service{ID: 0xFD}, 7175); err != nil {
		t.Fatal(err)
	}
	if got := bound.String(); got != "127.0.0.1:7175" {
		t.Fatalf("dedicated bind = %s", got)
	}
}

func BenchmarkAcceptConnectionSaturated(b *testing.B) {
	ck := &clock{time.Unix(1_700_000_000, 0)}
	m := NewManager(Options{Now: ck.now})
	m.acceptConnection(1)
	fillConnects(m, 2, maxConnectIPs-1, ck.now())
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if m.acceptConnection(uint32(maxConnectIPs + 1 + i&0xFFFF)) {
			b.Fatal("a new address was accepted at capacity")
		}
	}
}
