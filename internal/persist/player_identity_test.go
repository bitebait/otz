// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"testing"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
)

func TestPlayerIdentityLookupAndRenameWithCachedNames(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		houseWorld(t, d)
		mustExec(t, d, "UPDATE players SET group_id = -1 WHERE id = 100")
		s := New(d, testConfig())
		if guid, name, group, ok := s.GetGUIDByNameEx("Dono"); !ok || guid != 100 || name != "Dono" || group != ^uint32(0) {
			t.Fatalf("VIP: %d, %q, %d, %t", guid, name, group, ok)
		}
		const rawName = "Dono\x00resto"
		mustExec(t, d, "UPDATE players SET name = ? WHERE id = 100", rawName)
		if guid, name, group, ok := s.GetGUIDByNameEx(rawName); ok || guid != 0 || name != "" || group != 0 {
			t.Errorf("VIP accepted a name containing NUL: %d, %q, %d, %t", guid, name, group, ok)
		}
		mustExec(t, d, "UPDATE players SET name = 'Dono' WHERE id = 100")
		for _, name := range []string{"Excluido", "Mundo1", "Ausente"} {
			if _, _, _, ok := s.GetGUIDByNameEx(name); ok {
				t.Errorf("VIP accepted %q", name)
			}
		}
		if len(s.guids) != 0 || len(s.names) != 0 {
			t.Error("VIP lookup should not populate the caches")
		}

		if !s.ChangeName(101, "Visitante Novo", "Visitante") || len(s.guids) != 0 || s.names[101] != "Visitante Novo" {
			t.Fatal("rename failed with a cold cache")
		}
		if _, _, ok := s.GetGUIDByName("Dono", false); !ok {
			t.Fatal("failed to populate the name cache")
		}
		if _, ok := s.GetNameByGUID(100, false); !ok {
			t.Fatal("failed to populate the GUID cache")
		}

		if s.ChangeName(100, "Visitante Novo", "Dono") {
			t.Fatal("rename to a duplicate name succeeded")
		}
		if entry := s.guids["dono"]; entry.name != "Dono" || entry.guid != 100 || s.names[100] != "Dono" {
			t.Fatal("failed UPDATE changed the caches")
		}
		if !s.ChangeName(100, "DONO", "dono") {
			t.Fatal("case-only rename failed")
		}
		if guid, name, ok := s.GetGUIDByName("dono", false); !ok || guid != 100 || name != "DONO" {
			t.Errorf("name spelling after rename: %d, %q, %t", guid, name, ok)
		}
		if !s.ChangeName(100, "Outro Nome", "DONO") {
			t.Fatal("rename failed with both caches warm")
		}
		if _, _, ok := s.GetGUIDByName("Dono", false); ok {
			t.Error("old name remained in the cache")
		}
		if name, ok := s.GetNameByGUID(100, false); !ok || name != "Outro Nome" {
			t.Errorf("GUID lookup after rename: %q, %t", name, ok)
		}
		if n := dbtest.Count(t, d, "SELECT COUNT(*) AS n FROM player_namelocks WHERE player_id = 100 AND new_name = 'Visitante Novo' AND date = 1795348800"); n != 1 {
			t.Error("rejected rename should record autocommit history with a timestamp in seconds")
		}
		s.guids["outro nome"] = guidCacheEntry{name: "Outro Nome", guid: 101}
		if !s.ChangeName(100, "Nome Final", "Outro Nome") {
			t.Fatal("rename failed with a conflicting cached GUID")
		}
		if _, ok := s.guids["outro nome"]; ok || s.guids["nome final"] != (guidCacheEntry{name: "Nome Final", guid: 100}) {
			t.Error("rename should move the old key even if the cached GUID differs")
		}
	})
}

func TestChangeNameWaitsForPendingNameLookup(t *testing.T) {
	forBackends(t, func(t *testing.T, env envFunc) {
		_, d := env(t)
		dbtest.AddPlayer(t, d, dbtest.Player{ID: 10, AccountID: 1, Name: "Antes"})
		probe := pausedNameQuery{d, make(chan struct{}), make(chan struct{})}
		s := New(probe, testConfig())
		read := make(chan bool, 1)
		go func() {
			_, _, ok := s.GetGUIDByName("Antes", false)
			read <- ok
		}()
		<-probe.read
		locked := !s.nameChange.TryLock()
		if !locked {
			s.nameChange.Unlock()
		}
		close(probe.resume)
		if !<-read || !locked {
			t.Fatal("cache miss should block rename until the SELECT data is published")
		}
		if !s.ChangeName(10, "Depois", "Antes") || s.guids["antes"].guid != 0 || s.guids["depois"].guid != 10 {
			t.Fatal("rename did not move the entry published by the lookup")
		}
	})
}

