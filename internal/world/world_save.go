// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type saveRequest struct {
	shallow    bool
	accepted   time.Time
	sessionCut uint64
	finish     func(error)
}

type saveJob struct {
	done     chan struct{}
	result   persist.WorldSaveResult
	id       uint64
	request  saveRequest
	start    time.Time
	cut      time.Time
	snapshot time.Duration
	ready    time.Time
	format   persist.HouseItemsFormat
	restore  bool
	owners   savedOwners
	finish   func(error)
}

type worldTransferWriter interface {
	Transfer(context.Context, persist.TransferBatch) persist.WorldSaveResult
}

type worldSaveState struct {
	transfer         worldTransferWriter
	writer           persist.WorldSaveWriter
	sessionExecutor  persist.SessionWriteExecutor
	ordered          *orderedWorldWrites
	session          sessionWrites
	rentStore        persist.HouseRentStore
	rentRound        *rentRound
	rentPending      []rentRequest
	rentError        error
	globalRent       bool
	globalRentFailed bool
	luaBusy          func() bool
	active           atomic.Pointer[saveJob]
	metrics          atomic.Pointer[WorldSaveMetricsSnapshot]
	inFlight         *saveJob
	pending          *saveRequest
	sequence         uint64
	failure          error
	shuttingDown     bool
	// nativePending defers the Lua shutdown event, the exits and the rent to the final cut.
	nativePending    bool
	eventRan         bool
	rentPaid         bool
	closedOK         bool
	reopenAfterClose bool
	durable          durableState
}

// SetWorldSaveWriter sets the persistence writer used for world saves.
func (g *Game) SetWorldSaveWriter(writer persist.WorldSaveWriter, luaBusy func() bool) {
	g.saves.writer, g.saves.luaBusy = writer, luaBusy
	g.saves.sessionExecutor, _ = writer.(persist.SessionWriteExecutor)
}

// SetHouseRentStore sets the persistence store used by house rent operations.
func (g *Game) SetHouseRentStore(store persist.HouseRentStore) { g.saves.rentStore = store }

// WrapWorldSaveWriter lets the host decorate the writer, for instance to observe the saves.
func (g *Game) WrapWorldSaveWriter(wrap func(persist.WorldSaveWriter) persist.WorldSaveWriter) {
	if g.saves.writer != nil {
		g.saves.writer = wrap(g.saves.writer)
		if executor, ok := g.saves.writer.(persist.SessionWriteExecutor); ok {
			g.saves.sessionExecutor = executor
		}
	}
}

// WaitForWorldPersistence is safe for network SQL as well as queue callers.
func (g *Game) WaitForWorldPersistence() error {
	return g.WaitForWorldPersistenceContext(context.Background())
}

