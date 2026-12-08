// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

func TestTile_MonsterFieldWalkKey(t *testing.T) {
	stock := realCatalog(t)
	var ids []uint16
	stock.ForEach(func(it *items.ItemType) {
		if len(ids) < 4 && it.ID >= 100 && it.IsMagicField() {
			ids = append(ids, it.ID)
		}
	})
	if len(ids) < 4 {
		t.Fatalf("catalog has %d magic fields", len(ids))
	}
	kinds := []struct {
		name, field string
		combat      enums.CombatType
	}{
		{"fire", "fire", enums.COMBAT_FIREDAMAGE},
		{"energy", "energy", enums.COMBAT_ENERGYDAMAGE},
		{"earth", "earth", enums.COMBAT_EARTHDAMAGE},
		{"ice", "ice", enums.COMBAT_ICEDAMAGE},
	}
	var xml strings.Builder
	for i, kind := range kinds {
		fmt.Fprintf(&xml, `<item id="%d"><attribute key="field" value="%s"><attribute key="ticks" value="1000"/>`+
			`<attribute key="count" value="1"/><attribute key="start" value="1"/><attribute key="damage" value="10"/></attribute></item>`,
			ids[i], kind.field)
	}
	g := houseDoorGame(t, houseDoorCatalog(t, xml.String()))
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	tiles := map[string]*Tile{}
	for i, kind := range kinds {
		at := pos(100+uint16(i), 100, 7)
		if err := g.LoadTile(at, 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
			t.Fatal(err)
		}
		tile := g.Map.TileAt(at)
		field := mustItem(t, g, ids[i], 0)
		if field.Type().CombatType != kind.combat {
			t.Fatalf("%s combat = %v, want %v", kind.name, field.Type().CombatType, kind.combat)
		}
		tile.InternalAddItem(field)
		tiles[kind.name] = tile
	}

	const ignoreDamage = FLAG_PATHFINDING | FLAG_IGNOREFIELDDAMAGE
	useConfig := func(lua string) {
		t.Helper()
		if lua == "" {
			g.Config = nil
			return
		}
		g.Config = testConfig(t, lua)
	}
	spawn := func(fire, energy, poison, push bool, immune enums.CombatType) *Creature {
		typ := &datapack.MonsterType{
			Health: 20, HealthMax: 20,
			CanWalkOnFire: fire, CanWalkOnEnergy: energy, CanWalkOnPoison: poison,
			CanPushItems: push,
		}
		if immune != 0 {
			typ.DamageImmunities = int32(immune)
		}
		return g.newMonster(typ)
	}
	want := func(c *Creature, tile *Tile, flags uint32, rv enums.ReturnValue) {
		t.Helper()
		if got := tile.queryAddCreature(c, flags); got != rv {
			t.Fatalf("queryAdd = %d, want %d", got, rv)
		}
	}

	t.Run("absent key keeps the default refusal", func(t *testing.T) {
		useConfig("")
		m := spawn(true, true, true, true, 0)
		want(m, tiles["fire"], FLAG_PATHFINDING, enums.RET_NOTPOSSIBLE)
		want(m, tiles["fire"], ignoreDamage, enums.RET_NOERROR)
		blocked := spawn(true, true, true, false, 0)
		want(blocked, tiles["fire"], ignoreDamage, enums.RET_NOTPOSSIBLE)
	})

	t.Run("loaded config without the key keeps the default refusal", func(t *testing.T) {
		useConfig("serverName = \"test\"\n")
		if g.cfg().MonstersCanWalkInFields() || g.cfg().MonstersWalkFields() {
			t.Fatal("absent keys were enabled")
		}
		want(spawn(false, false, false, false, 0), tiles["fire"], FLAG_PATHFINDING, enums.RET_NOTPOSSIBLE)
	})

	t.Run("monsterWalkFields bypass does not require the new key", func(t *testing.T) {
		useConfig("monsterWalkFields = true\n")
		if g.cfg().MonstersCanWalkInFields() {
			t.Fatal("monsterWalkFields enabled monstersCanWalkInFields")
		}
		want(spawn(false, false, false, false, 0), tiles["fire"], FLAG_PATHFINDING, enums.RET_NOERROR)
	})

	t.Run("new key refuses a step that the other key would allow", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\nmonsterWalkFields = true\n")
		m := spawn(true, true, true, true, 0)
		m.conditions = append(m.conditions, &activeCondition{ConditionSpec: ConditionSpec{Type: conditionFire, Ticks: -1}})
		want(m, tiles["fire"], FLAG_PATHFINDING, enums.RET_NOTPOSSIBLE)
	})

	t.Run("new key allows a path search that can walk the field", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\n")
		want(spawn(true, false, false, false, 0), tiles["fire"], ignoreDamage, enums.RET_NOERROR)
		want(spawn(false, true, false, false, 0), tiles["energy"], ignoreDamage, enums.RET_NOERROR)
		want(spawn(false, false, true, false, 0), tiles["earth"], ignoreDamage, enums.RET_NOERROR)
		want(spawn(false, false, false, false, 0), tiles["ice"], ignoreDamage, enums.RET_NOERROR)
	})

	t.Run("new key refuses a field type the monster cannot walk", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\n")
		m := spawn(false, false, false, true, 0)
		m.conditions = append(m.conditions, &activeCondition{ConditionSpec: ConditionSpec{Type: conditionFire, Ticks: -1}})
		want(m, tiles["fire"], ignoreDamage, enums.RET_NOTPOSSIBLE)
		want(spawn(true, false, false, true, 0), tiles["energy"], ignoreDamage, enums.RET_NOTPOSSIBLE)
		want(spawn(true, true, false, true, 0), tiles["earth"], ignoreDamage, enums.RET_NOTPOSSIBLE)
	})

	t.Run("immunity still enters without the ignore-damage flag", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\n")
		want(spawn(false, false, false, false, enums.COMBAT_FIREDAMAGE), tiles["fire"], FLAG_PATHFINDING, enums.RET_NOERROR)
	})

	t.Run("hit during a random step ignores field damage", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\n")
		m := spawn(false, false, false, false, 0)
		m.monster.idle = false
		var flags uint32
		if _, ok := m.monster.nextWalkStep(&flags); ok || !m.monster.randomStepping {
			t.Fatalf("random step ok=%v stepping=%v", ok, m.monster.randomStepping)
		}
		want(m, tiles["fire"], ignoreDamage, enums.RET_NOTPOSSIBLE)
		m.drainHealth(nil, enums.COMBAT_PHYSICALDAMAGE, 1)
		if !m.monster.isIgnoringFieldDamage() || m.Health() != 19 {
			t.Fatalf("ignore=%v health=%d", m.monster.isIgnoringFieldDamage(), m.Health())
		}
		want(m, tiles["fire"], ignoreDamage, enums.RET_NOERROR)
		want(m, tiles["fire"], FLAG_PATHFINDING, enums.RET_NOTPOSSIBLE)
	})

	t.Run("damage outside a random step does not ignore fields", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\n")
		m := spawn(false, false, false, false, 0)
		m.monster.randomStepping = true
		m.drainHealth(nil, enums.COMBAT_PHYSICALDAMAGE, 0)
		if m.monster.isIgnoringFieldDamage() {
			t.Fatal("zero damage set ignoreFieldDamage")
		}
		m.monster.randomStepping = false
		m.drainHealth(nil, enums.COMBAT_PHYSICALDAMAGE, 1)
		if m.monster.isIgnoringFieldDamage() {
			t.Fatal("damage while following set ignoreFieldDamage")
		}
		want(m, tiles["fire"], ignoreDamage, enums.RET_NOTPOSSIBLE)
	})

	t.Run("failed follow step stops ignoring field damage", func(t *testing.T) {
		useConfig("monstersCanWalkInFields = true\n")
		m := spawn(false, false, false, false, 0)
		m.monster.idle = false
		m.monster.followed = spawn(false, false, false, false, 0)
		m.monster.hasFollowPath = true
		m.monster.randomStepping = true
		m.monster.ignoreFieldDamage = true
		var flags uint32
		if _, ok := m.monster.nextWalkStep(&flags); ok || m.monster.randomStepping || m.monster.isIgnoringFieldDamage() {
			t.Fatalf("ok=%v stepping=%v ignore=%v", ok, m.monster.randomStepping, m.monster.isIgnoringFieldDamage())
		}
		want(m, tiles["fire"], ignoreDamage, enums.RET_NOTPOSSIBLE)
	})
}

