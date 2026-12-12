// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestManaAdvance(t *testing.T) {
	for _, tc := range []struct {
		name      string
		onAdvance func(*Player)
		wantLevel uint32
		wantSpent uint64
	}{
		{"remainder", nil, 4, 500},
		{"reset magic level", func(p *Player) { p.SetMagicLevel(10) }, 10, 0},
		{"spend more mana", func(p *Player) { p.AddSpentMana(700, false) }, 4, 1200},
		{"change vocation", func(p *Player) {
			voc := *p.vocation
			voc.FormulaMultipliers[datapack.MultiplierMana] = 1.25
			p.vocation = &voc
			p.AddSpentMana(700, false)
		}, 4, 1200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				p := e.s.pl("Alice")
				voc := *p.vocation
				voc.FormulaMultipliers[datapack.MultiplierMana] = 2
				p.vocation = &voc
				p.magLevel, p.manaSpent = 3, 200
				next := voc.ReqMana(4)
				calls := 0
				e.h.advanceProbe = func(p *Player) string {
					calls++
					if calls == 1 {
						if p.magLevel != 4 || p.manaSpent != 0 {
							t.Errorf("onAdvance saw magic level %d and mana spent %d, want 4 and 0", p.magLevel, p.manaSpent)
						}
						if tc.onAdvance != nil {
							tc.onAdvance(p)
						}
					}
					return ""
				}
				p.AddSpentMana(uint32(next)+300, false)
				if calls == 0 || p.magLevel != tc.wantLevel || p.manaSpent != tc.wantSpent ||
					p.magLevelPct != percentLevel(tc.wantSpent, p.vocation.ReqMana(tc.wantLevel+1)) {
					t.Errorf("%d callbacks, magic level %d, mana spent %d (%d%%), want level %d and %d mana spent",
						calls, p.magLevel, p.manaSpent, p.magLevelPct, tc.wantLevel, tc.wantSpent)
				}
			})
		})
	}
}

func TestManaAdvanceLimits(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		p := s.pl("Alice")
		voc := *p.vocation
		voc.FormulaMultipliers[datapack.MultiplierMana] = 1
		p.vocation = &voc
		p.magLevel, p.manaSpent = math.MaxUint32-1, math.MaxUint64-1
		p.AddSpentMana(2, false)
		if p.magLevel != math.MaxUint32 || p.manaSpent != 0 {
			t.Errorf("overflowing spend left magic level %d, mana spent %d", p.magLevel, p.manaSpent)
		}
		p.AddSpentMana(1600, false)
		if p.magLevel != math.MaxUint32 || p.manaSpent != 0 {
			t.Errorf("after reaching the cap: magic level %d, mana spent %d", p.magLevel, p.manaSpent)
		}
		p.vocation, p.manaSpent = nil, math.MaxUint64-1
		p.AddSpentMana(2, false)
		if p.manaSpent != math.MaxUint64 {
			t.Errorf("mana spent without a vocation: %d, want %d", p.manaSpent, uint64(math.MaxUint64))
		}
	})
}

func TestSpellChecksResourceCosts(t *testing.T) {
	s, clients := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 1})
	s.must(func() {
		g, p, target := s.g, s.pl("Alice"), &s.pl("Bob").Creature
		p.SetMaxMana(25_165_829)
		p.mana, p.soul = 0, 50

		for _, tc := range []struct{ percent, want int32 }{
			{100, 25_165_829}, {17, 4_278_190}, {math.MaxInt32, math.MaxInt32}, {-100, 0},
		} {
			if got := (SpellRules{ManaPercent: tc.percent}).manaCost(p); got != tc.want {
				t.Errorf("spell at %d%%: mana cost %d, want %d", tc.percent, got, tc.want)
			}
			if got := (&WeaponSpec{ManaPercent: tc.percent}).manaCost(p); got != tc.want {
				t.Errorf("weapon at %d%%: mana cost %d, want %d", tc.percent, got, tc.want)
			}
		}

		rules := SpellRules{Enabled: true, ManaPercent: 100}
		client := clients["Alice"]
		mark := len(client.events())
		if g.CheckSelfSpell(p.id, rules) {
			t.Error("spell accepted with insufficient mana")
		}
		cancel, _ := CancelMessage(enums.RET_NOTENOUGHMANA)
		wantEvents(t, "insufficient mana", only(since(client, mark), "cancel:"), []string{"cancel:" + cancel})

		weapon := meleeSpec(2376, enums.COMBAT_NONE, 0)
		weapon.ManaPercent = 100
		if got := g.playerWeaponCheck(p, weapon, target); got != 0 {
			t.Errorf("weapon accepted with insufficient mana: %d", got)
		}
		p.mana = p.MaxMana()
		if got := g.playerWeaponCheck(p, weapon, target); got != 100 {
			t.Errorf("weapon rejected with enough mana: %d", got)
		}

		p.mana = 0
		g.PostSpell(p.id, SpellRules{Mana: -100, Soul: -5})
		g.paySpellCost(p, math.MaxUint32, math.MaxUint32)
		if p.mana != 0 || p.soul != 50 || p.manaSpent != 0 {
			t.Errorf("invalid costs changed resources: mana %d, soul %d, spent %d", p.mana, p.soul, p.manaSpent)
		}
	})
}

