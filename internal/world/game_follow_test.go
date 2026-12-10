// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestPlayerStopsAtNextStepWhenFollowedDisappears(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		_, alice, target, route := followFixture(t, e)
		target.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
		mark := len(e.cl["Alice"].events())
		alice.revalidateTargets()
		if alice.followed != nil {
			t.Fatal("the followed creature should be cleared when it disappears")
		}
		if !alice.cancelNextWalk {
			t.Error("onFollowCreature(NULL) should set cancelNextWalk")
		}
		if !alice.hasFollowPath || len(alice.walkDirs) != len(route) || alice.eventWalk == 0 {
			t.Errorf("the route and step event stay until the next event: route=%v steps=%d (expected %d) event=%d", alice.hasFollowPath, len(alice.walkDirs), len(route), alice.eventWalk)
		}
		e.vs.advance(10000)
		if alice.Position() != route[0] || len(alice.walkDirs) != 0 || alice.eventWalk != 0 || alice.cancelNextWalk {
			t.Errorf("the player takes one step and stops: at %v with %d pending steps, event %d and cancellation %v; expected %v, 0, 0 and false",
				alice.Position(), len(alice.walkDirs), alice.eventWalk, alice.cancelNextWalk, route[0])
		}
		if !e.cl["Alice"].has("cancelwalk") {
			t.Errorf("onWalkAborted sends 0xB5: %v", since(e.cl["Alice"], mark))
		}
	})
}

func TestPlayerDroppingNoFollowStillArmsCancel(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		alice := e.s.pl("Alice")
		alice.cancelNextWalk = false
		alice.setFollowCreature(nil)
		if !alice.cancelNextWalk {
			t.Error("setFollowCreature(NULL) should set cancelNextWalk even without a followed creature")
		}
	})
}

func TestPlayerNewFollowTargetReplacesRoute(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, _, _ := followFixture(t, e)
		other := monsterOf(t, g, pos(110, 109, 7))
		g.PlayerFollow(alice.id, other.id)
		e.vs.drain()
		if alice.followed != other || len(alice.walkDirs) != 3 || alice.walkDirs[0] != position.SOUTH {
			t.Errorf("the new route should replace the old one: followed creature=%v steps=%v", alice.followed == other, alice.walkDirs)
		}
	})
}

func TestPlayerChaseModeBuildsRouteSynchronously(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(116, 108, 7))
		alice.chase = CHASEMODE_STANDSTILL
		g.PlayerSetAttackedCreature(alice.id, target.id)
		if alice.attacked != target || alice.followed != nil || len(alice.walkDirs) != 0 {
			t.Fatal("fixture: attacking in standstill mode without a followed creature or route")
		}
		g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		if alice.followed != target {
			t.Fatal("pursuing Catches the Attack")
		}
		if len(alice.walkDirs) < 4 || !alice.hasFollowPath || alice.forceFollowUpdate {
			t.Errorf("the route is already mounted right after the switch: steps=%d hasFollowPath=%v forceFollowUpdate=%v",
				len(alice.walkDirs), alice.hasFollowPath, alice.forceFollowUpdate)
		}
	})
}

func TestPlayerChaseModeFirstStepIsImmediate(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(110, 107, 7))
		if target.Position() != pos(110, 107, 7) {
			t.Fatalf("fixture: monster in %v", target.Position())
		}
		alice.chase = CHASEMODE_STANDSTILL
		g.PlayerSetAttackedCreature(alice.id, target.id)
		g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		if alice.followed != target || !alice.hasFollowPath || distanceXY(alice.Position(), target.Position()) != 1 {
			t.Errorf("switching to chase mode should take the single step: followed creature=%v hasFollowPath=%v distance=%d",
				alice.followed == target, alice.hasFollowPath, distanceXY(alice.Position(), target.Position()))
		}
	})
}

