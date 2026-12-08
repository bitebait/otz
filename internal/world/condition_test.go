// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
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

func TestMutedOfflineFilter(t *testing.T) {
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 5_000_000 }
	mk := func(lastLogout int64) *Player {
		src := g.newPlayer("Alice", nil)
		a := activeCondition{ConditionSpec: ConditionSpec{Type: conditionMuted, ID: enums.CONDITIONID_DEFAULT, Ticks: 60000}}
		rec := src.toRecord()
		rec.Conditions = a.appendBlob(nil)
		p := g.newPlayer("Alice", nil)
		p.rec = &rec
		p.lastLogout = lastLogout
		p.restoreConditions()
		return p
	}
	if mk(4980).HasCondition(conditionMuted, 0) != true {
		t.Error("MUTED should be restored with the remaining duration")
	}
	if mk(4940).HasCondition(conditionMuted, 0) {
		t.Error("MUTED should not be restored if it expired while offline")
	}
}

func TestConditionTickAfterInvisibilityEnds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fireHits int
		light    bool
	}{
		{"only expiring fire", 1, false},
		{"expiring fire before light", 1, true},
		{"continuing fire before light", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "")
			s.must(func() {
				g := s.g
				now := clockAt(g, 10_000)
				c := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 100, HealthMax: 100, IsAttackable: true}, pos(109, 105, 7))
				c.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: 10_000})
				hits := make([]items.DamageInterval, tc.fireHits)
				for i := range hits {
					hits[i] = items.DamageInterval{Interval: 500, Value: -10}
				}
				fire, _ := c.addCondition(ConditionSpec{Type: conditionFire, Delayed: true, Damage: &DamageSpec{List: hits}})
				var want []*activeCondition
				if tc.fireHits > 1 {
					want = append(want, fire)
				}
				var light *activeCondition
				if tc.light {
					light, _ = c.addCondition(ConditionSpec{Type: conditionLight, LightLevel: 2, Ticks: 10_000})
					want = append(want, light)
				}
				*now += 501
				c.tickConditions(500)
				if c.health != 90 || !slices.Equal(c.conditions, want) {
					t.Errorf("health = %d, conditions = %v, want 90 and %v", c.health, c.conditions, want)
				}
				if tc.light && light.lightTicks != 500 {
					t.Errorf("light accumulator = %d, want 500", light.lightTicks)
				}
			})
		})
	}
}

type conditionCombatHooks struct {
	fakeScripts
	statsChange func(*Creature)
	combat      func(*Creature)
}

func (h *conditionCombatHooks) OnStatsChange(target, _ *Creature, kind uint32, _ enums.CombatType, _ int32) bool {
	if h.statsChange != nil && kind == statsChangeHealthLoss {
		h.statsChange(target)
	}
	return true
}

func (h *conditionCombatHooks) OnCombat(_, target *Creature) bool {
	if h.combat != nil {
		h.combat(target)
	}
	return true
}

func TestConditionTickKeepsReplacement(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(109, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		now := clockAt(g, 10_000)
		spec := ConditionSpec{Type: conditionFire, ID: enums.CONDITIONID_COMBAT, Delayed: true,
			Damage: &DamageSpec{List: []items.DamageInterval{{Interval: 500, Value: -10}}}}
		fire, _ := p.addCondition(spec)
		light, _ := p.addCondition(ConditionSpec{Type: conditionLight, LightLevel: 2, Ticks: 10_000})
		var replacement *activeCondition
		g.Scripts = &conditionCombatHooks{statsChange: func(target *Creature) {
			g.RemoveCondition(target.id, conditionFire, 0)
			replacement, _ = target.addCondition(spec)
		}}
		*now += 501
		p.tickConditions(500)
		if replacement == nil || replacement == fire || replacement.Ticks != 500 ||
			p.getCondition(spec.Type, spec.ID, spec.SubID) != replacement || light.lightTicks != 500 {
			t.Error("replacement must survive untouched and light must tick once")
		}
	})
}

func TestConditionStatsFloat32(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		p := s.pl("Alice")
		p.manaMax = 16_777_219 // float32 rounds to 16_777_220.
		spec := ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_COMBAT, Ticks: -1}
		spec.StatsPercent[enums.STAT_MAXMANA] = 150
		p.addCondition(spec)
		mustEq(t, "mana bonus", p.varStats[enums.STAT_MAXMANA], 8_388_610)
		mustEq(t, "maximum mana", p.MaxMana(), 25_165_829)
		p.removeConditionsByID(spec.Type, spec.ID)
		mustEq(t, "maximum restored herd", p.MaxMana(), 16_777_219)

		p.manaMax = 3
		spec.StatsPercent[enums.STAT_MAXMANA] = 50
		p.addCondition(spec)
		mustEq(t, "truncated fractional negative delta", p.varStats[enums.STAT_MAXMANA], -1)
		mustEq(t, "maximum mana after reduction", p.MaxMana(), 2)
	})
}

func TestPercentStatsCondition(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.health, p.healthMax = 100, 100
		p.setVarStats(enums.STAT_MAXHEALTH, -120)

		spec := ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_COMBAT, Ticks: -1}
		spec.StatsPercent[enums.STAT_MAXHEALTH] = 150
		active, ok := p.addCondition(spec)
		if !ok {
			t.Error("condition of refused attributes")
			return
		}
		if got := active.Stats[enums.STAT_MAXHEALTH]; got != 60 {
			t.Errorf("additional condition: %d, expected 60", got)
		}
		if p.maxHealth() != 40 || p.health != 1 {
			t.Errorf("health during condition: %d/%d, expected 1/40", p.health, p.maxHealth())
		}

		p.removeConditionInstance(active)
		if p.maxHealth() != 1 || p.varStats[enums.STAT_MAXHEALTH] != -120 {
			t.Errorf("after condition: maximum %d and delta %d, expected 1 and -120", p.maxHealth(), p.varStats[enums.STAT_MAXHEALTH])
		}
	})
}

