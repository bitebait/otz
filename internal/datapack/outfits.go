// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"cmp"
	"slices"
	"sync"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// AddonRequirement identifies the addon combination required to use an outfit.
type AddonRequirement uint8

const (
	RequirementNone AddonRequirement = iota
	RequirementFirst
	RequirementSecond
	RequirementBoth
	RequirementAny
)

// Outfit defines a look and the conditions and combat modifiers associated with it.
type Outfit struct {
	IsDefault, IsPremium, ManaShield, Invisible, Regeneration bool
	Requirement                                               AddonRequirement
	AccessLevel, Addons                                       uint16

	Skills, SkillsPercent                                                      [enums.SKILL_LAST + 1]int32
	Stats, StatsPercent                                                        [enums.STAT_LAST + 1]int32
	Speed, HealthGain, HealthTicks, ManaGain, ManaTicks, ConditionSuppressions int32

	OutfitID, LookType, StorageID uint32
	Name, StorageValue            string

	absorb  [vocCombats]int16
	reflect [enums.REFLECT_LAST + 1][vocCombats]int16
}

// Absorb returns the outfit's damage absorption percentage for a combat type.
func (o *Outfit) Absorb(c enums.CombatType) int16 {
	if i := vocCombatIndex(c); i >= 0 {
		return o.absorb[i]
	}
	return 0
}

// ReflectPercent returns the fraction of incoming damage reflected, expressed as a percentage.
func (o *Outfit) ReflectPercent(c enums.CombatType) int16 {
	return o.reflectAt(enums.REFLECT_PERCENT, c)
}

// ReflectChance returns the chance to reflect damage of the given combat type.
func (o *Outfit) ReflectChance(c enums.CombatType) int16 { return o.reflectAt(enums.REFLECT_CHANCE, c) }

func (o *Outfit) reflectAt(k enums.Reflect, c enums.CombatType) int16 {
	if i := vocCombatIndex(c); i >= 0 {
		return o.reflect[k][i]
	}
	return 0
}

// Outfits indexes loaded appearances by outfit ID, look type, and sex.
type Outfits struct {
	all           []*Outfit
	bySex         map[uint16]map[uint32]*Outfit
	indexOnce     sync.Once
	ordered       map[uint16][]*Outfit
	bySexLookType map[uint16]map[uint32][]*Outfit
}

// Len counts all loaded outfit entries.
func (o *Outfits) Len() int { return len(o.all) }

// All returns a copy of the outfit list in load order.
func (o *Outfits) All() []*Outfit { return append([]*Outfit(nil), o.all...) }

// ForSex returns the outfit list for the requested sex in display order.
func (o *Outfits) ForSex(sex uint16) []*Outfit {
	o.indexOnce.Do(o.indexByLookType)
	ordered := o.ordered[sex]
	return append(make([]*Outfit, 0, len(ordered)), ordered...)
}

// ByIDAndSex looks up the outfit ID within the definitions for the requested sex.
func (o *Outfits) ByIDAndSex(outfitID uint32, sex uint16) (*Outfit, bool) {
	x, ok := o.bySex[sex][outfitID]
	return x, ok
}

// ByLookType returns the first loaded entry with the given look type.
func (o *Outfits) ByLookType(lookType uint32) (*Outfit, bool) {
	for _, x := range o.all {
		if x.LookType == lookType {
			return x, true
		}
	}
	return nil, false
}

// OutfitID returns the first matching look's outfit ID, or zero if none matches.
func (o *Outfits) OutfitID(lookType uint32) uint32 {
	if x, ok := o.ByLookType(lookType); ok {
		return x.OutfitID
	}
	return 0
}

// AbsorbFor returns the absorption of the first appearance matching the sex and look type.
func (o *Outfits) AbsorbFor(lookType uint32, sex uint16, c enums.CombatType) int16 {
	o.indexOnce.Do(o.indexByLookType)
	if matches := o.bySexLookType[sex][lookType]; len(matches) > 0 {
		return matches[0].Absorb(c)
	}
	return 0
}

// ReflectFor returns the first matching reflection modifier, applying the optional chance roll.
func (o *Outfits) ReflectFor(lookType uint32, sex uint16, c enums.CombatType, roll ...func(lo, hi int32) int32) (percent, chance int16, ok bool) {
	o.indexOnce.Do(o.indexByLookType)
	for _, x := range o.bySexLookType[sex][lookType] {
		percent, chance := x.ReflectPercent(c), x.ReflectChance(c)
		if len(roll) == 0 || (percent != 0 && roll[0](1, 100) < int32(chance)) {
			return percent, chance, true
		}
	}
	return 0, 0, false
}

