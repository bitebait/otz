// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestNPCFollowClearedBeforeDisappearScript(t *testing.T) {
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		var followers []*NPC
		for _, at := range []position.Position{pos(111, 105, 7), pos(111, 106, 7)} {
			id, ok := g.CreateNPC(def.Key(), at)
			if !ok {
				t.Error("NPC not placed")
				return
			}
			n := g.CreatureByID(id).npc
			if !g.NPCFollow(n, alice.id) {
				t.Error("selfFollow didn't follow Alice")
				return
			}
			followers = append(followers, n)
		}
		cityguardTarget := alice.id
		calls := make(map[*NPC][]uint32)
		g.Scripts = npcDisappearHooks{recScripts: s.scripts, disappear: func(n *NPC, c *Creature) {
			calls[n] = append(calls[n], c.id)
			if c.id == alice.id && n.followed != nil {
				t.Error("Lua received the followed creature still set when the target disappears")
			}
			if n == followers[1] && c.id == cityguardTarget {
				cityguardTarget = 0
				g.NPCFollow(n, 0)
			}
		}}
		g.PlayerLogout(bob.id)
		for _, n := range followers {
			if n.followed != &alice.Creature {
				t.Error("Another player logout cleaned the follow")
			}
		}
		g.PlayerLogout(alice.id)
		for _, n := range followers {
			if !slices.Equal(calls[n], []uint32{bob.id, alice.id}) || n.followed != nil || cityguardTarget != 0 {
				t.Errorf("Callbacks=%v, followed=%v, target Lua=%d", calls[n], n.followed != nil, cityguardTarget)
			}
		}
	})
}

// Following the same target preserves a partially consumed route.
func TestNPCSelfFollowSameTargetKeepsRoute(t *testing.T) {
	s, _ := moveScenario(t)
	def := loadCommerceNPC(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		n := npcAt(t, g, def, pos(104, 105, 7))
		if !g.NPCFollow(n, alice.id) || len(n.walkDirs) < 4 {
			t.Fatalf("follow mounts the route on time: steps=%d", len(n.walkDirs))
		}
		n.walkDirs = n.walkDirs[:2]
		route, event := slices.Clone(n.walkDirs), n.eventWalk
		if event == 0 {
			t.Fatal("startAutoWalk schedules the step event")
		}
		if !g.NPCFollow(n, alice.id) || !slices.Equal(n.walkDirs, route) || n.eventWalk != event {
			t.Errorf("the same target returns on time and preserves the route: %d steps → %d, %d event → %d", len(route), len(n.walkDirs), event, n.eventWalk)
		}
	})
}

// An invalid or cleared target leaves the current route in place.
func TestNPCSelfFollowTargetRules(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, n, alice := npcFollowFixture(t, e)
		route := slices.Clone(n.walkDirs)
		far := monsterOf(t, g, pos(140, 130, 7))
		if g.NPCFollow(n, far.id) || n.followed != nil || !slices.Equal(n.walkDirs, route) {
			t.Errorf("target refused: followed=%v, equal route=%v (null expected and equal route)", n.followed != nil, slices.Equal(n.walkDirs, route))
		}
		if !g.NPCFollow(n, alice.id) {
			t.Fatal("resume following Alice")
		}
		bob := e.s.pl("Bob")
		n.forceFollowUpdate = true
		if !g.NPCFollow(n, bob.id) || n.followed != &bob.Creature || n.forceFollowUpdate || !n.updatingFollowPath {
			t.Errorf("Switch target: followed=%v force=%v mark=%v", n.followed == &bob.Creature, n.forceFollowUpdate, n.updatingFollowPath)
		}
		end := walk(n.Position(), n.walkDirs)
		if len(end) == 0 || distanceXY(end[len(end)-1], bob.Position()) != 1 {
			t.Errorf("the new route ends next to Bob: %v", end)
		}
		hadRoute := slices.Clone(n.walkDirs)
		if !g.NPCFollow(n, 0) || n.followed != nil || n.updatingFollowPath || !n.hasFollowPath || !slices.Equal(n.walkDirs, hadRoute) {
			t.Errorf("followed null: followed=%v mark=%v hasFollowPath=%v, equal route=%v (expected null, false, true and equal route)", n.followed != nil,
				n.updatingFollowPath, n.hasFollowPath, slices.Equal(n.walkDirs, hadRoute))
		}
	})
}

func TestNPCSelfFollowWalksTheRoute(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		_, n, alice := npcFollowFixture(t, e)
		e.vs.advance(15000)
		if distanceXY(n.Position(), alice.Position()) != 1 || len(n.walkDirs) != 0 {
			t.Errorf("The NPC finishes the route next to Alice: in %v with %d steps", n.Position(), len(n.walkDirs))
		}
	})
}

// With no update pending, the route refreshes on the 2000 ms think interval.
func TestNPCSelfFollowThinkMarks(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		_, n, _ := npcFollowFixture(t, e)
		n.walkDirs = nil
		n.thinkFollowPath(500)
		if len(n.walkDirs) < 4 || n.updatingFollowPath {
			t.Fatalf("think consumes the brand and remakes the route: steps=%d brand=%v", len(n.walkDirs), n.updatingFollowPath)
		}
		for i := 1; i <= 2; i++ {
			n.walkDirs = nil
			n.thinkFollowPath(500)
			if len(n.walkDirs) != 0 {
				t.Fatalf("think %d (%d ms): only to 2000 ms", i, 500*i+500)
			}
		}
		n.walkDirs = nil
		n.thinkFollowPath(500)
		if len(n.walkDirs) < 4 || n.followTicks != 0 {
			t.Fatalf("at 2000 ms, the route should refresh and the tick counter should reset: steps=%d ticks=%d", len(n.walkDirs), n.followTicks)
		}
		n.setFollowCreature(nil)
		before := n.followTicks
		n.thinkFollowPath(500)
		n.thinkFollowPath(500)
		if n.followTicks != before {
			t.Errorf("without a followed creature, walkUpdateTicks stays put: %d→%d", before, n.followTicks)
		}
	})
}

