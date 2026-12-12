// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server/servertest"
)

type rentBarrier struct {
	persist.HouseRentStore
	committing chan persist.HouseRentBatch
	release    <-chan struct{}
	after      bool
}

func (b rentBarrier) CommitHouseRent(ctx context.Context, plan persist.HouseRentBatch) persist.WorldSaveResult {
	if b.after {
		result := b.HouseRentStore.CommitHouseRent(ctx, plan)
		b.committing <- plan
		<-b.release
		return result
	}
	b.committing <- plan
	<-b.release
	return b.HouseRentStore.CommitHouseRent(ctx, plan)
}

func takeRentResult[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("rent did not reach the expected step")
		var zero T
		return zero
	}
}

func TestHouseRentCompletionLog(t *testing.T) {
	var logs logBuf
	g := NewGame(nil, slog.New(slog.NewTextHandler(&logs, nil)))
	g.Config = testConfig(t, `houseRentPeriod = "daily"`)
	g.Now = func() int64 { return 1700000000000 }

	g.payHouses()
	g.startRent(nil)

	want := []string{"> Paying houses...", "> Houses paid in 0 seconds.", "> Paying houses...", "> Houses paid in 0 seconds."}
	if got := logs.lines(); !slices.Equal(got, want) {
		t.Errorf("rent logs = %q, want %q", got, want)
	}
}

func TestHouseRentPublishesAfterCommitAndPreservesOnlineBalance(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\n")
	t.Cleanup(s.g.CloseWorldWriter)
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
	execWorldFixtureSQL(t, d, "UPDATE players SET balance=500 WHERE id=1")
	gate, start := make(chan struct{}), make(chan persist.HouseRentBatch, 4)
	defer close(gate)
	first, second := make(chan error, 1), make(chan error, 1)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(rentBarrier{HouseRentStore: writer, committing: start, release: gate})
		g.StartWorldWriter()
		h.owner = alice.guid
		alice.setBalance(600)
		g.AdminPayHousesAsync(func(err error) { first <- err })
	})
	plan := takeRentResult(t, start)
	if plan.BankDebit != 100 || plan.Depot != nil {
		t.Errorf("initial charge: debit=%d depot=%v", plan.BankDebit, plan.Depot)
	}
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		if h.paidUntil != 0 || alice.balanceValue() != 600 {
			t.Error("live payment before SQL commit")
		}
		g.AdminPayHousesAsync(func(err error) { second <- err })
		s.pl("Bob").SetBalance(200)
	})
	select {
	case err := <-first:
		t.Fatalf("admin response before commit: %v", err)
	case err := <-second:
		t.Fatalf("second request completed before the first: %v", err)
	default:
	}
	gate <- struct{}{}
	for _, done := range []chan error{first, second} {
		if err := takeRentResult(t, done); err != nil {
			t.Fatal(err)
		}
	}
	s.must(func() {
		if h.paidUntil <= houseScenarioEpoch || s.pl("Alice").Balance() != 500 || s.pl("Bob").Balance() != 200 {
			t.Error("live state after payment")
		}
	})
	if got := loadWorldFixturePlayer(t, store, "Alice").Balance; got != 400 {
		t.Fatalf("durable balance %d, want 400", got)
	}
}

type rentRollback struct {
	persist.HouseRentStore
}

func (rentRollback) CommitHouseRent(_ context.Context, plan persist.HouseRentBatch) persist.WorldSaveResult {
	return persist.WorldSaveResult{ID: plan.ID, Outcome: persist.WorldSaveRolledBack, Err: errors.New("injected rent rollback")}
}

func TestHouseRentIndeterminateKeepsPersistenceGateClosed(t *testing.T) {
	s, _, _, _, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\n")
	s.must(func() {
		g := s.g
		injected := errors.New("unknown rent commit outcome")
		job := &saveJob{done: make(chan struct{}), result: persist.WorldSaveResult{Outcome: persist.WorldSaveIndeterminate, Err: injected}}
		close(job.done)
		g.saves.active.Store(job)
		g.finishRentCommit(&rentRound{commit: &rentCommit{job: job, finish: func(error) {}}})
		if g.curState() != GAMESTATE_SHUTDOWN || !errors.Is(g.WaitForWorldPersistence(), injected) {
			t.Error("indeterminate rent released the persistence gate")
		}
	})
}

func TestHouseRentGlobalSaveResumesAfterAdminCommit(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\n")
	t.Cleanup(s.g.CloseWorldWriter)
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
	execWorldFixtureSQL(t, d, "UPDATE players SET balance=500 WHERE id=1")
	done := make(chan error, 1)
	reopened := make(chan struct{})
	var reopen sync.Once
	var previousTrace func(string)
	normalStep := "state:" + strconv.Itoa(int(GAMESTATE_NORMAL))
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(rentRollback{writer})
		g.StartWorldWriter()
		h.owner = 1
		s.pl("Alice").setBalance(500)
		g.globalSave()
		if err := g.drainRent(); err == nil {
			t.Error("global save accepted a rolled back rent")
		}
		if g.curState() != GAMESTATE_CLOSING || !g.saves.globalRentFailed || h.paidUntil != 0 || s.pl("Alice") == nil {
			t.Errorf("global save advanced before successful rent: state=%v due=%d", g.curState(), h.paidUntil)
		}
		if g.SetGameStateNow(GAMESTATE_NORMAL) || g.curState() != GAMESTATE_CLOSING {
			t.Error("admin opened the world during global save")
		}
		g.SetHouseRentStore(writer)
		previousTrace = g.trace
		g.trace = func(step string) {
			if step == normalStep {
				reopen.Do(func() { close(reopened) })
			}
		}
		g.AdminPayHousesAsync(func(err error) { done <- err })
	})
	if err := takeRentResult(t, done); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reopened:
	case <-servertest.Deadline(t):
		t.Fatal("world did not reopen after the rent commit")
	}
	s.must(func() {
		g := s.g
		if g.curState() != GAMESTATE_NORMAL || g.saves.globalRent || h.paidUntil <= houseScenarioEpoch || s.pl("Alice") != nil {
			t.Errorf("global save did not finish after rent: state=%v paidUntil=%d", g.curState(), h.paidUntil)
		}
		g.trace = previousTrace
	})
}

