// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const admissionMax = 4 << 10

// AdmissionClass tells the optional fence how to treat a service.
type AdmissionClass uint8

const (
	// AdmissionUnspecified selects the class from the service name.
	AdmissionUnspecified AdmissionClass = iota
	// AdmissionExempt is ignored by the fence.
	AdmissionExempt
	// AdmissionLogin is the fenced login service.
	AdmissionLogin
	// AdmissionGame is the fenced game service.
	AdmissionGame
	// AdmissionManager is the fenced manager service.
	AdmissionManager
)

// AdmissionCommand is one control request after the socket checks. Mutations carry the instance identity.
// State ignores boot and numbers. OnlineKnown false means Online was not read, so zero is not an empty world.
type AdmissionCommand struct {
	Op          string
	Boot        string
	Epoch       uint64
	Lease       uint64
	TTL         time.Duration
	Online      uint64
	OnlineKnown bool
}

// AdmissionDecision is the fence observed for that command. OK is false when success must not be reported.
// PublicDrain is ordinary sessions. ProbeDrain is the private grant: pending, drained, or failed, and pending while a probe session, ticket, or cleanup remains.
type AdmissionDecision struct {
	V           uint8
	Boot        string
	Epoch       uint64
	Lease       uint64
	State       string
	PublicDrain string
	ProbeDrain  string
	Established uint64
	OK          bool
	Err         error
}

// AdmissionOutcome is the effect of one ticket.
// The zero value declares no effect. Persistent without Committed is an
// unfinished save and outranks a commit. Indeterminate keeps the drain failed
// and outranks any earlier effect.
type AdmissionOutcome struct {
	Committed     bool
	Indeterminate bool
	Persistent    bool
}

// AdmissionGate is the game-queue fence. Each call runs on that queue.
// The socket side waits outside it. SetCleanup runs on the queue and must
// only schedule work; the server closes listeners after it returns.
// Finish may run more than once for one ticket. A later call does not replace
// a more severe outcome: the worse effect stays in force.
type AdmissionGate interface {
	Apply(cmd AdmissionCommand) AdmissionDecision
	OpenTicket(private bool) (uint64, error)
	Classify(id uint64, class AdmissionClass) error
	Finish(id uint64, outcome AdmissionOutcome) error
	Current(id uint64) bool
	Published(id uint64) bool
	ConfirmCleanup(boot string, epoch, lease uint64) error
	NoteListeners(boot string, epoch, lease uint64, n int) error
	SetCleanup(fn func(boot string, epoch, lease uint64))
}

var (
	errAdmissionControl = errors.New("admission control")
	errAdmissionRequest = errors.New("admission control request is invalid")
)

// EnableAdmissionControl listens on an absolute directory socket.
// An empty path leaves the fence off. Other systems refuse a path.
func (m *Manager) EnableAdmissionControl(path string, gate AdmissionGate) error {
	if path == "" {
		return nil
	}
	return m.enableAdmissionControl(path, gate)
}

// ExpireAdmission closes the private listeners when this grant is still current
// and both deadlines have passed. A newer grant is left in place.
// Expiry always runs on a tracked goroutine before revoke, so Apply never runs
// on the caller, including when the caller is the game queue.
func (m *Manager) ExpireAdmission(boot string, epoch, lease uint64, deadline time.Time) {
	a := m.admission()
	if a == nil || boot == "" || lease == 0 || deadline.IsZero() {
		return
	}
	m.goTracked(func() { a.expireWaiting(boot, epoch, lease, deadline) })
}

func (a *admissionCtrl) expireWaiting(boot string, epoch, lease uint64, deadline time.Time) {
	a.cmdMu.Lock()
	defer a.cmdMu.Unlock()
	a.expire(boot, epoch, lease, deadline)
}

func (a *admissionCtrl) expire(boot string, epoch, lease uint64, deadline time.Time) {
	id := grantKey{boot: boot, epoch: epoch, lease: lease}
	a.mu.Lock()
	current := a.grant
	stored := a.deadline
	now := a.now()
	a.mu.Unlock()
	if current != id || now.Before(deadline) || now.Before(stored) {
		return
	}
	_ = a.gate.Apply(AdmissionCommand{Op: "revoke", Boot: boot, Epoch: epoch, Lease: lease})
}

