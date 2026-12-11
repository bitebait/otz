// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type mapBroadcastClient struct {
	GameClient
	name string
	log  *[]mapBroadcastEvent
}

type mapBroadcastEvent struct {
	recipient, kind string
	pos             position.Position
	value           uint32
}

func (c *mapBroadcastClient) record(kind string, at position.Position, value uint32) {
	*c.log = append(*c.log, mapBroadcastEvent{c.name, kind, at, value})
}

func (c *mapBroadcastClient) SendMagicEffect(at position.Position, effect uint8) {
	c.record("impact", at, uint32(effect))
}

func (c *mapBroadcastClient) SendChangeSpeed(_ *Creature, speed uint32) {
	c.record("speed", position.Position{}, speed)
}

func (c *mapBroadcastClient) SendCreatureOutfit(_ *Creature, outfit enums.Outfit) {
	c.record("outfit", position.Position{}, uint32(outfit.LookType))
}

func (c *mapBroadcastClient) SendCreatureEmblem(_ *Creature, at position.Position, stack uint32) {
	c.record("emblem", at, stack)
}

func (c *mapBroadcastClient) SendAddTileItem(_ *Tile, at position.Position, stack uint32, _ *Item) {
	c.record("item added", at, stack)
}

func (c *mapBroadcastClient) SendUpdateTileItem(_ *Tile, at position.Position, stack uint32, _ *Item) {
	c.record("item updated", at, stack)
}

func (c *mapBroadcastClient) SendRemoveTileItem(_ *Tile, at position.Position, stack uint32) {
	c.record("item removed", at, stack)
}

func mapBroadcastObserver(g *Game, tile *Tile, owner GameClient, viewers ...GameClient) *Player {
	p := &Player{client: owner}
	p.g, p.tile, p.player = g, tile, p
	for _, client := range viewers {
		p.cast.viewers = append(p.cast.viewers, &castViewer{owner: p, client: client})
	}
	return p
}

func TestMapBroadcastImpactDelivery(t *testing.T) {
	at, effect := pos(100, 100, 7), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE)
	for _, tc := range []struct {
		name    string
		noOwner bool
		viewers int
		want    []string
	}{
		{name: "owner only", want: []string{"owner"}},
		{name: "one viewer", viewers: 1, want: []string{"owner", "viewer 1"}},
		{name: "ordered viewers", viewers: 3, want: []string{"owner", "viewer 1", "viewer 2", "viewer 3"}},
		{name: "absent owner", noOwner: true, viewers: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := worldBenchGame()
			var got []mapBroadcastEvent
			var owner GameClient
			if !tc.noOwner {
				owner = &mapBroadcastClient{name: "owner", log: &got}
			}
			viewers := make([]GameClient, tc.viewers)
			for i := range viewers {
				viewers[i] = &mapBroadcastClient{name: fmt.Sprintf("viewer %d", i+1), log: &got}
			}
			p := mapBroadcastObserver(g, &Tile{pos: at}, owner, viewers...)
			far := mapBroadcastObserver(g, &Tile{pos: pos(130, 100, 7)}, &mapBroadcastClient{name: "out of view", log: &got})
			removed := mapBroadcastObserver(g, &Tile{pos: at}, &mapBroadcastClient{name: "removed", log: &got})
			removed.removed = true
			g.combatImpact(nil, at, effect, []*Creature{&far.Creature, &p.Creature, &removed.Creature})
			var want []mapBroadcastEvent
			for _, name := range tc.want {
				want = append(want, mapBroadcastEvent{name, "impact", at, uint32(effect)})
			}
			if !slices.Equal(got, want) {
				t.Fatalf("impact delivery = %v, want %v", got, want)
			}
		})
	}
}

