// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"math"
	"sort"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

const (
	eventCreatureCount         = 10
	eventCreatureThinkInterval = 500 // Creature think interval in milliseconds.
	eventCheckCreatureInterval = eventCreatureThinkInterval / eventCreatureCount
	playerRangeID              = 0x10000000
)

func (g *Game) initCreature(c *Creature, name string) {
	c.g = g
	c.name, c.nameDesc = name, name
	c.autoID = g.allocAutoID()
	c.direction = position.SOUTH
	c.health, c.healthMax = 1000, 1000
	c.baseSpeed = 220
	c.lastStepCost = 1
	c.masterRadius = ^uint32(0)
	c.checkVector = -1
	c.storage = make(map[uint32]string)
	c.lootDrop, c.skillLoss = lootDropFull, true
}

func (g *Game) allocAutoID() uint32 {
	g.nextAutoID++
	if g.nextAutoID >= 0xFFFFFF {
		g.nextAutoID = 1000
	}
	for {
		if _, used := g.usedAutoIDs[g.nextAutoID]; !used {
			break
		}
		if g.nextAutoID >= 0xFFFFFF {
			g.nextAutoID = 1000
		} else {
			g.nextAutoID++
		}
	}
	g.usedAutoIDs[g.nextAutoID] = struct{}{}
	return g.nextAutoID
}

func (g *Game) releaseAutoID(c *Creature) {
	delete(g.usedAutoIDs, c.autoID)
}

func (c *Creature) setID() {
	if c.id == 0 {
		if c.npc != nil {
			c.id = c.autoID | npcRangeID
		} else if c.monster != nil {
			c.id = c.autoID | 0x40000000
		} else {
			c.id = c.autoID | playerRangeID
		}
	}
}

// SetDirection sets the creature's facing direction.
func (c *Creature) SetDirection(d position.Direction) { c.direction = d }

// SetNoMove controls whether the creature can initiate movement.
func (c *Creature) SetNoMove(v bool) {
	c.cannotMove = v
	c.cancelNextWalk = true
}

// Reserved storage keys may unlock outfits or log a warning, and are never persisted.
func (c *Creature) SetStorage(key uint32, value string) bool {
	if c.player != nil && inReservedStorage(key) {
		return c.player.setReservedStorage(key, value)
	}
	c.storage[key] = value
	return true
}

// StorageByKey returns a numeric or literal storage value.
func (c *Creature) StorageByKey(key persist.StorageKey) (string, bool) {
	if number, ok := key.Uint32(); ok {
		return c.Storage(number)
	}
	value, ok := c.textStorage[key]
	return value, ok
}

// SetStorageByKey stores a value for a valid numeric or literal key.
func (c *Creature) SetStorageByKey(key persist.StorageKey, value string) bool {
	if number, ok := key.Uint32(); ok {
		return c.SetStorage(number, value)
	}
	if !key.Valid() {
		return false
	}
	if c.textStorage == nil {
		c.textStorage = make(map[persist.StorageKey]string)
	}
	c.textStorage[key] = value
	return true
}

// EraseStorageByKey removes a numeric or literal storage value.
func (c *Creature) EraseStorageByKey(key persist.StorageKey) {
	if number, ok := key.Uint32(); ok {
		c.EraseStorage(number)
		return
	}
	delete(c.textStorage, key)
}

// StackPos returns the creature's client stack position on its tile.
func (c *Creature) StackPos() uint32 {
	if c.tile == nil {
		return 0
	}
	if i := c.tile.indexOfCreature(c); i > 0 {
		return uint32(i)
	}
	return 0
}

// IsMonster reports whether the creature has monster state.
func (c *Creature) IsMonster() bool { return c.monster != nil }

// EraseStorage removes the creature's entry for a storage key.
func (c *Creature) EraseStorage(key uint32) {
	delete(c.storage, key)
	if c.player != nil && inReservedStorage(key) {
		log.Printf("[Warning - Player::eraseStorage] Unknown reserved key: %d for player: %s", key, c.name)
	}
}

