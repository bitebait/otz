// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestMonsterFollowPostsRecalcBeforeInvalidating(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hasPath bool
		move    func(g *Game, m *monster, bob *Player) enums.ReturnValue
		tasks   int
	}{
		{"followed target changes floors", true, func(g *Game, _ *monster, bob *Player) enums.ReturnValue {
			return g.internalTeleport(&bob.Creature, nil, pos(112, 105, 6), true, FLAG_NOLIMIT, false)
		}, 1},
		{"followed target leaves the viewport", true, func(g *Game, _ *monster, bob *Player) enums.ReturnValue {
			return g.internalTeleport(&bob.Creature, nil, pos(135, 125, 7), true, FLAG_NOLIMIT, false)
		}, 1},
		{"the monster itself changes floor", true, func(g *Game, m *monster, _ *Player) enums.ReturnValue {
			return g.internalTeleport(m.c, nil, pos(112, 106, 6), true, FLAG_NOLIMIT, false)
		}, 1},
		{"no route does not post", false, func(g *Game, _ *monster, bob *Player) enums.ReturnValue {
			return g.internalTeleport(&bob.Creature, nil, pos(135, 125, 7), true, FLAG_NOLIMIT, false)
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
				if rv := g.internalTeleport(&alice.Creature, nil, pos(135, 120, 7), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
					t.Fatalf("Alice left the scene: %d", rv)
				}
				m := biterAt(t, g, pos(112, 106, 7))
				if !m.chooseTarget(&bob.Creature) || m.followed != &bob.Creature || !m.hasFollowPath {
					t.Fatalf("The monster follows Bob with route: followed=%v route=%v", m.followed != nil, m.hasFollowPath)
				}
				e.vs.drain()
				m.hasFollowPath = tc.hasPath
				if rv := tc.move(g, m, bob); rv != enums.RET_NOERROR {
					t.Fatalf("movement: %d", rv)
				}
				if m.followed != nil {
					t.Error("the followed creature that changed floor or left the window is cleared")
				}
				if m.updatingFollowPath {
					t.Error("the recalculation mark is clean before draining")
				}
				if len(e.vs.tasks) != tc.tasks {
					t.Errorf("Posted tasks: %d, Expected %d", len(e.vs.tasks), tc.tasks)
				}
				e.vs.drain()
				if m.followed != nil || m.updatingFollowPath {
					t.Errorf("the posted task finds the followed creature nil and does not restore it: followed=%v mark=%v", m.followed != nil, m.updatingFollowPath)
				}
			})
		})
	}
}

func TestMonsterKeepsPathStateWhenFollowIsDropped(t *testing.T) {
	setup := func(t *testing.T, e *stateEnv) (*Game, *monster, *Creature) {
		g := e.s.g
		target := monsterOf(t, g, pos(116, 108, 7))
		m := biterAt(t, g, pos(112, 108, 7))
		if !m.setFollowTarget(target) || m.followed != target || !m.hasFollowPath || len(m.c.walkDirs) != 3 {
			t.Fatalf("fixture: following with 3 path steps: followed=%v route=%v steps=%d", m.followed != nil, m.hasFollowPath, len(m.c.walkDirs))
		}
		m.forceFollowUpdate = true
		return g, m, target
	}
	t.Run("nil follow target", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			_, m, _ := setup(t, e)
			if !m.setFollowTarget(nil) {
				t.Error("dropping the followed creature returns true")
			}
			if m.followed != nil || m.updatingFollowPath {
				t.Errorf("followed null and isUpdatingPath off: followed=%v mark=%v", m.followed != nil, m.updatingFollowPath)
			}
			if !m.hasFollowPath || !m.forceFollowUpdate || len(m.c.walkDirs) != 3 {
				t.Errorf("the route that already there is is: hasFollowPath=%v forceFollowUpdate=%v steps=%d (expected true, true, 3)",
					m.hasFollowPath, m.forceFollowUpdate, len(m.c.walkDirs))
			}
		})
	})
	t.Run("invalid target", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, m, _ := setup(t, e)
			far := monsterOf(t, g, pos(140, 130, 7))
			if m.setFollowTarget(far) {
				t.Error("Target outside canSee returns false")
			}
			if m.followed != nil {
				t.Error("invalid target clears the followed creature")
			}
			if !m.hasFollowPath || !m.forceFollowUpdate || len(m.c.walkDirs) != 3 {
				t.Errorf("invalid target does not move the route: hasFollowPath=%v forceFollowUpdate=%v steps=%d (expected true, true, 3)",
					m.hasFollowPath, m.forceFollowUpdate, len(m.c.walkDirs))
			}
		})
	})
	t.Run("control: a new valid target clears everything", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, m, _ := setup(t, e)
			other := monsterOf(t, g, pos(112, 112, 7))
			if !m.setFollowTarget(other) || m.followed != other {
				t.Fatal("the new target is followed")
			}
			if m.forceFollowUpdate || !m.updatingFollowPath || !m.hasFollowPath || len(m.c.walkDirs) != 3 {
				t.Errorf("following a new target should clear the forced update, mark the path for updating, and recalculate the route: force=%v mark=%v route=%v steps=%d",
					m.forceFollowUpdate, m.updatingFollowPath, m.hasFollowPath, len(m.c.walkDirs))
			}
		})
	})
}

func TestSummonFinishesRouteWhenFollowIsDropped(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(116, 108, 7))
		m := biterAt(t, g, pos(112, 108, 7))
		m.c.setMaster(&alice.Creature)
		e.vs.drain()
		if !m.setFollowTarget(target) || len(m.c.walkDirs) != 3 {
			t.Fatalf("fixture: the summon follows with 3 route steps: %d", len(m.c.walkDirs))
		}
		m.setFollowTarget(nil)
		if len(m.c.walkDirs) != 3 {
			t.Fatalf("dropping the followed creature does not empty the route: %d steps", len(m.c.walkDirs))
		}
		e.vs.advance(5000)
		if m.c.Position() != position.New(115, 108, 7) || len(m.c.walkDirs) != 0 {
			t.Errorf("the summon finishes the 3 route steps: in %v with %d pending steps, expected (115,108, 7) and 0", m.c.Position(), len(m.c.walkDirs))
		}
	})
}

func TestMonsterClearsUpdatePathMarkAfterInvalidTarget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		clear func(m *monster)
	}{
		{"setFollowCreature(NULL)", func(m *monster) { m.setFollowTarget(nil) }},
		{"think with no follow target", func(m *monster) { m.thinkFollowPath(500) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g := e.s.g
				m := biterAt(t, g, pos(112, 108, 7))
				if !m.setFollowTarget(monsterOf(t, g, pos(116, 108, 7))) || !m.updatingFollowPath || len(m.c.walkDirs) != 3 {
					t.Fatalf("fixture: following with the tag on and 3 steps: mark=%v steps=%d", m.updatingFollowPath, len(m.c.walkDirs))
				}
				if m.setFollowTarget(monsterOf(t, g, pos(140, 130, 7))) || m.followed != nil || !m.updatingFollowPath {
					t.Fatalf("invalid target zeros only the pointer and leaves armed mark: followed=%v mark=%v", m.followed != nil, m.updatingFollowPath)
				}
				tc.clear(m)
				if m.updatingFollowPath {
					t.Error("with no followed creature the recalculation mark is turned off")
				}
				if !m.hasFollowPath || len(m.c.walkDirs) != 3 {
					t.Errorf("The route that was already there is: hasFollowPath=%v steps=%d (expected true and 3)", m.hasFollowPath, len(m.c.walkDirs))
				}
			})
		})
	}
}

func TestMonsterLosesTargetAtMapEdge(t *testing.T) {
	for _, x := range []uint16{11, 31} {
		t.Run(fmt.Sprint(x), func(t *testing.T) {
			s := newScenario(t, "")
			playerPos := pos(x-1, 101, 7)
			rec := s.record(1, playerPos)
			s.store.add("Alice", rec)
			s.must(func() {
				s.tile(x, 100, 7, s.ids.ground)
				s.tile(x-1, 100, 7, s.ids.ground)
				s.tile(playerPos.X, playerPos.Y, playerPos.Z, s.ids.ground)
			})
			s.login("Alice", rec.AccountID)
			s.must(func() {
				g, player := s.g, s.pl("Alice")
				rat := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, IsHostile: true, TargetDistance: 1})
				if !g.placeNewMonster(rat, pos(x, 100, 7), false, false, false) ||
					!slices.Contains(rat.monster.targets, &player.Creature) {
					t.Errorf("Monster on X=%d didn't get Alice", x)
					return
				}
				to := g.Map.TileAt(pos(x-1, 100, 7))
				g.moveCreatureTile(nil, rat, rat.tile, to, false)
				if got := slices.Contains(rat.monster.targets, &player.Creature); got != (x == 31) {
					t.Errorf("target after step for X=%d=%v", x-1, got)
				}
			})
		})
	}
}

