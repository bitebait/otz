// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

func (s *Server) initPersistence(storeConfig persist.Config, options db.Options) {
	lease := &persistenceLease{}
	g := &persistenceGate{lease: lease, wait: s.Game.WaitForWorldPersistenceContext}
	root := persistenceSource{persistenceDB: newPersistenceDB(s.DB, g), source: s.DB}
	s.persistence = root
	session := db.NewSession(root)
	engine := s.DB.Engine()
	var reader admissionStore
	if engine == db.EngineSQLite {
		network, game := persist.NewSQLiteStores(root, session, storeConfig)
		s.Store, reader = network, network
		s.Game.SetPersistence(game)
	} else {
		store := persist.New(root, storeConfig)
		s.Store, reader = store, store
		s.Game.SetPersistence(store)
	}
	s.scriptDeps.DB = luaPersistenceDB{Session: session, waitReads: s.Game.WaitForAdmissionReads}
	s.Game.SetAdmission(world.AdmissionConfig{
		Reader: reader, Policy: reader, Resolve: reader,
		Workers: admissionWorkerCount(options), LuaEpoch: g.epoch.Load, AccountEpoch: g.accounts.AccountEpoch,
		WatchAccount: g.accounts.Watch, UnwatchAccount: g.accounts.Unwatch,
		BanAdminName: root.banAdminName,
	})
	s.scriptDeps.PersistenceReleased = s.Game.LuaPersistenceReleased
	writer := exclusiveWriter{WorldSaveStore: persist.NewWorldSaveWriter(s.DB, storeConfig), lease: lease}
	s.Game.SetWorldSaveWriter(writer, session.InTransaction)
	s.Game.SetHouseRentStore(writer)
}

func admissionWorkerCount(options db.Options) int {
	return max(options.EffectiveMaxConns()-1, 1)
}

type admissionStore interface {
	persist.PlayerAdmissionReader
	persist.AdmissionPolicyReader
	persist.AdmissionIdentityResolver
	persist.AdmissionNameResolver
}

type luaPersistenceDB struct {
	db.Session
	waitReads func()
}

// TransBegin rejects Lua transactions the persistence bridge cannot lease safely.
func (d luaPersistenceDB) TransBegin() error {
	d.waitReads()
	return d.Session.TransBegin()
}

// persistenceLease is a shared/exclusive lease where a pending exclusive
// request blocks new shared ones.
type persistenceLease struct {
	mu      sync.Mutex
	cond    *sync.Cond
	shared  int
	pending int
	held    bool
	blocked error
}

func (l *persistenceLease) init() {
	if l.cond == nil {
		l.cond = sync.NewCond(&l.mu)
	}
}

func (l *persistenceLease) tryShared() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held || l.pending > 0 || l.blocked != nil {
		return false
	}
	l.shared++
	return true
}

// awaitIdle blocks until no exclusive request is held or pending, or ctx ends.
func (l *persistenceLease) awaitIdle(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	defer l.wakeOnCancel(ctx)()
	for l.held || l.pending > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.cond.Wait()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.blocked
}

func (l *persistenceLease) wakeOnCancel(ctx context.Context) func() bool {
	return context.AfterFunc(ctx, func() {
		l.mu.Lock()
		l.cond.Broadcast()
		l.mu.Unlock()
	})
}

func (l *persistenceLease) releaseShared() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	l.shared--
	l.cond.Broadcast()
}

func (l *persistenceLease) lock(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	defer l.wakeOnCancel(ctx)()
	l.pending++
	defer func() {
		l.pending--
		if !l.held {
			l.cond.Broadcast()
		}
	}()
	for l.held || l.shared > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.cond.Wait()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.blocked != nil {
		return l.blocked
	}
	l.held = true
	return nil
}

func (l *persistenceLease) unlock() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	l.held = false
	l.cond.Broadcast()
}

func (l *persistenceLease) block(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.blocked = err
}

type persistenceGate struct {
	lease    *persistenceLease
	wait     func(context.Context) error
	epoch    atomic.Uint64
	accounts accountEpochs
}

type accountEpochs struct {
	mu  sync.Mutex
	seq uint64
	ref map[uint32]int
	ver map[uint32]uint64
}

// Watch tracks an account while a player record may use its cached state.
func (a *accountEpochs) Watch(id uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ref == nil {
		a.ref = make(map[uint32]int)
		a.ver = make(map[uint32]uint64)
	}
	a.ref[id]++
}

// Unwatch releases a watcher and discards the account's epoch when possible.
func (a *accountEpochs) Unwatch(id uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ref[id]--
	if a.ref[id] == 0 {
		delete(a.ref, id)
		delete(a.ver, id)
	}
}

func (a *accountEpochs) bumpAccount(id uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq++
	if a.ref[id] > 0 {
		a.ver[id] = a.seq
	}
}

