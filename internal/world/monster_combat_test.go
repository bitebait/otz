// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestMonsterSwingGuardsForRangeAndCreatureState(t *testing.T) {
	const (
		unchanged = iota
		removeTarget
		pacifyCreatures
		enterProtectionZone
		chooseTarget
	)
	for _, tc := range []struct {
		name  string
		y     uint16
		want  int32
		setup int
	}{
		{"removed", 106, 400, removeTarget},
		{"outside_melee", 107, 400, unchanged},
		{"pacified", 106, 390, pacifyCreatures},
		{"target_enters_pz", 106, 400, enterProtectionZone},
		{"choose_posts", 106, 390, chooseTarget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, bob := e.s.g, e.s.pl("Bob")
				m := biterAt(t, g, pos(112, tc.y, 7))
				e.vs.drain()
				bob.health = 400
				m.attackTicks, m.extraMelee = 1750, true
				if tc.setup == chooseTarget {
					if !m.chooseTarget(&bob.Creature) || bob.health != 400 || len(e.vs.tasks) != 1 {
						t.Fatalf("choose: health=%d tasks=%d", bob.health, len(e.vs.tasks))
					}
					e.vs.drain()
				} else {
					if !m.c.setAttackedCreature(&bob.Creature) {
						t.Fatal("cannot set target")
					}
					switch tc.setup {
					case removeTarget:
						bob.removed = true
						defer func() { bob.removed = false }()
					case pacifyCreatures:
						bob.addCondition(ConditionSpec{Type: conditionPacified, Ticks: 5000})
						m.c.addCondition(ConditionSpec{Type: conditionPacified, Ticks: 5000})
					case enterProtectionZone:
						g.Map.TileAt(pos(111, 105, 7)).SetFlag(TILESTATE_PROTECTIONZONE)
						if rv := g.MoveCreature(&bob.Creature, position.WEST, 0); rv != enums.RET_NOERROR {
							t.Fatalf("move: %d", rv)
						}
						if m.attacked != nil || len(e.vs.tasks) != 1 {
							t.Fatalf("move: target=%p tasks=%d", m.attacked, len(e.vs.tasks))
						}
						bob.removeConditions(conditionInFight)
					}
					e.vs.drain()
					m.attack(0)
				}
				if tc.setup == enterProtectionZone && bob.HasCondition(conditionInFight, 0) {
					t.Error("PZ target: InFight Bob remains clean after draining")
				}
				if bob.health != tc.want {
					t.Errorf("health=%d want=%d", bob.health, tc.want)
				}
				if tc.setup == chooseTarget && m.attackTicks != 1750 {
					t.Errorf("ticks=%d want=1750", m.attackTicks)
				}
			})
		})
	}
}

func TestChoosingMonsterDiesBeforeSwing(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, bob := e.s.g, e.s.pl("Bob")
		m := biterAt(t, g, pos(112, 106, 7))
		e.vs.drain()
		bob.health = 400
		m.extraMelee = true
		if !m.chooseTarget(&bob.Creature) {
			t.Fatal("cannot choose target")
		}
		bob.removeConditions(conditionInFight)
		m.c.changeHealth(-m.c.health)
		if m.c.removed || m.c.health != 0 {
			t.Fatal("fixture must be before death processing")
		}
		e.vs.drain()
		if bob.health != 400 || bob.HasCondition(conditionInFight, 0) {
			t.Errorf("dead attacker: Bob health=%d want=400, inFight=%t want=false", bob.health, bob.HasCondition(conditionInFight, 0))
		}
	})
}

func TestOwnProtectionZoneDoesNotPostSwing(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		m := biterAt(t, g, pos(112, 106, 7))
		m.typ().Attacks[0].Aggressive = true
		master := biterAt(t, g, pos(110, 106, 7)).c
		m.c.setMaster(master)
		g.Map.TileAt(pos(111, 106, 7)).SetFlag(TILESTATE_PROTECTIONZONE)
		e.vs.drain()
		if !master.setAttackedCreature(&alice.Creature) || m.attacked != &alice.Creature {
			t.Fatal("cannot set initial target")
		}
		bob.health = 400
		m.attackTicks, m.extraMelee = 1750, true
		g.postTask(func() {
			if !master.setAttackedCreature(&bob.Creature) || m.attacked != &bob.Creature {
				t.Error("cannot retarget summon")
			}
		})
		if rv := g.TeleportThing(m.c, nil, pos(111, 106, 7), false, false); rv != enums.RET_NOERROR {
			t.Fatalf("teleport: %d", rv)
		}
		if m.attacked != nil {
			t.Errorf("entry did not clear target: %p", m.attacked)
		}
		posted := len(e.vs.tasks)
		e.vs.drain()
		if posted != 1 || bob.health != 400 {
			t.Errorf("queued tasks=%d want=1; Bob health=%d want=400", posted, bob.health)
		}
	})
}

