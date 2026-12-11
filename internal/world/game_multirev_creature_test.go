// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type mrRenameStore struct {
	*fakeStore
	allow bool
	calls int
	guid  uint32
	old   string
	new   string
}

func (s *mrRenameStore) ChangeName(guid uint32, newName, oldName string) bool {
	s.calls++
	s.guid, s.old, s.new = guid, oldName, newName
	return s.allow
}

func TestMRWorldPlayerIdentity(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	rec.Description = " the brave"
	s.store.add("Alice", rec)
	s.store.add("Bob", s.record(2, position.New(110, 105, 7)))
	store := &mrRenameStore{fakeStore: s.store}
	s.do(func() { s.g.SetPersistence(store) })
	client := s.login("Alice", 10)
	pid := client.accepted
	if pid == 0 {
		t.Fatal("login not accepted")
	}

	s.do(func() {
		g := s.g
		if v, os := g.PlayerClientVersion(pid), g.PlayerOperatingSystem(pid); v != 860 || os != uint16(enums.CLIENTOS_WINDOWS) {
			t.Errorf("login metadata = (%d, %d)", v, os)
		}
		if g.PlayerClientVersion(0) != 0 || g.PlayerOperatingSystem(0) != 0 {
			t.Error("missing player must return zero metadata")
		}
		if g.ChangePlayerName(0, "Renamed") || g.ChangePlayerName(pid, "bob") || store.calls != 0 {
			t.Error("missing player or name in use reached the recording")
		}
		if g.ChangePlayerName(pid, "Renamed") || g.PlayerByName("Alice") == nil || g.PlayerByName("Renamed") != nil {
			t.Error("the write failure changed the in-memory name")
		}
		store.allow = true
		if !g.ChangePlayerName(pid, "Renamed") || store.calls != 2 || store.guid != 1 || store.old != "Alice" || store.new != "Renamed" {
			t.Error("the name change did not use the persisted identity")
		}
		p := g.PlayerByID(pid)
		if p.NameDescription() != "Renamed the brave" ||
			g.PlayerByName("Renamed") != p || g.PlayerByName("Alice") != nil ||
			!g.Status.IsOnline("Renamed") || g.Status.IsOnline("Alice") {
			t.Error("the identity published in World was outdated")
		}
		if !g.ChangePlayerNameByGUID(2, "Bob", "New Bob") || store.calls != 3 || store.guid != 2 || store.old != "Bob" || store.new != "New Bob" {
			t.Error("the name change for GUID did not record the character offline")
		}
		g.ClientDetached(pid, client)
		g.connect(pid, LoginRequest{Name: "Renamed", AccountID: 10, Version: 861, OS: enums.CLIENTOS_OTCLIENT_LINUX}, &recClient{})
		if v, os := g.PlayerClientVersion(pid), g.PlayerOperatingSystem(pid); v != 861 || os != uint16(enums.CLIENTOS_OTCLIENT_LINUX) {
			t.Errorf("reconnection metadata = (%d, %d)", v, os)
		}
	})
}

type mrGlobalStorageScripts struct {
	*recScripts
	values map[persist.StorageKey]string
}

func (s *mrGlobalStorageScripts) GlobalStorageValues() map[persist.StorageKey]string {
	return s.values
}

func TestMRWorldStorageLists(t *testing.T) {
	s := newScenario(t, "")
	rec := s.record(1, position.New(110, 105, 7))
	want := []StorageEntry{{Key: persist.NumericStorageKey(2), Value: "raw"}, {Key: persist.NumericStorageKey(10), Value: "007"}, {Key: "-1", Value: "literal"}, {Key: "01", Value: "padded"}}
	rec.Storage = []StorageEntry{want[3], want[1], want[0], want[2]}
	s.store.add("Alice", rec)
	pid := s.login("Alice", 10).accepted
	if pid == 0 {
		t.Fatal("login not accepted")
	}

	s.do(func() {
		g := s.g
		if got := g.CreatureStorageList(pid); !slices.Equal(got, want) {
			t.Errorf("creature storage = %v, expected %v", got, want)
		}
		p := g.PlayerByID(pid)
		saved := p.toRecord()
		if !slices.Equal(saved.Storage, want) {
			t.Errorf("saved storage = %v, expected %v", saved.Storage, want)
		}
		p.EraseStorageByKey("01")
		if _, ok := p.StorageByKey("01"); ok || !slices.Equal(saved.Storage, want) {
			t.Errorf("removing a literal affected the saved snapshot: %v", saved.Storage)
		}
		if g.CreatureStorageList(0) != nil {
			t.Error("missing creature returned a list")
		}
		global := &mrGlobalStorageScripts{recScripts: s.scripts, values: map[persist.StorageKey]string{"10": "007", "2": "raw", "-1": "literal", "01": "padded"}}
		g.Scripts = global
		snapshot := g.GlobalStorageList()
		global.values["2"] = "pending"
		if got := g.GlobalStorageList(); len(got) != len(want) || got[0].Value != "pending" || !slices.Equal(snapshot, want) {
			t.Errorf("current global storage = %v, snapshot = %v", got, snapshot)
		}
	})
}

