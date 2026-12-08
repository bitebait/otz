// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func InstallWorldLightTestClock(g *Game) func(time.Duration) {
	clock := &vsched{now: time.Unix(1_700_000_000, 0).UnixMilli()}
	g.sched, g.Now = clock, func() int64 { return clock.now }
	g.lightHour = 1293 // Game minutes, three increments before sunset.
	return func(elapsed time.Duration) {
		clock.advance(elapsed.Milliseconds()) // The virtual scheduler and OTSYS_TIME use milliseconds.
	}
}

func TestMonsterPushableIgnoresWalkDelay(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g := e.s.g
		for _, tc := range []struct {
			name      string
			pushable  bool
			baseSpeed int32
			want      bool
		}{{"pushable with movement speed", true, 200, true}, {"zero movement speed", true, 0, false}, {"not pushable", false, 200, false}} {
			m := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20, BaseSpeed: tc.baseSpeed, Pushable: tc.pushable, IsAttackable: true})
			if !g.placeNewMonster(m, pos(120, 115, 7), false, false, false) {
				t.Fatal("monster placement")
			}
			m.lastStep = g.now() // The monster has just moved, so its walking delay is positive.
			if tc.baseSpeed > 0 && m.walkDelay() <= 0 {
				t.Fatalf("%s: fixture without walkDelay", tc.name)
			}
			if got := m.IsPushable(); got != tc.want {
				t.Errorf("%s: IsPushable=%v, expected %v", tc.name, got, tc.want)
			}
			g.removeCreature(m, false)
		}
	})
}

func TestWalkUsesStepSpeed(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		alice.varSpeed = -int32(alice.baseSpeed)
		if alice.Speed() != 0 || alice.StepSpeed() != SPEED_MIN {
			t.Error("the probe requires zero gross speed and minimum step speed")
			return
		}
		g.PlayerAutoWalk(alice.id, []position.Direction{position.NORTH, position.NORTH})
		if alice.eventWalk == 0 {
			t.Error("player route with zero gross speed was not scheduled")
		} else {
			e.vs.advance(int64(alice.stepDuration()))
			if got := alice.Position(); got != pos(110, 104, 7) {
				t.Errorf("position after first step: %v", got)
			}
		}

		rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20})
		if !g.placeNewMonster(rat, pos(108, 105, 7), false, false, false) {
			t.Error("placement of the control monster refused")
			return
		}
		if !rat.startAutoWalk([]position.Direction{position.NORTH}) || rat.eventWalk != 0 || rat.Position() != pos(108, 105, 7) {
			t.Error("zero speed monster must remain timeless and passless")
		}
	})
}

func TestCheckCreatureWalkCleansUp(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		g.queue = nil // Disable scheduling so the test invokes the walk step directly.
		defer func() { g.queue = s.q }()
		decays := find(t, g, "item that decays", func(it *items.ItemType) bool {
			return it.DecayTime > 0 && it.DecayTo >= 0 && it.Group == items.GroupNone
		})
		it := mustItem(t, g, decays, 0)
		g.Map.TileAt(pos(111, 105, 7)).InternalAddItem(it)
		it.SetDuration(500)
		g.StartDecay(it)
		if len(g.toDecayItems) != 1 {
			t.Fatalf("toDecayItems %d", len(g.toDecayItems))
		}
		g.checkCreatureWalk(alice.id)
		if len(g.toDecayItems) != 0 {
			t.Error("checkCreatureWalk should run cleanup (game.cpp:4195)")
		}
	})
}

type worldLightCaptureClient struct {
	GameClient
	lights []enums.LightInfo
}

func (c *worldLightCaptureClient) SendWorldLight(light enums.LightInfo) {
	c.lights = append(c.lights, light)
}

