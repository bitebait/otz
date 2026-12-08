// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestGateJ2MonsterDisappearOrder(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4})
	def := loadCommerceNPC(t)
	s.must(func() {
		g := s.g
		c := placeMonsterFromType(t, g, &datapack.MonsterType{Name: "Rat", Health: 30, HealthMax: 30}, pos(109, 105, 7))
		group := &spawnGroup{interval: 60000}
		c.monster.spawn = group
		tile := c.tile
		g.NPCLoader = func(string, string) (*datapack.NpcType, error) { return def, nil }
		id, ok := g.CreateNPC(def.Key(), pos(110, 105, 7))
		if !ok || c.monster.idle || !c.checked {
			t.Error("NPC or active monster control missing")
			return
		}
		calls := 0
		g.Scripts = npcDisappearHooks{recScripts: s.scripts, disappear: func(n *NPC, disappearing *Creature) {
			if n.id != id || disappearing != c {
				return
			}
			calls++
			if group.event == 0 || !c.monster.idle || c.checked || c.tile != tile || c.removed || !slices.Contains(tile.Creatures(), c) {
				t.Errorf("disappearance: respawn=%v idle=%t check=%t on tile=%t removed=%t",
					group.event, c.monster.idle, c.checked, slices.Contains(tile.Creatures(), c), c.removed)
			}
		}}
		if !g.removeCreature(c, false) || calls != 1 || g.CreatureByID(c.id) != nil {
			t.Errorf("Monster removal: callbacks=%d registered=%t", calls, g.CreatureByID(c.id) != nil)
		}
		if group.event != 0 {
			g.stopEvent(group.event)
		}
	})
}

func TestGateJ2MonsterMoveVisibilityTransitions(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(109, 105, 7), 4}, cfx{"Bob", pos(110, 106, 7), 4})
	s.must(func() {
		g := s.g
		alice, bob := &s.pl("Alice").Creature, &s.pl("Bob").Creature
		m := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 30, HealthMax: 30}, pos(110, 105, 7)).monster
		if !m.chooseTarget(bob) || !slices.Contains(m.targets, alice) {
			t.Error("absent initial targets")
			return
		}
		// Remove Alice's entry to distinguish continuous visibility from reentry.
		m.targets = slices.DeleteFunc(m.targets, func(c *Creature) bool { return c == alice })
		for _, tc := range []struct {
			x    uint16
			want []*Creature
		}{{108, []*Creature{bob}}, {125, []*Creature{bob}}, {119, []*Creature{alice, bob}}, {120, []*Creature{alice, bob}}, {125, []*Creature{bob}}} {
			if ret := g.TeleportThing(alice, nil, pos(tc.x, 105, 7), false, false); ret != enums.RET_NOERROR {
				t.Errorf("Alice movement to X=%d: %v", tc.x, ret)
				return
			}
			if !slices.Equal(m.targets, tc.want) || m.idle {
				t.Errorf("X=%d: rastreia Alice=%t, Bob=%t, idle=%t", tc.x,
					slices.Contains(m.targets, alice), slices.Contains(m.targets, bob), m.idle)
			}
		}
	})
}

func TestGateJ2MonsterAppearAcrossSurface(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(130, 120, 7), 4})
	s.must(func() {
		g, master := s.g, &s.pl("Alice").Creature
		typ := &datapack.MonsterType{Health: 30, HealthMax: 30, IsAttackable: true}
		m := placeMonsterFromType(t, g, typ, pos(110, 105, 7)).monster
		for _, z := range []uint16{8, 10} {
			at := pos(110, 105, z)
			s.tile(at.X, at.Y, at.Z, s.ids.ground)
			target := g.newMonster(typ)
			target.setMaster(master)
			if !g.placeNewMonster(target, at, false, false, false) {
				t.Errorf("placement of summon on %d floor", z)
				continue
			}
			dispatched := slices.Contains(g.spectators(at), m.c)
			listed := slices.Contains(m.targets, target)
			if m.sees(at) || m.isTarget(target) || dispatched != (z == 8) || listed != dispatched || m.idle == dispatched {
				t.Errorf("step %d: posted=%t on list=%t idle=%t", z, dispatched, listed, m.idle)
			}
			if !g.removePlacedCreature(target) || slices.Contains(m.targets, target) || !m.idle {
				t.Errorf("floor %d: disappearance left the target or kept the observer active", z)
			}
		}
	})
}

