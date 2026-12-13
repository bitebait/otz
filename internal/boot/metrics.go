// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

const (
	metricsReadHeaderTimeout = 5 * time.Second
	metricsShutdownTimeout   = 5 * time.Second
)

const (
	metricsStarting uint32 = iota
	metricsReady
	metricsStopping
)

type slowMetric struct {
	Count uint64
	Max   time.Duration
}

type connCloseSample struct {
	Protocol string
	Reason   string
	Total    uint64
}

type metricsSnapshot struct {
	Actions, Movements, CreatureScripts, GlobalEvents, Spells, NPC slowMetric
	Dispatch                                                       slowMetric
	DispatchTaskDuration                                           dispatch.TaskDurationHistogram
	RecoveredPanics                                                uint64
	ConnCloses                                                     []connCloseSample
	AdmissionPerIP, AdmissionMaxConns                              uint64
	WriteQueue                                                     server.WriteQueueSnapshot
	WriteQueueValid                                                bool
	WorldSave                                                      world.WorldSaveMetricsSnapshot
}

type metricsServer struct {
	http         *http.Server
	done         chan struct{}
	phase        atomic.Uint32
	gameStopping func() bool
}

// startMetricsServer expects a provider that returns a copy without entering the game queue or Lua VM.
func startMetricsServer(addr netip.AddrPort, enablePprof bool, snapshot func() metricsSnapshot, gameStopping func() bool) (*metricsServer, error) {
	if !addr.IsValid() {
		return nil, nil
	}
	listener, err := net.Listen("tcp", addr.String())
	if err != nil {
		return nil, fmt.Errorf("metricsListen %q: %w", addr, err)
	}
	return serveMetrics(listener, enablePprof, snapshot, gameStopping), nil
}

func (s *Server) metricsSnapshot() metricsSnapshot {
	var values metricsSnapshot
	if services := s.metricsServices.Load(); services != nil {
		values.AdmissionPerIP, values.AdmissionMaxConns = services.AdmissionRefusals()
		for _, total := range services.CloseTotals() {
			values.ConnCloses = append(values.ConnCloses, connCloseSample{
				Protocol: total.Protocol, Reason: total.Reason, Total: total.Total,
			})
		}
		values.WriteQueue, values.WriteQueueValid = services.WriteQueueSnapshot()
	}
	if queue := s.metricsQueue.Load(); queue != nil {
		tick := queue.TickMetrics()
		values.Dispatch = slowMetric{Count: tick.SlowTicksTotal, Max: tick.SlowMax}
		values.DispatchTaskDuration = queue.TaskDurationHistogram()
		values.RecoveredPanics = tick.RecoveredPanics
	}
	if game := s.metricsGame.Load(); game != nil {
		values.WorldSave = game.WorldSaveMetrics()
	}
	scripts := s.metricsScripts.Load()
	if scripts == nil {
		return values
	}
	for _, family := range scripts.LuaProfileSnapshot() {
		metric := slowMetric{Count: family.SlowCalls, Max: family.Max}
		switch family.Type {
		case "actions":
			values.Actions = metric
		case "movements":
			values.Movements = metric
		case "creaturescripts":
			values.CreatureScripts = metric
		case "globalevents":
			values.GlobalEvents = metric
		case "spells":
			values.Spells = metric
		case "npc":
			values.NPC = metric
		}
	}
	return values
}

func serveMetrics(listener net.Listener, enablePprof bool, snapshot func() metricsSnapshot, gameStopping func() bool) *metricsServer {
	m := &metricsServer{done: make(chan struct{}), gameStopping: gameStopping}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", m.healthz)
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		var values metricsSnapshot
		if snapshot != nil {
			values = snapshot()
		}
		writeMetrics(w, m.ready(), values)
	})
	addr, ok := listener.Addr().(*net.TCPAddr)
	var profiles http.Handler
	if enablePprof && ok && addr.AddrPort().Addr().Unmap().IsLoopback() {
		profiles = pprofHandler()
	}
	m.http = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/debug/pprof" || strings.HasPrefix(r.URL.Path, "/debug/pprof/") {
				if profiles == nil || r.URL.Path == "/debug/pprof" {
					http.NotFound(w, r)
					return
				}
				profiles.ServeHTTP(w, r)
				return
			}
			mux.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: metricsReadHeaderTimeout,
		IdleTimeout:       30 * time.Second,
	}
	go func() {
		defer close(m.done)
		defer m.markStopping()
		_ = m.http.Serve(listener)
	}()
	return m
}