func TestConjureHands(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mana      int32
		soul      int32
		rightCast bool
	}{
		{"one mana payment", conjureRules.Mana, 2, false},
		{"one soul payment", 2 * conjureRules.Mana, 1, false},
		{"two payments", 2 * conjureRules.Mana, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := pos(110, 105, 7)
			s, clients := runeFixture(t, "", cfx{"Alice", at, 1})
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				g.Now = func() int64 { return 10000 }
				p.mana, p.manaMax, p.soul = tc.mana, tc.mana, tc.soul
				left := equip(t, g, p, SLOT_LEFT, uint16(conjureSpec.ReagentID), 1)
				right := equip(t, g, p, SLOT_RIGHT, uint16(conjureSpec.ReagentID), 1)
				rules := conjureRules
				rules.Aggressive = true
				client := clients["Alice"]
				mark := len(client.events())

				if !g.ConjureItem(p.id, rules, conjureSpec) {
					t.Fatal("successful first hand did not finish the cast")
				}
				rightID, payments := uint16(conjureSpec.ReagentID), int32(1)
				if tc.rightCast {
					rightID, payments = conjureSpec.ID, 2
				}
				if left.ID != conjureSpec.ID || right.ID != rightID {
					t.Errorf("hands: left %d, right %d", left.ID, right.ID)
				}
				if p.mana != tc.mana-payments*rules.Mana || p.soul != tc.soul-payments*rules.Soul {
					t.Errorf("mana %d, soul %d after %d payments", p.mana, p.soul, payments)
				}
				if !p.HasCondition(conditionExhaust, exhaustCombat) || !p.HasCondition(conditionInFight, 0) {
					t.Error("completed aggressive cast did not apply exhaustion and in-fight")
				}
				effects := only(since(client, mark), "effect:")
				if len(effects) == 0 || effects[len(effects)-1] != "effect:13@110,105,7" {
					t.Errorf("missing conjuration effect: %v", effects)
				}
			})
		})
	}
}

func TestInstantSpellExhaustion(t *testing.T) {
	const start, exhaustion = 10_000, 1_000
	for _, tc := range []struct {
		name                   string
		elapsed                int64
		wantCast               bool
		wantTarget, wantCaster int32
		wantMana               int32
		wantCancels            int
	}{
		{"before expiration blocks both casts", exhaustion - 1, false, 280, 320, 80, 2},
		{"at expiration blocks both casts", exhaustion, false, 280, 320, 80, 2},
		{"after expiration allows both casts", exhaustion + 1, true, 260, 340, 60, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
			g, client := s.g, clients["Alice"]
			attack := SpellRules{Enabled: true, Aggressive: true, NeedTarget: true, Mana: 10, Exhaustion: exhaustion, Range: -1}
			attackParams := NewCombatParams()
			attackParams.Type = enums.COMBAT_DEATHDAMAGE
			damage := &Combat{Params: attackParams, Formula: CombatFormula{Type: FORMULA_VALUE, MinB: -40, MaxB: -40}}
			heal := SpellRules{Enabled: true, Mana: 10, Exhaustion: exhaustion}
			healParams := NewCombatParams()
			healParams.Type, healParams.Aggressive = enums.COMBAT_HEALING, false
			restore := &Combat{Params: healParams, Formula: CombatFormula{Type: FORMULA_VALUE, MinB: 20, MaxB: 20}}

			s.must(func() {
				alice, bob := s.pl("Alice"), s.pl("Bob")
				alice.attacked = &bob.Creature
				now := clockAt(g, start)
				castHeal := func() bool {
					if !g.CheckSelfSpell(alice.id, heal) || !castOn(g, alice.id, alice.id, restore) {
						return false
					}
					g.PostSpell(alice.id, heal)
					return true
				}

				mark := len(client.events())
				firstAttack := castTarget(g, alice, attack, damage, "exori")
				mustEq(t, "attack group active", alice.HasCondition(conditionExhaust, attack.exhaustType()), true)
				mustEq(t, "healing group still available", alice.HasCondition(conditionExhaust, heal.exhaustType()), false)
				firstHeal := castHeal()
				mustEq(t, "first attack", firstAttack, true)
				mustEq(t, "first healing", firstHeal, true)
				mustEq(t, "target health after first casts", bob.health, 280)
				mustEq(t, "caster health after first casts", alice.health, 320)
				mustEq(t, "mana after first casts", alice.mana, 80)
				wantEvents(t, "first cast feedback", only(since(client, mark), "cancel:"), nil)

				*now = start + tc.elapsed
				mark = len(client.events())
				attacked := castTarget(g, alice, attack, damage, "exori")
				healed := castHeal()
				mustEq(t, "attack", attacked, tc.wantCast)
				mustEq(t, "healing", healed, tc.wantCast)
				mustEq(t, "target health", bob.health, tc.wantTarget)
				mustEq(t, "caster health", alice.health, tc.wantCaster)
				mustEq(t, "mana", alice.mana, tc.wantMana)
				cancel, _ := CancelMessage(enums.RET_YOUAREEXHAUSTED)
				var cancels []string
				for range tc.wantCancels {
					cancels = append(cancels, "cancel:"+cancel)
				}
				wantEvents(t, "spell feedback", only(since(client, mark), "cancel:"), cancels)
			})
		})
	}
}