func TestMonsterPushTeleportBack(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g, at := s.g, pos(110, 105, 7)
		pusher := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 60, HealthMax: 60, CanPushCreatures: true}, pos(109, 105, 7))
		typ := &datapack.MonsterType{Health: 30, HealthMax: 30, BaseSpeed: 150, Pushable: true}
		obstacle := placeMonsterFromType(t, g, typ, at)
		var exits int
		s.scripts.onMove = func(_ *Creature, c *Creature, from, _ *Tile, stepping bool) uint32 {
			if !stepping && c == obstacle && from.pos == at {
				exits++
				if ret := g.TeleportThing(c, nil, at, false, false); ret != enums.RET_NOERROR {
					t.Errorf("return teleport: %v", ret)
				}
			}
			return 1
		}
		pusher.monster.pushObstacles(position.EAST)
		pusher.monster.pushObstacles(position.EAST)
		if exits != 1 || obstacle.Position() != at || obstacle.health != 0 || obstacle.lootDrop != lootDropNone {
			t.Errorf("returned obstacle: exits=%d position=%v health=%d loot=%v", exits, obstacle.Position(), obstacle.health, obstacle.lootDrop)
		}
	})
}

func TestMonsterPushAttemptsEachObstacleOnce(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g, at := s.g, pos(110, 105, 7)
		pusher := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 60, HealthMax: 60, CanPushCreatures: true}, pos(109, 105, 7))
		typ := &datapack.MonsterType{Health: 30, HealthMax: 30, BaseSpeed: 150, Pushable: true}
		second := placeMonsterFromType(t, g, typ, at)
		first := placeMonsterFromType(t, g, typ, pos(115, 105, 7))
		if ret := g.TeleportThing(first, nil, at, false, false); ret != enums.RET_NOERROR {
			t.Fatalf("stack obstacles: %v", ret)
		}
		var firstExits, secondExits int
		s.scripts.onMove = func(_ *Creature, c *Creature, from, _ *Tile, stepping bool) uint32 {
			if stepping || from.pos != at {
				return 1
			}
			if c == first {
				firstExits++
			} else if c == second {
				secondExits++
				if ret := g.TeleportThing(first, nil, at, false, false); ret != enums.RET_NOERROR {
					t.Errorf("return first obstacle: %v", ret)
				}
			}
			return 1
		}
		pusher.monster.pushObstacles(position.EAST)
		if firstExits != 1 || secondExits != 1 || first.Position() != at || second.Position() == at || first.health != 30 {
			t.Errorf("push: exits=(%d,%d) positions=(%v,%v) first health=%d", firstExits, secondExits, first.Position(), second.Position(), first.health)
		}
	})
}

const monsterTeleportConfig = "teleportPlayerSummons = true\n"

func TestMasterTileAndShuffledNeighbors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		walkable bool
		reverse  bool
		want     position.Position
	}{
		{"master's tile first", true, true, pos(126, 105, 7)},
		{"first neighboring tile", false, false, pos(125, 104, 7)},
		{"the last neighbor becomes the first", false, true, pos(128, 105, 7)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, monsterTeleportConfig, cfx{"Alice", pos(109, 105, 7), 4})
			s.must(func() {
				g, owner := s.g, &s.pl("Alice").Creature
				if tc.walkable {
					owner.player.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_IsWalkable}
				}
				pet := placeMonsterFromType(t, g, &datapack.MonsterType{Name: "Pet", Health: 30, HealthMax: 30}, pos(110, 105, 7))
				pet.setMaster(owner)
				shuffles := 0
				g.ShuffleRandom = func(n int) []int {
					shuffles++
					if n != 12 {
						t.Errorf("shuffled %d candidates; expected 12 without the center", n)
					}
					order := make([]int, n)
					for i := range order {
						order[i] = i
						if tc.reverse {
							order[i] = n - 1 - i
						}
					}
					return order
				}
				if ret := g.TeleportThing(owner, nil, pos(126, 105, 7), false, false); ret != enums.RET_NOERROR {
					t.Fatalf("move master: %v", ret)
				}
				if pet.Position() != tc.want || pet.monster.teleportToMaster || shuffles != 1 {
					t.Errorf("summon in %v, pending=%t, shuffles=%d; expected %v, false, 1",
						pet.Position(), pet.monster.teleportToMaster, shuffles, tc.want)
				}
			})
		})
	}
}

func TestPendingMasterTeleportKeepsThinking(t *testing.T) {
	origin, far, landing := pos(110, 105, 7), pos(126, 105, 7), pos(128, 105, 7)
	s, clients := combatScenario(t, monsterTeleportConfig,
		cfx{"Alice", pos(109, 105, 7), 4}, cfx{"Bob", pos(130, 107, 7), 4}, cfx{"Cara", pos(108, 108, 7), 4})
	s.must(func() {
		g, owner := s.g, &s.pl("Alice").Creature
		hooks := &monsterVetoScripts{recScripts: s.scripts}
		g.Scripts = hooks
		pet := placeMonsterFromType(t, g, &datapack.MonsterType{Name: "Pet", Health: 30, HealthMax: 30,
			Defenses: []datapack.MonsterSpell{{Name: "healing", Interval: 500, Chance: 100}}}, origin)
		pet.setMaster(owner)
		for x := uint16(124); x <= 128; x++ {
			for y := uint16(103); y <= 107; y++ {
				at := pos(x, y, 7)
				if at != landing && at != pos(128, 107, 7) {
					g.Map.TileAt(at).SetFlag(TILESTATE_PROTECTIONZONE)
				}
			}
		}
		// Distance-two landing checks the four orthogonal tiles. Leave a diagonal open as a control.
		id := find(t, g, "moving obstacle", func(it *items.ItemType) bool {
			return it.BlockSolid && it.Moveable && !it.Stackable && !it.AlwaysOnTop && !it.IsGroundTile() && !it.IsMagicField()
		})
		placeItem(t, g, landing, id)
		id = find(t, g, "fixed obstacle", func(it *items.ItemType) bool {
			return it.BlockSolid && !it.Moveable && !it.Stackable && !it.AlwaysOnTop && !it.IsGroundTile() && !it.IsMagicField()
		})
		wall := placeItem(t, g, landing, id)
		tile := g.Map.TileAt(landing)
		if tile.queryAddCreature(pet, FLAG_IGNOREBLOCKITEM) == enums.RET_NOERROR {
			t.Fatal("the fixed obstacle stopped blocking the search")
		}
		bob, cara := clients["Bob"], clients["Cara"]
		bobMark, caraMark := len(bob.events()), len(cara.events())
		if ret := g.TeleportThing(owner, nil, far, false, false); ret != enums.RET_NOERROR {
			t.Fatalf("move master: %v", ret)
		}
		if pet.Position() != origin || !pet.monster.teleportToMaster {
			t.Errorf("initial attempt: summon in %v, pending=%t", pet.Position(), pet.monster.teleportToMaster)
		}
		g.monsterThink(pet.monster, 500)
		if pet.Position() != origin || !pet.monster.teleportToMaster || hooks.casts != 1 {
			t.Errorf("New failure: summon in %v, pending=%t, defenses=%d; expected %v, true, 1",
				pet.Position(), pet.monster.teleportToMaster, hooks.casts, origin)
		}
		wantEvents(t, "failure with no effect at the origin", only(since(cara, caraMark), "effect:"), nil)
		wantEvents(t, "failure with no effect at the destination", only(since(bob, bobMark), "effect:"), nil)

		if ret := g.internalRemoveItem(wall, -1); ret != enums.RET_NOERROR {
			t.Fatalf("Remove fixed obstacle: %v", ret)
		}
		if tile.queryAddCreature(pet, 0) == enums.RET_NOERROR || tile.queryAddCreature(pet, FLAG_IGNOREBLOCKITEM) != enums.RET_NOERROR {
			t.Fatal("the mobile obstacle should only be accepted with FLAG_IGNOREBLOCKITEM")
		}
		g.monsterThink(pet.monster, 500)
		if pet.Position() != landing || pet.monster.teleportToMaster || hooks.casts != 2 {
			t.Errorf("New attempt: summon in %v, pending=%t, defenses=%d; expected %v, false, 2",
				pet.Position(), pet.monster.teleportToMaster, hooks.casts, landing)
		}
		g.monsterThink(pet.monster, 500)
		wantEvents(t, "effect at the origin once", only(since(cara, caraMark), "effect:"), []string{"effect:2@110,105,7"})
		wantEvents(t, "one effect at the destination", only(since(bob, bobMark), "effect:"), []string{"effect:10@128,105,7"})
	})
}

