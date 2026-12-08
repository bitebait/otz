// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func worldBenchGame() *Game {
	g := NewGame(nil, nil)
	g.Now = func() int64 { return 10000 }
	g.rnd = rand.New(rand.NewPCG(113, 3777))
	return g
}

func worldBenchTile(g *Game, at position.Position) *Tile {
	tile := newTile(at, false, nil)
	tile.ground = &Item{g: g, tile: tile}
	g.setTile(at.X, at.Y, at.Z, tile)
	return tile
}

func worldBenchMonster(tb testing.TB, g *Game, at position.Position) *Creature {
	tb.Helper()
	creature := g.newMonster(&datapack.MonsterType{
		Name: "Bench", IsAttackable: true, Health: 100, HealthMax: 100, BaseSpeed: 220,
	})
	if !g.internalPlaceCreature(creature, at, false) || creature.Position() != at {
		tb.Fatalf("didn't put monster in %v", at)
	}
	return creature
}

func worldBenchPath(tb testing.TB) (*Game, *Creature, position.Position) {
	tb.Helper()
	g := worldBenchGame()
	for y := uint16(96); y <= 106; y++ {
		for x := uint16(96); x <= 119; x++ {
			tile := worldBenchTile(g, position.New(x, y, 7))
			if x == 107 && y != 102 {
				tile.SetFlag(TILESTATE_IMMOVABLEBLOCKSOLID)
			}
		}
	}
	creature := worldBenchMonster(tb, g, position.New(98, 100, 7))
	g.creatureThink(creature, eventCreatureThinkInterval)
	return g, creature, position.New(117, 100, 7)
}

func worldBenchSpectators(tb testing.TB) (*Game, position.Position) {
	tb.Helper()
	g := worldBenchGame()
	for z := uint16(7); z <= 8; z++ {
		for y := uint16(88); y <= 112; y += 8 {
			for x := uint16(88); x <= 112; x += 8 {
				at := position.New(x, y, z)
				worldBenchTile(g, at)
				worldBenchMonster(tb, g, at)
			}
		}
	}
	return g, position.New(100, 100, 7)
}

const worldBenchDamage = 17

func worldBenchCombat(tb testing.TB) (*Game, *Creature, *Creature) {
	tb.Helper()
	g := worldBenchGame()
	from, to := position.New(100, 100, 7), position.New(101, 100, 7)
	worldBenchTile(g, from)
	worldBenchTile(g, to)
	return g, worldBenchMonster(tb, g, from), worldBenchMonster(tb, g, to)
}

func worldBenchHit(g *Game, attacker, target *Creature) bool {
	target.health = target.healthMax
	return g.combatChangeHealth(enums.COMBAT_ENERGYDAMAGE, attacker, target, -worldBenchDamage,
		enums.MAGIC_EFFECT_UNKNOWN, enums.COLOR_UNKNOWN, false)
}

func worldBenchQueueTick(tb testing.TB) (func() bool, *Creature) {
	g := worldBenchGame()
	c := &Creature{}
	g.initCreature(c, "Bench")
	c.setID()
	g.creatures[c.id] = c

	q := dispatch.New(dispatch.Options{})
	g.Attach(q)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		q.Run()
	}()
	tb.Cleanup(func() {
		q.Shutdown()
		<-stopped
	})

	done := make(chan bool)
	tick := func() {
		completed := false
		defer func() { done <- completed }()
		g.creatureThink(c, eventCreatureThinkInterval)
		completed = true
	}
	return func() bool {
		if !q.Post(tick) {
			return false
		}
		return <-done
	}, c
}

func BenchmarkWorldPathAStar(b *testing.B) {
	g, c, to := worldBenchPath(b)
	for b.Loop() {
		if _, ok := g.getPathTo(c, to, 24); !ok {
			b.Fatal("A* did not find the route")
		}
	}
}

func BenchmarkWorldSpectators(b *testing.B) {
	g, center := worldBenchSpectators(b)
	for b.Loop() {
		list := g.borrowSpectators(center)
		n := len(*list)
		releaseSpectators(list)
		if n != 13 {
			b.Fatal("viewer search returned unexpected size")
		}
	}
}

func BenchmarkWorldPublishPlayers(b *testing.B) {
	g := worldBenchGame()
	g.Status = NewStatusBoard()
	for i := range 300 {
		g.playerOrder = append(g.playerOrder, g.newPlayer("Player "+strconv.Itoa(i), nil))
	}
	players := g.playerOrder
	for b.Loop() {
		g.playerOrder = players[:299]
		g.publishPlayers()
		g.playerOrder = players
		g.publishPlayers()
	}
	if g.Status.PlayersOnline() != 300 || !g.Status.IsOnline("PLAYER 299") {
		b.Fatal("player publication lost the latest login")
	}
}

