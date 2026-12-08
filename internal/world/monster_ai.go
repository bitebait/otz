// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func (m *monster) sees(pos position.Position) bool {
	return creatureCanSee(m.c.Position(), pos, maxViewportX, maxViewportY)
}

func (m *monster) setAttackPlayer(enabled bool) {
	m.ignorePlayers = !enabled
	if !enabled && m.attacked != nil && m.attacked.player != nil {
		m.setFollowTarget(nil)
		m.c.setAttackedCreature(nil)
		m.onAttackedCreatureDisappear()
	}
	m.refreshTargets()
}

func (m *monster) addAttackList(name string) {
	m.attackNames = append(m.attackNames, name)
	m.refreshTargets()
}

func (m *monster) isFriend(c *Creature) bool {
	if c == m.c {
		return true
	}
	if slices.Contains(m.attackNames, c.Name()) {
		return false
	}
	if m.ignorePlayers && c.player != nil {
		return true
	}
	master := m.c.master
	if master == nil || master.player == nil {
		return c.monster != nil && c.master == nil
	}
	friend := c.combatPlayer()
	return friend != nil && (friend == master.player || friend.party != nil && friend.party == master.player.party ||
		master.player.isAlly(friend))
}

func (m *monster) isOpponent(c *Creature) bool {
	if c == m.c {
		return false
	}
	if slices.Contains(m.attackNames, c.Name()) {
		return true
	}
	if m.ignorePlayers && c.player != nil {
		return false
	}
	master := m.c.master
	return master != nil && master.player != nil && c != master ||
		c.player != nil && !c.player.HasFlag(enums.PlayerFlag_IgnoredByMonsters) ||
		c.master != nil && c.master.player != nil
}

func (m *monster) isTarget(c *Creature) bool {
	return c != nil && !c.removed && c.tile != nil && c.health > 0 && c.attackable() &&
		c.combatZone() != TILESTATE_PROTECTIONZONE && c.Position().Z == m.c.Position().Z &&
		m.c.CanSeeCreature(c)
}

func (m *monster) found(c *Creature, front bool, friends, targets map[*Creature]struct{}) {
	if c == m.c || c.removed {
		return
	}
	if m.isFriend(c) {
		m.friends = addFoundCreature(m.friends, c, false, friends)
	}
	if m.isOpponent(c) {
		m.targets = addFoundCreature(m.targets, c, front, targets)
	}
	m.updateIdle()
}

func addFoundCreature(list []*Creature, c *Creature, front bool, index map[*Creature]struct{}) []*Creature {
	if index != nil {
		if _, seen := index[c]; seen {
			return list
		}
		index[c] = struct{}{}
	} else if slices.Contains(list, c) {
		return list
	}
	if front {
		return slices.Insert(list, 0, c)
	}
	return append(list, c)
}

func (m *monster) forget(c *Creature) {
	m.friends = slices.DeleteFunc(m.friends, func(other *Creature) bool { return other == c })
	m.targets = slices.DeleteFunc(m.targets, func(other *Creature) bool { return other == c })
	m.clearCombatTarget(c)
	m.updateIdle()
}

func (m *monster) clearCombatTarget(c *Creature) {
	if m.attacked == c {
		m.c.setAttackedCreature(nil)
		m.onAttackedCreatureDisappear()
	}
	if m.followed == c {
		m.setFollowTarget(nil)
	}
}

func (m *monster) onAttackedCreatureDisappear() {
	m.attackTicks, m.extraMelee = 0, true
}

// Leave an unattackable follow target in the target list until it leaves view.
func (m *monster) revalidateTargets() {
	c := m.c
	if f := m.followed; f != nil && c.master != f && !c.CanSeeCreature(f) {
		m.clearCombatTarget(f)
	}
	if a := m.attacked; a != nil && c.master != a && !c.CanSeeCreature(a) {
		m.clearCombatTarget(a)
	}
}

