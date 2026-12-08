// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func metricsTestListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

func TestMetricsListenerOptInAndBindFailure(t *testing.T) {
	server, err := startMetricsServer(netip.AddrPort{}, true, nil, nil)
	if err != nil || server != nil {
		t.Fatalf("disabled listener = %v, %v", server, err)
	}
	bound := metricsTestListener(t)
	addr := bound.Addr().(*net.TCPAddr).AddrPort()
	if server, err := startMetricsServer(addr, false, nil, nil); server != nil || err == nil || !strings.Contains(err.Error(), "metricsListen") {
		t.Fatalf("startMetricsServer on occupied port = %v, %v", server, err)
	}
}

func TestMetricsDurationNonPositive(t *testing.T) {
	for _, duration := range []time.Duration{0, -time.Nanosecond, -time.Second} {
		if got := metricSeconds(duration); got != "0" {
			t.Errorf("metricSeconds(%v) = %q, want 0", duration, got)
		}
	}
}

func TestBootMetricsValidationAndBindFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	bound := metricsTestListener(t)
	for _, test := range []struct {
		name, settings, want string
		forceLoopback        bool
	}{
		{"invalid", `metricsListen = "[::]:9090"`, "metricsListen: expected a specific unicast IP", false},
		{"occupied", fmt.Sprintf(`metricsListen = %q`, bound.Addr().String()), fmt.Sprintf("metricsListen %q", bound.Addr().String()), false},
		{"forced loopback", fmt.Sprintf(`metricsListen = "192.0.2.1:%d"`, bound.Addr().(*net.TCPAddr).Port), fmt.Sprintf("metricsListen %q", bound.Addr().String()), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.lua")
			if err := os.WriteFile(path, []byte(test.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			s, err := Boot(Options{
				Overrides:        config.Overrides{ConfigFile: path},
				ForceLoopback:    test.forceLoopback,
				Stdout:           io.Discard,
				Stdin:            strings.NewReader("y\n"),
				preparedDatapack: &bootDatapack{},
			})
			if s != nil {
				s.Close()
			}
			if s != nil || err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Boot() = %v, %v, want %q", s, err, test.want)
			}
		})
	}
}

func TestBootMetricsConcurrentScrapesBeforeInit(t *testing.T) {
	s := &Server{}
	listener := metricsTestListener(t)
	server := serveMetrics(listener, false, s.metricsSnapshot, nil)
	t.Cleanup(func() { _ = server.Close() })
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	url := "http://" + listener.Addr().String() + "/metrics"

	zeros := httptest.NewRecorder()
	writeMetrics(zeros, false, metricsSnapshot{})
	want := zeros.Body.String()
	var scrapes sync.WaitGroup
	for range 16 {
		scrapes.Go(func() {
			res, err := client.Get(url)
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != http.StatusOK || string(body) != want {
				t.Errorf("GET /metrics = %d, %v, body = %q, want 200 with zero metrics", res.StatusCode, err, body)
			}
		})
	}
	scrapes.Wait()
}

func TestBootMetricsLifecycle(t *testing.T) {
	testBootMetricsLifecycle(t, func() {}, false)
}

