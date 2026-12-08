// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"strconv"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func (c *Creature) creatureChangeHealth(delta int32) {
	if delta > 0 {
		c.health += min(delta, c.MaxHealth()-c.health)
	} else {
		c.health = max(0, c.health+delta)
	}
	c.g.addCreatureHealth(c)
}

func (c *Creature) changeHealth(delta int32) {
	if m := c.monster; m != nil {
		m.setIdle(false) // Even a hit from an ignored player wakes the monster.
	}
	c.creatureChangeHealth(delta)
	if p := c.player; p != nil {
		p.sendCombatStats()
	}
}

// Infinite mana prevents both losses and gains.
func (c *Creature) changeMana(delta int32) {
	if p := c.player; p != nil {
		if !p.HasFlag(enums.PlayerFlag_HasInfiniteMana) {
			c.addMana(delta)
		}
		p.sendCombatStats()
		return
	}
	c.addMana(delta)
}

func (c *Creature) addMana(delta int32) {
	if delta > 0 {
		c.mana += min(delta, c.MaxMana()-c.mana)
	} else {
		c.mana = max(0, c.mana+delta)
	}
}

func (c *Creature) gainHealth(caster *Creature, gain int32) {
	if gain <= 0 {
		c.changeHealth(gain)
		return
	}
	prev := c.health
	c.changeHealth(gain)
	if caster != nil {
		caster.onTargetCreatureGainHealth(c, c.health-prev)
	}
}

// Party healing credit includes self and owned summons.
func (c *Creature) onTargetCreatureGainHealth(target *Creature, points int32) {
	target.addHealPoints(c, points)
	if p, t := c.player, target.combatPlayer(); p != nil && t != nil && p.party != nil && p.party == t.party {
		p.partyActivity(points)
	}
}

type countBlock struct {
	ticks int64
	total int32
}

// A caster ID of zero denotes unattributed healing.
func (c *Creature) addHealPoints(caster *Creature, points int32) {
	if points <= 0 {
		return
	}
	if c.healMap == nil {
		c.healMap = make(map[uint32]countBlock)
	}
	var id uint32
	if caster != nil {
		id = caster.id
	}
	b := c.healMap[id]
	b.ticks, b.total = c.g.now(), b.total+points
	c.healMap[id] = b
}

func (c *Creature) drainHealth(attacker *Creature, ct enums.CombatType, damage int32) {
	c.lastDamageSource = ct
	c.onAttacked()
	c.changeHealth(-damage)
	if m := c.monster; m != nil && damage > 0 && m.randomStepping {
		m.noteFieldDamageIgnore(true)
	}
	if attacker != nil {
		attacker.onAttackedCreatureDrain(c, damage)
	}
	if c.monster != nil && c.hasCondition(conditionInvisible, anyConditionSubID, false) {
		c.removeConditions(conditionInvisible)
	}
	if p := c.player; p != nil {
		unit := "hitpoints"
		if damage == 1 {
			unit = "hitpoint"
		}
		text := fmt.Sprintf("You lose %d %s.", damage, unit)
		if attacker != nil {
			text = fmt.Sprintf("You lose %d %s due to an attack by %s.", damage, unit, attacker.NameDescription())
		}
		p.sendCombatStats()
		p.SendTextMessage(enums.MSG_EVENT_DEFAULT, text)
	}
}

func (c *Creature) drainMana(attacker *Creature, ct enums.CombatType, damage int32) {
	c.lastDamageSource = ct
	c.onAttacked()
	c.changeMana(-damage)
	if attacker != nil {
		attacker.onAttackedCreatureDrain(c, damage)
	}
	if p := c.player; p != nil {
		text := fmt.Sprintf("You lose %d mana.", damage)
		if attacker != nil {
			text = fmt.Sprintf("You lose %d mana blocking an attack by %s.", damage, attacker.NameDescription())
		}
		p.sendCombatStats()
		p.SendTextMessage(enums.MSG_EVENT_DEFAULT, text)
	}
}

func (c *Creature) race() enums.RaceType {
	if c.monster != nil {
		return c.monster.typ().Race
	}
	if c.player != nil {
		return enums.RACE_BLOOD
	}
	return enums.RACE_NONE
}

const (
	statsChangeHealthGain uint32 = iota
	statsChangeHealthLoss
	statsChangeManaGain
	statsChangeManaLoss
)

