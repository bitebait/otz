// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// A rejected attack target clears only the master's selection. Accepted targets propagate to summons.
func TestMasterAttackTargetReachesSummons(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		monsterAt := func(p position.Position) *Creature {
			m := g.newMonster(&datapack.MonsterType{Health: 60, HealthMax: 60, IsAttackable: true})
			if !g.placeNewMonster(m, p, false, false, false) {
				t.Fatalf("placement in %v", p)
			}
			return m
		}
		sum1, sum2 := monsterAt(pos(109, 105, 7)), monsterAt(pos(109, 106, 7))
		sum1.setMaster(&alice.Creature)
		sum2.setMaster(&alice.Creature)
		t1, t2, upstairs := monsterAt(pos(113, 105, 7)), monsterAt(pos(113, 106, 7)), monsterAt(pos(110, 105, 6))
		check := func(what string, want *Creature) {
			t.Helper()
			if alice.attacked != want || sum1.monster.attacked != want || sum2.monster.attacked != want {
				t.Errorf("%s: owner=%v summon 1=%v summon 2=%v, expected %v for the three", what, alice.attacked, sum1.monster.attacked, sum2.monster.attacked, want)
			}
		}
		g.PlayerSetAttackedCreature(alice.id, t1.id)
		check("owner targets the first creature", t1)
		g.PlayerSetAttackedCreature(alice.id, t2.id)
		check("owner switches targets", t2)
		g.PlayerSetAttackedCreature(alice.id, upstairs.id)
		if alice.attacked != nil || sum1.monster.attacked != t2 || sum2.monster.attacked != t2 {
			t.Errorf("Target on another floor: owner=%v summons=%v / %v, expected nil and %v on both", alice.attacked, sum1.monster.attacked, sum2.monster.attacked, t2)
		}
		g.PlayerSetAttackedCreature(alice.id, t1.id)
		check("the owner aims again", t1)
		g.PlayerSetAttackedCreature(alice.id, 0)
		check("the owner clears the target", nil)
	})
}

func TestSummonAttackIsAttributedToMaster(t *testing.T) {
	for _, attack := range []struct {
		name string
		aim  bool
	}{
		{name: "aim", aim: true},
		{name: "strike"},
	} {
		for _, tc := range []struct {
			name                         string
			monsterMaster, monsterTarget bool
		}{
			{name: "player"},
			{name: "monster", monsterTarget: true},
			{name: "owner is a monster", monsterMaster: true},
		} {
			t.Run(attack.name+"/"+tc.name, func(t *testing.T) {
				s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
				s.must(func() {
					g := s.g
					alice, bob := s.pl("Alice"), s.pl("Bob")
					mk := func(p position.Position) *Creature {
						m := g.newMonster(&datapack.MonsterType{Health: 60, HealthMax: 60, IsAttackable: true})
						if !g.placeNewMonster(m, p, false, false, false) {
							t.Fatalf("placement in %v", p)
						}
						return m
					}
					summon := mk(pos(109, 105, 7))
					var master *Creature = &alice.Creature
					if tc.monsterMaster {
						master = mk(pos(108, 105, 7))
					}
					summon.setMaster(master)
					var target *Creature = &bob.Creature
					if tc.monsterTarget {
						target = mk(pos(113, 105, 7))
					}
					if attack.aim {
						summon.monster.targets = []*Creature{target}
						if !summon.monster.chooseTarget(target) {
							t.Fatal("summon should choose the target")
						}
					} else {
						damage := int32(-10)
						target.blockHit(summon, enums.COMBAT_PHYSICALDAMAGE, &damage, false, false, false)
					}
					if master != &alice.Creature {
						return
					}
					_, inSet := alice.attackedSet[bob.id]
					if !alice.HasCondition(conditionInFight, 0) {
						t.Error("the summon attack should put its owner in combat")
					}
					if !tc.monsterTarget {
						if !inSet || !alice.pzLocked || alice.Skull() != enums.SKULL_WHITE {
							t.Errorf("summon vs. player: attackedSet=%v pzLocked=%v skull=%v, expected true, true and white", inSet, alice.pzLocked, alice.Skull())
						}
					} else if inSet || alice.pzLocked {
						t.Errorf("Target who is not a player does not generate pzLock or attackedSet: attackedSet=%v pzLocked=%v", inSet, alice.pzLocked)
					}
				})
			})
		}
	}
}