func (m *monster) refreshTargets() {
	valid := func(c *Creature) bool { return !c.removed && c.health > 0 && m.sees(c.Position()) }
	m.targets = slices.DeleteFunc(m.targets, func(c *Creature) bool { return !valid(c) || !m.isOpponent(c) })
	m.friends = slices.DeleteFunc(m.friends, func(c *Creature) bool { return !valid(c) || !m.isFriend(c) })
	var friends, targets map[*Creature]struct{}
	for _, c := range m.c.g.spectators(m.c.Position()) {
		if c == m.c || c.removed || !m.sees(c.Position()) {
			continue
		}
		if friends == nil && len(m.friends)+len(m.targets) != 0 {
			friends = make(map[*Creature]struct{}, len(m.friends))
			for _, friend := range m.friends {
				friends[friend] = struct{}{}
			}
			targets = make(map[*Creature]struct{}, len(m.targets))
			for _, target := range m.targets {
				targets[target] = struct{}{}
			}
		}
		m.found(c, false, friends, targets)
		// Going idle clears both ordered lists.
		if len(m.friends)+len(m.targets) == 0 {
			friends, targets = nil, nil
		}
	}
}

func (m *monster) appear(c *Creature) {
	if c != m.c {
		m.enter(c)
		return
	}
	if master := c.master; master != nil {
		m.masterInRange = m.sees(master.Position())
	}
	m.refreshTargets()
	m.updateIdle()
}

func (m *monster) enter(c *Creature) {
	if c == m.c.master {
		m.masterInRange = true
		m.updateIdle()
	}
	m.found(c, true, nil, nil)
}

func (m *monster) disappear(c *Creature) {
	m.clearCombatTarget(c)
	if c != m.c {
		m.leave(c)
		return
	}
	if m.spawn != nil {
		m.c.g.scheduleSpawnCheck(m.spawn)
	}
	m.setIdle(true)
}

func (m *monster) leave(c *Creature) {
	if c == m.c.master {
		g := m.c.g
		if !g.cfgBool(config.TeleportSummons) && (c.player == nil || !g.cfgBool(config.TeleportPlayerSummons)) {
			m.masterInRange = false
			m.updateIdle()
		} else if !g.monsterTeleportToMaster(m.c, c) {
			m.teleportToMaster = true
		}
	}
	if m.isFriend(c) {
		if i := slices.Index(m.friends, c); i >= 0 {
			m.friends = slices.Delete(m.friends, i, i+1)
		}
	}
	if m.isOpponent(c) {
		if i := slices.Index(m.targets, c); i >= 0 {
			m.targets = slices.Delete(m.targets, i, i+1)
			if len(m.targets) == 0 {
				m.updateIdle()
			}
		}
	}
}

func (m *monster) moved(c *Creature, oldPos, newPos position.Position, oldZone, newZone TileFlags) {
	changedFloor := oldPos.Z != newPos.Z
	// Process the moving monster's zone change before its follow and attack updates.
	if c == m.c && oldZone != newZone && newZone == TILESTATE_PROTECTIONZONE && m.attacked != nil {
		m.clearCombatTarget(m.attacked)
	}
	// Post a follow route refresh before invalidating the followed creature.
	if target := m.followed; target != nil && (c == m.c || c == target) {
		if m.hasFollowPath {
			// Keep the path-refresh flag until the movement has finished.
			m.updatingFollowPath = true
			m.c.g.postMonsterFollowUpdate(m.c.id)
		}
		if changedFloor || !m.sees(target.Position()) {
			m.clearCombatTarget(target)
		}
	}
	if target := m.attacked; target != nil && (c == m.c || c == target) {
		if !changedFloor && m.sees(target.Position()) {
			if m.extraMelee {
				m.c.g.postMonsterSwing(m.c.id)
			}
			// Check the attacked creature's new zone after scheduling the attack.
			if oldZone != newZone && target.combatZone() == TILESTATE_PROTECTIONZONE {
				m.clearCombatTarget(target)
			}
		} else {
			m.clearCombatTarget(target)
		}
	}
	if c == m.c {
		if master := c.master; master != nil {
			m.masterInRange = m.sees(master.Position())
		}
		m.refreshTargets()
		m.updateIdle()
		return
	}
	seesNew, sawOld := m.sees(newPos), m.sees(oldPos)
	switch {
	case seesNew && !sawOld:
		m.enter(c)
	case !seesNew && sawOld:
		m.leave(c)
	}
	if c == m.c.master && seesNew {
		m.masterInRange = true
	}
	m.updateIdle()
	if m.followed == nil && m.c.master == nil && m.isOpponent(c) {
		m.chooseTarget(c)
	}
}