// StorageKeys returns keys in ascending order.
func (c *Creature) StorageKeys() []uint32 {
	out := make([]uint32, 0, len(c.storage))
	for k := range c.storage {
		out = append(out, k)
	}
	sortU32(out)
	return out
}

func inReservedStorage(key uint32) bool {
	const start, size = 10000000, 10000000
	return key >= start && key-start < size
}

// RegisterEvent attaches a named script event to the creature.
func (c *Creature) RegisterEvent(name string) bool {
	for _, n := range c.events {
		if n == name {
			return false
		}
	}
	c.events = append(c.events, name)
	return true
}

// UnregisterEvent detaches a named script event from the creature.
func (c *Creature) UnregisterEvent(name string) bool {
	for i, n := range c.events {
		if n == name {
			c.events = append(c.events[:i], c.events[i+1:]...)
			return true
		}
	}
	return false
}

func (c *Creature) cleanupRemovedCreature() {
	c.assignAttacked(nil)
	if p := c.player; p != nil {
		p.followed, p.updatingFollowPath = nil, false
	}
	c.g.RemoveConditions(c, false)
	for _, summon := range c.Summons() {
		summon.setAttackedCreature(nil)
		summon.setMaster(nil)
	}
	c.events = nil
	c.stopEventWalk()
}

func (c *Creature) stepDuration() int32 {
	if c.removed {
		return 0
	}
	speed := c.StepSpeed()
	if speed <= 0 {
		return 0
	}
	t := c.tile
	if t == nil || t.ground == nil {
		return 0
	}
	return int32((1000*int64(c.g.Items.Get(int32(t.ground.ID)).Speed))/int64(speed)) * int32(c.lastStepCost)
}

func (c *Creature) timeSinceLastMove() int64 {
	if c.lastStep != 0 {
		return c.g.now() - c.lastStep
	}
	return math.MaxInt64
}

func (c *Creature) walkDelay() int32 {
	if c.lastStep != 0 {
		return c.stepDuration() - int32(c.g.now()-c.lastStep)
	}
	return 0
}

func (c *Creature) eventStepTicks(onlyDelay bool) int64 {
	if d := int64(c.walkDelay()); d > 0 {
		return d
	}
	if !onlyDelay {
		return int64(c.stepDuration())
	}
	return 1
}

func (c *Creature) startAutoWalk(dirs []position.Direction) bool {
	if c.player != nil && c.cannotMove {
		c.player.sendCancelWalk()
		return false
	}
	c.walkDirs = append([]position.Direction(nil), dirs...)
	c.addEventWalk(len(dirs) == 1)
	return true
}

func (c *Creature) addEventWalk(firstStep bool) {
	c.cancelNextWalk = false
	if c.StepSpeed() < 1 || c.eventWalk != 0 {
		return
	}
	ticks := c.eventStepTicks(firstStep)
	if ticks < 1 {
		return
	}
	if ticks == 1 {
		c.g.checkCreatureWalk(c.id)
	}
	id := c.id
	c.eventWalk = c.g.addEvent(time.Duration(ticks)*time.Millisecond, func() { c.g.checkCreatureWalk(id) })
}

func (c *Creature) stopEventWalk() {
	if c.eventWalk == 0 {
		return
	}
	c.g.stopEvent(c.eventWalk)
	c.eventWalk = 0
}

func (c *Creature) nextStep() (position.Direction, bool) {
	if len(c.walkDirs) == 0 {
		if c.npc != nil {
			return c.g.npcWalkStep(c.npc)
		}
		return 0, false
	}
	d := c.walkDirs[0]
	c.walkDirs = c.walkDirs[1:]
	d = c.onWalkDirection(d)
	if c.player != nil { // Cancel a pending action after processing the walk step.
		c.player.setNextActionTask(0)
	}
	return d, true
}

