// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestMonsterDeathReleasesSummonsAndCombatReferences(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		scheduler := combatTestScheduler(g)
		witness := placeMonsterForCombatTest(g, "Witness", pos(109, 105, 7))
		master := placeMonsterForCombatTest(g, "Master", pos(111, 105, 7))
		petA := placeMonsterForCombatTest(g, "Summon A", pos(111, 104, 7))
		petB := placeMonsterForCombatTest(g, "Summon B", pos(110, 104, 7))
		if master == nil || petA == nil || petB == nil || witness == nil {
			t.Error("could not place the master, summons and witness")
			return
		}
		petA.setMaster(master)
		petB.setMaster(master)
		dead := []*Creature{master, petA, petB}
		tiles := []*Tile{master.tile, petA.tile, petB.tile}
		for _, c := range dead {
			c.monster.setFollowTarget(&alice.Creature)
			c.RegisterEvent("combat-lifecycle")
			c.addCondition(ConditionSpec{Type: conditionHaste, Ticks: -1, SpeedDelta: 30})
			c.addCondition(ConditionSpec{Type: conditionLight, Ticks: 5_000, LightLevel: 8, LightColor: 215})
		}
		alice.lastAttack = uint64(g.now())
		g.PlayerSetFightModes(alice.id, FIGHTMODE_ATTACK, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		g.PlayerSetAttackedCreature(alice.id, master.id)
		if !master.setAttackedCreature(&alice.Creature) || alice.attacked != master || alice.followed != master ||
			!slices.Contains(witness.monster.friends, master) {
			t.Error("fixture has no reciprocal combat, chase or nearby monster reference")
			return
		}
		for _, c := range dead {
			if c.attackedTarget() != &alice.Creature || c.monster.followed != &alice.Creature ||
				c.Speed() != int32(c.baseSpeed)+30 || len(c.conditions) != 2 || !c.checked {
				t.Errorf("%s did not enter combat with its conditions and creature check", c.Name())
				return
			}
		}
		deaths := make(map[*Creature]int)
		s.scripts.onDeath = func(v *Creature, _ *Item, _ []DeathEntry) bool {
			deaths[v]++
			return true
		}
		mark := len(clients["Alice"].events())
		hp, at := alice.health, alice.Position()
		if !g.combatChangeHealth(enums.COMBAT_PHYSICALDAMAGE, &alice.Creature, master, -master.health, 0, 0, false) ||
			master.health != 0 || master.IsRemoved() {
			t.Error("lethal damage should leave the master for its scheduled death check")
			return
		}
		g.checkCreatures()
		scheduler.advance(1_500)
		for i, c := range dead {
			assertCreatureReleased(t, g, c, tiles[i])
			if deaths[c] != 1 || c.Speed() != int32(c.baseSpeed) || c.internalLight != (enums.LightInfo{}) {
				t.Errorf("%s: death count=%d, speed=%d, light=%v", c.Name(), deaths[c], c.Speed(), c.internalLight)
			}
			if slices.Contains(witness.monster.friends, c) || slices.Contains(witness.monster.targets, c) {
				t.Errorf("surviving monster retained %s", c.Name())
			}
		}
		if len(deaths) != len(dead) || alice.attacked != nil || alice.followed != nil ||
			alice.health != hp || alice.Position() != at || g.CreatureByID(witness.id) != witness ||
			g.monsterCount != 1 || len(g.creatures) != 2 {
			t.Error("death cascade changed survivor state or left combat references")
		}
		if got := only(since(clients["Alice"], mark), "canceltarget"); len(got) != 1 {
			t.Errorf("target loss sent %d cancellations, want one", len(got))
		}
	})
	mustEq(t, "recovered panics", s.q.TickMetrics().RecoveredPanics, uint64(0))
}

