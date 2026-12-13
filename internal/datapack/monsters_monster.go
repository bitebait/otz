// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

func (l *monsterLoader) loadMonster(file, monsterName string) bool {
	id := l.ms.IDByName(monsterName)
	if id != 0 && !l.reloading {
		l.warn("[Warning - Monsters::loadMonster] Duplicate registered monster with name: %s", monsterName)
		return true
	}

	t := newMonsterType()
	if old := l.ms.ByID(id); old != nil {

		t.ID, t.RegisteredName = id, old.RegisteredName
		t.Name, t.NameDescription = old.Name, old.NameDescription
		l.ms.types[id-1] = t
	}
	cannot, malformed := monsterDocErrors(monsterName, file)
	root, err := l.openDoc(file, cannot, malformed, "monster")
	if err != nil {
		return false
	}

	if !l.readMonsterAttributes(file, t, root) || !l.readMonsterNodes(file, monsterName, t, root) {
		return false
	}

	if id == 0 {
		t.ID = uint32(len(l.ms.types) + 1)
		t.RegisteredName = monsterName
		l.ms.byName[tools.AsLowerCaseString(monsterName)] = t.ID
		l.ms.types = append(l.ms.types, t)
	}
	return true
}

func (l *monsterLoader) readMonsterAttributes(file string, t *MonsterType, root *tools.XMLNode) bool {
	monsterLoad := true
	if v, ok := root.ReadString("name"); ok {
		t.Name = v
	} else {
		monsterLoad = false
	}

	if v, ok := root.ReadString("nameDescription"); ok {
		t.NameDescription = v
	} else {
		t.NameDescription = tools.ToLower("a " + t.Name)
	}

	if v, ok := root.ReadString("race"); ok {
		lower := tools.AsLowerCaseString(v)
		switch n := tools.Atoi(v); {
		case lower == "venom" || n == 1:
			t.Race = enums.RACE_VENOM
		case lower == "blood" || n == 2:
			t.Race = enums.RACE_BLOOD
		case lower == "undead" || n == 3:
			t.Race = enums.RACE_UNDEAD
		case lower == "fire" || n == 4:
			t.Race = enums.RACE_FIRE
		case lower == "energy" || n == 5:
			t.Race = enums.RACE_ENERGY
		default:
			l.monsterWarn(file, "Unknown race type "+v)
		}
	}

	if v, ok := root.ReadInteger("experience"); ok {
		t.Experience = uint64(int64(v))
	}
	if v, ok := root.ReadInteger("speed"); ok {
		t.BaseSpeed = v
	}
	if v, ok := root.ReadInteger("manacost"); ok {
		t.ManaCost = uint32(v)
	}
	if v, ok := root.ReadString("skull"); ok {
		t.Skull = tools.GetSkulls(v)
	}
	if v, ok := root.ReadString("shield"); ok {
		t.PartyShield = tools.GetShields(v)
	}
	if v, ok := root.ReadString("emblem"); ok {
		t.GuildEmblem = tools.GetEmblems(v)
	}
	return monsterLoad
}

func (l *monsterLoader) readMonsterNodes(file, monsterName string, t *MonsterType, root *tools.XMLNode) bool {
	for _, p := range root.Children {
		if p.Type != tools.ElementNode {
			continue
		}

		switch {
		case p.NameIs("health"):
			if !l.readMonsterHealth(file, t, p) {
				return false
			}

		case p.NameIs("flags"):
			for _, n := range p.Children {
				if n.NameIs("flag") {
					l.monsterFlag(file, t, n)
				}
			}

			if t.CanPushCreatures && t.Pushable {
				t.Pushable = false
			}

		case p.NameIs("targetchange"):
			if v, ok := monsterIntEither(p, "speed", "interval"); ok {
				t.ChangeTargetSpeed = max(1, v)
			} else {
				l.monsterWarn(file, "Missing targetchange.speed")
			}

			if v, ok := p.ReadInteger("chance"); ok {
				t.ChangeTargetChance = v
			} else {
				l.monsterWarn(file, "Missing targetchange.chance")
			}

		case p.NameIs("strategy"):

		case p.NameIs("look"):
			l.readMonsterLook(file, t, p)

		case p.NameIs("attacks"):
			l.readMonsterSpells(file, monsterName, p, "attack", &t.Attacks)

		case p.NameIs("defenses"):
			if v, ok := p.ReadInteger("defense"); ok {
				t.Defense = v
			}
			if v, ok := p.ReadInteger("armor"); ok {
				t.Armor = v
			}

			l.readMonsterSpells(file, monsterName, p, "defense", &t.Defenses)

		case p.NameIs("immunities"):
			for _, n := range p.Children {
				if n.NameIs("immunity") {
					l.monsterImmunity(file, t, n)
				}
			}

		case p.NameIs("voices"):
			l.readMonsterVoices(file, t, p)

		case p.NameIs("loot"):
			for _, n := range p.Children {
				if n.Type != tools.ElementNode {
					continue
				}

				var rootBlock MonsterLoot
				if l.loadLoot(n, &rootBlock) {
					t.Loot = append(t.Loot, rootBlock)
				} else {
					l.monsterWarn(file, "Cannot load loot")
				}
			}

		case p.NameIs("elements"):
			for _, n := range p.Children {
				if n.NameIs("element") {
					monsterElement(t, n)
				}
			}

		case p.NameIs("summons"):
			l.readMonsterSummons(file, t, p)

		case p.NameIs("script"):
			for _, n := range p.Children {
				if n.NameIs("event") {
					if v, ok := n.ReadString("name"); ok {
						t.Scripts = append(t.Scripts, v)
					} else {
						l.monsterWarn(file, "Missing name for script event")
					}
				}
			}

		default:
			l.monsterWarn(file, "Unknown attribute type - "+p.Name)
		}
	}
	return true
}