func TestTargetEntersPZPostsOnlyWithPendingSwing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra bool
		tasks int
	}{{"pending swing", true, 1}, {"no pending swing", false, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, bob := e.s.g, e.s.pl("Bob")
				m := biterAt(t, g, pos(112, 106, 7))
				e.vs.drain()
				if !m.c.setAttackedCreature(&bob.Creature) {
					t.Fatal("cannot set target")
				}
				m.extraMelee = tc.extra
				g.Map.TileAt(pos(111, 105, 7)).SetFlag(TILESTATE_PROTECTIONZONE)
				if rv := g.MoveCreature(&bob.Creature, position.WEST, 0); rv != enums.RET_NOERROR {
					t.Fatalf("move: %d", rv)
				}
				if m.attacked != nil || len(e.vs.tasks) != tc.tasks {
					t.Errorf("attacked=%v tasks=%d, expected attacked null and %d task(s)", m.attacked != nil, len(e.vs.tasks), tc.tasks)
				}
			})
		})
	}
}

func TestPostedMonsterSwingResolvesIDAtDispatch(t *testing.T) {
	t.Run("removed before dispatch", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, bob := e.s.g, e.s.pl("Bob")
			m := biterAt(t, g, pos(112, 106, 7))
			e.vs.drain()
			bob.health = 400
			m.extraMelee = true
			if !m.chooseTarget(&bob.Creature) || len(e.vs.tasks) != 1 {
				t.Fatalf("the choice posts one task: %d", len(e.vs.tasks))
			}
			bob.removeConditions(conditionInFight)
			m.c.removed = true
			defer func() { m.c.removed = false }()
			e.vs.drain()
			if bob.health != 400 || bob.HasCondition(conditionInFight, 0) {
				t.Errorf("monster removed: life of Bob %d (expected 400), InFight=%v (expected false)", bob.health, bob.HasCondition(conditionInFight, 0))
			}
		})
	})
	type swingTrigger uint8
	const (
		postSwing swingTrigger = iota
		chooseTarget
		targetMoves
	)
	for _, tc := range []struct {
		name    string
		trigger swingTrigger
	}{
		{name: "post swing directly", trigger: postSwing},
		{name: "choose target", trigger: chooseTarget},
		{name: "target moves", trigger: targetMoves},
	} {
		t.Run("reused ID: "+tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, bob := e.s.g, e.s.pl("Bob")
				a := biterAt(t, g, pos(112, 107, 7))
				b := biterAt(t, g, pos(112, 106, 7))
				e.vs.drain()
				bob.health = 400
				a.extraMelee, b.extraMelee = true, true
				if !b.c.setAttackedCreature(&bob.Creature) {
					t.Fatal("cannot set target")
				}
				switch tc.trigger {
				case postSwing:
					g.postMonsterSwing(a.c.id)
				case chooseTarget:
					if !a.chooseTarget(&bob.Creature) || len(e.vs.tasks) != 1 {
						t.Fatalf("the choice posts one task: %d", len(e.vs.tasks))
					}
				case targetMoves:
					a.c.setAttackedCreature(&bob.Creature)
					if rv := g.MoveCreature(&bob.Creature, position.WEST, 0); rv != enums.RET_NOERROR {
						t.Fatalf("Bob step: %d", rv)
					}
				}
				delete(g.creatures, b.c.id)
				g.creatures[a.c.id] = b.c
				e.vs.drain()
				if bob.health != 390 {
					t.Errorf("the task acts on who has the ID in dispatch: Bob %d's life, expected 390", bob.health)
				}
			})
		})
	}
}