func TestHouseRentEvictionConservesItemsAndWakesSleeper(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		name := "commit"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nuseHouseDataStorage = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=3, warnings=1 WHERE id=1")
			regen := activeCondition{ConditionSpec: ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: 90_000}}
			storedRegen := regen.appendBlob(nil)
			execWorldFixtureSQL(t, d, "UPDATE players SET health=100, healthmax=150, mana=20, manamax=50, soul=10, conditions=? WHERE id=3", storedRegen)
			done := make(chan error, 1)
			var bed, onlineBed, bag, gold *Item
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				var rentStore persist.HouseRentStore = writer
				if rollback {
					rentStore = rentRollback{writer}
				}
				g.SetHouseRentStore(rentStore)
				h.owner, h.warnings = 3, 1
				bed = placeItem(t, g, pos(111, 106, 7), 1768)
				bed.ext.sleeper = 3
				bed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch-900))
				g.bedSleepers[3] = bed
				bob := s.pl("Bob")
				bob.health, bob.healthMax, bob.mana, bob.manaMax = 100, 150, 20, 50
				bob.addCondition(regen.ConditionSpec)
				onlineBed = placeItem(t, g, pos(113, 106, 7), 1768)
				onlineBed.ext.sleeper = bob.guid
				onlineBed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch-900))
				g.bedSleepers[bob.guid] = onlineBed
				bag = placeItem(t, g, pos(112, 106, 7), bagID)
				gold = mustItem(t, g, goldCoin, 25)
				bag.internalAddThing(gold)
				if !g.saveHouseItems() {
					t.Fatal("could not seed the house")
				}
				g.AdminPayHousesAsync(func(err error) { done <- err })
			})
			if err := takeRentResult(t, done); (err != nil) != rollback {
				t.Fatalf("rent result %v, rollback=%v", err, rollback)
			}
			rows := storedCoins(t, d)
			after := loadWorldFixturePlayer(t, store, "Carol")
			s.must(func() {
				bob := s.pl("Bob")
				if rollback {
					if rows.owner != 3 || rows.tile != 25 || rows.depot != 0 || after.Health != 100 || bed.Sleeper() != 3 ||
						!bytes.Equal(after.Conditions, storedRegen) || bob.health != 100 || onlineBed.Sleeper() != bob.guid {
						t.Errorf("rollback changed assets or sleeper: %v health=%d sleeper=%d", rows, after.Health, bed.Sleeper())
					}
					return
				}
				// Virtual sleepers have no active conditions until they enter the map.
				if rows.owner != 0 || rows.tile != 0 || rows.depot != 25 || after.Health != 100 || after.Mana != 20 ||
					after.Soul != 11 || len(after.Conditions) != 0 || h.owner != 0 || bed.Sleeper() != 0 || s.g.bedSleepers[3] != nil {
					t.Errorf("offline eviction: %v health=%d mana=%d soul=%d owner=%d sleeper=%d", rows, after.Health, after.Mana, after.Soul, h.owner, bed.Sleeper())
				}
				if bob.health != 103 || bob.mana != 23 || onlineBed.Sleeper() != 0 || s.g.bedSleepers[bob.guid] != nil {
					t.Errorf("online eviction: health=%d mana=%d sleeper=%d", bob.health, bob.mana, onlineBed.Sleeper())
				}
				if hasParent(bag) || hasParent(gold) {
					t.Error("items moved to the offline depot still have live parents")
				}
			})
		})
	}
}

func TestHouseRentEvictionPreservesUnlinkedOrphan(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\n")
	cut := &crashAt{}
	d, store, writer := crashStore(t, cut, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1, warnings=1 WHERE id=1")
	done := make(chan error, 1)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(writer)
		h.owner, h.warnings = alice.guid, 1
		chest := placeItem(t, g, pos(112, 106, 7), bagID)
		chest.internalAddThing(mustItem(t, g, goldCoin, 25))
		if !g.saveHouseItems() {
			t.Fatal("could not seed the house")
		}
		coin := mustItem(t, g, crystalCoin, 1)
		bag := giveBackpackWithItems(t, g, alice, coin)
		alice.setBalance(40)
		seedSavedPlayer(t, store, alice)
		alice.setBalance(70)
		alice.depot(2).internalAddThing(mustItem(t, g, goldCoin, 7))
		road := cyl{t: g.Map.TileAt(pos(109, 105, 7))}
		moveItemForDurableSave(t, g, cyl{c: bag}, road, coin, indexWhereever, 1)
		cut.fail = 1
		g.removeCreatureDeath(alice)
		*cut = crashAt{}
		state := &g.saves.durable
		key := durableKey{id: alice.guid}
		_, linked := state.links.parent[key]
		if !alice.IsRemoved() || g.playerByGUID(alice.guid) != nil || linked || state.debt[key] == 0 || state.orphans[alice.guid].tp.Record.Balance != 70 {
			t.Fatal("death rollback did not retain a debt-only orphan")
		}
		g.AdminPayHousesAsync(func(err error) { done <- err })
	})
	if err := takeRentResult(t, done); err != nil {
		t.Fatal(err)
	}
	s.must(func() {
		if h.owner != 0 {
			t.Errorf("eviction left the live owner at %d", h.owner)
		}
		if _, orphan := s.g.saves.durable.orphans[1]; orphan {
			t.Error("eviction completed before the orphan was saved")
		}
		if err := s.g.saveWorldNow(false); err != nil {
			t.Fatal(err)
		}
	})
	if got := loadWorldFixturePlayer(t, store, "Alice").Balance; got != 70 {
		t.Errorf("stored balance = %d, want 70", got)
	}
	if rows := storedCoins(t, d); rows.owner != 0 || rows.tile != 0 || rows.depot != 32 || rows.total() != 32 {
		t.Errorf("stored coins after eviction and save = %+v, want 32 in the depot", rows)
	}
}

type rentBatchReader struct {
	testStore
	persist.HouseTileBatchReader
	loads int
	err   error
}

func (s *rentBatchReader) LoadHouseTileBatch(world uint32) (persist.HouseTileBatch, error) {
	s.loads++
	if s.err != nil {
		return persist.HouseTileBatch{}, s.err
	}
	return s.HouseTileBatchReader.LoadHouseTileBatch(world)
}

func TestHouseRentBootCommitsPendingLegacyTransferOnce(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	d, store, writer := crashStore(t, &crashAt{}, false)
	batch := &rentBatchReader{testStore: store, HouseTileBatchReader: store.(persist.HouseTileBatchReader)}
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1, clear=1 WHERE id=1")
	execWorldFixtureSQL(t, d, "INSERT INTO tiles (id, house_id, x, y, z) VALUES (70, 0, 112, 106, 7)")
	execWorldFixtureSQL(t, d, "INSERT INTO tile_items (tile_id, sid, pid, itemtype, count, attributes) VALUES (70, 1, 0, ?, 25, X'')", goldCoin)
	s.must(func() {
		g := s.g
		g.SetPersistence(batch)
		g.SetHouseRentStore(rentRollback{writer})
		if !g.LoadHouseState() {
			t.Fatal("could not read house state")
		}
		if err := g.LoadHouseItemsAtBoot(); err == nil || !h.pending {
			t.Fatalf("pending state after failure: %v pending=%v", err, h.pending)
		}
	})
	checkRentAssets(t, d, 25, 0)
	s.must(func() {
		g := s.g
		g.SetHouseRentStore(writer)
		for i := 0; i < 2; i++ {
			if !g.LoadHouseState() {
				t.Fatal("could not read house state")
			}
			if err := g.LoadHouseItemsAtBoot(); err != nil || h.pending {
				t.Fatalf("successful pending transfer: %v pending=%v", err, h.pending)
			}
		}
	})
	checkRentAssets(t, d, 0, 25)
	if batch.loads != 3 {
		t.Errorf("house batch calls %d, want 3", batch.loads)
	}
}

func checkRentAssets(t *testing.T, d db.DB, tile, depot int64) {
	t.Helper()
	if got := storedCoins(t, d); got.tile != tile || got.depot != depot {
		t.Fatalf("assets: %v, want tile=%d depot=%d", got, tile, depot)
	}
}