// updateIdle keeps monsters with active conditions on the creature check list.
func (m *monster) updateIdle() {
	c := m.c
	idle := false
	if len(c.conditions) == 0 {
		if master := c.master; master != nil {
			idle = !m.masterInRange && !m.teleportToMaster || master.monster != nil && master.monster.idle
		} else {
			idle = len(m.targets) == 0 && !m.ignorePlayers
		}
	}
	m.setIdle(idle)
}

func (m *monster) setIdle(idle bool) {
	c := m.c
	if c.tile == nil || c.removed || c.health <= 0 {
		return
	}
	m.idle = idle
	if idle {
		c.onIdleStatus()
		m.targets, m.friends = nil, nil
		c.g.removeCreatureCheck(c)
	} else {
		c.g.addCreatureCheck(c)
	}
}

func distanceXY(a, b position.Position) int32 {
	return max(abs32(int32(a.X)-int32(b.X)), abs32(int32(a.Y)-int32(b.Y)))
}

func (m *monster) despawnAt(p position.Position) bool {
	if m.spawn == nil || m.typ().IsLureable {
		return false
	}
	g, c := m.c.g, m.c
	radius := g.cfgNum(config.DefaultDespawnradius)
	if radius == 0 {
		return false
	}
	if radius != -1 && distanceXY(p, c.masterPos) > radius {
		return true
	}
	floors := g.cfgNum(config.DefaultDespawnrange)
	return floors != 0 && abs32(int32(p.Z)-int32(c.masterPos.Z)) > floors
}

func (m *monster) fleeing() bool {
	return m.c.health <= m.typ().RunAwayHealth
}

func (m *monster) canAttackFrom(pos position.Position, c *Creature) bool {
	if !m.typ().IsHostile {
		return true
	}
	for _, spell := range m.typ().Attacks {
		if spell.Range != 0 && distanceXY(pos, c.Position()) <= int32(spell.Range) {
			return m.c.g.isSightClear(pos, c.Position(), true)
		}
	}
	return false
}

func (m *monster) chooseTarget(target *Creature) bool {
	if !m.isTarget(target) || !slices.Contains(m.targets, target) {
		return false
	}
	if m.typ().IsHostile || m.c.master != nil {
		if m.c.setAttackedCreature(target) && m.c.master == nil && (m.c.g.sched != nil || m.c.g.queue != nil) {
			m.c.g.postMonsterSwing(m.c.id)
		}
	}
	return m.setFollowTarget(target)
}

type monsterTargetSearch uint8

const (
	searchTargetDefault monsterTargetSearch = iota
	searchTargetRandom
	searchTargetAttackRange
	searchTargetNearest
)

func (m *monster) selectTarget(search monsterTargetSearch) {
	var candidates []*Creature
	pos := m.c.Position()
	for _, c := range m.targets {
		if c == m.followed || !m.isTarget(c) {
			continue
		}
		if search == searchTargetRandom || m.canAttackFrom(pos, c) {
			candidates = append(candidates, c)
		}
	}
	if search == searchTargetNearest {
		if len(candidates) != 0 {
			selected := candidates[0]
			for _, c := range candidates[1:] {
				if distanceXY(pos, c.Position()) < distanceXY(pos, selected.Position()) {
					selected = c
				}
			}
			if m.chooseTarget(selected) {
				return
			}
		}
	} else if len(candidates) != 0 {
		m.chooseTarget(candidates[m.c.g.monsterRoll(0, int32(len(candidates))-1)])
		return
	} else if search == searchTargetAttackRange {
		return
	}
	for _, c := range m.targets {
		if c != m.followed && m.chooseTarget(c) {
			return
		}
	}
}

func (g *Game) monsterThink(m *monster, interval uint32) {
	c := m.c
	if c.tile == nil || c.health <= 0 {
		return
	}
	if m.despawnAt(c.Position()) {
		g.removeCreature(c, true)
		return
	}
	m.updateCombatTarget()
	m.updateIdle()
	if m.idle {
		return
	}
	owner := c.master
	if owner != nil && m.teleportToMaster && g.monsterTeleportToMaster(c, owner) {
		m.teleportToMaster = false
	}
	c.addEventWalk(false)
	m.decideTarget(owner)
	m.changeTarget(interval)
	m.yell(interval)
	m.defend(interval)
}

