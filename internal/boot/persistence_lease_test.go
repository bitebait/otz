// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/persist"
)

type leaseFake struct {
	db.Source // nil: unexpected methods panic
	scope     *leaseFakeScope
	begin     error
	closed    atomic.Int32
	snapshots atomic.Int32
	mu        sync.Mutex
	events    []string
}

func (f *leaseFake) log(e string) {
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
}

func (f *leaseFake) Query(string) error                         { f.log("query"); return nil }
func (f *leaseFake) Exec(string, ...any) (db.ExecResult, error) { f.log("exec"); return nil, nil }
func (f *leaseFake) TableExists(string) bool                    { return true }
func (f *leaseFake) ColumnType(string, string) (string, error)  { return "int", nil }
func (f *leaseFake) TransBegin() error                          { return f.begin }
func (f *leaseFake) TransCommit() error                         { return nil }
func (f *leaseFake) TransRollback() error                       { return nil }
func (f *leaseFake) NewScope() db.Scope                         { return f.scope }
func (f *leaseFake) StoreQuery(string, ...any) (db.Result, error) {
	return &leaseFakeResult{f: f}, nil
}

type leaseFakeResult struct {
	db.Result
	f *leaseFake
}

func (r *leaseFakeResult) Close() { r.f.closed.Add(1) }

type leaseFakeScope struct {
	db.Scope
	f *leaseFake
}

func (s *leaseFakeScope) StoreQuery(q string, args ...any) (db.Result, error) {
	return s.f.StoreQuery(q, args...)
}

func (s *leaseFakeScope) Begin() (db.Tx, error) {
	if s.f.begin != nil {
		return nil, s.f.begin
	}
	return &leaseFakeTx{f: s.f}, nil
}

func (s *leaseFakeScope) BeginReadSnapshot() (db.Tx, error) {
	if s.f.begin != nil {
		return nil, s.f.begin
	}
	s.f.snapshots.Add(1)
	return &leaseFakeTx{f: s.f}, nil
}

func (s *leaseFakeScope) BeginReadSnapshotContext(ctx context.Context) (db.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.BeginReadSnapshot()
}

type leaseFakeTx struct {
	db.Tx
	f *leaseFake
}

func (t *leaseFakeTx) Query(string) error { t.f.log("tx-query"); return nil }
func (t *leaseFakeTx) Exec(string, ...any) (db.ExecResult, error) {
	t.f.log("tx-exec")
	return nil, nil
}
func (t *leaseFakeTx) Commit() error   { return nil }
func (t *leaseFakeTx) Rollback() error { return nil }

type leaseWriter struct {
	persist.HouseRentStore
	f       *leaseFake
	entered chan struct{}
	result  persist.WorldSaveResult
}

func (w *leaseWriter) enter() persist.WorldSaveResult {
	w.f.log("write")
	close(w.entered)
	return w.result
}
func (w *leaseWriter) ExecuteSessionWrite(context.Context, persist.SessionWrite) persist.WorldSaveResult {
	return w.enter()
}
func (w *leaseWriter) SaveWorld(context.Context, persist.WorldSaveBatch) persist.WorldSaveResult {
	return w.enter()
}
func (w *leaseWriter) Transfer(context.Context, persist.TransferBatch) persist.WorldSaveResult {
	return w.enter()
}
func (w *leaseWriter) CommitHouseRent(context.Context, persist.HouseRentBatch) persist.WorldSaveResult {
	return w.enter()
}

type leaseRig struct {
	f      *leaseFake
	lease  *persistenceLease
	src    persistenceSource
	writer exclusiveWriter
	inner  *leaseWriter
}

func newLeaseRig(wait func() error) *leaseRig {
	f := &leaseFake{}
	f.scope = &leaseFakeScope{f: f}
	lease := &persistenceLease{}
	g := &persistenceGate{lease: lease, wait: func(context.Context) error { return wait() }}
	inner := &leaseWriter{f: f, entered: make(chan struct{})}
	return &leaseRig{f: f, lease: lease, inner: inner,
		src:    persistenceSource{persistenceDB: newPersistenceDB(f, g), source: f},
		writer: exclusiveWriter{WorldSaveStore: inner, lease: lease}}
}

