// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"fmt"
	"strings"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func (l *loader) applyXMLAttribute(it *ItemType, itemNode, an *tools.XMLNode, id uint32, key, strValue string) {
	intv := func() (int32, bool) { return an.ReadInteger("value") }
	strv := func() (string, bool) { return readItemXMLString(an, "value") }

	switch key {
	case "type":
		if v, ok := strv(); ok {
			switch tools.AsLowerCaseString(v) {
			case "container":
				it.Type = TypeContainer
				it.Group = GroupContainer
			case "key":
				it.Type = TypeKey
			case "magicfield":
				it.Type = TypeMagicField
			case "depot":
				it.Type = TypeDepot
			case "mailbox":
				it.Type = TypeMailbox
			case "trashholder":
				it.Type = TypeTrashHolder
			case "teleport":
				it.Type = TypeTeleport
			case "door":
				it.Type = TypeDoor
			case "bed":
				it.Type = TypeBed
			case "rune":
				it.Type = TypeRune
			default:
				l.warn("[Warning - Items::loadFromXml] Unknown type " + v)
			}
		}
	case "name":
		if v, ok := strv(); ok {
			it.Name = v
		}
	case "article":
		if v, ok := strv(); ok {
			it.Article = v
		}
	case "plural":
		if v, ok := strv(); ok {
			it.PluralName = v
		}
	case "description":
		if v, ok := strv(); ok {
			it.Description = v
		}
	case "runespellname":
		if v, ok := strv(); ok {
			it.RuneSpellName = v
		}
	case "weight":
		if v, ok := intv(); ok {
			it.Weight = float32(v) / 100 // XML stores hundredths of an ounce.
		}
	case "showcount":
		if v, ok := intv(); ok {
			it.ShowCount = v != 0
		}
	case "rotateto":
		if v, ok := intv(); ok {
			it.RotateTo = v
		}
	case "moveable", "movable":
		if v, ok := intv(); ok {
			it.Moveable = v != 0
		}
	case "blocksolid", "blocking":
		if v, ok := strv(); ok {
			it.BlockSolid = tools.BooleanString(v)
		}
	case "blockprojectile":
		if v, ok := intv(); ok {
			it.BlockProjectile = v != 0
		}
	case "blockpath", "blockpathfind", "blockpathing":
		if v, ok := strv(); ok {
			it.BlockPathFind = tools.BooleanString(v)
		}
	case "pickupable":
		if v, ok := intv(); ok {
			it.Pickupable = v != 0
		}
	case "allowpickupable":
		if v, ok := intv(); ok {
			it.AllowPickupable = v != 0
		}
	case "floorchange":
		if v, ok := strv(); ok {
			switch tools.AsLowerCaseString(v) {
			case "down":
				it.FloorChange[ChangeDown] = true
			case "north":
				it.FloorChange[ChangeNorth] = true
			case "south":
				it.FloorChange[ChangeSouth] = true
			case "west":
				it.FloorChange[ChangeWest] = true
			case "east":
				it.FloorChange[ChangeEast] = true
			case "northex":
				it.FloorChange[ChangeNorthEx] = true
			case "southex":
				it.FloorChange[ChangeSouthEx] = true
			case "westex":
				it.FloorChange[ChangeWestEx] = true
			case "eastex":
				it.FloorChange[ChangeEastEx] = true
			}
		}
	case "corpsetype":
		if v, ok := strv(); ok {
			switch tools.AsLowerCaseString(v) {
			case "venom":
				it.CorpseType = enums.RACE_VENOM
			case "blood":
				it.CorpseType = enums.RACE_BLOOD
			case "undead":
				it.CorpseType = enums.RACE_UNDEAD
			case "fire":
				it.CorpseType = enums.RACE_FIRE
			case "energy":
				it.CorpseType = enums.RACE_ENERGY
			default:
				l.warn("[Warning - Items::loadFromXml] Unknown corpseType " + v)
			}
		}
	case "containersize":
		if v, ok := intv(); ok {
			it.MaxItems = uint16(v)
		}
	case "fluidsource":
		if v, ok := strv(); ok {
			if fluid := tools.GetFluidType(tools.AsLowerCaseString(v)); fluid != enums.FLUID_NONE {
				it.FluidSource = fluid
			} else {
				l.warn("[Warning - Items::loadFromXml] Unknown fluidSource " + v)
			}
		}
	case "writeable", "writable":
		if v, ok := intv(); ok {
			it.CanWriteText = v != 0
			it.CanReadText = v != 0
		}
	case "readable":
		if v, ok := intv(); ok {
			it.CanReadText = v != 0
		}
	case "text":
		if v, ok := strv(); ok {
			it.Text = v
		}
	case "author", "writer":
		if v, ok := strv(); ok {
			it.Writer = v
		}
	case "date":
		if v, ok := intv(); ok {
			it.Date = uint32(v)
		}
	case "maxtextlen", "maxtextlength":
		if v, ok := intv(); ok {
			it.MaxTextLen = uint16(v)
		}
	case "writeonceitemid":
		if v, ok := intv(); ok {
			it.WriteOnceItemID = uint16(v)
		}
	case "worth":
		if v, ok := intv(); ok && v > 0 {
			_, dup := l.st.money[v]
			ov, hasOv := readItemXMLString(itemNode, "override")
			if dup && (!hasOv || !tools.BooleanString(ov)) {
				l.warn(fmt.Sprintf("[Warning - Items::loadFromXml] Duplicated money item %d with worth %d!", id, v))
			} else {
				l.st.money[v] = int32(id)
				it.Worth = uint32(v)
			}
		} else if ok {
			l.warn(fmt.Sprintf("[Warning - Items::loadFromXml] Invalid worth %d for item %d!", v, id))
		}
	case "forceserialize", "forceserialization", "forcesave":
		if v, ok := intv(); ok {
			it.ForceSerialize = v != 0
		}
	case "leveldoor":
		if v, ok := intv(); ok {
			it.LevelDoor = uint32(v)
		}
	case "lightlevel":
		if v, ok := intv(); ok {
			it.LightLevel = v
		}
	case "lightcolor":
		if v, ok := intv(); ok {
			it.LightColor = v
		}
	case "clientid":
		if v, ok := intv(); ok {
			it.ClientID = uint16(v)
		}
	case "stopduration":
		if v, ok := intv(); ok {
			it.StopTime = v != 0
		}
	case "decayto":
		if v, ok := intv(); ok {
			it.DecayTo = v
		}
	case "transformequipto", "onequipto":
		if v, ok := intv(); ok {
			it.TransformEquipTo = uint16(v)
		}
	case "transformdeequipto", "ondeequipto":
		if v, ok := intv(); ok {
			it.TransformDeEquipTo = uint16(v)
		}
	case "duration":
		if v, ok := intv(); ok {
			it.DecayTime = uint32(max(0, v))
		}
	case "showduration":
		if v, ok := intv(); ok {
			it.ShowDuration = v != 0
		}
	case "charges":
		if v, ok := intv(); ok {
			it.Charges = uint32(v)
		}
	case "showcharges":
		if v, ok := intv(); ok {
			it.ShowCharges = v != 0
		}
	case "showattributes":
		if v, ok := intv(); ok {
			it.ShowAttributes = v != 0
		}
	case "field":
		l.parseField(it, an)
	case "replaceable", "replacable":
		if v, ok := intv(); ok {
			it.Replaceable = v != 0
		}
	case "partnerdirection":
		if v, ok := strv(); ok {
			it.BedPartnerDir = tools.GetDirection(v)
		}
	case "maletransformto":
		if v, ok := intv(); ok {
			it.TransformUseTo[SexMale] = uint16(v)
			ot := l.mutable(v)
			if ot.TransformToFree == 0 {
				ot.TransformToFree = it.ID
			}
			if it.TransformUseTo[SexFemale] == 0 {
				it.TransformUseTo[SexFemale] = uint16(v)
			}
		}
	case "femaletransformto":
		if v, ok := intv(); ok {
			it.TransformUseTo[SexFemale] = uint16(v)
			ot := l.mutable(v)
			if ot.TransformToFree == 0 {
				ot.TransformToFree = it.ID
			}
			if it.TransformUseTo[SexMale] == 0 {
				it.TransformUseTo[SexMale] = uint16(v)
			}
		}
	case "transformto":
		if v, ok := intv(); ok {
			it.TransformToFree = uint16(v)
		}
	case "walkstack":
		if v, ok := intv(); ok {
			it.WalkStack = v != 0
		}
	default:
		if !l.applyXMLCombatAttribute(it, an, key) && !applyXMLAbilityAttribute(it, an, key) {
			l.parseFamilies(it, an, key, strValue)
		}
	}
}

