// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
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

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/protologin"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// The console prints this after the final bind and before publishing the state.
type initAdmissionConsole struct {
	*syncBuf
	reached chan struct{}
	resume  chan struct{}
}

func (c initAdmissionConsole) Write(p []byte) (int, error) {
	if strings.Contains(string(p), ">> Everything smells good, server is starting up...") {
		close(c.reached)
		<-c.resume
	}
	return c.syncBuf.Write(p)
}

type initAdmissionListener struct {
	net.Listener
	accepts *atomic.Int32
}

func (l initAdmissionListener) Accept() (net.Conn, error) {
	l.accepts.Add(1)
	return l.Listener.Accept()
}

type initAdmissionReply[T any] struct {
	value T
	err   error
}

func initAdmissionRequest[T any](wg *sync.WaitGroup, request func() (T, error)) <-chan initAdmissionReply[T] {
	result := make(chan initAdmissionReply[T], 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		v, err := request()
		result <- initAdmissionReply[T]{v, err}
	}()
	return result
}

// exclusiveLoopback prefers an address other than 127.0.0.1 so a shutdown
// probe cannot dial a different process. The fallback is the only loopback
// some hosts assign.
func exclusiveLoopback(t *testing.T) netip.Addr {
	t.Helper()
	pid := os.Getpid()
	candidate := netip.AddrFrom4([4]byte{127, 0x80 | byte(pid>>16), byte(pid >> 8), byte(pid)})
	ln, err := net.Listen("tcp4", net.JoinHostPort(candidate.String(), "0"))
	if err != nil {
		return netip.MustParseAddr("127.0.0.1")
	}
	_ = ln.Close()
	return candidate
}

