// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestPlayerCancelAttackAndFollowTakesOneMoreStep(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, _, route := followFixture(t, e)
		mark := len(e.cl["Alice"].events())
		g.PlayerCancelAttackAndFollow(alice.id)
		if alice.followed != nil || !alice.cancelNextWalk || len(alice.walkDirs) != len(route) {
			t.Fatalf("stopping should clear the followed creature and mark the next walk for cancellation while keeping the route: followed creature=%v cancelNextWalk=%v steps=%d (expected %d)",
				alice.followed != nil, alice.cancelNextWalk, len(alice.walkDirs), len(route))
		}
		e.vs.advance(10000)
		if alice.Position() != route[0] || len(alice.walkDirs) != 0 || alice.eventWalk != 0 {
			t.Errorf("one more step and the route emptied: in %v with %d pending and %d event, expected %v, 0 and 0", alice.Position(), len(alice.walkDirs), alice.eventWalk, route[0])
		}
		if !e.cl["Alice"].has("cancelwalk") {
			t.Errorf("onWalkAborted warns customer: %v", since(e.cl["Alice"], mark))
		}
	})
}

func TestCreatureRemovalRefreshesCrowdedTile(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, b := s.g, s.pl("Bob")
		client := clients["Alice"]
		client.verbose = true
		for i := 0; i < 8; i++ {
			placeItem(t, g, b.Position(), 2376)
		}
		mark := len(client.events())
		g.removePlacedCreature(&b.Creature)
		wantEvents(t, "creature withdrawal", only(since(client, mark), "remove:Bob", "updtile@"),
			[]string{"remove:Bob@112,105,7#1", "updtile@112,105,7"})
	})
}

func TestPushVetoAndFallback(t *testing.T) {
	s, cl := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		clockAt(g, 10000)
		g.moveCreatureTile(nil, &bob.Creature, bob.tile, g.Map.TileAt(pos(111, 105, 7)), false)
		bob.lastStep = 0
		from, to := bob.Position(), pos(112, 105, 7)
		dest := g.Map.TileAt(to)
		wall := find(t, g, "solid obstacle", func(it *items.ItemType) bool {
			return it.BlockSolid && !it.IsGroundTile() && !it.IsMagicField() && !it.Moveable
		})
		var pushes int
		s.scripts.onPush = func(actor, target *Creature) bool {
			pushes++
			if actor != &alice.Creature || target != &bob.Creature {
				t.Fatal("actor or target of PUSH")
			}
			return false
		}
		mark := len(cl["Alice"].events())
		if g.playerMoveCreature(alice.id, bob.id, from, to) || bob.Position() != from || pushes != 1 {
			t.Fatal("PUSH=false should prevent displacement")
		}
		if len(since(cl["Alice"], mark)) != 0 {
			t.Fatal("PUSH=false should be quiet")
		}

		// The PUSH hook blocks the destination after the initial queries.
		var block *Item
		s.scripts.onPush = func(*Creature, *Creature) bool {
			block = placeItem(t, g, to, wall)
			return true
		}
		alice.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_CanMoveFromFar}
		mark = len(cl["Alice"].events())
		if g.playerMoveCreature(alice.id, bob.id, from, to) || bob.Position() != from {
			t.Fatal("a flag alone must retain the position")
		}
		wantEvents(t, "a flag", only(since(cl["Alice"], mark), "cancel:"), []string{"cancel:Sorry, not possible."})
		g.internalRemoveItem(block, -1)

		alice.group.CustomFlags |= 1 << enums.PlayerCustomFlag_CanMoveAnywhere
		ground := dest.ground
		s.scripts.onPush = func(*Creature, *Creature) bool {
			g.internalRemoveItem(ground, -1)
			return true
		}
		mark = len(cl["Alice"].events())
		if !g.playerMoveCreature(alice.id, bob.id, from, to) || bob.Position() != from {
			t.Fatal("without ground, both flags still preserve the position")
		}
		wantEvents(t, "both without ground", only(since(cl["Alice"], mark), "cancel:"), []string{"cancel:Sorry, not possible."})
		dest.InternalAddItem(ground)

		s.scripts.onPush = func(*Creature, *Creature) bool {
			placeItem(t, g, to, wall)
			return true
		}
		mark = len(cl["Alice"].events())
		if !g.playerMoveCreature(alice.id, bob.id, from, to) || bob.Position() != to {
			t.Fatal("both ground flags should teleport despite the blockade")
		}
		wantEvents(t, "both with ground", only(since(cl["Alice"], mark), "cancel:"), nil)
	})
}

// The push delay is uint32 milliseconds: -1 schedules 4294967295 ms.
func TestPushCreatureDelayNegativeWraps(t *testing.T) {
	s, _ := combatScenario(t, "pushCreatureDelay = -1\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		g.PlayerMoveThing(alice.id, bob.Position(), 0, 1, pos(111, 106, 7), 1)
		if alice.actionTask == 0 || bob.Position() != pos(111, 105, 7) {
			t.Errorf("scheduled push: %d task, bob on %v (expected scheduled and stopped)", alice.actionTask, bob.Position())
		}
	})
}