func (r *leaseRig) shared() int {
	r.lease.mu.Lock()
	defer r.lease.mu.Unlock()
	return r.lease.shared
}

func (r *leaseRig) pending() int {
	r.lease.mu.Lock()
	defer r.lease.mu.Unlock()
	return r.lease.pending
}

func noWait() error { return nil }

func notYet(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	synctest.Wait()
	select {
	case <-ch:
		t.Errorf("%s ran too early", what)
	default:
	}
}

// A buffered result holds no connection: the game queue, which may keep a Lua result open,
// must reach the exclusive writer without waiting for it.
func TestPersistenceLeaseOpenResultDoesNotBlockExclusive(t *testing.T) {
	for name, call := range map[string]func(exclusiveWriter) persist.WorldSaveResult{
		"transfer": func(w exclusiveWriter) persist.WorldSaveResult {
			return w.Transfer(context.Background(), persist.TransferBatch{})
		},
		"save": func(w exclusiveWriter) persist.WorldSaveResult {
			return w.SaveWorld(context.Background(), persist.WorldSaveBatch{})
		},
		"rent": func(w exclusiveWriter) persist.WorldSaveResult {
			return w.CommitHouseRent(context.Background(), persist.HouseRentBatch{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newLeaseRig(noWait)
			res, err := r.src.StoreQuery("select 1")
			if err != nil || res == nil {
				t.Fatalf("StoreQuery = %v, %v", res, err)
			}
			if r.shared() != 0 {
				t.Fatalf("shared = %d with an open result, want 0", r.shared())
			}
			done := make(chan struct{})
			go func() { call(r.writer); close(done) }() // same role as the queue goroutine
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("the exclusive writer waits for an open result")
			}
			res.Close()
			if r.shared() != 0 || r.pending() != 0 {
				t.Fatalf("lease state shared=%d pending=%d", r.shared(), r.pending())
			}
		})
	}
}

func TestPersistenceLeasePendingExclusiveBlocksNewSharedButNotOwnTx(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newLeaseRig(noWait)
		scope := r.src.NewScope()
		tx, err := scope.Begin()
		if err != nil {
			t.Fatal(err)
		}
		writerDone := make(chan struct{})
		go func() { r.writer.Transfer(context.Background(), persist.TransferBatch{}); close(writerDone) }()
		synctest.Wait()
		if r.pending() != 1 {
			t.Errorf("pending writers = %d, want 1", r.pending())
		}

		queryDone := make(chan struct{})
		go func() { _ = r.src.Query("late"); close(queryDone) }()
		notYet(t, queryDone, "new shared query")

		// Statements of the tx holding the lease do not wait for the queue.
		if err := tx.Query("inside"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("inside"); err != nil {
			t.Fatal(err)
		}
		notYet(t, r.inner.entered, "writer")
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		<-writerDone
		<-queryDone
		r.f.mu.Lock()
		defer r.f.mu.Unlock()
		want := []string{"tx-query", "tx-exec", "write", "query"}
		if len(r.f.events) != len(want) {
			t.Fatalf("events = %v", r.f.events)
		}
		for i := range want {
			if r.f.events[i] != want[i] {
				t.Fatalf("events = %v, want %v", r.f.events, want)
			}
		}
	})
}

func TestSessionWritesShareThePersistenceLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newLeaseRig(noWait)
		tx, err := r.src.NewScope().Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		lost := errors.New("commit outcome unavailable")
		r.inner.result = persist.WorldSaveResult{Outcome: persist.WorldSaveIndeterminate, Err: lost}
		w := persist.NewSessionWriter(0, 1, r.writer)
		defer w.Close()
		id := persist.SessionWriteID{Sequence: 1, Generation: 3, GUID: 100, AccountID: 10}
		if err := w.TrySubmit(persist.SessionWrite{ID: id, Payload: persist.PresenceWrite{Online: 2}}); err != nil {
			t.Fatal(err)
		}
		w.Close()
		notYet(t, r.inner.entered, "ordered write")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		canceled := make(chan persist.WorldSaveResult, 1)
		go func() { canceled <- r.writer.SaveWorld(ctx, persist.WorldSaveBatch{ID: 2}) }()
		synctest.Wait()
		if pending := r.pending(); pending != 2 {
			t.Errorf("waiting writers = %d, want 2", pending)
		}
		cancel()
		got := <-canceled
		if got.Stage != persist.WorldSaveLease || !errors.Is(got.Err, context.Canceled) || got.Attempts != 0 {
			t.Fatalf("cancelled write = %+v", got)
		}
		<-time.After(25 * time.Millisecond)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		done, ok := <-w.Results()
		wait := done.Result.Timings[persist.SavePhaseLease]
		if !ok || done.ID != id || done.Result.Outcome != persist.WorldSaveIndeterminate ||
			!errors.Is(done.Result.Err, lost) || wait.Runs != 1 || wait.Duration != 25*time.Millisecond {
			t.Fatalf("ordered completion = %+v, lease = %+v", done, wait)
		}
		if _, ok := <-w.Results(); ok {
			t.Fatal("writer returned an extra completion")
		}
		if err := r.src.Query("after"); !errors.Is(err, persist.ErrSessionWriteIndeterminate) || !errors.Is(err, lost) {
			t.Fatalf("shared query after indeterminate = %v", err)
		}
		got = r.writer.Transfer(t.Context(), persist.TransferBatch{ID: 3})
		if got.Stage != persist.WorldSaveLease || got.Outcome != persist.WorldSaveIndeterminate ||
			!errors.Is(got.Err, lost) || got.Attempts != 0 {
			t.Fatalf("exclusive write after indeterminate = %+v", got)
		}
		if r.shared() != 0 || r.pending() != 0 {
			t.Fatalf("lease state shared=%d pending=%d", r.shared(), r.pending())
		}
	})
}

func TestPersistenceLeaseReleasesOnce(t *testing.T) {
	r := newLeaseRig(noWait)
	other, err := r.src.StoreQuery("other")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	res, _ := r.src.StoreQuery("q")
	res.Close()
	tx, _ := r.src.NewScope().Begin()
	_ = tx.Commit()
	_ = tx.Commit()
	_ = tx.Rollback()
	tx, _ = r.src.NewScope().Begin()
	_ = tx.Rollback()
	_ = tx.Rollback()
	_ = tx.Commit()
	if err := r.src.TransBegin(); err != nil {
		t.Fatal(err)
	}
	if err := r.src.Query("in trans"); err != nil {
		t.Fatal(err)
	}
	_ = r.src.TransCommit()
	_ = r.src.TransCommit()
	_ = r.src.TransRollback()
	if got := r.shared(); got != 0 {
		t.Fatalf("shared = %d, want 0", got)
	}
	if got := r.f.closed.Load(); got != 1 {
		t.Fatalf("inner Close calls = %d, want 1", got)
	}
}

func TestPersistenceLeaseBeginErrorReleases(t *testing.T) {
	r := newLeaseRig(noWait)
	r.f.begin = errors.New("begin failed")
	if _, err := r.src.NewScope().Begin(); err == nil {
		t.Fatal("scope Begin must fail")
	}
	if err := r.src.TransBegin(); err == nil {
		t.Fatal("TransBegin must fail")
	}
	if r.shared() != 0 {
		t.Fatalf("shared = %d after begin errors", r.shared())
	}
	// A failed TransBegin must not leave the handle marked as owning a lease.
	r.f.begin = nil
	if err := r.src.Query("q"); err != nil || r.shared() != 0 {
		t.Fatalf("Query err=%v shared=%d", err, r.shared())
	}
	r.writer.Transfer(context.Background(), persist.TransferBatch{})
}

