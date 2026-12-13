// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package boot

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"weak"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

// Console hooks post the last task while the queue still accepts work.
func (r *shutdownRun) signal(sig syscall.Signal) {
	r.t.Helper()
	var postedLast, sawPreparing atomic.Bool
	hook := func(chunk string) {
		switch {
		case sig == syscall.SIGQUIT && strings.Contains(chunk, "> Saving server...") && !postedLast.Swap(true):
			// Post during the save callback to verify that SIGQUIT still accepts work at that point.
			r.rec.add("console:Saving server")
			if !r.s.Queue.Post(r.lastTask) {
				r.rec.add("last-task.refused-at-post")
			}
		case strings.Contains(chunk, "Preparing to") && !sawPreparing.Swap(true):
			// Post at the start of SIGTERM shutdown, before the queue stops accepting new work.
			r.rec.add("console:Preparing")
			if sig == syscall.SIGTERM {
				if !r.s.Queue.Post(r.lastTask) {
					r.rec.add("last-task.refused-at-post")
				}
				return
			}
			if r.s.Queue.Post(func() { r.rec.add("late-task.ran") }) {
				r.rec.add("shutdown.post-accepted")
			} else {
				r.rec.add("shutdown.post-refused")
			}
		}
	}
	r.probe.inspect = func() {
		if sig == syscall.SIGQUIT {
			// The queue refuses the last task on SIGQUIT, so make the timers due here.
			r.clock.advance(shutdownWindow.Milliseconds())
		}
		r.clock.events = nil
		if e := r.effects(); len(e) == 0 {
			r.rec.add("world:no-timer-effects")
		} else {
			r.rec.add("world:timer-effects:" + strings.Join(e, ","))
		}
	}
	r.console.hook.Store(&hook)
	name := "SIGTERM"
	if sig == syscall.SIGQUIT {
		name = "SIGQUIT"
	}
	r.rec.add("signal:" + name)
	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		r.t.Fatal(err)
	}
}

func shutdownSignalCase(t *testing.T, sig syscall.Signal, want []string) {
	r := shutdownStart(t)
	r.arm()
	r.signal(sig)
	if err := r.wait(); err != nil {
		t.Errorf("Run: %v", err)
	}
	r.rec.add("run:return")
	r.rec.log(t, sig.String())
	if d := shutdownOrderDiff(r.rec.order(), want); d != "" {
		t.Error(d)
	}
	for _, op := range []string{"timer.fired", "late-timer.fired", "late-task.ran"} {
		if r.rec.has(op) {
			t.Errorf("%s: the closure let run what the original discards", op)
		}
	}
	if err := r.s.DB.Query("SELECT 1;"); err == nil {
		t.Error("the bank remains open after the stop")
	}
	if r.s.Queue.Post(func() {}) {
		t.Error("the queue still accepts task after the stop")
	}
}

func TestShutdownSignalsRunTheirExpectedPhases(t *testing.T) {
	t.Run("control with live timers", shutdownLiveness)
	t.Run("SIGQUIT", func(t *testing.T) { shutdownSignalCase(t, syscall.SIGQUIT, shutdownWantSIGQUIT) })
	t.Run("SIGTERM", func(t *testing.T) { shutdownSignalCase(t, syscall.SIGTERM, shutdownWantSIGTERM) })
}

func TestSIGQUITReleasesPlayerLinkWithDelayedSocketClose860(t *testing.T) {
	for _, tc := range []struct {
		name  string
		gated bool
	}{
		{"socket closes after the queue stops", true},
		{"control without socket delay", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := newReleaseGate()
			if !tc.gated {
				gate.release()
			}
			s, env, wait := releaseStart(t, gate)
			alice := dialAlice(t, s, env.ports[1])
			p := removedOnQueue(t, s, func() *world.Player { return s.Game.PlayerByName("Alice") })
			if p == nil || !removedOnQueue(t, s, p.HasClient) {
				t.Fatal("Alice entered without a session")
			}

			if err := syscall.Kill(os.Getpid(), syscall.SIGQUIT); err != nil {
				t.Fatal(err)
			}
			if tc.gated {
				// Force the socket to close after the queue starts rejecting tasks.
				env.out.waitFor(t, 0, "Saving players and world data...", 15*time.Second)
				if s.Queue.Post(func() {}) {
					t.Fatal("the queue still accepts tasks during the final save")
				}
				select {
				case <-gate.open:
					t.Fatal("the socket had already closed before the queue stopped, so the race was not reproduced")
				default:
				}
				gate.release()
			}
			if err := wait(); err != nil {
				t.Errorf("Run: %v", err)
			}
			if err := alice.ExpectClosed(5 * time.Second); err != nil {
				t.Errorf("the closing of the wire changed: %v", err)
			}
			// Run has returned, so links left attached at shutdown cannot be released by the queue.
			if p.HasClient() {
				t.Error("the retired player still points to the session after Run returned")
			}
			if !p.IsRemoved() {
				t.Error("Alice continues in the world")
			}
		})
	}
}

