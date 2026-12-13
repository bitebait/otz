// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/persist"
)

const preparedSaveDelay = int64(86100000)

type outcomeSaveWriter struct {
	outcome persist.WorldSaveOutcome
}

func (w outcomeSaveWriter) SaveWorld(_ context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	return w.result(batch.ID)
}

func (w outcomeSaveWriter) Transfer(_ context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	return w.result(batch.ID)
}

func (w outcomeSaveWriter) result(id uint64) persist.WorldSaveResult {
	result := persist.WorldSaveResult{ID: id, Outcome: w.outcome}
	if w.outcome != persist.WorldSaveCommitted {
		result.Err = errors.New("injected world save result")
	}
	return result
}

type idleHouseRent struct{}

func (idleHouseRent) LoadHouseRentOwners(context.Context, int32, []persist.HouseRentOwnerKey) (map[persist.HouseRentOwnerKey]persist.HouseRentOwner, error) {
	return nil, nil
}
func (idleHouseRent) LoadHouseRentDepot(context.Context, uint32, int32) ([]persist.ItemRecord, error) {
	return nil, nil
}
func (idleHouseRent) LoadHouseRentSleepers(context.Context, int32, []uint32) (map[uint32]persist.HouseRentSleeperSource, error) {
	return nil, nil
}
func (idleHouseRent) LoadHouseRentHouse(context.Context, int32, uint32, persist.HouseItemsFormat, []uint32) (persist.HouseRentHouse, error) {
	return persist.HouseRentHouse{}, nil
}
func (idleHouseRent) CommitHouseRent(context.Context, persist.HouseRentBatch) persist.WorldSaveResult {
	return persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted}
}

type preparedSave struct {
	t        *testing.T
	g        *Game
	q        *dispatch.Queue
	vs       *vsched
	source   *countingMonsters
	sentinel *datapack.Monsters
	after    chan struct{}
	mu       sync.Mutex
	traces   []string
}

func newPreparedSave(t *testing.T, outcome persist.WorldSaveOutcome) *preparedSave {
	t.Helper()
	g := NewGame(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	g.Scripts = &stateHooks{recScripts: &recScripts{}}
	sentinel := &datapack.Monsters{}
	g.Monsters = sentinel
	source := newCountingMonsters(t, g)
	source.hooks = g.Scripts.(*stateHooks)
	source.setMonsters(`<monsters><monster name="Shared" file="shared.xml"/></monsters>`, map[string]string{
		"shared.xml": `<monster name="Shared"><health now="5" max="6"/></monster>`,
	})
	h := &preparedSave{t: t, g: g, vs: &vsched{}, source: source, sentinel: sentinel, after: make(chan struct{}, 256)}
	g.sched = h.vs
	g.trace = func(step string) {
		h.mu.Lock()
		h.traces = append(h.traces, step)
		h.mu.Unlock()
	}
	g.putState(GAMESTATE_CLOSING)
	g.saves.globalRent = true
	g.globalSaveMsg = [3]bool{true, true, true}
	h.q = dispatch.New(dispatch.Options{AfterTask: func() { h.after <- struct{}{} }})
	g.Attach(h.q)
	runDone := make(chan struct{})
	go func() {
		h.q.Run()
		close(runDone)
	}()
	t.Cleanup(func() {
		g.CloseWorldWriter()
		h.q.Shutdown()
		<-runDone
	})
	h.onQueue(func() {
		g.SetWorldSaveWriter(outcomeSaveWriter{outcome: outcome}, nil)
		g.SetHouseRentStore(idleHouseRent{})
		g.StartWorldWriter()
	})
	return h
}

func (h *preparedSave) onQueue(fn func()) {
	h.t.Helper()
	if !h.q.Post(fn) {
		h.t.Fatal("queue rejected the task")
	}
	h.waitTask()
}

func (h *preparedSave) waitTask() {
	h.t.Helper()
	select {
	case <-h.after:
	case <-time.After(10 * time.Second):
		h.t.Fatal("queue task did not finish")
	}
}

func (h *preparedSave) finishPreparedSave() {
	h.t.Helper()
	if !h.q.Post(func() { h.g.finishGlobalSave() }) {
		h.t.Fatal("queue rejected the global save")
	}
	h.waitTask()
	h.waitTask()
}

func (h *preparedSave) steps() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.traces))
	copy(out, h.traces)
	return out
}

