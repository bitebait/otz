//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/server/servertest"
)

func TestAdmission_UnixSocketModesAndOccupiedGameSocket(t *testing.T) {
	dir := servertest.ShortSocketDir(t)
	loose := filepath.Join(dir, "loose")
	if err := os.Mkdir(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Options{})
	gate := newFence("boot")
	if err := m.EnableAdmissionControl(filepath.Join(loose, "c.sock"), gate); err == nil {
		t.Fatal("loose directory was accepted")
	}
	if err := m.EnableAdmissionControl("relative.sock", gate); err == nil {
		t.Fatal("relative path was accepted")
	}

	registerAdmissionServices(t, m)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	control := filepath.Join(dir, "control.sock")
	if err := m.EnableAdmissionControl(control, gate); err != nil {
		t.Fatal(err)
	}
	if mode(t, dir) != 0o700 || mode(t, control) != 0o600 {
		t.Fatalf("dir %o socket %o", mode(t, dir), mode(t, control))
	}
	reply := dialControl(t, control, admissionRequest{V: 1, Op: "state"})
	if reply["state"] != "closed" || reply["error"] != nil {
		t.Fatalf("state %#v", reply)
	}

	gamePath := filepath.Join(dir, "g.sock")
	foreign, err := net.Listen("unix", gamePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = foreign.Close(); _ = os.Remove(gamePath) })
	before, err := socketInode(gamePath)
	if err != nil {
		t.Fatal(err)
	}
	a := m.admission()
	_, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 1000})
	if ok || gate.grants != 0 {
		t.Fatalf("ok %v grants %d", ok, gate.grants)
	}
	if _, err := os.Lstat(filepath.Join(dir, "l.sock")); !os.IsNotExist(err) {
		t.Fatalf("l.sock: %v", err)
	}
	after, err := socketInode(gamePath)
	if err != nil || after != before || a.ingress.Load() != 0 {
		t.Fatalf("g.sock inode %d/%d ingress %d err %v", before, after, a.ingress.Load(), err)
	}
	_ = foreign.Close()
	_ = os.Remove(gamePath)

	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 2, TTL: 60000}); !ok {
		t.Fatal("grant")
	}
	if mode(t, filepath.Join(dir, "l.sock")) != 0o600 || mode(t, filepath.Join(dir, "g.sock")) != 0o600 {
		t.Fatalf("private modes %o %o", mode(t, filepath.Join(dir, "l.sock")), mode(t, filepath.Join(dir, "g.sock")))
	}
	a.setPeerHook(func(net.Conn) bool { return false })
	refused, err := net.Dial("unix", control)
	if err != nil {
		t.Fatal(err)
	}
	defer refused.Close()
	_ = refused.SetReadDeadline(time.Now().Add(servertest.FailureWait(t)))
	buf := make([]byte, 64)
	n, err := refused.Read(buf)
	if n != 0 || err == nil {
		t.Fatalf("refused control wrote %q", buf[:n])
	}
}