// Bind the listeners during initialization, then start accepting clients after the game state is published and startup completes.
func TestStartupAdmissionGatesLoginGameAndStatus860(t *testing.T) {
	// A private address in 127.0.0.0/8 keeps the shutdown probe off another
	// process's listener. Hosts that only assign 127.0.0.1 use that address.
	loopback := exclusiveLoopback(t)
	for _, tc := range []struct {
		name                   string
		startClosed, bindError bool
		stop, closeBoot        bool
	}{
		{name: "normal"},
		{name: "startClosed", startClosed: true},
		{name: "bindError", bindError: true},
		{name: "stopBeforeRun", stop: true},
		{name: "closeAfterBindError", bindError: true, closeBoot: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := refRoot(t)
			t.Chdir(root)
			env := newTestEnvOn(t, root, "statusTimeout=0\naccountManager=false\n", loopback.String())
			env.opts.Overrides.Closed = tc.startClosed
			d, err := sql.Open("sqlite", env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.Close() })
			seedAlice(t, d)
			if err := d.Close(); err != nil {
				t.Fatal(err)
			}

			addr := func(port int) string {
				return net.JoinHostPort(loopback.String(), strconv.Itoa(env.ports[port]))
			}
			listen := env.opts.listen
			if tc.bindError {
				busy, err := listen(netip.AddrPortFrom(loopback, uint16(env.ports[1])))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = busy.Close() })
			}

			gameBind, resumeBind := make(chan struct{}), make(chan struct{})
			releaseBind := sync.OnceFunc(func() { close(resumeBind) })
			publish := initAdmissionConsole{env.out, make(chan struct{}), make(chan struct{})}
			releasePublish := sync.OnceFunc(func() { close(publish.resume) })
			env.opts.Stdout = publish
			var booting *Server
			env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) { booting = s }
			bindResult := make(chan error, 1)
			pauseBind := sync.OnceFunc(func() {
				close(gameBind)
				<-resumeBind
			})
			var accepts atomic.Int32
			env.opts.listen = func(a netip.AddrPort) (net.Listener, error) {
				game := int(a.Port()) == env.ports[1]
				if game {
					pauseBind()
				}
				var ln net.Listener
				var err error
				if game && tc.bindError {
					ln, err = net.Listen("tcp4", addr(1))
				} else {
					ln, err = listen(a)
				}
				if game {
					select {
					case bindResult <- err:
					default:
					}
				}
				if err != nil {
					return nil, err
				}
				return initAdmissionListener{ln, &accepts}, nil
			}

			var probes sync.WaitGroup
			t.Cleanup(probes.Wait)
			var s *Server
			var bootErr error
			bootDone := make(chan struct{})
			go func() {
				defer close(bootDone)
				s, bootErr = Boot(env.opts)
			}()
			wait := func(gate <-chan struct{}, stage string) {
				t.Helper()
				select {
				case <-gate:
				case <-time.After(15 * time.Second):
					t.Fatalf("timed out: %s", stage)
				}
			}
			t.Cleanup(func() {
				releaseBind()
				releasePublish()
				wait(bootDone, "boot cleanup")
				if s != nil {
					s.Close()
				}
			})

			const timeout = 5 * time.Second
			login := func() (*testclient.LoginReply, error) {
				return testclient.Login(addr(0), testclient.LoginParams{Account: "tester", Password: "pw", Timeout: timeout})
			}
			game := func() (testclient.Event, error) {
				c, err := testclient.DialGame(addr(1), testclient.GameParams{
					Account: "tester", Password: "pw", Character: "Alice", Timeout: timeout,
					Items: func(cid uint16) testclient.ItemKind {
						it := booting.Items.ByClientID(int32(cid))
						return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
					},
				})
				if err != nil {
					return testclient.Event{}, err
				}
				defer c.Close()
				if tc.startClosed {
					return c.WaitOp(0x14, timeout)
				}
				mapEvent, err := c.WaitOp(0x64, timeout)
				if err == nil && c.V.Self == 0 {
					err = fmt.Errorf("map 0x64 without player")
				}
				return mapEvent, err
			}
			status := func() (*testclient.StatusInfo, error) {
				return testclient.StatusQuery(addr(2), testclient.ReqMiscServerInfo, "", timeout)
			}
			var loginResult <-chan initAdmissionReply[*testclient.LoginReply]
			var statusResult <-chan initAdmissionReply[*testclient.StatusInfo]
			var gameResult <-chan initAdmissionReply[testclient.Event]
			pending := func(phase string) {
				t.Helper()
				select {
				case r := <-loginResult:
					t.Fatalf("Login replied %s: %+v", phase, r)
				case r := <-statusResult:
					t.Fatalf("Status replied %s: %+v", phase, r)
				case r := <-gameResult:
					t.Fatalf("Game replied %s: %+v", phase, r)
				default:
				}
				if n := accepts.Load(); n != 0 || !booting.Status.Start().Equal(time.UnixMilli(0)) {
					t.Fatalf("handling %s: %d calls the Accept, start of the uptime %v", phase, n, booting.Status.Start())
				}
			}

			wait(gameBind, "before the game bind")
			if st := booting.Status.State(); st != world.GAMESTATE_INIT {
				t.Fatalf("state during the bind: %v", st)
			}
			if !tc.stop && !tc.closeBoot {
				loginResult = initAdmissionRequest(&probes, login)
				statusResult = initAdmissionRequest(&probes, status)
				pending("during bind in INIT")
			}

			releaseBind()
			wait(publish.reached, "after bind, before publishing state")
			if st := booting.Status.State(); st != world.GAMESTATE_INIT {
				t.Fatalf("state before the publication: %v", st)
			}
			if err := <-bindResult; tc.bindError {
				if !isAddrInUse(err) {
					t.Fatalf("busy bind: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else if !tc.stop {
				gameResult = initAdmissionRequest(&probes, game)
			}
			pending("before publish")

			releasePublish()
			wait(bootDone, "end of boot")
			if bootErr != nil {
				t.Fatal(bootErr)
			}
			want := world.GAMESTATE_NORMAL
			if tc.startClosed {
				want = world.GAMESTATE_CLOSED
			}
			if got := s.Status.State(); got != want {
				t.Fatalf("published state %v, expected %v", got, want)
			}
			if tc.bindError {
				for _, a := range s.Services.Addrs() {
					if a.String() == addr(1) {
						t.Fatalf("Game appears listening as after busy bind: %v", a)
					}
				}
			}
			if tc.stop || tc.closeBoot {
				c, err := net.DialTimeout("tcp4", addr(2), timeout)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				// Binary uptime query: u16 size, 0xFF 0x01, and little-endian bit 0x04.
				if _, err := c.Write([]byte{4, 0, 0xFF, 0x01, 0x04, 0}); err != nil {
					t.Fatal(err)
				}
				pending("before stop")
				stopped := make(chan struct{})
				go func() {
					defer close(stopped)
					if tc.closeBoot {
						s.Close()
					} else {
						s.Services.Stop()
						s.Services.Wait()
					}
				}()
				wait(stopped, "stopped before Run")
				_ = c.SetReadDeadline(time.Now().Add(timeout))
				var b [1]byte
				if n, err := c.Read(b[:]); n != 0 || (!errors.Is(err, io.EOF) && !isConnReset(err)) {
					t.Fatalf("Pending status after stop: %d bytes, %v", n, err)
				}
				for port := range env.ports {
					if tc.bindError && port == 1 { // Owned by the fixture's busy listener.
						continue
					}
					if c, err := net.DialTimeout("tcp4", addr(port), timeout); err == nil {
						_ = c.Close()
						t.Fatalf("listener %s open after stop", addr(port))
					}
				}
				if n := s.Services.Conns(); n != 0 || accepts.Load() != 0 || !s.Status.Start().Equal(time.UnixMilli(0)) {
					t.Fatalf("stop before the handling: %d connections, %d Accept, start of the uptime %v", n, accepts.Load(), s.Status.Start())
				}
				return
			}

			// The queue runs this barrier before the Run task calls Game.Start.
			startBlocked, resumeStart := make(chan struct{}), make(chan struct{})
			releaseStart := sync.OnceFunc(func() { close(resumeStart) })
			s.Queue.Post(func() { close(startBlocked); <-resumeStart })
			done := make(chan error, 1)
			go func() { done <- s.Run() }()
			t.Cleanup(func() {
				releaseStart()
				s.Shutdown()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(10 * time.Second):
					t.Error("timeout on shutdown of the instance of test")
				}
			})
			wait(startBlocked, "before Game.Start")
			pending("after publish and before Game.Start")
			before := time.Now().UnixMilli()
			releaseStart()

			first := <-statusResult
			if first.err != nil || first.value.Uptime != 0 {
				t.Fatalf("first status in %v: %+v, error %v", want, first.value, first.err)
			}
			start := s.Status.Start()
			if ms := start.UnixMilli(); ms < before || ms > time.Now().UnixMilli() {
				t.Fatalf("start of the uptime outside first of the query: %v", start)
			}
			l := <-loginResult
			reply := l.value
			if l.err != nil || reply.Refusal != nil || len(reply.Chars) != 1 || reply.Chars[0].Name != "Alice" ||
				int(reply.Chars[0].Port) != env.ports[1] {
				t.Fatalf("Login in %v: %+v, error %v", want, reply, l.err)
			}
			if !tc.bindError {
				g := <-gameResult
				if g.err != nil || tc.startClosed && g.value.Text != "Gameworld is currently closed, please come back later." {
					t.Fatalf("Game in %v: %+v, error %v", want, g.value, g.err)
				}
			}
			// The board takes the instant. The wire clock is time.Now because boot
			// does not pass protostatus.Deps.Now.
			if got := s.Status.Uptime(start.Add(time.Second)); got != 1 {
				t.Fatalf("uptime one second after start = %d, want 1", got)
			}
			now := time.Now()
			lo := s.Status.Uptime(now)
			again, err := status()
			hi := s.Status.Uptime(time.Now())
			if err != nil || again.Uptime < uint64(lo) || again.Uptime > uint64(hi) || !s.Status.Start().Equal(start) {
				t.Fatalf("uptime in %v: %+v, range [%d,%d], start %v, error %v", want, again, lo, hi, s.Status.Start(), err)
			}
		})
	}
}

