// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"math"
	"runtime/metrics"
	"strings"
)

func appendRuntimeMetrics(out *strings.Builder) {
	fields := [...]struct {
		source, name, help, kind string
	}{
		{"/gc/cycles/total:gc-cycles", "tfs_go_gc_cycles_total", "Completed Go garbage collection cycles.", "counter"},
		{"/gc/heap/allocs:bytes", "tfs_go_gc_heap_allocated_bytes_total", "Total bytes allocated to Go heap objects.", "counter"},
		{"/gc/heap/live:bytes", "tfs_go_gc_heap_live_bytes", "Live Go heap bytes measured by the previous garbage collection.", "gauge"},
		{"/gc/heap/goal:bytes", "tfs_go_gc_heap_goal_bytes", "Go heap target for the next garbage collection.", "gauge"},
		{"/gc/gomemlimit:bytes", "tfs_go_gc_memory_limit_bytes", "Go runtime soft memory limit.", "gauge"},
	}
	samples := [len(fields) + 3]metrics.Sample{}
	for i, field := range fields {
		samples[i].Name = field.source
	}
	const total, released, pauses = len(fields), len(fields) + 1, len(fields) + 2
	samples[total].Name = "/memory/classes/total:bytes"
	samples[released].Name = "/memory/classes/heap/released:bytes"
	samples[pauses].Name = "/sched/pauses/total/gc:seconds"
	metrics.Read(samples[:])
	for i, field := range fields {
		if value := samples[i].Value; value.Kind() == metrics.KindUint64 {
			appendRuntimeScalar(out, field.name, field.help, field.kind, value.Uint64())
		}
	}
	if whole, free := samples[total].Value, samples[released].Value; whole.Kind() == metrics.KindUint64 &&
		free.Kind() == metrics.KindUint64 && whole.Uint64() >= free.Uint64() {
		appendRuntimeScalar(out, "tfs_go_memory_managed_bytes", "Go runtime memory excluding heap returned to the operating system.", "gauge", whole.Uint64()-free.Uint64())
	}
	if value := samples[pauses].Value; value.Kind() == metrics.KindFloat64Histogram {
		appendGCPauses(out, value.Float64Histogram())
	}
}

func appendRuntimeScalar(out *strings.Builder, name, help, kind string, value uint64) {
	fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s %s\n%s %d\n", name, help, name, kind, name, value)
}

func appendGCPauses(out *strings.Builder, histogram *metrics.Float64Histogram) {
	const name = "tfs_go_gc_pause_seconds"
	fmt.Fprintf(out, "# HELP %s Stop-the-world pauses for Go garbage collection (buckets and count only).\n# TYPE %s histogram\n", name, name)
	var total uint64
	for i, count := range histogram.Counts {
		total += count
		upper := histogram.Buckets[i+1]
		if !math.IsInf(upper, 1) {
			// Go buckets exclude the upper bound, while Prometheus includes it.
			upper = math.Nextafter(upper, math.Inf(-1))
		}
		fmt.Fprintf(out, "%s_bucket{le=\"%g\"} %d\n", name, upper, total)
	}
	fmt.Fprintf(out, "%s_count %d\n", name, total)
}