func (m *monster) updateCombatTarget() {
	c := m.c
	if t := m.attacked; t != nil && (t != c || c.master == nil) {
		switch {
		case t.removed || t.health <= 0 || !m.sees(t.Position()):
			m.forget(t)
		case !m.isTarget(t) || c.master != t && !c.CanSeeCreature(t):
			// Think clears the attack pointer while retaining the target-list entry.
			m.clearCombatTarget(t)
		}
	}
}

func (m *monster) decideTarget(owner *Creature) {
	c := m.c
	if owner != nil {
		switch {
		case m.attacked == nil:
			if target := owner.attackedTarget(); target != nil {
				m.chooseTarget(target)
			} else if m.followed != owner {
				m.setFollowTarget(owner)
			}
		case m.attacked == c:
			m.setFollowTarget(nil)
		case m.followed != m.attacked:
			m.setFollowTarget(m.attacked)
		}
	} else if m.followed == nil || !m.hasFollowPath {
		m.selectTarget(searchTargetDefault)
	} else if m.fleeing() && m.attacked != nil && !m.canAttackFrom(c.Position(), m.attacked) {
		m.selectTarget(searchTargetAttackRange)
	}
}

func (g *Game) monsterTeleportToMaster(c, owner *Creature) bool {
	old := c.Position()
	to := g.getClosestFreeTile(c, owner.Position(), true, true)
	if g.internalTeleport(c, nil, to, true, FLAG_NOLIMIT, true) != enums.RET_NOERROR {
		return false
	}
	g.addMagicEffect(old, uint8(enums.MAGIC_EFFECT_POFF))
	g.addMagicEffect(c.Position(), uint8(enums.MAGIC_EFFECT_TELEPORT))
	return true
}

// A new valid follow target resets the route. A null or invalid target leaves an existing route intact.
func (m *monster) setFollowTarget(target *Creature) bool {
	if target == nil {
		m.followed, m.updatingFollowPath = nil, false
		m.updateFollowPath()
		return true
	}
	if target == m.followed {
		return true
	}
	if target.Position().Z != m.c.Position().Z || !m.sees(target.Position()) {
		m.followed = nil
		return false
	}
	m.c.walkDirs = nil
	m.hasFollowPath, m.forceFollowUpdate = false, false
	m.followed, m.updatingFollowPath = target, true
	m.updateFollowPath()
	return true
}

// Accumulate the two-second refresh timer only while following a creature.
func (m *monster) thinkFollowPath(interval uint32) {
	if m.followed != nil {
		m.followTicks += interval
		if m.forceFollowUpdate || m.followTicks >= 2000 {
			m.followTicks, m.forceFollowUpdate, m.updatingFollowPath = 0, false, true
		}
	}
	if m.updatingFollowPath {
		m.updatingFollowPath = false
		m.updateFollowPath()
	}
}

func (m *monster) followPathParams(target *Creature) findPathParams {
	fpp := newFindPathParams()
	fpp.maxSearchDist = 12
	fpp.minTargetDist, fpp.maxTargetDist = 1, m.typ().TargetDistance
	fpp.fullPathSearch = fpp.maxTargetDist <= 1 || !m.canAttackFrom(m.c.Position(), target)
	switch {
	case target == m.c.master:
		fpp.maxTargetDist, fpp.fullPathSearch = 2, true
	case m.c.master == nil && m.fleeing():
		fpp.maxTargetDist, fpp.clearSight, fpp.fullPathSearch, fpp.keepDistance = maxViewportX, false, false, true
	}
	return fpp
}

func (m *monster) updateFollowPath() {
	c, target := m.c, m.followed
	if target == nil {
		return
	}
	if target == c || c.tile == nil || target.IsRemoved() || target.Position().Z != c.Position().Z {
		m.hasFollowPath = false
		return
	}
	// Only walk scheduling checks for zero speed.
	path, ok := c.g.getPathToEx(c, target.Position(), m.followPathParams(target))
	m.hasFollowPath = ok
	if ok {
		c.startAutoWalk(path)
	} else {
		c.walkDirs = nil
	}

	target = m.followed
	i := slices.Index(m.targets, target)
	if i < 0 {
		return
	}
	m.targets = slices.Delete(m.targets, i, i+1)
	if m.hasFollowPath {
		m.targets = slices.Insert(m.targets, 0, target)
	} else if c.master == nil {
		m.targets = append(m.targets, target)
	}
}

