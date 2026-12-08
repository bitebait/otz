// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// combatBlockHit returns true for a blocked hit. change holds the remaining negative damage.
func (g *Game) combatBlockHit(ct enums.CombatType, attacker, target *Creature, change *int32, checkDefense, checkArmor bool) bool {
	if *change > 0 {
		return false
	}
	pos := target.Position()
	if !target.attackable() || g.canCombat(attacker, target) != enums.RET_NOERROR {
		if !target.IsGhost() {
			g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
		}
		return true
	}
	damage := -*change
	block := target.blockHit(attacker, ct, &damage, checkDefense, checkArmor, true)
	*change = -damage
	switch block {
	case enums.BLOCK_DEFENSE:
		g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
		return true
	case enums.BLOCK_ARMOR:
		g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_BLOCKHIT))
		return true
	case enums.BLOCK_IMMUNITY:
	default:
		return false
	}
	effect := uint8(enums.MAGIC_EFFECT_NONE)
	switch ct {
	case enums.COMBAT_UNDEFINEDDAMAGE:
	case enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_FIREDAMAGE, enums.COMBAT_PHYSICALDAMAGE, enums.COMBAT_ICEDAMAGE,
		enums.COMBAT_DEATHDAMAGE, enums.COMBAT_EARTHDAMAGE, enums.COMBAT_HOLYDAMAGE:
		effect = uint8(enums.MAGIC_EFFECT_BLOCKHIT)
	default:
		effect = uint8(enums.MAGIC_EFFECT_POFF)
	}
	g.addMagicEffect(pos, effect)
	return true
}

func (c *Creature) isImmuneCombat(ct enums.CombatType) bool {
	if c.npc != nil {
		return true
	}
	if c.monster != nil {
		if resistance, ok := c.monster.typ().Element(ct); ok {
			return resistance >= 100
		}
		mask := uint32(ct)
		return uint32(c.monster.typ().DamageImmunities)&mask == mask
	}
	return ct == 0 || (c.player != nil && c.player.HasCustomFlag(enums.PlayerCustomFlag_IsImmune))
}

// Multiply the sum of equipped armor by the vocation factor in float32.
func (c *Creature) armor() int32 {
	if c.monster != nil {
		return c.monster.typ().Armor
	}
	p := c.player
	if p == nil {
		return 0
	}
	var armor int32
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		if it := p.inventory[s]; it != nil {
			armor += it.armorValue()
		}
	}
	if m := p.vocMult(datapack.MultiplierArmor); m != 1 {
		return cppInt32(float64(float32(armor) * m))
	}
	return armor
}

func (c *Creature) blockHit(attacker *Creature, ct enums.CombatType, damage *int32, checkDefense, checkArmor, reflect bool) enums.BlockType {
	g := c.g
	block := enums.BLOCK_NONE
	if c.isImmuneCombat(ct) {
		*damage = 0
		block = enums.BLOCK_IMMUNITY
	} else if checkDefense || checkArmor {
		hasDefense := false
		if c.blockCount > 0 {
			c.blockCount--
			hasDefense = true
		}
		if checkDefense && hasDefense {
			maxDefense := int32(0)
			if c.player != nil {
				maxDefense = c.player.combatDefense()
			} else if c.monster != nil {
				maxDefense = c.monster.typ().Defense
			}
			*damage -= g.roll(maxDefense/2, maxDefense, tools.DistroUniform)
			if *damage <= 0 {
				*damage = 0
				block = enums.BLOCK_DEFENSE
				checkArmor = false
			}
		}
		if checkArmor {
			armor := c.armor()
			var lo, hi int32
			if armor > 1 {
				lo = cppInt32(math.Ceil(float64(armor) * 0.475))
				hi = cppInt32(math.Ceil((float64(armor) * 0.475) - 1 + float64(lo)))
			} else if armor == 1 {
				lo, hi = 1, 1
			}
			*damage -= g.roll(lo, hi, tools.DistroUniform)
			if *damage <= 0 {
				*damage = 0
				block = enums.BLOCK_ARMOR
			}
		}
		if hasDefense && block != enums.BLOCK_NONE && c.player != nil {
			c.player.onCombatBlock()
		}
	}
	if attacker != nil {
		attacker.onAttackedCreature(c) // A summon forwards this callback to its player master.
		if attacker.player != nil {
			attacker.player.onAttackedCreatureBlockHit(block)
		}
	}
	c.onAttacked()
	if c.monster != nil && *damage != 0 {
		if resistance, ok := c.monster.typ().Element(ct); ok && resistance != 0 {
			// Apply the monster modifier in float32 before rounding up.
			*damage = cppInt32(math.Ceil(float64(float32(*damage) * (float32(100-resistance) / 100))))
			if *damage <= 0 {
				*damage, block = 0, enums.BLOCK_DEFENSE
			}
		}
	}
	if c.player == nil {
		return block
	}
	return c.player.blockHitPlayer(block, attacker, ct, damage, reflect)
}

