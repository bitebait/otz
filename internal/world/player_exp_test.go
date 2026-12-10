// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
)

func TestPlayerExperienceAndSkills(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.varSkills[enums.SKILL_SWORD], p.varStats[enums.STAT_MAGICLEVEL] = 9, 9
		p.skills[enums.SKILL_SWORD][SKILL_LEVEL], p.magLevel = 10, 10
		s.g.TalkFunction("addSkill", &p.Creature, "/addskill", "Alice,sword,2")
		s.g.TalkFunction("addSkill", &p.Creature, "/addskill", "Alice,magic,2")
		if p.skills[enums.SKILL_SWORD][SKILL_LEVEL] != 12 || p.magLevel != 12 {
			t.Error("temporary bonuses have entered the permanent progression")
		}
		s.g.TalkFunction("addSkill", &p.Creature, "/addskill", "Alice,sword,4294967295")
		s.g.TalkFunction("addSkill", &p.Creature, "/addskill", "Alice,magic,4294967295")
		if p.skills[enums.SKILL_SWORD][SKILL_LEVEL] != math.MaxUint32 || p.magLevel != math.MaxUint32 {
			t.Error("levels of skill and magic have not saturated")
		}
		p.level, p.experience = 20, 10
		p.addExperience(1)
		if p.levelPct != 0 {
			t.Errorf("XP below level produced %d %%", p.levelPct)
		}
		p.level, p.experience = maxExperienceLevel-1, expForLevel(maxExperienceLevel-1)
		s.g.TalkFunction("addSkill", &p.Creature, "/addskill", "Alice,level,4294967295")
		if p.level != maxExperienceLevel || p.experience != expForLevel(maxExperienceLevel) {
			t.Errorf("/addskill on ceiling: level=%d, XP=%d", p.level, p.experience)
		}
		p.level, p.experience = maxExperienceLevel-1, expForLevel(maxExperienceLevel-1)
		p.health, p.healthMax, p.mana, p.manaMax = math.MaxInt32, math.MaxInt32, math.MaxInt32, math.MaxInt32
		p.addExperience(math.MaxUint64)
		if p.level != maxExperienceLevel || p.experience != math.MaxUint64 || p.levelPct != 0 ||
			p.healthMax != math.MaxInt32 || p.health != math.MaxInt32 || p.manaMax != math.MaxInt32 || p.mana != math.MaxInt32 {
			t.Errorf("progression out of bounds: level=%d, XP=%d, life=%d / %d, mana=%d / %d", p.level, p.experience, p.health, p.healthMax, p.mana, p.manaMax)
		}
	})
}

func TestRemoveExperienceFloors(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		bob := s.pl("Bob")
		cl["Bob"].verbose = true
		bob.level, bob.experience = 3, 200
		bob.healthMax, bob.manaMax, bob.capacity = 10, 5, 1
		am := len(cl["Bob"].events())
		bob.removeExperience(300, false)
		if bob.experience != 0 || bob.level != 1 || bob.healthMax != 0 || bob.manaMax != 0 || bob.capacity != 0 {
			t.Errorf("exp %d, %d level, tops %d / %d, cap %v", bob.experience, bob.level, bob.healthMax, bob.manaMax, bob.capacity)
		}
		wantEvents(t, "downgrade", only(since(cl["Bob"], am), "text:"), []string{"text:0x16:You were downgraded from Level 3 to Level 1."})
		am = len(cl["Bob"].events())
		if rv := s.g.internalRemoveItem(nil, -1); rv != enums.RET_NOTPOSSIBLE || len(since(cl["Bob"], am)) != 0 {
			t.Errorf("nil removal: %d %v", rv, since(cl["Bob"], am))
		}
	})
}

func TestGainExperienceSoulCondition(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		alice := s.pl("Alice")
		alice.gainExperienceSoul(float64(alice.level) - 1)
		if alice.getCondition(conditionSoul, enums.CONDITIONID_DEFAULT, 0) != nil {
			t.Error("lower gain than the level does not create SOUL")
		}
		alice.gainExperienceSoul(float64(alice.level))
		a := alice.getCondition(conditionSoul, enums.CONDITIONID_DEFAULT, 0)
		if a == nil || a.Ticks != 240000 || a.SoulGain != alice.vocation.GainAmount[2] || a.SoulTicks != alice.vocation.GainTicks[2]*1000 {
			t.Errorf("SOUL of experience gain: %+v", a)
		}
	})
}

func TestPercentLevelCutsQuotientTo32Bits(t *testing.T) {
	if got := percentLevel(88920-83400, 98800-83400); got != 35 {
		t.Errorf("5520 / 15400: %d, expected 35", got)
	}
	if got := percentLevel(1<<32+50, 100); got != 50 {
		t.Errorf("2 quotient ^ 32 + 50: %d, expected 50 (uint 32 _t from C++)", got)
	}
	if got := percentLevel(7, 0); got != 0 {
		t.Errorf("No next level: %d", got)
	}
}