func countSteps(steps []string, want string) int {
	n := 0
	for _, step := range steps {
		if step == want {
			n++
		}
	}
	return n
}

func (h *preparedSave) scheduledOnce() bool {
	n := 0
	for _, ev := range h.vs.evs {
		if ev.due-h.vs.now == preparedSaveDelay {
			n++
		}
	}
	return n == 1
}

func (h *preparedSave) holdIndex() (<-chan struct{}, func()) {
	h.t.Helper()
	entered := make(chan struct{}, 4)
	gate := make(chan struct{})
	var once sync.Once
	h.source.block = func() {
		entered <- struct{}{}
		<-gate
	}
	release := func() { once.Do(func() { close(gate) }) }
	h.t.Cleanup(release)
	return entered, release
}

func (h *preparedSave) wantReloadTail(catalogChanged bool) {
	h.t.Helper()
	if countSteps(h.steps(), "globalsave:reload") != 1 || !h.scheduledOnce() || len(h.vs.tasks) != 1 {
		h.t.Fatalf("continuation steps=%v events=%d tasks=%d", h.steps(), len(h.vs.evs), len(h.vs.tasks))
	}
	if h.g.saves.globalRent || h.g.saves.globalRentFailed || h.g.globalSaveMsg != [3]bool{} || h.g.curState() != GAMESTATE_CLOSING {
		h.t.Fatalf("rent=%v failed=%v msg=%v state=%v", h.g.saves.globalRent, h.g.saves.globalRentFailed, h.g.globalSaveMsg, h.g.curState())
	}
	if catalogChanged == (h.g.Monsters == h.sentinel) {
		h.t.Fatalf("catalog changed=%v pointer match=%v", catalogChanged, h.g.Monsters == h.sentinel)
	}
}

func TestPreparedGlobalSaveKeepsQueueMoving(t *testing.T) {
	h := newPreparedSave(t, persist.WorldSaveCommitted)
	entered, release := h.holdIndex()
	if !h.q.Post(func() { h.g.finishGlobalSave() }) {
		t.Fatal("queue rejected the global save")
	}
	h.waitTask()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("monster index was not read")
	}
	var during *datapack.Monsters
	var openedNormal, openedClosed bool
	h.onQueue(func() {
		during = h.g.Monsters
		openedNormal = h.g.setGameState(GAMESTATE_NORMAL)
		openedClosed = h.g.setGameState(GAMESTATE_CLOSED)
	})
	if during != h.sentinel || openedNormal || openedClosed || h.g.curState() != GAMESTATE_CLOSING {
		t.Fatalf("queue saw catalog %p normal=%v closed=%v state=%v", during, openedNormal, openedClosed, h.g.curState())
	}
	release()
	h.waitTask()
	shared := h.g.Monsters.Get("Shared")
	want := map[string]int{h.source.index: 1, h.source.monsterPath("shared.xml"): 1}
	if shared == nil || shared.Health != 5 || !maps.Equal(h.source.readCounts(), want) || h.source.shared != 2 || h.source.isolated != 0 {
		t.Fatalf("health=%v reads=%v shared=%d isolated=%d", shared, h.source.readCounts(), h.source.shared, h.source.isolated)
	}
	h.wantReloadTail(true)
}

func TestPreparedGlobalSaveDiscardsStaleResult(t *testing.T) {
	h := newPreparedSave(t, persist.WorldSaveCommitted)
	entered, release := h.holdIndex()
	if !h.q.Post(func() { h.g.finishGlobalSave() }) {
		t.Fatal("queue rejected the first global save")
	}
	h.waitTask()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first monster index was not read")
	}
	if !h.q.Post(func() { h.g.finishGlobalSave() }) {
		t.Fatal("queue rejected the second global save")
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("second monster index was not read")
	}
	h.waitTask()
	release()
	h.waitTask()
	h.waitTask()
	shared := h.g.Monsters.Get("Shared")
	want := map[string]int{h.source.index: 2, h.source.monsterPath("shared.xml"): 1}
	if shared == nil || shared.Health != 5 || !maps.Equal(h.source.readCounts(), want) || h.source.shared != 2 {
		t.Fatalf("health=%v reads=%v shared=%d", shared, h.source.readCounts(), h.source.shared)
	}
	h.wantReloadTail(true)
}

