// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// FightMode selects the player's offensive or defensive stance.
type FightMode uint8

// ChaseMode controls whether the player follows an attack target.
type ChaseMode uint8

// SecureMode controls the player's secure attack setting.
type SecureMode uint8

const (
	FIGHTMODE_ATTACK FightMode = iota
	FIGHTMODE_BALANCED
	FIGHTMODE_DEFENSE
)
const (
	CHASEMODE_STANDSTILL ChaseMode = iota
	CHASEMODE_FOLLOW
)
const (
	SECUREMODE_ON SecureMode = iota
	SECUREMODE_OFF
)

func (c *Creature) combatZone() TileFlags {
	return c.tile.combatZone()
}

func (t *Tile) combatZone() TileFlags {
	if t != nil {
		for _, zone := range [...]TileFlags{TILESTATE_PROTECTIONZONE, TILESTATE_OPTIONALZONE, TILESTATE_HARDCOREZONE} {
			if t.HasFlag(zone) {
				return zone
			}
		}
	}
	return 0
}

func inPvPZone(a, b *Creature) bool {
	return a.combatZone() == TILESTATE_HARDCOREZONE && b.combatZone() == TILESTATE_HARDCOREZONE
}

// PlayerSetFightModes updates the combat settings received from the client.
func (g *Game) PlayerSetFightModes(pid uint32, fight FightMode, chase ChaseMode, secure SecureMode) {
	g.assertOnQueue("PlayerSetFightModes")
	if p := g.livePlayer(pid); p != nil {
		p.fight = fight
		if p.chase != chase {
			// Chase mode acquires the attack target only if there is no follow target yet.
			p.chase = chase
			if chase == CHASEMODE_FOLLOW {
				if p.followed == nil && p.attacked != nil {
					p.setFollowCreature(p.attacked)
				}
			} else if p.attacked != nil {
				p.setFollowCreature(nil)
				p.cancelNextWalk = true
			}
		}
		p.secure = secure
	}
}

// Post the walk update even if the attack target is rejected.
func (g *Game) PlayerSetAttackedCreature(pid, targetID uint32) {
	g.assertOnQueue("PlayerSetAttackedCreature")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	target := g.CreatureByID(targetID)
	if target == nil || !p.CanSeeCreature(target) {
		p.setAttackedTarget(nil)
		p.sendCancelTarget()
		return
	}
	if rv := g.canTarget(p, target); rv != enums.RET_NOERROR {
		p.SendCancelMessage(rv)
		p.sendCancelTarget()
		p.setAttackedTarget(nil)
		return
	}
	p.setAttackedTarget(target)
	g.postPlayerWalkUpdate(pid)
}

func (g *Game) canTarget(p *Player, target *Creature) enums.ReturnValue {
	if target == &p.Creature {
		return enums.RET_YOUMAYNOTATTACKTHISPLAYER
	}
	if g.Scripts != nil && !g.Scripts.OnTarget(&p.Creature, target) {
		return enums.RET_DONTSHOWMESSAGE
	}
	op := target.player
	if !p.HasFlag(enums.PlayerFlag_IgnoreProtectionZone) {
		playerOrSummon := op != nil || target.isPlayerSummon()
		switch {
		case p.combatZone() == TILESTATE_PROTECTIONZONE:
			return enums.RET_YOUMAYNOTATTACKAPERSONWHILEINPROTECTIONZONE
		case target.combatZone() == TILESTATE_PROTECTIONZONE:
			return enums.RET_YOUMAYNOTATTACKAPERSONINPROTECTIONZONE
		case playerOrSummon && p.combatZone() == TILESTATE_OPTIONALZONE:
			return enums.RET_ACTIONNOTPERMITTEDINANOPVPZONE
		case playerOrSummon && target.combatZone() == TILESTATE_OPTIONALZONE:
			return enums.RET_YOUMAYNOTATTACKAPERSONINPROTECTIONZONE
		}
	}
	if p.HasFlag(enums.PlayerFlag_CannotUseCombat) || !target.attackable() {
		if op != nil {
			return enums.RET_YOUMAYNOTATTACKTHISPLAYER
		}
		return enums.RET_YOUMAYNOTATTACKTHISCREATURE
	}
	if op != nil && !inPvPZone(&p.Creature, target) && p.SkullType(target) == enums.SKULL_NONE {
		if p.secure == SECUREMODE_ON {
			return enums.RET_TURNSECUREMODETOATTACKUNMARKEDPLAYERS
		}
		if p.Skull() == enums.SKULL_BLACK {
			return enums.RET_YOUMAYNOTATTACKTHISPLAYER
		}
	}
	return g.canCombat(&p.Creature, target)
}

