// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

type monster struct {
	idle                      bool
	c                         *Creature
	typeID                    uint32
	standaloneType            *datapack.MonsterType
	spawn                     *spawnGroup
	raid                      *raidRun
	friends, targets          []*Creature
	ignorePlayers             bool
	masterInRange             bool
	teleportToMaster          bool
	attackNames               []string
	attacked, followed        *Creature
	hasFollowPath             bool
	forceFollowUpdate         bool
	updatingFollowPath        bool
	followTicks               uint32
	minCombat, maxCombat      int32
	attackTicks, defenseTicks uint32
	yellTicks, targetTicks    uint32
	targetCooldown            int32
	extraMelee                bool
	randomStepping            bool
	ignoreFieldDamage         bool
	walkCacheLoaded           bool
	walkCache                 [2*maxViewportY + 1][2*maxViewportX + 1]bool
}

func (m *monster) canWalkOnFieldType(combat enums.CombatType) bool {
	t := m.typ()
	switch combat {
	case enums.COMBAT_ENERGYDAMAGE:
		return t.CanWalkOnEnergy
	case enums.COMBAT_FIREDAMAGE:
		return t.CanWalkOnFire
	case enums.COMBAT_EARTHDAMAGE:
		return t.CanWalkOnPoison
	default:
		return true
	}
}

func (m *monster) isIgnoringFieldDamage() bool { return m != nil && m.ignoreFieldDamage }

// Path search caches field tiles with the ignore-damage flag, so a flip has to refresh that cache.
func (m *monster) noteFieldDamageIgnore(on bool) {
	if m.ignoreFieldDamage == on {
		return
	}
	m.ignoreFieldDamage = on
	if m.walkCacheLoaded {
		m.refreshWalkCache()
	}
}

func (m *monster) typ() *datapack.MonsterType {
	if m.typeID == 0 {
		return m.standaloneType
	}
	if catalog := m.c.g.Monsters; catalog != nil {
		if t := catalog.ByID(m.typeID); t != nil {
			return t
		}
	}
	return &datapack.MonsterType{}
}

func (g *Game) monsterType(name string) *datapack.MonsterType {
	if g.Monsters == nil {
		return nil
	}
	return g.Monsters.Get(name)
}

func (g *Game) setMonsterCount(delta int32) {
	g.monsterCount = uint32(int64(g.monsterCount) + int64(delta))
	if g.Status != nil {
		g.Status.SetMonstersOnline(g.monsterCount)
	}
}

// CreateMonster instantiates a loaded monster type and attempts to place it on the map.
func (g *Game) CreateMonster(name string, pos position.Position, extended, forced bool) (uint32, MonsterCreateResult) {
	g.assertOnQueue("CreateMonster")
	c, result := g.createMonster(name, pos, extended, forced, false)
	if c == nil {
		return 0, result
	}
	return c.id, result
}

func (g *Game) createMonster(name string, pos position.Position, extended, forced, silent bool) (*Creature, MonsterCreateResult) {
	t := g.monsterType(name)
	if t == nil {
		return nil, MonsterTypeMissing
	}
	c := g.newMonster(t)
	if !g.placeNewMonster(c, pos, extended, forced, silent) {
		return nil, MonsterPlacementRefused
	}
	return c, MonsterPlaced
}

func (g *Game) newMonster(t *datapack.MonsterType) *Creature {
	c := new(Creature)
	g.initCreature(c, t.Name)
	c.monster = &monster{c: c, idle: true}
	// Type IDs are scoped to the active catalog.
	if g.Monsters != nil && g.Monsters.ByID(t.ID) == t {
		c.monster.typeID = t.ID
	} else {
		c.monster.standaloneType = t
	}
	c.nameDesc, c.baseSpeed = t.NameDescription, uint32(t.BaseSpeed)
	// Monster::Monster multiplies XML health by the double rate before truncating to int32.
	rate := g.cfgDouble(config.RateMonsterHealth)
	c.health, c.healthMax = cppInt32(float64(t.Health)*rate), cppInt32(float64(t.HealthMax)*rate)
	c.currentOutfit, c.defaultOutfit = t.Outfit, t.Outfit
	c.skull, c.partyShield, c.guildEmblem = t.Skull, t.PartyShield, t.GuildEmblem
	c.internalLight = enums.LightInfo{Level: uint32(t.LightLevel), Color: uint32(t.LightColor)}
	c.hideName, c.hideHealth = t.HideName, t.HideHealth
	c.events = slices.Clone(t.Scripts)
	return c
}