func TestPreparedGlobalSaveDiscardsShutdown(t *testing.T) {
	h := newPreparedSave(t, persist.WorldSaveCommitted)
	h.g.ShutdownHook = func() {}
	entered, release := h.holdIndex()
	if !h.q.Post(func() { h.g.finishGlobalSave() }) {
		t.Fatal("queue rejected the global save")
	}
	h.waitTask()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("monster index was not read")
	}
	h.onQueue(func() { h.g.setGameState(GAMESTATE_SHUTDOWN) })
	release()
	h.waitTask()
	if h.g.Monsters != h.sentinel || h.g.curState() != GAMESTATE_SHUTDOWN || h.g.globalSaveMsg != [3]bool{true, true, true} {
		t.Fatalf("catalog=%p state=%v msg=%v", h.g.Monsters, h.g.curState(), h.g.globalSaveMsg)
	}
	if countSteps(h.steps(), "globalsave:reload") != 0 || h.scheduledOnce() || !h.g.saves.globalRent {
		t.Fatalf("shutdown applied the save: steps=%v rent=%v", h.steps(), h.g.saves.globalRent)
	}
}

func TestPreparedGlobalSaveUsesFallback(t *testing.T) {
	tests := []struct {
		name           string
		prepare        func(h *preparedSave)
		catalogChanged bool
		check          func(t *testing.T, h *preparedSave)
	}{
		{
			name: "prepare error",
			prepare: func(h *preparedSave) {
				h.source.fail[h.source.index] = fs.ErrInvalid
			},
			check: func(t *testing.T, h *preparedSave) {
				t.Helper()
				if h.g.Monsters != h.sentinel || h.source.readCounts()[h.source.index] != 2 || h.source.shared != 2 {
					t.Fatalf("catalog=%p reads=%v shared=%d", h.g.Monsters, h.source.readCounts(), h.source.shared)
				}
			},
		},
		{
			name: "origin change",
			prepare: func(h *preparedSave) {
				h.source.swapAt = 2
				sharedPath := h.source.monsterPath("shared.xml")
				h.source.block = func() {
					h.source.mu.Lock()
					if h.source.reads[h.source.index] >= 2 {
						h.source.files[sharedPath] = `<monster name="Shared"><health now="9" max="9"/></monster>`
					}
					h.source.mu.Unlock()
				}
			},
			catalogChanged: true,
			check: func(t *testing.T, h *preparedSave) {
				t.Helper()
				shared := h.g.Monsters.Get("Shared")
				sharedPath := h.source.monsterPath("shared.xml")
				want := map[string]int{h.source.index: 2, sharedPath: 2}
				if shared == nil || shared.Health != 9 || !maps.Equal(h.source.readCounts(), want) || h.source.shared != 2 {
					t.Fatalf("health=%v reads=%v shared=%d", shared, h.source.readCounts(), h.source.shared)
				}
			},
		},
		{
			name: "no monster source",
			prepare: func(h *preparedSave) {
				h.g.Reloader = &legacyMonsters{}
			},
			catalogChanged: true,
			check: func(t *testing.T, h *preparedSave) {
				t.Helper()
				legacy := h.g.Reloader.(*legacyMonsters)
				if legacy.calls != 2 {
					t.Fatalf("catalog loader calls = %d", legacy.calls)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newPreparedSave(t, persist.WorldSaveCommitted)
			tc.prepare(h)
			h.finishPreparedSave()
			tc.check(t, h)
			h.wantReloadTail(tc.catalogChanged)
		})
	}
}

func TestPreparedGlobalSaveStaysClosedAfterFailedCommit(t *testing.T) {
	h := newPreparedSave(t, persist.WorldSaveRolledBack)
	h.finishPreparedSave()
	h.wantReloadTail(true)
	h.onQueue(func() { h.vs.drain() })
	h.waitTask()
	if h.g.curState() != GAMESTATE_CLOSED || h.g.saves.inFlight != nil || h.g.saves.reopenAfterClose || h.g.saves.closedOK {
		t.Fatalf("state=%v inFlight=%v reopen=%v closedOK=%v", h.g.curState(), h.g.saves.inFlight != nil, h.g.saves.reopenAfterClose, h.g.saves.closedOK)
	}
}

func TestPreparedGlobalSaveCancelsWhenShutdownStarts(t *testing.T) {
	cases := []struct {
		name  string
		start func(g *Game)
	}{
		{"shutdown persistence", func(g *Game) { g.BeginShutdownPersistence(func(error) {}) }},
		{"indeterminate save", func(g *Game) {
			g.reportSaveFailure(&saveJob{result: persist.WorldSaveResult{
				ID: 1, Outcome: persist.WorldSaveIndeterminate, Err: errors.New("injected world save result"),
			}})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runPreparedShutdownCancel(t, tc.start) })
	}
}

func runPreparedShutdownCancel(t *testing.T, start func(g *Game)) {
	synctest.Test(t, func(t *testing.T) {
		h := newPreparedSave(t, persist.WorldSaveCommitted)
		entered, release := h.holdIndex()
		if !h.q.Post(func() { h.g.finishGlobalSave() }) {
			t.Fatal("queue rejected the global save")
		}
		h.waitTask()
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("monster index was not read")
		}
		shutdownDone := make(chan struct{})
		var hadCancel, cancelLeft bool
		if !h.q.Post(func() {
			hadCancel = h.g.saves.monsterPrepCancel != nil
			start(h.g)
			cancelLeft = h.g.saves.monsterPrepCancel != nil
			close(shutdownDone)
		}) {
			t.Fatal("queue rejected shutdown")
		}
		<-shutdownDone
		release()
		synctest.Wait()
		if h.source.readCounts()[h.source.index] == 0 {
			t.Fatal("monster index read did not return")
		}
		func() {
			for {
				select {
				case <-h.after:
				default:
					return
				}
			}
		}()
		var shutdown, initial bool
		if !h.q.Post(func() {
			shutdown = h.g.curState() == GAMESTATE_SHUTDOWN
			initial = h.g.Monsters == h.sentinel
		}) {
			t.Fatal("queue rejected the probe")
		}
		h.waitTask()
		if !shutdown || !initial {
			t.Fatalf("shutdown=%v initialCatalog=%v", shutdown, initial)
		}
		if !hadCancel || cancelLeft || h.g.curState() != GAMESTATE_SHUTDOWN {
			t.Fatalf("hadCancel=%v left=%v state=%v", hadCancel, cancelLeft, h.g.curState())
		}
		if h.g.Monsters != h.sentinel || h.source.readCounts()[h.source.monsterPath("shared.xml")] != 0 {
			t.Fatalf("catalog=%p reads=%v", h.g.Monsters, h.source.readCounts())
		}
	})
}

type panicMonsters struct {
	*countingMonsters
}

func (panicMonsters) MonstersWithXML(datapack.XMLLoader) (*datapack.Monsters, bool) {
	panic("monster reload failed")
}

func TestPreparedGlobalSaveClearsHoldAfterReloadPanic(t *testing.T) {
	h := newPreparedSave(t, persist.WorldSaveCommitted)
	h.g.Reloader = panicMonsters{h.source}
	h.finishPreparedSave()
	if h.g.monsterXML != nil {
		t.Fatal("monster reload hold survived a panic")
	}
	var rent, failed, hold bool
	var isolated int
	h.onQueue(func() {
		rent = h.g.saves.globalRent
		failed = h.g.saves.globalRentFailed
		hold = h.g.monsterXML != nil
		h.g.reloadInfo(RELOAD_MONSTERS, 0)
		isolated = h.source.isolated
	})
	if rent || failed || hold {
		t.Fatalf("rent=%v failed=%v hold=%v", rent, failed, hold)
	}
	if isolated != 1 || h.g.monsterXML != nil {
		t.Fatalf("isolated=%d hold=%v", isolated, h.g.monsterXML != nil)
	}
}
