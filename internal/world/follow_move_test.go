// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// A move posts a route update if a follow path exists, including an empty path.
func TestFollowedMovePathUpdatesImmediately(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(110, 106, 7))
		g.PlayerFollow(alice.id, target.id)
		e.vs.drain()
		if alice.followed != target || len(alice.walkDirs) != 0 {
			t.Fatalf("following: followed=%v route=%v", alice.followed == target, alice.walkDirs)
		}
		start := alice.Position()
		if rv := g.MoveCreature(target, position.SOUTH, 0); rv != enums.RET_NOERROR {
			t.Fatalf("move the followed creature: %d", rv)
		}
		e.vs.drain()
		if alice.Position() == start && len(alice.walkDirs) == 0 {
			t.Error("when the followed creature moves away, updateCreatureWalk should recalculate the path immediately")
		}
	})
	e2 := stateScenario(t, "", time.Unix(10, 0))
	e2.s.must(func() {
		g, alice := e2.s.g, e2.s.pl("Alice")
		target := monsterOf(t, g, pos(110, 107, 7))
		g.PlayerFollow(alice.id, target.id)
		e2.vs.drain()
		alice.hasFollowPath = false
		alice.walkDirs = nil
		start := alice.Position()
		g.MoveCreature(target, position.SOUTH, 0)
		e2.vs.drain()
		if alice.Position() != start || len(alice.walkDirs) != 0 {
			t.Error("without hasFollowPath nothing is recalculated at the time of step")
		}
	})
}

// Protection zone entry drops the attacked target while a follow-only target remains.
func TestZoneChangeDropsAttackedButNotFollowed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		attack bool
		want   bool
	}{{"followed only", false, false}, {"attacked", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
				alice.secure = SECUREMODE_OFF
				g.Map.TileAt(pos(113, 105, 7)).SetFlag(TILESTATE_PROTECTIONZONE)
				if tc.attack {
					alice.attacked, alice.followed = &bob.Creature, nil
				} else {
					g.PlayerFollow(alice.id, bob.id)
					e.vs.drain()
					if alice.followed != &bob.Creature {
						t.Fatal("Alice should follow Bob")
					}
				}
				mark := len(e.cl["Alice"].events())
				if rv := g.MoveCreature(&bob.Creature, position.EAST, 0); rv != enums.RET_NOERROR {
					t.Fatalf("Bob enters PZ: %d", rv)
				}
				e.vs.drain()
				lost := e.cl["Alice"].has("text:0x1a:Target lost.")
				dropped := alice.attacked == nil && alice.followed == nil
				if dropped != tc.want {
					t.Errorf("attacking=%v: target dropped=%v (attacked=%v followed=%v), expected %v", tc.attack, dropped, alice.attacked != nil, alice.followed != nil, tc.want)
				}
				if tc.want != lost && tc.want {
					t.Errorf("the target fell without the 'Target lost.' message: %v", since(e.cl["Alice"], mark))
				}
				if !tc.want && lost {
					t.Errorf("following a creature without attacking it should not send 'Target lost.': %v", since(e.cl["Alice"], mark))
				}
			})
		})
	}
}

// An eligible extra swing is posted as soon as movement brings the target into range.
func TestExtraSwingOnMovement(t *testing.T) {
	t.Run("player with attack cooldown elapsed", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			elapsed int64
			swings  bool
		}{{"cooldown elapsed", 5000, true}, {"cooldown still active", 100, false}} {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				target := monsterOf(t, g, pos(111, 105, 7))
				alice.attacked = target
				now := g.now()
				alice.lastAttack = uint64(now - tc.elapsed)
				before := alice.lastAttack
				if rv := g.MoveCreature(target, position.NORTH, 0); rv != enums.RET_NOERROR {
					t.Fatalf("%s: Target step: %d", tc.name, rv)
				}
				e.vs.drain()
				if swung := alice.lastAttack != before; swung != tc.swings {
					t.Errorf("%s: attack on step=%v (lastAttack %d→%d), expected %v", tc.name, swung, before, alice.lastAttack, tc.swings)
				}
			})
		}
	})
	t.Run("player without a previous attack gets no extra attack", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := monsterOf(t, g, pos(111, 105, 7))
			alice.attacked, alice.lastAttack = target, 0
			g.MoveCreature(target, position.NORTH, 0)
			e.vs.drain()
			if alice.lastAttack != 0 {
				t.Error("lastAttack > 0 enables the extra attack: a target step should not trigger a hit without a prior attack")
			}
		})
	})
	t.Run("monster melee attack out of range", func(t *testing.T) {
		for _, extra := range []bool{true, false} {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, bob := e.s.g, e.s.pl("Bob")
				typ := &datapack.MonsterType{Name: "Biter", Health: 100, HealthMax: 100, IsHostile: true, IsAttackable: true,
					Attacks: []datapack.MonsterSpell{{IsCombatSpell: true, CombatType: enums.COMBAT_PHYSICALDAMAGE, IsMelee: true,
						Interval: 2000, Chance: 100, Range: 1, MinCombatValue: -10, MaxCombatValue: -10}}}
				m := g.newMonster(typ)
				if !g.placeNewMonster(m, pos(112, 107, 7), false, false, false) {
					t.Fatal("monster placement")
				}
				if !m.monster.chooseTarget(&bob.Creature) {
					t.Fatal("the monster should choose Bob")
				}
				m.monster.extraMelee = extra
				bob.health = 400
				before := bob.health
				if rv := g.MoveCreature(&bob.Creature, position.SOUTH, 0); rv != enums.RET_NOERROR {
					t.Fatalf("Bob Step: %d", rv)
				}
				e.vs.drain()
				if hit := bob.health < before; hit != extra {
					t.Errorf("extraMelee=%v: attack on step=%v (health %d→%d), expected %v", extra, hit, before, bob.health, extra)
				}
			})
		}
	})
}