func TestGateJ2MonsterMasterLeaves(t *testing.T) {
	for _, tc := range []struct {
		name, cfg       string
		teleport, retry bool
	}{
		{"idle e retorno", "", false, false},
		{"teleporte imediato", "teleportPlayerSummons = true\n", true, false},
		{"nova tentativa", "teleportPlayerSummons = true\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, tc.cfg, cfx{"Alice", pos(109, 105, 7), 4})
			s.must(func() {
				g, owner := s.g, &s.pl("Alice").Creature
				start, far := pos(110, 105, 7), pos(125, 105, 7)
				pet := g.newMonster(&datapack.MonsterType{Health: 30, HealthMax: 30})
				pet.setMaster(owner)
				if !g.placeNewMonster(pet, start, false, false, false) || pet.monster.idle {
					t.Error("summon should be born active with the master in sight")
					return
				}
				blocked := make(map[*Tile]*Item)
				if tc.retry {
					for x := far.X - 2; x <= far.X+2; x++ {
						for y := far.Y - 2; y <= far.Y+2; y++ {
							tile := g.Map.TileAt(pos(x, y, far.Z))
							blocked[tile], tile.ground = tile.ground, nil
						}
					}
				}
				if ret := g.TeleportThing(owner, nil, far, false, false); ret != enums.RET_NOERROR {
					t.Errorf("afastar o mestre: %v", ret)
					return
				}
				if tc.retry {
					if pet.Position() != start {
						t.Error("summon moved without a free destination")
					}
					for tile, ground := range blocked {
						tile.ground = ground
					}
					g.monsterThink(pet.monster, 0)
				}
				if tc.teleport {
					if pet.Position() == start || !pet.monster.sees(owner.Position()) || pet.monster.idle {
						t.Errorf("summon didn't follow the master: %v, idle=%t", pet.Position(), pet.monster.idle)
					}
					return
				}
				if !pet.monster.idle || pet.Position() != start {
					t.Errorf("Out of sight without teleportation: position=%v idle=%t", pet.Position(), pet.monster.idle)
				}
				if ret := g.TeleportThing(owner, nil, pos(109, 105, 7), false, false); ret != enums.RET_NOERROR ||
					pet.monster.idle || !slices.Contains(pet.monster.friends, owner) {
					t.Errorf("Master's return: return=%v idle=%t friend=%t", ret, pet.monster.idle, slices.Contains(pet.monster.friends, owner))
				}
				observed := false
				s.scripts.onMove = func(_ *Creature, c *Creature, _, _ *Tile, stepping bool) uint32 {
					if c == owner && !stepping {
						observed = true
						if !pet.monster.idle || slices.Contains(pet.monster.friends, owner) {
							t.Error("summon still had the master in view during his removal.")
						}
					}
					return 1
				}
				if !g.removePlacedCreature(owner) || !observed || !pet.IsRemoved() {
					t.Error("the final removal of the master and summon did not complete")
				}
			})
		})
	}
}

func TestGateJ2MonsterDeathOrderAndVeto(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4})
	s.must(func() {
		g, attacker := s.g, &s.pl("Alice").Creature
		typ := &datapack.MonsterType{Health: 30, HealthMax: 30}
		c := placeMonsterFromType(t, g, typ, pos(109, 105, 7))
		summon := g.newMonster(typ)
		summon.setMaster(c)
		if !g.placeNewMonster(summon, pos(110, 105, 7), false, false, false) {
			t.Error("summon absent")
			return
		}
		friend := placeMonsterFromType(t, g, typ, pos(110, 106, 7))
		c.monster.friends = []*Creature{friend}
		c.setAttackedCreature(attacker)
		raid := &raidRun{def: &datapack.Raid{}, refs: 1}
		c.monster.raid = raid
		c.changeHealth(-c.health)
		veto := true
		var events []string
		s.scripts.onPrepareDeath = func(who *Creature, _ []DeathEntry) bool {
			if who == c {
				events = append(events, "prepare")
				if summon.health != 30 || summon.master != c || c.monster.raid != raid || raid.refs != 1 ||
					c.monster.attacked != attacker || c.tile == nil || len(c.monster.friends) != 1 || len(c.monster.targets) == 0 {
					t.Error("PREPAREDEATH received already clean status")
				}
				return !veto
			}
			return true
		}
		s.scripts.onMove = func(_ *Creature, who *Creature, _ *Tile, to *Tile, stepping bool) uint32 {
			if who == c && to == nil && !stepping {
				events = append(events, "remove")
				if len(c.summons) != 0 || summon.health != 0 || summon.master != nil ||
					c.monster.attacked != nil || len(c.monster.targets) != 0 || len(c.monster.friends) != 0 || c.monster.raid != nil || raid.refs != 0 {
					t.Error("withdrawal notification received still active death bonds")
				}
			}
			return 1
		}
		if g.creatureOnDeath(c) || c.tile == nil || !slices.Equal(events, []string{"prepare"}) {
			t.Errorf("veto: events=%v on map=%t", events, c.tile != nil)
		}
		veto = false
		if !g.creatureOnDeath(c) || !c.IsRemoved() || !slices.Equal(events, []string{"prepare", "prepare", "remove"}) {
			t.Errorf("accepted death: events=%v removed=%t", events, c.IsRemoved())
		}
	})
}

