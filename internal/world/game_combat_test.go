// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestPlayerChaseModeSwitchFollowsSetChaseMode(t *testing.T) {
	setup := func(t *testing.T, e *stateEnv, attack bool) (*Game, *Player, *Creature) {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(116, 108, 7))
		alice.chase = CHASEMODE_FOLLOW
		if attack {
			g.PlayerSetAttackedCreature(alice.id, target.id)
		} else {
			g.PlayerFollow(alice.id, target.id)
		}
		e.vs.drain()
		alice.cancelNextWalk = false
		if alice.followed != target || (alice.attacked == target) != attack {
			t.Fatalf("Fixture: Followed=%v attacked=%v (expected attacked=%v)", alice.followed == target, alice.attacked == target, attack)
		}
		return g, alice, target
	}
	t.Run("stop chasing while a creature is attacked", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice, _ := setup(t, e, true)
			g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_STANDSTILL, SECUREMODE_OFF)
			if alice.followed != nil || !alice.cancelNextWalk {
				t.Errorf("drops the followed creature and arms cancelNextWalk: followed=%v cancelNextWalk=%v", alice.followed != nil, alice.cancelNextWalk)
			}
		})
	})
	t.Run("stop chasing with no attacked creature", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice, target := setup(t, e, false)
			g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_STANDSTILL, SECUREMODE_OFF)
			if alice.followed != target || alice.cancelNextWalk {
				t.Errorf("Without attacked follow-up stays and nothing is armed: followed=%v cancelNextWalk=%v", alice.followed == target, alice.cancelNextWalk)
			}
		})
	})
	t.Run("start chasing with no attacked creature", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			alice.chase = CHASEMODE_STANDSTILL
			alice.cancelNextWalk = false
			g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
			if alice.followed != nil || alice.cancelNextWalk {
				t.Errorf("Without attacked there's nothing to chase and nothing is armed: followed=%v cancelNextWalk=%v", alice.followed != nil, alice.cancelNextWalk)
			}
		})
	})
	t.Run("start chasing while a creature is attacked", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, alice := e.s.g, e.s.pl("Alice")
			target := monsterOf(t, g, pos(116, 108, 7))
			alice.chase = CHASEMODE_STANDSTILL
			g.PlayerSetAttackedCreature(alice.id, target.id)
			if alice.attacked != target || alice.followed != nil {
				t.Fatalf("fixture: Attacking stop: attacked=%v followed=%v", alice.attacked == target, alice.followed != nil)
			}
			g.PlayerSetFightModes(alice.id, FIGHTMODE_BALANCED, CHASEMODE_FOLLOW, SECUREMODE_OFF)
			if alice.followed != target {
				t.Error("chase takes the attacked creature when there is no followed creature")
			}
		})
	})
}

func TestFistFiniteDamage(t *testing.T) {
	s, _ := combatScenario(t, "criticalHitChance = 0\nfistBaseAttack = 25\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		alice.level, alice.fight = 10, FIGHTMODE_ATTACK
		alice.skills[enums.SKILL_FIST][SKILL_LEVEL] = 10
		alice.vocation.FormulaMultipliers[datapack.MultiplierMelee] = 1
		// The damage formula rounds the upper bound up from 33.4 to 34.
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rs(0, 34, tools.DistroNormal, 0))
		if !g.useFist(alice, &bob.Creature) {
			t.Error("Fist attack refused")
		}
		check()
	})
}

// A protection level of -1 converts to uint32 and protects the level-20 player.
func TestCombatProtectionLevelNegativeWraps(t *testing.T) {
	s, _ := combatScenario(t, "loginProtectionPeriod = 0\nprotectionLevel = -1\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		alice, bob := s.pl("Alice"), s.pl("Bob")
		if !s.g.combatProtected(alice, bob) {
			t.Error("20 < 4294967295: should be protected")
		}
	})
	s2, _ := combatScenario(t, "loginProtectionPeriod = 0\nprotectionLevel = 1\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s2.must(func() {
		if s2.g.combatProtected(s2.pl("Alice"), s2.pl("Bob")) {
			t.Error("with 1 standard two 20 level players are not protected")
		}
	})
}

func newCombatPair(t *testing.T, x uint16, cfg string) (*scenario, *recClient, *recClient) {
	t.Helper()
	s := newScenario(t, "loginProtectionPeriod = 0\n"+cfg)
	a, b := s.record(1, pos(110, 105, 7)), s.record(2, pos(x, 105, 7))
	a.Mana, a.ManaMax = 100, 100
	b.LookFeet++
	s.store.add("Alice", a)
	s.store.add("Bob", b)
	ca, cb := s.login("Alice", 10), s.login("Bob", 20)
	if ca.accepted == 0 || cb.accepted == 0 {
		t.Fatalf("fixture login: %v / %v", ca.events(), cb.events())
	}
	s.do(func() {
		s.g.SetWorldType(WORLDTYPE_OPEN)
		s.pl("Alice").lastLoad, s.pl("Bob").lastLoad = -1, -1
	})
	return s, ca, cb
}