func TestPendingTeleportPreservesFollowForRejectedTarget(t *testing.T) {
	origin, far := pos(110, 105, 7), pos(126, 105, 7)
	s, _ := combatScenario(t, monsterTeleportConfig,
		cfx{"Alice", pos(109, 105, 7), 4},
		cfx{"Bob", pos(113, 105, 7), 4},
		cfx{"Cara", pos(131, 105, 7), 4})
	s.must(func() {
		g, owner := s.g, &s.pl("Alice").Creature
		previous, enemy := &s.pl("Bob").Creature, &s.pl("Cara").Creature
		pet := placeMonsterFromType(t, g, &datapack.MonsterType{
			Name: "Pet", Health: 30, HealthMax: 30, IsAttackable: true, TargetDistance: 1,
		}, origin)
		pet.setMaster(owner)
		m := pet.monster
		if !m.setFollowTarget(previous) || !m.hasFollowPath || len(pet.walkDirs) == 0 {
			t.Fatal("the summon needs a route to the previous followed creature")
		}
		route := slices.Clone(pet.walkDirs)
		for x := far.X - 2; x <= far.X+2; x++ {
			for y := far.Y - 2; y <= far.Y+2; y++ {
				g.Map.TileAt(pos(x, y, far.Z)).SetFlag(TILESTATE_PROTECTIONZONE)
			}
		}
		if ret := g.TeleportThing(owner, nil, far, false, false); ret != enums.RET_NOERROR ||
			!m.teleportToMaster || pet.Position() != origin || m.followed != previous {
			t.Fatalf("distant master: return=%v, pending=%t, summon=%v", ret, m.teleportToMaster, pet.Position())
		}
		if !owner.setAttackedCreature(enemy) || m.attacked != nil || slices.Contains(m.targets, enemy) {
			t.Fatal("Only the master must accept the distant target")
		}
		g.monsterThink(m, 500)
		if !m.teleportToMaster || m.attacked != nil || m.followed != previous ||
			!m.hasFollowPath || !slices.Equal(pet.walkDirs, route) {
			t.Errorf("rejected target changed follow-up: pending=%t, attacked=%p, followed=%p, route=%v",
				m.teleportToMaster, m.attacked, m.followed, pet.walkDirs)
		}

		owner.setAttackedCreature(nil)
		g.monsterThink(m, 500)
		if !m.teleportToMaster || m.attacked != nil || m.followed != nil || !slices.Equal(pet.walkDirs, route) {
			t.Errorf("without a target, trying to follow the distant master should drop the followed creature and keep the route: pending=%t, attacked=%p, followed=%p, route=%v",
				m.teleportToMaster, m.attacked, m.followed, pet.walkDirs)
		}
	})
}

func TestSummonFollowUsesMastersOrder(t *testing.T) {
	for _, tc := range []struct {
		name             string
		masterHasTarget  bool
		attackSelf       bool
		summonAttackable bool
	}{
		{name: "master without a target"},
		{name: "eligible target", masterHasTarget: true},
		{name: "one's own summon", attackSelf: true, summonAttackable: true},
		{name: "one's own summon is not attackable", attackSelf: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(109, 105, 7), 4}, cfx{"Bob", pos(113, 105, 7), 4})
			s.must(func() {
				g, owner := s.g, &s.pl("Alice").Creature
				enemy := &s.pl("Bob").Creature
				if tc.masterHasTarget && !owner.setAttackedCreature(enemy) {
					t.Fatal("The master should accept the target before summoning")
				}
				pet := g.newMonster(&datapack.MonsterType{
					Name: "Pet", Health: 30, HealthMax: 30, IsAttackable: tc.summonAttackable, TargetDistance: 1,
				})
				pet.setMaster(owner)
				if !g.placeNewMonster(pet, pos(110, 105, 7), false, false, false) {
					t.Fatal("placement of summon")
				}
				m := pet.monster
				var wantAttack *Creature
				wantFollow := owner
				switch {
				case tc.attackSelf:
					if !m.setFollowTarget(enemy) || !owner.setAttackedCreature(pet) || m.attacked != pet {
						t.Fatal("The master's order needs to reach the summon that was already following someone")
					}
					wantAttack, wantFollow = pet, nil
				case tc.masterHasTarget:
					if m.attacked != nil || !slices.Contains(m.targets, enemy) {
						t.Fatal("The master's target needs to be on the summon list that just appeared")
					}
					wantAttack, wantFollow = enemy, enemy
				}
				route := slices.Clone(pet.walkDirs)
				g.monsterThink(m, 500)
				if m.attacked != wantAttack || m.followed != wantFollow {
					t.Errorf("attacked=%p and followed=%p; expected %p and %p", m.attacked, m.followed, wantAttack, wantFollow)
				}
				if tc.attackSelf && (m.updatingFollowPath || !slices.Equal(pet.walkDirs, route)) {
					t.Errorf("aiming at itself should drop the followed creature without clearing the route: updating=%t, route=%v", m.updatingFollowPath, pet.walkDirs)
				}
			})
		})
	}
}

func TestMonsterDespawnRadius(t *testing.T) {
	var catalog *datapack.Monsters
	catalog, warnings, ok := catalog.LoadMonster(filepath.Join(dataRoot, "monster", "Rats", "rat.xml"),
		"Rat", realCatalog(t), datapack.MonsterOptions{})
	if !ok {
		t.Fatalf("Rat load: %v", warnings)
	}
	origin := pos(109, 106, 7)
	for _, tt := range []struct {
		name    string
		radius  int32
		floors  int32
		target  position.Position
		removed bool
	}{
		{name: "unlimited XY range on the same floor", radius: -1, floors: 1, target: pos(125, 120, 7)},
		{name: "floor at the limit", radius: -1, floors: 1, target: pos(125, 120, 8)},
		{name: "floor outside the limit", radius: -1, floors: 1, target: pos(109, 106, 9), removed: true},
		{name: "unlimited floors", radius: -1, target: pos(125, 120, 9)},
		{name: "at the edge of a positive radius", radius: 2, floors: 1, target: pos(111, 108, 7)},
		{name: "positive radius outside", radius: 2, floors: 1, target: pos(111, 109, 7), removed: true},
		{name: "zero radius disables despawn", floors: 1, target: pos(125, 120, 9)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newScenario(t, fmt.Sprintf("deSpawnRadius = %d\ndeSpawnRange = %d\n", tt.radius, tt.floors))
			g := s.g
			s.must(func() {
				g.Monsters = catalog
				g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{{
					Center: origin, Radius: 3,
					Monsters: []datapack.SpawnMonster{{Name: "Rat", Pos: origin, IntervalMS: 2000}},
				}}})
				g.startSpawns()
				rat := g.Map.TileAt(origin).TopCreature()
				if rat == nil || rat.monster == nil || rat.monster.spawn == nil || rat.monster.typ().IsLureable {
					t.Error("The Rat must be born at the spawn and be subject to the dump")
					return
				}
				tile := g.Map.TileAt(tt.target)
				if tile == nil {
					tile = s.tile(tt.target.X, tt.target.Y, tt.target.Z, s.ids.ground)
				}
				if code := g.TeleportThing(rat, nil, tt.target, false, false); code != enums.RET_NOERROR || tile.TopCreature() != rat {
					t.Errorf("Teleportation to %v: %v", tt.target, code)
					return
				}

				id := rat.ID()
				g.monsterThink(rat.monster, 500)
				if removed := rat.IsRemoved(); removed != tt.removed {
					t.Errorf("%d radius, vertical limit %d, destination %v: removed=%t, expected %t",
						tt.radius, tt.floors, tt.target, removed, tt.removed)
				}
				wantPresent := !tt.removed
				if (g.CreatureByID(id) == rat) != wantPresent || (tile.TopCreature() == rat) != wantPresent {
					t.Errorf("presence on the map and record should reflect removal=%t", tt.removed)
				}
			})
		})
	}
}

func TestFleeingSummonDance(t *testing.T) {
	origin, east := pos(109, 105, 7), pos(110, 105, 7)
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 108, 7), 4}, cfx{"Bob", pos(108, 105, 7), 4})
	g := s.g
	wall := find(t, g, "blocks projectiles", func(it *items.ItemType) bool {
		return !it.IsGroundTile() && it.BlockProjectile
	})
	s.must(func() {
		target, master := &s.pl("Alice").Creature, &s.pl("Bob").Creature
		c := placeMonsterFromType(t, g, &datapack.MonsterType{
			Name: "Caster", Health: 21, HealthMax: 60, RunAwayHealth: 20, TargetDistance: 3, IsHostile: true,
			Attacks: []datapack.MonsterSpell{{Name: "distance", Range: 3, Chance: 100}},
		}, origin)
		c.setMaster(master)
		m := c.monster
		m.attacked, m.followed = target, target
		g.Map.TileAt(pos(110, 106, 7)).InternalAddItem(mustItem(t, g, wall, 1))
		// East is the only dance tile that holds range and breaks line of sight.
		if !m.canWalkTo(position.EAST) || m.canWalkTo(position.WEST) ||
			!m.canAttackFrom(origin, target) || m.canAttackFrom(east, target) {
			t.Error("The probe needs free east to walk, no shooting line, and busy west.")
			return
		}
		rolls := 0
		g.MonsterRandom = func(_, hi int32) int32 {
			rolls++
			return hi
		}
		var flags uint32
		if _, ok := m.nextWalkStep(&flags); ok || rolls != 1 || flags != 0 {
			t.Errorf("Live 21: normal dance should reject east; step=%v, draws=%d, flags=%#x", ok, rolls, flags)
		}
		follow := m.followPathParams(target)
		c.health = 20
		if fleeFollow := m.followPathParams(target); fleeFollow != follow {
			t.Errorf("summon route changed with escape: %+v, expected %+v", fleeFollow, follow)
		}
		if dir, ok := m.nextWalkStep(&flags); !ok || dir != position.EAST || rolls != 1 || flags != 0 {
			t.Errorf("20 life: dance expected to the east without draw of chance; direction=%v, step=%v, draw=%d, flags=%#x", dir, ok, rolls, flags)
		}
		c.walkDirs = []position.Direction{position.NORTH}
		if dir, ok := m.nextWalkStep(&flags); !ok || dir != position.NORTH || flags != FLAG_PATHFINDING {
			t.Errorf("the lined route takes precedence over the dance: direction=%v, step=%v, flags=%#x", dir, ok, flags)
		}
	})
}