func testBootMetricsLifecycle(t *testing.T, pause func(), measure bool) {
	t.Helper()
	listener := metricsTestListener(t)
	env := newReservedEnv(t, "\nslowTickThresholdMs = 1\nslowScriptThresholdMs = 1\n")
	startup, err := tools.ParseXML("startup.xml", []byte(`<globalevent name="metrics-test" type="startup" buffer="metricsPause()"/>`))
	if err != nil {
		t.Fatal(err)
	}
	var registered bool
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		events := s.Scripts.GlobalEvents
		state := events.Interface().State()
		state.SetGlobal("metricsPause", state.NewFunction(func(*lua.LState) int {
			pause()
			return 0
		}))
		registered = events.ParseEventNode(startup.Root, "", false)
	}
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if !registered {
		t.Fatal("startup event was not registered")
	}
	if measure {
		if scripts := s.metricsSnapshot().GlobalEvents; scripts.Count == 0 || scripts.Max < time.Millisecond {
			t.Fatalf("Lua snapshot = %+v after slow startup event", scripts)
		}
	}
	s.metrics = serveMetrics(listener, true, s.metricsSnapshot, func() bool {
		return s.Status.State() == world.GAMESTATE_SHUTDOWN
	})
	url := "http://" + listener.Addr().String()
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(path string) (int, string, error) {
		res, err := client.Get(url + path)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		return res.StatusCode, string(body), err
	}
	check := func(path string, wantCode int, wantBody string) {
		t.Helper()
		if code, body, err := get(path); err != nil || code != wantCode || !strings.Contains(body, wantBody) {
			t.Fatalf("%s = %d %q, %v, want %d and %q", path, code, body, err, wantCode, wantBody)
		}
	}
	check("/healthz", http.StatusServiceUnavailable, "unavailable\n")
	check("/debug/pprof/", http.StatusOK, "Types of profiles available")
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	env.out.waitFor(t, 0, "server Online!", 5*time.Second)
	check("/healthz", http.StatusOK, "ok\n")
	if measure {
		if !s.Queue.Post(pause) {
			t.Fatal("queue refused test task")
		}
		onQueue(t, s)
		if ticks := s.metricsSnapshot().Dispatch; ticks.Count == 0 || ticks.Max < time.Millisecond {
			t.Fatalf("dispatcher snapshot = %+v after slow task", ticks)
		}
	}
	check("/metrics", http.StatusOK, "tfs_ready 1\n")

	stopped, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	if !s.Queue.Post(func() {
		s.shutdown()
		close(stopped)
		<-release
	}) {
		t.Fatal("queue refused shutdown")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not start shutdown")
	}
	check("/healthz", http.StatusServiceUnavailable, "unavailable\n")
	check("/metrics", http.StatusOK, "tfs_ready 0\n")
	resume()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not finish shutdown")
	}
	if _, _, err := get("/healthz"); err == nil {
		t.Fatal("metrics listener remained open after shutdown")
	}
}

func TestHealthzLifecycle(t *testing.T) {
	listener := metricsTestListener(t)
	var gameStopping atomic.Bool
	server := serveMetrics(listener, false, nil, gameStopping.Load)
	t.Cleanup(func() { _ = server.Close() })
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	url := "http://" + listener.Addr().String()
	check := func(path string, status int, body string) {
		t.Helper()
		res, err := client.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		content, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status || !strings.Contains(string(content), body) {
			t.Fatalf("%s: got %d %q (%v), want %d %q", path, res.StatusCode, content, err, status, body)
		}
	}
	check("/healthz", http.StatusServiceUnavailable, "unavailable\n")
	check("/metrics", http.StatusOK, "tfs_ready 0\n")
	server.markReady()
	check("/healthz", http.StatusOK, "ok\n")
	check("/metrics", http.StatusOK, "tfs_ready 1\n")
	gameStopping.Store(true)
	check("/healthz", http.StatusServiceUnavailable, "unavailable\n")
	check("/metrics", http.StatusOK, "tfs_ready 0\n")
	server.markStopping()
	gameStopping.Store(false)
	server.markReady()
	check("/healthz", http.StatusServiceUnavailable, "unavailable\n")
	check("/metrics", http.StatusOK, "tfs_ready 0\n")
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if res, err := client.Get(url + "/healthz"); err == nil {
		res.Body.Close()
		t.Fatal("listener remained open after Close")
	}
}