func (g *Game) combatChangeHealth(ct enums.CombatType, attacker, target *Creature, change int32, hitEffect enums.MagicEffect, hitColor enums.Color, force bool) bool {
	if g.sessionPlayerReserved(target.player) {
		return false
	}
	pos := target.Position()
	if change > 0 {
		if !force && target.health <= 0 {
			return false
		}
		if g.Scripts != nil && !g.Scripts.OnStatsChange(target, attacker, statsChangeHealthGain, ct, change) {
			return false
		}
		target.gainHealth(attacker, change)
		if g.cfgBool(config.ShowHealingDamage) && !target.IsGhost() && (g.cfgBool(config.ShowHealingDamageMonster) || target.monster == nil) {
			text := g.combatAmountText(change, true)
			if ct != enums.COMBAT_HEALING {
				g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
			}
			g.animatedText(pos, enums.Color(g.cfgNum(config.HealthHealingColor)), text)
		}
		return true
	}
	spectators := g.borrowSpectators(pos) // Capture spectators before draining mana or health.
	defer releaseSpectators(spectators)
	if !target.attackable() || g.canCombat(attacker, target) != enums.RET_NOERROR {
		g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
		return true
	}
	damage := -change
	if damage == 0 {
		return true
	}
	if target.HasCondition(conditionManaShield, 0) && ct != enums.COMBAT_UNDEFINEDDAMAGE {
		manaDamage := min(target.mana, damage)
		damage = max(0, damage-manaDamage)
		if manaDamage != 0 {
			if g.Scripts != nil && !g.Scripts.OnStatsChange(target, attacker, statsChangeManaLoss, ct, manaDamage) {
				return false
			}
			target.drainMana(attacker, ct, manaDamage)
			g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_LOSE_ENERGY))
			g.animatedText(pos, enums.COLOR_BLUE, g.combatAmountText(manaDamage, false))
		}
	}
	damage = min(target.health, damage)
	if damage <= 0 {
		return true
	}
	if g.Scripts != nil && !g.Scripts.OnStatsChange(target, attacker, statsChangeHealthLoss, ct, damage) {
		return false
	}
	target.drainHealth(attacker, ct, damage)
	sendCreatureHealthTo(*spectators, target)
	var color enums.Color = enums.COLOR_NONE
	effect := enums.MAGIC_EFFECT_NONE
	switch ct {
	case enums.COMBAT_PHYSICALDAMAGE:
		var splash *Item
		switch target.race() {
		case enums.RACE_VENOM:
			color, effect = enums.COLOR_LIGHTGREEN, enums.MAGIC_EFFECT_POISON
			splash = g.CreateItem(uint16(enums.ITEM_SMALLSPLASH), uint16(enums.FLUID_GREEN))
		case enums.RACE_BLOOD:
			color, effect = enums.COLOR_RED, enums.MAGIC_EFFECT_DRAW_BLOOD
			splash = g.CreateItem(uint16(enums.ITEM_SMALLSPLASH), uint16(enums.FLUID_BLOOD))
		case enums.RACE_UNDEAD:
			color, effect = enums.COLOR_GREY, enums.MAGIC_EFFECT_HIT_AREA
		case enums.RACE_FIRE:
			color, effect = enums.COLOR_ORANGE, enums.MAGIC_EFFECT_DRAW_BLOOD
		case enums.RACE_ENERGY:
			color, effect = enums.COLOR_PURPLE, enums.MAGIC_EFFECT_PURPLEENERGY
		}
		if splash != nil {
			var remainder uint32
			var stack *Item
			if g.internalAddItem(cyl{t: target.tile}, splash, indexWhereever, FLAG_NOLIMIT, &remainder, &stack) == enums.RET_NOERROR {
				g.StartDecay(splash)
			}
		}
	case enums.COMBAT_ENERGYDAMAGE:
		color, effect = enums.COLOR_PURPLE, enums.MAGIC_EFFECT_ENERGY_DAMAGE
	case enums.COMBAT_EARTHDAMAGE:
		color, effect = enums.COLOR_LIGHTGREEN, enums.MAGIC_EFFECT_POISON_RINGS
	case enums.COMBAT_DROWNDAMAGE:
		color, effect = enums.COLOR_LIGHTBLUE, enums.MAGIC_EFFECT_LOSE_ENERGY
	case enums.COMBAT_FIREDAMAGE:
		color, effect = enums.COLOR_ORANGE, enums.MAGIC_EFFECT_HITBY_FIRE
	case enums.COMBAT_ICEDAMAGE:
		color, effect = enums.COLOR_TEAL, enums.MAGIC_EFFECT_ICEATTACK
	case enums.COMBAT_HOLYDAMAGE:
		color, effect = enums.COLOR_YELLOW, enums.MAGIC_EFFECT_HOLYDAMAGE
	case enums.COMBAT_DEATHDAMAGE:
		color, effect = enums.COLOR_DARKRED, enums.MAGIC_EFFECT_SMALLCLOUDS
	case enums.COMBAT_LIFEDRAIN:
		color, effect = enums.COLOR_RED, enums.MAGIC_EFFECT_WRAPS_RED
	}
	if hitEffect != enums.MAGIC_EFFECT_UNKNOWN {
		effect = hitEffect
	}
	if hitColor != enums.COLOR_UNKNOWN {
		color = hitColor
	}
	if color < enums.COLOR_NONE && effect < enums.MAGIC_EFFECT_NONE {
		g.addMagicEffect(pos, uint8(effect))
		g.animatedText(pos, color, g.combatAmountText(damage, false))
	}
	return true
}

