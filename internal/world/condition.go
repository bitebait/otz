// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// ConditionSpec holds the original condition parameters shared with the script host.
type ConditionSpec struct {
	Type, SubID            uint32
	ID                     enums.ConditionId
	Ticks                  int32
	Buff                   bool
	LightLevel, LightColor uint32
	SpeedDelta             int32
	MinA, MinB, MaxA, MaxB float32

	Owner                uint32
	Delayed, ForceUpdate bool
	Damage               *DamageSpec

	// Active conditions retain the actual deltas, including percentage contributions, for removal.
	Skills, SkillsPercent [7]int32
	Stats, StatsPercent   [5]int32
	// Regeneration starts with a 1000 ms default. An explicit zero is valid.
	HealthGain, HealthTicks, ManaGain, ManaTicks, SoulGain, SoulTicks uint32
	Outfits                                                           []enums.Outfit
}

type activeCondition struct {
	ConditionSpec
	dmg                       *damageState
	end                       int64
	lightTicks, lightInterval uint32
	// The regeneration and soul accumulator phases are not persisted.
	internalHealth, internalMana, internalSoul uint32
}

const (
	conditionHaste      = uint32(enums.ConditionHaste)
	conditionParalyze   = uint32(enums.ConditionParalyze)
	conditionInvisible  = uint32(enums.ConditionInvisible)
	conditionLight      = uint32(enums.ConditionLight)
	conditionManaShield = uint32(enums.ConditionManaShield)
	conditionInFight    = uint32(enums.ConditionInFight)
	conditionExhaust    = uint32(enums.ConditionExhaust)
	conditionPacified   = uint32(enums.ConditionPacified)
	conditionGamemaster = uint32(enums.ConditionGamemaster)
	conditionFire       = uint32(enums.ConditionFire)
	conditionEnergy     = uint32(enums.ConditionEnergy)
	conditionPoison     = uint32(enums.ConditionPoison)

	conditionOutfit       = uint32(enums.ConditionOutfit)
	conditionDrunk        = uint32(enums.ConditionDrunk)
	conditionRegeneration = uint32(enums.ConditionRegeneration)
	conditionSoul         = uint32(enums.ConditionSoul)
	conditionMuted        = uint32(enums.ConditionMuted)
	conditionAttributes   = uint32(enums.ConditionAttributes)
	conditionHunting      = uint32(enums.ConditionHunting)
	anyConditionSubID     = ^uint32(0)
	exhaustCombat         = 1
	exhaustHealing        = 2
)

// HasCondition reports whether an active condition matches the type and sub-ID.
func (c *Creature) HasCondition(condition, subID uint32) bool {
	return c.hasCondition(condition, subID, true)
}

// HasConditionSlot reports the condition only when it occupies that slot.
func (c *Creature) HasConditionSlot(condition, subID uint32, id int32) bool {
	if c.isConditionSuppressed(condition) {
		return false
	}
	a := c.getCondition(condition, enums.ConditionId(id), subID)
	if a == nil || a.endTime() == 0 {
		return a != nil
	}
	return a.endTime() >= c.g.now()
}

func (c *Creature) isConditionSuppressed(condition uint32) bool {
	return c.conditionSuppressions&condition == condition
}

func (c *Creature) hasCondition(condition, subID uint32, checkTime bool) bool {
	if c.isConditionSuppressed(condition) {
		return false
	}
	var now int64
	if checkTime && len(c.conditions) != 0 {
		now = c.g.now()
	}
	for _, a := range c.conditions {
		if a.Type == condition && (a.SubID == subID || subID == anyConditionSubID) &&
			(!checkTime || a.endTime() == 0 || a.endTime() >= now) {
			return true
		}
	}
	return false
}

// Permanent conditions report no end time even if a merge left an old deadline.
func (a *activeCondition) endTime() int64 {
	if a.Ticks == -1 {
		return 0
	}
	return a.end
}

func supportedCondition(kind uint32) bool {
	switch kind {
	case conditionLight, conditionHaste, conditionParalyze, conditionExhaust, conditionInFight, conditionPacified,
		conditionManaShield, conditionGamemaster, conditionInvisible, conditionDrunk, conditionMuted, conditionHunting,
		conditionRegeneration, conditionSoul, conditionAttributes, conditionOutfit:
		return true
	}
	return isDamageCondition(kind)
}

