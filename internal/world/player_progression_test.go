// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
)

func TestPlayerPromotionAndConditionLimits(t *testing.T) {
	s, _ := combatScenario(t, "premiumForPromotion=true\nfreePremium=false\nmaxMessageBuffer=4\n", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		p.premiumDays = 1
		p.SetPromotionLevel(1)
		if p.VocationID() != 8 {
			t.Error("fixture did not apply the promotion")
		}
		p.premiumDays = 0
		p.SetPromotionLevel(0)
		if p.IsPremium() || p.VocationID() != 4 || p.PromotionLevel() != 0 {
			t.Error("demotion without premium failed")
		}
		p.SetPromotionLevel(1)
		p.SetPromotionLevel(0)
		if p.VocationID() != 4 || p.PromotionLevel() != 0 {
			t.Error("demotion of the basic vocation failed")
		}

		p.Feed(-1)
		if p.Food() != 0 {
			t.Error("negative food altered regeneration")
		}
		p.Feed(2)
		if p.Food() != 6 {
			t.Errorf("normal food lasted %d seconds", p.Food())
		}
		p.Feed(math.MaxInt32)
		if p.Food() != math.MaxInt32/1000 {
			t.Errorf("Regeneration Time Not Saturated: %d", p.Food())
		}
		p.messageBuffer = 4
		s.g.muteCount[p.guid] = math.MaxUint32
		p.removeMessageBuffer()
		seconds, _ := p.isMuted(0, enums.SPEAK_SAY)
		if seconds != math.MaxInt32/1000 || s.g.muteCount[p.guid] != math.MaxUint32 {
			t.Errorf("Mute off limits: duration=%d, count=%d", seconds, s.g.muteCount[p.guid])
		}
	})
}

func TestUnlearnInstantSpell(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		p := e.s.pl("Alice")
		p.rec.Spells = []string{"fOoD", "Food", "Berserk", "Food"}
		p.UnlearnInstantSpell("Food")
		want := []string{"fOoD", "Berserk", "Food"}
		if got := p.toRecord().Spells; !slices.Equal(got, want) {
			t.Fatalf("Saved list=%q, expected %q", got, want)
		}
		p.UnlearnInstantSpell("Food")
		p.UnlearnInstantSpell("Food")
		if got := p.rec.Spells; !slices.Equal(got, []string{"fOoD", "Berserk"}) || !p.LearnedSpell("FOOD") {
			t.Fatalf("variant spelling=%q, should still count in query", got)
		}
		withFlag(p, enums.PlayerFlag_CannotUseSpells)
		p.UnlearnInstantSpell("Berserk")
		if !slices.Contains(p.rec.Spells, "Berserk") {
			t.Fatal("CannotUseSpells lets you unlearn")
		}
	})
}

func TestRemoveOutfit(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		o := g.Outfits.ForSex(1 - p.sex%2)[0]
		p.outfits[o.OutfitID] = *o
		stored := p.outfits[o.OutfitID]
		stored.Addons = 3
		p.outfits[o.OutfitID] = stored
		client := e.cl["Alice"]
		start := mark(client)

		mustEq(t, "limpar addon por lookType", p.RemoveOutfitByLookType(o.LookType, 1), true)
		mustEq(t, "outfit keeps the other addon", p.outfits[o.OutfitID].Addons, uint16(2))
		mustEq(t, "mask 0x1FF is not a sentinel", p.RemoveOutfit(o.OutfitID, 0x1FF), true)
		got, exists := p.outfits[o.OutfitID]
		if !exists || got.Addons != 0 {
			t.Fatalf("0x1FF mask should keep outfit without addons: %v, %v", exists, got.Addons)
		}
		mustEq(t, "remover por ID", p.RemoveOutfit(o.OutfitID, 0xFF), true)
		mustEq(t, "missing ID", p.RemoveOutfit(o.OutfitID, 0xFF), false)
		mustEq(t, "lookType inexistente", p.RemoveOutfitByLookType(^uint32(0), 0xFF), false)
		mustEq(t, "events after removal", len(since(client, start)), 0)
	})
}

