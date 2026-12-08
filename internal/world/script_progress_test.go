// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
)

func TestScriptProgressUsesRequestedRates(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		p.health, p.mana = 10, 10
		g.CreatureAddHealth(&p.Creature, 5, enums.MAGIC_EFFECT_NONE, enums.COLOR_NONE, false)
		g.CreatureAddMana(&p.Creature, 5, false)
		if p.health != 15 || p.mana != 15 {
			t.Errorf("script healing: life=%d mana=%d", p.health, p.mana)
		}
		start := p.SpentMana()
		p.AddSpentMana(2, false)
		p.SetRate(uint32(enums.SKILL__MAGLEVEL), 2)
		p.AddSpentMana(2, true)
		if got := p.SpentMana() - start; got != 14 {
			t.Errorf("mana spends: %d, expected 2 + 2 × 2 × 3", got)
		}
		sword := uint32(enums.SKILL_SWORD)
		tries, _ := p.SkillTries(sword)
		p.AddSkillTry(sword, 2, false)
		p.SetRate(sword, 2)
		p.AddSkillTry(sword, 2, true)
		if got, _ := p.SkillTries(sword); got != tries+14 {
			t.Errorf("Attempts: %d, expected %d", got, tries+14)
		}
		exp := p.Experience()
		if !p.AddExperienceFromScript(10) || p.Experience() != exp+10 ||
			!p.AddExperienceFromScript(-10) || p.Experience() != exp {
			t.Error("XP with signal did not return to the same total")
		}
		p.SetStaminaMinutes(71583)
		if p.StaminaMinutes() != 0 {
			t.Errorf("stamina should multiply in u 32: %d minutes", p.StaminaMinutes())
		}
	})
}
