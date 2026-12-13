// SPDX-License-Identifier: GPL-3.0-or-later

// Register the service before binding so the first accept can route it.

package server

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/textlog"
)

// Protocol callbacks run on the reader. OnClose runs when the reader exits.
// The receive buffer is pooled. Copy any slices that outlive the callback.
type Protocol interface {
	// OnConnect runs before reads on a single-service socket.
	OnConnect(c *Conn)
	// OnRecvFirstMessage reads after the service ID and any checksum.
	OnRecvFirstMessage(c *Conn, msg *netmsg.NetworkMessage)
	// ParsePacket receives decrypted payloads.
	ParsePacket(c *Conn, msg *netmsg.NetworkMessage)
	OnClose(c *Conn)
}

// Service is one protocol bound to a port.
type Service struct {
	ID            uint8
	SingleSocket  bool // Create the sole protocol at accept time.
	Checksum      bool // Require a matching Adler checksum for selection.
	LoopbackOnly  bool // Require local TCP endpoints before New.
	ProxyProtocol bool // This service participates in PROXY admission on its port.
	// Admission classifies the service for an optional fence. Zero uses the
	// service name so the existing login, game and manager listeners stay fenced.
	Admission          AdmissionClass
	Name               string
	New                func(c *Conn) Protocol
	OnLoopbackRejected func(c *Conn) // Optional diagnostic before creating the protocol.
}

var (
	ErrNoPort    = errors.New("server: no port provided")
	ErrPortInUse = errors.New("server: port already used by another service")
	ErrStopped   = errors.New("server: stopped")
)

// Options configures listeners, deadlines, and admission. Zero durations receive the defaults in NewManager.
type Options struct {
	Log    *textlog.Logger
	Limits Limits
	// LimitsFunc takes precedence over Limits and is called with limMu held.
	// Its result may change on config reload. It must not call Manager methods.
	LimitsFunc            func() Limits
	BindOnlyGlobalAddress bool
	DeferAccept           bool // Bind during Add and wait for StartAccepting.
	// Listen defaults to net.Listen with tcp4.
	Listen func(addr netip.AddrPort) (net.Listener, error)
	Now    func() time.Time

	FirstPacketTimeout time.Duration // From accept through the first frame. Zero disables it.
	ReadTimeout        time.Duration // 30 s per read in r3777.
	WriteTimeout       time.Duration // 30 s per write in r3777.
	WriteQueue         int           // Frame queue capacity. r3777 uses a threshold of 100.
	ObserveWriteQueue  bool          // Keep a pointer-free ring of queued frame sizes. Send skips it when false.
	MaxConns           int           // Includes connections pending admission. Zero disables it.
	PoisonRecv         bool          // Overwrite receive buffers after callbacks in tests.
	StopGrace          time.Duration // r3777 shutdown grace period is 3 s.
	BindRetry          time.Duration // r3777 retries binding after 5 s.

	MaxPacketsPerSecond int32
	MaxConnectionsPerIP int32
	ProxyTrustedCIDRs   []netip.Prefix
}

func (o *Options) fill() {
	if o.Listen == nil {
		o.Listen = func(a netip.AddrPort) (net.Listener, error) { return net.Listen("tcp4", a.String()) }
	}
	if o.ReadTimeout <= 0 {
		o.ReadTimeout = 30 * time.Second
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = 30 * time.Second
	}
	if o.WriteQueue <= 0 {
		o.WriteQueue = 100
	}
	if o.StopGrace <= 0 {
		o.StopGrace = 3 * time.Second
	}
	if o.BindRetry <= 0 {
		o.BindRetry = 5 * time.Second
	}
	if o.Limits == (Limits{}) {
		o.Limits = DefaultLimits()
	}
}

type connectionReservation struct {
	nc    net.Conn
	proxy bool
}