func TestRuneExhaustion(t *testing.T) {
	const start, exhaustion = 10_000, 1_000
	cancel, _ := CancelMessage(enums.RET_YOUAREEXHAUSTED)
	cancels := []string{"cancel:" + cancel}
	for _, tc := range []struct {
		name                 string
		elapsed              int64
		wantHealth, wantMana int32
		wantCharges          uint16
		wantCancels          []string
	}{
		{"before expiration preserves mana and charges", exhaustion - 1, 280, 90, 2, cancels},
		{"at expiration preserves mana and charges", exhaustion, 280, 90, 2, cancels},
		{"after expiration allows a second use", exhaustion + 1, 260, 80, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
			def := suddenDeath()
			def.rules.Exhaustion, def.rules.Mana = exhaustion, 10
			def.combat.Formula = CombatFormula{Type: FORMULA_VALUE, MinB: -40, MaxB: -40}
			s.must(func() {
				wireRunes(s, map[uint16]*runeDef{2268: def})
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				now := clockAt(g, start)
				rune := giveRune(t, s, alice, 2268, 3)
				use := func() {
					g.PlayerUseBattleWindow(alice.id, position.Position{X: 0xFFFF, Y: uint16(SLOT_LEFT)}, 0, bob.id, rune.Type().ClientID, false)
				}
				use()
				mustEq(t, "health after the first rune", bob.health, 280)
				mustEq(t, "charges after the first rune", rune.ItemCount(), 2)
				mustEq(t, "mana after the first rune", alice.mana, 90)

				// A refused item use also sets the action cooldown, so each offset starts from its own successful cast.
				*now = start + tc.elapsed
				client := clients["Alice"]
				mark := len(client.events())
				use()
				mustEq(t, "health after the second attempt", bob.health, tc.wantHealth)
				mustEq(t, "charges after the second attempt", rune.ItemCount(), tc.wantCharges)
				mustEq(t, "mana after the second attempt", alice.mana, tc.wantMana)
				wantEvents(t, "second attempt", only(since(client, mark), "cancel:"), tc.wantCancels)
			})
		})
	}
}

func TestSpellManaProductAndFloor(t *testing.T) {
	p := &Player{}
	p.player = p
	p.manaMax = 2_147_483_647
	for _, tc := range []struct{ percent, want int32 }{
		{1, 21_474_836},
		{-1, 0},
		{2, 42_949_672},
	} {
		if got := (SpellRules{Mana: 17, ManaPercent: tc.percent}).manaCost(p); got != tc.want {
			t.Errorf("%d to %d %%: %d, expected %d", p.manaMax, tc.percent, got, tc.want)
		}
	}
}

func TestSpellManaCost(t *testing.T) {
	p := &Player{}
	p.player = p
	p.mana, p.manaMax = 10, 50
	p.varStats[enums.STAT_MAXMANA] = 1
	for _, tc := range []struct {
		name    string
		percent int32
		want    int32
	}{
		{"negative fractional percent", -1, 0},
		{"exact negative percentage", -100, 0},
		{"positive fractional percent", 3, 1},
		{"fixed mana cost", 0, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := SpellRules{Mana: 17, ManaPercent: tc.percent}
			if got := rules.manaCost(p); got != tc.want {
				t.Errorf("cost with maximum mana 51 and percentage %d=%d; expected %d", tc.percent, got, tc.want)
			}
		})
	}
}

func TestSpellManaCostWithoutPlayer(t *testing.T) {
	rules := SpellRules{Mana: 17, ManaPercent: -1}
	if got := rules.manaCost(nil); got != 17 {
		t.Errorf("Fixed cost without player=%d; expected 17", got)
	}
}

