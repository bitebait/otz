// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"math"
	"math/bits"
	"sort"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

const (
	MultiplierMelee        = 0
	MultiplierDistance     = 1
	MultiplierDefense      = 2
	MultiplierMagicDefense = 3
	MultiplierArmor        = 4
	MultiplierMagic        = 5
	MultiplierHealing      = 6
	MultiplierWand         = 7
	MultiplierMana         = 8
	MultiplierLast         = MultiplierMana
)

const (
	GainHealth = 0
	GainMana   = 1
	GainSoul   = 2
	GainLast   = GainSoul
)

const vocCombats = 13

func vocCombatIndex(c enums.CombatType) int {
	if c == 0 {
		return 0
	}
	if c < 0 || c&(c-1) != 0 || c > enums.COMBAT_LAST {
		return -1
	}
	return bits.TrailingZeros32(uint32(c)) + 1
}

// Vocation defines the progression, combat modifiers, and promotion relationships for a player class.
type Vocation struct {
	ID                     uint32
	Name, Description      string
	Attackable             bool
	NeedPremium            bool
	LessLoss, GainCap      int32
	FromVocation           uint32
	BaseSpeed, AttackSpeed uint32

	Gain, GainTicks, GainAmount [GainLast + 1]uint32
	SkillBase                   [enums.SKILL__LAST + 1]uint32
	SkillMultipliers            [enums.SKILL__LAST + 1]float32
	FormulaMultipliers          [MultiplierLast + 1]float32

	absorb  [vocCombats]int16
	reflect [enums.REFLECT_LAST + 1][vocCombats]int16
}

// Absorb returns the vocation's absorption percentage for the specified combat type.
func (v *Vocation) Absorb(c enums.CombatType) int16 {
	if i := vocCombatIndex(c); i >= 0 {
		return v.absorb[i]
	}
	return 0
}

// ReflectPercent returns the percentage of damage reflected for the specified combat type.
func (v *Vocation) ReflectPercent(c enums.CombatType) int16 {
	return v.reflectAt(enums.REFLECT_PERCENT, c)
}

// ReflectChance returns the chance to reflect damage of the specified combat type.
func (v *Vocation) ReflectChance(c enums.CombatType) int16 {
	return v.reflectAt(enums.REFLECT_CHANCE, c)
}

func (v *Vocation) reflectAt(k enums.Reflect, c enums.CombatType) int16 {
	if i := vocCombatIndex(c); i >= 0 {
		return v.reflect[k][i]
	}
	return 0
}

// ExperienceMultiplier returns the vocation's configured experience factor.
func (v *Vocation) ExperienceMultiplier() float64 {
	return float64(v.SkillMultipliers[enums.SKILL__LEVEL])
}

// ReqSkillTries calculates how many attempts are needed to reach the specified skill level.
func (v *Vocation) ReqSkillTries(skill, level int32) uint32 {
	if skill < int32(enums.SKILL_FIRST) || skill > int32(enums.SKILL_LAST) {
		return 0
	}
	f := float64(v.SkillBase[skill]) * tools.PowGlibc(float64(v.SkillMultipliers[skill]), float64(level-11))
	return uint32(cvttsd2si64(f))
}

// cvttsd2si64 truncates toward zero and returns MinInt64 for NaN or out-of-range inputs.

func cvttsd2si64(f float64) int64 {
	if f != f || f >= 0x1p63 || f < -0x1p63 {
		return math.MinInt64
	}
	return int64(f)
}

func cvttss2siU64(f float32) uint64 {
	if f != f {
		return 1 << 63
	}
	if f < 0x1p63 {
		if f < -0x1p63 {
			return 1 << 63
		}
		return uint64(int64(f))
	}
	g := f - 0x1p63
	if g >= 0x1p63 {
		return 0
	}
	return uint64(int64(g)) ^ 1<<63
}

// The original narrows the intermediate result to 32 bits before dividing.

// ReqMana calculates how much mana must be spent to reach the specified magic level.
func (v *Vocation) ReqMana(magLevel uint32) uint64 {
	p := tools.PowfGlibc(v.FormulaMultipliers[MultiplierMana], float32(magLevel-1))
	return uint64(uint32(cvttss2siU64(float32(1600) * p)))
}