// Manager accepts connections and tracks their goroutines until Stop.
type Manager struct {
	opts Options
	log  *textlog.Logger
	now  func() time.Time

	mu         sync.Mutex
	ports      map[uint16]*port
	conns      map[*Conn]struct{}
	connsByIP  map[uint32]int
	preambles  map[*connectionReservation]struct{}
	admissions map[*connectionReservation]struct{}
	stopping   bool
	wg         sync.WaitGroup
	done       chan struct{}

	acceptReady chan struct{}
	acceptOnce  sync.Once

	// noteCh wakes tests waiting on this manager. Counters below are per instance.
	noteMu       sync.Mutex
	noteCh       chan struct{}
	proxyReaders int
	acceptParked int

	stopFlag atomic.Bool // Lock-free shutdown check for Conn.Send.

	// queueOrigin is the fixed stamp base. Production stores a monotonic time.Now.
	// An injected clock stores the first stamped instant and is not sampled again here.
	queueOnce   sync.Once
	queueOrigin time.Time

	closes [closeProtoCount][closeReasonCount]atomic.Uint64 // Counted outside the game queue. Aged output can increment without a socket close.

	// Capacity refusals only. Shutdown leaves both totals unchanged.
	admissionRefused [admissionRefusedCount]atomic.Uint64

	limMu     sync.Mutex
	limits    Limits
	logins    map[uint32]*loginBlock
	connects  map[uint32]*connectBlock
	lastPurge time.Time
	// Full connect table: last forced sweep, last warning and refusals since it.
	lastConnectSweep time.Time
	fullNoticeAt     time.Time
	fullRefused      uint64
	rsaWarn          rsaWarnGate

	// fence is set only when the optional admission control socket is enabled.
	fence atomic.Pointer[admissionCtrl]
}

// NewManager copies the trusted proxy prefixes and fills default deadlines.
func NewManager(opts Options) *Manager {
	opts.fill()
	opts.ProxyTrustedCIDRs = slices.Clone(opts.ProxyTrustedCIDRs)
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	m := &Manager{
		opts: opts, log: opts.Log, now: now,
		ports:    map[uint16]*port{},
		conns:    map[*Conn]struct{}{},
		done:     make(chan struct{}),
		limits:   opts.Limits,
		logins:   map[uint32]*loginBlock{},
		connects: map[uint32]*connectBlock{},
		noteCh:   make(chan struct{}),
	}
	if opts.MaxConnectionsPerIP > 0 {
		m.connsByIP = make(map[uint32]int)
	}
	if len(opts.ProxyTrustedCIDRs) != 0 {
		m.preambles = make(map[*connectionReservation]struct{})
	}
	if opts.MaxConns > 0 {
		m.admissions = make(map[*connectionReservation]struct{})
	}
	if opts.DeferAccept {
		m.acceptReady = make(chan struct{})
	}
	return m
}

// queueStamp returns nanoseconds since this manager's fixed origin.
// Both arguments of a later age check use the same origin, so a backwards injected clock stays negative.
func (m *Manager) queueStamp(at time.Time) int64 {
	m.queueOnce.Do(func() {
		if m.opts.Now != nil {
			m.queueOrigin = at
		} else {
			m.queueOrigin = time.Now()
		}
	})
	return at.Sub(m.queueOrigin).Nanoseconds()
}

// Add binds the first service on a port. A single-socket service owns its port.
func (m *Manager) Add(svc Service, portNum uint16, ips []netip.Addr) error {
	return m.add(svc, portNum, ips, false)
}

// AddLoopback binds the service on the IPv4 loopback address only.
func (m *Manager) AddLoopback(svc Service, portNum uint16) error {
	svc.LoopbackOnly = true
	return m.add(svc, portNum, []netip.Addr{ipv4Loopback}, true)
}

var ipv4Loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})

func (m *Manager) add(svc Service, portNum uint16, ips []netip.Addr, bindLoopback bool) error {
	if portNum == 0 {
		m.log.Printf("> ERROR: No port provided for service %s, service disabled.\n", svc.Name)
		return ErrNoPort
	}
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		return ErrStopped
	}
	p, ok := m.ports[portNum]
	if !ok {
		p = &port{m: m, number: portNum, bindLoopback: bindLoopback, services: []Service{svc}, logError: true}
		m.wg.Add(1)
		m.ports[portNum] = p
		m.mu.Unlock()
		defer m.wg.Done()
		p.open(ips)
		return nil
	}
	m.mu.Unlock()
	if p.isSingleSocket() || svc.SingleSocket {
		m.log.Printf("> ERROR: %s and %s cannot use the same port (%d).\n", svc.Name, p.protocolNames(), portNum)
		return ErrPortInUse
	}
	p.addService(svc)
	return nil
}

// Ports lists bound port numbers in ascending order.
func (m *Manager) Ports() []uint16 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]uint16, 0, len(m.ports))
	for n := range m.ports {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Running reports that Stop has not yet cleared the ports.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.stopping && len(m.ports) > 0
}

// Addrs lists the local addresses of open listeners.
func (m *Manager) Addrs() []net.Addr {
	m.mu.Lock()
	ports := make([]*port, 0, len(m.ports))
	for _, p := range m.ports {
		ports = append(ports, p)
	}
	m.mu.Unlock()
	var out []net.Addr
	for _, p := range ports {
		p.mu.Lock()
		for _, ln := range p.listeners {
			out = append(out, ln.Addr())
		}
		p.mu.Unlock()
	}
	return out
}

