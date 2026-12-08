// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"math"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// MonsterSpellKind distinguishes how a monster spell is dispatched.
type MonsterSpellKind uint8

const (
	MonsterSpellRegistered MonsterSpellKind = iota + 1

	MonsterSpellScripted
	MonsterSpellMelee
	MonsterSpellPhysical
	MonsterSpellDrown
	MonsterSpellFire
	MonsterSpellEnergy
	MonsterSpellEarth
	MonsterSpellIce
	MonsterSpellHoly
	MonsterSpellDeath
	MonsterSpellLifeDrain
	MonsterSpellManaDrain
	MonsterSpellHealing
	MonsterSpellUndefined
	MonsterSpellSpeed
	MonsterSpellOutfit
	MonsterSpellInvisible
	MonsterSpellDrunk
	MonsterSpellAttributes
	MonsterSpellFireField
	MonsterSpellPoisonField
	MonsterSpellEnergyField
	MonsterSpellDamageOverTime
	MonsterSpellStrength
	MonsterSpellEffect
)

// MonsterAreaKind identifies the geometry used to select targets for a monster spell.
type MonsterAreaKind uint8

const (
	MonsterAreaNone MonsterAreaKind = iota
	MonsterAreaLength
	MonsterAreaRadius
)

// MonsterSpellArea holds the dimensions of a spell's area of effect.
type MonsterSpellArea struct {
	Kind           MonsterAreaKind
	Length, Spread int32
	Radius         int32
}

// MonsterConditionKind identifies the effect applied by a monster spell condition.
type MonsterConditionKind uint8

const (
	MonsterConditionDamage MonsterConditionKind = iota + 1
	MonsterConditionSpeed
	MonsterConditionOutfit
	MonsterConditionInvisible
	MonsterConditionDrunk
	MonsterConditionAttributes
)

// MonsterSpellCondition carries the timing and effect parameters for a configured condition.
type MonsterSpellCondition struct {
	Kind MonsterConditionKind
	Type int32

	Duration int32

	MinDamage, MaxDamage, StartDamage int32
	TickInterval                      uint32

	SpeedChange int32

	Outfits []enums.Outfit

	Param enums.ConditionParam
	Value int32
	Buff  bool
	SubID uint32
}

// MonsterSpell describes a monster attack or defense and the rules for casting it.
type MonsterSpell struct {
	Kind MonsterSpellKind

	Name, Script string
	ScriptRef    uint64

	Interval, Chance, Range        uint32
	MinCombatValue, MaxCombatValue int32

	IsCombatSpell bool
	IsMelee       bool

	NeedTarget, NeedDirection bool
	Area                      MonsterSpellArea

	CombatType      enums.CombatType
	BlockedByShield bool
	BlockedByArmor  bool
	Aggressive      bool
	CreateItem      uint32
	Effect          enums.MagicEffect
	DistanceEffect  enums.ShootEffect

	Condition *MonsterSpellCondition
}

func monsterMaxMeleeDamage(attackSkill, attackValue int32) int32 {
	a := float64(attackValue) * 0.05
	b := float64(attackSkill) * a
	c := float64(attackValue) * 0.5
	return int32(math.Ceil(float64(b + c)))
}

func monsterAbs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func (l *monsterLoader) monsterReadOutfits(n *tools.XMLNode, outfits []enums.Outfit) []enums.Outfit {
	if v, ok := n.ReadInteger("type"); ok {
		o := enums.Outfit{LookType: uint16(v)}
		if v, ok := n.ReadInteger("head"); ok {
			o.LookHead = uint8(v)
		}
		if v, ok := n.ReadInteger("body"); ok {
			o.LookBody = uint8(v)
		}
		if v, ok := n.ReadInteger("legs"); ok {
			o.LookLegs = uint8(v)
		}
		if v, ok := n.ReadInteger("feet"); ok {
			o.LookFeet = uint8(v)
		}
		if v, ok := n.ReadInteger("addons"); ok {
			o.LookAddons = uint8(v)
		}
		outfits = append(outfits, o)
	}

	if v, ok := monsterIntEither(n, "typeex", "item"); ok {
		outfits = append(outfits, enums.Outfit{LookTypeEx: uint16(v)})
	}

	if v, ok := n.ReadString("monster"); ok {
		if mt := l.ms.Get(v); mt != nil {
			outfits = append(outfits, mt.Outfit)
		}
	}
	return outfits
}

