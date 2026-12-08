// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

// SIGQUIT saves the world and kicks players before stopping the scheduler and queue. SIGTERM goes directly to shutdown.
// Shutdown cancels pending timers and drains accepted work before closing listeners and the store.
// Loopback, the original datapack and SQLite record ordering of the last accepted task,
// test event, raid item spawn, monster respawn, idle connection, listeners and store.

const (
	shutdownTimerDelay = 700 * time.Millisecond
	shutdownRaidDelay  = 800 // ms in the raid XML
	shutdownRaidItem   = 2148
	// Allow for both 2 s respawn checks as well as the raid and the test event.
	shutdownWindow = 5200 * time.Millisecond
)

type shutdownClock struct{ *gameEventClock }

func (c shutdownClock) AddEvent(delay time.Duration, task dispatch.Task) dispatch.EventID {
	// Leave the event pending in the real queue so shutdown can cancel it.
	id := c.Queue.AddEvent(time.Hour, task)
	if id != 0 {
		c.gameEventClock.AddEvent(delay, func() {
			if c.Queue.StopEvent(id) {
				task()
			}
		})
	}
	return id
}

func (c shutdownClock) StopEvent(id dispatch.EventID) bool { return c.Queue.StopEvent(id) }

type shutdownRecorder struct {
	mu    sync.Mutex
	start time.Time
	ops   []string
	at    []time.Duration
}

func (r *shutdownRecorder) add(op string) {
	r.mu.Lock()
	if r.start.IsZero() {
		r.start = time.Now()
	}
	r.ops = append(r.ops, op)
	r.at = append(r.at, time.Since(r.start))
	r.mu.Unlock()
}

// order merges adjacent duplicate markers, including individual listener closes.
func (r *shutdownRecorder) order() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, op := range r.ops {
		if len(out) == 0 || out[len(out)-1] != op {
			out = append(out, op)
		}
	}
	return out
}

func (r *shutdownRecorder) has(op string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.ops, op)
}

// The log tap sees the partial shutdown message while the queue still accepts work.
type shutdownTee struct {
	io.Writer
	hook *atomic.Pointer[func(string)]
}

func (t *shutdownTee) Write(p []byte) (int, error) {
	if h := t.hook.Load(); h != nil {
		(*h)(string(p))
	}
	return t.Writer.Write(p)
}

type shutdownConsole struct {
	*syncBuf
	hook atomic.Pointer[func(string)]
}

func (c *shutdownConsole) Write(p []byte) (int, error) {
	n, err := c.syncBuf.Write(p)
	if h := c.hook.Load(); h != nil {
		(*h)(string(p))
	}
	return n, err
}

// shutdownProbe wires listeners and connections to the recorder. inspect runs on the queue
// just before the first listener closes, after tasks are drained and timers cleared.
type shutdownProbe struct {
	reading     chan struct{}
	readOnce    sync.Once
	rec         *shutdownRecorder
	onQueue     func() bool
	inspect     func()
	inspectOnce sync.Once
}

type shutdownListener struct {
	net.Listener
	p    *shutdownProbe
	once sync.Once
}

func (l *shutdownListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &shutdownConn{Conn: c, probe: l.p}, nil
}

func (l *shutdownListener) Close() error {
	l.once.Do(func() {
		if l.p.inspect != nil {
			l.p.inspectOnce.Do(func() {
				if !l.p.onQueue() {
					l.p.rec.add("world:inspect-off-queue")
					return
				}
				l.p.inspect()
			})
		}
		l.p.rec.add("net:listener-close")
	})
	return l.Listener.Close()
}

type shutdownConn struct {
	net.Conn
	probe *shutdownProbe
	once  sync.Once
}

func (c *shutdownConn) SetReadDeadline(deadline time.Time) error {
	if c.probe.reading != nil {
		c.probe.readOnce.Do(func() { close(c.probe.reading) })
	}
	return c.Conn.SetReadDeadline(deadline)
}

func (c *shutdownConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { c.probe.rec.add("net:conn-close") })
	return err
}

type shutdownDB struct {
	db.Handle
	rec *shutdownRecorder
}

func (d shutdownDB) Close() error {
	d.rec.add("db:close")
	return d.Handle.Close()
}