func TestSpellConditionsAndPersistenceBlob(t *testing.T) {
	s, ca, cb := newCombatPair(t, 112, "ghostModeSpellEffects = false\n")
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		p, op := g.PlayerByID(ca.accepted), g.PlayerByID(cb.accepted)
		light := ConditionSpec{Type: conditionLight, Ticks: 390000, LightLevel: 6, LightColor: 215}
		lightCombat := supportCombat(12, false, light)
		lightRules := SpellRules{Enabled: true, Mana: 20, Exhaustion: 1000}
		hasteRules := SpellRules{Enabled: true, Premium: true, Mana: 60, Exhaustion: 1000}
		if !g.CheckSelfSpell(p.id, lightRules) || !castOn(g, p.id, p.id, lightCombat) {
			t.Error("Light was refused")
		}
		g.PostSpell(p.id, lightRules)
		g.SaySpell(p.id, enums.SPEAK_SAY, "utevo lux", nil)
		if p.mana != 80 || g.CheckSelfSpell(p.id, hasteRules) || p.mana != 80 ||
			ca.count("effect:12@110,105,7") != 2 || cb.count("effect:12@110,105,7") != 2 {
			t.Errorf("Light and Haste refusal: %v | %v", ca.events(), cb.events())
		}
		now += 1000
		if g.CheckSelfSpell(p.id, hasteRules) {
			t.Error("exhaustion should include the timing of the deadline")
		}
		now++
		base := p.StepSpeed()
		haste := ConditionSpec{Type: conditionHaste, Ticks: 33000, MinA: 0.3, MaxA: 0.3, MinB: -24, MaxB: -24}
		hs := supportCombat(12, false, haste)
		start := len(ca.events())
		if !g.CheckSelfSpell(p.id, hasteRules) || !castOn(g, p.id, p.id, hs) {
			t.Error("Haste refused after deadline")
		}
		g.PostSpell(p.id, hasteRules)
		got := ca.events()[start:]
		if len(got) < 5 || !strings.HasPrefix(got[0], "speed:Alice:") || got[1] != "icons:64" ||
			got[2] != "effect:12@110,105,7" || got[3] != got[2] || p.mana != 20 {
			t.Errorf("Order of Haste: %v, Mana %d", got, p.mana)
		}
		faster := p.StepSpeed()
		p.addCondition(haste)
		mustEq(t, "speed after merge", p.StepSpeed(), faster)
		haste.SubID = 9
		p.addCondition(haste)
		p.conditionSuppressions = conditionHaste
		p.SendIcons()
		if p.HasCondition(conditionHaste, anyConditionSubID) || lastEvent(ca) != "icons:0" {
			t.Error("Haste suppression")
		}
		p.conditionSuppressions = 0
		if !p.HasCondition(conditionHaste, 9) || !p.HasCondition(conditionHaste, anyConditionSubID) {
			t.Error("selection by subID or joker")
		}
		now += 33001
		p.SendIcons()
		if p.HasCondition(conditionHaste, anyConditionSubID) || lastEvent(ca) != "icons:64" {
			t.Error("icons should include Haste won until think")
		}
		p.tickConditions(500)
		if p.StepSpeed() != base || lastEvent(ca) != "icons:0" {
			t.Error("expiration did not restore speed and icons")
		}
		p.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotBeSeen}
		blueBefore := cb.count("effect:12@110,105,7")
		castOn(g, p.id, p.id, lightCombat)
		if cb.count("effect:12@110,105,7") != blueBefore {
			t.Error("ghost has emitted impacts with disabled option")
		}
		var err error
		g.Config, err = g.Config.WithBool(config.GhostSpellEffects, true)
		if err != nil {
			t.Error(err)
		} else {
			castOn(g, p.id, p.id, lightCombat)
			if cb.count("effect:12@110,105,7") != blueBefore+2 {
				t.Error("ghost did not produce two impacts with the option enabled")
			}
		}
		castOn(g, op.id, op.id, lightCombat)
		now += 65000
		op.tickConditions(65000)
		if op.CreatureLight().Level != 5 || p.CreatureLight().Level != 6 {
			t.Error("Light instances were not independent")
		}
		now += 390000
		op.tickConditions(500)
		if op.CreatureLight().Level != op.itemsLight.Level {
			t.Error("Light did not restore equipment light")
		}
	})
	t.Run("blob", func(t *testing.T) {
		g := NewGame(nil, nil)
		g.Now = func() int64 { return 1000 }
		p := g.newPlayer("Alice", nil)
		opaque := (&activeCondition{ConditionSpec: ConditionSpec{Type: conditionManaShield, ID: enums.CONDITIONID_DEFAULT, Ticks: 300}}).appendBlob(nil)
		opaque = append(opaque[:len(opaque)-1], 22, 1, 0, 0, 0, conditionAttrEnd) // Incompatible attribute with a known width.
		tail := []byte{1, 2, 3, 4, 5, 71, 254, 11}
		rec := p.toRecord()
		rec.Conditions = append(append([]byte(nil), opaque...), tail...)
		p.rec = &rec
		p.restoreConditions()
		if !bytes.Equal(p.conditionBlob(), opaque) {
			t.Fatal("save must store opaque body and discard invalid header")
		}
		p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: exhaustHealing, Ticks: 1000})
		p.addCondition(ConditionSpec{Type: conditionLight, ID: enums.CONDITIONID_COMBAT, LightLevel: 6, Ticks: 390000})
		p.tickConditions(500)
		out := p.toRecord()
		want := []byte{1, 0, 16, 0, 0, 2, 255, 255, 255, 255, 3, 244, 1, 0, 0, 26, 0, 0, 0, 0, 27, 2, 0, 0, 0, 254}
		if !bytes.Equal(out.Conditions, append(append([]byte(nil), opaque...), want...)) {
			t.Fatalf("saved blob %x", out.Conditions)
		}
		q := g.newPlayer("Alice", nil)
		q.rec = &out
		q.restoreConditions()
		if !q.HasCondition(conditionExhaust, exhaustHealing) || !bytes.Equal(q.conditionBlob(), out.Conditions) {
			t.Error("exhaustion and the opaque body did not survive the reload")
		}
	})
}