// FinishAdmission reports the attempt's effect.
// A later call still reaches the fence when it outranks the effect already sent.
// Closing the stream does not count as a committed effect.
func (c *Conn) FinishAdmission(outcome AdmissionOutcome) {
	if c == nil || c.m == nil {
		return
	}
	if a := c.m.admission(); a != nil {
		a.finish(c, outcome)
	}
}

// AdmissionCurrent reports whether this attempt may still publish or replace a session.
// An enabled fence that has not ticketed the connection returns false.
func (c *Conn) AdmissionCurrent() bool {
	if c == nil || c.m == nil {
		return false
	}
	a := c.m.admission()
	if a == nil {
		return true
	}
	return a.current(c)
}

func (s Service) admissionClass() AdmissionClass {
	if s.Admission != AdmissionUnspecified {
		return s.Admission
	}
	switch s.Name {
	case "login protocol", "old login protocol":
		return AdmissionLogin
	case "game protocol", "old game protocol":
		return AdmissionGame
	case "manager protocol":
		return AdmissionManager
	default:
		return AdmissionExempt
	}
}

func fencedClass(class AdmissionClass) bool {
	return class == AdmissionLogin || class == AdmissionGame || class == AdmissionManager
}

type grantKey struct {
	boot  string
	epoch uint64
	lease uint64
}

type boundSocket struct {
	path  string
	ino   uint64
	class AdmissionClass
	lease grantKey // published with a.owned; a late receive must not join a later grant
	ln    net.Listener
	done  chan struct{}
	once  sync.Once
}

func (s *boundSocket) releaseOnce(a *admissionCtrl) {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.ln != nil {
			_ = s.ln.Close()
		}
		if s.done != nil {
			<-s.done
		}
		if a.remove != nil {
			a.remove(s.path, s.ino)
			return
		}
		removeOwnedSocket(s.path, s.ino)
	})
}

type liveAdmit struct {
	id       uint64
	class    AdmissionClass
	private  bool
	identity grantKey
	done     bool
}

type admissionCtrl struct {
	m    *Manager
	gate AdmissionGate
	dir  string
	now  func() time.Time

	// peerHook replaces the kernel credential check when set.
	// Accept reads it without the controller lock.
	peerHook atomic.Pointer[peerFn]
	bind     func(path string, class AdmissionClass) (*boundSocket, error)
	remove   func(path string, ino uint64)

	cmdMu     sync.Mutex
	mu        sync.Mutex
	grant     grantKey
	deadline  time.Time
	owned     []*boundSocket
	loginPort *port
	gamePort  *port
	byConn    map[*Conn]*liveAdmit
	streams   map[grantKey]map[*Conn]struct{}
	ingress   atomic.Int32
	control   *boundSocket
}

func newAdmission(m *Manager, gate AdmissionGate) *admissionCtrl {
	now := m.now
	if now == nil {
		now = time.Now
	}
	return &admissionCtrl{
		m: m, gate: gate, now: now,
		byConn:  map[*Conn]*liveAdmit{},
		streams: map[grantKey]map[*Conn]struct{}{},
	}
}

func (m *Manager) admission() *admissionCtrl { return m.fence.Load() }

func (m *Manager) closeAdmission() {
	if a := m.admission(); a != nil {
		a.shutdown()
	}
}

func (m *Manager) finishAdmission(c *Conn) {
	if a := m.admission(); a != nil {
		a.finish(c, AdmissionOutcome{})
	}
}

func (m *Manager) trackAdmission(c *Conn, private bool, class AdmissionClass, lease grantKey) bool {
	a := m.admission()
	if a == nil {
		return true
	}
	return a.track(c, private, class, lease)
}

func (a *admissionCtrl) shutdown() {
	if a.control != nil {
		a.control.releaseOnce(a)
	}
	a.mu.Lock()
	socks := a.owned
	a.owned = nil
	a.grant = grantKey{}
	a.loginPort = nil
	a.gamePort = nil
	streams := a.streams
	a.streams = map[grantKey]map[*Conn]struct{}{}
	a.mu.Unlock()
	for _, sock := range socks {
		sock.releaseOnce(a)
	}
	for _, set := range streams {
		for c := range set {
			c.Abort()
		}
	}
}

