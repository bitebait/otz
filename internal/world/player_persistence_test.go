// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

func TestVirtualSavesDiscardUnrestoredConditions(t *testing.T) {
	s, _, _, _, _ := newHouseScenario(t, "")
	a := activeCondition{ConditionSpec: ConditionSpec{Type: conditionManaShield, ID: enums.CONDITIONID_DEFAULT, Ticks: 10_000}}
	opaque := append(a.appendBlob(nil)[:25], 22, 1, 0, 0, 0, conditionAttrEnd)
	saved := append(a.appendBlob(nil), opaque...)
	s.must(func() {
		g := s.g
		for i, name := range []string{"Carol", "Dora", "Eve"} {
			rec := s.record(uint32(i+77), pos(113, 105, 7))
			rec.Conditions, rec.TownID, rec.Soul = saved, 2, 50
			s.store.add(name, rec)
		}
		if !g.PlayerMail(nil, "Carol", 0, mailItem(t, g, 2597, "")) {
			t.Error("letter delivery failure for Carol")
		}
		bed := placeItem(t, g, pos(111, 106, 7), 1756)
		bed.ext.sleeper = 78
		bed.attrs.SetInt("sleepstart", int32(houseScenarioEpoch-900))
		g.wakeUpBed(bed)
		if rec, ok := g.Players.LoadPlayer("Dora", false); !ok || rec.Soul != 51 || bed.Sleeper() != 0 {
			t.Errorf("Offline awakening: loaded=%v, soul=%d, bed=%d", ok, rec.Soul, bed.Sleeper())
		}
		for _, name := range []string{"Carol", "Dora"} {
			if rec, ok := g.Players.LoadPlayer(name, false); !ok || len(rec.Conditions) != 0 {
				t.Errorf("%s: Virtual character recorded %x, uploaded=%v", name, rec.Conditions, ok)
			}
		}
	})
	for i, name := range []string{"Carol", "Dora", "Eve"} {
		s.login(name, uint32(770+i*10))
		s.must(func() {
			p := s.pl(name)
			want := name == "Eve"
			if got := p.HasCondition(conditionManaShield, 0); got != want {
				t.Errorf("%s: mana shield on login=%t, expected %t", name, got, want)
			}
			if want {
				if !p.Save(false) {
					t.Error("active session save failed")
				}
				if rec, ok := s.g.Players.LoadPlayer(name, false); !ok || !bytes.Equal(rec.Conditions, saved) {
					t.Errorf("active session lost condition/suffix: %x, expected %x", rec.Conditions, saved)
				}
			}
		})
	}
}

// Logout and doPlayerSave use the transactional writer and three commits at most.
func TestIndividualSavesUseWriter(t *testing.T) {
	s, _, hs, _, _ := newHouseScenario(t, "")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		alice := s.pl("Alice")
		store.decide = func(persist.TransferBatch) persist.WorldSaveOutcome { return persist.WorldSaveRolledBack }
		store.attempts = 1
		if alice.saveForLogout() || len(store.batches) != 3 {
			t.Errorf("logout made %d commits, want 3", len(store.batches))
		}
		last := store.batches[len(store.batches)-1].Players[0]
		if !last.PreSave || last.Record.Mode != persist.PlayerSaveFull || last.Record.RequireItemSave {
			t.Errorf("logout record: presave %t mode %d", last.PreSave, last.Record.Mode)
		}
		store.batches, store.attempts = nil, 1
		if alice.Save(true) || len(store.batches) != 1 || store.batches[0].Players[0].Record.Mode != persist.PlayerSaveShallow {
			t.Errorf("doPlayerSave made %d commits", len(store.batches))
		}
		store.batches, store.decide = nil, func(persist.TransferBatch) persist.WorldSaveOutcome { return persist.WorldSaveIndeterminate }
		if !alice.Save(false) || len(store.batches) != 1 {
			t.Errorf("an unknown outcome was retried or reported as a failure: %d commits", len(store.batches))
		}
	})
}

