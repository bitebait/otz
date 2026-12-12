// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/position"
)

// The caller must keep its write reservation through reconciliation and stop
// admitting writes if the outcome is indeterminate.
type WorldSaveWriter interface {
	SaveWorld(context.Context, WorldSaveBatch) WorldSaveResult
	Transfer(context.Context, TransferBatch) WorldSaveResult
}

// HouseItemsFormat selects whether and how a save replaces persisted house items.
type HouseItemsFormat uint8

const (
	HouseItemsDisabled HouseItemsFormat = iota
	HouseItemsRelational
	HouseItemsBinary
)

// WorldSaveOptions contains only the configuration used to write player records.
type WorldSaveOptions struct {
	StoreDirection        bool
	UseBlackSkull         bool
	Blessings             bool
	BlessingOnlyPremium   bool
	IngameGuildManagement bool
	VIPListPerPlayer      bool
	BlackSkullDeathHealth int32
	BlackSkullDeathMana   int32
}

func (o WorldSaveOptions) config(world int32) Config {
	return Config{WorldID: world, StoreDirection: o.StoreDirection, UseBlackSkull: o.UseBlackSkull,
		Blessings: o.Blessings, BlessingOnlyPremium: o.BlessingOnlyPremium,
		IngameGuildManagement: o.IngameGuildManagement, VIPListPerPlayer: o.VIPListPerPlayer,
		BlackSkullDeathHealth: o.BlackSkullDeathHealth, BlackSkullDeathMana: o.BlackSkullDeathMana}
}

// PreservedHouse names a house whose durable rows a world save must leave
// untouched. Positions lists every tile position of the house; relational rows
// without an owner at those positions are kept for the house's later load.
type PreservedHouse struct {
	ID        uint32
	Positions []position.Position
}

// WorldSaveBatch owns its snapshots and their nested data until SaveWorld returns.
// A player-only operation can use the same marker with no houses or globals.
type WorldSaveBatch struct {
	ID               uint64
	WorldID          int32
	Shallow          bool
	Options          WorldSaveOptions
	Players          []PlayerRecord
	Houses           []HouseRecord
	PreserveHouses   []PreservedHouse
	HouseItems       HouseItemsFormat
	Tiles            []TileRow
	TileItems        []TileItemRow
	HouseBlobs       []HouseBlob
	HouseItemUpdates *HouseItemUpdates
	GlobalsSaved     bool
	GlobalStorage    map[StorageKey]string
}

// WorldSaveOutcome distinguishes a confirmed commit, a rollback, and an unconfirmed result.
type WorldSaveOutcome string

const (
	WorldSaveCommitted     WorldSaveOutcome = "committed"
	WorldSaveRolledBack    WorldSaveOutcome = "rolledBack"
	WorldSaveIndeterminate WorldSaveOutcome = "indeterminate"
)

// WorldSaveStage identifies the step reached by a write attempt for diagnosing failures.
type WorldSaveStage string

const (
	WorldSaveValidate WorldSaveStage = "validate"
	WorldSaveLease    WorldSaveStage = "lease"
	WorldSaveBegin    WorldSaveStage = "begin"
	WorldSaveMarker   WorldSaveStage = "marker"
	WorldSavePlayers  WorldSaveStage = "players"
	WorldSaveHouses   WorldSaveStage = "houses"
	WorldSaveItems    WorldSaveStage = "houseItems"
	WorldSaveGlobals  WorldSaveStage = "globals"
	WorldSavePresence WorldSaveStage = "presence"
	WorldSaveRecord   WorldSaveStage = "record"
	WorldSaveCommit   WorldSaveStage = "commit"
)

// WorldSaveResult reports the outcome, affected stage, and evidence used to reconcile a commit error.
type WorldSaveResult struct {
	ID                  uint64
	Outcome             WorldSaveOutcome
	Stage               WorldSaveStage
	Err                 error // May retain a COMMIT error even if reconciliation confirms success.
	CleanupErr          error
	Attempts            int
	OperationID         string
	PreviousOperationID string
	Timings             WorldSaveTimings
	Workload            WorldSaveWorkload
}

type worldSaveWriter struct {
	db     db.ContextSource
	schema storeSchema
	cfg    Config
}

