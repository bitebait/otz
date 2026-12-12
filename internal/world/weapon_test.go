// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestWeaponRequirementsUnsignedAtUse(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		target := &s.pl("Bob").Creature
		p.level, p.magLevel, p.mana, p.vocationID = 7, 3, 10, 1
		for _, tc := range []struct {
			name         string
			level, magic int32
			unproperly   bool
			ignore       bool
			want         int32
		}{
			{name: "exact stock level", level: 7, want: 100},
			{name: "exact magic level", level: 7, magic: 3, want: 100},
			{name: "negative level", level: -1, unproperly: true, want: 50},
			{name: "negative magic level", level: 7, magic: -1, unproperly: true, want: 50},
			{name: "both requirements are negative", level: -1, magic: -1, unproperly: true, want: 25},
			{name: "a negative level refuses", level: -1},
			{name: "rejects negative magic level", level: 7, magic: -1},
			{name: "ignores requirements", level: -1, magic: -1, ignore: true, want: 100},
		} {
			w := wandSpec(g, 2190, tc.level, 2, 8, 18)
			w.MagLevel, w.WieldUnproperly = tc.magic, tc.unproperly
			w.Vocations = map[int32]bool{1: true, 5: true}
			p.group = nil
			if tc.ignore {
				p.group = &datapack.Group{Flags: flagBits(enums.PlayerFlag_IgnoreEquipCheck)}
			}
			if mod := g.playerWeaponCheck(p, w, target); mod != tc.want {
				t.Errorf("%s: modifier=%d, expected=%d", tc.name, mod, tc.want)
			}
		}
	})
}

func TestLethalWeaponReflection(t *testing.T) {
	catalog := houseDoorCatalog(t, `<item id="2376"><attribute key="attack" value="50"/></item>
		<item id="2512"><attribute key="reflectpercentphysical" value="100"/>
		<attribute key="reflectchancephysical" value="100"/></item>`)
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, attacker, target := s.g, s.pl("Alice"), s.pl("Bob")
		g.Items = catalog
		g.CombatRandom = func(_, hi int32, _ tools.Distribution) int32 { return hi }
		attacker.health = 1
		item := equip(t, g, attacker, SLOT_RIGHT, 2376, 0)
		shield := mustItem(t, g, 2512, 1)
		target.inventory[SLOT_LEFT] = shield
		shield.setParentPlayer(target)
		spec := meleeSpec(item.ID, enums.COMBAT_FIREDAMAGE, 20)
		spec.Params.BlockedByArmor, spec.Params.BlockedByShield = false, false
		wantHealth := target.health + g.weaponDamage(attacker, spec, &target.Creature, item, false)/2
		if !g.useWeapon(attacker, spec, item, &target.Creature) {
			t.Error("main weapon attack was rejected")
			return
		}
		if attacker.health != 0 || attacker.IsRemoved() {
			t.Errorf("reflected hit left attacker at %d health, removed=%t", attacker.health, attacker.IsRemoved())
		}
		if target.health != wantHealth {
			t.Errorf("target health %d, want %d after the physical hit alone", target.health, wantHealth)
		}
	})
}

func TestPlayerWeapon(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		mustEq(t, "no weapon", p.Weapon(false), (*Item)(nil))
		s.scripts.weapons = map[uint16]*WeaponSpec{2456: distSpec(g, 2456), 2544: distSpec(g, 2544)}
		bow := equip(t, g, p, SLOT_LEFT, 2456, 0)
		mustEq(t, "bow without ammunition", p.Weapon(false), (*Item)(nil))
		mustEq(t, "ignore ammunition", p.Weapon(true), bow)
		arrow := equip(t, g, p, SLOT_AMMO, 2544, 5)
		p.shootRange = 1
		mustEq(t, "weapon via ammunition", p.Weapon(false), arrow)
		mustEq(t, "bow range", p.shootRange, g.Items.Get(2456).ShootRange)
	})
}

type meleeDamageCaptureHooks struct {
	*recScripts
	onUse  func(*Player, *Creature)
	combat int
}

func (h *meleeDamageCaptureHooks) OnUseWeapon(p *Player, _ *WeaponSpec, target *Creature, _ position.Position) {
	if h.onUse != nil {
		h.onUse(p, target)
	}
}

func (h *meleeDamageCaptureHooks) OnCombat(_, _ *Creature) bool {
	h.combat++
	return false
}