func TestTargetDisappearance(t *testing.T) {
	for _, tc := range []struct {
		name           string
		attack, follow bool
	}{
		{name: "attack", attack: true},
		{name: "follow", follow: true},
		{name: "attack and follow", attack: true, follow: true},
		{name: "no target or follow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g, player := s.g, s.pl("Alice")
				target := placeWalkCacheRat(t, g, pos(111, 105, 7))
				if tc.attack && !player.setAttackedTarget(target) {
					t.Fatal("attack selection")
				}
				if tc.follow && !player.setFollowCreature(target) {
					t.Fatal("follow-up selection")
				}
				client := clients["Alice"]
				mark := len(client.events())
				if !g.RemoveCreature(target) {
					t.Fatal("removal of target")
				}
				want := []string{"remove:Rat@111,105,7#1"}
				if tc.attack || tc.follow {
					want = append([]string{"canceltarget"}, want...)
					if !player.cancelNextWalk {
						t.Error("target removal did not cancelNextWalk")
					}
				}
				wantEvents(t, "cancellation before removal", only(since(client, mark), "canceltarget", "remove:", "text:"), want)
				if player.attacked != nil || player.followed != nil {
					t.Error("observer withheld the removed target")
				}
			})
		})
	}
}

func TestFollowRemovalDuringHook(t *testing.T) {
	for _, tc := range []struct {
		name           string
		removeFollower bool
	}{
		{name: "target"},
		{name: "follower", removeFollower: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, player := e.s.g, e.s.pl("Alice")
				target := monsterOf(t, g, pos(115, 105, 7))
				g.Scripts = removeDuringFollow{e.h, func(actor, target *Creature) {
					if tc.removeFollower {
						target = actor
					}
					if !g.RemoveCreature(target) {
						t.Fatal("fixture could not remove creature during OnFollow")
					}
				}}
				g.PlayerFollow(player.id, target.id)
				if player.followed != nil || player.updatingFollowPath || len(player.walkDirs) != 0 {
					t.Error("OnFollow removal left a follow target or route")
				}
				e.vs.drain()
				if !tc.removeFollower {
					player.thinkFollowPath(2000)
					if player.followed != nil || player.followTicks != 0 || len(player.walkDirs) != 0 {
						t.Error("follow refresh used the removed target")
					}
				}
			})
		})
	}
}

func TestPlayerFollowCancellation(t *testing.T) {
	for _, tc := range []struct {
		name             string
		allowed, invalid bool
		missingID        uint32
		missing          bool
		want             []string
	}{
		{name: "veto", want: []string{"canceltarget"}},
		{name: "veto before visibility check", invalid: true, want: []string{"canceltarget"}},
		{name: "different floor", allowed: true, invalid: true, want: []string{"cancel:There is no way.", "canceltarget"}},
		{name: "id zero", missing: true},
		{name: "unknown ID", missing: true, missingID: 0xFFFFFFFF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, p, old, route := followFixture(t, e)
				p.assignAttacked(old)
				scripts := &gateFollowScripts{recScripts: e.s.scripts, allowed: tc.allowed}
				g.Scripts = scripts
				var target *Creature
				id := tc.missingID
				if !tc.missing {
					target = old
					if tc.invalid {
						target = monsterOf(t, g, pos(110, 105, 6))
					}
					id = target.id
				}
				calls := 0
				p.setNextWalkActionTask(&walkTask{delay: time.Millisecond, fn: func() { calls++ }})
				cl := e.cl["Alice"]
				start := mark(cl)
				g.PlayerFollow(p.id, id)
				wantCalls := 0
				if target != nil {
					wantCalls = 1
					if scripts.actor != &p.Creature || scripts.target != target {
						t.Error("onFollow received different actor or target")
					}
				}
				if scripts.calls != wantCalls || p.followed != nil || p.attacked != nil || !p.cancelNextWalk {
					t.Errorf("calls=%d, follow=%t, attack=%t, cancellation=%t", scripts.calls, p.followed != nil, p.attacked != nil, p.cancelNextWalk)
				}
				if got := only(since(cl, start), "cancel:", "canceltarget", "cancelwalk"); !slices.Equal(got, tc.want) {
					t.Errorf("cancellation: %v; expected %v", got, tc.want)
				}
				if len(p.walkDirs) != len(route) || p.eventWalk == 0 {
					t.Error("the route must wait for the next step")
				}
				e.vs.advance(10000)
				if p.Position() != route[0] || len(p.walkDirs) != 0 || p.walkTask != nil || calls != 0 ||
					countEvents(since(cl, start), "cancelwalk") != 1 {
					t.Error("the next step should close the route and manual action with a 0xB5")
				}
			})
		})
	}
}