func newVocation(id uint32) *Vocation {
	v := &Vocation{ID: id, Attackable: true, BaseSpeed: 220, AttackSpeed: 1500, GainCap: 5}
	v.Gain[GainSoul] = 100
	v.GainTicks[GainSoul] = 120
	v.GainAmount[GainHealth], v.GainAmount[GainMana], v.GainAmount[GainSoul] = 1, 1, 1
	v.Gain[GainHealth], v.Gain[GainMana] = 5, 5
	v.GainTicks[GainHealth], v.GainTicks[GainMana] = 6, 6

	v.SkillBase[enums.SKILL_SHIELD] = 100
	v.SkillBase[enums.SKILL_DIST] = 30
	v.SkillBase[enums.SKILL_FISH] = 20
	for i := enums.SKILL_FIST; i < enums.SKILL_DIST; i++ {
		v.SkillBase[i] = 50
	}
	v.SkillMultipliers[enums.SKILL_FIST] = 1.5
	v.SkillMultipliers[enums.SKILL_FISH] = 1.1
	v.SkillMultipliers[enums.SKILL__LEVEL] = 1.0
	for i := enums.SKILL_CLUB; i < enums.SKILL_FISH; i++ {
		v.SkillMultipliers[i] = 2.0
	}
	v.FormulaMultipliers[MultiplierMana] = 4.0
	for i := 0; i < MultiplierLast; i++ {
		v.FormulaMultipliers[i] = 1.0
	}
	return v
}

// Vocations indexes the loaded player classes and supplies a fallback definition.
type Vocations struct {
	byID map[uint32]*Vocation
	ids  []uint32
	def  *Vocation
}

// Len counts the registered vocations.
func (v *Vocations) Len() int { return len(v.byID) }

// IDs returns a copy of the registered vocation IDs.
func (v *Vocations) IDs() []uint32 { return append([]uint32(nil), v.ids...) }

// Lookup retrieves a registered vocation without applying the fallback.
func (v *Vocations) Lookup(id uint32) (*Vocation, bool) {
	x, ok := v.byID[id]
	return x, ok
}

// Get looks up the vocation by ID and returns the fallback when the ID is absent.
func (v *Vocations) Get(id uint32) *Vocation {
	if x, ok := v.byID[id]; ok {
		return x
	}
	return v.def
}

// IDByName looks up the case-insensitive vocation name and returns -1 if it is absent.
func (v *Vocations) IDByName(name string) int32 {
	for _, id := range v.ids {
		if tools.AsLowerCaseString(v.byID[id].Name) == tools.AsLowerCaseString(name) {
			return int32(id)
		}
	}
	return -1
}

// PromotedVocation returns the first promotion from the given vocation, or -1 if none exists.
func (v *Vocations) PromotedVocation(vocationID uint32) int32 {
	for _, id := range v.ids {
		if v.byID[id].FromVocation == vocationID && id != vocationID {
			return int32(id)
		}
	}
	return -1
}

// LoadVocations reads player class definitions from an XML file.
func LoadVocations(path string) (*Vocations, []Warning, error) {
	return XMLLoader(nil).LoadVocations(path)
}

// LoadVocations reads player class definitions with the supplied XML loader.
func (load XMLLoader) LoadVocations(path string) (*Vocations, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Vocations::loadFromXml] Cannot load vocations file.",
		"[Error - Vocations::loadFromXml] Malformed vocations file.", "vocations")
	if err != nil {
		return nil, w.list, err
	}
	out := &Vocations{byID: map[uint32]*Vocation{}, def: newVocation(0)}
	for _, p := range root.Children {
		if voc := parseVocationNode(p, &w); voc != nil {
			out.byID[voc.ID] = voc
		}
	}
	for id := range out.byID {
		out.ids = append(out.ids, id)
	}
	sort.Slice(out.ids, func(i, j int) bool { return out.ids[i] < out.ids[j] })
	return out, w.list, nil
}

var vocCombatSets = []struct {
	suffix string
	alt    string
	types  []enums.CombatType
}{
	{"Elements", "", []enums.CombatType{enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_FIREDAMAGE, enums.COMBAT_EARTHDAMAGE, enums.COMBAT_ICEDAMAGE}},
	{"Magic", "", []enums.CombatType{enums.COMBAT_ENERGYDAMAGE, enums.COMBAT_FIREDAMAGE, enums.COMBAT_EARTHDAMAGE, enums.COMBAT_ICEDAMAGE, enums.COMBAT_HOLYDAMAGE, enums.COMBAT_DEATHDAMAGE}},
	{"Energy", "", []enums.CombatType{enums.COMBAT_ENERGYDAMAGE}},
	{"Fire", "", []enums.CombatType{enums.COMBAT_FIREDAMAGE}},
	{"Poison", "Earth", []enums.CombatType{enums.COMBAT_EARTHDAMAGE}},
	{"Ice", "", []enums.CombatType{enums.COMBAT_ICEDAMAGE}},
	{"Holy", "", []enums.CombatType{enums.COMBAT_HOLYDAMAGE}},
	{"Death", "", []enums.CombatType{enums.COMBAT_DEATHDAMAGE}},
	{"LifeDrain", "", []enums.CombatType{enums.COMBAT_LIFEDRAIN}},
	{"ManaDrain", "", []enums.CombatType{enums.COMBAT_MANADRAIN}},
	{"Drown", "", []enums.CombatType{enums.COMBAT_DROWNDAMAGE}},
	{"Physical", "", []enums.CombatType{enums.COMBAT_PHYSICALDAMAGE}},
	{"Healing", "", []enums.CombatType{enums.COMBAT_HEALING}},
	{"Undefined", "", []enums.CombatType{enums.COMBAT_UNDEFINEDDAMAGE}},
}