func TestRuneSuddenDeath(t *testing.T) {
	for _, tc := range []struct {
		name         string
		battleWindow bool
	}{
		{name: "battle", battleWindow: true},
		{name: "aim"},
	} {
		s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(114, 105, 7), 4})
		wireRunes(s, map[uint16]*runeDef{2268: suddenDeath()})
		s.do(func() {
			g := s.g
			now := int64(10000)
			g.Now = func() int64 { return now }
			alice, bob := s.pl("Alice"), s.pl("Bob")
			rune := giveRune(t, s, alice, 2268, 3)
			sprite := rune.Type().ClientID
			markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
			check := expectRolls(t, g, rs(-129, -174, tools.DistroNormal, -150), rsAny(0, 100, tools.DistroUniform))
			from := position.Position{X: 0xFFFF, Y: 6, Z: 0}
			if tc.battleWindow {
				g.PlayerUseBattleWindow(alice.id, from, 0, bob.id, sprite, false)
			} else {
				g.PlayerUseItemEx(alice.id, from, 0, sprite, bob.Position(), 0, 0, false)
			}
			check()
			if bob.health != 225 {
				t.Errorf("%s: life of T %d, expected 225 (−150 / 2=75)", tc.name, bob.health)
			}
			if alice.nextAction != now+950 {
				t.Errorf("%s: nextAction %d, expected %d (0x84 / 0x83 record + 950)", tc.name, alice.nextAction, now+950)
			}
			evB := since(cl["Bob"], markB)
			wantEvents(t, tc.name+": target", only(evB, "square:", "text:", "animated:", "effect:", "shoot:"),
				[]string{"square:Alice:0", "text:0x17:You lose 75 hitpoints due to an attack by Alice.", "effect:38@114,105,7", "animated:108:75",
					"effect:17@114,105,7", "shoot:31@110,105,7>114,105,7"})
			wantEvents(t, tc.name+": target combat effects", only(evB, "icons:", "skull:"), []string{"skull:Alice:3", "icons:128"})
			evA := since(cl["Alice"], markA)
			wantEvents(t, tc.name+": caster", only(evA, "icons:", "skull:", "text:", "updinv:", "reminv:"),
				[]string{"icons:128", "icons:8320", "skull:Alice:3", "text:0x18:You deal 75 damage to Bob.", "icons:8320", "updinv:6:2268:2"})
			if rune.ItemCount() != 2 {
				t.Errorf("%s: %d charge, expected 2", tc.name, rune.ItemCount())
			}
			if !alice.HasCondition(conditionExhaust, exhaustCombat) || alice.mana != 100 {
				t.Errorf("%s: exhaustion or mana: %v %d", tc.name, alice.HasCondition(conditionExhaust, exhaustCombat), alice.mana)
			}
			wantEvents(t, tc.name+": rune charge", only(evA[len(evA)-3:], "stats", "updinv:"), []string{"stats", "updinv:6:2268:2", "stats"})
		})
	}
}

func TestRuneUltimateHealing(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 2}, cfx{"Bob", pos(113, 105, 7), 4})
	p := NewCombatParams()
	p.Type = enums.COMBAT_HEALING
	p.Aggressive = false
	p.Impact = uint8(enums.MAGIC_EFFECT_WRAPS_BLUE)
	p.Dispel = conditionParalyze
	uh := &runeDef{
		rules:      SpellRules{Name: "Ultimate Healing", Enabled: true, Rune: true, NeedTarget: true, BlockWalls: true, Level: 24, MagicLevel: 4, Exhaustion: 1000, Range: -1},
		combat:     &Combat{Params: p, Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: 1, MaxA: 1, MinL: 5, MaxL: 5, MinM: 10, MaxM: 12}},
		hasCharges: true,
	}
	wireRunes(s, map[uint16]*runeDef{2273: uh})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		bob.health = 200
		rune := giveRune(t, s, alice, 2273, 1)
		markA, markB := len(cl["Alice"].events()), len(cl["Bob"].events())
		check := expectRolls(t, g, rs(159, 189, tools.DistroNormal, 170))
		g.PlayerUseBattleWindow(alice.id, position.Position{X: 0xFFFF, Y: 6}, 0, bob.id, rune.Type().ClientID, false)
		check()
		if bob.health != 370 {
			t.Errorf("%d life, expected 370", bob.health)
		}
		wantEvents(t, "T2", only(since(cl["Bob"], markB), "health:", "stats", "square:", "text:", "animated:", "effect:", "shoot:"),
			[]string{"health:Bob:370", "stats", "effect:12@113,105,7"})
		evA := since(cl["Alice"], markA)
		wantEvents(t, "D", only(evA, "icons:", "reminv:", "stats", "updinv:"), []string{"icons:0", "reminv:6", "stats"})
		if !alice.HasCondition(conditionExhaust, exhaustHealing) || alice.HasCondition(conditionInFight, 0) {
			t.Error("HEALING exhaustion without inFight")
		}
	})
}