func TestGateJ2MonsterCombatImmunity(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		const ice, holy, fire = enums.COMBAT_ICEDAMAGE, enums.COMBAT_HOLYDAMAGE, enums.COMBAT_FIREDAMAGE
		c := placeMonsterFromType(t, s.g, &datapack.MonsterType{Health: 30, HealthMax: 30,
			DamageImmunities: int32(ice | holy),
			Elements:         map[enums.CombatType]int32{ice: 99, fire: 100},
		}, pos(109, 105, 7))
		for _, tc := range []struct {
			kind enums.CombatType
			want bool
		}{{0, true}, {ice, false}, {holy, true}, {fire, true}, {ice | holy, true}, {holy | fire, false}} {
			if got := c.isImmuneCombat(tc.kind); got != tc.want {
				t.Errorf("%d type: immunity=%t, expected %t", tc.kind, got, tc.want)
			}
		}
	})
}

func TestGateJ2MonsterDrainRemovesAppliedInvisibility(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4})
	s.must(func() {
		g, attacker := s.g, &s.pl("Alice").Creature
		now := int64(10_000)
		g.Now = func() int64 { return now }
		for i, subID := range []uint32{0, 7, 0} {
			c := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 30, HealthMax: 30}, pos(109+uint16(i), 105, 7))
			if _, ok := c.addCondition(ConditionSpec{Type: conditionInvisible, Ticks: 500, SubID: subID}); !ok {
				t.Errorf("unapplied control condition for sub-ID %d", subID)
				continue
			}
			if i == 2 {
				now += 501
			}
			if !c.IsInvisible() {
				t.Errorf("%d case: invisibility absent before damage", i)
			}
			c.drainHealth(attacker, enums.COMBAT_PHYSICALDAMAGE, 7)
			if c.IsInvisible() {
				t.Errorf("%d case: invisibility persisted after damage", i)
			}
			if c.health != 23 || c.damageMap[attacker.id].total != 7 || c.hasCondition(conditionInvisible, anyConditionSubID, false) {
				t.Errorf("%d case: life=%d credit=%d conditions=%d", i, c.health, c.damageMap[attacker.id].total, len(c.conditions))
			}
		}
	})
}

func TestGateJ2MonsterConvinceFiltersSpectators(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4})
	s.must(func() {
		g, player := s.g, &s.pl("Alice").Creature
		typ := &datapack.MonsterType{Health: 30, HealthMax: 30, IsConvinceable: true}
		master := placeMonsterFromType(t, g, typ, pos(109, 105, 7))
		neutral := placeMonsterFromType(t, g, typ, pos(109, 106, 7))
		opponent := placeMonsterFromType(t, g, typ, pos(110, 105, 7))
		target := placeMonsterFromType(t, g, &datapack.MonsterType{Name: "Charmed", Health: 30, HealthMax: 30}, pos(110, 106, 7))
		opponent.monster.attackNames = []string{target.Name()}
		for _, observer := range []*Creature{master, neutral, opponent} {
			observer.monster.targets = nil
		}
		if !g.ConvinceCreature(master, target) || target.master != master {
			t.Error("Convincing by monster failed")
			return
		}
		if len(master.monster.targets) != 0 || len(neutral.monster.targets) != 0 {
			t.Error("convencente e observador neutro foram reavaliados")
		}
		if !slices.Contains(opponent.monster.targets, target) || opponent.monster.idle {
			t.Error("opponent has not been reevaluated")
		}
		playerPet := g.newMonster(typ)
		playerPet.setMaster(player)
		if !g.placeNewMonster(playerPet, pos(111, 105, 7), false, false, false) {
			t.Error("summon of the second missing control")
			return
		}
		newFriend := placeMonsterFromType(t, g, typ, pos(111, 106, 7))
		if !g.ConvinceCreature(player, newFriend) || !slices.Contains(playerPet.monster.friends, newFriend) || playerPet.monster.idle {
			t.Error("Allied observer was not reassessed")
		}
	})
}