func TestAttackSelectionAndInFightExpiry(t *testing.T) {
	s, ca, cb := newCombatPair(t, 112, "pzLocked = 1000\n")
	s.do(func() {
		g := s.g
		var now int64 = 10000
		g.Now = func() int64 { return now }
		p, op := g.PlayerByID(ca.accepted), g.PlayerByID(cb.accepted)
		g.PlayerSetFightModes(p.id, FIGHTMODE_BALANCED, CHASEMODE_STANDSTILL, SECUREMODE_OFF)
		startA, startB := len(ca.events()), len(cb.events())
		g.PlayerSetAttackedCreature(p.id, op.id)
		wantA := []string{"icons:128", "icons:8320", "skull:Alice:3"}
		wantB := []string{"skull:Alice:3", "icons:128"}
		if !reflect.DeepEqual(ca.events()[startA:], wantA) || !reflect.DeepEqual(cb.events()[startB:], wantB) {
			t.Errorf("Selection: %v / %v", ca.events()[startA:], cb.events()[startB:])
		}
		g.checkCreatureAttack(p.id)
		if !p.hasAttacked(op.id) || !p.pzLocked || !op.HasCondition(conditionInFight, 0) || op.health != 300 {
			t.Error("two-tile selection did not produce the expected PvP state")
		}
		op.skull = enums.SKULL_WHITE
		mustEq(t, "skull seen by a marked observer", op.SkullType(&p.Creature), enums.SKULL_YELLOW)
		op.skull = enums.SKULL_NONE
		mustEq(t, "skull seen by a neutral observer", op.SkullType(&p.Creature), enums.SKULL_WHITE)
		before := p.Position()
		g.PlayerSetFightModes(p.id, FIGHTMODE_DEFENSE, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		if p.followed != &op.Creature || p.fight != FIGHTMODE_DEFENSE || !p.hasFollowPath ||
			p.Position() == before || distanceXY(p.Position(), op.Position()) != 1 {
			t.Error("chase mode did not apply target or path")
		}
		g.PlayerCancelAttackAndFollow(p.id)
		if !ca.has("canceltarget") || p.attacked != nil || p.followed != nil || !p.cancelNextWalk || !p.pzLocked {
			t.Error("0xBE did not store PvP status or did not cancel references")
		}
		now += 1001
		startA = len(ca.events())
		p.tickConditions(500)
		if got := ca.events()[startA:]; !reflect.DeepEqual(got, []string{"skull:Alice:0", "icons:0"}) {
			t.Errorf("expiration: %v", got)
		}
		op.tickConditions(500)
		if p.pzLocked || p.Skull() != enums.SKULL_NONE || p.hasAttacked(op.id) ||
			op.HasCondition(conditionInFight, 0) || op.health != 300 {
			t.Error("expiration left PvP status")
		}
	})
}

func TestFistAttackDamageCriticalHitAndPackets(t *testing.T) {
	s, ca, cb := newCombatPair(t, 111, "fistBaseAttack = 30\ncriticalHitChance = 2\ndisplayCriticalHitNotify = true\nsquareColor = 7\n")
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		var calls []string
		g.CombatRandom = func(lo, hi int32, kind tools.Distribution) int32 {
			calls = append(calls, fmt.Sprintf("%d,%d,%d", lo, hi, kind))
			if kind == tools.DistroNormal && hi >= 10 {
				return 10
			}
			return lo
		}
		p, op := g.PlayerByID(ca.accepted), g.PlayerByID(cb.accepted)
		g.PlayerSetAttackedCreature(p.id, op.id)
		want := "Turn secure mode off if you really want to attack unmarked players."
		if !ca.has(want) || !ca.has("canceltarget") || p.attacked != nil {
			t.Errorf("safe mode refusal: %v", ca.events())
		}
		g.PlayerSetFightModes(p.id, FIGHTMODE_ATTACK, CHASEMODE_STANDSTILL, SECUREMODE_OFF)
		p.tile.SetFlag(TILESTATE_PROTECTIONZONE)
		g.PlayerSetAttackedCreature(p.id, op.id)
		if rv, _ := CancelMessage(enums.RET_YOUMAYNOTATTACKAPERSONWHILEINPROTECTIONZONE); !ca.has(rv) {
			t.Error("refusal in a protection zone")
		}
		p.tile.ResetFlag(TILESTATE_PROTECTIONZONE)
		p.addCondition(ConditionSpec{Type: conditionPacified, Ticks: 100})
		g.PlayerSetAttackedCreature(p.id, op.id)
		g.checkCreatureAttack(p.id)
		if int64(p.lastAttack) != now || op.health != 300 {
			t.Error("pacification did not consume the attempt")
		}
		now += int64(p.attackSpeed())
		p.addCondition(ConditionSpec{Type: conditionPacified, Ticks: 100})
		p.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_IgnorePacification}
		prev := p.Skill(enums.SKILL_FIST, SKILL_TRIES)
		start, startA := len(cb.events()), len(ca.events())
		g.checkCreatureAttack(p.id)
		if op.health != 295 || p.Skill(enums.SKILL_FIST, SKILL_TRIES) != prev+1 {
			t.Errorf("Fist HP=%d tries=%d, before %d", op.health, p.Skill(enums.SKILL_FIST, SKILL_TRIES), prev)
		}
		// Equal damage bounds bypass the random hook.
		if len(calls) != 3 || calls[0] != "1,100,0" || !strings.HasPrefix(calls[1], "0,") || !strings.HasSuffix(calls[1], ",2") || calls[2] != "0,100,0" {
			t.Errorf("hit rolls: %v", calls)
		}
		splash := fmt.Sprintf("addtile:%d@111,105,7#1", enums.ITEM_SMALLSPLASH)
		wantHit := []string{"animated:108:CRITICAL!", "square:Alice:7", "health:Bob:295", "stats", "stats",
			"text:0x17:You lose 5 hitpoints due to an attack by Alice.", "health:Bob:295", splash, "effect:0@111,105,7", "animated:180:5"}
		if got := cb.events()[start:]; !reflect.DeepEqual(got, wantHit) {
			t.Errorf("hit order: %v", got)
		}
		wantDeal := []string{"animated:108:CRITICAL!", "health:Bob:295", "text:0x18:You deal 5 damage to Bob.",
			"health:Bob:295", splash, "effect:0@111,105,7", "animated:180:5"}
		if got := ca.events()[startA:]; !reflect.DeepEqual(got, wantDeal) {
			t.Errorf("Attacker's vision: %v", got)
		}
		now += int64(p.attackSpeed())
		op.group = &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_IsImmune}
		prev = p.Skill(enums.SKILL_FIST, SKILL_TRIES)
		g.checkCreatureAttack(p.id)
		if op.health != 295 || p.Skill(enums.SKILL_FIST, SKILL_TRIES) != prev || !cb.has("effect:3@111,105,7") {
			t.Error("Physical immunity did not block damage and advancement")
		}
		now += int64(p.attackSpeed())
		op.group = nil
		p.group.Flags = 1 << enums.PlayerFlag_NotGainSkill
		g.checkCreatureAttack(p.id)
		if op.health != 290 || p.Skill(enums.SKILL_FIST, SKILL_TRIES) != prev {
			t.Error("NotGainSkill not respected")
		}
		if cb.count("square:Alice:7") != 3 {
			t.Errorf("0x86 per hit: %d", cb.count("square:Alice:7"))
		}
		g.removePlacedCreature(&op.Creature)
		if p.attacked != nil || ca.has("Target lost.") {
			t.Error("removal did not cancel selection with logout semantics")
		}
	})
}

