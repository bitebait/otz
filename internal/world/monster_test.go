// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func TestRemovedMasterIsNotKillerOrCreditedDuringSummonStepOut(t *testing.T) {
	for _, removeMaster := range []bool{false, true} {
		name := "master stays alive"
		if removeMaster {
			name = "master removed during step-out"
		}
		t.Run(name, func(t *testing.T) {
			e := stateScenario(t, "rateExperience = 1\nrateStaminaAboveNormal = 1\ndeathListRequiredTime = 60000\n", time.Unix(10, 0))
			e.s.must(func() {
				g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
				bob.stamina, alice.stamina = 2460*STAMINA_MULTIPLIER, 2460*STAMINA_MULTIPLIER
				typ := &datapack.MonsterType{Health: 40, HealthMax: 40, Experience: 100, LookCorpse: int32(e.s.ids.container)}
				target := g.newMonster(typ)
				if !g.placeNewMonster(target, pos(109, 105, 7), false, false, false) {
					t.Fatal("Target's placement")
				}
				summon := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
				if !g.placeNewMonster(summon, pos(109, 106, 7), false, false, false) {
					t.Fatal("placement of summon")
				}
				summon.setMaster(&alice.Creature)
				target.addDamagePoints(&alice.Creature, 20)
				target.addDamagePoints(&bob.Creature, 20)
				target.lastHitID, target.health = bob.id, 0

				var killers []*Creature
				var hookRan bool
				aliceXP, bobXP := alice.experience, bob.experience
				kill := func() {
					hookRan = true
					for _, k := range target.getKillers() {
						killers = append(killers, k.killer)
					}
					if !g.creatureOnDeath(target) {
						t.Error("target death")
					}
				}
				e.s.scripts.onMove = func(_, c *Creature, _, to *Tile, stepping bool) uint32 {
					if c == summon && to == nil && !stepping { // Kill the target from the summon step-out callback.
						kill()
					}
					return 1
				}
				if removeMaster {
					if !g.removePlacedCreature(&alice.Creature) {
						t.Fatal("remove master")
					}
					if !hookRan || !alice.IsRemoved() {
						t.Fatalf("summon step-out must run with the master removed: ran=%v removed=%v", hookRan, alice.IsRemoved())
					}
				} else {
					kill()
				}
				var hasAlice, hasBob bool
				for _, k := range killers {
					hasAlice = hasAlice || k == &alice.Creature
					hasBob = hasBob || k == &bob.Creature
				}
				gotAlice, gotBob := alice.experience > aliceXP, bob.experience > bobXP
				if !hasBob || !gotBob {
					t.Errorf("Bob (last hit) is a killer and gets experience: killer=%v xp=%v", hasBob, gotBob)
				}
				wantAlice := !removeMaster
				if hasAlice != wantAlice || gotAlice != wantAlice {
					t.Errorf("master: killer=%v experience=%v, expected %v and %v", hasAlice, gotAlice, wantAlice, wantAlice)
				}
				if removeMaster && alice.HasCondition(conditionHunting, 0) {
					t.Error("the removed master should have no hunting condition")
				}
			})
		})
	}
}

func TestSummonWithInfiniteMana(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{name: "Alice", at: pos(105, 105, 7), voc: 4})
	monsters := loadMonsterTestCatalog(t, s.g)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Monsters = monsters
		p.mana = 0
		if g.SummonSpell(p.id, SpellRules{}, "Rat") {
			t.Fatal("summoned with insufficient mana")
		}
		p.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_HasInfiniteMana}
		if !g.SummonSpell(p.id, SpellRules{}, "Rat") || p.mana != 0 || len(p.summons) != 1 {
			t.Fatalf("infinite mana: mana = %d, summons = %d", p.mana, len(p.summons))
		}
	})
}

type monsterReloadHooks struct {
	fakeReloader
	catalog *datapack.Monsters
}

func (r *monsterReloadHooks) Monsters() (*datapack.Monsters, bool) {
	return r.catalog, r.catalog != nil
}

func (*monsterReloadHooks) Raids() (*datapack.Raids, bool) { return nil, false }