func (c *Creature) addCombatCondition(spec ConditionSpec) bool {
	if _, ok := c.addCondition(spec); !ok {
		return false
	}
	if p := c.player; p != nil {
		p.onAddCombatCondition(spec.Type)
	}
	return true
}

func (p *Player) onAddCombatCondition(kind uint32) {
	var state string
	switch int32(kind) {
	case enums.ConditionFire:
		state = "burning"
	case enums.ConditionPoison:
		state = "poisoned"
	case enums.ConditionEnergy:
		state = "electrified"
	case enums.ConditionFreezing:
		state = "freezing"
	case enums.ConditionDazzled:
		state = "dazzled"
	case enums.ConditionCursed:
		state = "cursed"
	case enums.ConditionDrown:
		state = "drowning"
	case enums.ConditionDrunk:
		state = "drunk"
	case enums.ConditionParalyze:
		state = "paralyzed"
	}
	if state != "" {
		p.SendTextMessage(enums.MSG_STATUS_DEFAULT, "You are "+state+".")
	}
}

func (c *Creature) addCondition(spec ConditionSpec) (*activeCondition, bool) {
	if !supportedCondition(spec.Type) || (spec.Type == conditionLight && spec.LightLevel == 0) {
		return nil, false
	}
	hadCondition := c.hasCondition(spec.Type, anyConditionSubID, false)
	spec.Damage = spec.Damage.Clone() // An active condition owns its copy of the source specification.
	spec.Outfits = slices.Clone(spec.Outfits)
	// An explicit zero regeneration period pays on every tick.
	next := activeCondition{ConditionSpec: spec}
	if isDamageCondition(spec.Type) {
		next.dmg = newDamageState(&spec)
		if spec.Ticks == 0 && next.dmg.period == 0 {
			next.Ticks = next.dmg.totalTicks()
		}
	}
	if next.Ticks > 0 {
		next.end = c.g.now() + int64(next.Ticks)
	}
	for _, a := range c.conditions {
		if a.Type != spec.Type || a.ID != spec.ID || a.SubID != spec.SubID {
			continue
		}
		if a.dmg != nil && next.dmg != nil {
			c.mergeDamage(a, &next)
			return a, true
		}
		c.mergeCondition(a, &next) // Merging keeps the condition in its existing position.
		if spec.Type == conditionGamemaster && c.player != nil {
			c.g.publishPlayers()
		}
		return a, true
	}
	if !c.startCondition(&next, 0) {
		return nil, false
	}
	c.conditions = append(c.conditions, &next)
	c.onAddCondition(spec.Type, hadCondition)
	return &next, true
}

// An active condition rejects a shorter replacement. A permanent one accepts only a nonpositive duration.
func (a *activeCondition) updateCondition(spec *ConditionSpec, now int64) bool {
	return a.Type == spec.Type && (a.Ticks != -1 || spec.Ticks < 1) && (spec.Ticks < 0 || a.end <= now+int64(spec.Ticks))
}

func (c *Creature) mergeCondition(a, next *activeCondition) {
	spec := &next.ConditionSpec
	now := c.g.now()
	switch a.Type {
	case conditionHaste, conditionParalyze:
		if a.Ticks == -1 && spec.Ticks > 0 {
			return
		}
		a.setTicks(now, spec.Ticks)
		oldDelta := a.SpeedDelta
		a.MinA, a.MinB, a.MaxA, a.MaxB = spec.MinA, spec.MinB, spec.MaxA, spec.MaxB
		a.SpeedDelta, a.Outfits = spec.SpeedDelta, spec.Outfits
		c.changeConditionOutfit(a, -1) // A speed merge applies the outfit before the speed delta.
		c.rollSpeedDelta(a)
		if delta := a.SpeedDelta - oldDelta; delta != 0 {
			c.changeConditionSpeed(delta)
		}
	case conditionLight:
		if spec.LightLevel == 0 || !a.updateCondition(spec, now) {
			return
		}
		a.setTicks(now, spec.Ticks)
		a.LightLevel, a.LightColor = spec.LightLevel, spec.LightColor
		a.lightInterval = uint32(a.Ticks) / a.LightLevel
		a.lightTicks = 0
		c.changeConditionLight(enums.LightInfo{Level: a.LightLevel, Color: a.LightColor})
	case conditionAttributes:
		if !a.updateCondition(spec, now) {
			return
		}
		a.setTicks(now, spec.Ticks)
		c.endAttributes(a)
		a.Skills, a.SkillsPercent, a.Stats, a.StatsPercent = spec.Skills, spec.SkillsPercent, spec.Stats, spec.StatsPercent
		c.applyAttributes(a)
	case conditionRegeneration:
		if !a.updateCondition(spec, now) {
			return
		}
		a.setTicks(now, spec.Ticks) // Keep the health and mana accumulator phases on merge.
		a.HealthTicks, a.ManaTicks, a.HealthGain, a.ManaGain = spec.HealthTicks, spec.ManaTicks, spec.HealthGain, spec.ManaGain
	case conditionSoul:
		if !a.updateCondition(spec, now) {
			return
		}
		a.setTicks(now, spec.Ticks) // Keep the soul accumulator phase on merge.
		a.SoulTicks, a.SoulGain = spec.SoulTicks, spec.SoulGain
	case conditionOutfit:
		if !a.updateCondition(spec, now) {
			return
		}
		a.setTicks(now, spec.Ticks)
		a.Outfits = spec.Outfits
		c.changeConditionOutfit(a, -1)
	default:
		if a.updateCondition(spec, now) {
			a.setTicks(now, spec.Ticks)
		}
	}
}

