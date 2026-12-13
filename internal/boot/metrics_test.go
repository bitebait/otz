// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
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
	want, _, _ := strings.Cut(zeros.Body.String(), "# HELP tfs_go_")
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
			if err != nil || res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), want) ||
				!strings.HasSuffix(string(body), "tfs_dispatch_task_duration_seconds_sum 0\ntfs_dispatch_task_duration_seconds_count 0\n") {
				t.Errorf("GET /metrics = %d, %v, body = %q, want 200 with zero metrics", res.StatusCode, err, body)
			}
		})
	}
	scrapes.Wait()
}

func TestBootMetricsLifecycle(t *testing.T) {
	testBootMetricsLifecycle(t, func() {}, false)
}

func TestBootMetricsTaskDurationOptIn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		want    uint64
	}{
		{name: "disabled"},
		{name: "enabled without slow tick logging", enabled: true, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener := metricsTestListener(t)
			listen := ""
			if tc.enabled {
				listen = listener.Addr().String()
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "config.lua")
			settings := fmt.Sprintf("sqlType = 'sqlite'\nlogsDirectory = %q\nslowTickThresholdMs = 0\nmetricsListen = %q\n", filepath.Join(dir, "logs"), listen)
			if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
				t.Fatal(err)
			}
			s := &Server{out: newConsole(io.Discard), opts: Options{
				Overrides: config.Overrides{ConfigFile: path}, preparedDatapack: &bootDatapack{},
			}}
			t.Cleanup(s.Close)
			if err := s.loadConfig(io.Discard); err != nil {
				t.Fatal(err)
			}
			if got := s.metricsSnapshot().DispatchTaskDuration; got != (dispatch.TaskDurationHistogram{}) {
				t.Fatalf("snapshot before first task = %+v", got)
			}
			metrics := serveMetrics(listener, false, s.metricsSnapshot, nil)
			t.Cleanup(func() { _ = metrics.Close() })
			blocked, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			if !s.Queue.Post(func() {}) || !s.Queue.Post(func() {
				close(blocked)
				<-release
			}) {
				t.Fatal("queue refused test tasks")
			}
			go func() {
				defer close(done)
				s.Close()
			}()
			select {
			case <-blocked:
			case <-time.After(5 * time.Second):
				t.Fatal("second task did not start")
			}
			client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
			res, err := client.Get("http://" + listener.Addr().String() + "/metrics")
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			want := fmt.Sprintf("tfs_dispatch_task_duration_seconds_count %d\n", tc.want)
			if err != nil || res.StatusCode != http.StatusOK || !strings.HasSuffix(string(body), want) {
				t.Fatalf("scrape while task is blocked = %d, %v, want 200 and %q", res.StatusCode, err, want)
			}
			resume()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("queue did not drain")
			}
			if got := s.metricsSnapshot().DispatchTaskDuration; got != (dispatch.TaskDurationHistogram{}) {
				t.Fatalf("snapshot after queue removal = %+v", got)
			}
		})
	}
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
			DispatchTaskDuration: dispatch.TaskDurationHistogram{
				Buckets:        [10]uint64{0: 2, 2: 3, 3: 1, 9: 4},
				SumNanoseconds: 700000123,
			},
		}
	}, nil)
	t.Cleanup(func() { _ = server.Close() })
	server.markReady()
	res := httptest.NewRecorder()
	server.http.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("scrape response = %d, %v", res.Code, res.Header())
	}
	golden, err := os.ReadFile("testdata/metrics.prom")
	if err != nil {
		t.Fatal(err)
	}
	legacy, _, ok := strings.Cut(res.Body.String(), "# HELP tfs_go_")
	if !ok || legacy != strings.ReplaceAll(string(golden), "\r\n", "\n") {
		t.Fatalf("legacy metrics changed:\n%s", legacy)
	}
	const wantHistogram = `# HELP tfs_dispatch_task_duration_seconds Dispatcher task execution duration in seconds.
# TYPE tfs_dispatch_task_duration_seconds histogram
tfs_dispatch_task_duration_seconds_bucket{le="0.0001"} 2
tfs_dispatch_task_duration_seconds_bucket{le="0.00025"} 2
tfs_dispatch_task_duration_seconds_bucket{le="0.0005"} 5
tfs_dispatch_task_duration_seconds_bucket{le="0.001"} 6
tfs_dispatch_task_duration_seconds_bucket{le="0.002"} 6
tfs_dispatch_task_duration_seconds_bucket{le="0.005"} 6
tfs_dispatch_task_duration_seconds_bucket{le="0.01"} 6
tfs_dispatch_task_duration_seconds_bucket{le="0.025"} 6
tfs_dispatch_task_duration_seconds_bucket{le="0.05"} 6
tfs_dispatch_task_duration_seconds_bucket{le="+Inf"} 10
tfs_dispatch_task_duration_seconds_sum 0.700000123
tfs_dispatch_task_duration_seconds_count 10
`
	body := res.Body.String()
	if !strings.HasSuffix(body, wantHistogram) || strings.Count(body, "# TYPE tfs_dispatch_task_duration_seconds ") != 1 {
		t.Fatalf("unexpected dispatcher histogram:\n%s", body)
	}
}

