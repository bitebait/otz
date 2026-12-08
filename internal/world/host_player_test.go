// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestBankTransferOnlineIsDurable(t *testing.T) {
	s, _ := combatScenario(t, "bankSystem = true\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	d, store := newTradeSQLiteStore(t)
	execWorldFixtureSQL(t, d, "UPDATE players SET balance = 500 WHERE id = 1")
	execWorldFixtureSQL(t, d, "UPDATE players SET balance = 200 WHERE id = 2")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.SetPersistence(store)
		g.saves.transfer = fixtureTransfer(d, false, false)
		alice.SetBalance(500)
		bob.SetBalance(200)
		if !alice.TransferMoneyTo("Bob", 100) {
			t.Fatal("the online transfer failed")
		}
		g.PlayerLogout(bob.id)
		if g.PlayerByName("Bob") != nil {
			t.Fatal("the recipient did not log out")
		}
	})
	alice := loadWorldFixturePlayer(t, store, "Alice")
	bob := loadWorldFixturePlayer(t, store, "Bob")
	if alice.Balance != 400 || bob.Balance != 300 {
		t.Errorf("stored balances after Bob logged out: Alice=%d, Bob=%d, want 400 and 300", alice.Balance, bob.Balance)
	}
}

func TestBankTransferAfterRentPublication(t *testing.T) {
	for _, recipient := range []string{"online", "offline"} {
		t.Run(recipient, func(t *testing.T) {
			players := []cfx{{"Alice", pos(110, 105, 7), 4}, {"Bob", pos(111, 105, 7), 4}}
			if recipient == "online" {
				players = append(players, cfx{"Carol", pos(112, 105, 7), 4})
			}
			s, _ := combatScenario(t, "bankSystem = true\n", players...)
			d, store := newTradeSQLiteStore(t)
			dbtest.AddAccount(t, d, dbtest.Account{ID: 30, Name: "carol-account", Password: "pw"})
			execWorldFixtureSQL(t, d, "UPDATE players SET account_id = 30 WHERE id = 3")
			execWorldFixtureSQL(t, d, "UPDATE players SET balance = CASE id WHEN 1 THEN 500 WHEN 2 THEN 200 WHEN 3 THEN 300 END WHERE id IN (1, 2, 3)")
			var outerOK, nestedOK bool
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				g.SetPersistence(store)
				g.saves.transfer = fixtureTransfer(d, false, false)
				alice.SetBalance(500)
				bob.SetBalance(200)
				if carol := s.pl("Carol"); carol != nil {
					carol.SetBalance(300)
				}

				job := &saveJob{done: make(chan struct{}), result: persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted}}
				close(job.done)
				g.saves.rentRound = &rentRound{commit: &rentCommit{
					job: job, players: map[uint32]string{4: "Dora"},
					publish: func() error {
						nestedOK = alice.TransferMoneyTo("Bob", 60)
						return nil
					},
					finish: func(error) {},
				}}
				g.saves.active.Store(job)
				outerOK = alice.TransferMoneyTo("Carol", 100)
				g.saves.rentRound = nil
			})
			if !outerOK || !nestedOK {
				t.Fatalf("outer transfer = %t, nested transfer = %t, want both to succeed", outerOK, nestedOK)
			}
			alice := loadWorldFixturePlayer(t, store, "Alice").Balance
			bob := loadWorldFixturePlayer(t, store, "Bob").Balance
			carol := loadWorldFixturePlayer(t, store, "Carol").Balance
			if alice != 340 || bob != 260 || carol != 400 {
				t.Errorf("stored balances = (%d, %d, %d), want (340, 260, 400)", alice, bob, carol)
			}
			if total := alice + bob + carol; total != 1000 {
				t.Errorf("stored total = %d, want 1000", total)
			}
		})
	}
}

func TestBankTransferRefusalKeepsLinkIndex(t *testing.T) {
	g, alice, bob := newLinkedBankTransferPlayers(t, 256)
	links := &g.saves.durable.links
	parent := reflect.ValueOf(links.parent)
	index := reflect.ValueOf(links.edgeIndex)
	if alice.TransferMoneyTo("Bob", 101) || alice.Balance() != 100 || bob.Balance() != 200 || g.saves.sequence != 0 {
		t.Fatal("the refused transfer changed balances or attempted a write")
	}
	if reflect.ValueOf(links.parent).Pointer() != parent.Pointer() || reflect.ValueOf(links.edgeIndex).Pointer() != index.Pointer() {
		t.Error("the refused transfer rebuilt the durable link index")
	}
}