func (c *Creature) onAddCondition(typ uint32, hadCondition bool) {
	switch typ {
	case conditionInvisible:
		if !hadCondition {
			c.g.internalCreatureChangeVisible(c, visibleDisappear)
		}
	case conditionParalyze:
		if c.HasCondition(conditionHaste, 0) {
			c.removeConditions(conditionHaste)
		}
	case conditionHaste:
		if c.HasCondition(conditionParalyze, 0) {
			c.removeConditions(conditionParalyze)
		}
	}
	if m := c.monster; m != nil {
		if typ == conditionFire || typ == conditionEnergy || typ == conditionPoison {
			m.refreshWalkCache()
		}
		m.updateIdle()
	}
	if p := c.player; p != nil && c.lastPos.X != 0 && typ != conditionGamemaster {
		p.SendIcons() // Skip icon publication during login and for an iconless GAMEMASTER condition.
	}
	if typ == conditionGamemaster && c.player != nil {
		c.g.publishPlayers()
	}
}

func (c *Creature) onEndCondition(typ uint32) {
	if typ == conditionInvisible && !c.hasCondition(conditionInvisible, anyConditionSubID, false) {
		c.g.internalCreatureChangeVisible(c, visibleAppear)
	}
	if m := c.monster; m != nil {
		if typ == conditionFire || typ == conditionEnergy || typ == conditionPoison {
			m.refreshWalkCache()
		}
		m.updateIdle()
	}
	p := c.player
	if p == nil {
		return
	}
	if typ == conditionInFight {
		p.onIdleStatus()
		clear(p.attackedSet)
		p.pzLocked = false
		if p.skull < enums.SKULL_RED {
			p.skull = enums.SKULL_NONE
		}
		c.g.updateCreatureSkull(c)
	}
	p.SendIcons()
}

func (c *Creature) startCondition(a *activeCondition, oldDelta int32) bool {
	if a.dmg != nil {
		return c.startDamage(a)
	}
	switch a.Type {
	case conditionLight:
		if a.LightLevel == 0 {
			return false
		}
		a.lightInterval = uint32(a.Ticks) / a.LightLevel
		c.changeConditionLight(enums.LightInfo{Level: a.LightLevel, Color: a.LightColor})
	case conditionHaste, conditionParalyze: // On start, apply the speed delta before changing outfit.
		c.rollSpeedDelta(a)
		c.changeConditionSpeed(a.SpeedDelta - oldDelta)
		c.changeConditionOutfit(a, -1)
	case conditionOutfit:
		c.changeConditionOutfit(a, -1)
	case conditionAttributes:
		c.applyAttributes(a)
	}
	return true
}

// Compute both speed bounds as ceil(base×A + B) using float32 arithmetic.
func (c *Creature) rollSpeedDelta(a *activeCondition) {
	if a.SpeedDelta != 0 {
		return
	}
	base := float32(int32(c.baseSpeed))
	lo := cppInt32(math.Ceil(float64(base*a.MinA + a.MinB)))
	hi := cppInt32(math.Ceil(float64(base*a.MaxA + a.MaxB)))
	a.SpeedDelta = c.g.roll(lo, hi, tools.DistroUniform)
}