// A pending walk action blocks the posted follow update.
func TestFollowRecalcWaitsForPendingWalkAction(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(110, 106, 7))
		g.PlayerFollow(alice.id, target.id)
		e.vs.drain()
		if alice.followed != target || !alice.hasFollowPath {
			t.Fatalf("following at melee range: followed=%v hasFollowPath=%v", alice.followed == target, alice.hasFollowPath)
		}
		repeated := 0
		if !g.walkTo(alice, pos(110, 103, 7), 10, func() { repeated++ }) {
			t.Fatal("with no path to action")
		}
		e.vs.drain()
		e.vs.advance(int64(alice.stepDuration()))
		if alice.Position() != pos(110, 104, 7) {
			t.Fatalf("step of action: Alice in %v, expected (110,104,7)", alice.Position())
		}
		if len(alice.walkDirs) != 0 {
			t.Errorf("there is pending action: the recalculation of the following cannot change the step (route=%v)", alice.walkDirs)
		}
		if alice.walkTask == nil {
			t.Error("the saved action is still waiting for the walk to finish")
		}
		e.vs.advance(2000)
		if repeated != 1 || alice.Position() != pos(110, 104, 7) {
			t.Errorf("the action repeats once in place of the action step: repetitions=%d, Alice in %v", repeated, alice.Position())
		}
	})
}

// The path update precedes the swing, so the monster can move into range first.
func TestMonsterFollowBlockRunsBeforeSwing(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, bob := e.s.g, e.s.pl("Bob")
		typ := &datapack.MonsterType{Name: "Biter", Health: 100, HealthMax: 100, BaseSpeed: 200, IsHostile: true, IsAttackable: true,
			TargetDistance: 1, Attacks: []datapack.MonsterSpell{{IsCombatSpell: true, CombatType: enums.COMBAT_PHYSICALDAMAGE, IsMelee: true,
				Interval: 2000, Chance: 100, Range: 1, MinCombatValue: -10, MaxCombatValue: -10}}}
		m := g.newMonster(typ)
		if !g.placeNewMonster(m, pos(112, 106, 7), false, false, false) {
			t.Fatal("monster placement")
		}
		if !m.monster.chooseTarget(&bob.Creature) || !m.monster.hasFollowPath {
			t.Fatalf("the monster should choose Bob with path: hasFollowPath=%v", m.monster.hasFollowPath)
		}
		e.vs.drain()
		m.monster.extraMelee = true
		m.stopEventWalk()
		bob.health = 400
		before := bob.health
		if rv := g.MoveCreature(&bob.Creature, position.NORTH, 0); rv != enums.RET_NOERROR {
			t.Fatalf("Bob Step: %d", rv)
		}
		if len(e.vs.tasks) != 2 {
			t.Fatalf("Bob's step schedules path recalculation and the pending attack: %d tasks", len(e.vs.tasks))
		}
		first := e.vs.tasks[0]
		e.vs.tasks = e.vs.tasks[1:]
		first()
		if m.Position() != pos(112, 105, 7) || bob.health != before {
			t.Errorf("the first task is the recalculation of the route (approach step, no hit): monster in %v (expected (112,105,7)), health of Bob %d→%d",
				m.Position(), before, bob.health)
		}
		e.vs.drain()
		if bob.health >= before {
			t.Errorf("the pending attack follows the path recalculation and hits at close range: Bob's health %d→%d", before, bob.health)
		}
	})
}

func TestMonsterSelfMoveDropsOnlyAttackedImmediately(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, bob := e.s.g, e.s.pl("Bob")
		m := biterAt(t, g, pos(112, 106, 7))
		m.c.setAttackedCreature(&bob.Creature)
		m.attackTicks, m.extraMelee = 900, false
		if m.attacked != &bob.Creature || m.followed != nil {
			t.Fatalf("fixture: attack target=%v followed creature=%v", m.attacked != nil, m.followed != nil)
		}
		if rv := g.TeleportThing(m.c, nil, pos(135, 125, 7), false, true); rv != enums.RET_NOERROR {
			t.Fatalf("monster exits window: %d", rv)
		}
		if m.attacked != nil {
			t.Error("the monster's own step out of the window lets the attacked at the time, without waiting to think")
		}
		if m.attackTicks != 0 || !m.extraMelee {
			t.Errorf("onAttackedCreatureDisappear: attackTicks=%d (expected 0), extraMelee=%v (expected true)", m.attackTicks, m.extraMelee)
		}
	})
}
