// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func combatTestScheduler(g *Game) *vsched {
	s := &vsched{now: g.now()}
	g.sched = s
	g.Now = func() int64 { return s.now }
	return s
}

func placeMonsterForCombatTest(g *Game, name string, at position.Position) *Creature {
	m := g.newMonster(&datapack.MonsterType{
		Name: name, Health: 20, HealthMax: 20, BaseSpeed: 200, TargetDistance: 1, LookCorpse: 5964, IsAttackable: true,
	})
	if !g.placeNewMonster(m, at, false, false, false) {
		return nil
	}
	return m
}

func assertCreatureReleased(t *testing.T, g *Game, c *Creature, tile *Tile) {
	t.Helper()
	if !c.IsRemoved() || c.checked || c.checkVector != -1 || c.eventWalk != 0 ||
		c.attackedTarget() != nil || c.Master() != nil || len(c.summons) != 0 || len(c.conditions) != 0 || len(c.events) != 0 {
		t.Errorf("%s retained combat state after removal", c.Name())
	}
	if c.monster != nil && (c.monster.followed != nil || len(c.monster.targets) != 0 || len(c.monster.friends) != 0) {
		t.Errorf("%s retained monster AI references", c.Name())
	}
	if p := c.player; p != nil {
		if p.followed != nil {
			t.Errorf("%s retained its follow target", c.Name())
		}
		if slices.Contains(g.playerOrder[:cap(g.playerOrder)], p) {
			t.Errorf("%s retained in the online player list", c.Name())
		}
	}
	if _, ok := g.usedAutoIDs[c.autoID]; ok || g.creatures[c.id] != nil || slices.Contains(tile.Creatures(), c) {
		t.Errorf("%s retained an ID reservation or tile membership", c.Name())
	}
	if slices.Contains(g.checkAdd[:cap(g.checkAdd)], c) {
		t.Errorf("%s retained in the pending creature checks", c.Name())
	}
	for _, vec := range g.checkVecs {
		if slices.Contains(vec[:cap(vec)], c) {
			t.Errorf("%s retained in a creature check bucket", c.Name())
		}
	}
	p := tile.pos
	leaf := g.leaves[leafKey(int32(p.X), int32(p.Y))]
	if slices.Contains(leaf[:cap(leaf)], c) {
		t.Errorf("%s retained in the spatial index", c.Name())
	}
}

func TestCombatDeathRelogReleasesPreviousPlayer(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{"Bob", pos(109, 105, 7), 4}, cfx{"Alice", pos(110, 105, 7), 4})
	g, original := s.g, clients["Alice"]
	var old *Player
	s.must(func() {
		old = s.pl("Alice")
		bob := s.pl("Bob")
		scheduler := combatTestScheduler(g)
		killer := placeMonsterForCombatTest(g, "Hunter", pos(111, 105, 7))
		if killer == nil {
			t.Error("could not place the attacker")
			return
		}
		tile := old.tile
		old.SetStorage(9102, "death")
		old.addCondition(ConditionSpec{Type: conditionHaste, ID: enums.CONDITIONID_COMBAT, Ticks: 5_000, SpeedDelta: 30})
		old.lastAttack = uint64(g.now())
		g.PlayerSetFightModes(old.id, FIGHTMODE_ATTACK, CHASEMODE_FOLLOW, SECUREMODE_OFF)
		g.PlayerSetAttackedCreature(old.id, killer.id)
		g.PlayerFollow(bob.id, old.id)
		if old.attacked != killer || old.followed != killer || bob.followed != &old.Creature ||
			!old.HasCondition(conditionHaste, 0) || !killer.monster.chooseTarget(&old.Creature) ||
			!killer.setAttackedCreature(&old.Creature) {
			t.Error("fixture has no reciprocal combat or observer references")
			return
		}
		if !g.combatChangeHealth(enums.COMBAT_PHYSICALDAMAGE, killer, &old.Creature, -old.health, 0, 0, false) ||
			old.health != 0 || !old.HasCondition(conditionInFight, 0) {
			t.Error("fixture failed to apply lethal combat damage")
			return
		}
		g.checkCreatures()
		scheduler.advance(1_000)
		if !old.IsRemoved() || !old.HasClient() || g.playerByGUID(old.guid) != nil || s.store.online[old.guid] ||
			s.store.saves != 1 || len(s.store.deaths) != 1 || s.store.deaths[0].guid != old.guid || original.count("relogin") != 1 {
			t.Error("death must save and remove the player once, retaining only the session for relogin")
		}
		if bob.followed != nil || killer.monster.followed == &old.Creature ||
			killer.attackedTarget() == &old.Creature || slices.Contains(killer.monster.targets, &old.Creature) {
			t.Error("a surviving player or monster retained the dead player as a target")
		}
		if _, held := g.usedAutoIDs[old.autoID]; !held {
			t.Error("old session released its ID before the client closed")
		}
		g.ClientDetached(old.id, original)
		old.ReleaseClient(original)
		assertCreatureReleased(t, g, &old.Creature, tile)
	})
	if t.Failed() {
		return
	}
	relogged := s.login("Alice", 20)
	s.must(func() {
		player := s.pl("Alice")
		if player == nil || player == old || relogged.accepted != player.id {
			t.Error("relogging after death did not load a new player")
			return
		}
		old.ReleaseClient(original)
		g.ClientDetached(old.id, original)
		value, _ := player.Storage(9102)
		if !g.IsCurrentPlayerClient(player.id, relogged) || player.Position() != player.masterPos ||
			player.health != player.healthMax || player.mana != player.manaMax || value != "death" ||
			player.HasCondition(conditionHaste, 0) || player.HasCondition(conditionInFight, 0) ||
			player.attacked != nil || player.followed != nil || s.store.saves != 1 || len(s.store.deaths) != 1 ||
			!s.store.online[player.guid] {
			t.Error("death relog loaded stale combat state or lost persisted player state")
		}
	})
	mustEq(t, "recovered panics", s.q.TickMetrics().RecoveredPanics, uint64(0))
}