func TestBankTransferRefusalReleasesVirtualPlayer(t *testing.T) {
	g, alice, _ := newLinkedBankTransferPlayers(t, 256)
	g.Players.(*fakeStore).add("Carol", persist.PlayerRecord{GUID: 1000, SaveDisabled: true})
	reserved, lastID := len(g.usedAutoIDs), g.nextAutoID
	if alice.TransferMoneyTo("Carol", 25) || alice.Balance() != 100 || g.saves.sequence != 0 {
		t.Fatal("the transfer to a frozen offline player changed the balance or attempted a write")
	}
	if g.nextAutoID == lastID || len(g.usedAutoIDs) != reserved {
		t.Fatal("the refused transfer did not load and release the virtual player")
	}
}

func BenchmarkBankTransferRefusal(b *testing.B) {
	for _, count := range []int{0, 256, 4096} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			g, alice, bob := newLinkedBankTransferPlayers(b, count)
			b.ReportAllocs()
			for b.Loop() {
				if alice.TransferMoneyTo("Bob", 101) {
					b.Fatal("a transfer without sufficient funds succeeded")
				}
			}
			if alice.Balance() != 100 || bob.Balance() != 200 || g.saves.sequence != 0 {
				b.Fatal("the refused transfers changed balances or attempted a write")
			}
		})
	}
}

func TestFrozenBankTransferWithoutDurableLinks(t *testing.T) {
	g, alice, bob := newLinkedBankTransferPlayers(t, 0)
	g.saves.transfer = nil
	alice.SwitchSaving()
	bob.rec.SaveDisabled = true
	if !alice.frozen() || !bob.frozen() || !alice.TransferMoneyTo("Bob", 25) || alice.Balance() != 75 || bob.Balance() != 225 {
		t.Fatal("the online transfer without durable links did not update the frozen players' balances")
	}
}

func TestBankTransferSurvivesDeathSaveFailure(t *testing.T) {
	s, _ := combatScenario(t, "bankSystem = true\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	_, store := newPersistenceFaultFixture(t, s)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		if !alice.TransferMoneyTo("Bob", 100) {
			t.Fatal("the online transfer failed")
		}
		store.fault = persistenceWriteFault{at: "player", guid: bob.guid, left: logoutCommits}
		g.removeCreatureDeath(bob)
		if store.fault.hit != logoutCommits || g.PlayerByName("Bob") != nil {
			t.Fatalf("death save failures = %d, Bob online = %t", store.fault.hit, g.PlayerByName("Bob") != nil)
		}
		g.PlayerLogout(alice.id)
		if g.PlayerByName("Alice") != nil {
			t.Fatal("the sender did not log out")
		}
	})
	alice := loadWorldFixturePlayer(t, store, "Alice")
	bob := loadWorldFixturePlayer(t, store, "Bob")
	if alice.Balance != 499_900 || bob.Balance != 500_100 {
		t.Errorf("stored balances after Bob died: Alice=%d, Bob=%d, want 499900 and 500100", alice.Balance, bob.Balance)
	}
}

func TestFrozenPairCannotPromoteTransfer(t *testing.T) {
	s, _ := combatScenario(t, "bankSystem = true\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	_, store := newPersistenceFaultFixture(t, s)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		alice.SwitchSaving()
		if alice.TransferMoneyTo("Bob", 100) || bob.TransferMoneyTo("Alice", 100) {
			t.Error("a transfer across saving states succeeded")
		}
		bob.SwitchSaving()
		if alice.IsSaving() || bob.IsSaving() {
			t.Fatal("both players should be frozen")
		}
		if alice.TransferMoneyTo("Bob", 100) || alice.Balance() != 500_000 || bob.Balance() != 500_000 {
			t.Error("a transfer between frozen players changed the balances")
		}
		bob.SwitchSaving()
		if bob.IsSaving() {
			t.Error("the online recipient resumed saving")
		}
		g.PlayerLogout(bob.id)
		if g.PlayerByName("Bob") != nil {
			t.Fatal("the frozen player did not log out")
		}
	})
	alice := loadWorldFixturePlayer(t, store, "Alice")
	bob := loadWorldFixturePlayer(t, store, "Bob")
	if alice.Balance != 500_000 || bob.Balance != 500_000 {
		t.Errorf("stored balances after Bob logged out: Alice=%d, Bob=%d, want 500000 each", alice.Balance, bob.Balance)
	}
}

