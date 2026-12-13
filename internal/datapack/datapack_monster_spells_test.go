// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"github.com/bitebait/otz/internal/enums"
	"reflect"
	"strings"
	"testing"
)

func monAtk(t *testing.T, node string, opt ...MonsterOptions) (MonsterSpell, []string) {
	t.Helper()
	m, w := monOne(t, ``, `<health now="1" max="1"/><attacks>`+node+`</attacks>`, opt...)
	if len(m.Attacks) != 1 {
		t.Fatalf("%s: %d attacks, warnings %v", node, len(m.Attacks), w)
	}
	return m.Attacks[0], w
}

func monSb(kind MonsterSpellKind, name string, mod func(*MonsterSpell)) MonsterSpell {
	s := MonsterSpell{
		Kind: kind, Name: name, Interval: 2000, Chance: 100, IsCombatSpell: true, Aggressive: true,
		Effect: enums.MAGIC_EFFECT_NONE, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	}
	if mod != nil {
		mod(&s)
	}
	return s
}

func TestMonsterSpellCommonFields(t *testing.T) {
	cases := []struct {
		node string
		mod  func(*MonsterSpell)
	}{

		{`<attack name="fire" speed="0" interval="5000" chance="150" range="99" min="-10" max="-5"/>`, func(s *MonsterSpell) {
			s.Interval, s.Range, s.MinCombatValue, s.MaxCombatValue = 1, 22, -5, -10
			s.CombatType = enums.COMBAT_FIREDAMAGE
		}},
		{`<attack name="FIRE" interval="-7" chance="-2" range="-3" min="3" max="-9"/>`, func(s *MonsterSpell) {
			s.Interval, s.Range, s.MinCombatValue, s.MaxCombatValue = 1, 0, 3, -9
			s.CombatType = enums.COMBAT_FIREDAMAGE
		}},
		{`<attack name="fire" interval="30" chance="0" min="7" max="-3"/>`, func(s *MonsterSpell) {
			s.Interval, s.Chance, s.MinCombatValue, s.MaxCombatValue = 30, 0, -3, 7
			s.CombatType = enums.COMBAT_FIREDAMAGE
		}},
		{`<attack name="fire" chance="100" range="22" min="-4" max="-4"/>`, func(s *MonsterSpell) {
			s.Range, s.MinCombatValue, s.MaxCombatValue = 22, -4, -4
			s.CombatType = enums.COMBAT_FIREDAMAGE
		}},
	}
	for i, c := range cases {
		got, w := monAtk(t, c.node)
		want := monSb(MonsterSpellFire, strings.Split(strings.Split(c.node, `name="`)[1], `"`)[0], c.mod)
		if len(w) != 0 {
			t.Errorf("case %d: warnings %v", i, w)
		}
		monSpellEq(t, fmt.Sprintf("case %d", i), got, want)
	}
}

