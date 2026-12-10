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
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func TestFireWaveHitsOnlyCreaturesInItsArea(t *testing.T) {
	c := position.New(110, 105, 7)
	s, cl := combatScenario(t, "", cfx{"Alice", c, 1}, cfx{"Bob", pos(111, 102, 7), 4}, cfx{"Carol", pos(110, 104, 7), 4}, cfx{"Dan", pos(112, 103, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob, carol, dan := s.pl("Alice"), s.pl("Bob"), s.pl("Carol"), s.pl("Dan")
		alice.direction = position.NORTH
		for _, n := range []string{"Alice", "Bob", "Carol", "Dan"} {
			cl[n].verbose = true
		}
		marks := map[string]int{}
		for n, c := range cl {
			marks[n] = len(c.events())
		}
		check := expectRolls(t, g, rs(-16, -24, tools.DistroNormal, -20), rsAny(0, 100, tools.DistroUniform), rsAny(0, 100, tools.DistroUniform))
		to, ok := g.CheckPositionSpell(alice.id, fireWaveRules)
		if !ok || to != pos(110, 104, 7) {
			t.Fatalf("CheckPositionSpell = %v %v", to, ok)
		}
		if !g.DoCombat(alice.id, fireWave(), CombatVariant{Kind: VARIANT_POSITION, Pos: to}) {
			t.Fatal("DoCombat")
		}
		g.PostSpell(alice.id, fireWaveRules)
		g.SaySpell(alice.id, enums.SPEAK_SAY, "exevo flam hur", nil)
		check()

		if bob.health != 290 || carol.health != 290 || dan.health != 300 {
			t.Errorf("health: Bob %d, Carol %d, Dan %d", bob.health, carol.health, dan.health)
		}
		if alice.mana != 75 || alice.manaSpent != 75 {
			t.Errorf("mana %d, manaSpent %d", alice.mana, alice.manaSpent)
		}
		wantEvents(t, "caster text", only(since(cl["Alice"], marks["Alice"]), "text:"),
			[]string{"text:0x18:You deal 10 damage to Bob.", "text:0x18:You deal 10 damage to Carol."})
		shoots := only(since(cl["Alice"], marks["Alice"]), "shoot:")
		wantEvents(t, "0x85", shoots, []string{"shoot:3@110,105,7>110,104,7"})
		if n := len(only(since(cl["Dan"], marks["Dan"]), "effect:15@")); n != 14 {
			t.Errorf("Dan saw %d fire effects, expected 12 of tile + 2 damage", n)
		}
		bobEv := since(cl["Bob"], marks["Bob"])
		wantEvents(t, "Bob", only(bobEv, "square:", "text:", "effect:15@111,102,7"),
			[]string{"square:Alice:0", "text:0x17:You lose 10 hitpoints due to an attack by Alice.", "effect:15@111,102,7", "effect:15@111,102,7"})
		wantEvents(t, "0x84 of the two victims", only(bobEv, "animated:"), []string{"animated:192:10", "animated:192:10"})
		if n := len(only(bobEv, "effect:15@")); n != 14 {
			t.Errorf("Bob saw %d fire effects, expected 14", n)
		}
		if got := only(since(cl["Dan"], marks["Dan"]), "square:", "text:"); len(got) != 0 {
			t.Errorf("Dan received victim exits: %v", got)
		}
		// The scan proceeds west to east within each row.
		first := only(since(cl["Dan"], marks["Dan"]), "effect:15@")
		wantFirst := []string{"effect:15@108,101,7", "effect:15@109,101,7", "effect:15@110,101,7", "effect:15@111,101,7", "effect:15@112,101,7"}
		wantEvents(t, "first line", first[:5], wantFirst)
		if !cl["Bob"].has("say:Alice:") {
			t.Error("the speech didn't reach the viewers")
		}
		if alice.HasCondition(conditionExhaust, exhaustCombat) == false {
			t.Error("combat exhaustion not applied")
		}
	})
}

func TestManaDrainChangesManaAndSendsFeedback(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		cl["Bob"].verbose = true
		params := NewCombatParams()
		params.Type = enums.COMBAT_MANADRAIN
		bob.mana = 50
		mark, markA := len(cl["Bob"].events()), len(cl["Alice"].events())
		check := expectRolls(t, g, rsAny(0, 100, tools.DistroUniform))
		g.CombatMana(alice.id, bob.id, -10, -10, params)
		check()
		if bob.mana != 45 {
			t.Errorf("mana %d, expected 45", bob.mana)
		}
		wantEvents(t, "target", only(since(cl["Bob"], mark), "square:", "stats", "text:", "animated:", "effect:"),
			[]string{"square:Alice:0", "stats", "stats", "text:0x17:You lose 5 mana blocking an attack by Alice.", "animated:5:5"})
		wantEvents(t, "attacker", only(since(cl["Alice"], markA), "text:", "animated:"),
			[]string{"text:0x18:You deal 5 damage to Bob.", "animated:5:5"})
		bob.mana = 0
		mark = len(cl["Bob"].events())
		check = expectRolls(t, g)
		g.CombatMana(alice.id, bob.id, -10, -10, params)
		check()
		wantEvents(t, "mana 0", since(cl["Bob"], mark), []string{"square:Alice:0"})
	})
}