// WorldSaveStore is the full surface of the SQL writer.
type WorldSaveStore interface {
	WorldSaveWriter
	HouseRentStore
}

// NewWorldSaveWriter detects the database schema used by coordinated world, transfer, and rent writes.
func NewWorldSaveWriter(d db.ContextSource, cfg Config) WorldSaveStore {
	return &worldSaveWriter{db: d, schema: detectSchema(d, cfg), cfg: cfg}
}

const legacyTileStoreMarker = -1

// SaveWorld commits the world snapshot with a marker so uncertain commits can be reconciled.
func (w *worldSaveWriter) SaveWorld(ctx context.Context, batch WorldSaveBatch) WorldSaveResult {
	globals := worldStoragePlan{save: batch.GlobalsSaved, entries: storageEntries(batch.GlobalStorage)}
	storage := worldSaveStorage{players: batch.Players, shallow: batch.Shallow, globals: globals}
	result := w.commitBatch(ctx, worldSaveOperation{
		id: batch.ID, world: batch.WorldID, tables: w.writeTables(batch),
		validate:        func() error { return batch.validate(w.schema.tileStore) },
		legacyTileStore: w.writesLegacyTileStore(batch.writtenHouseItems()),
		storage:         &storage,
		write: func(tx db.Tx, timing *WorldSaveTimings) (WorldSaveStage, error) {
			return w.writeBatch(tx, batch, &storage, timing)
		},
	})
	result.Workload = batch.Workload()
	return result
}

// Workload counts a snapshot's input, including on failure before acquisition.
func (batch WorldSaveBatch) Workload() WorldSaveWorkload {
	workload := WorldSaveWorkload{Players: len(batch.Players), Houses: len(batch.Houses)}
	if batch.HouseItemUpdates == nil {
		workload.addHouseBlobs(batch.HouseBlobs)
	} else {
		workload.HouseItemUpdates = len(batch.HouseItemUpdates.Houses)
		for _, house := range batch.HouseItemUpdates.Houses {
			workload.addHouseBlobs(house.Items.HouseBlobs)
		}
	}
	return workload
}

// Transfer writes the changes for house transfers and settled auctions in one transaction.
func (w *worldSaveWriter) Transfer(ctx context.Context, batch TransferBatch) WorldSaveResult {
	legacyTileStore := false
	for _, house := range batch.Houses {
		legacyTileStore = legacyTileStore || w.writesLegacyTileStore(house.Items.Format)
	}
	storage := worldSaveStorage{players: batch.saveRecords()}
	return w.commitBatch(ctx, worldSaveOperation{
		id: batch.ID, world: batch.WorldID, tables: w.transferTables(batch),
		legacyTileStore: legacyTileStore,
		validate:        func() error { return batch.validate(w.schema.tileStore) },
		storage:         &storage,
		write: func(tx db.Tx, timing *WorldSaveTimings) (WorldSaveStage, error) {
			return w.writeTransfer(tx, batch, &storage, timing)
		},
	})
}

func (w *worldSaveWriter) writesLegacyTileStore(format HouseItemsFormat) bool {
	return format == HouseItemsBinary && w.schema.tileStore && !w.schema.tileStoreWorld
}

type worldSaveOperation struct {
	id              uint64
	world           int32
	legacyTileStore bool
	readCommitted   bool
	validate        func() error
	tables          []string
	storage         *worldSaveStorage
	write           func(db.Tx, *WorldSaveTimings) (WorldSaveStage, error)
}

type worldStoragePlan struct {
	save    bool
	entries []StorageEntry
}

type worldSaveStorage struct {
	players []PlayerRecord
	shallow bool
	globals worldStoragePlan
	changes storageChanges
}

// byGUID returns player indexes in ascending GUID order, the global lock order
// shared by every writer, whatever order the caller listed the players in.
func byGUID(players []PlayerRecord) []int {
	order := make([]int, len(players))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(players[a].GUID, players[b].GUID) })
	return order
}

