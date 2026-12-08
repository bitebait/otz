// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func monSpellEq(t *testing.T, what string, got, want MonsterSpell) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %+v (cond %+v)\n want %+v (cond %+v)", what, got, got.Condition, want, want.Condition)
	}
}

func monLoot(id uint16, count uint16, chance uint32, kids ...MonsterLoot) MonsterLoot {
	return MonsterLoot{IDs: []uint16{id}, Count: count, SubType: -1, ActionID: -1, UniqueID: -1, Chance: chance, Children: kids}
}

func requireMonster(t *testing.T, catalog *Monsters, name string) *MonsterType {
	t.Helper()
	monster := catalog.Get(name)
	if monster == nil {
		t.Fatalf("monster %q is missing from the catalog", name)
	}
	return monster
}

func TestMonsterSampleAmazon(t *testing.T) {
	monReal(t)
	m := requireMonster(t, monShared.hookM, "amazon")
	if m != monShared.hookM.Get("AMAZON") || m.Name != "Amazon" || m.NameDescription != "a amazon" {
		t.Fatalf("Amazon: %+v", m)
	}
	if m.Race != enums.RACE_BLOOD || m.Experience != 60 || m.BaseSpeed != 210 || m.ManaCost != 390 || m.Health != 110 || m.HealthMax != 110 {
		t.Errorf("scalar fields: %+v", m)
	}
	if m.Outfit != (enums.Outfit{LookType: 137, LookHead: 113, LookBody: 120, LookLegs: 114, LookFeet: 132}) || m.LookCorpse != 6081 {
		t.Errorf("look: %+v corpse %d", m.Outfit, m.LookCorpse)
	}
	if m.ChangeTargetSpeed != 5000 || m.ChangeTargetChance != 8 || m.RunAwayHealth != 10 || m.TargetDistance != 4 || m.StaticAttackChance != 90 {
		t.Errorf("targetchange/flags: %+v", m)
	}
	if !m.IsSummonable || !m.IsAttackable || !m.IsHostile || !m.IsIllusionable || !m.IsConvinceable || m.Pushable ||
		!m.CanPushItems || m.CanPushCreatures || m.HideName || m.HideHealth || m.IsLureable || m.IsWalkable {
		t.Errorf("flags: %+v", m)
	}
	if m.LootMessage != MonsterLootMsgIgnore || m.MaxSummons != -1 || m.Skull != enums.SKULL_NONE || m.DamageImmunities != 0 || m.ConditionImmunities != 0 {
		t.Errorf("defaults: %+v", m)
	}
	if m.Defense != 11 || m.Armor != 11 || len(m.Defenses) != 0 || len(m.Summons) != 0 || len(m.Scripts) != 0 {
		t.Errorf("defenses: %d/%d %v", m.Defense, m.Armor, m.Defenses)
	}
	if len(m.Attacks) != 2 {
		t.Fatalf("attacks = %d", len(m.Attacks))
	}

	monSpellEq(t, "melee", m.Attacks[0], MonsterSpell{
		Kind: MonsterSpellMelee, Name: "melee", Interval: 2000, Chance: 100, Range: 1, MinCombatValue: 0, MaxCombatValue: -45,
		IsCombatSpell: true, IsMelee: true, CombatType: enums.COMBAT_PHYSICALDAMAGE, BlockedByShield: true, BlockedByArmor: true,
		Aggressive: true, Effect: enums.MAGIC_EFFECT_NONE, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	})
	monSpellEq(t, "physical", m.Attacks[1], MonsterSpell{
		Kind: MonsterSpellPhysical, Name: "physical", Interval: 1000, Chance: 10, Range: 7, MinCombatValue: -5, MaxCombatValue: -40,
		IsCombatSpell: true, CombatType: enums.COMBAT_PHYSICALDAMAGE, BlockedByArmor: true,
		Aggressive: true, Effect: enums.MAGIC_EFFECT_NONE, DistanceEffect: enums.SHOOT_EFFECT_THROWINGKNIFE,
	})
	if len(m.Elements) != 2 || m.Elements[enums.COMBAT_PHYSICALDAMAGE] != -8 || m.Elements[enums.COMBAT_DEATHDAMAGE] != -7 {
		t.Errorf("elements: %v", m.Elements)
	}
	if m.YellSpeedTicks != 5000 || m.YellChance != 10 || !reflect.DeepEqual(m.Voices, []MonsterVoice{{"Yeeee ha!", false}, {"Your head shall be mine!", false}}) {
		t.Errorf("voices: %d/%d %v", m.YellSpeedTicks, m.YellChance, m.Voices)
	}
	wantLoot := []MonsterLoot{
		monLoot(2148, 10, 23000), monLoot(2229, 2, 55500), monLoot(2379, 1, 81000), monLoot(2467, 1, 43000),
		monLoot(2691, 1, 26000), monLoot(2385, 1, 22000),
		monLoot(1987, 1, 100000, monLoot(2526, 1, 7000), monLoot(2050, 1, 5000), monLoot(2125, 1, 500), monLoot(2147, 1, 200)),
	}
	if !reflect.DeepEqual(m.Loot, wantLoot) {
		t.Errorf("loot:\n got  %+v\n want %+v", m.Loot, wantLoot)
	}
}