func TestZeroCapacityContainerLoot(t *testing.T) {
	g, _ := newTestGame(t)
	draws := 0
	g.MonsterRandom = func(lo, hi int32) int32 {
		if lo != 0 || hi != 100000 {
			t.Errorf("loot range = [%d,%d]", lo, hi)
		}
		draws++
		return lo
	}
	block := func(id uint16, children ...datapack.MonsterLoot) datapack.MonsterLoot {
		return datapack.MonsterLoot{IDs: []uint16{id}, Count: 1, Chance: 100000, SubType: -1, ActionID: -1, UniqueID: -1, Children: children}
	}
	coin := block(goldCoin)
	zero := mustItem(t, g, 10015, 1)
	g.fillMonsterLoot(zero, []datapack.MonsterLoot{coin})
	if draws != 0 || len(zero.Contents()) != 0 {
		t.Fatal("Zero size container must stop before drawing loot")
	}
	fixed := mustItem(t, g, 1987, 1)
	g.fillMonsterLoot(fixed, []datapack.MonsterLoot{block(10015, coin), block(1987, coin)})
	if got := fixed.Contents(); draws != 3 || len(got) != 1 || got[0].ID != 1987 ||
		len(got[0].Contents()) != 1 || got[0].Contents()[0].ID != goldCoin {
		t.Errorf("nested loot: %d draws, %d containers", draws, len(got))
	}
}

func TestDeathExperienceSkipsIneligibleDamage(t *testing.T) {
	g, _ := newTestGame(t)
	victim := g.newMonster(&datapack.MonsterType{Experience: 100})
	victim.skillLoss = false
	victim.damageMap = make(map[uint32]countBlock, 32)
	for id := uint32(1); id <= 32; id++ {
		victim.damageMap[id] = countBlock{total: 1}
	}
	var damage killDamage
	g.creditKillExperience(victim, &Creature{id: 1}, &damage)
	if damage.valid || damage.total != 0 {
		t.Fatal("ineligible victim's damage was summed")
	}
}

func TestMonsterDefenseStopsOnDeath(t *testing.T) {
	s := newScenario(t, "")
	monsters := loadMonsterTestCatalog(t, s.g)
	s.must(func() {
		g := s.g
		g.Monsters = monsters
		typ := &datapack.MonsterType{
			Health: 60, HealthMax: 60, MaxSummons: 2,
			Defenses: []datapack.MonsterSpell{{Chance: 100}, {Chance: 100}},
			Summons:  []datapack.MonsterSummon{{Name: "Rat", Chance: 100, Amount: 1}},
		}
		c := placeMonsterFromType(t, g, typ, pos(108, 105, 7))
		var calls int
		g.Scripts = &monsterSpellCaptureHooks{recScripts: s.scripts, cast: func(caster, _ *Creature, _ datapack.MonsterSpell) {
			calls++
			caster.changeHealth(-caster.health)
		}}
		c.monster.defend(1000)
		if calls != 1 || len(c.summons) != 0 {
			t.Errorf("after death: defense calls = %d, summons = %d", calls, len(c.summons))
		}
	})
}

func TestNegativeStaminaLootLimit(t *testing.T) {
	s, _ := combatScenario(t, "staminaLootLimit = -1\n", cfx{name: "Alice", at: pos(105, 105, 7), voc: 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		p.stamina = 0
		_, monster := staminaKill(t, g, p, s.ids.container)
		if monster.lootDrop != lootDropFull {
			t.Error("a disabled threshold suppressed loot")
		}
	})
}

func TestMonsterLootPublishesOnlyAcceptedUIDs(t *testing.T) {
	g, _ := newTestGame(t)
	g.MonsterRandom = func(lo, _ int32) int32 { return lo }
	scripts := &fakeScripts{}
	g.Scripts = scripts
	corpse := mustItem(t, g, 1987, 1)
	child := datapack.MonsterLoot{IDs: []uint16{goldCoin}, Count: 1, SubType: -1, ActionID: -1, UniqueID: 4312}
	loot := []datapack.MonsterLoot{{
		IDs: []uint16{1987}, Chance: 100000, SubType: -1, ActionID: -1, UniqueID: 4311,
		Children: []datapack.MonsterLoot{child},
	}}
	g.fillMonsterLoot(corpse, loot)
	if len(corpse.Contents()) != 0 || len(scripts.added) != 0 {
		t.Fatalf("discarded loot: %d items, %d UID registrations", len(corpse.Contents()), len(scripts.added))
	}
	loot[0].Children[0].Chance = 100000
	g.fillMonsterLoot(corpse, loot)
	if contents := corpse.Contents(); len(contents) != 1 || len(contents[0].Contents()) != 1 ||
		len(scripts.added) != 2 || scripts.added[0] != contents[0] || scripts.added[1] != contents[0].Contents()[0] {
		t.Fatal("accepted loot must register the container before its child")
	}
}