func (a *admissionCtrl) scheduleCleanup(boot string, epoch, lease uint64) {
	if !a.m.goTracked(func() { a.cleanup(boot, epoch, lease) }) {
		a.cleanup(boot, epoch, lease)
	}
}

func (a *admissionCtrl) cleanup(boot string, epoch, lease uint64) {
	id := grantKey{boot: boot, epoch: epoch, lease: lease}
	a.mu.Lock()
	var socks []*boundSocket
	if a.grant == id {
		socks = a.owned
		a.owned = nil
		a.grant = grantKey{}
		a.deadline = time.Time{}
		a.loginPort = nil
		a.gamePort = nil
	}
	var streams []*Conn
	if set := a.streams[id]; set != nil {
		for c := range set {
			streams = append(streams, c)
		}
		delete(a.streams, id)
	}
	a.mu.Unlock()
	for _, sock := range socks {
		sock.releaseOnce(a)
	}
	for _, c := range streams {
		c.Abort()
	}
	if err := a.gate.ConfirmCleanup(boot, epoch, lease); err != nil {
		a.m.log.Printf("[Warning - admission] cleanup: %s\n", err.Error())
	}
}

func (a *admissionCtrl) serveControl() {
	if a.control == nil || a.control.ln == nil {
		return
	}
	for {
		c, err := a.control.ln.Accept()
		if err != nil {
			return
		}
		// Credential check stays on the accept goroutine, before a reply exists.
		if !a.peerAllowed(c) {
			_ = c.Close()
			continue
		}
		if !a.m.goTracked(func() { a.serveConn(c) }) {
			_ = c.Close()
		}
	}
}

func (a *admissionCtrl) serveConn(c net.Conn) {
	defer c.Close()
	// Wide guard only. The grant deadline uses the injected clock.
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	req, err := readAdmission(c)
	if err != nil {
		writeAdmissionReject(c)
		return
	}
	a.cmdMu.Lock()
	decision, ok := a.execute(req)
	a.cmdMu.Unlock()
	if !ok {
		writeAdmissionReject(c)
		return
	}
	writeAdmission(c, decision)
}

type admissionRequest struct {
	V     uint8  `json:"v"`
	Op    string `json:"op"`
	Boot  string `json:"boot"`
	Epoch uint64 `json:"epoch"`
	Lease uint64 `json:"lease"`
	TTL   uint32 `json:"ttl_ms"`
}

type admissionReply struct {
	V           uint8  `json:"v"`
	Boot        string `json:"boot"`
	Epoch       uint64 `json:"epoch"`
	Lease       uint64 `json:"lease"`
	State       string `json:"state"`
	PublicDrain string `json:"public_drain"`
	ProbeDrain  string `json:"probe_drain"`
	Established uint64 `json:"established"`
}

func readAdmission(r io.Reader) (admissionRequest, error) {
	buf := make([]byte, 0, 128)
	tmp := make([]byte, 1)
	// Read the whole line. Stopping at the cap would leave the tail unread and
	// the rejection could not be written until that write finished.
	overflow := false
	for {
		if _, err := io.ReadFull(r, tmp); err != nil {
			return admissionRequest{}, err
		}
		if tmp[0] == '\n' {
			break
		}
		if len(buf) >= admissionMax {
			overflow = true
			continue
		}
		buf = append(buf, tmp[0])
	}
	if overflow || len(buf) == 0 {
		return admissionRequest{}, errAdmissionRequest
	}
	dec := json.NewDecoder(bytes.NewReader(buf))
	dec.DisallowUnknownFields()
	var req admissionRequest
	if err := dec.Decode(&req); err != nil {
		return admissionRequest{}, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return admissionRequest{}, errAdmissionRequest
	}
	return req, nil
}

func writeAdmissionReject(w io.Writer) {
	_, _ = io.WriteString(w, "{\"v\":1,\"error\":\"rejected\"}\n")
}

func writeAdmission(w io.Writer, d AdmissionDecision) {
	body, err := json.Marshal(admissionReply{
		V: d.V, Boot: d.Boot, Epoch: d.Epoch, Lease: d.Lease, State: d.State,
		PublicDrain: d.PublicDrain, ProbeDrain: d.ProbeDrain, Established: d.Established,
	})
	if err != nil || len(body) > admissionMax {
		writeAdmissionReject(w)
		return
	}
	_, _ = w.Write(append(body, '\n'))
}

