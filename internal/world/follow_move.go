// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Compare elapsed milliseconds as uint64, as in the original mixed signed/unsigned expression.
func (p *Player) hasExtraSwing() bool {
	return p.lastAttack > 0 && uint64(p.g.now())-p.lastAttack >= uint64(p.attackSpeed())
}

func (p *Player) targetDisappeared(isLogout bool) {
	p.sendCancelTarget()
	if !isLogout {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "Target lost.")
	}
}

// Losing the attack target may also clear follow. Process attack before follow for the same creature.
func (p *Player) internalCreatureDisappear(target *Creature, isLogout bool) {
	if target == nil {
		return
	}
	if p.attacked == target {
		p.clearTarget()
		p.targetDisappeared(isLogout)
	}
	if p.followed == target {
		p.setFollowCreature(nil)
		p.targetDisappeared(isLogout)
	}
}

// Zone changes apply here only to the attacked creature.
func (p *Player) onAttackedCreatureChangeZone(zone TileFlags) {
	a := p.attacked
	if a == nil {
		return
	}
	ignore := p.HasFlag(enums.PlayerFlag_IgnoreProtectionZone)
	switch {
	case zone == TILESTATE_PROTECTIONZONE && !ignore,
		zone == TILESTATE_OPTIONALZONE && a.player != nil && !ignore,
		zone == 0 && p.g.worldType == WORLDTYPE_OPTIONAL && a.player != nil && !a.player.isEnemy(p, true):
		p.clearTarget()
		p.targetDisappeared(false)
	}
}

func (p *Player) onFollowAttackMove(mover *Creature, newTile, oldTile *Tile, newPos, oldPos position.Position) {
	g, self := p.g, &p.Creature
	if f := p.followed; f != nil && (mover == f || mover == self) {
		if p.hasFollowPath {
			// Post the walk update without consuming the path refresh flag, which the next think uses.
			p.updatingFollowPath = true
			g.postPlayerWalkUpdate(p.id)
		}
		if newPos.Z != oldPos.Z || !p.CanSee(f.Position()) {
			p.internalCreatureDisappear(f, false)
		}
	}
	if a := p.attacked; a != nil && (mover == a || mover == self) {
		if newPos.Z == oldPos.Z && p.CanSee(a.Position()) {
			if p.hasExtraSwing() {
				id := p.id
				g.postTask(func() { g.checkCreatureAttack(id) })
			}
			if newTile.combatZone() != oldTile.combatZone() {
				p.onAttackedCreatureChangeZone(a.combatZone())
			}
		} else {
			p.internalCreatureDisappear(a, false)
		}
	}
}

// Revalidate even when the target has not moved, since invisibility can change in place.
func (p *Player) revalidateTargets() {
	if f := p.followed; f != nil && !p.CanSeeCreature(f) {
		p.internalCreatureDisappear(f, false)
	}
	if a := p.attacked; a != nil && !p.CanSeeCreature(a) {
		p.internalCreatureDisappear(a, false)
	}
}