func BenchmarkWorldCheckDecay(b *testing.B) {
	g, _ := newTestGame(b)
	for bucket := range g.decayItems {
		for range 128 {
			it := g.CreateItem(2051, 1)
			it.SetVirtualParent()
			it.SetDuration(1 << 30)
			g.StartDecay(it)
		}
		g.lastBucket = bucket
		g.cleanup()
	}
	for b.Loop() {
		g.checkDecay()
	}
	if len(g.decayItems[g.lastBucket]) != 128 {
		b.Fatal("decay rotation lost items")
	}
}

func BenchmarkWorldSpectatorsOwned(b *testing.B) {
	g, center := worldBenchSpectators(b)
	for b.Loop() {
		if len(g.spectators(center)) != 13 {
			b.Fatal("viewer search returned unexpected size")
		}
	}
}

func BenchmarkWorldCombatDamage(b *testing.B) {
	g, attacker, target := worldBenchCombat(b)
	for b.Loop() {
		if !worldBenchHit(g, attacker, target) || target.health != 83 {
			b.Fatal("hit of energy did not remove 17 points")
		}
	}
}

func BenchmarkWorldQueueTick(b *testing.B) {
	step, _ := worldBenchQueueTick(b)
	for b.Loop() {
		if !step() {
			b.Fatal("queue refused tick")
		}
	}
}

func TestPublishPlayersTracksNames(t *testing.T) {
	g := worldBenchGame()
	g.Status = NewStatusBoard()
	alice := g.newPlayer("Alice", nil)
	clone := g.newPlayer("Alice", nil)
	alice.addList()
	clone.addList()
	previous := g.Status.Players()

	alice.name = "Álice"
	g.publishPlayers()
	if !g.Status.IsOnline("ALICE") || !g.Status.IsOnline("ÁLICE") || g.Status.IsOnline("álice") {
		t.Fatal("renaming a player changed the clone or the ASCII case rules")
	}
	clone.removeList()
	if g.Status.IsOnline("Alice") || !g.Status.IsOnline("ÁLICE") || previous[0].Name != "Alice" {
		t.Fatal("logout changed the other player or the previous snapshot")
	}
	alice.removeList()
	if g.Status.Players() != nil || g.Status.PlayersOnline() != 0 {
		t.Fatal("logout retained players")
	}
}

func TestDecayKeepsBucketOrder(t *testing.T) {
	g, _ := newTestGame(t)
	var batch []*Item
	for _, duration := range []int32{64000, 17500, 48000, 16000} {
		it := g.CreateItem(2051, 1)
		it.SetVirtualParent()
		it.SetDuration(duration)
		g.StartDecay(it)
		batch = append(batch, it)
	}
	g.lastBucket = 1
	g.cleanup()
	backing := &g.decayItems[1][0]
	g.lastBucket = 0
	g.checkDecay()

	if !slices.Equal(g.decayItems[1], []*Item{batch[0], batch[2]}) || !slices.Equal(g.decayItems[3], []*Item{batch[1]}) {
		t.Fatal("decay did not keep or move items in order")
	}
	if batch[3].Decaying() != DECAYING_FALSE || batch[3].ext.decayRefs != 0 {
		t.Fatal("decay did not release the expired item")
	}
	bucket := g.decayItems[1]
	if &bucket[0] != backing {
		t.Fatal("decay replaced the backing array of a small bucket")
	}
	for _, it := range bucket[len(bucket):cap(bucket)] {
		if it != nil {
			t.Fatal("decay kept a reference outside the live slice")
		}
	}
}

func TestDecayShrinksBucketWithOneSurvivor(t *testing.T) {
	g, _ := newTestGame(t)
	survivor := g.CreateItem(2051, 1)
	survivor.SetVirtualParent()
	survivor.SetDuration(64000)
	g.StartDecay(survivor)
	for range 1023 {
		item := g.CreateItem(2051, 1)
		item.SetVirtualParent()
		item.SetDuration(16000)
		g.StartDecay(item)
	}
	g.lastBucket = 1
	g.cleanup()
	peakCap := cap(g.decayItems[1])
	g.lastBucket = 0
	g.checkDecay()

	bucket := g.decayItems[1]
	if len(bucket) != 1 || bucket[0] != survivor {
		t.Fatalf("decay bucket did not retain only the survivor (len=%d)", len(bucket))
	}
	if cap(bucket) > peakCap/4 {
		t.Fatalf("decay bucket retained capacity %d after a peak of %d", cap(bucket), peakCap)
	}
}
