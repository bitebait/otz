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
	cpuFields := [...]struct {
		source, name, help string
	}{
		{"/cpu/classes/gc/total:cpu-seconds", "tfs_go_cpu_gc_seconds_total", "Estimated total CPU seconds spent on Go garbage collection."},
		{"/cpu/classes/gc/mark/assist:cpu-seconds", "tfs_go_cpu_gc_mark_assist_seconds_total", "Estimated CPU seconds goroutines spent assisting Go GC marking."},
	}
	const total, released, pauses = len(fields), len(fields) + 1, len(fields) + 2
	const cpuStart = pauses + 1
	const latencies = cpuStart + len(cpuFields)
	samples := [latencies + 1]metrics.Sample{}
	for i, field := range fields {
		samples[i].Name = field.source
	}
	for i, field := range cpuFields {
		samples[cpuStart+i].Name = field.source
	}
	samples[total].Name = "/memory/classes/total:bytes"
	samples[released].Name = "/memory/classes/heap/released:bytes"
	samples[pauses].Name = "/sched/pauses/total/gc:seconds"
	samples[latencies].Name = "/sched/latencies:seconds"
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
		appendRuntimeHistogram(out, "tfs_go_gc_pause_seconds", "Stop-the-world pauses for Go garbage collection (buckets and count only).", value.Float64Histogram())
	}
	for i, field := range cpuFields {
		appendRuntimeCounter(out, field.name, field.help, runtimeFloat64(samples[cpuStart+i].Value))
	}
	if value := samples[latencies].Value; value.Kind() == metrics.KindFloat64Histogram {
		appendRuntimeHistogram(out, "tfs_go_sched_latencies_seconds", "Time runnable goroutines waited to run (buckets and count only).", value.Float64Histogram())
	}
}

func appendRuntimeScalar(out *strings.Builder, name, help, kind string, value uint64) {
	fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s %s\n%s %d\n", name, help, name, kind, name, value)
}

func runtimeFloat64(value metrics.Value) float64 {
	if value.Kind() != metrics.KindFloat64 {
		return math.NaN()
	}
	return value.Float64()
}

func appendRuntimeCounter(out *strings.Builder, name, help string, value float64) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s counter\n%s %g\n", name, help, name, name, value)
}

func appendRuntimeHistogram(out *strings.Builder, name, help string, histogram *metrics.Float64Histogram) {
	fmt.Fprintf(out, "# HELP %s %s\n# TYPE %s histogram\n", name, help, name)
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