func TestGateJMonsterEnter(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(132, 120, 7), 4})
	s.must(func() {
		g := s.g
		typ := &datapack.MonsterType{Name: "Rat", Health: 30, HealthMax: 30, IsAttackable: true, IsHostile: true}
		m := placeMonsterFromType(t, g, typ, pos(110, 105, 7)).monster
		if !m.idle {
			t.Error("the targetless observer should be idle")
		}
		master := &s.pl("Alice").Creature
		direct := g.newMonster(typ)
		direct.setMaster(master)
		if !g.placeNewMonster(direct, pos(111, 105, 7), false, false, false) {
			t.Error("First target's placement failed")
			return
		}
		friend := placeMonsterFromType(t, g, typ, pos(109, 106, 7))
		if !slices.Equal(m.targets, []*Creature{direct}) || !slices.Equal(m.friends, []*Creature{friend}) || m.idle {
			t.Errorf("entrada direta: alvos=%v amigos=%v ocioso=%t", m.targets, m.friends, m.idle)
		}
		if !m.chooseTarget(direct) {
			t.Error("the first target should be followed up.")
			return
		}
		mover := g.newMonster(typ)
		mover.setMaster(master)
		if !g.placeNewMonster(mover, pos(125, 105, 7), false, false, false) || slices.Contains(m.targets, mover) {
			t.Error("The second target should be born out of sight.")
			return
		}
		for _, to := range []position.Position{pos(120, 105, 7), pos(119, 105, 7)} {
			if ret := g.TeleportThing(mover, nil, to, false, false); ret != enums.RET_NOERROR {
				t.Errorf("Move target to %v: %v", to, ret)
				return
			}
			if !slices.Equal(m.targets, []*Creature{mover, direct}) || !slices.Equal(m.friends, []*Creature{friend}) || m.idle {
				t.Errorf("Move to %v: Targets=%v friends=%v idle=%t", to, m.targets, m.friends, m.idle)
			}
		}
		if ret := g.TeleportThing(mover, nil, pos(125, 105, 7), false, false); ret != enums.RET_NOERROR ||
			!slices.Equal(m.targets, []*Creature{direct}) || m.idle {
			t.Errorf("Out of view: return=%v targets=%v idle=%t", ret, m.targets, m.idle)
		}
	})
}

