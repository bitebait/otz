// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server/servertest"
)

func TestAdmission_ClassFollowsTheServiceName(t *testing.T) {
	cases := []struct {
		name  string
		class AdmissionClass
	}{
		{name: "login protocol", class: AdmissionLogin},
		{name: "old login protocol", class: AdmissionLogin},
		{name: "game protocol", class: AdmissionGame},
		{name: "old game protocol", class: AdmissionGame},
		{name: "manager protocol", class: AdmissionManager},
		{name: "status protocol", class: AdmissionExempt},
	}
	for _, tc := range cases {
		if got := (Service{Name: tc.name}).admissionClass(); got != tc.class {
			t.Errorf("%s class %d", tc.name, got)
		}
		if got := (Service{Name: "custom", Admission: tc.class}).admissionClass(); got != tc.class {
			t.Errorf("explicit class %d became %d", tc.class, got)
		}
	}
}

func TestAdmission_DisabledLeavesTheListenerOpen(t *testing.T) {
	m, addr := start(t, loopbackOpts(nil), echo("x", nil))
	if err := m.EnableAdmissionControl("", nil); err != nil {
		t.Fatal(err)
	}
	c := dial(t, addr)
	if _, err := c.Write(frame([]byte("\x42a"), netmsg.SendFlags{})); err != nil {
		t.Fatal(err)
	}
	if got := string(readFrame(t, c, netmsg.SendFlags{})); got != "x1:a" {
		t.Fatalf("reply %q", got)
	}
}

func TestAdmission_RejectsInvalidControlRequest(t *testing.T) {
	m := NewManager(Options{})
	gate := newFence("boot")
	a := newAdmission(m, gate)
	bodies := []string{
		`{"v":2,"op":"state"}`,
		`{"v":1,"op":"nope"}`,
		`{"v":1,"op":"state","extra":1}`,
		`{"v":1,"op":"state","boot":"x"}`,
		`{"v":1,"op":"grant","boot":"boot","epoch":1,"lease":1,"ttl_ms":0}`,
		`{"v":1,"op":"grant","boot":"boot","epoch":1,"lease":1,"ttl_ms":60001}`,
		`{"v":1}`,
		`not-json`,
	}
	for _, body := range bodies {
		reply := roundTrip(t, a, []byte(body))
		if reply["error"] != "rejected" || reply["state"] != nil {
			t.Fatalf("body %s reply %#v", body, reply)
		}
	}
	if gate.grants != 0 || gate.applied != 0 {
		t.Fatalf("gate grants %d applied %d", gate.grants, gate.applied)
	}
	over := bytes.Repeat([]byte{'x'}, admissionMax+1)
	reply := roundTrip(t, a, over)
	if reply["error"] != "rejected" || reply["state"] != nil {
		t.Fatalf("oversize %#v", reply)
	}
}

func TestAdmission_StateAndCloseKeepAPublishedSession(t *testing.T) {
	gate := newFence("boot")
	gate.state = "open"
	arrived := make(chan *holdProto, 2)
	game := Service{
		ID: 0x0A, SingleSocket: true, Name: "game protocol", Admission: AdmissionGame,
		New: func(*Conn) Protocol {
			p := newHold()
			arrived <- p
			return p
		},
	}
	m := NewManager(loopbackOpts(nil))
	a := installFence(t, m, gate)
	if err := m.Add(game, 7172, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(); m.Wait() })
	addr := m.Addrs()[0].String()

	left := dial(t, addr)
	first := <-arrived
	waitConn(t, first.got, "first session")
	gate.publish(1)
	right := dial(t, addr)
	second := <-arrived
	waitConn(t, second.got, "second session")
	_ = left
	_ = right

	reply := callAdmission(t, a, admissionRequest{V: 1, Op: "state"})
	if reply["state"] != "open" || reply["error"] != nil {
		t.Fatalf("state %#v", reply)
	}
	decision, ok := a.execute(admissionRequest{V: 1, Op: "close", Boot: "boot", Epoch: 1})
	if !ok || decision.State != "closed" {
		t.Fatalf("close ok %v %#v", ok, decision)
	}
	if first.c.Closing() {
		t.Fatal("published session closed")
	}
	waitCh(t, second.done, "unpublished session")
	if first.c.Closing() {
		t.Fatal("published session closed after the other ended")
	}
}