func TestPercentStatsWithoutPriorDelta(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.health, p.healthMax = 100, 100
		if got := p.varStats[enums.STAT_MAXHEALTH]; got != 0 {
			t.Errorf("initial delta: %d, expected 0", got)
			return
		}

		spec := ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_COMBAT, Ticks: -1}
		spec.StatsPercent[enums.STAT_MAXHEALTH] = 150
		active, ok := p.addCondition(spec)
		if !ok {
			t.Error("condition of refused attributes")
			return
		}
		if got := p.varStats[enums.STAT_MAXHEALTH]; got != 50 {
			t.Errorf("delta during condition: %d, expected 50", got)
		}
		if got := p.maxHealth(); got != 150 {
			t.Errorf("maximum during condition: %d, expected 150", got)
		}

		p.removeConditionInstance(active)
		if p.maxHealth() != 100 || p.varStats[enums.STAT_MAXHEALTH] != 0 {
			t.Errorf("after condition: maximum %d and delta %d, expected 100 and 0", p.maxHealth(), p.varStats[enums.STAT_MAXHEALTH])
		}
	})
}

func TestCombustionDelayedDamage(t *testing.T) {
	tests := []struct {
		name     string
		wallStep int64
		shorten  bool
	}{
		{name: "cadencia_nominal", wallStep: 500},
		{name: "despacho_atrasado", wallStep: 520},
		{name: "prazo_encurtado", wallStep: 520, shorten: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				now := clockAt(s.g, 10000)
				alice := s.pl("Alice")
				alice.health, alice.healthMax = 1439, 1439
				a, ok := alice.addCondition(ConditionSpec{
					Type: conditionFire, ID: enums.CONDITIONID_COMBAT, Ticks: 20000, Delayed: true,
					// mods/scripts/customspells/combustion.lua:9–10.
					Damage: &DamageSpec{List: []items.DamageInterval{
						{Interval: 3000, Value: -25},
						{Interval: 3000, Value: -25},
						{Interval: 3000, Value: -25},
						{Interval: 3000, Value: -25},
						{Interval: 3000, Value: -25},
						{Interval: 5000, Value: -666},
					}},
				})
				if !ok {
					t.Error("add Combustion")
					return
				}
				wantHP := int32(1439)
				for tick := 1; tick <= 41; tick++ {
					*now += tc.wallStep
					if tick == 31 && tc.shorten {
						*now += 400 // The wall-clock deadline passes with 400 ms of logical duration remaining.
					}
					alice.tickConditions(eventCreatureThinkInterval)
					if tick <= 30 && tick%6 == 0 {
						wantHP -= 25
					}
					if tick == 30 && tc.shorten {
						a.setTicks(*now, 900)
					}
					if tick == 31 && tc.shorten && alice.findCondition(conditionFire) != nil {
						t.Error("the late dispatch must not prolong the shortened period")
					}
					if tick == 39 && !tc.shorten && !alice.HasCondition(conditionFire, 0) {
						t.Error("Fuel must remain active until the sixth damage")
					}
					if tick == 40 && !tc.shorten {
						wantHP -= 666
					}
					if alice.health != wantHP {
						t.Errorf("think %d: HP %d, expected %d", tick, alice.health, wantHP)
						return
					}
				}
				if alice.findCondition(conditionFire) != nil {
					t.Error("Combustion must end after scheduled damage or shortened deadline")
				}
			})
		})
	}
}

func TestInFightConditionExpiresOnItsDeadline(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		p, b := s.pl("Alice"), s.pl("Bob")
		p.addInFightTicksFor(true, -2)
		a := p.getCondition(conditionInFight, enums.CONDITIONID_DEFAULT, 0)
		if a == nil || a.Ticks != -1 {
			t.Fatalf("INFIGHT = %+v", a)
		}
		p.addDamagePoints(&b.Creature, 1)
		p.healMap = map[uint32]countBlock{b.id: {}}
		p.removeConditions(conditionInFight)
		if p.pzLocked || len(p.healMap)+len(p.damageMap) != 0 {
			t.Fatal("end of INFIGHT maintained the history of combat")
		}
	})
}

func TestSetTicksKeepsDeadline(t *testing.T) {
	a := activeCondition{}
	a.setTicks(1000, 20)
	for _, ticks := range []int32{0, -1} {
		a.setTicks(1001, ticks)
		if a.Ticks != ticks || a.end != 1020 {
			t.Fatalf("ticks %d: %+v", ticks, a)
		}
	}
}

func TestPeriodicDamageExplicitZeroAndDefaultIntervals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		explicit bool
		damage   [4]int32
	}{
		{name: "zero", explicit: true, damage: [4]int32{5, 10, 15, 20}},
		{name: "default", damage: [4]int32{0, 0, 0, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				p := s.pl("Alice")
				now := clockAt(s.g, 10000)
				health := p.health
				if _, ok := p.addCondition(ConditionSpec{
					Type: conditionPoison, Ticks: -1, Delayed: true,
					Damage: &DamageSpec{Period: -5, ZeroTickInterval: tc.explicit},
				}); !ok {
					t.Error("poison not applied")
					return
				}
				for i, want := range tc.damage {
					*now += 500
					p.tickConditions(500)
					if got := health - p.health; got != want {
						t.Errorf("%d cycle: accumulated damage %d, expected %d", i+1, got, want)
					}
				}
			})
		})
	}
}

func TestForcedZeroDurationConditionKeepsDeadline(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		now := clockAt(s.g, 10000)
		health := p.health
		spec := ConditionSpec{
			Type: conditionPoison, Ticks: 2000, Delayed: true,
			Damage: &DamageSpec{Period: -5, TickInterval: 500},
		}
		a, ok := p.addCondition(spec)
		if !ok {
			t.Error("poison not applied")
			return
		}
		*now += 100
		spec.Ticks, spec.ForceUpdate = 0, true
		if next, ok := p.addCondition(spec); !ok || next != a || a.Ticks != 0 || a.endTime() != 12000 {
			t.Errorf("renewal: ticks=%d, deadline=%d, expected ticks=0 and deadline=12000", a.Ticks, a.endTime())
		}
		for _, want := range []int32{5, 10} {
			*now += 500
			p.tickConditions(500)
			if got := health - p.health; got != want || !p.HasCondition(conditionPoison, 0) {
				t.Errorf("t=%d: accumulated damage %d, expected %d with active poison", *now, got, want)
			}
		}
		*now = 12100
		p.tickConditions(500)
		if p.HasCondition(conditionPoison, 0) {
			t.Error("poison still active after the original deadline")
		}
	})
}

