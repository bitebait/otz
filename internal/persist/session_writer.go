// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/bitebait/otz/internal/db"
)

var (
	// ErrSessionWriterFull means the caller can retry once a completion has been received.
	ErrSessionWriterFull = errors.New("session writer is full")
	// ErrSessionWriterClosed means the writer is draining or has stopped.
	ErrSessionWriterClosed = errors.New("session writer is closed")
	// ErrSessionWriteOrder means the request has the wrong world or an old sequence.
	ErrSessionWriteOrder = errors.New("invalid world or sequence for session write")
	// ErrSessionWriteIndeterminate means an earlier write could not be reconciled.
	ErrSessionWriteIndeterminate = errors.New("session persistence has an indeterminate write")
)

// SessionWriteID correlates a write with the logical session that reserved its data.
type SessionWriteID struct {
	WorldID    int32
	Sequence   uint64
	Generation uint64
	GUID       uint32
	AccountID  uint32
}

// SessionPayload is one complete snapshot or value for the ordered writer.
type SessionPayload interface {
	sessionPayload()
}

// PresenceWrite is the desired online count, including visible clones.
type PresenceWrite struct {
	Online uint16
}

// RecordWrite stores the online record at the event's Unix timestamp.
type RecordWrite struct {
	Count     uint32
	Timestamp int64
}

func (WorldSaveBatch) sessionPayload() {}
func (TransferBatch) sessionPayload()  {}
func (HouseRentBatch) sessionPayload() {}
func (PresenceWrite) sessionPayload()  {}
func (RecordWrite) sessionPayload()    {}

// SessionWrite owns all of Payload's nested data after successful submission.
// Build it from detached values before submitting and keep the reservation
// until the result is applied in World.
type SessionWrite struct {
	ID      SessionWriteID
	Payload SessionPayload
}

// SessionWriteCompletion identifies an accepted write and its terminal result.
type SessionWriteCompletion struct {
	ID      SessionWriteID
	Result  WorldSaveResult
	ReadyAt time.Time
}

// SessionWriteExecutor executes one request using the physical persistence lease.
type SessionWriteExecutor interface {
	ExecuteSessionWrite(context.Context, SessionWrite) WorldSaveResult
}

type queuedSessionWrite struct {
	write     SessionWrite
	submitted time.Time
}

// SessionWriter serializes accepted persistence work for one world.
type SessionWriter struct {
	worldID  int32
	mu       sync.Mutex
	closed   bool
	blocked  error
	sequence uint64
	pending  int
	jobs     chan queuedSessionWrite
	results  chan SessionWriteCompletion
}

// NewSessionWriter starts one worker. Capacity covers queued and executing
// writes and their unread completions.
func NewSessionWriter(worldID int32, capacity int, executor SessionWriteExecutor) *SessionWriter {
	capacity = max(1, capacity)
	w := &SessionWriter{
		worldID: worldID,
		jobs:    make(chan queuedSessionWrite, capacity),
		results: make(chan SessionWriteCompletion, capacity),
	}
	go w.run(executor)
	return w
}

// TrySubmit admits a write without waiting for room or for database I/O.
// A rejected request keeps its payload and may retry the same sequence.
func (w *SessionWriter) TrySubmit(write SessionWrite) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.closed:
		return ErrSessionWriterClosed
	case w.blocked != nil:
		return w.blocked
	case write.ID.WorldID != w.worldID || write.ID.Sequence <= w.sequence:
		return ErrSessionWriteOrder
	case w.pending+len(w.results) == cap(w.jobs):
		return ErrSessionWriterFull
	}
	w.pending++
	w.sequence = write.ID.Sequence
	w.jobs <- queuedSessionWrite{write: write, submitted: time.Now()}
	return nil
}

// Results delivers exactly one completion per accepted write in submission order.
func (w *SessionWriter) Results() <-chan SessionWriteCompletion { return w.results }

