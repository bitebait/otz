// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server/servertest"
)

func TestAdmission_ClassifyErrorRejectsFencedAndKeepsExempt(t *testing.T) {
	gate := newFence("boot")
	gate.state = "open"
	gate.classifyErr = errAdmissionControl
	var loginNew atomic.Int32
	statusReady := make(chan struct{}, 1)
	login := Service{
		ID: 0x01, Name: "login protocol", Admission: AdmissionLogin,
		New: func(*Conn) Protocol { loginNew.Add(1); return newHold() },
	}
	status := Service{
		ID: 0xFF, Name: "status protocol",
		New: func(*Conn) Protocol {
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
	waitID(t, gate.finished, "rejected login")
	if loginNew.Load() != 0 {
		t.Fatalf("login handler %d", loginNew.Load())
	}
	if got := m.CloseCount("none", "protocol_rejected"); got != 1 {
		t.Fatalf("login close count %d", got)
	}

	statusConn := dial(t, addr)
	if _, err := statusConn.Write(frame([]byte{0xFF}, netmsg.SendFlags{})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-statusReady:
	case <-servertest.Deadline(t):
		t.Fatal("status handler was not called")
	}
}

func TestAdmission_LateIndeterminateKeepsTheDrainFailed(t *testing.T) {
	gate := newFence("boot")
	gate.state = "open"
	m := NewManager(Options{})
	a := installFence(t, m, gate)
	t.Cleanup(func() { m.Stop(); m.Wait() })

	early := newConn(m, &closeStubSocket{}, nil)
	if !a.track(early, false, AdmissionLogin, grantKey{}) {
		t.Fatal("early track")
	}
	early.FinishAdmission(AdmissionOutcome{Indeterminate: true})
	early.finish()
	if !gate.failed || len(gate.copyOutcomes()) != 1 || gate.copyOutcomes()[0].Committed {
		t.Fatalf("early outcomes %+v failed %v", gate.copyOutcomes(), gate.failed)
	}

	late := newConn(m, &closeStubSocket{}, nil)
	if !a.track(late, false, AdmissionLogin, grantKey{}) {
		t.Fatal("late track")
	}
	late.finish()
	if len(gate.copyOutcomes()) != 2 || gate.copyOutcomes()[1] != (AdmissionOutcome{}) {
		t.Fatalf("close outcomes %+v", gate.copyOutcomes())
	}
	late.FinishAdmission(AdmissionOutcome{Indeterminate: true})
	late.FinishAdmission(AdmissionOutcome{Committed: true})
	got := gate.copyOutcomes()
	if len(got) != 3 || !got[2].Indeterminate || !gate.failed {
		t.Fatalf("late outcomes %+v failed %v", got, gate.failed)
	}
}

func TestAdmission_InvertedFinishKeepsTheDrainFailed(t *testing.T) {
	gate := newFence("boot")
	gate.state = "open"
	id, err := gate.OpenTicket(false)
	if err != nil || id == 0 {
		t.Fatalf("open ticket: %v", err)
	}
	if err := gate.Finish(id, AdmissionOutcome{Indeterminate: true}); err != nil {
		t.Fatal(err)
	}
	if err := gate.Finish(id, AdmissionOutcome{}); err != nil {
		t.Fatal(err)
	}
	if !gate.failed {
		t.Fatal("weaker finish cleared the failed drain")
	}
}

func TestAdmission_OverlappedFinishKeepsTheWorseEffect(t *testing.T) {
	gate := newFence("boot")
	gate.state = "open"
	m := NewManager(Options{})
	a := installFence(t, m, gate)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	c := newConn(m, &closeStubSocket{}, nil)
	if !a.track(c, false, AdmissionLogin, grantKey{}) {
		t.Fatal("track")
	}
	outcomes := []AdmissionOutcome{{}, {Indeterminate: true}}
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(len(outcomes))
	for _, outcome := range outcomes {
		go func(outcome AdmissionOutcome) {
			defer wg.Done()
			<-start
			c.FinishAdmission(outcome)
		}(outcome)
	}
	close(start)
	wg.Wait()
	got := gate.copyOutcomes()
	if !gate.failed || len(got) == 0 {
		t.Fatalf("outcomes %+v failed %v", got, gate.failed)
	}
	worse := false
	for _, outcome := range got {
		if worse && outcome == (AdmissionOutcome{}) {
			t.Fatalf("weaker finish followed a worse one: %+v", got)
		}
		if outcome.Indeterminate || (outcome.Persistent && !outcome.Committed) {
			worse = true
		}
	}
}

func TestAdmission_ExpireAdmissionLeavesTheCaller(t *testing.T) {
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	gate := newFence("boot")
	m := NewManager(Options{Now: ck.now})
	a := installFence(t, m, gate)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	due := ck.now()
	a.mu.Lock()
	a.grant = grantKey{boot: "boot", epoch: 1, lease: 3}
	a.deadline = due
	a.mu.Unlock()
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	gate.onApply = func(cmd AdmissionCommand) {
		if cmd.Op != "revoke" {
			return
		}
		close(entered)
		<-release
	}
	returned := make(chan struct{})
	go func() {
		m.ExpireAdmission("boot", 1, 3, due)
		close(returned)
	}()
	select {
	case <-returned:
	case <-servertest.Deadline(t):
		t.Fatal("expiry waited on the caller")
	}
	select {
	case <-entered:
	case <-servertest.Deadline(t):
		t.Fatal("revoke did not start")
	}
	letGo()
}

func TestAdmission_TrackMissesAGrantCleanedDuringOpen(t *testing.T) {
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	gate := newFence("boot")
	m := NewManager(Options{Now: ck.now})
	a := installFence(t, m, gate)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	key := grantKey{boot: "boot", epoch: 1, lease: 9}
	a.mu.Lock()
	a.grant = key
	a.deadline = ck.now().Add(time.Minute)
	a.mu.Unlock()
	gate.mu.Lock()
	gate.lease = 9
	gate.state = "probe"
	gate.mu.Unlock()
	gate.onOpen = func() { a.cleanup(key.boot, key.epoch, key.lease) }
	c := newConn(m, &closeStubSocket{}, nil)
	if a.track(c, true, AdmissionLogin, key) {
		t.Fatal("tracked a stream after cleanup")
	}
	a.mu.Lock()
	_, live := a.byConn[c]
	streams := len(a.streams[key])
	a.mu.Unlock()
	if live || streams != 0 || gate.failed {
		t.Fatalf("live %v streams %d failed %v", live, streams, gate.failed)
	}
}

func TestAdmission_ExpireFromTheQueueDoesNotWait(t *testing.T) {
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	gate := newFence("boot")
	m := NewManager(Options{Now: ck.now})
	a := installFence(t, m, gate)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	due := ck.now()
	a.mu.Lock()
	a.grant = grantKey{boot: "boot", epoch: 1, lease: 3}
	a.deadline = due
	a.mu.Unlock()
	gate.mu.Lock()
	gate.lease = 3
	gate.state = "probe"
	gate.probe = "pending"
	gate.mu.Unlock()
	gate.onApply = func(cmd AdmissionCommand) {
		if cmd.Op == "close" {
			m.ExpireAdmission("boot", 1, 3, due)
		}
	}
	a.cmdMu.Lock()
	decision, ok := a.execute(admissionRequest{V: 1, Op: "close", Boot: "boot", Epoch: 1})
	a.cmdMu.Unlock()
	if !ok || decision.State == "" {
		t.Fatalf("close ok %v %#v", ok, decision)
	}
	waitGrant(t, gate.confirmed, "deferred expiry")
}

func TestAdmission_RepeatedGrantKeepsTheOpenSockets(t *testing.T) {
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	gate := newFence("boot")
	m := NewManager(Options{Now: ck.now})
	a := installFence(t, m, gate)
	a.dir = "sockets"
	registerAdmissionServices(t, m)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	bindMemSockets(a)
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 1000}); !ok {
		t.Fatal("grant")
	}
	deadline := a.deadline
	addr := a.owned[1].ln.Addr().String()
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 60000}); ok {
		t.Fatal("repeated grant")
	}
	if !a.deadline.Equal(deadline) || a.grant.lease != 1 || gate.grants != 1 || !dialOK(addr) {
		t.Fatalf("deadline moved or listener lost, grants %d", gate.grants)
	}
}