func TestZeroRegenerationAndOrder(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.health = 20
		p.addCondition(ConditionSpec{Type: conditionRegeneration, Ticks: -1, HealthGain: 1, ManaTicks: 1000})
		p.tickConditions(1)
		if p.health != 21 {
			t.Fatalf("period zero: health %d", p.health)
		}
		spec := ConditionSpec{Type: conditionHaste, ID: 1, Ticks: -1, SpeedDelta: 5}
		p.addCondition(spec)
		spec.SubID, spec.SpeedDelta = 1, 10
		p.addCondition(spec)
		c := cl["Alice"]
		mark := len(c.events())
		speed := p.StepSpeed()
		p.removeConditionSlot(conditionHaste, 1)
		got := only(since(c, mark), "speed")
		if len(got) != 2 || p.StepSpeed() != speed-15 {
			t.Fatalf("end of conditions: %v", got)
		}
		if got[0] != fmt.Sprintf("speed:Alice:%d", speed-5) {
			t.Errorf("end order: %v", got)
		}
	})
}

func TestAttributesApplyMergeEnd(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		setSkill(alice, enums.SKILL_CLUB, 70)
		setSkill(alice, enums.SKILL_SHIELD, 60)
		alice.manaMax = 100
		baseMax := alice.defaultStat(enums.STAT_MAXMANA)

		spec := ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_COMBAT, Ticks: 10000}
		spec.Skills[enums.SKILL_CLUB] = 5
		spec.SkillsPercent[enums.SKILL_SHIELD] = 50
		spec.StatsPercent[enums.STAT_MAXMANA] = 150
		mark := len(cl["Alice"].events())
		alice.addCondition(spec)
		wantEvents(t, "apply", only(since(cl["Alice"], mark), "skills", "stats", "icons"), []string{"skills", "stats", "icons:0"})
		if alice.varSkills[enums.SKILL_CLUB] != 5 || alice.varSkills[enums.SKILL_SHIELD] != -30 {
			t.Errorf("skill deltas: club %d, shield %d", alice.varSkills[enums.SKILL_CLUB], alice.varSkills[enums.SKILL_SHIELD])
		}
		wantMana := int32(float32(baseMax) * (float32(150-100) / 100))
		if alice.varStats[enums.STAT_MAXMANA] != wantMana {
			t.Errorf("maximum mana delta %d, expected %d", alice.varStats[enums.STAT_MAXMANA], wantMana)
		}

		*now += 1000
		spec2 := ConditionSpec{Type: conditionAttributes, ID: enums.CONDITIONID_COMBAT, Ticks: 20000}
		spec2.Skills[enums.SKILL_CLUB] = 8
		mark = len(cl["Alice"].events())
		alice.addCondition(spec2)
		wantEvents(t, "merge", only(since(cl["Alice"], mark), "skills", "stats", "icons"), []string{"skills", "stats", "skills"})
		if alice.varSkills[enums.SKILL_CLUB] != 8 || alice.varSkills[enums.SKILL_SHIELD] != 0 || alice.varStats[enums.STAT_MAXMANA] != 0 {
			t.Errorf("after merge: club %d, shield %d, mana %d", alice.varSkills[enums.SKILL_CLUB], alice.varSkills[enums.SKILL_SHIELD], alice.varStats[enums.STAT_MAXMANA])
		}
		if n := len(alice.conditions); n != 1 {
			t.Fatalf("merge doubled condition: %d", n)
		}

		*now += 20001
		mark = len(cl["Alice"].events())
		alice.tickConditions(500)
		wantEvents(t, "end", only(since(cl["Alice"], mark), "skills", "stats", "icons"), []string{"skills", "icons:0"})
		if alice.varSkills[enums.SKILL_CLUB] != 0 {
			t.Errorf("end did not undo delta: %d", alice.varSkills[enums.SKILL_CLUB])
		}
	})
}

func TestRegenerationGainsAndPhase(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		alice.health, alice.mana = 100, 20
		spec := ConditionSpec{Type: conditionRegeneration, ID: enums.ConditionId(SLOT_RING), Ticks: -1,
			HealthGain: 1, HealthTicks: 3000, ManaGain: 4, ManaTicks: 3000}
		alice.addCondition(spec)
		mark := len(cl["Alice"].events())
		for i := 0; i < 5; i++ {
			*now += 500
			alice.tickConditions(500)
		}
		if alice.health != 100 || alice.mana != 20 {
			t.Errorf("five thinks: health %d, mana %d (no expected gain)", alice.health, alice.mana)
		}
		*now += 500
		alice.tickConditions(500)
		if alice.health != 101 || alice.mana != 24 {
			t.Errorf("sixth think: health %d (101), mana %d (24)", alice.health, alice.mana)
		}
		wantEvents(t, "win", only(since(cl["Alice"], mark), "health", "stats"), []string{"health:Alice:101", "stats", "stats"})

		// Regeneration accumulates in a protection zone and pays once per resource on exit.
		alice.tile.SetFlag(TILESTATE_PROTECTIONZONE)
		for i := 0; i < 8; i++ {
			*now += 500
			alice.tickConditions(500)
		}
		if alice.health != 101 || alice.mana != 24 {
			t.Errorf("in PZ: health %d, mana %d", alice.health, alice.mana)
		}
		alice.tile.ResetFlag(TILESTATE_PROTECTIONZONE)
		*now += 500
		alice.tickConditions(500)
		if alice.health != 102 || alice.mana != 28 {
			t.Errorf("leaving the PZ: health %d (102), mana %d (28): one gain per resource", alice.health, alice.mana)
		}

		*now += 500
		alice.tickConditions(500)
		alice.mana = 20
		spec.ManaGain, spec.ManaTicks, spec.HealthGain = 7, 1000, 0
		alice.addCondition(spec)
		*now += 500
		alice.tickConditions(500)
		if alice.mana != 27 {
			t.Errorf("preserved phase: mana %d, expected 27 (500 ms before merge + 500 after = new period)", alice.mana)
		}
	})
}