func vocApplyCombat(n *tools.XMLNode, prefix string, arr *[vocCombats]int16) {
	if v, ok := n.ReadInteger(prefix + "All"); ok {
		for i := range arr {
			arr[i] += int16(v)
		}
	}
	for _, s := range vocCombatSets {
		v, ok := n.ReadInteger(prefix + s.suffix)
		if !ok && s.alt != "" {
			v, ok = n.ReadInteger(prefix + s.alt)
		}
		if !ok {
			continue
		}
		for _, c := range s.types {
			arr[vocCombatIndex(c)] += int16(v)
		}
	}
}

func vocFloatAlt(n *tools.XMLNode, names ...string) (float32, bool) {
	for _, name := range names {
		if v, ok := n.ReadFloat(name); ok {
			return v, true
		}
	}
	return 0, false
}

func vocIntAlt(n *tools.XMLNode, names ...string) (int32, bool) {
	for _, name := range names {
		if v, ok := n.ReadInteger(name); ok {
			return v, true
		}
	}
	return 0, false
}

func parseVocationNode(p *tools.XMLNode, w *warner) *Vocation {
	if p.Name != "vocation" {
		return nil
	}
	id, ok := p.ReadInteger("id")
	if !ok {
		w.warn("[Error - Vocations::parseVocationNode] Missing vocation id.")
		return nil
	}
	voc := newVocation(uint32(id))
	if s, ok := p.ReadString("name"); ok {
		voc.Name = s
	}
	if s, ok := p.ReadString("description"); ok {
		voc.Description = s
	}
	if s, ok := p.ReadString("needpremium"); ok {
		voc.NeedPremium = tools.BooleanString(s)
	}
	if v, ok := vocIntAlt(p, "gaincap", "gaincapacity"); ok {
		voc.GainCap = v
	}
	if v, ok := vocIntAlt(p, "gainhp", "gainhealth"); ok {
		voc.Gain[GainHealth] = uint32(v)
	}
	if v, ok := p.ReadInteger("gainmana"); ok {
		voc.Gain[GainMana] = uint32(v)
	}
	if v, ok := vocIntAlt(p, "gainhpticks", "gainhealthticks"); ok {
		voc.GainTicks[GainHealth] = uint32(v)
	}
	if v, ok := vocIntAlt(p, "gainhpamount", "gainhealthamount"); ok {
		voc.GainAmount[GainHealth] = uint32(v)
	}
	if v, ok := p.ReadInteger("gainmanaticks"); ok {
		voc.GainTicks[GainMana] = uint32(v)
	}
	if v, ok := p.ReadInteger("gainmanaamount"); ok {
		voc.GainAmount[GainMana] = uint32(v)
	}
	if v, ok := p.ReadFloat("manamultiplier"); ok {
		voc.FormulaMultipliers[MultiplierMana] = v
	}
	if v, ok := p.ReadInteger("attackspeed"); ok {
		voc.AttackSpeed = uint32(v)
	}
	if v, ok := p.ReadInteger("basespeed"); ok {
		voc.BaseSpeed = uint32(v)
	}
	if v, ok := p.ReadInteger("soulmax"); ok {
		voc.Gain[GainSoul] = uint32(v)
	}
	if v, ok := p.ReadInteger("gainsoulamount"); ok {
		voc.GainAmount[GainSoul] = uint32(v)
	}
	if v, ok := p.ReadInteger("gainsoulticks"); ok {
		voc.GainTicks[GainSoul] = uint32(v)
	}
	if s, ok := p.ReadString("attackable"); ok {
		voc.Attackable = tools.BooleanString(s)
	}
	if v, ok := vocIntAlt(p, "fromvoc", "fromvocation"); ok {
		voc.FromVocation = uint32(v)
	}
	if v, ok := p.ReadInteger("lessloss"); ok {
		voc.LessLoss = v
	}

	for _, c := range p.Children {
		switch c.Name {
		case "skill":
			readVocationSkill(c, w, voc)
		case "formula":
			readVocationFormula(c, voc)
		case "absorb":
			vocApplyCombat(c, "percent", &voc.absorb)
		case "reflect":
			vocApplyCombat(c, "percent", &voc.reflect[enums.REFLECT_PERCENT])
			vocApplyCombat(c, "chance", &voc.reflect[enums.REFLECT_CHANCE])
		}
	}
	return voc
}