func (a *admissionCtrl) execute(req admissionRequest) (AdmissionDecision, bool) {
	if req.V != 1 {
		return AdmissionDecision{}, false
	}
	switch req.Op {
	case "state":
		if req.Boot != "" || req.Epoch != 0 || req.Lease != 0 || req.TTL != 0 {
			return AdmissionDecision{}, false
		}
	case "close", "grant", "revoke", "open":
		if req.Boot == "" {
			return AdmissionDecision{}, false
		}
	default:
		return AdmissionDecision{}, false
	}
	if req.Op == "grant" {
		return a.grantSockets(req)
	}
	decision := a.gate.Apply(requestCommand(req))
	// A revoke without a fault returns the observed state even when it is not a success.
	accept := decision.State != "" && decision.Err == nil && (decision.OK || req.Op == "revoke")
	if !accept {
		if decision.Err != nil {
			a.m.log.Printf("[Warning - admission] %s: %s\n", req.Op, decision.Err.Error())
		}
		return AdmissionDecision{}, false
	}
	if req.Op == "close" {
		a.abortUnpublished()
	}
	return decision, true
}

func requestCommand(req admissionRequest) AdmissionCommand {
	return AdmissionCommand{
		Op: req.Op, Boot: req.Boot, Epoch: req.Epoch, Lease: req.Lease,
		TTL: time.Duration(req.TTL) * time.Millisecond,
	}
}

func (a *admissionCtrl) grantSockets(req admissionRequest) (AdmissionDecision, bool) {
	if req.Lease == 0 || req.TTL < 1 || req.TTL > 60000 {
		return AdmissionDecision{}, false
	}
	if len(a.m.servicesFor(AdmissionLogin)) == 0 || len(a.m.servicesFor(AdmissionGame)) == 0 {
		return AdmissionDecision{}, false
	}
	login, game, err := a.openPair()
	if err != nil {
		a.m.log.Printf("[Warning - admission] grant sockets: %s\n", err.Error())
		return AdmissionDecision{}, false
	}
	decision := a.gate.Apply(requestCommand(req))
	if !decision.OK || decision.State == "" {
		login.releaseOnce(a)
		game.releaseOnce(a)
		if decision.Err != nil {
			a.m.log.Printf("[Warning - admission] grant: %s\n", decision.Err.Error())
		}
		return AdmissionDecision{}, false
	}
	id := grantKey{boot: req.Boot, epoch: req.Epoch, lease: req.Lease}
	ports := a.privatePorts()
	a.mu.Lock()
	if a.m.stopFlag.Load() {
		a.mu.Unlock()
		login.releaseOnce(a)
		game.releaseOnce(a)
		return AdmissionDecision{}, false
	}
	login.lease = id
	game.lease = id
	a.grant = id
	a.deadline = a.now().Add(time.Duration(req.TTL) * time.Millisecond)
	a.owned = []*boundSocket{login, game}
	a.loginPort = ports[AdmissionLogin]
	a.gamePort = ports[AdmissionGame]
	a.mu.Unlock()
	if err := a.gate.NoteListeners(id.boot, id.epoch, id.lease, 2); err != nil {
		a.m.log.Printf("[Warning - admission] listeners: %s\n", err.Error())
	}
	return decision, true
}

func (a *admissionCtrl) openPair() (login, game *boundSocket, err error) {
	login, err = a.listen(filepath.Join(a.dir, "l.sock"), AdmissionLogin)
	if err != nil {
		return nil, nil, err
	}
	a.startIngress(login)
	game, err = a.listen(filepath.Join(a.dir, "g.sock"), AdmissionGame)
	if err != nil {
		login.releaseOnce(a)
		return nil, nil, err
	}
	a.startIngress(game)
	return login, game, nil
}

func (a *admissionCtrl) listen(path string, class AdmissionClass) (*boundSocket, error) {
	if a.bind != nil {
		return a.bind(path, class)
	}
	return bindOwnedSocket(path, class)
}

