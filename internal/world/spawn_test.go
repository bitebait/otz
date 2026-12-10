// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func TestSpawnReloadAndReentrantPlacement(t *testing.T) {
	s := newScenario(t, "rateSpawn = 2")
	monsters := loadMonsterTestCatalog(t, s.g)
	s.must(func() {
		g := s.g
		g.Monsters = monsters
		clockAt(g, 1000)
		first, second := pos(108, 105, 7), pos(108, 106, 7)
		source := &datapack.Spawn{Center: first, Radius: 4, Monsters: []datapack.SpawnMonster{
			{Name: "Rat", Pos: first, IntervalMS: 1000},
			{Name: "Rat", Pos: second, IntervalMS: 1000},
		}}
		g.startSpawns()
		g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{source}})
		if len(g.spawnGroups) != 1 || g.spawnGroups[0].event == 0 {
			t.Error("reload after startup without spawns did not schedule the new group")
			return
		}
		group := g.spawnGroups[0]
		check := func(ms int64) {
			clockAt(g, ms)
			g.stopEvent(group.event)
			g.checkSpawn(group)
		}
		var removed *Creature
		s.scripts.onMove = func(_ *Creature, c *Creature, _, dest *Tile, entering bool) uint32 {
			if entering && c.monster != nil && dest.pos == first {
				removed = c
				g.removeCreature(c, false)
			}
			return 1
		}
		check(2000)
		if removed == nil || !removed.IsRemoved() || removed.monster.spawn != nil ||
			group.slots[0].creature != nil || group.slots[0].last != 2000 || group.slots[1].creature == nil || group.event == 0 {
			t.Error("slot removed in step-in should be empty and schedule new attempt")
		}
		var retiredAppearance *Creature
		s.scripts.onMove = func(_ *Creature, c *Creature, _, _ *Tile, entering bool) uint32 {
			if entering && c.monster != nil {
				retiredAppearance = c
				g.SetSpawns(nil)
			}
			return 1
		}
		check(3000)
		if retiredAppearance == nil || retiredAppearance.monster.spawn != nil || !group.retired || group.event != 0 || len(group.slots) != 0 {
			t.Error("step-in linked creature or retained timer after retiring the group")
		}
	})
}

func TestBlockedStartupSpawn(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	monsters := loadMonsterTestCatalog(t, e.s.g)
	e.s.must(func() {
		g := e.s.g
		g.Monsters = monsters
		at := pos(220, 220, 7)
		// A refused destination keeps the slot resolved even with forced placement.
		g.SetTile(at.X, at.Y, at.Z, nullTile)
		g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{{
			Center: at, Radius: 4, Monsters: []datapack.SpawnMonster{{Name: "Rat", Pos: at, IntervalMS: 1000}},
		}}})
		start := g.now()
		g.startSpawns()
		group := g.spawnGroups[0]
		slot := &group.slots[0]
		if slot.creature != nil || slot.last != start || group.event == 0 {
			t.Error("failed startup placement did not leave a vacant slot with a scheduled retry")
			return
		}
		tile := newTile(at, true, nil)
		tile.InternalAddItem(mustItem(t, g, e.s.ids.ground, 0))
		replaceTile(g, tile)
		e.vs.advance(999)
		if slot.creature != nil {
			t.Error("spawn retried before its interval")
		}
		e.vs.advance(1)
		if c := slot.creature; c == nil || c.Position() != at || c.monster.spawn != group || group.event != 0 {
			t.Error("unblocked slot did not spawn on retry and clear its timer")
		}
	})
}

func TestSpawnOnRemovalCooldownAndSpectator(t *testing.T) {
	s := newScenario(t, "rateSpawn = 1\n")
	s.store.add("Alice", s.record(10, pos(105, 105, 7)))
	monsters := loadMonsterTestCatalog(t, s.g)
	s.must(func() {
		g := s.g
		spot := pos(108, 105, 7)
		clockAt(g, 1_000)
		g.Monsters = monsters
		g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{{Center: spot, Radius: 4, Monsters: []datapack.SpawnMonster{
			{Name: "Rat", Pos: spot, IntervalMS: 60_000},
			{Name: "Rat", Pos: pos(108, 106, 263), IntervalMS: 60_000},
		}}}})
		g.startSpawns()
		group := g.spawnGroups[0]
		if len(group.slots) != 1 || group.slots[0].creature == nil || group.event != 0 {
			t.Fatalf("startup: %+v", group)
		}
		slot := &group.slots[0]
		old := slot.creature
		if !g.removeCreature(old, false) || group.event == 0 {
			t.Fatal("removal without check")
		}
		check := func(ms int64) {
			clockAt(g, ms)
			g.stopEvent(group.event)
			g.checkSpawn(group)
		}
		check(61_000)
		if slot.creature != nil || slot.last != 61_000 {
			t.Fatalf("first check: %+v", slot)
		}
		g.Login(LoginRequest{Name: "Alice", AccountID: 2}, &recClient{})
		check(121_000)
		if slot.creature != nil || slot.last != 121_000 {
			t.Fatalf("spectator: %+v", slot)
		}
		g.removeCreature(&s.pl("Alice").Creature, false)
		check(180_999)
		if slot.creature != nil {
			t.Fatal("reapareceu cedo")
		}
		check(181_000)
		if slot.creature == nil || slot.creature == old || group.event != 0 {
			t.Fatalf("respawn: %+v", slot)
		}
	})
}