func (s *worldSaveStorage) owners(world int32) []storageOwner {
	owners := make([]storageOwner, 0, len(s.players)+1)
	if s.globals.save {
		owners = append(owners, storageOwner{id: int64(world)})
	}
	for _, i := range byGUID(s.players) {
		owners = append(owners, storageOwner{player: true, id: int64(s.players[i].GUID)})
	}
	return owners
}

func (s *worldSaveStorage) reconciles(schema storeSchema, world int32) bool {
	if s.globals.save && schema.globalKey.reconcileAuxiliary(int64(world), s.globals.entries) {
		return true
	}
	for i := range s.players {
		p := &s.players[i]
		if playerSaveModeFor(p, true, s.shallow) == playerSaveFull &&
			schema.playerKey.reconcileAuxiliary(int64(p.GUID), p.Storage) {
			return true
		}
	}
	return false
}

func (w *worldSaveWriter) commitBatch(ctx context.Context, op worldSaveOperation) (result WorldSaveResult) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var timing WorldSaveTimings
	defer func() { result.Timings = timing }()
	result = WorldSaveResult{ID: op.id, Outcome: WorldSaveRolledBack, Stage: WorldSaveValidate}
	validated := timing.start(SavePhaseValidate)
	if op.world < 0 {
		validated()
		result.Err = errors.New("world ID must be nonnegative")
		return result
	}
	result.Err = op.validate()
	validated()
	if result.Err != nil {
		return result
	}
	coordinator := w.schema.playerKey.coordinator
	if op.storage != nil {
		owners := op.storage.owners(op.world)
		if result.Err = coordinator.lock(ctx, owners); result.Err != nil {
			return result
		}
		defer coordinator.unlock(owners)
		if op.storage.globals.save {
			if result.Err = w.schema.globalKey.checkSnapshot(op.storage.globals.entries); result.Err != nil {
				result.Stage = WorldSaveGlobals
				return result
			}
		}
		op.readCommitted = w.db.Engine() == db.EngineMySQL && op.storage.reconciles(w.schema, op.world)
	}
	result.OperationID = rand.Text()
	delays := [...]time.Duration{50 * time.Millisecond, 200 * time.Millisecond}
	for {
		result = w.saveAttempt(ctx, op, result.OperationID, result.Attempts+1, &timing)
		if op.storage != nil {
			outcome := result.Outcome
			if outcome == WorldSaveRolledBack && result.CleanupErr != nil {
				outcome = WorldSaveIndeterminate
			}
			op.storage.changes.finish(coordinator, outcome)
			op.storage.changes = op.storage.changes[:0]
		}
		if result.Outcome != WorldSaveRolledBack || result.CleanupErr != nil ||
			!db.IsWriteContention(result.Err) || result.Attempts > len(delays) {
			return result
		}
		waited := timing.start(SavePhaseBackoff)
		err := waitWorldSave(ctx, delays[result.Attempts-1])
		waited()
		if err != nil {
			result.CleanupErr = err
			return result
		}
	}
}

func (b WorldSaveBatch) validate(tileStore bool) error {
	guids := make(map[uint32]struct{}, len(b.Players))
	for i := range b.Players {
		p := &b.Players[i]
		if _, found := guids[p.GUID]; found {
			return fmt.Errorf("duplicate player GUID %d", p.GUID)
		}
		guids[p.GUID] = struct{}{}
		if err := validatePlayerSave(p, b.Shallow); err != nil {
			return err
		}
	}
	if err := b.validatePreserved(); err != nil {
		return err
	}
	if b.HouseItemUpdates != nil {
		return b.validateHouseItemUpdates(tileStore)
	}
	return validateHouseItems(b.HouseItems, b.Tiles, b.TileItems, b.HouseBlobs)
}

func (b WorldSaveBatch) validatePreserved() error {
	preserved := make(map[uint32]struct{}, len(b.PreserveHouses))
	for _, house := range b.PreserveHouses {
		if house.ID == 0 {
			return errors.New("preserved house ID must be nonzero")
		}
		if _, found := preserved[house.ID]; found {
			return fmt.Errorf("duplicate preserved house %d", house.ID)
		}
		preserved[house.ID] = struct{}{}
		if b.HouseItems == HouseItemsRelational && len(house.Positions) == 0 {
			return fmt.Errorf("preserved house %d has no tile positions", house.ID)
		}
	}
	for _, tile := range b.Tiles {
		if _, found := preserved[tile.HouseID]; found {
			return fmt.Errorf("preserved house %d has tiles in the save", tile.HouseID)
		}
	}
	for _, blob := range b.HouseBlobs {
		if _, found := preserved[blob.HouseID]; found {
			return fmt.Errorf("preserved house %d has a blob in the save", blob.HouseID)
		}
	}
	return nil
}