func TestRemoveCreatureAfterDisappearTeleport(t *testing.T) {
	from, to := pos(110, 105, 7), pos(133, 105, 7)
	s, clients := combatScenario(t, "",
		cfx{"Alice", from, 4},
		cfx{"Bob", pos(109, 105, 7), 4},
		cfx{"Carol", pos(134, 105, 7), 4},
	)
	def := loadCommerceNPC(t)
	s.must(func() {
		g := s.g
		victim, carol := &s.pl("Alice").Creature, s.pl("Carol")
		origin, dest := g.Map.TileAt(from), g.Map.TileAt(to)
		originNPCPos, destNPCPos := pos(110, 106, 7), pos(133, 106, 7)
		originNPC := g.prepareNPC(def, originNPCPos, -1)
		destNPC := g.prepareNPC(def, destNPCPos, -1)
		if originNPC == nil || destNPC == nil ||
			!g.placeCreature(&originNPC.Creature, originNPCPos, false) ||
			!g.placeCreature(&destNPC.Creature, destNPCPos, false) {
			t.Error("fixture: NPCs of origin/destiny not placed")
			return
		}

		markBob, markCarol := len(clients["Bob"].events()), len(clients["Carol"].events())
		var calls []*NPC
		var destStack int32
		g.Scripts = npcDisappearHooks{recScripts: s.scripts, disappear: func(n *NPC, c *Creature) {
			if c != victim {
				return
			}
			calls = append(calls, n)
			if n == originNPC {
				if ret := g.TeleportThing(c, nil, to, false, false); ret != enums.RET_NOERROR {
					t.Errorf("fixture: teleport in callback returned %v", ret)
				}
				destStack = dest.clientIndexOfCreature(carol, c)
			}
		}}

		if !g.RemoveCreature(victim) {
			t.Error("removal returned false after teleportation in callback")
		}
		if !slices.Equal(calls, []*NPC{originNPC}) || destStack <= 0 {
			t.Errorf("disappearance should be dispatched at source only, callbacks=%d, destination stack=%d", len(calls), destStack)
		}
		if !victim.IsRemoved() || g.CreatureByID(victim.id) != nil {
			t.Error("the creature remains registered after removal")
		}
		for _, tile := range []*Tile{origin, dest} {
			leaf := leafKey(int32(tile.pos.X), int32(tile.pos.Y))
			if slices.Contains(tile.Creatures(), victim) || slices.Contains(g.leaves[leaf], victim) ||
				slices.Contains(g.spectators(tile.pos), victim) {
				t.Errorf("the creature is still on the tile, in the leaf or in the spectator list at %v", tile.pos)
			}
		}

		wantDest := fmt.Sprintf("remove:Alice@133,105,7#%d", destStack)
		bobEvents := only(since(clients["Bob"], markBob), "move:Alice:", "remove:Alice")
		carolEvents := only(since(clients["Carol"], markCarol), "move:Alice:", "remove:Alice")
		if len(bobEvents) != 1 || len(only(bobEvents, "move:Alice:")) != 1 {
			t.Errorf("the observer of the origin should receive only teleport: %q", bobEvents)
		}
		if len(carolEvents) != 2 || len(only(carolEvents[:1], "move:Alice:")) != 1 || carolEvents[1] != wantDest {
			t.Errorf("the destination observer should receive teleportation and removal %q: %q", wantDest, carolEvents)
		}
	})
}

func TestRemovedCreatureCleanup(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, owner, observer := s.g, s.pl("Alice"), s.pl("Bob")
		pet := g.newMonster(&datapack.MonsterType{
			Name: "Pet", Health: 20, HealthMax: 20, BaseSpeed: 200, LightLevel: 3, LightColor: 215,
		})
		if !g.placeCreature(pet, pos(112, 105, 7), false) {
			t.Fatal("invocation placement")
		}
		pet.setMaster(&owner.Creature)
		if !owner.Creature.setAttackedCreature(&observer.Creature) || pet.attackedTarget() != &observer.Creature {
			t.Fatal("initial attack did not reach the invocation")
		}
		owner.RegisterEvent("login-probe")
		pet.RegisterEvent("think-probe")
		speed := pet.Speed()
		pet.addCondition(ConditionSpec{Type: conditionHaste, Ticks: -1, SpeedDelta: 30})
		pet.addCondition(ConditionSpec{Type: conditionLight, Ticks: 1000, LightLevel: 10, LightColor: 206})
		if len(pet.conditions) != 2 || pet.Speed() != speed+30 || pet.internalLight.Level != 10 {
			t.Fatal("control conditions were not applied")
		}
		mark := len(clients["Bob"].events())
		if !g.RemoveCreature(&owner.Creature) {
			t.Fatal("master removal")
		}
		if len(owner.Summons()) != 0 || pet.Master() != nil {
			t.Errorf("the master–summon link survived removal")
		}
		for _, c := range []*Creature{&owner.Creature, pet} {
			if !c.IsRemoved() || g.CreatureByID(c.ID()) != nil || c.checked || c.eventWalk != 0 ||
				c.attackedTarget() != nil || len(c.conditions) != 0 || len(c.Events()) != 0 {
				t.Errorf("%s after removal: removed=%v, check=%v, walk=%v, attack=%v, conditions=%d and events=%v",
					c.Name(), c.IsRemoved(), c.checked, c.eventWalk, c.attackedTarget() != nil, len(c.conditions), c.Events())
			}
		}
		if pet.Speed() != speed || pet.internalLight != (enums.LightInfo{}) {
			t.Errorf("end of conditions in the destroyer: speed=%d, light=%+v, expected %d and 0/0",
				pet.Speed(), pet.internalLight, speed)
		}
		wantEvents(t, "cleanup without removed creature packets",
			only(since(clients["Bob"], mark), "speed:", "light:", "add:", "remove:"),
			[]string{"remove:Alice@110,105,7#1", "remove:Pet@112,105,7#1"})
	})
}