func (r *sessionRun) sigquit() {
	r.t.Helper()
	var postedLast, sawPreparing atomic.Bool
	hook := func(chunk string) {
		switch {
		case strings.Contains(chunk, "> Saving server...") && !postedLast.Swap(true):
			r.rec.add("console:Saving server")
			if !r.s.Queue.Post(r.lastTask) {
				r.rec.add("last-task.refused-at-post")
			}
		case strings.Contains(chunk, "Preparing to") && !sawPreparing.Swap(true):
			r.rec.add("console:Preparing")
			if r.s.Queue.Post(func() { r.rec.add("late-task.ran") }) {
				r.rec.add("shutdown.post-accepted")
			} else {
				r.rec.add("shutdown.post-refused")
			}
		}
	}
	r.console.hook.Store(&hook)
	r.rec.add("signal:SIGQUIT")
	if err := syscall.Kill(os.Getpid(), syscall.SIGQUIT); err != nil {
		r.t.Fatal(err)
	}
}

func TestSIGQUITPersistsPlayerBeforeClosingStore860(t *testing.T) {
	r := sessionStart(t)
	r.login()
	r.sigquit()
	if err := r.wait(); err != nil {
		t.Errorf("Run: %v", err)
	}
	r.rec.add("run:return")
	r.rec.log(t, "SIGQUIT with an active session")

	got := sessionOps(r.rec.ops)
	if d := shutdownOrderDiff(got, sessionWantGo); d != "" {
		t.Errorf("Go order: %s", d)
	}
	// Allow the events within the forced logout to be reordered when comparing the shutdown sequence.
	if d := shutdownOrderDiff(sessionKickNeutral(got), sessionKickNeutral(sessionWantCpp)); d != "" {
		t.Errorf("outside the order of r3777 (otserv.cpp:224–227, game.cpp:203–218,6349–6367): %s", d)
	}
	if !slices.Equal(got, sessionWantCpp) {
		t.Logf("Forced logout event order differs:\n  Go: %s\n  Reference: %s",
			strings.Join(sessionKickOrder(got), " > "), strings.Join(sessionKickOrder(sessionWantCpp), " > "))
	}

	// Services.Wait waits for asynchronous socket closure before closing the store.
	closed, db := slices.Index(r.rec.ops, "net:conn-closed"), slices.Index(r.rec.ops, "db:close")
	if closed < 0 || db < 0 || closed > db {
		t.Errorf("net:conn-closed=%d should come before db:close=%d", closed, db)
	}
	for _, op := range []string{"late-timer.fired", "late-task.ran", "persist:player:state"} {
		if r.rec.has(op) {
			t.Errorf("%s: closure let run what the original does not do", op)
		}
	}

	// The in-memory change reached the database before the store closed.
	check, err := sql.Open("sqlite", r.env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var value string
	if err := check.QueryRow(`SELECT value FROM player_storage WHERE player_id = 11 AND "key" = 30002`).Scan(&value); err != nil || value != "73" {
		t.Errorf("storage after SIGQUIT=%q (%v)", value, err)
	}
	if err := r.s.DB.Query("SELECT 1;"); err == nil {
		t.Error("the bank remains open after the stop")
	}
	if r.s.Queue.Post(func() {}) {
		t.Error("the queue still accepts task after the stop")
	}
}

func TestSIGTERMReportsSaveFailure(t *testing.T) {
	r := sessionStart(t)
	client := dialAlice(t, r.s, r.env.ports[1])
	store := &logoutSaveFailureStore{}
	d := armLogoutSaveFailure(t, r.s, r.env, store)

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := r.wait(); err == nil || !strings.Contains(err.Error(), "failed to save players during shutdown: Alice") {
		t.Errorf("Run after failure at SIGTERM = %v", err)
	}
	want := []logoutSaveAttempt{{preSave: true}, {preSave: true}, {preSave: true}}
	if !slices.Equal(store.attempts, want) {
		t.Errorf("Attempts at SIGTERM: %v, expected %v", store.attempts, want)
	}
	if row, err := readLogoutSavedPlayer(d); err != nil || row != (logoutSavedPlayerRow{online: 1}) {
		t.Errorf("SIGTERM rollback: %+v (%v)", row, err)
	}
	if err := client.ExpectClosed(5 * time.Second); err != nil {
		t.Errorf("socket after failure at SIGTERM: %v", err)
	}
}

func TestSIGQUITReportsLogoutAndFinalSaveFailure(t *testing.T) {
	r := sessionStart(t)
	client := dialAlice(t, r.s, r.env.ports[1])
	store := &logoutSaveFailureStore{}
	d := armLogoutSaveFailure(t, r.s, r.env, store)

	r.sigquit()
	if err := r.wait(); err == nil || !strings.Contains(err.Error(), "failed to save players during shutdown: Alice") ||
		!strings.Contains(err.Error(), logoutSaveRejectedMessage) {
		t.Errorf("Run after logout and global save failures: %v", err)
	}
	want := []logoutSaveAttempt{{preSave: true}, {preSave: true}, {preSave: true}}
	if !slices.Equal(store.attempts, want) {
		t.Errorf("Attempts at SIGQUIT: %v, expected %v", store.attempts, want)
	}
	if row, err := readLogoutSavedPlayer(d); err != nil || row != (logoutSavedPlayerRow{online: 1}) {
		t.Errorf("SIGQUIT rollback: %+v (%v)", row, err)
	}
	out := r.env.out.String()
	requireInOrder(t, out, "> Saving server...", "Preparing to", "shut down the server... failed.")
	if strings.Contains(out, "shut down the server... done.") || strings.Contains(out, "> SAVE: Complete") {
		t.Error("The SIGQUIT announced success despite the rollback")
	}
	if err := client.ExpectClosed(5 * time.Second); err != nil {
		t.Errorf("The session did not close at SIGQUIT: %v", err)
	}
}

// finalCut runs before the global save of the shutdown.
type finalCut struct {
	persist.WorldSaveWriter
	before func()
}

func (w finalCut) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	w.before()
	return w.WorldSaveWriter.SaveWorld(ctx, batch)
}