func (g *Game) combatChangeMana(attacker, target *Creature, change int32) bool {
	if g.sessionPlayerReserved(target.player) {
		return false
	}
	pos := target.Position()
	if change > 0 {
		if g.Scripts != nil && !g.Scripts.OnStatsChange(target, attacker, statsChangeManaGain, enums.COMBAT_HEALING, change) {
			return false
		}
		target.changeMana(change)
		if g.cfgBool(config.ShowHealingDamage) && !target.IsGhost() && (g.cfgBool(config.ShowHealingDamageMonster) || target.monster == nil) {
			g.animatedText(pos, enums.Color(g.cfgNum(config.ManaHealingColor)), g.combatAmountText(change, true))
		}
		return true
	}
	if !target.attackable() || g.canCombat(attacker, target) != enums.RET_NOERROR {
		g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	manaLoss := min(target.mana, -change)
	if target.blockHit(attacker, enums.COMBAT_MANADRAIN, &manaLoss, false, false, true) != enums.BLOCK_NONE {
		g.addMagicEffect(pos, uint8(enums.MAGIC_EFFECT_POFF))
		return false
	}
	if manaLoss > 0 {
		// The direct mana drain event receives the requested negative delta.
		if g.Scripts != nil && !g.Scripts.OnStatsChange(target, attacker, statsChangeManaLoss, enums.COMBAT_UNDEFINEDDAMAGE, change) {
			return false
		}
		target.drainMana(attacker, enums.COMBAT_MANADRAIN, manaLoss)
		g.animatedText(pos, enums.COLOR_BLUE, g.combatAmountText(manaLoss, false))
	}
	return true
}

func (p *Player) onAttackedCreatureDrain(target *Creature, points int32) {
	target.addDamagePoints(&p.Creature, points)
	if target.monster != nil && target.monster.typ().IsHostile && target.combatPlayer() == nil {
		p.partyActivity(points)
	}
	p.SendTextMessage(enums.MSG_STATUS_DEFAULT, fmt.Sprintf("You deal %d damage to %s.", points, target.NameDescription()))
}

func (c *Creature) addDamagePoints(attacker *Creature, points int32) {
	var id uint32
	if attacker != nil {
		id = attacker.id
	}
	if c.damageMap == nil {
		c.damageMap = make(map[uint32]countBlock)
	}
	now := c.g.now()
	if cb, ok := c.damageMap[id]; ok {
		cb.ticks = now
		if points > 0 {
			cb.total += points
		}
		c.damageMap[id] = cb
	} else {
		c.damageMap[id] = countBlock{ticks: now, total: points}
	}
	if points > 0 {
		c.lastHitID = id
	}
}

func (p *Player) sendCombatStats() {
	p.sendStatusToCast(PlayerStatusClient.SendStats)
}
func (p *Player) soulMax() int32 {
	if p.vocation == nil {
		return 100
	}
	return int32(p.vocation.Gain[datapack.GainSoul])
}

// ChangeSoul applies a bounded change to the player's soul points.
func (p *Player) ChangeSoul(change int32) {
	p.changeSoul(change)
}

// Base soul can go below zero while equipment contributes a soul bonus.
func (p *Player) changeSoul(change int32) {
	if !p.HasFlag(enums.PlayerFlag_HasInfiniteSoul) {
		p.soul = min(p.soulMax(), p.soul+change)
	}
	p.sendCombatStats()
}

func (g *Game) combatAmountText(value int32, showPlus bool) string {
	n := int64(value)
	sign := ""
	switch {
	case n < 0:
		n, sign = -n, "-"
	case showPlus:
		sign = "+"
	}
	if n < 1000 || !g.cfg().DamageInK() {
		return sign + strconv.FormatInt(n, 10)
	}
	whole := sign + strconv.FormatInt(n/1000, 10)
	if fraction := (n / 100) % 10; fraction != 0 && len(whole)+3 <= 9 {
		whole += "." + strconv.FormatInt(fraction, 10)
	}
	return whole + "k"
}