func TestFollowRevalidatesVisibility(t *testing.T) {
	t.Run("followed creature became invisible without moving", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := monsterOf(t, g, pos(113, 105, 7))
			g.PlayerFollow(alice.id, target.id)
			e.vs.drain()
			g.creatureThink(&alice.Creature, 500)
			if alice.followed != target {
				t.Fatal("control: visible, think keeps the follow")
			}
			target.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
			mark := len(e.cl["Alice"].events())
			g.creatureThink(&alice.Creature, 500)
			if alice.followed != nil {
				t.Error("the think cycle should stop following the invisible creature")
			}
			wantEvents(t, "messages", only(since(e.cl["Alice"], mark), "cancel", "text:"), []string{"canceltarget", "text:0x1a:Target lost."})
		})
	})
	t.Run("attack target became invisible without moving", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := monsterOf(t, g, pos(113, 105, 7))
			alice.attacked = target
			target.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
			g.creatureThink(&alice.Creature, 500)
			if alice.attacked != nil {
				t.Error("the attacked became invisible: think should release the target")
			}
		})
	})
	t.Run("follower changes floors", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := monsterOf(t, g, pos(113, 105, 7))
			g.PlayerFollow(alice.id, target.id)
			e.vs.drain()
			mark := len(e.cl["Alice"].events())
			if rv := g.internalTeleport(&alice.Creature, nil, pos(110, 105, 6), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
				t.Fatalf("up floor: %d", rv)
			}
			e.vs.drain()
			if alice.followed != nil {
				t.Error("following should stop when the follower changes floors")
			}
			wantEvents(t, "messages", only(since(e.cl["Alice"], mark), "cancel", "text:"), []string{"canceltarget", "text:0x1a:Target lost."})
		})
	})
}

// Chase computes its route during the mode change unless a walk action is pending.
func TestChaseModeStartsRouteInSameTask(t *testing.T) {
	for _, pending := range []bool{false, true} {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := farTarget(t, g)
			alice.chase = CHASEMODE_STANDSTILL
			g.PlayerSetAttackedCreature(alice.id, target.id)
			if pending {
				alice.setNextWalkActionTask(&walkTask{delay: 400 * time.Millisecond, fn: func() {}})
			}
			g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
			if alice.followed != target {
				t.Fatalf("pending=%v: chase mode should follow the attack target", pending)
			}
			if got := len(alice.walkDirs); pending && got != 0 || !pending && got < 4 {
				t.Errorf("walkTask pending=%v:%d directions soon after swap (without walkTask: the route already mounted; with walkTask: none)", pending, got)
			}
		})
	}
}

func TestChaseRetriesOnNextThink(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		adjacent := monsterOf(t, g, pos(110, 106, 7))
		alice.chase = CHASEMODE_FOLLOW
		g.PlayerSetAttackedCreature(alice.id, adjacent.id)
		e.vs.drain()
		if alice.followed != adjacent || !alice.hasFollowPath || len(alice.walkDirs) != 0 {
			t.Fatalf("fixture: following the adjacent creature with a valid path and no steps: followed creature=%v hasFollowPath=%v steps=%d", alice.followed == adjacent, alice.hasFollowPath, len(alice.walkDirs))
		}
		g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_STANDSTILL, SECUREMODE_OFF)
		far := farTarget(t, g)
		g.PlayerSetAttackedCreature(alice.id, far.id)
		e.vs.drain()
		e.vs.advance(100)
		alice.setNextWalkActionTask(&walkTask{delay: 400 * time.Millisecond, fn: func() {}})
		g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		if alice.followed != far || len(alice.walkDirs) != 0 {
			t.Fatalf("fixture: the walk task prevented synchronous pathfinding: followed creature=%v, %d directions", alice.followed == far, len(alice.walkDirs))
		}
		alice.setNextWalkActionTask(nil)
		e.vs.advance(500)
		g.creatureThink(&alice.Creature, 500)
		if len(alice.walkDirs) < 4 {
			t.Errorf("the 500 ms think remakes the attempt by the recalculation mark, without waiting for the 2000 ms: %d directions", len(alice.walkDirs))
		}
	})
}