func TestCombatHealingRestoresHealthAndReportsGain(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Bob", pos(112, 105, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		params := NewCombatParams()
		params.Type = enums.COMBAT_HEALING
		params.Aggressive = false
		bob.health = 50
		mark := len(cl["Bob"].events())
		check := expectRolls(t, g)
		g.CombatHealth(alice.id, bob.id, 10, 10, params)
		check()
		if bob.health != 60 {
			t.Errorf("health %d, expected 60", bob.health)
		}
		wantEvents(t, "cure", since(cl["Bob"], mark), []string{"health:Bob:60", "stats"})
		var err error
		g.Config, err = g.Config.WithBool(config.ShowHealingDamage, true)
		if err != nil {
			t.Fatal(err)
		}
		mark = len(cl["Bob"].events())
		g.CombatHealth(alice.id, bob.id, 10, 10, params)
		wantEvents(t, "curing with text", only(since(cl["Bob"], mark), "animated:", "effect:"),
			[]string{fmt.Sprintf("animated:%d:+10", g.cfgNum(config.HealthHealingColor))})
	})
}

func TestAreaSpellRespectsProtectionZonesAndTargetChecks(t *testing.T) {
	c := position.New(110, 105, 7)
	s, cl := combatScenario(t, "", cfx{"Alice", c, 1}, cfx{"Bob", pos(110, 104, 7), 4}, cfx{"Carol", pos(110, 103, 7), 4})
	s.do(func() {
		g := s.g
		alice, bob, carol := s.pl("Alice"), s.pl("Bob"), s.pl("Carol")
		alice.direction = position.NORTH
		g.Map.TileAt(pos(110, 103, 7)).SetFlag(TILESTATE_PROTECTIONZONE)
		markC := len(cl["Carol"].events())
		check := expectRolls(t, g, rs(-16, -24, tools.DistroNormal, -20), rsAny(0, 100, tools.DistroUniform))
		to, ok := g.CheckPositionSpell(alice.id, fireWaveRules)
		if !ok {
			t.Fatal("magic refused outside the PZ")
		}
		g.DoCombat(alice.id, fireWave(), CombatVariant{Kind: VARIANT_POSITION, Pos: to})
		check()
		if carol.health != 300 || bob.health != 290 {
			t.Errorf("health: Carol %d (PZ), Bob %d", carol.health, bob.health)
		}
		if n := len(only(since(cl["Carol"], markC), "effect:15@110,103,7")); n != 0 {
			t.Errorf("tile in PZ received %d impacts", n)
		}
		alice.tile.SetFlag(TILESTATE_PROTECTIONZONE)
		mark := len(cl["Alice"].events())
		if _, ok := g.CheckPositionSpell(alice.id, fireWaveRules); ok {
			t.Error("aggressive magic released in PZ")
		}
		cancel, _ := CancelMessage(enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE)
		wantEvents(t, "caster in PZ", since(cl["Alice"], mark), []string{"cancel:" + cancel})
		alice.tile.ResetFlag(TILESTATE_PROTECTIONZONE)
		bob.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CannotBeSeen, Access: 1, GhostAccess: 1}
		alice.group = nil
		mark = len(cl["Alice"].events())
		markB := len(cl["Bob"].events())
		if g.DoCombat(alice.id, &Combat{Params: NewCombatParams()}, CombatVariant{Kind: VARIANT_NUMBER, Number: bob.id}) ||
			len(since(cl["Alice"], mark)) != 0 || len(since(cl["Bob"], markB)) != 0 {
			t.Error("DoCombat should return false and emit no events for an invisible target")
		}
		bob.group = nil
		p := NewCombatParams()
		p.Distance = uint8(enums.SHOOT_EFFECT_FIRE)
		mark = len(cl["Alice"].events())
		g.DoCombat(alice.id, &Combat{Params: p}, CombatVariant{Kind: VARIANT_TARGETPOSITION, Pos: pos(112, 105, 7)})
		wantEvents(t, "TARGETPOSITION", only(since(cl["Alice"], mark), "shoot:", "effect:"),
			[]string{"shoot:3@110,105,7>112,105,7", "effect:2@112,105,7"})
		bob.health, carol.health = 300, 300
		combat := fireWave()
		combat.Params.Distance = combatShootNone
		check = expectRolls(t, g, rs(-16, -24, tools.DistroNormal, -20), rsAny(0, 100, tools.DistroUniform))
		g.DoCombat(alice.id, combat, CombatVariant{Kind: VARIANT_STRING, Text: "carol"})
		check()
		if carol.health != 290 || bob.health != 300 {
			t.Errorf("STRING with area: Carol %d (expected 290), Bob %d (expected 300)", carol.health, bob.health)
		}
	})
}

