// SPDX-License-Identifier: GPL-3.0-or-later

// The game queue owns the weapon registry and all related state.

package world

import (
	"math"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// WeaponKind identifies the category used by weapon handling.
type WeaponKind uint8

const (
	WeaponMelee WeaponKind = iota
	WeaponDistance
	WeaponWand
)

// Reload replaces the entire immutable registry.
type WeaponSpec struct {
	Kind                                             WeaponKind
	ID                                               uint16
	Scripted                                         bool
	Level, MagLevel, Mana, ManaPercent, Soul         int32
	Exhaustion                                       uint32
	Premium, Enabled, WieldUnproperly, Swing         bool
	AmmoAction                                       enums.AmmoAction
	Vocations                                        map[int32]bool
	Params                                           CombatParams
	ElementType                                      enums.CombatType
	ElementDamage                                    int32
	HitChance, MaxHitChance, BreakChance, AmmoAttack int32
	MinChange, MaxChange                             int32
}

// NewWeaponParams constructs the parameters for a weapon definition.
func NewWeaponParams(kind WeaponKind) CombatParams {
	p := NewCombatParams()
	p.Type = enums.COMBAT_PHYSICALDAMAGE
	p.BlockedByArmor, p.BlockedByShield = true, true
	switch kind {
	case WeaponDistance:
		p.BlockedByShield = false
	case WeaponWand:
		p.BlockedByArmor, p.BlockedByShield = false, false
	}
	return p
}

func (it *Item) getShootRange() int32 { return it.intAttr("shootrange", int32(it.Type().ShootRange)) }
func (it *Item) getHitChance() int32  { return it.intAttr("hitchance", it.Type().HitChance) }

func (p *Player) equipped(slot Slot) *Item {
	it := p.inventory[slot]
	if it == nil {
		return nil
	}
	if slot == SLOT_LEFT || slot == SLOT_RIGHT {
		if it.Type().WieldPosition == uint16(SLOT_HAND) {
			return it
		}
		return nil
	}
	if it.Type().WieldPosition == uint16(slot) {
		return it
	}
	return nil
}

func (g *Game) weaponSpec(it *Item) *WeaponSpec {
	if it == nil || g.Scripts == nil {
		return nil
	}
	return g.Scripts.Weapon(it.ID)
}

// A launcher without matching registered ammunition is skipped in favor of the next slot.
func (p *Player) getWeapon(ignoreAmmo bool) *Item {
	if p.weapon != nil {
		return p.weapon
	}
	g := p.g
	for slot := SLOT_RIGHT; slot <= SLOT_LEFT; slot++ {
		item := p.equipped(slot)
		if item == nil || item.Type().WeaponType != enums.WEAPON_DIST {
			continue
		}
		if !ignoreAmmo && item.Type().AmmoType != enums.AMMO_NONE {
			if ammo := p.inventory[SLOT_AMMO]; ammo != nil && ammo.Type().AmmoType == item.Type().AmmoType && g.weaponSpec(ammo) != nil {
				p.shootRange = uint32(item.getShootRange())
				return ammo
			}
		} else if g.weaponSpec(item) != nil {
			p.shootRange = uint32(item.getShootRange())
			return item
		}
	}
	return nil
}

func (p *Player) getWeapons() []*Item {
	var out []*Item
	for slot := SLOT_RIGHT; slot <= SLOT_LEFT; slot++ {
		item := p.equipped(slot)
		if item == nil {
			continue
		}
		switch t := item.Type(); t.WeaponType {
		case enums.WEAPON_DIST:
			if t.AmmoType != enums.AMMO_NONE {
				continue
			}
			fallthrough
		case enums.WEAPON_SWORD, enums.WEAPON_CLUB, enums.WEAPON_AXE, enums.WEAPON_FIST, enums.WEAPON_WAND:
			if p.g.weaponSpec(item) != nil {
				out = append(out, item)
			}
		}
	}
	return out
}

func (p *Player) updateWeapon() {
	weapons := p.getWeapons()
	switch {
	case len(weapons) == 0:
		p.weapon = nil
	case p.weapon == nil || len(weapons) == 1 || weapons[1] == p.weapon:
		p.weapon = weapons[0]
	case weapons[0] == p.weapon:
		p.weapon = weapons[1]
	default:
		p.weapon = nil
	}
	if p.weapon != nil {
		p.shootRange = uint32(p.weapon.getShootRange())
	}
}

func (p *Player) weaponType() enums.WeaponType {
	if item := p.getWeapon(false); item != nil {
		return item.Type().WeaponType
	}
	return enums.WEAPON_NONE
}

func (p *Player) canDoAction() bool { return p.nextAction <= p.g.now() }

// Next-action delay is in milliseconds, with a 50 ms floor.
func (p *Player) nextActionTime() int64 { return max(50, p.nextAction-p.g.now()) }

func (p *Player) setNextActionTask(id dispatch.EventID) {
	if p.actionTask != 0 {
		p.g.stopEvent(p.actionTask)
		p.actionTask = 0
	}
	if id != 0 {
		p.actionTask = id
		p.idleTime = 0
	}
}

func (w *WeaponSpec) manaCost(p *Player) int32 {
	if w.Mana != 0 {
		return max(0, w.Mana)
	}
	if w.ManaPercent != 0 {
		return percentManaCost(p.MaxMana(), w.ManaPercent)
	}
	return 0
}

func (g *Game) playerWeaponCheck(p *Player, w *WeaponSpec, target *Creature) int32 {
	if w.Kind == WeaponDistance && g.Items.Get(int32(w.ID)).WeaponType == enums.WEAPON_AMMO {
		if bow := p.getWeapon(true); bow != nil {
			if bs := g.weaponSpec(bow); bs != nil {
				return g.playerWeaponCheck(p, bs, target)
			}
		}
	}
	pp, tp := p.Position(), target.Position()
	if pp.Z != tp.Z {
		return 0
	}
	it := g.Items.Get(int32(w.ID))
	rng := int32(it.ShootRange)
	if it.WeaponType == enums.WEAPON_AMMO {
		rng = int32(p.shootRange)
	}
	if max(abs32(int32(pp.X)-int32(tp.X)), abs32(int32(pp.Y)-int32(tp.Y))) > rng {
		return 0
	}
	if p.HasFlag(enums.PlayerFlag_IgnoreEquipCheck) {
		return 100
	}
	if !w.Enabled || p.mana < w.manaCost(p) || p.Soul() < w.Soul || (w.Premium && !p.IsPremium()) {
		return 0
	}
	if len(w.Vocations) != 0 && !w.Vocations[int32(p.vocationID)] {
		return 0
	}
	mod := int32(100)
	// Requirement accessors reinterpret the signed fields as uint32.
	if p.Level() < uint32(w.Level) {
		if w.WieldUnproperly {
			mod /= 2
		} else {
			mod = 0
		}
	}
	if p.MagicLevel() < uint32(w.MagLevel) {
		if w.WieldUnproperly {
			mod /= 2
		} else {
			mod = 0
		}
	}
	return mod
}

func (g *Game) useWeapon(p *Player, w *WeaponSpec, item *Item, target *Creature) bool {
	if w.Kind == WeaponDistance {
		return g.useDistanceWeapon(p, w, item, target)
	}
	mod := g.playerWeaponCheck(p, w, target)
	if mod == 0 {
		return false
	}
	g.internalUseWeaponTarget(p, w, item, target, mod)
	if w.Kind == WeaponMelee && w.ElementDamage != 0 && w.ElementType != enums.COMBAT_NONE &&
		target.health > 0 && !target.IsRemoved() && p.health > 0 && !p.IsRemoved() && !item.IsRemoved() {
		element := NewCombatParams()
		element.Type = w.ElementType
		damage := g.elementDamage(p, w, item)
		g.doCombatTarget(&p.Creature, target, damage, damage, &element, g.combatHealthFunc)
	}
	return true
}

func (g *Game) internalUseWeaponTarget(p *Player, w *WeaponSpec, item *Item, target *Creature, mod int32) {
	if w.Scripted {
		g.Scripts.OnUseWeapon(p, w, target, position.Position{})
	} else {
		g.auditNativeWeapon(w, target.Position(), func() {
			damage := g.weaponDamage(p, w, target, item, false) * mod / 100
			params := w.Params
			g.doCombatTarget(&p.Creature, target, damage, damage, &params, g.combatHealthFunc)
		})
	}
	tile := target.tile
	g.onUsedAmmo(p, w, item, tile)
	g.onUsedWeapon(p, w, item)
}

func (g *Game) internalUseWeaponTile(p *Player, w *WeaponSpec, item *Item, tile *Tile) {
	if w.Scripted {
		g.Scripts.OnUseWeapon(p, w, nil, tile.pos)
	} else {
		g.auditNativeWeapon(w, tile.pos, func() {
			params := w.Params
			g.postCombatEffects(&p.Creature, tile.pos, &params)
			g.addMagicEffect(tile.pos, uint8(enums.MAGIC_EFFECT_POFF))
		})
	}
	g.onUsedAmmo(p, w, item, tile)
	g.onUsedWeapon(p, w, item)
}

func (g *Game) auditNativeWeapon(w *WeaponSpec, pos position.Position, run func()) {
	if observer, ok := g.Scripts.(interface {
		AuditNativeWeapon(*WeaponSpec, position.Position, func())
	}); ok {
		observer.AuditNativeWeapon(w, pos, run)
		return
	}
	run()
}

func (g *Game) onUsedWeapon(p *Player, w *WeaponSpec, item *Item) {
	if !p.HasFlag(enums.PlayerFlag_NotGainSkill) {
		if skill, points, ok := p.weaponSkillType(w, item); ok {
			p.addSkillAdvance(skill, points)
		}
	}
	if !p.HasFlag(enums.PlayerFlag_HasNoExhaustion) && w.Exhaustion > 0 {
		p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: exhaustCombat, Ticks: int32(w.Exhaustion)})
	}
	if cost := w.manaCost(p); cost > 0 {
		g.paySpellCost(p, uint32(cost), 0)
	}
	if !p.HasFlag(enums.PlayerFlag_HasInfiniteSoul) && w.Soul > 0 {
		p.changeSoul(-w.Soul)
	}
}