func TestPersistenceLeaseIndeterminateWaitFailsNewRequests(t *testing.T) {
	boom := errors.New("indeterminate save")
	r := newLeaseRig(func() error { return boom })
	if err := r.src.Query("q"); !errors.Is(err, boom) {
		t.Fatalf("Query = %v", err)
	}
	if res, err := r.src.StoreQuery("q"); !errors.Is(err, boom) || res != nil {
		t.Fatalf("StoreQuery = %v, %v", res, err)
	}
	if _, err := r.src.Exec("q"); !errors.Is(err, boom) {
		t.Fatalf("Exec = %v", err)
	}
	if r.src.TableExists("t") {
		t.Fatal("TableExists must be false")
	}
	if _, err := r.src.ColumnType("t", "c"); !errors.Is(err, boom) {
		t.Fatalf("ColumnType = %v", err)
	}
	if err := r.src.TransBegin(); !errors.Is(err, boom) {
		t.Fatalf("TransBegin = %v", err)
	}
	if _, err := r.src.NewScope().Begin(); !errors.Is(err, boom) {
		t.Fatalf("Begin = %v", err)
	}
	if r.shared() != 0 || len(r.f.events) != 0 {
		t.Fatalf("shared=%d events=%v", r.shared(), r.f.events)
	}
}

func TestPersistenceLeaseSnapshotHoldsSharedUntilEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newLeaseRig(noWait)
		scope := r.src.NewScope()
		// The fake scope has no Engine: a fallback to Begin would panic, so reaching the
		// snapshot method proves the wrapper kept the selector.
		tx, err := db.BeginReadSnapshot(scope)
		if err != nil {
			t.Fatal(err)
		}
		ctxTx, err := db.BeginReadSnapshotContext(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		if r.f.snapshots.Load() != 2 || r.shared() != 2 {
			t.Fatalf("snapshots=%d shared=%d, want 2/2", r.f.snapshots.Load(), r.shared())
		}
		done := make(chan struct{})
		go func() {
			r.writer.Transfer(context.Background(), persist.TransferBatch{})
			close(done)
		}()
		synctest.Wait()
		if r.pending() != 1 {
			t.Errorf("pending writers = %d, want 1", r.pending())
		}
		_ = tx.Commit()
		_ = tx.Rollback()
		notYet(t, done, "exclusive write while a snapshot is open")
		_ = ctxTx.Rollback()
		_ = ctxTx.Commit()
		<-done
		if r.shared() != 0 {
			t.Fatalf("shared = %d after both snapshots ended", r.shared())
		}

		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := db.BeginReadSnapshotContext(canceled, scope); err == nil || r.shared() != 0 {
			t.Fatalf("canceled snapshot err=%v shared=%d", err, r.shared())
		}
		r.f.begin = errors.New("begin failed")
		if _, err := db.BeginReadSnapshot(scope); err == nil || r.shared() != 0 {
			t.Fatalf("failed snapshot err=%v shared=%d", err, r.shared())
		}
	})
}

func TestPersistenceLeaseSnapshotContextStopsWaitingForExclusive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newLeaseRig(noWait)
		if err := r.lease.lock(context.Background()); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		errc := make(chan error, 1)
		go func() {
			_, err := db.BeginReadSnapshotContext(ctx, r.src.NewScope())
			errc <- err
		}()
		select {
		case err := <-errc:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want the context error", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the snapshot ignores its context while it waits for the lease")
		}
		r.lease.unlock()
		if r.shared() != 0 || r.pending() != 0 {
			t.Fatalf("lease state shared=%d pending=%d", r.shared(), r.pending())
		}
		tx, err := db.BeginReadSnapshotContext(context.Background(), r.src.NewScope())
		if err != nil {
			t.Fatal(err)
		}
		_ = tx.Commit()
	})
}

type blockedRentSource struct {
	db.ContextSource
	started, rolledBack chan struct{}
}

func (s blockedRentSource) Engine() db.Engine                            { return db.EngineMySQL }
func (s blockedRentSource) ColumnType(string, string) (string, error)    { return "", nil }
func (s blockedRentSource) NewScope() db.Scope                           { return blockedRentScope{source: s} }
func (s blockedRentSource) StoreQuery(string, ...any) (db.Result, error) { return nil, nil }

