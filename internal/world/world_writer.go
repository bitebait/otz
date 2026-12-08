// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/persist"
)

type orderedWorldWrites struct {
	writer  *persist.SessionWriter
	pending atomic.Pointer[orderedWorldWrite]
	drained chan struct{}
	worldID int32
}

type orderedWorldWrite struct {
	executor worldWriteExecutor
	apply    func(persist.SessionWriteCompletion)
}

type worldWriteExecutor struct {
	saves   persist.WorldSaveWriter
	rent    persist.HouseRentStore
	session persist.SessionWriteExecutor
	// failed receives each rolled back transfer attempt, which the final result no longer shows.
	failed func(persist.WorldSaveResult)
}

func (w worldWriteExecutor) execute(ctx context.Context, write persist.SessionWrite) persist.WorldSaveResult {
	switch payload := write.Payload.(type) {
	case persist.WorldSaveBatch:
		return w.saves.SaveWorld(ctx, payload)
	case persist.HouseRentBatch:
		return w.rent.CommitHouseRent(ctx, payload)
	case persist.TransferBatch:
		payload.ID, payload.WorldID = write.ID.Sequence, write.ID.WorldID
		result := w.saves.Transfer(ctx, payload)
		for result.Outcome == persist.WorldSaveRolledBack {
			if w.failed != nil {
				w.failed(result)
			}
			attempts := max(result.Attempts, 1)
			if attempts >= logoutCommits {
				break
			}
			result = w.saves.Transfer(ctx, payload)
			result.Attempts = attempts + max(result.Attempts, 1)
		}
		return result
	}
	if w.session != nil {
		return w.session.ExecuteSessionWrite(ctx, write)
	}
	return persist.WorldSaveResult{ID: write.ID.Sequence, Outcome: persist.WorldSaveRolledBack,
		Stage: persist.WorldSaveValidate, Err: errors.New("unsupported world write")}
}

// ExecuteSessionWrite uses the stores captured when World submitted this write.
func (w *orderedWorldWrites) ExecuteSessionWrite(ctx context.Context, write persist.SessionWrite) persist.WorldSaveResult {
	return w.pending.Load().executor.execute(ctx, write)
}

// StartWorldWriter starts the ordered writer once boot has installed the stores.
func (g *Game) StartWorldWriter() {
	g.assertOnQueue("StartWorldWriter")
	if g.saves.ordered != nil || g.queue == nil || g.saves.writer == nil {
		return
	}
	worldID := g.cfgNum(config.WorldId)
	w := &orderedWorldWrites{drained: make(chan struct{}), worldID: worldID}
	w.writer = persist.NewSessionWriter(worldID, 1, w)
	g.saves.ordered = w
	g.saves.session.log.start()
	go func() {
		defer close(w.drained)
		for result := range w.writer.Results() {
			w.pending.Swap(nil).apply(result)
		}
	}()
}

// CloseWorldWriter waits for the worker and its results after the game queue exits.
func (g *Game) CloseWorldWriter() {
	if w := g.saves.ordered; w != nil {
		w.writer.Close()
		<-w.drained
		if dropped := g.saves.session.log.close(); dropped != 0 {
			g.log.Warn("Session log messages were dropped", "count", dropped)
		}
	}
}

func (w *orderedWorldWrites) submit(id persist.SessionWriteID, payload persist.SessionPayload, request *orderedWorldWrite) error {
	// Keep the slot reserved until the result is handed off to World.
	if !w.pending.CompareAndSwap(nil, request) {
		return persist.ErrSessionWriterFull
	}
	id.WorldID = w.worldID
	write := persist.SessionWrite{ID: id, Payload: payload}
	if err := w.writer.TrySubmit(write); err != nil {
		w.pending.Store(nil)
		return err
	}
	return nil
}

func (g *Game) submitWorldWrite(job *saveJob, id uint64, payload persist.SessionPayload, apply func()) {
	g.submitSessionWrite(job, persist.SessionWriteID{Sequence: id}, payload, apply)
}

func (g *Game) submitSessionWrite(job *saveJob, id persist.SessionWriteID, payload persist.SessionPayload, apply func()) {
	queue := g.queue
	executor := worldWriteExecutor{saves: g.saves.writer, rent: g.saves.rentStore, session: g.saves.sessionExecutor,
		failed: g.sessionFailureLogger()}
	complete := func(result persist.SessionWriteCompletion) {
		job.result, job.ready = result.Result, result.ReadyAt
		close(job.done)
		if queue != nil {
			queue.PostCompletion(apply)
		}
	}
	if w := g.saves.ordered; w != nil {
		if err := w.submit(id, payload, &orderedWorldWrite{executor: executor, apply: complete}); err != nil {
			outcome := persist.WorldSaveRolledBack
			if errors.Is(err, persist.ErrSessionWriteIndeterminate) {
				outcome = persist.WorldSaveIndeterminate
			}
			result := persist.WorldSaveResult{ID: id.Sequence, Outcome: outcome, Stage: persist.WorldSaveValidate, Err: err}
			if batch, ok := payload.(persist.WorldSaveBatch); ok {
				result.Workload = batch.Workload()
			}
			complete(persist.SessionWriteCompletion{Result: result, ReadyAt: time.Now()})
		}
		return
	}

	write := persist.SessionWrite{ID: id, Payload: payload}
	submitted := time.Now()
	go func() {
		queued := time.Since(submitted)
		result := executor.execute(context.Background(), write)
		result.Timings[persist.SavePhaseQueue] = persist.WorldSaveMeasurement{Duration: queued, Runs: 1}
		complete(persist.SessionWriteCompletion{Result: result, ReadyAt: time.Now()})
	}()
}