func TestHouseRentBootRelationalFallback(t *testing.T) {
	for _, name := range []string{"ambiguous legacy position", "foreign house", "batch failure"} {
		t.Run(name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			batch := &rentBatchReader{testStore: store, HouseTileBatchReader: store.(persist.HouseTileBatchReader)}
			at := pos(112, 106, 7)
			owner := 0
			if name == "foreign house" {
				owner = 2
			}
			execWorldFixtureSQL(t, d, "INSERT INTO tiles (id, house_id, x, y, z) VALUES (70, ?, 112, 106, 7)", owner)
			execWorldFixtureSQL(t, d, "INSERT INTO tile_items (tile_id, sid, pid, itemtype, count, attributes) VALUES (70, 1, 0, ?, 25, X'')", goldCoin)
			switch name {
			case "ambiguous legacy position":
				execWorldFixtureSQL(t, d, "INSERT INTO tiles (id, house_id, x, y, z) VALUES (69, 0, 112, 106, 7)")
				execWorldFixtureSQL(t, d, "INSERT INTO tile_items (tile_id, sid, pid, itemtype, count, attributes) VALUES (69, 1, 0, ?, 62, X'')", goldCoin)
			case "batch failure":
				batch.err = errors.New("could not read house tiles")
			}
			s.must(func() {
				g := s.g
				g.SetHouseRentStore(writer)
				tl := g.Map.TileAt(at)
				before := serializableHouseTileSnapshot(tl)
				if name == "ambiguous legacy position" {
					g.SetPersistence(struct{ testStore }{store})
					if err := g.LoadHouseItemsAtBoot(); err != nil {
						t.Fatal(err)
					}
					want := serializableHouseTileSnapshot(tl)
					if want == before {
						t.Fatal("legacy fallback did not load the tile")
					}
					clearSerializableHouseTileItems(g, tl)
					g.SetPersistence(batch)
					if err := g.LoadHouseItemsAtBoot(); err != nil || serializableHouseTileSnapshot(tl) != want {
						t.Errorf("batch differed from legacy fallback: %v, tile %s, want %s", err, serializableHouseTileSnapshot(tl), want)
					}
					return
				}
				g.SetPersistence(batch)
				err := g.LoadHouseItemsAtBoot()
				if err == nil || batch.err != nil && !errors.Is(err, batch.err) || serializableHouseTileSnapshot(tl) != before || h.quarantined != (name == "foreign house") {
					t.Errorf("invalid batch applied: err=%v quarantine=%v tile=%s", err, h.quarantined, serializableHouseTileSnapshot(tl))
				}
			})
			if name != "ambiguous legacy position" {
				checkRentAssets(t, d, 25, 0)
			}
		})
	}
}

func TestHouseRentBootQuarantinesTruncatedPendingBlob(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = true\n")
	blob := []byte{112, 0, 106, 0, 7, 1}
	s.must(func() {
		h.owner, h.pending = 1, true
		hs.blobs, hs.blobsOK = []persist.HouseBlob{{HouseID: h.id, Data: blob}}, true
		g := s.g
		if err := g.LoadHouseItemsAtBoot(); err == nil || !h.quarantined || !h.pending {
			t.Errorf("truncated pending blob: err=%v quarantine=%v pending=%v", err, h.quarantined, h.pending)
		}
		if len(hs.savedBlobs) != 0 || len(hs.blobs) != 1 || !bytes.Equal(hs.blobs[0].Data, blob) {
			t.Error("boot changed the durable binary source")
		}
	})
}

func runDuringRent(t *testing.T, s *scenario, release chan<- struct{}, f func()) {
	t.Helper()
	entered, exited := make(chan struct{}), make(chan struct{})
	if !s.q.Post(func() {
		close(entered)
		defer close(exited)
		f()
	}) {
		t.Fatal("could not queue the operation")
	}
	takeRentResult(t, entered)
	select {
	case release <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("could not release rent")
	}
	takeRentResult(t, exited)
}

func TestHouseRentReservedBankOperations(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		balance      uint64
		operation    func(*testing.T, *scenario, *House)
		saved        uint64
	}{
		{"deed", "buyableAndSellableHouses = true\nhousesPerAccount = 0\n", 150, func(t *testing.T, s *scenario, h *House) {
			g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
			g.HouseSell(seller, buyer.name)
			if seller.trade.item == nil || seller.trade.house != h || seller.balanceValue() != 50 {
				t.Error("pre-rent charged a second payment or failed to create the deed")
			}
		}, 50},
		{"balance", "", 150, func(t *testing.T, s *scenario, _ *House) {
			p := s.pl("Alice")
			if balance := p.Balance(); balance != 50 {
				t.Errorf("balance before withdrawing = %d, want 50", balance)
			}
			p.SetBalance(p.Balance() - 25)
			if p.balanceValue() != 25 {
				t.Error("withdrawal did not use the published balance")
			}
		}, 50},
		{"full-save", "", 150, func(t *testing.T, s *scenario, _ *House) {
			if !s.pl("Alice").Save(false) {
				t.Error("full player save failed")
			}
		}, 50},
		{"shallow-save", "", 150, func(t *testing.T, s *scenario, _ *House) {
			if !s.pl("Alice").Save(true) {
				t.Error("shallow player save failed")
			}
		}, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\n"+tc.config)
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
			execWorldFixtureSQL(t, d, "UPDATE players SET balance=? WHERE id=1", tc.balance)
			plans, release, done := make(chan persist.HouseRentBatch, 2), make(chan struct{}), make(chan error, 1)
			defer close(release)
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				g.SetHouseRentStore(rentBarrier{writer, plans, release, true})
				h.owner = 1
				s.pl("Alice").setBalance(tc.balance)
				teleportHouseScenarioPlayer(t, g, s.pl("Bob"), pos(109, 105, 7))
				g.AdminPayHousesAsync(func(err error) { done <- err })
			})
			if p := takeRentResult(t, plans); p.BankDebit != 100 {
				t.Fatalf("rent debit = %d", p.BankDebit)
			}
			runDuringRent(t, s, release, func() { tc.operation(t, s, h) })
			if err := takeRentResult(t, done); err != nil {
				t.Fatal(err)
			}
			if got := loadWorldFixturePlayer(t, store, "Alice").Balance; got != tc.saved {
				t.Errorf("durable balance = %d, want %d", got, tc.saved)
			}
		})
	}
}

func TestHouseRentReservedEvictionOperations(t *testing.T) {
	for _, operation := range []string{"bed", "list", "remove", "add", "decay", "start-decay", "full-save"} {
		t.Run(operation, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = false\nuseHouseDataStorage = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1, warnings=1 WHERE id=1")
			plans, release, done := make(chan persist.HouseRentBatch, 2), make(chan struct{}), make(chan error, 1)
			defer close(release)
			var bed, bag, torch *Item
			var window uint32
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				g.SetHouseRentStore(rentBarrier{writer, plans, release, operation == "full-save"})
				h.owner, h.warnings = 1, 1
				teleportHouseScenarioPlayer(t, g, p, pos(111, 106, 7))
				bed = placeItem(t, g, pos(111, 106, 7), 1768)
				if operation == "bed" && !g.canUseBed(bed, p) {
					t.Error("owner could not use the bed before eviction")
				}
				bag = placeItem(t, g, pos(112, 106, 7), bagID)
				torch = mustItem(t, g, 2051, 1)
				bag.internalAddThing(torch)
				if operation == "decay" || operation == "start-decay" {
					torch.SetDuration(32_000)
				}
				if operation == "decay" {
					g.startDecay(torch)
					g.cleanup()
					g.lastBucket = decayBuckets - 1
				}
				p.setEditHouse(h, GuestList)
				window = p.windowTextID
				if !g.saveHouseItems() {
					t.Error("could not seed house items")
				}
				g.AdminPayHousesAsync(func(err error) { done <- err })
			})
			plan := takeRentResult(t, plans)
			if plan.Eviction == nil || plan.Depot == nil {
				t.Fatal("rent did not prepare an eviction")
			}
			if operation == "decay" {
				s.must(func() {
					s.g.StartDecay(torch)
					s.g.checkDecay()
					s.g.checkDecay()
					if torch.Duration() != 32_000 || torch.ext.decayRefs != 1 || torch.Decaying() != DECAYING_TRUE {
						t.Error("decay changed an item reserved for eviction")
					}
				})
			}
			if operation == "start-decay" {
				s.must(func() {
					s.g.StartDecay(bag)
					if !s.g.rentReserved() || bag.Decaying() != DECAYING_FALSE {
						t.Error("starting decay on a non-decaying item changed the reserved state")
					}
				})
			}
			runDuringRent(t, s, release, func() {
				g, p := s.g, s.pl("Alice")
				switch operation {
				case "bed":
					if ret := g.internalUseItem(p, bed.Position(), 0, bed, 0); ret != enums.RET_CANNOTUSETHISOBJECT || bed.Sleeper() != 0 {
						t.Errorf("evicted owner used the bed: %v, sleeper %d", ret, bed.Sleeper())
					}
				case "list":
					g.PlayerUpdateHouseWindow(p.id, 0, window, "Bob")
					if h.guestList.raw != "" {
						t.Error("evicted owner changed the guest list")
					}
				case "remove":
					if ret := g.internalRemoveItem(torch, -1); ret != enums.RET_NOTPOSSIBLE || torch.parentContainer() != bag {
						t.Errorf("removal from the old cylinder: %v", ret)
					}
				case "add":
					it := g.CreateItem(goldCoin, 1)
					if ret, placed := g.AddContainerItem(bag, it); ret != enums.RET_NOTPOSSIBLE || placed {
						t.Errorf("addition into the old cylinder: %v, placed=%v", ret, placed)
					}
				case "decay":
					if !g.waitRentHouse(h.id) {
						t.Error("rent publication failed")
					}
					if torch.Duration() != 32_000 || !sameRentItem(plan.Depot.After[0], itemToRecord(2, p.depot(2))) {
						t.Error("published depot diverges from the committed plan")
					}
					g.checkDecay()
					if torch.Duration() != 16_000 || torch.ext.decayRefs != 0 || torch.Decaying() != DECAYING_FALSE {
						t.Errorf("deferred decay after entering the depot: duration=%d refs=%d state=%d", torch.Duration(), torch.ext.decayRefs, torch.Decaying())
					}
				case "start-decay":
					g.StartDecay(torch)
					if torch.Decaying() != DECAYING_FALSE || torch.ext.decayRefs != 0 || len(g.toDecayItems) != 0 {
						t.Error("decay started for an item whose origin changed during eviction")
					}
					if depot := p.depot(2); rootItem(torch) != depot || !sameRentItem(plan.Depot.After[0], itemToRecord(2, depot)) {
						t.Error("decay started before publication of the committed depot")
					}
				case "full-save":
					if !p.Save(false) {
						t.Error("full player save failed after eviction")
					}
				}
				if h.owner != 0 || rootItem(torch) != p.depot(2) {
					t.Error("eviction did not publish the depot")
				}
			})
			if err := takeRentResult(t, done); err != nil {
				t.Fatal(err)
			}
			rows, err := writer.LoadHouseRentDepot(t.Context(), 1, 2)
			if err != nil || len(rows) != 1 || !sameRentItem(plan.Depot.After[0], rows[0]) {
				t.Errorf("durable depot differs from the committed eviction: %v", err)
			}
		})
	}
}