func TestAdmission_ClosedFenceFinishesLoginAndKeepsStatus(t *testing.T) {
	gate := newFence("boot")
	var loginNew, statusNew atomic.Int32
	statusReady := make(chan struct{}, 1)
	login := Service{
		ID: 0x01, Name: "login protocol", Admission: AdmissionLogin,
		New: func(*Conn) Protocol { loginNew.Add(1); return newHold() },
	}
	status := Service{
		ID: 0xFF, Name: "status protocol",
		New: func(*Conn) Protocol {
			statusNew.Add(1)
			statusReady <- struct{}{}
			return newHold()
		},
	}
	m := NewManager(loopbackOpts(nil))
	installFence(t, m, gate)
	if err := m.Add(login, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(status, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(); m.Wait() })
	addr := m.Addrs()[0].String()

	loginConn := dial(t, addr)
	if _, err := loginConn.Write(frame([]byte{0x01}, netmsg.SendFlags{})); err != nil {
		t.Fatal(err)
	}
	waitID(t, gate.finished, "login ticket")
	if loginNew.Load() != 0 {
		t.Fatalf("login handler %d", loginNew.Load())
	}

	statusConn := dial(t, addr)
	if _, err := statusConn.Write(frame([]byte{0xFF}, netmsg.SendFlags{})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-statusReady:
	case <-servertest.Deadline(t):
		t.Fatalf("status handler %d", statusNew.Load())
	}
	_ = statusConn.Close()
	waitID(t, gate.finished, "status ticket")
	if len(gate.finishIDs()) != 2 {
		t.Fatalf("finished %v", gate.finishIDs())
	}
}

func TestAdmission_PartialGrantReleasesOnlyTheFirstListener(t *testing.T) {
	gate := newFence("boot")
	m := NewManager(Options{})
	a := installFence(t, m, gate)
	a.dir = "sockets"
	registerAdmissionServices(t, m)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	var removed []string
	a.bind = func(path string, class AdmissionClass) (*boundSocket, error) {
		if filepath.Base(path) == "g.sock" {
			return nil, errors.New("busy")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		return &boundSocket{path: path, ino: 1, class: class, ln: ln}, nil
	}
	a.remove = func(path string, _ uint64) {
		if a.ingress.Load() != 0 {
			t.Errorf("ingress %d at unlink", a.ingress.Load())
		}
		removed = append(removed, filepath.Base(path))
	}
	_, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 1000})
	if ok || gate.grants != 0 {
		t.Fatalf("ok %v grants %d", ok, gate.grants)
	}
	if len(removed) != 1 || removed[0] != "l.sock" || a.ingress.Load() != 0 {
		t.Fatalf("removed %v ingress %d", removed, a.ingress.Load())
	}
}

func TestAdmission_StaleExpiryKeepsTheCurrentGrant(t *testing.T) {
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	gate := newFence("boot")
	m := NewManager(Options{Now: ck.now})
	a := installFence(t, m, gate)
	a.dir = "sockets"
	registerAdmissionServices(t, m)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	open := map[string]net.Listener{}
	var openMu sync.Mutex
	a.bind = func(path string, class AdmissionClass) (*boundSocket, error) {
		openMu.Lock()
		defer openMu.Unlock()
		if _, busy := open[path]; busy {
			return nil, errors.New("busy")
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		open[path] = ln
		return &boundSocket{path: path, ino: 1, class: class, ln: ln}, nil
	}
	a.remove = func(path string, _ uint64) {
		openMu.Lock()
		ln := open[path]
		delete(open, path)
		openMu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
	}
	const ttl = 1000
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: ttl}); !ok {
		t.Fatal("first grant")
	}
	firstDeadline := ck.now().Add(time.Duration(ttl) * time.Millisecond)
	revoked, ok := a.execute(admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 1})
	if !ok || revoked.Err != nil || revoked.OK || revoked.State != "closed" || revoked.ProbeDrain != "pending" {
		t.Fatalf("revoke ok %v state %q probe %q err %v", ok, revoked.State, revoked.ProbeDrain, revoked.Err)
	}
	waitGrant(t, gate.confirmed, "first cleanup")
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 2, TTL: ttl}); !ok {
		t.Fatal("second grant")
	}
	secondDeadline := ck.now().Add(time.Duration(ttl) * time.Millisecond)
	addr := a.owned[1].ln.Addr().String()
	if !dialOK(addr) {
		t.Fatal("current listener")
	}
	m.ExpireAdmission("boot", 1, 1, firstDeadline)
	if !dialOK(addr) {
		t.Fatal("stale expiry closed the current listener")
	}
	ck.set(secondDeadline)
	m.ExpireAdmission("boot", 1, 2, secondDeadline)
	waitGrant(t, gate.confirmed, "second cleanup")
	if dialOK(addr) {
		t.Fatal("expired grant still accepts")
	}
}