func TestMonsterWalkFields(t *testing.T) {
	s, _ := moveScenario(t)
	on := testConfig(t, "monsterWalkFields = true")
	s.must(func() {
		g := s.g
		start, fieldPos := pos(108, 105, 7), pos(109, 105, 7)
		m := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 20, HealthMax: 20})
		if !g.placeCreature(m, start, true) {
			t.Error("monster placement failed")
			return
		}
		field := placeItem(t, g, fieldPos, findNonBlockingFireField(t, g))
		tile := g.Map.TileAt(fieldPos)
		m.monster.refreshWalkCache()
		if _, ok := g.CreaturePathTo(m, fieldPos, 1); ok {
			t.Error("stock path search accepted fire")
		}
		if tile.queryAddMonster(m, FLAG_PATHFINDING) == enums.RET_NOERROR ||
			g.MoveCreature(m, position.EAST, 0) == enums.RET_NOERROR {
			t.Error("stock monster walked into fire")
		}
		g.Config = on
		m.monster.refreshWalkCache()
		if dirs, ok := g.CreaturePathTo(m, fieldPos, 1); !ok || !slices.Equal(dirs, []position.Direction{position.EAST}) {
			t.Errorf("enabled path search did not cross fire: %v %v", dirs, ok)
		}
		stepCalled := false
		s.scripts.onMove = func(_, c *Creature, _, to *Tile, stepping bool) uint32 {
			if stepping && c == m && to == tile {
				stepCalled = true
				g.StepInField(c.id, field, c.player != nil)
			}
			return 1
		}
		if tile.queryAddMonster(m, FLAG_PATHFINDING) != enums.RET_NOERROR ||
			g.MoveCreature(m, position.EAST, 0) != enums.RET_NOERROR || m.Position() != fieldPos {
			t.Error("enabled monster could not walk into fire")
		}
		if !stepCalled || m.HasCondition(conditionFire, 0) || m.Health() != 20 {
			t.Error("movement changed the legacy native field callback for monsters")
		}
		wall := find(t, g, "solid wall", func(it *items.ItemType) bool {
			return it.BlockSolid && !it.Moveable && !it.IsGroundTile() && !it.IsMagicField()
		})
		tile.InternalAddItem(mustItem(t, g, wall, 0))
		if tile.FieldItem() != field || tile.queryAddMonster(m, FLAG_PATHFINDING) == enums.RET_NOERROR {
			t.Error("enabled monsters could walk through a wall")
		}
	})
}