func (g *Game) placeNewMonster(c *Creature, pos position.Position, extended, forced, silent bool) bool {
	var placed bool
	if silent {
		placed = g.internalPlaceCreatureExtended(c, pos, extended, forced)
	} else {
		placed = g.placeCreatureExtended(c, pos, extended, forced)
	}
	if !placed {
		c.setMaster(nil)
		g.releaseAutoID(c)
	}
	return placed
}

func (g *Game) monsterRemoved(c *Creature) {
	m := c.monster
	m.releaseRaid()
	m.targets, m.friends, m.attacked, m.followed = nil, nil, nil, nil
	m.attackNames = nil
	c.stopEventWalk()
}

func (m *monster) releaseRaid() {
	m.c.g.releaseRaidRef(m.raid)
	m.raid = nil
}

// Master returns the creature that controls this summon.
func (c *Creature) Master() *Creature { return c.master }

// Summons returns the creatures controlled by this creature.
func (c *Creature) Summons() []*Creature { return slices.Clone(c.summons) }

// Targets returns the monster's known targets.
func (c *Creature) Targets() []*Creature {
	if c.monster == nil {
		return nil
	}
	list := slices.Clone(c.monster.targets)
	for i, other := range list {
		if !c.monster.isTarget(other) {
			list[i] = nil // Keep the original indices when exposing the target list to Lua.
		}
	}
	return list
}

// Friends returns the monster's known allies.
func (c *Creature) Friends() []*Creature {
	if c.monster == nil {
		return nil
	}
	return slices.Clone(c.monster.friends)
}

func (c *Creature) setMaster(master *Creature) {
	if c.master == master {
		return
	}
	if old := c.master; old != nil {
		old.summons = slices.DeleteFunc(old.summons, func(other *Creature) bool { return other == c })
	}
	c.master = master
	if m := c.monster; m != nil {
		m.masterInRange = master != nil && c.tile != nil && m.sees(master.Position())
	}
	if master != nil {
		master.summons = append(master.summons, c)
		c.lootDrop, c.skillLoss = lootDropNone, false
	}
}

// destroySummons leaves death checks and events to the normal creature cycle.
func (c *Creature) destroySummons() {
	for _, summon := range c.summons {
		if summon.monster != nil {
			summon.setAttackedCreature(nil)
		}
		summon.changeHealth(-summon.health)
		summon.master = nil
		if m := summon.monster; m != nil {
			m.masterInRange = false
		}
	}
	c.summons = nil
}

// ChallengeCreature makes a monster consider the challenger as its target.
func (g *Game) ChallengeCreature(challenger, target *Creature) bool {
	g.assertOnQueue("ChallengeCreature")
	if target == nil || target.monster == nil || target.master != nil || !target.monster.chooseTarget(challenger) {
		return false
	}
	m := target.monster
	m.targetCooldown, m.targetTicks = 8000, 0 // Cooldown in milliseconds.
	return true
}

// ConvinceCreature attempts to transfer control of a creature to the caster.
func (g *Game) ConvinceCreature(master, target *Creature) bool {
	g.assertOnQueue("ConvinceCreature")
	return g.convinceCreature(master, target)
}

func (g *Game) convinceCreature(master, target *Creature) bool {
	if master == nil || target == nil || master == target || target.monster == nil || target.removed || master.removed {
		return false
	}
	m := target.monster
	if p := master.player; p != nil && !p.HasFlag(enums.PlayerFlag_CanConvinceAll) && !m.typ().IsConvinceable {
		return false
	}
	if old := target.master; old != nil && (old.player != nil || old == master) {
		return false
	}
	for ancestor := master; ancestor != nil; ancestor = ancestor.master {
		if ancestor == target {
			return false
		}
	}
	m.c.setAttackedCreature(nil)
	m.setFollowTarget(nil)
	target.stopEventWalk()
	target.destroySummons()
	wasInRange := m.masterInRange
	target.setMaster(master)
	m.masterInRange = wasInRange // Refresh targets before marking the master in range.
	m.refreshTargets()
	m.updateIdle()
	var spectators []*Creature
	g.getSpectators(&spectators, target.Position(), false, true, 0, 0, 0, 0)
	g.getSpectators(&spectators, master.Position(), true, true, 0, 0, 0, 0)
	m.masterInRange = true
	for _, c := range spectators {
		if observer := c.monster; observer != nil && c != master && (observer.isFriend(target) || observer.isOpponent(target)) {
			observer.refreshTargets()
			observer.updateIdle()
		}
	}
	if group := m.spawn; group != nil {
		for i := range group.slots {
			if group.slots[i].creature == target {
				group.slots[i].creature = nil
				break
			}
		}
		m.spawn = nil
		target.masterRadius = ^uint32(0)
	}
	m.releaseRaid()
	return true
}

