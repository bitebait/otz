// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func (c *Creature) attackedTarget() *Creature {
	switch {
	case c.player != nil:
		return c.player.attacked
	case c.monster != nil:
		return c.monster.attacked
	}
	return nil
}

func (c *Creature) assignAttacked(target *Creature) {
	switch {
	case c.player != nil:
		c.player.attacked = target
	case c.monster != nil:
		c.monster.attacked = target
	}
}

func (c *Creature) canSeePosition(pos position.Position) bool {
	if c.player != nil {
		return c.player.CanSee(pos)
	}
	return creatureCanSee(c.Position(), pos, maxViewportX, maxViewportY)
}

// Pass the target, including nil, down to each summon.
func (c *Creature) setAttackedCreature(target *Creature) bool {
	if target != nil {
		pos := target.Position()
		if pos.Z != c.Position().Z || !c.canSeePosition(pos) {
			c.assignAttacked(nil)
			return false
		}
	}
	c.assignAttacked(target)
	if target != nil {
		c.onAttackedCreature(target)
		target.onAttacked()
	}
	for _, summon := range slices.Clone(c.summons) {
		summon.setAttackedCreature(target)
	}
	return true
}

func (c *Creature) onAttackedCreature(target *Creature) {
	if p := c.player; p != nil {
		p.onAttackedCreature(target)
		return
	}
	if c.monster != nil && c.master != nil {
		c.master.onSummonAttackedCreature(c, target)
	}
}

// A summon hit counts as a hit by its player master.
func (c *Creature) onSummonAttackedCreature(_, target *Creature) {
	if p := c.player; p != nil {
		p.onAttackedCreature(target)
	}
}

func (c *Creature) onAttackedCreatureDrain(target *Creature, points int32) {
	if p := c.player; p != nil {
		p.onAttackedCreatureDrain(target, points)
		return
	}
	target.addDamagePoints(c, points)
	if c.monster != nil && c.master != nil {
		c.master.onSummonAttackedCreatureDrain(c, target, points)
	}
}

func (c *Creature) onSummonAttackedCreatureDrain(summon, target *Creature, points int32) {
	if p := c.player; p != nil {
		p.SendTextMessage(enums.MSG_EVENT_DEFAULT, fmt.Sprintf("Your %s deals %d damage to %s.", summon.Name(), points, target.NameDescription()))
	}
}
