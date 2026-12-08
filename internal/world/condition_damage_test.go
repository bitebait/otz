// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestConditionDamageMinMaxEndTime(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice := s.pl("Alice")
		spec := ConditionSpec{Type: conditionPoison, ID: enums.CONDITIONID_COMBAT, Delayed: true, Damage: &DamageSpec{Min: 40, Max: 40}}
		alice.addCondition(spec)
		c := alice.findCondition(conditionPoison)
		if c == nil || c.Ticks <= 0 || c.end != now+int64(c.Ticks) {
			t.Fatalf("%+v: endTime must now be + ticks (condition.cpp:1045-1046)", c)
		}
		hp := alice.health
		for n := 0; n < 200 && alice.HasCondition(conditionPoison, 0); n++ {
			now += 500
			alice.tickConditions(500)
		}
		if lost := hp - alice.health; lost != 40 {
			t.Errorf("condition delivered %d, expected 40", lost)
		}
		want := items.GenerateDamageList(40, 2)
		var sum int32
		for _, v := range want {
			sum += v
		}
		if sum < 40 {
			t.Errorf("items.GenerateDamageList values sum to %d", sum)
		}
	})
}

func TestPoisonArrowAppliesPoison(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		spec := distSpec(g, 2545)
		spec.Scripted = true
		s.scripts.weapons = map[uint16]*WeaponSpec{2545: spec}
		s.scripts.onUseWeapon = func(p *Player, w *WeaponSpec, target *Creature, _ position.Position) {
			if target != nil {
				g.DoCombat(p.id, poisonArrowCombat(), CombatVariant{Kind: VARIANT_NUMBER, Number: target.id})
			}
		}
		equip(t, g, alice, SLOT_LEFT, 2456, 0)
		arrows := equip(t, g, alice, SLOT_AMMO, 2545, 5)
		setSkill(alice, enums.SKILL_DIST, 10)
		markB := len(cl["Bob"].events())
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rs(1, 100, tools.DistroUniform, 50),
			rs(0, -32, tools.DistroNormal, -20), rsAny(0, 100, tools.DistroUniform))
		strike(g, alice, bob)
		check()
		if bob.health != 290 {
			t.Fatalf("health %d, expected 290 (−20/2)", bob.health)
		}
		wantEvents(t, "target", only(since(cl["Bob"], markB), "square:", "text:", "effect:", "animated:", "icons:", "shoot:"),
			[]string{"icons:128", "square:Alice:0", "text:0x17:You lose 10 hitpoints due to an attack by Alice.", "effect:8@112,105,7", "animated:66:10",
				"icons:129", "text:0x18:You are poisoned.", "shoot:5@110,105,7>112,105,7"})
		cond := bob.findCondition(conditionPoison)
		if cond == nil || cond.dmg.owner != alice.id || !cond.dmg.delayed || len(cond.dmg.list) != 10 {
			t.Fatalf("condition: %+v", cond)
		}
		if arrows.ItemCount() != 4 {
			t.Errorf("arrow: %d", arrows.ItemCount())
		}
		T := now
		rolls := make([]rollStep, 10)
		for i := range rolls {
			rolls[i] = rsAny(0, 100, tools.DistroUniform)
		}
		check = expectRolls(t, g, rolls...)
		markB = len(cl["Bob"].events())
		var ticks []int
		for n := 0; n <= 41; n++ {
			now = T + 100 + int64(500*n)
			before := bob.health
			bob.tickConditions(500)
			if bob.health < before {
				ticks = append(ticks, n)
			}
			if !bob.HasCondition(conditionPoison, 0) {
				if n != 40 {
					t.Errorf("end on think %d, expected 40 (T+δ+20000)", n)
				}
				break
			}
		}
		check()
		if fmt.Sprint(ticks) != "[3 7 11 15 19 23 27 31 35 39]" || bob.health != 280 {
			t.Errorf("%v tics, health %d (expected 280)", ticks, bob.health)
		}
		ev := since(cl["Bob"], markB)
		if n := len(only(ev, "square:Alice:0")); n != 10 {
			t.Errorf("0x86 per tick: %d", n)
		}
		if n := len(only(ev, "text:0x17:You lose 1 hitpoint due to an attack by Alice.")); n != 10 {
			t.Errorf("text per tick: %d", n)
		}
		if n := len(only(ev, "animated:66:1")); n != 10 {
			t.Errorf("0x84 66 \"1\": %d", n)
		}
		if lastOf(only(ev, "icons:")) != "icons:128" {
			t.Errorf("end: %v", only(ev, "icons:"))
		}
	})
}

