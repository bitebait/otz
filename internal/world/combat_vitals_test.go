// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestDamageInKCombatText(t *testing.T) {
	s, clients := combatScenario(t, "modifyDamageInK = true\nshowHealingDamage = true", cfx{"Alice", pos(110, 105, 7), 4})
	stock := testConfig(t, "showHealingDamage = true")
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		cl := clients["Alice"]
		for _, tc := range []struct {
			change int32
			want   string
		}{
			{-999, "999"}, {-1000, "1k"}, {-1500, "1.5k"}, {-10000, "10k"},
			{1500, "+1.5k"}, {math.MaxInt32, "+2147483k"}, {-math.MaxInt32, "2147483k"},
		} {
			p.health, p.healthMax = math.MaxInt32, math.MaxInt32
			if tc.change > 0 {
				p.health = 0
			}
			start := len(cl.events())
			g.combatChangeHealth(enums.COMBAT_FIREDAMAGE, nil, &p.Creature, tc.change, enums.MAGIC_EFFECT_FIRE_AREA, enums.COLOR_RED, true)
			got := only(since(cl, start), "animated:")
			if len(got) != 1 || !strings.HasSuffix(got[0], ":"+tc.want) {
				t.Errorf("health change %d: %v, want %q", tc.change, got, tc.want)
			}
			health := tc.change
			if tc.change < 0 {
				health = math.MaxInt32 + tc.change
			}
			if p.health != health {
				t.Errorf("health change %d: HP=%d, want %d", tc.change, p.health, health)
			}
		}
		p.health, p.manaMax, p.mana = 300, 4000, 2000
		start := len(cl.events())
		g.combatChangeMana(nil, &p.Creature, -1500)
		g.combatChangeMana(nil, &p.Creature, 1500)
		got := only(since(cl, start), "animated:")
		if len(got) != 2 || !strings.HasSuffix(got[0], ":1.5k") || !strings.HasSuffix(got[1], ":+1.5k") || p.mana != 2000 {
			t.Errorf("mana text or amount changed: %v, remaining %d", got, p.mana)
		}
		g.Config = stock
		start = len(cl.events())
		g.combatChangeMana(nil, &p.Creature, -1500)
		g.combatChangeMana(nil, &p.Creature, 1500)
		got = only(since(cl, start), "animated:")
		if len(got) != 2 || !strings.HasSuffix(got[0], ":1500") || !strings.HasSuffix(got[1], ":+1500") {
			t.Errorf("stock text: %v", got)
		}
	})
}

