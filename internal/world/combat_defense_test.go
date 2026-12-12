// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func TestAbsorptionLimit(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	catalog := houseDoorCatalog(t, `<item id="2195"><attribute key="slotType" value="feet"/><attribute key="absorbPercentFire" value="80"/></item>
<item id="2463"><attribute key="slotType" value="body"/><attribute key="absorbPercentFire" value="80"/></item>
<item id="2472"><attribute key="slotType" value="body"/><attribute key="absorbPercentFire" value="-50"/></item>`)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Items = catalog
		equip(t, g, p, SLOT_FEET, bootsID, 0)
		equip(t, g, p, SLOT_ARMOR, 2463, 0)
		for _, tc := range []struct {
			lua    string
			damage int32
			block  enums.BlockType
		}{
			{"", 0, enums.BLOCK_DEFENSE},
			{"useMaxAbsorbAll = true\nmaxAbsorbPercent = 0", 101, enums.BLOCK_NONE},
			{"useMaxAbsorbAll = true\nmaxAbsorbPercent = 50", 51, enums.BLOCK_NONE},
			{"useMaxAbsorbAll = true", 0, enums.BLOCK_DEFENSE},
		} {
			g.Config = testConfig(t, tc.lua)
			damage := int32(101)
			if block := p.blockHitPlayer(enums.BLOCK_NONE, nil, enums.COMBAT_FIREDAMAGE, &damage, false); damage != tc.damage || block != tc.block {
				t.Errorf("%q: damage=%d block=%v, want %d %v", tc.lua, damage, block, tc.damage, tc.block)
			}
		}
		p.inventory[SLOT_FEET] = nil
		p.inventory[SLOT_ARMOR] = nil
		equip(t, g, p, SLOT_ARMOR, 2472, 0)
		g.Config = testConfig(t, "useMaxAbsorbAll = true\nmaxAbsorbPercent = 0")
		damage := int32(100)
		p.blockHitPlayer(enums.BLOCK_NONE, nil, enums.COMBAT_FIREDAMAGE, &damage, false)
		if damage != 150 {
			t.Errorf("vulnerability was clamped: %d", damage)
		}
	})
}

func TestOutfitAbsorbProductWrap(t *testing.T) {
	const xml = `<outfits><outfit id="1"><list gender="1" lookType="128" addons="0" requirement="none">
		<absorb percentFire="100"/>
	</list></outfit></outfits>`
	path := filepath.Join(t.TempDir(), "outfits.xml")
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, warnings, err := datapack.LoadOutfits(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("outfit: %v, warnings %v", err, warnings)
	}
	s, _ := moveScenario(t)
	s.must(func() {
		p := s.pl("Alice")
		s.g.Outfits = catalog
		p.defaultOutfit.LookAddons = 0
		p.updateOutfitAttributes()
		damage := int32(50_000_000)
		block := p.blockHitPlayer(enums.BLOCK_NONE, nil, enums.COMBAT_FIREDAMAGE, &damage, false)
		if damage != 42_949_672 || block != enums.BLOCK_NONE {
			t.Errorf("damage remaining %d and block %v, expected 42949672 and BLOCK_NONE", damage, block)
		}
	})
}

func TestOutfitSignedPercentXML(t *testing.T) {
	const baseHealth = 50_000_000
	for _, tc := range []struct {
		name            string
		absorb, reflect int
		roll            int32
		damage, health  int32
		block           enums.BlockType
	}{
		{"negative absorb", -10, 0, 0, 0, baseHealth, enums.BLOCK_DEFENSE},
		{"negative reflect", 0, -10, 39, 20, 7_050_329, enums.BLOCK_NONE},
		{"positive absorb and reflect", 10, 11, 39, 18, 49_999_997, enums.BLOCK_NONE},
		{"chance tie", 0, -10, 40, 20, baseHealth, enums.BLOCK_NONE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xml := fmt.Sprintf(`<outfits><outfit id="10"><list gender="1" lookType="128" addons="0" requirement="none">
				<absorb percentFire="%d"/><reflect percentFire="%d" chanceFire="40"/>
			</list></outfit></outfits>`, tc.absorb, tc.reflect)
			path := filepath.Join(t.TempDir(), "outfits.xml")
			if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
				t.Fatal(err)
			}
			outfits, warnings, err := datapack.LoadOutfits(path)
			if err != nil || len(warnings) != 0 {
				t.Fatalf("LoadOutfits: %v, warnings %v", err, warnings)
			}

			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
			s.must(func() {
				g := s.g
				alice, bob := s.pl("Alice"), s.pl("Bob")
				alice.health, alice.healthMax = baseHealth, baseHealth
				g.Outfits = outfits
				bob.defaultOutfit.LookAddons = 0
				bob.updateOutfitAttributes()
				if !bob.outfitAttributes {
					t.Error("expected attributes of Bob outfit")
					return
				}

				var rolls []rollStep
				if tc.reflect != 0 {
					rolls = append(rolls, rs(1, 100, tools.DistroUniform, tc.roll))
				}
				rolls = append(rolls, rsAny(0, 100, tools.DistroUniform))
				check := expectRolls(t, g, rolls...)
				damage := int32(20)
				block := bob.blockHitPlayer(enums.BLOCK_NONE, &alice.Creature, enums.COMBAT_FIREDAMAGE, &damage, true)
				check()
				if damage != tc.damage || block != tc.block || alice.health != tc.health {
					t.Errorf("damage=%d block=%v life attacker=%d, want %d / %v / %d",
						damage, block, alice.health, tc.damage, tc.block, tc.health)
				}
			})
		})
	}
}

func TestPlayerDefenseUsesEquippedWeaponShieldAndFightMode(t *testing.T) {
	s, _, cb := newCombatPair(t, 112, "")
	s.do(func() {
		g := s.g
		op := g.PlayerByID(cb.accepted)
		op.vocation.FormulaMultipliers[datapack.MultiplierDefense] = 1
		sword := find(t, g, "sword", func(it *items.ItemType) bool {
			return it.WeaponType == enums.WEAPON_SWORD && it.WieldPosition == uint16(enums.SLOT_HAND)
		})
		wand := find(t, g, "wand", func(it *items.ItemType) bool {
			return it.WeaponType == enums.WEAPON_WAND && it.WieldPosition == uint16(enums.SLOT_HAND)
		})
		shield := find(t, g, "shield", func(it *items.ItemType) bool { return it.WeaponType == enums.WEAPON_SHIELD })
		hold := func(id uint16, slot Slot, def, extra int32) {
			it := mustItem(t, g, id, 0)
			it.Attributes().SetInt("defense", def)
			it.Attributes().SetInt("extradefense", extra)
			op.inventory[slot] = it
			if slot == SLOT_RIGHT { // Player::getDefense reads the registered weapon member.
				op.weapon = it
			}
		}
		clear(op.inventory[SLOT_RIGHT : SLOT_LEFT+1])
		op.skills[enums.SKILL_SWORD][SKILL_LEVEL] = 50
		op.skills[enums.SKILL_SHIELD][SKILL_LEVEL] = 40
		mustEq(t, "no weapon and no shield", op.combatDefense(), int32(0))
		hold(sword, SLOT_RIGHT, 10, 0)
		mustEq(t, "weapon only: 50*(15*0.015)+1.5", op.combatDefense(), int32(13))
		hold(shield, SLOT_LEFT, 12, 0)
		mustEq(t, "shield below 5 plus weapon defense is ignored", op.combatDefense(), int32(13))
		hold(shield, SLOT_LEFT, 20, 0)
		mustEq(t, "stronger shield: 40*(25*0.015)+2.5", op.combatDefense(), int32(18))
		hold(sword, SLOT_RIGHT, 10, 3)
		mustEq(t, "the weapon extra stays with the shield", op.combatDefense(), int32(20))
		hold(wand, SLOT_RIGHT, 10, 0)
		mustEq(t, "wand without defense skill; shield 20 > 15", op.combatDefense(), int32(18))
		hold(shield, SLOT_LEFT, 12, 0)
		mustEq(t, "the wand is 0 even when 5 plus defense exceeds the shield", op.combatDefense(), int32(0))
		op.inventory[SLOT_RIGHT], op.weapon = nil, nil
		mustEq(t, "shield only against zero defense", op.combatDefense(), int32(12))
		op.fight = FIGHTMODE_BALANCED
		mustEq(t, "modo balanceado, fator 1,2: ceil(11,9*1,2)", op.combatDefense(), int32(15))
	})
}

func TestVocationReflectRollsGateAndValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vocations.xml")
	xml := `<vocations><vocation id="4" name="Tester"><reflect chanceFire="40" percentFire="50"/></vocation></vocations>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	vocs, warnings, err := datapack.LoadVocations(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("vocation load: error=%v warnings=%v", err, warnings)
	}
	roll := func(value int32) rollStep { return rs(0, 100, tools.DistroUniform, value) }
	for _, tc := range []struct {
		name       string
		rolls      []rollStep
		wantHealth int32
	}{
		{"first roll ties", []rollStep{roll(40)}, 300},
		{"second roll ties", []rollStep{roll(41), roll(40)}, 300},
		{"both rolls pass", []rollStep{roll(41), roll(100)}, 289},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
				bob.vocation = vocs.Get(4)
				check := expectRolls(t, g, tc.rolls...)
				damage := int32(21)
				block := bob.blockHit(&alice.Creature, enums.COMBAT_FIREDAMAGE, &damage, false, false, true)
				check()
				if block != enums.BLOCK_NONE || damage != 21 || alice.health != tc.wantHealth {
					t.Errorf("block=%v damage=%d attacker life=%d, expected %d", block, damage, alice.health, tc.wantHealth)
				}
			})
		})
	}
}