// Close closes intake. Results closes once all accepted work has completed.
func (w *SessionWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		close(w.jobs)
	}
}

func (w *SessionWriter) run(executor SessionWriteExecutor) {
	defer close(w.results)
	ctx := context.Background()
	var blocked error
	for job := range w.jobs {
		queued := time.Since(job.submitted)
		id := job.write.ID
		var result WorldSaveResult
		if blocked == nil {
			result = executor.ExecuteSessionWrite(ctx, job.write)
			if result.Outcome == WorldSaveIndeterminate {
				blocked = errors.Join(ErrSessionWriteIndeterminate, result.Err, result.CleanupErr)
			}
		} else {
			result = WorldSaveResult{Outcome: WorldSaveIndeterminate, Stage: WorldSaveValidate, Err: blocked}
			if batch, ok := job.write.Payload.(WorldSaveBatch); ok {
				result.Workload = batch.Workload()
			}
		}
		result.ID = id.Sequence
		result.Timings.add(SavePhaseQueue, queued)
		completion := SessionWriteCompletion{ID: id, Result: result, ReadyAt: time.Now()}
		// The accepted-work bound reserves room for every completion.
		w.mu.Lock()
		w.blocked = blocked
		w.results <- completion
		w.pending--
		w.mu.Unlock()
	}
}

// ExecuteSessionWrite runs a value snapshot against the writer's own database scope.
func (w *worldSaveWriter) ExecuteSessionWrite(ctx context.Context, write SessionWrite) WorldSaveResult {
	id := write.ID
	switch payload := write.Payload.(type) {
	case WorldSaveBatch:
		payload.ID, payload.WorldID = id.Sequence, id.WorldID
		return w.SaveWorld(ctx, payload)
	case TransferBatch:
		payload.ID, payload.WorldID = id.Sequence, id.WorldID
		return w.Transfer(ctx, payload)
	case HouseRentBatch:
		payload.ID, payload.WorldID = id.Sequence, id.WorldID
		return w.CommitHouseRent(ctx, payload)
	case PresenceWrite:
		return w.writePresence(ctx, id, payload)
	case RecordWrite:
		return w.writeOnlineRecord(ctx, id, payload)
	default:
		return WorldSaveResult{ID: id.Sequence, Outcome: WorldSaveRolledBack, Stage: WorldSaveValidate,
			Err: errors.New("session write requires a value payload")}
	}
}

func (w *worldSaveWriter) writePresence(ctx context.Context, id SessionWriteID, payload PresenceWrite) WorldSaveResult {
	return w.commitBatch(ctx, worldSaveOperation{
		id: id.Sequence, world: id.WorldID, tables: []string{"players"},
		validate: func() error {
			if id.GUID == 0 {
				return errors.New("presence requires a player GUID")
			}
			return nil
		},
		write: func(tx db.Tx, timing *WorldSaveTimings) (WorldSaveStage, error) {
			defer timing.start(SavePhasePresence)()
			_, err := tx.Exec("UPDATE `players` SET `online` = ? WHERE `id` = ? AND `world_id` = ?"+tx.UpdateLimiter(),
				payload.Online, id.GUID, id.WorldID)
			return WorldSavePresence, err
		},
	})
}

func (w *worldSaveWriter) writeOnlineRecord(ctx context.Context, id SessionWriteID, payload RecordWrite) WorldSaveResult {
	return w.commitBatch(ctx, worldSaveOperation{
		id: id.Sequence, world: id.WorldID, tables: []string{"server_record"},
		validate: func() error { return nil },
		write: func(tx db.Tx, timing *WorldSaveTimings) (WorldSaveStage, error) {
			defer timing.start(SavePhaseRecord)()
			_, err := tx.Exec("INSERT INTO `server_record` (`record`, `world_id`, `timestamp`) VALUES (?, ?, ?)",
				payload.Count, id.WorldID, payload.Timestamp)
			return WorldSaveRecord, err
		},
	})
}