func TestIdentity_LiteralNamesAndDeletion(t *testing.T) {
	s, d := env(t)
	houseWorld(t, d)
	const literal = "Hero%_\\"
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 104, Name: literal, AccountID: 10, TownID: 2})
	if _, _, ok := s.GetGUIDByName("%", false); ok {
		t.Fatal("GUID lookup accepted a wildcard")
	}
	if _, ok := s.GetGuildIDByName("Cl_n"); ok {
		t.Fatal("guild lookup accepted a wildcard")
	}
	if _, _, _, ok := s.GetGUIDByNameEx("Vis%"); ok {
		t.Fatal("VIP lookup accepted a wildcard")
	}
	if _, ok := s.DefaultTownByName("%"); ok || s.GetAccountIDByName("%") != 0 {
		t.Fatal("account or town lookup accepted a wildcard")
	}
	if _, result := s.DeleteCharacter(10, "Visit_nte", false, nil); result != DeleteCharacterInternal {
		t.Fatal("delete accepted a wildcard")
	}
	if id, name, ok := s.GetGUIDByName("hERO%_\\", false); !ok || id != 104 || name != literal {
		t.Fatalf("literal lookup = %d, %q, %t", id, name, ok)
	}
	if id, _, ok := s.GetGUIDByName("Mundo1", true); !ok || id != 103 {
		t.Fatal("multiworld GUID lookup failed")
	}
	if _, ok := s.PlayerExistsByName("Mundo1", true, true); !ok {
		t.Fatal("multiworld existence lookup failed")
	}
	if _, ok := s.GetNameByGUID(103, true); !ok {
		t.Fatal("multiworld name lookup failed")
	}
	if _, _, ok := s.GetGUIDByName("Mundo1", false); ok {
		t.Fatal("local GUID lookup was polluted by the multiworld query")
	}
	if _, ok := s.GetNameByGUID(103, false); ok {
		t.Fatal("local name lookup was polluted by the multiworld query")
	}
	if !s.ChangeName(103, "Novo Mundo", "Mundo1") {
		t.Fatal("renaming a character from another world failed")
	}
	if _, ok := s.GetNameByGUID(103, false); ok {
		t.Fatal("renaming a character from another world populated the local cache")
	}
	if _, ok := s.GetNameByGUID(104, false); !ok {
		t.Fatal("name cache setup failed")
	}
	if id, result := s.DeleteCharacter(10, literal, false, nil); result != DeleteCharacterSuccess || id != 104 {
		t.Fatalf("delete result = %d, %d", id, result)
	}
	if _, ok := s.PlayerExistsByName(literal, false, true); ok {
		t.Fatal("deleted character remained in the GUID cache")
	}
	if _, ok := s.GetNameByGUID(104, false); ok {
		t.Fatal("deleted character remained in the name cache")
	}
	if !s.CreateCharacter(CharacterCreation{Name: literal, AccountID: 10}) {
		t.Fatal("recreating the deleted character's name failed")
	}
}

func TestIdentity_NetworkNameCacheBypass(t *testing.T) {
	_, d := env(t)
	houseWorld(t, d)
	network, world := NewSQLiteStores(d, db.NewSession(d), testConfig())
	if _, ok := network.LoadPlayer("Visitante", true); !ok {
		t.Fatal("network preload failed")
	}
	if _, _, ok := network.GetGUIDByName("Visitante", false); !ok {
		t.Fatal("initial GUID lookup failed")
	}
	if !world.ChangeName(101, "Novo", "Visitante") {
		t.Fatal("dispatcher rename failed")
	}
	if _, _, ok := network.GetGUIDByName("Visitante", false); ok {
		t.Fatal("network returned an outdated GUID")
	}
	if name, ok := network.GetNameByGUID(101, false); !ok || name != "Novo" {
		t.Fatalf("network name = %q, %t", name, ok)
	}
}