func TestMonsterPathRange(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		origin := pos(100, 105, 7)
		rat := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, BaseSpeed: 200, TargetDistance: 1})
		if !g.placeNewMonster(rat, origin, false, false, false) {
			t.Error("Monster placement failed")
			return
		}
		if !rat.monster.chooseTarget(&alice.Creature) || !rat.monster.hasFollowPath || len(rat.walkDirs) != 9 {
			t.Errorf("9 path steps in the 12 radius: followed=%v steps=%v", rat.monster.hasFollowPath, rat.walkDirs)
		}
		// A tile adjacent to x=114 lies beyond the 12-tile search radius.
		if dirs, ok := g.getPathToEx(rat, pos(114, 105, 7), rat.monster.followPathParams(&alice.Creature)); ok {
			t.Errorf("search exceeded 12 tiles: %v", dirs)
		}
	})
}

func TestMonsterRepaths(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	g := e.s.g
	blockerID := find(t, g, "wall", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid && !it.Moveable })
	var rat *Creature
	var checkPath func(*Creature)
	e.s.must(func() {
		rat = g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, BaseSpeed: 200,
			IsHostile: true, TargetDistance: 1, StaticAttackChance: 100})
		if !g.placeNewMonster(rat, pos(105, 105, 7), false, false, false) {
			t.Error("Monster placement failed")
			rat = nil
			return
		}
		checkPath = func(target *Creature) {
			steps := walk(rat.Position(), rat.walkDirs)
			if rat.monster.followed != target || !rat.monster.hasFollowPath || len(steps) == 0 ||
				distanceXY(steps[len(steps)-1], target.Position()) != 1 {
				t.Errorf("route to %s from %v: %v", target.Name(), rat.Position(), steps)
			}
		}
		alice, bob := e.s.pl("Alice"), e.s.pl("Bob")
		rat.lastStep = g.now()
		rat.monster.chooseTarget(&alice.Creature)
		checkPath(&alice.Creature)
		event := rat.eventWalk
		rat.monster.chooseTarget(&bob.Creature)
		checkPath(&bob.Creature)
		if event == 0 || rat.eventWalk != event {
			t.Error("the target change should reuse the step event")
		}
		// Bob remains visible after stepping beyond the old route.
		if g.TeleportThing(&bob.Creature, nil, pos(114, 105, 7), false, true) != enums.RET_NOERROR {
			t.Error("Bob movement failed")
		}
		e.vs.drain() // Drain the route update posted by Bob's move.
	})
	e.s.must(func() {
		if rat == nil {
			return
		}
		checkPath(&e.s.pl("Bob").Creature)
		if g.MoveCreature(rat, position.SOUTH, 0) != enums.RET_NOERROR {
			t.Error("monster movement failed")
		}
		e.vs.drain() // The monster's own move also posts a route update.
	})
	e.s.must(func() {
		if rat == nil {
			return
		}
		m := rat.monster
		bob := &e.s.pl("Bob").Creature
		checkPath(bob)
		m.thinkFollowPath(0)
		if len(rat.walkDirs) == 0 {
			t.Error("There was no way before the blocked step")
			return
		}
		blocked := nextPosition(rat.walkDirs[0], rat.Position())
		wall := mustItem(t, g, blockerID, 1)
		g.Map.TileAt(blocked).InternalAddItem(wall)
		m.cacheWalkTile(g.Map.TileAt(blocked)) // Simulate the tile-cache update from Creature::onAddTileItem.
		start := rat.Position()
		e.vs.advance(int64(rat.walkDelay()))
		if rat.Position() != start {
			t.Error("the step should fail at the block")
		}
		g.creatureThink(rat, eventCreatureThinkInterval)
		checkPath(bob)
		if len(rat.walkDirs) == 0 || nextPosition(rat.walkDirs[0], start) == blocked {
			t.Error("the recalculation after the failure should bypass the wall")
		}
		if g.RemoveItem(wall, -1) != enums.RET_NOERROR {
			t.Error("block removal failed")
		}
		m.thinkFollowPath(1999)
		if len(rat.walkDirs) == 0 || nextPosition(rat.walkDirs[0], start) == blocked {
			t.Error("the route changed before hoarding 2000 ms of think")
		}
		m.thinkFollowPath(1)
		if len(rat.walkDirs) == 0 || nextPosition(rat.walkDirs[0], start) != blocked {
			t.Error("the periodic recalculation should recover the direct route")
		}
	})
}

func TestMonsterReprioritizesFailedRoute(t *testing.T) {
	for _, tt := range []struct {
		name     string
		summoned bool
		speed    int32
		noMove   bool
	}{
		{name: "wild", speed: 200},
		{name: "summoned", summoned: true, speed: 200},
		{name: "immobile wild creature"},
		{name: "immobile summon", summoned: true},
		{name: "wild with movement disabled", speed: 200, noMove: true},
		{name: "summoned with movement disabled", summoned: true, speed: 200, noMove: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			g := e.s.g
			wallID := find(t, g, "wall", func(it *items.ItemType) bool {
				return !it.IsGroundTile() && it.BlockSolid && !it.Moveable
			})
			e.s.must(func() {
				alice, bob := &e.s.pl("Alice").Creature, &e.s.pl("Bob").Creature
				rat := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, BaseSpeed: tt.speed,
					IsHostile: true, TargetDistance: 1, StaticAttackChance: 100})
				origin := pos(105, 105, 7)
				if !g.placeNewMonster(rat, origin, false, false, false) {
					t.Error("Monster placement failed")
					return
				}
				if tt.summoned {
					master := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
					if !g.placeNewMonster(master, pos(104, 105, 7), false, false, false) {
						t.Error("Master's placement failed")
						return
					}
					rat.setMaster(master)
				}
				m := rat.monster
				m.targets = []*Creature{alice, bob}
				rat.lastStep = g.now()
				if tt.noMove {
					rat.SetNoMove(true)
				}
				m.chooseTarget(bob)
				if !m.hasFollowPath || len(rat.walkDirs) == 0 || !slices.Equal(m.targets, []*Creature{bob, alice}) {
					t.Error("found route should promote Bob to the top of the list")
				}
				if tt.speed == 0 {
					g.monsterThink(m, 0)
					if m.followed != bob || len(rat.walkDirs) == 0 || rat.eventWalk != 0 || rat.Position() != origin {
						t.Error("zero speed must maintain the target and valid route without scheduling or stepping")
					}
				}

				for dir := position.NORTH; dir <= position.NORTHEAST; dir++ {
					at := nextPosition(dir, bob.Position())
					g.Map.TileAt(at).InternalAddItem(mustItem(t, g, wallID, 1))
					m.cacheWalkTile(g.Map.TileAt(at)) // Simulate the tile-cache update from Creature::onAddTileItem.
				}
				m.forceFollowUpdate = true
				m.thinkFollowPath(0)
				if !m.isTarget(bob) || m.hasFollowPath || len(rat.walkDirs) != 0 || m.followed != bob {
					t.Error("Bob must remain visible and in chase without route")
				}
				if tt.speed == 0 && rat.eventWalk != 0 {
					t.Error("search without route should not schedule step with zero speed")
				}
				want := []*Creature{alice}
				if !tt.summoned {
					want = append(want, bob)
				}
				if !slices.Equal(m.targets, want) {
					t.Errorf("list after failure=%v, expected %v", m.targets, want)
				}

				g.monsterThink(m, 0)
				if tt.summoned {
					if m.followed != bob || m.attacked != bob {
						t.Error("invoked should not exchange the target of attack on its own")
					}
				} else if m.followed != alice || m.attacked != alice || !m.hasFollowPath || len(rat.walkDirs) == 0 {
					t.Error("Wild must switch to Alice and find your route")
				}
				if tt.speed == 0 && (rat.eventWalk != 0 || rat.Position() != origin) {
					t.Error("zero speed should prevent steps also after route failure")
				}
			})
		})
	}
}