func TestRemoveCreatureFromMap(t *testing.T) {
	at := pos(111, 105, 7)
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", at, 4})
	s.do(func() {
		g := s.g
		bob := &s.pl("Bob").Creature
		id := bob.ID()
		tile := g.Map.TileAt(at)
		before := tile.ThingCount()
		if g.canWalkTo(&s.pl("Alice").Creature, at) != nil || !containsCreature(g.spectators(at), bob) {
			t.Error("control: Bob should block the tile and be among the viewers")
			return
		}
		if !g.RemoveCreature(bob) {
			t.Error("Bob's removal failed")
			return
		}
		if tile.ThingCount() != before-1 || tile.indexOfCreature(bob) != -1 || containsCreature(g.spectators(at), bob) ||
			g.CreatureByID(id) != nil || g.canWalkTo(&s.pl("Alice").Creature, at) != tile {
			t.Error("removal left Bob on the tile, path, viewers or ID record")
		}
		if g.RemoveCreature(bob) || clients["Alice"].count("remove:Bob@111,105,7") != 1 {
			t.Error("removal can only occur and notify Alice once")
		}
	})
}

// GM autowalk uses the route to select a teleport destination and cancels if no free tile exists.
func TestGamemasterAutoWalkTeleports(t *testing.T) {
	gm := func(p *Player) {
		p.addCondition(ConditionSpec{Type: conditionGamemaster, ID: enums.CONDITIONID_DEFAULT, Ticks: -1, SubID: gamemasterTeleport})
	}
	t.Run("click on a free tile", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			gm(alice)
			alice.direction = position.SOUTH
			g.PlayerAutoWalk(alice.id, []position.Direction{position.EAST, position.EAST, position.EAST})
			if alice.Position() != pos(113, 105, 7) || len(alice.walkDirs) != 0 || alice.eventWalk != 0 {
				t.Errorf("instant teleport to the clicked tile: at %v, steps=%d, event=%d; expected (113,105,7), 0 and 0", alice.Position(), len(alice.walkDirs), alice.eventWalk)
			}
			if alice.direction != position.EAST {
				t.Errorf("the player turns towards the destination: %d", alice.direction)
			}
		})
	})
	t.Run("no free tile", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			gm(alice)
			far := make([]position.Direction, 60)
			for i := range far {
				far[i] = position.NORTH
			}
			mark := len(e.cl["Alice"].events())
			g.PlayerAutoWalk(alice.id, far)
			if alice.Position() != pos(110, 105, 7) || len(alice.walkDirs) != 0 {
				t.Errorf("no destination player stays: in %v with %d steps", alice.Position(), len(alice.walkDirs))
			}
			if !e.cl["Alice"].has("cancelwalk") {
				t.Errorf("sendCancelWalk: %v", since(e.cl["Alice"], mark))
			}
		})
	})
	t.Run("normal walking without the condition", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			g.PlayerAutoWalk(alice.id, []position.Direction{position.SOUTH, position.SOUTH, position.SOUTH})
			if alice.Position() != pos(110, 105, 7) || len(alice.walkDirs) != 3 {
				t.Errorf("the common walk only schedules the steps: in %v with %d steps", alice.Position(), len(alice.walkDirs))
			}
		})
	})
	t.Run("another GM subcondition leaves walking unchanged", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			alice.addCondition(ConditionSpec{Type: conditionGamemaster, ID: enums.CONDITIONID_DEFAULT, Ticks: -1, SubID: gamemasterInvisible})
			g.PlayerAutoWalk(alice.id, []position.Direction{position.SOUTH, position.SOUTH, position.SOUTH})
			if alice.Position() != pos(110, 105, 7) || len(alice.walkDirs) != 3 {
				t.Errorf("only GAMEMASTER_TELEPORT teleport: in %v with %d steps", alice.Position(), len(alice.walkDirs))
			}
		})
	})
}