type rentReconnectClient struct {
	recClient
	accept func()
}

func (c *rentReconnectClient) Accept(id uint32, manager bool) {
	c.accept()
	c.recClient.Accept(id, manager)
}

func TestHouseRentReservedScheduledReconnect(t *testing.T) {
	s, clients, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nreplaceKickOnLogin = true\n")
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
	execWorldFixtureSQL(t, d, "UPDATE players SET balance=150 WHERE id=1")
	plans, release, done := make(chan persist.HouseRentBatch, 2), make(chan struct{}), make(chan error, 1)
	defer close(release)
	scheduler := &vsched{}
	client := &rentReconnectClient{accept: func() {
		if h.paidUntil <= houseScenarioEpoch || s.pl("Alice").balanceValue() != 50 {
			t.Error("accepted reconnect before publishing the rent")
		}
	}}
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.SetEventScheduler(scheduler)
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(rentBarrier{writer, plans, release, true})
		h.owner = 1
		p.setBalance(150)
		g.Login(LoginRequest{Name: p.name, AccountID: p.accountID}, client)
		g.ClientDetached(p.id, clients["Alice"])
		g.AdminPayHousesAsync(func(err error) { done <- err })
	})
	takeRentResult(t, plans)
	runDuringRent(t, s, release, func() {
		scheduler.advance(1000)
		if s.pl("Alice").client != client || s.pl("Alice").isConnecting {
			t.Error("scheduled reconnect did not attach")
		}
	})
	if err := takeRentResult(t, done); err != nil {
		t.Fatal(err)
	}
}

type rentReadProbe struct {
	persist.HouseRentStore
	read   func()
	owners func(map[persist.HouseRentOwnerKey]persist.HouseRentOwner)
	depots func([]persist.ItemRecord) []persist.ItemRecord
}

func (p rentReadProbe) LoadHouseRentHouse(ctx context.Context, world int32, id uint32, format persist.HouseItemsFormat, fallback []uint32) (persist.HouseRentHouse, error) {
	house, err := p.HouseRentStore.LoadHouseRentHouse(ctx, world, id, format, fallback)
	if p.read != nil {
		p.read()
	}
	return house, err
}

func (p rentReadProbe) LoadHouseRentOwners(ctx context.Context, world int32, keys []persist.HouseRentOwnerKey) (map[persist.HouseRentOwnerKey]persist.HouseRentOwner, error) {
	owners, err := p.HouseRentStore.LoadHouseRentOwners(ctx, world, keys)
	if p.owners != nil {
		p.owners(owners)
	}
	return owners, err
}

func (p rentReadProbe) LoadHouseRentDepot(ctx context.Context, guid uint32, slot int32) ([]persist.ItemRecord, error) {
	rows, err := p.HouseRentStore.LoadHouseRentDepot(ctx, guid, slot)
	if p.depots != nil {
		rows = p.depots(rows)
	}
	return rows, err
}

func TestHouseRentRecutsAfterLiveBalanceChangesRoute(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\n")
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
	reading, release, done := make(chan struct{}, 4), make(chan struct{}), make(chan error, 1)
	defer close(release)
	reads := 0
	probe := rentReadProbe{HouseRentStore: writer, read: func() {
		reads++
		reading <- struct{}{}
		if reads == 1 {
			<-release
		}
	}}
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(probe)
		h.owner = 1
		s.pl("Alice").setBalance(0)
		g.AdminPayHousesAsync(func(err error) { done <- err })
	})
	takeRentResult(t, reading)
	s.must(func() { s.pl("Alice").SetBalance(150) })
	release <- struct{}{}
	if err := takeRentResult(t, done); err != nil {
		t.Fatal(err)
	}
	if reads != 3 || loadWorldFixturePlayer(t, store, "Alice").Balance != 50 {
		t.Errorf("expected replan, full save and recut before the debit, got %d reads", reads)
	}
	s.must(func() {
		if h.paidUntil != houseScenarioEpoch+86400 || s.pl("Alice").balanceValue() != 50 {
			t.Error("recut did not publish the bank charge")
		}
	})
}

func TestHouseRentStopsAfterSecondSQLConflict(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\n")
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
	execWorldFixtureSQL(t, d, "UPDATE players SET balance=150 WHERE id=1")
	plans, release, done := make(chan persist.HouseRentBatch, 2), make(chan struct{}), make(chan error, 1)
	defer close(release)
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.SetHouseRentStore(rentBarrier{writer, plans, release, false})
		h.owner = 1
		s.pl("Alice").setBalance(150)
		g.AdminPayHousesAsync(func(err error) { done <- err })
	})
	for _, balance := range []uint64{150, 151} {
		if plan := takeRentResult(t, plans); plan.BankDebit != 100 || plan.Owner.Balance != balance {
			t.Fatalf("reservation: debit=%d balance=%d want=%d", plan.BankDebit, plan.Owner.Balance, balance)
		}
		execWorldFixtureSQL(t, d, "UPDATE players SET balance=? WHERE id=1", balance+1)
		release <- struct{}{}
	}
	if err := takeRentResult(t, done); !errors.Is(err, persist.ErrHouseRentChanged) {
		t.Fatalf("second conflict did not finish the round: %v", err)
	}
	if got := loadWorldFixturePlayer(t, store, "Alice").Balance; got != 152 {
		t.Errorf("failed rent changed durable balance: %d", got)
	}
	s.must(func() {
		if h.paidUntil != 0 || s.pl("Alice").balanceValue() != 150 {
			t.Error("failed rent published changes")
		}
	})
}

