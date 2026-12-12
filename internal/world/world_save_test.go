// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

type controlledWorldWriter struct {
	persist.WorldSaveWriter
	transfers worldTransferWriter
	calls     chan controlledSave
	stop      chan struct{}
}

type controlledSave struct {
	batch  persist.WorldSaveBatch
	result chan persist.WorldSaveOutcome
}

func newControlledWorldWriter(t *testing.T) *controlledWorldWriter {
	t.Helper()
	writer := &controlledWorldWriter{calls: make(chan controlledSave, 2), stop: make(chan struct{})}
	t.Cleanup(func() { close(writer.stop) })
	return writer
}

func (w *controlledWorldWriter) SaveWorld(_ context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	call := controlledSave{batch: batch, result: make(chan persist.WorldSaveOutcome, 1)}
	w.calls <- call
	select {
	case result := <-call.result:
		return persist.WorldSaveResult{ID: batch.ID, Outcome: result}
	case <-w.stop:
		return transferResult(batch.ID, false)
	}
}

func (w *controlledWorldWriter) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	if w.transfers == nil {
		return transferResult(batch.ID, false)
	}
	return w.transfers.Transfer(ctx, batch)
}

func (w *controlledWorldWriter) next(t *testing.T) controlledSave {
	t.Helper()
	select {
	case call := <-w.calls:
		return call
	case <-time.After(3 * time.Second):
		t.Fatal("world save did not reach the writer")
		return controlledSave{}
	}
}

type recordingWorldWriter struct {
	persist.WorldSaveWriter
	batch persist.WorldSaveBatch
}

func (w *recordingWorldWriter) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	w.batch = batch
	return w.WorldSaveWriter.SaveWorld(ctx, batch)
}

func TestWorldSaveSessionGUIDs(t *testing.T) {
	const manager = "Account Manager"
	for _, tc := range []struct {
		name            string
		config          string
		sessions        []string
		winners         []int
		disableLastSave bool
	}{
		{"R1a_AccountManager", "accountManager = true\nallowClones = 0\n", []string{manager, "Alice", manager}, []int{2, 1}, false},
		{"R1b_Clones", "allowClones = 2\n", []string{"Alice", "Alice"}, []int{1}, false},
		{"R1c_UniqueGUIDs", "allowClones = 0\n", []string{"Bob", "Alice"}, []int{0, 1}, false},
		{"ClonesLatestSavingDisabled", "allowClones = 2\n", []string{"Alice", "Alice"}, []int{0}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, tc.config)
			d := dbtest.NewWithAccountManager(t)
			if err := db.EnsureWorldSaveSchema(d); err != nil {
				t.Fatal(err)
			}
			store := persist.New(d, persist.Config{})
			writer := &recordingWorldWriter{WorldSaveWriter: persist.NewWorldSaveWriter(d.(db.ContextSource), persist.Config{})}
			spawn := pos(105, 105, 7)
			guids := map[string]uint32{manager: 1, "Alice": 10, "Bob": 20}
			for _, index := range tc.winners {
				name := tc.sessions[index]
				rec := s.record(guids[name], spawn)
				if name == manager {
					rec.AccountID, rec.SaveDisabled = 1, true
				} else {
					dbtest.AddAccount(t, d, dbtest.Account{ID: rec.AccountID, Name: rec.Account, Password: "pw"})
					dbtest.AddPlayer(t, d, dbtest.Player{ID: rec.GUID, AccountID: rec.AccountID, Name: name, Vocation: 4})
				}
				s.store.add(name, rec)
			}
			for i, name := range tc.sessions {
				rec, _ := s.store.LoadPlayer(name, false)
				s.login(name, rec.AccountID)
				s.must(func() {
					players := s.g.OnlinePlayers()
					if len(players) != i+1 || players[i].guid != rec.GUID {
						t.Errorf("session %d for %s did not join", i, name)
						return
					}
					dest := pos(110+uint16(i), 105, 7)
					if rv := s.g.TeleportThing(&players[i].Creature, nil, dest, false, false); rv != enums.RET_NOERROR {
						t.Errorf("moving session %d: %v", i, rv)
					}
					if tc.disableLastSave {
						players[i].lastLogin = 1_600_000_000 + int64(i)
						players[i].ip = 0x7f000001 + uint32(i)
					}
					if tc.disableLastSave && i == len(tc.sessions)-1 {
						players[i].SwitchSaving()
					}
				})
				if t.Failed() {
					return
				}
			}
			want := make([]persist.PlayerRecord, 0, len(tc.winners))
			var saveErr error
			s.must(func() {
				players := s.g.OnlinePlayers()
				for _, i := range tc.winners {
					rec := players[i].toRecord()
					rec.LoginPos, rec.Wars = players[i].Position(), nil
					if tc.disableLastSave {
						latest := players[len(players)-1]
						rec.LastLogin, rec.LastIP = latest.lastLogin, latest.ip
					}
					want = append(want, rec)
				}
				s.g.SetWorldSaveWriter(writer, nil)
				saveErr = s.g.saveWorldNow(false)
			})
			if saveErr != nil {
				t.Fatal(saveErr)
			}
			if !reflect.DeepEqual(writer.batch.Players, want) {
				t.Fatalf("saved player records differ from the expected %d sessions (got %d)", len(want), len(writer.batch.Players))
			}
			for i, index := range tc.winners {
				name := tc.sessions[index]
				if name == manager {
					continue
				}
				if saved, ok := store.LoadPlayer(name, false); !ok || saved.LoginPos != want[i].LoginPos {
					t.Errorf("persisted position for %s = %v (loaded: %t), want %v", name, saved.LoginPos, ok, want[i].LoginPos)
				}
			}
		})
	}
}