func (p *Player) weaponSkillType(w *WeaponSpec, item *Item) (enums.Skills, uint32, bool) {
	switch w.Kind {
	case WeaponMelee:
		var points uint32
		if p.addAttackSkillPoint && (p.lastAttackBlockType == enums.BLOCK_ARMOR || p.lastAttackBlockType == enums.BLOCK_NONE) {
			points = 1
		}
		switch item.Type().WeaponType {
		case enums.WEAPON_SWORD:
			return enums.SKILL_SWORD, points, true
		case enums.WEAPON_CLUB:
			return enums.SKILL_CLUB, points, true
		case enums.WEAPON_AXE:
			return enums.SKILL_AXE, points, true
		case enums.WEAPON_FIST:
			return enums.SKILL_FIST, points, true
		}
	case WeaponDistance:
		var points uint32
		if p.addAttackSkillPoint {
			switch p.lastAttackBlockType {
			case enums.BLOCK_NONE:
				points = 2
			case enums.BLOCK_ARMOR:
				points = 1
			}
		}
		return enums.SKILL_DIST, points, true
	}
	return 0, 0, false
}

func (g *Game) onUsedAmmo(p *Player, w *WeaponSpec, item *Item, dest *Tile) {
	if !g.cfgBool(config.RemoveWeaponAmmo) {
		return
	}
	if w.Kind == WeaponDistance && w.AmmoAction == enums.AMMOACTION_MOVEBACK && w.BreakChance > 0 &&
		g.roll(1, 100, tools.DistroUniform) < w.BreakChance {
		g.transformItem(item, item.ID, max32(0, int32(item.ItemCount())-1))
		return
	}
	switch w.AmmoAction {
	case enums.AMMOACTION_REMOVECOUNT:
		g.transformItem(item, item.ID, max32(0, int32(item.ItemCount())-1))
	case enums.AMMOACTION_REMOVECHARGE:
		g.transformItem(item, item.ID, max32(0, int32(item.Charges())-1))
	case enums.AMMOACTION_MOVE:
		g.internalMoveItemToTile(item, dest, 1)
	case enums.AMMOACTION_MOVEBACK:
	default:
		if item.hasCharges() {
			g.transformItem(item, item.ID, max32(0, int32(item.Charges())-1))
		}
	}
}