// The field blocking rule applies to both players and NPCs.
func TestPlayerEntryBlockedByField(t *testing.T) {
	const safeWall, safeGrowth, fire, solid = uint16(enums.ITEM_MAGICWALL_SAFE), uint16(enums.ITEM_WILDGROWTH_SAFE), uint16(1492), uint16(1493)
	cat := houseDoorCatalog(t, `<item id="11098" name="safe wall"><attribute key="type" value="magicfield"/></item>
		<item id="11099" name="safe growth"><attribute key="type" value="magicfield"/></item>
		<item id="1492" name="fire field"><attribute key="field" value="fire"><attribute key="ticks" value="1000"/>
			<attribute key="count" value="1"/><attribute key="start" value="1"/><attribute key="damage" value="10"/></attribute></item>
		<item id="1493" name="solid field"><attribute key="field" value="fire"><attribute key="ticks" value="1000"/>
			<attribute key="count" value="1"/><attribute key="start" value="1"/><attribute key="damage" value="10"/></attribute></item>`)
	cat.Get(int32(solid)).BlockSolid = true
	for _, id := range []uint16{safeWall, safeGrowth, fire, solid} {
		if typ := cat.Get(int32(id)); !typ.IsMagicField() {
			t.Fatalf("the set %d item must be magical field (type=%d)", id, typ.Type)
		}
	}
	if !cat.Get(int32(solid)).BlockSolid || cat.Get(int32(fire)).BlockSolid {
		t.Fatal("1493 field should block (blockSolid) and 1492 should not")
	}
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		g.Items = cat
		alice, bob := s.pl("Alice"), s.pl("Bob")
		reset := func() {
			alice.guildID, bob.guildID, alice.guildEmblem = 0, 0, enums.EMBLEM_NONE
			alice.guild.wars, bob.guild.wars = nil, nil
		}
		at := pos(112, 105, 7)
		n := 0
		for _, tc := range []struct {
			name    string
			field   uint16
			owner   func() uint32
			setup   func()
			blocked bool
		}{
			{"safe without an owner", safeWall, func() uint32 { return 0 }, nil, false},
			{"safe, owner with no relation (stored emblem NONE)", safeWall, func() uint32 { return alice.id }, nil, false},
			{"safe, owner with a stored emblem (no war)", safeWall, func() uint32 { return alice.id }, func() { alice.guildEmblem = enums.EMBLEM_BLUE }, true},
			{"safe, owner at war with the player's guild (RED)", safeWall, func() uint32 { return alice.id }, func() {
				alice.guildID, bob.guildID = 1, 2
				alice.addEnemy(2, enums.War{})
			}, true},
			{"safe, same guild with an open war (GREEN)", safeWall, func() uint32 { return alice.id }, func() {
				alice.guildID, bob.guildID = 1, 1
				alice.addEnemy(9, enums.War{})
			}, true},
			{"safe, third guild with an open war (BLUE)", safeWall, func() uint32 { return alice.id }, func() {
				alice.guildID, bob.guildID = 1, 3
				alice.addEnemy(9, enums.War{})
			}, true},
			{"safe, owner that no longer exists", safeWall, func() uint32 { return 999_999 }, func() { alice.guildEmblem = enums.EMBLEM_BLUE }, false},
			{"wild growth safe, dono inimigo (RED)", safeGrowth, func() uint32 { return alice.id }, func() {
				alice.guildID, bob.guildID = 1, 2
				alice.addEnemy(2, enums.War{})
			}, true},
			{"wild growth safe without an owner", safeGrowth, func() uint32 { return 0 }, nil, false},
			{"field that does not block, enemy owner", fire, func() uint32 { return alice.id }, func() {
				alice.guildID, bob.guildID = 1, 2
				alice.addEnemy(2, enums.War{})
			}, false},
			{"campo blockSolid comum", solid, func() uint32 { return 0 }, nil, true},
		} {
			p := pos(112, 105+uint16(n), 7)
			_ = at
			n++
			s.tile(p.X, p.Y, p.Z, s.ids.ground)
			tile := g.Map.TileAt(p)
			reset()
			if tc.setup != nil {
				tc.setup()
			}
			field := mustItem(t, g, tc.field, 0)
			tile.InternalAddItem(field)
			if o := tc.owner(); o != 0 {
				field.setOwner(o)
			}
			for _, flags := range []uint32{0, FLAG_IGNOREBLOCKITEM, FLAG_PATHFINDING} {
				want := enums.RET_NOERROR
				if tc.blocked {
					want = enums.RET_NOTPOSSIBLE
				}
				if rv := tile.queryAddCreature(&bob.Creature, flags); rv != want {
					t.Errorf("%s (flags %d): queryAdd=%d, expected %d", tc.name, flags, rv, want)
				}
			}
			if rv := tile.queryAddCreature(&bob.Creature, FLAG_NOLIMIT); rv != enums.RET_NOERROR {
				t.Errorf("%s: with FLAG_NOLIMIT queryAdd=%d, expected %d", tc.name, rv, enums.RET_NOERROR)
			}
		}
	})
}