func TestCoalescedWorldSaveWaitsForInterveningSessionWrite(t *testing.T) {
	s := newSessionWriteScenario(t)
	g := s.g
	writer := &sessionWriterProbe{writes: make(chan persist.SessionPayload, 2)}
	t.Cleanup(g.CloseWorldWriter)
	saved := make(chan error, 2)
	recordApplied := make(chan struct{}, 1)
	s.must(func() {
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		g.acceptWorldSave(false, func(err error) { saved <- err })
		if !g.StoreOnlineRecord(persist.RecordWrite{Count: 2}, func() { recordApplied <- struct{}{} }) {
			t.Error("record write was rejected")
		}
		g.requestWorldSaveThen(true, func(err error) { saved <- err })
	})
	if record, ok := nextSessionValue(t, writer.writes).(persist.RecordWrite); !ok || record.Count != 2 {
		t.Fatalf("first write = %#v, want online record", record)
	}
	if save, ok := nextSessionValue(t, writer.writes).(persist.WorldSaveBatch); !ok || save.Shallow {
		t.Fatalf("second write = %#v, want full save", save)
	}
	nextSessionValue(t, recordApplied)
	for range 2 {
		if err := nextSessionValue(t, saved); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSaveCutsAndCoalesces(t *testing.T) {
	s, _ := moveScenario(t)
	t.Cleanup(s.g.CloseWorldWriter)
	writer := newControlledWorldWriter(t)
	s.must(func() {
		g := s.g
		g.SetWorldSaveWriter(writer, nil)
		g.StartWorldWriter()
		s.pl("Alice").SetBalance(10)
		g.requestWorldSave(true)
	})
	first := writer.next(t)
	var earliest time.Time
	s.must(func() {
		g := s.g
		if g.GameState() != GAMESTATE_MAINTAIN {
			t.Error("maintenance should be active while the writer is blocked")
		}
		s.pl("Alice").SetBalance(20)
		g.requestWorldSave(true)
		earliest = g.saves.pending.accepted
		g.requestWorldSave(false)
		g.requestWorldSave(true)
		g.SetGameStateNow(GAMESTATE_MAINTAIN)
	})
	first.result <- persist.WorldSaveCommitted
	second := writer.next(t)
	s.must(func() {
		if got := s.g.saves.inFlight.request.accepted; !got.Equal(earliest) {
			t.Errorf("coalesced cut accepted at %v, want %v", got, earliest)
		}
	})
	if !first.batch.Shallow || second.batch.Shallow || first.batch.ID >= second.batch.ID {
		t.Fatal("queued requests should coalesce into one newer full cut")
	}
	for i, cut := range []controlledSave{first, second} {
		if len(cut.batch.Players) < 1 || cut.batch.Players[0].Balance != uint64(10+i*10) {
			t.Fatalf("unexpected player snapshot at cut %d", i)
		}
	}
	second.result <- persist.WorldSaveCommitted
	s.must(func() {
		g := s.g
		if g.saves.inFlight != nil {
			if err := g.finishWorldSave(g.saves.inFlight, true); err != nil {
				t.Error(err)
			}
		}
		if g.saves.inFlight != nil || g.saves.pending != nil || g.GameState() != GAMESTATE_MAINTAIN {
			t.Error("publishing the second save should preserve externally claimed maintenance")
		}
	})
}

func TestWorldSaveReportsPhases(t *testing.T) {
	for _, tc := range []struct {
		name, storage, kind string
		format              persist.HouseItemsFormat
		stage               persist.WorldSaveStage
		outcome             persist.WorldSaveOutcome
		metricOutcome       int
		commits, reconciles int
	}{
		{"binary reconciled commit", "binary", "full", persist.HouseItemsBinary, persist.WorldSaveCommit, persist.WorldSaveCommitted, saveCommitted, 2, 1},
		{"relational commit", "relational", "shallow", persist.HouseItemsRelational, persist.WorldSaveCommit, persist.WorldSaveCommitted, saveCommitted, 1, 0},
		{"relational validation failure", "relational", "shallow", persist.HouseItemsRelational, persist.WorldSaveValidate, persist.WorldSaveRolledBack, saveRolledBack, 0, 0},
		{"indeterminate commit", "relational", "full", persist.HouseItemsRelational, persist.WorldSaveCommit, persist.WorldSaveIndeterminate, saveIndeterminate, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			g := NewGame(nil, slog.New(slog.NewJSONHandler(&output, nil)))
			g.putState(GAMESTATE_MAINTAIN)
			accepted := time.Now().Add(-time.Minute)
			job := &saveJob{
				done: make(chan struct{}), id: 17,
				request: saveRequest{shallow: tc.kind == "shallow", accepted: accepted},
				start:   accepted, cut: accepted.Add(time.Millisecond),
				snapshot: 2 * time.Millisecond, ready: accepted.Add(5 * time.Millisecond),
				format: tc.format,
				result: persist.WorldSaveResult{
					ID: 17, Stage: tc.stage, Outcome: tc.outcome, Attempts: tc.commits,
					OperationID: "marker", Workload: persist.WorldSaveWorkload{Players: 3},
				},
			}
			job.result.Timings[persist.SavePhaseCommit] = persist.WorldSaveMeasurement{Runs: tc.commits, Duration: time.Duration(tc.commits) * time.Millisecond}
			job.result.Timings[persist.SavePhaseReconcile] = persist.WorldSaveMeasurement{Runs: tc.reconciles, Duration: time.Duration(tc.reconciles) * time.Millisecond}
			close(job.done)
			err := g.finishWorldSave(job, false)
			if committed := tc.outcome == persist.WorldSaveCommitted; (err == nil) != committed {
				t.Fatalf("publication returned %v for %s", err, tc.outcome)
			}

			var diagnostic map[string]any
			var diagnostics, publicSuccess int
			for dec := json.NewDecoder(&output); dec.More(); {
				var record map[string]any
				if err := dec.Decode(&record); err != nil {
					t.Fatal(err)
				}
				msg, _ := record["msg"].(string)
				if strings.HasPrefix(msg, "> SAVE: Complete in ") {
					publicSuccess++
					if !strings.HasSuffix(msg, " seconds using "+tc.storage+" house storage.") {
						t.Errorf("unexpected completion: %s", msg)
					}
				}
				if msg == "World save diagnostics" {
					diagnostics++
					diagnostic = record
				}
			}
			wantSuccess := 0
			if tc.outcome == persist.WorldSaveCommitted {
				wantSuccess = 1
			}
			if diagnostics != 1 || publicSuccess != wantSuccess {
				t.Fatalf("diagnostics = %d, public completions = %d", diagnostics, publicSuccess)
			}
			for key, want := range map[string]any{
				"save_id": float64(17), "type": tc.kind, "house_storage": tc.storage, "outcome": string(tc.outcome),
				"stage": string(tc.stage), "attempts": float64(tc.commits), "operation": "marker",
				"players": float64(3), "cut_wait_ns": float64(time.Millisecond),
				"snapshot_ns": float64(2 * time.Millisecond), "commit_runs": float64(tc.commits), "reconcile_runs": float64(tc.reconciles),
				"commit_ns": nil, "reconcile_ns": nil,
			} {
				if key == "commit_ns" && tc.commits != 0 {
					want = float64(time.Duration(tc.commits) * time.Millisecond)
				}
				if key == "reconcile_ns" && tc.reconciles != 0 {
					want = float64(time.Duration(tc.reconciles) * time.Millisecond)
				}
				if got := diagnostic[key]; got != want {
					t.Errorf("%s = %v, want %v", key, got, want)
				}
			}
			total, _ := diagnostic["total_ns"].(float64)
			publication, _ := diagnostic["publication_ns"].(float64)
			if total-publication != float64(5*time.Millisecond) {
				t.Errorf("total - publication = %v ns", total-publication)
			}
			kind := saveFull
			if job.request.shallow {
				kind = saveShallow
			}
			snapshot := g.WorldSaveMetrics()
			for i, outcomes := range snapshot.counts {
				for j, counts := range outcomes {
					if i != kind || j != tc.metricOutcome {
						if counts != (WorldSaveMetricsCounts{}) {
							t.Errorf("unexpected counts for type %d and outcome %d: %+v", i, j, counts)
						}
					}
				}
			}
			counts := snapshot.counts[kind][tc.metricOutcome]
			if counts.Saves != 1 {
				t.Errorf("finished saves = %d, want 1", counts.Saves)
			}
			for phase, metric := range counts.Phases {
				ns, _ := diagnostic[phase+"_ns"].(float64)
				runs, recorded := diagnostic[phase+"_runs"].(float64)
				if !recorded {
					runs = 1 // Game queue timings run once per save.
				}
				if want := (WorldSavePhaseMetrics{Runs: uint64(runs), Nanoseconds: uint64(ns)}); metric != want {
					t.Errorf("%s = %+v, want %+v from diagnostics", phase, metric, want)
				}
			}
		})
	}
}

func TestWorldSaveMetricsSynchronous(t *testing.T) {
	g := NewGame(nil, nil)
	g.SaveServerNow(true)
	before := g.WorldSaveMetrics()
	if before != (WorldSaveMetricsSnapshot{}) {
		t.Fatal("legacy save without a writer changed the counters")
	}
	g.SetWorldSaveWriter(&saveWriterProbe{ranBefore: new(atomic.Bool)}, nil)
	g.SaveServerNow(true)
	first := g.WorldSaveMetrics()
	g.SaveServerNow(true)
	second := g.WorldSaveMetrics()
	firstCounts := first.counts[saveShallow][saveCommitted]
	secondCounts := second.counts[saveShallow][saveCommitted]
	if firstCounts.Saves != 1 || secondCounts.Saves != 2 ||
		firstCounts.phases[saveWriterPhaseCount+saveTotal].Runs != 1 ||
		secondCounts.phases[saveWriterPhaseCount+saveTotal].Runs != 2 {
		t.Fatalf("synchronous save counters = %d then %d", firstCounts.Saves, secondCounts.Saves)
	}
	second.counts[saveShallow][saveCommitted] = WorldSaveMetricsCounts{}
	if got := g.WorldSaveMetrics(); got.counts[saveShallow][saveCommitted] != secondCounts {
		t.Fatal("modifying a returned snapshot changed the published counters")
	}
}

func TestSaveUnknownStopsWritesAndAdmissions(t *testing.T) {
	s, _ := moveScenario(t)
	writer := newControlledWorldWriter(t)
	s.must(func() {
		s.g.SetWorldSaveWriter(writer, nil)
		s.g.requestWorldSave(false)
	})
	call := writer.next(t)
	call.result <- persist.WorldSaveIndeterminate
	if err := s.g.WaitForWorldPersistence(); err == nil {
		t.Fatal("a writer waiting outside the queue should see the indeterminate result")
	}
	s.must(func() {
		g := s.g
		if g.saves.inFlight != nil && g.finishWorldSave(g.saves.inFlight, true) == nil {
			t.Error("publishing an indeterminate result must report its error")
		}
		if g.loginStateAllows(&fakeClient{}) || g.GameState() != GAMESTATE_SHUTDOWN ||
			g.prepareTransfer() || g.ShutdownPersistence(false) == nil {
			t.Error("an indeterminate save must close admissions, reject writes and fail shutdown")
		}
		snapshot := g.WorldSaveMetrics()
		if got := snapshot.counts[saveFull][saveIndeterminate].Saves; got != 1 {
			t.Errorf("indeterminate saves after shutdown refusal = %d, want 1", got)
		}
	})
}

func TestSaveDefersLuaAndFinishesShutdown(t *testing.T) {
	s, _ := moveScenario(t)
	writer := newControlledWorldWriter(t)
	s.must(func() {
		g := s.g
		luaBusy := true
		writer.transfers = s.store
		g.SetWorldSaveWriter(writer, func() bool { return luaBusy })
		g.requestWorldSave(true)
		if g.saves.inFlight != nil || g.saves.pending == nil {
			t.Error("an open Lua transaction should defer the save")
		}
		s.pl("Alice").SetBalance(30)
		luaBusy = false
		g.LuaPersistenceReleased()
	})
	first := writer.next(t)
	if !first.batch.Shallow || first.batch.Players[0].Balance != 30 {
		t.Fatal("the deferred cut must use state from after the Lua transaction")
	}
	var guid uint32
	s.must(func() {
		alice := s.pl("Alice")
		guid = alice.guid
		alice.SetBalance(40)
		s.g.requestWorldSave(true)
	})
	shutdown := make(chan error, 1)
	if !s.q.Post(func() { shutdown <- s.g.ShutdownPersistence(false) }) {
		t.Fatal("the queue rejected shutdown")
	}
	first.result <- persist.WorldSaveCommitted
	final := writer.next(t)
	if final.batch.Shallow || len(final.batch.Players) != 0 || s.store.get(guid).Balance != 40 {
		t.Error("the full shutdown cut must supersede the pending request and follow player logout saves")
	}
	final.result <- persist.WorldSaveCommitted
	select {
	case err := <-shutdown:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish after the worker published its result")
	}
}

type saveWriterProbe struct {
	persist.WorldSaveWriter
	ranBefore *atomic.Bool
	sawTask   atomic.Bool
}

func (w *saveWriterProbe) Transfer(_ context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	return transferResult(batch.ID, true)
}

func (w *saveWriterProbe) SaveWorld(_ context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	w.sawTask.Store(w.ranBefore.Load())
	return transferResult(batch.ID, true)
}

// Tasks accepted before the shutdown finish before the final cut.
func TestNativeShutdownDrainsBeforeFinalCut(t *testing.T) {
	s, _ := moveScenario(t)
	var task atomic.Bool
	writer := &saveWriterProbe{ranBefore: &task}
	result := make(chan error, 1)
	s.must(func() {
		g := s.g
		g.SetWorldSaveWriter(writer, nil)
		g.ShutdownHook = func() { result <- g.ShutdownPersistence(false) }
		g.postTask(func() { task.Store(true) })
		g.shutdownGameState()
	})
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if !writer.sawTask.Load() {
		t.Error("the final cut ran before a task accepted ahead of the shutdown")
	}
}

type rejectingWorldSaveStore struct {
	*fakeStore
	failGUID                     uint32
	rejectPlayer, rejectTiles    int
	playerFailures, tileFailures int
	tiles                        []persist.TileItemRow
}

func (s *rejectingWorldSaveStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	return !s.rejectPlayerSave(rec.GUID) && s.fakeStore.SavePlayer(rec, preSave, shallow)
}

func (s *rejectingWorldSaveStore) rejectPlayerSave(guid uint32) bool {
	if guid == s.failGUID && s.rejectPlayer > 0 {
		s.rejectPlayer--
		s.playerFailures++
		return true
	}
	return false
}

func (s *rejectingWorldSaveStore) SavePlayers(first, second *persist.PlayerRecord) bool {
	return !s.rejectPlayerSave(first.GUID) && !s.rejectPlayerSave(second.GUID) && s.fakeStore.SavePlayers(first, second)
}

func (s *rejectingWorldSaveStore) SaveTiles(_ uint32, _ []persist.TileRow, rows []persist.TileItemRow) bool {
	if s.rejectTiles > 0 {
		s.rejectTiles--
		s.tileFailures++
		return false
	}
	s.tiles = slices.Clone(rows)
	return true
}

func (s *rejectingWorldSaveStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	for _, p := range batch.Players {
		if s.rejectPlayerSave(p.Record.GUID) {
			return transferResult(batch.ID, false)
		}
	}
	for _, house := range batch.Houses {
		if !s.SaveTiles(uint32(batch.WorldID), house.Items.Tiles, house.Items.TileItems) {
			return transferResult(batch.ID, false)
		}
	}
	return s.fakeStore.Transfer(ctx, batch)
}

func execWorldFixtureSQL(t *testing.T, d db.DB, query string, args ...any) {
	t.Helper()
	if _, err := d.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func loadWorldFixturePlayer(t *testing.T, s persist.PlayerRecords, name string) persist.PlayerRecord {
	t.Helper()
	rec, ok := s.LoadPlayer(name, false)
	if !ok {
		t.Fatalf("could not load %s", name)
	}
	return rec
}

func newSQLiteWorldFixtureStore(t *testing.T) (db.Source, testStore) {
	t.Helper()
	d := dbtest.NewPureSchema(t)
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "account", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 1, AccountID: 10, Name: "Alice", Vocation: 4})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 3, AccountID: 10, Name: "Carol", Vocation: 4})
	return d, persist.New(d, persist.Config{})
}