func TestMonsterLastHitWithWarAssist(t *testing.T) {
	s, _, gf := warFixture(t, "useFragHandler = true\ndeathAssistCount = 1\n")
	s.must(func() {
		g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
		clockAt(g, 10_000_000)
		typ := &datapack.MonsterType{Name: "Slayer", NameDescription: "a slayer", Health: 100, HealthMax: 100, IsHostile: true, IsAttackable: true,
			Attacks: []datapack.MonsterSpell{{IsCombatSpell: true, CombatType: enums.COMBAT_FIREDAMAGE, IsMelee: true,
				Interval: 2000, Chance: 100, Range: 1, MinCombatValue: -10, MaxCombatValue: -10}}}
		m := g.newMonster(typ)
		if !g.placeNewMonster(m, pos(111, 106, 7), false, false, false) {
			t.Fatal("placement")
		}
		if !m.monster.chooseTarget(&b.Creature) {
			t.Fatal("Bob off the monster list")
		}
		prepareVictim(b)
		b.health = 1
		a.addInFightTicksFor(true, 60000)
		b.addDamagePoints(&a.Creature, 10)
		gf.warScript[7] = []gfWar{{res: warResult(enums.WAR_GUILD, 4, 1, 10, false), ok: true}}
		m.monster.attack(2000)
		if b.health != 0 || !g.creatureOnDeath(&b.Creature) || len(s.store.deaths) != 1 {
			t.Fatalf("death: hp=%d calls=%d", b.health, len(s.store.deaths))
		}
		k := s.store.deaths[0].killers
		if len(k) != 2 || !k[0].Last || k[0].WarID != 0 || k[0].Environment != "a slayer" ||
			k[1].Last || k[1].WarID != 7 || k[1].PlayerGUID != a.guid {
			t.Fatalf("killers: %+v", k)
		}
		frags := s.store.fragCalls
		if len(frags) != 1 || frags[0] == nil || *frags[0] != (persist.GuildKill{}) {
			t.Fatalf("a frag must carry war and guild 0: %v", frags)
		}
	})
}

func TestLootActionID(t *testing.T) {
	g, _ := newTestGame(t)
	g.MonsterRandom = func(lo, _ int32) int32 { return lo }
	for _, tc := range []struct {
		name    string
		aid     int32
		want    int32
		wantSet bool
	}{
		{"above 65535", 70000, 70000, true},
		{"negative outside the sentinel", -2, -2, true},
		{"sentinela", -1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bag := mustItem(t, g, 1987, 1)
			g.fillMonsterLoot(bag, []datapack.MonsterLoot{{
				IDs: []uint16{goldCoin}, Chance: 100000, Count: 1,
				SubType: -1, ActionID: tc.aid, UniqueID: -1,
			}})
			items := bag.Contents()
			if len(items) != 1 || items[0].ID != goldCoin {
				t.Fatalf("loot should contain a coin, items=%d", len(items))
			}
			if got, has := items[0].ActionID(), items[0].Attributes().HasInt("aid"); got != tc.want || has != tc.wantSet {
				t.Errorf("Aid=%d, present=%t, expected Aid=%d, present=%t", got, has, tc.want, tc.wantSet)
			}
		})
	}
}

func TestCorpseActionID(t *testing.T) {
	g, _ := newTestGame(t)
	for _, tc := range []struct {
		attr string
		aid  int32
	}{
		{"corpseActionId", 70000},
		{"corpseAid", -1},
		{"corpseAid", 0},
	} {
		t.Run(fmt.Sprintf("%s=%d", tc.attr, tc.aid), func(t *testing.T) {
			xml := fmt.Sprintf(`<monster name="Rat"><health now="20" max="20"/><look type="21" corpse="5964" %s="%d"/></monster>`, tc.attr, tc.aid)
			path := filepath.Join(t.TempDir(), "rat.xml")
			if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
				t.Fatal(err)
			}
			var monsters *datapack.Monsters
			monsters, warnings, ok := monsters.LoadMonster(path, "Rat", g.Items, datapack.MonsterOptions{})
			typ := monsters.Get("Rat")
			if !ok || typ == nil {
				t.Fatalf("Monster XML didn't carry: %v", warnings)
			}
			corpse := g.monsterCorpse(g.newMonster(typ), nil)
			if corpse == nil || corpse.ID != 5964 {
				t.Fatal("mouse corpse was not created")
			}
			if got, has := corpse.Attributes().Int("aid"); got != tc.aid || has != (tc.aid != 0) {
				t.Errorf("Cadaver Aid=%d, present=%t, expected %d, present=%t", got, has, tc.aid, tc.aid != 0)
			}
		})
	}
}