func TestHouseRentRecutsWhenOwnerAndSleeperSaveDiffer(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nuseHouseDataStorage = false\n")
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=3, warnings=1 WHERE id=1")
	reading, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan error, 1)
	defer close(release)
	calls := 0
	probe := rentReadProbe{HouseRentStore: writer, owners: func(owners map[persist.HouseRentOwnerKey]persist.HouseRentOwner) {
		calls++
		if calls == 1 {
			key := persist.HouseRentOwnerKey{ID: 3}
			stale := owners[key]
			stale.Save = false
			owners[key] = stale
			reading <- struct{}{}
			<-release
		}
	}}
	var bed *Item
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(probe)
		h.owner, h.warnings = 3, 1
		bed = placeItem(t, g, pos(111, 106, 7), 1768)
		bed.ext.sleeper = 3
		bed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch-900))
		g.bedSleepers[3] = bed
		if !g.saveHouseItems() {
			t.Error("could not seed the sleeper")
		}
		g.AdminPayHousesAsync(func(err error) { done <- err })
	})
	takeRentResult(t, reading)
	release <- struct{}{}
	if err := takeRentResult(t, done); err != nil {
		t.Fatal(err)
	}
	s.must(func() {
		if calls != 2 || h.owner != 0 || bed.Sleeper() != 0 {
			t.Errorf("eviction did not recut: reads=%d owner=%d sleeper=%d", calls, h.owner, bed.Sleeper())
		}
	})
}

func TestHouseRentProtectsAnomalousHouseAndFinishesGlobalSave(t *testing.T) {
	for _, anomaly := range []string{"missing-account", "multiple-depots", "irreproducible-depot"} {
		t.Run(anomaly, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\nhouseNeedPremium = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (2, 3, 'Second')")
			execWorldFixtureSQL(t, d, "UPDATE players SET balance=200 WHERE id=3")
			probe := rentReadProbe{HouseRentStore: writer}
			switch anomaly {
			case "missing-account":
				probe.owners = func(owners map[persist.HouseRentOwnerKey]persist.HouseRentOwner) {
					key := persist.HouseRentOwnerKey{ID: 1}
					owner := owners[key]
					owner.AccountFound = false
					owners[key] = owner
				}
			case "multiple-depots":
				probe.depots = func([]persist.ItemRecord) []persist.ItemRecord {
					return []persist.ItemRecord{{ID: uint16(enums.ITEM_LOCKER)}, {ID: uint16(enums.ITEM_LOCKER)}}
				}
			case "irreproducible-depot":
				probe.depots = func([]persist.ItemRecord) []persist.ItemRecord { return []persist.ItemRecord{{ID: goldCoin}} }
			}
			var drained chan error
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				g.SetHouseRentStore(probe)
				h.owner = 1
				second := g.Houses.Get(2, true)
				second.owner, second.townID, second.rent = 3, 2, 100
				s.pl("Alice").setBalance(0)
				g.globalSave()
				drained = make(chan error, 1)
				g.saves.rentRound.requests = append(g.saves.rentRound.requests, rentRequest{done: func(err error) {
					if g.saves.rentRound.protected != 1 {
						t.Error("anomalous house was not counted in the rent summary")
					}
					drained <- err
				}})
			})
			if err := takeRentResult(t, drained); err != nil {
				t.Fatal(err)
			}
			s.must(func() {
				if g := s.g; g.curState() != GAMESTATE_NORMAL || h.owner != 1 || h.paidUntil != 0 || g.Houses.Get(2, false).paidUntil != houseScenarioEpoch+86400 {
					t.Errorf("global save after protected house: state=%v first owner=%d paidUntil=%d second paidUntil=%d", g.curState(), h.owner, h.paidUntil, g.Houses.Get(2, false).paidUntil)
				}
			})
			if got := loadWorldFixturePlayer(t, store, "Carol").Balance; got != 100 {
				t.Errorf("second house did not pay, balance=%d", got)
			}
		})
	}
}

func TestHouseRentScheduledRules(t *testing.T) {
	for _, tc := range []struct {
		config string
		word   string
		limit  uint32
	}{
		{"daily", "daily", 1}, {"weekly", "weekly", 3}, {"monthly", "monthly", 7}, {"yearly", "annual", 14},
	} {
		t.Run(tc.config, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = '"+tc.config+"'\nbankSystem = false\nuseHouseDataStorage = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				g.SetHouseRentStore(writer)
				h.owner = 1
			})
			for n := uint32(0); n < tc.limit; n++ {
				done := make(chan error, 1)
				now := houseScenarioEpoch + int64(n)*86400
				s.must(func() {
					clockAt(s.g, now*1000)
					s.g.AdminPayHousesAsync(func(err error) { done <- err })
				})
				if err := takeRentResult(t, done); err != nil {
					t.Fatal(err)
				}
				s.must(func() {
					p := s.pl("Alice")
					top := p.depot(2).Contents()[0]
					want := fmt.Sprintf("Warning!\nThe %s rent of 100 gold for your house \"Rhyves Flats 14\" has to be paid. Have it within %d days or you will lose your house.", tc.word, tc.limit-n)
					if got, _ := top.attrs.String("text"); top.ID != uint16(enums.ITEM_LETTER_STAMPED) || got != want {
						t.Errorf("rent warning %d: item=%d text=%q", n, top.ID, got)
					}
					if h.warnings != n+1 || h.lastWarning != now || h.owner != 1 {
						t.Errorf("rent warning %d did not publish metadata", n)
					}
				})
			}
			done := make(chan error, 1)
			s.must(func() {
				clockAt(s.g, (houseScenarioEpoch+int64(tc.limit)*86400)*1000)
				s.g.AdminPayHousesAsync(func(err error) { done <- err })
			})
			if err := takeRentResult(t, done); err != nil {
				t.Fatal(err)
			}
			s.must(func() {
				if h.owner != 0 {
					t.Error("rent warning limit did not evict the owner")
				}
			})
		})
	}
}