func validatePlayerSave(p *PlayerRecord, shallow bool) error {
	if p.Mode > PlayerSaveShallow {
		return fmt.Errorf("player %d uses unknown save mode %d", p.GUID, p.Mode)
	}
	if p.RequireItemSave && playerSaveModeFor(p, true, shallow) != playerSaveFull {
		return fmt.Errorf("player %d requires a full item save", p.GUID)
	}
	return nil
}

func validateHouseItems(format HouseItemsFormat, tiles []TileRow, items []TileItemRow, blobs []HouseBlob) error {
	switch format {
	case HouseItemsDisabled, HouseItemsBinary:
		if len(tiles) != 0 || len(items) != 0 || format == HouseItemsDisabled && len(blobs) != 0 {
			return errors.New("house items do not match the save format")
		}
	case HouseItemsRelational:
		if len(blobs) != 0 {
			return errors.New("house blobs do not match relational save format")
		}
		tileIDs := make(map[uint32]struct{}, len(tiles))
		for _, tile := range tiles {
			if tile.HouseID == 0 {
				return fmt.Errorf("tile %d has no house", tile.ID)
			}
			if _, found := tileIDs[tile.ID]; found {
				return fmt.Errorf("duplicate tile ID %d", tile.ID)
			}
			tileIDs[tile.ID] = struct{}{}
		}
		for _, item := range items {
			if _, found := tileIDs[item.TileID]; !found {
				return fmt.Errorf("item refers to missing tile %d", item.TileID)
			}
		}
	default:
		return fmt.Errorf("unknown house items format %d", format)
	}
	return nil
}

func (w *worldSaveWriter) saveAttempt(ctx context.Context, op worldSaveOperation, operation string, attempt int, timing *WorldSaveTimings) WorldSaveResult {
	result := WorldSaveResult{ID: op.id, OperationID: operation, Attempts: attempt,
		Outcome: WorldSaveRolledBack, Stage: WorldSaveBegin}
	beginCtx := ctx
	if op.readCommitted {
		beginCtx = db.ReadCommittedWriteContext(ctx)
	}
	tx, err := w.beginMeasured(beginCtx, timing)
	if err != nil {
		result.Err = err
		return result
	}
	defer func() { _ = tx.Rollback() }()
	result.Stage, result.Err = WorldSaveValidate, checkWorldSaveDurability(tx, op.tables, timing)
	if result.Err == nil && op.legacyTileStore && tx.Engine() == db.EngineMySQL {
		// Lock the shared legacy store before any per-world marker.
		result.Stage = WorldSaveMarker
		locked := timing.start(SavePhaseLegacyMarker)
		_, result.Err = lockWorldSaveMarker(tx, legacyTileStoreMarker)
		locked()
	}
	if result.Err == nil {
		result.Stage = WorldSaveMarker
		locked := timing.start(SavePhaseMarker)
		result.PreviousOperationID, result.Err = lockWorldSaveMarker(tx, op.world)
		locked()
	}
	if result.Err == nil {
		result.Stage, result.Err = op.write(tx, timing)
	}
	if result.Err == nil {
		result.Stage = WorldSaveMarker
		updatedMarker := timing.start(SavePhaseMarkerUpdate)
		var updated db.ExecResult
		updated, result.Err = tx.Exec("UPDATE `world_save_commits` SET `operation_id` = ? WHERE `world_id` = ?", operation, op.world)
		updatedMarker()
		if result.Err == nil && updated.RowsAffected() != 1 {
			result.Err = errors.New("world save marker update did not affect one row")
		}
	}
	if result.Err == nil {
		result.Stage, result.Err = WorldSaveCommit, ctx.Err()
	}
	if result.Err != nil {
		rolledBack := timing.start(SavePhaseRollback)
		result.CleanupErr = tx.Rollback()
		rolledBack()
		return result
	}
	cleaned, err := commitMeasured(tx, timing)
	result.Err = err
	if result.Err == nil {
		result.Outcome = WorldSaveCommitted
		return result
	}
	var rollbackErr error
	if !cleaned {
		rolledBack := timing.start(SavePhaseRollback)
		rollbackErr = tx.Rollback()
		rolledBack()
	}
	reconciled := timing.start(SavePhaseReconcile)
	result.Outcome, result.CleanupErr = w.reconcile(ctx, op.world, operation, result.PreviousOperationID)
	reconciled()
	result.CleanupErr = errors.Join(rollbackErr, result.CleanupErr)
	return result
}

