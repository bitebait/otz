// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

// CreatureAddHealth applies a health change requested by a script.
func (g *Game) CreatureAddHealth(c *Creature, change int32, effect enums.MagicEffect, color enums.Color, force bool) {
	g.assertOnQueue("CreatureAddHealth")
	if c == nil || change == 0 {
		return
	}
	kind := enums.COMBAT_HEALING
	if change < 0 {
		kind = enums.COMBAT_UNDEFINEDDAMAGE
	}
	g.combatChangeHealth(kind, nil, c, change, effect, color, force)
}

// CreatureAddMana applies a mana change requested by a script.
func (g *Game) CreatureAddMana(c *Creature, change int32, aggressive bool) {
	g.assertOnQueue("CreatureAddMana")
	if c == nil {
		return
	}
	if aggressive {
		g.combatChangeMana(nil, c, change)
	} else {
		c.changeMana(change)
	}
}

// AddExperienceFromScript applies an experience gain requested by a script.
func (p *Player) AddExperienceFromScript(amount int64) bool {
	if p.g.sessionPlayerReserved(p) {
		return false
	}
	if amount > 0 {
		p.addExperience(uint64(amount))
	} else if amount < 0 {
		p.removeExperience(uint64(-amount), true)
	} else {
		return false
	}
	return true
}

// SpentMana returns the mana spent toward the next magic level.
func (p *Player) SpentMana() uint64 { return p.manaSpent }

// SkillTries returns the training progress recorded for the selected skill.
func (p *Player) SkillTries(skill uint32) (uint32, bool) {
	if skill > uint32(enums.SKILL_LAST) {
		return 0, false
	}
	return p.skills[skill][SKILL_TRIES], true
}

// RequiredMana returns the mana required for the selected magic level.
func (p *Player) RequiredMana(level uint32) uint64 {
	if p.vocation == nil {
		return 0
	}
	return p.vocation.ReqMana(level)
}

// RequiredSkillTries returns the training required for the selected skill level.
func (p *Player) RequiredSkillTries(skill, level int32) uint32 {
	if p.vocation == nil {
		return 0
	}
	return p.vocation.ReqSkillTries(skill, level)
}

// SetRate receives float32 and stores the multiplier as float64.
func (p *Player) SetRate(skill uint32, value float32) bool {
	if skill > uint32(enums.SKILL__LAST) {
		return false
	}
	p.skillRates[skill] = float64(value)
	return true
}

// Convert minutes to milliseconds with uint32 multiplication before widening and clamping.
func (p *Player) SetStaminaMinutes(minutes uint32) {
	p.stamina = min(uint64(STAMINA_MAX), uint64(minutes*STAMINA_MULTIPLIER))
}