func TestRegenerationDefaultsAndGainZeroStillSendsStats(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		now := clockAt(s.g, 10000)
		alice := s.pl("Alice")
		alice.health, alice.mana = alice.healthMax, alice.manaMax
		alice.addCondition(ConditionSpec{Type: conditionRegeneration, ID: enums.CONDITIONID_DEFAULT, Ticks: -1, HealthTicks: 1000, ManaTicks: 1000})
		mark := len(cl["Alice"].events())
		*now += 500
		alice.tickConditions(500)
		if n := len(only(since(cl["Alice"], mark), "stats")); n != 0 {
			t.Fatalf("half-period: %d shipments", n)
		}
		*now += 500
		alice.tickConditions(500)
		if n := len(only(since(cl["Alice"], mark), "stats")); n != 2 {
			t.Errorf("0xA0 of HP and mana every 1000 ms same full and gain 0: %d, expected 2", n)
		}
	})
}

func TestSoulPhaseMergeAndCap(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		now := clockAt(s.g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		alice.soul = 50
		spec := ConditionSpec{Type: conditionSoul, ID: enums.CONDITIONID_DEFAULT, Ticks: 240000, SoulGain: 1, SoulTicks: 120000}
		alice.addCondition(spec)
		*now += 119500
		alice.tickConditions(119500)
		if alice.soul != 50 {
			t.Fatalf("before the period: %d", alice.soul)
		}
		alice.addCondition(spec)
		mark := len(cl["Alice"].events())
		*now += 500
		alice.tickConditions(500)
		if alice.soul != 51 {
			t.Errorf("soul phase: %d, expected 51", alice.soul)
		}
		wantEvents(t, "0xA0", only(since(cl["Alice"], mark), "stats"), []string{"stats"})
		alice.tile.SetFlag(TILESTATE_PROTECTIONZONE)
		*now += 130000
		alice.tickConditions(130000)
		if alice.soul != 51 {
			t.Errorf("PZ: %d", alice.soul)
		}
		alice.tile.ResetFlag(TILESTATE_PROTECTIONZONE)
		alice.soul = alice.soulMax()
		*now += 500
		alice.tickConditions(500)
		if alice.soul != alice.soulMax() {
			t.Errorf("ceiling: %d", alice.soul)
		}
	})
}

func TestOutfitListRestoreAndRNG(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		alice.defaultOutfit = enums.Outfit{LookType: 128}
		alice.currentOutfit = alice.defaultOutfit
		alice.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_COMBAT, SubID: 9, Ticks: 5000})
		if alice.currentOutfit.LookType != 128 {
			t.Error("empty list changed clothing")
		}
		alice.conditions = nil
		none := expectRolls(t, g)
		mark := len(cl["Bob"].events())
		alice.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_COMBAT, Ticks: 5000, Outfits: []enums.Outfit{{LookType: 267}}})
		if alice.currentOutfit.LookType != 267 {
			t.Errorf("one element clothing: %d", alice.currentOutfit.LookType)
		}
		wantEvents(t, "0x8E", only(since(cl["Bob"], mark), "outfit"), []string{"outfit:Alice:267"})
		none()
		alice.conditions = nil
		check := expectRolls(t, g, rs(0, 1, tools.DistroUniform, 1))
		alice.addCondition(ConditionSpec{Type: conditionOutfit, ID: enums.CONDITIONID_COMBAT, Ticks: 5000, Outfits: []enums.Outfit{{LookType: 128}, {LookType: 300}}})
		if alice.currentOutfit.LookType != 300 {
			t.Errorf("U(0,1)=1: %d", alice.currentOutfit.LookType)
		}
		check()
		mark = len(cl["Alice"].events())
		alice.removeConditions(conditionOutfit)
		wantEvents(t, "end", only(since(cl["Alice"], mark), "outfit", "icons"), []string{"outfit:Alice:128", "icons:0"})
	})
}

func TestInvisibleSourcesAndVisibility(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		clockAt(s.g, 10000)
		alice := s.pl("Alice")
		am, bm := len(cl["Alice"].events()), len(cl["Bob"].events())
		// The protocol represents invisibility to other viewers with a zero outfit.
		cur := fmt.Sprintf("outfit:Alice:%d", alice.currentOutfit.LookType)
		alice.addCondition(ConditionSpec{Type: conditionInvisible, ID: enums.CONDITIONID_COMBAT, Ticks: 200000})
		wantEvents(t, "alice", only(since(cl["Alice"], am), "outfit", "icons"), []string{cur, "icons:0"})
		wantEvents(t, "bob", only(since(cl["Bob"], bm), "outfit", "icons"), []string{cur})
		if !alice.IsInvisible() {
			t.Error("IsInvisible")
		}
		bm = len(cl["Bob"].events())
		alice.addCondition(ConditionSpec{Type: conditionInvisible, ID: enums.ConditionId(SLOT_RING), Ticks: -1})
		if n := len(only(since(cl["Bob"], bm), "outfit")); n != 0 {
			t.Errorf("second source referred 0x8E: %d", n)
		}
		bm = len(cl["Bob"].events())
		alice.removeConditions(conditionInvisible)
		if n := len(only(since(cl["Bob"], bm), "outfit")); n != 1 {
			t.Errorf("APPEAR: %d 0x8E shipments, expected 1", n)
		}
		if alice.IsInvisible() {
			t.Error("still invisible")
		}
	})
}

