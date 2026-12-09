// SPDX-License-Identifier: GPL-3.0-or-later

package dispatch

import (
	"bytes"
	"io"
	"log/slog"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTickMetricsThreshold(t *testing.T) {
	var now time.Time
	var log bytes.Buffer
	reads := 0
	const threshold = 10*time.Millisecond + 500*time.Microsecond
	q := New(Options{
		SlowTickThreshold:   threshold,
		ObserveTaskDuration: true,
		AfterTask:           func() { now = now.Add(time.Millisecond) },
		Logger:              slog.New(slog.NewTextHandler(&log, nil)),
	})
	q.tickNow = func() time.Time { reads++; return now }
	for i, tc := range []struct {
		elapsed time.Duration
		want    TickMetrics
	}{
		{threshold - 1, TickMetrics{}},
		{threshold, TickMetrics{SlowTicksTotal: 1, SlowMax: threshold}},
		{threshold + 2*time.Millisecond, TickMetrics{SlowTicksTotal: 2, SlowMax: threshold + 2*time.Millisecond}},
		{threshold + 1, TickMetrics{SlowTicksTotal: 3, SlowMax: threshold + 2*time.Millisecond}},
	} {
		q.exec(task{fn: func() { now = now.Add(tc.elapsed - time.Millisecond) }})
		if got := q.TickMetrics(); got != tc.want {
			t.Errorf("elapsed %s: TickMetrics() = %+v, want %+v", tc.elapsed, got, tc.want)
		}
		if want := 2 * (i + 1); reads != want {
			t.Errorf("clock reads = %d, want %d", reads, want)
		}
	}
	assertTaskDuration(t, q, TaskDurationHistogram{Buckets: [10]uint64{7: 4}, SumNanoseconds: uint64(44 * time.Millisecond)})
	var messages []string
	for _, line := range strings.Split(strings.TrimSpace(log.String()), "\n") {
		_, message, _ := strings.Cut(line, `msg="`)
		messages = append(messages, strings.TrimSuffix(message, `"`))
	}
	if got := strings.Join(messages, "\n"); got != "[SLOW-TICK] 10ms\n[SLOW-TICK] 12ms\n[SLOW-TICK] 10ms" {
		t.Errorf("slow tick messages = %q", got)
	}
}

func TestTickMetricsDisabled(t *testing.T) {
	after := 0
	q := New(Options{AfterTask: func() { after++ }})
	q.tickNow = func() time.Time {
		t.Error("disabled instrumentation read the clock")
		return time.Time{}
	}
	q.exec(task{fn: func() {}})
	if got := q.TickMetrics(); got != (TickMetrics{}) || after != 1 {
		t.Fatalf("TickMetrics() = %+v, AfterTask calls = %d", got, after)
	}
	assertTaskDuration(t, q, TaskDurationHistogram{})
}

func TestTickMetricsShutdown(t *testing.T) {
	var now time.Time
	q := New(Options{
		SlowTickThreshold: time.Millisecond,
		AfterTask:         func() { now = now.Add(time.Millisecond) },
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	q.tickNow = func() time.Time { return now }
	q.PostExpiring(-time.Hour, func() { t.Error("expired task was executed") })
	q.Post(func() { q.Shutdown() })
	q.Post(func() { now = now.Add(3 * time.Millisecond) })
	q.Run()
	if got, want := q.TickMetrics(), (TickMetrics{SlowTicksTotal: 2, SlowMax: 5 * time.Millisecond}); got != want {
		t.Fatalf("TickMetrics() = %+v, want %+v", got, want)
	}
	assertTaskDuration(t, q, TaskDurationHistogram{})
}

func assertTaskDuration(t *testing.T, q *Queue, want TaskDurationHistogram) {
	t.Helper()
	if got := q.TaskDurationHistogram(); got != want {
		t.Fatalf("TaskDurationHistogram() = %+v, want %+v", got, want)
	}
}

func TestTaskDurationHistogramBounds(t *testing.T) {
	bounds := [9]time.Duration{100000, 250000, 500000, 1000000, 2000000, 5000000, 10000000, 25000000, 50000000}
	if got := TaskDurationBounds(); got != bounds {
		t.Fatalf("TaskDurationBounds() = %v, want %v", got, bounds)
	}
	q := New(Options{ObserveTaskDuration: true})
	var now time.Time
	q.tickNow = func() time.Time { return now }
	var want TaskDurationHistogram
	assertTaskDuration(t, q, want)
	observe := func(duration time.Duration, bucket int) {
		t.Helper()
		q.exec(task{fn: func() { now = now.Add(duration) }})
		want.Buckets[bucket]++
		want.SumNanoseconds += uint64(max(duration, 0))
		assertTaskDuration(t, q, want)
	}
	observe(0, 0)
	observe(-time.Nanosecond, 0)
	for i, bound := range bounds {
		observe(bound-time.Nanosecond, i)
		observe(bound, i)
		observe(bound+time.Nanosecond, i+1)
	}
	observe(time.Second, len(bounds))
}

func TestTaskDurationHistogramRecoveredPanics(t *testing.T) {
	var now time.Time
	q := New(Options{
		ObserveTaskDuration: true,
		AfterTask: func() {
			now = now.Add(80 * time.Microsecond)
			panic("callback failure")
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	q.tickNow = func() time.Time { return now }
	q.exec(task{fn: func() {
		now = now.Add(40 * time.Microsecond)
		panic("task failure")
	}})
	assertTaskDuration(t, q, TaskDurationHistogram{Buckets: [10]uint64{1: 1}, SumNanoseconds: 120000})
	if got := q.TickMetrics(); got != (TickMetrics{RecoveredPanics: 2}) {
		t.Fatalf("TickMetrics() = %+v, want two recovered panics", got)
	}
}

func TestTaskDurationHistogramQueueLifecycle(t *testing.T) {
	var now time.Time
	reads := 0
	q := New(Options{
		ObserveTaskDuration: true,
		AfterTask:           func() { now = now.Add(10 * time.Microsecond) },
	})
	q.tickNow = func() time.Time { reads++; return now }
	q.Initialize(func() { now = now.Add(time.Second) })
	q.PostExpiring(-time.Hour, func() { t.Error("expired task was executed outside the flush") })
	q.addEventAt(time.Time{}, func() {
		now = now.Add(300 * time.Microsecond)
		q.PostExpiring(-time.Hour, func() { now = now.Add(70 * time.Microsecond) })
		q.Shutdown()
		if got, want := q.TaskDurationHistogram(), (TaskDurationHistogram{Buckets: [10]uint64{0: 1}, SumNanoseconds: 80000}); got != want {
			t.Errorf("snapshot after inline flush = %+v, want %+v", got, want)
		}
	})
	q.Run()
	if q.Post(func() { t.Error("refused task was executed") }) {
		t.Error("Post after Shutdown was accepted")
	}
	assertTaskDuration(t, q, TaskDurationHistogram{Buckets: [10]uint64{0: 1, 2: 1}, SumNanoseconds: 470000})
	if reads != 4 {
		t.Errorf("clock reads = %d, want 4", reads)
	}
}

func TestTaskDurationHistogramSaturatesSum(t *testing.T) {
	q := New(Options{})
	for range 3 {
		q.taskDuration.record(time.Duration(math.MaxInt64))
	}
	q.taskDuration.record(time.Nanosecond)
	assertTaskDuration(t, q, TaskDurationHistogram{Buckets: [10]uint64{0: 1, 9: 3}, SumNanoseconds: math.MaxUint64})
}

func TestTaskDurationHistogramStopsAtTerminalGeneration(t *testing.T) {
	q := New(Options{})
	r := &q.taskDuration
	r.generation.Store(math.MaxUint64 - 1)
	r.banks[0].buckets[0].Store(math.MaxUint64 - 1)
	r.lastBucket = 1
	r.record(time.Second)
	want := TaskDurationHistogram{Buckets: [10]uint64{0: math.MaxUint64 - 1, 9: 1}, SumNanoseconds: uint64(time.Second)}
	assertTaskDuration(t, q, want)
	r.record(time.Microsecond)
	assertTaskDuration(t, q, want)
	if got := r.generation.Load(); got != math.MaxUint64 {
		t.Errorf("generation = %d, want %d", got, uint64(math.MaxUint64))
	}
}

func TestTaskDurationHistogramReadsDuringPublication(t *testing.T) {
	q := New(Options{})
	r := &q.taskDuration
	r.record(time.Microsecond)
	old := q.TaskDurationHistogram()
	generation := r.generation.Load()
	r.writeNextBank(generation, time.Millisecond)
	assertTaskDuration(t, q, old)
	r.generation.Store(generation + 1)
	assertTaskDuration(t, q, TaskDurationHistogram{Buckets: [10]uint64{0: 1, 3: 1}, SumNanoseconds: 1001000})
}

func TestTaskDurationHistogramConcurrentSnapshots(t *testing.T) {
	const (
		short   = 100 * time.Microsecond
		long    = 4 * time.Millisecond
		samples = 2000
	)
	q := New(Options{})
	var ready, readers sync.WaitGroup
	done := make(chan struct{})
	ready.Add(3)
	q.taskDuration.record(short)
	for range 3 {
		readers.Go(func() {
			previous := q.TaskDurationHistogram()
			ready.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				got := q.TaskDurationHistogram()
				var want TaskDurationHistogram
				want.Buckets[0], want.Buckets[5] = got.Buckets[0], got.Buckets[5]
				want.SumNanoseconds = want.Buckets[0]*uint64(short) + want.Buckets[5]*uint64(long)
				if got != want || got.Buckets[0] < previous.Buckets[0] || got.Buckets[5] < previous.Buckets[5] {
					t.Errorf("inconsistent snapshot: got %+v, want %+v, previous %+v", got, want, previous)
					return
				}
				previous = got
			}
		})
	}
	ready.Wait()
	q.taskDuration.record(long)
	for range samples/2 - 1 {
		q.taskDuration.record(short)
		q.taskDuration.record(long)
	}
	close(done)
	readers.Wait()
	assertTaskDuration(t, q, TaskDurationHistogram{
		Buckets:        [10]uint64{0: samples / 2, 5: samples / 2},
		SumNanoseconds: samples / 2 * uint64(short+long),
	})
}

func TestTaskDurationHistogramDoesNotAllocate(t *testing.T) {
	q := New(Options{ObserveTaskDuration: true, AfterTask: func() {}})
	task := task{fn: func() {}}
	if got := testing.AllocsPerRun(100, func() { q.exec(task) }); got != 0 {
		t.Errorf("exec allocations = %v, want 0", got)
	}
	if got := testing.AllocsPerRun(100, func() { q.TaskDurationHistogram() }); got != 0 {
		t.Errorf("snapshot allocations = %v, want 0", got)
	}
}

func BenchmarkTickMetricsDisabled(b *testing.B) { benchmarkTickMetrics(b, false) }

func BenchmarkTickMetricsEnabled(b *testing.B) { benchmarkTickMetrics(b, true) }

func benchmarkTickMetrics(b *testing.B, observe bool) {
	q := New(Options{ObserveTaskDuration: observe, AfterTask: func() {}})
	t := task{fn: func() {}}
	b.ReportAllocs()
	for b.Loop() {
		q.exec(t)
	}
}

func BenchmarkTaskDurationHistogramSnapshot(b *testing.B) {
	q := New(Options{ObserveTaskDuration: true})
	q.exec(task{fn: func() {}})
	b.ReportAllocs()
	for b.Loop() {
		q.TaskDurationHistogram()
	}
}