type holdProto struct {
	got  chan *Conn
	done chan struct{}
	once sync.Once
	c    *Conn
}

func newHold() *holdProto {
	return &holdProto{got: make(chan *Conn, 1), done: make(chan struct{})}
}

func TestAdmission_RevokeRepliesUnlessTheFenceFaults(t *testing.T) {
	cases := []struct {
		name      string
		req       admissionRequest
		decision  AdmissionDecision
		reply     bool
		wantState string
		wantProbe string
	}{
		{
			name:      "online count was not read",
			req:       admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 3},
			decision:  AdmissionDecision{V: 1, Boot: "boot", Epoch: 1, State: "closed", PublicDrain: "drained", ProbeDrain: "drained"},
			reply:     true,
			wantState: "closed",
			wantProbe: "drained",
		},
		{
			name:      "probe is still draining",
			req:       admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 3},
			decision:  AdmissionDecision{V: 1, Boot: "boot", Epoch: 1, State: "closed", PublicDrain: "drained", ProbeDrain: "pending"},
			reply:     true,
			wantState: "closed",
			wantProbe: "pending",
		},
		{
			name:     "lease is not current",
			req:      admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 9},
			decision: AdmissionDecision{V: 1, Boot: "boot", Epoch: 1, State: "closed", Err: errAdmissionControl},
		},
		{
			name:     "epoch does not match",
			req:      admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 4, Lease: 3},
			decision: AdmissionDecision{V: 1, Boot: "boot", Epoch: 1, State: "probe", Err: errAdmissionControl},
		},
		{
			name:     "boot does not match",
			req:      admissionRequest{V: 1, Op: "revoke", Boot: "other", Epoch: 1, Lease: 3},
			decision: AdmissionDecision{V: 1, State: "closed", Err: errAdmissionControl},
		},
		{
			name:     "snapshot has no state",
			req:      admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 3},
			decision: AdmissionDecision{V: 1, Boot: "boot"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := &fixedRevoke{fenceGate: newFence("boot"), next: tc.decision}
			m := NewManager(Options{})
			a := newAdmission(m, gate)
			m.fence.Store(a)
			decision, ok := a.execute(tc.req)
			if tc.reply {
				if !ok || decision.Err != nil || decision.OK || decision.State != tc.wantState || decision.ProbeDrain != tc.wantProbe {
					t.Fatalf("execute ok %v state %q probe %q err %v", ok, decision.State, decision.ProbeDrain, decision.Err)
				}
			} else if ok || decision.State != "" {
				t.Fatalf("execute ok %v %#v", ok, decision)
			}
			reply := callAdmission(t, a, tc.req)
			if gate.seen.Op != "revoke" || gate.seen.OnlineKnown || gate.seen.Online != 0 {
				t.Fatalf("command op %q known %v online %d", gate.seen.Op, gate.seen.OnlineKnown, gate.seen.Online)
			}
			if !tc.reply {
				if reply["v"] != float64(1) || reply["error"] != "rejected" || reply["state"] != nil {
					t.Fatalf("reply %#v", reply)
				}
				return
			}
			if reply["v"] != float64(1) || reply["error"] != nil || reply["state"] != tc.wantState || reply["probe_drain"] != tc.wantProbe {
				t.Fatalf("reply %#v", reply)
			}
		})
	}
}

type fixedRevoke struct {
	*fenceGate
	next AdmissionDecision
	seen AdmissionCommand
}

func (g *fixedRevoke) Apply(cmd AdmissionCommand) AdmissionDecision {
	g.seen = cmd
	if cmd.Op == "revoke" {
		return g.next
	}
	return g.fenceGate.Apply(cmd)
}

func (p *holdProto) OnConnect(c *Conn) {
	p.c = c
	if p.got != nil {
		select {
		case p.got <- c:
		default:
		}
	}
}

func (p *holdProto) OnRecvFirstMessage(*Conn, *netmsg.NetworkMessage) {}

func (p *holdProto) ParsePacket(*Conn, *netmsg.NetworkMessage) {}

func (p *holdProto) OnClose(*Conn) { p.once.Do(func() { close(p.done) }) }

type atomicClock struct{ n atomic.Int64 }

func newAtomicClock(t time.Time) *atomicClock {
	c := &atomicClock{}
	c.n.Store(t.UnixNano())
	return c
}

func (c *atomicClock) now() time.Time { return time.Unix(0, c.n.Load()) }