func TestLifeRingEquipRegenerationAndDecay(t *testing.T) {
	s, cl := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4})
	wireActions(s)
	s.scripts.equipItems[2168], s.scripts.equipItems[2205] = true, true
	s.must(func() {
		g := s.g
		now := clockAt(g, 10000)
		alice := s.pl("Alice")
		alice.health, alice.mana = 100, 20
		cl["Alice"].verbose = true
		ring := mustItem(t, g, 2168, 1)
		mark := len(cl["Alice"].events())
		g.AddPlayerItem(alice, ring, true, SLOT_RING)
		wantEvents(t, "ring", only(since(cl["Alice"], mark), "addinv:", "updinv:", "icons", "stats"),
			[]string{"addinv:9:2168", "stats", "updinv:9:2205:1", "icons:0", "stats", "stats"})
		reg := alice.getCondition(conditionRegeneration, enums.ConditionId(SLOT_RING), 0)
		if reg == nil || reg.Ticks != -1 || reg.HealthGain != 1 || reg.HealthTicks != 3000 || reg.ManaGain != 4 || reg.ManaTicks != 3000 {
			t.Fatalf("ring regeneration: %+v", reg)
		}
		mark = len(cl["Alice"].events())
		for i := 0; i < 5; i++ {
			*now += 500
			alice.tickConditions(500)
		}
		if alice.health != 100 || alice.mana != 20 {
			t.Errorf("five think cycles: %d/%d", alice.health, alice.mana)
		}
		*now += 500
		alice.tickConditions(500)
		wantEvents(t, "sixth think cycle", only(since(cl["Alice"], mark), "health", "stats"), []string{"health:Alice:101", "stats", "stats"})
		if alice.health != 101 || alice.mana != 24 {
			t.Errorf("sixth think: %d/%d, expected 101/24", alice.health, alice.mana)
		}
		mark = len(cl["Alice"].events())
		g.RemoveItem(ring, -1)
		if alice.getCondition(conditionRegeneration, enums.ConditionId(SLOT_RING), 0) != nil {
			t.Error("removing the ring should also remove its regeneration condition")
		}
		if n := len(only(since(cl["Alice"], mark), "icons")); n != 1 {
			t.Errorf("0xA2 on withdrawal: %d", n)
		}
	})
}

func TestDrunkWalk(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		am := len(cl["Alice"].events())
		if !g.ApplyCondition(alice.id, ConditionSpec{Type: conditionDrunk, ID: enums.CONDITIONID_DEFAULT, Ticks: 60000}) {
			t.Fatal("ApplyCondition")
		}
		wantEvents(t, "0xA2", only(since(cl["Alice"], am), "icons"), []string{"icons:8"})
		check := expectRolls(t, g, rs(0, 16, tools.DistroUniform, 0), rs(0, 16, tools.DistroUniform, 6))
		bm := len(cl["Bob"].events())
		alice.walkDirs = []position.Direction{position.EAST, position.EAST}
		d, ok := alice.nextStep()
		if !ok || d != position.NORTH {
			t.Errorf("r=0: direction %v", d)
		}
		wantEvents(t, "Hicks", only(since(cl["Bob"], bm), "say:"), []string{fmt.Sprintf("say:Alice:%d:Hicks!@110,105,7", enums.SPEAK_MONSTER_SAY)})
		bm = len(cl["Bob"].events())
		d, _ = alice.nextStep()
		if d != position.EAST || len(only(since(cl["Bob"], bm), "say:")) != 0 {
			t.Errorf("r=6: direction %v, %v", d, only(since(cl["Bob"], bm), "say:"))
		}
		check()
		for r, want := range map[int32]position.Direction{1: position.WEST, 2: position.NORTH, 3: position.SOUTH, 4: position.EAST} {
			c2 := expectRolls(t, g, rs(0, 16, tools.DistroUniform, r))
			alice.walkDirs = []position.Direction{position.NORTH}
			if d, _ := alice.nextStep(); d != want {
				t.Errorf("r=%d: %v, expected %v", r, d, want)
			}
			c2()
		}
		am = len(cl["Alice"].events())
		if !g.RemoveCondition(alice.id, conditionDrunk, 0) {
			t.Fatal("RemoveCondition")
		}
		wantEvents(t, "remove", only(since(cl["Alice"], am), "icons"), []string{"icons:0"})
		am = len(cl["Alice"].events())
		if !g.RemoveCondition(alice.id, conditionDrunk, 0) || len(only(since(cl["Alice"], am), "icons")) != 0 {
			t.Error("second removal should be silent and true")
		}
		if g.RemoveCondition(99999, conditionDrunk, 0) || g.ApplyCondition(99999, ConditionSpec{}) {
			t.Error("missing creature should return false")
		}
	})
}

func TestHasteWithOutfitsOrder(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 10000)
		alice := s.pl("Alice")
		alice.defaultOutfit = enums.Outfit{LookType: 128}
		alice.currentOutfit = alice.defaultOutfit
		base := alice.StepSpeed()
		sp := func(delta int32) string { return fmt.Sprintf("speed:Alice:%d", base+delta) }
		spec := ConditionSpec{Type: conditionHaste, ID: enums.CONDITIONID_COMBAT, Ticks: 33000, SpeedDelta: 40, Outfits: []enums.Outfit{{LookType: 267}}}
		mark := len(cl["Bob"].events())
		alice.addCondition(spec)
		wantEvents(t, "start", only(since(cl["Bob"], mark), "speed:", "outfit:"), []string{sp(40), "outfit:Alice:267"})
		*now += 1000
		spec.SpeedDelta = 60
		mark = len(cl["Bob"].events())
		alice.addCondition(spec)
		wantEvents(t, "merge", only(since(cl["Bob"], mark), "speed:", "outfit:"), []string{"outfit:Alice:267", sp(60)})
		mark = len(cl["Bob"].events())
		*now += 40000
		alice.tickConditions(500)
		wantEvents(t, "end", only(since(cl["Bob"], mark), "speed:", "outfit:"), []string{sp(0), "outfit:Alice:128"})
	})
}

func TestStealthRingVisibilityWithOverlappingInvisibility(t *testing.T) {
	s, cl := ringScenario(t)
	s.must(func() {
		g := s.g
		clockAt(g, 10000)
		alice := s.pl("Alice")
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		cur := fmt.Sprintf("outfit:Alice:%d", alice.currentOutfit.LookType)
		ring := mustItem(t, g, 2165, 1)
		am, bm := len(cl["Alice"].events()), len(cl["Bob"].events())
		g.AddPlayerItem(alice, ring, true, SLOT_RING)
		wantEvents(t, "owner", only(since(cl["Alice"], am), "outfit:", "icons"), []string{cur, "icons:0"})
		wantEvents(t, "observer", only(since(cl["Bob"], bm), "outfit:"), []string{cur})
		if !alice.IsInvisible() || ring.ID != 2202 || ring.Duration() != 600000 {
			t.Errorf("invisible %v, ring %d, duration %d", alice.IsInvisible(), ring.ID, ring.Duration())
		}
		alice.addCondition(ConditionSpec{Type: conditionInvisible, ID: enums.CONDITIONID_COMBAT, Ticks: 200000})
		bm = len(cl["Bob"].events())
		alice.removeConditions2(conditionInvisible, enums.CONDITIONID_COMBAT)
		if !alice.IsInvisible() || len(only(since(cl["Bob"], bm), "outfit:")) != 0 {
			t.Error("spell expiration should not reveal the player while the ring is still active")
		}
		am, bm = len(cl["Alice"].events()), len(cl["Bob"].events())
		g.internalDecayItem(ring)
		wantEvents(t, "restored visibility", only(since(cl["Alice"], am), "reminv:", "outfit:", "icons"), []string{"reminv:9", cur, "icons:0"})
		wantEvents(t, "outfit update for the observer", only(since(cl["Bob"], bm), "outfit:"), []string{cur})
		if alice.IsInvisible() {
			t.Error("the player should be visible again")
		}
	})
}