func TestGetDirectionTo(t *testing.T) {
	from := pos(110, 105, 7)
	for _, tc := range []struct {
		to       position.Position
		plain    position.Direction
		extended position.Direction
	}{
		{pos(113, 105, 7), position.EAST, position.EAST},
		{pos(107, 105, 7), position.WEST, position.WEST},
		{pos(113, 102, 7), position.EAST, position.NORTHEAST},
		{pos(113, 108, 7), position.EAST, position.SOUTHEAST},
		{pos(107, 102, 7), position.WEST, position.NORTHWEST},
		{pos(107, 108, 7), position.WEST, position.SOUTHWEST},
		{pos(110, 102, 7), position.NORTH, position.NORTH},
		{pos(110, 108, 7), position.SOUTH, position.SOUTH},
		{pos(110, 105, 7), position.NORTH, position.NORTH},
	} {
		if got := getDirectionTo(from, tc.to, false); got != tc.plain {
			t.Errorf("%v without diagonal: %d, expected %d", tc.to, got, tc.plain)
		}
		if got := getDirectionTo(from, tc.to, true); got != tc.extended {
			t.Errorf("%v with diagonal: %d, expected %d", tc.to, got, tc.extended)
		}
	}
}

func TestAttackByRemovedCreatureID(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, player, client := s.g, s.pl("Alice"), clients["Alice"]
		target := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20, IsAttackable: true})
		if !g.placeCreature(target, pos(111, 105, 7), false) {
			t.Error("target placement")
			return
		}
		id := target.ID()
		g.PlayerSetAttackedCreature(player.ID(), id)
		if player.attackedTarget() != target {
			t.Error("control: the ID attack on the living creature must be accepted")
			return
		}
		if !g.RemoveCreature(target) {
			t.Error("creature removal")
			return
		}
		mark := len(client.events())
		g.PlayerSetAttackedCreature(player.ID(), id)
		if !target.IsRemoved() || g.CreatureByID(id) != nil || player.attackedTarget() != nil {
			t.Error("the attack solved the ID of a removed creature")
		}
		wantEvents(t, "ID attack removed", only(since(client, mark), "canceltarget"), []string{"canceltarget"})
	})
}

func TestFireFieldDamageTicks(t *testing.T) {
	// Disable stairhopping exhaustion and pacification so the teleport only positions Bob.
	s, cl := combatScenario(t, "stairhopDelay = 0", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(113, 105, 7), 4})
	stepHook(s)
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		const T0 = 5300
		now := int64(T0)
		g.Now = func() int64 { return now }
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		F, G := pos(112, 105, 7), pos(113, 105, 7)
		check := expectRolls(t, g)
		mark := len(cl["Alice"].events())
		if !g.DoCombat(alice.id, fireFieldCombat(), CombatVariant{Kind: VARIANT_POSITION, Pos: F}) {
			t.Fatal("DoCombat")
		}
		field := g.Map.TileAt(F).FieldItem()
		if field == nil || field.ID != itemFireField || field.getOwner() != alice.id {
			t.Fatalf("field created: %v", field)
		}
		wantEvents(t, "rune", only(since(cl["Alice"], mark), "icons:", "addtile:", "effect:", "shoot:"),
			[]string{"icons:128", fmt.Sprintf("addtile:1492@112,105,7#%d", g.Map.TileAt(F).clientIndexOfItem(field, alice)),
				"effect:15@112,105,7", "shoot:3@110,105,7>112,105,7"})
		if alice.pzLocked {
			t.Error("the field of fire does not pzLocka the launcher")
		}

		T := T0 + 6000
		now = int64(T)
		markB := len(cl["Bob"].events())
		bob.tile.removeCreature(&bob.Creature)
		bob.tile = nil
		g.Map.TileAt(G).addCreature(&bob.Creature)
		from := g.Map.TileAt(G)
		if rv := g.internalMoveCreatureTo(nil, &bob.Creature, from, g.Map.TileAt(F), 0, false); rv != enums.RET_NOERROR {
			t.Fatalf("step to F: %d", rv)
		}
		if rv := g.internalMoveCreatureTo(nil, &bob.Creature, g.Map.TileAt(F), g.Map.TileAt(G), 0, true); rv != enums.RET_NOERROR {
			t.Fatalf("teleport to G: %d", rv)
		}
		if bob.health != 280 {
			t.Fatalf("the step should cost 20 health: %d", bob.health)
		}
		wantEvents(t, "step", only(since(cl["Bob"], markB), "icons:", "text:", "effect:15", "animated:"),
			[]string{"icons:128", "text:0x17:You lose 20 hitpoints.", "effect:15@112,105,7", "animated:192:20", "icons:130"})
		cond := bob.findCondition(conditionFire)
		if cond == nil || cond.dmg == nil || cond.dmg.owner != 0 || len(cond.dmg.list) != 7 {
			t.Fatalf("condition: %+v", cond)
		}

		var tickAt []int
		markB = len(cl["Bob"].events())
		for n := 0; n <= 142; n++ {
			now = int64(T + 100 + 500*n)
			before := bob.health
			bob.tickConditions(500)
			if bob.health < before {
				if before-bob.health != 10 {
					t.Errorf("n=%d: damage %d, expected 10", n, before-bob.health)
				}
				tickAt = append(tickAt, n)
			}
			if !bob.HasCondition(conditionFire, 0) {
				if n != 140 {
					t.Errorf("the condition ended in think n=%d, expected 140 (T+δ+70000)", n)
				}
				break
			}
		}
		wantTicks := []int{19, 39, 59, 79, 99, 119, 139}
		if fmt.Sprint(tickAt) != fmt.Sprint(wantTicks) {
			t.Errorf("%v tics expected %v", tickAt, wantTicks)
		}
		if bob.health != 210 {
			t.Errorf("final health %d, expected 210 (total 90)", bob.health)
		}
		ev := since(cl["Bob"], markB)
		if n := len(only(ev, "square:")); n != 0 {
			t.Errorf("a tick without an attacker should not send 0x86: %d", n)
		}
		if n := len(only(ev, "animated:192:10")); n != 7 {
			t.Errorf("0x84 192 \"10\": %d, expected 7", n)
		}
		if last := lastOf(only(ev, "icons:")); last != "icons:128" {
			t.Errorf("end of condition: %s, expected icons:128", last)
		}
		check()
	})
}

