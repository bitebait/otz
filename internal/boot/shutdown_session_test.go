// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"database/sql"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

// Queue the player-session release when the kick is requested so it can run even if the socket closes after the queue stops accepting work.
// The fixture delays socket closure until OnClose can no longer post. Only release queued
// by the close request (Session.Disconnect) can reach the removed player.

// releaseGate delays closure of the game socket.
type releaseGate struct {
	open    chan struct{}
	once    sync.Once
	expired atomic.Bool
}

func newReleaseGate() *releaseGate { return &releaseGate{open: make(chan struct{})} }

func (g *releaseGate) release() { g.once.Do(func() { close(g.open) }) }

type gatedListener struct {
	net.Listener
	gate *releaseGate
}

func (l *gatedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &gatedConn{Conn: c, gate: l.gate}, nil
}

type gatedConn struct {
	net.Conn
	gate *releaseGate
	once sync.Once
}

// Close waits up to 15 s for the game socket gate to avoid hanging the test.
func (c *gatedConn) Close() error {
	c.once.Do(func() {
		select {
		case <-c.gate.open:
		case <-time.After(15 * time.Second):
			c.gate.expired.Store(true)
		}
	})
	return c.Conn.Close()
}

func releaseStart(t *testing.T, gate *releaseGate) (*Server, *testEnv, func() error) {
	t.Helper()
	root := refRoot(t)
	t.Chdir(root)
	env := newTestEnv(t, root, "statusTimeout=0\naccountManager=false\n", true)
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	seedAlice(t, d)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	spawns := filepath.Join(env.dir, "spawns.xml") // No monsters near Alice.
	if err := os.WriteFile(spawns, []byte("<spawns/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.SpawnFile = spawns }
	listen := env.opts.listen
	env.opts.listen = func(a netip.AddrPort) (net.Listener, error) {
		ln, err := listen(a)
		if err != nil {
			return nil, err
		}
		if int(a.Port()) == env.ports[1] {
			return &gatedListener{Listener: ln, gate: gate}, nil
		}
		return ln, nil
	}
	s, done := startRun(t, env)
	var finished bool
	t.Cleanup(func() {
		if !finished {
			s.Shutdown()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Error("Run did not return during cleanup")
			}
		}
		if gate.expired.Load() {
			t.Error("socket close gate expired before the test released it")
		}
	})
	t.Cleanup(gate.release) // Runs before shutdown above so cleanup cannot leave the socket blocked.
	wait := func() error {
		select {
		case err := <-done:
			finished = true
			return err
		case <-time.After(30 * time.Second):
			t.Fatal("Run did not return")
			return nil
		}
	}
	return s, env, wait
}

// Forced logout and the world save must complete before shutdown closes the game services and store.
// Go saves for logout before closing or marking offline. The equivalence check sorts
// the kick segment on both sides and compares the rest in order.

type sessionListener struct {
	net.Listener
	rec  *shutdownRecorder
	once sync.Once
}

func (l *sessionListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &sessionConn{Conn: c, rec: l.rec}, nil
}

func (l *sessionListener) Close() error {
	l.once.Do(func() { l.rec.add("net:listener-close") })
	return l.Listener.Close()
}

// sessionConn separates the synchronous close request (SetReadDeadline(now)) from
// asynchronous socket closure (Conn.Close in the connection goroutine).
type sessionConn struct {
	net.Conn
	rec       *shutdownRecorder
	reqOnce   sync.Once
	closeOnce sync.Once
}

func (c *sessionConn) SetReadDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		c.reqOnce.Do(func() { c.rec.add("net:conn-close-request") })
	}
	return c.Conn.SetReadDeadline(t)
}

func (c *sessionConn) Close() error {
	c.closeOnce.Do(func() { c.rec.add("net:conn-closed") })
	return c.Conn.Close()
}

type sessionScripts struct {
	world.GameScripts
	rec *shutdownRecorder
}

func (s sessionScripts) GlobalShutdown() {
	s.rec.add("script:global-shutdown")
	s.GameScripts.GlobalShutdown()
}

func (s sessionScripts) OnLogout(p *world.Player, force bool) bool {
	s.rec.add("script:logout:force=" + strconv.FormatBool(force))
	return s.GameScripts.OnLogout(p, force)
}

// sessionStore records after the call returns and the row is already in the database.
type sessionStore struct {
	persist.PlayerRecords
	rec *shutdownRecorder
}

func (s sessionStore) SavePlayer(r *persist.PlayerRecord, preSave, shallow bool) bool {
	ok := s.PlayerRecords.SavePlayer(r, preSave, shallow)
	op := "persist:player:state"
	if preSave {
		op = "persist:player:logout"
	}
	if !ok {
		op += ":failed"
	}
	s.rec.add(op)
	return ok
}

// sessionWriter records the logout save, now a one-player transfer.
type sessionWriter struct {
	persist.WorldSaveWriter
	rec *shutdownRecorder
}

func (w sessionWriter) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	result := w.WorldSaveWriter.Transfer(ctx, batch)
	if len(batch.Players) == 1 && len(batch.Houses) == 0 && batch.Players[0].PreSave {
		op := "persist:player:logout"
		if result.Outcome != persist.WorldSaveCommitted {
			op += ":failed"
		}
		w.rec.add(op)
	}
	return result
}