// Critical damage always rolls, with the multiplier applied before truncation.
func (g *Game) criticalMax(p *Player, maxValue float64, mult int) float64 {
	if g.roll(1, 100, tools.DistroUniform) < g.cfgNum(config.CriticalHitChance) {
		maxValue = tools.PowGlibc(maxValue, g.cfgDouble(config.CriticalHitMul))
		p.sendCritical()
	}
	if m := p.vocMult(mult); p.vocation != nil && m != 1 {
		maxValue *= float64(m)
	}
	return maxValue
}

func (g *Game) weaponDamage(p *Player, w *WeaponSpec, target *Creature, item *Item, maxDamage bool) int32 {
	switch w.Kind {
	case WeaponMelee:
		skill := p.weaponSkill(item)
		attack := max32(0, item.attackValue()+item.extraAttackValue()-w.ElementDamage)
		ret := cppInt32(math.Floor(g.criticalMax(p, float64(maxWeaponDamage(p.level, skill, attack, p.attackFactor())), datapack.MultiplierMelee)))
		if maxDamage {
			return -ret
		}
		return -g.roll(0, ret, tools.DistroNormal)
	case WeaponDistance:
		attack := w.AmmoAttack
		if item.Type().WeaponType == enums.WEAPON_AMMO {
			if bow := p.getWeapon(true); bow != nil {
				attack += bow.attackValue() + bow.extraAttackValue()
			}
		}
		skill := p.skillLevel(enums.SKILL_DIST)
		ret := cppInt32(math.Floor(g.criticalMax(p, float64(maxWeaponDamage(p.level, skill, attack, p.attackFactor())), datapack.MultiplierDistance)))
		if maxDamage {
			return -ret
		}
		var minValue int32
		if target != nil {
			if target.player != nil {
				minValue = cppInt32(math.Ceil(float64(p.level) * 0.1))
			} else {
				minValue = cppInt32(math.Ceil(float64(p.level) * 0.2))
			}
		}
		return -g.roll(minValue, ret, tools.DistroNormal)
	default:
		mult := float32(1)
		if p.vocation != nil {
			mult = p.vocMult(datapack.MultiplierWand)
		}
		maxValue := cppInt32(float64(float32(w.MaxChange) * mult))
		if maxDamage {
			p.sendCritical()
			return -maxValue
		}
		minValue := cppInt32(float64(float32(w.MinChange) * mult))
		return g.roll(-minValue, -maxValue, tools.DistroNormal)
	}
}