func TestDeathAssistsUnsigned(t *testing.T) {
	// The unsigned limit wraps: -2 retains both attackers and -1 retains none.
	for _, tc := range []struct {
		config string
		want   int
	}{{"deathAssistCount = -2", 2}, {"deathAssistCount = -1", 0}} {
		s := newScenario(t, tc.config)
		s.must(func() {
			list := []deathEntry{{name: "fire"}, {name: "energy"}}
			if got := s.g.deathKillers(nil, list); len(got) != tc.want {
				t.Errorf("%s: %v, expected %d", tc.config, got, tc.want)
			}
		})
	}
}

func TestUnjustifiedKillUsesEffectiveSkull(t *testing.T) {
	for _, suppress := range []bool{false, true} {
		s, _ := combatScenario(t, "worldType = \"open\"\nuseFragHandler = true\n",
			cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
		s.must(func() {
			g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
			clockAt(g, 10000)
			wantSkull := enums.SKULL_WHITE
			if suppress {
				bob.group = &datapack.Group{CustomFlags: 1 << uint(enums.PlayerCustomFlag_NotGainSkull)}
				wantSkull = enums.SKULL_NONE
			}
			g.SetCreatureSkullType(&bob.Creature, enums.SKULL_WHITE)
			if bob.skull != enums.SKULL_WHITE || bob.Skull() != wantSkull {
				t.Errorf("NotGainSkull=%t: internal skull %d, effective %d, expected %d", suppress, bob.skull, bob.Skull(), wantSkull)
				return
			}
			alice.addInFightTicksFor(false, 60000)
			entry := deathEntry{killer: &alice.Creature, last: true, justify: true}
			if !alice.onKilledCreature(&bob.Creature, &entry) || entry.unjustified != suppress {
				t.Errorf("NotGainSkull=%t: Unwarranted death=%t, expected %t", suppress, entry.unjustified, suppress)
			}
		})
	}
}

func TestDeathBlessingLoot(t *testing.T) {
	for _, tc := range []struct {
		name          string
		base, step    int
		blessings     uint16
		roll          int32
		wantLootCount int
	}{
		{"standard reduction", 20, 5, 1, 1, 2},
		{"loss floor", 40, 5, 3, 1, 0},
		{"reduction floor", 10, 20, 0x7f, 10, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fmt.Sprintf("blessings = true\nblessingOnlyPremium = false\nblessingReductionBase = %d\nblessingReductionDecrement = %d\n", tc.base, tc.step)
			s, _, _ := apiScenario(t, cfg, "Alice")
			s.must(func() {
				g, p := s.g, s.pl("Alice")
				p.blessings, p.lootDrop = tc.blessings, lootDropFull
				p.lossPercent[enums.LOSS_CONTAINERS], p.lossPercent[enums.LOSS_ITEMS] = 50, 100
				g.CombatRandom = func(_, _ int32, _ tools.Distribution) int32 { return tc.roll }
				equip(t, g, p, SLOT_BACKPACK, bagID, 1)
				equip(t, g, p, SLOT_FEET, bootsID, 1)
				corpse := mustItem(t, g, bagID, 1)
				p.dropLoot(corpse)
				if got := len(corpse.Contents()); got != tc.wantLootCount {
					t.Errorf("corpse has %d items, want %d", got, tc.wantLootCount)
				}
			})
		})
	}
}

func TestDeathNPCLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard.xml")
	if err := os.WriteFile(path, []byte(`<npc name="Guard" attackable="1"><health now="100" max="100"/></npc>`), 0600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpc(path, datapack.NpcOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, action string
		wantDeaths   int
		wantRemoved  bool
	}{
		{"accepted", "", 1, true},
		{"veto", "veto", 0, false},
		{"revived by script", "revive", 1, false},
		{"removed by script", "remove", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g := e.s.g
				n := &npcAt(t, g, def, pos(109, 105, 7)).Creature
				id := n.id
				deaths := 0
				e.s.scripts.onPrepareDeath = func(v *Creature, _ []DeathEntry) bool {
					return v != n || tc.action != "veto"
				}
				e.s.scripts.onDeath = func(v *Creature, _ *Item, _ []DeathEntry) bool {
					if v == n {
						deaths++
						switch tc.action {
						case "revive":
							g.CreatureAddHealth(n, 100, 0, 0, true)
						case "remove":
							g.removeCreature(n, false)
						}
					}
					return true
				}
				g.CreatureAddHealth(n, -100, 0, 0, false)
				if n.health != 0 {
					t.Fatalf("NPC health after damage = %d, want 0", n.health)
				}
				for range 2 * eventCreatureCount {
					g.checkCreatures()
				}
				if removed := g.CreatureByID(id) == nil; deaths != tc.wantDeaths || removed != tc.wantRemoved {
					t.Errorf("deaths=%d removed=%t, want %d/%t", deaths, removed, tc.wantDeaths, tc.wantRemoved)
				}
			})
		})
	}
}

func TestDeathExperienceRespectsAdvanceDamage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		advance   bool
		wantLater uint64
	}{
		{"stable history", false, 40},
		{"history changed at advance", true, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "rateExperience = 1\nrateStaminaAboveNormal = 1\n", time.Unix(10, 0))
			e.s.must(func() {
				g, first, later := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
				if first.id > later.id {
					first, later = later, first
				}
				for _, p := range []*Player{first, later} {
					p.level, p.experience, p.stamina = 20, expForLevel(20), 2460*STAMINA_MULTIPLIER
				}
				if tc.advance {
					first.experience = expForLevel(first.level+1) - 1
				}
				victim := g.newMonster(&datapack.MonsterType{Health: 50, HealthMax: 50, Experience: 120})
				if !g.placeNewMonster(victim, pos(109, 105, 7), false, false, false) {
					t.Fatal("could not place victim")
				}
				victim.addDamagePoints(nil, 10)
				victim.addDamagePoints(&first.Creature, 30)
				victim.addDamagePoints(&later.Creature, 20)
				victim.health = 0
				advanced := false
				e.h.advanceProbe = func(p *Player) string {
					if p == first {
						advanced = true
						victim.addDamagePoints(nil, 60)
					}
					return ""
				}
				firstXP, laterXP := first.experience, later.experience
				if !g.creatureOnDeath(victim) || advanced != tc.advance {
					t.Fatalf("death failed or advance=%t, want advance=%t", advanced, tc.advance)
				}
				if a, b := first.experience-firstXP, later.experience-laterXP; a != 60 || b != tc.wantLater {
					t.Errorf("kill credits = %d/%d, want 60/%d", a, b, tc.wantLater)
				}
			})
		})
	}
}

func TestFrozenDeathDropsEmptyCorpse(t *testing.T) {
	s, _, store, client := newFrozenSaveScenario(t)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		giveBackpackWithItems(t, g, alice, mustItem(t, g, goldCoin, 1))
		if !alice.Save(false) {
			t.Fatal("could not store Alice's inventory")
		}
		alice.SwitchSaving()
		if alice.saving {
			t.Fatal("could not stop saving Alice")
		}
	})
	assertFrozenSaveBlocksDeath(t, s, client)
	assertFrozenSavePreservesCoin(t, s, store)
}

func assertFrozenSaveBlocksDeath(t *testing.T, s *scenario, client *recClient) {
	t.Helper()
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		tile := alice.tile
		client.verbose = true
		mark := len(client.events())
		alice.health, alice.skull = 0, enums.SKULL_RED
		if !g.creatureOnDeath(&alice.Creature) || !alice.IsRemoved() {
			t.Fatal("the frozen player did not finish dying")
		}
		if len(only(since(client, mark), "reminv:")) != 0 {
			t.Error("death sent inventory removals for the frozen player")
		}
		for _, item := range tile.Items() {
			if item.ID == uint16(enums.ITEM_MALE_CORPSE) || item.ID == uint16(enums.ITEM_FEMALE_CORPSE) {
				if len(item.Contents()) != 0 {
					t.Fatal("the corpse contains items from the frozen player")
				}
				return
			}
		}
		t.Fatal("the player left no corpse")
	})
}

