// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

// SetSpeakType changes the creature's speech class.
func (c *Creature) SetSpeakType(speakType enums.SpeakClasses) {
	c.speakType = speakType
}

// SetMaxHealth changes the creature's maximum hit points.
func (c *Creature) SetMaxHealth(health uint32) { c.healthMax = int32(health) }

// SetMaxMana changes the creature's maximum mana.
func (c *Creature) SetMaxMana(mana uint32) { c.manaMax = int32(mana) }

// SetDropLoot controls the creature's loot drop on death.
func (c *Creature) SetDropLoot(drop bool) {
	if drop {
		c.lootDrop = lootDropFull
	} else {
		c.lootDrop = lootDropNone
	}
}

// SetHideHealth changes whether clients can see the creature's health.
func (g *Game) SetHideHealth(c *Creature, hide bool) {
	g.assertOnQueue("SetHideHealth")
	c.hideHealth = hide
	g.addCreatureHealth(c)
}

// ChangeSpeed adjusts movement speed and informs nearby clients.
func (g *Game) ChangeSpeed(c *Creature, delta int32) {
	g.assertOnQueue("ChangeSpeed")
	g.changeSpeed(c, delta)
}

// MonsterSetTarget asks the monster to select a specific creature as its target.
func (g *Game) MonsterSetTarget(c, target *Creature) bool {
	g.assertOnQueue("MonsterSetTarget")
	return c != nil && !c.IsRemoved() && c.monster != nil && c.master == nil && c.monster.chooseTarget(target)
}

// MonsterChangeTarget asks the monster to select another target.
func (g *Game) MonsterChangeTarget(c *Creature) bool {
	g.assertOnQueue("MonsterChangeTarget")
	if c == nil || c.IsRemoved() || c.monster == nil {
		return false
	}
	if c.master == nil {
		c.monster.selectTarget(searchTargetRandom)
	}
	return true
}

// The effect is independent of a combat veto or whether a condition is present.
func (g *Game) CombatDispel(casterID, targetID uint32, p CombatParams) bool {
	g.assertOnQueue("CombatDispel")
	return g.combatDirect(casterID, targetID, 0, 0, &p, g.combatDispelFunc)
}