func (m *monster) nextWalkStep(flags *uint32) (position.Direction, bool) {
	c, g := m.c, m.c.g
	if m.idle || c.health <= 0 {
		return 0, false
	}
	target := m.followed
	if c.master == nil && (target == nil || !m.hasFollowPath) {
		if target == nil && c.timeSinceLastMove() <= 1000 {
			return 0, false
		}
		m.randomStepping = true
		dirs := [...]position.Direction{position.NORTH, position.SOUTH, position.WEST, position.EAST}
		g.randShuffle(len(dirs), func(i, j int) { dirs[i], dirs[j] = dirs[j], dirs[i] })
		for _, dir := range dirs {
			if m.canWalkTo(dir) {
				return dir, true
			}
		}
		return 0, false
	}
	m.randomStepping = false
	if dir, ok := c.nextStep(); ok {
		*flags |= FLAG_PATHFINDING
		return dir, true
	}
	m.noteFieldDamageIgnore(false)
	if target != nil && target == m.attacked {
		if m.fleeing() {
			return m.danceStep(target, false)
		}
		if m.typ().StaticAttackChance < uint32(g.monsterRoll(1, 100)) {
			return m.danceStep(target, true)
		}
	}
	return 0, false
}

func (m *monster) canWalkTo(dir position.Direction) bool {
	c := m.c
	pos := nextPosition(dir, c.Position())
	if c.cannotMove || (int32(c.masterRadius) != -1 && m.despawnAt(pos)) {
		return false
	}
	if walkable, known := m.cachedWalkable(pos); known && !walkable {
		return false
	}
	tile := c.g.Map.TileAt(pos)
	if tile == nil || npcSwimmingPool(c.tile) != npcSwimmingPool(tile) ||
		tile.queryAddCreature(c, FLAG_PATHFINDING) != enums.RET_NOERROR {
		return false
	}
	return !slices.ContainsFunc(tile.Creatures(), c.CanSeeCreature)
}