func TestMonsterSpellNames(t *testing.T) {
	type c struct {
		kind MonsterSpellKind
		mod  func(*MonsterSpell)
	}
	ct := func(k enums.CombatType) func(*MonsterSpell) { return func(s *MonsterSpell) { s.CombatType = k } }
	cases := map[string]c{
		"physical":    {MonsterSpellPhysical, func(s *MonsterSpell) { s.CombatType, s.BlockedByArmor = enums.COMBAT_PHYSICALDAMAGE, true }},
		"drown":       {MonsterSpellDrown, ct(enums.COMBAT_DROWNDAMAGE)},
		"fire":        {MonsterSpellFire, ct(enums.COMBAT_FIREDAMAGE)},
		"energy":      {MonsterSpellEnergy, ct(enums.COMBAT_ENERGYDAMAGE)},
		"poison":      {MonsterSpellEarth, ct(enums.COMBAT_EARTHDAMAGE)},
		"earth":       {MonsterSpellEarth, ct(enums.COMBAT_EARTHDAMAGE)},
		"ice":         {MonsterSpellIce, ct(enums.COMBAT_ICEDAMAGE)},
		"holy":        {MonsterSpellHoly, ct(enums.COMBAT_HOLYDAMAGE)},
		"death":       {MonsterSpellDeath, ct(enums.COMBAT_DEATHDAMAGE)},
		"lifedrain":   {MonsterSpellLifeDrain, ct(enums.COMBAT_LIFEDRAIN)},
		"manadrain":   {MonsterSpellManaDrain, ct(enums.COMBAT_MANADRAIN)},
		"undefined":   {MonsterSpellUndefined, ct(enums.COMBAT_UNDEFINEDDAMAGE)},
		"firefield":   {MonsterSpellFireField, func(s *MonsterSpell) { s.CreateItem = 1492 }},
		"poisonfield": {MonsterSpellPoisonField, func(s *MonsterSpell) { s.CreateItem = 1496 }},
		"energyfield": {MonsterSpellEnergyField, func(s *MonsterSpell) { s.CreateItem = 1495 }},
		"strength":    {MonsterSpellStrength, nil},
		"effect":      {MonsterSpellEffect, nil},
	}
	for name, k := range cases {
		got, w := monAtk(t, `<attack name="`+strings.ToUpper(name)+`"/>`)
		if len(w) != 0 {
			t.Errorf("%s: warnings %v", name, w)
		}
		want := monSb(k.kind, strings.ToUpper(name), k.mod)
		monSpellEq(t, name, got, want)
	}

	got, _ := monAtk(t, `<attack name="healing" min="5" max="9"/>`)
	monSpellEq(t, "healing", got, monSb(MonsterSpellHealing, "healing", func(s *MonsterSpell) {
		s.CombatType, s.Aggressive, s.MinCombatValue, s.MaxCombatValue = enums.COMBAT_HEALING, false, 5, 9
	}))
	got, _ = monAtk(t, `<attack name="healing" self="1"/>`)
	monSpellEq(t, "healing self", got, monSb(MonsterSpellHealing, "healing", func(s *MonsterSpell) { s.CombatType = enums.COMBAT_HEALING }))
}

func TestMonsterSpellAreas(t *testing.T) {
	cases := []struct {
		node        string
		area        MonsterSpellArea
		target, dir bool
	}{
		{`<attack name="fire" radius="2" target="1"/>`, MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 2}, true, false},
		{`<attack name="fire" radius="3" target="0"/>`, MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 3}, false, false},
		{`<attack name="fire" radius="3"/>`, MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 3}, false, false},
		{`<attack name="fire" radius="3" target="abc"/>`, MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 3}, false, false},
		{`<attack name="fire" radius="0" target="7"/>`, MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 0}, true, false},
		{`<attack name="fire" target="1"/>`, MonsterSpellArea{}, false, false},
		{`<attack name="fire" length="5"/>`, MonsterSpellArea{Kind: MonsterAreaLength, Length: 5, Spread: 3}, false, true},
		{`<attack name="fire" length="5" spread="-4"/>`, MonsterSpellArea{Kind: MonsterAreaLength, Length: 5, Spread: 0}, false, true},
		{`<attack name="fire" length="8" spread="1" target="1"/>`, MonsterSpellArea{Kind: MonsterAreaLength, Length: 8, Spread: 1}, false, true},
		{`<attack name="fire" length="0" spread="2"/>`, MonsterSpellArea{}, false, false},
		{`<attack name="fire" length="-3"/>`, MonsterSpellArea{}, false, false},

		{`<attack name="fire" length="4" radius="2" target="1"/>`, MonsterSpellArea{Kind: MonsterAreaRadius, Length: 4, Spread: 3, Radius: 2}, true, true},
	}
	for _, c := range cases {
		got, _ := monAtk(t, c.node)
		want := monSb(MonsterSpellFire, "fire", func(s *MonsterSpell) {
			s.CombatType, s.Area, s.NeedTarget, s.NeedDirection = enums.COMBAT_FIREDAMAGE, c.area, c.target, c.dir
		})
		monSpellEq(t, c.node, got, want)
	}
}