func TestMonsterSampleValkyrie(t *testing.T) {
	monReal(t)
	m := requireMonster(t, monShared.hookM, "Valkyrie")
	if m.Experience != 85 || m.BaseSpeed != 176 || m.ManaCost != 450 || m.Health != 190 || m.RunAwayHealth != 10 || m.TargetDistance != 1 {
		t.Errorf("scalar fields: %+v", m)
	}
	if m.Outfit != (enums.Outfit{LookType: 139, LookHead: 113, LookBody: 57, LookLegs: 95, LookFeet: 113}) {
		t.Errorf("outfit %+v", m.Outfit)
	}

	if a := m.Attacks[0]; a.Interval != 2000 || a.MaxCombatValue != -70 || a.Range != 1 || !a.IsMelee {
		t.Errorf("melee: %+v", a)
	}
	if a := m.Attacks[1]; a.Kind != MonsterSpellPhysical || a.Interval != 1000 || a.Chance != 15 || a.Range != 7 ||
		a.MinCombatValue != -5 || a.MaxCombatValue != -50 || a.DistanceEffect != enums.SHOOT_EFFECT_SPEAR {
		t.Errorf("physical: %+v", a)
	}
	want := map[enums.CombatType]int32{enums.COMBAT_ICEDAMAGE: 10, enums.COMBAT_FIREDAMAGE: 10, enums.COMBAT_HOLYDAMAGE: 7,
		enums.COMBAT_DEATHDAMAGE: -7, enums.COMBAT_PHYSICALDAMAGE: -6}
	if !reflect.DeepEqual(m.Elements, want) || m.Defense != 14 || m.Armor != 12 {
		t.Errorf("elements %v defense %d armor %d", m.Elements, m.Defense, m.Armor)
	}
	if len(m.Voices) != 5 || m.Voices[0].Text != "Another head for me!" || m.Voices[4].Text != "One more head for me!" {
		t.Errorf("voices %v", m.Voices)
	}
	bag := monLoot(1987, 1, 100000,
		monLoot(2389, 3, 10000), monLoot(3965, 1, 1000), monLoot(2463, 1, 1500), monLoot(2125, 1, 850), monLoot(2387, 1, 800),
		monLoot(2200, 1, 1000), monLoot(7618, 1, 500), monLoot(2147, 1, 200), monLoot(2145, 1, 200))
	if len(m.Loot) != 8 || !reflect.DeepEqual(m.Loot[7], bag) || m.Loot[2].IDs[0] != 2674 || m.Loot[2].Count != 4 {
		t.Errorf("loot: %+v", m.Loot)
	}
}