// LoadOutfits reads the outfit and addon definitions from an XML file.
func LoadOutfits(path string) (*Outfits, []Warning, error) {
	return XMLLoader(nil).LoadOutfits(path)
}

// LoadOutfits reads outfit definitions with the supplied XML loader.
func (load XMLLoader) LoadOutfits(path string) (*Outfits, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Outfits::loadFromXml] Cannot load outfits file, using defaults.",
		"[Error - Outfits::loadFromXml] Malformed outfits file.", "outfits")
	if err != nil {
		return nil, w.list, err
	}
	out := &Outfits{bySex: map[uint16]map[uint32]*Outfit{}}
	for _, p := range root.Children {
		out.parseOutfitNode(p, &w)
	}
	out.indexOnce.Do(out.indexByLookType)
	return out, w.list, nil
}

func (o *Outfits) indexByLookType() {
	o.ordered = make(map[uint16][]*Outfit, len(o.bySex))
	o.bySexLookType = make(map[uint16]map[uint32][]*Outfit, len(o.bySex))
	for sex, byID := range o.bySex {
		ordered := make([]*Outfit, 0, len(byID))
		for _, outfit := range byID {
			ordered = append(ordered, outfit)
		}
		slices.SortFunc(ordered, func(a, b *Outfit) int {
			return cmp.Compare(a.OutfitID, b.OutfitID)
		})
		byLookType := make(map[uint32][]*Outfit)
		for _, outfit := range ordered {
			byLookType[outfit.LookType] = append(byLookType[outfit.LookType], outfit)
		}
		o.ordered[sex] = ordered
		o.bySexLookType[sex] = byLookType
	}
}

func (o *Outfits) sexMap(sex uint16) map[uint32]*Outfit {
	m := o.bySex[sex]
	if m == nil {
		m = map[uint32]*Outfit{}
		o.bySex[sex] = m
	}
	return m
}

func (o *Outfits) parseOutfitNode(p *tools.XMLNode, w *warner) {
	if p.Name != "outfit" {
		return
	}
	id, ok := p.ReadInteger("id")
	if !ok {
		w.warn("[Error - Outfits::parseOutfitNode] Missing outfit id, skipping")
		return
	}
	outfit, override := readOutfitDefaults(p, uint32(id))
	for _, listNode := range p.Children {
		if listNode.Name != "list" {
			continue
		}
		o.parseOutfitList(listNode, w, outfit, override)
	}
}

func readOutfitDefaults(p *tools.XMLNode, id uint32) (Outfit, bool) {
	newOutfit := Outfit{IsDefault: true, Requirement: RequirementBoth, OutfitID: id}
	if s, ok := p.ReadString("default"); ok {
		newOutfit.IsDefault = tools.BooleanString(s)
	}
	if s, ok := p.ReadString("name"); ok {
		newOutfit.Name = s
	} else {
		newOutfit.Name = "Outfit"
	}
	override := false
	if s, ok := p.ReadString("override"); ok && tools.BooleanString(s) {
		override = true
	}
	if v, ok := p.ReadInteger("access"); ok {
		newOutfit.AccessLevel = uint16(v)
	}
	if v, ok := p.ReadInteger("quest"); ok {
		newOutfit.StorageID = uint32(v)
		newOutfit.StorageValue = "1"
	} else {
		if v, ok := p.ReadInteger("storageId"); ok {
			newOutfit.StorageID = uint32(v)
		}
		if s, ok := p.ReadString("storageValue"); ok {
			newOutfit.StorageValue = s
		}
	}
	if s, ok := p.ReadString("premium"); ok {
		newOutfit.IsPremium = tools.BooleanString(s)
	}
	return newOutfit, override
}