func TestElementalFollowup(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(*Game, *Player, *Creature, *Item)
		want int
	}{
		{"active attacker target and weapon", nil, 1},
		{"target killed", func(_ *Game, _ *Player, target *Creature, _ *Item) { target.changeHealth(-target.health) }, 0},
		{"target removed", func(g *Game, _ *Player, target *Creature, _ *Item) { g.RemoveCreature(target) }, 0},
		{"attacker removed", func(g *Game, p *Player, _ *Creature, _ *Item) { g.RemoveCreature(&p.Creature) }, 0},
		{"weapon removed", func(g *Game, _ *Player, _ *Creature, weapon *Item) { g.RemoveItem(weapon, -1) }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
			s.must(func() {
				g, p, target := s.g, s.pl("Alice"), &s.pl("Bob").Creature
				hooks := &meleeDamageCaptureHooks{recScripts: s.scripts}
				g.Scripts = hooks
				spec := meleeSpec(2376, enums.COMBAT_FIREDAMAGE, 4)
				spec.Scripted = true
				item := equip(t, g, p, SLOT_RIGHT, spec.ID, 0)
				if tc.stop != nil {
					hooks.onUse = func(p *Player, target *Creature) { tc.stop(g, p, target, item) }
				}
				if !g.useWeapon(p, spec, item, target) {
					t.Fatal("main weapon attack was rejected")
				}
				if hooks.combat != tc.want {
					t.Errorf("elemental combat callbacks: %d, want %d", hooks.combat, tc.want)
				}
			})
		})
	}
}

// The wand formula multiplies in float32 before converting the out-of-range result.
func TestWandDamageOverflowIsIntMin(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		alice := s.pl("Alice")
		alice.vocation.FormulaMultipliers[datapack.MultiplierWand] = 4
		w := &WeaponSpec{Kind: WeaponWand, MaxChange: 1 << 30, MinChange: 1 << 30}
		if got := s.g.weaponDamage(alice, w, nil, nil, true); got != math.MinInt32 { // Negating INT_MIN wraps to itself.
			t.Errorf("Wand: %d, expected INT_MIN", got)
		}
	})
}

// glibc computes 64^1.5 as 512. Go's math.Pow result falls just below it before flooring.
func TestCriticalHitPowerCalculationMatchesGlibc(t *testing.T) {
	if math.Pow(64, 1.5) == 512 {
		t.Fatal("the case stopped discriminating math.Pow from PowGlibc")
	}
	if got := tools.PowGlibc(64, 1.5); got != 512 {
		t.Fatalf("PowGlibc(64, 1.5) = %v", got)
	}
	s, _ := combatScenario(t, "criticalHitChance = 100\ncriticalHitMultiplier = 1.5\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		alice.vocation.FormulaMultipliers[datapack.MultiplierMelee] = 1
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1))
		if got := g.criticalMax(alice, 64, datapack.MultiplierMelee); got != 512 {
			t.Errorf("criticalMax (64)=%v, expected 512 exact", got)
		}
		check()
		var level uint32
		var base int32
	search:
		for l := uint32(1); l <= 200; l++ {
			for a := int32(1); a <= 400; a++ {
				if maxWeaponDamage(l, alice.skillLevel(enums.SKILL_FIST), a, alice.attackFactor()) == 64 {
					level, base = l, a
					break search
				}
			}
		}
		if level == 0 {
			t.Skip("no level and attack combination gives maxWeaponDamage 64")
		}
		alice.level = level
		g.Config = testConfig(t, fmt.Sprintf("criticalHitChance = 100\ncriticalHitMultiplier = 1.5\nfistBaseAttack = %d\n", base))
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rs(0, 512, tools.DistroNormal, 0))
		g.useFist(alice, &bob.Creature)
		check()
	})
}