// MonsterCanThrowSpell checks whether a monster can cast at the target position.
func (g *Game) MonsterCanThrowSpell(caster, target *Creature, distance int32, checkLineOfSight bool) bool {
	g.assertOnQueue("MonsterCanThrowSpell")
	return caster != nil && target != nil && caster.CanSeeCreature(target) && g.canThrowSpell(caster, target, SpellRules{Range: distance, BlockWalls: checkLineOfSight})
}

func (g *Game) placeMonsterSummon(master *Creature, name string, extended bool) enums.ReturnValue {
	t := g.monsterType(name)
	if master == nil || master.tile == nil || t == nil {
		return enums.RET_NOTPOSSIBLE
	}
	c := g.newMonster(t)
	c.setMaster(master)
	if !g.placeNewMonster(c, master.Position(), extended, false, false) {
		return enums.RET_NOTENOUGHROOM
	}
	g.addMagicEffect(c.Position(), uint8(enums.MAGIC_EFFECT_TELEPORT))
	return enums.RET_NOERROR
}

// SummonSpell attempts to summon the named creature for the caster.
func (g *Game) SummonSpell(pid uint32, rules SpellRules, name string) bool {
	g.assertOnQueue("SummonSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return false
	}
	t := g.monsterType(name)
	if t == nil {
		return g.refuseMonsterSpell(p, enums.RET_NOTPOSSIBLE)
	}
	// Multiply the unsigned mana cost by the floating-point rate before converting to a signed 32-bit value for the mana check.
	mana := cppInt32(float64(t.ManaCost) * g.cfgDouble(config.RateMonsterMana))
	if !p.HasFlag(enums.PlayerFlag_CanSummonAll) {
		switch {
		case p.Skull() == enums.SKULL_BLACK || !t.IsSummonable:
			return g.refuseMonsterSpell(p, enums.RET_NOTPOSSIBLE)
		case !p.HasFlag(enums.PlayerFlag_HasInfiniteMana) && p.mana < mana:
			return g.refuseMonsterSpell(p, enums.RET_NOTENOUGHMANA)
		case int32(len(p.summons)) >= g.cfgNum(config.MaxPlayerSummons):
			p.SendCancel("You cannot summon more creatures.")
			g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
			return false
		}
	}
	if ret := g.PlaceSummon(&p.Creature, name); ret != enums.RET_NOERROR {
		return g.refuseMonsterSpell(p, ret)
	}
	g.paySpellCost(p, uint32(max(0, mana)), uint32(rules.Soul))
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
	return true
}

// ConvinceSpell attempts to make the target creature a summon of the caster.
func (g *Game) ConvinceSpell(pid uint32, rules SpellRules, pos position.Position) bool {
	g.assertOnQueue("ConvinceSpell")
	p := g.livePlayer(pid)
	if p == nil {
		return false
	}
	if !p.HasFlag(enums.PlayerFlag_CanConvinceAll) && (p.Skull() == enums.SKULL_BLACK || int32(len(p.summons)) >= g.cfgNum(config.MaxPlayerSummons)) {
		return g.refuseMonsterSpell(p, enums.RET_NOTPOSSIBLE)
	}
	_, c := g.internalGetThing(p, pos, 0, 0, stackposLook)
	if c == nil || c.monster == nil {
		return g.refuseMonsterSpell(p, enums.RET_NOTPOSSIBLE)
	}
	mana := cppInt32(float64(c.monster.typ().ManaCost) * g.cfgDouble(config.RateMonsterMana))
	if !p.HasFlag(enums.PlayerFlag_HasInfiniteMana) && p.mana < mana {
		return g.refuseMonsterSpell(p, enums.RET_NOTENOUGHMANA)
	}
	if !g.convinceCreature(&p.Creature, c) {
		return g.refuseMonsterSpell(p, enums.RET_NOTPOSSIBLE)
	}
	g.paySpellCost(p, uint32(max(0, mana)), uint32(rules.Soul))
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_RED))
	return true
}

func (g *Game) refuseMonsterSpell(p *Player, ret enums.ReturnValue) bool {
	p.SendCancelMessage(ret)
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_POFF))
	return false
}

func (g *Game) monsterRoll(lo, hi int32) int32 {
	if lo == hi {
		return lo
	}
	if g.MonsterRandom != nil {
		return g.MonsterRandom(lo, hi)
	}
	return tools.RandomRange(lo, hi, tools.DistroUniform)
}