// A one-step route starts before the queued cancel runs.
func TestCancelAlreadyInDispatcher(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  func(g *Game, alice *Player, target *Creature)
	}{
		{"follow", func(g *Game, a *Player, c *Creature) { g.PlayerFollow(a.id, c.id) }},
		{"attack and chase", func(g *Game, a *Player, c *Creature) {
			a.chase = CHASEMODE_FOLLOW
			g.PlayerSetAttackedCreature(a.id, c.id)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				target := monsterOf(t, g, pos(110, 107, 7))
				if target.Position() != pos(110, 107, 7) {
					t.Fatalf("fixture: target in %v", target.Position())
				}
				g.postTask(func() { tc.cmd(g, alice, target) })
				g.postTask(func() { g.PlayerCancelAttackAndFollow(alice.id) })
				e.vs.drain()
				if alice.Position() != pos(110, 106, 7) {
					t.Errorf("the first command has already taken the step before cancellation: Alice in %v, expected (110,106,7)", alice.Position())
				}
				if alice.followed != nil || alice.attacked != nil {
					t.Errorf("cancelling should clear both targets: followed creature=%v attack target=%v", alice.followed != nil, alice.attacked != nil)
				}
			})
		})
	}
}

func TestPlayerFollowInvalidTargetCancelsEverything(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   position.Position
	}{{"out of sight range", pos(140, 130, 7)}, {"different floor", pos(110, 105, 6)}} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				attacked := monsterOf(t, g, pos(111, 105, 7))
				g.PlayerSetAttackedCreature(alice.id, attacked.id)
				alice.cancelNextWalk = false
				invalid := monsterOf(t, g, tc.at)
				mark := len(e.cl["Alice"].events())
				g.PlayerFollow(alice.id, invalid.id)
				ev := since(e.cl["Alice"], mark)
				if alice.followed != nil || alice.attacked != nil || !alice.cancelNextWalk {
					t.Errorf("cancelling should clear both targets and set cancelNextWalk: followed creature=%v attack target=%v cancelNextWalk=%v", alice.followed != nil, alice.attacked != nil, alice.cancelNextWalk)
				}
				if !slices.Contains(ev, "cancel:There is no way.") || !slices.Contains(ev, "canceltarget") {
					t.Errorf("'There is no way.' e o 0xA3: %v", ev)
				}
			})
		})
	}
}

// The direct follow setter must also clear the attack target.
func TestPlayerSetFollowCreatureInvalidDropsAttackedToo(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		attacked := monsterOf(t, g, pos(111, 105, 7))
		g.PlayerSetAttackedCreature(alice.id, attacked.id)
		if alice.attacked != attacked {
			t.Fatal("fixture: attacking")
		}
		mark := len(e.cl["Alice"].events())
		if alice.setFollowCreature(monsterOf(t, g, pos(140, 130, 7))) {
			t.Error("target outside canSee returns false")
		}
		ev := since(e.cl["Alice"], mark)
		if alice.attacked != nil || alice.followed != nil || !alice.cancelNextWalk || !slices.Contains(ev, "cancel:There is no way.") || !slices.Contains(ev, "canceltarget") {
			t.Errorf("a failed chase should clear both targets, send the message and 0xA3, and set cancelNextWalk: attack target=%v followed creature=%v cancelNextWalk=%v %v",
				alice.attacked != nil, alice.followed != nil, alice.cancelNextWalk, ev)
		}
	})
}