func (l *monsterLoader) monsterChildOutfits(node *tools.XMLNode) []enums.Outfit {
	var outfits []enums.Outfit
	for _, c := range node.Children {
		if !c.NameIs("outfit") {
			continue
		}
		outfits = l.monsterReadOutfits(c, outfits)
	}
	return outfits
}

func (l *monsterLoader) deserializeSpell(node *tools.XMLNode, description string) (MonsterSpell, bool) {
	sb := MonsterSpell{Chance: 100, Interval: 2000}

	var name, scriptName string
	isScripted := false
	if v, ok := node.ReadString("script"); ok {
		scriptName = v
		isScripted = true
	} else if v, ok := node.ReadString("name"); ok {
		name = v
	} else {
		return sb, false
	}

	readMonsterSpellOptions(node, &sb)
	sb.Name, sb.Script = name, scriptName
	if l.opt.SpellExists != nil && l.opt.SpellExists(name) {
		sb.Kind = MonsterSpellRegistered
		return sb, true
	}
	if isScripted {
		ok := l.readMonsterScriptedSpell(node, &sb)
		return sb, ok
	}

	readMonsterCombatArea(node, &sb)
	if !l.readMonsterCombatSpell(node, description, &sb) {
		return sb, false
	}
	l.readMonsterSpellEffects(node, description, &sb)

	return sb, true
}

func readMonsterSpellOptions(node *tools.XMLNode, sb *MonsterSpell) {
	if v, ok := monsterIntEither(node, "speed", "interval"); ok {
		sb.Interval = uint32(max(1, v))
	}

	if v, ok := node.ReadInteger("chance"); ok {
		if v < 0 || v > 100 {
			v = 100
		}
		sb.Chance = uint32(v)
	}

	if v, ok := node.ReadInteger("range"); ok {
		if v < 0 {
			v = 0
		}
		if v > monsterMaxViewportX*2 {
			v = monsterMaxViewportX * 2
		}
		sb.Range = uint32(v)
	}

	if v, ok := node.ReadInteger("min"); ok {
		sb.MinCombatValue = v
	}
	if v, ok := node.ReadInteger("max"); ok {
		sb.MaxCombatValue = v
	}

	if monsterAbs(sb.MinCombatValue) > monsterAbs(sb.MaxCombatValue) {
		sb.MinCombatValue, sb.MaxCombatValue = sb.MaxCombatValue, sb.MinCombatValue
	}
}

func (l *monsterLoader) readMonsterScriptedSpell(node *tools.XMLNode, sb *MonsterSpell) bool {
	sb.Kind = MonsterSpellScripted
	if v, ok := node.ReadString("direction"); ok {
		sb.NeedDirection = tools.BooleanString(v)
	}
	if v, ok := node.ReadString("target"); ok {
		sb.NeedTarget = tools.BooleanString(v)
	}
	if load := l.opt.LoadSpellScript; load != nil {
		ok, warnings := load(sb)
		l.list = append(l.list, warnings...)
		return ok
	}
	return true
}

func readMonsterCombatArea(node *tools.XMLNode, sb *MonsterSpell) {
	sb.IsCombatSpell = true
	sb.Aggressive = true
	sb.Effect = enums.MAGIC_EFFECT_NONE
	sb.DistanceEffect = enums.SHOOT_EFFECT_NONE

	if length, ok := node.ReadInteger("length"); ok && length > 0 {
		spread := int32(3)

		if v, ok := node.ReadInteger("spread"); ok {
			spread = max(0, v)
		}

		sb.Area = MonsterSpellArea{Kind: MonsterAreaLength, Length: length, Spread: spread}
		sb.NeedDirection = true
	}

	if radius, ok := node.ReadInteger("radius"); ok {

		if v, ok := node.ReadInteger("target"); ok {
			sb.NeedTarget = v != 0
		}

		sb.Area.Kind = MonsterAreaRadius
		sb.Area.Radius = radius
	}
}