func TestRuneGreatFireball(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(114, 105, 7), 4})
	p := NewCombatParams()
	p.Type = enums.COMBAT_FIREDAMAGE
	p.Impact = uint8(enums.MAGIC_EFFECT_HITBY_FIRE)
	p.Distance = uint8(enums.SHOOT_EFFECT_FIRE)
	gfb := &runeDef{
		rules: SpellRules{Name: "Great Fireball", Enabled: true, Aggressive: true, Rune: true, BlockingSolid: true, BlockWalls: true, Level: 30, MagicLevel: 4,
			Exhaustion: 2000, Range: -1},
		combat: &Combat{Params: p, Area: NewCombatArea(areaCircle3x3, nil),
			Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MinL: 5, MaxL: 5, MinM: 1.4, MaxM: 2.8, MinC: -40, MaxC: -70}},
		hasCharges: true,
	}
	wireRunes(s, map[uint16]*runeDef{2304: gfb})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		rune := giveRune(t, s, alice, 2304, 4)
		mark := len(cl["Alice"].events())
		markB := len(cl["Bob"].events())
		check := expectRolls(t, g, rs(-40, -70, tools.DistroNormal, -55), rsAny(0, 100, tools.DistroUniform))
		g.PlayerUseItemEx(alice.id, position.Position{X: 0xFFFF, Y: 6}, 0, rune.Type().ClientID, bob.Position(), 0, 0, false)
		check()
		if bob.health != 273 {
			t.Errorf("T loses %d, expected 27 (−55 / 2 truncated to zero)", 300-bob.health)
		}
		if alice.health != 300 {
			t.Error("The launcher is out of the area")
		}
		evB := since(cl["Bob"], markB)
		fires := only(evB, "effect:15@")
		if len(fires) != 38 {
			t.Errorf("HITBY_FIRE %d effects, expected Tile 37 + Damage 1 effects", len(fires))
		}
		wantFirst := []string{"effect:15@113,102,7", "effect:15@114,102,7", "effect:15@115,102,7"}
		wantEvents(t, "first row", fires[:3], wantFirst)
		wantEvents(t, "hooks and T exits", only(evB, "square:", "text:", "animated:"),
			[]string{"square:Alice:0", "text:0x17:You lose 27 hitpoints due to an attack by Alice.", "animated:192:27"})
		if last := lastOf(only(since(cl["Alice"], mark), "shoot:")); last != "shoot:3@110,105,7>114,105,7" {
			t.Errorf("0x85: %s", last)
		}
		if rune.ItemCount() != 3 {
			t.Errorf("charges %d, expected 3", rune.ItemCount())
		}
		_ = fmt.Sprint
		_ = items.ChangeNone
	})
}

func TestRuneHeavyMagicMissile(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(114, 105, 7), 4})
	p := NewCombatParams()
	p.Type = enums.COMBAT_ENERGYDAMAGE
	p.Impact = uint8(enums.MAGIC_EFFECT_ENERGY_DAMAGE)
	p.Distance = uint8(enums.SHOOT_EFFECT_ENERGYBALL)
	hmm := &runeDef{
		rules: SpellRules{Name: "Heavy Magic Missile", Enabled: true, Aggressive: true, Rune: true, NeedTarget: true, BlockingSolid: true, BlockWalls: true,
			Level: 25, MagicLevel: 3, Exhaustion: 2000, Range: -1},
		combat:     &Combat{Params: p, Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MaxB: -10, MinL: 5, MaxL: 5, MinM: 1.2, MaxM: 2, MinC: -20, MaxC: -40}},
		hasCharges: true,
	}
	wireRunes(s, map[uint16]*runeDef{2311: hmm})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		rune := giveRune(t, s, alice, 2311, 10)
		markB := len(cl["Bob"].events())
		check := expectRolls(t, g, rs(-27, -49, tools.DistroNormal, -40), rsAny(0, 100, tools.DistroUniform))
		g.PlayerUseBattleWindow(alice.id, position.Position{X: 0xFFFF, Y: 6}, 0, bob.id, rune.Type().ClientID, false)
		check()
		if bob.health != 280 || rune.ItemCount() != 9 {
			t.Errorf("health %d (expected 280), charges %d (expected 9)", bob.health, rune.ItemCount())
		}
		wantEvents(t, "T", only(since(cl["Bob"], markB), "animated:", "effect:", "shoot:"),
			[]string{"effect:11@114,105,7", "animated:154:20", "effect:11@114,105,7", "shoot:35@110,105,7>114,105,7"})
	})
}

