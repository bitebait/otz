// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func meleeSpec(id uint16, elem enums.CombatType, elemDamage int32) *WeaponSpec {
	return &WeaponSpec{Kind: WeaponMelee, ID: id, Enabled: true, Swing: true, Params: NewWeaponParams(WeaponMelee), ElementType: elem, ElementDamage: elemDamage}
}

func distSpec(g *Game, id uint16) *WeaponSpec {
	it := g.Items.Get(int32(id))
	w := &WeaponSpec{Kind: WeaponDistance, ID: id, Enabled: true, HitChance: -1, Params: NewWeaponParams(WeaponDistance), AmmoAction: it.AmmoAction}
	if it.AmmoType != enums.AMMO_NONE {
		w.MaxHitChance = 90
	} else {
		w.MaxHitChance = 75
	}
	if it.HitChance > 0 {
		w.HitChance = it.HitChance
	}
	if it.MaxHitChance > 0 {
		w.MaxHitChance = it.MaxHitChance
	}
	if it.BreakChance > 0 {
		w.BreakChance = it.BreakChance
	}
	w.Params.Distance = uint8(it.ShootType)
	w.AmmoAttack = it.Attack
	return w
}

func wandSpec(g *Game, id uint16, level, mana, min, max int32) *WeaponSpec {
	w := &WeaponSpec{Kind: WeaponWand, ID: id, Enabled: true, Swing: true, Params: NewWeaponParams(WeaponWand), Level: level, Mana: mana, MinChange: min, MaxChange: max}
	w.Params.Distance = uint8(g.Items.Get(int32(id)).ShootType)
	w.Params.Type = enums.COMBAT_ENERGYDAMAGE
	return w
}

// equip uses the normal inventory insertion and notification path.
func equip(t *testing.T, g *Game, p *Player, slot Slot, id uint16, count uint16) *Item {
	t.Helper()
	it := mustItem(t, g, id, count)
	if rv, _ := g.AddPlayerItem(p, it, false, slot); rv != enums.RET_NOERROR {
		t.Fatalf("equipar %d no slot %d: %d", id, slot, rv)
	}
	return it
}

func strike(g *Game, p *Player, target *Player) {
	p.attacked = &target.Creature
	g.checkCreatureAttack(p.id)
}

func setSkill(p *Player, skill enums.Skills, level uint32) {
	p.skills[skill] = [3]uint32{level, 0, 0}
}

type weaponAuditScripts struct {
	*recScripts
	audit func(*WeaponSpec, position.Position, func())
}

func (s weaponAuditScripts) AuditNativeWeapon(w *WeaponSpec, pos position.Position, run func()) {
	s.audit(w, pos, run)
}

func TestNativeWeaponAudit(t *testing.T) {
	for _, tt := range []struct {
		name     string
		observe  bool
		miss     bool
		wantHP   int32
		wantPos  position.Position
		wantShot []string
	}{
		{"hit", true, false, 285, pos(112, 105, 7), []string{"shoot:2@110,105,7>112,105,7"}},
		{"miss", true, true, 300, pos(113, 106, 7), []string{"shoot:2@110,105,7>113,106,7", "effect:2@113,106,7"}},
		{"no observer", false, false, 285, pos(112, 105, 7), []string{"shoot:2@110,105,7>112,105,7"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(112, 105, 7), 4})
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				g.Now = func() int64 { return 10000 }
				w := distSpec(g, 2544)
				w.Mana = 5
				s.scripts.weapons = map[uint16]*WeaponSpec{w.ID: w}
				equip(t, g, alice, SLOT_LEFT, 2456, 0)
				arrows := equip(t, g, alice, SLOT_AMMO, w.ID, 5)
				setSkill(alice, enums.SKILL_DIST, 10)
				cl["Bob"].verbose = true
				mark := len(cl["Bob"].events())
				calls := 0
				if tt.observe {
					g.Scripts = weaponAuditScripts{s.scripts, func(spec *WeaponSpec, pos position.Position, run func()) {
						calls++
						if spec != w || pos != tt.wantPos || bob.health != 300 || len(only(since(cl["Bob"], mark), "shoot:")) != 0 {
							t.Errorf("status before execution audited: spec=%p position=%v life=%d", spec, pos, bob.health)
						}
						run()
						if bob.health != tt.wantHP || arrows.ItemCount() != 5 || alice.mana != 100 {
							t.Errorf("status on exit audit: life=%d arrows=%d mana=%d", bob.health, arrows.ItemCount(), alice.mana)
						}
						if len(only(since(cl["Bob"], mark), "shoot:")) != 1 {
							t.Error("the projectile should exit within the audit")
						}
					}}
				}
				var check func()
				if tt.miss {
					g.ShuffleRandom = func(int) []int { return []int{8, 0, 1, 2, 3, 4, 5, 6, 7} }
					check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 100))
				} else {
					check = expectRolls(t, g, rs(1, 100, tools.DistroUniform, 1), rsAny(1, 100, tools.DistroUniform),
						rs(2, 36, tools.DistroNormal, 30), rsAny(0, 100, tools.DistroUniform))
				}
				strike(g, alice, bob)
				check()
				if tt.observe && calls != 1 {
					t.Errorf("the audit was called %d times", calls)
				}
				if bob.health != tt.wantHP || arrows.ItemCount() != 4 || alice.mana != 95 {
					t.Errorf("state after attack: life=%d arrows=%d mana=%d", bob.health, arrows.ItemCount(), alice.mana)
				}
				effects := only(since(cl["Bob"], mark), "shoot:")
				if tt.miss {
					effects = only(since(cl["Bob"], mark), "shoot:", "effect:")
				}
				wantEvents(t, "projectile", effects, tt.wantShot)
			})
		})
	}
}

func bowFixture(t *testing.T, s *scenario, action enums.AmmoAction, breakChance int32) (*Player, *Player, *Item) {
	t.Helper()
	g := s.g
	alice, bob := s.pl("Alice"), s.pl("Bob")
	spec := distSpec(g, 2544)
	spec.AmmoAction, spec.BreakChance = action, breakChance
	s.scripts.weapons = map[uint16]*WeaponSpec{2544: spec}
	equip(t, g, alice, SLOT_LEFT, 2456, 0)
	arrows := equip(t, g, alice, SLOT_AMMO, 2544, 5)
	setSkill(alice, enums.SKILL_DIST, 10)
	return alice, bob, arrows
}

// Rolls for a 30-damage hit dealing 15 in PvP, followed by any extra rolls.
func hitRolls(extra ...rollStep) []rollStep {
	return append([]rollStep{rs(1, 100, tools.DistroUniform, 1), rsAny(1, 100, tools.DistroUniform),
		rs(2, 36, tools.DistroNormal, 30), rsAny(0, 100, tools.DistroUniform)}, extra...)
}

func contains(list []*Item, it *Item) bool {
	for _, o := range list {
		if o == it {
			return true
		}
	}
	return false
}
