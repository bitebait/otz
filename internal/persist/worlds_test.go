// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestWorlds_LoadCharacters(t *testing.T) {
	d := dbtest.NewPureSchema(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10"})
	dbtest.AddAccount(t, d, dbtest.Account{ID: 11, Name: "Conta11"})
	for _, p := range []dbtest.Player{
		{ID: 100, Name: "Local", AccountID: 10},
		{ID: 101, Name: "Remote", AccountID: 10, WorldID: 7},
		{ID: 102, Name: "Signed World ID", AccountID: 10, WorldID: -1},
		{ID: 103, Name: "Deleted", AccountID: 10, WorldID: 7, Deleted: 2},
		{ID: 104, Name: "Other Account", AccountID: 11, WorldID: 7},
	} {
		dbtest.AddPlayer(t, d, p)
	}
	want := []WorldCharacter{
		{Name: "Local", WorldID: 0},
		{Name: "Remote", WorldID: 7},
		{Name: "Signed World ID", WorldID: ^uint32(0)},
	}
	got := LoadWorldCharacters(d, 10)
	if len(got) != len(want) {
		t.Fatalf("LoadWorldCharacters(10) = %+v, want %+v", got, want)
	}
	for _, ch := range want {
		if !slices.Contains(got, ch) {
			t.Errorf("LoadWorldCharacters(10) = %+v, missing %+v", got, ch)
		}
	}

	if got := LoadWorldCharacters(d, 1); len(got) != 0 {
		t.Errorf("LoadWorldCharacters(1) = %+v, want empty", got)
	}
}