func TestHouseRentPaymentRules(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		bank, offline, noSave, exempt, evict bool
		extra                                string
		balance, wantBalance, wantDepot      uint64
		coin                                 uint16
	}{
		{name: "bank", bank: true, balance: 150, wantBalance: 50},
		{name: "bank disabled and coin change", balance: 150, wantBalance: 150, coin: crystalCoin, wantDepot: 9900},
		{name: "insufficient bank and sufficient depot", bank: true, balance: 50, wantBalance: 50, coin: platinumCoin},
		{name: "exempt", bank: true, exempt: true, balance: 150, wantBalance: 150},
		{name: "premium required", offline: true, evict: true, extra: "houseNeedPremium = true\n"},
		{name: "inactive", evict: true, extra: "houseCleanOld = 86400\n"},
		{name: "online saving disabled", bank: true, noSave: true, balance: 150, wantBalance: 150},
		{name: "offline saving disabled", offline: true, noSave: true, coin: crystalCoin, wantDepot: 10000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fmt.Sprintf("houseRentPeriod = 'daily'\nuseHouseDataStorage = false\nbankSystem = %t\nhouseNeedPremium = false\nhouseCleanOld = 0\n%s", tc.bank, tc.extra)
			s, _, _, h, _ := newHouseScenario(t, cfg)
			d, store, writer := crashStore(t, &crashAt{}, false)
			guid, name := uint32(1), "Alice"
			if tc.offline {
				guid, name = 3, "Carol"
			}
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=? WHERE id=1", guid)
			done := make(chan error, 1)
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				g.SetHouseRentStore(writer)
				h.owner = guid
				p := s.pl(name)
				if tc.offline {
					p, _ = g.loadVirtualPlayer(name)
					if p == nil {
						t.Fatal("could not load the owner")
					}
					defer g.releaseVirtual(p)
				}
				p.setBalance(tc.balance)
				p.lastLogin = houseScenarioEpoch - 86400
				p.premiumDays = 0
				if tc.exempt {
					p.group = &datapack.Group{CustomFlags: uint64(1) << enums.PlayerCustomFlag_IgnoreHouseRent}
				}
				if tc.coin != 0 {
					p.depot(2).internalAddThing(mustItem(t, g, tc.coin, 1))
				}
				rec := p.toRecord()
				if !store.SavePlayer(&rec, false, false) {
					t.Fatal("could not persist the owner")
				}
				if tc.noSave {
					execWorldFixtureSQL(t, d, "UPDATE players SET save=0 WHERE id=?", guid)
					p.saving = false
				}
				g.AdminPayHousesAsync(func(err error) { done <- err })
			})
			if err := takeRentResult(t, done); err != nil {
				t.Fatal(err)
			}
			if got := loadWorldFixturePlayer(t, store, name).Balance; got != tc.wantBalance {
				t.Errorf("durable balance=%d, want %d", got, tc.wantBalance)
			}
			s.must(func() {
				g := s.g
				p, _ := g.loadVirtualPlayer(name)
				if p == nil {
					t.Fatal("could not reload the owner")
				}
				defer g.releaseVirtual(p)
				if got := g.getMoney(cyl{c: p.depot(2)}); got != tc.wantDepot {
					t.Errorf("durable depot=%d, want %d", got, tc.wantDepot)
				}
				if !tc.offline && (s.pl(name).Balance() != tc.wantBalance || g.getMoney(cyl{c: s.pl(name).depot(2)}) != tc.wantDepot) {
					t.Error("online assets differ from SQL")
				}
				wantPaid := !tc.evict && !tc.exempt && !tc.noSave
				if (h.owner == 0) != tc.evict || (h.paidUntil == houseScenarioEpoch+86400) != wantPaid || h.warnings != 0 {
					t.Errorf("rent metadata: owner=%d paidUntil=%d warnings=%d", h.owner, h.paidUntil, h.warnings)
				}
			})
		})
	}
}

func TestHouseRentEvictionPreservesStackAttributes(t *testing.T) {
	for _, depotCount := range []uint16{0, 90} {
		t.Run(fmt.Sprint(depotCount), func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nuseHouseDataStorage = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1, warnings=1 WHERE id=1")
			done := make(chan error, 1)
			var gold *Item
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.SetPersistence(store)
				g.SetWorldSaveWriter(writer, nil)
				g.SetHouseRentStore(writer)
				h.owner, h.rent, h.warnings = 1, 1000, 1
				gold = placeItem(t, g, pos(112, 106, 7), goldCoin)
				gold.SetItemCount(25)
				gold.attrs.SetString("description", "a marked stack")
				if depotCount != 0 {
					p.depot(2).internalAddThing(mustItem(t, g, goldCoin, depotCount))
				}
				rec := p.toRecord()
				if !store.SavePlayer(&rec, false, false) || !g.saveHouseItems() {
					t.Fatal("could not persist the rent source")
				}
				g.AdminPayHousesAsync(func(err error) { done <- err })
			})
			if err := takeRentResult(t, done); err != nil {
				t.Fatal(err)
			}
			checkRentAssets(t, d, 0, int64(depotCount)+25)
			s.must(func() {
				g := s.g
				p, _ := g.loadVirtualPlayer("Alice")
				if p == nil {
					t.Fatal("could not reload the owner")
				}
				defer g.releaseVirtual(p)
				for _, it := range p.depot(2).Contents() {
					if description, _ := it.attrs.String("description"); description == "a marked stack" {
						want := uint16(25)
						if depotCount != 0 {
							want = 15
						}
						if it.ItemCount() != want || !sameRentItem(itemToRecord(0, it), itemToRecord(0, gold)) || gold.parentContainer() != s.pl("Alice").depot(2) {
							t.Errorf("stack remainder: stored=%v live=%v want=%d", it.ItemCount(), gold.ItemCount(), want)
						}
						return
					}
				}
				t.Error("durable depot lost the stack description")
			})
		})
	}
}

func TestHouseRentDrainCancelsReadAfterGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGame(nil, nil)
		g.saves.shuttingDown = true
		var reported error
		r := &rentRound{start: g.now(), requests: []rentRequest{{done: func(err error) { reported = err }}}}
		g.saves.rentRound = r

		entered := make(chan struct{})
		released := make(chan struct{})
		rentReadAsync(g, r, func(ctx context.Context) (int, error) {
			close(entered)
			<-ctx.Done()
			close(released)
			return 0, ctx.Err()
		}, func(int, error) { t.Error("canceled rent read was applied") })
		<-entered

		grace := time.Second
		start := time.Now()
		if err := g.drainRentWithGrace(grace); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("drain error = %v, want deadline exceeded", err)
		}
		if elapsed := time.Since(start); elapsed != grace {
			t.Errorf("canceled read after %s, want %s", elapsed, grace)
		}
		if !rentReady(released) || g.saves.rentRound != nil || !errors.Is(reported, context.DeadlineExceeded) {
			t.Errorf("drain left a pending read or round, or reported %v", reported)
		}
	})
}

type rentShutdownStore struct {
	persist.HouseRentStore
	first   chan struct{}
	release <-chan struct{}
	err     error
	commits int
}

func (s *rentShutdownStore) CommitHouseRent(ctx context.Context, plan persist.HouseRentBatch) persist.WorldSaveResult {
	s.commits++
	if s.commits == 1 {
		close(s.first)
		<-s.release
		return persist.WorldSaveResult{ID: plan.ID, Outcome: persist.WorldSaveRolledBack, Err: s.err}
	}
	return s.HouseRentStore.CommitHouseRent(ctx, plan)
}

func TestHouseRentNativeShutdownDrainsAndRunsFinalRent(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nbankSystem = true\nuseHouseDataStorage = false\nhouseNeedPremium = false\n")
	d, store, writer := crashStore(t, &crashAt{}, false)
	execWorldFixtureSQL(t, d, "UPDATE houses SET owner=1 WHERE id=1")
	execWorldFixtureSQL(t, d, "UPDATE players SET balance=150 WHERE id=1")
	release := make(chan struct{})
	defer close(release)
	probe := &rentShutdownStore{HouseRentStore: writer, first: make(chan struct{}), release: release, err: errors.New("initial rent rolled back")}
	admin := make(chan error, 1)
	var shutdown error
	var steps []string
	s.must(func() {
		g := s.g
		g.SetPersistence(store)
		g.SetWorldSaveWriter(writer, nil)
		g.SetHouseRentStore(probe)
		h.owner = 1
		s.pl("Alice").setBalance(150)
		g.trace = func(step string) {
			if strings.HasPrefix(step, "shutdown:") {
				steps = append(steps, step)
			}
		}
		g.AdminPayHousesAsync(func(err error) { admin <- err })
	})
	takeRentResult(t, probe.first)
	runDuringRent(t, s, release, func() { shutdown = s.g.ShutdownPersistence(true) })
	if err := takeRentResult(t, admin); !errors.Is(err, probe.err) || !errors.Is(shutdown, probe.err) {
		t.Errorf("initial rollback reported as admin=%v shutdown=%v", err, shutdown)
	}
	want := []string{"shutdown:event", "shutdown:kick", "shutdown:payHouses", "shutdown:save"}
	if !slices.Equal(steps, want) || probe.commits != 2 || s.g.curState() != GAMESTATE_SHUTDOWN {
		t.Errorf("native shutdown: steps=%v commits=%d state=%v", steps, probe.commits, s.g.curState())
	}
	if got := loadWorldFixturePlayer(t, store, "Alice").Balance; got != 50 {
		t.Errorf("durable balance after final rent=%d, want 50", got)
	}
}

