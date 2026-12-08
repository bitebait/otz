// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

type targetCaptureHooks struct {
	*recScripts
	allow bool
	calls [][2]*Creature
}

func (s *targetCaptureHooks) OnTarget(actor, target *Creature) bool {
	s.calls = append(s.calls, [2]*Creature{actor, target})
	return s.allow
}

func TestCombatOnTargetHook(t *testing.T) {
	const (
		cancelTarget = "canceltarget"
		cancelPlayer = "cancel:You may not attack this player."
		cancelPZ     = "cancel:You may not attack a person in a protection zone."
	)
	for _, tc := range []struct {
		name   string
		target string
		pz     bool
		secure bool
		noPvP  bool
		allow  bool
		noLua  bool
		called bool
		keep   bool
		events []string
	}{
		{name: "veto_antes_da_PZ", target: "Bob", pz: true, called: true, events: []string{cancelTarget}},
		{name: "veto_antes_do_modo_seguro", target: "Bob", secure: true, called: true, events: []string{cancelTarget}},
		{name: "veto_antes_de_canCombat", target: "Bob", noPvP: true, called: true, events: []string{cancelTarget}},
		{name: "PZ_sem_veto", target: "Bob", pz: true, allow: true, called: true, events: []string{cancelPZ, cancelTarget}},
		{name: "proprio_UID", target: "Alice", events: []string{cancelPlayer, cancelTarget}},
		{name: "UID_ausente", events: []string{cancelTarget}},
		{name: "alvo_permitido", target: "Bob", allow: true, called: true, keep: true},
		{name: "Scripts_nulo", target: "Bob", noLua: true, keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "",
				cfx{"Alice", pos(110, 105, 7), 4},
				cfx{"Bob", pos(111, 105, 7), 4},
				cfx{"Carol", pos(109, 105, 7), 4},
			)
			s.must(func() {
				g, alice, carol := s.g, s.pl("Alice"), s.pl("Carol")
				alice.secure = SECUREMODE_OFF
				g.PlayerSetAttackedCreature(alice.id, carol.id)
				if alice.Target() != &carol.Creature {
					t.Error("previous target was not selected")
					return
				}

				var target *Creature
				targetID := uint32(0xFFFFFFFE)
				if tc.target != "" {
					target = &s.pl(tc.target).Creature
					targetID = target.id
				}
				if tc.pz {
					target.tile.SetFlag(TILESTATE_PROTECTIONZONE)
				}
				if tc.secure {
					alice.secure = SECUREMODE_ON
				}
				if tc.noPvP {
					g.SetWorldType(WORLDTYPE_OPTIONAL)
				}
				hooks := &targetCaptureHooks{recScripts: s.scripts, allow: tc.allow}
				g.Scripts = hooks
				if tc.noLua {
					g.Scripts = nil
				}

				client := clients["Alice"]
				mark := len(client.events())
				g.PlayerSetAttackedCreature(alice.id, targetID)

				var wantCalls [][2]*Creature
				if tc.called {
					wantCalls = append(wantCalls, [2]*Creature{&alice.Creature, target})
				}
				if !slices.Equal(hooks.calls, wantCalls) {
					t.Errorf("OnTarget called %v, expected %v", hooks.calls, wantCalls)
				}
				var wantTarget *Creature
				if tc.keep {
					wantTarget = target
				}
				if got := alice.Target(); got != wantTarget {
					t.Errorf("current target = %p, expected %p", got, wantTarget)
				}
				if got := only(since(client, mark), "cancel:", "canceltarget", "text:"); !slices.Equal(got, tc.events) {
					t.Errorf("messages = %q, expected %q", got, tc.events)
				}
			})
		})
	}
}