// Follow ticks accumulate in milliseconds and reset after the 2000 ms refresh.
func TestPlayerFollowTicksRecalculateEvery2000ms(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := farTarget(t, g)
		g.PlayerFollow(alice.id, target.id)
		e.vs.drain()
		alice.updatingFollowPath, alice.forceFollowUpdate, alice.followTicks = false, false, 0
		clear := func() { alice.walkDirs = nil }
		for i := 1; i <= 3; i++ {
			clear()
			g.creatureThink(&alice.Creature, 500)
			if len(alice.walkDirs) != 0 {
				t.Fatalf("think %d (%d ms): the route is only redone at 2000 ms", i, 500*i)
			}
		}
		clear()
		g.creatureThink(&alice.Creature, 500)
		if len(alice.walkDirs) < 4 || alice.followTicks != 0 {
			t.Fatalf("at 2000 ms the route is redone and the accumulator zeroes: steps=%d ticks=%d", len(alice.walkDirs), alice.followTicks)
		}
		clear()
		g.creatureThink(&alice.Creature, 500)
		if len(alice.walkDirs) != 0 || alice.followTicks != 500 {
			t.Errorf("the accumulator starts again in 500 steps=%d ticks=%d", len(alice.walkDirs), alice.followTicks)
		}
		g.PlayerFollow(alice.id, 0)
		for i := 0; i < 2; i++ {
			g.creatureThink(&alice.Creature, 500)
		}
		if alice.followTicks != 500 {
			t.Errorf("walkUpdateTicks should stay unchanged without a followed creature: %d", alice.followTicks)
		}
	})
}

// Following ID zero arms a cancel even if the target is already nil.
func TestPlayerFollowNullOverNullArmsCancel(t *testing.T) {
	for _, id := range []uint32{0, 0x7FFFFFF0} {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			alice.cancelNextWalk = false
			mark := len(e.cl["Alice"].events())
			g.PlayerFollow(alice.id, id)
			if alice.followed != nil || !alice.cancelNextWalk {
				t.Errorf("id %#x: followed creature=%v cancelNextWalk=%v, expected no target and cancellation set", id, alice.followed != nil, alice.cancelNextWalk)
			}
			if got := only(since(e.cl["Alice"], mark), "cancel:", "canceltarget"); len(got) != 0 {
				t.Errorf("id %#x: no message: %v", id, got)
			}
		})
	}
}

// Switching targets cancels the old route with one 0xB5 and reuses the walk event.
func TestPlayerFollowSwitchWithRouteSendsOneB5(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		first := farTarget(t, g)
		g.PlayerFollow(alice.id, first.id)
		e.vs.drain()
		if len(alice.walkDirs) < 4 || alice.eventWalk == 0 {
			t.Fatalf("fixture: route and step event: %d steps, %d event", len(alice.walkDirs), alice.eventWalk)
		}
		event := alice.eventWalk
		second := monsterOf(t, g, pos(110, 112, 7))
		mark := len(e.cl["Alice"].events())
		g.PlayerFollow(alice.id, second.id)
		e.vs.drain()
		if alice.followed != second {
			t.Fatal("follows the new target")
		}
		if n := countEvents(since(e.cl["Alice"], mark), "cancelwalk"); n != 1 {
			t.Errorf("switching the followed creature while walking should send 0xB5: %d", n)
		}
		if alice.eventWalk != event || len(alice.walkDirs) < 4 {
			t.Errorf("the step event is maintained and the new route exists: event %d→%d, steps=%d", event, alice.eventWalk, len(alice.walkDirs))
		}
	})
}

