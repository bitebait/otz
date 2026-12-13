// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package boot

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/world"
)

type nopProtocol struct{}

func (nopProtocol) OnConnect(*server.Conn)                                  {}
func (nopProtocol) OnRecvFirstMessage(*server.Conn, *netmsg.NetworkMessage) {}
func (nopProtocol) ParsePacket(*server.Conn, *netmsg.NetworkMessage)        {}
func (nopProtocol) OnClose(*server.Conn)                                    {}

// unixRig is a manager, queue and game wired by the production opt-in path.
type unixRig struct {
	q       *dispatch.Queue
	g       *world.Game
	sm      *server.Manager
	dir     string
	control string
	boot    string
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	// sockaddr_un stores 108 bytes, so the process temp directory does not fit.
	dir := filepath.Join("/tmp", fmt.Sprintf("adm-%d-%d", os.Getpid(), time.Now().UnixNano()))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newUnixRig(t *testing.T) *unixRig { return newUnixRigWith(t, nil) }

// newUnixRigWith is newUnixRig with the gate decorated by wrap. A nil wrap uses
// the production enableAdmissionControl path unchanged.
func newUnixRigWith(t *testing.T, wrap func(admissionGate) server.AdmissionGate) *unixRig {
	t.Helper()
	r := &unixRig{dir: shortSocketDir(t)}
	r.control = filepath.Join(r.dir, "c.sock")
	r.sm = server.NewManager(server.Options{Listen: func(netip.AddrPort) (net.Listener, error) {
		return net.Listen("tcp4", "127.0.0.1:0")
	}})
	loop := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	for _, svc := range []struct {
		s    server.Service
		port uint16
	}{
		{server.Service{ID: 0x01, Name: "login protocol", Admission: server.AdmissionLogin, New: func(*server.Conn) server.Protocol { return nopProtocol{} }}, 7171},
		{server.Service{ID: 0x0A, SingleSocket: true, Name: "game protocol", Admission: server.AdmissionGame, New: func(*server.Conn) server.Protocol { return nopProtocol{} }}, 7172},
	} {
		if err := r.sm.Add(svc.s, svc.port, loop); err != nil {
			t.Fatal(err)
		}
	}
	r.q = dispatch.New(dispatch.Options{})
	r.g = world.NewGame(nil, nil)
	s := &Server{Queue: r.q, Game: r.g, opts: Options{AdmissionControlSocket: r.control}}
	r.q.Initialize(func() {
		r.g.Attach(r.q)
		if wrap == nil {
			if err := s.enableAdmissionControl(r.sm); err != nil {
				t.Fatal(err)
			}
			return
		}
		boot, err := admissionBootID()
		if err == nil {
			err = r.g.EnableAdmissionBarrier(boot, nil)
		}
		if err == nil {
			err = r.sm.EnableAdmissionControl(r.control, wrap(admissionGate{queue: r.q, game: r.g}))
		}
		if err != nil {
			t.Fatal(err)
		}
	})
	done := make(chan struct{})
	go func() { defer close(done); r.q.Run() }()
	t.Cleanup(func() { r.sm.Stop(); r.q.Shutdown(); <-done; r.sm.Wait() })
	st := r.request(t, map[string]any{"v": 1, "op": "state"})
	r.boot, _ = st["boot"].(string)
	if r.boot == "" || st["state"] != "closed" {
		t.Fatalf("startup state = %v", st)
	}
	return r
}

func (r *unixRig) request(t *testing.T, req map[string]any) map[string]any {
	t.Helper()
	c, err := net.Dial("unix", r.control)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(servertest.FailureWait(t)))
	body, _ := json.Marshal(req)
	if _, err := c.Write(append(body, '\n')); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatalf("%v reply: %v", req["op"], err)
	}
	var reply map[string]any
	if err := json.Unmarshal(line, &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func (r *unixRig) grant(t *testing.T, lease uint64) {
	t.Helper()
	reply := r.request(t, map[string]any{"v": 1, "op": "grant", "boot": r.boot, "epoch": 1, "lease": lease, "ttl_ms": 60000})
	if reply["state"] != "probe" {
		t.Fatalf("grant = %v", reply)
	}
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// A socket-side finish and a queue-side finish for one ticket both return.
// The first one the queue runs decides: a worse effect keeps the drain failed,
// and a later worse effect on a settled ticket is reported as an error.
func TestAdmissionGateSocketAndQueueFinishConverge(t *testing.T) {
	severe := server.AdmissionOutcome{Persistent: true}
	for _, tc := range []struct {
		name        string
		socketFirst bool
		together    bool
	}{
		{name: "socket first", socketFirst: true},
		{name: "queue first"},
		{name: "together", together: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, g, gate := newGateGame(t)
			id, err := gate.OpenTicket(false)
			if err != nil {
				t.Fatal(err)
			}
			runSocket := func() error { return gate.Finish(id, severe) }
			runQueue := func() error {
				res := make(chan error, 1)
				if !q.Post(func() { res <- g.FinishAdmissionTicket(id, persist.WorldSaveCommitted, false) }) {
					return errAdmissionQueueClosed
				}
				select {
				case err := <-res:
					return err
				case <-time.After(servertest.FailureWait(t)):
					t.Error("queue finish did not return")
					return errAdmissionQueueClosed
				}
			}
			var socketErr, queueErr error
			switch {
			case tc.together:
				start, done := make(chan struct{}), make(chan struct{}, 2)
				go func() { <-start; socketErr = runSocket(); done <- struct{}{} }()
				go func() { <-start; queueErr = runQueue(); done <- struct{}{} }()
				close(start)
				for range 2 {
					select {
					case <-done:
					case <-time.After(2 * servertest.FailureWait(t)):
						t.Fatal("a finish did not return")
					}
				}
			case tc.socketFirst:
				socketErr = runSocket()
				queueErr = runQueue()
			default:
				queueErr = runQueue()
				socketErr = runSocket()
			}
			drain := gate.Apply(server.AdmissionCommand{Op: "state"}).PublicDrain
			switch {
			case socketErr == nil && drain != world.AdmissionDrainFailed:
				t.Fatalf("severe effect accepted but drain = %s", drain)
			case socketErr != nil && drain != world.AdmissionDrainDrained:
				t.Fatalf("severe effect refused (%v) but drain = %s", socketErr, drain)
			case tc.socketFirst && (socketErr != nil || drain != world.AdmissionDrainFailed):
				t.Fatalf("worse effect did not stay: err=%v drain=%s", socketErr, drain)
			case !tc.together && !tc.socketFirst && socketErr == nil:
				t.Fatal("severe finish on a settled ticket reported success")
			}
			if tc.socketFirst && queueErr == nil {
				t.Fatal("a benign finish after a failed one reported success")
			}
		})
	}
}

// A finish from outside the queue after Stop, before Shutdown, is a completion
// task. It runs on the final flush and the caller gets the result.
func TestAdmissionGateFinishAfterStopRunsOnFlush(t *testing.T) {
	q, g, gate := newGateGame(t)
	id, err := gate.OpenTicket(false)
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{})
	gate.posted = func() { close(accepted) }
	running, release := make(chan struct{}), make(chan struct{})
	limit := servertest.FailureWait(t)
	var drain string
	var plainAfterStop bool
	finished := make(chan struct{})
	if !q.Post(func() {
		defer close(finished)
		close(running)
		<-release
		q.Stop()
		plainAfterStop = q.Post(func() {})
		go func() { _ = gate.Finish(id, server.AdmissionOutcome{}) }()
		select {
		case <-accepted:
		case <-time.After(limit):
		}
		q.Shutdown() // The owner flushes inline, so the completion runs here.
		drain = g.ApplyAdmissionControl(world.AdmissionControl{Op: "state"}).PublicDrain
	}) {
		t.Fatal("queue refused the blocking task")
	}
	waitClosed(t, running, "blocking task")
	close(release)
	waitClosed(t, finished, "flush")
	if plainAfterStop {
		t.Fatal("a plain post was accepted after Stop")
	}
	if drain != world.AdmissionDrainDrained {
		t.Fatalf("flush did not run the finish: drain = %s", drain)
	}
	// After Shutdown nothing can run, so the call fails at once instead of waiting.
	gate.posted = nil
	late := make(chan error, 1)
	go func() { late <- gate.Finish(id, server.AdmissionOutcome{}) }()
	select {
	case err := <-late:
		if !errors.Is(err, errAdmissionQueueClosed) {
			t.Fatalf("late finish: %v", err)
		}
	case <-time.After(servertest.FailureWait(t)):
		t.Fatal("late finish waited on a terminated queue")
	}
}