func TestFistAttackManaShieldAndDisabledSquare(t *testing.T) {
	s, ca, cb := newCombatPair(t, 111, "fistBaseAttack = 30\ncriticalHitChance = 0\nsquareColor = -1\n")
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		var calls []string
		g.CombatRandom = func(lo, hi int32, kind tools.Distribution) int32 {
			calls = append(calls, fmt.Sprintf("%d,%d,%d", lo, hi, kind))
			switch {
			case hi == 254:
				return 200
			case kind == tools.DistroNormal && hi >= 10:
				return 10
			}
			return lo
		}
		p, op := g.PlayerByID(ca.accepted), g.PlayerByID(cb.accepted)
		g.PlayerSetFightModes(p.id, FIGHTMODE_ATTACK, CHASEMODE_STANDSTILL, SECUREMODE_OFF)
		g.PlayerSetAttackedCreature(p.id, op.id)
		op.mana = 3
		op.addCondition(ConditionSpec{Type: conditionManaShield, Ticks: 60000})
		startA, startB := len(ca.events()), len(cb.events())
		g.checkCreatureAttack(p.id)
		if op.mana != 0 || op.health != 298 {
			t.Fatalf("manashield: mana=%d HP=%d", op.mana, op.health)
		}
		if len(calls) != 4 || calls[0] != "1,100,0" || !strings.HasSuffix(calls[1], ",2") || calls[2] != "0,254,0" || calls[3] != "0,100,0" {
			t.Errorf("manashield rolls: %v", calls)
		}
		var deal []string
		for _, e := range ca.events()[startA:] {
			if strings.Contains(e, "You deal") {
				deal = append(deal, e)
			}
		}
		if want := []string{"text:0x18:You deal 3 damage to Bob.", "text:0x18:You deal 2 damage to Bob."}; !reflect.DeepEqual(deal, want) {
			t.Errorf("You deal: %v", deal)
		}
		events := cb.events()[startB:]
		order := []string{"square:Alice:200", "stats", "stats", "text:0x17:You lose 3 mana blocking an attack by Alice.",
			"health:Bob:298", "stats", "stats", "text:0x17:You lose 2 hitpoints due to an attack by Alice."}
		at := 0
		for _, e := range events {
			if at < len(order) && e == order[at] {
				at++
			}
		}
		if at != len(order) {
			t.Errorf("Order on target: %v", events)
		}
	})
}