func TestSafeFieldIgnoresRemovedOwnerDuringSummonStepOut(t *testing.T) {
	cat := houseDoorCatalog(t, `<item id="11098" name="safe wall"><attribute key="type" value="magicfield"/></item>`)
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g := s.g
		g.Items = cat
		alice, bob := s.pl("Alice"), s.pl("Bob")
		alice.guildEmblem = enums.EMBLEM_BLUE
		fieldPos := pos(113, 105, 7)
		tile := g.Map.TileAt(fieldPos)
		field := mustItem(t, g, uint16(enums.ITEM_MAGICWALL_SAFE), 0)
		tile.InternalAddItem(field)
		field.setOwner(alice.id)
		bobTile := g.Map.TileAt(bob.Position())
		other := mustItem(t, g, uint16(enums.ITEM_MAGICWALL_SAFE), 0)
		other.setOwner(alice.id)

		summon := g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20})
		if !g.placeNewMonster(summon, pos(112, 106, 7), false, false, false) {
			t.Fatal("placement of summon")
		}
		summon.setMaster(&alice.Creature)
		if rv := tile.queryAddCreature(&bob.Creature, 0); rv != enums.RET_NOTPOSSIBLE {
			t.Fatalf("control: with the owner alive and with emblem the entrance is refused: %d", rv)
		}
		if rv := g.tileQueryAddItem(bobTile, other, 0); rv != enums.RET_NOTENOUGHROOM {
			t.Fatalf("control: with the owner alive, placement on the player is refused: %d", rv)
		}

		var during, duringPlace enums.ReturnValue
		var ownerRemoved, seen bool
		s.scripts.onMove = func(_, c *Creature, _, to *Tile, stepping bool) uint32 {
			if c == summon && to == nil && !stepping {
				seen, ownerRemoved = true, alice.IsRemoved()
				during = tile.queryAddCreature(&bob.Creature, 0)
				duringPlace = g.tileQueryAddItem(bobTile, other, 0)
			}
			return 1
		}
		if !g.removePlacedCreature(&alice.Creature) {
			t.Fatal("withdrawal from the owner")
		}
		if !seen || !ownerRemoved {
			t.Fatalf("summon step-out should occur with the owner already removed: seen=%v owner removed=%v", seen, ownerRemoved)
		}
		if during != enums.RET_NOERROR || duringPlace != enums.RET_NOERROR {
			t.Errorf("during step-out (deleted owner): input=%d, placement=%d, expected %d and %d", during, duringPlace, enums.RET_NOERROR, enums.RET_NOERROR)
		}
		if rv := tile.queryAddCreature(&bob.Creature, 0); rv != enums.RET_NOERROR {
			t.Errorf("after withdrawal: input=%d, expected %d", rv, enums.RET_NOERROR)
		}
	})
}