func TestAreaSpellCreatesMissingTiles(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 96, 7), 1})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		alice.direction = position.NORTH
		var missing []position.Position
		for x := uint16(108); x <= 112; x++ {
			missing = append(missing, pos(x, 92, 7))
		}
		for y := uint16(93); y <= 94; y++ {
			for x := uint16(109); x <= 111; x++ {
				missing = append(missing, pos(x, y, 7))
			}
		}
		for _, m := range missing {
			if g.Map.TileAt(m) != nil {
				t.Fatalf("pre-condition: %v already has tile", m)
			}
		}
		before := g.Map.TileCount()
		check := expectRolls(t, g, rs(-16, -24, tools.DistroNormal, -20))
		to, ok := g.CheckPositionSpell(alice.id, fireWaveRules)
		if !ok {
			t.Fatal("CheckPositionSpell")
		}
		g.DoCombat(alice.id, fireWave(), CombatVariant{Kind: VARIANT_POSITION, Pos: to})
		check()
		for _, m := range missing {
			tile := g.Map.TileAt(m)
			if tile == nil {
				t.Errorf("tile %v was not created (combat.cpp:1128-1132)", m)
				continue
			}
			if tile.IsDynamic() || len(tile.Items()) != 0 || tile.Ground() != nil || len(tile.Creatures()) != 0 {
				t.Errorf("tile %v should be an empty StaticTile", m)
			}
		}
		if got := g.Map.TileCount() - before; got != len(missing) {
			t.Errorf("created tiles: %d, expected %d", got, len(missing))
		}
		far := position.New(110, 90, 7)
		if g.Map.TileAt(far) != nil {
			t.Fatal("pre-condition of destination")
		}
		g.combatTiles(far, far, nil)
		if g.Map.TileAt(far) == nil {
			t.Error("combatTiles without area did not create the target tile")
		}
	})
}

func TestNonAttackableMonsterCombatIsSilent(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, observer := e.s.g, e.s.pl("Alice"), e.cl["Alice"]
		typ := &datapack.MonsterType{Name: "Trap", Health: 60, HealthMax: 60}
		trap := g.newMonster(typ)
		if !g.placeNewMonster(trap, pos(109, 105, 7), false, false, false) {
			t.Error("trap position refused")
			return
		}
		fire := CombatParams{
			Type: enums.COMBAT_FIREDAMAGE, Aggressive: true, Impact: 15, Distance: 3,
			Conditions: []ConditionSpec{{Type: conditionDrunk, ID: enums.CONDITIONID_COMBAT, Ticks: 5000}},
		}
		mark := len(observer.events())
		if !g.CombatHealth(alice.id, trap.id, -20, -20, fire) {
			t.Error("combat command did not find the target")
		}
		if events := only(since(observer, mark), "effect:", "shoot:", "health:"); len(events) != 0 ||
			trap.health != 60 || trap.HasCondition(conditionDrunk, 0) {
			t.Errorf("unattachable target: health=%d condition=%t events=%v", trap.health, trap.HasCondition(conditionDrunk, 0), events)
		}

		typ.IsAttackable = true
		g.CombatHealth(alice.id, trap.id, -20, -20, fire)
		events := since(observer, mark)
		if trap.health != 40 || !trap.HasCondition(conditionDrunk, 0) ||
			len(only(events, "effect:15@")) != 1 || len(only(events, "shoot:3@")) != 1 {
			t.Errorf("attachable control: health=%d condition=%t events=%v", trap.health, trap.HasCondition(conditionDrunk, 0), events)
		}
	})
}