// Stop on the game queue closes the private Unix pair, waits for its Accept
// goroutines and removes only the inode it created. The wait group drains after
// Queue.Shutdown, not inside Stop.
func TestAdmissionGateStopOnQueueClosesUnixPair(t *testing.T) {
	r := newUnixRig(t)
	r.grant(t, 1)
	login, game := filepath.Join(r.dir, "l.sock"), filepath.Join(r.dir, "g.sock")
	owned := inode(t, login)
	// Put a foreign socket on the game path, as another instance would.
	if err := os.Remove(game); err != nil {
		t.Fatal(err)
	}
	foreign, err := net.Listen("unix", game)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = foreign.Close() })
	foreignInode := inode(t, game)
	if foreignInode == owned {
		t.Fatal("test setup reused an inode")
	}

	var loginGone, foreignKept bool
	waitDone := make(chan struct{})
	gateOnQueue(t, r.q, func() {
		r.sm.Stop()
		_, statErr := os.Lstat(login)
		loginGone = errors.Is(statErr, os.ErrNotExist)
		foreignKept = func() bool {
			fi, err := os.Lstat(game)
			return err == nil && fi.Sys().(*syscall.Stat_t).Ino == foreignInode
		}()
		go func() { r.sm.Wait(); close(waitDone) }()
		r.q.Shutdown()
	})
	if !loginGone {
		t.Fatal("Stop on the queue left l.sock behind")
	}
	if !foreignKept {
		t.Fatal("Stop removed a socket it did not create")
	}
	waitClosed(t, waitDone, "manager wait group")
}