func TestOutfitAbsorbReflect(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		g.Outfits = syntheticOutfits(t, "none")
		bob.defaultOutfit.LookAddons = 0
		bob.updateOutfitAttributes()
		if !bob.outfitAttributes {
			t.Fatal("outfitAttributes: the outfit exists and addon matches")
		}
		params := NewCombatParams()
		params.Type = enums.COMBAT_FIREDAMAGE
		params.Impact = combatEffectNone
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rsAny(0, 100, tools.DistroUniform))
		g.CombatHealth(alice.id, bob.id, -20, -20, params)
		check()
		if bob.health != 291 || alice.health != 290 {
			t.Errorf("Bob %d (expected 291), Alice %d (expected 290)", bob.health, alice.health)
		}
		wantEvents(t, "Alice", only(since(cl["Alice"], markA), "square:", "health:", "text:", "effect:", "animated:"),
			[]string{"square:Bob:0", "health:Alice:290", "text:0x17:You lose 10 hitpoints.", "health:Alice:290",
				"effect:15@110,105,7", "animated:192:10",
				"health:Bob:291", "text:0x18:You deal 9 damage to Bob.", "health:Bob:291", "effect:15@112,105,7", "animated:192:9"})
		_ = markB
		g.Outfits = syntheticOutfits(t, "first")
		bob.health, alice.health = 300, 300
		bob.updateOutfitAttributes()
		if bob.outfitAttributes {
			t.Fatal("the 'first' does not match 0 addons requirement")
		}
		check = expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.CombatHealth(alice.id, bob.id, -20, -20, params)
		check()
		if bob.health != 290 || alice.health != 300 {
			t.Errorf("No attributes: Bob %d (expected 290), Alice %d", bob.health, alice.health)
		}
	})
}