func TestCombatDamageTypesSelectImpactAndTextColor(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Bob"].verbose = true
		cases := []struct {
			name   string
			t      enums.CombatType
			effect enums.MagicEffect
			color  enums.Color
		}{
			{"physical/blood", enums.COMBAT_PHYSICALDAMAGE, enums.MAGIC_EFFECT_DRAW_BLOOD, enums.COLOR_RED},
			{"energy", enums.COMBAT_ENERGYDAMAGE, enums.MAGIC_EFFECT_ENERGY_DAMAGE, enums.COLOR_PURPLE},
			{"earth", enums.COMBAT_EARTHDAMAGE, enums.MAGIC_EFFECT_POISON_RINGS, enums.COLOR_LIGHTGREEN},
			{"fire", enums.COMBAT_FIREDAMAGE, enums.MAGIC_EFFECT_HITBY_FIRE, enums.COLOR_ORANGE},
			{"ice", enums.COMBAT_ICEDAMAGE, enums.MAGIC_EFFECT_ICEATTACK, enums.COLOR_TEAL},
			{"sagrado", enums.COMBAT_HOLYDAMAGE, enums.MAGIC_EFFECT_HOLYDAMAGE, enums.COLOR_YELLOW},
			{"death", enums.COMBAT_DEATHDAMAGE, enums.MAGIC_EFFECT_SMALLCLOUDS, enums.COLOR_DARKRED},
			{"afogamento", enums.COMBAT_DROWNDAMAGE, enums.MAGIC_EFFECT_LOSE_ENERGY, enums.COLOR_LIGHTBLUE},
			{"life drain", enums.COMBAT_LIFEDRAIN, enums.MAGIC_EFFECT_WRAPS_RED, enums.COLOR_RED},
		}
		for _, tc := range cases {
			bob.health = 300
			params := NewCombatParams()
			params.Type = tc.t
			params.Impact = combatEffectNone
			mark := len(cl["Bob"].events())
			check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
			if !g.CombatHealth(alice.id, bob.id, -10, -10, params) {
				t.Fatalf("%s: CombatHealth", tc.name)
			}
			check()
			if bob.health != 295 {
				t.Errorf("%s: %d life, expected 295", tc.name, bob.health)
			}
			ev := since(cl["Bob"], mark)
			want := []string{fmt.Sprintf("effect:%d@112,105,7", tc.effect), fmt.Sprintf("animated:%d:5", tc.color)}
			if tc.t == enums.COMBAT_PHYSICALDAMAGE {
				want = append([]string{fmt.Sprintf("addtile:%d@112,105,7#1", enums.ITEM_SMALLSPLASH)}, want...)
			}
			wantEvents(t, tc.name, only(ev, "addtile:", "effect:", "animated:"), want)
		}
		bob.health = 300
		params := NewCombatParams()
		params.Type = enums.COMBAT_FIREDAMAGE
		mark, markA := len(cl["Bob"].events()), len(cl["Alice"].events())
		check := expectRolls(t, g)
		g.CombatHealth(0, bob.id, -10, -10, params)
		check()
		if bob.health != 290 || !cl["Bob"].has("You lose 10 hitpoints.") || len(only(since(cl["Bob"], mark), "square:")) != 0 ||
			len(only(since(cl["Alice"], markA), "text:")) != 0 {
			t.Errorf("no caster: life %d, %v", bob.health, since(cl["Bob"], mark))
		}
		bob.health = 300
		check = expectRolls(t, g)
		if !g.CombatHealth(bob.id, bob.id, -10, -10, params) || bob.health != 300 {
			t.Error("aggressive against yourself")
		}
		check()
		bob.group = nil
		for _, tc := range []struct {
			t      enums.CombatType
			effect enums.MagicEffect
		}{{enums.COMBAT_FIREDAMAGE, enums.MAGIC_EFFECT_BLOCKHIT}, {enums.COMBAT_LIFEDRAIN, enums.MAGIC_EFFECT_POFF}} {
			bob.group = immuneGroup()
			params.Type = tc.t
			mark := len(cl["Bob"].events())
			g.CombatHealth(alice.id, bob.id, -10, -10, params)
			wantEvents(t, "immune", only(since(cl["Bob"], mark), "effect:"), []string{fmt.Sprintf("effect:%d@112,105,7", tc.effect)})
			if bob.health != 300 {
				t.Errorf("Immune lost life: %d", bob.health)
			}
		}
	})
}