func TestConditionSpeedSignedBase(t *testing.T) {
	g, _ := newTestGame(t)
	path := filepath.Join(t.TempDir(), "speed.xml")
	for _, tc := range []struct {
		base int32
		want int32
	}{
		{-5, -1},
		{5, 2},
	} {
		xml := fmt.Sprintf(`<monster name="Speed" speed="%d"><health now="20" max="20"/></monster>`, tc.base)
		if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
		var catalog *datapack.Monsters
		catalog, warnings, ok := catalog.LoadMonster(path, "Speed", g.Items, datapack.MonsterOptions{})
		if !ok {
			t.Fatalf("monster speed=%d: %v", tc.base, warnings)
		}
		formula := ConditionSpec{Type: conditionHaste, Ticks: 1000, MinA: .25, MaxA: .25}
		explicit := formula
		explicit.SpeedDelta = 7
		for _, test := range []struct {
			spec ConditionSpec
			want int32
		}{{formula, tc.want}, {explicit, 7}} {
			c := g.newMonster(catalog.Get("Speed"))
			spec := test.spec
			for _, renewal := range []bool{false, true} {
				spec.Ticks += 1000
				a, ok := c.addCondition(spec)
				if !ok || a.SpeedDelta != test.want || c.varSpeed != test.want {
					t.Fatalf("%d and delta requested %d, renewal=%v: delta=%d, expected %d", tc.base, spec.SpeedDelta, renewal, c.varSpeed, test.want)
				}
			}
		}
	}
}

func TestScriptConditionAndDispelWithoutCaster(t *testing.T) {
	e := stateScenario(t, "", time.Unix(1, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		haste := ConditionSpec{ID: enums.CONDITIONID_COMBAT, Type: conditionHaste, Ticks: 5000}
		params := CombatParams{Conditions: []ConditionSpec{haste}}
		if !g.CombatCondition(0, alice.ID(), params) || !alice.HasCondition(conditionHaste, 0) ||
			!g.CombatAreaCondition(0, bob.Position(), nil, params) || !bob.HasCondition(conditionHaste, 0) {
			t.Error("condition application without caster failed")
			return
		}
		haste.ID = enums.CONDITIONID_RING
		bob.addCondition(haste)
		if !g.CombatAreaDispel(0, bob.Position(), nil, CombatParams{Dispel: conditionHaste}) ||
			bob.getCondition(conditionHaste, enums.CONDITIONID_COMBAT, 0) != nil ||
			bob.getCondition(conditionHaste, enums.CONDITIONID_RING, 0) == nil {
			t.Error("dispel should remove the combat condition and preserve the equipment in the open world")
		}
		g.PlayerInviteToParty(alice.ID(), bob.ID())
		g.PlayerJoinParty(bob.ID(), alice.ID())
		mustEq(t, "member before leader", alice.PartyMembers(), []*Player{bob, alice})
	})
}

// Permanent conditions ignore the old deadline for visibility. Merging still reads the raw deadline.
func TestFiniteGhostMergedToPermanent(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		g.Status = NewStatusBoard()
		start := g.now()
		const duration int32 = 10
		spec := ConditionSpec{Type: conditionGamemaster, Ticks: duration}
		a, ok := alice.addCondition(spec)
		if !ok || a.end != start+int64(duration) {
			t.Fatalf("fixture: condition %v, success=%v", a, ok)
		}
		e.vs.now = start + 1
		spec.Ticks = -1
		merged, ok := alice.addCondition(spec)
		if !ok || merged != a || a.Ticks != -1 {
			t.Fatalf("fixture: condition didn't merge: %v, %v", merged, ok)
		}
		if a.end != start+int64(duration) {
			t.Errorf("the merge preserves the raw field of the end (updateCondition o les): %d, expected %d", a.end, start+int64(duration))
		}
		if a.endTime() != 0 {
			t.Errorf("getEndTime for a permanent condition should return 0: %d", a.endTime())
		}
		entry := func() PlayerInfo {
			for _, v := range g.Status.Players() {
				if v.Name == "Alice" {
					return v
				}
			}
			t.Fatal("Alice missing from published players")
			return PlayerInfo{}
		}
		if got := entry(); !got.Ghost || got.GhostUntil != 0 {
			t.Errorf("the merge republishes the view as a non-term ghost: %+v", got)
		}
		zero := spec
		zero.Ticks = 0
		alice.addCondition(zero)
		if a.Ticks != -1 {
			t.Errorf("deadline merge 0 reads the raw end (end > now) and refuses: ticks=%d", a.Ticks)
		}
		e.vs.now = start + int64(duration) + 1
		if !alice.IsGhost() {
			t.Error("IsGhost after old deadline: false, C++ getEndTime()==0 for ticks==-1")
		}
		if !alice.HasCondition(conditionGamemaster, 0) {
			t.Error("HasCondition after the ancient end: the condition is permanent")
		}
		if got := entry(); !got.IsGhostAt(g.now()) {
			t.Errorf("status after old deadline: visible (snapshot %+v)", got)
		}
		spec.Ticks = 5
		alice.addCondition(spec)
		if a.Ticks != -1 || !alice.IsGhost() {
			t.Errorf("the permanent finite-term refusal: ticks=%d isGhost=%t", a.Ticks, alice.IsGhost())
		}
	})
}