func TestPlaceOnMapRejectsNullTile(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		tile := newTile(pos(111, 105, 7), true, g.Houses.Get(1, true))
		tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		replaceTile(g, tile)
		p := s.pl("Alice")
		initial := nullTile.ThingCount()
		alreadyPlaced := p.tile
		p.tile = nil
		p.masterPos = pos(1, 1, 7)
		defer func() { p.tile = alreadyPlaced }()
		if g.placeOnMap(&p.Creature, tile.pos, true) || nullTile.ThingCount() != initial {
			t.Fatal("sentry received a creature")
		}
	})
}

func checkDoorStepOutNotificationOrder(t *testing.T, occupied bool) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4},
		cfx{"Bob", pos(112, 105, 7), 4}, cfx{"Carol", pos(110, 106, 7), 4})
	wireActions(s)
	var doorTile *Tile
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Bob"].verbose = true
		doorPos, east := pos(110, 105, 7), pos(111, 105, 7)
		door := placeItem(t, g, doorPos, 1228)
		sword := placeItem(t, g, doorPos, 2376)
		doorTile = g.Map.TileAt(doorPos)
		if occupied {
			carol := s.pl("Carol")
			g.moveCreatureTile(nil, &carol.Creature, carol.tile, doorTile, false)
		}
		note := func(format string, a ...any) { cl["Bob"].rec("hook:"+format, a...) }
		var closed *Item
		s.scripts.onMove = func(actor, c *Creature, from, to *Tile, stepping bool) uint32 {
			if c != &alice.Creature {
				return 1
			}
			if stepping {
				note("stepin")
				return 1
			}
			if from != doorTile {
				return 1
			}
			note("stepout")
			if len(from.Creatures()) > 0 {
				return 1
			}
			g.Relocate(doorPos, east, true, true)
			for i := 1; i < int(from.ThingCount()); {
				it, _ := from.GetThing(uint32(i))
				if it != nil && it != door && !it.IsMoveable() {
					g.internalRemoveItem(it, -1)
					continue
				}
				i++
			}
			closed = g.TransformItem(door, 1227, -1)
			return 1
		}
		bm := len(cl["Bob"].events())
		g.PlayerMove(alice.id, position.NORTH)
		got := only(since(cl["Bob"], bm), "move:", "hook:", "remtile", "addtile")
		want := []string{
			"move:Alice:110,105,7#2>110,104,7#1 tp=false",
			"hook:stepout",
			"remtile@110,105,7#2",
			"addtile:2376@111,105,7#1",
			"remtile@110,105,7#1",
			"addtile:1227@110,105,7#1",
			"hook:stepin",
		}
		if occupied {
			wantEvents(t, "closingdoor.lua:5–8", got, []string{want[0], "hook:stepout", "hook:stepin"})
			if sword.tile != doorTile || closed != nil || door.tile != doorTile || door.ID != 1228 {
				t.Fatal("another creature in D must preserve the door and the sword")
			}
			return
		}
		wantEvents(t, "h5", got, want)
		if sword.Position() != east || closed == nil || closed.ID != 1227 || closed.tile != doorTile || door.tile != nil {
			t.Errorf("sword in %v, closed door %v", sword.Position(), closed)
		}
	})
}