func TestWeaponSignedRange(t *testing.T) {
	requireReference(t)
	data := `<items>
		<item id="2389"><attribute key="weaponType" value="distance"/><attribute key="range" value="-1"/></item>
		<item id="2456"><attribute key="weaponType" value="distance"/><attribute key="ammoType" value="arrow"/><attribute key="range" value="-1"/></item>
		<item id="2544"><attribute key="weaponType" value="ammunition"/><attribute key="ammoType" value="arrow"/></item>
		<item id="8849"><attribute key="weaponType" value="distance"/><attribute key="ammoType" value="bolt"/><attribute key="range" value="5"/></item>
	</items>`
	xml := filepath.Join(t.TempDir(), "items.xml")
	if err := os.WriteFile(xml, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, _, err := items.Load(filepath.Join(dataRoot, "items", "items.otb"), xml, items.Options{RandomizationPath: filepath.Join(dataRoot, "items", "randomization.xml")})
	if err != nil {
		t.Fatal(err)
	}
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		g.Items = catalog
		from := s.tile(200, 200, 7, s.ids.ground)
		p := &Player{}
		p.Creature.g, p.Creature.tile = g, from
		ammo := mustItem(t, g, 2544, 1)
		p.inventory[SLOT_AMMO] = ammo
		s.scripts.weapons = map[uint16]*WeaponSpec{2544: distSpec(g, 2544)}
		for _, tc := range []struct {
			name       string
			weapon     uint16
			withAmmo   bool
			registered bool
			rangeAt5   int32
		}{
			{"throwing weapon", 2389, false, true, 0},
			{"ammunition delegates to the bow", 2456, true, true, 0},
			{"ammunition uses the stored range", 2456, true, false, 0},
			{"positive range", 8849, false, true, 100},
		} {
			weapon := mustItem(t, g, tc.weapon, 1)
			spec := distSpec(g, tc.weapon)
			p.inventory[SLOT_LEFT] = weapon
			if tc.registered {
				s.scripts.weapons[tc.weapon] = spec
			} else {
				delete(s.scripts.weapons, tc.weapon)
			}
			if tc.withAmmo {
				if got := p.getWeapon(false); got != ammo || int32(p.shootRange) != -1 {
					t.Errorf("%s: selection of ammunition=%v, range=%d", tc.name, got, int32(p.shootRange))
					return
				}
				spec = s.scripts.weapons[2544]
			}
			for _, edge := range []struct {
				x    uint16
				want int32
			}{{205, tc.rangeAt5}, {206, 0}} {
				target := &Creature{tile: s.tile(edge.x, 200, 7, s.ids.ground)}
				if got := g.playerWeaponCheck(p, spec, target); got != edge.want {
					t.Errorf("%s in X=%d: %d modifier, expected %d", tc.name, edge.x, got, edge.want)
				}
			}
		}
	})
}

func TestDistanceWeaponShowpos(t *testing.T) {
	const wield = "\nIt can only be wielded properly by players of level "
	g := &Game{}
	bolter := items.ItemType{Name: "chain bolter", Article: "a", WeaponType: enums.WEAPON_DIST,
		AmmoType: enums.AMMO_BOLT, Attack: 8, ShootRange: 3, HitChance: -1, WieldInfo: 1, MinReqLevel: 60}
	bow := items.ItemType{Name: "elethriel's elemental bow", Article: "a", WeaponType: enums.WEAPON_DIST,
		AmmoType: enums.AMMO_ARROW, Attack: 7, ShootRange: 4, HitChance: -1, WieldInfo: 1, MinReqLevel: 70}
	for _, tc := range []struct {
		name, weapon, suffix string
		base                 items.ItemType
		edit                 func(*items.ItemType)
	}{
		{"bolter", "a chain bolter (Range:3, Atk +8).", "+60 or higher.", bolter, nil},
		{"bow", "a elethriel's elemental bow (Range:4, Atk +7).", "+70 or higher.", bow, nil},
		{"extra", "a chain bolter (Range:3, Atk +8 +1).", "60 or higher.", bolter, func(it *items.ItemType) { it.ExtraAttack = 1 }},
		{"hit", "a chain bolter (Range:3, Atk +8, Hit% +0).", "60 or higher.", bolter, func(it *items.ItemType) { it.HitChance = 0 }},
		{"speed", "a chain bolter (Range:3, Atk +8, speed +1).", "60 or higher.", bolter, func(it *items.ItemType) { it.Abilities.Speed = 2 }},
		{"no attack", "a chain bolter (Range:3).", "60 or higher.", bolter, func(it *items.ItemType) { it.Attack = 0 }},
		{"charges and magic level", "a chain bolter (Range:3, Atk +8) that has +3 charges left.",
			"+60 or higher and magic level +5 or higher.", bolter, func(it *items.ItemType) {
				it.WieldInfo, it.MinReqMagicLevel, it.ShowCharges = 3, 5, true
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			itemType := tc.base
			if tc.edit != nil {
				tc.edit(&itemType)
			}
			if got, want := g.itemDescription(&itemType, 2, nil, 3, true), tc.weapon+wield+tc.suffix; got != want {
				t.Errorf("Description=%q, expected %q", got, want)
			}
		})
	}
}