func TestLightFollowsClock(t *testing.T) {
	e := stateScenario(t, "", time.Unix(1, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		owner := &worldLightCaptureClient{GameClient: alice.client}
		viewer := &worldLightCaptureClient{GameClient: &recClient{name: "viewer"}}
		alice.client = owner
		alice.cast.viewers = []*castViewer{{client: viewer, owner: alice}}
		defer func() {
			alice.client = owner.GameClient
			alice.cast.viewers = nil
		}()
		bob.lastPong, alice.lastPong = g.now(), g.now()
		if g.lightHour != 867 || g.WorldLight().Level != 250 {
			t.Error("the world must begin in the middle of the day")
			return
		}
		g.lightHour = 1293
		g.Start()
		e.vs.advance(10000)
		if g.lightHour != 1297 || len(owner.lights) != 0 || len(viewer.lights) != 0 {
			t.Error("eight-minute distance from sunset still doesn't change the light")
			return
		}
		e.vs.advance(10000)
		want := []enums.LightInfo{{Level: 243, Color: 0xD7}}
		mustEq(t, "send to owner", owner.lights, want)
		mustEq(t, "send to viewer", viewer.lights, want)
		g.lightLevel, g.lightHour = 42, 1410
		e.vs.advance(10000)
		want = append(want, enums.LightInfo{Level: 40, Color: 0xD7})
		mustEq(t, "last tic of sunset", owner.lights, want)
		g.lightHour = 425
		e.vs.advance(10000)
		want = append(want, enums.LightInfo{Level: 47, Color: 0xD7})
		mustEq(t, "dawn", owner.lights, want)
		mustEq(t, "hour and final light", g.WorldLight(), want[len(want)-1])
	})
}

type creatureThinkProbe struct {
	GameScripts
	think func(*Creature)
}

func (h creatureThinkProbe) OnThink(c *Creature, _ uint32) { h.think(c) }

func TestStepCancelsActionAndSkillWraps(t *testing.T) {
	s, _ := combatScenario(t, "rateSkill = 1\n", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.setActionTask(time.Hour, func() {})
		p.walkDirs = []position.Direction{position.EAST}
		if _, ok := p.nextStep(); !ok || p.actionTask != 0 {
			t.Fatal("the step left an action postponed active")
		}
		skill := enums.SKILL_SWORD
		p.skillRates[skill] = 1
		p.skills[skill] = [3]uint32{10, math.MaxUint32, 0}
		p.addSkillAdvance(skill, 2)
		if p.skills[skill][SKILL_LEVEL] != 10 || p.skills[skill][SKILL_TRIES] != 1 {
			t.Fatal(p.skills[skill])
		}
	})
}

func TestTimeSinceFirstMove(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	if def.WalkTicks() != 2000 {
		t.Fatalf("NPC range = %d, expected 2000 ms", def.WalkTicks())
	}
	s.must(func() {
		g := s.g
		clock := clockAt(g, 500)
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		npcStart := s.tile(200, 200, 7, s.ids.ground)
		s.tile(200, 199, 7, s.ids.ground)
		monsterStart := s.tile(205, 200, 7, s.ids.ground)
		s.tile(205, 199, 7, s.ids.ground)
		teleportTo := s.tile(210, 200, 7, s.ids.ground)
		s.tile(210, 199, 7, s.ids.ground)
		uid, loaded := g.CreateNPC(def.Key(), npcStart.pos)
		npc := g.CreatureByID(uid)
		rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20})
		if !loaded || npc == nil || !g.placeCreature(rat, monsterStart.pos, false) {
			t.Error("could not position NPC and monster")
			return
		}
		npc.stopEventWalk() // Cancel the walk scheduled on spawn to isolate the think step.
		walkMonster := func(want bool) {
			t.Helper()
			rat.monster.idle = false
			var flags uint32
			if dir, ok := rat.monster.nextWalkStep(&flags); ok != want || ok && dir != position.NORTH {
				t.Errorf("monster step in %d ms = %v, %v; expected north if %v", *clock, dir, ok, want)
			}
		}
		walkNPC := func(want bool, wantDir position.Direction) {
			t.Helper()
			if dir, ok := g.npcWalkStep(npc.npc); ok != want || ok && dir != wantDir {
				t.Errorf("NPC step in %d ms = %v, %v; expected %v if %v", *clock, dir, ok, wantDir, want)
			}
			g.npcThink(npc.npc)
			if got := npc.eventWalk != 0; got != want {
				t.Errorf("NPC scheduling in %d ms = %v, expected %v", *clock, got, want)
			}
			npc.stopEventWalk()
		}
		for _, c := range []*Creature{rat, npc} {
			if elapsed := c.timeSinceLastMove(); elapsed != math.MaxInt64 {
				t.Errorf("%s before first step: %d ms", c.Name(), elapsed)
			}
		}
		walkMonster(true)
		walkNPC(true, position.NORTH)

		*clock = 800
		if rv := g.internalMoveCreatureDir(npc, position.NORTH, 0); rv != enums.RET_NOERROR {
			t.Errorf("first step of NPC = %v", rv)
			return
		}
		if rv := g.TeleportThing(rat, nil, teleportTo.pos, false, true); rv != enums.RET_NOERROR {
			t.Errorf("monster teleport = %v", rv)
			return
		}
		if rat.lastStep != *clock || npc.lastStep != *clock || rat.Position() != teleportTo.pos {
			t.Errorf("step/teleport did not record %d ms: %d and %d, monster position %v", *clock, npc.lastStep, rat.lastStep, rat.Position())
		}
		*clock = 1800
		walkMonster(false)
		*clock = 1801
		walkMonster(true)
		*clock = 2799
		walkNPC(false, position.SOUTH)
		*clock = 2800
		walkNPC(true, position.SOUTH)
	})
}