func TestAdmission_PublicCloseKeepsThePrivateStream(t *testing.T) {
	m, a, _ := grantedAdmission(t, 4)
	conn := attachPrivate(t, a)
	decision, ok := a.execute(admissionRequest{V: 1, Op: "close", Boot: "boot", Epoch: 1})
	if !ok || decision.State == "" {
		t.Fatalf("close ok %v %#v", ok, decision)
	}
	if conn.Closing() {
		t.Fatal("public close aborted the private stream")
	}
	_ = m
}

func TestAdmission_ExpiryAbortsThePrivateStream(t *testing.T) {
	m, a, ck := grantedAdmission(t, 5)
	conn := attachPrivate(t, a)
	gate := a.gate.(*fenceGate)
	deadline := ck.now().Add(1000 * time.Millisecond)
	ck.set(deadline)
	m.ExpireAdmission("boot", 1, 5, deadline)
	waitGrant(t, gate.confirmed, "expiry cleanup")
	if !conn.Closing() {
		t.Fatal("expired grant left the private stream open")
	}
	gate.mu.Lock()
	probe := gate.probe
	gate.mu.Unlock()
	if probe != "drained" {
		t.Fatalf("probe %s", probe)
	}
}

func grantedAdmission(t *testing.T, lease uint64) (*Manager, *admissionCtrl, *atomicClock) {
	t.Helper()
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	gate := newFence("boot")
	m := NewManager(Options{Now: ck.now})
	a := installFence(t, m, gate)
	a.dir = "sockets"
	registerAdmissionServices(t, m)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	bindMemSockets(a)
	req := admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: lease, TTL: 1000}
	if _, ok := a.execute(req); !ok {
		t.Fatal("grant")
	}
	return m, a, ck
}

func bindMemSockets(a *admissionCtrl) {
	open := map[string]net.Listener{}
	var mu sync.Mutex
	a.bind = func(path string, class AdmissionClass) (*boundSocket, error) {
		mu.Lock()
		defer mu.Unlock()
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
		mu.Lock()
		ln := open[path]
		delete(open, path)
		mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
	}
}

func attachPrivate(t *testing.T, a *admissionCtrl) *Conn {
	t.Helper()
	a.setPeerHook(func(net.Conn) bool { return true })
	left, right := net.Pipe()
	t.Cleanup(func() { left.Close(); right.Close() })
	a.mu.Lock()
	var sock *boundSocket
	for _, owned := range a.owned {
		if owned.class == AdmissionLogin {
			sock = owned
			break
		}
	}
	a.mu.Unlock()
	if sock == nil {
		t.Fatal("login listener")
	}
	a.receive(right, sock)
	a.mu.Lock()
	defer a.mu.Unlock()
	for c, live := range a.byConn {
		if live.private {
			return c
		}
	}
	t.Fatal("private stream was not tracked")
	return nil
}

func (g *fenceGate) copyOutcomes() []AdmissionOutcome {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]AdmissionOutcome(nil), g.outcomes...)
}