func TestLootMessageIncludesContainersInBreadthOrder(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		g.MonsterRandom = func(lo, _ int32) int32 { return lo }
		block := func(id uint16, children ...datapack.MonsterLoot) datapack.MonsterLoot {
			return datapack.MonsterLoot{IDs: []uint16{id}, Chance: 100000, Count: 1, SubType: -1, ActionID: -1, UniqueID: -1, Children: children}
		}
		typ := &datapack.MonsterType{
			Name: "Rat", NameDescription: "a rat", LookCorpse: 5964,
			LootMessage: datapack.MonsterLootMsgPlayer,
		}
		for _, tc := range []struct {
			loot []datapack.MonsterLoot
			want string
		}{
			{nil, "Loot of a rat: nothing."},
			{
				[]datapack.MonsterLoot{
					block(2671),
					block(1991, block(2512)),
					block(1989),
					block(1987, block(2376), block(1988, block(1949))),
				},
				"Loot of a rat: a bag, a basket, a green bag, ham, a backpack, a sword, a wooden shield, a scroll.",
			},
		} {
			typ.Loot = tc.loot
			rat := g.newMonster(typ)
			corpse := g.monsterCorpse(rat, []deathEntry{{killer: &alice.Creature}})
			if corpse == nil || !corpse.IsContainer() {
				t.Error("a rat corpse should be a container")
				return
			}
			client := clients["Alice"]
			mark := len(client.events())
			g.monsterDropLoot(rat, corpse)
			wantEvents(t, "loot message", only(since(client, mark), "text:"),
				[]string{fmt.Sprintf("text:%#x:%s", g.cfgNum(config.LootMessageType), tc.want)})
		}
	})
}

func TestKillExperienceAppliesRatesStaminaAndPlayerFlags(t *testing.T) {
	requireReference(t)
	stages, _, err := datapack.LoadStages(filepath.Join(dataRoot, "XML", "stages.xml"), true, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := combatScenario(t, "experienceStages = true\nrateExperience = 11\nrateStaminaUnderNormal = 0.5\n",
		cfx{name: "Alice", at: pos(105, 105, 7), voc: 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Stages = stages
		p.level = 10
		voc := *p.vocation
		voc.SkillMultipliers[enums.SKILL__LEVEL] = 1.25
		p.vocation = &voc
		p.SetRate(uint32(enums.SKILL__LEVEL), 1.5)

		for _, tc := range []struct {
			name    string
			exp     float64
			monster bool
			minutes uint64
			flags   uint64
			want    float64
			ok      bool
		}{
			{"stage, vocation, and individual rate", 10.5, true, 1500, 0, 118.125, true},
			{"stage and stamina penalty", 10.5, true, 1, 0, 59.0625, true},
			{"empty stamina", 10.5, true, 0, 0, 0, true},
			{"PvP with empty stamina", 10.5, false, 0, 0, 10.5, true},
			{"no experience flag in PvE", 10.5, true, 1500, 1 << enums.PlayerFlag_NotGainExperience, 10.5, false},
			{"no experience flag in PvP", 10.5, false, 1500, 1 << enums.PlayerFlag_NotGainExperience, 10.5, false},
			{"XP zero", 0, true, 1500, 0, 0, false},
			{"negative XP", -1, true, 1500, 0, -1, false},
		} {
			p.stamina = tc.minutes * STAMINA_MULTIPLIER
			p.group = &datapack.Group{Flags: tc.flags}
			if got, ok := p.rateKillExperience(tc.exp, tc.monster); got != tc.want || ok != tc.ok {
				t.Errorf("%s: XP=%g, accepted=%t; expected XP=%g, accepted=%t", tc.name, got, ok, tc.want, tc.ok)
			}
		}
	})
}

func TestKillExperienceStaminaBonusHonorsPremiumSetting(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7), voc: 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		for _, tc := range []struct {
			radius               int
			onlyPremium, premium bool
			want                 float64
		}{
			{30, false, false, 30},
			{0, true, false, 20},
			{-1, false, false, 30},
			{30, true, true, 30},
		} {
			g.Config = testConfig(t, fmt.Sprintf("freePremium = false\nrateExperience = 1\nrateStaminaAboveNormal = 1.5\nexperienceShareRadiusY = %d\nstaminaThresholdOnlyPremium = %t\n",
				tc.radius, tc.onlyPremium))
			p.premiumDays = 0
			if tc.premium {
				p.premiumDays = 1
			}
			for _, infinite := range []bool{false, true} {
				p.stamina = 2460 * STAMINA_MULTIPLIER
				p.group = &datapack.Group{}
				if infinite {
					p.stamina = 0
					p.group.Flags = 1 << enums.PlayerFlag_HasInfiniteStamina
				}
				if got, ok := p.rateKillExperience(20, true); got != tc.want || !ok {
					t.Errorf("Ray Y=%d, premium config=%t, premium=%t, infinite=%t: XP=%g, accepted=%t; expected %g",
						tc.radius, tc.onlyPremium, tc.premium, infinite, got, ok, tc.want)
				}
			}
		}
	})
}

