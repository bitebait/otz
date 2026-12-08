// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

var combatSets = map[string][]enums.CombatType{
	"elements":  {enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_FIREDAMAGE, enums.COMBAT_EARTHDAMAGE, enums.COMBAT_ICEDAMAGE},
	"magic":     {enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_FIREDAMAGE, enums.COMBAT_EARTHDAMAGE, enums.COMBAT_ICEDAMAGE, enums.COMBAT_HOLYDAMAGE, enums.COMBAT_DEATHDAMAGE},
	"energy":    {enums.COMBAT_ENERGYDAMAGE},
	"fire":      {enums.COMBAT_FIREDAMAGE},
	"poison":    {enums.COMBAT_EARTHDAMAGE},
	"earth":     {enums.COMBAT_EARTHDAMAGE},
	"ice":       {enums.COMBAT_ICEDAMAGE},
	"holy":      {enums.COMBAT_HOLYDAMAGE},
	"death":     {enums.COMBAT_DEATHDAMAGE},
	"lifedrain": {enums.COMBAT_LIFEDRAIN},
	"manadrain": {enums.COMBAT_MANADRAIN},
	"drown":     {enums.COMBAT_DROWNDAMAGE},
	"physical":  {enums.COMBAT_PHYSICALDAMAGE},
	"healing":   {enums.COMBAT_HEALING},
	"undefined": {enums.COMBAT_UNDEFINEDDAMAGE},
}

// The all suffix covers every slot, including combined combat types.
func addCombat(arr *[numCombat]int16, suffix string, v int32) bool {
	if suffix == "all" {
		for i := range arr {
			arr[i] += int16(v)
		}
		return true
	}
	set, ok := combatSets[suffix]
	if !ok {
		return false
	}
	for _, c := range set {
		arr[combatIndex(c)] += int16(v)
	}
	return true
}

var suppressKeys = map[string]int32{
	"suppressshock": enums.ConditionEnergy, "suppressenergy": enums.ConditionEnergy,
	"suppressburn": enums.ConditionFire, "suppressfire": enums.ConditionFire,
	"suppresspoison": enums.ConditionPoison, "suppressearth": enums.ConditionPoison,
	"suppressfreeze": enums.ConditionFreezing, "suppressice": enums.ConditionFreezing,
	"suppressdazzle": enums.ConditionDazzled, "suppressholy": enums.ConditionDazzled,
	"suppresscurse": enums.ConditionCursed, "suppressdeath": enums.ConditionCursed,
	"suppressdrown":        enums.ConditionDrown,
	"suppressphysical":     enums.ConditionPhysical,
	"suppresshaste":        enums.ConditionHaste,
	"suppressparalyze":     enums.ConditionParalyze,
	"suppressdrunk":        enums.ConditionDrunk,
	"suppressregeneration": enums.ConditionRegeneration,
	"suppresssoul":         enums.ConditionSoul,
	"suppressoutfit":       enums.ConditionOutfit,
	"suppressinvisible":    enums.ConditionInvisible,
	"suppressinfight":      enums.ConditionInFight,
	"suppressexhaust":      enums.ConditionExhaust,
	"suppressmuted":        enums.ConditionMuted,
	"suppresspacified":     enums.ConditionPacified,
	"suppresslight":        enums.ConditionLight,
	"suppressattributes":   enums.ConditionAttributes,
	"suppressmanashield":   enums.ConditionManaShield,
}

var elementKeys = map[string]enums.CombatType{
	"elementphysical":  enums.COMBAT_PHYSICALDAMAGE,
	"elementfire":      enums.COMBAT_FIREDAMAGE,
	"elementenergy":    enums.COMBAT_ENERGYDAMAGE,
	"elementearth":     enums.COMBAT_EARTHDAMAGE,
	"elementice":       enums.COMBAT_ICEDAMAGE,
	"elementholy":      enums.COMBAT_HOLYDAMAGE,
	"elementdeath":     enums.COMBAT_DEATHDAMAGE,
	"elementlifedrain": enums.COMBAT_LIFEDRAIN,
	"elementmanadrain": enums.COMBAT_MANADRAIN,
	"elementhealing":   enums.COMBAT_HEALING,
	"elementundefined": enums.COMBAT_UNDEFINEDDAMAGE,
}