const persistenceFaultSeed = 3777

const persistenceFaultCycles = 416

var errInjectedPersistenceFailure = errors.New("injected persistence failure")

type persistenceWriteFault struct {
	at, write string
	guid      uint32
	skip      int
	skipExec  int
	left, hit int
}

// The Store arms only the selected call. SQL before the failing statement or
// commit runs on a real transaction, which the production Store must roll back.
type faultInjectingWorldSaveStore struct {
	testStore
	persist.HouseTileWriter
	fault  persistenceWriteFault
	sql    *faultInjectingWorldSaveSource
	writer persist.WorldSaveWriter
}

func (s *faultInjectingWorldSaveStore) take(at string, guid uint32) bool {
	f := &s.fault
	if f.left == 0 || f.at != at || (f.guid != 0 && f.guid != guid) {
		return false
	}
	if f.skip > 0 {
		f.skip--
		return false
	}
	return true
}

func (s *faultInjectingWorldSaveStore) write(at string, guid uint32, save func() bool) bool {
	if s.take(at, guid) {
		s.sql.fault = &s.fault
		defer func() { s.sql.fault = nil }()
	}
	return save()
}

func (s *faultInjectingWorldSaveStore) SavePlayer(r *persist.PlayerRecord, preSave, shallow bool) bool {
	return s.write("player", r.GUID, func() bool { return s.testStore.SavePlayer(r, preSave, shallow) })
}