func TestMetricsPrometheusSnapshot(t *testing.T) {
	server := serveMetrics(metricsTestListener(t), false, func() metricsSnapshot {
		return metricsSnapshot{
			Actions:         slowMetric{Count: 7, Max: 27000001 * time.Nanosecond},
			CreatureScripts: slowMetric{Count: 1, Max: 3 * time.Second},
			Dispatch:        slowMetric{Count: 4, Max: 1150 * time.Millisecond},
			RecoveredPanics: 2,
		}
	}, nil)
	t.Cleanup(func() { _ = server.Close() })
	server.markReady()
	res := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("scrape response = %d, %v", res.Code, res.Header())
	}
	lines := strings.Split(res.Body.String(), "\n")
	var families, samples []string
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "# HELP "):
			families = append(families, strings.Fields(line)[2])
		case !strings.HasPrefix(line, "#") && line != "":
			samples = append(samples, line)
		}
	}
	wantFamilies := []string{"tfs_ready", "tfs_lua_slow_calls_total", "tfs_lua_slow_max_seconds", "tfs_dispatch_slow_ticks_total", "tfs_dispatch_slow_max_seconds", "tfs_dispatch_recovered_panics_total", "tfs_conn_close_total"}
	want := []string{
		"tfs_ready 1",
		`tfs_lua_slow_calls_total{type="actions"} 7`, `tfs_lua_slow_calls_total{type="movements"} 0`,
		`tfs_lua_slow_calls_total{type="creaturescripts"} 1`, `tfs_lua_slow_calls_total{type="globalevents"} 0`,
		`tfs_lua_slow_calls_total{type="spells"} 0`, `tfs_lua_slow_calls_total{type="npc"} 0`,
		`tfs_lua_slow_max_seconds{type="actions"} 0.027000001`, `tfs_lua_slow_max_seconds{type="movements"} 0`,
		`tfs_lua_slow_max_seconds{type="creaturescripts"} 3`, `tfs_lua_slow_max_seconds{type="globalevents"} 0`,
		`tfs_lua_slow_max_seconds{type="spells"} 0`, `tfs_lua_slow_max_seconds{type="npc"} 0`,
		"tfs_dispatch_slow_ticks_total 4", "tfs_dispatch_slow_max_seconds 1.15",
		"tfs_dispatch_recovered_panics_total 2",
	}
	if !slices.Equal(families, wantFamilies) || !slices.Equal(samples, want) || lines[len(lines)-1] != "" {
		t.Fatalf("unexpected exposition:\n%s", res.Body)
	}
	for i, name := range families {
		kind := "gauge"
		if i == 1 || i == 3 || i == 5 || i == 6 {
			kind = "counter"
		}
		if strings.Count(res.Body.String(), "# TYPE "+name+" "+kind+"\n") != 1 {
			t.Errorf("missing TYPE %s %s", name, kind)
		}
	}
}

func TestMetricsConcurrentScrapes(t *testing.T) {
	var calls atomic.Uint64
	server := serveMetrics(metricsTestListener(t), false, func() metricsSnapshot {
		n := calls.Add(1)
		reading := slowMetric{Count: n, Max: time.Duration(n) * time.Second}
		return metricsSnapshot{NPC: reading, Dispatch: reading}
	}, nil)
	t.Cleanup(func() { _ = server.Close() })
	var scrapes sync.WaitGroup
	for i := 0; i < 16; i++ {
		scrapes.Go(func() {
			res := httptest.NewRecorder()
			server.http.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			_, tail, ok := strings.Cut(res.Body.String(), "\ntfs_dispatch_slow_ticks_total ")
			count, _, _ := strings.Cut(tail, "\n")
			if !ok || !strings.Contains(res.Body.String(), fmt.Sprintf("tfs_lua_slow_calls_total{type=%q} %s\n", "npc", count)) {
				t.Errorf("inconsistent snapshot for dispatcher count %q", count)
			}
		})
	}
	server.markReady()
	server.markStopping()
	scrapes.Wait()
	if calls.Load() != 16 {
		t.Fatalf("snapshot provider invoked %d times", calls.Load())
	}
}

// Report an explicit non-loopback address without binding a real interface in tests.
type metricsTestListenerAddr struct {
	net.Listener
	addr net.Addr
}

func (l metricsTestListenerAddr) Addr() net.Addr { return l.addr }

