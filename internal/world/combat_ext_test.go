// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestCreatureSquareNotification(t *testing.T) {
	s, clients := combatScenario(t, "",
		cfx{"Alice", pos(107, 105, 7), 4},
		cfx{"Beto", pos(108, 105, 6), 4},
		cfx{"Carla", pos(135, 105, 7), 4},
	)
	npcType := loadCommerceNPC(t)
	s.must(func() {
		g := s.g
		alice, carla := s.pl("Alice"), s.pl("Carla")
		viewer := &recClient{}
		alice.cast.viewers = []*castViewer{{client: viewer, owner: alice}}
		clients["Viewer"] = viewer

		rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 100, HealthMax: 100})
		if !g.placeNewMonster(rat, pos(109, 105, 7), false, false, false) {
			t.Error("creation of the probe monster")
			return
		}
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) {
			return npcType, nil
		}
		npcID, loaded := g.CreateNPC(npcType.Key(), pos(110, 105, 7))
		npc := g.CreatureByID(npcID)
		if !loaded || npc == nil {
			t.Error("creation of probe NPC")
			return
		}

		check := func(label string, target, to *Creature, recipients ...string) {
			marks := make(map[string]int, len(clients))
			for name, client := range clients {
				marks[name] = len(client.events())
			}
			g.AddCreatureSquare(target, 215, to)
			for name, client := range clients {
				var want []string
				if slices.Contains(recipients, name) {
					want = []string{"square:Rat:215"}
				}
				wantEvents(t, label+"/"+name, only(since(client, marks[name]), "square:"), want)
			}
		}
		check("multi-pisus area", rat, nil, "Alice", "Viewer", "Beto")
		check("owner and viewer", rat, &alice.Creature, "Alice", "Viewer")
		// The protocol session filters visibility. This client records the call.
		check("explicit recipient outside the area", rat, &carla.Creature, "Carla")
		check("Explicit NPC", rat, npc)
		check("explicit monster", rat, rat)
		alice.client = nil
		check("owner without session", rat, &alice.Creature)
		alice.client = clients["Alice"]
		check("null target", nil, &alice.Creature)
		if !g.removeCreature(rat, false) {
			t.Error("removal of probe monster")
			return
		}
		check("target removed", rat, &alice.Creature)
	})
}

func TestCombatExtAreaRectangular(t *testing.T) {
	for _, tc := range []struct {
		name string
		ext  [][]uint32
		want [3][2]uint16
	}{
		{"wide", [][]uint32{{1, 1, 1, 1, 0}, {0, 0, 0, 1, 3}}, [3][2]uint16{{0, 1}, {4, 0}, {5, 0}}},
		{"tall", [][]uint32{{1, 0}, {0, 1}, {1, 0}, {0, 0}, {1, 3}}, [3][2]uint16{{0, 4}, {1, 0}, {8, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			area := NewCombatArea([][]uint32{{3}}, tc.ext)
			for i, dir := range [...]position.Direction{position.NORTHEAST, position.SOUTHWEST, position.SOUTHEAST} {
				m := area.areas[dir]
				want := tc.want[i]
				if got := [2]uint16{m.centerX, m.centerY}; got != want {
					t.Errorf("direction %v: center %v, want %v", dir, got, want)
				} else if !m.data[m.centerY][m.centerX] {
					t.Errorf("direction %v: center cell missing at %v", dir, want)
				}
			}
		})
	}
}

func TestCombatCreatureFieldsAndSpeed(t *testing.T) {
	s, clients := moveScenario(t)
	s.must(func() {
		g, c := s.g, &s.pl("Alice").Creature
		client := clients["Bob"]
		client.verbose = true
		mark := len(client.events())
		health, mana, baseSpeed := c.Health(), c.Mana(), c.BaseSpeed()

		c.SetSpeakType(enums.SPEAK_CLASS_LAST)
		c.SetMaxHealth(1 << 31)
		c.SetMaxMana(^uint32(0))
		c.SetDropLoot(false)
		if c.SpeakType() != enums.SPEAK_CLASS_LAST || c.lootDrop != lootDropNone ||
			c.healthMax != -1<<31 || c.manaMax != -1 || c.Health() != health || c.Mana() != mana {
			t.Fatal("setters must preserve the current and record speech, maximums int32 and LOOT_DROP_NONE")
		}
		c.SetDropLoot(true)
		if c.lootDrop != lootDropFull {
			t.Fatal("activate loot should save LOOT_DROP_FULL")
		}
		if events := since(client, mark); len(events) != 0 {
			t.Errorf("setters have posted packets: %v", events)
		}

		g.ChangeSpeed(c, 2_000)
		g.ChangeSpeed(c, -2_000)
		if c.BaseSpeed() != baseSpeed || c.varSpeed != 0 {
			t.Fatal("the delta shall change only the variable speed")
		}
		wantEvents(t, "0x8F with stepSpeed", only(since(client, mark), "speed:"), []string{
			fmt.Sprintf("speed:Alice:%d", SPEED_MAX), fmt.Sprintf("speed:Alice:%d", c.StepSpeed()),
		})
	})
}

type combatHealthClient struct{ *recClient }

func (c *combatHealthClient) SendCreatureHealth(target *Creature) {
	c.rec("health:%s:%t", target.Name(), target.HideHealth())
}

func TestCombatHideHealthNotifications(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4}, cfx{"Carol", pos(130, 105, 7), 4})
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		bob, carol := clients["Bob"], clients["Carol"]
		s.pl("Bob").client = &combatHealthClient{bob}
		s.pl("Carol").client = &combatHealthClient{carol}
		mb, mc := len(bob.events()), len(carol.events())
		g.SetHideHealth(&p.Creature, true)
		g.SetHideHealth(&p.Creature, true)
		g.SetHideHealth(&p.Creature, false)
		wantEvents(t, "0x8C includes repeated value", only(since(bob, mb), "health:"), []string{
			"health:Alice:true", "health:Alice:true", "health:Alice:false",
		})
		wantEvents(t, "0x8C only for those who see", only(since(carol, mc), "health:"), nil)
	})
}