func TestSharedKillExperienceRoundsAwardsAndSendsAnimatedText(t *testing.T) {
	s, clients := combatScenario(t, "extraPartyExperienceLimit = 21\nextraPartyExperiencePercent = 25\nrateExperience = 2\n"+
		"rateStaminaAboveNormal = 1\ngainExperienceColor = 471\n",
		cfx{name: "Alice", at: pos(105, 105, 7), voc: 4},
		cfx{name: "Bob", at: pos(106, 105, 7), voc: 4},
		cfx{name: "Cara", at: pos(107, 105, 7), voc: 4})
	s.must(func() {
		leader, member, blocked := s.pl("Alice"), s.pl("Bob"), s.pl("Cara")
		group := party{leader: leader, members: []*Player{member, blocked}}
		leader.SetRate(uint32(enums.SKILL__LEVEL), .75)
		member.SetRate(uint32(enums.SKILL__LEVEL), 1.25)
		blocked.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_NotGainExperience}
		for _, p := range []*Player{leader, member, blocked} {
			p.level, p.experience, p.stamina = 30, expForLevel(30), 1500*STAMINA_MULTIPLIER
		}

		for _, tc := range []struct {
			raw                float64
			leaderXP, memberXP uint64
			texts              []string
		}{
			{21, 13, 21, []string{"animated:215:13", "animated:215:21"}},
			{1, 0, 0, []string{"animated:215:0", "animated:215:0"}},
		} {
			aliceXP, bobXP, caraXP := leader.experience, member.experience, blocked.experience
			marks := make(map[string]int, len(clients))
			for name, client := range clients {
				marks[name] = len(client.events())
			}
			group.shareExperience(tc.raw, true)
			if alice, bob, cara := leader.experience-aliceXP, member.experience-bobXP, blocked.experience-caraXP; alice != tc.leaderXP || bob != tc.memberXP || cara != 0 {
				t.Errorf("gross XP %g: leader=%d, member=%d, blocked=%d; expected %d, %d, 0",
					tc.raw, alice, bob, cara, tc.leaderXP, tc.memberXP)
			}
			for name, client := range clients {
				wantEvents(t, name, only(since(client, marks[name]), "animated:"), tc.texts)
			}
		}
	})
}