type combatAreaTargetCallback func(*Creature)

func (fn combatAreaTargetCallback) OnTarget(_, target *Creature) { fn(target) }

func TestAreaCombatRevalidatesTargets(t *testing.T) {
	for _, stage := range []string{"target callback", "combat permission", "combat effect"} {
		t.Run(stage, func(t *testing.T) {
			s, _ := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4})
			s.must(func() {
				g := s.g
				at := pos(109, 105, 7)
				typ := &datapack.MonsterType{Health: 100, HealthMax: 100, IsAttackable: true}
				later := placeMonsterFromType(t, g, typ, at)
				first := g.newMonster(typ)
				if !g.placeNewMonster(first, at, false, true, false) || first.tile != later.tile {
					t.Error("both targets must start on the same tile")
					return
				}
				remove := func(c *Creature) {
					if !g.RemoveCreature(c) {
						t.Error("failed to remove target")
					}
				}
				var effects, notified []*Creature
				params := NewCombatParams()
				params.Aggressive = stage == "combat permission"
				params.Target = combatAreaTargetCallback(func(target *Creature) {
					notified = append(notified, target)
					if stage == "target callback" && target == first {
						remove(later)
					}
				})
				if params.Aggressive {
					g.Scripts = &conditionCombatHooks{combat: func(target *Creature) {
						if target == first {
							remove(first)
						}
					}}
				}
				g.combatFunc(&s.pl("Alice").Creature, at, nil, &params, func(_, target *Creature, _ *CombatParams, _ *combat2Var) bool {
					effects = append(effects, target)
					if stage == "combat effect" && target == first {
						remove(first)
					}
					return true
				}, nil)
				wantEffects, wantNotified := []*Creature{first}, []*Creature{first}
				switch stage {
				case "combat permission":
					wantEffects, wantNotified = []*Creature{later}, []*Creature{later}
				case "combat effect":
					wantEffects, wantNotified = []*Creature{first, later}, []*Creature{later}
				}
				if !slices.Equal(effects, wantEffects) || !slices.Equal(notified, wantNotified) {
					t.Errorf("effects = %v, notifications = %v, want %v and %v", effects, notified, wantEffects, wantNotified)
				}
			})
		})
	}
}

func TestPositionalCombatImpactSkipsSpectatorsWhoEnterOrLeaveDuringCallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		area *CombatArea
		hits int
	}{
		{name: "single tile", hits: 1},
		{name: "two tiles", area: NewCombatArea([][]uint32{{3, 1}}, nil), hits: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "", cfx{"Caster", pos(125, 105, 7), 4},
				cfx{"Watching", pos(101, 105, 7), 4}, cfx{"Leaving", pos(102, 105, 7), 4},
				cfx{"Removed", pos(103, 105, 7), 4})
			s.must(func() {
				g, caster := s.g, s.pl("Caster")
				marks := make(map[string]int, len(clients))
				for name, client := range clients {
					marks[name] = len(client.events())
				}
				params := NewCombatParams()
				params.Aggressive = false
				params.Impact = uint8(enums.MAGIC_EFFECT_WRAPS_BLUE)
				callbacks := 0
				params.Tile = tileCallbackFunc(func(c *Creature, _ position.Position) {
					callbacks++
					if callbacks != 1 {
						return
					}
					if ret := g.TeleportThing(c, nil, pos(100, 103, 7), false, false); ret != enums.RET_NOERROR {
						t.Errorf("teleporting caster into view: %v", ret)
					}
					if ret := g.TeleportThing(&s.pl("Leaving").Creature, nil, pos(111, 105, 7), false, false); ret != enums.RET_NOERROR {
						t.Errorf("teleporting spectator out of view: %v", ret)
					}
					if !g.removeCreature(&s.pl("Removed").Creature, false) {
						t.Error("removing spectator in tile callback failed")
					}
				})
				combat := &Combat{Params: params, Area: tc.area}
				if !g.DoCombat(caster.id, combat, CombatVariant{Kind: VARIANT_POSITION, Pos: pos(100, 105, 7)}) || callbacks != tc.hits {
					t.Errorf("tile callbacks = %d, want %d", callbacks, tc.hits)
				}
				prefix := fmt.Sprintf("effect:%d@", params.Impact)
				for _, name := range []string{"Watching", "Caster", "Leaving", "Removed"} {
					want := 0
					if name == "Watching" {
						want = tc.hits
					}
					if got := only(since(clients[name], marks[name]), prefix); len(got) != want {
						t.Errorf("%s received %v, want %d impacts", name, got, want)
					}
				}
			})
		})
	}
}