func (l *monsterLoader) readMonsterHealth(file string, t *MonsterType, p *tools.XMLNode) bool {
	now, hasNow := p.ReadInteger("now")
	maxHealth, hasMax := p.ReadInteger("max")
	if hasNow {
		t.Health = now
	} else if hasMax {
		t.Health = maxHealth
	} else {
		l.monsterError(file, "Missing health.now")
	}

	if hasMax {
		t.HealthMax = maxHealth
	} else {
		l.monsterError(file, "Missing health.max")
	}
	return hasMax
}

func (l *monsterLoader) readMonsterLook(file string, t *MonsterType, p *tools.XMLNode) {
	if v, ok := p.ReadInteger("type"); ok {
		t.Outfit.LookType = uint16(v)
		if v, ok := p.ReadInteger("head"); ok {
			t.Outfit.LookHead = uint8(v)
		}
		if v, ok := p.ReadInteger("body"); ok {
			t.Outfit.LookBody = uint8(v)
		}
		if v, ok := p.ReadInteger("legs"); ok {
			t.Outfit.LookLegs = uint8(v)
		}
		if v, ok := p.ReadInteger("feet"); ok {
			t.Outfit.LookFeet = uint8(v)
		}
		if v, ok := p.ReadInteger("addons"); ok {
			t.Outfit.LookAddons = uint8(v)
		}
	} else if v, ok := p.ReadInteger("typeex"); ok {
		t.Outfit.LookTypeEx = uint16(v)
	} else {
		l.monsterWarn(file, "Missing look type/typeex")
	}

	if v, ok := p.ReadInteger("corpse"); ok {
		t.LookCorpse = v
	}
	if v, ok := monsterIntEither(p, "corpseUniqueId", "corpseUid"); ok {
		t.CorpseUnique = v
	}
	if v, ok := monsterIntEither(p, "corpseActionId", "corpseAid"); ok {
		t.CorpseAction = v
	}
}

func (l *monsterLoader) readMonsterVoices(file string, t *MonsterType, p *tools.XMLNode) {
	if v, ok := monsterIntEither(p, "speed", "interval"); ok {
		t.YellSpeedTicks = uint32(v)
	} else {
		l.monsterWarn(file, "Missing voices.speed")
	}

	if v, ok := p.ReadInteger("chance"); ok {
		t.YellChance = uint32(v)
	} else {
		l.monsterWarn(file, "Missing voices.chance")
	}

	for _, n := range p.Children {
		if n.NameIs("voice") {
			var vb MonsterVoice
			if v, ok := n.ReadString("sentence"); ok {
				vb.Text = v
			} else {
				l.monsterWarn(file, "Missing voice.sentence")
			}

			if v, ok := n.ReadString("yell"); ok {
				vb.Yell = tools.BooleanString(v)
			}

			t.Voices = append(t.Voices, vb)
		}
	}
}