func TestSharedKillExperienceReadsCurrentMembersAfterAwardingLeader(t *testing.T) {
	s, clients := combatScenario(t, "extraPartyExperiencePercent = 0\nrateExperience = 1\ngainExperienceColor = 215\n",
		cfx{name: "Alice", at: pos(105, 105, 7), voc: 4},
		cfx{name: "Bob", at: pos(106, 105, 7), voc: 4},
		cfx{name: "Cara", at: pos(107, 105, 7), voc: 4})
	s.must(func() {
		g, leader, leaving, staying := s.g, s.pl("Alice"), s.pl("Bob"), s.pl("Cara")
		clockAt(g, 2_000)
		for _, p := range []*Player{leaving, staying} {
			g.PlayerInviteToParty(leader.id, p.id)
			g.PlayerJoinParty(p.id, leader.id)
		}
		for _, p := range []*Player{leader, leaving, staying} {
			p.level, p.experience, p.stamina = 30, expForLevel(30), 1500*STAMINA_MULTIPLIER
			p.partyActivity(1)
		}
		g.PlayerSharePartyExperience(leader.id, true)
		party := leader.party
		if party == nil || !party.active || !party.enabled || len(party.members) != 2 {
			t.Fatal("the party needs to have two members when calculating the division")
		}
		leader.experience = expForLevel(31) - 1
		g.Scripts = &stateHooks{recScripts: s.scripts, advanceProbe: func(p *Player) string {
			if p == leader {
				g.PlayerLeaveParty(leaving.id)
			}
			return ""
		}}
		beforeLeader, beforeLeaving, beforeStaying := leader.experience, leaving.experience, staying.experience
		client := clients["Alice"]
		mark := len(client.events())
		g.creatureGainExperience(&leader.Creature, 30, true)
		if leader.level != 31 || leaving.party != nil || staying.party != party {
			t.Fatal("Bob's exit needs to happen in the leader's advance and keep Cara's party")
		}
		if a, b, c := leader.experience-beforeLeader, leaving.experience-beforeLeaving, staying.experience-beforeStaying; a != 10 || b != 0 || c != 10 {
			t.Errorf("XP after the leader's advance: leader=%d, former member=%d, member=%d; expected 10, 0, 10", a, b, c)
		}
		wantEvents(t, "leader and remaining member", only(since(client, mark), "animated:"), []string{"animated:215:10", "animated:215:10"})
	})
}

func TestStaminaLootLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     string
		minutes uint64
		drop    bool
	}{
		{"above the limit", "staminaLootLimit = 840\n", 841, true},
		{"at the limit (loot disabled)", "staminaLootLimit = 840\n", 840, false},
		{"below the limit", "staminaLootLimit = 840\n", 10, false},
		{"zero disables the loot limit", "staminaLootLimit = 0\n", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "rateExperience = 1\n"+tc.cfg, time.Unix(10, 0))
			e.s.must(func() {
				g, alice := e.s.g, e.s.pl("Alice")
				alice.stamina = tc.minutes * STAMINA_MULTIPLIER
				_, monster := staminaKill(t, g, alice, e.s.ids.container)
				if got := monster.lootDrop == lootDropFull; got != tc.drop {
					t.Errorf("full loot=%v with %d min and %q, expected %v", got, tc.minutes, tc.cfg, tc.drop)
				}
			})
		})
	}
}

func TestCreatureExperienceTextAtZeroRate(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		client := clients["Alice"]
		monster := func(at position.Position) *Creature {
			t.Helper()
			c := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20})
			if !g.placeCreature(c, at, false) {
				t.Fatalf("monster not put in %v", at)
			}
			return c
		}
		wild := monster(pos(108, 105, 7))
		summon := monster(pos(109, 105, 7))
		config := func(rate int) {
			g.Config = testConfig(t, fmt.Sprintf("rateExperience = %d\nrateStaminaAboveNormal = 1\ngainExperienceColor = 471\n", rate))
		}
		expect := func(c *Creature, initial, want float64, texts ...string) {
			t.Helper()
			mark := len(client.events())
			if got := g.creatureGainExperience(c, initial, true); got != want {
				t.Errorf("XP final=%g, expected %g", got, want)
			}
			wantEvents(t, c.Name(), only(since(client, mark), "animated:"), texts)
		}
		config(0)
		expect(wild, 0, 0)
		expect(wild, 9, 0, "animated:215:0")
		before := alice.Experience()
		expect(&alice.Creature, 9, 0)
		if alice.Experience() != before {
			t.Error("zero rate changed player's XP")
		}
		summon.master = wild
		expect(summon, 9, 0, "animated:215:0", "animated:215:0")
		summon.master = &alice.Creature
		expect(summon, 9, 0, "animated:215:0")

		config(2)
		expect(wild, 2.75, 5.5, "animated:215:5")
		expect(summon, 9, 9, "animated:215:9", "animated:215:9")
		if alice.Experience() != before+9 {
			t.Error("XP from summon did not reach the master")
		}
	})
}