func (c *atomicClock) set(t time.Time) { c.n.Store(t.UnixNano()) }

func installFence(t *testing.T, m *Manager, gate *fenceGate) *admissionCtrl {
	t.Helper()
	a := newAdmission(m, gate)
	gate.SetCleanup(func(boot string, epoch, lease uint64) {
		a.scheduleCleanup(boot, epoch, lease)
	})
	m.fence.Store(a)
	return a
}

func registerAdmissionServices(t *testing.T, m *Manager) {
	t.Helper()
	login := Service{ID: 0x01, Name: "login protocol", Admission: AdmissionLogin, New: func(*Conn) Protocol { return newHold() }}
	game := Service{ID: 0x0A, SingleSocket: true, Name: "game protocol", Admission: AdmissionGame, New: func(*Conn) Protocol { return newHold() }}
	if err := m.Add(login, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(game, 7172, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
}

func roundTrip(t *testing.T, a *admissionCtrl, body []byte) map[string]any {
	t.Helper()
	left, right := net.Pipe()
	defer left.Close()
	go a.serveConn(right)
	if _, err := left.Write(append(append([]byte(nil), body...), '\n')); err != nil {
		t.Fatal(err)
	}
	return readReply(t, left)
}

func callAdmission(t *testing.T, a *admissionCtrl, req admissionRequest) map[string]any {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return roundTrip(t, a, body)
}

func readReply(t *testing.T, r io.Reader) map[string]any {
	t.Helper()
	buf := make([]byte, 0, 128)
	tmp := make([]byte, 1)
	for len(buf) <= admissionMax+8 {
		if _, err := io.ReadFull(r, tmp); err != nil {
			t.Fatal(err)
		}
		if tmp[0] == '\n' {
			break
		}
		buf = append(buf, tmp[0])
	}
	var reply map[string]any
	if err := json.Unmarshal(buf, &reply); err != nil {
		t.Fatalf("reply %q: %v", buf, err)
	}
	return reply
}

func waitCh(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-servertest.Deadline(t):
		t.Fatalf("timed out: %s", what)
	}
}

func waitConn(t *testing.T, ch <-chan *Conn, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-servertest.Deadline(t):
		t.Fatalf("timed out: %s", what)
	}
}

func waitID(t *testing.T, ch <-chan uint64, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-servertest.Deadline(t):
		t.Fatalf("timed out: %s", what)
	}
}

func waitGrant(t *testing.T, ch <-chan grantKey, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-servertest.Deadline(t):
		t.Fatalf("timed out: %s", what)
	}
}