func (s *faultInjectingWorldSaveStore) SavePlayers(first, second *persist.PlayerRecord) bool {
	return s.write("trade", 0, func() bool {
		return s.testStore.(persist.PlayerPairSaver).SavePlayers(first, second)
	})
}

func (s *faultInjectingWorldSaveStore) SaveTiles(world uint32, tiles []persist.TileRow, items []persist.TileItemRow) bool {
	return s.write("tiles", 0, func() bool { return s.testStore.SaveTiles(world, tiles, items) })
}

func (s *faultInjectingWorldSaveStore) SaveHouseTiles(world, house uint32, tiles []persist.TileRow, items []persist.TileItemRow) bool {
	return s.write("tiles", 0, func() bool { return s.HouseTileWriter.SaveHouseTiles(world, house, tiles, items) })
}

func (s *faultInjectingWorldSaveStore) SaveHouse(r persist.HouseRecord) bool {
	return s.write("owner", 0, func() bool { return s.testStore.SaveHouse(r) })
}

func (s *faultInjectingWorldSaveStore) SaveHouses(recs []persist.HouseRecord) bool {
	return s.write("houses", 0, func() bool { return s.testStore.SaveHouses(recs) })
}

func (s *faultInjectingWorldSaveStore) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	inject := false
	switch s.fault.at {
	case "owner", "tiles":
		inject = len(batch.Houses) != 0 && s.take(s.fault.at, 0)
	case "trade":
		inject = len(batch.Players) > 1 && s.take("trade", 0)
	case "player":
		for _, p := range batch.Players {
			if s.take("player", p.Record.GUID) {
				inject = true
				break
			}
		}
	}
	if inject {
		s.sql.fault = &s.fault
		defer func() { s.sql.fault = nil }()
	}
	return s.writer.Transfer(ctx, batch)
}