func TestAttackSelectionRefusalsAndInFightConditionMerge(t *testing.T) {
	s, ca, cb := newCombatPair(t, 111, "fistBaseAttack = 30\ncriticalHitChance = 0\n")
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		g.CombatRandom = func(lo, hi int32, kind tools.Distribution) int32 { return hi }
		p, op := g.PlayerByID(ca.accepted), g.PlayerByID(cb.accepted)
		g.PlayerSetFightModes(p.id, FIGHTMODE_ATTACK, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		if rv := g.internalMoveCreatureTo(nil, &op.Creature, op.tile, g.Map.TileAt(pos(111, 105, 6)), 0, true); rv != enums.RET_NOERROR {
			t.Fatalf("move the target to another floor: %d", rv)
		}
		p.attacked = nil
		p.followed = &op.Creature // Set the follow pointer directly because the setter rejects a target on another floor.
		before := ca.count("canceltarget")
		g.PlayerSetAttackedCreature(p.id, op.id)
		if p.attacked != nil || p.followed != &op.Creature || ca.count("canceltarget") != before+1 {
			t.Error("vision failure released follow-up or did not cancel")
		}
		g.internalMoveCreatureTo(nil, &op.Creature, op.tile, g.Map.TileAt(pos(111, 105, 7)), 0, true)

		p.setFollowCreature(nil)
		g.PlayerSetAttackedCreature(p.id, op.id)
		op.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotBeAttacked}
		p.addAttackSkillPoint = true
		prev := p.Skill(enums.SKILL_FIST, SKILL_TRIES)
		now += 10 * int64(p.attackSpeed())
		start := len(cb.events())
		g.checkCreatureAttack(p.id)
		if strings.Contains(strings.Join(cb.events()[start:], "|"), "effect:2@") {
			t.Error("canCombat refusal emitted POFF")
		}
		if op.health != 300 || p.Skill(enums.SKILL_FIST, SKILL_TRIES) != prev+1 {
			t.Errorf("HP=%d tries=%d before %d", op.health, p.Skill(enums.SKILL_FIST, SKILL_TRIES), prev)
		}
		op.group = nil

		p.removeConditions(conditionInFight)
		op.removeConditions(conditionInFight)
		op.health = 0
		now += 10 * int64(p.attackSpeed())
		g.checkCreatureAttack(p.id)
		if !p.HasCondition(conditionInFight, 0) || !op.HasCondition(conditionInFight, 0) {
			t.Error("Lifeless target jumped onAttacked")
		}
		op.health = 300

		exhaust := ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: exhaustCombat, Ticks: 1000}
		p.addCondition(exhaust)
		exhaust.Ticks = 0
		p.addCondition(exhaust)
		cond := func() *activeCondition {
			for _, a := range p.conditions {
				if a.Type == conditionExhaust {
					return a
				}
			}
			return nil
		}
		if a := cond(); a == nil || a.Ticks != 1000 {
			t.Errorf("Current condition accepted term 0: %+v", a)
		}
		now += 2000
		p.addCondition(exhaust)
		if a := cond(); a == nil || a.Ticks != 0 {
			t.Errorf("expired condition refused term 0: %+v", a)
		}

		para := ConditionSpec{Type: conditionParalyze, Ticks: 5000, MinB: -100, MaxB: -100}
		spec := supportCombat(uint8(enums.MAGIC_EFFECT_NONE), false, para)
		before = cb.count("text:0x18:You are paralyzed.")
		castOn(g, p.id, op.id, spec)
		castOn(g, p.id, op.id, spec)
		if cb.count("text:0x18:You are paralyzed.") != before+2 {
			t.Errorf("paralysis warning: %v", cb.events())
		}
		if _, ok := op.addCondition(ConditionSpec{Type: conditionInvisible, ID: enums.CONDITIONID_DEFAULT, Ticks: 1000}); !ok {
			t.Error("Invisible should be accepted in the 4 lot")
		}
	})
}

func recordedMagicEffect(e enums.MagicEffect, p position.Position) string {
	return fmt.Sprintf("effect:%d@%d,%d,%d", e, p.X, p.Y, p.Z)
}

func TestFireFieldDamageAttributionWhileStandingStill(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(113, 105, 7), 4})
	stepHook(s)
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		now := int64(5300)
		g.Now = func() int64 { return now }
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		F, G := pos(112, 105, 7), pos(113, 105, 7)
		g.DoCombat(alice.id, fireFieldCombat(), CombatVariant{Kind: VARIANT_POSITION, Pos: F})
		now += 4000
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.Map.TileAt(G).removeCreature(&bob.Creature)
		g.Map.TileAt(F).addCreature(&bob.Creature)
		g.stepInField(&bob.Creature, g.Map.TileAt(F).FieldItem(), true)
		check()
		cond := bob.findCondition(conditionFire)
		if cond == nil || cond.dmg.owner != alice.id || bob.health != 280 {
			t.Fatalf("%+v condition, %d life", cond, bob.health)
		}
		if !alice.pzLocked || !cl["Alice"].has("icons:8320") || len(only(since(cl["Alice"], markA), "text:")) != 1 {
			t.Errorf("Alice: pzLocked=%v %v", alice.pzLocked, since(cl["Alice"], markA))
		}
		wantEvents(t, "Bob", only(since(cl["Bob"], markB), "square:", "text:"),
			[]string{"square:Alice:0", "text:0x17:You lose 20 hitpoints due to an attack by Alice."})
		if got := only(since(cl["Alice"], markA), "text:"); got[0] != "text:0x18:You deal 20 damage to Bob." {
			t.Errorf("text from C: %v", got)
		}
		T := now
		rolls := make([]rollStep, 10)
		for i := range rolls {
			rolls[i] = rsAny(0, 100, tools.DistroUniform)
		}
		check = expectRolls(t, g, rolls...)
		var ticks int
		for n := 0; n < 200; n++ {
			now = T + 100 + int64(500*n)
			before := bob.health
			bob.tickConditions(500)
			if bob.health < before {
				ticks++
			}
			if !bob.HasCondition(conditionFire, 0) {
				t.Fatalf("the condition ended in think %d with V stopped in F", n)
			}
		}
		check()
		if ticks != 10 {
			t.Errorf("ticks with V stopped: %d, expected 10", ticks)
		}
	})
}