func (p *Player) blockHitPlayer(block enums.BlockType, attacker *Creature, ct enums.CombatType, damage *int32, reflect bool) enums.BlockType {
	g := p.g
	if attacker != nil {
		p.blockHitSquare(attacker)
	}
	if block != enums.BLOCK_NONE {
		return block
	}
	if m := p.vocMult(datapack.MultiplierMagicDefense); m != 1 && ct != enums.COMBAT_NONE && ct != enums.COMBAT_PHYSICALDAMAGE &&
		ct != enums.COMBAT_UNDEFINEDDAMAGE && ct != enums.COMBAT_DROWNDAMAGE {
		*damage -= cppInt32(math.Ceil(float64(float32(*damage)*m) / 100.))
	}
	if *damage <= 0 {
		return block
	}
	var blocked int64
	var reflected int32
	if reflect {
		reflect = attacker != nil && !attacker.IsRemoved() && attacker.health > 0
	}
	pct := func(v int32, percent int16) int32 { return cppInt32(math.Ceil(float64(v*int32(percent)) / 100.)) }
	pctI := func(v, percent int32) int32 { return cppInt32(math.Ceil(float64(v*percent) / 100.)) }
	for slot := SLOT_FIRST; slot < SLOT_LAST; slot++ {
		item := p.inventory[slot]
		if item == nil || item.IsRemoved() || p.equipAbilityOff(slot, item) {
			continue
		}
		ab := &item.Type().Abilities
		if absorb := ab.Absorb(ct); absorb != 0 {
			blocked += int64(pct(*damage, absorb))
			if item.hasCharges() {
				g.transformItem(item, item.ID, max32(0, int32(item.Charges())-1))
			}
		}
		if !reflect {
			continue
		}
		// Roll 1 through 100 inclusive so 100 percent reflect always succeeds.
		if rp := ab.Reflect(enums.REFLECT_PERCENT, ct); rp != 0 && g.roll(1, 100, tools.DistroUniform) <= int32(ab.Reflect(enums.REFLECT_CHANCE, ct)) {
			reflected += pct(*damage, rp)
			if item.hasCharges() && ab.Absorb(ct) == 0 {
				g.transformItem(item, item.ID, max32(0, int32(item.Charges())-1))
			}
		}
	}
	// Apply outfit absorption and reflection after equipment and before vocation.
	if p.outfitAttributes && g.Outfits != nil {
		// The unsigned product wraps before promotion to float64.
		outfitPct := func(percent int16) int32 {
			return int32(math.Ceil(float64(uint32(*damage)*uint32(percent)) / 100.))
		}
		lookType := uint32(p.defaultOutfit.LookType)
		if a := g.Outfits.AbsorbFor(lookType, p.sex, ct); a != 0 {
			blocked += int64(outfitPct(a))
		}
		if reflect {
			percent, _, ok := g.Outfits.ReflectFor(lookType, p.sex, ct, func(lo, hi int32) int32 {
				return g.roll(lo, hi, tools.DistroUniform)
			})
			if ok {
				reflected += outfitPct(percent)
			}
		}
	}
	if v := p.vocation; v != nil {
		if a := v.Absorb(ct); a != 0 {
			blocked += int64(pct(*damage, a))
		}
		// The check and applied vocation reflection use separate rolls.
		if reflect && p.vocationReflect(ct) != 0 {
			reflected += pctI(*damage, p.vocationReflect(ct))
		}
	}
	if percent, limited := g.cfg().AbsorbLimit(); limited && blocked > 0 {
		blocked = min(blocked, int64(*damage)*int64(percent)/100)
	}
	*damage -= int32(blocked)
	if *damage <= 0 {
		*damage = 0
		block = enums.BLOCK_DEFENSE
	}
	if reflected != 0 {
		if ct != enums.COMBAT_HEALING {
			reflected = -reflected
		}
		if attacker.blockHit(&p.Creature, ct, &reflected, false, false, false) == enums.BLOCK_NONE {
			g.combatChangeHealth(ct, nil, attacker, reflected, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
		}
	}
	return block
}

// Vocation reflection always consumes a roll.
func (p *Player) vocationReflect(ct enums.CombatType) int32 {
	if int32(p.vocation.ReflectChance(ct)) < p.g.roll(0, 100, tools.DistroUniform) {
		return int32(p.vocation.ReflectPercent(ct))
	}
	return 0
}

func (p *Player) onAttackedCreatureBlockHit(block enums.BlockType) {
	p.lastAttackBlockType = block
	switch block {
	case enums.BLOCK_NONE:
		p.addAttackSkillPoint = true
		p.bloodHitCount, p.shieldBlockCount = 30, 30
	case enums.BLOCK_DEFENSE, enums.BLOCK_ARMOR:
		if p.bloodHitCount > 0 {
			p.addAttackSkillPoint = true
			p.bloodHitCount--
		} else {
			p.addAttackSkillPoint = false
		}
	default:
		p.addAttackSkillPoint = false
	}
}

func (p *Player) weaponSkill(it *Item) int32 {
	if it == nil {
		return p.skillLevel(enums.SKILL_FIST)
	}
	switch it.Type().WeaponType {
	case enums.WEAPON_SWORD:
		return p.skillLevel(enums.SKILL_SWORD)
	case enums.WEAPON_CLUB:
		return p.skillLevel(enums.SKILL_CLUB)
	case enums.WEAPON_AXE:
		return p.skillLevel(enums.SKILL_AXE)
	case enums.WEAPON_FIST:
		return p.skillLevel(enums.SKILL_FIST)
	case enums.WEAPON_DIST:
		return p.skillLevel(enums.SKILL_DIST)
	}
	return 0
}

func (p *Player) combatDefense() int32 {
	var shield *Item
	for _, it := range p.inventory[SLOT_RIGHT : SLOT_LEFT+1] {
		if it != nil && it.Type().WeaponType == enums.WEAPON_SHIELD && (shield == nil || it.defenseValue() > shield.defenseValue()) {
			shield = it
		}
	}
	const baseDefense = 5
	var defenseValue, defenseSkill, extraDefense int32
	if weapon := p.weapon; weapon != nil {
		extraDefense = weapon.extraDefenseValue()
		defenseValue = baseDefense + weapon.defenseValue()
		defenseSkill = p.weaponSkill(weapon)
	}
	if shield != nil && shield.defenseValue() > defenseValue {
		extraDefense = max(extraDefense, shield.extraDefenseValue())
		defenseValue = baseDefense + shield.defenseValue()
		defenseSkill = p.skillLevel(enums.SKILL_SHIELD)
	}
	if defenseSkill == 0 {
		return 0
	}
	factor := p.attackFactor()
	if p.fight == FIGHTMODE_DEFENSE && uint64(p.g.now())-p.lastAttack < uint64(p.attackSpeed()) {
		factor = 1
	}
	defenseValue += extraDefense
	if m := p.vocMult(datapack.MultiplierDefense); m != 1 {
		defenseValue = cppInt32(float64(float32(defenseValue) * m))
	}
	// The initial product narrows to float32 before the remaining float64 arithmetic.
	dv := float64(defenseValue)
	first := float32(float64(defenseSkill) * (dv * 0.015))
	return cppInt32(math.Ceil((float64(first) + dv*0.1) * float64(factor)))
}

func (p *Player) onCombatBlock() {
	if p.shieldBlockCount == 0 {
		return
	}
	p.shieldBlockCount--
	for _, it := range p.inventory[SLOT_RIGHT : SLOT_LEFT+1] {
		if it != nil && it.Type().WeaponType == enums.WEAPON_SHIELD {
			p.addSkillAdvance(enums.SKILL_SHIELD, 1)
			return
		}
	}
}