// Say Hicks! before moving. Roll 2 preserves the original direction.
func (c *Creature) onWalkDirection(dir position.Direction) position.Direction {
	if !c.HasCondition(conditionDrunk, 0) {
		return dir
	}
	r := c.g.roll(0, 16, tools.DistroUniform)
	if r > 4 {
		return dir
	}
	switch r {
	case 0:
		dir = position.NORTH
	case 1:
		dir = position.WEST
	case 3:
		dir = position.SOUTH
	case 4:
		dir = position.EAST
	}
	c.g.internalCreatureSay(c, enums.SPEAK_MONSTER_SAY, "Hicks!", c.IsGhost())
	return dir
}

func (c *Creature) onWalk() {
	if c.walkDelay() <= 0 {
		flags := uint32(FLAG_IGNOREFIELDDAMAGE)
		var d position.Direction
		var ok bool
		if c.monster != nil {
			d, ok = c.monster.nextWalkStep(&flags)
		} else {
			d, ok = c.nextStep()
		}
		if !ok {
			c.stopEventWalk()
			if c.player != nil {
				c.player.onWalkComplete()
			}
		} else {
			if c.monster != nil {
				c.monster.pushObstacles(d)
			}
			if c.g.internalMoveCreatureDir(c, d, flags) != enums.RET_NOERROR {
				if c.monster != nil {
					c.monster.forceFollowUpdate = true
				} else if c.player != nil {
					c.player.forceFollowUpdate = true
				} else if c.npc != nil {
					c.npc.forceFollowUpdate = true
				}
			}
		}
	}
	if c.cancelNextWalk {
		c.cancelNextWalk = false
		c.walkDirs = nil
		if c.player != nil {
			c.player.onWalkAborted()
		}
	}
	if c.eventWalk != 0 {
		c.eventWalk = 0
		c.addEventWalk(false)
	}
}

func creatureCanSee(origin, target position.Position, rangeX, rangeY uint32) bool {
	dz := int32(origin.Z) - int32(target.Z)
	if origin.Z <= 7 && target.Z > 7 || origin.Z >= 8 && abs32(dz) > 2 {
		return false
	}
	x, y, offset := uint32(origin.X), uint32(origin.Y), uint32(dz)
	tx, ty := uint32(target.X), uint32(target.Y)
	return tx >= x-rangeX+offset && tx <= x+rangeX+offset &&
		ty >= y-rangeY+offset && ty <= y+rangeY+offset
}

func (c *Creature) onCreatureMove(mover *Creature, newPos, oldPos position.Position, teleport bool) {
	if mover != c {
		return
	}
	c.lastStep = c.g.now()
	c.lastStepCost = 1
	c.lastPos = oldPos
	if !teleport {
		if abs32(int32(newPos.X)-int32(oldPos.X)) >= 1 && abs32(int32(newPos.Y)-int32(oldPos.Y)) >= 1 {
			c.lastStepCost = 3
		}
	} else {
		c.stopEventWalk()
	}
	// Collect summons before removing them. The distance check includes the original Y offset of -1.
	g := c.g
	if len(c.summons) != 0 && (!g.cfgBool(config.TeleportSummons) || g.cfgBool(config.TeleportPlayerSummons) && c.player == nil) {
		var despawn []*Creature
		for _, summon := range c.summons {
			pos := summon.Position()
			if abs32(int32(pos.Z)-int32(newPos.Z)) > 2 ||
				max(abs32(int32(newPos.X)-int32(pos.X)), abs32(int32(newPos.Y)-1-int32(pos.Y))) > 30 {
				despawn = append(despawn, summon)
			}
		}
		for _, summon := range despawn {
			g.removeCreature(summon, true)
		}
	}
}

func (g *Game) checkCreatureWalk(id uint32) {
	c := g.creatures[id]
	if c == nil || c.health < 1 {
		return
	}
	c.onWalk()
	g.cleanup()
}

func (g *Game) addCreatureCheck(c *Creature) {
	if c.IsRemoved() {
		return
	}
	c.checked = true
	if c.checkVector >= 0 {
		return
	}
	g.checkAdd = append(g.checkAdd, c)
	c.checkVector = g.randRange(0, eventCreatureCount-1)
}

func (g *Game) removeCreatureCheck(c *Creature) {
	if c.checkVector == -1 {
		return
	}
	c.checked = false
}