// WaitForWorldPersistenceContext also returns ctx.Err() when ctx ends during the wait.
func (g *Game) WaitForWorldPersistenceContext(ctx context.Context) error {
	for job := g.saves.active.Load(); job != nil; job = g.saves.active.Load() {
		select {
		case <-job.done:
		default:
			start := time.Now()
			select {
			case <-job.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			g.log.Debug("Waited for world persistence", "duration", time.Since(start))
		}
		if job.result.Outcome == persist.WorldSaveIndeterminate {
			return saveResultError(job.result)
		}
		if g.saves.active.Load() == job {
			break
		}
	}
	return ctx.Err()
}

func (g *Game) prepareTransfer() bool {
	if g.saves.ordered != nil {
		if job := g.saves.active.Load(); job != nil && !rentReady(job.done) {
			return false
		}
	}
	return !g.luaSaveBusy() && g.waitRent(func(*rentCommit) bool { return true }) && g.WaitForWorldPersistence() == nil
}

func (g *Game) luaSaveBusy() bool {
	return g.saves.luaBusy != nil && g.saves.luaBusy()
}

func (g *Game) houseItemsFormat() persist.HouseItemsFormat {
	if g.HouseRecords == nil {
		return persist.HouseItemsDisabled
	}
	if g.cfgBool(config.HouseStorage) {
		return persist.HouseItemsBinary
	}
	return persist.HouseItemsRelational
}

func (g *Game) transferHouseItems(h *House) persist.TransferHouseItems {
	items := persist.TransferHouseItems{Format: g.houseItemsFormat()}
	switch items.Format {
	case persist.HouseItemsBinary:
		items.HouseBlobs = g.appendHouseBlobs(nil, h)
	case persist.HouseItemsRelational:
		items.Tiles, items.TileItems = appendHouseRows(nil, nil, h)
	}
	return items
}

func (g *Game) saveOptions() persist.WorldSaveOptions {
	return persist.WorldSaveOptions{
		StoreDirection: g.cfgBool(config.StoreDirection), UseBlackSkull: g.cfgBool(config.UseBlackSkull),
		Blessings: g.cfgBool(config.Blessings), BlessingOnlyPremium: g.cfgBool(config.BlessingOnlyPremium),
		IngameGuildManagement: g.cfgBool(config.IngameGuildManagement), VIPListPerPlayer: g.cfgBool(config.ViplistPerPlayer),
		BlackSkullDeathHealth: g.cfgNum(config.BlackSkullDeathHealth), BlackSkullDeathMana: g.cfgNum(config.BlackSkullDeathMana),
	}
}

func (p *Player) transferRecord(preSave bool) persist.TransferPlayer {
	tp, _ := p.transferRecordWithout(preSave, nil)
	return tp
}

func (p *Player) transferRecordWithout(preSave bool, deed *Item) (persist.TransferPlayer, bool) {
	rec, ok := tradeRecord(p, deed)
	if !preSave {
		rec.LoginPos = p.Position()
	}
	rec.RequireItemSave = true
	return persist.TransferPlayer{Record: rec, PreSave: preSave}, ok
}

// preSaveVitals restores the health and mana of a dead player as the stored pre-save does,
// so the record and the live player agree once the save commits.
func (p *Player) preSaveVitals(rec *persist.PlayerRecord) {
	if rec.Health > 0 {
		return
	}
	if rec.Skull == enums.SKULL_BLACK {
		rec.Health, rec.Mana = p.g.cfgNum(config.BlackSkullDeathHealth), p.g.cfgNum(config.BlackSkullDeathMana)
		return
	}
	rec.Health, rec.Mana = rec.HealthMax, rec.ManaMax
}

func (g *Game) nextSaveID() uint64 {
	g.saves.sequence++
	return g.saves.sequence
}

func (g *Game) commitTransfer(batch persist.TransferBatch) persist.WorldSaveOutcome {
	return g.commitTransferResult(batch).Outcome
}

func (g *Game) commitTransferResult(batch persist.TransferBatch) persist.WorldSaveResult {
	writer := g.saves.transfer
	if g.saves.writer != nil {
		writer = g.saves.writer
	}
	if writer == nil {
		return persist.WorldSaveResult{Outcome: persist.WorldSaveRolledBack}
	}
	batch.ID, batch.WorldID, batch.Options = g.nextSaveID(), g.cfgNum(config.WorldId), g.saveOptions()
	for _, player := range batch.Players {
		g.admissionWrote(player.Record.GUID)
		g.admissionWroteAccount(player.Record.AccountID)
	}
	job := &saveJob{done: make(chan struct{})}
	g.saves.active.Store(job)
	job.result = writer.Transfer(context.Background(), batch)
	close(job.done)
	if job.result.Outcome != persist.WorldSaveIndeterminate {
		g.saves.active.CompareAndSwap(job, nil)
	}
	if job.result.Outcome != persist.WorldSaveCommitted {
		g.reportSaveFailure(job)
	}
	return job.result
}

func saveResultError(result persist.WorldSaveResult) error {
	if result.Err == nil {
		return fmt.Errorf("world save %d at %s: %s", result.ID, result.Stage, result.Outcome)
	}
	return fmt.Errorf("world save %d at %s (%s): %w", result.ID, result.Stage, result.Outcome, result.Err)
}

func logSaveFailure(log *slog.Logger, result persist.WorldSaveResult) {
	log.Error("World persistence failed", "error", saveResultError(result), "operation", result.OperationID,
		"previous_operation", result.PreviousOperationID, "cleanup_error", result.CleanupErr)
}

// sessionFailureLogger reports from the writer goroutine through the ordered session log.
func (g *Game) sessionFailureLogger() func(persist.WorldSaveResult) {
	logger, session := g.log, &g.saves.session.log
	return func(result persist.WorldSaveResult) {
		session.write(func() { logSaveFailure(logger, result) })
	}
}

func (g *Game) reportSaveFailure(job *saveJob) {
	err := saveResultError(job.result)
	logSaveFailure(g.log, job.result)
	if job.result.Outcome == persist.WorldSaveIndeterminate {
		g.saves.active.Store(job)
		g.saves.failure = err
		pending := g.saves.pending
		g.saves.pending = nil
		g.putState(GAMESTATE_SHUTDOWN)
		if pending != nil && pending.finish != nil {
			pending.finish(err)
		}
		if !g.saves.shuttingDown && g.ShutdownHook != nil {
			g.postTask(g.ShutdownHook)
		}
	}
}

func (g *Game) snapshotWorld(shallow bool) (persist.WorldSaveBatch, savedOwners) {
	batch := persist.WorldSaveBatch{
		ID: g.nextSaveID(), WorldID: g.cfgNum(config.WorldId), Shallow: shallow,
		Options: g.saveOptions(), HouseItems: g.houseItemsFormat(),
	}
	d := &g.saves.durable
	owners := savedOwners{epoch: d.links.epoch, orphanEpoch: d.links.epoch, keys: make(map[durableKey]bool)}
	players := g.OnlinePlayers()
	playerSlots := make(map[uint32]int, len(players))
	for _, p := range players {
		p.loginPos = p.Position()
		slot, found := playerSlots[p.guid]
		if found && batch.Players[slot].Saving && !p.IsSaving() {
			batch.Players[slot].LastLogin = p.lastLogin
			batch.Players[slot].LastIP = p.ip
			continue
		}
		rec := p.toRecord()
		rec.Wars = nil
		rec.Spells = slices.Clone(rec.Spells)
		if d.needsItemSave(durableKey{id: p.guid}) {
			rec.Mode, rec.RequireItemSave = persist.PlayerSaveFull, true
		}
		// OnlinePlayers is ordered by creature ID, so the last eligible session wins.
		items := playerWroteItems(rec, shallow)
		if found {
			batch.Players[slot] = rec
			owners.keys[durableKey{id: p.guid}] = items
			continue
		}
		playerSlots[p.guid] = len(batch.Players)
		batch.Players = append(batch.Players, rec)
		owners.keys[durableKey{id: p.guid}] = items
	}
	var orphans []persist.PlayerRecord
	for _, guid := range slices.Sorted(maps.Keys(d.orphans)) {
		// A live session already occupies this GUID. A second row is a duplicate.
		if _, found := playerSlots[guid]; found {
			continue
		}
		rec := d.orphans[guid].tp.Record
		orphans = append(orphans, rec)
		owners.keys[durableKey{id: guid}] = playerWroteItems(rec, shallow)
	}
	// Online sessions write the account-wide VIP list after retained snapshots.
	batch.Players = slices.Insert(batch.Players, 0, orphans...)
	g.traceStep("save:players")
	if batch.HouseItems != persist.HouseItemsDisabled {
		for _, id := range g.Houses.IDs() {
			h := g.Houses.Get(id, false)
			if h.quarantined {
				batch.PreserveHouses = append(batch.PreserveHouses, persist.PreservedHouse{ID: h.id, Positions: h.tilePositions()})
				continue
			}
			owners.keys[durableKey{house: true, id: h.id}] = true
			if len(h.legacyTiles) != 0 {
				owners.legacy = append(owners.legacy, h)
			}
			if !h.pending {
				batch.Houses = append(batch.Houses, h.record())
			}
			if batch.HouseItems == persist.HouseItemsBinary {
				batch.HouseBlobs = g.appendHouseBlobs(batch.HouseBlobs, h)
			} else {
				batch.Tiles, batch.TileItems = appendHouseRows(batch.Tiles, batch.TileItems, h)
			}
		}
	}
	g.traceStep("save:map")
	if scripts, ok := g.Scripts.(interface {
		SnapshotGlobalStorage() (map[persist.StorageKey]string, bool)
	}); ok {
		batch.GlobalStorage, batch.GlobalsSaved = scripts.SnapshotGlobalStorage()
	}
	return batch, owners
}

// savedOwners is what a global save covers, to settle the durable links once it commits.
type savedOwners struct {
	epoch       uint64
	orphanEpoch uint64
	keys        map[durableKey]bool
	legacy      []*House
}

func (g *Game) settleSaved(o savedOwners, format persist.HouseItemsFormat) {
	g.settleDurable(o.keys, o.epoch, o.orphanEpoch)
	if format == persist.HouseItemsRelational {
		for _, h := range o.legacy {
			h.legacyTiles = nil
		}
	}
}

// tilePositions lists the house tiles in a fixed order.
func (h *House) tilePositions() []position.Position {
	out := make([]position.Position, 0, len(h.tiles))
	for _, t := range h.tiles {
		out = append(out, t.pos)
	}
	slices.SortFunc(out, func(a, b position.Position) int {
		return cmp.Or(cmp.Compare(a.Z, b.Z), cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X))
	})
	return slices.Compact(out)
}