func TestCancelInvisibilityStealthRing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		worldType WorldType
		roll      int32
		breakRing bool
	}{
		{"open", WORLDTYPE_OPEN, 0, false},
		{"hardcore roll 26", WORLDTYPE_HARDCORE, 26, false},
		{"hardcore roll 25", WORLDTYPE_HARDCORE, 25, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := ringScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				clockAt(g, 10000)
				g.SetWorldType(tc.worldType)
				ring := mustItem(t, g, 2165, 1)
				g.AddPlayerItem(alice, ring, true, SLOT_RING)
				equipped := alice.getCondition(conditionInvisible, enums.CONDITIONID_RING, 0)
				if ring.ID != 2202 || alice.InventoryItem(SLOT_RING) != ring || equipped == nil || equipped.Ticks != -1 {
					t.Error("fixture without the invisibility of the equipped stealth ring")
					return
				}
				if _, ok := alice.addCondition(ConditionSpec{
					Type: conditionInvisible, ID: enums.CONDITIONID_COMBAT, Ticks: 20000,
				}); !ok {
					t.Error("fixture without combat invisibility")
					return
				}

				params := NewCombatParams()
				params.Impact, params.Dispel = uint8(enums.MAGIC_EFFECT_WRAPS_BLUE), conditionInvisible
				area := NewCombatArea([][]uint32{
					{0, 0, 1, 1, 1, 0, 0},
					{0, 1, 1, 1, 1, 1, 0},
					{1, 1, 1, 1, 1, 1, 1},
					{1, 1, 1, 3, 1, 1, 1},
					{1, 1, 1, 1, 1, 1, 1},
					{0, 1, 1, 1, 1, 1, 0},
					{0, 0, 1, 1, 1, 0, 0},
				}, nil)
				var rolls []rollStep
				if tc.worldType == WORLDTYPE_HARDCORE {
					rolls = append(rolls, rs(1, 100, tools.DistroUniform, tc.roll))
				}
				check := expectRolls(t, g, rolls...)
				if !g.DoCombat(bob.id, &Combat{Params: params, Area: area}, CombatVariant{
					Kind: VARIANT_POSITION, Pos: bob.Position(),
				}) {
					t.Error("DoCombat refused the ina exana area")
				}
				check()

				if alice.getCondition(conditionInvisible, enums.CONDITIONID_COMBAT, 0) != nil {
					t.Error("dissipation should remove combat invisibility")
				}
				slot := alice.getCondition(conditionInvisible, enums.CONDITIONID_RING, 0)
				if tc.breakRing {
					if !ring.IsRemoved() || alice.InventoryItem(SLOT_RING) != nil || slot != nil || alice.IsInvisible() {
						t.Error("break must remove the ring and dissipate its invisibility via DeEquip")
					}
				} else if ring.IsRemoved() || alice.InventoryItem(SLOT_RING) != ring || slot != equipped || !alice.IsInvisible() {
					t.Error("the ring and the same slot condition must remain active")
				}
			})
		})
	}
}

func TestLightHealingPendingAction(t *testing.T) {
	for _, tc := range []struct {
		name      string
		delay     int64
		wantTicks int32
		wantEnd   int64
		removeNow bool
	}{
		{"no pending action", 0, 0, 0, true},
		{"round to think interval", 1250, 1000, 11000, false},
		{"zero ticks keep old deadline", 250, 0, 14000, false},
		{"uint32 delay wraps signed", 1<<31 + 1000, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
			s.must(func() {
				g, alice := s.g, s.pl("Alice")
				now := clockAt(g, 10000)
				alice.health = 100
				alice.nextAction = *now + tc.delay
				baseSpeed := alice.StepSpeed()
				if _, ok := alice.addCondition(ConditionSpec{
					Type: conditionParalyze, ID: enums.CONDITIONID_COMBAT, Ticks: 4000, SpeedDelta: -80,
				}); !ok || alice.StepSpeed() != baseSpeed-80 {
					t.Error("fixture without effective paralysis")
					return
				}
				paralyze := alice.getCondition(conditionParalyze, enums.CONDITIONID_COMBAT, 0)

				params := NewCombatParams()
				params.Type, params.Aggressive = enums.COMBAT_HEALING, false
				params.Dispel, params.Impact = conditionParalyze, uint8(enums.MAGIC_EFFECT_WRAPS_BLUE)
				combat := &Combat{Params: params, Formula: CombatFormula{Type: FORMULA_VALUE, MinB: 20, MaxB: 20}}
				if !g.DoCombat(alice.id, combat, CombatVariant{Kind: VARIANT_NUMBER, Number: alice.id}) || alice.health != 120 {
					t.Errorf("unapplied cure: health=%d, either 120", alice.health)
				}
				if tc.removeNow {
					if alice.HasCondition(conditionParalyze, 0) || alice.StepSpeed() != baseSpeed {
						t.Error("the dispel should remove paralysis and restore speed at the time")
					}
					return
				}
				if alice.getCondition(conditionParalyze, enums.CONDITIONID_COMBAT, 0) != paralyze ||
					paralyze.Ticks != tc.wantTicks || paralyze.end != tc.wantEnd || alice.StepSpeed() != baseSpeed-80 {
					t.Errorf("post-curing paralysis: ticks=%d term=%d speed=%d, either %d/%d/%d",
						paralyze.Ticks, paralyze.end, alice.StepSpeed(), tc.wantTicks, tc.wantEnd, baseSpeed-80)
					return
				}
				*now = tc.wantEnd
				alice.tickConditions(500)
				if !alice.HasCondition(conditionParalyze, 0) {
					t.Error("the paralysis is still valid at the time of the deadline")
				}
				*now += 500
				alice.tickConditions(500)
				if alice.HasCondition(conditionParalyze, 0) || alice.StepSpeed() != baseSpeed {
					t.Error("think after the deadline should remove paralysis and restore speed")
				}
			})
		})
	}
}

func TestConditionSuppressionMask(t *testing.T) {
	c := Creature{conditionSuppressions: conditionHaste}
	composite := conditionFire | conditionHaste
	c.conditions = []*activeCondition{
		{ConditionSpec: ConditionSpec{Type: composite}},
		{ConditionSpec: ConditionSpec{Type: conditionHaste}},
		{ConditionSpec: ConditionSpec{Type: 0}},
	}
	if !c.hasCondition(composite, 0, false) || c.hasCondition(conditionHaste, 0, false) || c.hasCondition(0, 0, false) {
		t.Error("partial suppression should preserve compound mask, suppress Haste and treat zero as a subset")
	}
	c.conditionSuppressions = composite
	if c.hasCondition(composite, 0, false) {
		t.Error("complete suppression should hide the compound mask")
	}
	c.conditionSuppressions = 0
	if !c.hasCondition(conditionHaste, 0, false) {
		t.Error("Haste should reappear when withdrawing deletion")
	}
}