type combatEffectClient struct {
	GameClient
	record func()
}

func (c combatEffectClient) SendDistanceShoot(position.Position, position.Position, uint8) {
	c.record()
}

func (c combatEffectClient) SendMagicEffect(position.Position, uint8) {
	c.record()
}

func addCombatEffectObserver(g *Game, at position.Position, record func()) {
	tile := g.tileOrCreate(at)
	p := &Player{client: combatEffectClient{record: record}}
	p.g, p.player = g, p
	tile.addCreature(&p.Creature)
	g.leafAdd(&p.Creature, at)
}

func TestDistanceEffectPreservesSpectatorOrderOnOverlap(t *testing.T) {
	g := worldBenchGame()
	from, to := pos(100, 100, 7), pos(108, 100, 7)
	var got []string
	for _, observer := range []struct {
		name string
		at   position.Position
	}{
		{"destination", pos(115, 100, 7)},
		{"overlap first", pos(103, 100, 7)},
		{"other floor", pos(103, 100, 8)},
		{"origin", pos(95, 100, 7)},
		{"overlap second", pos(102, 100, 7)},
	} {
		addCombatEffectObserver(g, observer.at, func() {
			snapshot := g.borrowSpectators(to)
			releaseSpectators(snapshot)
			got = append(got, observer.name)
		})
	}
	g.sendDistanceEffect(from, to, uint8(enums.SHOOT_EFFECT_LARGEROCK))
	want := []string{"origin", "overlap first", "overlap second", "destination"}
	if !slices.Equal(got, want) {
		t.Fatalf("distance effect recipients = %v, want %v", got, want)
	}
}

func BenchmarkDistanceEffect(b *testing.B) {
	for _, count := range []int{4, 300} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			g := worldBenchGame()
			from, to := pos(99, 100, 7), pos(100, 100, 7)
			var effects int
			for i := range count {
				at := pos(94+uint16(i%15), 95+uint16(i/30), 7)
				addCombatEffectObserver(g, at, func() { effects++ })
			}
			b.ReportAllocs()
			for b.Loop() {
				g.sendDistanceEffect(from, to, uint8(enums.SHOOT_EFFECT_LARGEROCK))
			}
			if want := count * b.N; effects != want {
				b.Fatalf("sent %d projectiles, want %d", effects, want)
			}
		})
	}
}

func BenchmarkAddMagicEffect(b *testing.B) {
	for _, count := range []int{4, 300} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			g := worldBenchGame()
			center := pos(100, 100, 7)
			notifications := make([]int, count)
			for i := range notifications {
				at := pos(94+uint16(i%15), 95+uint16(i/30), 7)
				addCombatEffectObserver(g, at, func() { notifications[i]++ })
			}
			b.ReportAllocs()
			for b.Loop() {
				g.AddMagicEffect(center, uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
			}
			for i, got := range notifications {
				if got != b.N {
					b.Fatalf("client %d received %d magic effects, want %d", i, got, b.N)
				}
			}
		})
	}
}

