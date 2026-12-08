// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type runeDef struct {
	rules      SpellRules
	combat     *Combat
	hasCharges bool
	selfTarget bool
}

// wireRunes supplies RuneSpell checks, combat, post-cast behavior, and charge handling.
func wireRunes(s *scenario, defs map[uint16]*runeDef) {
	g := s.g
	canExec := func(p *Player, d *runeDef, to position.Position) enums.ReturnValue {
		if p.HasFlag(enums.PlayerFlag_CannotUseSpells) {
			return enums.RET_CANNOTUSETHISOBJECT
		}
		if rv := g.CanUseFar(p.id, to, d.rules.BlockWalls); rv != enums.RET_NOERROR {
			return rv
		}
		if to.X == 0xFFFF {
			if d.rules.NeedTarget {
				return enums.RET_CANONLYUSETHISRUNEONCREATURES
			}
			if !d.selfTarget {
				return enums.RET_NOTENOUGHROOM
			}
		}
		return enums.RET_NOERROR
	}
	s.scripts.hasAction = func(it *Item) bool { return defs[it.ID] != nil }
	s.scripts.canUseItem = func(p *Player, it *Item, to position.Position) enums.ReturnValue {
		if d := defs[it.ID]; d != nil {
			return canExec(p, d, to)
		}
		return enums.RET_NOERROR
	}
	s.scripts.useItemEx = func(p *Player, it *Item, from, to position.PositionEx, hot bool, cid uint32) enums.ReturnValue {
		d := defs[it.ID]
		if d == nil {
			return enums.RET_CANNOTUSETHISOBJECT
		}
		if rv := canExec(p, d, to.Position); rv != enums.RET_NOERROR {
			return rv
		}
		if !g.CheckRuneSpell(p.id, d.rules, to.Position) {
			return enums.RET_NOERROR // Spell validation handles its own error feedback.
		}
		variant := CombatVariant{Kind: VARIANT_POSITION, Pos: to.Position}
		if cid != 0 && d.rules.NeedTarget {
			variant = CombatVariant{Kind: VARIANT_NUMBER, Number: cid}
		}
		if g.DoCombat(p.id, d.combat, variant) {
			g.PostSpell(p.id, d.rules)
			if d.hasCharges {
				g.TransformItem(it, it.ID, max32(0, int32(it.ItemCount())-1))
			}
		}
		return enums.RET_NOERROR
	}
}

func suddenDeath() *runeDef {
	p := NewCombatParams()
	p.Type = enums.COMBAT_DEATHDAMAGE
	p.Impact = uint8(enums.MAGIC_EFFECT_MORT_AREA)
	p.Distance = uint8(enums.SHOOT_EFFECT_SUDDENDEATH)
	return &runeDef{
		rules: SpellRules{Name: "Sudden Death", Enabled: true, Aggressive: true, Rune: true, NeedTarget: true, BlockingSolid: true, BlockWalls: true,
			Level: 45, MagicLevel: 15, Exhaustion: 2000, Range: -1},
		combat:     &Combat{Params: p, Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: -1, MinB: -60, MaxA: -1, MaxB: -60, MinL: 5, MaxL: 5, MinM: 4, MaxM: 7}},
		hasCharges: true,
	}
}

func runeFixture(t *testing.T, cfg string, fx ...cfx) (*scenario, map[string]*recClient) {
	t.Helper()
	s, cl := combatScenario(t, cfg, fx...)
	s.do(func() {
		for _, f := range fx {
			p := s.pl(f.name)
			p.level, p.magLevel, p.manaSpent = 45, 15, 0
			p.mana, p.manaMax = 100, 100
			p.secure = SECUREMODE_OFF
			cl[f.name].verbose = true
		}
	})
	return s, cl
}

func giveRune(t *testing.T, s *scenario, p *Player, id uint16, count uint16) *Item {
	t.Helper()
	return equip(t, s.g, p, SLOT_LEFT, id, count)
}

var areaCircle3x3 = [][]uint32{
	{0, 0, 1, 1, 1, 0, 0}, {0, 1, 1, 1, 1, 1, 0}, {1, 1, 1, 1, 1, 1, 1}, {1, 1, 1, 3, 1, 1, 1},
	{1, 1, 1, 1, 1, 1, 1}, {0, 1, 1, 1, 1, 1, 0}, {0, 0, 1, 1, 1, 0, 0},
}

var conjureRules = SpellRules{Name: "Light Magic Missile", Enabled: true, Level: 15, Mana: 120, Soul: 1, Exhaustion: 1000, Range: -1}
var conjureSpec = ConjureSpec{ID: 2287, ReagentID: 2260, Count: 10}

func castTarget(g *Game, p *Player, rules SpellRules, c *Combat, words string) bool {
	id, ok := g.CheckTargetSpell(p.id, rules)
	if !ok {
		return false
	}
	if !g.DoCombat(p.id, c, CombatVariant{Kind: VARIANT_NUMBER, Number: id}) {
		return false
	}
	g.PostSpell(p.id, rules)
	g.SaySpell(p.id, enums.SPEAK_SAY, words, nil)
	return true
}