func TestPprofAccess(t *testing.T) {
	for _, test := range []struct {
		name   string
		enable bool
		bind   net.IP
		peer   string
		want   int
	}{
		{"disabled", false, net.IPv4(127, 0, 0, 1), "127.0.0.1:54321", http.StatusNotFound},
		{"loopback", true, net.IPv4(127, 0, 0, 1), "127.0.0.1:54321", http.StatusOK},
		{"IPv6 loopback", true, net.IPv6loopback, "[::1]:54321", http.StatusOK},
		{"IPv4 mapped loopback", true, net.IPv4(127, 0, 0, 1), "[::ffff:127.0.0.1]:54321", http.StatusOK},
		{"non-loopback listener", true, net.IPv4(192, 0, 2, 10), "127.0.0.1:54321", http.StatusNotFound},
		{"non-loopback peer", true, net.IPv4(127, 0, 0, 1), "192.0.2.11:54321", http.StatusNotFound},
		{"invalid peer", true, net.IPv4(127, 0, 0, 1), "localhost:54321", http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener := metricsTestListenerAddr{metricsTestListener(t), &net.TCPAddr{IP: test.bind, Port: 9090}}
			server := serveMetrics(listener, test.enable, nil, nil)
			defer server.Close()
			paths := []string{"/debug/pprof/", "/debug/pprof/heap?debug=1", "/debug/pprof/symbol"}
			if test.want == http.StatusNotFound {
				paths = append(paths, "/debug/pprof//heap")
			}
			for _, path := range paths {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.RemoteAddr = test.peer
				req.Host = "127.0.0.1"
				req.Header.Set("X-Forwarded-For", "127.0.0.1")
				req.Header.Set("Forwarded", "for=127.0.0.1")
				res := httptest.NewRecorder()
				server.http.Handler.ServeHTTP(res, req)
				if res.Code != test.want {
					t.Errorf("%s = %d, want %d", path, res.Code, test.want)
				}
			}
			res := httptest.NewRecorder()
			server.http.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/debug/pprof", nil))
			if res.Code != http.StatusNotFound {
				t.Errorf("bare pprof path = %d, want 404", res.Code)
			}
		})
	}
}

func TestMetricsConnCloseSamples(t *testing.T) {
	res := httptest.NewRecorder()
	writeMetrics(res, true, metricsSnapshot{
		RecoveredPanics: 2,
		ConnCloses:      []connCloseSample{{Protocol: "game", Reason: "read_timeout", Total: 3}},
	})
	body := res.Body.String()
	want := "tfs_conn_close_total{protocol=\"game\",reason=\"read_timeout\"} 3\n"
	if !strings.Contains(body, "tfs_dispatch_recovered_panics_total 2\n") || !strings.Contains(body, want) {
		t.Fatalf("exposition missing close sample:\n%s", body)
	}
	if strings.Count(body, "tfs_conn_close_total{") != 1 {
		t.Fatalf("close samples = %d\n%s", strings.Count(body, "tfs_conn_close_total{"), body)
	}
}

type metricsCloseProtocol struct{ onConnect func() }

func (p metricsCloseProtocol) OnConnect(*server.Conn) {
	if p.onConnect != nil {
		p.onConnect()
	}
}
func (metricsCloseProtocol) OnRecvFirstMessage(*server.Conn, *netmsg.NetworkMessage) {}
func (metricsCloseProtocol) ParsePacket(*server.Conn, *netmsg.NetworkMessage)        {}
func (metricsCloseProtocol) OnClose(*server.Conn)                                    {}

func TestMetricsConnCloseFromInvalidFrame(t *testing.T) {
	mgr := server.NewManager(server.Options{
		Listen: func(netip.AddrPort) (net.Listener, error) {
			return net.Listen("tcp", "127.0.0.1:0")
		},
		ReadTimeout: time.Hour,
		StopGrace:   time.Hour,
	})
	var client net.Conn
	t.Cleanup(func() {
		if client != nil {
			_ = client.Close()
		}
		mgr.Stop()
		mgr.Wait()
	})
	connected := make(chan struct{})
	err := mgr.Add(server.Service{
		ID: 0x0A, SingleSocket: true, Name: "game",
		New: func(*server.Conn) server.Protocol {
			return metricsCloseProtocol{onConnect: func() { close(connected) }}
		},
	}, 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	addrs := mgr.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("listeners = %d", len(addrs))
	}
	client, err = net.Dial("tcp", addrs[0].String())
	if err != nil {
		t.Fatal(err)
	}
	<-connected
	if _, err := client.Write([]byte{0, 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if mgr.CloseCount("game", "frame_invalid") != 1 {
		t.Fatalf("totals = %+v", mgr.CloseTotals())
	}
	res := httptest.NewRecorder()
	writeMetrics(res, false, (&Server{Services: mgr}).metricsSnapshot())
	line := "tfs_conn_close_total{protocol=\"game\",reason=\"frame_invalid\"} 1\n"
	if !strings.Contains(res.Body.String(), line) {
		t.Fatalf("metrics =\n%s", res.Body.String())
	}
}