func (g *Game) startWorldSave(request saveRequest) *saveJob {
	g.log.Info("> Saving server...")
	job := &saveJob{done: make(chan struct{}), request: request, start: time.Now(), restore: g.curState() == GAMESTATE_NORMAL}
	if job.restore {
		g.setGameState(GAMESTATE_MAINTAIN)
	}
	job.cut = time.Now()
	batch, owners := g.snapshotWorld(request.shallow)
	job.snapshot = time.Since(job.cut)
	for _, player := range batch.Players {
		g.admissionWrote(player.GUID)
		g.admissionWroteAccount(player.AccountID)
	}
	job.id, job.format, job.owners = batch.ID, batch.HouseItems, owners
	g.saves.inFlight = job
	g.saves.active.Store(job)
	g.submitWorldWrite(job, batch.ID, batch, func() {
		if g.saves.inFlight == job {
			_ = g.finishWorldSave(job, true)
		}
	})
	return job
}

func (g *Game) finishWorldSave(job *saveJob, usePending bool) error {
	<-job.done
	g.saves.inFlight = nil
	if job.result.Outcome != persist.WorldSaveIndeterminate {
		g.saves.active.CompareAndSwap(job, nil)
	}
	var err error
	if job.result.Outcome == persist.WorldSaveCommitted {
		g.settleSaved(job.owners, job.format)
		format := "relational"
		if job.format == persist.HouseItemsBinary {
			format = "binary"
		}
		g.log.Info(fmt.Sprintf("> SAVE: Complete in %s seconds using %s house storage.",
			formatSeconds(time.Since(job.start).Milliseconds()), format))
	} else {
		err = saveResultError(job.result)
		g.reportSaveFailure(job)
		if n := len(g.saves.durable.orphans); n != 0 {
			g.log.Warn("World save did not settle orphaned players", "count", n)
		}
	}
	published := time.Now()
	timings := worldSaveTimings{
		saveTotal:       published.Sub(job.request.accepted),
		saveCutWait:     job.cut.Sub(job.request.accepted),
		saveSnapshot:    job.snapshot,
		savePublication: published.Sub(job.ready),
	}
	g.recordWorldSave(job, timings)
	g.logWorldSave(job, timings)
	restore := job.restore && g.curState() == GAMESTATE_MAINTAIN
	if usePending {
		g.pumpSessionWrites()
	}
	if restore {
		if next := g.saves.inFlight; next != nil {
			next.restore = true
		} else {
			g.setGameState(GAMESTATE_NORMAL)
		}
	}
	if r := g.saves.rentRound; r != nil && r.next != nil && g.queue != nil {
		g.queue.PostCompletion(func() { g.runRent(r, false) })
	}
	g.wakeAdmissions()
	if job.finish != nil {
		job.finish(err)
	}
	if job.request.finish != nil {
		job.request.finish(err)
	}
	return err
}