func TestRuneRefusals(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(114, 105, 7), 4})
	wireRunes(s, map[uint16]*runeDef{2268: suddenDeath()})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		rune := giveRune(t, s, alice, 2268, 3)
		sprite := rune.Type().ClientID
		from := position.Position{X: 0xFFFF, Y: 6}
		text := func(rv enums.ReturnValue) string { s, _ := CancelMessage(rv); return "cancel:" + s }
		step := func(f func()) []string {
			mark := len(cl["Alice"].events())
			f()
			return only(since(cl["Alice"], mark), "cancel:", "effect:", "text:", "icons:", "updinv:", "reminv:")
		}
		noRolls := func() func() { return expectRolls(t, g) }

		alice.level = 20
		check := noRolls()
		got := step(func() { g.PlayerUseBattleWindow(alice.id, from, 0, bob.id, sprite, false) })
		check()
		wantEvents(t, "level", got, []string{text(enums.RET_NOTENOUGHLEVEL), "effect:2@110,105,7"})
		if rune.ItemCount() != 3 || bob.health != 300 || alice.HasCondition(conditionExhaust, exhaustCombat) {
			t.Error("the refusal by level should have no effect")
		}
		alice.level = 45
		alice.nextAction = 0

		check = expectRolls(t, g, rs(-129, -174, tools.DistroNormal, -150), rsAny(0, 100, tools.DistroUniform))
		g.PlayerUseBattleWindow(alice.id, from, 0, bob.id, sprite, false)
		check()
		// The 950 ms use cooldown passes before the 2000 ms spell exhaustion.
		now += 1000
		check = noRolls()
		got = step(func() { g.PlayerUseBattleWindow(alice.id, from, 0, bob.id, sprite, false) })
		check()
		wantEvents(t, "exhausted", got, []string{text(enums.RET_YOUAREEXHAUSTED)})
		if rune.ItemCount() != 2 {
			t.Errorf("charges %d, expected 2", rune.ItemCount())
		}
		now += 5000
		alice.removeConditions(conditionExhaust)

		check = noRolls()
		got = step(func() {
			g.PlayerUseItemEx(alice.id, from, 0, sprite, pos(112, 105, 7), 0, 0, false)
		})
		check()
		wantEvents(t, "empty tile", got, []string{text(enums.RET_CANONLYUSETHISRUNEONCREATURES), "effect:2@110,105,7"})
		now += 2000

		// The inventory target is refused before the hotkey message or cooldown.
		alice.nextAction = 0
		check = noRolls()
		got = step(func() {
			g.PlayerUseItemEx(alice.id, from, 0, sprite, position.Position{X: 0xFFFF, Y: 5}, 0, 0, false)
		})
		check()
		wantEvents(t, "to the inventory", got, []string{text(enums.RET_CANONLYUSETHISRUNEONCREATURES)})
		if alice.nextAction != 0 {
			t.Errorf("the refusal recorded cooldown: %d", alice.nextAction)
		}

		bob.tile.removeCreature(&bob.Creature)
		g.Map.TileAt(pos(120, 105, 7)).addCreature(&bob.Creature)
		check = noRolls()
		got = step(func() { g.PlayerUseBattleWindow(alice.id, from, 0, bob.id, sprite, false) })
		check()
		if len(got) != 0 {
			t.Errorf("Target outside 7 × 5 should return silent: %v", got)
		}
		bob.tile.removeCreature(&bob.Creature)
		g.Map.TileAt(pos(114, 105, 7)).addCreature(&bob.Creature)

		alice.secure = SECUREMODE_ON
		check = noRolls()
		got = step(func() { g.PlayerUseBattleWindow(alice.id, from, 0, bob.id, sprite, false) })
		check()
		wantEvents(t, "secure mode", got, []string{text(enums.RET_TURNSECUREMODETOATTACKUNMARKEDPLAYERS), "effect:2@110,105,7"})
		alice.secure = SECUREMODE_OFF
		now += 5000

		alice.nextAction = 0
		rune2 := mustItem(t, g, 2268, 1)
		if rv, _ := g.AddPlayerItem(alice, rune2, true, SLOT_WHEREEVER); rv != enums.RET_NOERROR {
			t.Fatalf("second stack: %d", rv)
		}
		g.Config, _ = g.Config.WithBool(config.AimbotHotkeyEnabled, true)
		got = step(func() {
			g.PlayerUseItemEx(alice.id, position.Position{X: 0xFFFF}, 0, sprite, pos(112, 105, 7), 0, 0, true)
		})
		// The hotkey message counts all stacks and precedes the cooldown check.
		want := fmt.Sprintf("text:%#x:Using one of 3 %s...", int32(enums.MSG_INFO_DESCR), rune.pluralName())
		if len(got) == 0 || got[0] != want {
			t.Errorf("Hotkey: %v, expected %q first", got, want)
		}
	})
}