func TestMonsterSpellMelee(t *testing.T) {
	melee := func(name string, mod func(*MonsterSpell)) MonsterSpell {
		return monSb(MonsterSpellMelee, name, func(s *MonsterSpell) {
			s.Range, s.IsMelee, s.CombatType, s.BlockedByShield, s.BlockedByArmor = 1, true, enums.COMBAT_PHYSICALDAMAGE, true, true
			if mod != nil {
				mod(s)
			}
		})
	}
	cases := []struct {
		node string
		want MonsterSpell
	}{

		{`<attack name="Melee" attack="50" min="-1" max="-2" range="5"/>`, melee("Melee", func(s *MonsterSpell) { s.MinCombatValue, s.MaxCombatValue = -1, -2 })},
		{`<attack name="melee" skill="50" min="-1" max="-2"/>`, melee("melee", func(s *MonsterSpell) { s.MinCombatValue, s.MaxCombatValue = -1, -2 })},

		{`<attack name="distance" skill="10" attack="20" range="7" min="-1" max="-2"/>`, melee("distance", func(s *MonsterSpell) { s.MaxCombatValue = -20 })},

		{`<attack name="melee" skill="0" attack="0"/>`, melee("melee", nil)},
		{`<attack name="melee" skill="1" attack="1"/>`, melee("melee", func(s *MonsterSpell) { s.MaxCombatValue = -1 })},

		{`<attack name="melee" fire="12" tick="700"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionFire, 12, 12, 0, 700)
		})},
		{`<attack name="melee" physical="3" fire="9"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionPhysical, 3, 3, 0, 10000)
		})},
		{`<attack name="melee" drown="-4"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionDrown, 4, 4, 0, 5000)
		})},
		{`<attack name="melee" poison="8" tick="0"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionPoison, 8, 8, 0, 5000)
		})},
		{`<attack name="melee" earth="2" tick="-5"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionPoison, 2, 2, 0, 10000)
		})},
		{`<attack name="melee" energy="1"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionEnergy, 1, 1, 0, 10000)
		})},
		{`<attack name="melee" freeze="1"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionFreezing, 1, 1, 0, 10000)
		})},
		{`<attack name="melee" dazzle="1"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionDazzled, 1, 1, 0, 10000)
		})},
		{`<attack name="melee" curse="1"/>`, melee("melee", func(s *MonsterSpell) {
			s.Condition = monsterDamageCondition(enums.ConditionCursed, 1, 1, 0, 10000)
		})},
		{`<attack name="melee" tick="99"/>`, melee("melee", nil)},
	}
	for _, c := range cases {
		got, w := monAtk(t, c.node)
		if len(w) != 0 {
			t.Errorf("%s: warnings %v", c.node, w)
		}
		monSpellEq(t, c.node, got, c.want)
	}

	for _, v := range [][3]int32{{20, 30, 45}, {25, 40, 70}, {70, 130, 520}, {50, 40, 120}, {30, 50, 100}, {10, 20, 20}, {1, 1, 1},
		{0, 0, 0}, {70, 121, 485}, {105, 44, 254}, {140, 264, 1981}, {59, 60, 207}, {105, 80, 460}, {40, 30, 75}, {110, 330, 1980}, {7, 3, 3}} {
		if got := monsterMaxMeleeDamage(v[0], v[1]); got != v[2] {
			t.Errorf("getMaxMeleeDamage(%d, %d) = %d, want %d", v[0], v[1], got, v[2])
		}
	}

	for skill := int32(0); skill <= 150; skill += 7 {
		for attack := int32(0); attack <= 300; attack += 11 {
			num := int64(skill)*int64(attack) + 10*int64(attack)
			exact := int32((num + 19) / 20)
			if got := monsterMaxMeleeDamage(skill, attack); got != exact && got != exact+1 {
				t.Errorf("getMaxMeleeDamage(%d, %d) = %d, want exactly %d", skill, attack, got, exact)
			}
		}
	}
}