func TestMonsterAttributePercent(t *testing.T) {
	c := ConditionSpec{}
	for _, tc := range []struct {
		param enums.ConditionParam
		value int32
	}{
		{enums.CONDITIONPARAM_SKILL_MELEEPERCENT, 40},
		{enums.CONDITIONPARAM_SKILL_DISTANCEPERCENT, 50},
		{enums.CONDITIONPARAM_SKILL_SHIELDPERCENT, 60},
		{enums.CONDITIONPARAM_SKILL_FISHINGPERCENT, -1},
		{enums.CONDITIONPARAM_STAT_MAXHEALTHPERCENT, 70},
		{enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT, 80},
		{enums.CONDITIONPARAM_STAT_MAGICLEVEL, 5},
	} {
		if !applyMonsterAttribute(&c, tc.param, tc.value) {
			t.Errorf("unrecognized condition parameter %d", tc.param)
		}
	}
	if want := [7]int32{0, 40, 40, 40, 50, 60, 0}; c.SkillsPercent != want {
		t.Errorf("skill percentages = %v, want %v", c.SkillsPercent, want)
	}
	if want := [5]int32{70, 0, 0, 0, 80}; c.StatsPercent != want {
		t.Errorf("stat percentages = %v, want %v", c.StatsPercent, want)
	}
	if want := [5]int32{0, 0, 0, 0, 5}; c.Stats != want {
		t.Errorf("stat modifiers = %v, want %v", c.Stats, want)
	}
	s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7), voc: 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		p.magLevel = 100
		g.Scripts = &monsterVetoScripts{recScripts: s.scripts, allow: true}
		caster := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 60, HealthMax: 60}, pos(106, 105, 7))
		g.castMonsterSpell(caster, &p.Creature, datapack.MonsterSpell{IsCombatSpell: true, Condition: &datapack.MonsterSpellCondition{
			Kind: datapack.MonsterConditionAttributes, Type: int32(conditionAttributes), Duration: 1000,
			Param: enums.CONDITIONPARAM_STAT_MAGICLEVELPERCENT, Value: 80,
		}})
		if got := p.MagicLevel(); got != 80 {
			t.Errorf("MagicLevel after monster spell = %d, want 80", got)
		}
	})
}

func TestMonsterNativeCastVeto(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		hooks := &monsterVetoScripts{recScripts: s.scripts}
		g.Scripts = hooks
		typ := &datapack.MonsterType{Name: "Caster", Health: 100, HealthMax: 100, IsAttackable: true}
		caster, target := g.newMonster(typ), g.newMonster(typ)
		if !g.placeNewMonster(caster, pos(106, 105, 7), false, false, false) ||
			!g.placeNewMonster(target, pos(107, 105, 7), false, false, false) {
			t.Fatal("placement")
		}
		caster.monster.minCombat, caster.monster.maxCombat = -11, -11
		spell := datapack.MonsterSpell{IsCombatSpell: true, CombatType: enums.COMBAT_FIREDAMAGE}
		g.castMonsterSpell(caster, target, spell)
		if hooks.casts != 1 || target.health != 100 {
			t.Fatalf("veto: calls=%d hp=%d", hooks.casts, target.health)
		}
		hooks.allow = true
		g.castMonsterSpell(caster, target, spell)
		if hooks.casts != 2 || target.health != 89 {
			t.Fatalf("accept: calls=%d hp=%d", hooks.casts, target.health)
		}
	})
}

type monsterSpellCaptureHooks struct {
	*recScripts
	cast func(*Creature, *Creature, datapack.MonsterSpell)
}

func (h *monsterSpellCaptureHooks) CastMonsterSpell(caster, target *Creature, spell datapack.MonsterSpell, _, _ int32) bool {
	h.cast(caster, target, spell)
	return false
}