func TestDamageRatioUsesUnsignedTotals(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		g.Config = testConfig(t, "rateExperience = 1\nrateStaminaAboveNormal = 1\ndeathListRequiredTime = 60000\n")
		typ := &datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20, Experience: 100}
		clock := clockAt(g, 1000)
		kill := func(name string, wantAlice, wantBob uint64, damage func(*Creature)) {
			t.Helper()
			rat := g.newMonster(typ)
			rat.skillLoss = true
			if !g.placeNewMonster(rat, pos(109, 105, 7), false, false, false) {
				t.Errorf("%s: monster not placed", name)
				return
			}
			damage(rat)
			rat.health = 0
			beforeAlice, beforeBob := alice.Experience(), bob.Experience()
			if !g.creatureOnDeath(rat) {
				t.Errorf("%s: monster death failed", name)
				return
			}
			if a, b := alice.Experience()-beforeAlice, bob.Experience()-beforeBob; a != wantAlice || b != wantBob {
				t.Errorf("%s: XP Alice / Bob=%d / %d, expected %d / %d", name, a, b, wantAlice, wantBob)
			}
		}
		kill("empty damage map", 0, 0, func(*Creature) {})
		kill("total zero", 0, 0, func(rat *Creature) {
			rat.addDamagePoints(&alice.Creature, 0)
		})
		kill("above the int32 limit", 99, 0, func(rat *Creature) {
			rat.addDamagePoints(&alice.Creature, math.MaxInt32)
			rat.addDamagePoints(&alice.Creature, 1)
			rat.addDamagePoints(&bob.Creature, 1)
			if killers := rat.getKillers(); len(killers) != 2 || killers[1].killer != &alice.Creature || killers[1].damage != math.MinInt32 {
				t.Errorf("DeathEntry must continue i 32: %v", killers)
			}
		})
		kill("uint32 wraps to zero", 0, 100, func(rat *Creature) {
			rat.addDamagePoints(&alice.Creature, math.MaxInt32)
			rat.addDamagePoints(&alice.Creature, math.MaxInt32)
			rat.addDamagePoints(&alice.Creature, 2)
			rat.addDamagePoints(&bob.Creature, 1)
		})
		kill("30/70 split with the old input", 30, 70, func(rat *Creature) {
			rat.addDamagePoints(&bob.Creature, 70)
			*clock += 60_001
			rat.addDamagePoints(&alice.Creature, 30)
			if killers := rat.getKillers(); len(killers) != 1 || killers[0].killer != &alice.Creature {
				t.Errorf("old entry still appears in the death list: %v", killers)
			}
		})
		summon := g.newMonster(typ)
		summon.setMaster(&alice.Creature)
		if !g.placeNewMonster(summon, pos(108, 105, 7), false, false, false) {
			t.Error("summon not placed")
			return
		}
		kill("summon damage", 12, 75, func(rat *Creature) {
			rat.drainHealth(summon, enums.COMBAT_PHYSICALDAMAGE, 10)
			if got := rat.damageMap[summon.id].total; got != 10 || len(rat.damageMap) != 1 {
				t.Errorf("summon damage: record=%v, expected 10 only for %d", rat.damageMap, summon.id)
			}
			rat.addDamagePoints(&bob.Creature, 30)
		})
		kill("atacante offline", 30, 0, func(rat *Creature) {
			rat.addDamagePoints(&bob.Creature, 70)
			g.PlayerLogout(bob.id)
			if g.CreatureByID(bob.id) != nil {
				t.Error("Bob is still in the world after logout")
			}
			rat.addDamagePoints(&alice.Creature, 30)
		})
		kill("ID zero", 25, 0, func(rat *Creature) {
			rat.addDamagePoints(&alice.Creature, 30)
			rat.addDamagePoints(nil, 90)
		})
	})
}

func TestNPCHealingText(t *testing.T) {
	const settings = "showHealingDamage = true\nshowHealingDamageForMonsters = false"
	s, clients := combatScenario(t, settings, cfx{"Alice", pos(110, 105, 7), 4})
	def := loadCommerceNPC(t)
	g := s.g
	stock := g.Config
	observer := clients["Alice"]
	var npc, monster, player *Creature
	s.must(func() {
		npc = &npcAt(t, g, def, pos(111, 105, 7)).Creature
		player = &s.pl("Alice").Creature
		rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 10, HealthMax: 10})
		if g.placeCreature(rat, pos(112, 105, 7), false) {
			monster = rat
		}
	})
	if monster == nil {
		t.Fatal("could not place the monster")
	}
	for _, tc := range []struct {
		name       string
		target     *Creature
		amount     int32
		text       string
		abbreviate bool
	}{
		{"NPC", npc, 7, "+7", false},
		{"NPC abbreviated", npc, 1500, "+1.5k", true},
		{"player", player, 7, "+7", false},
		{"monster", monster, 7, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := stock
			if tc.abbreviate {
				if _, ok := any(stock).(interface{ DamageInK() bool }); !ok {
					t.Skip("requires modifyDamageInK from the AutoLoot lot")
				}
				cfg = testConfig(t, settings+"\nmodifyDamageInK = true")
			}
			s.must(func() {
				g.Config = cfg
				defer func() { g.Config = stock }()
				target := tc.target
				target.health, target.healthMax = 1, 3000
				target.mana, target.manaMax = 1, 3000
				mark := len(observer.events())
				g.CreatureAddHealth(target, tc.amount, enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
				g.CreatureAddMana(target, tc.amount, true)
				var want []string
				if tc.text != "" {
					want = []string{"animated:18:" + tc.text, "animated:112:" + tc.text}
				}
				wantEvents(t, tc.name, only(since(observer, mark), "animated:"), want)
				if want := 1 + tc.amount; target.health != want || target.mana != want {
					t.Errorf("health=%d mana=%d, want both %d", target.health, target.mana, want)
				}
			})
		})
	}
}