// AccountEpoch returns the revision used to invalidate cached account state.
func (a *accountEpochs) AccountEpoch(id uint32) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ver[id]
}

func (g *persistenceGate) bumpAdmissionWrite(impact admissionImpact, id uint32) {
	switch impact {
	case admissionAccount:
		g.accounts.bumpAccount(id)
	case admissionGlobal:
		g.epoch.Add(1)
	}
}

func (g *persistenceGate) beginAdmissionWrite(q string, args ...any) func() {
	impact, id := admissionTarget(q, args...)
	if impact == admissionIgnored {
		return func() {}
	}
	g.bumpAdmissionWrite(impact, id)
	return func() { g.bumpAdmissionWrite(impact, id) }
}

// share fails on an indeterminate save and otherwise returns a release that
// frees the shared lease once. The save wait runs before the lease is taken
// because the save job itself needs the exclusive lease.
func (g *persistenceGate) share() (func(), error) { return g.shareContext(context.Background()) }

// shareContext also gives up when ctx ends while it waits for a pending exclusive request.
func (g *persistenceGate) shareContext(ctx context.Context) (func(), error) {
	for {
		if err := g.wait(ctx); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if g.lease.tryShared() {
			var once sync.Once
			return func() { once.Do(g.lease.releaseShared) }, nil
		}
		if err := g.lease.awaitIdle(ctx); err != nil {
			return nil, err
		}
	}
}

// Gate SQL before it can take a connection. Statements inside a transaction
// that already holds the lease use the inner handle directly. Only the save
// writer uses the raw root.
type persistenceDB struct {
	db.DB
	gate  *persistenceGate
	trans *transLease
}

// transLease holds the shared lease of a TransBegin on one handle.
type transLease struct {
	mu      sync.Mutex
	release func()
}

func (t *transLease) active() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.release != nil
}

func (t *transLease) set(release func()) {
	t.mu.Lock()
	t.release = release
	t.mu.Unlock()
}

func (t *transLease) finish() {
	t.mu.Lock()
	release := t.release
	t.release = nil
	t.mu.Unlock()
	if release != nil {
		release()
	}
}

func newPersistenceDB(inner db.DB, g *persistenceGate) persistenceDB {
	return persistenceDB{DB: inner, gate: g, trans: &transLease{}}
}

// shared returns a no-op release inside a transaction that owns the lease.
func (d persistenceDB) shared() (func(), error) {
	if d.trans.active() {
		return func() {}, nil
	}
	return d.gate.share()
}

// Query runs the SQL statement under the database persistence gate.
func (d persistenceDB) Query(q string) error {
	release, err := d.shared()
	if err != nil {
		return err
	}
	defer release()
	defer d.gate.beginAdmissionWrite(q)()
	return d.DB.Query(q)
}

// StoreQuery frees the lease on return: the result is buffered and holds no connection, and
// a script may save the world with its result still open.
func (d persistenceDB) StoreQuery(q string, args ...any) (db.Result, error) {
	release, err := d.shared()
	if err != nil {
		return nil, err
	}
	defer release()
	defer d.gate.beginAdmissionWrite(q, args...)()
	return d.DB.StoreQuery(q, args...)
}

// Exec runs a parameterized SQL statement under the persistence gate.
func (d persistenceDB) Exec(q string, args ...any) (db.ExecResult, error) {
	release, err := d.shared()
	if err != nil {
		return nil, err
	}
	defer release()
	defer d.gate.beginAdmissionWrite(q, args...)()
	return d.DB.Exec(q, args...)
}

// TableExists checks schema metadata through the gated database handle.
func (d persistenceDB) TableExists(name string) bool {
	release, err := d.shared()
	if err != nil {
		return false
	}
	defer release()
	return d.DB.TableExists(name)
}

// TransBegin rejects implicit transaction ownership through the shared wrapper.
func (d persistenceDB) TransBegin() error {
	if d.trans.active() {
		return d.DB.TransBegin()
	}
	release, err := d.gate.share()
	if err != nil {
		return err
	}
	if err := d.DB.TransBegin(); err != nil {
		release()
		return err
	}
	d.trans.set(release)
	return nil
}

// TransCommit delegates a legacy transaction commit to the wrapped handle.
func (d persistenceDB) TransCommit() error {
	defer d.trans.finish()
	return d.DB.TransCommit()
}

// TransRollback delegates a legacy transaction rollback to the wrapped handle.
func (d persistenceDB) TransRollback() error {
	defer d.trans.finish()
	return d.DB.TransRollback()
}

type admissionWrite struct {
	impact admissionImpact
	id     uint32
}

type leasedTx struct {
	db.Tx
	release func()
	gate    *persistenceGate
	mu      sync.Mutex
	writes  map[admissionWrite]struct{}
}