func (a *admissionCtrl) startIngress(sock *boundSocket) {
	if sock == nil || sock.done != nil || sock.ln == nil {
		return
	}
	sock.done = make(chan struct{})
	a.ingress.Add(1)
	go func() {
		defer close(sock.done)
		defer a.ingress.Add(-1)
		for {
			c, err := sock.ln.Accept()
			if err != nil {
				return
			}
			// done closes with Accept. The ticket runs on the manager wait
			// group, so Stop can return while the gate is still opening it.
			// A manager that is already stopping closes the stream here.
			if !a.m.goTracked(func() { a.receive(c, sock) }) {
				_ = c.Close()
			}
		}
	}()
}

func (a *admissionCtrl) receive(c net.Conn, sock *boundSocket) {
	if !a.peerAllowed(c) {
		_ = c.Close()
		return
	}
	p, lease, ok := a.ingressTarget(sock)
	if !ok {
		_ = c.Close()
		return
	}
	wrapped := &privateConn{Conn: c, remote: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}
	if !p.admitPrivate(wrapped, sock.class, lease) {
		_ = c.Close()
	}
}

type peerFn func(net.Conn) bool

func (a *admissionCtrl) setPeerHook(fn peerFn) {
	if fn == nil {
		a.peerHook.Store(nil)
		return
	}
	a.peerHook.Store(&fn)
}

func (a *admissionCtrl) peerAllowed(c net.Conn) bool {
	if fn := a.peerHook.Load(); fn != nil {
		return (*fn)(c)
	}
	return allowPeerOS(c)
}

func (a *admissionCtrl) ingressTarget(sock *boundSocket) (*port, grantKey, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if sock == nil || sock.lease != a.grant || !a.grantOpen() {
		return nil, grantKey{}, false
	}
	var p *port
	switch sock.class {
	case AdmissionLogin:
		p = a.loginPort
	case AdmissionGame:
		p = a.gamePort
	}
	if p == nil {
		return nil, grantKey{}, false
	}
	return p, sock.lease, true
}

func (a *admissionCtrl) privatePorts() map[AdmissionClass]*port {
	out := map[AdmissionClass]*port{}
	if svcs := singleOrAll(a.m.servicesFor(AdmissionLogin)); len(svcs) > 0 {
		out[AdmissionLogin] = &port{m: a.m, services: svcs}
	}
	if svcs := singleOrAll(a.m.servicesFor(AdmissionGame)); len(svcs) > 0 {
		out[AdmissionGame] = &port{m: a.m, services: svcs}
	}
	return out
}