func (c *Creature) attackable() bool {
	if c.monster != nil {
		return c.monster.typ().IsAttackable
	}
	if c.npc != nil {
		return c.npc.xmlLoaded && c.npc.def.Attackable()
	}
	return c.player == nil || !c.player.HasFlag(enums.PlayerFlag_CannotBeAttacked) && !c.player.IsAccountManager()
}

func (c *Creature) playerMaster() *Player {
	if c.master != nil {
		return c.master.player
	}
	return nil
}

func (g *Game) canCombat(attacker, target *Creature) enums.ReturnValue {
	if attacker == nil {
		return enums.RET_NOERROR
	}
	if g.Scripts != nil && !g.Scripts.OnCombat(attacker, target) {
		return enums.RET_NOTPOSSIBLE
	}
	checkZones := false
	attackerPlayer := attacker.player
	if attackerPlayer == nil {
		attackerPlayer = attacker.playerMaster()
	}
	if op := target.player; op != nil {
		if !target.attackable() {
			return enums.RET_YOUMAYNOTATTACKTHISPLAYER
		}
		if p := attackerPlayer; p != nil {
			checkZones = true
			// Outside a PvP zone in an optional PvP world, only war enemies can be attacked.
			if (g.worldType == WORLDTYPE_OPTIONAL && !inPvPZone(attacker, target) && !p.isEnemy(op, true)) ||
				g.combatProtected(p, op) || (g.cfgBool(config.CannotAttackSameLookfeet) && p.defaultOutfit.LookFeet == op.defaultOutfit.LookFeet) ||
				!p.CanSeeCreature(target) {
				return enums.RET_YOUMAYNOTATTACKTHISPLAYER
			}
		}
	} else if target.monster != nil {
		if !target.attackable() {
			return enums.RET_YOUMAYNOTATTACKTHISCREATURE
		}
		if p := attackerPlayer; p != nil {
			if p.HasFlag(enums.PlayerFlag_CannotAttackMonster) {
				return enums.RET_YOUMAYNOTATTACKTHISCREATURE
			}
			if target.isPlayerSummon() {
				checkZones = true
				if g.worldType == WORLDTYPE_OPTIONAL && !inPvPZone(attacker, target) && !p.isEnemy(target.master.player, true) {
					return enums.RET_YOUMAYNOTATTACKTHISCREATURE
				}
			}
		}
	}
	// Use raw tile flags here, even when zone priority would hide the no-PvP flag.
	tileHas := func(c *Creature, f TileFlags) bool { return c.tile != nil && c.tile.HasFlag(f) }
	if checkZones && (tileHas(target, TILESTATE_OPTIONALZONE) ||
		(tileHas(attacker, TILESTATE_OPTIONALZONE) && !tileHas(target, TILESTATE_OPTIONALZONE) && !tileHas(target, TILESTATE_PROTECTIONZONE))) {
		return enums.RET_ACTIONNOTPERMITTEDINANOPVPZONE
	}
	return enums.RET_NOERROR
}

func (g *Game) combatProtected(p, op *Player) bool {
	if p.HasFlag(enums.PlayerFlag_CannotAttackPlayer) || !op.attackable() {
		return true
	}
	if inPvPZone(&p.Creature, &op.Creature) && g.cfgBool(config.PvpTileIgnoreProtection) {
		return false
	}
	// PROTECTION_LEVEL wraps to uint32, including negative config values.
	level := uint32(g.cfgNum(config.ProtectionLevel))
	delay := g.cfgNum(config.LoginProtection)
	wasHit := p.hasBeenAttacked(op.id)
	return p.HasCustomFlag(enums.PlayerCustomFlag_IsProtected) || op.HasCustomFlag(enums.PlayerCustomFlag_IsProtected) ||
		p.level < level || op.level < level || (p.vocation != nil && !p.vocation.Attackable) ||
		(op.vocation != nil && !op.vocation.Attackable) ||
		(g.now() <= p.lastLoad+int64(delay) && !p.HasCustomFlag(enums.PlayerCustomFlag_IgnoreLoginDelay) &&
			!wasHit)
}