func TestMonsterSpellRangeUsesAttackOrigin(t *testing.T) {
	for _, tc := range []struct {
		name          string
		origin, moved uint16
		want          []string
	}{
		{"moves away during the first spell", 108, 106, []string{"move", "curta"}},
		{"moves closer during the first spell", 106, 108, []string{"move"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g, target := s.g, &s.pl("Alice").Creature
				typ := &datapack.MonsterType{Name: "Caster", Health: 60, HealthMax: 60, Attacks: []datapack.MonsterSpell{
					{Name: "move", Range: 5, Interval: 1000, Chance: 100},
					{Name: "curta", Range: 2, Interval: 1000, Chance: 100},
				}}
				c := placeMonsterFromType(t, g, typ, pos(tc.origin, 105, 7))
				var calls []string
				g.Scripts = &monsterSpellCaptureHooks{s.scripts, func(caster, victim *Creature, spell datapack.MonsterSpell) {
					calls = append(calls, spell.Name)
					if spell.Name == "move" && g.internalTeleport(caster, nil, pos(tc.moved, 105, 7), true, FLAG_NOLIMIT, false) != enums.RET_NOERROR {
						t.Error("teleportation in the first magic failed")
					}
				}}
				c.monster.attacked = target
				c.monster.attack(1000)
				if c.Position().X != tc.moved || !slices.Equal(calls, tc.want) {
					t.Errorf("final position=%v, spells=%v, expected x=%d and %v", c.Position(), calls, tc.moved, tc.want)
				}
			})
		})
	}
}

func TestFleeingSummonSkipsMelee(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	s.must(func() {
		g, target, master := s.g, &s.pl("Alice").Creature, &s.pl("Bob").Creature
		typ := &datapack.MonsterType{Name: "Caster", Health: 60, HealthMax: 60, RunAwayHealth: 20, Attacks: []datapack.MonsterSpell{
			{Name: "melee", Range: 1, Interval: 1000, Chance: 100, IsMelee: true},
			{Name: "distance", Range: 4, Interval: 1000, Chance: 100},
		}}
		var calls []string
		g.Scripts = &monsterSpellCaptureHooks{s.scripts, func(_, _ *Creature, spell datapack.MonsterSpell) {
			calls = append(calls, spell.Name)
		}}
		c := placeMonsterFromType(t, g, typ, pos(109, 105, 7))
		c.setMaster(master)
		c.monster.attacked = target
		for _, tc := range []struct {
			hp   int32
			want []string
		}{{20, []string{"distance"}}, {21, []string{"melee", "distance"}}} {
			c.health, calls = tc.hp, nil
			c.monster.attack(1000)
			if !slices.Equal(calls, tc.want) {
				t.Errorf("health %d: spells=%v, expected %v", tc.hp, calls, tc.want)
			}
		}
	})
}

func TestMonsterDefenseClockAndSummonCap(t *testing.T) {
	s := newScenario(t, "")
	g := s.g
	catalog := loadMonsterTestCatalog(t, g)
	s.must(func() {
		g.Monsters = catalog
		typ := &datapack.MonsterType{Name: "Caster", Health: 60, HealthMax: 60, MaxSummons: 1, Defenses: []datapack.MonsterSpell{
			{Name: "fast", Interval: 400, Chance: 100}, {Name: "slow", Interval: 1000, Chance: 100},
		}, Summons: []datapack.MonsterSummon{{Name: "Rat", Interval: 1000, Chance: 100, Amount: 2}}}
		c := placeMonsterFromType(t, g, typ, pos(108, 105, 7))
		var calls []string
		g.Scripts = &monsterSpellCaptureHooks{s.scripts, func(caster, target *Creature, spell datapack.MonsterSpell) {
			if caster != c || target != c {
				t.Error("Defensive magic must use the monster himself as a target")
			}
			calls = append(calls, spell.Name)
		}}
		c.monster.defend(400)
		if c.monster.defenseTicks != 400 || !slices.Equal(calls, []string{"fast"}) || len(c.summons) != 0 {
			t.Errorf("first interval: ticks=%d spells=%v summons=%d", c.monster.defenseTicks, calls, len(c.summons))
		}
		c.monster.defend(600)
		if c.monster.defenseTicks != 0 || !slices.Equal(calls, []string{"fast", "fast", "slow"}) ||
			len(c.summons) != 1 || c.summons[0].Name() != "Rat" || c.summons[0].master != c {
			t.Fatalf("second interval: ticks=%d spells=%v summons=%d", c.monster.defenseTicks, calls, len(c.summons))
		}
		c.monster.defend(1000)
		if len(c.summons) != 1 || c.monster.defenseTicks != 0 {
			t.Error("the global limit should prevent the second summon without holding the defense clock")
		}
	})
}