// An empty outfit list leaves appearance unchanged. A singleton uses no RNG.
func (c *Creature) changeConditionOutfit(a *activeCondition, index int) {
	if len(a.Outfits) == 0 {
		return
	}
	if index == -1 {
		index = int(c.g.roll(0, int32(len(a.Outfits)-1), tools.DistroUniform))
	}
	c.g.internalCreatureChangeOutfit(c, a.Outfits[index], true)
}

func (c *Creature) changeConditionLight(light enums.LightInfo) {
	c.internalLight = light
	if !c.removed {
		c.g.changeCreatureLight(c)
	}
}

func (c *Creature) changeConditionSpeed(delta int32) {
	old := c.Speed()
	c.varSpeed += delta
	if c.removed {
		return
	}
	if c.Speed() <= 0 {
		c.stopEventWalk()
		c.cancelNextWalk = true
	} else if old <= 0 && len(c.walkDirs) > 0 {
		c.addEventWalk(false)
	}
	c.g.creatureClients(c, func(client MapCreatureClient) { client.SendChangeSpeed(c, uint32(c.StepSpeed())) })
}

// The outfit callback can veto publication of opcode 0x8E.
func (g *Game) internalCreatureChangeOutfit(c *Creature, outfit enums.Outfit, forced bool) {
	if !forced {
		if g.Scripts != nil && !g.Scripts.OnOutfit(c, outfit) {
			return
		}
		if c.currentOutfit == outfit {
			return
		}
	}
	c.currentOutfit = outfit
	for _, s := range g.spectators(c.Position()) {
		if p := s.player; p != nil {
			p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureOutfit(c, outfit) })
		}
	}
}

type visibleKind uint8

const (
	visibleNone visibleKind = iota
	visibleAppear
	visibleDisappear
	visibleGhostAppear
	visibleGhostDisappear
)

// Send visibility updates to observers before notifying visibility callbacks.
func (g *Game) internalCreatureChangeVisible(c *Creature, v visibleKind) {
	for _, s := range g.spectators(c.Position()) {
		if p := s.player; p != nil {
			p.sendCreatureChangeVisible(c, v)
		}
	}
}

func (p *Player) sendCreatureChangeVisible(c *Creature, v visibleKind) {
	if p.client == nil {
		return
	}
	op := c.player
	switch {
	case op == p || (op != nil && (v < visibleGhostAppear || p.GhostAccess() >= op.GhostAccess())) ||
		(op == nil && p.HasFlag(enums.PlayerFlag_CanSenseInvisibility)):
		p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureOutfit(c, c.currentOutfit) })
	case v == visibleDisappear || v == visibleGhostDisappear:
		p.sendCreatureDisappear(c, uint32(c.tile.clientIndexOfCreature(p, c)))
	default:
		p.sendCreatureAppear(c)
	}
}

func (c *Creature) applyAttributes(a *activeCondition) {
	p := c.player
	if p == nil {
		return
	}
	for i := enums.SKILL_FIRST; i <= enums.SKILL_LAST; i++ {
		if a.SkillsPercent[i] != 0 {
			a.Skills[i] += cppInt32(float64(float32(p.skillLevel(i)) * (float32(a.SkillsPercent[i]-100) / 100)))
		}
	}
	var skills bool
	for i := enums.SKILL_FIRST; i <= enums.SKILL_LAST; i++ {
		if a.Skills[i] != 0 {
			p.setVarSkill(i, a.Skills[i])
			skills = true
		}
	}
	if skills {
		p.sendStatusToCast(PlayerStatusClient.SendSkills)
	}
	for s := enums.STAT_FIRST; s <= enums.STAT_LAST; s++ {
		if a.StatsPercent[s] != 0 {
			a.Stats[s] += cppInt32(float64(float32(p.defaultStat(s)) * (float32(a.StatsPercent[s]-100) / 100)))
		}
	}
	var stats bool
	for s := enums.STAT_FIRST; s <= enums.STAT_LAST; s++ {
		if a.Stats[s] != 0 {
			p.setVarStats(s, a.Stats[s])
			stats = true
		}
	}
	if stats {
		p.sendCombatStats()
	}
}