func (t *leasedTx) trackWrite(q string, args ...any) {
	impact, id := admissionTarget(q, args...)
	if impact == admissionIgnored {
		return
	}
	write := admissionWrite{impact: impact, id: id}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, tracked := t.writes[write]; !tracked {
		t.gate.bumpAdmissionWrite(impact, id)
		if t.writes == nil {
			t.writes = make(map[admissionWrite]struct{})
		}
		t.writes[write] = struct{}{}
	}
}

// Query runs a statement within the leased transaction.
func (t *leasedTx) Query(q string) error {
	t.trackWrite(q)
	return t.Tx.Query(q)
}

// StoreQuery retrieves a result using the transaction's existing lease.
func (t *leasedTx) StoreQuery(q string, args ...any) (db.Result, error) {
	t.trackWrite(q, args...)
	return t.Tx.StoreQuery(q, args...)
}

// Exec executes a parameterized statement using the transaction's existing lease.
func (t *leasedTx) Exec(q string, args ...any) (db.ExecResult, error) {
	t.trackWrite(q, args...)
	return t.Tx.Exec(q, args...)
}

// Commit commits the transaction and releases the held lease.
func (t *leasedTx) Commit() error {
	defer t.release()
	err := t.Tx.Commit()
	t.mu.Lock()
	defer t.mu.Unlock()
	for write := range t.writes {
		t.gate.bumpAdmissionWrite(write.impact, write.id)
	}
	clear(t.writes)
	return err
}

// Rollback rolls back the transaction and releases the held lease.
func (t *leasedTx) Rollback() error {
	defer t.release()
	return t.Tx.Rollback()
}

type persistenceScope struct {
	persistenceDB
	scope db.Scope
}

// Begin opens a transaction that retains its shared persistence lease until completion.
func (d persistenceScope) Begin() (db.Tx, error) {
	return d.leased(context.Background(), func() (db.Tx, error) { return d.scope.Begin() })
}

// BeginReadSnapshot keeps the consistent-read selector of db.BeginReadSnapshot
// that a plain Begin would lose.
func (d persistenceScope) BeginReadSnapshot() (db.Tx, error) {
	return d.leased(context.Background(), func() (db.Tx, error) { return db.BeginReadSnapshot(d.scope) })
}

// BeginReadSnapshotContext opens a read snapshot while respecting cancellation.
func (d persistenceScope) BeginReadSnapshotContext(ctx context.Context) (db.Tx, error) {
	return d.leased(ctx, func() (db.Tx, error) { return db.BeginReadSnapshotContext(ctx, d.scope) })
}

// leased holds the shared lease until the transaction ends, and frees it at once on a begin error.
// Inside a transaction that already owns the lease it takes no second one.
func (d persistenceScope) leased(ctx context.Context, begin func() (db.Tx, error)) (db.Tx, error) {
	release := func() {}
	if !d.trans.active() {
		var err error
		if release, err = d.gate.shareContext(ctx); err != nil {
			return nil, err
		}
	}
	tx, err := begin()
	if err != nil {
		release()
		return nil, err
	}
	return &leasedTx{Tx: tx, release: release, gate: d.gate}, nil
}

type persistenceSource struct {
	persistenceDB
	source db.Source
}

func (d persistenceSource) banAdminName(ctx context.Context, guid uint32) (string, error) {
	tx, err := db.BeginReadSnapshotContext(ctx, d.NewScope())
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := tx.StoreQuery("SELECT `name` FROM `players` WHERE `id` = ? AND `deleted` = 0 LIMIT 1", guid)
	if err != nil {
		return "", err
	}
	var name string
	if r != nil {
		name = r.String("name")
		r.Close()
	}
	return name, tx.Commit()
}

// NewScope returns a scope that coordinates transaction lifetimes with world saves.
func (d persistenceSource) NewScope() db.Scope {
	scope := d.source.NewScope()
	return persistenceScope{persistenceDB: newPersistenceDB(scope, d.gate), scope: scope}
}

// ColumnType reads column metadata through the gated source.
func (d persistenceSource) ColumnType(table, column string) (string, error) {
	release, err := d.shared()
	if err != nil {
		return "", err
	}
	defer release()
	return d.source.ColumnType(table, column)
}

// exclusiveWriter runs each write under the exclusive lease, after the
// in-flight shared requests finish. The game queue must not hold a shared
// lease when it calls the writer.
type exclusiveWriter struct {
	persist.WorldSaveStore
	lease *persistenceLease
}

// SaveWorld writes the batch while holding an exclusive persistence lease.
func (w exclusiveWriter) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	result := w.run(ctx, batch.ID, func() persist.WorldSaveResult {
		return w.WorldSaveStore.SaveWorld(ctx, batch)
	})
	if result.Stage == persist.WorldSaveLease {
		result.Workload = batch.Workload()
	}
	return result
}