func TestMovementHooks(t *testing.T) {
	s, ca, cb := newCombatPair(t, 112, "")
	s.do(func() {
		g := s.g
		a, b := g.PlayerByID(ca.accepted), g.PlayerByID(cb.accepted)
		from, to := a.tile, g.Map.TileAt(pos(111, 105, 7))
		var calls []bool
		s.scripts.onMove = func(actor, c *Creature, src, dest *Tile, stepping bool) uint32 {
			calls = append(calls, stepping)
			if actor != &b.Creature || c != &a.Creature || src != from || dest != to ||
				c.Tile() != to || c.LastPosition() != from.pos || !ca.has("move:Alice:") {
				t.Error("event outside the mutation and send sequence")
			}
			return 0
		}
		if rv := g.internalMoveCreatureTo(nil, &a.Creature, from, b.tile, 0, false); rv == enums.RET_NOERROR || len(calls) != 0 {
			t.Error("locked destination fired hook")
		}
		if rv := g.internalMoveCreatureTo(&b.Creature, &a.Creature, from, to, 0, false); rv != enums.RET_NOERROR ||
			!reflect.DeepEqual(calls, []bool{false, true}) || a.tile != to {
			t.Errorf("movement lost StepIn after false StepOut: %d %v", rv, calls)
		}
		var placed, removed bool
		s.scripts.onMove = func(actor, c *Creature, src, dest *Tile, stepping bool) uint32 {
			if actor != nil {
				t.Error("input/output with actor")
			}
			if stepping {
				placed = src == nil && dest == c.tile
			} else {
				removed = src == to && dest == nil
			}
			return 1
		}
		g.removePlacedCreature(&a.Creature)
		p := g.newPlayer("Carol", nil)
		if !g.placeCreature(&p.Creature, position.New(110, 105, 7), false) || !placed || !removed {
			t.Error("entry or removal without corresponding operation")
		}
	})
}

func TestEffectiveProtectionZone(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice, client := s.g, s.pl("Alice"), clients["Alice"]
		flags := []TileFlags{TILESTATE_PROTECTIONZONE, TILESTATE_PROTECTIONZONE | TILESTATE_OPTIONALZONE,
			TILESTATE_PROTECTIONZONE | TILESTATE_HARDCOREZONE, 0}
		for i, f := range flags {
			g.Map.TileAt(pos(uint16(111+i), 105, 7)).SetFlag(f)
		}
		for i, want := range [][]string{{"icons:16384"}, nil, nil, {"icons:0"}} {
			mark := len(client.events())
			if ret := g.MoveCreature(&alice.Creature, position.EAST, 0); ret != enums.RET_NOERROR {
				t.Errorf("step %d: %v", i+1, ret)
				return
			}
			wantEvents(t, "zone change", only(since(client, mark), "icons:"), want)
		}
	})
}

func TestWalkChecksSwimmingPoolFlag(t *testing.T) {
	s := newScenario(t, "")
	def := loadCommerceNPC(t)
	s.must(func() {
		g := s.g
		center := s.tile(200, 200, 7, s.ids.ground)
		north := s.tile(200, 199, 7, 493)
		water := north.ground
		dustbin := mustItem(t, g, 1777, 1)
		north.InternalAddItem(dustbin)
		// Clear the blocking property of water item 493 to isolate the pool flag.
		clearPathFlags := func() {
			north.ResetFlag(TILESTATE_IMMOVABLEBLOCKSOLID | TILESTATE_IMMOVABLENOFIELDBLOCKPATH |
				TILESTATE_BLOCKSOLID | TILESTATE_NOFIELDBLOCKPATH)
		}
		clearPathFlags()

		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		npcID, _ := g.CreateNPC(def.Key(), center.pos)
		n := g.CreatureByID(npcID)
		if n == nil || water == nil || !north.HasFlag(TILESTATE_TRASHHOLDER) || !npcSwimmingPool(north) {
			t.Error("NPC or water flooring and missing dump")
			return
		}
		rat := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
		rat.tile, rat.masterRadius = center, ^uint32(0)
		rat.monster.walkCacheLoaded = true // Placement populates the walk cache through Creature::onCreatureAppear.
		rat.monster.refreshWalkCache()
		if _, ok := g.npcWalkStep(n.npc); ok || rat.monster.canWalkTo(position.NORTH) {
			t.Error("NPC or monster accepted pool step")
		}

		if !north.removeItem(dustbin) || !north.HasFlag(TILESTATE_TRASHHOLDER) || north.ground != water || !npcSwimmingPool(north) {
			t.Fatal("the water must continue to sustain the pool flag")
		}
		clearPathFlags()
		rat.monster.cacheWalkTile(north)
		if _, ok := g.npcWalkStep(n.npc); ok || rat.monster.canWalkTo(position.NORTH) {
			t.Error("NPC or monster accepted pool step after removing the trash")
		}

		if !north.removeItem(water) || north.HasFlag(TILESTATE_TRASHHOLDER) {
			t.Fatal("remove the last redirector should clear the flag")
		}
		north.InternalAddItem(mustItem(t, g, s.ids.ground, 1))
		rat.monster.cacheWalkTile(north) // Removal updates the walk cache through Creature::onRemoveTileItem.
		if rv := north.queryAddCreature(rat, FLAG_PATHFINDING); rv != enums.RET_NOERROR {
			t.Errorf("the tile should be passable without the pool rule: %v", rv)
			return
		}
		if dir, ok := g.npcWalkStep(n.npc); !ok || dir != position.NORTH {
			t.Errorf("without flag, NPC step = %v, %v; expected north", dir, ok)
		}
		if !rat.monster.canWalkTo(position.NORTH) {
			t.Error("without flag, the monster should take the step north")
		}
		if npcSwimmingPool(nil) || rat.monster.canWalkTo(position.EAST) {
			t.Error("absent tile is neither pool nor pass destination")
		}
	})
}