func (p *Player) hasAttacked(id uint32) bool {
	_, ok := p.attackedSet[id]
	return ok && !p.HasFlag(enums.PlayerFlag_NotGainInFight)
}

func (p *Player) onAttackedCreature(target *Creature) {
	if p.HasFlag(enums.PlayerFlag_NotGainInFight) {
		return
	}
	p.addInFight()
	op := target.player
	if op == nil {
		return
	}
	if p.attackedSet == nil {
		p.attackedSet = make(map[uint32]struct{})
	}
	p.attackedSet[op.id] = struct{}{}
	if p == op && p.combatZone() != TILESTATE_HARDCOREZONE {
		p.sendCreatureSkull(&p.Creature)
		return
	}
	// Party partners and war allies return before the protection-zone lock.
	if inPvPZone(&p.Creature, target) || p.isPartner(op) || p.isAlly(op) ||
		(p.g.cfgBool(config.AllowFightback) && op.hasAttacked(p.id) && !op.isEnemy(p, false)) {
		return
	}
	if !p.pzLocked {
		p.pzLocked = true
		p.SendIcons()
	}
	// War enemies bypass the white skull update.
	if p.combatZone() != target.combatZone() || p.skull != enums.SKULL_NONE || op.isEnemy(p, true) {
		return
	}
	if op.Skull() != enums.SKULL_NONE {
		op.sendCreatureSkull(&p.Creature)
	} else if !p.HasCustomFlag(enums.PlayerCustomFlag_NotGainSkull) {
		p.skull = enums.SKULL_WHITE
		p.g.updateCreatureSkull(&p.Creature)
	}
}

func (c *Creature) onAttacked() {
	if c.player != nil {
		c.player.addInFight()
	}
}

func (p *Player) sendCreatureSkull(c *Creature) {
	if p.CanSee(c.Position()) && p.CanSeeCreature(c) {
		p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureSkull(c) })
	}
}

func (g *Game) updateCreatureSkull(c *Creature) {
	list := g.borrowSpectators(c.Position())
	defer releaseSpectators(list)
	for _, s := range *list {
		if p := s.player; p != nil {
			p.sendCreatureSkull(c)
		}
	}
}

func (g *Game) creatureClients(c *Creature, send func(MapCreatureClient)) {
	list := g.borrowSpectators(c.Position())
	defer releaseSpectators(list)
	for _, s := range *list {
		if p := s.player; p != nil && p.client != nil && p.CanSee(c.Position()) && p.CanSeeCreature(c) {
			p.sendMapToCast(send)
		}
	}
}

func sendCreatureHealthTo(spectators []*Creature, target *Creature) {
	for _, s := range spectators {
		if p := s.player; p != nil && p.CanSee(target.Position()) && p.CanSeeCreature(target) {
			p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureHealth(target) })
		}
	}
}

func (g *Game) addCreatureHealth(target *Creature) {
	list := g.borrowSpectators(target.Position())
	defer releaseSpectators(list)
	sendCreatureHealthTo(*list, target)
}

func (p *Player) sendCancelTarget() {
	p.sendMapToCast(func(c MapCreatureClient) { c.SendCancelTarget() })
}

// Clearing the attack target also reaches summons and releases the follow target.
func (p *Player) clearTarget() { p.setAttackedTarget(nil) }

// Equal bounds skip the RNG. The hook receives the original bound order.
func (g *Game) roll(lo, hi int32, distribution tools.Distribution) int32 {
	if lo == hi {
		return lo
	}
	if g.CombatRandom != nil {
		return g.CombatRandom(lo, hi, distribution)
	}
	return tools.RandomRange(lo, hi, distribution)
}

func (g *Game) shuffle(n int) []int {
	if g.ShuffleRandom != nil {
		return g.ShuffleRandom(n)
	}
	return g.randPerm(n)
}