func TestOfflineBankTransferConservesSQLiteBalance(t *testing.T) {
	for _, tc := range []struct {
		name       string
		balance    uint64
		amount     uint64
		blockedID  uint32
		noSave     uint32
		commitErr  bool
		senderWant uint64
		targetWant uint64
	}{
		{name: "committed", balance: 500, amount: 100, senderWant: 400, targetWant: 300},
		{name: "unsaved sender balance", balance: 550, amount: 100, senderWant: 450, targetWant: 300},
		{name: "debit matches stored balance", balance: 550, amount: 50, senderWant: 500, targetWant: 250},
		{name: "debit rejected", balance: 550, amount: 100, blockedID: 1, senderWant: 500, targetWant: 200},
		{name: "credit rejected", balance: 550, amount: 100, blockedID: 3, senderWant: 500, targetWant: 200},
		{name: "debit disabled", balance: 550, amount: 50, noSave: 1, senderWant: 500, targetWant: 200},
		{name: "credit disabled", balance: 550, amount: 100, noSave: 3, senderWant: 500, targetWant: 200},
		{name: "credit committed with reported error", balance: 500, amount: 100, commitErr: true, senderWant: 400, targetWant: 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "bankSystem = true\n", cfx{"Alice", pos(110, 105, 7), 4})
			d, store := newSQLiteWorldFixtureStore(t)
			execWorldFixtureSQL(t, d, "UPDATE players SET balance = 500 WHERE id = 1")
			execWorldFixtureSQL(t, d, "UPDATE players SET balance = 200 WHERE id = 3")
			if tc.blockedID != 0 {
				execWorldFixtureSQL(t, d, "CREATE TRIGGER reject_balance BEFORE UPDATE OF balance ON players WHEN OLD.id = "+strconv.FormatUint(uint64(tc.blockedID), 10)+" BEGIN SELECT RAISE(ABORT, 'balance write rejected'); END")
			}
			if tc.noSave != 0 {
				execWorldFixtureSQL(t, d, "UPDATE players SET save = 0 WHERE id = ?", tc.noSave)
			}
			wantOK := tc.blockedID == 0 && tc.noSave == 0
			s.must(func() {
				s.g.SetPersistence(store)
				s.g.saves.transfer = fixtureTransfer(d, false, tc.commitErr)
				alice := s.pl("Alice")
				alice.SetBalance(tc.balance)
				if got := alice.TransferMoneyTo("Carol", tc.amount); got != wantOK {
					t.Errorf("transfer result = %t, want %t", got, wantOK)
				}
				wantMemory := tc.balance
				if wantOK {
					wantMemory -= tc.amount
				}
				if got := alice.Balance(); got != wantMemory {
					t.Errorf("online balance = %d, want %d", got, wantMemory)
				}
			})
			alice := loadWorldFixturePlayer(t, store, "Alice")
			carol := loadWorldFixturePlayer(t, store, "Carol")
			if alice.Balance != tc.senderWant || carol.Balance != tc.targetWant {
				t.Errorf("stored balances = (%d, %d), want (%d, %d)", alice.Balance, carol.Balance, tc.senderWant, tc.targetWant)
			}
			if wantOK && alice.Balance+carol.Balance != tc.balance+200 {
				t.Error("the committed transfer changed the total balance")
			}
		})
	}
}

type offlineBankLookupStore struct {
	*spyStore
	lookups []string
}

func (s *offlineBankLookupStore) PlayerExistsByName(name string, multiworld, checkCache bool) (string, bool) {
	s.lookups = append(s.lookups, name)
	return s.fakeStore.PlayerExistsByName(name, multiworld, checkCache)
}