func (m *monster) danceStep(target *Creature, keepAttack bool) (position.Direction, bool) {
	c, g := m.c, m.c.g
	pos, goal := c.Position(), target.Position()
	dist := distanceXY(pos, goal)
	attack := keepAttack && m.canAttackFrom(pos, target)
	dirs := []position.Direction{}
	for _, dir := range []position.Direction{position.NORTH, position.SOUTH, position.EAST, position.WEST} {
		if keepAttack && (dir == position.NORTH && pos.Y < goal.Y || dir == position.SOUTH && pos.Y > goal.Y ||
			dir == position.EAST && pos.X < goal.X || dir == position.WEST && pos.X > goal.X) {
			continue
		}
		to := nextPosition(dir, pos)
		if distanceXY(to, goal) == dist && m.canWalkTo(dir) && (!attack || m.canAttackFrom(to, target)) {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return 0, false
	}
	g.randShuffle(len(dirs), func(i, j int) { dirs[i], dirs[j] = dirs[j], dirs[i] })
	return dirs[g.monsterRoll(0, int32(len(dirs))-1)], true
}

// pushObstacles runs before the movement query.
func (m *monster) pushObstacles(dir position.Direction) {
	c, g := m.c, m.c.g
	t := g.Map.TileAt(nextPosition(dir, c.Position()))
	if t == nil {
		return
	}
	if m.typ().CanPushItems {
		pushed, removed := 0, false
		for i := len(t.DownItems()) - 1; i >= 0; i-- {
			if i >= len(t.items) {
				continue
			}
			it := t.items[i]
			if !it.IsMoveable() || !it.HasProperty(BLOCKPATH) && !it.HasProperty(BLOCKSOLID) {
				continue
			}
			if pushed < 20 && m.pushItem(t, it) {
				pushed++
			} else if g.removeItemWithActor(c, it, -1) == enums.RET_NOERROR {
				removed = true
			}
		}
		if removed {
			g.addMagicEffect(t.pos, uint8(enums.MAGIC_EFFECT_POFF))
		}
	}
	if m.typ().CanPushCreatures {
		blocked := false
		attempted := make(map[*Creature]bool)
		// Movement callbacks can add obstacles, but cannot extend this pass indefinitely.
		for i, remaining := 0, 2*len(t.Creatures()); i < len(t.Creatures()) && remaining > 0; remaining-- {
			other := t.Creatures()[i]
			if other != c && other.monster != nil && other.health > 0 && other.IsPushable() && !attempted[other] {
				attempted[other] = true
				if m.pushCreature(other) && other.tile != t {
					continue
				}
				other.lootDrop = lootDropNone
				other.changeHealth(-other.health)
				blocked = true
			}
			i++
		}
		if blocked {
			g.addMagicEffect(t.pos, uint8(enums.MAGIC_EFFECT_BLOCKHIT))
		}
	}
}

func (m *monster) pushItem(from *Tile, item *Item) bool {
	g := m.c.g
	offsets := [...][2]int32{{-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 1}, {1, -1}, {1, 0}, {1, 1}}
	g.randShuffle(len(offsets), func(i, j int) { offsets[i], offsets[j] = offsets[j], offsets[i] })
	for _, d := range offsets {
		pos := position.Position{X: uint16(int32(from.pos.X) + d[0]), Y: uint16(int32(from.pos.Y) + d[1]), Z: from.pos.Z}
		t := g.Map.TileAt(pos)
		if t != nil && g.canThrowObjectTo(from.pos, pos, true, maxClientRangeX, maxClientRangeY) {
			if ret, _ := g.internalMoveItem(m.c, cyl{t: from}, cyl{t: t}, item, indexWhereever, uint32(item.ItemCount()), 0); ret == enums.RET_NOERROR {
				return true
			}
		}
	}
	return false
}

func (m *monster) pushCreature(other *Creature) bool {
	g := m.c.g
	dirs := [...]position.Direction{position.NORTH, position.SOUTH, position.WEST, position.EAST}
	g.randShuffle(len(dirs), func(i, j int) { dirs[i], dirs[j] = dirs[j], dirs[i] })
	for _, dir := range dirs {
		t := g.Map.TileAt(nextPosition(dir, other.Position()))
		if t != nil && !t.hasProperty(BLOCKPATH) && g.internalMoveCreatureDir(other, dir, 0) == enums.RET_NOERROR {
			return true
		}
	}
	return false
}

func (m *monster) changeTarget(interval uint32) {
	t := m.typ()
	if m.c.master != nil || t.ChangeTargetSpeed <= 0 {
		return
	}
	if m.targetCooldown > 0 {
		m.targetCooldown -= int32(interval)
		if m.targetCooldown > 0 {
			return
		}
		m.targetCooldown, m.targetTicks = 0, uint32(t.ChangeTargetSpeed)
	}
	m.targetTicks += interval
	if m.targetTicks >= uint32(t.ChangeTargetSpeed) {
		m.targetTicks, m.targetCooldown = 0, t.ChangeTargetSpeed
		if t.ChangeTargetChance >= m.c.g.monsterRoll(1, 100) {
			if t.TargetDistance <= 1 {
				m.selectTarget(searchTargetRandom)
			} else {
				m.selectTarget(searchTargetNearest)
			}
		}
	}
}

func (m *monster) yell(interval uint32) {
	t, g := m.typ(), m.c.g
	if t.YellSpeedTicks == 0 {
		return
	}
	m.yellTicks += interval
	if m.yellTicks < t.YellSpeedTicks {
		return
	}
	m.yellTicks = 0
	if len(t.Voices) == 0 || t.YellChance < uint32(g.monsterRoll(1, 100)) {
		return
	}
	voice := t.Voices[g.monsterRoll(0, int32(len(t.Voices))-1)]
	class := enums.SPEAK_MONSTER_SAY
	if voice.Yell {
		class = enums.SPEAK_MONSTER_YELL
	}
	g.internalCreatureSay(m.c, class, voice.Text, false)
}

func (c *Creature) combatPlayer() *Player {
	if c.player != nil {
		return c.player
	}
	if c.master != nil {
		return c.master.player
	}
	return nil
}
