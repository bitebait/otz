// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// A logout request must still close the session after its player has been removed from the world.
// Releasing the session clears the removed player's client link.
// A dead player is marked removed before the logout packet arrives.
// A kick or script removal disconnects the client before removing its player from the map.
// Cover logout around a queued kick, kick alone, and replacement login with a pending write.
// The Session.parseLogout fallback handles removal without Disconnect. The direct proof is
// internal/protogame/logout_removed_test.go; the four wire cases also passed with Disconnect suppressed.

func removedStart(t *testing.T) (*Server, *testEnv) {
	t.Helper()
	env := newGameplayEnv(t, "statusTimeout=0\naccountManager=false\n")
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
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("Run did not return during cleanup")
		}
	})
	return s, env
}

// removedOnQueue runs f on the queue and returns its result.
func removedOnQueue[T any](t *testing.T, s *Server, f func() T) T {
	t.Helper()
	out := make(chan T, 1)
	if !s.Queue.Post(func() { out <- f() }) {
		t.Fatal("queue rejected task")
	}
	select {
	case v := <-out:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("task did not run")
		var zero T
		return zero
	}
}

// removedSessionWritesSettled returns after every session write accepted so far has completed on the queue.
// The ordered writer serializes the writes, so the record row behind them is a barrier; it is the
// cheapest write that needs no player.
func removedSessionWritesSettled(t *testing.T, s *Server) {
	t.Helper()
	settled := make(chan struct{})
	if !removedOnQueue(t, s, func() bool {
		return s.Game.StoreOnlineRecord(persist.RecordWrite{}, func() { close(settled) })
	}) {
		t.Fatal("session writer rejected the settle write")
	}
	select {
	case <-settled:
	case <-servertest.Deadline(t):
		t.Fatal("session writes did not settle")
	}
}

func removedAlice(t *testing.T, s *Server) *world.Player {
	t.Helper()
	return removedOnQueue(t, s, func() *world.Player { return s.Game.PlayerByName("Alice") })
}

func removedClosed(t *testing.T, c *testclient.Game, allowReset bool) {
	t.Helper()
	err := c.ExpectClosed(5 * time.Second)
	switch {
	case err == nil:
		t.Log("old socket: EOF")
	case errors.Is(err, testclient.ErrTruncatedFrame):
		t.Fatalf("old socket closed during a frame: %v", err)
	case allowReset && isConnReset(err):
		// TCP can reset if the kick leaves unread bytes.
		t.Log("old socket: RST")
	default:
		t.Fatalf("Old socket closure: %v", err)
	}
}

func removedCheckLateLogout(t *testing.T, err error) {
	t.Helper()
	switch {
	case err == nil:
		t.Log("late writing of 0x14: accepted")
	case errors.Is(err, syscall.EPIPE), isConnReset(err), errors.Is(err, net.ErrClosed):
		t.Logf("Late writing of 0x14: %v", err)
	default:
		t.Fatalf("Late writing of 0x14: %v", err)
	}
}