func TestCombatUpdatesCast(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4},
		cfx{"Bob", pos(111, 105, 7), 4}, cfx{"Carol", pos(125, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob, carol := s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		var updates []string
		for _, p := range []*Player{alice, bob, carol} {
			p.client = &castUpdatesClient{recClient: clients[p.Name()], name: p.Name(), updates: &updates}
			p.cast.viewers = []*castViewer{
				{client: &castUpdatesClient{recClient: &recClient{}, name: p.Name() + "/viewer", updates: &updates}},
			}
		}
		// Carol enters range during the first drain notification. Both use the original spectators.
		bob.client.(*castUpdatesClient).onHP = func() {
			if got := g.internalTeleport(&carol.Creature, nil, pos(112, 105, 7), true, 0, false); got != enums.RET_NOERROR {
				t.Errorf("teleportation during drain: %v", got)
			}
		}
		spec := NewCombatParams()
		spec.Type = enums.COMBAT_PHYSICALDAMAGE
		if !g.CombatHealth(alice.ID(), bob.ID(), -40, -40, spec) || bob.Health() != 280 {
			t.Errorf("hit: Bob's health = %d, expected 280", bob.Health())
		}
		wantEvents(t, "private brand", only(updates, "Bob:square:", "Bob/viewer:square:", "Alice:square:", "Carol:square:"),
			[]string{"Bob:square:Alice", "Bob/viewer:square:Alice"})
		wantEvents(t, "target health and owner's order", only(updates, "Bob:health:", "Bob/viewer:health:"),
			[]string{"Bob:health:Bob", "Bob/viewer:health:Bob", "Bob:health:Bob", "Bob/viewer:health:Bob"})
		wantEvents(t, "attackers in range", only(updates, "Alice:health:", "Alice/viewer:health:"),
			[]string{"Alice:health:Bob", "Alice/viewer:health:Bob", "Alice:health:Bob", "Alice/viewer:health:Bob"})
		wantEvents(t, "list before drain", only(updates, "Carol:health:", "Carol/viewer:health:"), nil)
		if !carol.CanSee(bob.Position()) {
			t.Error("Carol should be in range after the drain")
		}
	})
}

func TestCombatCallbacks(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Bob"].verbose = true
		setSkill(alice, enums.SKILL_SWORD, 10)
		s.scripts.weapons = map[uint16]*WeaponSpec{2376: meleeSpec(2376, enums.COMBAT_NONE, 0)}
		equip(t, g, alice, SLOT_RIGHT, 2376, 0)
		cb := &fakeValueCB{formula: FORMULA_SKILL, r1: -19.9, r2: -43.5, ok: true}
		p := NewCombatParams()
		p.Type = enums.COMBAT_PHYSICALDAMAGE
		p.Value = cb
		c := &Combat{Params: p, Formula: CombatFormula{Type: FORMULA_VALUE, MinB: -1, MaxB: -1}}
		min, max, ok := g.getMinMaxValues(c, &alice.Creature, nil)
		if !ok || min != -43 || max != -19 {
			t.Errorf("min/max %d, %d, %v; expected −43, −19", min, max, ok)
		}
		if len(cb.args) != 1 || fmt.Sprint(cb.args[0]) != "[20 10 14 1]" {
			t.Errorf("arguments %v, expected [20 10 14 1]", cb.args)
		}
		cb2 := &fakeValueCB{formula: FORMULA_LEVELMAGIC, ok: false}
		c.Params.Value = cb2
		min, max, ok = g.getMinMaxValues(c, &alice.Creature, nil)
		if !ok || min != 0 || max != 0 || fmt.Sprint(cb2.args) != "[[20 10]]" {
			t.Errorf("callback error: %d, %d, %v, args %v", min, max, ok, cb2.args)
		}
		var log []string
		p.Value = nil
		p.Impact, p.Distance = uint8(enums.MAGIC_EFFECT_HITBY_FIRE), uint8(enums.SHOOT_EFFECT_FIRE)
		p.Target, p.Tile = recCB{&log}, recCB{&log}
		single := &Combat{Params: p, Formula: CombatFormula{Type: FORMULA_VALUE, MinB: -10, MaxB: -10}}
		mark := len(cl["Bob"].events())
		check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.DoCombat(alice.id, single, CombatVariant{Kind: VARIANT_NUMBER, Number: bob.id})
		check()
		if fmt.Sprint(log) != "[alvo:Bob]" {
			t.Errorf("callbacks on target: %v", log)
		}
		_ = mark
		log = nil
		area := &Combat{Params: p, Area: NewCombatArea([][]uint32{{3}}, nil), Formula: CombatFormula{Type: FORMULA_VALUE, MinB: -10, MaxB: -10}}
		check = expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.DoCombat(alice.id, area, CombatVariant{Kind: VARIANT_POSITION, Pos: bob.Position()})
		check()
		if fmt.Sprint(log) != "[alvo:Bob tile:112,105]" {
			t.Errorf("callbacks in the area: %v (target, then tile)", log)
		}
	})
}

