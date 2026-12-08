// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func immuneGroup() *datapack.Group {
	return &datapack.Group{CustomFlags: 1 << enums.PlayerCustomFlag_IsImmune}
}

type rollStep struct {
	lo, hi int32
	dist   tools.Distribution
	ret    int32
	any    bool
}

func rs(lo, hi int32, d tools.Distribution, ret int32) rollStep {
	return rollStep{lo: lo, hi: hi, dist: d, ret: ret}
}
func rsAny(lo, hi int32, d tools.Distribution) rollStep {
	return rollStep{lo: lo, hi: hi, dist: d, any: true}
}

func expectRolls(t *testing.T, g *Game, steps ...rollStep) (check func()) {
	t.Helper()
	i := 0
	g.CombatRandom = func(lo, hi int32, d tools.Distribution) int32 {
		if i >= len(steps) {
			t.Errorf("unexpected draw #%d: (%d,%d,%v)", i, lo, hi, d)
			i++
			return lo
		}
		st := steps[i]
		i++
		if st.lo != lo || st.hi != hi || st.dist != d {
			t.Errorf("#%d = (%d,%d,%v), expected (%d,%d,%v)", i-1, lo, hi, d, st.lo, st.hi, st.dist)
		}
		if st.any {
			return lo
		}
		return st.ret
	}
	return func() {
		t.Helper()
		if i != len(steps) {
			t.Errorf("draws consumed: %d of %d", i, len(steps))
		}
		g.CombatRandom = nil
	}
}

type cfx struct {
	name string
	at   position.Position
	voc  int32
}

const combatCfg = "loginProtectionPeriod = 0\nsquareColor = 0\ncriticalHitChance = 0\nrateSkill = 3.0\nrateMagic = 3.0\n" +
	"removeWeaponAmmunition = true\nremoveWeaponCharges = true\nshowHealingDamage = false\nprotectionLevel = 1\n"

// combatScenario starts players in open PvP with empty inventories and unit vocation multipliers.
func combatScenario(t *testing.T, cfg string, fx ...cfx) (*scenario, map[string]*recClient) {
	t.Helper()
	s := newScenario(t, combatCfg+cfg)
	clients := map[string]*recClient{}
	for i, f := range fx {
		rec := s.record(uint32(i+1), f.at)
		rec.LookFeet = uint8(70 + i)
		rec.Vocation = f.voc
		rec.Mana, rec.ManaMax = 100, 100
		rec.Health, rec.HealthMax = 300, 400
		rec.MagLevel = 10
		s.store.add(f.name, rec)
		clients[f.name] = s.login(f.name, uint32(10*(i+1)))
		if clients[f.name].accepted == 0 {
			t.Fatalf("%s login: %v", f.name, clients[f.name].events())
		}
	}
	s.do(func() {
		s.g.SetWorldType(WORLDTYPE_OPEN)
		// Combat starts after login, even when the fixture substitutes its clock.
		for _, f := range fx {
			s.pl(f.name).lastLoad = -1
		}
	})
	return s, clients
}

func (s *scenario) pl(name string) *Player { return s.g.PlayerByName(name) }

func since(c *recClient, mark int) []string { return c.events()[mark:] }

func only(ev []string, prefixes ...string) []string {
	var out []string
	for _, e := range ev {
		for _, p := range prefixes {
			if strings.HasPrefix(e, p) {
				out = append(out, e)
				break
			}
		}
	}
	return out
}