// A blocked step requests a refresh before the regular 2000 ms update.
func TestPlayerBlockedStepRecalculatesOnNextThink(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	wall := find(t, e.s.g, "wall", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid && !it.Moveable })
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := farTarget(t, g)
		g.PlayerFollow(alice.id, target.id)
		e.vs.drain()
		route := walk(alice.Position(), alice.walkDirs)
		blocked := g.Map.TileAt(route[0])
		blocked.InternalAddItem(mustItem(t, g, wall, 1))
		start := alice.Position()
		e.vs.advance(int64(alice.stepDuration()))
		if alice.Position() != start {
			t.Fatalf("fixture: step should be refused: Alice in %v", alice.Position())
		}
		if !alice.forceFollowUpdate {
			t.Error("the refused step sets forceUpdateFollowPath on the player")
		}
		g.creatureThink(&alice.Creature, 500)
		if alice.forceFollowUpdate {
			t.Error("think consumes brand")
		}
		if len(alice.walkDirs) < 3 || walk(alice.Position(), alice.walkDirs)[0] == route[0] {
			t.Errorf("the think cycle should rebuild the route around the wall: steps=%d", len(alice.walkDirs))
		}
	})
}

func TestStepCadence(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		const speed, requestInterval = 200, 10
		p.baseSpeed, p.varSpeed = speed, 0
		groundSpeed := int64(g.Items.Get(int32(p.tile.ground.ID)).Speed)
		step := 1000 * groundSpeed / speed
		if step <= dispatch.MinTicks.Milliseconds() {
			t.Errorf("fixture duration below minimum scheduler: %d ms", step)
			return
		}
		mustEq(t, "stepDuration in ms", p.stepDuration(), step)

		startPos, startTime := p.Position(), e.vs.now
		for elapsed := int64(0); elapsed < 6*step+requestInterval; elapsed += requestInterval {
			g.PlayerMove(p.id, position.NORTH)
			stepsAfterFirst := elapsed / step
			wantPos := pos(startPos.X, startPos.Y-1-uint16(stepsAfterFirst), startPos.Z)
			wantLastStep := startTime + stepsAfterFirst*step
			if p.Position() != wantPos || p.lastStep != wantLastStep {
				t.Errorf("in %d ms: position %v and step %d ms, expected %v and %d ms",
					elapsed, p.Position(), p.lastStep-startTime, wantPos, wantLastStep-startTime)
				return
			}
			e.vs.advance(requestInterval)
		}
	})
}