func (g *Game) logWorldSave(job *saveJob, timings worldSaveTimings) {
	kind := "full"
	if job.request.shallow {
		kind = "shallow"
	}
	format := "disabled"
	switch job.format {
	case persist.HouseItemsBinary:
		format = "binary"
	case persist.HouseItemsRelational:
		format = "relational"
	}
	result := job.result
	attrs := []slog.Attr{
		slog.Uint64("save_id", job.id), slog.String("type", kind), slog.String("house_storage", format),
		slog.String("stage", string(result.Stage)), slog.String("outcome", string(result.Outcome)),
		slog.Int("attempts", result.Attempts), slog.String("operation", result.OperationID),
		slog.String("previous_operation", result.PreviousOperationID),
		slog.Int64("total_ns", timings[saveTotal].Nanoseconds()),
		slog.Int64("cut_wait_ns", timings[saveCutWait].Nanoseconds()),
		slog.Int64("snapshot_ns", timings[saveSnapshot].Nanoseconds()),
		slog.Int64("publication_ns", timings[savePublication].Nanoseconds()),
		slog.Int("players", result.Workload.Players), slog.Int("houses", result.Workload.Houses),
		slog.Int("house_blobs", result.Workload.HouseBlobs), slog.Int64("blob_bytes", result.Workload.BlobBytes),
	}
	for phase, measurement := range result.Timings {
		name := persist.WorldSavePhase(phase).String()
		attrs = append(attrs, slog.Int(name+"_runs", measurement.Runs))
		if measurement.Runs != 0 {
			attrs = append(attrs, slog.Int64(name+"_ns", measurement.Duration.Nanoseconds()))
		}
	}
	g.log.LogAttrs(context.Background(), slog.LevelInfo, "World save diagnostics", attrs...)
}