func wantEvents(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

var areaWave4 = [][]uint32{{1, 1, 1, 1, 1}, {0, 1, 1, 1, 0}, {0, 1, 1, 1, 0}, {0, 0, 3, 0, 0}}
var areaDiagonalWave4 = [][]uint32{{0, 0, 0, 0, 1, 0}, {0, 0, 0, 1, 1, 0}, {0, 0, 1, 1, 1, 0}, {0, 1, 1, 1, 1, 0}, {1, 1, 1, 1, 1, 0}, {0, 0, 0, 0, 0, 3}}

func fireWave() *Combat {
	p := NewCombatParams()
	p.Type = enums.COMBAT_FIREDAMAGE
	p.Impact = uint8(enums.MAGIC_EFFECT_HITBY_FIRE)
	p.Distance = uint8(enums.SHOOT_EFFECT_FIRE)
	return &Combat{
		Params:  p,
		Formula: CombatFormula{Type: FORMULA_LEVELMAGIC, MinA: -1, MaxA: -1, MinL: 5, MaxL: 5, MinM: 1.2, MaxM: 2},
		Area:    NewCombatArea(areaWave4, areaDiagonalWave4),
	}
}

var fireWaveRules = SpellRules{Name: "Fire Wave", Enabled: true, Aggressive: true, Level: 18, Mana: 25, NeedDirection: true, Exhaustion: 2000, Range: -1}

func TestApiEffectsSpectatorsTiles(t *testing.T) {
	s, cl, _ := apiScenario(t, "", "Alice", "Bob")
	s.must(func() {
		g := s.g
		alice, bob := s.pl("Alice"), s.pl("Bob")
		at := pos(109, 105, 7)

		ma, mb := len(cl["Alice"].events()), len(cl["Bob"].events())
		g.AnimatedText(at, "hi", 215, &alice.Creature)
		wantEvents(t, "text only for Alice", only(since(cl["Alice"], ma), "animated:"), []string{"animated:215:hi"})
		if len(only(since(cl["Bob"], mb), "animated:")) != 0 {
			t.Fatal("the recipient restricts the list (luasscript.cpp:4396–4400)")
		}
		ma, mb = len(cl["Alice"].events()), len(cl["Bob"].events())
		g.AnimatedText(at, "all", 144, nil)
		if len(only(since(cl["Alice"], ma), "animated:144:all")) != 1 || len(only(since(cl["Bob"], mb), "animated:144:all")) != 1 {
			t.Fatal("without consignee, the spectators of the position")
		}
		ma, mb = len(cl["Alice"].events()), len(cl["Bob"].events())
		g.DistanceShoot(pos(108, 105, 7), pos(110, 105, 7), 5, &bob.Creature)
		if len(only(since(cl["Bob"], mb), "shoot:5@108,105,7>110,105,7")) != 1 || len(only(since(cl["Alice"], ma), "shoot:")) != 0 {
			t.Fatalf("the shot only for Bob: %v %v", since(cl["Bob"], mb), since(cl["Alice"], ma))
		}
		ma, mb = len(cl["Alice"].events()), len(cl["Bob"].events())
		g.DistanceShoot(pos(108, 105, 7), pos(110, 105, 7), 6, nil)
		if len(only(since(cl["Bob"], mb), "shoot:6")) != 1 || len(only(since(cl["Alice"], ma), "shoot:6")) != 1 {
			t.Fatal("without recipient, who sees the origin or destination (game.cpp:4769–4776)")
		}

		if got := g.Spectators(at, 1, 1, false); len(got) != 2 {
			t.Fatalf("Alice and Bob are one tile from the center: %d", len(got))
		}
		if got := g.Spectators(pos(120, 105, 7), 1, 1, false); len(got) != 0 {
			t.Fatalf("nobody around (binder returns nil): %d", len(got))
		}
		if got := g.Spectators(pos(109, 105, 6), 1, 1, false); len(got) != 0 {
			t.Fatalf("other floor without multifloor: %d", len(got))
		}
		if got := g.Spectators(pos(109, 105, 6), 1, 1, true); len(got) == 0 {
			t.Fatal("with multifloor floor 6 also sees the 7 (the window moves with the floor)")
		}

		tpos := pos(111, 105, 7)
		fromMap, runtime := mustItem(t, g, s.ids.plain, 0), mustItem(t, g, s.ids.plain, 0)
		g.Map.TileAt(tpos).InternalAddItem(fromMap)
		fromMap.SetLoadedFromMap(true)
		g.Map.TileAt(tpos).InternalAddItem(runtime)
		if !g.CleanTile(tpos, false) || !runtime.IsRemoved() || fromMap.IsRemoved() {
			t.Fatalf("CleanTile(false): the runtime item exits (%t), the map item is (%t)", runtime.IsRemoved(), !fromMap.IsRemoved())
		}
		if !g.CleanTile(tpos, true) || !fromMap.IsRemoved() {
			t.Fatal("CleanTile (true) also takes the one off the map")
		}
		if g.Map.TileAt(tpos).ground == nil {
			t.Fatal("the ground won't come out")
		}
		if g.CleanTile(pos(1, 1, 7), false) {
			t.Fatal("missing tile → false")
		}

		it := mustItem(t, g, s.ids.plain, 0)
		if rv, ok := g.TileAddItem(tpos, it); rv != enums.RET_NOERROR || !ok || it.tile != g.Map.TileAt(tpos) {
			t.Fatalf("TileAddItem: %d %t", rv, ok)
		}
		if rv, ok := g.TileAddItem(pos(1, 1, 7), mustItem(t, g, s.ids.plain, 0)); rv != enums.RET_NOTPOSSIBLE || ok {
			t.Fatalf("without tile: %d %t", rv, ok)
		}
		_ = position.Position{}
	})
}

func supportCombat(impact uint8, aggressive bool, conditions ...ConditionSpec) *Combat {
	p := NewCombatParams()
	p.Aggressive, p.Impact, p.Conditions = aggressive, impact, conditions
	return &Combat{Params: p}
}

func castOn(g *Game, caster, target uint32, c *Combat) bool {
	return g.DoCombat(caster, c, CombatVariant{Kind: VARIANT_NUMBER, Number: target})
}

func lastEvent(c *recClient) string {
	events := c.events()
	return events[len(events)-1]
}

func TestAreaCombatSkipsSpectatorsWithoutImpact(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = testConfig(t, "ghostModeSpellEffects = false")
	caster := barePlayer(g, "Alice", 1, 0, 0)
	caster.tile = g.tileOrCreate(pos(110, 105, 7))
	g.creatures[caster.id] = &caster.Creature
	at := pos(112, 105, 7)
	tile := g.tileOrCreate(at)
	// Enough spectators to grow the collector beyond its initial buffer.
	var crowd [32]Creature
	for i := range crowd {
		crowd[i].tile = tile
		g.leafAdd(&crowd[i], at)
	}
	withSpectators := g.leaves
	combat := &Combat{Params: NewCombatParams(), Area: NewCombatArea([][]uint32{{3}}, nil)}
	variant := CombatVariant{Kind: VARIANT_POSITION, Pos: at}
	cast := func() { g.DoCombat(caster.id, combat, variant) }
	g.leaves = nil
	without := testing.AllocsPerRun(10, cast)
	g.leaves = withSpectators
	if with := testing.AllocsPerRun(10, cast); with != without {
		t.Errorf("allocations with spectators = %v, without = %v", with, without)
	}
}

func TestAreaCombatKeepsSpectatorsWhenCasterLeavesGhostMode(t *testing.T) {
	g := NewGame(nil, nil)
	g.Config = testConfig(t, "ghostModeSpellEffects = false")
	at := pos(100, 105, 7)
	destination := pos(102, 105, 7)
	g.tileOrCreate(destination)
	place := func(name string, id uint32, at position.Position) *Player {
		p := barePlayer(g, name, id, 0, 0)
		g.tileOrCreate(at).addCreature(&p.Creature)
		g.leafAdd(&p.Creature, at)
		g.creatures[id] = &p.Creature
		return p
	}
	caster := place("Caster", 1, pos(99, 105, 7))
	caster.group.Flags = 1 << enums.PlayerFlag_CannotBeSeen
	watching, arriving := &recClient{}, &recClient{}
	place("Watching", 2, pos(101, 105, 7)).client = watching
	late := place("Arriving", 3, pos(125, 105, 7))
	late.client = arriving
	params := NewCombatParams()
	params.Aggressive = false
	params.Impact = uint8(enums.MAGIC_EFFECT_POFF)
	params.Tile = tileCallbackFunc(func(c *Creature, _ position.Position) {
		if !c.IsGhost() {
			t.Error("caster must start in ghost mode")
		}
		caster.group.Flags = 0
		if ret := g.TeleportThing(&late.Creature, nil, destination, false, false); ret != enums.RET_NOERROR {
			t.Errorf("teleporting observer into view: %v", ret)
		}
	})
	combat := &Combat{Params: params, Area: NewCombatArea([][]uint32{{3}}, nil)}
	if !g.DoCombat(caster.id, combat, CombatVariant{Kind: VARIANT_POSITION, Pos: at}) {
		t.Error("area combat was rejected")
	}
	prefix := fmt.Sprintf("effect:%d@", params.Impact)
	if got := only(watching.events(), prefix); len(got) != 1 {
		t.Errorf("original observer received %v, want one impact", got)
	}
	if got := only(arriving.events(), prefix); len(got) != 0 {
		t.Errorf("arriving observer received %v, want no impact", got)
	}
}