func TestFieldOwnershipDurationNegativeWraps(t *testing.T) {
	s, _ := combatScenario(t, "loginProtectionPeriod = 0\nfieldOwnershipDuration = -1\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 100_000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		field := mustItem(t, g, itemFireField, 0)
		bob.tile.InternalAddItem(field)
		field.setOwner(alice.id)
		field.ext.createTime = *now - 10_000
		g.stepInField(&bob.Creature, field, true)
		a := bob.getCondition(conditionFire, enums.CONDITIONID_COMBAT, 0)
		if a == nil || a.Owner != alice.id {
			t.Errorf("field condition: %+v, expected owner %d", a, alice.id)
		}
	})
}

func TestFieldOwnerAndCombatProtected(t *testing.T) {
	s, _ := combatScenario(t, "fieldOwnershipDuration = 5000\npzLocked = 60000\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 100_000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		step := func(age int64, setup func()) (owner uint32, applied bool) {
			t.Helper()
			if a := bob.getCondition(conditionFire, enums.CONDITIONID_COMBAT, 0); a != nil {
				bob.removeConditionInstance(a)
			}
			clear(bob.damageMap)
			if setup != nil {
				setup()
			}
			field := mustItem(t, g, itemFireField, 0)
			bob.tile.InternalAddItem(field)
			field.setOwner(alice.id)
			field.ext.createTime = *now - age
			g.stepInField(&bob.Creature, field, true)
			a := bob.getCondition(conditionFire, enums.CONDITIONID_COMBAT, 0)
			if a == nil {
				return 0, false
			}
			return a.Owner, true
		}
		if got, ok := step(10_000, nil); !ok || got != 0 {
			t.Errorf("old field, hitable target and never hit by owner: owner %d applied=%v, expected 0", got, ok)
		}
		if got, ok := step(1_000, nil); !ok || got != alice.id {
			t.Errorf("New field assigns to owner: %d applied=%v", got, ok)
		}
		if got, ok := step(10_000, func() { bob.damageMap = map[uint32]countBlock{alice.id: {ticks: *now - 1_000}} }); !ok || got != alice.id {
			t.Errorf("victim hit by owner there is 1 s attributes to owner: %d applied=%v", got, ok)
		}
		if got, ok := step(10_000, func() { bob.damageMap = map[uint32]countBlock{alice.id: {ticks: *now - 61_000}} }); !ok || got != 0 {
			t.Errorf("Owner's hit there is 61 s (> pzLocked) does not account: owner applied %d=%v", got, ok)
		}

		withFlag := func(p *Player, flag enums.PlayerFlags, f func()) {
			orig := p.group
			group := *p.group
			group.Flags |= 1 << flag
			p.group = &group
			defer func() { p.group = orig }()
			f()
		}
		if g.combatProtected(alice, bob) {
			t.Fatal("control: two attachable players, level above protection, no recent login: not protected")
		}
		withFlag(bob, enums.PlayerFlag_CannotBeAttacked, func() {
			if bob.attackable() || !g.combatProtected(alice, bob) {
				t.Errorf("Unattackable target should be protected: Attackable=%v", bob.attackable())
			}
		})
		withFlag(alice, enums.PlayerFlag_CannotBeAttacked, func() {
			if g.combatProtected(alice, bob) {
				t.Error("the unattachable attacker does not protect the target (the test is on the target)")
			}
		})
		withFlag(alice, enums.PlayerFlag_CannotAttackPlayer, func() {
			if !g.combatProtected(alice, bob) {
				t.Error("PlayerFlag_CannotAttackPlayer on the attacker protects the target")
			}
		})
		// Non-attackable targets are protected before considering the PvP tile exception.
		g.Config = testConfig(t, combatCfg+"pvpTileIgnoreProtection = true\n")
		bob.tile.SetFlag(TILESTATE_HARDCOREZONE)
		alice.tile.SetFlag(TILESTATE_HARDCOREZONE)
		withFlag(bob, enums.PlayerFlag_CannotBeAttacked, func() {
			if !g.combatProtected(alice, bob) {
				t.Error("non-attackable target in PvP zone remains protected: the test comes before the exception of the zone")
			}
		})
		if g.combatProtected(alice, bob) {
			t.Error("control: PvP zone with pvpTileIgnoreProtection releases the attackable pair")
		}
	})
}