func TestHealPointsTicks(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 2}, cfx{"Bob", pos(111, 105, 7), 4})
	s.do(func() {
		g := s.g
		now := int64(10000)
		g.Now = func() int64 { return now }
		alice, bob := s.pl("Alice"), s.pl("Bob")
		bob.addHealPoints(&alice.Creature, 10)
		if b := bob.healMap[alice.id]; b.total != 10 || b.ticks != now {
			t.Errorf("First: %+v", b)
		}
		now += 700
		bob.addHealPoints(&alice.Creature, 5)
		if b := bob.healMap[alice.id]; b.total != 15 || b.ticks != now {
			t.Errorf("accumulated healing: %+v", b)
		}
		bob.addHealPoints(&alice.Creature, 0)
		if b := bob.healMap[alice.id]; b.total != 15 {
			t.Errorf("zero healing gain: %+v", b)
		}
	})
}

func TestGainHealth(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 2}, cfx{"Bob", pos(111, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		params := NewCombatParams()
		params.Type = enums.COMBAT_HEALING
		params.Aggressive = false
		bob.health = 395
		mark := len(cl["Bob"].events())
		g.CombatHealth(alice.id, bob.id, 10, 10, params)
		if bob.health != 400 || bob.healMap[alice.id].total != 5 {
			t.Errorf("%d life, heal points %v; expected 400 and 5", bob.health, bob.healMap)
		}
		wantEvents(t, "heal output", since(cl["Bob"], mark), []string{"health:Bob:400", "stats"})
		bob.health = 300
		g.CombatHealth(0, bob.id, 10, 10, params)
		if bob.healMap[0].total != 0 || bob.health != 310 {
			t.Errorf("No caster: %v, %d life", bob.healMap, bob.health)
		}
		bob.gainHealth(&alice.Creature, -5)
		if bob.health != 305 || bob.healMap[alice.id].total != 5 {
			t.Errorf("negative gain: %d life, %v", bob.health, bob.healMap)
		}
	})
}

func TestHealthAndManaCredit(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, owner, victim := s.g, s.pl("Alice"), s.pl("Bob")
		pet := placeWalkCacheRat(t, g, pos(112, 105, 7))
		pet.setMaster(&owner.Creature)
		now := clockAt(g, 10_000)
		client := clients["Alice"]
		mark := len(client.events())
		victim.drainHealth(pet, enums.COMBAT_PHYSICALDAMAGE, 7)
		if credit := victim.damageMap[pet.ID()]; victim.Health() != 293 ||
			credit.total != 7 || credit.ticks != 10_000 || victim.lastHitID != pet.ID() {
			t.Errorf("Life=%d, credit=%+v, last aggressor=%d", victim.Health(), credit, victim.lastHitID)
		}
		*now = 11_000
		victim.drainMana(pet, enums.COMBAT_MANADRAIN, 13)
		victim.drainHealth(nil, enums.COMBAT_PHYSICALDAMAGE, 1)
		if credit := victim.damageMap[pet.ID()]; victim.Mana() != 87 || victim.Health() != 292 ||
			credit.total != 20 || credit.ticks != 11_000 || victim.lastHitID != pet.ID() || len(victim.damageMap) != 1 {
			t.Errorf("Life=%d, mana=%d, credits=%+v, last aggressor=%d", victim.Health(), victim.Mana(), victim.damageMap, victim.lastHitID)
		}
		wantEvents(t, "summon damage warns the master without giving him credit",
			only(since(client, mark), "text:"),
			[]string{"text:0x17:Your Rat deals 7 damage to Bob.", "text:0x17:Your Rat deals 13 damage to Bob."})
	})
}