func TestWeaponSoulCostHasNoFloor(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		alice.group.Flags |= 1 << enums.PlayerFlag_NotGainSkill
		alice.soul = 2
		alice.setVarStats(enums.STAT_SOUL, 10)
		w := &WeaponSpec{Kind: WeaponWand, Soul: 7, Enabled: true}
		mark := len(cl["Alice"].events())
		g.onUsedWeapon(alice, w, nil)
		if alice.soul != -5 {
			t.Errorf("soul base after gun: %d, expected -5 (no floor)", alice.soul)
		}
		if n := len(only(since(cl["Alice"], mark), "stats")); n != 1 {
			t.Errorf("Gun 0xA0: %d, expected 1", n)
		}
	})
}

func TestWeaponSword(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		s.scripts.weapons = map[uint16]*WeaponSpec{2376: meleeSpec(2376, enums.COMBAT_NONE, 0)}
		equip(t, g, alice, SLOT_RIGHT, 2376, 0)
		if alice.weapon == nil || alice.weapon.ID != 2376 {
			t.Fatal("updateWeapon did not choose the registered sword")
		}
		setSkill(alice, enums.SKILL_SWORD, 10)
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rsAny(1, 100, tools.DistroUniform), rs(0, 22, tools.DistroNormal, 20), rsAny(0, 100, tools.DistroUniform))
		strike(g, alice, bob)
		check()
		if bob.health != 290 {
			t.Errorf("Bob %d life, expected 290", bob.health)
		}
		wantEvents(t, "target", only(since(cl["Bob"], markB), "square:", "health:", "stats", "text:", "addtile:", "effect:", "animated:"),
			[]string{"square:Alice:0", "health:Bob:290", "stats", "stats", "text:0x17:You lose 10 hitpoints due to an attack by Alice.", "health:Bob:290",
				fmt.Sprintf("addtile:%d@111,105,7#1", enums.ITEM_SMALLSPLASH), "effect:0@111,105,7", "animated:180:10"})
		wantEvents(t, "attacker", only(since(cl["Alice"], markA), "text:", "shoot:", "skills"),
			[]string{"text:0x18:You deal 10 damage to Bob.", "skills"})
		if alice.skills[enums.SKILL_SWORD][SKILL_TRIES] != 3 || alice.skills[enums.SKILL_SWORD][SKILL_PERCENT] != 6 {
			t.Errorf("Sword tries %d, %d %%; expected 3, 6 %%", alice.skills[enums.SKILL_SWORD][SKILL_TRIES], alice.skills[enums.SKILL_SWORD][SKILL_PERCENT])
		}
		if alice.lastAttack != 10000 {
			t.Errorf("lastAttack %d", alice.lastAttack)
		}
	})
}

func TestWeaponBowAndArrows(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		s.scripts.weapons = map[uint16]*WeaponSpec{2544: distSpec(g, 2544)}
		equip(t, g, alice, SLOT_LEFT, 2456, 0)
		arrows := equip(t, g, alice, SLOT_AMMO, 2544, 5)
		setSkill(alice, enums.SKILL_DIST, 10)
		if alice.getWeapon(false) != arrows || alice.shootRange != g.Items.Get(2456).ShootRange {
			t.Fatalf("getWeapon must return the arrow and record the range of the bow: %v %d", alice.getWeapon(false), alice.shootRange)
		}
		if alice.weapon != nil {
			t.Fatal("The bow with ammunition does not enter getWeapons: the weapon member is null")
		}
		cl["Alice"].verbose = true
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rsAny(1, 100, tools.DistroUniform),
			rs(2, 36, tools.DistroNormal, 30), rsAny(0, 100, tools.DistroUniform))
		strike(g, alice, bob)
		check()
		if bob.health != 285 {
			t.Errorf("Bob %d life, expected 285", bob.health)
		}
		wantEvents(t, "target", only(since(cl["Bob"], markB), "square:", "health:", "stats", "text:", "addtile:", "effect:", "animated:", "shoot:"),
			[]string{"square:Alice:0", "health:Bob:285", "stats", "stats", "text:0x17:You lose 15 hitpoints due to an attack by Alice.", "health:Bob:285",
				fmt.Sprintf("addtile:%d@112,105,7#1", enums.ITEM_SMALLSPLASH), "effect:0@112,105,7", "animated:180:15", "shoot:2@110,105,7>112,105,7"})
		wantEvents(t, "attacker", only(since(cl["Alice"], markA), "shoot:", "stats", "updinv:", "skills", "text:"),
			[]string{"text:0x18:You deal 15 damage to Bob.", "shoot:2@110,105,7>112,105,7", "stats", "updinv:10:2544:4", "stats", "skills"})
		if arrows.ItemCount() != 4 || alice.skills[enums.SKILL_DIST][SKILL_TRIES] != 6 {
			t.Errorf("arrows %d, skill tries %d", arrows.ItemCount(), alice.skills[enums.SKILL_DIST][SKILL_TRIES])
		}
		arrows.SetItemCount(1)
		now += 5000
		mark := len(cl["Alice"].events())
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rsAny(1, 100, tools.DistroUniform),
			rs(2, 36, tools.DistroNormal, 30), rsAny(0, 100, tools.DistroUniform))
		strike(g, alice, bob)
		check()
		wantEvents(t, "last arrow", only(since(cl["Alice"], mark), "stats", "updinv:", "reminv:"), []string{"reminv:10", "stats"})
		if alice.inventory[SLOT_AMMO] != nil || bob.health != 270 {
			t.Errorf("%v ammunition slot, %d life (expected 270)", alice.inventory[SLOT_AMMO], bob.health)
		}
		now += 5000
		check = expectRolls(t, g)
		strike(g, alice, bob)
		check()
		if bob.health != 270 {
			t.Error("the fist out of reach hit")
		}
	})
}