func TestFieldAgeIsUnsigned64(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cfg   string
		age   int64
		owned bool
	}{
		{"zero age", "fieldOwnershipDuration = 5000\n", 0, true},
		{"at the limit (inclusive)", "fieldOwnershipDuration = 5000\n", 5000, true},
		{"one ms above the limit", "fieldOwnershipDuration = 5000\n", 5001, false},
		{"clock moved back 1 ms", "fieldOwnershipDuration = 5000\n", -1, false},
		{"clock moved back 1 s", "fieldOwnershipDuration = 5000\n", -1000, false},
		{"negative duration wraps to a large uint32, normal age", "fieldOwnershipDuration = -1\n", 10_000, true},
		{"negative limit, clock moved backward (2^64−1 > 2^32−1)", "fieldOwnershipDuration = -1\n", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, tc.cfg+"pzLocked = 60000\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
			s.must(func() {
				g := s.g
				now := clockAt(g, 100_000)
				alice, bob := s.pl("Alice"), s.pl("Bob")
				field := mustItem(t, g, itemFireField, 0)
				bob.tile.InternalAddItem(field)
				field.setOwner(alice.id)
				field.ext.createTime = *now - tc.age
				g.stepInField(&bob.Creature, field, true)
				a := bob.getCondition(conditionFire, enums.CONDITIONID_COMBAT, 0)
				if a == nil {
					t.Fatal("the field should apply the fire condition")
				}
				if got := a.Owner == alice.id; got != tc.owned {
					t.Errorf("Age %d ms: recorded owner=%v, expected %v", tc.age, got, tc.owned)
				}
			})
		})
	}
}

func TestLoginDelayAtSameTickAndZeroSpeed(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, p, b := s.g, s.pl("Alice"), s.pl("Bob")
		now := clockAt(g, 1000)
		p.lastLoad = *now
		if !g.combatProtected(p, b) {
			t.Error("Missed protection on the same ms of login")
		}
		*now++
		if g.combatProtected(p, b) {
			t.Error("protection continued with zero delay")
		}
		mark := len(cl["Alice"].events())
		spec := ConditionSpec{Type: conditionHaste, Ticks: 100}
		p.addCondition(spec)
		p.addCondition(spec)
		p.removeConditions(conditionHaste)
		speed := fmt.Sprintf("speed:Alice:%d", p.StepSpeed())
		wantEvents(t, "speed 0", only(since(cl["Alice"], mark), "speed:"), []string{speed, speed})
	})
}

// The first attack arms an extra swing even when the target is out of range.
func TestFirstOutOfRangeAttemptArmsSwing(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(112, 106, 7))
		alice.attacked = target
		now := g.now()
		g.checkCreatureAttack(alice.id)
		if want := uint64(now - int64(alice.attackSpeed()) - 1); uint64(alice.lastAttack) != want {
			t.Fatalf("The first attempt out of range weapon the hit: lastAttack=%d, expected now–speed −1=%d", uint64(alice.lastAttack), want)
		}
		if rv := g.MoveCreature(target, position.WEST, 0); rv != enums.RET_NOERROR {
			t.Fatalf("Target step: %d", rv)
		}
		e.vs.drain()
		if uint64(alice.lastAttack) != uint64(now) {
			t.Errorf("Target entered range: hit leaves at step time (lastAttack=%d, expected %d)", uint64(alice.lastAttack), uint64(now))
		}
	})
}

func TestPostedAttackTaskSkipsInvisibleTargetUntilThink(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		target := monsterOf(t, g, pos(111, 105, 7))
		alice.attacked = target
		lastAttack := uint64(g.now() - 5000)
		alice.lastAttack = lastAttack
		// Pacification consumes the attack attempt without damage that could reveal the target.
		alice.addCondition(ConditionSpec{Type: conditionPacified, Ticks: 100000})
		target.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
		mark := len(e.cl["Alice"].events())
		if rv := g.MoveCreature(target, position.NORTH, 0); rv != enums.RET_NOERROR {
			t.Fatalf("Target step: %d", rv)
		}
		e.vs.drain()
		if alice.attacked != target {
			t.Errorf("the task posted by the step does not cancel the invisible target before think; messages: %v", only(since(e.cl["Alice"], mark), "cancel", "text:0x1a"))
		}
		if alice.lastAttack != lastAttack {
			t.Errorf("attack against an invisible target changed lastAttack to %d, want %d", alice.lastAttack, lastAttack)
		}
		mark = len(e.cl["Alice"].events())
		g.creatureThink(&alice.Creature, 500)
		if alice.attacked != nil {
			t.Error("think releases invisible target")
		}
		wantEvents(t, "think messages", only(since(e.cl["Alice"], mark), "cancel", "text:0x1a"), []string{"canceltarget", "text:0x1a:Target lost."})
	})
}

