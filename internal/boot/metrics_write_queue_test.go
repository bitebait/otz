// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

const writeQueueSeries = "tfs_conn_write_queue_"

func scrapeMetrics(snapshot metricsSnapshot) string {
	res := httptest.NewRecorder()
	writeMetrics(res, true, snapshot)
	return res.Body.String()
}

func TestMetricsWriteQueueGauges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid bool
		queue server.WriteQueueSnapshot
		want  string
		// samples are the exact series lines that must be present.
		samples []string
	}{
		{
			name: "occupied queue", valid: true,
			queue: server.WriteQueueSnapshot{Frames: 3, Bytes: 1234, OldestAgeNanoseconds: 1500000000},
			want: "# HELP tfs_conn_write_queue_frames Output frames that still occupy a write queue slot.\n" +
				"# TYPE tfs_conn_write_queue_frames gauge\ntfs_conn_write_queue_frames 3\n" +
				"# HELP tfs_conn_write_queue_bytes Wire size in bytes of the output frames that still occupy a write queue slot.\n" +
				"# TYPE tfs_conn_write_queue_bytes gauge\ntfs_conn_write_queue_bytes 1234\n" +
				"# HELP tfs_conn_write_queue_oldest_age_seconds Age in seconds of the oldest output frame that still occupies a write queue slot.\n" +
				"# TYPE tfs_conn_write_queue_oldest_age_seconds gauge\ntfs_conn_write_queue_oldest_age_seconds 1.5\n",
			samples: []string{"tfs_conn_write_queue_frames 3\n", "tfs_conn_write_queue_bytes 1234\n", "tfs_conn_write_queue_oldest_age_seconds 1.5\n"},
		},
		{
			name: "empty queue publishes zeros", valid: true,
			want:    "# TYPE tfs_conn_write_queue_frames gauge\ntfs_conn_write_queue_frames 0\n",
			samples: []string{"tfs_conn_write_queue_frames 0\n", "tfs_conn_write_queue_bytes 0\n", "tfs_conn_write_queue_oldest_age_seconds 0\n"},
		},
		{name: "unavailable sample omits the group", queue: server.WriteQueueSnapshot{Frames: 9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := scrapeMetrics(metricsSnapshot{WriteQueue: tc.queue, WriteQueueValid: tc.valid})
			if !tc.valid {
				if strings.Contains(body, writeQueueSeries) {
					t.Fatalf("unavailable sample was published:\n%s", body)
				}
				return
			}
			if !strings.Contains(body, tc.want) {
				t.Fatalf("missing %q in:\n%s", tc.want, body)
			}
			for _, sample := range tc.samples {
				if !strings.Contains(body, "\n"+sample) {
					t.Fatalf("missing sample %q in:\n%s", sample, body)
				}
			}
			runtimeAt := strings.Index(body, "# HELP tfs_go_")
			groupAt := strings.Index(body, "# HELP "+writeQueueSeries+"frames ")
			histogramAt := strings.Index(body, "# HELP tfs_dispatch_task_duration_seconds ")
			if runtimeAt < 0 || groupAt < runtimeAt || histogramAt < groupAt {
				t.Fatalf("group order runtime=%d queue=%d histogram=%d", runtimeAt, groupAt, histogramAt)
			}
			for _, name := range []string{"frames", "bytes", "oldest_age_seconds"} {
				if got := strings.Count(body, "# TYPE "+writeQueueSeries+name+" gauge\n"); got != 1 {
					t.Fatalf("%s TYPE lines = %d", name, got)
				}
			}
		})
	}
}

func TestMetricsWriteQueueSnapshotFollowsPublication(t *testing.T) {
	for _, tc := range []struct {
		name      string
		publish   bool
		observe   bool
		wantValid bool
	}{
		{name: "before the manager exists"},
		{name: "observation off", publish: true},
		{name: "observation on", publish: true, observe: true, wantValid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			if tc.publish {
				s.metricsServices.Store(server.NewManager(server.Options{ObserveWriteQueue: tc.observe}))
			}
			got := s.metricsSnapshot()
			if got.WriteQueueValid != tc.wantValid || got.WriteQueue != (server.WriteQueueSnapshot{}) {
				t.Fatalf("snapshot = %+v valid=%v, want valid=%v with zeros", got.WriteQueue, got.WriteQueueValid, tc.wantValid)
			}
			s.metricsServices.Store(nil)
			if after := s.metricsSnapshot(); after.WriteQueueValid || len(after.ConnCloses) != 0 {
				t.Fatalf("snapshot after clearing = %+v", after)
			}
		})
	}
}

func TestBindServicesObservesWriteQueueWithMetricsListen(t *testing.T) {
	for _, tc := range []struct {
		name      string
		listen    string
		wantValid bool
	}{
		{name: "metrics listener off"},
		{name: "metrics listener on", listen: "127.0.0.1:9090", wantValid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.lua")
			settings := fmt.Sprintf("ip = \"127.0.0.1\"\nmetricsListen = %q\n", tc.listen)
			if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{
				Config: cfg, ConfigHolder: config.NewHolder(cfg),
				Game: world.NewGame(nil, nil), Scripts: &script.ScriptManager{},
				out: newConsole(io.Discard),
				opts: Options{listen: func(netip.AddrPort) (net.Listener, error) {
					return net.Listen("tcp4", "127.0.0.1:0")
				}},
			}
			if err := s.bindServices(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Services.Stop(); s.Services.Wait() })
			if s.metricsServices.Load() != s.Services {
				t.Fatal("connection manager was not published to metrics")
			}
			if got := s.metricsSnapshot(); got.WriteQueueValid != tc.wantValid || got.WriteQueue != (server.WriteQueueSnapshot{}) {
				t.Fatalf("snapshot = %+v valid=%v, want valid=%v with zeros", got.WriteQueue, got.WriteQueueValid, tc.wantValid)
			}
		})
	}
}

func TestServerCloseClearsPublishedServices(t *testing.T) {
	s := &Server{}
	s.metricsServices.Store(server.NewManager(server.Options{ObserveWriteQueue: true}))
	s.Close()
	if s.metricsServices.Load() != nil || s.metricsSnapshot().WriteQueueValid {
		t.Fatal("manager stayed published after Close")
	}
}

func TestMetricsWriteQueueScrapeAcrossPublication(t *testing.T) {
	s := &Server{}
	mgr := server.NewManager(server.Options{ObserveWriteQueue: true})
	var scrapers sync.WaitGroup
	for range 8 {
		scrapers.Go(func() {
			for range 50 {
				body := scrapeMetrics(s.metricsSnapshot())
				if n := strings.Count(body, writeQueueSeries); n != 0 && n != 9 {
					t.Errorf("partial write queue group: %d mentions", n)
					return
				}
			}
		})
	}
	for range 50 {
		s.metricsServices.Store(mgr)
		s.metricsServices.Store(nil)
	}
	scrapers.Wait()
}
