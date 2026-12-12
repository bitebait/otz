// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"time"

	"github.com/bitebait/otz/internal/persist"
)

const (
	saveFull = iota
	saveShallow
	saveTypeCount
)

const (
	saveCommitted = iota
	saveRolledBack
	saveIndeterminate
	saveOutcomeCount
)

const (
	saveTotal = iota
	saveCutWait
	saveSnapshot
	savePublication
	saveTimingCount
)

const saveWriterPhaseCount = len(persist.WorldSaveTimings{})

type worldSaveTimings [saveTimingCount]time.Duration

// WorldSaveMetricsSnapshot holds cumulative save counts and phase timings.
type WorldSaveMetricsSnapshot struct {
	counts [saveTypeCount][saveOutcomeCount]WorldSaveMetricsCounts
}

// WorldSaveMetricsLabels identifies a save type and final outcome.
type WorldSaveMetricsLabels struct {
	Type, Outcome string
}

// WorldSaveMetricsCounts contains the counters for one save type and outcome.
type WorldSaveMetricsCounts struct {
	Saves  uint64
	phases [saveWriterPhaseCount + saveTimingCount]WorldSavePhaseMetrics
}

// WorldSavePhaseMetrics totals executions and elapsed nanoseconds for a phase.
type WorldSavePhaseMetrics struct {
	Runs, Nanoseconds uint64
}

// WorldSaveMetrics returns a consistent copy without entering the game queue.
func (g *Game) WorldSaveMetrics() WorldSaveMetricsSnapshot {
	if snapshot := g.saves.metrics.Load(); snapshot != nil {
		return *snapshot
	}
	return WorldSaveMetricsSnapshot{}
}

// All visits every save type and outcome, including those with zero saves.
func (s *WorldSaveMetricsSnapshot) All(yield func(WorldSaveMetricsLabels, WorldSaveMetricsCounts) bool) {
	types := [saveTypeCount]string{saveFull: "full", saveShallow: "shallow"}
	outcomes := [saveOutcomeCount]string{
		saveCommitted: "committed", saveRolledBack: "rolled_back", saveIndeterminate: "indeterminate",
	}
	for i, kind := range types {
		for j, outcome := range outcomes {
			if !yield(WorldSaveMetricsLabels{Type: kind, Outcome: outcome}, s.counts[i][j]) {
				return
			}
		}
	}
}

// Phases visits the writer and game queue phases, including skipped phases.
func (c *WorldSaveMetricsCounts) Phases(yield func(string, WorldSavePhaseMetrics) bool) {
	for phase := range saveWriterPhaseCount {
		if !yield(persist.WorldSavePhase(phase).String(), c.phases[phase]) {
			return
		}
	}
	names := [saveTimingCount]string{
		saveTotal: "total", saveCutWait: "cut_wait", saveSnapshot: "snapshot", savePublication: "publication",
	}
	for i, name := range names {
		if !yield(name, c.phases[saveWriterPhaseCount+i]) {
			return
		}
	}
}

func (g *Game) recordWorldSave(job *saveJob, timings worldSaveTimings) {
	kind := saveFull
	if job.request.shallow {
		kind = saveShallow
	}
	var outcome int
	switch job.result.Outcome {
	case persist.WorldSaveCommitted:
		outcome = saveCommitted
	case persist.WorldSaveRolledBack:
		outcome = saveRolledBack
	case persist.WorldSaveIndeterminate:
		outcome = saveIndeterminate
	default:
		return
	}
	snapshot := g.WorldSaveMetrics()
	counts := &snapshot.counts[kind][outcome]
	counts.Saves++
	for phase, measurement := range job.result.Timings {
		if measurement.Runs > 0 {
			counts.phases[phase].add(uint64(measurement.Runs), measurement.Duration)
		}
	}
	for phase, duration := range timings {
		counts.phases[saveWriterPhaseCount+phase].add(1, duration)
	}
	g.saves.metrics.Store(&snapshot)
}

func (m *WorldSavePhaseMetrics) add(runs uint64, duration time.Duration) {
	m.Runs += runs
	m.Nanoseconds += uint64(max(0, duration))
}