type blockedRentScope struct {
	db.Scope
	source blockedRentSource
}

func (s blockedRentScope) BeginReadSnapshotContext(ctx context.Context) (db.Tx, error) {
	return blockedRentTx{ctx: ctx, source: s.source}, nil
}

type blockedRentTx struct {
	db.Tx
	ctx    context.Context
	source blockedRentSource
}

func (tx blockedRentTx) StoreQuery(string, ...any) (db.Result, error) {
	close(tx.source.started)
	<-tx.ctx.Done()
	return nil, tx.ctx.Err()
}

func (tx blockedRentTx) Rollback() error {
	close(tx.source.rolledBack)
	return nil
}

func TestHouseRentReadCancellationReleasesSharedLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newLeaseRig(noWait)
		src := blockedRentSource{started: make(chan struct{}), rolledBack: make(chan struct{})}
		writer := exclusiveWriter{WorldSaveStore: persist.NewWorldSaveWriter(src, persist.Config{}), lease: r.lease}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := writer.LoadHouseRentOwners(ctx, 0, []persist.HouseRentOwnerKey{{ID: 1}})
			done <- err
		}()
		<-src.started

		go r.writer.Transfer(t.Context(), persist.TransferBatch{})
		synctest.Wait()
		if r.shared() != 1 || r.pending() != 1 {
			t.Fatalf("lease before cancel: shared=%d pending=%d, want 1/1", r.shared(), r.pending())
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("read error = %v, want context canceled", err)
		}
		<-src.rolledBack
		<-r.inner.entered
		if r.shared() != 0 {
			t.Fatalf("shared leases after cancellation = %d, want 0", r.shared())
		}
	})
}

func TestHouseRentReadCancellationStopsWaitingForLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := &persistenceLease{}
		if err := lease.lock(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer lease.unlock()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := readRentSnapshot(ctx, lease, func() (int, error) {
			t.Fatal("rent read ran while the lease was exclusive")
			return 0, nil
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("read error = %v, want deadline exceeded", err)
		}
	})
}