func (g *Game) elementDamage(p *Player, w *WeaponSpec, item *Item) int32 {
	skill := p.weaponSkill(item)
	v := g.criticalMax(p, float64(maxWeaponDamage(p.level, skill, w.ElementDamage, p.attackFactor())), datapack.MultiplierMelee)
	return -g.roll(0, cppInt32(math.Floor(v)), tools.DistroNormal)
}

// Distance hit chance uses float32 arithmetic.
func distanceChance(maxHitChance int32, distance int32, skill uint32) (int32, bool) {
	f := func(mult float32, cap uint32) uint32 { return uint32(mult * float32(min(skill, cap))) }
	var c uint32
	switch maxHitChance {
	case 75:
		switch distance {
		case 1:
			c = f(1, 74) + 1
		case 2:
			c = f(2.4, 28) + 8
		case 3:
			c = f(1.55, 45) + 6
		case 4:
			c = f(1.25, 58) + 3
		case 5:
			c = f(1, 74) + 1
		case 6:
			c = f(0.8, 90) + 3
		case 7:
			c = f(0.7, 104) + 2
		default:
			return 0, false
		}
	case 90:
		switch distance {
		case 1:
			c = f(1.2, 74) + 1
		case 2:
			c = f(3.2, 28)
		case 3:
			c = f(2.0, 45)
		case 4:
			c = f(1.55, 58)
		case 5:
			c = f(1.2, 74) + 1
		case 6, 7:
			c = f(1.0, 90)
		default:
			return 0, false
		}
	case 100:
		switch distance {
		case 1:
			c = f(1.35, 73) + 1
		case 2:
			c = f(3.2, 30) + 4
		case 3:
			c = f(2.05, 48) + 2
		case 4:
			c = f(1.5, 65) + 2
		case 5:
			c = f(1.35, 73) + 1
		case 6:
			c = f(1.2, 87) - 4
		case 7:
			c = f(1.1, 90) + 1
		default:
			return 0, false
		}
	default:
		return maxHitChance, true
	}
	return int32(c), true
}

func (g *Game) useDistanceWeapon(p *Player, w *WeaponSpec, item *Item, target *Creature) bool {
	mod := g.playerWeaponCheck(p, w, target)
	if mod == 0 {
		return false
	}
	chance := w.HitChance
	if chance == -1 {
		pp, tp := p.Position(), target.Position()
		distance := max(abs32(int32(pp.X)-int32(tp.X)), abs32(int32(pp.Y)-int32(tp.Y)))
		c, ok := distanceChance(w.MaxHitChance, distance, uint32(p.skillLevel(enums.SKILL_DIST)))
		if ok {
			chance = c
		} else {
			chance = w.HitChance
		}
	}
	if item.Type().WeaponType == enums.WEAPON_AMMO {
		if bow := p.getWeapon(true); bow != nil && bow.getHitChance() != -1 {
			chance += bow.getHitChance()
		}
	}
	if g.roll(1, 100, tools.DistroUniform) > chance {
		dest := target.tile
		if !position.AreInRange3(1, 1, 0, p.Position(), target.Position()) {
			offsets := [9][2]int32{{-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 0}, {0, 1}, {1, -1}, {1, 0}, {1, 1}}
			tp := target.Position()
			for _, i := range g.shuffle(len(offsets)) {
				t := g.Map.GetTile(int32(tp.X)+offsets[i][0], int32(tp.Y)+offsets[i][1], int32(tp.Z))
				if t != nil && !t.hasProperty(IMMOVABLEBLOCKSOLID) && t.ground != nil {
					dest = t
					break
				}
			}
		}
		g.internalUseWeaponTile(p, w, item, dest)
	} else {
		g.internalUseWeaponTarget(p, w, item, target, mod)
	}
	return true
}