func TestNPCSelfFollowMovementBlocks(t *testing.T) {
	t.Run("the follow target walks: posted recalculation", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, n, alice := npcFollowFixture(t, e)
			n.updatingFollowPath, n.walkDirs = false, nil
			if rv := g.MoveCreature(&alice.Creature, position.NORTH, 0); rv != enums.RET_NOERROR {
				t.Fatalf("Alice step: %d", rv)
			}
			if !n.updatingFollowPath || len(e.vs.tasks) == 0 {
				t.Errorf("the step connects the mark and posts the recalculation: mark=%v tasks=%d", n.updatingFollowPath, len(e.vs.tasks))
			}
			e.vs.drain()
			if end := walk(n.Position(), n.walkDirs); len(end) == 0 || distanceXY(end[len(end)-1], alice.Position()) != 1 {
				t.Errorf("the task redoes the route to the new position of Alice: %v", end)
			}
		})
	})
	for _, tc := range []struct {
		name string
		dest position.Position
	}{
		{"follow target moves out of sight", pos(140, 130, 7)},
		{"followed target changes floors", pos(110, 105, 6)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, n, alice := npcFollowFixture(t, e)
				if rv := g.internalTeleport(&alice.Creature, nil, tc.dest, true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR || alice.Position() != tc.dest {
					t.Fatalf("Teleport to %v: Return=%d, Position=%v", tc.dest, rv, alice.Position())
				}
				if n.followed != nil || n.updatingFollowPath {
					t.Errorf("movement drops the followed creature immediately: followed=%v mark=%v", n.followed != nil, n.updatingFollowPath)
				}
			})
		})
	}
	t.Run("step rejected", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		wall := find(t, e.s.g, "wall", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid && !it.Moveable })
		e.s.must(func() {
			g, n, _ := npcFollowFixture(t, e)
			route := walk(n.Position(), n.walkDirs)
			g.Map.TileAt(route[0]).InternalAddItem(mustItem(t, g, wall, 1))
			start := n.Position()
			e.vs.advance(int64(n.stepDuration()))
			if n.Position() != start || !n.forceFollowUpdate {
				t.Errorf("The step denied weapon forceUpdateFollowPath: in %v (%v start), strength=%v", n.Position(), start, n.forceFollowUpdate)
			}
		})
	})
}

// Normal invisibility is visible to NPCs. Ghost mode cancels follow unless the target is the master.
func TestNPCFollowVisibilityAtThink(t *testing.T) {
	for _, tc := range []struct {
		name        string
		invisible   bool
		ghost       bool
		master      bool
		keepsFollow bool
	}{
		{name: "visible", keepsFollow: true},
		{name: "invisible", invisible: true, keepsFollow: true},
		{name: "ghost", ghost: true},
		{name: "invisible ghost", invisible: true, ghost: true},
		{name: "ghost master", ghost: true, master: true, keepsFollow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, movement := range []struct {
				name string
				step bool
			}{{"stationary", false}, {"takes a step", true}} {
				t.Run(movement.name, func(t *testing.T) {
					e := stateScenario(t, "", time.Unix(10, 0))
					e.s.must(func() {
						g, n, alice := npcFollowFixture(t, e)
						target := &alice.Creature
						if tc.master {
							n.setMaster(target)
						}
						if tc.invisible {
							alice.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
						}
						if tc.ghost {
							grp := *alice.group
							grp.GhostAccess = 5
							alice.group = &grp
							g.TalkFunction("ghost", target, "/ghost", "")
						}
						if alice.IsInvisible() != tc.invisible || alice.IsGhost() != tc.ghost {
							t.Fatalf("followed creature state: invisible=%v ghost=%v", alice.IsInvisible(), alice.IsGhost())
						}
						if movement.step {
							want := pos(110, 104, 7)
							if rv := g.MoveCreature(target, position.NORTH, 0); rv != enums.RET_NOERROR || alice.Position() != want {
								t.Fatalf("Alice step to %v: return=%d, position=%v", want, rv, alice.Position())
							}
						}
						if n.followed != target {
							t.Fatal("the NPC lost the followed creature before think")
						}

						g.creatureThink(&n.Creature, 500)
						if tc.keepsFollow {
							if n.followed != target {
								t.Error("think should keep the same followed creature")
							}
						} else if n.followed != nil || n.updatingFollowPath {
							t.Errorf("think should drop the followed creature and clear the mark: followed=%v mark=%v", n.followed != nil, n.updatingFollowPath)
						}
					})
				})
			}
		})
	}
}

func TestNPCFollowPathParams(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		_, n, _ := npcFollowFixture(t, e)
		for _, hasPath := range []bool{false, true} {
			n.hasFollowPath = hasPath
			p := n.followPathParams()
			if p.fullPathSearch == hasPath || !p.clearSight || p.maxSearchDist != 12 || p.minTargetDist != 1 || p.maxTargetDist != 1 {
				t.Errorf("hasFollowPath=%v: %+v parameters", hasPath, p)
			}
		}
	})
}