func TestMonsterSampleDemon(t *testing.T) {
	monReal(t)
	m := requireMonster(t, monShared.hookM, "Demon")
	if m.Race != enums.RACE_FIRE || m.Experience != 6000 || m.BaseSpeed != 280 || m.Health != 8200 || m.HealthMax != 8200 ||
		m.Outfit != (enums.Outfit{LookType: 35}) || m.LookCorpse != 5995 || m.IsSummonable || m.IsIllusionable ||
		!m.CanPushCreatures || m.Pushable || m.StaticAttackChance != 40 || m.RunAwayHealth != 0 || m.TargetDistance != 1 {
		t.Errorf("scalar fields: %+v", m)
	}
	if len(m.Attacks) != 5 || len(m.Defenses) != 2 || m.Defense != 55 || m.Armor != 50 {
		t.Fatalf("attacks %d defenses %d", len(m.Attacks), len(m.Defenses))
	}

	if a := m.Attacks[0]; a.MaxCombatValue != -520 || a.Interval != 2000 || a.Range != 1 {
		t.Errorf("melee: %+v", a)
	}
	monSpellEq(t, "manadrain", m.Attacks[1], MonsterSpell{
		Kind: MonsterSpellManaDrain, Name: "manadrain", Interval: 3000, Chance: 13, Range: 7, MinCombatValue: -80, MaxCombatValue: -300,
		IsCombatSpell: true, CombatType: enums.COMBAT_MANADRAIN, Aggressive: true, Effect: enums.MAGIC_EFFECT_NONE, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	})
	monSpellEq(t, "fire radius", m.Attacks[2], MonsterSpell{
		Kind: MonsterSpellFire, Name: "fire", Interval: 2000, Chance: 14, Range: 7, MinCombatValue: -160, MaxCombatValue: -350,
		IsCombatSpell: true, NeedTarget: true, Area: MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 7},
		CombatType: enums.COMBAT_FIREDAMAGE, Aggressive: true, Effect: enums.MAGIC_EFFECT_FIRE_AREA, DistanceEffect: enums.SHOOT_EFFECT_FIRE,
	})
	monSpellEq(t, "firefield", m.Attacks[3], MonsterSpell{
		Kind: MonsterSpellFireField, Name: "firefield", Interval: 1000, Chance: 15, Range: 7,
		IsCombatSpell: true, NeedTarget: true, Area: MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 1},
		CreateItem: 1492, Aggressive: true, Effect: enums.MAGIC_EFFECT_NONE, DistanceEffect: enums.SHOOT_EFFECT_FIRE,
	})
	monSpellEq(t, "energy length", m.Attacks[4], MonsterSpell{
		Kind: MonsterSpellEnergy, Name: "energy", Interval: 3000, Chance: 30, MinCombatValue: -220, MaxCombatValue: -460,
		IsCombatSpell: true, NeedDirection: true, Area: MonsterSpellArea{Kind: MonsterAreaLength, Length: 8, Spread: 0},
		CombatType: enums.COMBAT_ENERGYDAMAGE, Aggressive: true, Effect: enums.MAGIC_EFFECT_ENERGY_DAMAGE, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	})
	monSpellEq(t, "healing", m.Defenses[0], MonsterSpell{
		Kind: MonsterSpellHealing, Name: "healing", Interval: 1000, Chance: 15, MinCombatValue: 90, MaxCombatValue: 200,
		IsCombatSpell: true, CombatType: enums.COMBAT_HEALING, Aggressive: false, Effect: enums.MAGIC_EFFECT_WRAPS_BLUE, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	})
	monSpellEq(t, "speed", m.Defenses[1], MonsterSpell{
		Kind: MonsterSpellSpeed, Name: "speed", Interval: 1000, Chance: 15,
		IsCombatSpell: true, Aggressive: false, Effect: enums.MAGIC_EFFECT_WRAPS_RED, DistanceEffect: enums.SHOOT_EFFECT_NONE,
		Condition: &MonsterSpellCondition{Kind: MonsterConditionSpeed, Type: enums.ConditionHaste, Duration: 20000, SpeedChange: 200},
	})
	wantEl := map[enums.CombatType]int32{enums.COMBAT_FIREDAMAGE: 100, enums.COMBAT_PHYSICALDAMAGE: 25, enums.COMBAT_ENERGYDAMAGE: 20,
		enums.COMBAT_DEATHDAMAGE: 20, enums.COMBAT_ICEDAMAGE: -25, enums.COMBAT_HOLYDAMAGE: -10}
	if !reflect.DeepEqual(m.Elements, wantEl) {
		t.Errorf("elements %v", m.Elements)
	}
	if _, ok := m.Element(enums.COMBAT_EARTHDAMAGE); ok {
		t.Error("Lowercase earthpercent should be ignored")
	}

	if m.DamageImmunities != int32(enums.COMBAT_LIFEDRAIN) || m.ConditionImmunities != enums.ConditionParalyze|enums.ConditionInvisible {
		t.Errorf("immunities %d/%d", m.DamageImmunities, m.ConditionImmunities)
	}
	if m.MaxSummons != 2 || !reflect.DeepEqual(m.Summons, []MonsterSummon{{Name: "fire elemental", Chance: 10, Interval: 2000, Amount: 2}}) {
		t.Errorf("summons %d %v", m.MaxSummons, m.Summons)
	}
	wantV := []MonsterVoice{{"MUHAHAHAHA!", true}, {"I SMELL FEEEEEAAAR!", true}, {"CHAMEK ATH UTHUL ARAK!", true}, {"Your resistance is futile!", false}, {"Your soul will be mine!", false}}
	if !reflect.DeepEqual(m.Voices, wantV) {
		t.Errorf("voices %v", m.Voices)
	}
	if len(m.Loot) != 19 || len(m.Loot[18].Children) != 17 || m.Loot[18].IDs[0] != 1987 || m.Loot[0].Count != 90 || m.Loot[3].Count != 65 ||
		m.Loot[14].IDs[0] != 7590 || m.Loot[18].Children[16].IDs[0] != 7393 || m.Loot[18].Children[16].Chance != 50 {
		t.Errorf("loot: %d blocks, bag with %d children", len(m.Loot), len(m.Loot[18].Children))
	}
}