// The monster field search and BLOCKSOLID check require an allocated item list.
func TestMonsterFieldSearchNeedsAllocatedItemList(t *testing.T) {
	cat := houseDoorCatalog(t, `<item id="11098" name="safe wall"><attribute key="type" value="magicfield"/></item>`)
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4})
	s.must(func() {
		g := s.g
		g.Items = cat
		ground := s.ids.ground
		const walking = FLAG_PATHFINDING | FLAG_IGNOREBLOCKITEM
		monster := func() *Creature { return g.newMonster(&datapack.MonsterType{Health: 20, HealthMax: 20}) }
		asGround := func(tile *Tile) {
			field := mustItem(t, g, uint16(enums.ITEM_MAGICWALL_SAFE), 0)
			field.setWorldParent(tile, nil, nil)
			tile.ground = field
			tile.SetFlag(TILESTATE_MAGICFIELD)
		}
		coin := func() *Item { return mustItem(t, g, 2148, 1) }
		query := func(what string, tile *Tile, want enums.ReturnValue) {
			t.Helper()
			if rv := tile.queryAddCreature(monster(), walking); rv != want {
				t.Errorf("%s: queryAdd=%d, expected %d", what, rv, want)
			}
		}

		if err := g.LoadTile(pos(150, 100, 7), 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
			t.Fatal(err)
		}
		loaded := g.Map.TileAt(pos(150, 100, 7))
		asGround(loaded)
		query("carregado, vazio", loaded, enums.RET_NOTPOSSIBLE)
		c := coin()
		loaded.addItem(c, true)
		query("loaded, with one coin", loaded, enums.RET_NOTPOSSIBLE)
		loaded.removeItem(c)
		query("carregado, depois de tirar a moeda", loaded, enums.RET_NOTPOSSIBLE)

		bare := newTile(pos(151, 100, 7), false, nil)
		bare.addItem(mustItem(t, g, ground, 0), true)
		g.setTile(151, 100, 7, bare)
		asGround(bare)
		query("static without a vector (ground only in the game)", bare, enums.RET_NOERROR)
		c = coin()
		bare.addItem(c, true)
		query("static, with one coin", bare, enums.RET_NOTPOSSIBLE)
		bare.removeItem(c)
		query("static, after removing the coin (the vector stays allocated)", bare, enums.RET_NOTPOSSIBLE)

		dyn := newTile(pos(152, 100, 7), true, nil)
		dyn.addItem(mustItem(t, g, ground, 0), true)
		g.setTile(152, 100, 7, dyn)
		asGround(dyn)
		query("dynamic, empty", dyn, enums.RET_NOTPOSSIBLE)
	})
}