func TestDamageHistoryPZAndLoginBoundaries(t *testing.T) {
	s, _ := combatScenario(t, "pzLocked = 60000\nloginProtectionPeriod = 120000\n",
		cfx{"Alice", pos(105, 105, 7), 4}, cfx{"Bob", pos(106, 105, 7), 4})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		now := clockAt(g, 0)
		alice.lastLoad = 0
		if alice.hasBeenAttacked(0) || !g.combatProtected(alice, bob) {
			t.Error("absent damage entry must keep login protection")
		}
		alice.addDamagePoints(&bob.Creature, 5)
		alice.addDamagePoints(nil, 2)
		*now = 1_000
		alice.addDamagePoints(&bob.Creature, 6)
		if len(alice.damageMap) != 2 || alice.damageMap[bob.id] != (countBlock{ticks: 1_000, total: 11}) ||
			alice.damageMap[0] != (countBlock{ticks: 0, total: 2}) || alice.lastHitID != bob.id {
			t.Errorf("damage history %v, last hit %d", alice.damageMap, alice.lastHitID)
		}
		*now = 60_000
		if !alice.hasBeenAttacked(0) || !alice.hasBeenAttacked(bob.id) {
			t.Error("damage at the inclusive PZ boundary, including ID 0, must count")
		}
		*now = 61_000
		if alice.hasBeenAttacked(0) || !alice.hasBeenAttacked(bob.id) || g.combatProtected(alice, bob) {
			t.Error("only Bob's refreshed hit must count and bypass login protection")
		}
		*now++
		if alice.hasBeenAttacked(bob.id) || !g.combatProtected(alice, bob) {
			t.Error("login protection must apply after the hit expires")
		}
		alice.onIdleStatus()
		if len(alice.damageMap) != 0 {
			t.Error("idle status retained damage history")
		}
	})
}

func TestChangeSoulHasNoFloor(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		alice.soul = 5
		alice.setVarStats(enums.STAT_SOUL, 10)
		if alice.Soul() != 15 {
			t.Fatalf("getSoul with bonus: %d, expected 15", alice.Soul())
		}
		rules := SpellRules{Enabled: true, Soul: 12, Range: -1}
		if !g.CheckSelfSpell(alice.id, rules) {
			t.Fatal("the soul requirement uses getSoul() with the bonus (15 ≥ 12)")
		}

		mark := len(cl["Alice"].events())
		g.postSpell(alice, rules, true, true)
		if alice.soul != -7 {
			t.Errorf("soul base after magic: %d, expected -7 (no floor)", alice.soul)
		}
		if alice.Soul() != 3 {
			t.Errorf("getSoul with bonus: %d, expected 3", alice.Soul())
		}
		if n := len(only(since(cl["Alice"], mark), "stats")); n != 1 {
			t.Errorf("0xA0 of magic: %d, expected 1", n)
		}

		alice.setVarStats(enums.STAT_SOUL, -10)
		if alice.soul != -7 || alice.Soul() != 0 {
			t.Errorf("without the bonus: %d base, getSoul %d, expected -7 and 0", alice.soul, alice.Soul())
		}

		alice.ChangeSoul(3)
		if alice.soul != -4 {
			t.Errorf("regeneration: %d base, expected -4 (part of negative)", alice.soul)
		}

		alice.ChangeSoul(100000)
		if alice.soul != alice.soulMax() {
			t.Errorf("teto: soul %d, soulMax %d", alice.soul, alice.soulMax())
		}

		alice.group.Flags |= 1 << enums.PlayerFlag_HasInfiniteSoul
		before, mark := alice.soul, len(cl["Alice"].events())
		alice.ChangeSoul(-50)
		if alice.soul != before {
			t.Errorf("Infinite soul: soul %d, expected %d", alice.soul, before)
		}
		if n := len(only(since(cl["Alice"], mark), "stats")); n != 1 {
			t.Errorf("0xA0 with infinite soul: %d, expected 1", n)
		}
	})
}

func TestManaDrainByNonPlayerIsCredited(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		mk := func(name string, p position.Position) *Creature {
			m := g.newMonster(&datapack.MonsterType{Name: name, Health: 60, HealthMax: 60, IsAttackable: true})
			if !g.placeNewMonster(m, p, false, false, false) {
				t.Fatalf("placement in %v", p)
			}
			return m
		}
		wild, summon := mk("Wild", pos(112, 105, 7)), mk("Pet", pos(109, 105, 7))
		summon.setMaster(&alice.Creature)
		bob.mana = 100

		mark := len(cl["Alice"].events())
		bob.drainMana(wild, enums.COMBAT_MANADRAIN, 20)
		if got := bob.damageMap[wild.id].total; got != 20 {
			t.Errorf("Wild Monster: participation Registered %d, Expected 20", got)
		}
		if got := only(since(cl["Alice"], mark), "text:"); len(got) != 0 {
			t.Errorf("Wild monster warns no owner: %v", got)
		}

		mark = len(cl["Alice"].events())
		bob.drainMana(summon, enums.COMBAT_MANADRAIN, 30)
		if got := bob.damageMap[summon.id].total; got != 30 {
			t.Errorf("summon: participation registered %d, expected 30", got)
		}
		wantEvents(t, "message to the owner", only(since(cl["Alice"], mark), "text:"), []string{"text:0x17:Your Pet deals 30 damage to Bob."})
	})
}

