// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
)

func fieldConditionSpec(fc *items.FieldCondition) ConditionSpec {
	return ConditionSpec{
		Type: uint32(fc.Type), ID: enums.CONDITIONID_COMBAT, Ticks: fc.Ticks, ForceUpdate: fc.ForceUpdate,
		Damage: &DamageSpec{List: append([]items.DamageInterval(nil), fc.Damages...)},
	}
}

// Compare the time since the last attack with the PZ lock in milliseconds.
func (c *Creature) hasBeenAttacked(attacker uint32) bool {
	cb, ok := c.damageMap[attacker]
	return ok && c.g.now()-cb.ticks <= int64(c.g.cfgNum(config.PzLocked))
}

func (f *Item) fieldBlocking(c *Creature) bool {
	if !f.isUnstepable() {
		return f.IsBlocking()
	}
	if c == nil || c.player == nil {
		return true
	}
	owner := f.getOwner()
	if owner == 0 {
		return false
	}
	if o := f.g.CreatureByID(owner); o != nil && !o.IsRemoved() {
		return c.player.GuildEmblem(o) != enums.EMBLEM_NONE
	}
	return false
}

func (it *Item) isBlockingFor(c *Creature) bool {
	if it.kind == kindMagicField {
		return it.fieldBlocking(c)
	}
	return it.IsBlocking()
}

// StepInField applies the field's step-in effect to the creature.
func (g *Game) StepInField(creatureID uint32, field *Item, purposeful bool) {
	g.assertOnQueue("StepInField")
	c := g.CreatureByID(creatureID)
	if c == nil || c.IsRemoved() || field == nil || !field.IsMagicField() {
		return
	}
	g.stepInField(c, field, purposeful)
}

// Ownership duration uses unsigned milliseconds, including wrapped negative values.
func (g *Game) fieldWithinOwnership(f *Item) bool {
	return uint64(g.now())-uint64(f.ext.createTime) <= uint64(uint32(g.cfgNum(config.FieldOwnership)))
}

func (g *Game) stepInField(c *Creature, f *Item, purposeful bool) {
	if f.isUnstepable() || f.fieldBlocking(c) {
		if !c.IsGhost() {
			g.removeItemWithActor(c, f, 1)
		}
		return
	}
	if !purposeful {
		return
	}
	fc := f.Type().Condition
	if fc == nil {
		return
	}
	spec := fieldConditionSpec(fc)
	if ownerID := f.getOwner(); ownerID != 0 && f.tile != nil && !f.tile.HasFlag(TILESTATE_HARDCOREZONE) {
		if owner := g.CreatureByID(ownerID); owner != nil && !owner.IsRemoved() {
			harmful := true
			if (g.worldType == WORLDTYPE_OPTIONAL || f.tile.HasFlag(TILESTATE_OPTIONALZONE)) && (owner.player != nil || owner.isPlayerSummon()) {
				harmful = false
			} else if target := c.player; target != nil && owner.player != nil && g.combatProtected(owner.player, target) {
				harmful = false
			}
			if !harmful || g.fieldWithinOwnership(f) || c.hasBeenAttacked(ownerID) {
				spec.Owner = ownerID
			}
		}
	}
	c.addCondition(spec)
}

func (g *Game) addFieldReplacing(actor *Creature, t *Tile) (rejected bool) {
	for _, old := range t.DownItems() {
		if !old.IsMagicField() {
			continue
		}
		if !old.Type().Replaceable {
			return true
		}
		d := cyl{t: t}
		g.removeThing(d, old, 1)
		g.postRemove(actor, d, cyl{}, old, SLOT_WHEREEVER, true)
		return false
	}
	return false
}

func (g *Game) tileItemMoved(actor *Creature, it *Item, t *Tile, add bool) {
	if g.Scripts != nil {
		g.Scripts.OnItemMove(actor, it, t, add)
	}
}