func TestFormulaConversionsOverflowIsIntMin(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice := s.pl("Alice")
		c := &Combat{}
		c.Formula.Type = FORMULA_VALUE
		c.Formula.MinB, c.Formula.MaxB = 4e9, -4e9
		if lo, hi, ok := g.getMinMaxValues(c, &alice.Creature, nil); !ok || lo != math.MinInt32 || hi != math.MinInt32 {
			t.Errorf("value formula: %d %d %v, expected INT_MIN in both", lo, hi, ok)
		}
		alice.vocation.FormulaMultipliers[datapack.MultiplierHealing] = 4
		lo, hi := int32(1<<30), int32(1<<30)
		alice.increaseCombatValues(&lo, &hi, false, false)
		if lo != math.MinInt32 || hi != math.MinInt32 {
			t.Errorf("healing multiplier: %d %d", lo, hi)
		}
		a := &activeCondition{ConditionSpec: ConditionSpec{MinB: 1e10, MaxB: 1e10}}
		alice.rollSpeedDelta(a)
		if a.SpeedDelta != math.MinInt32 {
			t.Errorf("speed: %d", a.SpeedDelta)
		}
		alice.skills[enums.SKILL_SWORD][SKILL_LEVEL] = 200
		at := &activeCondition{}
		at.SkillsPercent[enums.SKILL_SWORD] = math.MaxInt32
		alice.applyAttributes(at)
		if at.Skills[enums.SKILL_SWORD] != math.MinInt32 {
			t.Errorf("skill percentage: %d", at.Skills[enums.SKILL_SWORD])
		}
	})
}

func TestCombatValueMultipliers(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		alice.level, alice.magLevel = 20, 10
		alice.vocation.FormulaMultipliers[5] = 1.5
		alice.vocation.FormulaMultipliers[6] = 1.1
		attack := &Combat{Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MinL: 5, MaxL: 5, MinM: 1.2, MaxM: 2}}
		min, max, ok := g.getMinMaxValues(attack, &alice.Creature, nil)
		if !ok || min != -24 || max != -36 {
			t.Errorf("attack: %d, %d, %v", min, max, ok)
		}
		heal := &Combat{Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: 1, MaxA: 1, MinL: 5, MaxL: 5, MinM: 1.2, MaxM: 2}}
		min, max, ok = g.getMinMaxValues(heal, &alice.Creature, nil)
		if !ok || min != 17 || max != 26 {
			t.Errorf("healing: %d, %d, %v", min, max, ok)
		}
		capped := &Combat{Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MinL: 5, MaxL: 5, MinM: 1.2, MaxM: 2, MinC: -100, MaxC: -200}}
		alice.vocation.FormulaMultipliers[5] = 1
		min, max, _ = g.getMinMaxValues(capped, &alice.Creature, nil)
		if min != -100 || max != -200 {
			t.Errorf("minc/maxc: %d, %d", min, max)
		}
		if _, _, ok := g.getMinMaxValues(attack, nil, nil); ok {
			t.Error("without player the level formula and magic is not worth")
		}
		v := &Combat{Formula: CombatFormula{Type: FORMULA_VALUE, MinA: -5, MaxA: -7, MinB: -1, MaxB: -2}}
		if min, max, ok := g.getMinMaxValues(v, nil, nil); !ok || min != -5 || max != -7 {
			t.Errorf("VALUE without player: %d, %d, %v", min, max, ok)
		}
		if min, max, ok := g.getMinMaxValues(v, &alice.Creature, nil); !ok || min != -1 || max != -2 {
			t.Errorf("VALUE with player: %d, %d, %v", min, max, ok)
		}
	})
}