func lockWorldSaveMarker(tx db.Tx, world int32) (string, error) {
	insert := "INSERT INTO `world_save_commits` (`world_id`, `operation_id`) VALUES (?, '')"
	read := "SELECT `operation_id` FROM `world_save_commits` WHERE `world_id` = ?"
	if tx.Engine() == db.EngineMySQL {
		insert += " ON DUPLICATE KEY UPDATE `world_id` = `world_id`"
		read += " FOR UPDATE"
	} else {
		insert += " ON CONFLICT (`world_id`) DO NOTHING"
	}
	if _, err := tx.Exec(insert, world); err != nil {
		return "", err
	}
	r, err := tx.StoreQuery(read, world)
	if err != nil {
		return "", err
	}
	if r == nil {
		return "", errors.New("world save marker row not found")
	}
	defer r.Close()
	return r.String("operation_id"), nil
}

func (w *worldSaveWriter) reconcile(ctx context.Context, world int32, operation, previous string) (WorldSaveOutcome, error) {
	for {
		observed, err := w.readMarker(ctx, world)
		switch {
		case err == nil && observed == operation:
			return WorldSaveCommitted, nil
		case err == nil && observed == previous:
			return WorldSaveRolledBack, nil
		case err == nil:
			return WorldSaveIndeterminate, fmt.Errorf("unexpected world save marker %q", observed)
		case !db.IsWriteContention(err) && !errors.Is(err, db.ErrBusy):
			return WorldSaveIndeterminate, err
		}
		if waitErr := waitWorldSave(ctx, 50*time.Millisecond); waitErr != nil {
			return WorldSaveIndeterminate, errors.Join(err, waitErr)
		}
	}
}

func (w *worldSaveWriter) readMarker(ctx context.Context, world int32) (string, error) {
	tx, err := w.db.BeginContext(ctx)
	if err != nil {
		return "", err
	}
	marker, err := lockWorldSaveMarker(tx, world)
	return marker, errors.Join(err, tx.Rollback())
}

func waitWorldSave(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *worldSaveWriter) writeBatch(tx db.Tx, batch WorldSaveBatch, storage *worldSaveStorage, timing *WorldSaveTimings) (WorldSaveStage, error) {
	cfg := batch.Options.config(batch.WorldID)
	if stage, err := w.writePlayers(tx, storage, cfg, true, timing); err != nil {
		return stage, err
	}
	world := int64(batch.WorldID)
	var preserved preservedRows
	if batch.HouseItemUpdates == nil && len(batch.PreserveHouses) != 0 {
		preserved = newPreservedRows(batch.PreserveHouses)
	}
	if len(batch.Houses) != 0 {
		saved := timing.start(SavePhaseHouses)
		err := saveHouses(tx, world, batch.Houses, preserved.houses)
		saved()
		if err != nil {
			return WorldSaveHouses, err
		}
	}
	if batch.writtenHouseItems() != HouseItemsDisabled {
		saved := timing.start(SavePhaseItems)
		err := w.writeHouseItems(tx, world, batch, preserved)
		saved()
		if err != nil {
			return WorldSaveItems, err
		}
	}
	if batch.GlobalsSaved {
		defer timing.start(SavePhaseGlobals)()
		return WorldSaveGlobals, w.schema.globalKey.save(tx, world, storage.globals.entries, &storage.changes)
	}
	return WorldSaveMarker, nil
}