func (l *monsterLoader) readMonsterSummons(file string, t *MonsterType, p *tools.XMLNode) {
	if v, ok := monsterIntEither(p, "maxSummons", "max"); ok {
		t.MaxSummons = v
	}

	for _, n := range p.Children {
		if n.NameIs("summon") {
			chance, interval, amount := uint32(100), uint32(1000), uint32(1)
			if v, ok := monsterIntEither(n, "speed", "interval"); ok {
				interval = uint32(v)
			}
			if v, ok := n.ReadInteger("chance"); ok {
				chance = uint32(v)
			}
			if v, ok := monsterIntEither(n, "amount", "max"); ok {
				amount = uint32(v)
			}

			if v, ok := n.ReadString("name"); ok {
				t.Summons = append(t.Summons, MonsterSummon{Name: v, Chance: chance, Interval: interval, Amount: amount})
			} else {
				l.monsterWarn(file, "Missing summon.name")
			}
		}
	}
}

func (l *monsterLoader) readMonsterSpells(file, monsterName string, p *tools.XMLNode, tag string, spells *[]MonsterSpell) {
	for _, n := range p.Children {
		if n.NameIs(tag) {
			if sb, ok := l.deserializeSpell(n, monsterName); ok {
				*spells = append(*spells, sb)
			} else {
				l.monsterWarn(file, "Cannot load spell")
			}
		}
	}
}

func monsterIntEither(n *tools.XMLNode, a, b string) (int32, bool) {
	if v, ok := n.ReadInteger(a); ok {
		return v, true
	}
	return n.ReadInteger(b)
}

func (l *monsterLoader) monsterFlag(file string, t *MonsterType, n *tools.XMLNode) {
	boolean := func(tag string, dst *bool) {
		if v, ok := n.ReadString(tag); ok {
			*dst = tools.BooleanString(v)
		}
	}

	boolean("summonable", &t.IsSummonable)
	boolean("attackable", &t.IsAttackable)
	boolean("hostile", &t.IsHostile)
	boolean("illusionable", &t.IsIllusionable)
	boolean("convinceable", &t.IsConvinceable)
	boolean("pushable", &t.Pushable)
	boolean("canpushitems", &t.CanPushItems)
	boolean("canpushcreatures", &t.CanPushCreatures)
	boolean("hidename", &t.HideName)
	boolean("hidehealth", &t.HideHealth)

	if v, ok := n.ReadInteger("lootmessage"); ok {
		t.LootMessage = v
	}

	if v, ok := n.ReadInteger("staticattack"); ok {
		if v < 0 || v > 100 {
			l.monsterWarn(file, "staticattack lower than 0 or greater than 100")
			v = 0
		}
		t.StaticAttackChance = uint32(v)
	}

	if v, ok := n.ReadInteger("lightlevel"); ok {
		t.LightLevel = v
	}
	if v, ok := n.ReadInteger("lightcolor"); ok {
		t.LightColor = v
	}

	if v, ok := n.ReadInteger("targetdistance"); ok {
		if v > monsterMaxViewportX {
			l.monsterWarn(file, "targetdistance greater than maxViewportX")
		}
		t.TargetDistance = max(1, v)
	}

	if v, ok := n.ReadInteger("runonhealth"); ok {
		t.RunAwayHealth = v
	}

	boolean("lureable", &t.IsLureable)
	boolean("walkable", &t.IsWalkable)
	boolean("canwalkonenergy", &t.CanWalkOnEnergy)
	boolean("canwalkonfire", &t.CanWalkOnFire)
	boolean("canwalkonpoison", &t.CanWalkOnPoison)

	if v, ok := n.ReadString("skull"); ok {
		t.Skull = tools.GetSkulls(v)
	}
	if v, ok := n.ReadString("shield"); ok {
		t.PartyShield = tools.GetShields(v)
	}
	if v, ok := n.ReadString("emblem"); ok {
		t.GuildEmblem = tools.GetEmblems(v)
	}
}