func (g *Game) requestWorldSave(shallow bool) {
	g.requestWorldSaveThen(shallow, nil)
}

func (g *Game) requestWorldSaveThen(shallow bool, finish func(error)) {
	if g.acceptWorldSave(shallow, finish) {
		g.startPendingWorldSave()
	}
}

func (g *Game) acceptWorldSave(shallow bool, finish func(error)) bool {
	if g.saves.failure != nil || g.saves.shuttingDown || g.curState() == GAMESTATE_SHUTDOWN {
		if finish != nil {
			finish(errors.Join(g.saves.failure, errors.New("server is shutting down")))
		}
		return false
	}
	request := g.mergePendingSave(saveRequest{shallow: shallow, accepted: time.Now(), sessionCut: g.nextSessionOrder(), finish: finish})
	g.saves.pending = &request
	return true
}

func (g *Game) startPendingWorldSave() bool {
	request := g.saves.pending
	if request == nil || g.saves.failure != nil ||
		g.saves.inFlight != nil || g.saves.session.inFlight != nil || g.sessionWritesBefore(request.sessionCut) ||
		g.rentReserved() || g.luaSaveBusy() {
		return false
	}
	if r := g.saves.rentRound; r != nil && r.order < request.sessionCut {
		return false
	}
	g.saves.pending = nil
	job := g.startWorldSave(*request)
	if g.queue == nil {
		_ = g.finishWorldSave(job, false)
	}
	return true
}

