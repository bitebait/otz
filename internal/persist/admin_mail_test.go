// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestDefaultTownByName(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		store, d := env(t)
		dbtest.AddAccount(t, d, dbtest.Account{ID: 10, Name: "Conta10", Password: "pw10"})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 100, Name: "D'Artagnan", AccountID: 10, TownID: 19, WorldID: 7})
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 101, Name: "Apagado", AccountID: 10, TownID: 22, Deleted: 1})

		if id, ok := store.DefaultTownByName("D'Artagnan"); !ok || id != 19 {
			t.Errorf("character from another world: id=%d ok=%t", id, ok)
		}
		if d.Engine() == db.EngineSQLite {
			if id, ok := store.DefaultTownByName("d'artagnan"); !ok || id != 19 {
				t.Errorf("SQLite comparison for d'artagnan: id=%d ok=%t", id, ok)
			}
		}
		for _, name := range []string{"Apagado", "Ausente", "D_Artagnan", "' OR 1=1 -- "} {
			if id, ok := store.DefaultTownByName(name); ok || id != 0 {
				t.Errorf("DefaultTownByName(%q): id=%d ok=%t", name, id, ok)
			}
		}
	})
}