func TestMonsterWalkAfterFailedRoute(t *testing.T) {
	for _, tt := range []struct {
		name   string
		haste  int32
		summon bool
	}{
		{name: "wild", haste: 200},
		{name: "no speed"},
		{name: "summoned", haste: 200, summon: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			g := e.s.g
			wall := find(t, g, "wall", func(it *items.ItemType) bool {
				return !it.IsGroundTile() && it.BlockSolid && !it.Moveable
			})
			ground := find(t, g, "fast ground", func(it *items.ItemType) bool {
				return it.IsGroundTile() && !it.BlockSolid && !it.BlockPathFind &&
					!slices.Contains(it.FloorChange[:], true) && it.Speed > 10 && it.Speed < 100
			})
			e.s.must(func() {
				origin, east := pos(105, 105, 7), pos(106, 105, 7)
				alice, bob := &e.s.pl("Alice").Creature, &e.s.pl("Bob").Creature
				for _, p := range []position.Position{origin, east} {
					tile := g.Map.TileAt(p)
					g.TransformItem(tile.ground, ground, -1)
				}
				walls := make(map[position.Position]struct{})
				for _, center := range []position.Position{origin, east, bob.Position()} {
					for dir := position.NORTH; dir <= position.NORTHEAST; dir++ {
						walls[nextPosition(dir, center)] = struct{}{}
					}
				}
				delete(walls, origin)
				delete(walls, east)
				for at := range walls {
					g.Map.TileAt(at).InternalAddItem(mustItem(t, g, wall, 1))
				}
				rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20,
					IsHostile: true, TargetDistance: 1, StaticAttackChance: 100})
				if tt.summon {
					rat.setMaster(alice)
				}
				if !g.placeNewMonster(rat, origin, false, false, false) {
					t.Error("placement from Rat failed")
					return
				}
				if !rat.monster.canWalkTo(position.EAST) {
					t.Errorf("%d floor should allow the only free step to the east", ground)
					return
				}
				if tt.haste != 0 {
					rat.addCondition(ConditionSpec{Type: conditionHaste, Ticks: 10000, SpeedDelta: tt.haste})
				}
				if rat.BaseSpeed() != 0 || rat.Speed() != tt.haste {
					t.Error("effective speed should only come from the rod")
					return
				}
				rat.monster.targets = []*Creature{bob}
				if !rat.monster.chooseTarget(bob) || rat.monster.hasFollowPath || len(rat.walkDirs) != 0 || rat.eventWalk != 0 {
					t.Error("isolated search without route must keep list of steps empty and do not schedule")
				}
				observer := e.cl["Alice"]
				mark := len(observer.events())
				g.creatureThink(rat, eventCreatureThinkInterval)
				if tt.haste == 0 {
					e.vs.advance(eventCreatureThinkInterval)
					if rat.eventWalk != 0 || rat.Position() != origin || len(only(since(observer, mark), "move:Rat:")) != 0 {
						t.Error("zero effective speed must prevent timer and movement")
					}
					return
				}
				delay := int64(rat.stepDuration())
				if rat.eventWalk == 0 || len(e.vs.evs) != 1 || delay <= 50 || delay >= eventCreatureThinkInterval ||
					rat.Position() != origin || rat.monster.hasFollowPath || len(rat.walkDirs) != 0 {
					t.Errorf("think output: timer=%d events=%d delay=%d position=%v route=%v directions=%v",
						rat.eventWalk, len(e.vs.evs), delay, rat.Position(), rat.monster.hasFollowPath, rat.walkDirs)
					return
				}
				e.vs.advance(delay - 1)
				if rat.Position() != origin || len(only(since(observer, mark), "move:Rat:")) != 0 {
					t.Error("step before the deadline")
				}
				e.vs.advance(1)
				if tt.summon {
					if rat.eventWalk != 0 || rat.Position() != origin || len(only(since(observer, mark), "move:Rat:")) != 0 {
						t.Error("invoked without route should not choose random step or reschedule")
					}
					return
				}
				if rat.Position() != east || rat.eventWalk == 0 || len(e.vs.evs) != 1 || len(only(since(observer, mark), "move:Rat:")) != 1 {
					t.Errorf("first deadline: position=%v timer=%d events=%d exits=%v", rat.Position(), rat.eventWalk, len(e.vs.evs), since(observer, mark))
				}
				e.vs.advance(delay)
				if rat.Position() != origin || rat.eventWalk == 0 || len(e.vs.evs) != 1 || len(only(since(observer, mark), "move:Rat:")) != 2 {
					t.Errorf("second deadline: position=%v timer=%d events=%d exits=%v", rat.Position(), rat.eventWalk, len(e.vs.evs), since(observer, mark))
				}
			})
		})
	}
}

func TestMonsterWalkWithExhaustedRoute(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		origin, wantPosition position.Position
		exhaustRoute, idle   bool
		wantTimer            bool
	}{
		{name: "adjacent", origin: pos(109, 105, 7), wantPosition: pos(109, 105, 7)},
		{name: "dance", origin: pos(108, 105, 7), wantPosition: pos(109, 104, 7), exhaustRoute: true, wantTimer: true},
		{name: "idle", origin: pos(109, 105, 7), wantPosition: pos(109, 105, 7), idle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			g := e.s.g
			wall := find(t, g, "wall", func(it *items.ItemType) bool {
				return !it.IsGroundTile() && it.BlockSolid && !it.Moveable
			})
			e.s.must(func() {
				rat := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, BaseSpeed: 200,
					IsHostile: true, TargetDistance: 1, StaticAttackChance: 100})
				if !g.placeNewMonster(rat, tc.origin, false, false, false) {
					t.Error("placement from Rat failed")
					return
				}
				g.Map.TileAt(pos(109, 106, 7)).InternalAddItem(mustItem(t, g, wall, 1))
				alice, bob := &e.s.pl("Alice").Creature, &e.s.pl("Bob").Creature
				m := rat.monster
				m.targets = []*Creature{bob, alice}
				rat.lastStep = g.now()
				if !m.chooseTarget(alice) || !m.hasFollowPath || rat.eventWalk == 0 || len(e.vs.evs) != 1 || m.targets[0] != alice {
					t.Error("valid route should promote target and schedule a timer")
					return
				}
				if tc.exhaustRoute {
					e.vs.advance(int64(rat.walkDelay()))
					if rat.Position() != pos(109, 105, 7) || len(rat.walkDirs) != 0 || rat.eventWalk == 0 || len(e.vs.evs) != 1 {
						t.Error("Previous step should exhaust the route and maintain timer")
						return
					}
					m.typ().StaticAttackChance = 0
					g.MonsterRandom = func(lo, hi int32) int32 { return hi }
				} else if len(rat.walkDirs) != 0 {
					t.Error("adjacent target shall produce valid route without directions")
				}
				if tc.idle {
					m.typ().StaticAttackChance = 0
					m.setIdle(true)
					if rat.eventWalk == 0 || len(e.vs.evs) != 1 {
						t.Error("an idle monster must reach the deadline with the timer that was already armed")
					}
				}
				e.vs.advance(int64(rat.walkDelay()))
				if rat.Position() != tc.wantPosition || (rat.eventWalk != 0) != tc.wantTimer {
					t.Errorf("deadline: position=%v, expected %v, timer=%d", rat.Position(), tc.wantPosition, rat.eventWalk)
				}
			})
		})
	}
}