func TestBankBalanceAndTransfer(t *testing.T) {
	s, _ := combatScenario(t, "bankSystem = true\n",
		cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	carol := s.record(3, pos(114, 105, 7))
	carol.Balance = 30
	s.store.add("Carol", carol)
	store := &offlineBankLookupStore{spyStore: &spyStore{fakeStore: s.store}}
	bankDisabled := testConfig(t, "bankSystem = false\n")

	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.SetPersistence(store)
		const initial uint64 = 1<<63 + 100
		alice.SetBalance(initial)
		if alice.Balance() != initial {
			t.Errorf("setter truncated the balance: %d", alice.Balance())
		}
		bob.SetBalance(math.MaxUint64 - 20)
		if alice.TransferMoneyTo("bOB", 21) || alice.Balance() != initial || bob.Balance() != math.MaxUint64-20 {
			t.Errorf("overflow transfer: Alice=%d, Bob=%d", alice.Balance(), bob.Balance())
		}
		if !alice.TransferMoneyTo("bOB", 20) || alice.Balance() != initial-20 || bob.Balance() != math.MaxUint64 {
			t.Errorf("online download: Alice=%d, Bob=%d", alice.Balance(), bob.Balance())
		}
		if !bob.TransferMoneyTo("BOB", 1) || bob.Balance() != math.MaxUint64 {
			t.Errorf("transfer to you at the maximum balance: balance=%d", bob.Balance())
		}
		if !alice.TransferMoneyTo("ALICE", 5) || alice.Balance() != initial-20 {
			t.Errorf("transfer to you: balance=%d", alice.Balance())
		}
		if len(store.lookups) != 0 || !slices.Equal(store.saves, []string{"1:false:false", "2:false:false"}) {
			t.Errorf("online recording: searches=%v, saves=%v", store.lookups, store.saves)
		}
		store.saves = nil

		if alice.TransferMoneyTo("Carol", initial-19) || alice.Balance() != initial-20 || len(store.lookups) != 0 {
			t.Errorf("insufficient balance: balance=%d, searches=%v", alice.Balance(), store.lookups)
		}
		if alice.TransferMoneyTo("Bo", 0) || alice.Balance() != initial-20 || !slices.Equal(store.lookups, []string{"Bo"}) {
			t.Errorf("nonexistent name: balance=%d, searches=%v", alice.Balance(), store.lookups)
		}
		if len(store.saves) != 0 {
			t.Errorf("refused transfer tried to record: %v", store.saves)
		}

		virtualReleased := func() bool {
			_, reserved := g.usedAutoIDs[g.nextAutoID]
			return !reserved && g.PlayerByName("Carol") == nil
		}
		if !alice.TransferMoneyTo("cAROL", 25) || alice.Balance() != initial-45 || s.store.get(carol.GUID).Balance != 55 ||
			s.store.get(bob.guid).Balance != math.MaxUint64 ||
			!slices.Equal(store.saves, []string{"1:false:false", "3:true:false"}) || !virtualReleased() {
			t.Errorf("virtual transfer: Alice=%d, Carol=%d, recorded Bob=%d, saves=%v, released=%t",
				alice.Balance(), s.store.get(carol.GUID).Balance, s.store.get(bob.guid).Balance, store.saves, virtualReleased())
		}
		s.store.failSaves = 1
		if alice.TransferMoneyTo("Carol", 10) || alice.Balance() != initial-45 || s.store.get(carol.GUID).Balance != 55 ||
			!slices.Equal(store.saves, []string{"1:false:false", "3:true:false", "1:false:false", "3:true:false"}) || !virtualReleased() {
			t.Errorf("sender save rejected: Alice=%d, Carol=%d, saves=%v, dropped=%t",
				alice.Balance(), s.store.get(carol.GUID).Balance, store.saves, virtualReleased())
		}

		g.Config = bankDisabled
		alice.SetBalance(initial)
		if alice.TransferMoneyTo("Carol", 1) || alice.Balance() != initial || s.store.get(carol.GUID).Balance != 55 ||
			!slices.Equal(store.lookups, []string{"Bo", "cAROL", "Carol"}) || len(store.saves) != 4 {
			t.Errorf("database off: Alice=%d, Carol=%d, searches=%v, saves=%v",
				alice.Balance(), s.store.get(carol.GUID).Balance, store.lookups, store.saves)
		}
	})
}

func TestNPCPlayerPromotionBlessingsAndSpellServices(t *testing.T) {
	s := newScenario(t, "")
	at := position.New(105, 105, 7)
	s.store.add("Alice", s.record(1, at))
	s.login("Alice", 10)
	s.do(func() {
		g, p := s.g, s.g.PlayerByName("Alice")
		if p.HasBlessing(1) || !p.AddBlessing(1) || !p.HasBlessing(1) || p.AddBlessing(1) || !p.AddBlessing(5) || p.blessings != 17 {
			t.Errorf("blessings: %016b", p.blessings)
		}
		p.SetVocation(1)
		p.Feed(500)
		p.SetPromotionLevel(1)
		if p.PromotionLevel() != 1 || p.VocationID() != 5 {
			t.Errorf("promotion %d in vocation %d", p.PromotionLevel(), p.VocationID())
		}
		regen := p.getCondition(conditionRegeneration, enums.CONDITIONID_DEFAULT, 0)
		if regen == nil || regen.ManaTicks != p.Vocation().GainTicks[datapack.GainMana]*1000 {
			t.Error("promotion left the regeneration of the previous vocation")
		}
		outfit, ok := g.Outfits.ByLookType(128)
		if !ok || p.CanWearOutfitByLookType(128, 1) || !p.AddOutfitByLookType(128, 1) || !p.CanWearOutfit(outfit.OutfitID, 1) || !p.AddOutfit(outfit.OutfitID, 2) || !p.CanWearOutfitByLookType(128, 3) {
			t.Error("addon per looktype/ID did not accumulate")
		}
		temple := position.New(115, 105, 7)
		g.AddTown(2, "Oracle", temple)
		if p.SetTown(99) || !p.SetTown(2) || p.Town() != 2 || p.masterPos != temple || p.Position() != at {
			t.Errorf("city %d, temple %v, position %v", p.Town(), p.masterPos, p.Position())
		}
		if p.toRecord().Blessings != 17 {
			t.Error("save's record lost its blessings")
		}
	})
}