func TestAttributeUpdatesCast(t *testing.T) {
	g := NewGame(nil, nil)
	p, other := g.newPlayer("Alice", nil), g.newPlayer("Bob", nil)
	var updates []string
	client := func(name string) *castUpdatesClient {
		return &castUpdatesClient{recClient: &recClient{}, name: name, updates: &updates}
	}
	p.client, other.client = client("dono"), client("outro")
	p.cast.viewers = []*castViewer{{client: client("viewer1")}, {client: client("viewer2")}}
	other.cast.viewers = []*castViewer{{client: client("viewer de outro cast")}}
	a := ConditionSpec{Type: conditionAttributes, Ticks: 1000}
	p.addCondition(a)
	p.removeConditions(conditionAttributes)
	wantEvents(t, "zero deltas", updates, nil)
	a.Skills[enums.SKILL_FIST], a.Skills[enums.SKILL_SWORD] = 1, 2
	a.Stats[enums.STAT_MAXMANA], a.Stats[enums.STAT_MAGICLEVEL] = 3, 4
	want := []string{"dono:skills", "viewer1:skills", "viewer2:skills", "dono:stats", "viewer1:stats", "viewer2:stats"}
	p.addCondition(a)
	wantEvents(t, "application", updates, want)
	updates = nil
	p.removeConditions(conditionAttributes)
	wantEvents(t, "reversal", updates, want)
	updates, p.client = nil, nil
	p.addCondition(a)
	wantEvents(t, "owner disconnected", updates, nil)
}

func TestInvisibilityUntilConditionRemoval(t *testing.T) {
	for _, tc := range []struct {
		name  string
		subID uint32
	}{
		{"default sub-ID", 0},
		{"custom sub-ID", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.must(func() {
				g := s.g
				now := int64(10_000)
				g.Now = func() int64 { return now }
				typ := &datapack.MonsterType{Health: 30, HealthMax: 30}
				observer := placeMonsterFromType(t, g, typ, pos(109, 105, 7))
				target := placeMonsterFromType(t, g, typ, pos(110, 105, 7))
				check := func(stage string, invisible bool) {
					if got, seen := target.IsInvisible(), observer.CanSeeCreature(target); got != invisible || seen == invisible {
						t.Errorf("%s: invisible=%t, visible to observer=%t, want %t/%t", stage, got, seen, invisible, !invisible)
					}
				}
				check("before condition", false)
				const duration = 500
				if _, ok := target.addCondition(ConditionSpec{Type: conditionInvisible, SubID: tc.subID, Ticks: duration}); !ok {
					t.Error("could not apply invisibility")
					return
				}
				check("before expiry", true)
				now += duration + 1
				check("expired before tick", true)
				target.tickConditions(duration + 1)
				check("after removal", false)
			})
		})
	}
}

func TestHuntingStaminaAndSummonExperience(t *testing.T) {
	e := stateScenario(t, "huntingDuration = 1200\nrateStaminaLoss = 2\nrateExperience = 1\nrateStaminaAboveNormal = 1\n", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		typ := &datapack.MonsterType{Health: 20, HealthMax: 20, Experience: 10}
		kill := func(master *Creature) {
			monster := g.newMonster(typ)
			monster.setMaster(master)
			if !g.placeNewMonster(monster, pos(109, 105, 7), false, false, false) {
				t.Error("monster placement failed")
				return
			}
			monster.addDamagePoints(&alice.Creature, 20)
			monster.lastHitID, monster.health = alice.id, 0
			if !g.creatureOnDeath(monster) {
				t.Error("monster's death failed")
			}
		}
		tick := func(ms int64) {
			e.vs.advance(ms)
			alice.tickConditions(uint32(ms))
		}
		stamina, xp := alice.stamina, alice.experience
		kill(&bob.Creature)
		if alice.experience != xp || alice.HasCondition(conditionHunting, 0) {
			t.Error("invocation of a player must not give experience or start hunting")
		}
		kill(nil)
		if alice.experience <= xp || !alice.HasCondition(conditionHunting, 0) {
			t.Error("common monster must give experience and start hunting")
		}
		tick(500)
		if alice.stamina != stamina-1000 {
			t.Errorf("stamina after 500 ms of hunting: %d, expected %d", alice.stamina, stamina-1000)
		}
		kill(nil)
		tick(1000)
		if !alice.HasCondition(conditionHunting, 0) || alice.stamina != stamina-3000 {
			t.Error("another kill should renew the hunt timer")
		}
		tick(500)
		if alice.HasCondition(conditionHunting, 0) || alice.stamina != stamina-4000 {
			t.Error("the tics that contain the condition should still consume stamina")
		}
		tick(500)
		if alice.stamina != stamina-4000 {
			t.Error("after overcoming the condition, consumption should stop")
		}
	})
}

func TestBattleConditionSubID(t *testing.T) {
	s, _, _, house, _ := newHouseScenario(t, "useFragHandler = true\n")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		house.owner = alice.guid
		bed := placeItem(t, g, pos(111, 106, 7), 1756)
		if !g.canUseBed(bed, alice) {
			t.Fatal("control bed not available")
		}
		if _, applied := alice.addCondition(ConditionSpec{
			Type: conditionInFight, ID: enums.CONDITIONID_DEFAULT, SubID: 7, Ticks: 5000,
		}); !applied {
			t.Fatal("did not apply the condition of battle")
		}
		if g.canUseBed(bed, alice) {
			t.Error("bed released with battle of subID 7")
		}
		entry := deathEntry{last: true, justify: true}
		if !alice.onKilledCreature(&bob.Creature, &entry) || !entry.unjustified || !alice.pzLocked {
			t.Errorf("an unjustified kill ignored the fight state: frag=%t pzLocked=%t", entry.unjustified, alice.pzLocked)
		}
	})
}