func TestMonsterStepAtSpawnBoundary(t *testing.T) {
	var catalog *datapack.Monsters
	catalog, warnings, ok := catalog.LoadMonster(filepath.Join(dataRoot, "monster", "Rats", "rat.xml"),
		"Rat", realCatalog(t), datapack.MonsterOptions{})
	if !ok {
		t.Fatalf("Rat load: %v", warnings)
	}
	for _, walk := range []struct {
		name  string
		dance bool
	}{
		{name: "random"},
		{name: "dance", dance: true},
	} {
		for _, tt := range []struct {
			name       string
			xmlRadius  int32
			wantRadius uint32
			noMove     bool
			crosses    bool
		}{
			{name: "radius -1", xmlRadius: -1, wantRadius: ^uint32(0), crosses: true},
			{name: "radius 7", xmlRadius: 7, wantRadius: 7},
			{name: "noMove", xmlRadius: -1, wantRadius: ^uint32(0), noMove: true},
		} {
			t.Run(walk.name+"/"+tt.name, func(t *testing.T) {
				e := stateScenario(t, "deSpawnRadius = 1\n", time.Unix(10, 0))
				g := e.s.g
				doc, err := tools.ParseXML("spawn.xml", fmt.Appendf(nil,
					`<spawn centerpos="109,106,7" radius="%d"><monster name="Rat"/></spawn>`, tt.xmlRadius))
				if err != nil {
					t.Fatal(err)
				}
				spawn, warnings := datapack.ParseSpawnNode(doc.Root, doc.Path)
				if spawn == nil || spawn.Radius != tt.xmlRadius || len(warnings) != 0 {
					t.Fatalf("load spawn: %+v, warnings=%v", spawn, warnings)
				}
				wall := find(t, g, "wall", func(it *items.ItemType) bool {
					return !it.IsGroundTile() && it.BlockSolid && !it.Moveable
				})
				e.s.must(func() {
					g.Monsters = catalog
					g.SetSpawns(&datapack.Spawns{List: []*datapack.Spawn{spawn}})
					g.startSpawns()
					rat := g.Map.TileAt(spawn.Center).TopCreature()
					if rat == nil || rat.monster == nil || rat.masterRadius != tt.wantRadius {
						t.Error("The monster must receive the bits of the XML radius")
						return
					}
					rat.monster.walkCacheLoaded = true
					rat.monster.refreshWalkCache()
					boundary, outside := pos(109, 105, 7), pos(109, 104, 7)
					if g.MoveCreature(rat, position.NORTH, 0) != enums.RET_NOERROR || rat.Position() != boundary {
						t.Error("Rat must reach the edge of the configured radius")
						return
					}
					for _, at := range []position.Position{spawn.Center, pos(108, 105, 7)} {
						g.Map.TileAt(at).InternalAddItem(mustItem(t, g, wall, 1))
						rat.monster.cacheWalkTile(g.Map.TileAt(at))
					}
					if tt.noMove {
						rat.SetNoMove(true)
					}
					if walk.dance {
						g.MonsterRandom = func(_, hi int32) int32 { return hi }
						m := rat.monster
						if !m.chooseTarget(&e.s.pl("Alice").Creature) || !m.hasFollowPath || len(rat.walkDirs) != 0 {
							t.Error("The dance must begin with adjacent target and empty route")
							return
						}
					} else {
						rat.lastStep = g.now() - 1001
						rat.addEventWalk(false)
					}
					if rat.eventWalk == 0 || len(e.vs.evs) != 1 {
						t.Error("the walk timer is missing")
						return
					}
					e.vs.advance(e.vs.evs[0].due - e.vs.now)
					want := boundary
					if tt.crosses {
						want = outside
					}
					if rat.IsRemoved() || rat.Position() != want {
						t.Errorf("after step: position=%v, expected=%v, removed=%v", rat.Position(), want, rat.IsRemoved())
					}
					g.creatureThink(rat, eventCreatureThinkInterval)
					if rat.IsRemoved() != tt.crosses {
						t.Errorf("removal in think=%v, expected=%v", rat.IsRemoved(), tt.crosses)
					}
				})
			})
		}
	}
}

func TestMonsterLosesAttackOnProtectionZone(t *testing.T) {
	for _, moveMonster := range []bool{false, true} {
		t.Run(fmt.Sprintf("moveMonster=%t", moveMonster), func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g := s.g
				alice := s.pl("Alice")
				victim, client := &alice.Creature, clients["Alice"]
				g.PlayerLogout(s.pl("Bob").id)
				out, pz := pos(108, 105, 7), pos(109, 105, 7)
				g.Map.TileAt(pz).SetFlag(TILESTATE_PROTECTIONZONE)
				rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20, BaseSpeed: 200, TargetDistance: 1, IsHostile: true, IsAttackable: true})
				if !g.placeCreature(rat, out, false) || !rat.monster.chooseTarget(victim) {
					t.Error("Monster didn't select Alice")
					return
				}
				m := rat.monster
				mover := victim
				if moveMonster {
					mover = rat
				}
				begin := mover.Position()
				move := func(to position.Position) {
					t.Helper()
					if rv := g.TeleportThing(mover, nil, to, false, false); rv != enums.RET_NOERROR {
						t.Errorf("Teleport to %v: %v", to, rv)
					}
				}
				attack := func() {
					t.Helper()
					g.PlayerSetAttackedCreature(alice.id, rat.id)
					if alice.attacked != rat {
						t.Error("Alice did not select the monster outside PZ")
					}
				}
				attack()
				mark := len(client.events())
				m.attackTicks, m.extraMelee = 750, false
				move(pz)
				checkCleared := func() {
					t.Helper()
					if m.attacked != nil || m.followed != nil || m.attackTicks != 0 || !m.extraMelee || !slices.Contains(m.targets, victim) {
						t.Errorf("PZ: Attack=%p follow=%p ticks=%d extraMelee=%t list=%v", m.attacked, m.followed, m.attackTicks, m.extraMelee, m.targets)
					}
				}
				checkCleared()
				if alice.attacked != nil {
					t.Error("entry into PZ kept the player's target without permission")
				}
				wantEvents(t, "player without permission", only(since(client, mark), "canceltarget"), []string{"canceltarget"})
				g.monsterThink(m, 500)
				if moveMonster {
					if m.attacked != victim || !slices.Contains(m.targets, victim) {
						t.Error("think should select the victim who remained outside the PZ")
					}
				} else {
					checkCleared()
				}
				move(begin)
				if moveMonster {
					g.monsterThink(m, 500)
				}
				if m.attacked != victim || !slices.Contains(m.targets, victim) {
					t.Error("visible target was not reacquired outside PZ")
				}
				m.attackTicks, m.extraMelee = 250, false
				move(pos(110, 106, 7))
				if m.attacked != victim || m.attackTicks != 250 || m.extraMelee {
					t.Error("movement between open tiles cancelled the attack")
				}
				alice.group = &datapack.Group{Flags: uint64(1) << enums.PlayerFlag_IgnoreProtectionZone}
				attack()
				mark = len(client.events())
				move(pz)
				checkCleared()
				if alice.attacked != rat {
					t.Error("IgnoreProtectionZone did not retain the player's target")
				}
				wantEvents(t, "player with permission", only(since(client, mark), "canceltarget"), nil)
			})
		})
	}
}

func TestMonsterTargetChangeCooldown(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(113, 105, 7), 4})
	s.must(func() {
		g, alice, bob := s.g, &s.pl("Alice").Creature, &s.pl("Bob").Creature
		typ := &datapack.MonsterType{Name: "Rat", Health: 60, HealthMax: 60, TargetDistance: 3, ChangeTargetSpeed: 1000, ChangeTargetChance: 100}
		m := placeMonsterFromType(t, g, typ, pos(108, 105, 7)).monster
		m.followed = bob
		m.changeTarget(999)
		if m.followed != bob || m.targetTicks != 999 || m.targetCooldown != 0 {
			t.Error("the exchange must wait for the first full period")
		}
		m.changeTarget(1)
		if m.followed != alice || m.targetTicks != 0 || m.targetCooldown != 1000 {
			t.Error("the full period must select Alice and start cooldown")
		}
		m.changeTarget(999)
		if m.followed != alice || m.targetTicks != 0 || m.targetCooldown != 1 {
			t.Error("the current cooldown must hold the exchange")
		}
		m.changeTarget(1)
		if m.followed != bob || m.targetTicks != 0 || m.targetCooldown != 1000 {
			t.Error("the exchange will return to immediate when finishing the cooldown")
		}
	})
}

func TestPushObstaclesRemovesBlockedItemsAndKillsBlockedMonster(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(107, 105, 7), 4})
	s.must(func() {
		g := s.g
		dest := pos(110, 105, 7)
		typ := &datapack.MonsterType{Name: "Pusher", Health: 60, HealthMax: 60, CanPushItems: true, CanPushCreatures: true}
		c := placeMonsterFromType(t, g, typ, pos(109, 105, 7))
		blocked := placeMonsterFromType(t, g, &datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20, BaseSpeed: 150, Pushable: true}, dest)
		wall := find(t, g, "wall", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid && !it.Moveable })
		for d := position.NORTH; d <= position.NORTHEAST; d++ {
			placeItem(t, g, nextPosition(d, dest), wall)
		}
		movable := find(t, g, "moving obstacle", func(it *items.ItemType) bool {
			return !it.IsGroundTile() && !it.AlwaysOnTop && it.Moveable && it.BlockSolid
		})
		item := placeItem(t, g, dest, movable)
		mark := len(clients["Alice"].events())
		c.monster.pushObstacles(position.EAST)
		if !item.IsRemoved() || blocked.health != 0 || blocked.lootDrop != lootDropNone || blocked.IsRemoved() {
			t.Errorf("blocked: item removed=%t monster hp=%d loot=%v removed=%t", item.IsRemoved(), blocked.health, blocked.lootDrop, blocked.IsRemoved())
		}
		wantEvents(t, "tile effects", only(since(clients["Alice"], mark), "effect:"),
			[]string{"effect:2@110,105,7", "effect:3@110,105,7"})
	})
}