func TestSpawnRelease(t *testing.T) {
	for _, replace := range []bool{false, true} {
		name := "clear"
		if replace {
			name = "reload"
		}
		t.Run(name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g := e.s.g
				g.Monsters = loadMonsterTestCatalog(t, g)
				first, second := pos(109, 106, 7), pos(110, 106, 7)
				source := &datapack.Spawn{Center: first, Radius: 3, Monsters: []datapack.SpawnMonster{
					{Name: "Rat", Pos: first, IntervalMS: 2000},
					{Name: "Rat", Pos: second, IntervalMS: 3000},
				}}
				g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{source}})
				g.startSpawns()
				old := g.spawnGroups[0]
				if len(old.slots) != 2 || old.interval != 2000 || old.event != 0 {
					t.Fatalf("spawn group state at startup: %+v", old)
				}
				gone, kept := old.slots[0].creature, old.slots[1].creature
				if gone == nil || kept == nil || !g.RemoveCreature(gone) || old.event == 0 {
					t.Fatal("removal did not set the group timer")
				}
				id := old.event
				var late func()
				for _, ev := range e.vs.evs {
					if ev.id == id {
						late = ev.fn
						break
					}
				}
				if late == nil {
					t.Fatal("event absent from scheduler")
				}

				if replace {
					newSource := &datapack.Spawn{Center: first, Radius: -1}
					g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{newSource}})
					if group := g.spawnGroups[0]; group == old || group.interval != 60000 || group.radius != -1 || len(group.slots) != 0 || group.event != 0 {
						t.Errorf("new and empty group status: %+v", group)
					}
				} else {
					g.releaseSpawns()
					if g.Spawns != nil || g.spawnsStarted || len(g.spawnGroups) != 0 {
						t.Error("clear kept the spawn records")
					}
				}

				if e.vs.StopEvent(id) {
					t.Error("old spawn group's event was still scheduled")
				}
				late()
				if old.event != 0 || len(old.slots) != 0 || gone.monster.spawn != nil ||
					kept.monster.spawn != nil || kept.IsRemoved() || kept.Position() != second {
					t.Error("cleaning must cancel the timer, empty the group and release the bonds without removing the living monster")
				}
			})
		})
	}
}

func TestSpawnConvinceAndSpectators(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(109, 106, 6), 4})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		scheduler := &vsched{now: 10_000}
		g.sched, g.Now = scheduler, func() int64 { return scheduler.now }
		g.Monsters = loadMonsterTestCatalog(t, g)
		spot := pos(109, 106, 7)
		g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{{Center: spot, Radius: 3, Monsters: []datapack.SpawnMonster{
			{Name: "Rat", Pos: spot, IntervalMS: 2000},
		}}}})
		g.startSpawns()
		group := g.spawnGroups[0]
		slot := &group.slots[0]
		tamed := slot.creature
		if !g.ConvinceCreature(&alice.Creature, tamed) || tamed.Master() != &alice.Creature ||
			tamed.monster.spawn != nil || tamed.masterRadius != ^uint32(0) ||
			slot.creature != nil || slot.last != 10_000 || group.event != 0 {
			t.Fatal("domestication should drop the slot without changing the instant or arming event")
		}

		g.scheduleSpawnCheck(group)
		scheduler.advance(2000)
		if slot.creature != nil || slot.last != 12_000 || group.event == 0 {
			t.Fatal("player on the same floor must block the respawn and restart the deadline")
		}
		ignored := *alice.group
		ignored.Flags |= 1 << enums.PlayerFlag_IgnoredByMonsters
		alice.group = &ignored
		scheduler.advance(2000)
		if slot.creature == nil || slot.creature == tamed || group.event != 0 || tamed.IsRemoved() {
			t.Fatal("player ignored and player on the other floor should not prevent the respawn")
		}
	})
}