func (s *faultInjectingWorldSaveStore) LoadPlayer(name string, preLoad bool) (persist.PlayerRecord, bool) {
	if s.take(name, 0) {
		s.fault.fail()
		return persist.PlayerRecord{}, false
	}
	return s.testStore.LoadPlayer(name, preLoad)
}

func (f *persistenceWriteFault) fail() {
	f.left--
	f.hit++
}

type faultInjectingWorldSaveSource struct {
	db.Source
	fault *persistenceWriteFault
}

func (s *faultInjectingWorldSaveSource) NewScope() db.Scope {
	scope := s.Source.NewScope()
	if s.fault == nil {
		return scope
	}
	return faultInjectingWorldSaveScope{Scope: scope, fault: s.fault}
}

func (s *faultInjectingWorldSaveSource) BeginContext(ctx context.Context) (db.Tx, error) {
	tx, err := s.Source.(db.ContextSource).BeginContext(ctx)
	if err != nil || s.fault == nil {
		return tx, err
	}
	return faultInjectingWorldSaveTx{Tx: tx, fault: s.fault}, nil
}

type faultInjectingWorldSaveScope struct {
	db.Scope
	fault *persistenceWriteFault
}

func (s faultInjectingWorldSaveScope) Begin() (db.Tx, error) {
	tx, err := s.Scope.Begin()
	if err != nil {
		return nil, err
	}
	return faultInjectingWorldSaveTx{Tx: tx, fault: s.fault}, nil
}