func TestMonsterAttackPolicy(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		alice, bob := &s.pl("Alice").Creature, &s.pl("Bob").Creature
		c := monsterOf(t, g, pos(108, 105, 7))
		m := c.monster
		policy, ok := any(m).(interface {
			setAttackPlayer(bool)
			addAttackList(string)
		})
		if !ok {
			t.Fatal("missing target native settings per player and by name")
		}
		if !slices.Contains(m.targets, alice) || !slices.Contains(m.targets, bob) || m.idle {
			t.Fatal("the monster must start active and treat the two players as targets")
		}
		c.setAttackedCreature(alice)
		m.setFollowTarget(alice)
		m.attackTicks = 321
		policy.setAttackPlayer(false)
		if m.attacked != nil || m.followed != nil || m.attackTicks != 0 || !m.extraMelee {
			t.Errorf("Target disabled: attacked=%v followed=%v ticks=%d extra=%t", m.attacked != nil, m.followed != nil, m.attackTicks, m.extraMelee)
		}
		if len(m.targets) != 0 || m.idle || !slices.Contains(m.friends, alice) || !slices.Contains(m.friends, bob) {
			t.Errorf("No attack on players: targets=%d friends=%d idle=%t", len(m.targets), len(m.friends), m.idle)
		}
		policy.addAttackList("alice")
		if len(m.targets) != 0 {
			t.Error("the list of names must distinguish capitals")
		}
		policy.addAttackList("Alice")
		policy.addAttackList("Alice")
		if !slices.Equal(m.targets, []*Creature{alice}) || slices.Contains(m.friends, alice) || !slices.Contains(m.friends, bob) {
			t.Error("the exact name should make only Alice target without duplicating it")
		}
		policy.setAttackPlayer(true)
		if !slices.Contains(m.targets, bob) || slices.Contains(m.friends, bob) {
			t.Error("Reactivate attacks should recover Bob as an opponent")
		}
	})
}

func TestMonsterChoosesMovingOpponent(t *testing.T) {
	for _, tc := range []struct {
		name string
		seen bool
		from position.Position
		to   position.Position
	}{
		{"enters view", false, pos(121, 105, 7), pos(120, 105, 7)},
		{"already in view", true, pos(114, 105, 7), pos(115, 105, 7)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", tc.from, 4}, cfx{"Bob", pos(107, 105, 7), 4})
			s.must(func() {
				g, alice, bob := s.g, &s.pl("Alice").Creature, &s.pl("Bob").Creature
				c := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 60, HealthMax: 60, IsAttackable: true, IsHostile: true})
				if !g.placeNewMonster(c, pos(109, 105, 7), false, false, false) {
					t.Fatal("Monster placement")
				}
				m := c.monster
				if m.followed != nil || m.attacked != nil || !slices.Contains(m.targets, bob) {
					t.Fatal("The monster must know Bob and start without combat")
				}
				if m.sees(alice.Position()) != tc.seen || slices.Contains(m.targets, alice) != tc.seen {
					t.Fatal("visibility and initial registration do not correspond to the scenario")
				}
				if rv := g.internalTeleport(alice, nil, tc.to, true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
					t.Fatalf("Alice movement: %v", rv)
				}
				if m.followed != alice || m.attacked != alice {
					t.Error("The creature that moved must be targeted before a think")
				}
				if rv := g.MoveCreature(bob, position.WEST, 0); rv != enums.RET_NOERROR {
					t.Fatalf("Bob movement: %v", rv)
				}
				if m.followed != alice || m.attacked != alice {
					t.Error("moving another opponent must preserve the target that is already followed")
				}
			})
		})
	}
}

func TestMonsterSearchRetriesFallback(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(125, 105, 7), 4}, cfx{"Bob", pos(110, 105, 7), 4})
	s.must(func() {
		g, far, near := s.g, &s.pl("Alice").Creature, &s.pl("Bob").Creature
		typ := &datapack.MonsterType{Name: "Rat", Health: 60, HealthMax: 60, IsAttackable: true, IsHostile: true}
		c := g.newMonster(typ)
		if !g.placeNewMonster(c, pos(108, 105, 7), false, false, false) {
			t.Fatal("Monster placement")
		}
		m := c.monster
		if !m.isTarget(far) || m.sees(far.Position()) || !m.sees(near.Position()) {
			t.Fatal("the first target should be outside the window at the time of starting the follow-up")
		}
		m.targets = []*Creature{far, near}
		m.selectTarget(searchTargetAttackRange)
		if m.followed != nil || m.attacked != nil {
			t.Fatal("scope search should not use reserve candidates")
		}
		m.selectTarget(searchTargetDefault)
		if m.followed != near || m.attacked != near {
			t.Error("the default search should follow the second target after the first failure")
		}

		m.clearCombatTarget(near)
		m.selectTarget(searchTargetNearest)
		if m.followed != near || m.attacked != near {
			t.Error("the search for proximity without candidate in reach should also try the second target.")
		}
	})
}

func TestQueuedMonsterStepChecksPathFlags(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g := e.s.g
		origin, dest := pos(107, 105, 7), pos(108, 105, 7)
		rat := activeWalkingRat(t, g, origin)
		m := rat.monster
		m.followed, m.hasFollowPath = &e.s.pl("Alice").Creature, true
		tile := g.Map.TileAt(dest)

		for _, flag := range []TileFlags{TILESTATE_NOFIELDBLOCKPATH, TILESTATE_IMMOVABLENOFIELDBLOCKPATH} {
			m.forceFollowUpdate = false
			rat.walkDirs = []position.Direction{position.EAST}
			tile.SetFlag(flag)
			if got := tile.queryAddCreature(rat, FLAG_IGNOREFIELDDAMAGE); got != enums.RET_NOERROR {
				t.Errorf("Tile with flag %#x refused consultation without PATHFINDING: %v", flag, got)
			}
			g.checkCreatureWalk(rat.id)
			tile.ResetFlag(flag)
			if rat.Position() != origin || len(rat.walkDirs) != 0 || !m.forceFollowUpdate {
				t.Errorf("flag %#x: %v position, %v route and %t recalculation; expected to refuse the step and ask for recalculation", flag, rat.Position(), rat.walkDirs, m.forceFollowUpdate)
				return
			}
		}

		rat.walkDirs = []position.Direction{position.EAST}
		g.checkCreatureWalk(rat.id)
		if rat.Position() != dest {
			t.Errorf("control without flags: %v position, expected %v", rat.Position(), dest)
		}
	})
}

func TestMonsterNoMoveAllowsQueuedFollow(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g := e.s.g
		rat := activeWalkingRat(t, g, pos(107, 105, 7))
		m := rat.monster
		target := &e.s.pl("Alice").Creature
		flags := uint32(FLAG_IGNOREFIELDDAMAGE)
		for _, noMove := range []bool{false, true} {
			if noMove {
				rat.SetNoMove(true)
			}
			if _, ok := m.nextWalkStep(&flags); ok == noMove {
				t.Errorf("random step accepted=%t with noMove=%t", ok, noMove)
			}
			if _, ok := m.danceStep(target, false); ok == noMove {
				t.Errorf("dance step accepted=%t with noMove=%t", ok, noMove)
			}
		}

		m.followed, m.hasFollowPath = target, true
		if !rat.startAutoWalk([]position.Direction{position.EAST, position.EAST}) || rat.eventWalk == 0 {
			t.Error("follow path with unscheduled noMove")
			return
		}
		e.vs.advance(int64(rat.stepDuration()))
		if !rat.cannotMove || rat.Position() != pos(108, 105, 7) {
			t.Errorf("Follow-up step: noMove=%t, position=%v, expected (108,105, 7)", rat.cannotMove, rat.Position())
		}
	})
}

func TestMonsterRefreshTargetsKeepsOrder(t *testing.T) {
	s, _ := combatScenario(t, "",
		cfx{name: "Alice", at: pos(107, 105, 7)},
		cfx{name: "Bob", at: pos(108, 105, 7)},
		cfx{name: "Carol", at: pos(109, 105, 7)})
	s.must(func() {
		g := s.g
		c := g.newMonster(&datapack.MonsterType{Name: "Hunter", Health: 100, HealthMax: 100})
		if !g.placeNewMonster(c, pos(106, 105, 7), false, false, true) {
			t.Error("could not place the monster")
			return
		}
		alice, bob, carol := &s.pl("Alice").Creature, &s.pl("Bob").Creature, &s.pl("Carol").Creature
		hidden := &Creature{health: 100, tile: newTile(pos(180, 105, 7), false, nil)}
		c.monster.targets = []*Creature{bob, hidden, alice}
		want := []*Creature{bob, alice, carol}
		for range 2 {
			c.monster.refreshTargets()
			if !slices.Equal(c.monster.targets, want) {
				t.Error("refresh did not preserve existing target order, remove the hidden target and append the new target once")
			}
		}
	})
}