// A strict reload applies the new limits at use time to attempts already recorded
// for the same IP across login services. Replaying the login history over the wire
// rejects the IP on the other protocol after a strict reload (0x14 "Too many
// connections attempts..."). The control replays the same history without the
// reload and accepts it. loginTries and loginsAmount are int32, with zero
// disabling the limit. msToWholeSecs converts the configured millisecond timeouts
// to whole seconds before applying the login limits.

const tooMany = "Too many connections attempts from your IP address, please try again later."

func TestConfigReloadAppliesLoginLimits860(t *testing.T) {
	for _, tc := range []struct {
		name        string
		initial     string // config.lua lines at boot
		reloaded    string // lines added before /reload config
		reloadFirst bool   // reload precedes attempts when retryTimeout changes how the next one is counted
		attempts    int
		success     bool // Attempts use the correct password.
	}{
		{"loginTries", "loginTries = 1000\n", "loginTries = 3\n", false, 5, false},
		{"loginTimeout", "loginTries = 3\nloginTimeout = 0\n", "loginTimeout = 5000\n", false, 4, false},
		{"retryTimeout", "loginTries = 3\nretryTimeout = 0\n", "retryTimeout = 60000\n", true, 5, true},
	} {
		for _, reload := range []bool{true, false} {
			name := tc.name + "/with_reload"
			if !reload {
				name = tc.name + "/control_without_reload"
			}
			t.Run(name, func(t *testing.T) {
				env := newReservedEnv(t, "statusTimeout=0\naccountManager=false\n"+tc.initial)
				d, err := sql.Open("sqlite", env.dbFile)
				if err != nil {
					t.Fatal(err)
				}
				seedAlice(t, d)
				if err := d.Close(); err != nil {
					t.Fatal(err)
				}
				s, done := startRun(t, env)
				t.Cleanup(func() {
					s.Shutdown()
					select {
					case <-done:
					case <-time.After(15 * time.Second):
						t.Error("Run did not return during cleanup")
					}
				})
				loginAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[0]))
				gameAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[1]))

				doReload := func() {
					t.Helper()
					if !reload {
						return
					}
					cfg, err := os.ReadFile(env.opts.Overrides.ConfigFile)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(env.opts.Overrides.ConfigFile, append(cfg, []byte("\n"+tc.reloaded)...), 0o600); err != nil {
						t.Fatal(err)
					}
					before := loginLimits(s.ConfigHolder.Load())
					ok := make(chan bool, 1)
					if !s.Queue.Post(func() { ok <- s.Game.ReloadInfo(world.RELOAD_CONFIG, 0) }) {
						t.Fatal("queue refused the reload")
					}
					select {
					case good := <-ok:
						if !good {
							t.Fatal("/reload config was not scheduled")
						}
					case <-time.After(5 * time.Second):
						t.Fatal("the reload did not run")
					}
					// ReloadInfo returns before its deferred timer updates the holder.
					waitOnQueue(t, s.Queue, 5*time.Second, func() bool {
						return loginLimits(s.ConfigHolder.Load()) != before
					}, "the /reload config did not switch the limits")
					after := loginLimits(s.ConfigHolder.Load())
					t.Logf("limits of the config: before %+v, after %+v", before, after)
				}

				if tc.reloadFirst {
					doReload()
				}
				for i := 0; i < tc.attempts; i++ {
					pw := "pw"
					if !tc.success {
						pw = "errada"
					}
					_, _ = testclient.Login(loginAddr, testclient.LoginParams{Account: "tester", Password: pw, Timeout: 3 * time.Second})
				}
				if !tc.reloadFirst {
					doReload()
				}

				g, err := testclient.DialGame(gameAddr, testclient.GameParams{
					Account: "tester", Password: "pw", Character: "Alice", Timeout: 3 * time.Second,
					Items: func(cid uint16) testclient.ItemKind {
						it := s.Items.ByClientID(int32(cid))
						return testclient.ItemKind{
							HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
							Ground:   it.IsGroundTile(), OnTop: it.AlwaysOnTop,
						}
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = g.Close() })
				ev, err := g.Wait(func(e testclient.Event) bool { return e.Op == 0x14 || e.Op == 0x0A }, 3*time.Second)
				if err != nil {
					t.Fatalf("without a reply of the game: %v", err)
				}
				refused := ev.Op == 0x14 && strings.Contains(ev.Text, tooMany)
				switch {
				case reload && !refused:
					t.Errorf("after the /reload config the new limit did not take effect: op=%#x %q", ev.Op, ev.Text)
				case !reload && refused:
					t.Errorf("without reload the IP was refused: %q", ev.Text)
				case !reload && ev.Op != 0x0A:
					t.Errorf("the control should enter: op=%#x %q", ev.Op, ev.Text)
				}
			})
		}
	}
}