// A player whose logout save failed stays online, and the final cut stores it.
func TestSIGQUITRecoversInFinalFlush(t *testing.T) {
	r := sessionStart(t)
	client := dialAlice(t, r.s, r.env.ports[1])
	store := &logoutSaveFailureStore{}
	d := armLogoutSaveFailure(t, r.s, r.env, store)

	var beforeFinal logoutSavedPlayerRow
	var readErr, dropErr error
	var enteredFinal bool
	if !removedOnQueue(t, r.s, func() bool {
		r.s.Game.WrapWorldSaveWriter(func(w persist.WorldSaveWriter) persist.WorldSaveWriter {
			return finalCut{w, func() {
				enteredFinal = len(store.attempts) == 3
				beforeFinal, readErr = readLogoutSavedPlayer(d)
				_, dropErr = d.Exec("DROP TRIGGER reject_logout_storage_save")
			}}
		})
		return true
	}) {
		t.Fatal("the queue did not install the recovery probe")
	}

	r.sigquit()
	if err := r.wait(); err != nil {
		t.Errorf("Run returned error after recovery: %v", err)
	}
	want := []logoutSaveAttempt{{preSave: true}, {preSave: true}, {preSave: true}}
	if !enteredFinal || !slices.Equal(store.attempts, want) {
		t.Errorf("attempts at SIGQUIT: %v, expected %v (final cut after them=%v)", store.attempts, want, enteredFinal)
	}
	if readErr != nil || dropErr != nil || beforeFinal != (logoutSavedPlayerRow{online: 1}) {
		t.Errorf("line before final cut: %+v (reading=%v, trigger removal=%v)", beforeFinal, readErr, dropErr)
	}
	if row, err := readLogoutSavedPlayer(d); err != nil ||
		row.storage != (sql.NullString{String: logoutSaveStorageValue, Valid: true}) {
		t.Errorf("line after final cut: %+v (%v)", row, err)
	}
	out := r.env.out.String()
	requireInOrder(t, out, "> Saving server...", "Preparing to", "shut down the server... done.")
	if strings.Contains(out, "shut down the server... failed.") {
		t.Error("the final cut recovered the player, but the console announced failure")
	}
	if err := client.ExpectClosed(5 * time.Second); err != nil {
		t.Errorf("The session did not close at SIGQUIT: %v", err)
	}
}

