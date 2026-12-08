// SPDX-License-Identifier: GPL-3.0-or-later

package dispatch

import (
	"fmt"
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