func TestWeaponMissAdjacentAndShuffle(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(111, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		s.scripts.weapons = map[uint16]*WeaponSpec{2544: distSpec(g, 2544)}
		equip(t, g, alice, SLOT_LEFT, 2456, 0)
		arrows := equip(t, g, alice, SLOT_AMMO, 2544, 5)
		setSkill(alice, enums.SKILL_DIST, 10)
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 100))
		strike(g, alice, bob)
		check()
		if bob.health != 300 {
			t.Errorf("The error took life: %d", bob.health)
		}
		wantEvents(t, "target", only(since(cl["Bob"], markB), "effect:", "shoot:", "square:"), []string{"shoot:2@110,105,7>111,105,7", "effect:2@111,105,7"})
		if arrows.ItemCount() != 4 || alice.skills[enums.SKILL_DIST][SKILL_TRIES] != 0 || len(only(since(cl["Alice"], markA), "skills")) != 0 {
			t.Errorf("%d arrows, %d attempts: the error in the first hit does not advance skill", arrows.ItemCount(), alice.skills[enums.SKILL_DIST][SKILL_TRIES])
		}
		// A nonadjacent miss shuffles offsets and picks the first tile with ground.
		bob.tile.removeCreature(&bob.Creature)
		g.Map.TileAt(pos(113, 105, 7)).addCreature(&bob.Creature)
		bob.tile = g.Map.TileAt(pos(113, 105, 7))
		now += 5000
		g.ShuffleRandom = func(n int) []int { return []int{8, 0, 1, 2, 3, 4, 5, 6, 7} }
		mark := len(cl["Bob"].events())
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 50))
		strike(g, alice, bob)
		check()
		wantEvents(t, "distance error", only(since(cl["Bob"], mark), "shoot:", "effect:"), []string{"shoot:2@110,105,7>114,106,7", "effect:2@114,106,7"})
	})
}

func TestWeaponWand(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(113, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		alice.mana, alice.manaMax = 50, 100
		s.scripts.weapons = map[uint16]*WeaponSpec{2190: wandSpec(g, 2190, 7, 2, 8, 18)}
		equip(t, g, alice, SLOT_LEFT, 2190, 0)
		cl["Alice"].verbose = true
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rs(-8, -18, tools.DistroNormal, -12), rsAny(0, 100, tools.DistroUniform))
		strike(g, alice, bob)
		check()
		if bob.health != 294 {
			t.Errorf("Bob %d life, expected 294", bob.health)
		}
		wantEvents(t, "target", only(since(cl["Bob"], markB), "effect:", "animated:", "shoot:"),
			[]string{"effect:11@113,105,7", "animated:154:6", "shoot:4@110,105,7>113,105,7"})
		if alice.mana != 48 || alice.manaSpent != 6 {
			t.Errorf("mana %d, manaSpent %d; expected 48 and 6", alice.mana, alice.manaSpent)
		}
		if len(only(since(cl["Alice"], markA), "skills")) != 0 {
			t.Error("The wand doesn't advance skill")
		}
		now += 5000
		bob.tile.removeCreature(&bob.Creature)
		g.Map.TileAt(pos(114, 105, 7)).addCreature(&bob.Creature)
		bob.tile = g.Map.TileAt(pos(114, 105, 7))
		check = expectRolls(t, g)
		strike(g, alice, bob)
		check()
		bob.tile.removeCreature(&bob.Creature)
		g.Map.TileAt(pos(113, 105, 7)).addCreature(&bob.Creature)
		bob.tile = g.Map.TileAt(pos(113, 105, 7))
		alice.level = 6
		now += 5000
		check = expectRolls(t, g)
		strike(g, alice, bob)
		check()
		if alice.mana != 48 || bob.health != 294 {
			t.Errorf("hit refused to move in Mana %d or %d life", alice.mana, bob.health)
		}
	})
}