func (l *loader) applyXMLCombatAttribute(it *ItemType, an *tools.XMLNode, key string) bool {
	intv := func() (int32, bool) { return an.ReadInteger("value") }
	strv := func() (string, bool) { return readItemXMLString(an, "value") }

	switch key {
	case "armor":
		if v, ok := intv(); ok {
			it.Armor = v
		}
	case "defense":
		if v, ok := intv(); ok {
			it.Defense = v
		}
	case "extradefense", "extradef":
		if v, ok := intv(); ok {
			it.ExtraDefense = v
		}
	case "attack":
		if v, ok := intv(); ok {
			it.Attack = v
		}
	case "extraattack", "extraatk":
		if v, ok := intv(); ok {
			it.ExtraAttack = v
		}
	case "attackspeed":
		if v, ok := intv(); ok {
			it.AttackSpeed = uint32(v)
		}
	case "weapontype":
		if v, ok := strv(); ok {
			switch tools.AsLowerCaseString(v) {
			case "sword":
				it.WeaponType = enums.WEAPON_SWORD
			case "club":
				it.WeaponType = enums.WEAPON_CLUB
			case "axe":
				it.WeaponType = enums.WEAPON_AXE
			case "shield":
				it.WeaponType = enums.WEAPON_SHIELD
			case "distance", "dist":
				it.WeaponType = enums.WEAPON_DIST
			case "wand", "rod":
				it.WeaponType = enums.WEAPON_WAND
			case "ammunition", "ammo":
				it.WeaponType = enums.WEAPON_AMMO
			case "fist":
				it.WeaponType = enums.WEAPON_FIST
			default:
				l.warn("[Warning - Items::loadFromXml] Unknown weaponType " + v)
			}
		}
	case "slottype":
		if v, ok := strv(); ok {
			switch tools.AsLowerCaseString(v) {
			case "head":
				it.SlotPosition |= SlotpHead
				it.WieldPosition = uint16(enums.SLOT_HEAD)
			case "body":
				it.SlotPosition |= SlotpArmor
				it.WieldPosition = uint16(enums.SLOT_ARMOR)
			case "legs":
				it.SlotPosition |= SlotpLegs
				it.WieldPosition = uint16(enums.SLOT_LEGS)
			case "feet":
				it.SlotPosition |= SlotpFeet
				it.WieldPosition = uint16(enums.SLOT_FEET)
			case "backpack":
				it.SlotPosition |= SlotpBackpack
				it.WieldPosition = uint16(enums.SLOT_BACKPACK)
			case "two-handed":
				it.SlotPosition |= SlotpTwoHand
				it.WieldPosition = uint16(enums.SLOT_TWO_HAND)
			case "necklace":
				it.SlotPosition |= SlotpNecklace
				it.WieldPosition = uint16(enums.SLOT_NECKLACE)
			case "ring":
				it.SlotPosition |= SlotpRing
				it.WieldPosition = uint16(enums.SLOT_RING)
			case "ammo":
				it.WieldPosition = uint16(enums.SLOT_AMMO)
			case "hand":
				it.WieldPosition = uint16(enums.SLOT_HAND)
			default:
				l.warn("[Warning - Items::loadFromXml] Unknown slotType " + v)
			}
		}
	case "ammotype":
		if v, ok := strv(); ok {
			it.AmmoType = tools.GetAmmoType(v)
			if it.AmmoType == enums.AMMO_NONE {
				l.warn("[Warning - Items::loadFromXml] Unknown ammoType " + v)
			}
		}
	case "shoottype":
		if v, ok := strv(); ok {
			if shoot := tools.GetShootType(v); shoot != enums.SHOOT_EFFECT_UNKNOWN {
				it.ShootType = shoot
			} else {
				l.warn("[Warning - Items::loadFromXml] Unknown shootType " + v)
			}
		}
	case "effect":
		if v, ok := strv(); ok {
			if effect := tools.GetMagicEffect(v); effect != enums.MAGIC_EFFECT_UNKNOWN {
				it.MagicEffect = effect
			} else {
				l.warn("[Warning - Items::loadFromXml] Unknown effect " + v)
			}
		}
	case "range":
		if v, ok := intv(); ok {
			it.ShootRange = uint32(v)
		}
	case "breakchance":
		if v, ok := intv(); ok {
			it.BreakChance = max(0, min(100, v))
		}
	case "ammoaction":
		if v, ok := strv(); ok {
			if ammo := tools.GetAmmoAction(v); ammo != enums.AMMOACTION_NONE {
				it.AmmoAction = ammo
			} else {
				l.warn("[Warning - Items::loadFromXml] Unknown ammoAction " + v)
			}
		}
	case "hitchance":
		if v, ok := intv(); ok {
			it.HitChance = max(-100, min(100, v))
		}
	case "maxhitchance":
		if v, ok := intv(); ok {
			it.MaxHitChance = max(0, min(100, v))
		}
	case "dualwield":
		if v, ok := intv(); ok {
			it.DualWield = v != 0
		}
	default:
		return false
	}
	return true
}