func projectSignalShutdownEvents(ops []string) []string {
	// A connection can close between listeners in the same shutdown phase.
	return slices.Compact(slices.DeleteFunc(slices.Clone(ops), func(op string) bool {
		return isConnectionCloseEvent(op) || strings.HasPrefix(op, "persist:")
	}))
}

func TestShutdownSignalClosesListenersBeforeDatabaseAndSavesPlayer860(t *testing.T) {
	t.Run("listener order control", func(t *testing.T) {
		want := []string{"net:listener-close", "db:close"}
		interleaved := []string{"net:listener-close", "net:conn-close", "net:listener-close", "db:close"}
		if diff := shutdownOrderDiff(projectSignalShutdownEvents(interleaved), want); diff != "" {
			t.Error(diff)
		}
		late := []string{"net:listener-close", "db:close", "net:listener-close"}
		if shutdownOrderDiff(projectSignalShutdownEvents(late), want) == "" {
			t.Error("Listener closed after the bank and the comparison accepted")
		}
	})
	t.Run("control with live timers", shutdownLiveness)
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
		want []string
	}{
		{"SIGQUIT", syscall.SIGQUIT, shutdownWantSIGQUIT},
		{"SIGTERM", syscall.SIGTERM, shutdownWantSIGTERM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := shutdownStart(t)
			d, err := sql.Open("sqlite", r.env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			seedAlice(t, d)
			if err := r.s.DB.Query("SELECT 1;"); err != nil {
				t.Fatal(err)
			}
			c := dialAlice(t, r.s, r.env.ports[1])
			if _, err := c.WaitOp(0x64, 3*time.Second); err != nil {
				t.Fatalf("map of Alice: %v", err)
			}
			player := removedOnQueue(t, r.s, func() *world.Player {
				r.s.Game.Players = sessionStore{PlayerRecords: r.s.Game.Players, rec: r.rec}
				r.s.Game.WrapWorldSaveWriter(func(w persist.WorldSaveWriter) persist.WorldSaveWriter { return sessionWriter{w, r.rec} })
				p := r.s.Game.PlayerByName("Alice")
				if p == nil || !p.HasClient() || !p.SetStorage(30002, "73") {
					return nil
				}
				return p
			})
			if player == nil {
				t.Fatal("Alice was not online with storage in memory")
			}

			mapRef := weak.Make(r.s.Game.Map)
			if mapRef.Value() == nil {
				t.Fatal("map missing before shutdown")
			}
			listeners := r.s.Services.Addrs()
			r.arm()
			r.signal(tc.sig)
			if err := r.wait(); err != nil {
				t.Fatal(err)
			}
			r.rec.add("run:return")
			if err := c.ExpectClosed(3 * time.Second); err != nil {
				t.Errorf("socket 8.60: %v", err)
			}
			if !player.IsRemoved() || player.HasClient() {
				t.Errorf("Alice after stop: removed=%t with session=%t", player.IsRemoved(), player.HasClient())
			}

			// The SIGQUIT kick can close the game socket during the save.
			// Both sockets must close before SQLite for either signal.
			want := slices.DeleteFunc(slices.Clone(tc.want), isConnectionCloseEvent)
			got := projectSignalShutdownEvents(r.rec.ops)
			if diff := shutdownOrderDiff(got, want); diff != "" {
				r.rec.log(t, tc.name)
				t.Error(diff)
			}
			logoutSave := slices.Index(r.rec.ops, "persist:player:logout")
			lastEnd := slices.Index(r.rec.ops, "last-task.end")
			listener := slices.Index(r.rec.ops, "net:listener-close")
			saving := slices.Index(r.rec.ops, "console:Saving server")
			if logoutSave < 0 || (tc.sig == syscall.SIGQUIT && logoutSave >= saving) ||
				(tc.sig == syscall.SIGTERM && (logoutSave <= lastEnd || logoutSave >= listener)) {
				t.Errorf("Logout save occurred out of order for %s: %v", tc.name, r.rec.ops)
			}
			dbAt := slices.Index(r.rec.ops, "db:close")
			closed := 0
			listenersClosed := 0
			for i, op := range r.rec.ops {
				if op == "net:listener-close" {
					listenersClosed++
				}
				if isConnectionCloseEvent(op) {
					closed++
					if dbAt < 0 || i > dbAt {
						t.Errorf("%d connection closed after bank: %v", closed, r.rec.ops)
					}
				}
			}
			if closed != 2 {
				t.Errorf("connection closures=%d, expected 2 (game and idle login)", closed)
			}
			if listenersClosed != len(listeners) {
				t.Errorf("listeners closures=%d, expected %d", listenersClosed, len(listeners))
			}

			if r.s.Game.Map != nil {
				t.Error("Withheld server still points to the map after Run")
			}
			runtime.GC()
			if mapRef.Value() != nil {
				t.Error("map is still reachable after Run")
			}
			runtime.KeepAlive(r.s)
			if got := r.s.Game.LifecycleState(); got != (world.LifecycleState{}) {
				t.Errorf("Spawn/raid retained after Run: %+v", got)
			}
			if r.s.Queue.Post(func() {}) {
				t.Error("queue still accepts task after Run")
			}
			if err := r.s.DB.Query("SELECT 1;"); err == nil {
				t.Error("Handle SQLite still accepts query after Run")
			}
			var value string
			if err := d.QueryRow(`SELECT value FROM player_storage WHERE player_id = 11 AND "key" = 30002`).Scan(&value); err != nil || value != "73" {
				t.Errorf("storage persisted=%q, error=%v", value, err)
			}
		})
	}
}