func TestMonsterLootRoundsRatedRollUpBeforeChanceCheck(t *testing.T) {
	for _, tc := range []struct {
		name      string
		raw       int32
		rate      int
		chance    uint32
		count     uint16
		wantCount uint16
	}{
		{"effective roll 49", 98, 2, 50, 10, 10},
		{"effective roll 50 after rounding", 99, 2, 50, 10, 0},
		{"effective roll 50 exactly", 100, 2, 50, 10, 0},
		{"wide roll fits below chance", 65_535, 1, 65_536, 100, 36},
		{"wide roll equals chance", 65_536, 1, 65_536, 100, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := formulaGame(t, fmt.Sprintf("rateLoot = %d", tc.rate))
			type draw struct{ lo, hi int32 }
			var draws []draw
			g.MonsterRandom = func(lo, hi int32) int32 {
				draws = append(draws, draw{lo, hi})
				if hi == 100_000 {
					return tc.raw
				}
				return 1
			}
			bag := mustItem(t, g, bagID, 1)
			g.fillMonsterLoot(bag, []datapack.MonsterLoot{{
				IDs: []uint16{2376, goldCoin}, Chance: tc.chance, Count: tc.count, SubType: -1, ActionID: -1, UniqueID: -1,
			}})
			if want := []draw{{0, 100_000}, {0, 1}}; !slices.Equal(draws, want) {
				t.Errorf("loot draws = %v, want %v", draws, want)
			}
			got := bag.Contents()
			if tc.wantCount == 0 {
				mustEq(t, "loot count", len(got), 0)
				return
			}
			if len(got) != 1 {
				t.Fatalf("loot count = %d, want 1", len(got))
			}
			mustEq(t, "selected item", got[0].ID, goldCoin)
			mustEq(t, "stack size", got[0].ItemCount(), tc.wantCount)
		})
	}
}

func TestMonsterLootSkipsContainerWhenEveryChildMisses(t *testing.T) {
	g := formulaGame(t, "rateLoot = 1")
	rolls := []int32{0, 0, 50, 50, 0}
	calls := 0
	g.MonsterRandom = func(lo, hi int32) int32 {
		if lo != 0 || hi != 100_000 || calls >= len(rolls) {
			t.Fatalf("unexpected loot draw %d in [%d, %d]", calls+1, lo, hi)
		}
		raw := rolls[calls]
		calls++
		return raw
	}
	coin := datapack.MonsterLoot{IDs: []uint16{goldCoin}, Chance: 50, Count: 10, SubType: -1, ActionID: -1, UniqueID: -1}
	sword := datapack.MonsterLoot{IDs: []uint16{2376}, Chance: 50, SubType: -1, ActionID: -1, UniqueID: -1}
	nested := datapack.MonsterLoot{
		IDs: []uint16{bagID}, Chance: 50, SubType: -1, ActionID: -1, UniqueID: -1,
		Children: []datapack.MonsterLoot{coin, sword},
	}
	bag := mustItem(t, g, bagID, 1)
	g.fillMonsterLoot(bag, []datapack.MonsterLoot{coin, nested, sword})
	mustEq(t, "loot draw count", calls, len(rolls))
	contents := bag.Contents()
	if len(contents) != 2 {
		t.Fatalf("kept loot count = %d, want 2", len(contents))
	}
	mustEq(t, "newest kept item", contents[0].ID, 2376)
	mustEq(t, "oldest kept item", contents[1].ID, goldCoin)

	rolls = append(rolls, 0, 0, 0, 0, 0, 0)
	g.fillMonsterLoot(bag, slices.Repeat([]datapack.MonsterLoot{coin}, 7))
	mustEq(t, "loot count at capacity", len(bag.Contents()), 8)
	mustEq(t, "draws stop at capacity", calls, len(rolls))
}