func TestSwimmingOutfitOnEnterAndExit(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		shallow, water := p.Position(), pos(110, 103, 7)
		swim := enums.Outfit{LookType: 267}
		p.addCondition(ConditionSpec{Type: conditionHaste, ID: enums.CONDITIONID_DEFAULT, Ticks: 10000})
		p.addCondition(ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_COMBAT, Ticks: 10000})
		if g.TileQueryAdd(shallow, nil, &p.Creature, FLAG_NOLIMIT) != enums.RET_NOERROR ||
			g.TeleportThing(&p.Creature, nil, water, false, true) != enums.RET_NOERROR {
			t.Error("border entry failed")
			return
		}
		g.RemoveConditions(&p.Creature, true)
		if !g.SetCreatureOutfit(&p.Creature, swim, -1) || p.Position() != water ||
			p.HasCondition(conditionHaste, 0) || !p.HasCondition(conditionRegeneration, 0) ||
			!p.HasCondition(conditionOutfit, 0) || p.CurrentOutfit() != swim {
			t.Error("entry not only maintained the expected conditions and swimwear")
			return
		}
		if g.MoveCreature(&p.Creature, position.SOUTH, 0) != enums.RET_NOERROR ||
			!g.RemoveCondition(p.ID(), conditionOutfit, 0) || p.Position() != pos(110, 104, 7) ||
			p.HasCondition(conditionOutfit, 0) || p.CurrentOutfit() != p.DefaultOutfit() {
			t.Error("exit did not remove swimwear")
		}
	})
}

func TestMovementQueryHonorsFlags(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	blockerID := find(t, e.s.g, "wall", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid })
	e.s.do(func() {
		g := e.s.g
		p := g.PlayerByName("Alice")
		start, dest := p.Position(), pos(111, 105, 7)
		tile := g.Map.TileAt(dest)
		blocker := mustItem(t, g, blockerID, 1)
		tile.InternalAddItem(blocker)
		if got := g.TileQueryAdd(dest, nil, &p.Creature, 0); got == enums.RET_NOERROR || p.Position() != start {
			t.Errorf("query without flags on blocked destination: %v, player=%v", got, p.Position())
		}
		if got := g.TileQueryAdd(dest, nil, &p.Creature, FLAG_NOLIMIT); got != enums.RET_NOERROR || p.Position() != start {
			t.Errorf("FLAG_NOLIMIT query: %v, player=%v", got, p.Position())
		}
		if got := g.MoveCreature(&p.Creature, position.EAST, 0); got == enums.RET_NOERROR || p.Position() != start {
			t.Errorf("movement without flags: %v, player=%v", got, p.Position())
		}
		if got := g.MoveCreature(&p.Creature, position.EAST, FLAG_NOLIMIT); got != enums.RET_NOERROR || p.Position() != dest {
			t.Errorf("movement with FLAG_NOLIMIT: %v, player=%v", got, p.Position())
		}
		g.TurnCreature(&p.Creature, position.SOUTH)
		if p.direction != position.SOUTH {
			t.Errorf("direction after turning: %v", p.direction)
		}
		p.SetNoMove(true)
		if !p.NoMove() || !p.cancelNextWalk {
			t.Error("SetNoMove should also cancel pending step")
		}
	})
}

func TestTeleportGhostAndMissingDestination(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, client := s.g, clients["Alice"]
		bob := &s.pl("Bob").Creature
		start, end := pos(111, 105, 7), pos(111, 106, 7)
		teleport := placeItem(t, g, start, s.ids.teleport)
		teleport.ext.dest = pos(500, 500, 7)

		mark := len(client.events())
		g.moveCreatureTile(nil, bob, bob.tile, g.Map.TileAt(start), true)
		if bob.Position() != start {
			t.Fatalf("absent destination must keep the creature in the input tile: %v", bob.Position())
		}
		wantEvents(t, "absent destination", only(since(client, mark), "effect:"), nil)

		g.moveCreatureTile(nil, bob, bob.tile, g.Map.TileAt(end), true)
		bob.addCondition(ConditionSpec{Type: conditionGamemaster, ID: enums.CONDITIONID_DEFAULT, Ticks: -1})
		if !bob.IsGhost() {
			t.Fatal("the GM invisibility condition shall activate the ghost mode")
		}
		teleport.ext.dest = end
		mark = len(client.events())
		g.moveCreatureTile(nil, bob, bob.tile, g.Map.TileAt(start), true)
		if bob.Position() != end {
			t.Fatalf("ghost mode must preserve teleport: %v", bob.Position())
		}
		wantEvents(t, "ghost mode", only(since(client, mark), "effect:"), nil)
	})
}