func TestMonsterSpellDamageConditions(t *testing.T) {
	cases := []struct {
		name string
		typ  int32
		tick uint32
	}{
		{"firecondition", enums.ConditionFire, 10000}, {"energycondition", enums.ConditionEnergy, 10000},
		{"earthcondition", enums.ConditionPoison, 10000}, {"freezecondition", enums.ConditionFreezing, 10000},
		{"cursecondition", enums.ConditionCursed, 10000}, {"dazzlecondition", enums.ConditionDazzled, 10000},
		{"drowncondition", enums.ConditionDrown, 5000}, {"poisoncondition", enums.ConditionPoison, 5000},
	}
	for _, c := range cases {
		got, w := monAtk(t, `<attack name="`+c.name+`" min="-10" max="-20"/>`)
		want := monSb(MonsterSpellDamageOverTime, c.name, func(s *MonsterSpell) {
			s.MinCombatValue, s.MaxCombatValue = -10, -20
			s.Condition = monsterDamageCondition(c.typ, 20, 10, 0, c.tick)
		})
		if len(w) != 0 {
			t.Errorf("%s: %v", c.name, w)
		}
		monSpellEq(t, c.name, got, want)
	}

	for _, c := range []struct {
		attrs    string
		min, max int32
		start    int32
		tick     uint32
	}{
		{`min="-10" max="-20" start="5"`, 10, 20, 10, 10000},
		{`min="-10" max="-20" start="-30" tick="500"`, 10, 20, 30, 500},
		{`min="-50" max="-20" start="1" tick="0"`, 20, 50, 20, 10000},
		{`min="-50" max="-20"`, 20, 50, 0, 10000},
	} {
		got, _ := monAtk(t, `<attack name="firecondition" `+c.attrs+`/>`)
		if !reflect.DeepEqual(got.Condition, monsterDamageCondition(enums.ConditionFire, c.max, c.min, c.start, c.tick)) {
			t.Errorf("%s: %+v", c.attrs, got.Condition)
		}
	}
}

func TestMonsterSpellSpeed(t *testing.T) {
	cases := []struct {
		attrs string
		typ   int32
		speed int32
		aggr  bool
	}{
		{`speedchange="-2000"`, enums.ConditionParalyze, -1000, true},
		{`speedchange="300"`, enums.ConditionHaste, 300, false},
		{`speedchange="300" self="1"`, enums.ConditionHaste, 300, true},
		{`speedchange="-300" self="0"`, enums.ConditionParalyze, -300, false},
		{`speedchange="300" self="5"`, enums.ConditionHaste, 300, true},
		{`speedchange="-300" self="-1"`, enums.ConditionParalyze, -300, true},
		{`speedchange="0"`, enums.ConditionParalyze, 0, true},
		{``, enums.ConditionParalyze, 0, true},
		{`speedchange="-300" self="2"`, enums.ConditionParalyze, -300, true},
	}
	for _, c := range cases {
		got, _ := monAtk(t, `<attack name="speed" `+c.attrs+`/>`)
		want := monSb(MonsterSpellSpeed, "speed", func(s *MonsterSpell) {
			s.Aggressive = c.aggr
			s.Condition = &MonsterSpellCondition{Kind: MonsterConditionSpeed, Type: c.typ, Duration: 10000, SpeedChange: c.speed}
		})
		monSpellEq(t, c.attrs, got, want)
	}
	got, _ := monAtk(t, `<attack name="speed" speedchange="-100" duration="700"/>`)
	if got.Condition.Duration != 700 {
		t.Errorf("duration %d", got.Condition.Duration)
	}
}