func TestConjureRuneConsumesSingleReagentAndResources(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		alice := s.pl("Alice")
		alice.mana, alice.manaMax, alice.soul = 200, 200, 50
		reagent := equip(t, g, alice, SLOT_LEFT, 2260, 1)
		mark := len(cl["Alice"].events())
		if !g.ConjureItem(alice.id, conjureRules, conjureSpec) {
			t.Fatal("ConjureItem returned false")
		}
		g.SaySpell(alice.id, enums.SPEAK_SAY, "adori min vis", nil)
		wantEvents(t, "conjure", only(since(cl["Alice"], mark), "stats", "updinv:", "icons:", "effect:", "say:"),
			[]string{"stats", "updinv:6:2287:10", "stats", "stats", "stats", "stats", "icons:0", "effect:13@110,105,7", "say:Alice:1:adori min vis@110,105,7"})
		if reagent.ID != 2287 || reagent.ItemCount() != 10 || alice.mana != 80 || alice.soul != 49 || alice.manaSpent != 360 || alice.magLevelPct != 5 {
			t.Errorf("item %d×%d, mana %d, soul %d, manaSpent %d (%d%%)", reagent.ID, reagent.ItemCount(), alice.mana, alice.soul, alice.manaSpent, alice.magLevelPct)
		}
		if !alice.HasCondition(conditionExhaust, exhaustHealing) {
			t.Error("HEALING exhaustion (conjure is not aggressive)")
		}
		alice.removeConditions(conditionExhaust)
		alice.mana, alice.soul = 200, 50
		g.RemoveItem(reagent, -1)
		mark = len(cl["Alice"].events())
		if g.ConjureItem(alice.id, conjureRules, conjureSpec) {
			t.Error("without a reagent should refuse")
		}
		cancel, _ := CancelMessage(enums.RET_YOUNEEDAMAGICITEMTOCASTSPELL)
		wantEvents(t, "no reagent", only(since(cl["Alice"], mark), "cancel:", "effect:", "say:"), []string{"cancel:" + cancel, "effect:2@110,105,7"})
		pile := mustItem(t, g, 2260, 2)
		g.AddPlayerItem(alice, pile, true, SLOT_LEFT)
		mark = len(cl["Alice"].events())
		if g.ConjureItem(alice.id, conjureRules, conjureSpec) {
			t.Error("a stack of 2 should refuse")
		}
		cancel, _ = CancelMessage(enums.RET_YOUNEEDTOSPLITYOURSPEARS)
		wantEvents(t, "stack", only(since(cl["Alice"], mark), "cancel:", "effect:"), []string{"cancel:" + cancel, "effect:2@110,105,7"})
		alice.tile.SetFlag(TILESTATE_HARDCOREZONE)
		mark = len(cl["Alice"].events())
		g.ConjureItem(alice.id, conjureRules, conjureSpec)
		cancel, _ = CancelMessage(enums.RET_CANNOTCONJUREITEMHERE)
		wantEvents(t, "hardcore", only(since(cl["Alice"], mark), "cancel:", "effect:"), []string{"cancel:" + cancel, "effect:2@110,105,7"})
		alice.tile.ResetFlag(TILESTATE_HARDCOREZONE)
	})
}

// A uint32 reagent ID can share its low 16 bits with an item or the zero sentinel.
func TestConjureWideReagent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reagentID uint32
	}{
		{"same low bits as the reagent", (1 << 16) + 2260},
		{"same low bits as zero", 1 << 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1})
			s.do(func() {
				g, alice := s.g, s.pl("Alice")
				g.Now = func() int64 { return 10000 }
				alice.mana, alice.manaMax, alice.soul = 200, 200, 50
				left := equip(t, g, alice, SLOT_LEFT, 2260, 1)
				right := equip(t, g, alice, SLOT_RIGHT, 2260, 1)
				itemsOnTile := len(alice.tile.Items())
				client := clients["Alice"]
				mark := len(client.events())

				spec := conjureSpec
				spec.ReagentID = tc.reagentID
				if g.ConjureItem(alice.id, conjureRules, spec) {
					t.Error("Incompatible reagent should refuse")
				}
				if alice.inventory[SLOT_LEFT] != left || alice.inventory[SLOT_RIGHT] != right ||
					left.ID != 2260 || right.ID != 2260 || left.ItemCount() != 1 || right.ItemCount() != 1 {
					t.Error("the refusal should preserve the reagents of both hands.")
				}
				if alice.ItemCount(spec.ID, -1) != 0 || len(alice.tile.Items()) != itemsOnTile {
					t.Error("the refusal created item in the inventory or on the floor")
				}
				if alice.mana != 200 || alice.soul != 50 || alice.manaSpent != 0 || alice.HasCondition(conditionExhaust, exhaustHealing) {
					t.Errorf("cost after refusal: mana=%d soul=%d mana spent=%d", alice.mana, alice.soul, alice.manaSpent)
				}
				cancel, _ := CancelMessage(enums.RET_YOUNEEDAMAGICITEMTOCASTSPELL)
				wantEvents(t, "incompatible reagent", since(client, mark), []string{"cancel:" + cancel, "effect:2@110,105,7"})
			})
		})
	}
}

func TestRuneChargeOnGround(t *testing.T) {
	s, cl := runeFixture(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(114, 105, 7), 4})
	wireRunes(s, map[uint16]*runeDef{2268: suddenDeath()})
	s.do(func() {
		g := s.g
		g.Now = func() int64 { return 10000 }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		at := pos(111, 105, 7)
		rune := mustItem(t, g, 2268, 3)
		g.Map.TileAt(at).InternalAddItem(rune)
		mark := len(cl["Alice"].events())
		check := expectRolls(t, g, rs(-129, -174, tools.DistroNormal, -150), rsAny(0, 100, tools.DistroUniform))
		g.PlayerUseBattleWindow(alice.id, at, 1, bob.id, rune.Type().ClientID, false)
		check()
		if rune.ItemCount() != 2 || bob.health != 225 {
			t.Fatalf("charges %d, health %d", rune.ItemCount(), bob.health)
		}
		ev := since(cl["Alice"], mark)
		wantEvents(t, "charge on the ground", only(ev, "updtile:", "updinv:", "reminv:"), []string{fmt.Sprintf("updtile:2268@111,105,7#%d:2", g.Map.TileAt(at).clientIndexOfItem(rune, alice))})
		if n := len(only(ev, "stats")); n != 0 {
			t.Errorf("The charge on the ground does not send 0xA0: %d", n)
		}
	})
}