func TestLiveMonsterTypesAfterReload(t *testing.T) {
	s := newScenario(t, "")
	dir := t.TempDir()
	write := func(name, xml string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("a.xml", `<monster name="A" speed="200"><health now="20" max="30"/>
		<look type="21"/><flags><flag lightlevel="3" lightcolor="215" hidehealth="1"/></flags>
		<script><event name="Birth"/></script>
		<attacks><attack name="fire" min="-7" max="-7"/></attacks></monster>`)
	bPath := write("b.xml", `<monster name="B"><health now="40" max="50"/>
		<attacks><attack name="energy" min="-11" max="-11"/></attacks></monster>`)
	write("a-new.xml", `<monster name="A" speed="400"><health now="70" max="80"/>
		<look type="22"/><script><event name="Replacement"/></script>
		<attacks><attack name="ice" min="-17" max="-17"/></attacks></monster>`)

	index := write("monsters.xml", `<monsters><monster name="A" file="a.xml"/><monster name="B" file="b.xml"/></monsters>`)
	before, warnings, err := datapack.LoadMonsters(index, s.g.Items)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Initial catalogue: %v %v", err, warnings)
	}
	var separate *datapack.Monsters
	separate, warnings, ok := separate.LoadMonster(bPath, "B", s.g.Items, datapack.MonsterOptions{})
	if !ok || len(warnings) != 0 {
		t.Fatalf("single catalogue: %v", warnings)
	}
	standaloneType := separate.Get("B")
	if standaloneType == nil || standaloneType.ID == 0 || standaloneType.ID != before.Get("A").ID {
		t.Fatal("fixture requires the same ID in different catalogs")
	}
	index = write("monsters.xml", `<monsters><monster name="A" file="a-new.xml"/></monsters>`)
	after, warnings, err := before.Reload(index, s.g.Items, datapack.MonsterOptions{})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("reloaded catalog: %v %v", err, warnings)
	}

	s.must(func() {
		g := s.g
		g.Monsters = before
		standalone := g.newMonster(standaloneType)
		if standalone.monster.typ() != standaloneType {
			t.Error("single type was replaced by ID of the active catalog")
		}
		updatedID, updatedResult := g.CreateMonster("A", pos(106, 105, 7), false, false)
		omittedID, omittedResult := g.CreateMonster("B", pos(108, 105, 7), false, false)
		target := g.newMonster(&datapack.MonsterType{Health: 100, HealthMax: 100, IsAttackable: true})
		if updatedResult != MonsterPlaced || omittedResult != MonsterPlaced ||
			!g.placeNewMonster(target, pos(107, 105, 7), false, false, false) {
			t.Error("Test Monster placement")
			return
		}
		updated, omitted := g.CreatureByID(updatedID), g.CreatureByID(omittedID)
		updated.changeHealth(-3)
		checkAttack := func(attacker *Creature, wantDamage int32) {
			target.health = target.healthMax
			attacker.monster.attacked = target
			attacker.monster.attack(2000) // Default XML attack interval in milliseconds.
			if damage := target.healthMax - target.health; damage != wantDamage {
				t.Errorf("%s caused %d damage, expected %d", attacker.Name(), damage, wantDamage)
			}
		}
		checkAttack(updated, 7)
		checkAttack(omitted, 11)

		g.Reloader = &monsterReloadHooks{catalog: after}
		if !g.reloadInfo(RELOAD_MONSTERS, 0) || g.Monsters != after {
			t.Error("new catalogue not published")
			return
		}
		if g.CreatureByID(updatedID) != updated || g.CreatureByID(omittedID) != omitted ||
			updated.monster.typ() != after.Get("A") || omitted.monster.typ() != before.Get("B") {
			t.Error("published and omitted instances and types must retain their identities")
		}
		if standalone.monster.typ() != standaloneType {
			t.Error("reload changed the standalone type")
		}
		if updated.health != 17 || updated.healthMax != 30 || updated.baseSpeed != 200 ||
			updated.defaultOutfit.LookType != 21 || updated.currentOutfit.LookType != 21 ||
			updated.internalLight != (enums.LightInfo{Level: 3, Color: 215}) ||
			!updated.hideHealth || !slices.Equal(updated.events, []string{"Birth"}) {
			t.Error("the reload changed current health or the just-spawned state")
		}
		checkAttack(updated, 17)
		checkAttack(omitted, 11)

		g.Reloader = &monsterReloadHooks{}
		if g.reloadInfo(RELOAD_MONSTERS, 0) || g.Monsters != after {
			t.Error("a reload failure must keep the active catalog")
		}

		// Keep live creatures after discarding the catalog, as on shutdown.
		g.SetMonsterCatalog(nil)
		if len(updated.monster.typ().Attacks) != 0 || len(omitted.monster.typ().Attacks) != 0 {
			t.Error("a retained creature still accesses a discarded type")
		}
		if standalone.monster.typ() != standaloneType {
			t.Error("the disposal of the catalog affected the individual type")
		}
	})
}