func TestMRWorldMonsterCatalog(t *testing.T) {
	g, _ := newTestGame(t)
	if g.ExistMonsterByName("rat") {
		t.Fatal("found monster before loading the catalog")
	}
	var loaded bool
	g.Monsters, _, loaded = g.Monsters.LoadMonster(filepath.Join(dataRoot, "monster", "Rats", "rat.xml"), "Rat", g.Items, datapack.MonsterOptions{})
	if !loaded || !g.ExistMonsterByName("rAT") || g.ExistMonsterByName("not found") {
		t.Fatal("the search must use the loaded types and ignore the box")
	}
}

func TestMRWorldSteerCreature(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g, p := s.g, s.pl("Alice")
		clock := &vsched{now: g.now()}
		g.sched, g.Now = clock, func() int64 { return clock.now }
		start, dest := pos(110, 105, 7), pos(114, 105, 7)
		if g.SteerCreature(0, dest, 0) || g.SteerCreature(p.id, pos(114, 105, 6), 0) || p.Position() != start || p.walkTask != nil {
			t.Error("missing creature or pathless destination began walking")
		}
		if !g.SteerCreature(p.id, pos(111, 105, 7), 0) || p.Position() != start || p.walkTask != nil {
			t.Error("destination within range should maintain position and queue")
		}
		delay := max(schedulerMinTicks, time.Duration(p.stepDuration())*time.Millisecond)
		if !g.SteerCreature(p.id, dest, 0) || p.Position() != pos(111, 105, 7) || p.walkTask == nil || p.walkTask.delay != delay {
			t.Errorf("the first step should advance one tile and save the continuation task, pos=%v", p.Position())
			return
		}
		clock.advance(delay.Milliseconds())
		if p.Position() != pos(111, 105, 7) || p.walkTaskEvent == 0 {
			t.Error("the end of the step should schedule the continuation")
		}
		clock.advance(delay.Milliseconds())
		if p.Position() != pos(112, 105, 7) {
			t.Errorf("the continuation should take just one more step, pos=%v", p.Position())
		}
		clock.advance(10 * delay.Milliseconds())
		if p.Position() != pos(113, 105, 7) || p.walkTask != nil {
			t.Errorf("the walk should stop one tile from the destination, pos=%v", p.Position())
		}
	})
}

func TestMRWorldUseCapacity(t *testing.T) {
	g, _ := newTestGame(t)
	p := g.newPlayer("Alice", nil)
	p.capacity = 0
	it := mustItem(t, g, 2376, 1)
	for _, tc := range []struct {
		name, lua string
		want      enums.ReturnValue
	}{
		{"default", "", enums.RET_NOTENOUGHCAPACITY},
		{"enabled", "useCapacity = true", enums.RET_NOTENOUGHCAPACITY},
		{"disabled", "useCapacity = false", enums.RET_NOERROR},
		{"legacy", `useCapacity = "no"`, enums.RET_NOERROR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g.Config = testConfig(t, tc.lua)
			if got := p.playerQueryAdd(int32(SLOT_LEFT), it, 1, 0); got != tc.want {
				t.Errorf("player slot = %v, expected %v", got, tc.want)
			}
			if got := p.playerQueryAdd(0, it, 1, FLAG_CHILDISOWNER); got != tc.want {
				t.Errorf("player container = %v, expected %v", got, tc.want)
			}
		})
	}
	g.Config = testConfig(t, "useCapacity = false")
	p.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotPickupItem}
	if p.hasCapacity(it, 1) {
		t.Error("disable the weight limit should not release the collection permission")
	}
}