func TestMonsterSpellOutfits(t *testing.T) {
	files := map[string]string{
		"rat.xml": `<monster name="Rat"><health now="1" max="1"/><look type="21" head="1" body="2" legs="3" feet="4" addons="1"/></monster>`,
		"t.xml": `<monster name="T"><health now="1" max="1"/><attacks>
			<attack name="speed" speedchange="200"><outfit type="5" head="6" body="7" legs="8" feet="9" addons="2" typeex="99"/><outfit item="100" monster="rat"/><outfit monster="later"/><bogus type="1"/></attack>
			<attack name="outfit" duration="800" self="1"><outfit type="5"/><outfit typeex="9" monster="RAT"/></attack>
			<attack name="outfit" type="300" head="1" body="2" legs="3" feet="4" addons="5"/>
			<attack name="outfit" item="77" type="400"/>
			<attack name="outfit" monster="Rat" type="500"/>
			<attack name="outfit" monster="later"/>
			<attack name="outfit" type="3"><outfit/></attack>
			<attack name="outfit"><outfit type="6"/></attack>
		</attacks></monster>`,
		"later.xml": `<monster name="Later"><health now="1" max="1"/><look type="22"/></monster>`,
	}
	ms, w, err := monRun(t, `<monsters><monster name="Rat" file="rat.xml"/><monster name="T" file="t.xml"/><monster name="Later" file="later.xml"/></monsters>`, files, MonsterOptions{})
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", err, w)
	}
	a := ms.Get("t").Attacks
	if len(a) != 8 {
		t.Fatalf("attacks %d", len(a))
	}
	rat := enums.Outfit{LookType: 21, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 1}
	monEq(t, "speed", a[0].Condition.Outfits, []enums.Outfit{
		{LookType: 5, LookHead: 6, LookBody: 7, LookLegs: 8, LookFeet: 9, LookAddons: 2}, {LookTypeEx: 99}, {LookTypeEx: 100}, rat})
	monEq(t, "outfit child nodes", a[1].Condition, &MonsterSpellCondition{Kind: MonsterConditionOutfit, Type: enums.ConditionOutfit, Duration: 800,
		Outfits: []enums.Outfit{{LookType: 5}, {LookTypeEx: 9}, rat}})
	if !a[1].Aggressive || a[0].Aggressive {
		t.Errorf("aggressive: outfit self=1 %v, speed haste %v", a[1].Aggressive, a[0].Aggressive)
	}
	monEq(t, "outfit on the node", a[2].Condition, &MonsterSpellCondition{Kind: MonsterConditionOutfit, Type: enums.ConditionOutfit, Duration: 10000,
		Outfits: []enums.Outfit{{LookType: 300, LookHead: 1, LookBody: 2, LookLegs: 3, LookFeet: 4, LookAddons: 5}}})
	if a[2].Aggressive {
		t.Error("Outfit without self should be non-aggressive")
	}
	monEq(t, "type and item together", a[3].Condition.Outfits, []enums.Outfit{{LookType: 400}, {LookTypeEx: 77}})
	monEq(t, "monster= on the node", a[4].Condition.Outfits, []enums.Outfit{{LookType: 500}, rat})

	if a[5].Condition != nil || !a[5].Aggressive {
		t.Errorf("monster= references an unloaded monster: %+v", a[5])
	}

	monEq(t, "empty child node", a[6].Condition.Outfits, []enums.Outfit{{LookType: 3}})
	monEq(t, "child node only", a[7].Condition.Outfits, []enums.Outfit{{LookType: 6}})
}