func TestWeaponCharges(t *testing.T) {
	for _, charges := range []uint16{1, 2} {
		s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
		s.do(func() {
			g := s.g
			g.Now = func() int64 { return 10000 }
			alice, bob := s.pl("Alice"), s.pl("Bob")
			s.scripts.weapons = map[uint16]*WeaponSpec{7869: meleeSpec(7869, enums.COMBAT_ENERGYDAMAGE, 4)}
			sword := equip(t, g, alice, SLOT_RIGHT, 7869, 0)
			sword.SetCharges(charges)
			setSkill(alice, enums.SKILL_SWORD, 10)
			cl["Alice"].verbose = true
			markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
			check := expectRolls(t, g,
				rsAny(1, 100, tools.DistroUniform), rs(0, 30, tools.DistroNormal, 20), rsAny(0, 100, tools.DistroUniform),
				rsAny(1, 100, tools.DistroUniform), rs(0, 9, tools.DistroNormal, 6), rsAny(0, 100, tools.DistroUniform))
			strike(g, alice, bob)
			check()
			if bob.health != 287 {
				t.Errorf("%d loads: %d life, expected 287 (Physical −10, −3 energy)", charges, bob.health)
			}
			wantEvents(t, "damage", only(since(cl["Bob"], markB), "animated:"), []string{"animated:180:10", "animated:154:3"})
			wantID := "2383"
			if charges == 2 {
				wantID = "7869"
			}
			wantEvents(t, "consumption between hits", only(since(cl["Alice"], markA), "stats", "updinv:", "skills", "text:"),
				[]string{"text:0x18:You deal 10 damage to Bob.", "stats", "updinv:5:" + wantID + ":1", "stats", "skills",
					"text:0x18:You deal 3 damage to Bob."})
			if charges == 1 && (sword.ID != 2383 || alice.skills[enums.SKILL_SWORD][SKILL_TRIES] != 3) {
				t.Errorf("sword ID %d, skill tries %d", sword.ID, alice.skills[enums.SKILL_SWORD][SKILL_TRIES])
			}
		})
	}
}

func TestWeaponSkillFormulaAndScript(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		burst := distSpec(g, 2546)
		burst.Scripted = true
		s.scripts.weapons = map[uint16]*WeaponSpec{2546: burst}
		equip(t, g, alice, SLOT_LEFT, 2456, 0)
		arrows := equip(t, g, alice, SLOT_AMMO, 2546, 5)
		setSkill(alice, enums.SKILL_DIST, 10)
		formula := &Combat{Params: NewCombatParams(), Formula: CombatFormula{Type: FORMULA_SKILL, MinA: 1, MaxA: 1}}
		check := expectRolls(t, g, rsAny(1, 100, tools.DistroUniform))
		min, max, ok := g.getMinMaxValues(formula, &alice.Creature, nil)
		check()
		if !ok || min != 0 || max != -40 {
			t.Errorf("getMinMaxValues=%d, %d, %v; expected 0, -40", min, max, ok)
		}
		if arrows.ItemCount() != 5 {
			t.Errorf("The formula does not consume ammunition: %d", arrows.ItemCount())
		}
		cl["Alice"].verbose = true
		mark := len(cl["Alice"].events())
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1))
		strike(g, alice, bob)
		check()
		if got := s.scripts.useWeapons; len(got) != 1 || got[0] != "alvo:Bob" {
			t.Errorf("OnUseWeapon: %v", got)
		}
		if bob.health != 300 || arrows.ItemCount() != 4 {
			t.Errorf("%d life (the script causes damage), %d arrows", bob.health, arrows.ItemCount())
		}
		_ = mark
		burst.HitChance = 5
		now += 5000
		s.scripts.useWeapons = nil
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 90))
		g.ShuffleRandom = func(int) []int { return []int{4, 0, 1, 2, 3, 5, 6, 7, 8} }
		strike(g, alice, bob)
		check()
		if got := s.scripts.useWeapons; len(got) != 1 || got[0] != "pos:112,105,7" {
			t.Errorf("OnUseWeapon in error: %v", got)
		}
		if arrows.ItemCount() != 3 {
			t.Errorf("%d arrows, expected 3", arrows.ItemCount())
		}
	})
}

