// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"time"

	"github.com/bitebait/otz/internal/db"
)

// WorldSavePhase names a non-overlapping interval in a persistence result.
type WorldSavePhase uint8

const (
	SavePhaseQueue WorldSavePhase = iota
	SavePhaseLease
	SavePhaseValidate
	SavePhaseAcquire
	SavePhaseBegin
	SavePhaseDurability
	SavePhaseEngines
	SavePhaseLegacyMarker
	SavePhaseMarker
	SavePhasePlayers
	SavePhaseHouses
	SavePhaseItems
	SavePhaseGlobals
	SavePhasePresence
	SavePhaseRecord
	SavePhaseMarkerUpdate
	SavePhaseCommit
	SavePhaseRollback
	SavePhaseBackoff
	SavePhaseReconcile
	savePhaseCount
)

var savePhaseNames = [savePhaseCount]string{
	SavePhaseQueue: "queue", SavePhaseLease: "lease", SavePhaseValidate: "validate",
	SavePhaseAcquire: "acquire", SavePhaseBegin: "begin", SavePhaseDurability: "durability",
	SavePhaseEngines: "engines", SavePhaseLegacyMarker: "legacy_marker", SavePhaseMarker: "marker",
	SavePhasePlayers: "players", SavePhaseHouses: "houses", SavePhaseItems: "house_items",
	SavePhaseGlobals: "globals", SavePhasePresence: "presence", SavePhaseRecord: "record",
	SavePhaseMarkerUpdate: "marker_update", SavePhaseCommit: "commit", SavePhaseRollback: "rollback",
	SavePhaseBackoff: "backoff", SavePhaseReconcile: "reconcile",
}

// String returns the phase name used in persistence diagnostics.
func (p WorldSavePhase) String() string {
	if p >= savePhaseCount {
		return "unknown"
	}
	return savePhaseNames[p]
}

// WorldSaveMeasurement sums a phase over all attempts. Zero runs marks a skipped phase.
type WorldSaveMeasurement struct {
	Duration time.Duration
	Runs     int
}

// WorldSaveTimings contains the writer-side measurements for a persistence operation.
type WorldSaveTimings [savePhaseCount]WorldSaveMeasurement

func (t *WorldSaveTimings) add(phase WorldSavePhase, elapsed time.Duration) {
	t[phase].Duration += elapsed
	t[phase].Runs++
}

func (t *WorldSaveTimings) start(phase WorldSavePhase) func() {
	started := time.Now()
	return func() { t.add(phase, time.Since(started)) }
}

// WorldSaveWorkload describes the captured batch without exposing its contents.
type WorldSaveWorkload struct {
	Players          int
	Houses           int
	HouseItemUpdates int
	HouseBlobs       int
	BlobBytes        int64
}

func (w *WorldSaveWorkload) addHouseBlobs(blobs []HouseBlob) {
	w.HouseBlobs += len(blobs)
	for _, blob := range blobs {
		w.BlobBytes += int64(len(blob.Data))
	}
}

func (w *worldSaveWriter) beginMeasured(ctx context.Context, timing *WorldSaveTimings) (db.Tx, error) {
	if source, ok := w.db.(interface {
		BeginMeasuredContext(context.Context) (db.Tx, db.BeginTiming, error)
	}); ok {
		tx, phases, err := source.BeginMeasuredContext(ctx)
		timing.add(SavePhaseAcquire, phases.Acquire)
		if phases.SetupRan {
			timing.add(SavePhaseBegin, phases.Begin)
		}
		return tx, err
	}
	defer timing.start(SavePhaseBegin)()
	return w.db.BeginContext(ctx)
}

// commitMeasured reports whether the transaction already ran cleanup.
func commitMeasured(tx db.Tx, timing *WorldSaveTimings) (bool, error) {
	if measured, ok := tx.(interface {
		CommitMeasured() (db.CommitTiming, error)
	}); ok {
		phases, err := measured.CommitMeasured()
		timing.add(SavePhaseCommit, phases.Commit)
		if phases.RollbackRan {
			timing.add(SavePhaseRollback, phases.Rollback)
		}
		return phases.RollbackRan, err
	}
	defer timing.start(SavePhaseCommit)()
	return false, tx.Commit()
}