// kcVirtual reloads the player to inspect the persisted depot.
func loadOfflinePlayerDepot(t *testing.T, s *scenario, name string, town uint32) (*Player, *Item) {
	t.Helper()
	rec, ok := s.store.LoadPlayer(name, false)
	if !ok {
		t.Fatalf("player %s does not exist in the Store", name)
	}
	p := s.g.newPlayer(name, nil)
	p.applyFull(&rec)
	return p, p.depot(town)
}

func stampedDepotLetters(locker *Item) []string {
	var out []string
	for _, it := range locker.Contents() {
		if it.ID == uint16(enums.ITEM_LETTER_STAMPED) {
			out = append(out, it.text())
		}
	}
	return out
}

func TestHouseRentSendsDailyWarningsAndEvictsAfterMissedPayments(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "houseRentPeriod = \"daily\"\nhouseNeedPremium = false\nhouseCleanOld = 0\nbankSystem = false\n")
	s.store.add("Carol", s.record(3, pos(110, 105, 7)))
	var stuff *Item
	s.must(func() {
		g := s.g
		h.owner, h.lastWarning = 3, houseScenarioEpoch
		h.SetAccessList(GuestList, "Bob", g.houseLookup())
		stuff = placeItem(t, g, pos(111, 106, 7), find(t, g, "pickupable", func(it *items.ItemType) bool {
			return it.Pickupable && it.Moveable && !it.Stackable && !it.IsContainer() && it.Group == items.GroupNone && it.Type == items.TypeNone
		}))
		g.payHouses()
		if h.warnings != 0 || h.lastWarning != houseScenarioEpoch || s.store.saves != 0 {
			t.Errorf("in T there is no warning: %s (%d saves)", houseDesc(h), s.store.saves)
		}
	})
	s.must(func() { clockAt(s.g, (houseScenarioEpoch+86400)*1000); s.g.payHouses() })
	s.must(func() {
		if h.warnings != 1 || h.lastWarning != houseScenarioEpoch+86400 || h.owner != 3 {
			t.Errorf("in T+86400: %s", houseDesc(h))
		}
		_, locker := loadOfflinePlayerDepot(t, s, "Carol", 2)
		want := "Warning!\nThe daily rent of 100 gold for your house \"Rhyves Flats 14\" has to be paid. Have it within 1 days or you will lose your house."
		if got := stampedDepotLetters(locker); len(got) != 1 || got[0] != want {
			t.Errorf("card in city locker 2: %q", got)
		}
		if s.store.saves != 1 {
			t.Errorf("the virtual is saved only because it received the card: %d saves", s.store.saves)
		}
	})
	s.must(func() { clockAt(s.g, (houseScenarioEpoch+172800)*1000); s.g.payHouses() })
	s.must(func() {
		if h.owner != 0 || h.paidUntil != 0 || h.warnings != 0 || h.lastWarning != 0 {
			t.Errorf("on T+172800 eviction: %s", houseDesc(h))
		}
		if l, _ := h.AccessList(GuestList); l != "" {
			t.Errorf("empty eviction lists: %q", l)
		}
		_, locker := loadOfflinePlayerDepot(t, s, "Carol", 2)
		if !stuff.IsRemoved() && stuff.tile != nil && stuff.tile.House() == h {
			t.Error("the item of the house should have gone to the old owner's locker")
		}
		if len(locker.Contents()) < 3 {
			t.Errorf("old owner locker: %d items", len(locker.Contents()))
		}
		if n := len(hs.saveHouse); n == 0 || hs.saveHouse[n-1].Owner != 0 {
			t.Errorf("Store.SaveHouse dump: %+v", hs.saveHouse)
		}
	})
}

func TestHouseRentPersistsOfflineOwnersDepotPayment(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = \"daily\"\nhouseNeedPremium = false\nhouseCleanOld = 0\nbankSystem = false\n")
	s.store.add("Carol", s.record(3, pos(110, 105, 7)))
	s.must(func() {
		g := s.g
		p, locker := loadOfflinePlayerDepot(t, s, "Carol", 2)
		locker.internalAddThing(mustItem(t, g, platinumCoin, 1))
		rec := p.toRecord()
		s.store.add("Carol", rec)
		saves := s.store.saves
		clockAt(g, (houseScenarioEpoch+86400)*1000)
		h.owner, h.lastWarning = 3, houseScenarioEpoch
		if !g.payHouse(h, houseScenarioEpoch+86400, 0) {
			t.Fatal("payHouse with the rental in the depot → true")
		}
		if h.paidUntil != houseScenarioEpoch+172800 {
			t.Errorf("paidUntil = %d, expected %d (now + 86400)", h.paidUntil, houseScenarioEpoch+172800)
		}
		if s.store.saves != saves+1 {
			t.Error("the offline owner must be saved after debit")
		}
		_, again := loadOfflinePlayerDepot(t, s, "Carol", 2)
		if got := g.getMoney(cyl{c: again}); got != 0 {
			t.Errorf("depot balance after rent: %d, expected 0", got)
		}
		if !g.payRent(p, h, 0, 0) || h.paidUntil != houseScenarioEpoch+172800 {
			t.Error("paidUntil > 0 skips payment when _time = 0 (unchanged)")
		}
	})
}

func TestHouseRentChargesFullAmountAndWrapsPaymentTime(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = \"daily\"\nbankSystem = true\n")
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		h.owner, h.rent, h.warnings = 1, 0xFFFFFFF0, 3
		alice.rec.Balance = 20
		now := int64(1)<<32 + 50
		if g.payRent(alice, h, 0x20, now) || alice.rec.Balance != 20 || h.paidUntil != 0 {
			t.Fatal("more bid rent exceeds the balance of 20")
		}
		alice.rec.Balance = 0x1_0000_0010 + 4
		if !g.payRent(alice, h, 0x20, now) || alice.rec.Balance != 4 {
			t.Fatalf("balance after full debit: %d, expected 4", alice.rec.Balance)
		}
		if h.paidUntil != 50+86400 {
			t.Errorf("paidUntil = %d, expected %d ((uint32)_time + 86400)", h.paidUntil, 50+86400)
		}
		if h.warnings != 3 {
			t.Errorf("the notices did not fail to pay (maintained, house.cpp:796–844): %d", h.warnings)
		}
	})
}

func TestHouseRentExpirationsFollowConfiguredPeriod(t *testing.T) {
	for _, c := range []struct {
		cfg  string
		want int64
	}{{"daily", 86400}, {"WEEKLY", 7 * 86400}, {"Monthly", 30 * 86400}, {"yearly", 365 * 86400}, {"never", 0}, {"bogus", 0}} {
		s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = \""+c.cfg+"\"\nbankSystem = true\n")
		s.must(func() {
			g, alice := s.g, s.pl("Alice")
			h.owner = 1
			alice.rec.Balance = 1000
			g.payHouse(h, houseScenarioEpoch, 0)
			want := int64(0)
			if c.want != 0 {
				want = houseScenarioEpoch + c.want
			}
			if h.paidUntil != want {
				t.Errorf("%s: paidUntil = %d, expected %d", c.cfg, h.paidUntil, want)
			}
			if c.want == 0 && alice.rec.Balance != 1000 {
				t.Errorf("%s: NEVER does not charge", c.cfg)
			}
		})
	}
}