func TestAdmissionSnapshotCancelsBeforeTakingLease(t *testing.T) {
	r := newLeaseRig(noWait)
	entered := make(chan struct{})
	r.src.gate.wait = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errDone := make(chan error, 1)
	go func() {
		_, err := db.BeginReadSnapshotContext(ctx, r.src.NewScope())
		errDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("snapshot did not reach the world persistence wait")
	}
	cancel()
	select {
	case err := <-errDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("snapshot returned %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("world persistence wait ignored snapshot cancellation")
	}
	if r.shared() != 0 || r.f.snapshots.Load() != 0 {
		t.Fatal("canceled wait acquired the lease or opened SQL")
	}
}

func TestAdmissionLuaAndModerationWritesAdvanceEpoch(t *testing.T) {
	r := newLeaseRig(noWait)
	epoch := &r.src.gate.epoch
	var waited bool
	lua := luaPersistenceDB{Session: db.NewSession(r.src), waitReads: func() { waited = true }}
	if err := lua.TransBegin(); err != nil || !waited {
		t.Fatalf("transaction began without waiting for reads, err %v", err)
	}
	if err := lua.Query("\n SELECT\t1;"); err != nil || epoch.Load() != 0 {
		t.Fatalf("read raised epoch to %d, err %v", epoch.Load(), err)
	}
	if _, err := lua.Exec("UPDATE player_storage SET value = 1"); err != nil || epoch.Load() != 1 {
		t.Fatalf("Lua write epoch = %d, err %v", epoch.Load(), err)
	}
	if err := lua.TransCommit(); err != nil || epoch.Load() != 2 {
		t.Fatalf("Lua commit epoch = %d, err %v", epoch.Load(), err)
	}
	tx, err := r.src.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("UPDATE `bans` SET `active` = 0"); err != nil || epoch.Load() != 3 {
		t.Fatalf("moderation write epoch = %d, err %v", epoch.Load(), err)
	}
	if err := tx.Commit(); err != nil || epoch.Load() != 4 {
		t.Fatalf("moderation commit epoch = %d, err %v", epoch.Load(), err)
	}
	for _, tc := range []struct {
		sql  string
		want uint64
	}{
		{"SELECT 1;", 4},
		{"UPDATE player_storage SET value = 2 RETURNING value", 6},
	} {
		result, err := lua.StoreQuery(tc.sql)
		if err != nil {
			t.Fatal(err)
		}
		result.Close()
		if got := epoch.Load(); got != tc.want {
			t.Fatalf("StoreQuery %q epoch = %d, want %d", tc.sql, got, tc.want)
		}
	}
}

func TestAdmissionLoginMetadataPreservesEpoch(t *testing.T) {
	r := newLeaseRig(noWait)
	for _, dialect := range []struct{ name, limiter string }{
		{"SQLite", ";"},
		{"MySQL", " LIMIT 1;"},
	} {
		t.Run(dialect.name, func(t *testing.T) {
			for i := range 50 {
				if _, err := r.src.Exec("UPDATE `players` SET `online` = ? WHERE `id` = ?"+dialect.limiter, 1, i); err != nil {
					t.Fatal(err)
				}
				tx, err := r.src.NewScope().Begin()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec("UPDATE `players` SET `lastlogin` = ?, `lastip` = ? WHERE `id` = ?"+dialect.limiter, 100, 1, i); err != nil {
					_ = tx.Rollback()
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			if got := r.src.gate.epoch.Load(); got != 0 {
				t.Fatalf("50 login metadata batches invalidated admission: epoch = %d", got)
			}
		})
	}
	for _, q := range []string{
		"UPDATE `players` SET `lastlogin` = ?, `lastip` = ?, `group_id` = ? WHERE `id` = ?",
		"UPDATE `players` SET `online` = ?, `account_id` = ? WHERE `id` = ?",
	} {
		before := r.src.gate.epoch.Load()
		if _, err := r.src.Exec(q); err != nil {
			t.Fatal(err)
		}
		if got := r.src.gate.epoch.Load(); got != before+2 {
			t.Fatalf("player image or policy write %q did not invalidate admission: epoch = %d", q, got)
		}
	}
}

func TestAdmissionAccountEpochStorageIsBounded(t *testing.T) {
	r := newLeaseRig(noWait)
	g := r.src.gate
	accounts := &g.accounts
	const update = "UPDATE accounts SET premdays = ?, lastday = ? WHERE id = ?"
	for id := uint32(1); id <= 1024; id++ {
		if _, err := r.src.Exec(update, 1, 1, id); err != nil {
			t.Fatal(err)
		}
	}
	if len(accounts.ref) != 0 || len(accounts.ver) != 0 || g.epoch.Load() != 0 {
		t.Fatal("unwatched account writes retained entries or advanced the global epoch")
	}
}

func TestAdmissionAccountEpochLifetime(t *testing.T) {
	var accounts accountEpochs
	const id uint32 = 10
	accounts.Watch(id)
	accounts.Watch(id)
	accounts.bumpAccount(id)
	first := accounts.AccountEpoch(id)
	accounts.Unwatch(id)
	if got := accounts.AccountEpoch(id); first == 0 || got != first {
		t.Fatalf("epoch after releasing first watch = %d, want retained epoch %d", got, first)
	}
	accounts.Unwatch(id)
	if len(accounts.ref) != 0 || len(accounts.ver) != 0 {
		t.Fatal("last watch retained account entries")
	}
	accounts.Watch(id)
	accounts.bumpAccount(id)
	if got := accounts.AccountEpoch(id); got <= first {
		t.Fatalf("epoch after watching the account again = %d, want newer than %d", got, first)
	}
	accounts.Unwatch(id)
}

func TestAdmissionTransactionAccountEpoch(t *testing.T) {
	r := newLeaseRig(noWait)
	g := r.src.gate
	accounts := &g.accounts
	const id, other uint32 = 10, 1034
	accounts.Watch(id)
	accounts.Watch(other)
	defer accounts.Unwatch(id)
	defer accounts.Unwatch(other)
	tx, err := r.src.NewScope().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	const update = "UPDATE accounts SET premdays = ? WHERE id = ?"
	if _, err := tx.Exec(update, 1, id); err != nil {
		t.Fatal(err)
	}
	first := accounts.AccountEpoch(id)
	if _, err := tx.Exec(update, 2, id); err != nil {
		t.Fatal(err)
	}
	if got := accounts.AccountEpoch(id); first == 0 || got != first {
		t.Fatalf("transaction advances for the first write only: first %d, second %d", first, got)
	}
	accounts.Unwatch(id)
	accounts.Watch(id)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := accounts.AccountEpoch(id); got <= first {
		t.Fatalf("committing after a new watch yields epoch %d, want newer than %d", got, first)
	}
	if accounts.AccountEpoch(other) != 0 || g.epoch.Load() != 0 {
		t.Fatal("account transaction advanced an unrelated epoch")
	}
}

func TestAdmissionTargetSQLShapes(t *testing.T) {
	for _, tc := range []struct {
		q    string
		args []any
		kind admissionImpact
		id   uint32
	}{
		{q: "iNsErT server_record(record) VALUES (1);", kind: admissionIgnored},
		{q: "REPLACE INTO `server_record` VALUES ('one; two');", kind: admissionIgnored},
		{q: "DELETE FROM server_record WHERE record = 1", kind: admissionIgnored},
		{q: "DELETE FROM `player_items`", kind: admissionGlobal},
		{q: "UPDATE players SET lastlogin = ?, lastip = ? WHERE id = ?", kind: admissionIgnored},
		{q: "UPDATE accounts SET password = ?, salt = lower(?) WHERE id = ?", kind: admissionIgnored},
		{q: "UPDATE accounts SET password = ? WHERE id = ? AND CAST(password AS BLOB) IS ?", kind: admissionIgnored},
		{q: "UPDATE accounts SET premdays = premdays - ?, lastday = max(1, ?) WHERE `id`=? LIMIT 1;",
			args: []any{1, 2, uint32(10)}, kind: admissionAccount, id: 10},
		{q: "UPDATE accounts SET id = ? WHERE id = ?", args: []any{2, 1}, kind: admissionGlobal},
		{q: "UPDATE accounts SET premdays = ? WHERE id = ? OR id = 11", args: []any{1, 10}, kind: admissionGlobal},
		{q: "UPDATE accounts SET premdays = ?2 WHERE id = ?", args: []any{1, 2, 10}, kind: admissionGlobal},
		{q: "UPDATE accounts SET premdays = ? WHERE id = ?", args: []any{1, int64(-1)}, kind: admissionGlobal},
		{q: "UPDATE server_record SET record = 2; UPDATE players SET group_id = 2;", kind: admissionGlobal},
		{q: "SELECT 1 -- ' \n; UPDATE players SET group_id = 2 -- ' ", kind: admissionGlobal},
		{q: "WITH p AS (SELECT 1) UPDATE players SET group_id = 2", kind: admissionGlobal},
	} {
		if kind, id := admissionTarget(tc.q, tc.args...); kind != tc.kind || id != tc.id {
			t.Errorf("%q classified as (%d, %d), want (%d, %d)", tc.q, kind, id, tc.kind, tc.id)
		}
	}
}

func TestAdmissionWorkersUseDatabaseOptions(t *testing.T) {
	for _, tc := range []struct {
		options db.Options
		want    int
	}{
		{db.Options{Type: "SQLite", MaxConns: 8}, 1},
		{db.Options{Type: "mysql"}, 3},
		{db.Options{Type: "mysql", MaxConns: 1}, 1},
		{db.Options{Type: "mysql", MaxConns: 8}, 7},
	} {
		if got := admissionWorkerCount(tc.options); got != tc.want {
			t.Errorf("%s with MaxConns=%d: workers = %d, want %d", tc.options.Type, tc.options.MaxConns, got, tc.want)
		}
	}
}