func (o *Outfits) parseOutfitList(listNode *tools.XMLNode, w *warner, outfit Outfit, override bool) {
	lt, ok := listNode.ReadInteger("looktype")
	if !ok {
		lt, ok = listNode.ReadInteger("lookType")
	}
	if !ok {
		w.warn("[Error - Outfits::parseOutfitNode] Missing looktype for an outfit with id %d", outfit.OutfitID)
		return
	}
	outfit.LookType = uint32(lt)
	gender, ok := listNode.ReadString("gender")
	if !ok {
		gender, ok = listNode.ReadString("type")
	}
	if !ok {
		gender, ok = listNode.ReadString("sex")
	}
	if !ok {
		w.warn("[Error - Outfits::parseOutfitNode] Missing gender(s) for an outfit with id %d and looktype %d", outfit.OutfitID, outfit.LookType)
		return
	}
	sexes := tools.ParseIntegerVec(gender)

	readOutfitListProperties(listNode, w, &outfit)

	add := false
	for _, sx := range sexes {
		m := o.sexMap(uint16(sx))
		if _, found := m[outfit.OutfitID]; found && !override {
			w.warn("[Warning - Outfits::parseOutfitNode] Duplicated outfit for gender %d with lookType %d", sx, outfit.OutfitID)
			continue
		}
		cp := outfit
		m[outfit.OutfitID] = &cp
		add = true
	}
	if add {
		cp := outfit
		o.all = append(o.all, &cp)
	}
}

func readOutfitListProperties(listNode *tools.XMLNode, w *warner, outfit *Outfit) {
	if v, ok := listNode.ReadInteger("addons"); ok {
		outfit.Addons = uint16(v)
	}
	if s, ok := listNode.ReadString("name"); ok {
		outfit.Name = s
	}
	if s, ok := listNode.ReadString("premium"); ok {
		outfit.IsPremium = tools.BooleanString(s)
	}
	if s, ok := listNode.ReadString("requirement"); ok {
		switch tools.AsLowerCaseString(s) {
		case "none":
			outfit.Requirement = RequirementNone
		case "first":
			outfit.Requirement = RequirementFirst
		case "second":
			outfit.Requirement = RequirementSecond
		case "any":
			outfit.Requirement = RequirementAny
		case "both":
		default:
			w.warn("[Warning - Outfits::loadFromXml] Unknown requirement tag value, using default (both)")
		}
	}
	if s, ok := listNode.ReadString("manaShield"); ok {
		outfit.ManaShield = tools.BooleanString(s)
	}
	if s, ok := listNode.ReadString("invisible"); ok {
		outfit.Invisible = tools.BooleanString(s)
	}
	if v, ok := listNode.ReadInteger("healthGain"); ok {
		outfit.HealthGain, outfit.Regeneration = v, true
	}
	if v, ok := listNode.ReadInteger("healthTicks"); ok {
		outfit.HealthTicks, outfit.Regeneration = v, true
	}
	if v, ok := listNode.ReadInteger("manaGain"); ok {
		outfit.ManaGain, outfit.Regeneration = v, true
	}
	if v, ok := listNode.ReadInteger("manaTicks"); ok {
		outfit.ManaTicks, outfit.Regeneration = v, true
	}
	if v, ok := listNode.ReadInteger("speed"); ok {
		outfit.Speed = v
	}

	for _, c := range listNode.Children {
		switch c.Name {
		case "reflect":
			vocApplyCombat(c, "percent", &outfit.reflect[enums.REFLECT_PERCENT])
			vocApplyCombat(c, "chance", &outfit.reflect[enums.REFLECT_CHANCE])
		case "absorb":
			vocApplyCombat(c, "percent", &outfit.absorb)
		case "skills":
			outfitSkills(c, outfit)
		case "stats":
			outfitStats(c, outfit)
		case "suppress":
			outfitSuppress(c, outfit)
		}
	}
}

