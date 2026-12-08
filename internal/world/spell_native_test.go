// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestInstantTargetAndNativeSpells(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	monsters := loadMonsterTestCatalog(t, e.s.g)
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		g.Monsters = monsters
		rules := SpellRules{Enabled: true, Range: 4}
		if id, ok := g.CheckInstantTarget(alice.ID(), rules, "", false, true); !ok || id != 0 {
			t.Errorf("No target, direction fallback: id=%d okay=%v", id, ok)
		}
		if id, ok := g.CheckInstantTarget(alice.ID(), rules, "Bo*", true, true); !ok || id != bob.ID() {
			t.Errorf("parameter target: id=%d ok=%v", id, ok)
		}
		if _, ok := g.CheckInstantTarget(alice.ID(), rules, "Absent", true, false); ok {
			t.Error("Mandatory target magic accepted name absent")
		}
		if !g.SearchPlayerSpell(alice.ID(), "Bo*") || !e.text("Alice", enums.MSG_INFO_DESCR, "Bob is standing next to you.") {
			t.Error("native search without distance response")
		}
		if !g.IllusionSpell(alice.ID(), "Rat") || alice.CurrentOutfit().LookType != 21 {
			t.Error("native illusion did not apply the appearance of Rat")
		}
		cell := pos(111, 105, 7)
		placeItem(t, g, cell, 2376)
		if !g.ChameleonSpell(alice.ID(), cell) || alice.CurrentOutfit().LookTypeEx != 2376 {
			t.Error("Chameleon did not apply the blade of the tile")
		}
		alice.direction = position.EAST
		gap := g.Map.TileAt(pos(110, 105, 6))
		if g.LevitateSpell(alice.ID(), "up") {
			t.Error("Levitate crossed the ground above source")
		}
		if !gap.removeItem(gap.ground) || !g.LevitateSpell(alice.ID(), "UP") || alice.Position() != pos(111, 105, 6) {
			t.Error("Levitate didn't go up through the span")
		}
	})
}

func TestSpellWhirlwindThrow(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(113, 105, 7), 4})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		k, tg := s.pl("Alice"), s.pl("Bob")
		k.level, k.magLevel = 35, 0
		setSkill(k, enums.SKILL_SWORD, 10)
		s.scripts.weapons = map[uint16]*WeaponSpec{2376: meleeSpec(2376, enums.COMBAT_NONE, 0)}
		equip(t, g, k, SLOT_RIGHT, 2376, 0)
		cb := &fakeValueCB{formula: FORMULA_SKILL, r1: -15, r2: -31, ok: true}
		p := NewCombatParams()
		p.Type, p.BlockedByArmor, p.Distance, p.Value = enums.COMBAT_PHYSICALDAMAGE, true, combatShootWeapon, cb
		combat := &Combat{Params: p}
		rules := SpellRules{Name: "Whirlwind Throw", Enabled: true, Aggressive: true, Premium: true, NeedTarget: true, NeedWeapon: true, BlockWalls: true,
			Level: 15, Mana: 40, Range: 5, Exhaustion: 2000, Vocations: map[int32]bool{4: true, 8: true}}
		k.attacked = &tg.Creature
		k.onAttackedCreature(&tg.Creature)
		tg.onAttacked()
		mark, markT := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rs(-31, -15, tools.DistroNormal, -24), rsAny(0, 100, tools.DistroUniform))
		if !castTarget(g, k, rules, combat, "exori hur") {
			t.Fatal("The magic was refused")
		}
		check()
		if fmt.Sprint(cb.args) != "[[35 10 14 1]]" {
			t.Errorf("argumentos do callback: %v", cb.args)
		}
		if tg.health != 288 || k.mana != 60 || k.manaSpent != 120 || k.magLevelPct != 7 {
			t.Errorf("T %d (expected 288), Mana %d, manaSpent %d, %d %%", tg.health, k.mana, k.manaSpent, k.magLevelPct)
		}
		wantEvents(t, "T", only(since(cl["Bob"], markT), "square:", "text:", "addtile:", "effect:", "animated:", "shoot:"),
			[]string{"square:Alice:0", "text:0x17:You lose 12 hitpoints due to an attack by Alice.", fmt.Sprintf("addtile:%d@113,105,7#1", enums.ITEM_SMALLSPLASH),
				"effect:0@113,105,7", "animated:180:12", "shoot:24@110,105,7>113,105,7"})
		wantEvents(t, "K", only(since(cl["Alice"], mark), "icons:", "stats", "say:", "text:"),
			[]string{"text:0x18:You deal 12 damage to Bob.", "icons:8320", "stats", "stats", "say:Alice:1:exori hur@110,105,7"})
		cancelOf := func(rv enums.ReturnValue) string { s, _ := CancelMessage(rv); return "cancel:" + s }
		k.removeConditions(conditionExhaust)
		k.mana = 100
		run := func() []string {
			m := len(cl["Alice"].events())
			if castTarget(g, k, rules, combat, "exori hur") {
				t.Error("I should refuse")
			}
			return only(since(cl["Alice"], m), "cancel:", "effect:", "say:")
		}
		weapon := k.inventory[SLOT_RIGHT]
		k.inventory[SLOT_RIGHT], k.weapon = nil, nil
		wantEvents(t, "no weapon", run(), []string{cancelOf(enums.RET_YOUNEEDAWEAPONTOUSETHISSPELL), "effect:2@110,105,7"})
		k.inventory[SLOT_RIGHT] = weapon
		k.attacked = nil
		wantEvents(t, "no target", run(), []string{cancelOf(enums.RET_YOUCANONLYUSEITONCREATURES), "effect:2@110,105,7"})
		k.attacked = &tg.Creature
		tg.tile.removeCreature(&tg.Creature)
		g.Map.TileAt(pos(116, 105, 7)).addCreature(&tg.Creature)
		wantEvents(t, "a 6 casas", run(), []string{cancelOf(enums.RET_CREATUREISNOTREACHABLE), "effect:2@110,105,7"})
	})
}