func TestHouseRentEvictsMissingIneligibleAndInactiveOwners(t *testing.T) {
	const base = "houseRentPeriod = \"daily\"\nbankSystem = false\n"
	for _, c := range []struct {
		name  string
		cfg   string
		setup func(s *scenario, h *House, hs *houseStore)
		evict bool
	}{
		{"hall without a guild owner", "guildHalls = true\n", func(s *scenario, h *House, hs *houseStore) { h.guild, h.owner = true, 7 }, true},
		{"hall with a guild owner", "guildHalls = true\n", func(s *scenario, h *House, hs *houseStore) {
			h.guild, h.owner, hs.guildOwners[7] = true, 7, 3
		}, false},
		{"owner without a name", "", func(s *scenario, h *House, hs *houseStore) { h.owner = 99 }, true},
		{"without premium", "houseNeedPremium = true\n", func(s *scenario, h *House, hs *houseStore) {
			h.owner = 3
			rec := s.store.get(3)
			rec.PremiumDays = 0
			s.store.add("Carol", rec)
		}, true},
		{"premium ok", "houseNeedPremium = true\n", func(s *scenario, h *House, hs *houseStore) { h.owner = 3 }, false},
		{"houseCleanOld elapsed", "houseCleanOld = 2592000\n", func(s *scenario, h *House, hs *houseStore) { h.owner = 3 }, true},
		{"houseCleanOld recente", "houseCleanOld = 2592000\n", func(s *scenario, h *House, hs *houseStore) {
			h.owner = 3
			rec := s.store.get(3)
			rec.LastLogin = houseScenarioEpoch - 100
			s.store.add("Carol", rec)
		}, false},
	} {
		s, _, hs, h, _ := newHouseScenario(t, base+c.cfg)
		s.store.add("Carol", s.record(3, pos(110, 105, 7)))
		s.must(func() {
			c.setup(s, h, hs)
			h.lastWarning = houseScenarioEpoch
			g := s.g
			if g.payHouse(h, houseScenarioEpoch, 0) {
				t.Errorf("%s: no money rent is not paid", c.name)
			}
			if evicted := h.owner == 0; evicted != c.evict {
				t.Errorf("%s: evicted = %v, expected %v (%s)", c.name, evicted, c.evict, houseDesc(h))
			}
		})
	}
}

type rejectedOfflinePlayerSaveStore struct {
	testStore
}

func (s rejectedOfflinePlayerSaveStore) SavePlayer(rec *persist.PlayerRecord, preSave, shallow bool) bool {
	saved := s.testStore.SavePlayer(rec, preSave, shallow)
	return saved && rec.GUID != 3
}

func TestOfflineRentDurabilitySQLite(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bank      bool
		reject    bool
		noSave    bool
		commitErr bool
	}{
		{name: "bank", bank: true},
		{name: "depot"},
		{name: "write rejected", bank: true, reject: true},
		{name: "bank save disabled", bank: true, noSave: true},
		{name: "depot save disabled", noSave: true},
		{name: "debit committed with reported error", bank: true, commitErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nhouseNeedPremium = false\nhouseCleanOld = 0\nbankSystem = "+strconv.FormatBool(tc.bank)+"\n")
			d, store := newSQLiteWorldFixtureStore(t)
			if tc.bank {
				execWorldFixtureSQL(t, d, "UPDATE players SET balance = 500 WHERE id = 3")
			}
			if tc.reject {
				execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_rent BEFORE UPDATE OF balance ON players WHEN OLD.id = 3 BEGIN SELECT RAISE(ABORT, 'rent write rejected'); END")
			}
			s.must(func() {
				g := s.g
				g.SetPersistence(store)
				if !tc.bank {
					owner, _ := g.loadVirtualPlayer("Carol")
					if owner == nil {
						t.Fatal("could not load the owner")
					}
					owner.depot(2).internalAddThing(mustItem(t, g, platinumCoin, 2))
					if !g.saveVirtual(owner) {
						t.Fatal("could not seed the depot")
					}
					g.releaseVirtual(owner)
				}
				if tc.noSave {
					execWorldFixtureSQL(t, d, "UPDATE players SET save = 0 WHERE id = 3")
				}
				if tc.commitErr {
					g.SetPersistence(rejectedOfflinePlayerSaveStore{store})
				}
				h.owner = 3
				wantPaid := !tc.reject && !tc.noSave
				if paid := g.payHouse(h, houseScenarioEpoch, 0); paid != wantPaid {
					t.Errorf("payHouse = %t, want %t", paid, wantPaid)
				}
				deadline := int64(houseScenarioEpoch + 86400)
				if !wantPaid {
					deadline = 0
				}
				if h.paidUntil != deadline {
					t.Errorf("paidUntil = %d, want %d", h.paidUntil, deadline)
				}
				owner, _ := g.loadVirtualPlayer("Carol")
				if owner == nil {
					t.Fatal("could not reload the owner")
				}
				defer g.releaseVirtual(owner)
				if tc.bank {
					want := uint64(400)
					if !wantPaid {
						want = 500
					}
					if got := owner.Balance(); got != want {
						t.Errorf("stored balance = %d, want %d", got, want)
					}
				} else {
					want := uint64(100)
					if !wantPaid {
						want = 200
					}
					if got := g.getMoney(cyl{c: owner.depot(2)}); got != want {
						t.Errorf("stored depot money = %d, want %d", got, want)
					}
				}
			})
		})
	}
}

func TestStoreFailureRent(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = 'daily'\nhouseNeedPremium = false\nhouseCleanOld = 0\nbankSystem = true\n")
	d, store := newPersistenceFaultFixture(t, s)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 3, 'House')")
	rng := rand.New(rand.NewPCG(persistenceFaultSeed, 2))
	s.must(func() { h.owner = 3 })
	now := int64(houseScenarioEpoch)
	checkPersistenceFaultCycles(t, s, persistenceFaultCycles, "rent", func() error {
		old, err := loadPlayerForRollbackCheck(store.testStore, "Carol")
		if err != nil {
			return err
		}
		now += 86400
		mode := rng.IntN(4)
		switch mode {
		case 1, 2:
			store.fault = randomPlayerSaveFault(rng, 3, 1)
		case 3:
			store.fault = persistenceWriteFault{at: "Carol", left: 1}
		}
		wantPaid := mode == 0
		wantDeadline := h.paidUntil
		if wantPaid {
			wantDeadline = now + 86400
			old.Balance -= uint64(h.rent)
		}
		if paid := s.g.payHouse(h, now, 0); paid != wantPaid || h.paidUntil != wantDeadline || h.owner != 3 {
			return fmt.Errorf("rent mode=%d paid=%t deadline=%d owner=%d, want %t/%d/3", mode, paid, h.paidUntil, h.owner, wantPaid, wantDeadline)
		}
		if (store.fault.hit == 1) != (mode != 0) {
			return fmt.Errorf("rent fault coverage: mode=%d hits=%d", mode, store.fault.hit)
		}
		store.fault = persistenceWriteFault{}
		return checkPlayerRollbackRecord(store.testStore, "Carol", old)
	})
}

func TestHouseRentAndAuctionWrites(t *testing.T) {
	s, _, _, h, _ := newHouseScenario(t, "houseRentPeriod = \"daily\"\nbankSystem = true\n")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		const rent, bid = uint32(0xFFFFFFF0), uint32(0x20)
		const amount = uint64(rent) + uint64(bid)
		h.owner, h.rent = 1, rent
		p.rec.Balance = 20
		if g.payRent(p, h, bid, houseScenarioEpoch) || p.rec.Balance != 20 || h.paidUntil != 0 {
			t.Fatal("the most bid rent should not fit in a balance of 20")
		}
		p.rec.Balance = amount + 20
		if !g.payRent(p, h, bid, houseScenarioEpoch) || p.rec.Balance != 20 || h.paidUntil != houseScenarioEpoch+86400 {
			t.Fatalf("expected recovery=%d balance=%d paid up to=%d", amount, p.rec.Balance, h.paidUntil)
		}
	})
}
