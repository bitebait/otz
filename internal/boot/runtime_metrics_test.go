// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"math"
	"runtime/metrics"
	"strings"
	"testing"
)

func TestRuntimeMetricsExposition(t *testing.T) {
	var out strings.Builder
	appendRuntimeMetrics(&out)
	for _, sample := range []string{
		"tfs_go_gc_cycles_total ", "tfs_go_gc_heap_allocated_bytes_total ",
		"tfs_go_gc_heap_live_bytes ", "tfs_go_gc_heap_goal_bytes ",
		"tfs_go_gc_memory_limit_bytes ", "tfs_go_memory_managed_bytes ",
		"tfs_go_gc_pause_seconds_count ", `tfs_go_gc_pause_seconds_bucket{le="+Inf"} `,
		"# TYPE tfs_go_cpu_gc_seconds_total counter\n", "tfs_go_cpu_gc_seconds_total ",
		"# TYPE tfs_go_cpu_gc_mark_assist_seconds_total counter\n", "tfs_go_cpu_gc_mark_assist_seconds_total ",
		"# TYPE tfs_go_sched_latencies_seconds histogram\n",
		"tfs_go_sched_latencies_seconds_count ", `tfs_go_sched_latencies_seconds_bucket{le="+Inf"} `,
	} {
		if !strings.Contains(out.String(), "\n"+sample) {
			t.Errorf("missing sample %q", sample)
		}
	}
	if strings.Contains(out.String(), "\ntfs_go_sched_latencies_seconds_sum ") {
		t.Error("unexpected scheduler latency sum")
	}
}

func TestRuntimeMetricsCounterValues(t *testing.T) {
	var unavailable metrics.Value
	for _, tc := range []struct {
		name  string
		value float64
		want  string
	}{
		{name: "zero", value: 0, want: "# HELP example_total Example.\n# TYPE example_total counter\nexample_total 0\n"},
		{name: "fractional seconds", value: 0.125, want: "# HELP example_total Example.\n# TYPE example_total counter\nexample_total 0.125\n"},
		{name: "unavailable", value: runtimeFloat64(unavailable)},
		{name: "NaN", value: math.NaN()},
		{name: "infinite", value: math.Inf(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			appendRuntimeCounter(&out, "example_total", "Example.", tc.value)
			if got := out.String(); got != tc.want {
				t.Errorf("counter exposition = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGCPauseHistogramUsesCumulativeCountsAndInclusiveBounds(t *testing.T) {
	var out strings.Builder
	appendRuntimeHistogram(&out, "tfs_go_gc_pause_seconds", "Stop-the-world pauses for Go garbage collection (buckets and count only).", &metrics.Float64Histogram{
		Buckets: []float64{0, 1, 2, math.Inf(1)},
		Counts:  []uint64{2, 0, 3},
	})
	for _, want := range []string{
		"# HELP tfs_go_gc_pause_seconds Stop-the-world pauses for Go garbage collection (buckets and count only).",
		"# TYPE tfs_go_gc_pause_seconds histogram",
		`tfs_go_gc_pause_seconds_bucket{le="0.9999999999999999"} 2`,
		`tfs_go_gc_pause_seconds_bucket{le="1.9999999999999998"} 2`,
		`tfs_go_gc_pause_seconds_bucket{le="+Inf"} 5`,
		"tfs_go_gc_pause_seconds_count 5",
	} {
		if !strings.Contains(out.String(), want+"\n") {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
}
