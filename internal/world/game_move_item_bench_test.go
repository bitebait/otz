// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/items"
)

func BenchmarkPlayerMoveItemAntiPush(b *testing.B) {
	for _, tc := range []struct{ name, config string }{
		{"off", "antiPushDelay = 0"},
		{"on", "antiPushDelay = 500"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			g := newAntiPushGame(b)
			g.Config = testConfig(b, tc.config)
			a, z := newTile(pos(110, 105, 7), true, nil), newTile(pos(111, 105, 7), true, nil)
			ground := find(b, g, "walkable ground", func(it *items.ItemType) bool {
				return it.IsGroundTile() && !it.BlockSolid
			})
			for _, tile := range []*Tile{a, z} {
				tile.InternalAddItem(g.CreateItem(ground, 1))
				g.setTile(tile.pos.X, tile.pos.Y, tile.pos.Z, tile)
			}
			p := &Player{Creature: Creature{id: 1, tile: a, g: g}}
			p.Creature.player = p
			g.creatures[p.id] = &p.Creature
			item := g.CreateItem(bootsID, 1)
			a.InternalAddItem(item)
			now := clockAt(g, 10000)
			from, to := a.pos, z.pos
			b.ReportAllocs()
			for b.Loop() {
				if !g.playerMoveItem(p.id, from, bootsSpr, 1, to, 1) || item.Position() != to {
					b.Fatal("could not move the benchmark item")
				}
				from, to = to, from
				*now += 500
			}
		})
	}
}