func TestPlayerAdvancement(t *testing.T) {
	e := stateScenario(t, "displaySkillLevelOnAdvance = true\n", time.Unix(10, 0))
	e.s.must(func() {
		p, client := e.s.pl("Alice"), e.cl["Alice"]
		client.verbose = true
		start := mark(client)
		p.SetCapacity(47.125)
		mustEq(t, "fractional capacity on save", p.toRecord().Cap, 47.125)
		mustEq(t, "invalid pseudo-skill", p.SetSkillLevel(enums.SKILL__MAGLEVEL, 9), false)
		mustEq(t, "invalid negative skill", p.SetSkillLevel(enums.Skills(-1), 9), false)
		mustEq(t, "events after capacity and an invalid skill", len(since(client, start)), 0)

		e.h.advanceProbe = func(*Player) string {
			return fmt.Sprint(since(client, start))
		}
		p.skills[enums.SKILL_SWORD] = [3]uint32{60, 500, 30}
		want := "text:0x16:You advanced in sword fighting [60]."
		mustEq(t, "same skill level", p.SetSkillLevel(enums.SKILL_SWORD, 60), true)
		mustEq(t, "skill e progresso", p.skills[enums.SKILL_SWORD], [3]uint32{60, 0, 0})
		wantEvents(t, "skill sent after text", since(client, start), []string{want, "skills"})
		wantEvents(t, "the skill callback sees only text", e.h.calls, []string{"advance:Alice:2:60>60:[" + want + "]"})

		start = mark(client)
		e.h.calls = nil
		p.magLevel, p.manaSpent, p.magLevelPct = 10, 123, 40
		p.SetMagicLevel(1<<32 + 6)
		mustEq(t, "magic level uint32", p.magLevel, uint32(6))
		mustEq(t, "mana gasta zerada", p.manaSpent, uint64(0))
		mustEq(t, "magic percent at zero", p.magLevelPct, int32(0))
		want = "text:0x16:You advanced to magic level 6."
		wantEvents(t, "spell sent after text", since(client, start), []string{want, "stats"})
		wantEvents(t, "the spell callback sees only text", e.h.calls, []string{"advance:Alice:7:10>6:[" + want + "]"})
	})
}

func TestPlayerBaseAndModifiedAttributes(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		modifier             int32
		wantSkill            uint32
		wantHealth, wantMana int32
		wantSoul             int32
	}{
		{"bonus", 4, 10, 12, 9, 7},
		{"penalty", -9, 0, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Player{}
			p.player = p
			p.healthMax, p.manaMax, p.soul = 8, 5, 3
			skill := enums.SKILL_LAST
			p.skills[skill][SKILL_LEVEL], p.varSkills[skill] = 6, tc.modifier
			for _, stat := range []enums.Stats{enums.STAT_MAXHEALTH, enums.STAT_MAXMANA, enums.STAT_SOUL} {
				p.varStats[stat] = tc.modifier
			}
			if got, ok := p.SkillLevel(uint32(skill)); !ok || got != 6 {
				t.Errorf("base skill = %d, %t; want 6, true", got, ok)
			}
			if got, ok := p.SkillLevelWithModifiers(uint32(skill)); !ok || got != tc.wantSkill {
				t.Errorf("effective skill = %d, %t; want %d, true", got, ok, tc.wantSkill)
			}
			if _, ok := p.SkillLevelWithModifiers(uint32(skill) + 1); ok {
				t.Error("invalid skill was accepted")
			}
			if p.BaseMaxHealth() != 8 || p.BaseMaxMana() != 5 || p.BaseSoul() != 3 {
				t.Error("modifiers or clamping changed the base attributes")
			}
			if p.MaxHealth() != tc.wantHealth || p.MaxMana() != tc.wantMana || p.Soul() != tc.wantSoul {
				t.Errorf("effective health/mana/soul = %d/%d/%d; want %d/%d/%d", p.MaxHealth(), p.MaxMana(), p.Soul(), tc.wantHealth, tc.wantMana, tc.wantSoul)
			}
		})
	}
	c := Creature{healthMax: 8, manaMax: 5}
	if c.BaseMaxHealth() != c.MaxHealth() || c.BaseMaxMana() != c.MaxMana() {
		t.Error("non-player base stats differ from its effective stats")
	}
}

func TestAddingSkillLevelsPreservesExperience(t *testing.T) {
	s, _, _ := apiScenario(t, "", "Alice", "Bob")
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		current := expForLevel(21) + 50
		bob.level, bob.experience = 20, current
		if !g.TalkFunction("addSkill", &alice.Creature, "/addskill", "Bob, level, 1") {
			t.Fatal("the command should be consumed")
		}
		if bob.level != 20 || bob.experience != current {
			t.Errorf("status changed: level=%d XP=%d, expected level 20 and %d XP", bob.level, bob.experience, current)
		}
	})
}