func (w *worldSaveWriter) writeHouseItems(tx db.Tx, world int64, batch WorldSaveBatch, preserved preservedRows) error {
	if batch.HouseItemUpdates != nil {
		return w.writeHouseItemUpdates(tx, world, batch.HouseItems, batch.HouseItemUpdates.Houses)
	}
	switch batch.HouseItems {
	case HouseItemsRelational:
		return saveTiles(tx, world, batch.Tiles, batch.TileItems, preserved)
	case HouseItemsBinary:
		table, hasWorld := w.schema.houseBlobTable()
		if err := w.checkHouseBlobWorld(tx, hasWorld, world); err != nil {
			return err
		}
		return saveHouseData(tx, table, hasWorld, world, nil, batch.HouseBlobs, preserved.houses)
	default:
		return nil
	}
}

func (w *worldSaveWriter) writePlayers(tx db.Tx, storage *worldSaveStorage, cfg Config, skipMissing bool, timing *WorldSaveTimings) (WorldSaveStage, error) {
	players := storage.players
	if len(players) == 0 {
		return WorldSavePlayers, nil
	}
	started := time.Now()
	engines := timing[SavePhaseEngines].Duration
	defer func() {
		timing.add(SavePhasePlayers, time.Since(started)-(timing[SavePhaseEngines].Duration-engines))
	}()
	mysql := tx.Engine() == db.EngineMySQL
	checkedMode := playerSaveLogin
	modes := make([]playerSaveMode, len(players))
	skipped := make([]bool, len(players))
	// Row locks follow GUID order so concurrent writers cannot deadlock;
	// the writes below keep the caller's order.
	for _, i := range byGUID(players) {
		p := &players[i]
		save, err := playerSaveFlag(tx, p.GUID, &cfg.WorldID, mysql)
		if skipMissing && errors.Is(err, errPlayerRowNotFound) && !p.RequireItemSave {
			skipped[i] = true
			continue
		}
		if err != nil {
			return WorldSavePlayers, fmt.Errorf("player %d: %w", p.GUID, err)
		}
		mode := playerSaveModeFor(p, save, storage.shallow)
		if p.RequireItemSave && mode != playerSaveFull {
			return WorldSavePlayers, fmt.Errorf("player %d: players.save disables a required item save", p.GUID)
		}
		if mode == playerSaveFull {
			if err := w.schema.playerKey.checkSnapshot(p.Storage); err != nil {
				return WorldSavePlayers, fmt.Errorf("player %d: %w", p.GUID, err)
			}
		}
		if mysql && mode > checkedMode {
			if err := measureEngines(tx, mode.childTables(cfg, w.schema.playerKey), timing); err != nil {
				return WorldSaveValidate, err
			}
			checkedMode = mode
		}
		modes[i] = mode
	}
	for i := range players {
		if skipped[i] {
			continue
		}
		if err := savePlayer(tx, &players[i], modes[i], cfg, w.schema.playerKey, &storage.changes); err != nil {
			return WorldSavePlayers, fmt.Errorf("player %d: %w", players[i].GUID, err)
		}
	}
	return WorldSavePlayers, nil
}

func (w *worldSaveWriter) checkHouseBlobWorld(tx db.Tx, hasWorld bool, world int64) error {
	if hasWorld {
		return nil
	}
	if err := w.schema.globalKey.check(); err != nil {
		return err
	}
	markers := "SELECT 1 FROM `world_save_commits` WHERE `world_id` >= 0 AND `world_id` <> ?"
	if tx.Engine() == db.EngineMySQL {
		// The durability check can establish a snapshot before the sentinel lock.
		markers = "SELECT 1 FROM (" + markers + " LIMIT 1 LOCK IN SHARE MODE) AS other_world"
	}
	query := "SELECT 1 FROM `houses` WHERE `world_id` <> ?" +
		" UNION ALL SELECT 1 FROM `players` WHERE `world_id` <> ?" +
		" UNION ALL SELECT 1 FROM `tiles` WHERE `world_id` <> ?" +
		" UNION ALL SELECT 1 FROM `global_storage` WHERE `world_id` <> ?"
	args := []any{world, world, world, world}
	if table := w.schema.globalKey.text.name; table != "" {
		query += " UNION ALL SELECT 1 FROM `" + table + "` WHERE `world_id` <> ?"
		args = append(args, world)
	}
	query += " UNION ALL " + markers + " LIMIT 1"
	other, err := tx.StoreQuery(query, append(args, world)...)
	if err != nil {
		return err
	}
	if other == nil {
		return nil
	}
	other.Close()
	return errors.New("tile_store has no world_id in a multiworld database")
}