func TestCreateItemSafeAndFieldReplacement(t *testing.T) {
	s, cl := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.do(func() {
		g := s.g
		alice := s.pl("Alice")
		cl["Alice"].verbose = true
		F := pos(112, 105, 7)
		cast := func(id uint32, aggressive bool) {
			p := NewCombatParams()
			p.CreateItem, p.Aggressive = id, aggressive
			g.DoCombat(alice.id, &Combat{Params: p}, CombatVariant{Kind: VARIANT_POSITION, Pos: F})
		}
		var fieldMoves []string
		s.scripts.onItemMove = func(actor *Creature, item *Item, tile *Tile, add bool) uint32 {
			if actor != &alice.Creature || tile.pos != F {
				t.Error("field event without wrong conjurer or tile")
			}
			fieldMoves = append(fieldMoves, fmt.Sprintf("%d:%v", item.ID, add))
			return 1
		}
		cast(itemFireField, true)
		tile := g.Map.TileAt(F)
		if f := tile.FieldItem(); f == nil || f.ID != itemFireField {
			t.Fatalf("field: %v", f)
		}
		mark := len(cl["Alice"].events())
		cast(itemPoisonField, true)
		if f := tile.FieldItem(); f == nil || f.ID != itemPoisonField || len(tile.DownItems()) != 1 {
			t.Fatalf("field exchange: %v, %d bass items", tile.FieldItem(), len(tile.DownItems()))
		}
		wantEvents(t, "exchange", only(since(cl["Alice"], mark), "remtile", "addtile"),
			[]string{"remtile@112,105,7#1", fmt.Sprintf("addtile:%d@112,105,7#1", itemPoisonField)})
		wantEvents(t, "events with conjurer", fieldMoves,
			[]string{fmt.Sprintf("%d:true", itemFireField), fmt.Sprintf("%d:false", itemFireField), fmt.Sprintf("%d:true", itemPoisonField)})
		g.SetWorldType(WORLDTYPE_OPTIONAL)
		for _, tc := range []struct {
			id   uint32
			want uint16
		}{{itemFireField, 1500}, {itemPoisonField, 1503}, {itemEnergyField, 1504}} {
			if f := tile.FieldItem(); f != nil {
				tile.removeItem(f)
			}
			cast(tc.id, true)
			if f := tile.FieldItem(); f == nil || f.ID != tc.want {
				t.Errorf("%d secure field: %v, expected %d", tc.id, f, tc.want)
			}
		}
		for id, want := range map[uint16]uint16{itemMagicWall: 11098, itemWildGrowth: 11099, itemFireField: 1500, itemPoisonField: 1503, itemEnergyField: 1504, 1: 1} {
			if got := safeFieldID(id); got != want {
				t.Errorf("safeFieldID(%d) = %d, expected %d", id, got, want)
			}
		}
		g.SetWorldType(WORLDTYPE_OPEN)
		nr := find(t, g, "non-replaceable field", func(it *items.ItemType) bool { return it.IsMagicField() && !it.Replaceable })
		if f := tile.FieldItem(); f != nil {
			tile.removeItem(f)
		}
		tile.InternalAddItem(mustItem(t, g, nr, 0))
		cast(itemFireField, true)
		if f := tile.FieldItem(); f == nil || f.ID != nr {
			t.Errorf("the non-replaceable field should stay: %v", f)
		}
	})
}