type faultInjectingWorldSaveTx struct {
	db.Tx
	fault *persistenceWriteFault
}

func (tx faultInjectingWorldSaveTx) Exec(q string, args ...any) (db.ExecResult, error) {
	if tx.fault.left > 0 && tx.fault.write != "" && strings.HasPrefix(q, tx.fault.write) {
		if tx.fault.skipExec == 0 {
			tx.fault.fail()
			return nil, errInjectedPersistenceFailure
		}
		tx.fault.skipExec--
	}
	return tx.Tx.Exec(q, args...)
}

func (tx faultInjectingWorldSaveTx) Commit() error {
	if tx.fault.left > 0 && tx.fault.write == "" {
		tx.fault.fail()
		return errInjectedPersistenceFailure
	}
	return tx.Tx.Commit()
}

func newPersistenceFaultFixture(t *testing.T, s *scenario) (db.Source, *faultInjectingWorldSaveStore) {
	t.Helper()
	d := dbtest.NewPureSchema(t)
	if err := db.EnsureWorldSaveSchema(d); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Alice", "Bob", "Carol"} {
		id := uint32(i + 1)
		dbtest.AddAccount(t, d, dbtest.Account{ID: id * 10, Name: name, Password: "pw"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: id, AccountID: id * 10, Name: name, Vocation: 4, Level: 20})
	}
	execWorldFixtureSQL(t, d, "UPDATE players SET balance = 500000")
	sql := &faultInjectingWorldSaveSource{Source: d}
	cfg := persist.Config{Clock: func() time.Time { return time.Unix(houseScenarioEpoch, 0) }}
	base := persist.New(sql, cfg)
	store := &faultInjectingWorldSaveStore{testStore: base, HouseTileWriter: base, sql: sql, writer: persist.NewWorldSaveWriter(sql, cfg)}
	s.must(func() {
		s.g.SetPersistence(store)
		clockAt(s.g, houseScenarioEpoch*1000)
		for _, p := range s.g.OnlinePlayers() {
			p.saving = true
			p.SetBalance(500000)
			if !p.Save(false) {
				t.Errorf("could not seed %s", p.name)
			}
		}
	})
	return d, store
}