func TestMonsterSampleDragon(t *testing.T) {
	monReal(t)
	m := requireMonster(t, monShared.hookM, "Dragon")
	if m.Experience != 700 || m.BaseSpeed != 180 || m.Health != 1000 || m.RunAwayHealth != 300 || m.StaticAttackChance != 90 ||
		m.Outfit.LookType != 34 || m.LookCorpse != 5973 || !m.IsIllusionable || m.IsConvinceable || m.IsSummonable {
		t.Errorf("scalar fields: %+v", m)
	}

	if a := m.Attacks[0]; a.MaxCombatValue != -120 {
		t.Errorf("melee: %+v", a)
	}
	monSpellEq(t, "fire cone", m.Attacks[2], MonsterSpell{
		Kind: MonsterSpellFire, Name: "fire", Interval: 3000, Chance: 8, MinCombatValue: -90, MaxCombatValue: -150,
		IsCombatSpell: true, NeedDirection: true, Area: MonsterSpellArea{Kind: MonsterAreaLength, Length: 8, Spread: 3},
		CombatType: enums.COMBAT_FIREDAMAGE, Aggressive: true, Effect: enums.MAGIC_EFFECT_FIRE_AREA, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	})
	if len(m.Loot) != 10 || len(m.Loot[9].Children) != 14 || m.Loot[1].Count != 50 || m.Loot[1].Chance != 37500 {
		t.Errorf("loot: %d blocks", len(m.Loot))
	}
	if m.DamageImmunities != 0 || m.ConditionImmunities != enums.ConditionParalyze|enums.ConditionInvisible {
		t.Errorf("immunities %d/%d", m.DamageImmunities, m.ConditionImmunities)
	}
	if m.Elements[enums.COMBAT_EARTHDAMAGE] != 80 || m.Elements[enums.COMBAT_ICEDAMAGE] != -10 || len(m.Elements) != 4 {
		t.Errorf("elements %v", m.Elements)
	}
}