func TestLoginServiceMatchesProtocolAndReturnsCharacterList(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		catalog, loginOnly, missing bool
	}{
		{name: "catalog", catalog: true, loginOnly: true},
		{name: "default"},
		{name: "default_login_server_only", loginOnly: true},
		{name: "catalog_missing", catalog: true, missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := refRoot(t)
			env := newReservedEnv(t, fmt.Sprintf(`
bindOnlyGlobalAddress = true
serverName = "Local Test World"
accountManager = false
onOrOffCharlist = false
freePremium = false
loginOnlyWithLoginServer = %t
`, tc.loginOnly))
			env.opts.LoginServer = tc.catalog
			linkDatapackForLoginRevision(t, env.dir, ref)
			t.Chdir(env.dir)

			if tc.catalog && !tc.missing {
				const servers = `<servers>
  <server id="0" name="Futuro" address="127.0.0.1" port="7190" versionMin="861" versionMax="900"/>
  <server id="7" name="Remoto" address="127.0.0.7" port="7197" versionMin="850" versionMax="860"/>
</servers>`
				if err := os.WriteFile("data/XML/servers.xml", []byte(servers), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			const banner = ">> Loading game servers"
			if tc.missing {
				s, err := Boot(env.opts)
				if s != nil {
					s.Close()
				}
				var startup *StartupError
				if s != nil || !errors.As(err, &startup) || startup.Msg != "Unable to load game servers!" {
					t.Fatalf("Boot with missing catalog: returned server=%t, error=%v", s != nil, err)
				}
				requireInOrder(t, env.out.String(), ">> Loading mods...", banner, "Unable to load game servers!")
				if strings.Contains(env.out.String(), ">> Loading experience stages") {
					t.Fatal("Boot advanced after failure of the catalog")
				}
				return
			}

			seedAdmissionWorlds(t, env.dbFile)
			s, done := startRun(t, env)
			t.Cleanup(func() {
				s.Close()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(5 * time.Second):
					t.Error("Run did not end")
				}
			})
			if tc.catalog {
				requireInOrder(t, env.out.String(), ">> Loading mods...", banner, ">> Loading experience stages")
			} else if strings.Contains(env.out.String(), banner) {
				t.Fatal("the default profile tried to load the catalog")
			}

			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[0]))
			reply, err := testclient.Login(addr, testclient.LoginParams{
				Account: "tester", Password: "pw", Version: 860, Timeout: 5 * time.Second,
			})
			if tc.loginOnly && !tc.catalog {
				if reply != nil || !errors.Is(err, io.EOF) {
					t.Fatalf("login disabled: reply=%+v, error=%v", reply, err)
				}
			} else {
				want := testclient.Char{Name: "Alice", World: "Local Test World", IP: 0x0100007f, Port: uint16(env.ports[1])}
				if tc.catalog {
					want = testclient.Char{Name: "Bea", World: "Remoto", IP: 0x0700007f, Port: 7197}
				}
				if err != nil || reply.Refusal != nil || !reply.ClosedBy || reply.Premium != 30 ||
					!slices.Equal(reply.Chars, []testclient.Char{want}) {
					t.Fatalf("login 8.60: reply=%+v, error=%v, expected character=%+v", reply, err, want)
				}
			}
			checkLegacyLoginAvailability(t, addr, tc.catalog || !tc.loginOnly)
		})
	}
}