// ticketCounter reports the tickets the gate really opened.
type ticketCounter struct {
	admissionGate
	opened atomic.Int32
}

func (c *ticketCounter) OpenTicket(private bool) (uint64, error) {
	id, err := c.admissionGate.OpenTicket(private)
	if err == nil && id != 0 {
		c.opened.Add(1)
	}
	return id, err
}

// A private Accept goroutine that already posted its OpenTicket completion
// must not hold Stop on the queue. Stop returns, and the Shutdown flush that
// follows opens the ticket and lets the stream close.
func TestAdmissionGateStopOnQueueReturnsWhileOpenTicketIsPosted(t *testing.T) {
	var armed atomic.Bool
	posted := make(chan struct{})
	var once sync.Once
	var counter *ticketCounter
	r := newUnixRigWith(t, func(g admissionGate) server.AdmissionGate {
		g.posted = func() {
			if armed.Load() {
				once.Do(func() { close(posted) })
			}
		}
		counter = &ticketCounter{admissionGate: g}
		return counter
	})
	r.grant(t, 1)

	running, finished := make(chan struct{}), make(chan struct{})
	var stopReturned bool
	if !r.q.Post(func() {
		defer close(finished)
		close(running)
		select {
		case <-posted:
		case <-time.After(servertest.FailureWait(t)):
			return
		}
		r.sm.Stop()
		stopReturned = true
		r.q.Shutdown()
	}) {
		t.Fatal("queue refused the blocking task")
	}
	waitClosed(t, running, "blocking task")
	armed.Store(true)
	c, err := net.Dial("unix", filepath.Join(r.dir, "l.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	waitClosed(t, finished, "stop and flush")
	if !stopReturned {
		t.Fatal("the OpenTicket completion never reached the queue")
	}
	_ = c.SetReadDeadline(time.Now().Add(servertest.FailureWait(t)))
	var buf [8]byte
	if _, err := c.Read(buf[:]); err == nil {
		t.Fatal("the stopped stream stayed open")
	}
	if got := counter.opened.Load(); got != 1 {
		t.Fatalf("flush opened %d tickets, want 1", got)
	}
}

// With the manager already stopping, a revoke on the queue runs the cleanup
// hook inline and ConfirmCleanup lands in the same queue pass.
func TestAdmissionGateCleanupConfirmsInSameQueuePass(t *testing.T) {
	r := newUnixRig(t)
	r.grant(t, 1)
	var before, after world.AdmissionStatus
	gateOnQueue(t, r.q, func() {
		r.sm.Stop()
		before = r.g.ApplyAdmissionControl(world.AdmissionControl{Op: "state"})
		got := r.g.ApplyAdmissionControl(world.AdmissionControl{Op: "revoke", Boot: r.boot, Epoch: 1, Lease: 1})
		if got.Err != nil {
			t.Errorf("revoke: %v", got.Err)
		}
		after = r.g.ApplyAdmissionControl(world.AdmissionControl{Op: "state"})
	})
	if before.State != world.AdmissionStateProbe || before.ProbeDrain != world.AdmissionDrainPending {
		t.Fatalf("before revoke: %+v", before)
	}
	if after.State != world.AdmissionStateClosed || after.ProbeDrain != world.AdmissionDrainDrained {
		t.Fatalf("cleanup was not confirmed in the same pass: %+v", after)
	}
}

// cleanupSignal reports each cleanup confirmation once the fence has recorded it.
type cleanupSignal struct {
	server.AdmissionGate
	confirmed chan struct{}
}

func (c cleanupSignal) ConfirmCleanup(boot string, epoch, lease uint64) error {
	err := c.AdmissionGate.ConfirmCleanup(boot, epoch, lease)
	c.confirmed <- struct{}{}
	return err
}

// A revoke over c.sock answers with the fence snapshot while the probe drain
// is pending and no online count is on the wire. Only a bad identity is
// rejected, and it leaves the grant in force.
func TestAdmissionControlSocketRevokeCycle(t *testing.T) {
	confirmed := make(chan struct{}, 4)
	r := newUnixRigWith(t, func(g admissionGate) server.AdmissionGate {
		return cleanupSignal{AdmissionGate: g, confirmed: confirmed}
	})
	send := func(op string, lease uint64) map[string]any {
		req := map[string]any{"v": 1, "op": op, "boot": r.boot, "epoch": 1}
		if lease != 0 {
			req["lease"] = lease
		}
		return r.request(t, req)
	}
	state := func() map[string]any { return r.request(t, map[string]any{"v": 1, "op": "state"}) }
	want := func(step string, got map[string]any, fence, probe string, lease float64) {
		t.Helper()
		if got["error"] != nil || got["state"] != fence || got["probe_drain"] != probe || got["lease"] != lease {
			t.Fatalf("%s = %v, want state=%s probe_drain=%s lease=%v", step, got, fence, probe, lease)
		}
	}
	want("startup", state(), "closed", "drained", 0)
	want("close", send("close", 0), "closed", "drained", 0)
	r.grant(t, 1)
	for _, bad := range []struct {
		name string
		req  map[string]any
	}{
		{"unknown lease", map[string]any{"v": 1, "op": "revoke", "boot": r.boot, "epoch": 1, "lease": 9}},
		{"stale epoch", map[string]any{"v": 1, "op": "revoke", "boot": r.boot, "epoch": 2, "lease": 1}},
		{"foreign boot", map[string]any{"v": 1, "op": "revoke", "boot": "other", "epoch": 1, "lease": 1}},
	} {
		if got := r.request(t, bad.req); got["error"] != "rejected" || got["state"] != nil {
			t.Fatalf("%s = %v, want rejected", bad.name, got)
		}
	}
	want("grant kept", state(), "probe", "pending", 1)
	want("revoke", send("revoke", 1), "closed", "pending", 0)
	waitClosed(t, func() <-chan struct{} {
		ch := make(chan struct{})
		go func() { <-confirmed; close(ch) }()
		return ch
	}(), "grant cleanup")
	want("state after cleanup", state(), "closed", "drained", 0)
	want("repeated revoke", send("revoke", 1), "closed", "drained", 0)
	if got := send("revoke", 9); got["error"] != "rejected" {
		t.Fatalf("revoke of an unknown lease after cleanup = %v, want rejected", got)
	}
	want("open", send("open", 0), "open", "drained", 0)
}