func TestSpellEtherealSpear(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 3}, cfx{"Bob", pos(113, 105, 7), 4})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		pl, tg := s.pl("Alice"), s.pl("Bob")
		pl.level, pl.magLevel = 30, 0
		setSkill(pl, enums.SKILL_DIST, 10)
		s.scripts.weapons = map[uint16]*WeaponSpec{2389: distSpec(g, 2389)}
		equip(t, g, pl, SLOT_RIGHT, 2389, 0)
		cb := &fakeValueCB{formula: FORMULA_SKILL, r1: -17.667, r2: -41, ok: true}
		p := NewCombatParams()
		p.Type, p.BlockedByArmor, p.Distance, p.Value = enums.COMBAT_PHYSICALDAMAGE, true, uint8(enums.SHOOT_EFFECT_ETHEREALSPEAR), cb
		rules := SpellRules{Name: "Ethereal Spear", Enabled: true, Aggressive: true, Premium: true, NeedTarget: true, BlockWalls: true,
			Level: 23, Mana: 25, Range: 5, Exhaustion: 2000, Vocations: map[int32]bool{3: true, 7: true}}
		pl.attacked = &tg.Creature
		pl.onAttackedCreature(&tg.Creature)
		tg.onAttacked()
		mark, markT := len(cl["Alice"].events()), len(cl["Bob"].events())
		// Cast before the first think to exclude the paladin's automatic spear attack.
		check := expectRolls(t, g, rs(-41, -17, tools.DistroNormal, -30), rsAny(0, 100, tools.DistroUniform))
		if !castTarget(g, pl, rules, &Combat{Params: p}, "exori con") {
			t.Fatal("The magic was refused")
		}
		check()
		if fmt.Sprint(cb.args) != "[[30 10 25 1]]" {
			t.Errorf("argumentos do callback: %v", cb.args)
		}
		if tg.health != 285 || pl.mana != 75 || pl.manaSpent != 75 || pl.magLevelPct != 4 {
			t.Errorf("T %d (expected 285), Mana %d, manaSpent %d, %d %%", tg.health, pl.mana, pl.manaSpent, pl.magLevelPct)
		}
		wantEvents(t, "T", only(since(cl["Bob"], markT), "square:", "text:", "addtile:", "effect:", "animated:", "shoot:"),
			[]string{"square:Alice:0", "text:0x17:You lose 15 hitpoints due to an attack by Alice.", fmt.Sprintf("addtile:%d@113,105,7#1", enums.ITEM_SMALLSPLASH),
				"effect:0@113,105,7", "animated:180:15", "shoot:27@110,105,7>113,105,7"})
		wantEvents(t, "P", only(since(cl["Alice"], mark), "icons:", "stats", "say:"), []string{"icons:8320", "stats", "stats", "say:Alice:1:exori con@110,105,7"})
		_ = items.ChangeNone
	})
}
