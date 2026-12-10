// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

type creatureStackClient struct {
	fakeClient
	record func(*Creature, uint32)
}

func (c *creatureStackClient) SendMoveCreature(cr *Creature, _ *Tile, _ position.Position, _ uint32, _ *Tile, _ position.Position, stack uint32, _ bool) {
	c.record(cr, stack)
}

func (c *creatureStackClient) SendRemoveCreature(cr *Creature, _ position.Position, stack uint32) {
	c.record(cr, stack)
}

func addCreatureStackObserver(g *Game, tile *Tile, client *creatureStackClient) {
	p := &Player{client: client}
	p.g, p.player = g, p
	tile.addCreature(&p.Creature)
	g.leafAdd(&p.Creature, tile.pos)
}

func TestCreatureStackPositionsSurviveNestedNotifications(t *testing.T) {
	for _, tc := range []struct {
		name        string
		removeOuter bool
	}{
		{name: "move during removal", removeOuter: true},
		{name: "remove during movement"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := worldBenchGame()
			outerFrom := worldBenchTile(g, pos(100, 100, 7))
			outerTo := worldBenchTile(g, pos(101, 100, 7))
			innerFrom := worldBenchTile(g, pos(100, 101, 7))
			innerTo := worldBenchTile(g, pos(101, 101, 7))
			observers := worldBenchTile(g, pos(102, 100, 7))
			worldBenchMonster(t, g, innerFrom.pos)
			outer := worldBenchMonster(t, g, outerFrom.pos)
			inner := &Creature{}
			g.initCreature(inner, "Inner")
			if !g.internalPlaceCreature(inner, innerFrom.pos, true) {
				t.Fatal("could not place the nested creature behind another stack entry")
			}

			type notification struct {
				observer int
				target   *Creature
				stack    uint32
			}
			var got []notification
			for i := range 2 {
				addCreatureStackObserver(g, observers, &creatureStackClient{record: func(cr *Creature, stack uint32) {
					got = append(got, notification{i, cr, stack})
					if i == 0 && cr == outer {
						if tc.removeOuter {
							g.moveCreatureTile(nil, inner, innerFrom, innerTo, false)
						} else if !g.removePlacedCreature(inner) {
							t.Error("nested removal failed")
						}
					}
				}})
			}
			if tc.removeOuter {
				if !g.removePlacedCreature(outer) {
					t.Fatal("outer removal failed")
				}
			} else {
				g.moveCreatureTile(nil, outer, outerFrom, outerTo, false)
			}
			want := []notification{{0, outer, 1}, {0, inner, 2}, {1, inner, 2}, {1, outer, 1}}
			if !slices.Equal(got, want) {
				t.Fatalf("notifications = %v, want %v", got, want)
			}
		})
	}
}

func BenchmarkCreatureMovementStack(b *testing.B) {
	for _, count := range []int{4, 300} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			g := worldBenchGame()
			from := worldBenchTile(g, pos(100, 100, 7))
			to := worldBenchTile(g, pos(101, 100, 7))
			observers := worldBenchTile(g, pos(102, 100, 7))
			mover := worldBenchMonster(b, g, from.pos)
			var moves int
			client := &creatureStackClient{record: func(*Creature, uint32) { moves++ }}
			for range count {
				addCreatureStackObserver(g, observers, client)
			}
			b.ReportAllocs()
			for b.Loop() {
				g.moveCreatureTile(nil, mover, from, to, false)
				from, to = to, from
			}
			if want := count * b.N; moves != want {
				b.Fatalf("sent %d moves, want %d", moves, want)
			}
		})
	}
}