func TestPromotionUnsignedFallback(t *testing.T) {
	s, _ := combatScenario(t, "premiumForPromotion=false\n", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.SetPromotionLevel(1)
		if p.PromotionLevel() != 1 || p.VocationID() != 8 {
			t.Errorf("first promotion = %d, vocation %d", p.PromotionLevel(), p.VocationID())
		}
		p.SetPromotionLevel(3)
		if p.PromotionLevel() != 3 || p.VocationID() != math.MaxUint32 || p.Vocation().ID != 0 {
			t.Errorf("promotion beyond the catalog = %d, vocation %d/%d", p.PromotionLevel(), p.VocationID(), p.Vocation().ID)
		}
		p.SetPromotionLevel(math.MaxUint32)
		if p.PromotionLevel() != math.MaxUint32 || p.VocationID() != math.MaxUint32 || p.baseVocationID() != 0 {
			t.Errorf("maximum promotion = %d, vocation %d, base %d", p.PromotionLevel(), p.VocationID(), p.baseVocationID())
		}
		p.SetPromotionLevel(0)
		if p.PromotionLevel() != math.MaxUint32-1 || p.VocationID() != 0 {
			t.Errorf("demotion of the standard vocation = %d, vocation %d", p.PromotionLevel(), p.VocationID())
		}
	})
}

func TestPromotionCycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vocations.xml")
	const xml = `<vocations><vocation id="1" fromvoc="-1"/><vocation id="2" fromvoc="1"/></vocations>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	vocations, _, err := datapack.LoadVocations(path)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := combatScenario(t, "premiumForPromotion=false\n", cfx{"Alice", pos(110, 105, 7), 2})
	s.must(func() {
		p := s.pl("Alice")
		s.g.Vocations = vocations
		p.setVocation(2)
		p.SetPromotionLevel(math.MaxUint32 - 1)
		if p.PromotionLevel() != math.MaxUint32-1 || p.VocationID() != 1 || p.baseVocationID() != 0 {
			t.Errorf("promotion cycle = %d, vocation %d, base %d", p.PromotionLevel(), p.VocationID(), p.baseVocationID())
		}
	})
}

func TestStoreFailureBank(t *testing.T) {
	s, _ := combatScenario(t, "bankSystem = true\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	_, store := newPersistenceFaultFixture(t, s)
	rng := rand.New(rand.NewPCG(persistenceFaultSeed, 1))
	checkPersistenceFaultCycles(t, s, persistenceFaultCycles, "bank", func() error {
		a, b := s.pl("Alice"), s.pl("Bob")
		online, mode := rng.IntN(2) == 0, rng.IntN(3)
		target, targetGUID := "Carol", uint32(3)
		if online {
			target, targetGUID = b.name, b.guid
		}
		oldA, err := loadPlayerForRollbackCheck(store.testStore, a.name)
		if err != nil {
			return err
		}
		oldB, err := loadPlayerForRollbackCheck(store.testStore, target)
		if err != nil {
			return err
		}
		amount := uint64(1 + rng.IntN(97))
		switch mode {
		case 1:
			store.fault = randomPlayerSaveFault(rng, a.guid, 1)
		case 2:
			store.fault = randomPlayerSaveFault(rng, targetGUID, 1)
		}
		if got := a.TransferMoneyTo(target, amount); got != (mode == 0) {
			return fmt.Errorf("transfer to %s mode=%d returned %t", target, mode, got)
		}
		if (store.fault.hit == 1) != (mode != 0) {
			return fmt.Errorf("bank fault coverage: mode=%d hits=%d", mode, store.fault.hit)
		}
		store.fault = persistenceWriteFault{}
		if mode == 0 {
			oldA.Balance -= amount
			oldB.Balance += amount
		}
		if a.Balance() != oldA.Balance || (online && b.Balance() != oldB.Balance) {
			return errors.New("live bank balances differ from the transfer model")
		}
		return errors.Join(checkPlayerRollbackRecord(store.testStore, a.name, oldA), checkPlayerRollbackRecord(store.testStore, target, oldB))
	})
}