func (l *monsterLoader) readMonsterCombatSpell(node *tools.XMLNode, description string, sb *MonsterSpell) bool {
	tmpName := tools.AsLowerCaseString(sb.Name)
	switch tmpName {
	case "melee", "distance":
		readMonsterMeleeSpell(node, sb)
	case "physical":
		sb.Kind = MonsterSpellPhysical
		sb.CombatType = enums.COMBAT_PHYSICALDAMAGE
		sb.BlockedByArmor = true
	case "drown":
		sb.Kind = MonsterSpellDrown
		sb.CombatType = enums.COMBAT_DROWNDAMAGE
	case "fire":
		sb.Kind = MonsterSpellFire
		sb.CombatType = enums.COMBAT_FIREDAMAGE
	case "energy":
		sb.Kind = MonsterSpellEnergy
		sb.CombatType = enums.COMBAT_ENERGYDAMAGE
	case "poison", "earth":
		sb.Kind = MonsterSpellEarth
		sb.CombatType = enums.COMBAT_EARTHDAMAGE
	case "ice":
		sb.Kind = MonsterSpellIce
		sb.CombatType = enums.COMBAT_ICEDAMAGE
	case "holy":
		sb.Kind = MonsterSpellHoly
		sb.CombatType = enums.COMBAT_HOLYDAMAGE
	case "death":
		sb.Kind = MonsterSpellDeath
		sb.CombatType = enums.COMBAT_DEATHDAMAGE
	case "lifedrain":
		sb.Kind = MonsterSpellLifeDrain
		sb.CombatType = enums.COMBAT_LIFEDRAIN
	case "manadrain":
		sb.Kind = MonsterSpellManaDrain
		sb.CombatType = enums.COMBAT_MANADRAIN
	case "healing":
		sb.Kind = MonsterSpellHealing
		aggressive := false
		if v, ok := node.ReadInteger("self"); ok {
			aggressive = v != 0
		}

		sb.CombatType = enums.COMBAT_HEALING
		sb.Aggressive = aggressive
	case "undefined":
		sb.Kind = MonsterSpellUndefined
		sb.CombatType = enums.COMBAT_UNDEFINEDDAMAGE
	case "speed":
		sb.Kind = MonsterSpellSpeed
		l.monsterSpeed(node, sb)
	case "outfit":
		sb.Kind = MonsterSpellOutfit
		l.monsterOutfit(node, sb)
	case "invisible":
		sb.Kind = MonsterSpellInvisible
		duration := int32(10000)
		if v, ok := node.ReadInteger("duration"); ok {
			duration = v
		}

		aggressive := false
		if v, ok := node.ReadInteger("self"); ok {
			aggressive = v != 0
		}

		sb.Aggressive = aggressive
		sb.Condition = &MonsterSpellCondition{Kind: MonsterConditionInvisible, Type: enums.ConditionInvisible, Duration: duration}
	case "drunk":
		sb.Kind = MonsterSpellDrunk
		duration := int32(10000)
		if v, ok := node.ReadInteger("duration"); ok {
			duration = v
		}

		sb.Condition = &MonsterSpellCondition{Kind: MonsterConditionDrunk, Type: enums.ConditionDrunk, Duration: duration}
	case "skills", "attributes":
		sb.Kind = MonsterSpellAttributes
		monsterAttributes(node, sb)
	case "firefield":
		sb.Kind = MonsterSpellFireField
		sb.CreateItem = 1492
	case "poisonfield":
		sb.Kind = MonsterSpellPoisonField
		sb.CreateItem = 1496
	case "energyfield":
		sb.Kind = MonsterSpellEnergyField
		sb.CreateItem = 1495
	case "firecondition", "energycondition", "drowncondition", "poisoncondition",
		"earthcondition", "freezecondition", "cursecondition", "dazzlecondition":
		sb.Kind = MonsterSpellDamageOverTime
		monsterDamageOverTime(node, tmpName, sb)
	case "strength":
		sb.Kind = MonsterSpellStrength
	case "effect":
		sb.Kind = MonsterSpellEffect
	default:
		l.warn("[Error - Monsters::deserializeSpell] %s - Unknown spell name: %s", description, sb.Name)
		return false
	}
	return true
}

func readMonsterMeleeSpell(node *tools.XMLNode, sb *MonsterSpell) {
	sb.Kind = MonsterSpellMelee
	var attack, skill int32
	if a, ok := node.ReadInteger("attack"); ok {
		attack = a
		if s, ok := node.ReadInteger("skill"); ok {
			skill = s
			sb.MinCombatValue = 0
			sb.MaxCombatValue = -monsterMaxMeleeDamage(skill, attack)
		}
	}

	tickInterval := uint32(10000)
	conditionType := enums.ConditionNone
	var intValue int32
	rd := func(tag string) bool {
		v, ok := node.ReadInteger(tag)
		if ok {
			intValue = v
		}
		return ok
	}
	switch {
	case rd("physical"):
		conditionType = enums.ConditionPhysical
	case rd("fire"):
		conditionType = enums.ConditionFire
	case rd("energy"):
		conditionType = enums.ConditionEnergy
	case rd("earth"):
		conditionType = enums.ConditionPoison
	case rd("freeze"):
		conditionType = enums.ConditionFreezing
	case rd("dazzle"):
		conditionType = enums.ConditionDazzled
	case rd("curse"):
		conditionType = enums.ConditionCursed
	case rd("drown"):
		conditionType = enums.ConditionDrown
		tickInterval = 5000
	case rd("poison"):
		conditionType = enums.ConditionPoison
		tickInterval = 5000
	}

	damage := monsterAbs(intValue)
	if v, ok := node.ReadInteger("tick"); ok && v > 0 {
		tickInterval = uint32(v)
	}

	if conditionType != enums.ConditionNone {
		sb.Condition = monsterDamageCondition(conditionType, damage, damage, 0, tickInterval)
	}

	sb.IsMelee = true
	sb.Range = 1

	sb.CombatType = enums.COMBAT_PHYSICALDAMAGE
	sb.BlockedByShield = true
	sb.BlockedByArmor = true
}

