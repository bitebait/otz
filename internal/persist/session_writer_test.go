// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/db/dbtest"
)

type sessionExecutorFunc func(context.Context, SessionWrite) WorldSaveResult

func (f sessionExecutorFunc) ExecuteSessionWrite(ctx context.Context, write SessionWrite) WorldSaveResult {
	return f(ctx, write)
}

func TestSessionWriterDrainsAcceptedWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan SessionWriteID, 2)
		release := make(chan struct{}, 1)
		defer close(release)
		w := NewSessionWriter(9, 2, sessionExecutorFunc(func(_ context.Context, write SessionWrite) WorldSaveResult {
			entered <- write.ID
			if write.ID.Sequence == 5 {
				<-release
			}
			return WorldSaveResult{Outcome: WorldSaveCommitted}
		}))
		defer w.Close()
		first := SessionWrite{ID: SessionWriteID{WorldID: 9, Sequence: 5, Generation: 2, GUID: 100, AccountID: 10}, Payload: PresenceWrite{Online: 2}}
		second := first
		second.ID.Sequence, second.ID.Generation = 6, 3
		third := second
		third.ID.Sequence++
		for _, work := range []SessionWrite{first, second} {
			if err := w.TrySubmit(work); err != nil {
				t.Fatal(err)
			}
		}
		if id := <-entered; id != first.ID {
			t.Fatalf("first execution = %+v, want %+v", id, first.ID)
		}
		synctest.Wait()
		if len(entered) != 0 {
			t.Fatal("second execution started before first finished")
		}
		if err := w.TrySubmit(third); !errors.Is(err, ErrSessionWriterFull) {
			t.Fatalf("submitting while busy = %v", err)
		}
		<-time.After(12 * time.Millisecond)
		release <- struct{}{}
		synctest.Wait()
		if err := w.TrySubmit(third); !errors.Is(err, ErrSessionWriterFull) {
			t.Fatalf("submitting with unread results = %v", err)
		}
		if err := w.TrySubmit(first); !errors.Is(err, ErrSessionWriteOrder) {
			t.Fatalf("submitting an old sequence = %v", err)
		}
		w.Close()
		w.Close()
		if err := w.TrySubmit(third); !errors.Is(err, ErrSessionWriterClosed) {
			t.Fatalf("submitting after close = %v", err)
		}
		for _, id := range []SessionWriteID{first.ID, second.ID} {
			got, ok := <-w.Results()
			if !ok || got.ID != id || got.Result.ID != id.Sequence || got.Result.Outcome != WorldSaveCommitted || got.ReadyAt.IsZero() {
				t.Fatalf("completion = %+v, want committed %+v", got, id)
			}
			if queue := got.Result.Timings[SavePhaseQueue]; queue.Runs != 1 ||
				(id == second.ID && queue.Duration != 12*time.Millisecond) {
				t.Fatalf("queue timing = %+v for %+v", queue, id)
			}
		}
		if _, ok := <-w.Results(); ok {
			t.Fatal("writer returned an extra completion")
		}
	})
}

func TestSessionWriterStopsAfterIndeterminate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unknown := errors.New("commit could not be reconciled")
		release := make(chan struct{})
		defer func() {
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		calls := 0
		w := NewSessionWriter(0, 2, sessionExecutorFunc(func(_ context.Context, _ SessionWrite) WorldSaveResult {
			calls++
			<-release
			return WorldSaveResult{Outcome: WorldSaveIndeterminate, Stage: WorldSaveCommit, Attempts: 1, CleanupErr: unknown}
		}))
		defer w.Close()
		for seq := uint64(1); seq <= 2; seq++ {
			if err := w.TrySubmit(SessionWrite{ID: SessionWriteID{Sequence: seq}}); err != nil {
				t.Fatal(err)
			}
		}
		close(release)
		first, second := <-w.Results(), <-w.Results()
		if first.ID.Sequence != 1 || first.Result.Attempts != 1 || first.Result.Outcome != WorldSaveIndeterminate ||
			second.ID.Sequence != 2 || second.Result.Attempts != 0 || second.Result.Outcome != WorldSaveIndeterminate ||
			!errors.Is(second.Result.Err, ErrSessionWriteIndeterminate) || !errors.Is(second.Result.Err, unknown) {
			t.Fatalf("completions = %+v, %+v", first, second)
		}
		if err := w.TrySubmit(SessionWrite{ID: SessionWriteID{Sequence: 3}}); !errors.Is(err, ErrSessionWriteIndeterminate) {
			t.Fatalf("submitting after indeterminate = %v", err)
		}
		w.Close()
		if _, ok := <-w.Results(); ok || calls != 1 {
			t.Fatalf("extra completion = %v, executor calls = %d", ok, calls)
		}
	})
}

func TestSessionWriterPersistsOrderedWrites(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		d := worldSaveFixture(t, env)
		w := NewSessionWriter(0, 5, NewWorldSaveWriter(d, Config{}).(SessionWriteExecutor))
		t.Cleanup(func() {
			w.Close()
			for range w.Results() {
			}
		})
		initial, later := worldSaveRecords(false), worldSaveRecords(true)
		for i, payload := range []SessionPayload{
			initial,
			PresenceWrite{Online: 2},
			TransferBatch{Options: later.Options, Players: []TransferPlayer{{Record: later.Players[0]}}},
			PresenceWrite{Online: 1},
			RecordWrite{Count: 4, Timestamp: 12345},
		} {
			id := SessionWriteID{Sequence: uint64(i + 1), Generation: uint64(i + 1), GUID: 100, AccountID: 10}
			if err := w.TrySubmit(SessionWrite{ID: id, Payload: payload}); err != nil {
				t.Fatal(err)
			}
		}
		w.Close()
		previous := ""
		for i, phase := range []WorldSavePhase{SavePhaseItems, SavePhasePresence, SavePhasePlayers, SavePhasePresence, SavePhaseRecord} {
			done, ok := <-w.Results()
			got := done.Result
			if !ok || done.ID.Sequence != uint64(i+1) || got.Outcome != WorldSaveCommitted ||
				got.Attempts != 1 || got.PreviousOperationID != previous || got.OperationID == "" {
				t.Fatalf("completion = %+v, previous marker = %q", done, previous)
			}
			for _, p := range []WorldSavePhase{SavePhaseQueue, SavePhaseAcquire, SavePhaseBegin, SavePhaseMarker, phase, SavePhaseMarkerUpdate, SavePhaseCommit} {
				if got.Timings[p].Runs != 1 {
					t.Errorf("%s runs = %d at sequence %d", p, got.Timings[p].Runs, done.ID.Sequence)
				}
			}
			if i == 0 && got.Workload != (WorldSaveWorkload{Players: 2, Houses: 1}) {
				t.Errorf("save workload = %+v", got.Workload)
			}
			previous = got.OperationID
		}
		if _, ok := <-w.Results(); ok {
			t.Fatal("writer returned an extra completion")
		}
		wantRows(t, "presence", rows(t, d, "SELECT `online` FROM `players` WHERE `id` = 100", "online"), "online=1")
		wantRows(t, "record", rows(t, d, "SELECT `record` FROM `server_record` WHERE `world_id` = 0 AND `timestamp` = 12345", "record"), "record=4")
		wantRows(t, "marker", rows(t, d, "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = 0", "operation_id"), "operation_id="+previous)
		if got := dbtest.Count(t, d, "SELECT SUM(`count`) AS n FROM `player_items` WHERE `player_id` = 100"); got != 2 {
			t.Errorf("transferred player items = %d, want 2", got)
		}
	})
}