// Combat rules use a summon's player master for PvP restrictions.
func TestCanCombatUsesPlayerMasterOfSummon(t *testing.T) {
	const (
		player   = enums.RET_YOUMAYNOTATTACKTHISPLAYER
		creature = enums.RET_YOUMAYNOTATTACKTHISCREATURE
		zone     = enums.RET_ACTIONNOTPERMITTEDINANOPVPZONE
		ok       = enums.RET_NOERROR
	)
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		monsterAt := func(p position.Position, attackable bool) *Creature {
			m := g.newMonster(&datapack.MonsterType{Health: 30, HealthMax: 30, IsAttackable: attackable})
			if !g.placeNewMonster(m, p, false, false, false) {
				t.Fatalf("placement in %v", p)
			}
			return m
		}
		aliceSummon, bobSummon, wild := monsterAt(pos(109, 105, 7), true), monsterAt(pos(112, 105, 7), true), monsterAt(pos(108, 105, 7), true)
		aliceSummon.setMaster(&alice.Creature)
		bobSummon.setMaster(&bob.Creature)
		monsterMaster, mmSummon := monsterAt(pos(107, 105, 7), true), monsterAt(pos(107, 106, 7), true)
		mmSummon.setMaster(monsterMaster)
		untouchable := monsterAt(pos(106, 105, 7), false)
		a, b := &alice.Creature, &bob.Creature

		withFlag := func(p *Player, flag enums.PlayerFlags) func() {
			return func() { p.group = &datapack.Group{Flags: 1 << flag} }
		}
		war := func() {
			alice.guildID, bob.guildID = 1, 2
			alice.addEnemy(2, enums.War{})
		}
		for _, tc := range []struct {
			name             string
			cfg              string
			world            WorldType
			attacker, target *Creature
			setup            func()
			want             enums.ReturnValue
		}{
			{"optional: the owner attacks a player (control)", "", WORLDTYPE_OPTIONAL, a, b, nil, player},
			{"optional: the owner's summon attacks a player", "", WORLDTYPE_OPTIONAL, aliceSummon, b, nil, player},
			{"optional: a monster summon attacks a player", "", WORLDTYPE_OPTIONAL, mmSummon, b, nil, ok},
			{"optional with war between the guilds: the summon is allowed", "", WORLDTYPE_OPTIONAL, aliceSummon, b, war, ok},
			{"below protection level: owner (control)", "protectionLevel = 1000\n", WORLDTYPE_OPEN, a, b, nil, player},
			{"below protection level: owner's summon", "protectionLevel = 1000\n", WORLDTYPE_OPEN, aliceSummon, b, nil, player},
			{"below protection level: monster summon", "protectionLevel = 1000\n", WORLDTYPE_OPEN, mmSummon, b, nil, ok},
			{"owner's login delay: summon", "loginProtectionPeriod = 600000\n", WORLDTYPE_OPEN, aliceSummon, b, func() { alice.lastLoad = g.now() }, player},
			{"same lookfeet: summon", "noDamageToSameLookfeet = true\n", WORLDTYPE_OPEN, aliceSummon, b, nil, player},
			{"same lookfeet: monster summon", "noDamageToSameLookfeet = true\n", WORLDTYPE_OPEN, mmSummon, b, nil, ok},
			{"owner cannot see the target: summon", "", WORLDTYPE_OPEN, aliceSummon, b, func() {
				bob.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotBeSeen, Access: 1, GhostAccess: 1}
			}, player},
			{"non-PvP zone on the target: summon", "", WORLDTYPE_OPEN, aliceSummon, b, func() { bob.tile.SetFlag(TILESTATE_OPTIONALZONE) }, zone},
			{"non-PvP zone on the attacker: summon", "", WORLDTYPE_OPEN, aliceSummon, b, func() { aliceSummon.tile.SetFlag(TILESTATE_OPTIONALZONE) }, zone},
			{"non-PvP zone on the target: monster summon", "", WORLDTYPE_OPEN, mmSummon, b, func() { bob.tile.SetFlag(TILESTATE_OPTIONALZONE) }, ok},
			{"open world, no refusal: owner's summon", "", WORLDTYPE_OPEN, aliceSummon, b, nil, ok},
			{"target is not attackable", "", WORLDTYPE_OPEN, a, untouchable, nil, creature},
			{"CannotAttackMonster: owner", "", WORLDTYPE_OPEN, a, wild, withFlag(alice, enums.PlayerFlag_CannotAttackMonster), creature},
			{"CannotAttackMonster: owner's summon", "", WORLDTYPE_OPEN, aliceSummon, wild, withFlag(alice, enums.PlayerFlag_CannotAttackMonster), creature},
			{"CannotAttackMonster: monster summon", "", WORLDTYPE_OPEN, mmSummon, wild, withFlag(alice, enums.PlayerFlag_CannotAttackMonster), ok},
			{"optional: the owner attacks another player's summon", "", WORLDTYPE_OPTIONAL, a, bobSummon, nil, creature},
			{"optional: the owner's summon attacks another player's summon", "", WORLDTYPE_OPTIONAL, aliceSummon, bobSummon, nil, creature},
			{"optional: a monster summon attacks a player's summon", "", WORLDTYPE_OPTIONAL, mmSummon, bobSummon, nil, ok},
			{"optional PvP: owner attacks a wild monster", "", WORLDTYPE_OPTIONAL, a, wild, nil, ok},
			{"optional with war: the owner attacks the enemy summon", "", WORLDTYPE_OPTIONAL, a, bobSummon, war, ok},
			{"non-PvP zone on the target player's summon", "", WORLDTYPE_OPEN, a, bobSummon, func() { bobSummon.tile.SetFlag(TILESTATE_OPTIONALZONE) }, zone},
			{"non-PvP zone on the wild target monster: no checkZones", "", WORLDTYPE_OPEN, a, wild, func() { wild.tile.SetFlag(TILESTATE_OPTIONALZONE) }, ok},
		} {
			g.Config = testConfig(t, combatCfg+tc.cfg)
			g.SetWorldType(tc.world)
			alice.guildID, bob.guildID, alice.guild.wars = 0, 0, nil
			alice.group, bob.group = nil, nil
			alice.lastLoad = 0
			alice.defaultOutfit.LookFeet, bob.defaultOutfit.LookFeet = 77, 77
			if tc.setup != nil {
				tc.setup()
			}
			if got := g.canCombat(tc.attacker, tc.target); got != tc.want {
				t.Errorf("%s: canCombat=%d, expected %d", tc.name, got, tc.want)
			}
			for _, c := range []*Creature{b, aliceSummon, bobSummon, wild} {
				c.tile.ResetFlag(TILESTATE_OPTIONALZONE)
			}
		}
	})
}