func TestDistanceChanceTable(t *testing.T) {
	cases := []struct {
		max   int32
		dist  int32
		skill uint32
		want  int32
		ok    bool
	}{
		{75, 1, 10, 11, true}, {75, 2, 10, 32, true}, {75, 7, 200, 74, true}, {75, 8, 10, 0, false},
		{90, 1, 10, 13, true}, {90, 2, 10, 32, true}, {90, 6, 10, 10, true}, {90, 6, 500, 90, true},
		{100, 1, 10, 14, true}, {100, 6, 2, -2, true}, // Unsigned subtraction wraps before conversion to int32.
		{100, 6, 87, 100, true}, {100, 0, 10, 0, false}, {60, 3, 10, 60, true},
	}
	for _, c := range cases {
		got, ok := distanceChance(c.max, c.dist, c.skill)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("distanceChance (%d, %d, %d)=%d, %v; expected %d, %v", c.max, c.dist, c.skill, got, ok, c.want, c.ok)
		}
	}
}

func TestWeaponRescheduledSwing(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(111, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		s.scripts.weapons = map[uint16]*WeaponSpec{2544: distSpec(g, 2544)}
		equip(t, g, alice, SLOT_LEFT, 2456, 0)
		equip(t, g, alice, SLOT_AMMO, 2544, 5)
		alice.nextAction = now + 700
		check := expectRolls(t, g)
		strike(g, alice, bob)
		check()
		if bob.health != 300 || alice.actionTask == 0 || alice.nextActionTime() != 700 {
			t.Errorf("hit rescheduled: %d life, %d task, wait %d", bob.health, alice.actionTask, alice.nextActionTime())
		}
		alice.setNextActionTask(0)
		if alice.actionTask != 0 {
			t.Error("setNextActionTask (0) must cancel the task")
		}
	})
}

func TestWeaponBreakChanceMoveBack(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob, arrows := bowFixture(t, s, enums.AMMOACTION_MOVEBACK, 20)
		cl["Alice"].verbose = true
		mark := len(cl["Alice"].events())
		check := expectRolls(t, g, hitRolls(rs(1, 100, tools.DistroUniform, 10))...)
		strike(g, alice, bob)
		check()
		if arrows.ItemCount() != 4 {
			t.Errorf("Broken arrow: %d, expected 4", arrows.ItemCount())
		}
		wantEvents(t, "arrow break", only(since(cl["Alice"], mark), "stats", "updinv:", "addtile:2544"), []string{"stats", "updinv:10:2544:4", "stats"})
		// MOVEBACK preserves ammo and emits no inventory updates when the arrow survives.
		now += 5000
		mark = len(cl["Alice"].events())
		check = expectRolls(t, g, hitRolls(rs(1, 100, tools.DistroUniform, 50))...)
		strike(g, alice, bob)
		check()
		if arrows.ItemCount() != 4 || len(only(since(cl["Alice"], mark), "updinv:", "reminv:", "addtile:2544")) != 0 {
			t.Errorf("unbreakable: %d arrows, %v events", arrows.ItemCount(), since(cl["Alice"], mark))
		}
		bow := s.scripts.weapons[2544]
		bow.BreakChance = 0
		now += 5000
		check = expectRolls(t, g, hitRolls()...)
		strike(g, alice, bob)
		check()
	})
}

