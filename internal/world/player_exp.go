// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

// The experience polynomial's numerator fits in uint64 through this level.
const maxExperienceLevel = 717217

// At the max level, reset the percentage and send stats without advancing.
func (p *Player) addExperience(exp uint64) {
	if p.g.sessionPlayerReserved(p) {
		return
	}
	prev := p.level
	if p.level == 0 || p.level >= maxExperienceLevel {
		p.levelPct = 0
		p.sendCombatStats()
		return
	}
	p.experience += min(exp, math.MaxUint64-p.experience)
	for p.level < maxExperienceLevel && p.experience >= expForLevel(p.level+1) {
		if v := p.vocation; v != nil {
			gh, gm := int64(v.Gain[0]), int64(v.Gain[1])
			p.healthMax = int32(min(math.MaxInt32, int64(p.healthMax)+gh))
			p.health = int32(min(math.MaxInt32, int64(p.health)+gh))
			p.manaMax = int32(min(math.MaxInt32, int64(p.manaMax)+gm))
			p.mana = int32(min(math.MaxInt32, int64(p.mana)+gm))
			p.capacity += float64(v.GainCap)
		}
		p.level++
	}
	if prev != p.level {
		p.g.publishPlayers()
		p.updateBaseSpeed()
		p.g.changeSpeed(&p.Creature, 0)
		p.g.addCreatureHealth(&p.Creature)
		if p.party != nil {
			p.party.updateShared()
		}
		p.SendTextMessage(enums.MSG_EVENT_ADVANCE, fmt.Sprintf("You advanced from Level %d to Level %d.", prev, p.level))
		p.executeAdvanceEvents(enums.SKILL__LEVEL, prev, p.level)
	}
	p.levelPct = 0
	if p.level > 0 && p.level < maxExperienceLevel {
		cur, nxt := expForLevel(p.level), expForLevel(p.level+1)
		if p.experience > cur && nxt > cur {
			p.levelPct = percentLevel(p.experience-cur, nxt-cur)
		}
	}
	p.sendCombatStats()
}

// Magic level narrows uint64 to uint32. The message formats the result as signed int32.
func (p *Player) setMagicLevel(value uint64) {
	old := p.magLevel
	p.magLevel = uint32(value)
	p.manaSpent = 0
	p.magLevelPct = 0
	p.SendTextMessage(enums.MSG_EVENT_ADVANCE, fmt.Sprintf("You advanced to magic level %d.", int32(p.magLevel)))
	p.executeAdvanceEvents(enums.SKILL__MAGLEVEL, old, p.magLevel)
	p.sendCombatStats()
}

func (p *Player) setSkillLevel(skill enums.Skills, value uint32) {
	old := p.skills[skill][SKILL_LEVEL]
	p.skills[skill][SKILL_LEVEL] = value
	p.skills[skill][SKILL_TRIES] = 0
	p.skills[skill][SKILL_PERCENT] = 0
	msg := "You advanced in " + skillName(int(skill))
	if p.g.cfgBool(config.AdvancingSkillLevel) {
		msg += fmt.Sprintf(" [%d]", p.skills[skill][SKILL_LEVEL])
	}
	p.SendTextMessage(enums.MSG_EVENT_ADVANCE, msg+".")
	p.executeAdvanceEvents(skill, old, value)
	p.sendStatusToCast(PlayerStatusClient.SendSkills)
}