func TestMonsterSampleLich(t *testing.T) {
	monReal(t)
	m := requireMonster(t, monShared.hookM, "lich")
	if m.MaxSummons != 4 || !reflect.DeepEqual(m.Summons, []MonsterSummon{{Name: "Bonebeast", Chance: 17, Interval: 1000, Amount: 4}}) {
		t.Errorf("summons %d %v", m.MaxSummons, m.Summons)
	}
	monSpellEq(t, "poisoncondition", m.Attacks[5], MonsterSpell{
		Kind: MonsterSpellDamageOverTime, Name: "poisoncondition", Interval: 3000, Chance: 9, MinCombatValue: -300, MaxCombatValue: -400,
		IsCombatSpell: true, NeedDirection: true, Area: MonsterSpellArea{Kind: MonsterAreaLength, Length: 8, Spread: 0},
		Aggressive: true, Effect: enums.MAGIC_EFFECT_POISON, DistanceEffect: enums.SHOOT_EFFECT_NONE,
		Condition: &MonsterSpellCondition{Kind: MonsterConditionDamage, Type: enums.ConditionPoison, MinDamage: 300, MaxDamage: 400, StartDamage: 0, TickInterval: 5000},
	})
	monSpellEq(t, "speed", m.Attacks[2], MonsterSpell{
		Kind: MonsterSpellSpeed, Name: "speed", Interval: 4000, Chance: 15, Range: 7,
		IsCombatSpell: true, Aggressive: true, Effect: enums.MAGIC_EFFECT_WRAPS_RED, DistanceEffect: enums.SHOOT_EFFECT_NONE,
		Condition: &MonsterSpellCondition{Kind: MonsterConditionSpeed, Type: enums.ConditionParalyze, Duration: 30000, SpeedChange: -600},
	})
	if a := m.Attacks[3]; a.Area != (MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 3}) || a.NeedTarget || a.NeedDirection {
		t.Errorf("lifedrain radius: %+v", a)
	}
}

func TestMonsterSampleMeleeCondition(t *testing.T) {
	monReal(t)
	m := requireMonster(t, monShared.hookM, "Carniphila")

	monSpellEq(t, "melee poison", m.Attacks[0], MonsterSpell{
		Kind: MonsterSpellMelee, Name: "melee", Interval: 2000, Chance: 100, Range: 1, MaxCombatValue: -100,
		IsCombatSpell: true, IsMelee: true, CombatType: enums.COMBAT_PHYSICALDAMAGE, BlockedByShield: true, BlockedByArmor: true,
		Aggressive: true, Effect: enums.MAGIC_EFFECT_NONE, DistanceEffect: enums.SHOOT_EFFECT_NONE,
		Condition: &MonsterSpellCondition{Kind: MonsterConditionDamage, Type: enums.ConditionPoison, MinDamage: 5, MaxDamage: 5, TickInterval: 5000},
	})
	if m.Race != enums.RACE_VENOM {
		t.Errorf("race %v", m.Race)
	}
	if a := m.Attacks[3]; a.NeedTarget || a.Area != (MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 3}) || a.Effect != enums.MAGIC_EFFECT_POISON_AREA {
		t.Errorf("poison radius target=0: %+v", a)
	}

	b := requireMonster(t, monShared.hookM, "Bog Raider")
	if b.TargetDistance != 1 || b.StaticAttackChance != 15 || b.LightLevel != 0 || b.ChangeTargetSpeed != 60000 || b.ChangeTargetChance != 0 {
		t.Errorf("bog raider: %+v", b)
	}

	monSpellEq(t, "lifedrain", b.Attacks[1], MonsterSpell{
		Kind: MonsterSpellLifeDrain, Name: "lifedrain", Interval: 2000, Chance: 100, MinCombatValue: -90, MaxCombatValue: -140,
		IsCombatSpell: true, CombatType: enums.COMBAT_LIFEDRAIN, Aggressive: true, Effect: enums.MAGIC_EFFECT_WRAPS_RED, DistanceEffect: enums.SHOOT_EFFECT_NONE,
	})

	monSpellEq(t, "registered paralyze spell", b.Attacks[3], MonsterSpell{Kind: MonsterSpellRegistered, Name: "paralyze", Interval: 3000, Chance: 40})
	if withoutRegistry := requireMonster(t, monShared.nilM, "Bog Raider"); len(withoutRegistry.Attacks) != 3 {
		t.Errorf("Without a registry, the paralyze attack should be dropped: %d", len(withoutRegistry.Attacks))
	}
	hs := requireMonster(t, monShared.hookM, "Hellspawn")
	monSpellEq(t, "fireball", hs.Attacks[1], MonsterSpell{Kind: MonsterSpellRegistered, Name: "fireball", Interval: 2000, Chance: 24, MinCombatValue: -60, MaxCombatValue: -160})

	monSpellEq(t, "soulfire", hs.Attacks[2], MonsterSpell{Kind: MonsterSpellRegistered, Name: "soulfire", Interval: 2000, Chance: 14})

	w := requireMonster(t, monShared.hookM, "Water Elemental")
	if w.CorpseAction != 101 || w.CorpseUnique != 0 || w.Race != enums.RACE_UNDEAD || w.LookCorpse != 10499 || w.Outfit.LookType != 11 {
		t.Errorf("water elemental: %+v", w)
	}
}