// Conns counts accepted connections still tracked. Reservations waiting for the first frame are not included.
func (m *Manager) Conns() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.conns)
}

// StartAccepting releases listeners that were bound with DeferAccept. Further calls do nothing.
func (m *Manager) StartAccepting() {
	if m.acceptReady != nil {
		m.acceptOnce.Do(func() { close(m.acceptReady) })
	}
}

// Run waits for Stop and all tracked goroutines.
func (m *Manager) Run() { <-m.done }

// Wait blocks until Stop has finished every tracked goroutine.
func (m *Manager) Wait() { <-m.done }

// Stop prevents new sends and lets writers drain until StopGrace.
func (m *Manager) Stop() {
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		return
	}
	m.stopping = true
	m.stopFlag.Store(true)
	ports := m.ports
	m.ports = nil
	conns := make([]*Conn, 0, len(m.conns))
	for c := range m.conns {
		conns = append(conns, c)
	}
	pending := make([]net.Conn, 0, len(m.preambles)+len(m.admissions))
	for reservation := range m.preambles {
		pending = append(pending, reservation.nc)
	}
	for reservation := range m.admissions {
		pending = append(pending, reservation.nc)
	}
	m.mu.Unlock()

	// Drop the control socket after releasing mu. Its accept loop may still be
	// inside createConnection, which needs the same lock.
	m.closeAdmission()

	for _, nc := range pending {
		_ = nc.Close()
	}
	for _, p := range ports {
		p.shutdown()
	}
	m.StartAccepting() // Release deferred accepts after publishing stopFlag.
	for _, c := range conns {
		c.recordReason(CloseServerStop)
		c.Close()
	}
	go func() {
		t := time.AfterFunc(m.opts.StopGrace, m.abortAll)
		m.wg.Wait()
		t.Stop()
		close(m.done)
	}()
}

func (m *Manager) abortAll() {
	m.mu.Lock()
	conns := make([]*Conn, 0, len(m.conns))
	for c := range m.conns {
		conns = append(conns, c)
	}
	m.mu.Unlock()
	for _, c := range conns {
		c.recordReason(CloseServerStop)
		c.Abort()
	}
}

func (m *Manager) reserveConnection(nc net.Conn, proxy bool) *connectionReservation {
	m.mu.Lock()
	defer m.mu.Unlock()
	overMax := m.opts.MaxConns > 0 && len(m.conns)+len(m.preambles)+len(m.admissions) >= m.opts.MaxConns
	if m.stopping || overMax {
		if overMax && !m.stopping {
			m.admissionRefused[admissionRefusedMaxConns].Add(1)
		}
		return nil
	}
	if proxy && len(m.preambles) >= proxyPending {
		return nil
	}
	reservation := &connectionReservation{nc: nc, proxy: proxy}
	if proxy {
		m.preambles[reservation] = struct{}{}
		m.wg.Add(1)
		m.beginProxyReader()
	} else {
		m.admissions[reservation] = struct{}{}
	}
	return reservation
}

// beginProxyReader counts a PROXY reader on this manager.
// The matching end runs when rejectConnection or admission releases the slot.
func (m *Manager) beginProxyReader() {
	m.noteMu.Lock()
	m.proxyReaders++
	m.wakeNoteLocked()
	m.noteMu.Unlock()
}

// endProxyReader records that a PROXY reader has released its slot.
// rejectConnection reaches the release before the reader returns.
func (m *Manager) endProxyReader() {
	m.noteMu.Lock()
	if m.proxyReaders > 0 {
		m.proxyReaders--
	}
	m.wakeNoteLocked()
	m.noteMu.Unlock()
}

// noteAcceptParked publishes that a deferred accept loop is waiting.
func (m *Manager) noteAcceptParked() {
	m.noteMu.Lock()
	m.acceptParked++
	m.wakeNoteLocked()
	m.noteMu.Unlock()
}

// wakeNoteLocked closes the current wake channel. The caller holds noteMu.
func (m *Manager) wakeNoteLocked() {
	ch := m.noteCh
	m.noteCh = make(chan struct{})
	close(ch)
}

func (m *Manager) rejectConnection(nc net.Conn, reservation *connectionReservation) {
	_ = nc.Close()
	if reservation != nil {
		m.mu.Lock()
		m.releaseReservationLocked(reservation)
		m.mu.Unlock()
	}
}

func (m *Manager) releaseReservationLocked(reservation *connectionReservation) {
	if reservation.proxy {
		delete(m.preambles, reservation)
		m.endProxyReader()
	} else {
		delete(m.admissions, reservation)
	}
}