func TestAdmission_PrivateStreamSkipsThePublicBucket(t *testing.T) {
	ck := newAtomicClock(time.Unix(1_700_000_000, 0))
	dir := servertest.ShortSocketDir(t)
	var calls atomic.Int32
	var remoteIP atomic.Uint32
	var localUnix atomic.Bool
	sawCall := make(chan struct{}, 1)
	game := Service{
		ID: 0x0A, SingleSocket: true, Name: "game protocol", Admission: AdmissionGame,
		New: func(c *Conn) Protocol {
			calls.Add(1)
			remoteIP.Store(c.IP())
			_, ok := c.nc.LocalAddr().(*net.UnixAddr)
			localUnix.Store(ok)
			select {
			case sawCall <- struct{}{}:
			default:
			}
			return newHold()
		},
	}
	login := Service{ID: 0x01, Name: "login protocol", Admission: AdmissionLogin, New: func(*Conn) Protocol { return newHold() }}
	m := NewManager(Options{Now: ck.now})
	if err := m.Add(login, 7171, netipLoop()); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(game, 7172, netipLoop()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(); m.Wait() })
	gate := newFence("boot")
	if err := m.EnableAdmissionControl(filepath.Join(dir, "control.sock"), gate); err != nil {
		t.Fatal(err)
	}
	a := m.admission()
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 60000}); !ok {
		t.Fatal("grant")
	}
	ip := uint32(0x0100007F)
	for i := 0; i < 11; i++ {
		if !m.acceptConnection(ip) {
			t.Fatalf("connection %d", i)
		}
	}
	ck.set(ck.now().Add(1001 * time.Millisecond))
	if m.acceptConnection(ip) {
		t.Fatal("public bucket stayed open")
	}
	m.limMu.Lock()
	before := m.connects[ip].count
	m.limMu.Unlock()
	c, err := net.Dial("unix", filepath.Join(dir, "g.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case <-sawCall:
	case <-servertest.Deadline(t):
		t.Fatal("private handler")
	}
	m.limMu.Lock()
	after := m.connects[ip].count
	m.limMu.Unlock()
	if after != before || m.acceptConnection(ip) {
		t.Fatalf("bucket count %d", after)
	}
	if remoteIP.Load() != ip || !localUnix.Load() {
		t.Fatalf("ip %x unix %v", remoteIP.Load(), localUnix.Load())
	}

	checked := make(chan struct{}, 1)
	a.setPeerHook(func(c net.Conn) bool {
		uc, ok := c.(*net.UnixConn)
		if !ok {
			t.Errorf("conn %T", c)
			return false
		}
		uid, err := peerUID(uc)
		if err != nil || uid != os.Getuid() {
			t.Errorf("uid %d: %v", uid, err)
		}
		select {
		case checked <- struct{}{}:
		default:
		}
		return false
	})
	rejected, err := net.Dial("unix", filepath.Join(dir, "g.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer rejected.Close()
	select {
	case <-checked:
	case <-servertest.Deadline(t):
		t.Fatal("credential check")
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls %d", calls.Load())
	}
}

func TestAdmission_RevokeClosesOnlyThatStream(t *testing.T) {
	dir := servertest.ShortSocketDir(t)
	held := newHold()
	game := Service{
		ID: 0x0A, SingleSocket: true, Name: "game protocol", Admission: AdmissionGame,
		New: func(*Conn) Protocol { return held },
	}
	login := Service{ID: 0x01, Name: "login protocol", Admission: AdmissionLogin, New: func(*Conn) Protocol { return newHold() }}
	m := NewManager(Options{})
	if err := m.Add(login, 7171, netipLoop()); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(game, 7172, netipLoop()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(); m.Wait() })
	gate := newFence("boot")
	if err := m.EnableAdmissionControl(filepath.Join(dir, "control.sock"), gate); err != nil {
		t.Fatal(err)
	}
	a := m.admission()
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 4, TTL: 60000}); !ok {
		t.Fatal("grant")
	}
	c, err := net.Dial("unix", filepath.Join(dir, "g.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitConn(t, held.got, "private session")
	a.execute(admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 4})
	waitCh(t, held.done, "revoked stream")
	waitID(t, gate.finished, "revoked ticket")
	if a.ingress.Load() != 0 {
		t.Fatalf("ingress %d", a.ingress.Load())
	}
	if _, err := os.Lstat(filepath.Join(dir, "g.sock")); !os.IsNotExist(err) {
		t.Fatalf("g.sock: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "l.sock")); !os.IsNotExist(err) {
		t.Fatalf("l.sock: %v", err)
	}
}

func TestAdmission_StopReturnsWhileOpenTicketWaits(t *testing.T) {
	gate := newFence("boot")
	entered := make(chan struct{})
	release := make(chan struct{})
	var released atomic.Bool
	var opened atomic.Bool
	unblock := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	gate.onOpen = func() {
		close(entered)
		<-release
		opened.Store(true)
	}
	m, a, dir := grantPrivatePair(t, gate)
	t.Cleanup(func() {
		unblock()
		m.Stop()
		m.Wait()
	})
	c, err := net.Dial("unix", filepath.Join(dir, "l.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	select {
	case <-entered:
	case <-servertest.Deadline(t):
		t.Fatal("ticket was not opened")
	}
	stopped := make(chan struct{})
	go func() {
		m.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-servertest.Deadline(t):
		t.Fatal("stop waited for the ticket")
	}
	if opened.Load() || a.ingress.Load() != 0 {
		t.Fatalf("opened %v ingress %d", opened.Load(), a.ingress.Load())
	}
	unblock()
	select {
	case id := <-gate.finished:
		if id == 0 {
			t.Fatal("ticket id 0")
		}
	case <-servertest.Deadline(t):
		t.Fatal("ticket did not finish")
	}
	if !opened.Load() {
		t.Fatal("ticket did not return")
	}
}

func TestAdmission_StoppedIngressClosesWithoutATicket(t *testing.T) {
	gate := newFence("boot")
	m, _, dir := grantPrivatePair(t, gate)
	t.Cleanup(func() {
		m.mu.Lock()
		m.stopping = false
		m.mu.Unlock()
		m.Stop()
		m.Wait()
	})
	m.mu.Lock()
	m.stopping = true
	m.mu.Unlock()
	c, err := net.Dial("unix", filepath.Join(dir, "l.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(servertest.FailureWait(t)))
	var buf [8]byte
	if _, err := c.Read(buf[:]); err == nil {
		t.Fatal("stopped ingress left the stream open")
	}
	gate.mu.Lock()
	n := gate.next
	gate.mu.Unlock()
	if n != 0 {
		t.Fatalf("tickets %d", n)
	}
}

func TestAdmission_StalePrivateAcceptDoesNotJoinTheNextGrant(t *testing.T) {
	gate := newFence("boot")
	m, a, dir := grantPrivatePair(t, gate)
	release := make(chan struct{})
	var released atomic.Bool
	free := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	t.Cleanup(func() {
		free()
		m.Stop()
		m.Wait()
	})
	started := make(chan struct{})
	var first atomic.Bool
	a.setPeerHook(func(net.Conn) bool {
		if first.CompareAndSwap(false, true) {
			close(started)
			<-release
		}
		return true
	})
	c, err := net.Dial("unix", filepath.Join(dir, "g.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	select {
	case <-started:
	case <-servertest.Deadline(t):
		t.Fatal("credential check did not start")
	}
	a.execute(admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 1})
	select {
	case got := <-gate.confirmed:
		if got.boot != "boot" || got.epoch != 1 || got.lease != 1 {
			t.Fatalf("cleanup boot %s epoch %d lease %d", got.boot, got.epoch, got.lease)
		}
	case <-servertest.Deadline(t):
		t.Fatal("cleanup did not return")
	}
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 2, TTL: 60000}); !ok {
		t.Fatal("second grant")
	}
	gate.mu.Lock()
	before := gate.next
	gate.mu.Unlock()
	free()
	_ = c.SetDeadline(time.Now().Add(servertest.FailureWait(t)))
	var buf [8]byte
	_, err = c.Read(buf[:])
	var timeout interface{ Timeout() bool }
	if err == nil || (errors.As(err, &timeout) && timeout.Timeout()) {
		t.Fatal("old stream stayed open")
	}
	next := grantKey{boot: "boot", epoch: 1, lease: 2}
	a.mu.Lock()
	streams := len(a.streams[next])
	var private int
	for _, live := range a.byConn {
		if live.private {
			private++
		}
	}
	a.mu.Unlock()
	gate.mu.Lock()
	after := gate.next
	gate.mu.Unlock()
	if streams != 0 || private != 0 || after != before {
		t.Fatalf("streams %d private %d tickets %d want %d", streams, private, after, before)
	}
}

func TestAdmission_ControlSocketRevokeReturnsSnapshotOrRejects(t *testing.T) {
	dir := servertest.ShortSocketDir(t)
	m := NewManager(Options{})
	registerAdmissionServices(t, m)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	gate := newFence("boot")
	var saw, bad atomic.Bool
	gate.onApply = func(cmd AdmissionCommand) {
		if cmd.Op != "revoke" {
			return
		}
		saw.Store(true)
		if cmd.OnlineKnown || cmd.Online != 0 {
			bad.Store(true)
		}
	}
	control := filepath.Join(dir, "control.sock")
	if err := m.EnableAdmissionControl(control, gate); err != nil {
		t.Fatal(err)
	}
	a := m.admission()
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 60000}); !ok {
		t.Fatal("grant")
	}
	cases := []struct {
		name      string
		req       admissionRequest
		wantState string
		wantProbe string
	}{
		{name: "other boot", req: admissionRequest{V: 1, Op: "revoke", Boot: "other", Epoch: 1, Lease: 1}},
		{name: "other epoch", req: admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 9, Lease: 1}},
		{name: "other lease", req: admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 9}},
		{
			name:      "draining grant",
			req:       admissionRequest{V: 1, Op: "revoke", Boot: "boot", Epoch: 1, Lease: 1},
			wantState: "closed",
			wantProbe: "pending",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply := dialControl(t, control, tc.req)
			if tc.wantState == "" {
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
	if !saw.Load() || bad.Load() {
		t.Fatalf("saw revoke %v bad online %v", saw.Load(), bad.Load())
	}
}

func grantPrivatePair(t *testing.T, gate *fenceGate) (*Manager, *admissionCtrl, string) {
	t.Helper()
	dir := servertest.ShortSocketDir(t)
	login := Service{ID: 0x01, Name: "login protocol", Admission: AdmissionLogin, New: func(*Conn) Protocol { return newHold() }}
	game := Service{ID: 0x0A, SingleSocket: true, Name: "game protocol", Admission: AdmissionGame, New: func(*Conn) Protocol { return newHold() }}
	m := NewManager(Options{StopGrace: time.Hour})
	if err := m.Add(login, 7171, netipLoop()); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(game, 7172, netipLoop()); err != nil {
		t.Fatal(err)
	}
	if err := m.EnableAdmissionControl(filepath.Join(dir, "control.sock"), gate); err != nil {
		t.Fatal(err)
	}
	a := m.admission()
	if _, ok := a.execute(admissionRequest{V: 1, Op: "grant", Boot: "boot", Epoch: 1, Lease: 1, TTL: 60000}); !ok {
		t.Fatal("grant")
	}
	return m, a, dir
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestShortSocketDirHoldsTheControlSocket(t *testing.T) {
	dir := servertest.ShortSocketDir(t)
	path := filepath.Join(dir, "control.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	_ = c.Close()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
}

func netipLoop() []netip.Addr {
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}
}

func dialControl(t *testing.T, path string, req admissionRequest) map[string]any {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(append(body, '\n')); err != nil {
		t.Fatal(err)
	}
	return readReply(t, c)
}