// ExecuteSessionWrite records the presence write that publishes the player's online state.
func (w sessionWriter) ExecuteSessionWrite(ctx context.Context, write persist.SessionWrite) persist.WorldSaveResult {
	result := w.WorldSaveWriter.(persist.SessionWriteExecutor).ExecuteSessionWrite(ctx, write)
	if presence, ok := write.Payload.(persist.PresenceWrite); ok {
		w.rec.add("persist:online=" + strconv.FormatBool(presence.Online != 0))
	}
	return result
}

func (s sessionStore) UpdateOnlineStatus(guid uint32, login bool) bool {
	ok := s.PlayerRecords.UpdateOnlineStatus(guid, login)
	s.rec.add("persist:online=" + strconv.FormatBool(login))
	return ok
}

type sessionRun struct {
	t        *testing.T
	env      *testEnv
	s        *Server
	rec      *shutdownRecorder
	console  *shutdownConsole
	done     chan error
	finished atomic.Bool
}

func sessionStart(t *testing.T) *sessionRun {
	t.Helper()
	root := refRoot(t)
	t.Chdir(root)
	env := newTestEnv(t, root, "statusTimeout=0\naccountManager=false\n", true)
	r := &sessionRun{t: t, env: env, rec: &shutdownRecorder{}, done: make(chan error, 1)}
	r.console = &shutdownConsole{syncBuf: env.out}
	env.opts.Stdout = r.console

	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	seedAlice(t, d)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	spawns := filepath.Join(env.dir, "spawns.xml") // No monsters near Alice.
	if err := os.WriteFile(spawns, []byte("<spawns/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.opts.beforeLoadSpawns = func(_ *Server, hdr *otbm.Header) { hdr.SpawnFile = spawns }
	listen := env.opts.listen
	env.opts.listen = func(a netip.AddrPort) (net.Listener, error) {
		ln, err := listen(a)
		if err != nil {
			return nil, err
		}
		return &sessionListener{Listener: ln, rec: r.rec}, nil
	}

	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	r.s = s
	s.DB = shutdownDB{Handle: s.DB, rec: r.rec}
	s.Game.Players = sessionStore{PlayerRecords: s.Game.Players, rec: r.rec}
	s.Game.WrapWorldSaveWriter(func(w persist.WorldSaveWriter) persist.WorldSaveWriter { return sessionWriter{w, r.rec} })
	s.Game.Scripts = sessionScripts{GameScripts: s.Game.Scripts, rec: r.rec}
	s.out.mu.Lock()
	inner := s.out.w
	s.out.mu.Unlock()
	s.out.set(&shutdownTee{Writer: inner, hook: &r.console.hook})
	t.Cleanup(func() {
		if !r.finished.Load() {
			s.Shutdown()
			select {
			case <-r.done:
			case <-time.After(15 * time.Second):
				t.Error("Run did not return during cleanup")
			}
		}
		s.Close()
	})

	go func() { r.done <- s.Run() }()
	env.out.waitFor(t, 0, "server Online!", 30*time.Second)
	return r
}

// login authenticates Alice over 8.60 and changes storage in memory only.
func (r *sessionRun) login() {
	r.t.Helper()
	dialAlice(r.t, r.s, r.env.ports[1])
	changed := make(chan bool, 1)
	if !r.s.Queue.Post(func() {
		p := r.s.Game.PlayerByName("Alice")
		changed <- p != nil && p.HasClient() && p.SetStorage(30002, "73")
	}) {
		r.t.Fatal("queue rejected the in-memory change")
	}
	select {
	case ok := <-changed:
		if !ok {
			r.t.Fatal("the Alice was not active with the memory change")
		}
	case <-time.After(5 * time.Second):
		r.t.Fatal("change job not finished")
	}
}

func (r *sessionRun) lastTask() {
	r.rec.add("last-task.begin")
	if r.s.Queue.AddEvent(time.Minute, func() { r.rec.add("late-timer.fired") }) == 0 {
		r.rec.add("last-task.event-refused")
	} else {
		r.rec.add("last-task.event-accepted")
	}
	if r.s.Queue.Post(func() { r.rec.add("late-task.ran") }) {
		r.rec.add("last-task.post-accepted")
	} else {
		r.rec.add("last-task.post-refused")
	}
	r.rec.add("last-task.end")
}

func (r *sessionRun) wait() error {
	r.t.Helper()
	select {
	case err := <-r.done:
		r.finished.Store(true)
		return err
	case <-time.After(40 * time.Second):
		r.t.Fatal("Run did not return")
		return nil
	}
}

// Check asynchronous connection closure against store closure separately from the signal sequence.
var sessionWantGo = []string{
	"signal:SIGQUIT",
	"console:Preparing",
	"shutdown.post-refused",
	"script:global-shutdown",
	"script:logout:force=true",
	"persist:player:logout",
	"persist:online=false",
	"net:conn-close-request",
	"console:Saving server",
	"last-task.refused-at-post",
	"net:listener-close",
	"db:close",
	"run:return",
}

var sessionWantCpp = []string{
	"signal:SIGQUIT",
	"console:Preparing",
	"shutdown.post-refused",
	"script:global-shutdown",
	"script:logout:force=true",
	"net:conn-close-request",
	"persist:online=false",
	"persist:player:logout",
	"console:Saving server",
	"last-task.refused-at-post",
	"net:listener-close",
	"db:close",
	"run:return",
}

var sessionKick = []string{"persist:player:logout", "persist:online=false", "net:conn-close-request"}

func init() {
	for op, anchor := range map[string]string{
		"script:global-shutdown":   "game.cpp:206 g_globalEvents->execute(GLOBALEVENT_SHUTDOWN)",
		"script:logout:force=true": "game.cpp:208–211 kickPlayer(true, true) → protocolgame.cpp:323 playerLogout(force)",
		"persist:player:logout":    "player.cpp:1511–1516 savePlayer (C++: after connection->close)",
		"persist:online=false":     "player.cpp:1507 updateOnlineStatus(false) (C++: before saving)",
		"net:conn-close-request":   "protocolgame.cpp:340 connection->close() (C++: before saving)",
		"net:conn-closed":          "Connection::closeSocket, in the connection goroutine",
	} {
		shutdownAnchors[op] = anchor
	}
}

// sessionOps returns the order from the signal, excluding asynchronous socket closure.
func sessionOps(ops []string) []string {
	i := slices.Index(ops, "signal:SIGQUIT")
	if i < 0 {
		return nil
	}
	var out []string
	for _, op := range ops[i:] {
		if op == "net:conn-closed" {
			continue
		}
		if len(out) == 0 || out[len(out)-1] != op {
			out = append(out, op)
		}
	}
	return out
}

// sessionKickNeutral sorts events between scripted logout and the server save.
// All other positions are compared in order.
func sessionKickNeutral(seq []string) []string {
	out := slices.Clone(seq)
	var idx []int
	for i, op := range out {
		if slices.Contains(sessionKick, op) {
			idx = append(idx, i)
		}
	}
	vals := make([]string, len(idx))
	for k, i := range idx {
		vals[k] = out[i]
	}
	slices.Sort(vals)
	for k, i := range idx {
		out[i] = vals[k]
	}
	return out
}

func sessionKickOrder(seq []string) []string {
	var out []string
	for _, op := range seq {
		if slices.Contains(sessionKick, op) {
			out = append(out, op)
		}
	}
	return out
}

// The comparison accepts both expected sequences and rejects reversal, adjacent swaps, missing events, and out-of-order cleanup.
func TestShutdownOrderDiffRejectsInvalidSessionLifecycle(t *testing.T) {
	for _, want := range [][]string{sessionWantGo, sessionWantCpp} {
		if d := shutdownOrderDiff(slices.Clone(want), want); d != "" {
			t.Fatalf("the expected order was refused: %s", d)
		}
	}
	if d := shutdownOrderDiff(sessionKickNeutral(sessionWantGo), sessionKickNeutral(sessionWantCpp)); d != "" {
		t.Fatalf("the kick projection should equal Go and C++: %s", d)
	}
	neutral := sessionKickNeutral(sessionWantCpp)
	rev := slices.Clone(neutral)
	slices.Reverse(rev)
	if shutdownOrderDiff(rev, neutral) == "" {
		t.Error("the reverse order was accepted.")
	}
	for i := 0; i+1 < len(neutral); i++ {
		sw := slices.Clone(neutral)
		sw[i], sw[i+1] = sw[i+1], sw[i]
		if neutral[i] != neutral[i+1] && shutdownOrderDiff(sw, neutral) == "" {
			t.Errorf("%s/%s accepted", neutral[i], neutral[i+1])
		}
	}
	for i := range neutral {
		if shutdownOrderDiff(slices.Delete(slices.Clone(neutral), i, i+1), neutral) == "" {
			t.Errorf("without %s accepted", neutral[i])
		}
	}
	for _, pair := range [][2]string{
		{"script:logout:force=true", "console:Saving server"},  // server save before kick
		{"persist:player:logout", "last-task.refused-at-post"}, // no task is accepted during the cut
		{"console:Saving server", "net:listener-close"},        // network closes before save
		{"net:listener-close", "db:close"},                     // database closes before network
	} {
		sw := slices.Clone(neutral)
		a, b := slices.Index(sw, pair[0]), slices.Index(sw, pair[1])
		if a < 0 || b < 0 {
			t.Fatalf("marker missing: %v", pair)
		}
		sw[a], sw[b] = sw[b], sw[a]
		if shutdownOrderDiff(sw, neutral) == "" {
			t.Errorf("Inversion %s/%s accepted", pair[0], pair[1])
		}
	}
	// The server save must leave the kicked session's state alone.
	withState := slices.Insert(slices.Clone(neutral), slices.Index(neutral, "console:Saving server")+1, "persist:player:state")
	if shutdownOrderDiff(withState, neutral) == "" {
		t.Error("persist:player:state accepted")
	}
}