func TestMonsterCombatValuesAndDrain(t *testing.T) {
	s, _ := combatScenario(t, "rateMonsterAttack = 1.5\nrateMonsterDefense = 2.25\n", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, alice := s.g, &s.pl("Alice").Creature
		typ := &datapack.MonsterType{Name: "Rat", Health: 60, HealthMax: 60,
			DamageImmunities: int32(enums.COMBAT_ICEDAMAGE | enums.COMBAT_HOLYDAMAGE),
			Elements:         map[enums.CombatType]int32{enums.COMBAT_ICEDAMAGE: 0, enums.COMBAT_FIREDAMAGE: 100}}
		c := placeMonsterFromType(t, g, typ, pos(108, 105, 7))
		m := c.monster
		for _, tc := range []struct {
			min, max, wantMin, wantMax int32
			ok                         bool
		}{{0, 0, 0, 0, false}, {-7, -3, -10, -4, true}, {3, 7, 6, 15, true}} {
			m.minCombat, m.maxCombat = tc.min, tc.max
			minDamage, maxDamage, ok := g.getMinMaxValues(&Combat{}, c, alice)
			if minDamage != tc.wantMin || maxDamage != tc.wantMax || ok != tc.ok {
				t.Errorf("(%d, %d): (%d, %d, %t), expected (%d, %d, %t)", tc.min, tc.max, minDamage, maxDamage, ok, tc.wantMin, tc.wantMax, tc.ok)
			}
		}
		if c.isImmuneCombat(enums.COMBAT_ICEDAMAGE) || !c.isImmuneCombat(enums.COMBAT_FIREDAMAGE) || !c.isImmuneCombat(enums.COMBAT_HOLYDAMAGE) {
			t.Error("explicit elements must prevail over the mask of immunity")
		}
		if _, ok := c.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: 5000}); !ok || !c.IsInvisible() {
			t.Fatal("initial invisibility")
		}
		c.drainHealth(alice, enums.COMBAT_PHYSICALDAMAGE, 7)
		if c.health != 53 || c.damageMap[alice.id].total != 7 || c.IsInvisible() {
			t.Errorf("Drain: hp=%d credit=%d invisible=%t", c.health, c.damageMap[alice.id].total, c.IsInvisible())
		}
	})
}

func TestMonsterSpellGeometryFollowsReload(t *testing.T) {
	s := newScenario(t, "")
	path := filepath.Join(t.TempDir(), "caster.xml")
	s.must(func() {
		g := s.g
		load := func(radius int) *datapack.MonsterType {
			xml := fmt.Sprintf(`<monster name="Caster"><health now="100" max="100"/><attacks><attack name="fire" radius="%d"/></attacks></monster>`, radius)
			if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
				t.Error(err)
				return nil
			}
			catalog, warnings, ok := g.Monsters.LoadMonster(path, "Caster", g.Items, datapack.MonsterOptions{})
			if !ok {
				t.Errorf("could not load Caster: %v", warnings)
				return nil
			}
			typ := catalog.Get("Caster")
			if typ == nil || len(typ.Attacks) != 1 {
				t.Error("Caster did not load with one attack")
				return nil
			}
			g.SetMonsterCatalog(catalog)
			return typ
		}
		typ := load(2)
		if typ == nil {
			return
		}
		caster := g.newMonster(typ)
		shape := typ.Attacks[0].Area
		area := cachedMonsterSpellArea(caster.monster.typ(), shape)
		if area == nil || area != cachedMonsterSpellArea(caster.monster.typ(), shape) {
			t.Error("the same monster definition rebuilt its combat area")
			return
		}

		next := load(4)
		if next == nil {
			return
		}
		if caster.monster.typ() != next || typ == next {
			t.Error("the live caster did not resolve the reloaded definition")
		}
		shape = next.Attacks[0].Area
		reloaded := cachedMonsterSpellArea(next, shape)
		if reloaded == nil || reloaded == area || reloaded != cachedMonsterSpellArea(next, shape) {
			t.Error("the reloaded radius did not get a reusable combat area")
			return
		}
		uncached := monsterSpellArea(shape)
		origin := pos(110, 105, 7)
		for _, target := range []position.Position{pos(110, 104, 7), pos(111, 105, 7), pos(110, 106, 7), pos(109, 105, 7)} {
			want := uncached.getList(g, origin, target)
			if got := reloaded.getList(g, origin, target); !slices.Equal(got, want) || len(got) <= len(area.getList(g, origin, target)) {
				t.Errorf("reloaded geometry hit the wrong tiles for target %v", target)
			}
		}
	})
}