func TestStaminaExperienceMultiplier(t *testing.T) {
	cfg := "freePremium = false\nrateExperience = 1\nrateStaminaAboveNormal = 1.5\nrateStaminaUnderNormal = 0.5\n" +
		"staminaRatingLimitTop = 2460\nstaminaRatingLimitBottom = 840\nstaminaLootLimit = 0\n"
	for _, tc := range []struct {
		name        string
		premiumOnly bool
		premium     bool
		bonus       bool
	}{
		{"bonus for everyone, without premium", false, false, true},
		{"exclusive bonus, without premium", true, false, false},
		{"exclusive bonus, with premium", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, cfg+"staminaThresholdOnlyPremium = "+strconv.FormatBool(tc.premiumOnly)+"\n", time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				alice.premiumDays = 0
				if tc.premium {
					alice.premiumDays = 10
				}
				if alice.IsPremium() != tc.premium {
					t.Fatalf("premium fixture: %v, expected %v", alice.IsPremium(), tc.premium)
				}
				gain := func(minutes uint64) uint64 {
					alice.stamina = minutes * STAMINA_MULTIPLIER
					got, _ := staminaKill(t, g, alice, e.s.ids.container)
					return got
				}
				base := gain(1500)
				if base == 0 || base%2 != 0 {
					t.Fatalf("base experience %d (needs an even, positive value)", base)
				}
				above := base
				if tc.bonus {
					above = base + base/2
				}
				for _, step := range []struct {
					minutes uint64
					want    uint64
					what    string
				}{
					{2460, above, "at the upper bound (inclusive)"}, {2459, base, "just below the upper bound"},
					{840, base, "at the lower bound (< does not count)"}, {839, base / 2, "below the lower bound"},
					{1, base / 2, "one minute"}, {0, 0, "no stamina"},
				} {
					if got := gain(step.minutes); got != step.want {
						t.Errorf("%d min (%s): %d experience, expected %d", step.minutes, step.what, got, step.want)
					}
				}
			})
		})
	}
}

func TestExperiencePacketOrder(t *testing.T) {
	s, clients := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	s.must(func() {
		g, leader, member := s.g, s.pl("Alice"), s.pl("Bob")
		g.PlayerInviteToParty(leader.id, member.id)
		g.PlayerJoinParty(member.id, leader.id)
		leader.partyActivity(1)
		member.partyActivity(1)
		g.PlayerSharePartyExperience(leader.id, true)
		if leader.party == nil || !leader.party.active || !leader.party.enabled {
			t.Fatal("The probe requires XP shared active before the advance")
		}

		start := mark(clients["Bob"])
		leader.addExperience(expForLevel(31) - leader.experience)
		if leader.level != 31 || !leader.party.active || leader.party.enabled {
			t.Fatal("the advance should make the 20 level member ineligible")
		}
		if want := leader.vocation.BaseSpeed + 2*(leader.level-1); leader.baseSpeed != want {
			t.Fatalf("base speed after advancement=%d, expected %d", leader.baseSpeed, want)
		}
		wantEvents(t, "event order received by the party member",
			only(since(clients["Bob"], start), "speed:Alice:", "health:Alice:", "shield"),
			[]string{fmt.Sprintf("speed:Alice:%d", leader.StepSpeed()), fmt.Sprintf("health:Alice:%d", leader.Health()), "shield", "shield"})
	})
}

func TestSkillAdvanceRatesAndLevelUp(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		setSkill(alice, enums.SKILL_SWORD, 10)
		alice.skillRates[enums.SKILL_SWORD] = 2.0
		alice.addSkillAdvance(enums.SKILL_SWORD, 1)
		if got := alice.skills[enums.SKILL_SWORD][SKILL_TRIES]; got != 6 {
			t.Errorf("%d attempts, expected 6", got)
		}
		alice.skillRates[enums.SKILL_SWORD] = 1.0
		alice.skills[enums.SKILL_SWORD][SKILL_TRIES] = 48
		mark := len(cl["Alice"].events())
		alice.addSkillAdvance(enums.SKILL_SWORD, 1)
		if alice.skills[enums.SKILL_SWORD][SKILL_LEVEL] != 11 || alice.skills[enums.SKILL_SWORD][SKILL_TRIES] != 1 {
			t.Errorf("%d level, %d attempts; expected 11 and 1", alice.skills[enums.SKILL_SWORD][SKILL_LEVEL], alice.skills[enums.SKILL_SWORD][SKILL_TRIES])
		}
		wantEvents(t, "advance", only(since(cl["Alice"], mark), "text:", "skills"), []string{"text:0x16:You advanced in sword fighting.", "skills"})
		alice.manaSpent = 0
		alice.skillRates[enums.SKILL__MAGLEVEL] = 2.0
		alice.addCombatManaSpent(10)
		if alice.manaSpent != 60 {
			t.Errorf("manaSpent %d, expected 60", alice.manaSpent)
		}
	})
}