// SIGINT and SIGTERM close the listeners and the store after the queue starts.
func TestRunStopsCleanOnSignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			root := refRoot(t)
			t.Chdir(root)
			env := newTestEnv(t, root, "", true)
			var listeners []net.Listener
			listen := env.opts.listen
			env.opts.listen = func(addr netip.AddrPort) (net.Listener, error) {
				l, err := listen(addr)
				if err == nil {
					listeners = append(listeners, l)
				}
				return l, err
			}
			s, done := startRun(t, env)
			if ports := s.Services.Ports(); len(listeners) != len(ports) {
				t.Fatalf("listeners open: %d, configured doors: %v", len(listeners), ports)
			}
			for _, l := range listeners {
				c, err := net.DialTimeout("tcp4", l.Addr().String(), 2*time.Second)
				if err != nil {
					t.Fatalf("listener %s: %v", l.Addr(), err)
				}
				c.Close()
			}
			onQueue(t, s)

			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Run: %v", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("Run didn't come back after %v", sig)
			}
			out := env.out.String()
			if !strings.Contains(out, "Preparing to shut down the server... done.") {
				t.Errorf("The summary of the stop was missing:\n%s", out)
			}
			requireInOrder(t, out, "Listening:", "Database: sqlite | Map:", "Go heap:", "server Online!",
				"Saving players and world data...", "Save completed in")
			if !strings.Contains(out, "server Online!\n\n[") || strings.Contains(out, "server Online!\n\n\n") {
				t.Errorf("End of line different from the original:\n%q", out[strings.Index(out, "server Online!"):])
			}
			if s.Queue.Post(func() {}) {
				t.Error("the queue still accepts tasks after the stop")
			}
			// The OS can reuse the port immediately after the listener closes.
			for _, l := range listeners {
				if err := l.Close(); !errors.Is(err, net.ErrClosed) {
					t.Errorf("listener %s was not closed: %v", l.Addr(), err)
				}
			}
			if err := s.DB.Query("SELECT 1;"); err == nil {
				t.Error("the bank remains open after the stop")
			}
		})
	}
}

