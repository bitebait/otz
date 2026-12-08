// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func TestBanishmentAccountLookupUsesResolvedGUID(t *testing.T) {
	g := NewGame(nil, nil)
	g.SetPersistence(&playerAccountLookupStore{
		names: []tools.NameCandidate{
			{GUID: 1, Name: "\u00c9loi"}, {GUID: 2, Name: "Bob"}, {GUID: 3, Name: "BOB"},
		},
		metadata: map[uint32]playerAccountMetadata{
			1: {account: 21}, 2: {account: 22}, 3: {account: 23},
		},
	})
	online := nameTestPlayer(g, "\u00c9loi", 1, nil)
	online.accountID = 31

	for _, tc := range []struct {
		label, selector string
		want            uint32
	}{
		{"stored account", "\xC9loi", 21},
		{"exact ASCII", "BOB", 23},
		{"ambiguous ASCII", "bOb", 0},
		{"unknown name", "Eloi", 0},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if got := g.banValueFromName(tc.selector, false); got != tc.want {
				t.Errorf("banValueFromName(%q, false) = %d, want %d", tc.selector, got, tc.want)
			}
		})
	}
}