func (m *metricsServer) ready() bool {
	return m.phase.Load() == metricsReady && (m.gameStopping == nil || !m.gameStopping())
}

// markReady follows the start of game services. markStopping precedes game drain.
func (m *metricsServer) markReady() {
	if m != nil {
		m.phase.CompareAndSwap(metricsStarting, metricsReady)
	}
}

func (m *metricsServer) markStopping() {
	if m != nil {
		m.phase.Store(metricsStopping)
	}
}

// Close closes the optional metrics HTTP server.
func (m *metricsServer) Close() error {
	if m == nil {
		return nil
	}
	m.markStopping()
	ctx, cancel := context.WithTimeout(context.Background(), metricsShutdownTimeout)
	defer cancel()
	err := m.http.Shutdown(ctx)
	if err != nil {
		err = fmt.Errorf("shutdown metrics HTTP server: %w", errors.Join(err, m.http.Close()))
	}
	<-m.done
	return err
}

func (m *metricsServer) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if !m.ready() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("unavailable\n"))
		return
	}
	_, _ = w.Write([]byte("ok\n"))
}

func writeMetrics(w http.ResponseWriter, ready bool, snapshot metricsSnapshot) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	state := 0
	if ready {
		state = 1
	}
	lua := [...]struct {
		name  string
		value slowMetric
	}{
		{"actions", snapshot.Actions},
		{"movements", snapshot.Movements},
		{"creaturescripts", snapshot.CreatureScripts},
		{"globalevents", snapshot.GlobalEvents},
		{"spells", snapshot.Spells},
		{"npc", snapshot.NPC},
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# HELP tfs_ready Whether the game services are ready.\n# TYPE tfs_ready gauge\ntfs_ready %d\n", state)
	out.WriteString("# HELP tfs_lua_slow_calls_total Slow Lua callback executions.\n# TYPE tfs_lua_slow_calls_total counter\n")
	for _, family := range lua {
		fmt.Fprintf(&out, "tfs_lua_slow_calls_total{type=%q} %d\n", family.name, family.value.Count)
	}
	out.WriteString("# HELP tfs_lua_slow_max_seconds Longest slow Lua callback in seconds.\n# TYPE tfs_lua_slow_max_seconds gauge\n")
	for _, family := range lua {
		fmt.Fprintf(&out, "tfs_lua_slow_max_seconds{type=%q} %s\n", family.name, metricSeconds(family.value.Max))
	}
	fmt.Fprintf(&out, "# HELP tfs_dispatch_slow_ticks_total Slow dispatcher tasks.\n# TYPE tfs_dispatch_slow_ticks_total counter\ntfs_dispatch_slow_ticks_total %d\n", snapshot.Dispatch.Count)
	fmt.Fprintf(&out, "# HELP tfs_dispatch_slow_max_seconds Longest slow dispatcher task in seconds.\n# TYPE tfs_dispatch_slow_max_seconds gauge\ntfs_dispatch_slow_max_seconds %s\n", metricSeconds(snapshot.Dispatch.Max))
	fmt.Fprintf(&out, "# HELP tfs_dispatch_recovered_panics_total Recovered panics inside the game dispatcher.\n# TYPE tfs_dispatch_recovered_panics_total counter\ntfs_dispatch_recovered_panics_total %d\n", snapshot.RecoveredPanics)
	out.WriteString("# HELP tfs_conn_close_total Decisions that closed a connection or dropped aged queued output, by protocol and reason.\n# TYPE tfs_conn_close_total counter\n")
	for _, sample := range snapshot.ConnCloses {
		fmt.Fprintf(&out, "tfs_conn_close_total{protocol=%q,reason=%q} %d\n", sample.Protocol, sample.Reason, sample.Total)
	}
	out.WriteString("# HELP tfs_admission_refused_total Connections refused by a connection ceiling, by reason.\n# TYPE tfs_admission_refused_total counter\n")
	fmt.Fprintf(&out, "tfs_admission_refused_total{reason=%q} %d\n", "per_ip", snapshot.AdmissionPerIP)
	fmt.Fprintf(&out, "tfs_admission_refused_total{reason=%q} %d\n", "max_conns", snapshot.AdmissionMaxConns)
	appendRuntimeMetrics(&out)
	writeWriteQueueMetrics(&out, &snapshot)
	writeWorldSaveMetrics(&out, &snapshot.WorldSave)
	var buffer [2048]byte
	out.Write(appendDispatchTaskDuration(buffer[:0], snapshot.DispatchTaskDuration))
	_, _ = w.Write([]byte(out.String()))
}