func applyXMLAbilityAttribute(it *ItemType, an *tools.XMLNode, key string) bool {
	intv := func() (int32, bool) { return an.ReadInteger("value") }
	switch key {
	case "preventloss":
		if v, ok := intv(); ok {
			it.Abilities.PreventLoss = v != 0
		}
	case "preventdrop":
		if v, ok := intv(); ok {
			it.Abilities.PreventDrop = v != 0
		}
	case "invisible":
		if v, ok := intv(); ok {
			it.Abilities.Invisible = v != 0
		}
	case "speed":
		if v, ok := intv(); ok {
			it.Abilities.Speed = v
		}
	case "healthgain":
		if v, ok := intv(); ok {
			it.Abilities.Regeneration = true
			it.Abilities.HealthGain = v
		}
	case "healthticks":
		if v, ok := intv(); ok {
			it.Abilities.Regeneration = true
			it.Abilities.HealthTicks = v
		}
	case "managain":
		if v, ok := intv(); ok {
			it.Abilities.Regeneration = true
			it.Abilities.ManaGain = v
		}
	case "manaticks":
		if v, ok := intv(); ok {
			it.Abilities.Regeneration = true
			it.Abilities.ManaTicks = v
		}
	case "manashield":
		if v, ok := intv(); ok {
			it.Abilities.ManaShield = v != 0
		}
	case "skillsword":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_SWORD] = v
		}
	case "skillaxe":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_AXE] = v
		}
	case "skillclub":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_CLUB] = v
		}
	case "skilldist":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_DIST] = v
		}
	case "skillfish":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_FISH] = v
		}
	case "skillshield":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_SHIELD] = v
		}
	case "skillfist":
		if v, ok := intv(); ok {
			it.Abilities.Skills[enums.SKILL_FIST] = v
		}
	case "maxhealthpoints", "maxhitpoints":
		if v, ok := intv(); ok {
			it.Abilities.Stats[enums.STAT_MAXHEALTH] = v
		}
	case "maxhealthpercent", "maxhitpointspercent":
		if v, ok := intv(); ok {
			it.Abilities.StatsPercent[enums.STAT_MAXHEALTH] = v
		}
	case "maxmanapoints":
		if v, ok := intv(); ok {
			it.Abilities.Stats[enums.STAT_MAXMANA] = v
		}
	case "maxmanapercent", "maxmanapointspercent":
		if v, ok := intv(); ok {
			it.Abilities.StatsPercent[enums.STAT_MAXMANA] = v
		}
	case "soulpoints":
		if v, ok := intv(); ok {
			it.Abilities.Stats[enums.STAT_SOUL] = v
		}
	case "soulpercent", "soulpointspercent":
		if v, ok := intv(); ok {
			it.Abilities.StatsPercent[enums.STAT_SOUL] = v
		}
	case "magiclevelpoints", "magicpoints":
		if v, ok := intv(); ok {
			it.Abilities.Stats[enums.STAT_MAGICLEVEL] = v
		}
	case "magiclevelpercent", "magicpointspercent":
		if v, ok := intv(); ok {
			it.Abilities.StatsPercent[enums.STAT_MAGICLEVEL] = v
		}
	case "increasemagicvalue":
		if v, ok := intv(); ok {
			it.Abilities.increment[enums.MAGIC_VALUE] = int16(v)
		}
	case "increasemagicpercent":
		if v, ok := intv(); ok {
			it.Abilities.increment[enums.MAGIC_PERCENT] = int16(v)
		}
	case "increasehealingvalue":
		if v, ok := intv(); ok {
			it.Abilities.increment[enums.HEALING_VALUE] = int16(v)
		}
	case "increasehealingpercent":
		if v, ok := intv(); ok {
			it.Abilities.increment[enums.HEALING_PERCENT] = int16(v)
		}
	case "fieldabsorbpercentearth", "fieldabsorbpercentenergy", "fieldabsorbpercentfire", "fieldabsorbpercentpoison":
		if v, ok := intv(); ok {
			addCombat(&it.Abilities.fieldAbsorb, strings.TrimPrefix(key, "fieldabsorbpercent"), v)
		}
	default:
		return false
	}
	return true
}
