// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"strings"
	"testing"
	"time"
)

type nameLookupDirectory struct {
	vipLookupStore
	privateCalls int
	vipCalls     int
}

func (d *nameLookupDirectory) PlayerExistsByName(name string, multiworld, checkCache bool) (string, bool) {
	d.privateCalls++
	return d.vipLookupStore.PlayerExistsByName(name, multiworld, checkCache)
}

func (d *nameLookupDirectory) GetGUIDByNameEx(name string) (uint32, string, uint32, bool) {
	d.vipCalls++
	return d.vipLookupStore.GetGUIDByNameEx(name)
}

func TestSharedNameLookupBudget(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		dir := &nameLookupDirectory{vipLookupStore: vipLookupStore{s.store}}
		g.Directory = dir
		now := clockAt(g, 0)
		client := clients["Alice"]
		from := mark(client)
		for range 1000 {
			g.PlayerAddVIP(alice.id, "Unknown")
			g.PlayerOpenPrivateChannel(alice.id, "Unknown")
		}
		if dir.vipCalls != 4 || dir.privateCalls != 4 {
			t.Errorf("initial lookups (VIP, private) = (%d, %d), want (4, 4)", dir.vipCalls, dir.privateCalls)
		}
		if got := len(chatEv(client, from, "cancel:You are exhausted.")); got != 1992 {
			t.Errorf("exhaustion replies = %d, want 1992", got)
		}

		*now += 499
		g.PlayerOpenPrivateChannel(alice.id, "Bob")
		if dir.privateCalls != 4 {
			t.Errorf("private lookups after 499 ms = %d, want 4", dir.privateCalls)
		}
		*now++
		from = mark(client)
		g.PlayerOpenPrivateChannel(alice.id, "Bob")
		g.PlayerAddVIP(alice.id, "Unknown")
		if dir.vipCalls != 4 || dir.privateCalls != 5 {
			t.Errorf("lookups after 500 ms (VIP, private) = (%d, %d), want (4, 5)", dir.vipCalls, dir.privateCalls)
		}
		wantEvents(t, "refill", chatEv(client, from, "openpriv:", "cancel:"), []string{"openpriv:Bob", "cancel:You are exhausted."})

		from = mark(clients["Bob"])
		g.PlayerOpenPrivateChannel(bob.id, "Alice")
		wantEvents(t, "separate player", chatEv(clients["Bob"], from, "openpriv:", "cancel:"), []string{"openpriv:Alice"})
	})
}

func TestLongNameDoesNotSpendBudget(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		dir := &nameLookupDirectory{vipLookupStore: vipLookupStore{s.store}}
		g.Directory = dir
		clockAt(g, 0)
		client := clients["Alice"]
		from := mark(client)
		name := strings.Repeat("é", 16)
		g.PlayerOpenPrivateChannel(alice.id, name+"x")
		wantEvents(t, "overlong name", chatEv(client, from, "cancel:"), []string{"cancel:A player with this name does not exist."})
		if dir.privateCalls != 0 {
			t.Errorf("lookups for 33-byte name = %d, want 0", dir.privateCalls)
		}
		for range 8 {
			g.PlayerOpenPrivateChannel(alice.id, name)
		}
		if dir.privateCalls != 8 {
			t.Errorf("lookups for 32-byte names after rejection = %d, want 8", dir.privateCalls)
		}
	})
}

func TestNameLookupRefillsAfterClockRollback(t *testing.T) {
	g, p := &Game{}, &Player{}
	now := clockAt(g, 2*time.Hour.Milliseconds())
	for range nameLookupCapacity {
		if !g.takeNameLookup(p) {
			t.Fatal("initial budget exhausted early")
		}
	}

	*now -= time.Hour.Milliseconds()
	if g.takeNameLookup(p) {
		t.Fatal("clock rollback restored a token immediately")
	}
	*now += 499
	if g.takeNameLookup(p) {
		t.Fatal("token restored before 500 ms")
	}
	*now += 1
	if !g.takeNameLookup(p) {
		t.Fatal("token was not restored after 500 ms on the adjusted clock")
	}
	if g.takeNameLookup(p) {
		t.Fatal("more than one token restored after 500 ms")
	}
}

func TestRoutineNameLookups(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	vips := []string{"Cid", "Dan", "Eve", "Flo", "Gus"}
	for i, name := range vips {
		s.store.add(name, s.record(uint32(i+3), pos(110, 104, 7)))
	}
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		dir := &nameLookupDirectory{vipLookupStore: vipLookupStore{s.store}}
		g.Directory = dir
		now := clockAt(g, 0)
		client := clients["Alice"]
		from := mark(client)
		for _, name := range vips {
			g.PlayerAddVIP(alice.id, name)
			*now += 1000
		}
		for range 3 {
			g.PlayerOpenPrivateChannel(alice.id, "bOB")
			*now += 1000
		}
		if dir.vipCalls != 5 || dir.privateCalls != 3 {
			t.Errorf("routine lookups (VIP, private) = (%d, %d), want (5, 3)", dir.vipCalls, dir.privateCalls)
		}
		if want := []uint32{3, 4, 5, 6, 7}; !slices.Equal(alice.vipList, want) {
			t.Errorf("VIP list = %v, want %v", alice.vipList, want)
		}
		wantEvents(t, "private channels", chatEv(client, from, "openpriv:", "cancel:"), []string{"openpriv:Bob", "openpriv:Bob", "openpriv:Bob"})
	})
}
