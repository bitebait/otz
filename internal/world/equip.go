// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

// WieldReq describes the level, magic level, and vocation restrictions on equipment.
type WieldReq struct {
	Level, MagLevel int32
	Premium         bool
	Vocations       map[int32]bool
}

func (w WieldReq) any() bool {
	return w.Level > 0 || w.MagLevel > 0 || w.Premium || len(w.Vocations) != 0
}

func (g *Game) playerEquipEvent(p *Player, it *Item, slot Slot, isCheck bool) {
	if g.Scripts != nil {
		g.Scripts.OnPlayerEquip(p, it, slot, isCheck)
	}
}

func (g *Game) playerDeEquipEvent(p *Player, it *Item, slot Slot, isRemoval bool) {
	if g.Scripts != nil {
		g.Scripts.OnPlayerDeEquip(p, it, slot, isRemoval)
	}
}

func (g *Game) changeSpeed(c *Creature, delta int32) { c.changeConditionSpeed(delta) }

func (p *Player) skillLevel(s enums.Skills) int32 {
	return max(0, int32(p.skills[s][SKILL_LEVEL])+p.varSkills[s])
}

func (p *Player) setVarSkill(s enums.Skills, modifier int32) { p.varSkills[s] += modifier }

func (p *Player) defaultStat(s enums.Stats) int32 {
	switch s {
	case enums.STAT_MAXHEALTH:
		return p.maxHealth() - p.varStats[s]
	case enums.STAT_MAXMANA:
		return p.maxMana() - p.varStats[s]
	case enums.STAT_SOUL:
		return p.Soul() - p.varStats[s]
	case enums.STAT_MAGICLEVEL:
		return int32(p.MagicLevel()) - p.varStats[s]
	}
	return 0
}

func (p *Player) setVarStats(s enums.Stats, modifier int32) {
	p.varStats[s] += modifier
	switch s {
	case enums.STAT_MAXHEALTH:
		if p.health > p.maxHealth() {
			p.creatureChangeHealth(p.maxHealth() - p.health)
		} else {
			p.g.addCreatureHealth(&p.Creature)
		}
	case enums.STAT_MAXMANA:
		if p.mana > p.maxMana() {
			p.addMana(p.maxMana() - p.mana)
		}
	}
}

func (g *Game) applyEquipAbilities(p *Player, abilityType *items.ItemType, slot Slot, remove bool) {
	g.applyWearableAbilities(p, &abilityType.Abilities, enums.ConditionId(slot), remove)
}

func (g *Game) applyWearableAbilities(p *Player, ab *items.Abilities, id enums.ConditionId, remove bool) {
	sign := int32(1)
	if remove {
		sign = -1
	}
	if ab.Invisible {
		if remove {
			p.removeConditionsByID(conditionInvisible, id)
		} else {
			p.addCondition(ConditionSpec{Type: conditionInvisible, ID: id, Ticks: -1})
		}
	}
	if ab.ManaShield {
		if remove {
			p.removeConditionsByID(conditionManaShield, id)
		} else {
			p.addCondition(ConditionSpec{Type: conditionManaShield, ID: id, Ticks: -1})
		}
	}
	if ab.Speed != 0 {
		g.changeSpeed(&p.Creature, sign*ab.Speed)
	}
	if ab.ConditionSuppressions != 0 {
		before := p.conditionSuppressions
		if remove {
			p.conditionSuppressions &^= uint32(ab.ConditionSuppressions)
		} else {
			p.conditionSuppressions |= uint32(ab.ConditionSuppressions)
		}
		p.SendIcons()
		if (before^p.conditionSuppressions)&conditionGamemaster != 0 {
			g.publishPlayers()
		}
	}
	if ab.Regeneration {
		if remove {
			p.removeConditionsByID(conditionRegeneration, id)
		} else {
			p.addCondition(ConditionSpec{
				Type: conditionRegeneration, ID: id, Ticks: -1,
				// Regeneration periods are in milliseconds and default to 1,000 ms.
				HealthGain: uint32(ab.HealthGain), HealthTicks: regenTicks(ab.HealthTicks),
				ManaGain: uint32(ab.ManaGain), ManaTicks: regenTicks(ab.ManaTicks),
			})
		}
	}
	var skills bool
	for i := enums.SKILL_FIRST; i <= enums.SKILL_LAST; i++ {
		if ab.Skills[i] != 0 {
			p.setVarSkill(i, sign*ab.Skills[i])
			skills = true
		}
		if ab.SkillsPercent[i] != 0 {
			p.setVarSkill(i, sign*cppInt32(float64(float32(p.skillLevel(i))*(float32(ab.SkillsPercent[i]-100)/100))))
			skills = true
		}
	}
	if skills {
		p.sendStatusToCast(PlayerStatusClient.SendSkills)
	}
	var stats bool
	for s := enums.STAT_FIRST; s <= enums.STAT_LAST; s++ {
		if ab.Stats[s] != 0 {
			p.setVarStats(s, sign*ab.Stats[s])
			stats = true
		}
		if ab.StatsPercent[s] != 0 {
			p.setVarStats(s, sign*cppInt32(float64(float32(p.defaultStat(s))*(float32(ab.StatsPercent[s]-100)/100))))
			stats = true
		}
	}
	if stats {
		p.sendCombatStats()
	}
}

func (c *Creature) removeConditionSlot(kind uint32, slot Slot) {
	c.removeConditionsByID(kind, enums.ConditionId(slot))
}

// EquipItem checks or applies equipment effects for an inventory slot.
func (g *Game) EquipItem(pid uint32, it *Item, slot Slot, isCheck bool, w WieldReq) bool {
	g.assertOnQueue("EquipItem")
	p := g.livePlayer(pid)
	if p == nil || slot < SLOT_WHEREEVER || slot > SLOT_LAST {
		return false
	}
	if p.abilityEnabled[slot] {
		return true
	}
	if !p.HasFlag(enums.PlayerFlag_IgnoreEquipCheck) && w.any() {
		if p.Level() < uint32(w.Level) || p.MagicLevel() < uint32(w.MagLevel) {
			return false
		}
		if w.Premium && !p.IsPremium() {
			return false
		}
		if len(w.Vocations) != 0 && !w.Vocations[int32(p.vocationID)] {
			return false
		}
	}
	if isCheck {
		return true
	}
	t := it.Type()
	if t.TransformEquipTo != 0 {
		g.StartDecay(g.transformItem(it, t.TransformEquipTo, -1))
	}
	p.abilityEnabled[slot] = true
	g.applyEquipAbilities(p, t, slot, false)
	return true
}

// DeEquipItem removes the effects associated with equipped gear.
func (g *Game) DeEquipItem(pid uint32, it *Item, slot Slot, isRemoval bool) bool {
	g.assertOnQueue("DeEquipItem")
	p := g.livePlayer(pid)
	if p == nil || slot < SLOT_WHEREEVER || slot > SLOT_LAST {
		return false
	}
	if !p.abilityEnabled[slot] {
		return true
	}
	t := it.Type()
	if isRemoval && t.TransformDeEquipTo != 0 {
		g.StartDecay(g.transformItem(it, t.TransformDeEquipTo, -1))
	}
	p.abilityEnabled[slot] = false
	g.applyEquipAbilities(p, t, slot, true)
	return true
}

// regenTicks returns milliseconds and defaults to 1,000 ms.
func regenTicks(v int32) uint32 {
	if v == 0 {
		return 1000
	}
	return uint32(v)
}