func TestGateJMonsterDefenseXMLIntervals(t *testing.T) {
	s := newScenario(t, "")
	catalog := loadMonsterTestCatalog(t, s.g)
	file := filepath.Join(t.TempDir(), "caster.xml")
	xml := `<monster name="Caster"><health now="60" max="60"/><defenses><defense name="healing" interval="0"/></defenses>` +
		`<summons max="2"><summon name="Rat" interval="0"/><summon name="Cave Rat" interval="1000"/></summons></monster>`
	if err := os.WriteFile(file, []byte(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, warnings, ok := catalog.LoadMonster(file, "Caster", s.g.Items, datapack.MonsterOptions{})
	typ := catalog.Get("Caster")
	if !ok || typ == nil || len(typ.Defenses) != 1 || len(typ.Summons) != 2 ||
		typ.Defenses[0].Interval != 1 || typ.Summons[0].Interval != 0 {
		t.Fatalf("Defense ranges and summon in XML: type=%+v warnings=%v", typ, warnings)
	}
	s.must(func() {
		g := s.g
		g.Monsters = catalog
		c := placeMonsterFromType(t, g, typ, pos(108, 105, 7))
		hooks := &monsterVetoScripts{recScripts: s.scripts}
		g.Scripts = hooks
		c.monster.defend(250)
		c.monster.defend(250)
		if len(c.summons) != 1 || c.summons[0].Name() != "Rat" || c.monster.defenseTicks != 500 || hooks.casts != 2 {
			t.Errorf("at 500 ms: summons=%v clock=%d spells=%d", c.summons, c.monster.defenseTicks, hooks.casts)
		}
		c.monster.defend(500)
		if len(c.summons) != 2 || c.summons[1].Name() != "Cave Rat" || c.monster.defenseTicks != 0 || hooks.casts != 3 {
			t.Errorf("at 1000 ms: summons=%v clock=%d spells=%d", c.summons, c.monster.defenseTicks, hooks.casts)
		}
	})
}

func TestGateJMonsterPushItemsLimitAndActor(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(107, 105, 7), 4})
	id := find(t, s.g, "moving obstacle", func(it *items.ItemType) bool {
		return !it.IsGroundTile() && !it.AlwaysOnTop && !it.Stackable && it.Moveable && it.BlockSolid
	})
	s.must(func() {
		g, at := s.g, pos(110, 105, 7)
		pusher := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 60, HealthMax: 60, CanPushItems: true}, pos(109, 105, 7))
		obstacles := make([]*Item, 21)
		for i := range obstacles {
			obstacles[i] = placeItem(t, g, at, id)
		}
		var moved, destroyed, wrongActor int
		s.scripts.onItemMove = func(actor *Creature, it *Item, tile *Tile, add bool) uint32 {
			if !slices.Contains(obstacles, it) {
				return 1
			}
			if add && tile.pos != at {
				if ret := g.removeItemWithActor(actor, it, -1); ret != enums.RET_NOERROR {
					t.Errorf("release destination: %v", ret)
				}
			}
			if !add && tile.pos == at {
				if it.IsRemoved() {
					destroyed++
				} else {
					moved++
				}
				if actor != pusher {
					wrongActor++
				}
			}
			return 1
		}
		mark := len(clients["Alice"].events())
		pusher.monster.pushObstacles(position.EAST)
		if moved != 20 || destroyed != 1 || len(g.Map.TileAt(at).DownItems()) != 0 {
			t.Errorf("Blockers: moved=%d destroyed=%d remaining=%d", moved, destroyed, len(g.Map.TileAt(at).DownItems()))
		}
		if wrongActor != 0 {
			t.Errorf("%d removal callbacks at source without the monster as an actor", wrongActor)
		}
		wantEvents(t, "removal effect", only(since(clients["Alice"], mark), "effect:"), []string{"effect:2@110,105,7"})
	})
}

func TestGateJMonsterPushCreaturesReadsCurrentTile(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g, at := s.g, pos(110, 105, 7)
		pusher := placeMonsterFromType(t, g, &datapack.MonsterType{Health: 60, HealthMax: 60, CanPushCreatures: true}, pos(109, 105, 7))
		typ := &datapack.MonsterType{Health: 30, HealthMax: 30, BaseSpeed: 150, Pushable: true}
		first := placeMonsterFromType(t, g, typ, at)
		incoming := placeMonsterFromType(t, g, typ, pos(115, 105, 7))
		inserted := false
		s.scripts.onMove = func(_ *Creature, c *Creature, from, to *Tile, stepping bool) uint32 {
			if !stepping && c == first && from.pos == at {
				inserted = g.TeleportThing(incoming, nil, at, false, false) == enums.RET_NOERROR && incoming.Position() == at
			}
			return 1
		}
		pusher.monster.pushObstacles(position.EAST)
		if !inserted || first.Position() == at || incoming.Position() == at || incoming.health != 30 {
			t.Errorf("stack after callback: input=%t first=%v newcomer=%v life=%d", inserted, first.Position(), incoming.Position(), incoming.health)
		}
	})
}

func activeWalkingRat(t *testing.T, g *Game, at position.Position) *Creature {
	t.Helper()
	rat := placeMonsterFromType(t, g, &datapack.MonsterType{
		Name: "Rat", Health: 60, HealthMax: 60, BaseSpeed: 200, IsHostile: true,
	}, at)
	rat.monster.idle = false
	return rat
}