// A posted swing with an interval of zero preserves the monster's attack clock.
func TestPostedMonsterSwingPreservesAttackTicks(t *testing.T) {
	t.Run("swing posted by the target's step", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, bob := e.s.g, e.s.pl("Bob")
			m := biterAt(t, g, pos(112, 106, 7))
			if !m.chooseTarget(&bob.Creature) {
				t.Fatal("The monster should choose Bob")
			}
			e.vs.drain()
			bob.health = 400
			m.attackTicks, m.extraMelee = 1750, true
			if rv := g.MoveCreature(&bob.Creature, position.WEST, 0); rv != enums.RET_NOERROR {
				t.Fatalf("Bob step: %d", rv)
			}
			e.vs.drain()
			if bob.health != 390 {
				t.Errorf("hit pending exits at step time: Bob %d life, expected 390", bob.health)
			}
			if m.attackTicks != 1750 {
				t.Errorf("Attack(0) does not restart the accumulator (resetTicks=interval=0): attackTicks=%d, expected 1750", m.attackTicks)
			}
		})
	})
	t.Run("swing posted when the target is chosen", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, bob := e.s.g, e.s.pl("Bob")
			m := biterAt(t, g, pos(112, 106, 7))
			bob.health = 400
			m.attackTicks, m.extraMelee = 1750, true
			if !m.chooseTarget(&bob.Creature) {
				t.Fatal("The monster should choose Bob")
			}
			e.vs.drain()
			if bob.health != 390 || m.attackTicks != 1750 {
				t.Errorf("The hit of the choice of the target leaves and conserves the accumulator: Bob %d (expected 390), attackTicks=%d (expected 1750)", bob.health, m.attackTicks)
			}
		})
	})
	t.Run("think keeps rescheduling with a positive interval", func(t *testing.T) {
		e := stateScenario(t, "", time.Unix(10, 0))
		e.s.must(func() {
			g, bob := e.s.g, e.s.pl("Bob")
			m := biterAt(t, g, pos(112, 106, 7))
			if !m.chooseTarget(&bob.Creature) {
				t.Fatal("The monster should choose Bob")
			}
			e.vs.drain()
			m.attackTicks, m.extraMelee = 1750, false
			m.attack(500)
			if m.attackTicks != 0 {
				t.Errorf("with interval > 0 the accumulator restarts at the end of the cycle: attackTicks=%d, expected 0", m.attackTicks)
			}
		})
	})
}

func TestPostedMonsterSwingKeepsInvisibleTargetUntilThink(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		if rv := g.internalTeleport(&alice.Creature, nil, pos(135, 125, 7), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
			t.Fatalf("Alice left the scene: %d", rv)
		}
		m := biterAt(t, g, pos(112, 106, 7))
		if !m.chooseTarget(&bob.Creature) {
			t.Fatal("The monster should choose Bob")
		}
		e.vs.drain()
		bob.health = 400
		bob.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: -1})
		m.attackTicks, m.extraMelee = 900, true
		if rv := g.MoveCreature(&bob.Creature, position.WEST, 0); rv != enums.RET_NOERROR {
			t.Fatalf("Bob step: %d", rv)
		}
		e.vs.drain()
		if m.attacked != &bob.Creature {
			t.Errorf("the posted task does not leave the invisible target (isTarget / canSeeCreature only in think): attacked=%v", m.attacked != nil)
		}
		if bob.health != 390 {
			t.Errorf("the invisible target takes the pending hit: life of Bob %d, expected 390", bob.health)
		}
		g.creatureThink(m.c, 500)
		if m.attacked != nil || m.followed != nil {
			t.Errorf("think releases invisible target: attacked=%v followed=%v", m.attacked != nil, m.followed != nil)
		}
		if !m.extraMelee || m.attackTicks != 0 || !slices.Contains(m.targets, &bob.Creature) {
			t.Errorf("onAttackedCreatureDisappear: extraMelee=%v (expected true), attackTicks=%d (expected 0); Bob on the list=%v", m.extraMelee, m.attackTicks,
				slices.Contains(m.targets, &bob.Creature))
		}
	})
}