func (m *Manager) servicesFor(class AdmissionClass) []Service {
	m.mu.Lock()
	nums := make([]uint16, 0, len(m.ports))
	for n := range m.ports {
		nums = append(nums, n)
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	ports := make([]*port, len(nums))
	for i, n := range nums {
		ports[i] = m.ports[n]
	}
	m.mu.Unlock()
	var out []Service
	for _, p := range ports {
		for _, svc := range p.svcs() {
			if svc.admissionClass() == class {
				out = append(out, svc)
			}
		}
	}
	return out
}

func singleOrAll(svcs []Service) []Service {
	for _, svc := range svcs {
		if svc.SingleSocket {
			return []Service{svc}
		}
	}
	return svcs
}

func (a *admissionCtrl) abortUnpublished() {
	a.mu.Lock()
	type item struct {
		c  *Conn
		id uint64
	}
	var items []item
	for c, live := range a.byConn {
		if live.done || live.private || live.class == AdmissionExempt {
			continue
		}
		items = append(items, item{c: c, id: live.id})
	}
	a.mu.Unlock()
	for _, item := range items {
		if a.gate.Published(item.id) {
			continue
		}
		item.c.Abort()
	}
}

func (a *admissionCtrl) track(c *Conn, private bool, class AdmissionClass, lease grantKey) bool {
	if private {
		a.mu.Lock()
		match := lease == a.grant && a.grantOpen()
		a.mu.Unlock()
		if !match {
			return false
		}
	}
	id, err := a.gate.OpenTicket(private)
	if err != nil || id == 0 {
		a.m.log.Printf("[Warning - admission] opening a ticket: %v\n", err)
		return false
	}
	a.mu.Lock()
	if private && (a.grant != lease || !a.grantOpen()) {
		a.mu.Unlock()
		_ = a.gate.Finish(id, AdmissionOutcome{})
		return false
	}
	var identity grantKey
	if private {
		identity = lease
	}
	a.byConn[c] = &liveAdmit{id: id, class: class, private: private, identity: identity}
	c.admissionID = id
	if private {
		set := a.streams[identity]
		if set == nil {
			set = map[*Conn]struct{}{}
			a.streams[identity] = set
		}
		set[c] = struct{}{}
	}
	a.mu.Unlock()
	return true
}

// grantOpen reports the current private grant. The caller holds a.mu.
func (a *admissionCtrl) grantOpen() bool {
	return a.grant.lease != 0 && (a.deadline.IsZero() || a.now().Before(a.deadline))
}

func (a *admissionCtrl) currentGrant() (grantKey, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.grantOpen() {
		return grantKey{}, false
	}
	return a.grant, true
}

func (c *Conn) allowAdmission(svc *Service) bool {
	if svc == nil {
		return false
	}
	a := c.m.admission()
	if a == nil {
		return true
	}
	return a.allow(c, svc)
}

func (a *admissionCtrl) allow(c *Conn, svc *Service) bool {
	class := svc.admissionClass()
	a.mu.Lock()
	live := a.byConn[c]
	if live == nil || live.done {
		a.mu.Unlock()
		return class == AdmissionExempt
	}
	private := live.private
	expect := live.class
	id := live.id
	a.mu.Unlock()
	if private && class != expect {
		return false
	}
	if fencedClass(class) && !a.gate.Current(id) {
		return false
	}
	if private {
		if _, ok := a.currentGrant(); !ok {
			return false
		}
	}
	if err := a.classify(c, class); err != nil && fencedClass(class) {
		return false
	}
	return true
}

func (a *admissionCtrl) classify(c *Conn, class AdmissionClass) error {
	a.mu.Lock()
	live := a.byConn[c]
	if live == nil || live.done {
		a.mu.Unlock()
		if fencedClass(class) {
			return errAdmissionControl
		}
		return nil
	}
	live.class = class
	id := live.id
	a.mu.Unlock()
	err := a.gate.Classify(id, class)
	if err == nil {
		return nil
	}
	a.m.log.Printf("[Warning - admission] classify ticket %d: %s\n", id, err.Error())
	if fencedClass(class) {
		return err
	}
	return nil
}

func (a *admissionCtrl) current(c *Conn) bool {
	a.mu.Lock()
	live := a.byConn[c]
	var id uint64
	if live != nil && !live.done {
		id = live.id
	}
	a.mu.Unlock()
	if id == 0 {
		return false
	}
	return a.gate.Current(id)
}

func (a *admissionCtrl) finish(c *Conn, outcome AdmissionOutcome) {
	if c == nil {
		return
	}
	// Hold the ticket lock across the rank update and Finish. Release the
	// controller lock first so the gate can re-enter the controller.
	c.admissionDeliver.Lock()
	defer c.admissionDeliver.Unlock()
	a.mu.Lock()
	if live := a.byConn[c]; live != nil && !live.done {
		live.done = true
		if c.admissionID == 0 {
			c.admissionID = live.id
		}
		identity := live.identity
		delete(a.byConn, c)
		if set := a.streams[identity]; set != nil {
			delete(set, c)
			if len(set) == 0 {
				delete(a.streams, identity)
			}
		}
	}
	id := c.admissionID
	if id == 0 {
		a.mu.Unlock()
		return
	}
	rank := admissionRank(outcome)
	if c.admissionSent && rank <= c.admissionRank {
		a.mu.Unlock()
		return
	}
	c.admissionSent = true
	c.admissionRank = rank
	a.mu.Unlock()
	if err := a.gate.Finish(id, outcome); err != nil {
		a.m.log.Printf("[Warning - admission] finishing ticket %d: %s\n", id, err.Error())
	}
}

// admissionRank orders effects. A higher rank replaces a lower one.
func admissionRank(outcome AdmissionOutcome) uint32 {
	switch {
	case outcome.Indeterminate:
		return 3
	case outcome.Persistent && !outcome.Committed:
		return 2
	case outcome.Committed:
		return 1
	default:
		return 0
	}
}

type privateConn struct {
	net.Conn
	remote net.Addr
}

// RemoteAddr reports the loopback address the private path advertises.
func (c *privateConn) RemoteAddr() net.Addr { return c.remote }

func (a *admissionCtrl) listenControl(path string) error {
	sock, err := a.listen(path, AdmissionUnspecified)
	if err != nil {
		return err
	}
	a.control = sock
	return nil
}