func (g *Game) checkCreatureAttack(id uint32) {
	p := g.livePlayer(id)
	if p == nil || p.health <= 0 || p.attacked == nil {
		return
	}
	c := p.attacked
	// A walk-posted attack can run before think revalidates visibility.
	if c.IsRemoved() {
		p.internalCreatureDisappear(c, true)
		return
	}
	if !p.CanSeeCreature(c) {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnAttack(&p.Creature, func() { p.setAttackedTarget(nil) })
		c = p.attacked
		if c == nil || !p.CanSeeCreature(c) {
			return
		}
	}
	// Both onAttacked hooks run even for a dead target.
	p.addInFight()
	c.onAttacked()
	if c.health <= 0 {
		return
	}
	if !g.combatSight(p.Position(), c.Position()) {
		return
	}
	// Arm lastAttack before trying a weapon or fist even if the attempt fails. Elapsed milliseconds compare as uint64.
	now := g.now()
	if p.lastAttack == 0 {
		p.lastAttack = uint64(now - int64(p.attackSpeed()) - 1)
	} else if uint64(now)-p.lastAttack < uint64(p.attackSpeed()) {
		return
	}
	if p.HasCondition(conditionPacified, 0) && !p.HasCustomFlag(enums.PlayerCustomFlag_IgnorePacification) {
		p.lastAttack = uint64(now)
		return
	}
	item := p.getWeapon(false)
	if spec := g.weaponSpec(item); spec != nil {
		if !spec.Swing && !p.canDoAction() {
			// A pending action defers the swing before weapon selection.
			p.setActionTask(time.Duration(p.nextActionTime())*time.Millisecond, func() { g.checkCreatureAttack(id) })
			return
		}
		if (spec.Exhaustion == 0 || !p.HasCondition(conditionExhaust, exhaustCombat)) && g.useWeapon(p, spec, item, c) {
			p.lastAttack = uint64(g.now())
		}
		p.updateWeapon()
	} else if g.useFist(p, c) {
		p.lastAttack = uint64(g.now())
	}
}

// Attack speed is in milliseconds.
func (p *Player) attackSpeed() uint32 {
	if weapon := p.weapon; weapon != nil {
		if speed := weapon.intAttr("attackspeed", int32(weapon.Type().AttackSpeed)); speed != 0 {
			return uint32(speed)
		}
	}
	speed := uint32(1500)
	if p.vocation != nil {
		speed = p.vocation.AttackSpeed
	}
	return speed / uint32(max(1, len(p.getWeapons())))
}

func (p *Player) attackFactor() float32 {
	switch p.fight {
	case FIGHTMODE_BALANCED:
		return 1.2
	case FIGHTMODE_DEFENSE:
		return 2
	default:
		return 1
	}
}

// The damage factor is float32, but the division uses float64.
func maxWeaponDamage(level uint32, attackSkill, attackValue int32, factor float32) int32 {
	q := float64(attackValue)*(float64(attackSkill)+5.8)/25 + float64(int32(level)-1)/10.
	return cppInt32(math.Ceil(2 * q / float64(factor)))
}

func (p *Player) sendCritical() {
	if p.g.cfgBool(config.DisplayCriticalHit) {
		p.g.animatedText(p.Position(), enums.COLOR_DARKRED, "CRITICAL!")
	}
}

func (g *Game) useFist(p *Player, c *Creature) bool {
	if !position.AreInRange3(1, 1, 0, p.Position(), c.Position()) {
		return false
	}
	maxDamage := float64(maxWeaponDamage(p.level, p.skillLevel(enums.SKILL_FIST), g.cfgNum(config.FistBaseAttack), p.attackFactor()))
	if g.roll(1, 100, tools.DistroUniform) < g.cfgNum(config.CriticalHitChance) {
		// Match the glibc power result so rounding at the next floor agrees.
		maxDamage = tools.PowGlibc(maxDamage, g.cfgDouble(config.CriticalHitMul))
		p.sendCritical()
	}
	if m := p.vocMult(datapack.MultiplierMelee); p.vocation != nil && m != 1 {
		maxDamage *= float64(m)
	}
	maxDamage = math.Floor(maxDamage)
	// The x86-64 conversion maps NaN or overflow to INT_MIN. The RNG then swaps the bounds.
	damage := -g.roll(0, cppInt32(maxDamage), tools.DistroNormal)
	fist := NewCombatParams()
	fist.BlockedByArmor, fist.BlockedByShield, fist.Type = true, true, enums.COMBAT_PHYSICALDAMAGE
	g.doCombatTarget(&p.Creature, c, damage, damage, &fist, g.combatHealthFunc)
	if !p.HasFlag(enums.PlayerFlag_NotGainSkill) && p.addAttackSkillPoint {
		p.addSkillAdvance(enums.SKILL_FIST, 1)
	}
	return true
}