// A dead player leaves the list; its links must close in the same commit.
func TestDeathSaveClosesLinks(t *testing.T) {
	s, _, hs, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
	store := newDurableSaveStore(s, hs)
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		h.owner = alice.guid
		bag := giveBackpackWithItems(t, g, alice)
		from := pos(111, 106, 7)
		coin := placeItem(t, g, from, goldCoin)
		if rv, _ := g.internalMoveItem(nil, cyl{t: g.Map.TileAt(from)}, cyl{c: bag}, coin, indexWhereever, 1, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
			t.Fatalf("move to the bag: %v", rv)
		}
		g.removeCreatureDeath(alice)
		last := store.batches[len(store.batches)-1]
		if !hasPlayer(last, alice.guid) || len(last.Houses) != 1 || last.Houses[0].ID != h.id || !last.Players[0].PreSave {
			t.Errorf("the death save lacks the house: %d houses, presave %t", len(last.Houses), last.Players[0].PreSave)
		}
		if len(g.saves.durable.links.edges) != 0 {
			t.Error("the death left a link to a player that is no longer online")
		}
	})
}

func TestDeathContainerUsesDefaultCount(t *testing.T) {
	s, _ := combatScenario(t, "deathContainerId = 2161\n", cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Bob")
		prepareVictim(p)
		g.creatureOnDeath(&p.Creature)
		backpack := p.inventory[SLOT_BACKPACK]
		if want := uint16(200); backpack == nil || backpack.ID != 2161 || backpack.Charges() != want {
			t.Fatalf("death item: %v, expected count %d", backpack, want)
		}
	})
}

func TestDeathFlowAndLosses(t *testing.T) {
	s, cl := combatScenario(t, "useFragHandler = true\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 10_000_000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Alice"].verbose, cl["Bob"].verbose = true, true
		prepareVictim(bob)
		alice.addInFightTicksFor(true, 60000)
		bob.addInFightTicksFor(false, 60000)
		bob.addDamagePoints(&alice.Creature, 10)
		bobTile := bob.tile

		am, bm := len(cl["Alice"].events()), len(cl["Bob"].events())
		if !g.creatureOnDeath(&bob.Creature) {
			t.Fatal("onDeath should return true")
		}
		if got := only(since(cl["Alice"], am), "text:0x15"); len(got) != 1 || !strings.Contains(got[0], "Warning! The murder of Bob was not justified.") {
			t.Errorf("frag warning: %v", got)
		}
		got := only(since(cl["Bob"], bm), "downgrade", "text:0x16", "icons", "stats", "skills", "remove:", "relogin")
		// Ending INFIGHT sends the first icon update before downgrading the player.
		want := []string{"icons:0", "text:0x16:You were downgraded from Level 20 to Level 19.", "icons:0", "stats", "skills", "remove:Bob@111,105,7#2", "relogin"}
		wantEventsPrefix(t, "victim", got, want)
		if bob.experience != 88920 || bob.level != 19 || bob.levelPct != 35 {
			t.Errorf("experience %d, level %d (%d%%)", bob.experience, bob.level, bob.levelPct)
		}
		if bob.magLevel != 1 || bob.manaSpent != 4088 || bob.magLevelPct != 85 {
			t.Errorf("magic level %d/%d (%d%%)", bob.magLevel, bob.manaSpent, bob.magLevelPct)
		}
		if bob.skills[enums.SKILL_SWORD][SKILL_LEVEL] != 10 || bob.skills[enums.SKILL_SWORD][SKILL_TRIES] != 22 {
			t.Errorf("sword %v", bob.skills[enums.SKILL_SWORD])
		}
		if bob.healthMax != 315 || bob.manaMax != 90 || bob.capacity != 575 {
			t.Errorf("maximum %d/%d and %v capacity, expected 315/90 and 575 oz (gaincap 25 of vocations.xml, raw)", bob.healthMax, bob.manaMax, bob.capacity)
		}
		if b := bob.inventory[SLOT_BACKPACK]; b == nil || b.ID != 1987 {
			t.Errorf("death bag: %v", b)
		}
		if bob.loginPos != bob.masterPos || bob.blessings != 0 {
			t.Errorf("%v Temple %v Blessings %d", bob.loginPos, bob.masterPos, bob.blessings)
		}
		var corpse *Item
		for _, it := range bobTile.items {
			if it.ID == 3058 {
				corpse = it
			}
		}
		if corpse == nil || corpse.specialDescription() != "You recognize Bob. He was killed by Alice." {
			t.Errorf("body: %v", corpse)
		}
		if len(s.store.deaths) != 1 {
			t.Fatalf("recorded deaths: %d", len(s.store.deaths))
		}
		d := s.store.deaths[0]
		if d.guid != bob.guid || d.level != 20 || len(d.killers) != 1 ||
			d.killers[0].PlayerGUID != alice.guid || !d.killers[0].Last || !d.killers[0].Unjustified {
			t.Errorf("player_deaths: %+v", d)
		}
		if !alice.pzLocked || !alice.HasCondition(conditionInFight, 0) {
			t.Error("the killer's INFIGHT condition should be refreshed with pzLock")
		}
		if !bob.IsRemoved() {
			t.Error("the victim should have been removed from the map")
		}
	})
}

