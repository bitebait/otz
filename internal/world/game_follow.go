// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func (p *Player) setFollowCreatureBase(target *Creature) bool {
	if target != nil {
		if !p.CanSeeCreature(target) {
			return false
		}
		if p.followed == target {
			return true
		}
		pos := target.Position()
		if pos.Z != p.Position().Z || !p.CanSee(pos) {
			p.followed = nil
			return false
		}
		if len(p.walkDirs) > 0 {
			p.walkDirs = nil
			p.onWalkAborted()
		}
		p.hasFollowPath, p.forceFollowUpdate = false, false
		p.followed, p.updatingFollowPath = target, true
	} else {
		p.followed, p.updatingFollowPath = nil, false
	}
	if p.health > 0 {
		p.goToFollowCreature()
	}
	if target == nil {
		p.cancelNextWalk = true
	}
	return true
}

func (p *Player) setFollowCreature(target *Creature) bool {
	if target == nil {
		return p.setFollowCreatureBase(nil)
	}
	if !p.CanSeeCreature(target) {
		p.setAttackedTarget(nil)
		p.sendCancelTarget()
		return false
	}
	g, playerID, targetID := p.g, p.id, target.id
	denied := g.Scripts != nil && !g.Scripts.OnFollow(&p.Creature, target)
	if g.livePlayer(playerID) != p {
		return false
	}
	if !denied && g.CreatureByID(targetID) == target && p.setFollowCreatureBase(target) {
		return true
	}
	p.setFollowCreature(nil)
	p.setAttackedTarget(nil)
	if !denied {
		p.SendCancelMessage(enums.RET_THEREISNOWAY)
	}
	p.sendCancelTarget()
	p.cancelNextWalk = true
	return false
}

func (p *Player) setAttackedTarget(target *Creature) bool {
	if !p.setAttackedCreature(target) {
		p.sendCancelTarget()
		return false
	}
	if p.chase == CHASEMODE_FOLLOW && target != nil {
		if p.followed != target {
			p.setFollowCreature(target)
		}
	} else {
		p.setFollowCreature(nil)
	}
	if target != nil && p.g.hasTaskQueue() {
		id, g := p.id, p.g
		g.postTask(func() { g.checkCreatureAttack(id) })
	}
	return true
}

func (p *Player) goToFollowCreature() {
	if p.walkTask != nil {
		return
	}
	target := p.followed
	if target == nil {
		return
	}
	path, found := p.followPath(target.Position())
	p.walkDirs = path
	if found {
		p.hasFollowPath = true
		p.startAutoWalk(path)
	} else {
		p.hasFollowPath = false
	}
}

func (p *Player) thinkFollowPath(interval uint32) {
	if p.followed != nil {
		p.followTicks += interval
		if p.forceFollowUpdate || p.followTicks >= 2000 {
			p.followTicks, p.forceFollowUpdate, p.updatingFollowPath = 0, false, true
		}
	}
	if p.updatingFollowPath {
		p.updatingFollowPath = false
		p.goToFollowCreature()
	}
}

func (g *Game) postPlayerWalkUpdate(id uint32) {
	if !g.hasTaskQueue() {
		return
	}
	g.postTask(func() {
		if p := g.livePlayer(id); p != nil && p.health > 0 {
			p.goToFollowCreature()
		}
	})
}

// An unattached game runs postTask inline, so callers can skip it for queue-only work.
func (g *Game) hasTaskQueue() bool { return g.sched != nil || g.queue != nil }

// A valid path can be empty when the player is already in range.
func (p *Player) followPath(to position.Position) ([]position.Direction, bool) {
	path, ok := p.g.getPathToEx(&p.Creature, to, p.pathSearchParams())
	if !ok {
		return nil, false
	}
	return path, true
}

func (g *Game) combatSight(a, b position.Position) bool {
	return a.Z == b.Z && (g.combatRay(a, b) || g.combatRay(b, a))
}

// The 3777 ray ignores the endpoints and repeats the check in reverse on failure.
func (g *Game) combatRay(a, b position.Position) bool {
	x, y := int32(a.X), int32(a.Y)
	ex, ey := int32(b.X), int32(b.Y)
	dx, dy := abs32(ex-x), abs32(ey-y)
	steep := dy > dx
	if steep {
		x, y, ex, ey, dx, dy = y, x, ey, ex, dy, dx
	}
	sx, sy := int32(1), int32(1)
	if x > ex {
		sx = -1
	}
	if y > ey {
		sy = -1
	}
	var err int32
	for i := int32(1); i < dx; i++ {
		x += sx
		err += dy
		if 2*err >= dx {
			y += sy
			err -= dx
		}
		rx, ry := x, y
		if steep {
			rx, ry = y, x
		}
		if t := g.Map.GetTile(rx, ry, int32(a.Z)); t != nil && t.hasProperty(BLOCKPROJECTILE) {
			return false
		}
	}
	return true
}