// LuaPersistenceReleased notifies the game that Lua has released its persistence lease.
func (g *Game) LuaPersistenceReleased() {
	if g.saves.ordered != nil {
		g.queue.PostCompletion(g.pumpSessionWrites)
		g.wakeAdmissions()
		return
	}
	if r := g.saves.rentRound; r != nil {
		g.postTask(func() { g.runRent(r, false) })
	}
	if g.saves.pending != nil && g.saves.inFlight == nil && !g.luaSaveBusy() {
		// Run after the outer script environment has finished publishing its effects.
		g.postTask(func() {
			if g.saves.pending != nil {
				g.requestWorldSave(g.saves.pending.shallow)
			}
		})
	}
	g.wakeAdmissions()
}

func (g *Game) saveWorldNow(shallow bool) error {
	return g.saveWorldAt(saveRequest{shallow: shallow, accepted: time.Now()})
}

func (g *Game) mergePendingSave(request saveRequest) saveRequest {
	if pending := g.saves.pending; pending != nil {
		request.shallow = request.shallow && pending.shallow
		if pending.finish != nil {
			finish := request.finish
			request.finish = func(err error) {
				pending.finish(err)
				if finish != nil {
					finish(err)
				}
			}
		}
		if pending.accepted.Before(request.accepted) {
			request.accepted = pending.accepted
		}
		request.sessionCut = max(request.sessionCut, pending.sessionCut)
	}
	return request
}

func (g *Game) saveWorldAt(request saveRequest) error {
	g.waitRent(func(*rentCommit) bool { return true })
	if g.saves.inFlight != nil {
		_ = g.finishWorldSave(g.saves.inFlight, false)
	}
	if g.saves.failure != nil {
		return g.saves.failure
	}
	if g.luaSaveBusy() {
		return errors.New("world save blocked by an open Lua transaction")
	}
	request = g.mergePendingSave(request)
	g.saves.pending = nil
	return g.finishWorldSave(g.startWorldSave(request), false)
}

// ShutdownPersistence runs the final cut. Every call stores the world again and returns that
// result; only the shutdown event and the rent run once.
func (g *Game) ShutdownPersistence(native bool) error {
	request := g.mergePendingSave(saveRequest{accepted: time.Now()})
	native = native || g.saves.nativePending
	g.saves.shuttingDown = true
	g.saves.globalRent = false
	g.saves.pending = nil
	g.putState(GAMESTATE_SHUTDOWN)
	g.stopGlobalEvents()
	var rentErr error
	if g.saves.rentRound != nil {
		rentErr = g.drainRent()
	}
	if g.saves.inFlight != nil {
		_ = g.finishWorldSave(g.saves.inFlight, false)
	}
	if g.saves.failure != nil {
		return g.saves.failure
	}
	if native && !g.saves.eventRan {
		g.saves.eventRan = true
		if g.Scripts != nil {
			g.Scripts.GlobalShutdown()
		}
		g.traceStep("shutdown:event")
	}
	err := g.ShutdownPlayers()
	if native && !g.saves.rentPaid {
		g.saves.rentPaid = true
		g.traceStep("shutdown:kick")
		if g.saves.rentStore == nil {
			g.payHouses()
		} else {
			g.startRent(nil)
			rentErr = errors.Join(rentErr, g.drainRent())
			if g.saves.failure != nil {
				return errors.Join(err, rentErr, g.saves.failure)
			}
		}
		g.traceStep("shutdown:payHouses")
	}
	if g.saves.writer != nil {
		// The cut stores the players whose logout save failed, so only its own result counts.
		if saveErr := g.saveWorldAt(request); saveErr == nil {
			err = nil
		} else {
			err = errors.Join(err, saveErr)
		}
	} else if native {
		g.saveGameState(false)
	}
	if native {
		g.traceStep("shutdown:save")
	}
	return errors.Join(err, rentErr)
}

// stopGlobalEvents drops the script timers that could still change the stored state.
func (g *Game) stopGlobalEvents() {
	g.stopEvent(g.globalThink)
	g.stopEvent(g.globalTimer)
	g.globalThink, g.globalTimer = 0, 0
}