// Transfer persists the transfer batch while holding an exclusive lease.
func (w exclusiveWriter) Transfer(ctx context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	return w.run(ctx, batch.ID, func() persist.WorldSaveResult {
		return w.WorldSaveStore.Transfer(ctx, batch)
	})
}

// CommitHouseRent commits the house rent batch while holding an exclusive lease.
func (w exclusiveWriter) CommitHouseRent(ctx context.Context, batch persist.HouseRentBatch) persist.WorldSaveResult {
	return w.run(ctx, batch.ID, func() persist.WorldSaveResult {
		return w.WorldSaveStore.CommitHouseRent(ctx, batch)
	})
}

// ExecuteSessionWrite is the ordered worker's entry to the same physical lease.
func (w exclusiveWriter) ExecuteSessionWrite(ctx context.Context, work persist.SessionWrite) persist.WorldSaveResult {
	if batch, ok := work.Payload.(persist.WorldSaveBatch); ok {
		batch.ID, batch.WorldID = work.ID.Sequence, work.ID.WorldID
		return w.SaveWorld(ctx, batch)
	}
	return w.run(ctx, work.ID.Sequence, func() persist.WorldSaveResult {
		if executor, ok := w.WorldSaveStore.(persist.SessionWriteExecutor); ok {
			return executor.ExecuteSessionWrite(ctx, work)
		}
		return persist.WorldSaveResult{ID: work.ID.Sequence, Outcome: persist.WorldSaveRolledBack, Stage: persist.WorldSaveValidate,
			Err: errors.New("persistence backend does not support session writes")}
	})
}

func (w exclusiveWriter) run(ctx context.Context, id uint64, write func() persist.WorldSaveResult) (result persist.WorldSaveResult) {
	started := time.Now()
	err := w.lease.lock(ctx)
	waited := time.Since(started)
	defer func() {
		result.Timings[persist.SavePhaseLease] = persist.WorldSaveMeasurement{Duration: waited, Runs: 1}
	}()
	if err != nil {
		outcome := persist.WorldSaveRolledBack
		if errors.Is(err, persist.ErrSessionWriteIndeterminate) {
			outcome = persist.WorldSaveIndeterminate
		}
		return persist.WorldSaveResult{ID: id, Outcome: outcome, Stage: persist.WorldSaveLease, Err: err}
	}
	defer w.lease.unlock()
	result = write()
	if result.Outcome == persist.WorldSaveIndeterminate {
		w.lease.block(errors.Join(persist.ErrSessionWriteIndeterminate, result.Err, result.CleanupErr))
	}
	return result
}

func readRentSnapshot[T any](ctx context.Context, lease *persistenceLease, read func() (T, error)) (T, error) {
	var zero T
	for !lease.tryShared() {
		if err := lease.awaitIdle(ctx); err != nil {
			return zero, err
		}
	}
	defer lease.releaseShared()
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return read()
}

// LoadHouseRentOwners reads account and owner data for the rent batch.
func (w exclusiveWriter) LoadHouseRentOwners(ctx context.Context, worldID int32, keys []persist.HouseRentOwnerKey) (map[persist.HouseRentOwnerKey]persist.HouseRentOwner, error) {
	return readRentSnapshot(ctx, w.lease, func() (map[persist.HouseRentOwnerKey]persist.HouseRentOwner, error) {
		return w.WorldSaveStore.LoadHouseRentOwners(ctx, worldID, keys)
	})
}

// LoadHouseRentDepot reads the specified depot for the rent calculation.
func (w exclusiveWriter) LoadHouseRentDepot(ctx context.Context, guid uint32, slot int32) ([]persist.ItemRecord, error) {
	return readRentSnapshot(ctx, w.lease, func() ([]persist.ItemRecord, error) {
		return w.WorldSaveStore.LoadHouseRentDepot(ctx, guid, slot)
	})
}

// LoadHouseRentHouse reads house contents using the configured storage format.
func (w exclusiveWriter) LoadHouseRentHouse(ctx context.Context, worldID int32, houseID uint32, format persist.HouseItemsFormat, fallback []uint32) (persist.HouseRentHouse, error) {
	return readRentSnapshot(ctx, w.lease, func() (persist.HouseRentHouse, error) {
		return w.WorldSaveStore.LoadHouseRentHouse(ctx, worldID, houseID, format, fallback)
	})
}

// LoadHouseRentSleepers reads the sleeping players' state for rent processing.
func (w exclusiveWriter) LoadHouseRentSleepers(ctx context.Context, worldID int32, guids []uint32) (map[uint32]persist.HouseRentSleeperSource, error) {
	return readRentSnapshot(ctx, w.lease, func() (map[uint32]persist.HouseRentSleeperSource, error) {
		return w.WorldSaveStore.LoadHouseRentSleepers(ctx, worldID, guids)
	})
}