func TestPlayerFollowAgainRestartsAttackAgainKeepsRoute(t *testing.T) {
	t.Run("following again restarts the route", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := farTarget(t, g)
			g.PlayerFollow(alice.id, target.id)
			e.vs.drain()
			mark := len(e.cl["Alice"].events())
			g.PlayerFollow(alice.id, target.id)
			e.vs.drain()
			if n := countEvents(since(e.cl["Alice"], mark), "cancelwalk"); n != 1 || alice.followed != target || len(alice.walkDirs) < 4 {
				t.Errorf("following again should rebuild the route and send 0xB5: cancelwalk=%d followed creature=%v steps=%d", n, alice.followed == target, len(alice.walkDirs))
			}
		})
	})
	t.Run("attacking again keeps the route and queues the attack", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := farTarget(t, g)
			alice.chase = CHASEMODE_FOLLOW
			g.PlayerSetAttackedCreature(alice.id, target.id)
			e.vs.drain()
			route := slices.Clone(alice.walkDirs)
			if len(route) < 4 || alice.followed != target {
				t.Fatalf("fixture: chasing with route: %d steps", len(route))
			}
			alice.addCondition(ConditionSpec{Type: conditionPacified, Ticks: 100000})
			alice.lastAttack = 0
			mark := len(e.cl["Alice"].events())
			g.PlayerSetAttackedCreature(alice.id, target.id)
			e.vs.drain()
			if n := countEvents(since(e.cl["Alice"], mark), "cancelwalk"); n != 0 || !slices.Equal(alice.walkDirs, route) {
				t.Errorf("attacking the followed creature again should preserve the route: cancelwalk=%d steps %d→%d", n, len(route), len(alice.walkDirs))
			}
			if alice.lastAttack == 0 {
				t.Error("the coup is posted again (checkCreatureAttack)")
			}
		})
	})
}

// A successful path search stores the route even when noMove prevents walking.
func TestPlayerNoMoveKeepsNewRouteAndSendsB5(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		alice.cannotMove = true
		target := farTarget(t, g)
		mark := len(e.cl["Alice"].events())
		g.PlayerFollow(alice.id, target.id)
		if len(alice.walkDirs) < 4 || !alice.hasFollowPath {
			t.Errorf("noMove should preserve the new route: steps=%d hasFollowPath=%v", len(alice.walkDirs), alice.hasFollowPath)
		}
		if countEvents(since(e.cl["Alice"], mark), "cancelwalk") < 1 {
			t.Errorf("noMove sends 0xB5: %v", since(e.cl["Alice"], mark))
		}
	})
}

func TestPlayerEmptyPathFoundDisarmsCancel(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(110, 106, 7))
		alice.cancelNextWalk = true
		g.PlayerFollow(alice.id, target.id)
		if alice.followed != target || !alice.hasFollowPath || len(alice.walkDirs) != 0 || alice.cancelNextWalk {
			t.Errorf("finding a path with no steps should clear cancelNextWalk: followed creature=%v hasFollowPath=%v steps=%d cancelNextWalk=%v",
				alice.followed == target, alice.hasFollowPath, len(alice.walkDirs), alice.cancelNextWalk)
		}
	})
}

func TestChasePreservesExistingFollow(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		followed := monsterOf(t, g, pos(112, 105, 7))
		attacked := monsterOf(t, g, pos(111, 106, 7))
		alice.chase = CHASEMODE_STANDSTILL
		g.PlayerSetAttackedCreature(alice.id, attacked.id)
		alice.setFollowCreature(followed)
		if alice.followed != followed || alice.attacked != attacked {
			t.Fatal("the probe requires distinct targets of attack and tracking")
		}
		alice.cancelNextWalk = false
		g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		if alice.chase != CHASEMODE_FOLLOW || alice.followed != followed ||
			alice.attacked != attacked || alice.cancelNextWalk {
			t.Fatal("switching to FOLLOW should preserve the followed creature and the attack target")
		}
	})
}

func TestFollowDiscardsPendingUseAction(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(114, 105, 7), 4})
	s.do(func() {
		alice, bob := s.pl("Alice"), s.pl("Bob")
		ran := false
		alice.setNextWalkActionTask(&walkTask{delay: 400 * time.Millisecond, fn: func() { ran = true }})
		alice.walkDirs = []position.Direction{position.EAST, position.EAST}
		mark := len(cl["Alice"].events())
		alice.setFollowCreature(&bob.Creature)
		if alice.walkTask != nil || ran || len(alice.walkDirs) != 3 {
			t.Errorf("following should discard the pending action and build the new route: %v %v", alice.walkTask, alice.walkDirs)
		}
		if got := only(since(cl["Alice"], mark), "cancelwalk"); len(got) != 1 {
			t.Errorf("0xB5: %v", since(cl["Alice"], mark))
		}
	})
}