func TestMonsterFieldEntryUsesDamageToConditionType(t *testing.T) {
	stock := realCatalog(t)
	var ids []uint16
	stock.ForEach(func(it *items.ItemType) {
		if len(ids) < 8 && it.ID >= 100 && it.IsMagicField() {
			ids = append(ids, it.ID)
		}
	})
	if len(ids) < 8 {
		t.Fatalf("The catalog has only %d fields", len(ids))
	}
	kinds := []struct {
		field     string
		condition uint32
		combat    enums.CombatType
		mapped    bool
	}{
		{"fire", conditionFire, enums.COMBAT_FIREDAMAGE, true}, {"energy", conditionEnergy, enums.COMBAT_ENERGYDAMAGE, true},
		{"earth", conditionPoison, enums.COMBAT_EARTHDAMAGE, true}, {"ice", uint32(enums.ConditionFreezing), enums.COMBAT_ICEDAMAGE, true},
		{"holy", uint32(enums.ConditionDazzled), enums.COMBAT_HOLYDAMAGE, true}, {"death", uint32(enums.ConditionCursed), enums.COMBAT_DEATHDAMAGE, true},
		{"physical", uint32(enums.ConditionPhysical), enums.COMBAT_PHYSICALDAMAGE, true}, {"drown", uint32(enums.ConditionDrown), enums.COMBAT_DROWNDAMAGE, false},
	}
	var xml strings.Builder
	for i, k := range kinds {
		fmt.Fprintf(&xml, `<item id="%d"><attribute key="field" value="%s"><attribute key="ticks" value="1000"/>`+
			`<attribute key="count" value="1"/><attribute key="start" value="1"/><attribute key="damage" value="10"/></attribute></item>`,
			ids[i], k.field)
	}
	g := houseDoorGame(t, houseDoorCatalog(t, xml.String()))
	ground := find(t, g, "ground", func(it *items.ItemType) bool { return it.IsGroundTile() && !it.BlockSolid })
	const walking = FLAG_PATHFINDING | FLAG_IGNOREFIELDDAMAGE
	for i, k := range kinds {
		t.Run(k.field, func(t *testing.T) {
			p := pos(100+uint16(i), 100, 7)
			if err := g.LoadTile(p, 0, 0, []otbm.ItemData{{ID: ground}}); err != nil {
				t.Fatal(err)
			}
			tile := g.Map.TileAt(p)
			field := mustItem(t, g, ids[i], 0)
			if field.Type().CombatType != k.combat || !field.IsMagicField() {
				t.Fatalf("%d field: combatType=%v, expected %v", ids[i], field.Type().CombatType, k.combat)
			}
			tile.InternalAddItem(field)
			monster := func(mutate func(*datapack.MonsterType)) *Creature {
				typ := &datapack.MonsterType{Health: 20, HealthMax: 20}
				if mutate != nil {
					mutate(typ)
				}
				return g.newMonster(typ)
			}
			affected := func(c *Creature) *Creature {
				c.conditions = append(c.conditions, &activeCondition{ConditionSpec: ConditionSpec{Type: k.condition, Ticks: -1}})
				return c
			}
			want := func(what string, c *Creature, flags uint32, wantRV enums.ReturnValue) {
				t.Helper()
				if rv := tile.queryAddCreature(c, flags); rv != wantRV {
					t.Errorf("%s: queryAdd=%d, expected %d", what, rv, wantRV)
				}
			}
			want("without FLAG_IGNOREFIELDDAMAGE", monster(nil), FLAG_PATHFINDING, enums.RET_NOTPOSSIBLE)
			want("without FLAG_IGNOREFIELDDAMAGE and already affected", affected(monster(nil)), FLAG_PATHFINDING, enums.RET_NOTPOSSIBLE)
			want("not affected", monster(nil), walking, enums.RET_NOTPOSSIBLE)
			if k.mapped {
				want("already affected by the field condition", affected(monster(nil)), walking, enums.RET_NOERROR)
			} else {
				want("already drowning (DamageToConditionType(DROWN) = NONE)", affected(monster(nil)), walking, enums.RET_NOTPOSSIBLE)
			}
			want("empurra itens", monster(func(m *datapack.MonsterType) { m.CanPushItems = true }), walking, enums.RET_NOERROR)
			want("imune ao dano do campo", monster(func(m *datapack.MonsterType) { m.DamageImmunities |= int32(k.combat) }), walking, enums.RET_NOERROR)
		})
	}
}