func (m *Manager) createConnection(nc net.Conn, p *port, firstDeadline time.Time, reservation *connectionReservation) *Conn {
	ip := addrToUint32(effectiveAddr(nc))
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || (m.opts.MaxConns > 0 && reservation == nil) {
		return nil
	}
	if m.connsByIP != nil {
		if m.connsByIP[ip] >= int(m.opts.MaxConnectionsPerIP) {
			m.admissionRefused[admissionRefusedPerIP].Add(1)
			return nil
		}
		m.connsByIP[ip]++
	}
	c := newConn(m, nc, p)
	c.firstDeadline = firstDeadline
	if reservation != nil {
		// Transfer the slot while holding the lock so it cannot be reused between stages.
		m.releaseReservationLocked(reservation)
	}
	m.conns[c] = struct{}{}
	m.wg.Add(2) // Reserve both goroutines before starting the connection.
	return c
}

func (m *Manager) removeConn(c *Conn) {
	m.mu.Lock()
	if _, ok := m.conns[c]; ok {
		delete(m.conns, c)
		if count := m.connsByIP[c.ip]; count > 1 {
			m.connsByIP[c.ip] = count - 1
		} else {
			delete(m.connsByIP, c.ip)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) goTracked(fn func()) bool {
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		return false
	}
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		fn()
	}()
	return true
}

type port struct {
	m            *Manager
	number       uint16
	bindLoopback bool

	mu           sync.RWMutex
	services     []Service
	listeners    []net.Listener
	timers       []*time.Timer
	pendingStart bool
	logError     bool
	down         bool
}

func (p *port) svcs() []Service {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.services
}

func (p *port) addService(svc Service) {
	p.mu.Lock()
	// Copy the slice so active readers can keep using the previous snapshot.
	p.services = append(append([]Service(nil), p.services...), svc)
	p.mu.Unlock()
}

func (p *port) isSingleSocket() bool {
	s := p.svcs()
	return len(s) > 0 && s[0].SingleSocket
}

func (p *port) protocolNames() string {
	s := p.svcs()
	names := make([]string, len(s))
	for i := range s {
		names[i] = s[i].Name
	}
	return strings.Join(names, ", ")
}

func (p *port) makeService(checksum bool, msg *netmsg.NetworkMessage) *Service {
	id := msg.GetU8()
	s := p.svcs()
	for i := range s {
		if s[i].ID == id && ((checksum && s[i].Checksum) || !s[i].Checksum) {
			return &s[i]
		}
	}
	return nil
}

func (p *port) open(ips []netip.Addr) {
	bindGlobal := p.m.opts.BindOnlyGlobalAddress && !p.bindLoopback
	p.mu.Lock()
	p.pendingStart = false
	p.mu.Unlock()
	for _, ip := range ips {
		if p.bindLoopback {
			ip = ipv4Loopback
		} else if bindGlobal {
			ip = netip.IPv4Unspecified()
		}
		if err := p.listenOn(ip); err != nil {
			p.mu.Lock()
			first := p.logError
			p.logError = false
			p.mu.Unlock()
			if first {
				p.m.log.Log("ServicePort::open", textlog.LogTypeError, err.Error(), "NETWORK")
			}
			p.scheduleRetry(ip)
		}
		if bindGlobal {
			break
		}
	}
}

func (p *port) listenOn(ip netip.Addr) error {
	ln, err := p.m.opts.Listen(netip.AddrPortFrom(ip, p.number))
	if err != nil {
		return err
	}
	p.mu.Lock()
	if p.down {
		p.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	p.listeners = append(p.listeners, ln)
	p.logError = true
	p.mu.Unlock()
	if !p.m.goTracked(func() { p.acceptLoop(ln) }) {
		_ = ln.Close()
	}
	return nil
}

func (p *port) scheduleRetry(ip netip.Addr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		return
	}
	p.pendingStart = true
	var timer *time.Timer
	timer = time.AfterFunc(p.m.opts.BindRetry, func() {
		p.mu.Lock()
		if i := slices.Index(p.timers, timer); i >= 0 {
			p.timers = slices.Delete(p.timers, i, i+1)
		}
		p.mu.Unlock()
		// Track the retry before Listen so Wait includes a late bind.
		p.m.goTracked(func() { p.open([]netip.Addr{ip}) })
	})
	p.timers = append(p.timers, timer)
}

func (p *port) close() {
	p.mu.Lock()
	lns := p.listeners
	p.listeners = nil
	p.mu.Unlock()
	for _, ln := range lns {
		_ = ln.Close()
	}
}

