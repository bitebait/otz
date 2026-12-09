// SPDX-License-Identifier: GPL-3.0-or-later

package dispatch

import (
	"fmt"
	"math"
	"sync/atomic"
	"time"
)

// TickMetrics tracks slow ticks and recovered panics since New.
type TickMetrics struct {
	SlowTicksTotal  uint64
	SlowMax         time.Duration
	RecoveredPanics uint64
}

// TickMetrics reads the counters without posting to the queue.
func (q *Queue) TickMetrics() TickMetrics {
	var metrics TickMetrics
	if snapshot := q.slowTicks.Load(); snapshot != nil {
		metrics = *snapshot
	}
	metrics.RecoveredPanics = q.recoveredPanics.Load()
	return metrics
}

func (q *Queue) recordSlowTick(elapsed time.Duration) {
	// Only the queue owner publishes snapshots. Published snapshots are immutable.
	var snapshot TickMetrics
	if previous := q.slowTicks.Load(); previous != nil {
		snapshot = *previous
	}
	snapshot.SlowTicksTotal++
	snapshot.SlowMax = max(snapshot.SlowMax, elapsed)
	q.slowTicks.Store(&snapshot)
	q.log.Warn(fmt.Sprintf("[SLOW-TICK] %dms", elapsed.Milliseconds()))
}

// TaskDurationHistogram holds disjoint bucket counts, with overflow in the last bucket.
type TaskDurationHistogram struct {
	Buckets        [10]uint64
	SumNanoseconds uint64
}

// TaskDurationBounds returns the inclusive upper bounds of the finite buckets.
func TaskDurationBounds() [9]time.Duration {
	return [9]time.Duration{
		100 * time.Microsecond, 250 * time.Microsecond, 500 * time.Microsecond,
		time.Millisecond, 2 * time.Millisecond, 5 * time.Millisecond,
		10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond,
	}
}

type taskDurationBank struct {
	buckets [10]atomic.Uint64
	sum     atomic.Uint64
}

type taskDurationRecorder struct {
	banks      [2]taskDurationBank
	generation atomic.Uint64
	lastBucket uint8 // Bucket index plus one, owned by the queue goroutine.
}

func (r *taskDurationRecorder) record(elapsed time.Duration) {
	generation := r.generation.Load()
	if generation == math.MaxUint64 {
		return
	}
	r.writeNextBank(generation, elapsed)
	r.generation.Store(generation + 1)
}

func (r *taskDurationRecorder) writeNextBank(generation uint64, elapsed time.Duration) {
	bounds := TaskDurationBounds()
	bucket := uint8(len(bounds))
	for i, bound := range bounds {
		if elapsed <= bound {
			bucket = uint8(i)
			break
		}
	}
	active := &r.banks[generation&1]
	next := &r.banks[(generation&1)^1]
	// Only the last modified bucket can be stale in the inactive bank.
	if r.lastBucket != 0 && r.lastBucket-1 != bucket {
		last := r.lastBucket - 1
		next.buckets[last].Store(active.buckets[last].Load())
	}
	next.buckets[bucket].Store(active.buckets[bucket].Load() + 1)
	previous := active.sum.Load()
	sum := previous + uint64(max(elapsed, 0))
	if sum < previous {
		sum = math.MaxUint64
	}
	next.sum.Store(sum)
	r.lastBucket = bucket + 1
}

// TaskDurationHistogram reads a consistent snapshot without posting to the queue.
func (q *Queue) TaskDurationHistogram() TaskDurationHistogram {
	r := &q.taskDuration
	for {
		generation := r.generation.Load()
		bank := &r.banks[generation&1]
		var snapshot TaskDurationHistogram
		for i := range snapshot.Buckets {
			snapshot.Buckets[i] = bank.buckets[i].Load()
		}
		snapshot.SumNanoseconds = bank.sum.Load()
		// A changed generation means the writer may have reused the bank.
		if generation == r.generation.Load() {
			return snapshot
		}
	}
}
