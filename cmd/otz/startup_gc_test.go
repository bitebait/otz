// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"runtime/metrics"
	"strings"
	"testing"
)

const mib = 1 << 20

func TestStartupGCPercent(t *testing.T) {
	for _, tc := range []struct {
		name string
		live uint64
		want int
	}{
		{"zero", 0, 100},
		{"at headroom", 768 * mib, 100},
		{"just above headroom", 769 * mib, 100},
		{"1024 MiB", 1024 * mib, 75},
		{"1280 MiB", 1280 * mib, 60},
		{"1536 MiB", 1536 * mib, 60},
		{"4 GiB", 4096 * mib, 60},
		{"max uint64", math.MaxUint64, 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := startupGCPercent(tc.live); got != tc.want {
				t.Fatalf("startupGCPercent(%d) = %d, want %d", tc.live, got, tc.want)
			}
		})
	}
}

// The percent never rises above 100, never drops below the floor and never grows with the heap.
func TestStartupGCPercentIsMonotonicAndBounded(t *testing.T) {
	prev := 100
	for live := uint64(0); live <= 8192*mib; live += 7 * mib {
		got := startupGCPercent(live)
		if got < startupGCFloor || got > 100 || got > prev {
			t.Fatalf("startupGCPercent(%d) = %d after %d", live, got, prev)
		}
		prev = got
	}
}

// stubGC returns a tuning with a fake environment and heap that records every GC percent set.
func stubGC(env map[string]string, live uint64, calls *[]int) *startupGC {
	return &startupGC{
		lookupEnv: func(key string) (string, bool) { v, ok := env[key]; return v, ok },
		live:      func() uint64 { return live },
		set:       func(p int) { *calls = append(*calls, p) },
	}
}

func TestTuneStartupGCPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		live uint64
		want []int
	}{
		{name: "both unset large heap", live: 1280 * mib, want: []int{60}},
		{name: "both unset 769 MiB keeps 100", live: 769 * mib},
		{name: "both unset small heap", live: 512 * mib},
		{name: "both unset unknown heap", live: 0},
		{name: "GOGC numeric", env: map[string]string{"GOGC": "100"}, live: 1280 * mib},
		{name: "GOGC empty", env: map[string]string{"GOGC": ""}, live: 1280 * mib},
		{name: "GOGC off", env: map[string]string{"GOGC": "off"}, live: 1280 * mib},
		{name: "GOMEMLIMIT numeric", env: map[string]string{"GOMEMLIMIT": "768MiB"}, live: 1280 * mib},
		{name: "GOMEMLIMIT empty", env: map[string]string{"GOMEMLIMIT": ""}, live: 1280 * mib},
		{name: "GOMEMLIMIT off", env: map[string]string{"GOMEMLIMIT": "off"}, live: 1280 * mib},
		{name: "both set", env: map[string]string{"GOGC": "80", "GOMEMLIMIT": "1GiB"}, live: 1280 * mib},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []int
			stubGC(tc.env, tc.live, &calls).tune()
			if fmt.Sprint(calls) != fmt.Sprint(tc.want) {
				t.Fatalf("calls = %v, want %v", calls, tc.want)
			}
		})
	}
}

func TestTuneStartupGCRunsOnce(t *testing.T) {
	var calls []int
	g := stubGC(nil, 1536*mib, &calls)
	g.tune()
	g.tune()
	if fmt.Sprint(calls) != "[60]" {
		t.Fatalf("calls = %v, want one call with 60", calls)
	}
}

// A fresh process wiring reads the real environment.
func TestNewStartupGCReadsTheProcessEnvironment(t *testing.T) {
	t.Setenv("OTZ_TEST_STARTUP_GC_PROBE", "x")
	g := newStartupGC()
	if v, ok := g.lookupEnv("OTZ_TEST_STARTUP_GC_PROBE"); !ok || v != "x" {
		t.Fatalf("lookupEnv = %q, %v", v, ok)
	}
	if g.live == nil || g.set == nil {
		t.Fatal("newStartupGC leaves live or set unset")
	}
}

// The live heap is only known after a collection, which startup always runs first.
func TestReadLiveHeapReportsBytesAfterCollection(t *testing.T) {
	keep := make([]byte, 8*mib)
	runtime.GC()
	got := readLiveHeap()
	runtime.KeepAlive(keep)
	if got < uint64(len(keep)) {
		t.Fatalf("readLiveHeap() = %d after a collection with %d bytes live", got, len(keep))
	}
}

// The real GC change runs in a child process so that it cannot leak into other tests.
func TestTuneStartupGCChangesGCPercentInChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"unset", nil, "before=100 after=60"},
		{"GOGC set", []string{"GOGC=100"}, "before=100 after=100"},
		{"GOGC off", []string{"GOGC=off"}, "before=-1 after=-1"},
		{"GOMEMLIMIT set", []string{"GOMEMLIMIT=2GiB"}, "before=100 after=100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestStartupGCChild$", "-test.v")
			cmd.Env = append(childBaseEnv(), "OTZ_TEST_STARTUP_GC_CHILD=1")
			cmd.Env = append(cmd.Env, tc.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("child failed: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "GCPERCENT "+tc.want+"\n") {
				t.Fatalf("child output lacks %q:\n%s", tc.want, out)
			}
		})
	}
}

func TestStartupGCChild(t *testing.T) {
	if os.Getenv("OTZ_TEST_STARTUP_GC_CHILD") == "" {
		return
	}
	g := newStartupGC()
	g.live = func() uint64 { return 1280 * mib }
	before := gcPercentMetric(t)
	g.tune()
	fmt.Printf("GCPERCENT before=%d after=%d\n", before, gcPercentMetric(t))
}

func gcPercentMetric(t *testing.T) int64 {
	t.Helper()
	sample := []metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		t.Fatalf("/gc/gogc:percent has kind %v", sample[0].Value.Kind())
	}
	v := sample[0].Value.Uint64()
	if v == math.MaxUint64 { // GOGC=off
		return -1
	}
	return int64(v)
}

func childBaseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOGC=") || strings.HasPrefix(kv, "GOMEMLIMIT=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}