func removedConns(t *testing.T, s *Server, want int) {
	t.Helper()
	// finish drops the conn after the socket close and does not publish that step.
	// The next dispatcher turn observes the count. Five seconds only fails the test.
	q := s.Queue
	if q == nil {
		q = dispatch.New(dispatch.Options{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			q.Run()
		}()
		defer func() {
			q.Shutdown()
			<-done
		}()
	}
	waitOnQueue(t, q, 5*time.Second, func() bool { return s.Services.Conns() == want }, "open connections")
}

func removedCheckMap(t *testing.T, s *Server, pid uint32, pos position.Position, want bool) {
	t.Helper()
	ok := removedOnQueue(t, s, func() bool {
		tile := s.Game.Map.TileAt(pos)
		if tile == nil || (s.Game.CreatureByID(pid) != nil) != want {
			return false
		}
		for _, creature := range tile.Creatures() {
			if creature.ID() == pid {
				return want
			}
		}
		return !want
	})
	if !ok {
		t.Fatalf("player %d in %v: expected presence %t in the index and the tile", pid, pos, want)
	}
}

func removedPosition(t *testing.T, c *testclient.Game) position.Position {
	t.Helper()
	if _, err := c.WaitOp(0x64, 3*time.Second); err != nil {
		t.Fatalf("map table: %v", err)
	}
	return c.V.Pos
}

func removedCheckReleased(t *testing.T, s *Server, old *world.Player) {
	t.Helper()
	if released := removedOnQueue(t, s, func() bool { return old != nil && old.IsRemoved() && !old.HasClient() }); !released {
		t.Fatal("the old Alice has not been removed or still has associated client")
	}
}

func TestRemovedSessionLogoutLeavesReplacementActive860(t *testing.T) {
	for _, tc := range []struct {
		name        string
		kick        bool
		writeBefore bool
		writeAfter  bool
	}{
		{name: "logout before kick", kick: true, writeBefore: true},
		{name: "logout after kick", kick: true, writeAfter: true},
		{name: "kick without write", kick: true},
		{name: "logout on the live session", writeBefore: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, env := removedStart(t)
			alice := dialAlice(t, s, env.ports[1])
			pos := removedPosition(t, alice)
			pid := alice.V.Self
			old := removedAlice(t, s)
			removedCheckMap(t, s, pid, pos, true)
			if tc.writeBefore {
				if err := alice.Logout(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.kick && !s.Queue.Post(func() { s.Game.KickPlayer(pid, true) }) {
				t.Fatal("queue rejected kick")
			}
			if tc.writeAfter {
				removedCheckLateLogout(t, alice.Logout())
			}
			removedClosed(t, alice, tc.kick && (tc.writeBefore || tc.writeAfter))
			removedConns(t, s, 0)
			removedCheckReleased(t, s, old)
			removedCheckMap(t, s, pid, pos, false)
			if removedAlice(t, s) != nil {
				t.Fatal("Alice continues in the world")
			}
		})
	}

	// A stale 0x14 during relogin must leave the new session in the world.
	// The old protocol still points to the removed player.
	t.Run("isolated relogin", func(t *testing.T) {
		s, env := removedStart(t)
		old := dialAlice(t, s, env.ports[1])
		oldPos := removedPosition(t, old)
		oldPid := old.V.Self
		oldPlayer := removedAlice(t, s)
		removedCheckMap(t, s, oldPid, oldPos, true)
		if !s.Queue.Post(func() { s.Game.KickPlayer(oldPid, true) }) {
			t.Fatal("queue rejected kick")
		}
		removedSessionWritesSettled(t, s)
		removedCheckMap(t, s, oldPid, oldPos, false)
		if removedAlice(t, s) != nil {
			t.Fatal("the old Alice continues in the world")
		}
		// Send the stale 0x14 after the relogin request and before the new Alice enters the world.
		pendingLogin := make(chan struct{})
		resumeLogin := sync.OnceFunc(func() { close(pendingLogin) })
		defer resumeLogin()
		if !s.Queue.Post(func() { <-pendingLogin }) {
			t.Fatal("queue rejected relogin barrier")
		}
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[1]))
		fresh, err := testclient.DialGame(addr, testclient.GameParams{
			Account: "tester", Password: "pw", Character: "Alice", Timeout: 3 * time.Second,
			Items: func(cid uint16) testclient.ItemKind {
				item := s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{
					HasCount: item.Stackable || item.IsSplash() || item.IsFluidContainer(),
					Ground:   item.IsGroundTile(), OnTop: item.AlwaysOnTop,
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = fresh.Close() })
		removedCheckLateLogout(t, old.Logout())
		resumeLogin()
		if _, err := fresh.WaitOp(0x0A, 3*time.Second); err != nil {
			t.Fatalf("relogin frame: %v", err)
		}
		freshPos := removedPosition(t, fresh)
		newPid := fresh.V.Self
		if newPid == 0 || newPid == oldPid {
			t.Fatalf("the new session has no own player: old=%d new=%d", oldPid, newPid)
		}
		removedClosed(t, old, true)
		removedConns(t, s, 1)
		removedCheckReleased(t, s, oldPlayer)
		if err := fresh.RequestChannels(); err != nil {
			t.Fatalf("Channel request for the new session: %v", err)
		}
		if _, err := fresh.WaitOp(0xAB, 3*time.Second); err != nil {
			t.Fatalf("response to the request for channels from the new session: %v", err)
		}
		if live := removedOnQueue(t, s, func() bool {
			p := s.Game.PlayerByName("Alice")
			return p != nil && p.ID() == newPid && p.HasClient()
		}); !live {
			t.Fatalf("the new Alice (pid=%d) has left the world", newPid)
		}
		removedCheckMap(t, s, newPid, freshPos, true)
	})
}

// The fixture binds only to loopback despite the different configured IP and bindOnlyGlobalAddress.
func TestForceLoopbackOverridesConfiguredBindIP(t *testing.T) {
	env := newReservedEnv(t, "ip = \"203.0.113.9\"\nbindOnlyGlobalAddress = true\n")
	listen := env.opts.listen
	env.opts.listen = func(addr netip.AddrPort) (net.Listener, error) {
		if addr.Addr().String() != testLoopback {
			t.Errorf("requested bind at %v, expected loopback", addr)
		}
		return listen(addr)
	}
	s := bootTestServer(t, env)
	if !strings.Contains(env.out.String(), "> Global IP address: 203.0.113.9") {
		t.Error("the summary should show the ip of config")
	}
	addrs := s.Services.Addrs()
	if len(addrs) == 0 {
		t.Fatal("no listener")
	}
	for _, a := range addrs {
		if ta := a.(*net.TCPAddr); !ta.IP.Equal(net.IPv4(127, 0, 0, 1)) {
			t.Errorf("listener at %v", a)
		}
	}
}

type logoutEventClient struct {
	*evClient
	cancelled chan struct{}
	departed  chan struct{}
}

func (c *logoutEventClient) SendCancel(text string) {
	c.evClient.SendCancel(text)
	if text == "Sorry, not possible." {
		select {
		case c.cancelled <- struct{}{}:
		default:
		}
	}
}

func (c *logoutEventClient) Disconnect() {
	c.evClient.Disconnect()
	select {
	case c.departed <- struct{}{}:
	default:
	}
}

// Real store and scripts: first items, rollback and retry on logout, then relogin without duplicates.
func TestRelogRestoresSavedItemsAndSessionFrameBoundaries(t *testing.T) {
	env := newGameplayEnv(t, "")
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedAlice(t, d)

	cameOnline := make(chan struct{})
	var onlineOnce sync.Once
	var onlineMu sync.Mutex
	var onlineTail string
	stdout := env.opts.Stdout
	// Boot prints the online line on Stdout. The test does not poll for it.
	env.opts.Stdout = &onlineWriter{dst: stdout, fn: func(p []byte) {
		onlineMu.Lock()
		onlineTail += string(p)
		if len(onlineTail) > 80 {
			onlineTail = onlineTail[len(onlineTail)-80:]
		}
		hit := strings.Contains(onlineTail, "server Online!")
		onlineMu.Unlock()
		if hit {
			onlineOnce.Do(func() { close(cameOnline) })
		}
	}}
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	defer func() {
		s.Shutdown()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("Run did not return")
		}
	}()
	select {
	case <-cameOnline:
	case <-time.After(30 * time.Second):
		t.Fatal("server did not come online")
	}
	if s.Game.Scripts == nil || s.Store == nil {
		t.Fatal("Unconnected Script or Store hooks")
	}
	if w, h := s.Status.MapDimensions(); w == 0 || h == 0 {
		t.Errorf("map dimensions in status: %dx%d", w, h)
	}

	do := func(f func()) {
		t.Helper()
		ch := make(chan struct{})
		if !s.Queue.Post(func() { defer close(ch); f() }) {
			t.Fatal("queue rejected")
		}
		select {
		case <-ch:
		case <-time.After(20 * time.Second):
			t.Fatal("task not finished")
		}
	}
	waitLogout := func(event <-chan struct{}) {
		t.Helper()
		select {
		case <-event:
		case <-time.After(5 * time.Second):
			t.Fatal("logout did not publish")
		}
		do(func() {})
	}
	login := func() *logoutEventClient {
		c := &logoutEventClient{evClient: &evClient{}, cancelled: make(chan struct{}, 1), departed: make(chan struct{}, 1)}
		do(func() {
			s.Game.Login(world.LoginRequest{Name: "Alice", AccountID: 10, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007F}, c)
		})
		waitUntil(t, "login response", func() bool { return c.has("accept:") || c.has("disconnect") })
		return c
	}

	c1 := login()
	if !c1.has("accept:false") || !c1.has("add:Alice@") {
		t.Fatalf("login: %v", c1.events())
	}
	// login.lua first visit without lastLogin: message, outfit window and teleport effect.
	if !c1.has("Please choose your outfit.") || !c1.has("outfitwindow") || !c1.has("effect:") {
		t.Errorf("login.lua did not run as expected: %v", c1.events())
	}
	// firstitems.xml: torch, club, jacket and backpack with an apple.
	var inv string
	var storage string
	var id uint32
	do(func() {
		p := s.Game.PlayerByName("Alice")
		id = p.ID()
		for sl := world.SLOT_FIRST; sl < world.SLOT_LAST; sl++ {
			if it := p.InventoryItem(sl); it != nil {
				inv += fmt.Sprintf("%d=%d ", sl, it.ID)
			}
		}
		storage, _ = p.Storage(30001)
	})
	for _, want := range []string{"=2050", "=2382", "=2650", "3=1987"} {
		if !strings.Contains(inv, want) {
			t.Errorf("Inventory %q without %s", inv, want)
		}
	}
	if storage != "1" {
		t.Errorf("storage 30001 = %q", storage)
	}

	// INSERT fails after players UPDATE, so the entire save must roll back.
	if _, err := d.Exec(`CREATE TRIGGER fail_save BEFORE INSERT ON player_storage BEGIN SELECT RAISE(ABORT, 'save test'); END`); err != nil {
		t.Fatal(err)
	}
	do(func() { s.Game.PlayerLogout(id) })
	waitLogout(c1.cancelled)
	if c1.has("disconnect") || c1.has("effect:2") || c1.has("remove:") || !s.Status.IsOnline("Alice") {
		t.Fatalf("output published after rollback: %v", c1.events())
	}
	if !c1.has("cancel:Sorry, not possible.") {
		t.Errorf("player unannounced failure: %v", c1.events())
	}
	var lastLogout int64
	var online int
	if err := d.QueryRow(`SELECT lastlogout, online FROM players WHERE id = 11`).Scan(&lastLogout, &online); err != nil || lastLogout != 0 || online != 1 {
		t.Fatalf("after rollback: lastlogout=%d online=%d (%v)", lastLogout, online, err)
	}
	var savedStorage int
	if err := d.QueryRow(`SELECT COUNT(*) FROM player_storage WHERE player_id = 11 AND "key" = 30001`).Scan(&savedStorage); err != nil || savedStorage != 0 {
		t.Fatalf("after rollback: %d recorded entries for storage 30001 (%v)", savedStorage, err)
	}
	if _, err := d.Exec(`DROP TRIGGER fail_save`); err != nil {
		t.Fatal(err)
	}
	var poffs, disconnects int
	do(func() {
		p := s.Game.PlayerByID(id)
		value, ok := p.Storage(30001)
		if !ok || value != "1" || !p.HasClient() || p.LastLogout() != 0 {
			t.Error("rollback has changed progress, session or time of departure")
		}
		checkCommitted := func(event string) {
			var value string
			if err := d.QueryRow(`SELECT value FROM player_storage WHERE player_id = 11 AND "key" = 30001`).Scan(&value); err != nil || value != "1" {
				t.Errorf("%s before commit: storage=%q (%v)", event, value, err)
			}
		}
		c1.beforePoff = func() {
			poffs++
			checkCommitted("POFF")
		}
		c1.beforeDisconnect = func() {
			disconnects++
			if poffs != 1 {
				t.Errorf("Disconnect expected an earlier POFF, received %d", poffs)
			}
			checkCommitted("Disconnect")
			var online int
			if err := d.QueryRow(`SELECT online FROM players WHERE id = 11`).Scan(&online); err != nil || online != 0 {
				t.Errorf("Disconnect before online update: %d (%v)", online, err)
			}
		}
	})
	do(func() { s.Game.PlayerLogout(id) })
	waitLogout(c1.departed)
	if poffs != 1 || disconnects != 1 || s.Status.IsOnline("Alice") {
		t.Fatalf("new attempt to logout: %d POFF, %d Disconnect, online=%v", poffs, disconnects, s.Status.IsOnline("Alice"))
	}
	var n int
	row := func(q string, a ...any) int {
		t.Helper()
		var v int
		if err := d.QueryRow(q, a...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return v
	}
	n = row(`SELECT COUNT(*) FROM player_items WHERE player_id = 11`)
	if n != 5 { // Four inventory items plus the apple inside the backpack.
		t.Errorf("player_items = %d", n)
	}
	if row(`SELECT COUNT(*) FROM player_storage WHERE player_id = 11 AND "key" = 30001 AND value = '1'`) != 1 {
		t.Error("storage 30001 not recorded")
	}
	if row(`SELECT lastlogout FROM players WHERE id = 11`) == 0 || row(`SELECT online FROM players WHERE id = 11`) != 0 {
		t.Error("lastlogout/online")
	}
	if row(`SELECT posx FROM players WHERE id = 11`) == 0 {
		t.Error("position not recorded")
	}

	// Returning login skips the outfit window and firstitems grants nothing again.
	c2 := login()
	if !c2.has("Your last visit was on") || c2.has("outfitwindow") {
		t.Errorf("relogin: %v", c2.events())
	}
	var count int
	do(func() {
		p := s.Game.PlayerByName("Alice")
		for sl := world.SLOT_FIRST; sl < world.SLOT_LAST; sl++ {
			if p.InventoryItem(sl) != nil {
				count++
			}
		}
	})
	if count != 4 {
		t.Errorf("items after relogin = %d, expected 4", count)
	}

	do(func() { s.Game.PlayerLogout(c2.own) })
	t.Run("EndFrame", func(t *testing.T) {
		client := dialAlice(t, s, env.ports[1])
		const msg = "queued notice"
		if !s.Queue.Post(func() { s.Game.PlayerByName("Alice").SendCancel(msg) }) {
			t.Fatal("queue rejected the send task")
		}
		if _, err := client.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && e.Text == msg
		}, 3*time.Second); err != nil {
			t.Fatalf("table of the following task: %v", err)
		}
	})
}