// shutdownRun runs a loopback server with the shutdown recorder.
type shutdownRun struct {
	t        *testing.T
	env      *testEnv
	s        *Server
	rec      *shutdownRecorder
	console  *shutdownConsole
	probe    *shutdownProbe
	done     chan error
	finished atomic.Bool
	idle     net.Conn

	spawnPos, raidPos position.Position
	raids             *datapack.Raids
	clock             shutdownClock
}

func shutdownStart(t *testing.T) *shutdownRun {
	t.Helper()
	root := refRoot(t)
	t.Chdir(root)
	env := newTestEnv(t, root, "statusTimeout=0\naccountManager=false\n", true)
	r := &shutdownRun{t: t, env: env, rec: &shutdownRecorder{}, done: make(chan error, 1)}
	r.console = &shutdownConsole{syncBuf: env.out}
	env.opts.Stdout = r.console
	r.probe = &shutdownProbe{rec: r.rec}

	spawnFile := filepath.Join(env.dir, "spawns.xml")
	env.opts.beforeLoadSpawns = func(s *Server, hdr *otbm.Header) {
		clock := &gameEventClock{Queue: s.Queue, now: time.Now().UnixMilli()}
		r.clock = shutdownClock{clock}
		s.Game.Now = func() int64 { return clock.now }
		s.Game.SetEventScheduler(r.clock)
		clean := unoccupiedCombatTile(s)
		sx, sy, sz, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) })
		if !ok {
			t.Error("no clean tile for the spawn")
			return
		}
		rx, ry, rz, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			return clean(x, y, z) && (x < sx-3 || x > sx+3 || y < sy-3 || y > sy+3)
		})
		if !ok {
			t.Error("no clean tile for the raid")
			return
		}
		r.spawnPos, r.raidPos = gameTestPosition(sx, sy, sz), gameTestPosition(rx, ry, rz)
		xml := fmt.Sprintf(`<spawns><spawn centerx="%d" centery="%d" centerz="%d" radius="1"><monster name="Rat" x="0" y="0" z="%d" spawntime="2"/></spawn></spawns>`, sx, sy, sz, sz)
		if err := os.WriteFile(spawnFile, []byte(xml), 0o600); err != nil {
			t.Error(err)
			return
		}
		hdr.SpawnFile = spawnFile
	}
	listen := env.opts.listen
	env.opts.listen = func(a netip.AddrPort) (net.Listener, error) {
		ln, err := listen(a)
		if err != nil {
			return nil, err
		}
		return &shutdownListener{Listener: ln, p: r.probe}, nil
	}

	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	if t.Failed() {
		s.Close()
		t.FailNow()
	}
	r.s = s
	r.probe.onQueue = s.Queue.OnQueue
	s.out.mu.Lock()
	inner := s.out.w
	s.out.mu.Unlock()
	s.out.set(&shutdownTee{Writer: inner, hook: &r.console.hook})
	s.DB = shutdownDB{Handle: s.DB, rec: r.rec}
	t.Cleanup(func() {
		if r.idle != nil {
			_ = r.idle.Close()
		}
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

	index := filepath.Join(env.dir, "raids.xml")
	body := fmt.Sprintf(`<raid><itemspawn delay="%d" id="%d" x="%d" y="%d" z="%d"/></raid>`,
		shutdownRaidDelay, shutdownRaidItem, r.raidPos.X, r.raidPos.Y, r.raidPos.Z)
	if err := os.WriteFile(filepath.Join(env.dir, "shutdownprobe.xml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, []byte(`<raids><raid name="shutdownprobe" file="shutdownprobe.xml" interval2="1" margin="0"/></raids>`), 0o600); err != nil {
		t.Fatal(err)
	}
	rs, warns, err := datapack.LoadRaids(index)
	if err != nil || len(warns) != 0 || rs.Len() != 1 {
		t.Fatalf("test raid: %v %v", err, warns)
	}
	r.raids = rs

	r.probe.reading = make(chan struct{})
	go func() { r.done <- s.Run() }()
	// An idle login connection records who closes the network during shutdown.
	idle, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[0])), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	r.idle = idle
	select {
	case <-r.probe.reading:
		if s.Services.Conns() < 1 {
			t.Fatal("idle connection was not registered before reading")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("server did not start reading the idle connection")
	}
	return r
}

// effects lists the raid item and respawned Rat that elapsed timers would produce.
func (r *shutdownRun) effects() []string {
	var out []string
	g := r.s.Game
	if tl := g.Map.TileAt(r.raidPos); tl != nil {
		for _, it := range tl.DownItems() {
			if it.ID == shutdownRaidItem {
				out = append(out, "raid-item")
				break
			}
		}
	}
	if tl := g.Map.TileAt(r.spawnPos); tl != nil {
		for _, c := range tl.Creatures() {
			if c.IsMonster() && !c.IsRemoved() && strings.EqualFold(c.Name(), "Rat") {
				out = append(out, "spawn-rat")
				break
			}
		}
	}
	return out
}

// arm queues the test event, raid and spawn checks. Remove the Rat; the first check is due
// at 2 s and respawn at 4 s.
func (r *shutdownRun) arm() {
	r.t.Helper()
	result := make(chan error, 1)
	if !r.s.Queue.Post(func() {
		g := r.s.Game
		if r.clock.AddEvent(shutdownTimerDelay, func() {
			r.rec.add("timer.fired")
		}) == 0 {
			result <- fmt.Errorf("the queue rejected the test event")
			return
		}
		g.SetRaids(r.raids)
		if started, missing := g.ExecuteRaid("shutdownprobe"); !started || missing {
			result <- fmt.Errorf("raid started=%v missing=%v", started, missing)
			return
		}
		var rat bool
		if tl := g.Map.TileAt(r.spawnPos); tl != nil {
			for _, c := range tl.Creatures() {
				if c.IsMonster() && strings.EqualFold(c.Name(), "Rat") {
					rat = g.RemoveCreature(c)
					break
				}
			}
		}
		if !rat {
			result <- fmt.Errorf("the spawned Rat was not removed")
			return
		}
		if e := r.effects(); len(e) != 0 {
			result <- fmt.Errorf("effects before the timers were due: %v", e)
			return
		}
		result <- nil
	}) {
		r.t.Fatal("queue rejected the task that schedules the shutdown probes")
	}
	select {
	case err := <-result:
		if err != nil {
			r.t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		r.t.Fatal("task that schedules the shutdown probes did not run")
	}
}

// lastTask checks whether pending timers can still fire while shutdown drains the queue.
func (r *shutdownRun) lastTask() {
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
	r.clock.advance(shutdownWindow.Milliseconds())
	r.rec.add("last-task.end")
}

func (r *shutdownRun) wait() error {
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

// Expected order with C++ references for the markers.
var shutdownAnchors = map[string]string{
	"signal:SIGTERM":            "otserv.cpp:229–231 addTask(Game::shutdown)",
	"signal:SIGQUIT":            "otserv.cpp:224–227 addTask(setGameState(SHUTDOWN))",
	"console:Saving server":     "the save event, player kicks, house payments, and game state save precede scheduling shutdown",
	"console:Preparing":         "game.cpp:6351 Game::shutdown starts",
	"last-task.refused-at-post": "The dispatcher stops accepting tasks before the final save (see game.cpp:203–218 for the original order)",
	"last-task.begin":           "game.cpp:6354 Dispatcher::shutdown (flush) / task accepted before Dispatcher::stop",
	"last-task.event-refused":   "scheduler.cpp:95 addEvent outside RUNNING (Scheduler::stop 215 / shutdown 6352)",
	"last-task.post-refused":    "dispatcher.cpp:92 addTask outside RUNNING (Dispatcher::stop 216 / shutdown 6354)",
	"last-task.end":             "dispatcher.cpp:111–127 flush finishes the task",
	"shutdown.post-refused":     "game.cpp:216 Dispatcher::stop: Game::shutdown no longer accepts new tasks",
	"world:no-timer-effects":    "test event, spawn, and raid timers did not fire during shutdown",
	"net:listener-close":        "game.cpp:6362 services->stop (server.cpp:242–264)",
	"net:conn-close":            "server.cpp:242–264 + ConnectionManager (Go: Manager.Stop and Wait)",
	"db:close":                  "game.cpp:6366 exit(-1): the database closes when the process exits",
	"run:return":                "otserv.cpp main: servicer->run() returns",
}

var shutdownWantSIGTERM = []string{
	"signal:SIGTERM",
	"console:Preparing",
	"last-task.begin",
	"last-task.event-refused",
	"last-task.post-refused",
	"last-task.end",
	"world:no-timer-effects",
	"net:listener-close",
	"net:conn-close",
	"db:close",
	"run:return",
}

// The dispatcher stops accepting tasks before the final save.
var shutdownWantSIGQUIT = []string{
	"signal:SIGQUIT",
	"console:Preparing",
	"shutdown.post-refused",
	"console:Saving server",
	"last-task.refused-at-post",
	"world:no-timer-effects",
	"net:listener-close",
	"net:conn-close",
	"db:close",
	"run:return",
}

func shutdownOrderDiff(got, want []string) string {
	if slices.Equal(got, want) {
		return ""
	}
	return fmt.Sprintf("order differs\n  got:   %s\n  want: %s", strings.Join(got, " > "), strings.Join(want, " > "))
}

func (r *shutdownRecorder) log(t *testing.T, title string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for i, op := range r.ops {
		fmt.Fprintf(&b, "\n%2d +%5dms %-30s %s", i+1, r.at[i].Milliseconds(), op, shutdownAnchors[op])
	}
	t.Logf("registered order (%s):%s", title, b.String())
}

// With no signal, all three timers produce effects within the window, so missing effects
// in the signal cases demonstrate cancellation.
func shutdownLiveness(t *testing.T) {
	r := shutdownStart(t)
	r.arm()
	deadline := shutdownWindow - 300*time.Millisecond
	seen := removedOnQueue(t, r.s, func() []string {
		r.clock.advance(deadline.Milliseconds())
		return r.effects()
	})
	if want := []string{"raid-item", "spawn-rat"}; !slices.Equal(seen, want) {
		t.Errorf("timer effects after %v = %v, want %v", deadline, seen, want)
	}
	if !r.rec.has("timer.fired") {
		t.Error("test timer did not fire")
	}
	r.s.Shutdown()
	if err := r.wait(); err != nil {
		t.Error(err)
	}
}

// The negative control accepts the original order and rejects reversals, adjacent swaps,
// missing markers and forbidden markers in both lists.
func TestShutdownOrderDiffRejectsInvalidSignalSequences(t *testing.T) {
	for name, want := range map[string][]string{"SIGQUIT": shutdownWantSIGQUIT, "SIGTERM": shutdownWantSIGTERM} {
		t.Run(name, func(t *testing.T) {
			if d := shutdownOrderDiff(slices.Clone(want), want); d != "" {
				t.Fatalf("the expected order was refused: %s", d)
			}
			rev := slices.Clone(want)
			slices.Reverse(rev)
			if shutdownOrderDiff(rev, want) == "" {
				t.Error("the reverse order was accepted.")
			}
			for i := 0; i+1 < len(want); i++ {
				sw := slices.Clone(want)
				sw[i], sw[i+1] = sw[i+1], sw[i]
				if shutdownOrderDiff(sw, want) == "" {
					t.Errorf("%s/%s accepted", want[i], want[i+1])
				}
			}
			for i := range want {
				if shutdownOrderDiff(slices.Delete(slices.Clone(want), i, i+1), want) == "" {
					t.Errorf("without %s accepted", want[i])
				}
			}
			forbidden := slices.Insert(slices.Clone(want), 3, "timer.fired")
			if shutdownOrderDiff(forbidden, want) == "" {
				t.Error("timer.fired accepted")
			}
			// Reversals the shutdown path could introduce.
			for _, pair := range [][2]string{
				{"last-task.end", "net:listener-close"}, // network closes before the final task finishes
				{"net:conn-close", "db:close"},          // store closes before the network
				{"net:listener-close", "world:no-timer-effects"},
			} {
				sw := slices.Clone(want)
				i, j := slices.Index(sw, pair[0]), slices.Index(sw, pair[1])
				if i < 0 || j < 0 {
					continue
				}
				sw[i], sw[j] = sw[j], sw[i]
				if shutdownOrderDiff(sw, want) == "" {
					t.Errorf("Inversion %s/%s accepted", pair[0], pair[1])
				}
			}
		})
	}
}