func TestRunStopsCleanOnContext(t *testing.T) {
	env := newReservedEnv(t, "")
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v", err)
	}
	t.Cleanup(s.Close)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run didn't come back after cancellation")
	}
	if !strings.Contains(env.out.String(), "Preparing to shut down the server... done.") {
		t.Fatal("cancellation did not pass the game shutdown")
	}
}

// Catch SIGHUP, SIGCONT and SIGTRAP. SIGTRAP would otherwise kill the process;
// the handlers here leave the server and the queue responsive.
func TestRunSurvivesPendingSignals(t *testing.T) {
	env := newReservedEnv(t, "")
	s, done := startRun(t, env)
	for _, sig := range []syscall.Signal{syscall.SIGCONT, syscall.SIGTRAP, syscall.SIGHUP} {
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
	}
	env.out.waitFor(t, 0, "> Saving server...", 5*time.Second)
	onQueue(t, s)
	select {
	case <-done:
		t.Fatal("Run came back without a stop.")
	default:
	}
	s.Shutdown()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run didn't come back after Shutdown.")
	}
}

func TestSIGQUITSavesActivePlayer(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail bool
	}{{"commit", false}, {"rollback", true}} {
		t.Run(tc.name, func(t *testing.T) {
			env := newReservedEnv(t, "")
			d, err := sql.Open("sqlite", env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			seedAlice(t, d)
			if tc.fail {
				if _, err := d.Exec(`CREATE TRIGGER reject_save BEFORE INSERT ON player_storage BEGIN SELECT RAISE(ABORT, 'save test'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.Close(); err != nil {
				t.Fatal(err)
			}

			s, done := startRun(t, env)
			stopped := false
			defer func() {
				if stopped {
					return
				}
				s.Shutdown()
				select {
				case <-done:
				case <-time.After(15 * time.Second):
					t.Error("Run did not return during cleanup")
				}
			}()
			dialAlice(t, s, env.ports[1])
			changed := make(chan bool, 1)
			if !s.Queue.Post(func() {
				p := s.Game.PlayerByName("Alice")
				changed <- p != nil && p.HasClient() && p.SetStorage(30002, "73")
			}) {
				t.Fatal("queue rejected the in-memory change")
			}
			select {
			case ok := <-changed:
				if !ok {
					t.Fatal("character was not active with the memory change")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("change job not finished")
			}
			if err := syscall.Kill(os.Getpid(), syscall.SIGQUIT); err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-done:
				stopped = true
			case <-time.After(15 * time.Second):
				t.Fatal("Run didn't return after SIGQUIT")
			}
			if tc.fail {
				if err == nil || !strings.Contains(err.Error(), "Alice") || !strings.Contains(env.out.String(), "server... failed.") {
					t.Errorf("Save failure did not reach the result of the stop: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}

			check, err := sql.Open("sqlite", env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			defer check.Close()
			var value string
			err = check.QueryRow(`SELECT value FROM player_storage WHERE player_id = 11 AND "key" = 30002`).Scan(&value)
			if tc.fail {
				if err != sql.ErrNoRows {
					t.Errorf("failed save recorded storage=%q (%v)", value, err)
				}
			} else if err != nil || value != "73" {
				t.Errorf("storage after SIGQUIT=%q (%v)", value, err)
			}
		})
	}
}

func TestNotifySignalsIgnoresSIGCHLD(t *testing.T) {
	ch := make(chan os.Signal, 2)
	stop, err := notifySignals(ch)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	delivered := make(chan os.Signal, 1)
	signal.Notify(delivered, syscall.SIGCHLD)
	defer signal.Stop(delivered)
	if err := syscall.Kill(os.Getpid(), syscall.SIGCHLD); err != nil {
		t.Fatal(err)
	}
	select {
	case <-delivered:
	case <-time.After(2 * time.Second):
		t.Fatal("SIGCHLD was not delivered to the control subscriber")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	select {
	case sig := <-ch:
		if sig != syscall.SIGCONT {
			t.Fatalf("unexpected signal: %v", sig)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SIGCONT was not delivered")
	}
	stop()
	select {
	case sig := <-ch:
		t.Fatalf("unexpected signal: %v", sig)
	default:
	}
}