func TestAttackableNPCCombatImmunity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard.xml")
	if err := os.WriteFile(path, []byte(`<npc name="Guard" attackable="1"><health now="100" max="100"/></npc>`), 0600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpc(path, datapack.NpcOptions{})
	if err != nil {
		t.Fatal(err)
	}

	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		npc := &npcAt(t, g, def, pos(109, 105, 7)).Creature
		rat := g.newMonster(&datapack.MonsterType{Name: "Rat", Health: 60, HealthMax: 60, IsAttackable: true})
		if !npc.attackable() || !g.placeNewMonster(rat, pos(108, 105, 7), false, false, false) {
			t.Error("probe requires NPC and attackable monster")
			return
		}

		for _, ct := range []enums.CombatType{enums.COMBAT_PHYSICALDAMAGE, enums.COMBAT_FIREDAMAGE, enums.COMBAT_MANADRAIN} {
			damage := int32(20)
			if block := npc.blockHit(nil, ct, &damage, false, false, false); block != enums.BLOCK_IMMUNITY || damage != 0 {
				t.Errorf("%v fight against NPC: lock=%v damage=%d; expected immunity and zero", ct, block, damage)
			}
		}
		fire := CombatParams{Type: enums.COMBAT_FIREDAMAGE, Aggressive: true}
		if !g.CombatHealth(alice.id, npc.id, -20, -20, fire) || npc.health != 100 {
			t.Errorf("health of NPC after fire: %d, expected 100", npc.health)
		}
		if !g.CombatHealth(alice.id, rat.id, -20, -20, fire) || rat.health != 40 {
			t.Errorf("control monster health after fire: %d, expected 40", rat.health)
		}

		drunk := CombatParams{Aggressive: true, Conditions: []ConditionSpec{{Type: conditionDrunk, ID: enums.CONDITIONID_COMBAT, Ticks: 5000}}}
		if !g.CombatCondition(alice.id, npc.id, drunk) || npc.HasCondition(conditionDrunk, 0) {
			t.Error("NPC received condition from another launcher")
		}
		if !g.CombatCondition(alice.id, rat.id, drunk) || !rat.HasCondition(conditionDrunk, 0) {
			t.Error("control monster received no external condition")
		}
		drunk.Aggressive = false
		npc.removeConditions(conditionDrunk)
		if !g.CombatCondition(npc.id, npc.id, drunk) || !npc.HasCondition(conditionDrunk, 0) {
			t.Error("NPC did not receive its own condition")
		}
	})
}

func TestCombatAreaDirections(t *testing.T) {
	g, _ := newTestGame(t)
	for x := uint16(90); x <= 140; x++ {
		for y := uint16(90); y <= 130; y++ {
			g.SetTile(x, y, 7, newTile(position.New(x, y, 7), true, nil))
		}
	}
	area := NewCombatArea(areaWave4, areaDiagonalWave4)
	c := position.New(110, 110, 7)
	cases := []struct {
		name   string
		target position.Position
		count  int
		inside func(dx, dy int) bool
	}{
		{"norte", position.New(110, 109, 7), 12, func(dx, dy int) bool { return dy < 0 }},
		{"sul", position.New(110, 111, 7), 12, func(dx, dy int) bool { return dy > 0 }},
		{"leste", position.New(111, 110, 7), 12, func(dx, dy int) bool { return dx > 0 }},
		{"oeste", position.New(109, 110, 7), 12, func(dx, dy int) bool { return dx < 0 }},
		{"nordeste", position.New(111, 109, 7), 16, func(dx, dy int) bool { return dx > 0 && dy < 0 }},
		{"sudoeste", position.New(109, 111, 7), 16, func(dx, dy int) bool { return dx < 0 && dy > 0 }},
		{"noroeste", position.New(109, 109, 7), 16, func(dx, dy int) bool { return dx < 0 && dy < 0 }},
		{"sudeste", position.New(111, 111, 7), 16, func(dx, dy int) bool { return dx > 0 && dy > 0 }},
	}
	for _, tc := range cases {
		list := area.getList(g, c, tc.target)
		if len(list) != tc.count {
			t.Errorf("%s: %d tiles, expected %d", tc.name, len(list), tc.count)
		}
		seen := map[position.Position]bool{}
		for _, tile := range list {
			dx, dy := int(tile.pos.X)-int(c.X), int(tile.pos.Y)-int(c.Y)
			if !tc.inside(dx, dy) {
				t.Errorf("%s: Tile (%d,%d) off the expected side", tc.name, dx, dy)
			}
			if seen[tile.pos] {
				t.Errorf("%s: duplicate tile %v", tc.name, tile.pos)
			}
			seen[tile.pos] = true
		}
	}
	if g.Map.TileAt(position.New(300, 300, 7)) != nil {
		t.Fatal("precondition")
	}
	list := NewCombatArea([][]uint32{{3}}, nil).getList(g, position.New(300, 300, 7), position.New(300, 300, 7))
	if len(list) != 1 || list[0].IsDynamic() || g.Map.TileAt(position.New(300, 300, 7)) != list[0] {
		t.Error("the missing tile was not created as permanent StaticTile")
	}
	if tiles := g.combatTiles(position.New(301, 300, 7), position.New(301, 300, 7), nil); len(tiles) != 1 || g.Map.TileAt(position.New(301, 300, 7)) == nil {
		t.Error("combatTiles without area did not create the tile")
	}
}