// A player receives the attacker square even for a blocked hit. Negative squareColor rolls 0 through 254.
func (p *Player) blockHitSquare(attacker *Creature) {
	color := int16(p.g.cfgNum(config.SquareColor))
	if color < 0 {
		color = int16(p.g.roll(0, 254, tools.DistroUniform))
	}
	if p.client != nil && !attacker.IsRemoved() && p.CanSee(attacker.Position()) && p.CanSeeCreature(attacker) {
		p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureSquare(attacker, uint8(color)) })
	}
}
func (p *Player) addSkillAdvance(skill enums.Skills, count uint32) {
	p.AddSkillTry(uint32(skill), count, true)
}

// AddSkillTry applies training progress to the specified skill.
func (p *Player) AddSkillTry(skillID, count uint32, multiplier bool) {
	if skillID > uint32(enums.SKILL_LAST) || count == 0 {
		return
	}
	skill := enums.Skills(skillID)
	s := &p.skills[skill]
	if p.vocation == nil {
		s[SKILL_TRIES] += count
		return
	}
	curr := p.vocation.ReqSkillTries(int32(skill), int32(s[SKILL_LEVEL]))
	next := p.vocation.ReqSkillTries(int32(skill), int32(s[SKILL_LEVEL]+1))
	if curr > next {
		return
	}
	// The scaled count and the accumulated tries both keep uint32 wraparound.
	if multiplier {
		count = cppUint32(float64(count) * p.skillRates[skill] * p.g.cfgDouble(config.RateSkill))
	}
	advanced := false
	for s[SKILL_TRIES]+count >= next {
		count -= next - s[SKILL_TRIES]
		s[SKILL_TRIES], s[SKILL_PERCENT] = 0, 0
		s[SKILL_LEVEL]++
		advanced = true
		msg := "You advanced in " + skillName(int(skill))
		if p.g.cfgBool(config.AdvancingSkillLevel) {
			msg += fmt.Sprintf(" [%d]", s[SKILL_LEVEL])
		}
		p.SendTextMessage(enums.MSG_EVENT_ADVANCE, msg+".")
		p.executeAdvanceEvents(skill, s[SKILL_LEVEL]-1, s[SKILL_LEVEL])
		curr, next = next, p.vocation.ReqSkillTries(int32(skill), int32(s[SKILL_LEVEL]+1))
		if curr > next {
			count = 0
			break
		}
	}
	if count != 0 {
		s[SKILL_TRIES] += count
	}
	if pct := uint32(percentLevel(uint64(s[SKILL_TRIES]), uint64(next))); s[SKILL_PERCENT] != pct || advanced {
		s[SKILL_PERCENT] = pct
		p.sendStatusToCast(PlayerStatusClient.SendSkills)
	}
}

// Advance handlers run in registration order after the advancement message.
func (p *Player) executeAdvanceEvents(skill enums.Skills, oldLevel, newLevel uint32) {
	if p.g.Scripts != nil {
		p.g.Scripts.OnAdvance(p, uint8(skill), oldLevel, newLevel)
	}
}

func (p *Player) sendMapToCast(send func(MapCreatureClient)) {
	p.sendToCast(func(client GameClient) { send(client) })
}

func (p *Player) sendInventoryToCast(send func(InventoryClient)) {
	p.sendToCast(func(client GameClient) { send(client) })
}

func (p *Player) sendStatusToCast(send func(PlayerStatusClient)) {
	p.sendToCast(func(client GameClient) { send(client) })
}

func (p *Player) sendChannelToCast(send func(ChannelClient)) {
	p.sendToCast(func(client GameClient) { send(client) })
}

// Cast viewers receive these packets only while the owner has a client.
func (p *Player) sendToCast(send func(GameClient)) {
	if p.g.staging() {
		p.g.deferFx(func() { p.sendToCast(send) })
		return
	}
	if p.client == nil {
		return
	}
	send(p.client)
	for _, viewer := range p.cast.viewers {
		send(viewer.client)
	}
}
func (g *Game) animatedText(pos position.Position, color enums.Color, msg string) {
	list := g.borrowSpectators(pos)
	defer releaseSpectators(list)
	for _, s := range *list {
		if p := s.player; p != nil && p.CanSee(pos) {
			p.sendMapToCast(func(c MapCreatureClient) { c.SendAnimatedText(pos, uint8(color), msg) })
		}
	}
}