type shieldStatsChange struct {
	kind   uint32
	amount int32
}

type shieldStatsHooks struct {
	*recScripts
	changes []shieldStatsChange
	veto    uint32
}

func (h *shieldStatsHooks) OnStatsChange(_, _ *Creature, kind uint32, _ enums.CombatType, amount int32) bool {
	h.changes = append(h.changes, shieldStatsChange{kind, amount})
	return kind != h.veto
}

func TestCombatManaShieldSplitsDamageBeforeHealth(t *testing.T) {
	mana3 := shieldStatsChange{statsChangeManaLoss, 3}
	health2 := shieldStatsChange{statsChangeHealthLoss, 2}
	for _, tc := range []struct {
		name                 string
		combat               enums.CombatType
		mana                 int32
		veto                 uint32
		wantApplied          bool
		wantMana, wantHealth int32
		wantChanges          []shieldStatsChange
	}{
		{"partial absorption", enums.COMBAT_FIREDAMAGE, 3, statsChangeHealthGain, true, 0, 298, []shieldStatsChange{mana3, health2}},
		{"full absorption", enums.COMBAT_FIREDAMAGE, 5, statsChangeHealthGain, true, 0, 300, []shieldStatsChange{{statsChangeManaLoss, 5}}},
		{"undefined damage bypasses shield", enums.COMBAT_UNDEFINEDDAMAGE, 3, statsChangeHealthGain, true, 3, 295, []shieldStatsChange{{statsChangeHealthLoss, 5}}},
		{"mana veto keeps both balances", enums.COMBAT_FIREDAMAGE, 3, statsChangeManaLoss, false, 3, 300, []shieldStatsChange{mana3}},
		{"health veto keeps the mana debit", enums.COMBAT_FIREDAMAGE, 3, statsChangeHealthLoss, false, 0, 300, []shieldStatsChange{mana3, health2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := formulaScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				clockAt(g, 10_000)
				hooks := &shieldStatsHooks{recScripts: s.scripts, veto: tc.veto}
				g.Scripts = hooks
				bob.health, bob.mana = 300, tc.mana
				bob.addCondition(ConditionSpec{Type: conditionManaShield, Ticks: 1_000})
				got := g.combatChangeHealth(tc.combat, &alice.Creature, &bob.Creature, -5, enums.MAGIC_EFFECT_NONE, enums.COLOR_NONE, false)
				mustEq(t, "applied", got, tc.wantApplied)
				mustEq(t, "mana", bob.mana, tc.wantMana)
				mustEq(t, "health", bob.health, tc.wantHealth)
				if !slices.Equal(hooks.changes, tc.wantChanges) {
					t.Errorf("stats changes = %v, want %v", hooks.changes, tc.wantChanges)
				}
			})
		})
	}
}

func TestCombatPvPDamageTruncatesTowardZero(t *testing.T) {
	for _, tc := range []struct {
		name         string
		skull        enums.Skulls
		change       int32
		magicDefense float32
		wantHealth   int32
	}{
		{"ordinary target", enums.SKULL_NONE, -11, 1, 295},
		{"black skull", enums.SKULL_BLACK, -11, 1, 289},
		{"magic defense rounds before PvP division", enums.SKULL_NONE, -20, 1.5, 291},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := formulaScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				clockAt(g, 10_000)
				bob.skull = tc.skull
				bob.vocation.FormulaMultipliers[datapack.MultiplierMagicDefense] = tc.magicDefense
				params := NewCombatParams()
				params.Type = enums.COMBAT_FIREDAMAGE
				check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
				applied := g.CombatHealth(alice.id, bob.id, tc.change, tc.change, params)
				check()
				mustEq(t, "attack accepted", applied, true)
				mustEq(t, "health", bob.health, tc.wantHealth)
			})
		})
	}
}