// config.lua.dist:94-95 sets retryTimeout=5000 and loginTimeout=60000 ms.
// Convert retry and login timeouts from milliseconds to seconds before configuring the login limits.
func TestLoginLimitsConvertConfigMillisecondsToWholeSeconds(t *testing.T) {
	path := filepath.Join(refRoot(t), "config.lua.dist")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := loginLimits(cfg)
	if got.LoginTries != 10 || got.RetryTimeout != 5*time.Second || got.LoginTimeout != 60*time.Second {
		t.Fatalf("limits = %+v; want LoginTries 10, RetryTimeout 5s, LoginTimeout 60s", got)
	}
}

// C++ integer division truncates 1500 ms to 1 s and 999 ms to 0 s.
func TestLoginLimitsTruncateMillisecondsToWholeSeconds(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(p, []byte("loginTries = 3\nretryTimeout = 1500\nloginTimeout = 999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	got := loginLimits(cfg)
	if got.LoginTries != 3 || got.RetryTimeout != time.Second || got.LoginTimeout != 0 {
		t.Fatalf("limits = %+v; want LoginTries 3, RetryTimeout 1s, LoginTimeout 0", got)
	}
}

func TestSleepingInBedDisconnectsPlayerAndSupportsRelog860(t *testing.T) {
	checkBedSleepKickAndRelog860(t, "")
}

// onlineWriter keeps the boot log and reports the line that publishes the server.
type onlineWriter struct {
	dst io.Writer
	fn  func([]byte)
}

func (w *onlineWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if w.fn != nil {
		w.fn(p)
	}
	return n, err
}