func TestCombatMonsterTargets(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		a, b := &s.pl("Alice").Creature, &s.pl("Bob").Creature
		c := g.newMonster(&datapack.MonsterType{Name: "Hunter", Health: 50, HealthMax: 50, IsHostile: true, IsAttackable: true})
		if !g.placeNewMonster(c, pos(111, 106, 7), false, false, false) {
			t.Fatal("fixture: place the monster")
		}
		m := c.monster
		m.targets = []*Creature{a}
		if g.MonsterSetTarget(c, b) || !g.MonsterSetTarget(c, a) || m.attacked != a {
			t.Fatal("choosing free target requires it to be on the list")
		}
		m.targets = []*Creature{b}
		if !g.MonsterChangeTarget(c) || m.attacked != b {
			t.Fatal("exchange target should search the list")
		}
		m.targets = nil
		if !g.MonsterChangeTarget(c) || m.attacked != b {
			t.Fatal("without candidates the command still confirms")
		}

		c.master = a
		m.targets = []*Creature{a}
		if g.MonsterSetTarget(c, a) || !g.MonsterChangeTarget(c) || m.attacked != b {
			t.Fatal("invocation refuses direct selection and confirms the exchange without exchanging")
		}
		if g.MonsterSetTarget(a, b) || g.MonsterChangeTarget(a) {
			t.Fatal("command must refuse creature that is not monster")
		}
	})
}

func TestCombatDispelDirect(t *testing.T) {
	s, clients := combatScenario(t, "ghostModeSpellEffects = false", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(112, 105, 7), 4})
	s.must(func() {
		g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
		client := clients["Bob"]
		client.verbose = true
		p := NewCombatParams()
		p.Dispel, p.Impact = conditionDrunk, uint8(enums.MAGIC_EFFECT_POFF)
		wantImpact := []string{fmt.Sprintf("effect:%d@112,105,7", p.Impact)}
		giveCondition := func() {
			if _, ok := b.addCondition(ConditionSpec{Type: p.Dispel, ID: enums.CONDITIONID_DEFAULT, Ticks: -1}); !ok {
				t.Fatal("fixture: add condition")
			}
		}

		giveCondition()
		mark := len(client.events())
		if g.CombatDispel(0, 0, p) || g.CombatDispel(^uint32(0), b.id, p) ||
			!g.CombatDispel(b.id, b.id, p) || !b.HasCondition(p.Dispel, 0) {
			t.Fatal("invalid IDs should fail and a vetoed aggressive self-dispel should succeed without removing the condition")
		}
		wantEvents(t, "invalid IDs or a veto should produce no impact", only(since(client, mark), "effect:"), nil)
		if !g.CombatDispel(0, b.id, p) || b.HasCondition(p.Dispel, 0) {
			t.Fatal("caster 0 must remove the target condition")
		}
		if !g.CombatDispel(0, b.id, p) {
			t.Fatal("Valid IDs without condition also confirm")
		}
		wantEvents(t, "target impact on each permitted call", only(since(client, mark), "effect:"), []string{wantImpact[0], wantImpact[0]})

		a.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotBeSeen}
		giveCondition()
		mark = len(client.events())
		if !g.CombatDispel(a.id, b.id, p) || b.HasCondition(p.Dispel, 0) {
			t.Fatal("caster ghost should remove target condition allowed")
		}
		wantEvents(t, "no effect ghost", only(since(client, mark), "effect:"), nil)
		var err error
		g.Config, err = g.Config.WithBool(config.GhostSpellEffects, true)
		if err != nil {
			t.Fatal(err)
		}
		g.CombatDispel(a.id, b.id, p)
		p.Impact = combatEffectNone
		g.CombatDispel(a.id, b.id, p)
		wantEvents(t, "ghost with enabled effect and NONE ignored", only(since(client, mark), "effect:"), wantImpact)
	})
}