func (l *monsterLoader) monsterImmunity(file string, t *MonsterType, n *tools.XMLNode) {
	if v, ok := n.ReadString("name"); ok {
		switch tools.AsLowerCaseString(v) {
		case "physical":
			monsterImmune(t, enums.COMBAT_PHYSICALDAMAGE, enums.ConditionPhysical)
		case "energy":
			monsterImmune(t, enums.COMBAT_ENERGYDAMAGE, enums.ConditionEnergy)
		case "fire":
			monsterImmune(t, enums.COMBAT_FIREDAMAGE, enums.ConditionFire)
		case "poison", "earth":
			monsterImmune(t, enums.COMBAT_EARTHDAMAGE, enums.ConditionPoison)
		case "ice":
			monsterImmune(t, enums.COMBAT_ICEDAMAGE, enums.ConditionFreezing)
		case "holy":
			monsterImmune(t, enums.COMBAT_HOLYDAMAGE, enums.ConditionDazzled)
		case "death":
			monsterImmune(t, enums.COMBAT_DEATHDAMAGE, enums.ConditionCursed)
		case "drown":
			monsterImmune(t, enums.COMBAT_DROWNDAMAGE, enums.ConditionDrown)
		case "lifedrain":
			monsterImmune(t, enums.COMBAT_LIFEDRAIN, enums.ConditionNone)
		case "manadrain":
			monsterImmune(t, enums.COMBAT_MANADRAIN, enums.ConditionNone)
		case "paralyze":
			monsterImmune(t, enums.COMBAT_NONE, enums.ConditionParalyze)
		case "outfit":
			monsterImmune(t, enums.COMBAT_NONE, enums.ConditionOutfit)
		case "drunk":
			monsterImmune(t, enums.COMBAT_NONE, enums.ConditionDrunk)
		case "invisible":
			monsterImmune(t, enums.COMBAT_NONE, enums.ConditionInvisible)
		default:
			l.monsterWarn(file, "Unknown immunity name "+v)
		}
		return
	}

	on := func(tags ...string) bool {
		for _, tag := range tags {
			if v, ok := n.ReadString(tag); ok {

				return tools.BooleanString(v)
			}
		}
		return false
	}

	switch {
	case on("physical"):
		monsterImmune(t, enums.COMBAT_PHYSICALDAMAGE, enums.ConditionNone)
	case on("energy"):
		monsterImmune(t, enums.COMBAT_ENERGYDAMAGE, enums.ConditionEnergy)
	case on("fire"):
		monsterImmune(t, enums.COMBAT_FIREDAMAGE, enums.ConditionFire)
	case on("poison", "earth"):
		monsterImmune(t, enums.COMBAT_EARTHDAMAGE, enums.ConditionPoison)
	case on("drown"):
		monsterImmune(t, enums.COMBAT_DROWNDAMAGE, enums.ConditionDrown)
	case on("ice"):
		monsterImmune(t, enums.COMBAT_ICEDAMAGE, enums.ConditionFreezing)
	case on("holy"):
		monsterImmune(t, enums.COMBAT_HOLYDAMAGE, enums.ConditionDazzled)
	case on("death"):
		monsterImmune(t, enums.COMBAT_DEATHDAMAGE, enums.ConditionCursed)
	case on("lifedrain"):
		monsterImmune(t, enums.COMBAT_LIFEDRAIN, enums.ConditionNone)
	case on("manadrain"):
		monsterImmune(t, enums.COMBAT_MANADRAIN, enums.ConditionNone)
	case on("paralyze"):
		monsterImmune(t, enums.COMBAT_NONE, enums.ConditionParalyze)
	case on("outfit"):
		monsterImmune(t, enums.COMBAT_NONE, enums.ConditionOutfit)
	case on("drunk"):
		monsterImmune(t, enums.COMBAT_NONE, enums.ConditionDrunk)
	case on("invisible"):
		monsterImmune(t, enums.COMBAT_NONE, enums.ConditionInvisible)
	}
}

func monsterImmune(t *MonsterType, c enums.CombatType, cond int32) {
	t.DamageImmunities |= int32(c)
	t.ConditionImmunities |= cond
}

func monsterElement(t *MonsterType, n *tools.XMLNode) {
	set := func(c enums.CombatType, tags ...string) bool {
		for _, tag := range tags {
			if v, ok := n.ReadInteger(tag); ok {
				t.Elements[c] = v
				return true
			}
		}
		return false
	}

	_ = set(enums.COMBAT_FIREDAMAGE, "firePercent") ||
		set(enums.COMBAT_ENERGYDAMAGE, "energyPercent") ||
		set(enums.COMBAT_ICEDAMAGE, "icePercent") ||
		set(enums.COMBAT_EARTHDAMAGE, "poisonPercent", "earthPercent") ||
		set(enums.COMBAT_HOLYDAMAGE, "holyPercent") ||
		set(enums.COMBAT_DEATHDAMAGE, "deathPercent") ||
		set(enums.COMBAT_DROWNDAMAGE, "drownPercent") ||
		set(enums.COMBAT_PHYSICALDAMAGE, "physicalPercent") ||
		set(enums.COMBAT_LIFEDRAIN, "lifeDrainPercent") ||
		set(enums.COMBAT_MANADRAIN, "manaDrainPercent") ||
		set(enums.COMBAT_HEALING, "healingPercent") ||
		set(enums.COMBAT_UNDEFINEDDAMAGE, "undefinedPercent")
}