func TestWeaponAmmoMove(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		alice, bob, arrows := bowFixture(t, s, enums.AMMOACTION_MOVE, 0)
		cl["Alice"].verbose = true
		mark := len(cl["Alice"].events())
		check := expectRolls(t, g, hitRolls()...)
		strike(g, alice, bob)
		check()
		var moved *Item
		for _, it := range append(append([]*Item(nil), bob.tile.TopItems()...), bob.tile.DownItems()...) {
			if it.ID == 2544 {
				moved = it
			}
		}
		if moved == nil || moved.ItemCount() != 1 || moved == arrows {
			t.Fatalf("The arrow moved is not on the target's tile: %v", moved)
		}
		wantEvents(t, "move", only(since(cl["Alice"], mark), "stats", "updinv:", "reminv:", "addtile:2544", "skills"),
			[]string{"updinv:10:2544:4", fmt.Sprintf("addtile:2544@112,105,7#%d", bob.tile.clientIndexOfItem(moved, alice)), "stats", "skills"})
		if arrows.ItemCount() != 4 {
			t.Errorf("the stack kept %d arrows, expected 4", arrows.ItemCount())
		}
		// The last arrow leaves the slot and joins the existing ground stack.
		arrows.SetItemCount(1)
		g.Now = func() int64 { return 20000 }
		mark = len(cl["Alice"].events())
		check = expectRolls(t, g, hitRolls()...)
		strike(g, alice, bob)
		check()
		if !arrows.IsRemoved() || alice.inventory[SLOT_AMMO] != nil {
			t.Error("1 stack should have come out of the slot")
		}
		if moved.ItemCount() != 2 {
			t.Errorf("the tile stack should have 2 arrows: %d", moved.ItemCount())
		}
		wantEvents(t, "last", only(since(cl["Alice"], mark), "stats", "updinv:", "reminv:", "addtile:2544", "updtile:2544"),
			[]string{"reminv:10", fmt.Sprintf("updtile:2544@112,105,7#%d:2", bob.tile.clientIndexOfItem(moved, alice)), "stats"})
	})
}

func TestWeaponItemAttributesOverrideType(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(113, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob, arrows := bowFixture(t, s, enums.AMMOACTION_REMOVECOUNT, 0)
		bow := alice.inventory[SLOT_LEFT]
		// With an unregistered bow, the arrow uses the bow's shootrange attribute.
		bow.Attributes().SetInt("shootrange", 2)
		if alice.getWeapon(false) != arrows || alice.shootRange != 2 {
			t.Fatalf("shootRange=%d, expected 2 (item attribute)", alice.shootRange)
		}
		check := expectRolls(t, g)
		strike(g, alice, bob)
		check()
		if arrows.ItemCount() != 5 || bob.health != 300 {
			t.Error("target out of reach of the attribute was reached")
		}
		bow.Attributes().SetInt("shootrange", 5)
		alice.getWeapon(false)
		if alice.shootRange != 5 {
			t.Errorf("shootRange=%d, expected 5", alice.shootRange)
		}
		// A registered bow uses the type's range and adds the item's hitchance to the arrow chance.
		s.scripts.weapons[2456] = distSpec(g, 2456)
		bow.Attributes().SetInt("hitchance", 15)
		now += 5000
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 36))
		g.ShuffleRandom = func(int) []int { return []int{4, 0, 1, 2, 3, 5, 6, 7, 8} }
		mark := len(cl["Bob"].events())
		strike(g, alice, bob)
		check()
		if bob.health != 300 || len(only(since(cl["Bob"], mark), "effect:2@")) != 1 {
			t.Errorf("36 > 35 should miss: %d, %v", bob.health, since(cl["Bob"], mark))
		}
		now += 5000
		check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 35), rsAny(1, 100, tools.DistroUniform), rsAny(2, 36, tools.DistroNormal), rsAny(0, 100, tools.DistroUniform))
		strike(g, alice, bob)
		check()
		if bob.health == 300 {
			t.Error("35 is not greater than 35: it should hit")
		}
	})
}

func TestMeleeDamageTruncatesScaledCeiling(t *testing.T) {
	s, _ := formulaScenario(t, "criticalHitChance = 0", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		clockAt(g, 10_000)
		p.level, p.fight = 20, FIGHTMODE_ATTACK
		setSkill(p, enums.SKILL_SWORD, 10)
		p.vocation.FormulaMultipliers[datapack.MultiplierMelee] = 0.95
		sword := equip(t, g, p, SLOT_RIGHT, 2376, 0)
		sword.attrs.SetInt("attack", 20)
		spec := meleeSpec(sword.ID, enums.COMBAT_NONE, 0)
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 100), rs(0, 28, tools.DistroNormal, 28))
		damage := g.weaponDamage(p, spec, nil, sword, false)
		check()
		mustEq(t, "damage at the upper roll bound", damage, -28)
	})
}