func readVocationSkill(c *tools.XMLNode, w *warner, voc *Vocation) {
	skills := []struct {
		mult, base []string
		skill      enums.Skills
	}{
		{[]string{"fist"}, []string{"fistBase"}, enums.SKILL_FIST},
		{[]string{"club"}, []string{"clubBase"}, enums.SKILL_CLUB},
		{[]string{"axe"}, []string{"axeBase"}, enums.SKILL_AXE},
		{[]string{"sword"}, []string{"swordBase"}, enums.SKILL_SWORD},
		{[]string{"distance", "dist"}, []string{"distanceBase", "distBase"}, enums.SKILL_DIST},
		{[]string{"shielding", "shield"}, []string{"shieldingBase", "shieldBase"}, enums.SKILL_SHIELD},
		{[]string{"fishing", "fish"}, []string{"fishingBase", "fishBase"}, enums.SKILL_FISH},
	}
	for _, s := range skills {
		if v, ok := vocFloatAlt(c, s.mult...); ok {
			voc.SkillMultipliers[s.skill] = v
		}
		if v, ok := vocIntAlt(c, s.base...); ok {
			voc.SkillBase[s.skill] = uint32(v)
		}
	}
	if v, ok := vocFloatAlt(c, "experience", "exp"); ok {
		voc.SkillMultipliers[enums.SKILL__LEVEL] = v
	}
	if sid, ok := c.ReadInteger("id"); ok {
		if sid < int32(enums.SKILL_FIRST) || sid >= int32(enums.SKILL__LAST) {
			w.warn("[Error - Vocations::parseVocationNode] No valid skill id (%d).", sid)
			return
		}
		if v, ok := c.ReadInteger("base"); ok {
			voc.SkillBase[sid] = uint32(v)
		}
		if v, ok := c.ReadFloat("multiplier"); ok {
			voc.SkillMultipliers[sid] = v
		}
	}
}

func readVocationFormula(c *tools.XMLNode, voc *Vocation) {
	melee := []struct {
		names []string
		which int
	}{
		{[]string{"meleeDamage"}, MultiplierMelee},
		{[]string{"distDamage", "distanceDamage"}, MultiplierDistance},
		{[]string{"wandDamage", "rodDamage"}, MultiplierWand},
		{[]string{"magDamage", "magicDamage"}, MultiplierMagic},
		{[]string{"magHealingDamage", "magicHealingDamage"}, MultiplierHealing},
		{[]string{"defense"}, MultiplierDefense},
		{[]string{"magDefense", "magicDefense"}, MultiplierMagicDefense},
		{[]string{"armor"}, MultiplierArmor},
	}

	for _, m := range melee {
		if v, ok := vocFloatAlt(c, m.names...); ok {
			voc.FormulaMultipliers[m.which] = v
		}
	}
}

// ParseVocationNode resolves a vocation restriction into IDs and optional display names.
func (v *Vocations) ParseVocationNode(n *tools.XMLNode, vocMap map[int32]bool, names *[]string, warn func(string)) (errStr string, ok bool) {
	if n.Name != "vocation" {
		return "", true
	}
	vocationID := int32(-1)
	var strValue string
	if s, found := n.ReadString("name"); found {
		strValue = s
		vocationID = v.IDByName(strValue)
		if vocationID == -1 {
			return "Wrong vocation name: " + strValue, false
		}
		vocMap[vocationID] = true
		if promoted := v.PromotedVocation(uint32(vocationID)); promoted != -1 {
			vocMap[promoted] = true
		}
	} else if s, found := n.ReadString("id"); found {
		strValue = s
		for _, id := range tools.ParseIntegerVec(strValue) {
			voc, exists := v.Lookup(uint32(id))
			if !exists && warn != nil {
				warn("[Warning - Vocations::getVocation] Vocation " + itoa(uint32(id)) + " not found.")
			}
			if exists && voc.Name != "" {
				vocationID = int32(voc.ID)
				strValue = voc.Name
				vocMap[vocationID] = true
				if promoted := v.PromotedVocation(uint32(vocationID)); promoted != -1 {
					vocMap[promoted] = true
				}
			} else {
				return "Wrong vocation id: " + itoa(uint32(id)), false
			}
		}
	}
	if vocationID != -1 {
		if s, found := n.ReadString("showInDescription"); !found || tools.BooleanString(s) {
			*names = append(*names, tools.AsLowerCaseString(strValue))
		}
	}
	return "", true
}