// writeWriteQueueMetrics emits the three gauges together or not at all,
// because one unavailable sample makes the whole reading incomplete.
func writeWriteQueueMetrics(out *strings.Builder, snapshot *metricsSnapshot) {
	if !snapshot.WriteQueueValid {
		return
	}
	queue := &snapshot.WriteQueue
	var frames, bytes, age [32]byte
	for _, gauge := range [...]struct {
		name, help string
		value      []byte
	}{
		{"tfs_conn_write_queue_frames", "Output frames that still occupy a write queue slot.", strconv.AppendUint(frames[:0], queue.Frames, 10)},
		{"tfs_conn_write_queue_bytes", "Wire size in bytes of the output frames that still occupy a write queue slot.", strconv.AppendUint(bytes[:0], queue.Bytes, 10)},
		{"tfs_conn_write_queue_oldest_age_seconds", "Age in seconds of the oldest output frame that still occupies a write queue slot.", appendNanosecondsAsSeconds(age[:0], queue.OldestAgeNanoseconds)},
	} {
		fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s gauge\n%s %s\n", gauge.name, gauge.help, gauge.name, gauge.name, gauge.value)
	}
}

func writeWorldSaveMetrics(out *strings.Builder, snapshot *world.WorldSaveMetricsSnapshot) {
	const saves = "tfs_world_save_total"
	fmt.Fprintf(out, "# HELP %s Finished world saves by type and outcome.\n# TYPE %s counter\n", saves, saves)
	for labels, counts := range snapshot.All {
		fmt.Fprintf(out, "%s{type=%q,outcome=%q} %d\n", saves, labels.Type, labels.Outcome, counts.Saves)
	}
	for _, family := range [...]struct {
		name, help string
		seconds    bool
	}{
		{"tfs_world_save_phase_runs_total", "World save phase executions by final save outcome.", false},
		{"tfs_world_save_phase_seconds_total", "Time spent in world save phases by final save outcome.", true},
	} {
		fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s counter\n", family.name, family.help, family.name)
		var buffer [32]byte
		for labels, counts := range snapshot.All {
			for phase, measurement := range counts.Phases {
				fmt.Fprintf(out, "%s{type=%q,outcome=%q,phase=%q} ", family.name, labels.Type, labels.Outcome, phase)
				value := strconv.AppendUint(buffer[:0], measurement.Runs, 10)
				if family.seconds {
					value = appendNanosecondsAsSeconds(buffer[:0], measurement.Nanoseconds)
				}
				out.Write(value)
				out.WriteByte('\n')
			}
		}
	}
}

func appendDispatchTaskDuration(dst []byte, h dispatch.TaskDurationHistogram) []byte {
	const name = "tfs_dispatch_task_duration_seconds"
	const bucket = name + "_bucket{le=\""
	dst = append(dst, "# HELP "+name+" Dispatcher task execution duration in seconds.\n# TYPE "+name+" histogram\n"...)
	var total uint64
	bounds := dispatch.TaskDurationBounds()
	for i, count := range h.Buckets {
		total += count
		dst = append(dst, bucket...)
		if i < len(bounds) {
			dst = appendNanosecondsAsSeconds(dst, uint64(bounds[i]))
		} else {
			dst = append(dst, "+Inf"...)
		}
		dst = append(dst, "\"} "...)
		dst = strconv.AppendUint(dst, total, 10)
		dst = append(dst, '\n')
	}
	dst = append(dst, name+"_sum "...)
	dst = appendNanosecondsAsSeconds(dst, h.SumNanoseconds)
	dst = append(dst, "\n"+name+"_count "...)
	dst = strconv.AppendUint(dst, total, 10)
	return append(dst, '\n')
}

func appendNanosecondsAsSeconds(dst []byte, ns uint64) []byte {
	const scale = uint64(time.Second)
	dst = strconv.AppendUint(dst, ns/scale, 10)
	if fraction := ns % scale; fraction != 0 {
		start := len(dst)
		// The leading digit pads the fraction to nine places before becoming the point.
		dst = strconv.AppendUint(dst, scale+fraction, 10)
		dst[start] = '.'
		for dst[len(dst)-1] == '0' {
			dst = dst[:len(dst)-1]
		}
	}
	return dst
}

func metricSeconds(duration time.Duration) string {
	if duration <= 0 {
		return "0"
	}
	seconds := strconv.FormatInt(int64(duration/time.Second), 10)
	if ns := duration % time.Second; ns != 0 {
		seconds += "." + strings.TrimRight(fmt.Sprintf("%09d", ns), "0")
	}
	return seconds
}

func pprofHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().Unmap().IsLoopback() {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