func TestDeathLootDropThresholds(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 10_000_000)
		bob := s.pl("Bob")
		cl["Bob"].verbose = true
		corpse := mustItem(t, g, 3058, 1)
		bag := mustItem(t, g, bagID, 1)
		g.AddPlayerItem(bob, bag, false, SLOT_BACKPACK)
		sword := mustItem(t, g, 2376, 1)
		g.AddPlayerItem(bob, sword, false, SLOT_LEFT)
		bob.lossPercent = [5]uint32{100, 100, 100, 100, 100}
		// Loss rolls use inventory index order, so the backpack precedes the left hand.
		run := func(rolls ...int32) {
			steps := make([]rollStep, len(rolls))
			for i, r := range rolls {
				steps[i] = rs(1, 100, tools.DistroUniform, r)
			}
			check := expectRolls(t, g, steps...)
			bob.dropLoot(corpse)
			check()
		}
		run(100, 9)
		if bob.inventory[SLOT_BACKPACK] != bag || bob.inventory[SLOT_LEFT] != nil || sword.parentContainer() != corpse {
			t.Errorf("[100,9]: backpack %v, hand %v", bob.inventory[SLOT_BACKPACK], bob.inventory[SLOT_LEFT])
		}
		got := only(since(cl["Bob"], 0), "reminv:", "stats")
		if n := len(got); n < 3 || got[n-3] != "reminv:6" || got[n-2] != "stats" || got[n-1] != "reminv:6" {
			t.Errorf("[100,9]: %v", got)
		}
		g.internalMoveItem(nil, cyl{c: corpse}, cyl{p: bob}, sword, int32(SLOT_LEFT), 1, 0)
		run(99, 10)
		if bob.inventory[SLOT_BACKPACK] != nil || bob.inventory[SLOT_LEFT] != sword || bag.parentContainer() != corpse {
			t.Errorf("[99,10]: backpack %v, hand %v", bob.inventory[SLOT_BACKPACK], bob.inventory[SLOT_LEFT])
		}
		for _, skull := range []enums.Skulls{enums.SKULL_RED, enums.SKULL_BLACK} {
			g.internalMoveItem(nil, cyl{c: corpse}, cyl{p: bob}, bag, int32(SLOT_BACKPACK), 1, 0)
			if sword.parentContainer() == corpse {
				g.internalMoveItem(nil, cyl{c: corpse}, cyl{p: bob}, sword, int32(SLOT_LEFT), 1, 0)
			}
			bob.skull = skull
			run(100, 100)
			if bob.inventory[SLOT_BACKPACK] != nil || bob.inventory[SLOT_LEFT] != nil {
				t.Errorf("skull %d must take everything down", skull)
			}
		}
		bob.skull = enums.SKULL_NONE
		bob.lootDrop = lootDropPrevent
		g.internalMoveItem(nil, cyl{c: corpse}, cyl{p: bob}, sword, int32(SLOT_LEFT), 1, 0)
		none := expectRolls(t, g)
		bob.dropLoot(corpse)
		none()
		if bob.inventory[SLOT_LEFT] != sword {
			t.Error("PREVENT saves items")
		}
	})
}

func TestBlessingLowersThresholds(t *testing.T) {
	s, _ := combatScenario(t, "blessings = true\nblessingOnlyPremium = true\n", cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		bob := s.pl("Bob")
		bob.lossPercent = [5]uint32{100, 100, 100, 100, 100}
		corpse := mustItem(t, g, 3058, 1)
		bag := mustItem(t, g, bagID, 1)
		g.AddPlayerItem(bob, bag, false, SLOT_BACKPACK)
		sword := mustItem(t, g, 2376, 1)
		g.AddPlayerItem(bob, sword, false, SLOT_LEFT)
		bob.blessings = 1 << 0
		if bob.getBlessings() != 1 {
			t.Fatalf("effective blessings: %d", bob.getBlessings())
		}
		check := expectRolls(t, g, rs(1, 100, tools.DistroUniform, 70), rs(1, 100, tools.DistroUniform, 7))
		bob.dropLoot(corpse)
		check()
		if bob.inventory[SLOT_BACKPACK] != bag || bob.inventory[SLOT_LEFT] != sword {
			t.Error("[70,7] with one blessing: both items stay (thresholds 70 and 7)")
		}
		bob.premiumDays = 0
		g.Config = testConfig(t, "blessings = true\nblessingOnlyPremium = true\nfreePremium = false\n")
		if bob.getBlessings() != 0 {
			t.Errorf("without premium: %d", bob.getBlessings())
		}
	})
}