func TestOutfitReflectTriesNextEntry(t *testing.T) {
	const xml = `<outfits>
		<outfit id="20"><list gender="1" lookType="128" addons="0" requirement="none">
			<reflect percentFire="30" chanceFire="70"/>
		</list></outfit>
		<outfit id="10"><list gender="1" lookType="128" addons="0" requirement="none">
			<absorb percentFire="10"/><reflect percentFire="50" chanceFire="40"/>
		</list></outfit>
	</outfits>`
	path := filepath.Join(t.TempDir(), "outfits.xml")
	if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	outfits, warnings, err := datapack.LoadOutfits(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("LoadOutfits: %v, warnings %v", err, warnings)
	}

	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		g.Outfits = outfits
		bob.defaultOutfit.LookAddons = 0
		bob.updateOutfitAttributes()
		if !bob.outfitAttributes {
			t.Fatal("expected attributes of Bob outfit")
		}

		params := NewCombatParams()
		params.Type = enums.COMBAT_FIREDAMAGE
		params.Impact = combatEffectNone
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 40), rs(1, 100, tools.DistroUniform, 69),
			rsAny(0, 100, tools.DistroUniform))
		g.CombatHealth(alice.id, bob.id, -20, -20, params)
		check()
		if alice.health != 294 || bob.health != 291 {
			t.Errorf("life after reflection and absorption: Alice %d (expected 294), Bob %d (expected 291)", alice.health, bob.health)
		}
	})
}