// Check one tenth of the creatures every 50 ms, so each thinks every 500 ms.
func (g *Game) checkCreatures() {
	g.addEvent(eventCheckCreatureInterval*time.Millisecond, g.checkCreatures)
	g.checkIndex++
	if g.checkIndex == eventCreatureCount {
		g.checkIndex = 0
	}
	for _, c := range g.checkAdd {
		g.checkVecs[c.checkVector] = append(g.checkVecs[c.checkVector], c)
	}
	clear(g.checkAdd)
	g.checkAdd = g.checkAdd[:0]
	vec := g.checkVecs[g.checkIndex]
	keep := vec[:0]
	for _, c := range vec {
		if !c.checked {
			c.checkVector = -1
			continue
		}
		if !g.sessionPlayerReserved(c.player) && (c.health > 0 || !g.creatureOnDeath(c)) {
			g.creatureThink(c, eventCreatureThinkInterval)
		}
		keep = append(keep, c)
	}
	for i := len(keep); i < len(vec); i++ {
		vec[i] = nil
	}
	g.checkVecs[g.checkIndex] = keep
	g.cleanup()
}

// Start schedules the recurring game checks.
func (g *Game) Start() {
	g.addEvent(decayInterval*time.Millisecond, g.checkDecay)
	// r3777 waits one full think interval before starting the bucket rotation.
	g.addEvent(eventCreatureThinkInterval*time.Millisecond, g.checkCreatures)
	g.addEvent(lightInterval, g.checkLight)
	g.scheduleGlobalSave()
}

func (g *Game) creatureThink(c *Creature, interval uint32) {
	if m := c.monster; m != nil && !m.walkCacheLoaded {
		m.walkCacheLoaded = true
		m.refreshWalkCache()
	}
	if p := c.player; p != nil {
		p.revalidateTargets()
	}
	if m := c.monster; m != nil {
		m.revalidateTargets() // Revalidate targets before route, attack, condition and script handling.
	}
	if n := c.npc; n != nil {
		n.revalidateFollow()
	}
	c.blockTicks += interval
	if c.blockTicks >= 1000 {
		c.blockTicks = 0
		c.blockCount = min(2, c.blockCount+1)
	}
	if p := c.player; p != nil {
		p.thinkFollowPath(interval)
	}
	if n := c.npc; n != nil {
		n.thinkFollowPath(interval)
	}
	if c.monster == nil {
		g.checkCreatureAttack(c.id)
	} else {
		c.monster.thinkFollowPath(interval)
		c.monster.attack(interval)
	}
	c.tickConditions(interval)
	if len(c.events) > 0 && g.Scripts != nil {
		g.Scripts.OnThink(c, interval)
	}
	if p := c.player; p != nil {
		p.onThink(interval)
	}
	if c.npc != nil {
		g.npcThink(c.npc)
	}
	if c.monster != nil {
		g.monsterThink(c.monster, interval)
	}
}

func (g *Game) addEvent(d time.Duration, f func()) dispatch.EventID {
	if g.sched != nil {
		return g.sched.AddEvent(d, f)
	}
	if g.queue == nil {
		return 0
	}
	return g.queue.AddEvent(d, f)
}

func (g *Game) stopEvent(id dispatch.EventID) {
	if g.sched != nil {
		g.sched.StopEvent(id)
		return
	}
	if g.queue != nil {
		g.queue.StopEvent(id)
	}
}

func (p *Player) sendCancelWalk() {
	p.sendStatusToCast(func(c PlayerStatusClient) { c.SendCancelWalk() })
}

func sortU32(v []uint32) { sort.Slice(v, func(i, j int) bool { return v[i] < v[j] }) }

// IsPushable reports whether the creature can be displaced by a push.
func (c *Creature) IsPushable() bool {
	switch {
	case c.player != nil:
		return !c.player.IsAccountManager() && !c.player.HasFlag(enums.PlayerFlag_CannotBePushed) && c.walkDelay() <= 0
	case c.monster != nil:
		return c.monster.typ().Pushable && c.baseSpeed > 0
	case c.npc != nil:
		return false
	}
	return c.walkDelay() <= 0
}