func TestFragBanishment(t *testing.T) {
	s, cl := combatScenario(t, "useFragHandler = true\nuseBlackSkull = false\nbanishmentLength = 7\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		now := clockAt(g, 1_000_000_000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Alice"].verbose = true
		alice.skull = enums.SKULL_RED
		nowSec := g.nowSeconds()
		s.store.unjustified = map[uint32][]int64{alice.guid: {nowSec - 100, nowSec - 200, nowSec - 300, nowSec - 400, nowSec - 500}}
		am := len(cl["Alice"].events())
		if !alice.addUnjustifiedKill(bob, true) {
			t.Fatal("addUnjustifiedKill")
		}
		if len(s.store.banished) != 1 {
			t.Fatalf("bans: %d", len(s.store.banished))
		}
		b := s.store.banished[0]
		if b.account != alice.accountID || b.reason != 20 || b.action != enums.ACTION_BANISHMENT || b.comment != "Unjustified player killing." ||
			b.admin != 0 || b.guid != alice.guid || b.statement != "" || b.expires != nowSec+int64(g.cfgNum(config.KillsBanLength)) {
			t.Errorf("ban: %+v", b)
		}
		got := only(since(cl["Alice"], am), "text:0x19", "effect:", "text:0x15")
		if len(got) < 2 || !strings.Contains(got[0], "Warning! The murder of Bob") || !strings.Contains(strings.Join(got, "|"), "You have been banished.") {
			t.Errorf("outputs: %v", got)
		}
		_ = now
		s.store.banRefuse = true
		am = len(cl["Alice"].events())
		alice.addUnjustifiedKill(bob, true)
		if len(s.store.banished) != 1 || strings.Contains(strings.Join(since(cl["Alice"], am), "|"), "banished") {
			t.Errorf("refusal: %d lines, events %v", len(s.store.banished), since(cl["Alice"], am))
		}
	})
}

func TestPreventDropAmuletAndHardcore(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		clockAt(g, 10_000_000)
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Bob"].verbose = true
		prepareVictim(bob)
		amulet := mustItem(t, g, 2173, 1)
		g.AddPlayerItem(bob, amulet, false, SLOT_NECKLACE)
		sword := mustItem(t, g, 2376, 1)
		g.AddPlayerItem(bob, sword, false, SLOT_LEFT)
		bob.addDamagePoints(&alice.Creature, 5)
		mark := len(cl["Bob"].events())
		check := expectRolls(t, g)
		if !g.creatureOnDeath(&bob.Creature) {
			t.Fatal("onDeath")
		}
		check()
		wantEvents(t, "body before consuming the load", only(since(cl["Bob"], mark), "addtile:3058", "reminv:2"), []string{"addtile:3058@111,105,7#3", "reminv:2"})
		if sword.parentContainer() != nil && sword.parentContainer().ID == 3058 {
			t.Error("the sword went into the corpse despite preventDrop")
		}
		if bob.inventory[SLOT_NECKLACE] != nil {
			t.Error("the single-charge amulet should have been consumed")
		}
		if bob.experience != 88920 || bob.level != 19 {
			t.Errorf("loss of experience cannot be cancelled: exp %d, level %d", bob.experience, bob.level)
		}
	})

	s2, cl2 := combatScenario(t, "", cfx{"Bob", pos(111, 105, 7), 4})
	s2.must(func() {
		g := s2.g
		clockAt(g, 10_000_000)
		bob := s2.pl("Bob")
		cl2["Bob"].verbose = true
		prepareVictim(bob)
		bob.tile.SetFlag(TILESTATE_HARDCOREZONE)
		before := bob.experience
		mark := len(cl2["Bob"].events())
		if !g.creatureOnDeath(&bob.Creature) {
			t.Fatal("onDeath")
		}
		if bob.Position() != bob.masterPos {
			t.Errorf("hardcore: position %v, temple %v", bob.Position(), bob.masterPos)
		}
		got := only(since(cl2["Bob"], mark), "stats", "icons", "health", "relogin", "remove:")
		if len(got) < 3 || got[0] != "stats" || !strings.HasPrefix(got[1], "icons") || !strings.HasPrefix(got[2], "health") {
			t.Errorf("hardcore: %v, expected 0xA0, 0xA2, 0x8C", got)
		}
		if strings.Contains(strings.Join(got, "|"), "relogin") || len(s2.store.deaths) != 0 || bob.experience != before {
			t.Errorf("hardcore doesn't lose anything or record death: %v, %d deaths, exp %d→%d", got, len(s2.store.deaths), before, bob.experience)
		}
		if bob.health != bob.healthMax || bob.lootDrop != lootDropFull {
			t.Errorf("health %d/%d, lootDrop %d", bob.health, bob.healthMax, bob.lootDrop)
		}
	})
}