// Remove the stored skill deltas before the stored stat deltas.
func (c *Creature) endAttributes(a *activeCondition) {
	p := c.player
	if p == nil {
		return
	}
	var skills bool
	for i := enums.SKILL_FIRST; i <= enums.SKILL_LAST; i++ {
		if a.Skills[i] != 0 {
			skills = true
			p.setVarSkill(i, -a.Skills[i])
		}
	}
	if skills {
		p.sendStatusToCast(PlayerStatusClient.SendSkills)
	}
	var stats bool
	for s := enums.STAT_FIRST; s <= enums.STAT_LAST; s++ {
		if a.Stats[s] != 0 {
			stats = true
			p.setVarStats(s, -a.Stats[s])
		}
	}
	if stats {
		p.sendCombatStats()
	}
}

const conditionSnapshotLimit = 8

func (c *Creature) snapshotConditions(buf *[conditionSnapshotLimit]*activeCondition) []*activeCondition {
	if len(c.conditions) <= len(buf) {
		return buf[:copy(buf[:], c.conditions)]
	}
	return slices.Clone(c.conditions)
}

func (c *Creature) tickConditions(interval uint32) {
	if len(c.conditions) == 0 {
		return
	}
	now := c.g.now()
	// Damage and condition callbacks can change the live list during a tick.
	var buf [conditionSnapshotLimit]*activeCondition
	for _, a := range c.snapshotConditions(&buf) {
		if !slices.Contains(c.conditions, a) {
			continue
		}
		if a.dmg != nil {
			if !c.executeDamage(a, int32(interval)) {
				c.removeConditionInstance(a)
			}
			continue
		}
		switch a.Type {
		case conditionLight:
			a.lightTicks += interval
			if a.lightTicks >= a.lightInterval {
				a.lightTicks = 0
				light := c.CreatureLight()
				if light.Level > 0 {
					light.Level--
					c.changeConditionLight(light)
				}
			}
		case conditionRegeneration:
			a.internalHealth += interval
			a.internalMana += interval
			if c.combatZone() != TILESTATE_PROTECTIONZONE {
				if a.internalHealth >= a.HealthTicks {
					a.internalHealth = 0
					c.changeHealth(int32(a.HealthGain))
				}
				if a.internalMana >= a.ManaTicks {
					a.internalMana = 0
					c.changeMana(int32(a.ManaGain))
				}
			}
		case conditionSoul:
			a.internalSoul += interval
			if p := c.player; p != nil && c.combatZone() != TILESTATE_PROTECTIONZONE && a.internalSoul >= a.SoulTicks {
				a.internalSoul = 0
				p.changeSoul(int32(a.SoulGain))
			}
		case conditionHunting:
			if ticks := int32(interval); c.player != nil && ticks > 0 {
				c.player.useStamina(int64(-(ticks * c.g.cfgNum(config.RateStaminaLoss))))
			}
		}
		if a.Ticks != -1 {
			a.Ticks = int32(max(0, int64(a.Ticks)-int64(interval)))
			if a.end < now {
				c.removeConditionInstance(a)
			}
		}
	}
}

// Remove matching conditions and run their end callbacks in list order.
func (c *Creature) removeConditions(kind uint32) {
	for i := 0; i < len(c.conditions); {
		if c.conditions[i].Type == kind {
			c.endCondition(i)
			continue
		}
		i++
	}
}

func (c *Creature) removeConditionsByID(kind uint32, id enums.ConditionId) {
	for i := 0; i < len(c.conditions); {
		if a := c.conditions[i]; a.Type == kind && a.ID == id {
			c.endCondition(i)
			continue
		}
		i++
	}
}

// A dispel can consume an equipped item, which can itself change the condition list.
func (c *Creature) dispelConditions(kind uint32) {
	if len(c.conditions) == 0 {
		return
	}
	var buf [conditionSnapshotLimit]*activeCondition
	for _, a := range c.snapshotConditions(&buf) {
		if a.Type != kind {
			continue
		}
		if p := c.player; p != nil {
			if a.ID > 0 {
				if p.g.worldType == WORLDTYPE_HARDCORE {
					if it := p.InventoryItem(Slot(a.ID)); it != nil && p.g.roll(1, 100, tools.DistroUniform) < 26 {
						p.g.removeItemWithActor(nil, it, -1)
					}
				}
				continue
			}
			if !p.canDoAction() {
				// The next-action delay is returned as uint32 and interpreted here as int32.
				delay := int32(uint32(p.nextActionTime()))
				delay -= delay % eventCreatureThinkInterval
				if delay >= 0 {
					a.setTicks(c.g.now(), delay)
					continue
				}
			}
		}
		c.removeConditionInstance(a)
	}
}