func TestPoisonDamageConditionsMerge(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Bob"].verbose = true
		combat := poisonArrowCombat()
		check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		bob.addCombatCondition(combat.Params.Conditions[0])
		_ = check
		cond := bob.findCondition(conditionPoison)
		if cond == nil {
			t.Fatal("no poison")
		}
		for n := 0; n < 3; n++ {
			now += 500
			bob.tickConditions(500)
		}
		phase := cond.dmg.list[0].timeLeft
		if phase != 500 || bob.health != 300 {
			t.Fatalf("%d phase, health %d", phase, bob.health)
		}
		markB := len(cl["Bob"].events())
		spec := combat.Params.Conditions[0]
		spec.Owner = alice.id
		bob.addCombatCondition(spec)
		if cond.Ticks != 20000 || len(cond.dmg.list) != 10 || cond.dmg.list[0].timeLeft != phase || bob.health != 300 {
			t.Errorf("merge: %d ticks, %d inputs, %d phase, %d health", cond.Ticks, len(cond.dmg.list), cond.dmg.list[0].timeLeft, bob.health)
		}
		wantEvents(t, "merge", only(since(cl["Bob"], markB), "icons:", "text:"), []string{"text:0x18:You are poisoned."})
		spec.Owner = 0
		bob.addCombatCondition(spec)
		if cond.dmg.owner != alice.id {
			t.Error("merge refused to change the owner")
		}
		spec.ForceUpdate = true
		bob.addCombatCondition(spec)
		if cond.dmg.owner != 0 {
			t.Error("ForceUpdate should accept")
		}
	})
}

func TestConditionDamagePeriodicAndInit(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice := s.pl("Alice")
		per := ConditionSpec{Type: uint32(enums.ConditionFire), ID: enums.CONDITIONID_COMBAT, Ticks: -1,
			Damage: &DamageSpec{Period: -3, TickInterval: 1000}}
		alice.addCondition(per)
		var hits int
		for n := 0; n < 40; n++ {
			now += 500
			before := alice.health
			alice.tickConditions(500)
			if before-alice.health == 3 {
				hits++
			}
		}
		if hits != 20 || !alice.HasCondition(conditionFire, 0) {
			t.Errorf("periodic damage: %d hits of 3 in 40 think cycles, expected 20, active=%v", hits, alice.HasCondition(conditionFire, 0))
		}
		alice.removeConditions(conditionFire)
		alice.health = 300
		minmax := ConditionSpec{Type: uint32(enums.ConditionPoison), ID: enums.CONDITIONID_COMBAT,
			Damage: &DamageSpec{Min: 40, Max: 40}}
		check := expectRolls(t, g)
		alice.addCondition(minmax)
		check()
		c := alice.findCondition(conditionPoison)
		if c == nil || c.dmg.start != 2 {
			t.Fatalf("initial condition: %+v", c)
		}
		var total int32
		for _, e := range c.dmg.list {
			total += -e.value
		}
		if want := 300 - alice.health; want <= 0 || total+want < 40 {
			t.Errorf("sum generated %d + first %d, expected ≥ 40", total, want)
		}
		alice.removeConditions(conditionPoison)
		if _, ok := alice.addCondition(ConditionSpec{Type: uint32(enums.ConditionPoison), ID: enums.CONDITIONID_COMBAT, Damage: &DamageSpec{}}); ok {
			t.Error("a condition with neither damage nor a damage list should be rejected")
		}
		alice.conditionSuppressions = uint32(enums.ConditionFire)
		hp := alice.health
		alice.addCondition(ConditionSpec{Type: uint32(enums.ConditionFire), ID: enums.CONDITIONID_COMBAT,
			Damage: &DamageSpec{List: []items.DamageInterval{{Interval: 0, Value: -50}}}, Ticks: 1})
		if alice.health != hp {
			t.Error("suppression should not cause damage")
		}
		_ = strings.Contains
	})
}