func TestDeathBlessingAndVetoes(t *testing.T) {
	for _, phase := range []string{"blessing", "prepare", "kill", "death"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := combatScenario(t, "blessings = true\nblessingOnlyPremium = true\n", cfx{"Bob", pos(111, 105, 7), 4}, cfx{"Alice", pos(110, 105, 7), 4})
			s.must(func() {
				g, p := s.g, s.pl("Bob")
				prepareVictim(p)
				p.blessings = 1
				bag, sword := mustItem(t, g, bagID, 1), mustItem(t, g, 2376, 1)
				g.AddPlayerItem(p, bag, false, SLOT_BACKPACK)
				g.AddPlayerItem(p, sword, false, SLOT_LEFT)
				tile := p.tile
				count := tile.ThingCount()
				var got []string
				s.scripts.onPrepareDeath = func(*Creature, []DeathEntry) bool {
					got = append(got, "prepare")
					return phase != "prepare"
				}
				if phase == "kill" {
					p.addDamagePoints(&s.pl("Alice").Creature, 10)
					s.scripts.onKill = func(_, _ *Creature, _ DeathEntry) bool {
						got = append(got, "kill")
						return false
					}
				}
				s.scripts.onDeath = func(_ *Creature, corpse *Item, _ []DeathEntry) bool {
					got = append(got, "death")
					if corpse == nil {
						t.Error("DEATH must receive the corpse")
					}
					return phase != "death"
				}
				var rolls []rollStep
				if phase == "blessing" {
					rolls = []rollStep{rs(1, 100, tools.DistroUniform, 70), rs(1, 100, tools.DistroUniform, 7)}
				}
				check := expectRolls(t, g, rolls...)
				ok := g.creatureOnDeath(&p.Creature)
				check()
				if phase == "prepare" || phase == "kill" {
					want := []string{"prepare"}
					if phase == "kill" {
						want = append(want, "kill")
					}
					wantEvents(t, "veto of death", got, want)
					if ok || p.IsRemoved() || p.experience != 98800 || len(s.store.deaths) != 0 || tile.ThingCount() != count {
						t.Fatal("the veto must stop death before the body and history")
					}
					return
				}
				wantEvents(t, "order of Death", got, []string{"prepare", "death"})
				if !ok || !p.IsRemoved() || p.experience != 98800-9089 || len(s.store.deaths) != 1 {
					t.Fatalf("death with one blessing: exp=%d removed=%v", p.experience, p.IsRemoved())
				}
				corpse := tile.TopDownItem()
				if phase == "death" && (corpse != nil || tile.ThingCount() != count-1) {
					t.Fatal("DEATH vetoes only the corpse and the splash")
				}
				if phase == "blessing" && (corpse == nil || corpse.ID != 3058) {
					t.Fatal("death without veto must create body")
				}
				if p.inventory[SLOT_BACKPACK] != bag || p.inventory[SLOT_LEFT] != sword {
					t.Fatal("blessing or veto of the corpse must preserve the items")
				}
			})
		})
	}
}

func TestDeathUsesReloadedMonsterDescriptionInCorpse(t *testing.T) {
	s, _ := combatScenario(t, "deathListEnabled = true\n", cfx{"Bob", pos(111, 105, 7), 4})
	dir := t.TempDir()
	index, monsterXML := filepath.Join(dir, "monsters.xml"), filepath.Join(dir, "rat.xml")
	if err := os.WriteFile(index, []byte(`<monsters><monster name="Rat" file="rat.xml"/></monsters>`), 0600); err != nil {
		t.Fatal(err)
	}
	writeRat := func(desc string) error {
		xml := fmt.Sprintf(`<monster name="Rat" nameDescription="%s"><health now="20" max="20"/></monster>`, desc)
		return os.WriteFile(monsterXML, []byte(xml), 0600)
	}
	if err := writeRat("a brown rat"); err != nil {
		t.Fatal(err)
	}
	before, warnings, err := datapack.LoadMonsters(index, s.g.Items)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("initial catalogue: %v %v", err, warnings)
	}
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		clockAt(g, 10000)
		g.Monsters = before
		id, result := g.CreateMonster("Rat", pos(112, 105, 7), false, false)
		if result != MonsterPlaced {
			t.Errorf("rat placement: %v", result)
			return
		}
		rat := g.CreatureByID(id)
		if err := writeRat("a silver rat"); err != nil {
			t.Error(err)
			return
		}
		after, warnings, err := before.Reload(index, g.Items, datapack.MonsterOptions{})
		if err != nil || len(warnings) != 0 {
			t.Errorf("reloaded catalog: %v %v", err, warnings)
			return
		}
		g.Reloader = &monsterReloadHooks{catalog: after}
		if !g.reloadInfo(RELOAD_MONSTERS, 0) || rat.NameDescription() != "a silver rat" {
			t.Error("the recharge did not update the live Rat")
			return
		}
		tile := bob.tile
		prepareVictim(bob)
		bob.addDamagePoints(rat, 10)
		if !g.creatureOnDeath(&bob.Creature) {
			t.Error("Bob's death")
			return
		}
		corpse := tile.TopDownItem()
		if corpse == nil || corpse.ID != uint16(enums.ITEM_MALE_CORPSE) {
			t.Error("absent corpse")
		} else if got := corpse.specialDescription(); got != "You recognize Bob. He was killed by a silver rat." {
			t.Errorf("description of corpse: %q", got)
		}
		if deaths := s.store.deaths; len(deaths) != 1 || len(deaths[0].killers) != 1 {
			t.Errorf("death history: %+v", deaths)
		} else if got := deaths[0].killers[0].Environment; got != "a silver rat" {
			t.Errorf("author description in history: %q", got)
		}
	})
}