func TestUnknownGroupBecomesDefaultGroupAndSavesZero(t *testing.T) {
	s := newScenario(t, "")
	if s.g.Groups == nil || s.g.Groups.Len() == 0 {
		t.Skip("groups.xml absent")
	}
	known := s.g.Groups.IDs()[len(s.g.Groups.IDs())-1]
	const unknown = 777
	if _, ok := s.g.Groups.Lookup(unknown); ok {
		t.Fatal("the test id should be unknown")
	}
	alice, bob := s.record(1, pos(105, 105, 7)), s.record(2, pos(106, 105, 7))
	alice.GroupID, bob.GroupID = unknown, int32(known)
	s.store.add("Alice", alice)
	s.store.add("Bob", bob)
	s.login("Alice", 10)
	s.login("Bob", 20)
	s.do(func() {
		alice, bob := s.pl("Alice"), s.pl("Bob")
		if alice.GroupID() != 0 || alice.group == nil || alice.group.ID != 0 || alice.group.Access != 0 {
			t.Errorf("unknown group: id=%d group=%+v, expected defGroup (id 0)", alice.GroupID(), alice.group)
		}
		if bob.GroupID() != known || bob.group == nil || bob.group.ID != known {
			t.Errorf("grupo conhecido %d: id=%d grupo=%+v", known, bob.GroupID(), bob.group)
		}
		if rec := alice.toRecord(); rec.GroupID != 0 {
			t.Errorf("Unknown save record: GroupID=%d, expected 0", rec.GroupID)
		}
		if rec := bob.toRecord(); rec.GroupID != int32(known) {
			t.Errorf("known save record: GroupID=%d, expected %d", rec.GroupID, known)
		}
		s.g.PlayerLogout(alice.id)
		s.g.PlayerLogout(bob.id)
	})
	if got := s.store.get(1).GroupID; got != 0 {
		t.Errorf("group_id Saved from Unknown Group Player: %d, Expected 0", got)
	}
	if got := s.store.get(2).GroupID; got != int32(known) {
		t.Errorf("group_id saved from known group player: %d, expected %d", got, known)
	}
}

func TestUnknownGroupWarnsOnLoad(t *testing.T) {
	s := newScenario(t, "")
	if s.g.Groups == nil || s.g.Groups.Len() == 0 {
		t.Skip("groups.xml absent")
	}
	known := s.g.Groups.IDs()[len(s.g.Groups.IDs())-1]
	const unknown = 778
	if _, ok := s.g.Groups.Lookup(unknown); ok {
		t.Fatal("the test id should be unknown")
	}
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	alice, bob := s.record(1, pos(105, 105, 7)), s.record(2, pos(106, 105, 7))
	alice.GroupID, bob.GroupID = unknown, int32(known)
	s.store.add("Alice", alice)
	s.store.add("Bob", bob)
	s.login("Bob", 20)
	if strings.Contains(logBuf.String(), "not found") {
		t.Errorf("%d group exists and does not warn: %q", known, logBuf.String())
	}
	s.login("Alice", 10)
	const warning = "[Warning - Groups::getGroup] Group 778 not found."
	if n := strings.Count(logBuf.String(), warning); n != 2 {
		t.Errorf("the login of an unknown group player warns once by loadPlayer (2): %d warnings in %q", n, logBuf.String())
	}
	if strings.Contains(logBuf.String(), fmt.Sprintf("Group %d not found", known)) {
		t.Errorf("only unknown id is warned: %q", logBuf.String())
	}
}

func TestStoreFailureOwnershipRollback(t *testing.T) {
	for _, mode := range []struct{ name, write string }{
		{"write", "UPDATE `houses`"},
		{"commit", ""},
	} {
		t.Run(mode.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			d, store := newPersistenceFaultFixture(t, s)
			execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (1, 3, 'House')")
			checkPersistenceFaultCycles(t, s, 1, "owner rollback", func() error {
				g := s.g
				h.owner = 3
				bag := placeItem(t, g, pos(111, 106, 7), bagID)
				nestTestContainers(t, g, bag, 2).internalAddThing(mustItem(t, g, goldCoin, 17))
				wantBag := itemToRecord(0, bag)
				if !g.saveHouseItems() {
					return errors.New("could not seed the house snapshot")
				}
				store.fault = persistenceWriteFault{at: "owner", write: mode.write, left: 1}
				ok := h.SetOwnerEx(0, true)
				if store.fault.hit != 1 {
					return errors.New("ownership failure was not injected")
				}
				err := checkPersistedHouseRollback(d, store.testStore, h, 3, 17, 0)
				if ok {
					return errors.Join(err, errors.New("eviction reported success after the ownership write failed"))
				}
				if bag.tile != g.Map.TileAt(pos(111, 106, 7)) || !samePersistedItem(itemToRecord(0, bag), wantBag) {
					return errors.Join(err, errors.New("failed ownership write changed the live house item tree"))
				}
				return err
			})
		})
	}
}