func TestCanTargetPlayerSummonInOptionalZone(t *testing.T) {
	const (
		optional = TILESTATE_OPTIONALZONE
		noPvP    = enums.RET_ACTIONNOTPERMITTEDINANOPVPZONE
		targetPZ = enums.RET_YOUMAYNOTATTACKAPERSONINPROTECTIONZONE
		denied   = enums.RET_YOUMAYNOTATTACKTHISCREATURE
	)
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		g.SetWorldType(WORLDTYPE_OPTIONAL)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		summon := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 30, HealthMax: 30, IsAttackable: true})
		if !g.placeNewMonster(summon, pos(112, 105, 7), false, false, false) {
			t.Error("could not place summon")
			return
		}
		summon.setMaster(&bob.Creature)

		for _, tc := range []struct {
			name             string
			origin, target   TileFlags
			ignoreProtection bool
			want             enums.ReturnValue
		}{
			{"no optional zone", 0, 0, false, denied},
			{"optional origin", optional, 0, false, noPvP},
			{"target in a non-PvP zone", 0, optional, false, targetPZ},
			{"both in non-PvP zones", optional, optional, false, noPvP},
			{"bypasses the initial guard", optional, optional, true, denied},
		} {
			alice.tile.ResetFlag(optional)
			alice.tile.SetFlag(tc.origin)
			summon.tile.ResetFlag(optional)
			summon.tile.SetFlag(tc.target)
			alice.group = nil
			if tc.ignoreProtection {
				alice.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_IgnoreProtectionZone}
			}
			if got := g.canTarget(alice, summon); got != tc.want {
				t.Errorf("%s: canTarget=%d, expected %d", tc.name, got, tc.want)
			}
		}

		alice.group = nil
		alice.tile.SetFlag(optional)
		summon.tile.SetFlag(optional)
		summon.setMaster(nil)
		if got := g.canTarget(alice, summon); got != enums.RET_NOERROR {
			t.Errorf("wild monster between optional zones: canTarget=%d, expected RET_NOERROR", got)
		}
	})
}

// Fist critical damage above int32 range passes INT_MIN to the damage roll.
func TestFistDamageOverflowIsIntMin(t *testing.T) {
	s, _ := combatScenario(t, "criticalHitChance = 100\ncriticalHitMultiplier = 10\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		check := expectRolls(t, g,
			rs(1, 100, tools.DistroUniform, 1),
			rs(0, math.MinInt32, tools.DistroNormal, 0))
		g.useFist(alice, &bob.Creature)
		check()
	})
}

// After swapping bounds, the width overflows int32 and the normal roll skips negative values other than INT_MIN.
func TestRandomRangeIntMinLimit(t *testing.T) {
	if accountDiffRNGEnabled() {
		t.Skip("INT_MIN overflow behavior is only checked with the native RNG")
	}
	for i := 0; i < 2000; i++ {
		if r := tools.RandomRange(0, math.MinInt32, tools.DistroNormal); r != math.MinInt32 && r < 0 {
			t.Fatalf("RandomRange(0, INT_MIN) = %d, want INT_MIN or a value in [0, MaxInt32]", r)
		}
	}
}

func TestMaxWeaponDamageOverflowIsIntMin(t *testing.T) {
	if got := maxWeaponDamage(20, 10, math.MaxInt32, 1); got != math.MinInt32 {
		t.Errorf("maxWeaponDamage=%d, expected INT_MIN", got)
	}
	if got := maxWeaponDamage(20, 10, 100, 1); got <= 0 || got > 1000 {
		t.Errorf("normal case: %d", got)
	}
}