// Diagonal ties preserve or adjust the current heading.
func TestMonsterLookDirectionOnDiagonal(t *testing.T) {
	const N, E, S, W = position.NORTH, position.EAST, position.SOUTH, position.WEST
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g := e.s.g
		mk := func(p position.Position) *Creature {
			m := g.newMonster(&datapack.MonsterType{Health: 60, HealthMax: 60, IsAttackable: true})
			if !g.placeNewMonster(m, p, false, false, false) {
				t.Fatalf("placement in %v", p)
			}
			return m
		}
		self := mk(pos(120, 115, 7))
		type step struct {
			dx, dy int32
			in     position.Direction
			want   position.Direction
		}
		var table []step
		for _, d := range []position.Direction{N, E, S, W} {
			table = append(table,
				step{3, 1, d, E}, step{-3, 1, d, W}, step{1, 3, d, S}, step{1, -3, d, N},
			)
		}
		table = append(table,
			step{-2, -2, S, W}, step{-2, -2, E, N}, step{-2, -2, N, N}, step{-2, -2, W, W},
			step{-2, 2, N, W}, step{-2, 2, E, S}, step{-2, 2, S, S}, step{-2, 2, W, W},
			step{2, -2, S, E}, step{2, -2, W, N}, step{2, -2, N, N}, step{2, -2, E, E},
			step{2, 2, N, E}, step{2, 2, W, S}, step{2, 2, E, E}, step{2, 2, S, S},
			step{0, 0, N, E}, step{0, 0, W, S}, step{0, 0, E, E}, step{0, 0, S, S},
		)
		for _, tc := range table {
			target := mk(position.New(uint16(int32(self.Position().X)+tc.dx), uint16(int32(self.Position().Y)+tc.dy), 7))
			if tc.dx == 0 && tc.dy == 0 {
				target = self
			}
			self.direction = tc.in
			self.monster.attacked = target
			self.monster.turnTo(target)
			if self.direction != tc.want {
				t.Errorf("Dx=%d dy=%d looking %d: Stayed %d, Expected %d", tc.dx, tc.dy, tc.in, self.direction, tc.want)
			}
			self.monster.attacked = nil
			if target != self {
				g.removeCreature(target, false)
			}
		}
	})
}

// Target search retries without a follow path. Failed paths move targets to the back.
func TestMonsterSearchesWhenFollowHasNoPath(t *testing.T) {
	newMonster := func(e *stateEnv) *Creature {
		g := e.s.g
		m := g.newMonster(&datapack.MonsterType{Name: "Hunter", Health: 100, HealthMax: 100, IsHostile: true, IsAttackable: true, TargetDistance: 1})
		if !g.placeNewMonster(m, pos(111, 108, 7), false, false, false) {
			t.Fatal("Monster placement")
		}
		return m
	}
	t.Run("search with no path to the follow target", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
			m := newMonster(e)
			m.monster.targets = []*Creature{&alice.Creature, &bob.Creature}
			m.monster.followed, m.monster.hasFollowPath = &alice.Creature, false
			g.monsterThink(m.monster, 500)
			if m.monster.followed != &bob.Creature {
				t.Errorf("no way to follow think should seek another target: following %v", m.monster.followed)
			}
		})
	})
	t.Run("with a path it does not search", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
			m := newMonster(e)
			m.monster.targets = []*Creature{&alice.Creature, &bob.Creature}
			m.monster.followed, m.monster.hasFollowPath = &alice.Creature, true
			g.monsterThink(m.monster, 500)
			if m.monster.followed != &alice.Creature {
				t.Errorf("with path think does not change the following: following %v", m.monster.followed)
			}
		})
	})
	t.Run("the list puts reachable creatures first", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		wall := find(t, e.s.g, "wall", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid && !it.Moveable })
		e.s.must(func() {
			g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
			m := newMonster(e)
			for dx := int32(-1); dx <= 1; dx++ {
				for dy := int32(-1); dy <= 1; dy++ {
					p := pos(uint16(112+dx), uint16(105+dy), 7)
					if (dx != 0 || dy != 0) && g.Map.TileAt(p).Creatures() == nil {
						g.Map.TileAt(p).InternalAddItem(mustItem(t, g, wall, 1))
						m.monster.cacheWalkTile(g.Map.TileAt(p))
					}
				}
			}
			m.monster.targets = []*Creature{&bob.Creature, &alice.Creature}
			m.monster.setFollowTarget(&bob.Creature)
			if m.monster.hasFollowPath || len(m.monster.targets) != 2 || m.monster.targets[0] != &alice.Creature || m.monster.targets[1] != &bob.Creature {
				t.Errorf("No way to Bob: hasFollowPath=%v list=%v, expected Alice and then Bob", m.monster.hasFollowPath, m.monster.targets)
			}
			m.monster.setFollowTarget(&alice.Creature)
			if !m.monster.hasFollowPath || m.monster.targets[0] != &alice.Creature {
				t.Errorf("on the way to Alice: hasFollowPath=%v list=%v, expected Alice ahead", m.monster.hasFollowPath, m.monster.targets)
			}
		})
	})
}

func TestMonsterForgetsDeadAttackTarget(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		friend := monsterOf(t, g, pos(113, 106, 7))
		m := biterAt(t, g, pos(112, 106, 7))
		m.friends = []*Creature{friend}
		m.targets = []*Creature{&bob.Creature, &alice.Creature}
		if !m.chooseTarget(&bob.Creature) || m.attacked != &bob.Creature || m.followed != &bob.Creature {
			t.Error("monster did not start attacking and following Bob")
			return
		}
		m.attackTicks, m.extraMelee = 500, false
		bob.health = 0

		m.updateCombatTarget()

		if m.attacked != nil || m.followed != nil || m.attackTicks != 0 || !m.extraMelee {
			t.Error("monster kept combat state for the dead target")
		}
		if !slices.Equal(m.targets, []*Creature{&alice.Creature}) || !slices.Equal(m.friends, []*Creature{friend}) {
			t.Error("monster did not drop only the dead target")
		}
	})
}

// Think drops an invalid attack target but keeps it in the target list until it leaves view.
func TestMonsterKeepsInvalidTargetInList(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		if rv := g.internalTeleport(&alice.Creature, nil, pos(135, 125, 7), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
			t.Fatalf("Alice left the scene: %d", rv)
		}
		typ := &datapack.MonsterType{Name: "Hunter", Health: 100, HealthMax: 100, IsHostile: true, IsAttackable: true, TargetDistance: 1}
		m := g.newMonster(typ)
		if !g.placeNewMonster(m, pos(112, 106, 7), false, false, false) {
			t.Fatal("Monster placement")
		}
		mon := m.monster
		if !mon.chooseTarget(&bob.Creature) || mon.attacked != &bob.Creature || !slices.Contains(mon.targets, &bob.Creature) {
			t.Fatalf("The monster was supposed to attack Bob: attacked=%v list=%v", mon.attacked, mon.targets)
		}
		bob.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
		g.monsterThink(mon, 500)
		if mon.attacked != nil {
			t.Error("invisible Bob: the monster drops the attack target")
		}
		if !slices.Contains(mon.targets, &bob.Creature) || mon.idle {
			t.Errorf("the invisible target is on the list and the monster is not idle: list=%v idle=%v", mon.targets, mon.idle)
		}
		if !mon.extraMelee {
			t.Error("losing the target should let the monster retry its next melee swing")
		}
		bob.removeConditions(conditionInvisible)
		g.monsterThink(mon, 500)
		if mon.attacked != &bob.Creature && mon.followed != &bob.Creature {
			t.Errorf("Bob visible again and still: the monster must reacquire it (attacked=%v followed=%v)", mon.attacked, mon.followed)
		}
	})
}

func TestMonsterWithoutAttackDropsInvisibleFollowedAtThinkStart(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		if rv := g.internalTeleport(&alice.Creature, nil, pos(135, 125, 7), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
			t.Fatalf("Alice left the scene: %d", rv)
		}
		m := g.newMonster(&datapack.MonsterType{Name: "Pacer", Health: 100, HealthMax: 100, BaseSpeed: 200, IsAttackable: true, TargetDistance: 1})
		if !g.placeNewMonster(m, pos(112, 108, 7), false, false, false) {
			t.Fatal("Monster placement")
		}
		mon := m.monster
		mon.targets = []*Creature{&bob.Creature}
		mon.setFollowTarget(&bob.Creature)
		if mon.followed != &bob.Creature || mon.attacked != nil {
			t.Fatalf("fixture: the monster follows without attacking (followed=%v attacked=%v)", mon.followed, mon.attacked)
		}
		bob.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
		m.RegisterEvent("Probe")
		var followedAtLua *Creature
		lua := false
		g.Scripts = creatureThinkProbe{GameScripts: g.Scripts, think: func(c *Creature) {
			if c == m {
				lua, followedAtLua = true, mon.followed
			}
		}}
		g.creatureThink(m, 500)
		if !lua {
			t.Fatal("the monster think event did not run")
		}
		if followedAtLua != nil || mon.followed != nil {
			t.Errorf("think starts by dropping the invisible followed creature, before Lua: following at Lua=%v, following at the end=%v", followedAtLua != nil, mon.followed != nil)
		}
		if !slices.Contains(mon.targets, &bob.Creature) {
			t.Errorf("Bob stays on the target list: %v", mon.targets)
		}
	})
}