func (p *port) shutdown() {
	p.mu.Lock()
	p.down = true
	for _, t := range p.timers {
		t.Stop()
	}
	p.timers = nil
	p.mu.Unlock()
	p.close()
}

func transientAccept(err error) bool {
	var ne net.Error
	return transientAcceptErrno(err) || (errors.As(err, &ne) && ne.Timeout())
}

func (p *port) acceptLoop(ln net.Listener) {
	if ready := p.m.acceptReady; ready != nil {
		// The listener is already stored. Publish the park before receiving.
		p.m.noteAcceptParked()
		<-ready
		if p.m.stopFlag.Load() {
			return
		}
	}
	var retryDelay time.Duration
	for {
		nc, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if transientAccept(err) {
				if retryDelay == 0 {
					p.m.log.Log("ServicePort::accept", textlog.LogTypeWarning, err.Error(), "NETWORK")
					retryDelay = 5 * time.Millisecond
				} else {
					retryDelay = min(2*retryDelay, time.Second)
				}
				time.Sleep(retryDelay)
				if p.m.stopFlag.Load() {
					return
				}
				continue
			}
			// Rebind after 5 s on a listener failure.
			addr := netip.IPv4Unspecified()
			if ta, ok := ln.Addr().(*net.TCPAddr); ok {
				if a, ok := netip.AddrFromSlice(ta.IP); ok {
					addr = a.Unmap()
				}
			}
			p.close()
			p.mu.Lock()
			already := p.pendingStart
			p.mu.Unlock()
			if !already {
				p.scheduleRetry(addr)
			}
			return
		}
		retryDelay = 0
		var firstDeadline time.Time
		if timeout := p.m.opts.FirstPacketTimeout; timeout > 0 {
			firstDeadline = time.Now().Add(timeout)
		}
		p.handle(nc, firstDeadline)
	}
}

func (p *port) handle(nc net.Conn, firstDeadline time.Time) {
	m := p.m
	if len(m.opts.ProxyTrustedCIDRs) != 0 && !p.bindLoopback &&
		slices.ContainsFunc(p.svcs(), func(s Service) bool { return s.ProxyProtocol }) {
		if !m.startProxy(p, nc, firstDeadline) {
			_ = nc.Close()
		}
		return
	}
	var reservation *connectionReservation
	if m.opts.MaxConns > 0 {
		reservation = m.reserveConnection(nc, false)
		if reservation == nil {
			_ = nc.Close()
			return
		}
	}
	if !p.admit(nc, firstDeadline, reservation) {
		m.rejectConnection(nc, reservation)
	}
}

func (p *port) admit(nc net.Conn, firstDeadline time.Time, reservation *connectionReservation) bool {
	m := p.m
	if !firstDeadline.IsZero() && !time.Now().Before(firstDeadline) {
		return false
	}
	if !m.acceptConnection(addrToUint32(effectiveAddr(nc))) {
		return false
	}
	return p.launch(nc, firstDeadline, reservation, false, AdmissionUnspecified, grantKey{})
}

// admitPrivate starts a credentialed stream without the public connection bucket.
// A false result leaves the socket with the caller.
func (p *port) admitPrivate(nc net.Conn, class AdmissionClass, lease grantKey) bool {
	m := p.m
	var firstDeadline time.Time
	if timeout := m.opts.FirstPacketTimeout; timeout > 0 {
		firstDeadline = m.now().Add(timeout)
	}
	if !firstDeadline.IsZero() && !m.now().Before(firstDeadline) {
		return false
	}
	var reservation *connectionReservation
	if m.opts.MaxConns > 0 {
		reservation = m.reserveConnection(nc, false)
		if reservation == nil {
			return false
		}
	}
	if p.launch(nc, firstDeadline, reservation, true, class, lease) {
		return true
	}
	m.rejectConnection(nc, reservation)
	return true
}

func (p *port) launch(nc net.Conn, firstDeadline time.Time, reservation *connectionReservation, private bool, class AdmissionClass, lease grantKey) bool {
	m := p.m
	c := m.createConnection(nc, p, firstDeadline, reservation)
	if c == nil {
		return false
	}
	if !m.trackAdmission(c, private, class, lease) {
		c.start()
		c.Abort()
		return true
	}
	svcs := p.svcs()
	if len(svcs) > 0 && svcs[0].SingleSocket {
		if proto := c.newProtocol(&svcs[0]); proto != nil {
			c.handle(proto)
			return true
		}
		c.start() // Start both tracked goroutines so they can close the connection.
		c.Abort()
		return true
	}
	c.start()
	return true
}