func (l *monsterLoader) readMonsterSpellEffects(node *tools.XMLNode, description string, sb *MonsterSpell) {
	for _, attr := range node.Children {
		if !attr.NameIs("attribute") {
			continue
		}

		strValue, ok := attr.ReadString("key")
		if !ok {
			continue
		}

		switch tools.AsLowerCaseString(strValue) {
		case "shooteffect":
			if v, ok := attr.ReadString("value"); ok {
				if shoot := tools.GetShootType(v); shoot != enums.SHOOT_EFFECT_UNKNOWN {
					sb.DistanceEffect = shoot
				} else {
					l.warn("[Warning - Monsters::deserializeSpell] %s - Unknown shootEffect: %s", description, v)
				}
			}
		case "areaeffect":
			if v, ok := attr.ReadString("value"); ok {
				if effect := tools.GetMagicEffect(v); effect != enums.MAGIC_EFFECT_UNKNOWN {
					sb.Effect = effect
				} else {
					l.warn("[Warning - Monsters::deserializeSpell] %s - Unknown areaEffect: %s", description, v)
				}
			}
		default:
			l.warn("[Warning - Monsters::deserializeSpells] Effect type \"%s\" does not exist.", strValue)
		}
	}
}

func monsterDamageCondition(conditionType, maxDamage, minDamage, startDamage int32, tickInterval uint32) *MonsterSpellCondition {
	return &MonsterSpellCondition{
		Kind: MonsterConditionDamage, Type: conditionType,
		MaxDamage: maxDamage, MinDamage: minDamage, StartDamage: startDamage, TickInterval: tickInterval,
	}
}

func monsterDamageOverTime(node *tools.XMLNode, tmpName string, sb *MonsterSpell) {
	conditionType := enums.ConditionNone
	tickInterval := uint32(2000)
	switch tmpName {
	case "firecondition":
		conditionType, tickInterval = enums.ConditionFire, 10000
	case "energycondition":
		conditionType, tickInterval = enums.ConditionEnergy, 10000
	case "earthcondition":
		conditionType, tickInterval = enums.ConditionPoison, 10000
	case "freezecondition":
		conditionType, tickInterval = enums.ConditionFreezing, 10000
	case "cursecondition":
		conditionType, tickInterval = enums.ConditionCursed, 10000
	case "dazzlecondition":
		conditionType, tickInterval = enums.ConditionDazzled, 10000
	case "drowncondition":
		conditionType, tickInterval = enums.ConditionDrown, 5000
	case "poisoncondition":
		conditionType, tickInterval = enums.ConditionPoison, 5000
	}

	if v, ok := node.ReadInteger("tick"); ok && v > 0 {
		tickInterval = uint32(v)
	}

	startDamage, minDamage, maxDamage := int32(0), monsterAbs(sb.MinCombatValue), monsterAbs(sb.MaxCombatValue)
	if v, ok := node.ReadInteger("start"); ok {
		startDamage = max(monsterAbs(v), minDamage)
	}

	sb.Condition = monsterDamageCondition(conditionType, maxDamage, minDamage, startDamage, tickInterval)
}

func (l *monsterLoader) monsterSpeed(node *tools.XMLNode, sb *MonsterSpell) {
	speedChange, duration := int32(0), int32(10000)
	if v, ok := node.ReadInteger("duration"); ok {
		duration = v
	}

	const (
		aggNo   = 0
		aggYes  = 1
		aggAuto = 2
	)
	aggressive := int32(aggAuto)
	if v, ok := node.ReadInteger("self"); ok {
		aggressive = v
	}

	if v, ok := node.ReadInteger("speedchange"); ok {
		speedChange = max(-1000, v)
	}

	outfits := l.monsterChildOutfits(node)

	conditionType := enums.ConditionParalyze
	if speedChange > 0 {
		conditionType = enums.ConditionHaste
		if aggressive == aggAuto {
			aggressive = aggNo
		}
	} else if aggressive == aggAuto {
		aggressive = aggYes
	}

	sb.Condition = &MonsterSpellCondition{
		Kind: MonsterConditionSpeed, Type: conditionType, Duration: duration,
		SpeedChange: speedChange, Outfits: outfits,
	}
	sb.Aggressive = aggressive != 0
}