func TestPreventLossDeathAndRelogin(t *testing.T) {
	for _, drop := range []bool{true, false} {
		t.Run(fmt.Sprintf("preventDrop=%v", drop), func(t *testing.T) {
			s, cl := combatScenario(t, "blessings = true\n", cfx{"Bob", pos(111, 105, 7), 4})
			s.must(func() {
				g, p := s.g, s.pl("Bob")
				prepareVictim(p)
				p.masterPos = pos(95, 117, 7)
				p.blessings = 1
				p.addInFightTicksFor(true, 60000)
				cl["Bob"].verbose = true
				amulet := mustItem(t, g, 2173, 1)
				ab := &amulet.Type().Abilities
				original := *ab
				defer func() { *ab = original }()
				ab.PreventLoss, ab.PreventDrop = true, drop
				g.AddPlayerItem(p, amulet, false, SLOT_NECKLACE)
				tile := p.tile
				var rolls []rollStep
				if !drop {
					rolls = []rollStep{rs(1, 100, tools.DistroUniform, 100)}
				}
				check := expectRolls(t, g, rolls...)
				mark := len(cl["Bob"].events())
				if !g.creatureOnDeath(&p.Creature) {
					t.Fatal("protected death")
				}
				check()
				corpse := tile.TopDownItem()
				if corpse == nil || corpse.ID != 3058 || len(corpse.ext.contents) != 0 || len(s.store.deaths) != 1 {
					t.Fatal("empty and historical corpse")
				}
				got := only(since(cl["Bob"], mark), "reminv:2", "text:0x16", "skills", "relogin")
				want := []string{"relogin"}
				if drop {
					want = []string{"reminv:2", "relogin"}
				}
				wantEvents(t, "protection and re-entry", got, want)
			})
			c := s.login("Bob", 10)
			s.must(func() {
				p := s.pl("Bob")
				if c.accepted == 0 || p == nil {
					t.Fatal("new login")
				}
				if drop && uint32(p.FreeCapacity()*100) != 60000 {
					t.Errorf("free capacity in yarn: %d", uint32(p.FreeCapacity()*100))
				}
				if p.Position() != pos(95, 117, 7) || p.level != 20 || p.experience != 98800 ||
					p.magLevel != 2 || p.manaSpent != 0 || p.skills[enums.SKILL_SWORD] != [3]uint32{10, 25, 50} ||
					p.health != 330 || p.mana != 95 || p.blessings != 1 || p.inventory[SLOT_BACKPACK] != nil ||
					(p.inventory[SLOT_NECKLACE] == nil) != drop {
					t.Errorf("protected status after loading: pos=%v exp=%d ML=%d HP=%d mana=%d skill=%v", p.Position(), p.experience, p.magLevel, p.health, p.mana, p.skills[enums.SKILL_SWORD])
				}
			})
		})
	}
}

func TestBlessingLossFloor(t *testing.T) {
	s, _, _ := apiScenario(t, "blessings = true\neachBlessReduction = 8\n", "Alice")
	s.must(func() {
		p := s.pl("Alice")
		p.level, p.experience, p.skillLoss = 1, 50, true
		p.blessings = 0x1f
		p.lossPercent[enums.LOSS_EXPERIENCE] = 10
		if got := p.lostExperience(); got != 0 {
			t.Errorf("XP loss with five blessings = %d, expected 0", got)
		}
		p.applyDeathLosses()
		if p.experience != 50 {
			t.Errorf("XP remaining = %d, expected 50", p.experience)
		}

		p.experience, p.magLevel, p.manaSpent = 0, 2, 99
		p.lossPercent[enums.LOSS_MANA] = 100
		p.applyDeathLosses()
		if p.magLevel != 2 || p.manaSpent != 99 {
			t.Errorf("death without XP or loss: magic=%d mana spent=%d, expected 2/99", p.magLevel, p.manaSpent)
		}
	})
}

func TestUnsignedDeathSkillLoss(t *testing.T) {
	s, _, _ := apiScenario(t, "", "Alice")
	s.must(func() {
		p := s.pl("Alice")
		p.level, p.experience, p.skillLoss = 20, 98_800, true
		p.lossPercent[enums.LOSS_EXPERIENCE] = 100
		p.lossPercent[enums.LOSS_SKILLS] = 1
		const tries = uint32(3_000_000_000)
		p.skills[enums.SKILL_SWORD] = [3]uint32{10, tries, 0}
		p.applyDeathLosses()
		sword := p.skills[enums.SKILL_SWORD]
		const want = tries - 3_333_334
		if sword[SKILL_LEVEL] != 10 || sword[SKILL_TRIES] != want {
			t.Errorf("sword after death = %v, expected level 10 and %d attempts", sword, want)
		}
	})
}