func checkPersistenceFaultCycles(t *testing.T, s *scenario, n int, name string, check func() error) {
	t.Helper()
	for i := 0; i < n; i++ {
		var err error
		s.must(func() { err = check() })
		if err != nil || t.Failed() {
			t.Fatalf("%s: seed=%d cycle=%d: %v", name, persistenceFaultSeed, i, err)
		}
	}
	t.Logf("%s: %d cycles, seed %d", name, n, persistenceFaultSeed)
}

func samePersistedItem(a, b persist.ItemRecord) bool {
	return a.ID == b.ID && a.Count == b.Count && bytes.Equal(a.Attrs, b.Attrs) &&
		slices.EqualFunc(a.Items, b.Items, samePersistedItem)
}

func samePersistedPlayer(a, b persist.PlayerRecord) bool {
	itemsEqual := func(a, b persist.ItemRecord) bool {
		return a.Slot == b.Slot && samePersistedItem(a, b)
	}
	return a.Balance == b.Balance && slices.Equal(a.Storage, b.Storage) &&
		slices.EqualFunc(a.Inventory, b.Inventory, itemsEqual) && slices.EqualFunc(a.Depots, b.Depots, itemsEqual)
}

func loadPlayerForRollbackCheck(s persist.PlayerRecords, name string) (persist.PlayerRecord, error) {
	rec, ok := s.LoadPlayer(name, false)
	if !ok {
		return rec, fmt.Errorf("could not reload %s", name)
	}
	return rec, nil
}

func checkPlayerRollbackRecord(s persist.PlayerRecords, name string, want persist.PlayerRecord) error {
	got, err := loadPlayerForRollbackCheck(s, name)
	if err != nil {
		return err
	}
	if !samePersistedPlayer(got, want) {
		return fmt.Errorf("%s persisted state differs: balance=%d/%d storage=%v/%v inventory=%v/%v depot=%v/%v",
			name, got.Balance, want.Balance, got.Storage, want.Storage, got.Inventory, want.Inventory, got.Depots, want.Depots)
	}
	return nil
}

func randomPlayerSaveFault(rng *rand.Rand, guid uint32, attempts int) persistenceWriteFault {
	f := persistenceWriteFault{at: "player", guid: guid, left: attempts}
	if rng.IntN(2) == 0 {
		f.write = "DELETE FROM `player_storage`"
	}
	return f
}