func dialOK(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

type fenceTicket struct {
	id        uint64
	private   bool
	revoked   bool
	published bool
	finished  bool
}

type fenceGate struct {
	mu          sync.Mutex
	boot        string
	epoch       uint64
	state       string
	lease       uint64
	public      string
	probe       string
	tickets     map[uint64]*fenceTicket
	next        uint64
	cleanup     func(string, uint64, uint64)
	grants      int
	applied     int
	listeners   int
	finishes    []uint64
	finished    chan uint64
	confirmed   chan grantKey
	classifyErr error
	onOpen      func()
	onApply     func(AdmissionCommand)
	outcomes    []AdmissionOutcome
	failed      bool
}

func newFence(boot string) *fenceGate {
	return &fenceGate{
		boot: boot, epoch: 1, state: "closed", public: "drained", probe: "drained",
		tickets:   map[uint64]*fenceTicket{},
		finished:  make(chan uint64, 8),
		confirmed: make(chan grantKey, 4),
	}
}

func (g *fenceGate) decision(ok bool) AdmissionDecision {
	return AdmissionDecision{
		V: 1, Boot: g.boot, Epoch: g.epoch, Lease: g.lease, State: g.state,
		PublicDrain: g.public, ProbeDrain: g.probe, OK: ok,
	}
}

func (g *fenceGate) Apply(cmd AdmissionCommand) AdmissionDecision {
	g.mu.Lock()
	hook := g.onApply
	g.mu.Unlock()
	if hook != nil {
		hook(cmd)
	}
	g.mu.Lock()
	g.applied++
	switch cmd.Op {
	case "state":
		d := g.decision(true)
		g.mu.Unlock()
		return d
	case "close":
		if cmd.Boot != g.boot || cmd.Epoch != g.epoch {
			d := g.decision(false)
			d.Err = errAdmissionControl
			g.mu.Unlock()
			return d
		}
		if g.state == "open" {
			g.epoch++
			g.state = "closed"
		}
		for _, ticket := range g.tickets {
			if !ticket.private && !ticket.published && !ticket.finished {
				ticket.revoked = true
			}
		}
		d := g.decision(g.state != "open")
		g.mu.Unlock()
		return d
	case "grant":
		if cmd.Boot != g.boot || cmd.Epoch != g.epoch || cmd.Lease == 0 || (g.lease != 0 && cmd.Lease <= g.lease) ||
			g.state != "closed" || g.public != "drained" || g.probe != "drained" || g.lease != 0 {
			d := g.decision(false)
			d.Err = errAdmissionControl
			g.mu.Unlock()
			return d
		}
		g.lease = cmd.Lease
		g.state = "probe"
		g.probe = "pending"
		g.grants++
		d := g.decision(true)
		g.mu.Unlock()
		return d
	case "revoke":
		if cmd.Boot != g.boot || cmd.Epoch != g.epoch || (g.lease != 0 && cmd.Lease != g.lease) {
			d := g.decision(false)
			d.Err = errAdmissionControl
			g.mu.Unlock()
			return d
		}
		var fn func(string, uint64, uint64)
		var id grantKey
		if g.lease != 0 {
			id = grantKey{boot: g.boot, epoch: g.epoch, lease: g.lease}
			g.lease = 0
			g.state = "closed"
			g.probe = "pending"
			for _, ticket := range g.tickets {
				if ticket.private && !ticket.finished {
					ticket.revoked = true
				}
			}
			fn = g.cleanup
		}
		ok := g.probe == "drained"
		d := g.decision(ok)
		g.mu.Unlock()
		if fn != nil {
			fn(id.boot, id.epoch, id.lease)
		}
		return d
	default:
		d := g.decision(false)
		d.Err = errAdmissionControl
		g.mu.Unlock()
		return d
	}
}

func (g *fenceGate) OpenTicket(private bool) (uint64, error) {
	g.mu.Lock()
	g.next++
	ticket := &fenceTicket{id: g.next, private: private}
	if private {
		ticket.revoked = g.state != "probe" || g.lease == 0
	} else if g.state != "open" {
		ticket.revoked = true
	}
	g.tickets[ticket.id] = ticket
	hook := g.onOpen
	g.mu.Unlock()
	if hook != nil {
		hook()
	}
	return ticket.id, nil
}

func (g *fenceGate) Classify(id uint64, class AdmissionClass) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.classifyErr != nil {
		return g.classifyErr
	}
	if g.tickets[id] == nil {
		return errAdmissionControl
	}
	return nil
}

func (g *fenceGate) Finish(id uint64, outcome AdmissionOutcome) error {
	g.mu.Lock()
	ticket := g.tickets[id]
	if ticket == nil {
		g.mu.Unlock()
		return nil
	}
	ticket.finished = true
	g.outcomes = append(g.outcomes, outcome)
	g.finishes = append(g.finishes, id)
	// A later, weaker effect must not clear a failed drain.
	if outcome.Indeterminate || (outcome.Persistent && !outcome.Committed) {
		g.failed = true
	}
	g.mu.Unlock()
	select {
	case g.finished <- id:
	default:
	}
	return nil
}

func (g *fenceGate) Current(id uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	ticket := g.tickets[id]
	if ticket == nil || ticket.revoked || ticket.finished {
		return false
	}
	if ticket.private {
		return g.state == "probe" && g.lease != 0
	}
	return g.state == "open"
}

func (g *fenceGate) Published(id uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	ticket := g.tickets[id]
	return ticket != nil && ticket.published
}

func (g *fenceGate) ConfirmCleanup(boot string, epoch, lease uint64) error {
	g.mu.Lock()
	g.probe = "drained"
	g.mu.Unlock()
	select {
	case g.confirmed <- grantKey{boot: boot, epoch: epoch, lease: lease}:
	default:
	}
	return nil
}

func (g *fenceGate) NoteListeners(string, uint64, uint64, int) error {
	g.mu.Lock()
	g.listeners = 2
	g.mu.Unlock()
	return nil
}

func (g *fenceGate) SetCleanup(fn func(string, uint64, uint64)) {
	g.mu.Lock()
	g.cleanup = fn
	g.mu.Unlock()
}

func (g *fenceGate) publish(id uint64) {
	g.mu.Lock()
	if ticket := g.tickets[id]; ticket != nil {
		ticket.published = true
	}
	g.mu.Unlock()
}

func (g *fenceGate) finishIDs() []uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]uint64(nil), g.finishes...)
}