func TestMapBroadcastStaging(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare error
		outcome persist.WorldSaveOutcome
	}{
		{name: "commit", outcome: persist.WorldSaveCommitted},
		{name: "rollback", prepare: errors.New("abort cast updates"), outcome: persist.WorldSaveRolledBack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := worldBenchGame()
			at, far := pos(100, 100, 7), pos(130, 100, 7)
			observerTile := &Tile{pos: at}
			farTile := &Tile{pos: far}
			targetTile := worldBenchTile(g, pos(101, 100, 7))
			later := worldBenchTile(g, pos(102, 100, 7))
			var got []mapBroadcastEvent
			old := &mapBroadcastClient{name: "old client", log: &got}
			incoming := &mapBroadcastClient{name: "new owner", log: &got}
			viewer := &mapBroadcastClient{name: "new viewer", log: &got}

			p := mapBroadcastObserver(g, observerTile, old, old)
			p.group = &datapack.Group{Flags: 1 << enums.PlayerFlag_CanSenseInvisibility}
			g.leafAdd(&p.Creature, at)
			entering := mapBroadcastObserver(g, farTile, nil)
			leaving := mapBroadcastObserver(g, observerTile, old, old)
			removed := mapBroadcastObserver(g, observerTile, old, old)
			detached := mapBroadcastObserver(g, observerTile, old, old)
			target := &Creature{g: g, baseSpeed: 220}
			targetTile.addCreature(target)
			effect := uint8(enums.MAGIC_EFFECT_WRAPS_BLUE)

			outcome, err := g.durable(func(*stage) (persist.TransferBatch, error) {
				g.combatImpact(nil, at, effect, []*Creature{
					&p.Creature, &entering.Creature, &leaving.Creature, &removed.Creature, &detached.Creature,
				})
				target.changeConditionSpeed(20)
				g.internalCreatureChangeOutfit(target, enums.Outfit{LookType: 110}, true)
				p.sendCreatureChangeVisible(target, visibleAppear)
				p.sendCreatureEmblem(target)
				if len(got) != 0 {
					t.Fatalf("delivered before commit: %v", got)
				}
				p.client = incoming
				p.cast.viewers = []*castViewer{{owner: p, client: viewer}}
				entering.client = viewer
				entering.tile = observerTile
				leaving.tile = farTile
				removed.removed = true
				detached.client = nil
				target.varSpeed = 60
				target.currentOutfit.LookType = 130
				target.tile = later
				return persist.TransferBatch{}, tc.prepare
			})
			if outcome != tc.outcome || err != tc.prepare {
				t.Fatalf("durable outcome = %v, %v, want %v, %v", outcome, err, tc.outcome, tc.prepare)
			}
			var want []mapBroadcastEvent
			if tc.outcome == persist.WorldSaveCommitted {
				want = []mapBroadcastEvent{
					{"new owner", "impact", at, uint32(effect)},
					{"new viewer", "impact", at, uint32(effect)},
					{"new viewer", "impact", at, uint32(effect)},
					{"new owner", "speed", position.Position{}, 280},
					{"new viewer", "speed", position.Position{}, 280},
					{"new owner", "outfit", position.Position{}, 110},
					{"new viewer", "outfit", position.Position{}, 110},
					{"new owner", "outfit", position.Position{}, 130},
					{"new viewer", "outfit", position.Position{}, 130},
					{"new owner", "emblem", later.pos, 1},
					{"new viewer", "emblem", later.pos, 1},
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("staged delivery = %v, want %v", got, want)
			}
		})
	}
}