func linkDatapackForLoginRevision(t *testing.T, dir, ref string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "data", "XML"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, level := range []struct{ path, skip string }{{"data", "XML"}, {"data/XML", "servers.xml"}} {
		entries, err := os.ReadDir(filepath.Join(ref, level.path))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if name := entry.Name(); name != level.skip {
				if err := os.Symlink(filepath.Join(ref, level.path, name), filepath.Join(dir, level.path, name)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := os.Symlink(filepath.Join(ref, "mods"), filepath.Join(dir, "mods")); err != nil {
		t.Fatal(err)
	}
}

func seedAdmissionWorlds(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedAlice(t, db)
	execFixtureSQL(t, db, "UPDATE accounts SET lastday=0 WHERE id=10",
		"INSERT INTO players (id,name,world_id,group_id,account_id,town_id,conditions,rank_id) VALUES (12,'Bea',7,1,10,1,X'',0)")
}

func checkLegacyLoginAvailability(t *testing.T, addr string, enabled bool) {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	// Login 7.60 has no checksum and receives a plain version refusal before RSA.
	request := [19]byte{17, 0, 0x01, 2, 0, 0xF8, 0x02}
	if _, err := conn.Write(request[:]); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	if enabled {
		message := protologin.ClientVersionString
		want = binary.LittleEndian.AppendUint16(nil, uint16(3+len(message)))
		want = append(want, 0x0A)
		want = binary.LittleEndian.AppendUint16(want, uint16(len(message)))
		want = append(want, message...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("old login (active=%t): reply %x, expected %x", enabled, got, want)
	}
}

const loginCastProbeTimeout = 5 * time.Second

type motdProbeStore struct {
	persist.WorldMetadata
	attempts int
}

func (s *motdProbeStore) SaveMotd(id int32, text string) bool {
	s.attempts++
	return s.WorldMetadata.SaveMotd(id, text)
}

// Only a successful login list can save a new message-of-the-day revision after a reload.
func TestLoginReturnsUpdatedMOTDSQLite860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		realDatapack:    true,
		config:          "enableCast=true\nmotd=\"INIT\"\n",
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
		login:           []string{"Alice"},
		preBoot: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `DELETE FROM server_motd WHERE world_id=0`,
				`INSERT INTO server_motd (id, world_id, text) VALUES (41,0,'A')`)
		},
	})
	assertStored := func(count, id int, msg string) {
		t.Helper()
		var gotCount, gotID int
		var gotText string
		err := w.db.QueryRow(`SELECT (SELECT count(*) FROM server_motd WHERE world_id=0), id, text
			FROM server_motd WHERE world_id=0 ORDER BY id DESC LIMIT 1`).Scan(&gotCount, &gotID, &gotText)
		if err != nil || gotCount != count || gotID != id || gotText != msg {
			t.Fatalf("SQLite MOTD: %d lines, %d/%q, error %v; expected %d lines, %d/%q", gotCount, gotID, gotText, err, count, id, msg)
		}
	}
	assertStored(1, 41, "A")
	cfg := w.s.ConfigHolder.Load()
	cfgFile := cfg.String(config.ConfigFile)
	probe := &motdProbeStore{WorldMetadata: w.s.Store.(persist.WorldMetadata)}
	w.onQueue(func(g *world.Game) { g.Metadata = probe })
	reload := func(text string) {
		t.Helper()
		before, err := os.ReadFile(cfgFile)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgFile, append(before, fmt.Sprintf("\nmotd=%q\n", text)...), 0600); err != nil {
			t.Fatal(err)
		}
		var queued bool
		w.onQueue(func(g *world.Game) { queued = g.ReloadInfo(world.RELOAD_CONFIG, 0) })
		if !queued {
			t.Fatal("queue refused reload")
		}
		waitOnQueue(t, w.s.Queue, loginCastProbeTimeout, func() bool {
			return w.s.ConfigHolder.Load().String(config.Motd) == text
		}, "reload did not publish "+text)
	}
	reload("B")
	assertStored(1, 41, "A")
	reload("C")
	assertStored(1, 41, "A")

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(cfg.Number(config.LoginPort))))
	normal := testclient.LoginParams{Account: "tester", Password: "pw", Timeout: loginCastProbeTimeout}
	cast := testclient.LoginParams{Timeout: loginCastProbeTimeout}
	for _, param := range []testclient.LoginParams{
		{Account: "tester", Password: "errada", Timeout: loginCastProbeTimeout},
		cast,
	} {
		reply, err := testclient.Login(addr, param)
		if err != nil || reply.Refusal == nil {
			t.Fatalf("refused login: reply %+v, error %v", reply, err)
		}
	}
	assertStored(1, 41, "A")
	w.onQueue(func(g *world.Game) { g.PlayerByName("Alice").SetCasting(true) })

	assertPair := func(reply *testclient.LoginReply, err error, id int, msg string) {
		t.Helper()
		if err != nil || reply.Refusal != nil || len(reply.Chars) == 0 || reply.MotdID != id || reply.Motd != msg {
			t.Fatalf("list 8.60: reply %+v, error %v; expected %d/%q", reply, err, id, msg)
		}
	}
	loginBoth := func(id int, msg string) {
		t.Helper()
		type result struct {
			reply *testclient.LoginReply
			err   error
		}
		done := make(chan result, 2)
		for _, param := range []testclient.LoginParams{normal, cast} {
			go func() {
				reply, err := testclient.Login(addr, param)
				done <- result{reply, err}
			}()
		}
		for range 2 {
			got := <-done
			assertPair(got.reply, got.err, id, msg)
		}
	}
	assertAttempts := func(want int) {
		t.Helper()
		var got int
		w.onQueue(func(*world.Game) { got = probe.attempts })
		if got != want {
			t.Fatalf("attempts of SaveMotd = %d, expected %d", got, want)
		}
	}
	assertAttempts(0)
	loginBoth(42, "C")
	assertStored(2, 42, "C")
	assertAttempts(1)

	execFixtureSQL(t, w.db, `CREATE TRIGGER reject_motd BEFORE INSERT ON server_motd
		WHEN NEW.text = 'D' BEGIN SELECT RAISE(ABORT, 'fixture'); END`)
	reload("D")
	loginBoth(42, "D")
	assertStored(2, 42, "C")
	assertAttempts(2)

	w.stop()
	execFixtureSQL(t, w.db, "DROP TRIGGER reject_motd")
	env := restartTestEnv(t, w.s.opts)
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("restarted server did not stop")
		}
	})
	assertStored(2, 42, "C")
	addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[0]))
	reply, err := testclient.Login(addr, normal)
	assertPair(reply, err, 43, "D")
	assertStored(3, 43, "D")
}

// waitOnQueue reads the condition from a later dispatcher turn.
// ReloadInfo returns before its timer stores the new holder, and the timeout only fails the test.
func waitOnQueue(t *testing.T, q *dispatch.Queue, timeout time.Duration, ready func() bool, why string) {
	t.Helper()
	if ready() {
		return
	}
	done := make(chan struct{})
	var stop atomic.Bool
	var once sync.Once
	var check func()
	check = func() {
		if stop.Load() {
			return
		}
		if ready() {
			once.Do(func() { close(done) })
			return
		}
		if q.AddEvent(dispatch.MinTicks, check) == 0 {
			once.Do(func() { close(done) })
		}
	}
	if q.AddEvent(dispatch.MinTicks, check) == 0 {
		t.Fatal("queue is not running")
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		if !ready() {
			t.Fatalf("%s: queue stopped", why)
		}
	case <-timer.C:
		stop.Store(true)
		if ready() {
			return
		}
		t.Fatalf("%s: not met within %s", why, timeout)
	}
}