func TestMonsterElementalBlock(t *testing.T) {
	s, _ := combatScenario(t, "")
	s.must(func() {
		typ := &datapack.MonsterType{
			Name: "Rat", Health: 20, HealthMax: 20,
			Elements: map[enums.CombatType]int32{
				enums.COMBAT_FIREDAMAGE: 40, enums.COMBAT_ICEDAMAGE: -40, enums.COMBAT_ENERGYDAMAGE: 100,
			},
		}
		c := s.g.newMonster(typ)
		for _, tc := range []struct {
			kind   enums.CombatType
			damage int32
			block  enums.BlockType
		}{
			{enums.COMBAT_FIREDAMAGE, 6, enums.BLOCK_NONE},
			{enums.COMBAT_ICEDAMAGE, 13, enums.BLOCK_NONE},
			{enums.COMBAT_ENERGYDAMAGE, 0, enums.BLOCK_IMMUNITY},
			{enums.COMBAT_PHYSICALDAMAGE, 9, enums.BLOCK_NONE},
		} {
			damage := int32(9)
			if block := c.blockHit(nil, tc.kind, &damage, false, false, false); block != tc.block || damage != tc.damage {
				t.Errorf("Type %v: damage=%d block=%v, expected damage=%d block=%v", tc.kind, damage, block, tc.damage, tc.block)
			}
		}
	})
}

func TestPlayerDefenseAttackWindow(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		p.vocation.AttackSpeed = 1501
		p.vocation.FormulaMultipliers[datapack.MultiplierDefense] = 1
		const swordID = 2376
		typ := g.Items.Get(swordID)
		oldSpeed := typ.AttackSpeed
		defer func() { typ.AttackSpeed = oldSpeed }()
		typ.AttackSpeed = 1100
		s.scripts.weapons = map[uint16]*WeaponSpec{swordID: {Kind: WeaponMelee, ID: swordID}}
		sword := mustItem(t, g, swordID, 1)
		sword.Attributes().SetInt("defense", 10)
		sword.Attributes().SetInt("extradefense", 0)
		p.inventory[SLOT_RIGHT] = sword
		p.updateWeapon()
		if p.weapon != sword {
			t.Fatal("fixture: registered sword not active")
		}
		p.skills[enums.SKILL_SWORD][SKILL_LEVEL] = 50
		p.lastAttack = 10000
		p.fight = FIGHTMODE_DEFENSE
		check := func(label string, speed uint32) {
			t.Helper()
			mustEq(t, label+" attack speed", p.attackSpeed(), speed)
			clockAt(g, int64(p.lastAttack)+int64(speed)-1)
			mustEq(t, label+" before the deadline", p.combatDefense(), int32(13))
			clockAt(g, int64(p.lastAttack)+int64(speed))
			mustEq(t, label+" at the limit", p.combatDefense(), int32(26))
		}
		check("weapon XML", 1100)
		sword.Attributes().SetInt("attackspeed", 2200)
		check("instance attribute", 2200)
		sword.Attributes().SetInt("attackspeed", 0)
		check("zero attribute and one weapon", 1501)
		p.inventory[SLOT_LEFT] = mustItem(t, g, swordID, 1)
		check("zero attribute and two weapons", 750)
		p.fight = FIGHTMODE_BALANCED
		mustEq(t, "balance ignores the window", p.combatDefense(), int32(16))
		p.fight = FIGHTMODE_ATTACK
		mustEq(t, "attack ignores the timing window", p.combatDefense(), int32(13))
	})
}