func TestTurnhop(t *testing.T) {
	from, east := pos(110, 105, 7), pos(111, 105, 7)
	s, clients := combatScenario(t, "", cfx{"Alice", from, 4})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		alice.group = &datapack.Group{}
		alice.direction, alice.idleTime = position.EAST, 25
		g.PlayerTurn(alice.id, position.EAST)
		if alice.Position() != from || alice.idleTime != 25 {
			t.Fatal("without CanTurnhop, repeat direction must preserve position and idle")
		}

		alice.group.CustomFlags = 1 << enums.PlayerCustomFlag_CanTurnhop
		g.PlayerTurn(alice.id, position.WEST)
		if alice.direction != position.WEST || alice.Position() != from || alice.idleTime != 0 {
			t.Fatal("normal turn should zero idle without moving")
		}
		g.PlayerTurn(alice.id, position.EAST)

		replaceTile(g, newTile(east, true, nil))
		alice.idleTime = 25
		g.PlayerTurn(alice.id, position.EAST)
		if alice.Position() != from || alice.idleTime != 25 {
			t.Fatal("floorless tile should preserve position and idle")
		}

		tile := newTile(east, true, nil)
		tile.InternalAddItem(mustItem(t, g, s.ids.ground, 0))
		replaceTile(g, tile)
		monster := monsterOf(t, g, east)
		alice.idleTime = 25
		start := mark(clients["Alice"])
		g.PlayerTurn(alice.id, position.EAST)
		if alice.Position() != from || alice.idleTime != 0 {
			t.Error("busy tile should prevent the jump after zeroing idle")
		}
		cancel, _ := CancelMessage(enums.RET_NOTENOUGHROOM)
		wantEvents(t, "busy tile returns NOTENOUGHROOM",
			only(since(clients["Alice"], start), "cancel:"), []string{"cancel:" + cancel})

		g.removeCreature(monster, true)
		blockerID := find(t, g, "movable obstacle", func(it *items.ItemType) bool {
			return it.BlockSolid && it.Moveable && !it.Stackable && !it.AlwaysOnTop && !it.IsGroundTile() && !it.IsMagicField()
		})
		tile.InternalAddItem(mustItem(t, g, blockerID, 0))
		if rv := tile.queryAddCreature(&alice.Creature, 0); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("the mobile obstacle should block the query without flag: %d", rv)
		}
		alice.idleTime = 25
		g.PlayerTurn(alice.id, position.EAST)
		if alice.Position() != east || alice.idleTime != 0 {
			t.Error("CanTurnhop must move to the adjacent tile and zero idle")
		}
	})
}

func TestTurnhopPermissions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		rv            enums.ReturnValue
		ground        uint16
		houseID       uint32
		flags, custom uint64
	}{
		{name: "bloqueio fixo", rv: enums.RET_NOTPOSSIBLE, ground: 4608, custom: 1 << enums.PlayerCustomFlag_CanMoveAnywhere},
		{name: "house access", rv: enums.RET_PLAYERISNOTINVITED, houseID: 7, flags: 1 << enums.PlayerFlag_CanEditHouses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, east := pos(110, 105, 7), pos(111, 105, 7)
			s, clients := combatScenario(t, "", cfx{"Alice", from, 4})
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				alice.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_CanTurnhop}
				alice.direction = position.EAST
				var house *House
				ground := tc.ground
				if tc.houseID != 0 {
					house = g.Houses.Get(tc.houseID, true)
					ground = s.ids.ground
				}
				tile := newTile(east, true, house)
				tile.InternalAddItem(mustItem(t, g, ground, 0))
				replaceTile(g, tile)
				if rv := tile.queryAddCreature(&alice.Creature, FLAG_IGNOREBLOCKITEM); rv != tc.rv {
					t.Fatalf("pre-condition of query: %d, expected %d", rv, tc.rv)
				}
				start := mark(clients["Alice"])
				g.PlayerTurn(alice.id, position.EAST)
				cancel, _ := CancelMessage(tc.rv)
				wantEvents(t, "consultation refused", only(since(clients["Alice"], start), "cancel:"), []string{"cancel:" + cancel})
				if alice.Position() != from {
					t.Fatal("the denied jump must preserve position")
				}

				alice.group.Flags |= tc.flags
				alice.group.CustomFlags |= tc.custom
				g.PlayerTurn(alice.id, position.EAST)
				if alice.Position() != east {
					t.Error("the permission must release the jump")
				}
			})
		})
	}
}

func PlaceFieldTestWalker(t *testing.T, g *Game, pos position.Position, ghost bool) *Creature {
	t.Helper()
	p := g.newPlayer("Walker", nil)
	if ghost {
		p.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotBeSeen}
	}
	if !g.placeCreature(&p.Creature, pos, false) {
		t.Fatal("could not place player")
	}
	return &p.Creature
}