func checkWorldSaveDurability(tx db.Tx, tables []string, timing *WorldSaveTimings) error {
	if err := checkDurabilitySettings(tx, timing); err != nil {
		return err
	}
	if tx.Engine() == db.EngineMySQL {
		return measureEngines(tx, append([]string{"world_save_commits"}, tables...), timing)
	}
	return nil
}

func checkDurabilitySettings(tx db.Tx, timing *WorldSaveTimings) error {
	defer timing.start(SavePhaseDurability)()
	if tx.Engine() == db.EngineSQLite {
		r, err := tx.StoreQuery("SELECT journal_mode, synchronous FROM pragma_journal_mode, pragma_synchronous")
		if err != nil {
			return err
		}
		if r == nil {
			return errors.New("missing SQLite durability settings")
		}
		defer r.Close()
		mode := r.String("journal_mode")
		if r.Int("synchronous") < 2 || mode == "off" || mode == "memory" {
			return errors.New("world save requires a durable SQLite journal and synchronous=FULL or higher")
		}
		return nil
	}

	r, err := tx.StoreQuery("SELECT @@GLOBAL.innodb_flush_log_at_trx_commit AS redo_sync, @@GLOBAL.log_bin AS log_bin, @@GLOBAL.sync_binlog AS binlog_sync")
	if err != nil {
		return err
	}
	if r == nil {
		return errors.New("missing MySQL durability settings")
	}
	durable := r.Int("redo_sync") == 1 && (r.Int("log_bin") == 0 || r.Int("binlog_sync") == 1)
	r.Close()
	if !durable {
		return errors.New("world save requires durable InnoDB commit and binary log settings")
	}
	return nil
}

func measureEngines(tx db.Tx, tables []string, timing *WorldSaveTimings) error {
	defer timing.start(SavePhaseEngines)()
	return requireInnoDB(tx, tables)
}

func (w *worldSaveWriter) writeTables(batch WorldSaveBatch) []string {
	var tables []string
	if len(batch.Players) != 0 {
		tables = append(tables, "players")
	}
	if len(batch.Houses) != 0 {
		tables = append(tables, "houses", "house_lists")
	}
	tables = append(tables, w.houseItemTables(batch.writtenHouseItems())...)
	if batch.GlobalsSaved {
		tables = append(tables, w.schema.globalKey.base.name)
		if w.schema.globalKey.text.name != "" {
			tables = append(tables, w.schema.globalKey.text.name)
		}
	}
	return tables
}

func (w *worldSaveWriter) houseItemTables(format HouseItemsFormat) []string {
	switch format {
	case HouseItemsRelational:
		return []string{"tiles", "tile_items"}
	case HouseItemsBinary:
		table, _ := w.schema.houseBlobTable()
		return []string{table}
	default:
		return nil
	}
}

func requireInnoDB(d db.DB, tables []string) error {
	engines, err := tableEngines(d, tables)
	if err != nil {
		return err
	}
	for _, name := range tables {
		if !strings.EqualFold(engines[name], "InnoDB") {
			return fmt.Errorf("world save requires InnoDB table %s (engine %q)", name, engines[name])
		}
	}
	return nil
}

func tableEngines(d db.DB, tables []string) (map[string]string, error) {
	args := make([]any, len(tables))
	for i, name := range tables {
		args[i] = name
	}
	q := "SELECT TABLE_NAME AS name, ENGINE AS engine FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME IN (?" +
		strings.Repeat(", ?", len(args)-1) + ")"
	r, err := d.StoreQuery(q, args...)
	if err != nil {
		return nil, err
	}
	engines := make(map[string]string, len(tables))
	if r != nil {
		forEach(r, func(r db.Result) { engines[r.String("name")] = r.String("engine") })
	}
	return engines, nil
}