func TestMapBroadcastTileStaging(t *testing.T) {
	g := NewGame(loadItemXMLFixture(t, ""), nil)
	at, later := pos(100, 100, 7), pos(101, 100, 7)
	tile := worldBenchTile(g, at)
	var got []mapBroadcastEvent
	p := mapBroadcastObserver(g, tile, &mapBroadcastClient{name: "owner", log: &got})
	tile.addCreature(&p.Creature)
	g.leafAdd(&p.Creature, at)

	added := mustItem(t, g, 2597, 1)
	removed := mustItem(t, g, 2598, 1)
	tile.addItem(removed, true)
	outcome, err := g.durable(func(*stage) (persist.TransferBatch, error) {
		if !g.addThing(nil, cyl{t: tile}, int32(SLOT_WHEREEVER), added) {
			t.Fatal("could not add the item")
		}
		g.sendUpdateTileItem(tile, removed, removed, removed.Type())
		g.removeThing(cyl{t: tile}, removed, 1)
		if len(got) != 0 {
			t.Fatalf("delivered before commit: %v", got)
		}
		tile.addCreature(&Creature{})
		tile.pos = later
		return persist.TransferBatch{}, nil
	})
	if outcome != persist.WorldSaveCommitted || err != nil {
		t.Fatalf("durable outcome = %v, %v", outcome, err)
	}
	want := []mapBroadcastEvent{
		{"owner", "item added", at, 3},
		{"owner", "item updated", later, 3},
		{"owner", "item removed", later, 3},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("staged tile delivery = %v, want %v", got, want)
	}
}

type mapBroadcastCounter struct {
	GameClient
	effects int
	speeds  int
}

func (c *mapBroadcastCounter) SendMagicEffect(position.Position, uint8) { c.effects++ }

func (c *mapBroadcastCounter) SendChangeSpeed(*Creature, uint32) { c.speeds++ }

func mapBroadcastObservers(g *Game, at position.Position, count int, client GameClient) []*Creature {
	tile := &Tile{pos: at}
	spectators := make([]*Creature, count)
	for i := range spectators {
		p := mapBroadcastObserver(g, tile, client, client)
		spectators[i] = &p.Creature
	}
	return spectators
}

func TestMapBroadcastAllocations(t *testing.T) {
	type broadcast struct {
		game       *Game
		at         position.Position
		spectators []*Creature
		target     *Creature
	}
	tests := []struct {
		name      string
		prepare   func(*broadcast)
		send      func(*broadcast)
		delivered func(*mapBroadcastCounter) int
	}{
		{
			name: "impact",
			send: func(b *broadcast) {
				b.game.combatImpact(nil, b.at, uint8(enums.MAGIC_EFFECT_WRAPS_BLUE), b.spectators)
			},
			delivered: func(c *mapBroadcastCounter) int { return c.effects },
		},
		{
			name: "speed",
			prepare: func(b *broadcast) {
				for _, spectator := range b.spectators {
					b.game.leafAdd(spectator, b.at)
				}
				b.target = &Creature{g: b.game, tile: &Tile{pos: b.at}, baseSpeed: 220}
			},
			send:      func(b *broadcast) { b.target.changeConditionSpeed(0) },
			delivered: func(c *mapBroadcastCounter) int { return c.speeds },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &mapBroadcastCounter{}
			b := broadcast{game: worldBenchGame(), at: pos(100, 100, 7)}
			b.spectators = mapBroadcastObservers(b.game, b.at, 10, client)
			if tt.prepare != nil {
				tt.prepare(&b)
			}
			const runs = 100
			if got := testing.AllocsPerRun(runs, func() { tt.send(&b) }); got != 0 {
				t.Errorf("allocations per broadcast = %v, want 0", got)
			}
			if got, want := tt.delivered(client), 2*len(b.spectators)*(runs+1); got != want {
				t.Errorf("sent %d broadcasts, want %d", got, want)
			}
		})
	}
}

func BenchmarkCombatImpactCast(b *testing.B) {
	for _, count := range []int{1, 10, 100, 300} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			g, client := worldBenchGame(), &mapBroadcastCounter{}
			at, effect := pos(100, 100, 7), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE)
			spectators := mapBroadcastObservers(g, at, count, client)
			g.combatImpact(nil, at, effect, spectators)
			client.effects = 0
			b.ReportAllocs()
			for b.Loop() {
				g.combatImpact(nil, at, effect, spectators)
			}
			if want := 2 * count * b.N; client.effects != want {
				b.Fatalf("sent %d impacts, want %d", client.effects, want)
			}
		})
	}
}