func TestPlayerSummon(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(111, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		tile := bob.tile
		summon := &Creature{g: g, name: "Summon", master: &alice.Creature}
		plain := &Creature{g: g, name: "Plain"}
		tile.addCreature(summon)
		tile.addCreature(plain)
		if !summon.isPlayerSummon() || plain.isPlayerSummon() {
			t.Fatal("isPlayerSummon=master !=nil && master is player")
		}
		var hit []string
		fn := func(_, target *Creature, _ *CombatParams, _ *combat2Var) bool {
			hit = append(hit, target.name)
			return true
		}
		params := NewCombatParams()
		params.Aggressive = false
		params.TargetPlayersOrSummons = true
		g.combatFunc(&alice.Creature, tile.pos, nil, &params, fn, nil)
		want := map[string]bool{"Bob": true, "Summon": true}
		if len(hit) != 2 || !want[hit[0]] || !want[hit[1]] {
			t.Errorf("TargetPlayersOrSummons hit %v, expected Bob and Summon (not Plain)", hit)
		}
	})
}

func TestMonsterSpellClampsNegativeManaCost(t *testing.T) {
	s := newScenario(t, "rateMonsterMana = -1\n")
	s.store.add("Alice", s.record(10, pos(105, 105, 7)))
	s.login("Alice", 2)
	monsters := loadMonsterTestCatalog(t, s.g)
	s.must(func() {
		g, p := s.g, s.pl("Alice")
		g.Monsters = monsters
		if rat := g.monsterType("Rat"); rat == nil || rat.ManaCost == 0 {
			t.Fatal("Rat must have a nonzero mana cost")
		}
		p.vocation = nil // Measure the value passed into advancement before vocation scaling.
		const initialMana = 20
		p.mana, p.manaMax, p.manaSpent = initialMana, 600, 0
		if !g.SummonSpell(p.id, SpellRules{}, "Rat") || p.mana != initialMana || p.manaSpent != 0 {
			t.Fatalf("summon: mana=%d, mana spent=%d", p.mana, p.manaSpent)
		}
		spot := pos(109, 105, 7)
		id, result := g.CreateMonster("Rat", spot, false, false)
		if result != MonsterPlaced || !g.ConvinceSpell(p.id, SpellRules{}, spot) || p.mana != initialMana || p.manaSpent != 0 ||
			g.CreatureByID(id).Master() != &p.Creature {
			t.Fatalf("Convince: result=%d, mana=%d, mana spent=%d", result, p.mana, p.manaSpent)
		}
	})
}

func placeMonsterFromType(t *testing.T, g *Game, typ *datapack.MonsterType, at position.Position) *Creature {
	t.Helper()
	c := g.newMonster(typ)
	if !g.placeNewMonster(c, at, false, false, false) || c.Position() != at {
		t.Fatalf("placement in %v: %v", at, c.Position())
	}
	return c
}

func TestMonsterDestroySummonsClearsLinks(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		g := s.g
		typ := &datapack.MonsterType{Name: "Summoner", Health: 100, HealthMax: 100}
		master := g.newMonster(typ)
		for range 32 {
			c := g.newMonster(typ)
			c.setMaster(master)
			c.monster.masterInRange = true
			c.monster.attacked = master
		}
		summons := master.Summons()
		master.destroySummons()
		if len(master.summons) != 0 {
			t.Error("master still holds summons")
		}
		for i, c := range summons {
			if c.master != nil || c.monster.masterInRange || c.health != 0 || c.monster.attacked != nil {
				t.Errorf("summon %d retained a master, health or attack target", i)
			}
		}
	})
}

