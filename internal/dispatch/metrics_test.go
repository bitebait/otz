// SPDX-License-Identifier: GPL-3.0-or-later

package dispatch

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestTickMetricsThreshold(t *testing.T) {
	var now time.Time
	var log bytes.Buffer
	const threshold = 10*time.Millisecond + 500*time.Microsecond
	q := New(Options{
		SlowTickThreshold: threshold,
		AfterTask:         func() { now = now.Add(time.Millisecond) },
		Logger:            slog.New(slog.NewTextHandler(&log, nil)),
	})
	q.tickNow = func() time.Time { return now }
	for _, tc := range []struct {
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
	}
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
}

func BenchmarkTickMetricsDisabled(b *testing.B) {
	q := New(Options{AfterTask: func() {}})
	t := task{fn: func() {}}
	b.ReportAllocs()
	for b.Loop() {
		q.exec(t)
	}
}