func TestMonsterSampleOutfitByMonster(t *testing.T) {
	monReal(t)
	path := filepath.Join(refData, "monster/monsters.xml")
	ents := monEntries(t, path)
	pos := map[string]int{}
	for i, e := range ents {
		pos[strings.ToLower(e.Name)] = i
	}
	hare := requireMonster(t, monShared.hookM, "Halloween Hare")
	if hare.Name != "The Halloween Hare" {
		t.Fatalf("Halloween Hare: %+v", hare)
	}
	hareIdx := pos["halloween hare"]
	root := readEls(t, filepath.Join(refData, "monster", ents[hareIdx].File))
	resolved, unresolved, outfits := 0, 0, 0
	k := 0
	for _, a := range root.kids("attacks")[0].kids("attack") {
		if a.Attr["name"] != "outfit" {
			k++
			continue
		}
		outfits++
		got := hare.Attacks[k]
		k++
		if it, ok := a.Attr["item"]; ok {
			if got.Condition == nil || got.Condition.Kind != MonsterConditionOutfit || got.Condition.Duration != 6000 ||
				!reflect.DeepEqual(got.Condition.Outfits, []enums.Outfit{{LookTypeEx: uint16(monInt(it))}}) || got.Aggressive {
				t.Errorf("item=%s: %+v cond %+v", it, got, got.Condition)
			}
			outfits--
			continue
		}
		idx, ok := pos[strings.ToLower(a.Attr["monster"])]
		if !ok || idx >= hareIdx {
			unresolved++

			if got.Condition != nil || !got.Aggressive {
				t.Errorf("monster=%q (not loaded earlier): %+v", a.Attr["monster"], got)
			}
			continue
		}
		resolved++
		look := readEls(t, filepath.Join(refData, "monster", ents[idx].File)).kids("look")[0]
		want := enums.Outfit{LookType: uint16(monInt(look.Attr["type"])), LookHead: uint8(monInt(look.Attr["head"])), LookBody: uint8(monInt(look.Attr["body"])),
			LookLegs: uint8(monInt(look.Attr["legs"])), LookFeet: uint8(monInt(look.Attr["feet"])), LookAddons: uint8(monInt(look.Attr["addons"]))}
		if got.Condition == nil || got.Condition.Kind != MonsterConditionOutfit || got.Condition.Duration != 6000 ||
			len(got.Condition.Outfits) != 1 || got.Condition.Outfits[0] != want || got.Aggressive ||
			got.Area != (MonsterSpellArea{Kind: MonsterAreaRadius, Radius: 3}) || got.Chance == 100 {
			t.Errorf("monster=%q: %+v cond %+v, want outfit %+v", a.Attr["monster"], got, got.Condition, want)
		}
	}
	t.Logf("outfit from monster=: %d attacks, %d resolved, %d without a previously loaded monster", outfits, resolved, unresolved)
	if resolved == 0 || unresolved == 0 {
		t.Errorf("expected both cases: %d resolved, %d unresolved", resolved, unresolved)
	}

	if hare.DamageImmunities != 1+2+8+4+256+32 || hare.ConditionImmunities != 8+4+2+1+32768+32+64+2048+128 {
		t.Errorf("immunities %d/%d", hare.DamageImmunities, hare.ConditionImmunities)
	}
}