func TestEmptyTileCreatures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		house *House
	}{
		{"outdoors", nil},
		{"house", &House{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tile := newTile(pos(100, 100, 7), true, tc.house)
			first, second, third := &Creature{}, &Creature{}, &Creature{}
			tile.addCreature(first)
			tile.addCreature(second)
			tile.addCreature(third)
			ext := tile.ext
			if !slices.Equal(tile.Creatures(), []*Creature{third, second, first}) || tile.ThingCount() != 3 {
				t.Fatal("creatures must stack with the newest occupant first")
			}
			if !tile.removeCreature(second) || !slices.Equal(tile.Creatures(), []*Creature{third, first}) || tile.ThingCount() != 2 {
				t.Fatal("removing the middle creature changed the order of the remaining occupants")
			}
			if !tile.removeCreature(third) || !tile.removeCreature(first) || tile.ThingCount() != 0 || tile.Creatures() != nil {
				t.Fatal("empty tile retained its creature storage")
			}
			if tc.house == nil && tile.ext != nil {
				t.Error("empty non-house tile retained its extension")
			}
			if tc.house != nil && (tile.ext != ext || tile.House() != tc.house) {
				t.Error("empty house tile lost its house")
			}
			tile.addCreature(second)
			if !slices.Equal(tile.Creatures(), []*Creature{second}) || tile.House() != tc.house || tile.ThingCount() != 1 {
				t.Fatal("reoccupying an empty tile changed its house or occupants")
			}
			tile.removeCreature(second)
		})
	}
}

func BenchmarkTileCreatureStep(b *testing.B) {
	from, to := &Tile{}, &Tile{}
	c := &Creature{}
	from.addCreature(c)
	b.ReportAllocs()
	for b.Loop() {
		from.removeCreature(c)
		to.addCreature(c)
		from, to = to, from
	}
	if from.ThingCount() != 1 || to.ThingCount() != 0 || c.tile != from {
		b.Fatal("alternating steps must leave the creature on one tile")
	}
	from.removeCreature(c)
}