func (l *monsterLoader) monsterOutfit(node *tools.XMLNode, sb *MonsterSpell) {
	outfits := l.monsterChildOutfits(node)
	if len(outfits) == 0 {
		outfits = l.monsterReadOutfits(node, outfits)
	}

	if len(outfits) == 0 {
		return
	}

	duration := int32(10000)
	if v, ok := node.ReadInteger("duration"); ok {
		duration = v
	}

	aggressive := false
	if v, ok := node.ReadInteger("self"); ok {
		aggressive = v != 0
	}

	sb.Condition = &MonsterSpellCondition{Kind: MonsterConditionOutfit, Type: enums.ConditionOutfit, Duration: duration, Outfits: outfits}
	sb.Aggressive = aggressive
}

func monsterAttributes(node *tools.XMLNode, sb *MonsterSpell) {
	duration, subID := uint32(10000), uint32(0)
	if v, ok := node.ReadInteger("duration"); ok {
		duration = uint32(v)
	}
	if v, ok := node.ReadInteger("subid"); ok {
		subID = uint32(v)
	}

	var intValue int32
	param := enums.CONDITIONPARAM_BUFF
	rd := func(p enums.ConditionParam, tags ...string) bool {
		for _, tag := range tags {
			if v, ok := node.ReadInteger(tag); ok {
				intValue = v
				param = p
				return true
			}
		}
		return false
	}

	_ = rd(enums.CONDITIONPARAM_SKILL_MELEE, "melee") ||
		rd(enums.CONDITIONPARAM_SKILL_FIST, "fist") ||
		rd(enums.CONDITIONPARAM_SKILL_CLUB, "club") ||
		rd(enums.CONDITIONPARAM_SKILL_AXE, "axe") ||
		rd(enums.CONDITIONPARAM_SKILL_SWORD, "sword") ||
		rd(enums.CONDITIONPARAM_SKILL_DISTANCE, "distance", "dist") ||
		rd(enums.CONDITIONPARAM_SKILL_SHIELD, "shielding", "shield") ||
		rd(enums.CONDITIONPARAM_SKILL_FISHING, "fishing", "fish") ||
		rd(enums.CONDITIONPARAM_SKILL_MELEEPERCENT, "meleePercent") ||
		rd(enums.CONDITIONPARAM_SKILL_FISTPERCENT, "fistPercent") ||
		rd(enums.CONDITIONPARAM_SKILL_CLUBPERCENT, "clubPercent") ||
		rd(enums.CONDITIONPARAM_SKILL_AXEPERCENT, "axePercent") ||
		rd(enums.CONDITIONPARAM_SKILL_SWORDPERCENT, "swordPercent") ||
		rd(enums.CONDITIONPARAM_SKILL_DISTANCEPERCENT, "distancePercent", "distPercent") ||
		rd(enums.CONDITIONPARAM_SKILL_SHIELDPERCENT, "shieldingPercent", "shieldPercent") ||
		rd(enums.CONDITIONPARAM_SKILL_FISHINGPERCENT, "fishingPercent", "fishPercent") ||
		rd(enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT, "maxhealth") ||
		rd(enums.CONDITIONPARAM_STAT_MAXMANAPERCENT, "maxmana") ||
		rd(enums.CONDITIONPARAM_STAT_SOULPERCENT, "soul") ||
		rd(enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT, "magiclevel", "maglevel") ||
		rd(enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT, "maxhealthPercent") ||
		rd(enums.CONDITIONPARAM_STAT_MAXMANAPERCENT, "maxmanaPercent") ||
		rd(enums.CONDITIONPARAM_STAT_SOULPERCENT, "soulPercent") ||
		rd(enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT, "magiclevelPercent", "maglevelPercent")

	if param != enums.CONDITIONPARAM_BUFF {
		sb.Condition = &MonsterSpellCondition{
			Kind: MonsterConditionAttributes, Type: enums.ConditionAttributes, Duration: int32(duration),
			Param: param, Value: intValue, SubID: subID,
		}
	}
}