func TestMonsterSpellInvisibleDrunkAttributes(t *testing.T) {
	got, _ := monAtk(t, `<attack name="invisible"/>`)
	monSpellEq(t, "invisible", got, monSb(MonsterSpellInvisible, "invisible", func(s *MonsterSpell) {
		s.Aggressive = false
		s.Condition = &MonsterSpellCondition{Kind: MonsterConditionInvisible, Type: enums.ConditionInvisible, Duration: 10000}
	}))
	got, _ = monAtk(t, `<attack name="invisible" duration="500" self="1"/>`)
	monSpellEq(t, "invisible self", got, monSb(MonsterSpellInvisible, "invisible", func(s *MonsterSpell) {
		s.Condition = &MonsterSpellCondition{Kind: MonsterConditionInvisible, Type: enums.ConditionInvisible, Duration: 500}
	}))
	got, _ = monAtk(t, `<attack name="drunk" duration="9"/>`)
	monSpellEq(t, "drunk", got, monSb(MonsterSpellDrunk, "drunk", func(s *MonsterSpell) {
		s.Condition = &MonsterSpellCondition{Kind: MonsterConditionDrunk, Type: enums.ConditionDrunk, Duration: 9}
	}))

	attrs := []struct {
		attr  string
		param enums.ConditionParam
	}{
		{"melee", enums.CONDITIONPARAM_SKILL_MELEE}, {"fist", enums.CONDITIONPARAM_SKILL_FIST}, {"club", enums.CONDITIONPARAM_SKILL_CLUB},
		{"axe", enums.CONDITIONPARAM_SKILL_AXE}, {"sword", enums.CONDITIONPARAM_SKILL_SWORD}, {"distance", enums.CONDITIONPARAM_SKILL_DISTANCE},
		{"dist", enums.CONDITIONPARAM_SKILL_DISTANCE}, {"shielding", enums.CONDITIONPARAM_SKILL_SHIELD}, {"shield", enums.CONDITIONPARAM_SKILL_SHIELD},
		{"fishing", enums.CONDITIONPARAM_SKILL_FISHING}, {"fish", enums.CONDITIONPARAM_SKILL_FISHING},
		{"meleePercent", enums.CONDITIONPARAM_SKILL_MELEEPERCENT}, {"fistPercent", enums.CONDITIONPARAM_SKILL_FISTPERCENT},
		{"clubPercent", enums.CONDITIONPARAM_SKILL_CLUBPERCENT}, {"axePercent", enums.CONDITIONPARAM_SKILL_AXEPERCENT},
		{"swordPercent", enums.CONDITIONPARAM_SKILL_SWORDPERCENT}, {"distancePercent", enums.CONDITIONPARAM_SKILL_DISTANCEPERCENT},
		{"distPercent", enums.CONDITIONPARAM_SKILL_DISTANCEPERCENT}, {"shieldingPercent", enums.CONDITIONPARAM_SKILL_SHIELDPERCENT},
		{"shieldPercent", enums.CONDITIONPARAM_SKILL_SHIELDPERCENT}, {"fishingPercent", enums.CONDITIONPARAM_SKILL_FISHINGPERCENT},
		{"fishPercent", enums.CONDITIONPARAM_SKILL_FISHINGPERCENT},

		{"maxhealth", enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT}, {"maxmana", enums.CONDITIONPARAM_STAT_MAXMANAPERCENT},
		{"soul", enums.CONDITIONPARAM_STAT_SOULPERCENT}, {"magiclevel", enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT},
		{"maglevel", enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT}, {"maxhealthPercent", enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT},
		{"maxmanaPercent", enums.CONDITIONPARAM_STAT_MAXMANAPERCENT}, {"soulPercent", enums.CONDITIONPARAM_STAT_SOULPERCENT},
		{"magiclevelPercent", enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT}, {"maglevelPercent", enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT},
	}
	for i, a := range attrs {
		name := "skills"
		if i%2 == 1 {
			name = "attributes"
		}
		got, w := monAtk(t, `<attack name="`+name+`" `+a.attr+`="-12" duration="900"/>`)
		if len(w) != 0 {
			t.Errorf("%s: %v", a.attr, w)
		}
		monSpellEq(t, a.attr, got, monSb(MonsterSpellAttributes, name, func(s *MonsterSpell) {
			s.Condition = &MonsterSpellCondition{Kind: MonsterConditionAttributes, Type: enums.ConditionAttributes, Duration: 900, Param: a.param, Value: -12}
		}))
	}

	got, _ = monAtk(t, `<attack name="skills" fist="2" melee="1"/>`)
	if c := got.Condition; c == nil || c.Param != enums.CONDITIONPARAM_SKILL_MELEE || c.Value != 1 || c.Duration != 10000 {
		t.Errorf("precedence: %+v", c)
	}
	got, _ = monAtk(t, `<attack name="skills" duration="900"/>`)
	if got.Condition != nil {
		t.Errorf("without attribute: %+v", got.Condition)
	}

	got, _ = monAtk(t, `<attack name="skills" melee="5" subid="3"/>`)
	if c := got.Condition; c == nil || c.Buff || c.SubID != 3 {
		t.Errorf("subid: %+v", c)
	}
	got, _ = monAtk(t, `<attack name="skills" melee="5" subid="0"/>`)
	if c := got.Condition; c == nil || c.Buff || c.SubID != 0 {
		t.Errorf("subid 0: %+v", c)
	}
}