func (l *loader) parseFamilies(it *ItemType, an *tools.XMLNode, key, rawKey string) {
	intv := func() (int32, bool) { return an.ReadInteger("value") }
	switch {
	case strings.HasPrefix(key, "absorbpercent"):
		if known := knownCombatSuffix(key[len("absorbpercent"):]); known {
			if v, ok := intv(); ok {
				addCombat(&it.Abilities.absorb, key[len("absorbpercent"):], v)
			}
			return
		}
	case strings.HasPrefix(key, "reflectpercent"):
		if known := knownCombatSuffix(key[len("reflectpercent"):]); known {
			if v, ok := intv(); ok {
				addCombat(&it.Abilities.reflect[enums.REFLECT_PERCENT], key[len("reflectpercent"):], v)
			}
			return
		}
	case strings.HasPrefix(key, "reflectchance"):
		if known := knownCombatSuffix(key[len("reflectchance"):]); known {
			if v, ok := intv(); ok {
				addCombat(&it.Abilities.reflect[enums.REFLECT_CHANCE], key[len("reflectchance"):], v)
			}
			return
		}
	}
	if bit, ok := suppressKeys[key]; ok {
		if v, ok := intv(); ok && v != 0 {
			it.Abilities.ConditionSuppressions |= bit
		}
		return
	}
	if ct, ok := elementKeys[key]; ok {
		if v, ok := intv(); ok {
			it.Abilities.ElementDamage = int16(v)
			it.Abilities.ElementType = ct
		}
		return
	}
	l.warn("[Warning - Items::loadFromXml] Unknown key value " + rawKey)
}

func knownCombatSuffix(s string) bool {
	if s == "all" {
		return true
	}
	_, ok := combatSets[s]
	return ok
}

func (l *loader) parseField(it *ItemType, an *tools.XMLNode) {
	it.Group = GroupMagicField
	it.Type = TypeMagicField

	strValue, ok := readItemXMLString(an, "value")
	if !ok {
		return
	}
	var combat enums.CombatType = enums.COMBAT_NONE
	var condType int32
	switch tools.AsLowerCaseString(strValue) {
	case "fire":
		condType, combat = enums.ConditionFire, enums.COMBAT_FIREDAMAGE
	case "energy":
		condType, combat = enums.ConditionEnergy, enums.COMBAT_ENERGYDAMAGE
	case "earth", "poison":
		condType, combat = enums.ConditionPoison, enums.COMBAT_EARTHDAMAGE
	case "ice", "freezing":
		condType, combat = enums.ConditionFreezing, enums.COMBAT_ICEDAMAGE
	case "holy", "dazzled":
		condType, combat = enums.ConditionDazzled, enums.COMBAT_HOLYDAMAGE
	case "death", "cursed":
		condType, combat = enums.ConditionCursed, enums.COMBAT_DEATHDAMAGE
	case "drown":
		condType, combat = enums.ConditionDrown, enums.COMBAT_DROWNDAMAGE
	case "physical":
		condType, combat = enums.ConditionPhysical, enums.COMBAT_PHYSICALDAMAGE
	default:
		l.warn("[Warning - Items::loadFromXml] Unknown field value " + strValue)
	}
	if combat == enums.COMBAT_NONE {
		return
	}

	cond := &FieldCondition{Type: condType}
	it.CombatType = combat
	it.Condition = cond

	var ticks uint32
	var damage, start, count int32 = 0, 0, 1
	for _, fa := range an.Children {
		key, ok := readItemXMLString(fa, "key")
		if !ok {
			continue
		}
		key = tools.AsLowerCaseString(key)
		if key == "ticks" {
			if v, ok := fa.ReadInteger("value"); ok {
				ticks = uint32(max(0, v))
			}
		}
		if key == "count" {
			if v, ok := fa.ReadInteger("value"); ok {
				count = max(1, v)
			}
		}
		if key == "start" {
			if v, ok := fa.ReadInteger("value"); ok {
				start = max(0, v)
			}
		}
		if key == "damage" {
			if v, ok := fa.ReadInteger("value"); ok {
				damage = -v
				if start > 0 {
					for _, d := range GenerateDamageList(damage, start) {
						cond.addDamage(1, int32(ticks), -d)
					}
					start = 0
				} else {
					cond.addDamage(count, int32(ticks), damage)
				}
			}
		}
	}

	if cond.totalDamage() > 0 {
		cond.ForceUpdate = true
	}
}

// Field ticks are milliseconds and use finite, non-periodic damage.
func (c *FieldCondition) addDamage(rounds, time, value int32) {
	for i := int32(0); i < rounds; i++ {
		c.Damages = append(c.Damages, DamageInterval{Interval: time, Value: value})
		c.Ticks += time
	}
}

func (c *FieldCondition) totalDamage() int32 {
	var sum int32
	for _, d := range c.Damages {
		sum += d.Value
	}
	if sum < 0 {
		sum = -sum
	}
	return sum
}