func TestBlockHitAbsorbAndMagicDefense(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 2})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		params := NewCombatParams()
		params.Type = enums.COMBAT_FIREDAMAGE
		params.Impact = combatEffectNone
		bob.vocation.FormulaMultipliers[3] = 1.5
		check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.CombatHealth(alice.id, bob.id, -20, -20, params)
		check()
		if bob.health != 291 {
			t.Errorf("Magic defense: %d life, expected 291", bob.health)
		}
		bob.health = 300
		params.Type = enums.COMBAT_PHYSICALDAMAGE
		expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.CombatHealth(alice.id, bob.id, -20, -20, params)
		g.CombatRandom = nil
		if bob.health != 290 {
			t.Errorf("physical with magical defense: life %d, expected 290", bob.health)
		}
		armor := find(t, g, "armor that absorbs fire damage", func(it *items.ItemType) bool {
			return it.Abilities.Absorb(enums.COMBAT_FIREDAMAGE) > 0 && it.WieldPosition == uint16(enums.SLOT_ARMOR)
		})
		pct := int32(g.Items.Get(int32(armor)).Abilities.Absorb(enums.COMBAT_FIREDAMAGE))
		equip(t, g, bob, SLOT_ARMOR, armor, 0)
		bob.vocation.FormulaMultipliers[3] = 1
		bob.health = 300
		params.Type = enums.COMBAT_FIREDAMAGE
		expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.CombatHealth(alice.id, bob.id, -20, -20, params)
		g.CombatRandom = nil
		blocked := (20*pct + 99) / 100
		if want := 300 - (20-blocked)/2; bob.health != want {
			t.Errorf("%d %% absorption: %d life, expected %d", pct, bob.health, want)
		}
		_ = cl
	})
}

func TestBlockHitDefenseUsesChargeBeforeArmor(t *testing.T) {
	g := NewGame(nil, nil)
	clockAt(g, 10_000)
	defense := rs(5, 10, tools.DistroUniform, 5)
	armor := rs(5, 9, tools.DistroUniform, 5)
	for _, tc := range []struct {
		name        string
		immunities  int32
		charges     uint8
		damage      int32
		rolls       []rollStep
		wantDamage  int32
		wantCharges uint8
		wantBlock   enums.BlockType
	}{
		{"immunity keeps the charge", int32(enums.COMBAT_PHYSICALDAMAGE), 1, 8, nil, 0, 1, enums.BLOCK_IMMUNITY},
		{"full defense skips armor", 0, 1, 5, []rollStep{defense}, 0, 0, enums.BLOCK_DEFENSE},
		{"armor finishes a partial block", 0, 1, 9, []rollStep{defense, armor}, 0, 0, enums.BLOCK_ARMOR},
		{"armor still rolls without a charge", 0, 0, 9, []rollStep{armor}, 4, 0, enums.BLOCK_NONE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := g.newMonster(&datapack.MonsterType{Defense: 10, Armor: 10, DamageImmunities: tc.immunities})
			target.blockCount = tc.charges
			damage := tc.damage
			check := expectRolls(t, g, tc.rolls...)
			block := target.blockHit(nil, enums.COMBAT_PHYSICALDAMAGE, &damage, true, true, false)
			check()
			mustEq(t, "block", block, tc.wantBlock)
			mustEq(t, "remaining damage", damage, tc.wantDamage)
			mustEq(t, "defense charges", target.blockCount, tc.wantCharges)
		})
	}
}