func (c *Creature) endCondition(i int) {
	a := c.conditions[i]
	c.conditions = slices.Delete(c.conditions, i, i+1)
	if p := c.player; p != nil {
		p.storedConditions = slices.DeleteFunc(p.storedConditions, func(r storedCondition) bool { return r.active == a })
	}
	switch a.Type {
	case conditionLight:
		light := enums.LightInfo{}
		if c.monster != nil && !c.removed {
			typ := c.monster.typ()
			light = enums.LightInfo{Level: uint32(typ.LightLevel), Color: uint32(typ.LightColor)}
		}
		c.changeConditionLight(light)
	case conditionHaste, conditionParalyze: // On removal, restore speed before restoring the outfit.
		c.changeConditionSpeed(-a.SpeedDelta)
		c.restoreConditionOutfit(a)
	case conditionOutfit:
		c.restoreConditionOutfit(a)
	case conditionAttributes:
		if !c.removed {
			c.endAttributes(a)
		}
	}
	// Creature destruction runs only the base callback. Removed creatures have no visibility updates to send.
	if c.removed {
		return
	}
	c.onEndCondition(a.Type)
	if a.Type == conditionGamemaster && c.player != nil {
		c.g.publishPlayers()
	}
}

func (c *Creature) restoreConditionOutfit(a *activeCondition) {
	if len(a.Outfits) != 0 {
		if c.removed {
			c.currentOutfit = c.defaultOutfit
		} else {
			c.g.internalCreatureChangeOutfit(c, c.defaultOutfit, true)
		}
	}
}

func (p *Player) addInFight() { p.addInFightTicks(false) }

func (p *Player) addInFightTicks(pzLock bool) {
	if p.HasFlag(enums.PlayerFlag_NotGainInFight) {
		return
	}
	if pzLock {
		p.pzLocked = true
	}
	p.addCondition(ConditionSpec{Type: conditionInFight, ID: enums.CONDITIONID_DEFAULT, Ticks: p.g.cfgNum(config.PzLocked)})
}

func (a *activeCondition) icons() int32 {
	if a.Buff {
		return 1 << 12
	}
	if a.dmg != nil {
		return damageIcon(a.Type)
	}
	switch a.Type {
	case conditionManaShield:
		return 1 << 4
	case conditionParalyze:
		return 1 << 5
	case conditionHaste:
		return 1 << 6
	case conditionInFight:
		return iconSwords
	case conditionDrunk:
		return 1 << 3
	}
	return 0
}

// ApplyCondition reports whether the creature exists even if the merge declines the new condition.
func (g *Game) ApplyCondition(cid uint32, spec ConditionSpec) bool {
	g.assertOnQueue("ApplyCondition")
	c := g.CreatureByID(cid)
	if c == nil {
		return false
	}
	c.addCondition(spec)
	return true
}

// Remove COMBAT conditions before DEFAULT conditions. An empty match still succeeds.
func (g *Game) RemoveCondition(cid, typ, subID uint32) bool {
	g.assertOnQueue("RemoveCondition")
	c := g.CreatureByID(cid)
	if c == nil {
		return false
	}
	for _, id := range []enums.ConditionId{enums.CONDITIONID_COMBAT, enums.CONDITIONID_DEFAULT} {
		for a := c.getCondition(typ, id, subID); a != nil; a = c.getCondition(typ, id, subID) {
			c.removeConditionInstance(a)
		}
	}
	return true
}

// A persistent condition has positive ticks and a non-COMBAT ID.
func (g *Game) RemoveConditions(c *Creature, onlyPersistent bool) {
	g.assertOnQueue("RemoveConditions")
	for i := 0; i < len(c.conditions); {
		a := c.conditions[i]
		if onlyPersistent && (a.Ticks <= 0 || a.ID == enums.CONDITIONID_COMBAT) {
			i++
			continue
		}
		c.endCondition(i)
	}
}

func (c *Creature) getCondition(typ uint32, id enums.ConditionId, subID uint32) *activeCondition {
	for _, a := range c.conditions {
		if a.Type == typ && a.ID == id && a.SubID == subID {
			return a
		}
	}
	return nil
}

func (c *Creature) removeConditionInstance(a *activeCondition) {
	for i, b := range c.conditions {
		if b == a {
			c.endCondition(i)
			return
		}
	}
}
