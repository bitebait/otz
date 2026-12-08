// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/tools"
)

type playerAccountMetadata struct {
	ip, account uint32
}

type playerAccountLookupStore struct {
	persisttest.Stub
	names    []tools.NameCandidate
	metadata map[uint32]playerAccountMetadata
}

func (s *playerAccountLookupStore) GetGUIDByName(name string, multiworld bool) (uint32, string, bool) {
	if !multiworld {
		return 0, "", false
	}
	hit, status, _ := tools.ResolveName(tools.NameSourceInternal, name, s.names)
	return hit.GUID, hit.Canonical, status == tools.NameFound
}

func (s *playerAccountLookupStore) GetLastIPByGUID(guid uint32) uint32 {
	return s.metadata[guid].ip
}

func (s *playerAccountLookupStore) GetAccountIDByGUID(guid uint32) uint32 {
	return s.metadata[guid].account
}

func (s *playerAccountLookupStore) GetLastIPByName(string) uint32    { return 99 }
func (s *playerAccountLookupStore) GetAccountIDByName(string) uint32 { return 99 }

func TestPlayerMetadataByNameUsesResolvedGUID(t *testing.T) {
	g := NewGame(nil, nil)
	g.SetPersistence(&playerAccountLookupStore{
		names: []tools.NameCandidate{
			{GUID: 1, Name: "\u00c9loi"}, {GUID: 2, Name: "\xC9loi"},
			{GUID: 3, Name: "\u00c9ric"}, {GUID: 4, Name: "Bob"}, {GUID: 5, Name: "BOB"},
			{GUID: 6, Name: "Online"}, {GUID: 7, Name: "No History"},
		},
		metadata: map[uint32]playerAccountMetadata{
			1: {11, 21}, 2: {12, 22}, 3: {13, 23}, 4: {14, 24}, 5: {15, 25}, 6: {16, 26},
		},
	})
	online := nameTestPlayer(g, "Online", 6, nil)
	online.ip, online.accountID = 17, 27

	for _, tc := range []struct {
		label, selector string
		want            playerAccountMetadata
	}{
		{"online", "online", playerAccountMetadata{17, 27}},
		{"exact UTF-8", "\u00c9loi", playerAccountMetadata{11, 21}},
		{"exact Latin-1", "\xC9loi", playerAccountMetadata{12, 22}},
		{"equivalent Latin-1", "\xC9ric", playerAccountMetadata{13, 23}},
		{"exact ASCII", "BOB", playerAccountMetadata{15, 25}},
		{"ambiguous ASCII", "bOb", playerAccountMetadata{}},
		{"unknown name", "Eloi", playerAccountMetadata{}},
		{"metadata unavailable", "No History", playerAccountMetadata{}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if got := g.IPByName(tc.selector); got != tc.want.ip {
				t.Errorf("IPByName(%q) = %d, want %d", tc.selector, got, tc.want.ip)
			}
			if got := g.AccountIDByName(tc.selector); got != tc.want.account {
				t.Errorf("AccountIDByName(%q) = %d, want %d", tc.selector, got, tc.want.account)
			}
		})
	}
}

type rejectingPremiumSaveStore struct {
	testStore
	failedSaves int
}

func (s *rejectingPremiumSaveStore) SaveAccount(persist.Account) bool {
	s.failedSaves++
	return false
}

func TestPremiumDayUpdates(t *testing.T) {
	s, _, store := apiScenario(t, "", "Alice")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		acct := p.accountID
		store.accounts[acct] = persist.Account{Number: acct, PremiumDays: 7}
		p.premiumDays = 5
		fail := &rejectingPremiumSaveStore{testStore: store}
		g.SetPersistence(fail)
		g.AddPremiumDays(p, 3)
		if p.premiumDays != 5 || store.accounts[acct].PremiumDays != 7 || fail.failedSaves != 1 {
			t.Errorf("SaveAccount failed: character=%d account=%d attempts=%d",
				p.premiumDays, store.accounts[acct].PremiumDays, fail.failedSaves)
		}
		g.SetPersistence(store)
		p.premiumDays = 5
		g.AddPremiumDays(p, -10)
		if p.premiumDays != 0 || store.accounts[acct].PremiumDays != 0 {
			t.Errorf("days after debiting above balance: character=%d account=%d", p.premiumDays, store.accounts[acct].PremiumDays)
		}
	})
}