func TestDispatchTaskDurationEncoderDoesNotAllocate(t *testing.T) {
	var buffer [2048]byte
	h := dispatch.TaskDurationHistogram{Buckets: [10]uint64{9: ^uint64(0)}, SumNanoseconds: ^uint64(0)}
	const want = "tfs_dispatch_task_duration_seconds_sum 18446744073.709551615\ntfs_dispatch_task_duration_seconds_count 18446744073709551615\n"
	if got := string(appendDispatchTaskDuration(buffer[:0], h)); !strings.HasSuffix(got, want) {
		t.Fatalf("histogram at maximum values = %q, want suffix %q", got, want)
	}
	if got := testing.AllocsPerRun(100, func() { _ = appendDispatchTaskDuration(buffer[:0], h) }); got != 0 {
		t.Errorf("histogram encoder allocations = %v, want 0", got)
	}
}

func BenchmarkDispatchTaskDurationEncoder(b *testing.B) {
	var buffer [2048]byte
	h := dispatch.TaskDurationHistogram{Buckets: [10]uint64{0: 2, 2: 3, 3: 1, 9: 4}, SumNanoseconds: 700000123}
	b.ReportAllocs()
	for b.Loop() {
		_ = appendDispatchTaskDuration(buffer[:0], h)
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

func TestMetricsAdmissionRefusedSeries(t *testing.T) {
	res := httptest.NewRecorder()
	writeMetrics(res, true, metricsSnapshot{AdmissionPerIP: 5, AdmissionMaxConns: 1})
	body := res.Body.String()
	for _, line := range []string{
		"tfs_admission_refused_total{reason=\"per_ip\"} 5\n",
		"tfs_admission_refused_total{reason=\"max_conns\"} 1\n",
	} {
		if !strings.Contains(body, line) {
			t.Fatalf("missing %q\n%s", line, body)
		}
	}
	if strings.Count(body, "tfs_admission_refused_total{") != 2 {
		t.Fatalf("series = %d\n%s", strings.Count(body, "tfs_admission_refused_total{"), body)
	}
	mgr := server.NewManager(server.Options{})
	t.Cleanup(func() { mgr.Stop(); mgr.Wait() })
	snap := (&Server{Services: mgr}).metricsSnapshot()
	if snap.AdmissionPerIP != 0 || snap.AdmissionMaxConns != 0 {
		t.Fatalf("copied per_ip=%d max_conns=%d, want 0", snap.AdmissionPerIP, snap.AdmissionMaxConns)
	}
}

type metricsCloseProtocol struct{ connected chan<- *server.Conn }

func (p metricsCloseProtocol) OnConnect(conn *server.Conn) {
	p.connected <- conn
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
	connected := make(chan *server.Conn, 1)
	err := mgr.Add(server.Service{
		ID: 0x0A, SingleSocket: true, Name: "game",
		New: func(*server.Conn) server.Protocol {
			return metricsCloseProtocol{connected: connected}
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
	deadline := servertest.Deadline(t)
	var conn *server.Conn
	select {
	case conn = <-connected:
	case <-deadline:
		t.Fatal("connection was not accepted")
	}
	if _, err := client.Write([]byte{0, 0}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-conn.Done():
	case <-deadline:
		t.Fatal("connection did not finish closing")
	}
	if _, err := io.Copy(io.Discard, client); err != nil {
		t.Fatal(err)
	}
	if mgr.CloseCount("game", "frame_invalid") != 1 {
		t.Fatalf("totals = %+v", mgr.CloseTotals())
	}
	res := httptest.NewRecorder()
	published := &Server{}
	published.metricsServices.Store(mgr)
	writeMetrics(res, false, published.metricsSnapshot())
	line := "tfs_conn_close_total{protocol=\"game\",reason=\"frame_invalid\"} 1\n"
	if !strings.Contains(res.Body.String(), line) {
		t.Fatalf("metrics =\n%s", res.Body.String())
	}
}

type metricsSaveWriter struct {
	persist.WorldSaveWriter
	calls chan metricsSaveCall
	stop  chan struct{}
}

type metricsSaveCall struct {
	shallow bool
	result  chan persist.WorldSaveResult
}

func (w *metricsSaveWriter) SaveWorld(_ context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	call := metricsSaveCall{shallow: batch.Shallow, result: make(chan persist.WorldSaveResult, 1)}
	select {
	case w.calls <- call:
		select {
		case result := <-call.result:
			result.ID = batch.ID
			return result
		case <-w.stop:
		}
	case <-w.stop:
	}
	return persist.WorldSaveResult{ID: batch.ID, Outcome: persist.WorldSaveCommitted}
}

func (w *metricsSaveWriter) next(t *testing.T, shallow bool) metricsSaveCall {
	t.Helper()
	select {
	case call := <-w.calls:
		if call.shallow != shallow {
			t.Fatalf("save shallow = %t, want %t", call.shallow, shallow)
		}
		return call
	case <-time.After(5 * time.Second):
		t.Fatal("save did not reach the writer")
		return metricsSaveCall{}
	}
}

func worldSaveMetricsFixture(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/world_save_metrics")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, path := range []string{"data/items/items.otb", "data/world/fixture.otbm"} {
		raw, err := os.ReadFile(path + ".hex")
		if err != nil {
			t.Fatal(err)
		}
		data, err := hex.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
		if err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir("mods", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := initSQLite(t.Context(), defaultSQLiteFile); err != nil {
		t.Fatal(err)
	}
}

func TestBootWorldSaveMetrics(t *testing.T) {
	worldSaveMetricsFixture(t)
	var output syncBuf
	s, err := Boot(Options{
		Overrides:     config.Overrides{ConfigFile: "config.lua", NoScript: true},
		Stdin:         strings.NewReader("y\n"),
		Stdout:        &output,
		ForceLoopback: true,
		listen: func(netip.AddrPort) (net.Listener, error) {
			return net.Listen("tcp4", testLoopback+":0")
		},
	})
	if err != nil {
		t.Fatalf("boot: %v\n%s", err, output.String())
	}
	t.Cleanup(s.Close)
	writer := &metricsSaveWriter{calls: make(chan metricsSaveCall), stop: make(chan struct{})}
	defer close(writer.stop)
	s.Game.WrapWorldSaveWriter(func(underlying persist.WorldSaveWriter) persist.WorldSaveWriter {
		writer.WorldSaveWriter = underlying
		return writer
	})
	listener := metricsTestListener(t)
	s.metricsScripts.Store(nil)
	s.metrics = serveMetrics(listener, false, s.metricsSnapshot, func() bool {
		return s.Status.State() == world.GAMESTATE_SHUTDOWN
	})
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	url := "http://" + listener.Addr().String() + "/metrics"
	scrape := func(ready string) map[string]string {
		t.Helper()
		res, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), "\ntfs_ready "+ready+"\n") {
			t.Fatalf("scrape status = %d, error = %v, want 200 with tfs_ready %s", res.StatusCode, err, ready)
		}
		values := make(map[string]string)
		for line := range strings.SplitSeq(string(body), "\n") {
			if !strings.HasPrefix(line, "tfs_world_save_") {
				continue
			}
			key, value, ok := strings.Cut(line, " ")
			if _, duplicate := values[key]; !ok || duplicate {
				t.Fatalf("invalid or repeated sample %q", line)
			}
			values[key] = value
		}
		const series = 2 * 3 * (1 + 2*(len(persist.WorldSaveTimings{})+4))
		if len(values) != series {
			t.Fatalf("got %d world save series, want %d", len(values), series)
		}
		return values
	}
	check := func(values map[string]string, key, want string) {
		t.Helper()
		if got := values[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	initial := scrape("0")
	for key := range initial {
		check(initial, key, "0")
	}

	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	output.waitFor(t, 0, "server Online!", 5*time.Second)
	if !s.Queue.Post(func() { s.Game.SaveServer(true) }) {
		t.Fatal("queue rejected first save")
	}
	first := writer.next(t, true)
	if !s.Queue.Post(func() {
		s.Game.SaveServer(true)
		s.Game.SaveServer(false)
	}) {
		t.Fatal("queue rejected coalesced requests")
	}
	onQueue(t, s)
	if blocked := scrape("1"); !maps.Equal(blocked, initial) {
		t.Fatal("a pending save changed the counters while the writer was blocked")
	}

	committed := persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted, Attempts: 2}
	committed.Timings[persist.SavePhaseCommit] = persist.WorldSaveMeasurement{Runs: 2, Duration: 1234567890 * time.Nanosecond}
	committed.Timings[persist.SavePhaseReconcile] = persist.WorldSaveMeasurement{Runs: 1, Duration: 500 * time.Millisecond}
	first.result <- committed
	second := writer.next(t, false)
	values := scrape("1")
	const shallowCommit = `tfs_world_save_total{type="shallow",outcome="committed"}`
	const fullRollback = `tfs_world_save_total{type="full",outcome="rolled_back"}`
	const fullCommit = `tfs_world_save_total{type="full",outcome="committed"}`
	check(values, shallowCommit, "1")
	check(values, fullRollback, "0")
	check(values, fullCommit, "0")
	check(values, `tfs_world_save_phase_runs_total{type="shallow",outcome="committed",phase="commit"}`, "2")
	check(values, `tfs_world_save_phase_seconds_total{type="shallow",outcome="committed",phase="commit"}`, "1.23456789")
	check(values, `tfs_world_save_phase_seconds_total{type="shallow",outcome="committed",phase="reconcile"}`, "0.5")
	check(values, `tfs_world_save_phase_runs_total{type="shallow",outcome="committed",phase="house_items"}`, "0")

	s.Shutdown()
	rolledBack := persist.WorldSaveResult{Outcome: persist.WorldSaveRolledBack, Stage: persist.WorldSavePlayers, Err: errors.New("write rejected")}
	rolledBack.Timings[persist.SavePhaseRollback] = persist.WorldSaveMeasurement{Runs: 1, Duration: 27 * time.Nanosecond}
	second.result <- rolledBack
	final := writer.next(t, false)
	values = scrape("0")
	check(values, shallowCommit, "1")
	check(values, fullRollback, "1")
	check(values, fullCommit, "0")
	check(values, `tfs_world_save_phase_runs_total{type="full",outcome="rolled_back",phase="commit"}`, "0")
	check(values, `tfs_world_save_phase_seconds_total{type="full",outcome="rolled_back",phase="rollback"}`, "0.000000027")
	final.result <- persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish after the last save")
	}
	if got := s.metricsSnapshot().WorldSave; got != (world.WorldSaveMetricsSnapshot{}) {
		t.Fatal("shutdown retained the world save metrics source")
	}
	snapshot := s.Game.WorldSaveMetrics()
	for labels, counts := range snapshot.All {
		if labels.Type == "full" && labels.Outcome == "committed" && counts.Saves != 1 {
			t.Errorf("completed shutdown saves = %d, want 1", counts.Saves)
		}
	}
}
