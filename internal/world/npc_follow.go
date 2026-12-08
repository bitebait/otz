// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/position"

// Only an unchanged, non-nil follow target can return early without touching the route.
// Update the route inline only while the NPC is alive.
func (n *NPC) setFollowCreature(target *Creature) bool {
	if target != nil {
		if n.followed == target {
			return true
		}
		pos := target.Position()
		if n.tile == nil || !npcCanSee(n, pos) {
			n.followed = nil
			return false
		}
		if len(n.walkDirs) > 0 {
			n.walkDirs = nil
		}
		n.hasFollowPath, n.forceFollowUpdate = false, false
		n.followed, n.updatingFollowPath = target, true
	} else {
		n.followed, n.updatingFollowPath = nil, false
	}
	if n.health > 0 {
		n.goToFollowCreature()
	}
	return true
}

// Scheduling a walk leaves the path-refresh flag for think.
func (n *NPC) goToFollowCreature() {
	target := n.followed
	if target == nil {
		return
	}
	path, ok := n.g.getPathToEx(&n.Creature, target.Position(), n.followPathParams())
	n.walkDirs = path
	if ok {
		n.hasFollowPath = true
		n.startAutoWalk(path)
	} else {
		n.hasFollowPath = false
	}
}

func (n *NPC) followPathParams() findPathParams {
	fpp := newFindPathParams()
	fpp.fullPathSearch = !n.hasFollowPath
	fpp.clearSight = true
	fpp.maxSearchDist = 12
	fpp.minTargetDist, fpp.maxTargetDist = 1, 1
	return fpp
}

func (n *NPC) revalidateFollow() {
	if f := n.followed; f != nil && n.master != f && !n.CanSeeCreature(f) {
		n.setFollowCreature(nil)
	}
}

// Follow refresh accumulates in uint32 milliseconds, with a 2000 ms period.
func (n *NPC) thinkFollowPath(interval uint32) {
	if n.followed != nil {
		n.followTicks += interval
		if n.forceFollowUpdate || n.followTicks >= 2000 {
			n.followTicks, n.forceFollowUpdate, n.updatingFollowPath = 0, false, true
		}
	}
	if n.updatingFollowPath {
		n.updatingFollowPath = false
		n.goToFollowCreature()
	}
}

func (n *NPC) followMoved(mover *Creature, newPos, oldPos position.Position) {
	f := n.followed
	if f == nil || (mover != f && mover != &n.Creature) {
		return
	}
	if n.hasFollowPath {
		n.updatingFollowPath = true
		n.g.postNPCWalkUpdate(n.id)
	}
	if newPos.Z != oldPos.Z || !npcCanSee(n, f.Position()) {
		n.setFollowCreature(nil)
	}
}

func (g *Game) postNPCWalkUpdate(id uint32) {
	if !g.hasTaskQueue() {
		return
	}
	g.postTask(func() {
		if c := g.CreatureByID(id); c != nil && c.npc != nil && c.health > 0 {
			c.npc.goToFollowCreature()
		}
	})
}
