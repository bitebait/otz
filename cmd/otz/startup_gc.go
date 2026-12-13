// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"runtime/debug"
	"runtime/metrics"
	"sync"
)

const (
	// startupGCHeadroom is the heap headroom the collector may use above the live heap.
	startupGCHeadroom uint64 = 768 << 20
	// startupGCFloor is the lowest GOGC the startup tuning ever sets.
	startupGCFloor = 60
)

// startupGC lowers GOGC once, after startup, for a large live heap. Its inputs
// are fields so that tests replace them without touching package state.
type startupGC struct {
	once      sync.Once
	lookupEnv func(string) (string, bool)
	// live reads the live heap in bytes; zero means unknown.
	live func() uint64
	// set applies a GC percent.
	set func(percent int)
}

// newStartupGC returns the tuning wired to the process environment and runtime.
func newStartupGC() *startupGC {
	return &startupGC{
		lookupEnv: os.LookupEnv,
		live:      readLiveHeap,
		set:       func(percent int) { debug.SetGCPercent(percent) },
	}
}

// startupGCPercent returns the GC percent for a live heap of the given size. A
// live heap up to the headroom keeps the Go default of 100. A larger one gets
// 100*headroom/live, rounded and kept between startupGCFloor and 100.
func startupGCPercent(live uint64) int {
	if live <= startupGCHeadroom {
		return 100
	}
	p := (100*startupGCHeadroom + live/2) / live
	return int(max(uint64(startupGCFloor), min(100, p)))
}

// tune lowers GOGC at most once. It does nothing when the operator set GOGC or
// GOMEMLIMIT, even to an empty value or "off".
func (g *startupGC) tune() {
	g.once.Do(func() {
		if _, ok := g.lookupEnv("GOGC"); ok {
			return
		}
		if _, ok := g.lookupEnv("GOMEMLIMIT"); ok {
			return
		}
		live := g.live()
		if live == 0 {
			return
		}
		if p := startupGCPercent(live); p < 100 {
			g.set(p)
		}
	})
}

func readLiveHeap() uint64 {
	sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return sample[0].Value.Uint64()
}