// Summon range uses a one-tile Y offset from the new master position.
func TestTeleportSummonsFarAway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     string
		owner   string
		summon  position.Position
		removed bool
	}{
		{"31 tiles east: leaves spawn range", "", "player", pos(131, 110, 7), true},
		{"30 tiles east: stays in spawn range", "", "player", pos(130, 110, 7), false},
		{"31 tiles north (|y−1−y'| = 30): stays in spawn range", "", "player", pos(100, 79, 7), false},
		{"32 tiles north: leaves spawn range", "", "player", pos(100, 78, 7), true},
		{"30 tiles south (|y−1−y'| = 31): leaves spawn range", "", "player", pos(100, 140, 7), true},
		{"29 tiles south (|y−1−y'| = 30): stays in spawn range", "", "player", pos(100, 139, 7), false},
		{"a floor gap of 2: stays", "", "player", pos(100, 110, 5), false},
		{"a floor gap of 3: leaves", "", "player", pos(100, 110, 4), true},
		{"teleportAllSummons on: the player does not remove them", "teleportAllSummons = true\n", "player", pos(131, 110, 7), false},
		{"teleportAllSummons and teleportPlayerSummons: the player still does not remove them", "teleportAllSummons = true\nteleportPlayerSummons = true\n", "player", pos(131, 110, 7), false},
		{"monster with teleportAllSummons and teleportPlayerSummons: removes them", "teleportAllSummons = true\nteleportPlayerSummons = true\n", "monster", pos(131, 110, 7), true},
		{"monster with teleportAllSummons and without teleportPlayerSummons: does not remove them", "teleportAllSummons = true\n", "monster", pos(131, 110, 7), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, tc.cfg, time.Unix(10, 0))
			g := e.s.g
			e.s.must(func() {
				alice := e.s.pl("Alice")
				for _, z := range []uint16{4, 5} {
					for x := uint16(90); x <= 140; x++ {
						e.s.tile(x, 110, z, e.s.ids.ground)
					}
				}
				for _, p := range []position.Position{pos(100, 79, 7), pos(100, 78, 7), pos(100, 140, 7), pos(100, 139, 7), pos(131, 110, 7), pos(130, 110, 7), pos(100, 110, 5), pos(100, 110, 4)} {
					if g.Map.TileAt(p) == nil {
						e.s.tile(p.X, p.Y, p.Z, e.s.ids.ground)
					}
				}
				var master *Creature = &alice.Creature
				if tc.owner == "monster" {
					master = g.newMonster(&datapack.MonsterType{Health: 50, HealthMax: 50})
					if !g.placeNewMonster(master, pos(100, 109, 7), false, false, false) {
						t.Fatal("Monster Master placement")
					}
				} else if g.internalTeleport(master, nil, pos(100, 109, 7), true, FLAG_NOLIMIT, false) != enums.RET_NOERROR {
					t.Fatal("Master's initial position")
				}
				summon := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
				if !g.placeNewMonster(summon, tc.summon, false, false, false) {
					t.Fatalf("placement of summon in %v", tc.summon)
				}
				summon.setMaster(master)
				near := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
				if !g.placeNewMonster(near, pos(101, 109, 7), false, false, false) {
					t.Fatal("placement's next summon")
				}
				near.setMaster(master)

				if rv := g.MoveCreature(master, position.SOUTH, 0); rv != enums.RET_NOERROR {
					t.Fatalf("Master Step: %d", rv)
				}
				if master.Position() != pos(100, 110, 7) {
					t.Fatalf("master at %v", master.Position())
				}
				if summon.IsRemoved() != tc.removed {
					t.Errorf("summon in %v with Master in %v: removed=%v, expected %v", tc.summon, master.Position(), summon.IsRemoved(), tc.removed)
				}
				if near.IsRemoved() || len(master.summons) != map[bool]int{true: 1, false: 2}[tc.removed] {
					t.Errorf("summon next is and summons's list follows: removed=%v summons=%d", near.IsRemoved(), len(master.summons))
				}
			})
		})
	}
}

func loadMonsterTestCatalog(t *testing.T, g *Game) *datapack.Monsters {
	t.Helper()
	monsters, _, err := datapack.LoadMonsters(filepath.Join(dataRoot, "monster", "monsters.xml"), g.Items)
	if err != nil {
		t.Fatal(err)
	}
	return monsters
}