func outfitSkills(c *tools.XMLNode, o *Outfit) {
	add := func(s enums.Skills, names ...string) {
		if v, ok := vocIntAlt(c, names...); ok {
			o.Skills[s] += v
		}
	}
	set := func(s enums.Skills, names ...string) {
		if v, ok := vocIntAlt(c, names...); ok {
			o.Skills[s] = v
		}
	}
	addP := func(s enums.Skills, names ...string) {
		if v, ok := vocIntAlt(c, names...); ok {
			o.SkillsPercent[s] += v
		}
	}
	setP := func(s enums.Skills, names ...string) {
		if v, ok := vocIntAlt(c, names...); ok {
			o.SkillsPercent[s] = v
		}
	}
	add(enums.SKILL_FIST, "fist")
	add(enums.SKILL_CLUB, "club")
	add(enums.SKILL_AXE, "axe")
	add(enums.SKILL_SWORD, "sword")
	add(enums.SKILL_DIST, "distance", "dist")
	set(enums.SKILL_SHIELD, "shielding", "shield")
	set(enums.SKILL_FISH, "fishing", "fish")
	if v, ok := vocIntAlt(c, "melee"); ok {
		o.Skills[enums.SKILL_FIST] += v
		o.Skills[enums.SKILL_CLUB] += v
		o.Skills[enums.SKILL_SWORD] += v
		o.Skills[enums.SKILL_AXE] += v
	}
	if v, ok := vocIntAlt(c, "weapon", "weapons"); ok {
		o.Skills[enums.SKILL_CLUB] += v
		o.Skills[enums.SKILL_SWORD] += v
		o.Skills[enums.SKILL_AXE] += v
		o.Skills[enums.SKILL_DIST] += v
	}
	addP(enums.SKILL_FIST, "fistPercent")
	addP(enums.SKILL_CLUB, "clubPercent")
	addP(enums.SKILL_SWORD, "swordPercent")
	addP(enums.SKILL_AXE, "axePercent")
	addP(enums.SKILL_DIST, "distancePercent", "distPercent")
	setP(enums.SKILL_SHIELD, "shieldingPercent", "shieldPercent")
	setP(enums.SKILL_FISH, "fishingPercent", "fishPercent")
	if v, ok := vocIntAlt(c, "meleePercent"); ok {
		o.SkillsPercent[enums.SKILL_FIST] += v
		o.SkillsPercent[enums.SKILL_CLUB] += v
		o.SkillsPercent[enums.SKILL_SWORD] += v
		o.SkillsPercent[enums.SKILL_AXE] += v
	}
	if v, ok := vocIntAlt(c, "weaponPercent", "weaponsPercent"); ok {
		o.SkillsPercent[enums.SKILL_CLUB] += v
		o.SkillsPercent[enums.SKILL_SWORD] += v
		o.SkillsPercent[enums.SKILL_AXE] += v
		o.SkillsPercent[enums.SKILL_DIST] += v
	}
}

func outfitStats(c *tools.XMLNode, o *Outfit) {
	set := func(dst *[enums.STAT_LAST + 1]int32, s enums.Stats, names ...string) {
		if v, ok := vocIntAlt(c, names...); ok {
			dst[s] = v
		}
	}
	set(&o.Stats, enums.STAT_MAXHEALTH, "maxHealth")
	set(&o.Stats, enums.STAT_MAXMANA, "maxMana")
	set(&o.Stats, enums.STAT_SOUL, "soul")
	set(&o.Stats, enums.STAT_LEVEL, "level")
	set(&o.Stats, enums.STAT_MAGICLEVEL, "magLevel", "magicLevel")
	set(&o.StatsPercent, enums.STAT_MAXHEALTH, "maxHealthPercent")
	set(&o.StatsPercent, enums.STAT_MAXMANA, "maxManaPercent")
	set(&o.StatsPercent, enums.STAT_SOUL, "soulPercent")
	set(&o.StatsPercent, enums.STAT_LEVEL, "levelPercent")
	set(&o.StatsPercent, enums.STAT_MAGICLEVEL, "magLevelPercent", "magicLevelPercent")
}

var outfitSuppressKeys = []struct {
	name string
	bit  int32
}{
	{"poison", enums.ConditionPoison}, {"fire", enums.ConditionFire}, {"energy", enums.ConditionEnergy},
	{"physical", enums.ConditionPhysical}, {"haste", enums.ConditionHaste}, {"paralyze", enums.ConditionParalyze},
	{"outfit", enums.ConditionOutfit}, {"invisible", enums.ConditionInvisible}, {"light", enums.ConditionLight},
	{"manaShield", enums.ConditionManaShield}, {"infight", enums.ConditionInFight}, {"drunk", enums.ConditionDrunk},
	{"exhaust", enums.ConditionExhaust}, {"regeneration", enums.ConditionRegeneration}, {"soul", enums.ConditionSoul},
	{"drown", enums.ConditionDrown}, {"muted", enums.ConditionMuted}, {"attributes", enums.ConditionAttributes},
	{"freezing", enums.ConditionFreezing}, {"dazzled", enums.ConditionDazzled}, {"cursed", enums.ConditionCursed},
	{"pacified", enums.ConditionPacified}, {"gamemaster", enums.ConditionGamemaster},
}

func outfitSuppress(c *tools.XMLNode, o *Outfit) {
	for _, k := range outfitSuppressKeys {
		if s, ok := c.ReadString(k.name); ok && tools.BooleanString(s) {
			o.ConditionSuppressions |= k.bit
		}
	}
}