func TestMonsterSpellEffectAttributes(t *testing.T) {
	got, w := monAtk(t, `<attack name="fire"><attribute key="SHOOTEFFECT" value="Fire"/><attribute key="shootEffect" value="energy"/>
		<attribute key="areaEffect" value="firearea"/><attribute key="areaEffect" value="redshimmer"/></attack>`)
	if len(w) != 0 || got.DistanceEffect != enums.SHOOT_EFFECT_ENERGY || got.Effect != enums.MAGIC_EFFECT_WRAPS_RED {
		t.Errorf("%+v %v", got, w)
	}

	got, w = monAtk(t, `<attack name="fire"><attribute key="shootEffect" value="fire"/><attribute key="shootEffect" value="nope"/></attack>`)
	if got.DistanceEffect != enums.SHOOT_EFFECT_FIRE || len(w) != 1 || w[0] != "[Warning - Monsters::deserializeSpell] T - Unknown shootEffect: nope" {
		t.Errorf("%+v %v", got.DistanceEffect, w)
	}

	m, w := monOne(t, ``, `<health now="1" max="1"/><defenses armor="1"><defense name="healing" min="1" max="2"><attribute key="areaEffect" value="blueshimmer"/></defense>`+
		`<defense name="zzz"/></defenses>`)
	if len(m.Defenses) != 1 || len(m.Attacks) != 0 || m.Defenses[0].Effect != enums.MAGIC_EFFECT_WRAPS_BLUE ||
		len(w) != 2 || w[0] != "[Error - Monsters::deserializeSpell] T - Unknown spell name: zzz" || w[1] != "[Warning - Monsters::loadMonster] Cannot load spell. (D/t.xml)" {
		t.Errorf("%+v %v", m.Defenses, w)
	}
}

func TestMonsterSpellRegistered(t *testing.T) {
	var asked []string
	opt := MonsterOptions{SpellExists: func(n string) bool {
		asked = append(asked, n)
		return strings.EqualFold(n, "Fire Wave") || n == "fire"
	}}
	m, w := monOne(t, ``, `<health now="1" max="1"/><attacks>
		<attack name="Fire Wave" speed="700" chance="30" range="30" min="-1" max="-9" length="5" radius="2" fire="9" skill="1" attack="1"><attribute key="x"/></attack>
		<attack name="fire" min="-20" max="-5"/>
		<attack name="ice" chance="5"/>
		<attack name="nothing"/></attacks>`, opt)
	if len(m.Attacks) != 3 || len(w) != 2 || w[0] != "[Error - Monsters::deserializeSpell] T - Unknown spell name: nothing" {
		t.Fatalf("%d attacks, warnings %v", len(m.Attacks), w)
	}
	monSpellEq(t, "Fire Wave", m.Attacks[0], MonsterSpell{Kind: MonsterSpellRegistered, Name: "Fire Wave", Interval: 700, Chance: 30, Range: 22, MinCombatValue: -1, MaxCombatValue: -9})
	monSpellEq(t, "registered fire spell", m.Attacks[1], MonsterSpell{Kind: MonsterSpellRegistered, Name: "fire", Interval: 2000, Chance: 100, MinCombatValue: -5, MaxCombatValue: -20})
	if m.Attacks[2].Kind != MonsterSpellIce {
		t.Errorf("ice: %+v", m.Attacks[2])
	}
	monEq(t, "lookups", asked, []string{"Fire Wave", "fire", "ice", "nothing"})
}

func TestMonsterSpellScripted(t *testing.T) {
	var asked []string
	opt := MonsterOptions{SpellExists: func(n string) bool { asked = append(asked, n); return false }}
	m, w := monOne(t, ``, `<health now="1" max="1"/><attacks>
		<attack script="my/spell.lua" name="fire" direction="yes" target="1" interval="500" chance="30" min="-5" max="-100" range="3" radius="2" length="4"/>
		<attack script="b.lua" direction="0" target="true"/>
		<attack script="c.lua" direction="x"/></attacks>`, opt)
	if len(w) != 0 || len(m.Attacks) != 3 {
		t.Fatalf("%v %v", w, m.Attacks)
	}
	monSpellEq(t, "scripted", m.Attacks[0], MonsterSpell{Kind: MonsterSpellScripted, Script: "my/spell.lua", Interval: 500, Chance: 30, Range: 3,
		MinCombatValue: -5, MaxCombatValue: -100, NeedDirection: true, NeedTarget: true})
	monSpellEq(t, "scripted b", m.Attacks[1], MonsterSpell{Kind: MonsterSpellScripted, Script: "b.lua", Interval: 2000, Chance: 100, NeedTarget: true})
	monSpellEq(t, "scripted c", m.Attacks[2], MonsterSpell{Kind: MonsterSpellScripted, Script: "c.lua", Interval: 2000, Chance: 100})
	monEq(t, "lookup with an empty name", asked, []string{"", "", ""})
}
