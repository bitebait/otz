// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestTileFlags(t *testing.T) {
	g, _ := newTestGame(t)
	g.Items = g.Items.Clone()
	id := pick(t, g)
	field := find(t, g, "magic field above the ground", func(it *items.ItemType) bool {
		return it.IsMagicField() && !it.IsGroundTile()
	})
	trash := find(t, g, "trash holder above the ground", func(it *items.ItemType) bool {
		return it.IsTrashHolder() && !it.IsGroundTile()
	})
	tile := newTile(pos(1, 1, 7), true, nil)
	for _, tc := range []struct {
		first, second uint16
		flag          TileFlags
	}{
		{id.teleport, id.teleport, TILESTATE_TELEPORT},
		{field, field, TILESTATE_MAGICFIELD},
		{id.mailbox, id.mailbox, TILESTATE_MAILBOX},
		{id.trash, trash, TILESTATE_TRASHHOLDER},
		{id.bed, id.bed, TILESTATE_BED},
		{id.depot, id.depot, TILESTATE_DEPOT},
	} {
		first, second := mustItem(t, g, tc.first, 0), mustItem(t, g, tc.second, 0)
		tile.InternalAddItem(first)
		tile.InternalAddItem(second)
		tile.removeItem(first)
		if !tile.HasFlag(tc.flag) || tile.redirectItem(second.kind) != second {
			t.Errorf("remaining item %d lost the flag", second.ID)
		}
		tile.removeItem(second)
		if tile.HasFlag(tc.flag) {
			t.Errorf("%d item removed left flag", second.ID)
		}
	}

	g.Items.Get(int32(id.ground)).FloorChange = [items.ChangeLast]bool{items.ChangeNorth: true}
	for _, direction := range []int{items.ChangeNorth, items.ChangeSouth} {
		g.Items.Get(int32(id.plain)).FloorChange = [items.ChangeLast]bool{}
		g.Items.Get(int32(id.plain)).FloorChange[direction] = true
		ground, other := mustItem(t, g, id.ground, 0), mustItem(t, g, id.plain, 0)
		tile.InternalAddItem(ground)
		tile.InternalAddItem(other)
		if !tile.floorChange(items.ChangeNorth) || tile.floorChange(items.ChangeSouth) {
			t.Fatal("the ground should set the initial direction")
		}
		tile.removeItem(ground)
		if !tile.floorChange(direction) || (direction == items.ChangeSouth && tile.floorChange(items.ChangeNorth)) {
			t.Errorf("%d direction of the remaining item was not applied", direction)
		}
		tile.removeItem(other)
		if tile.Flags()&TILESTATE_FLOORCHANGE != 0 {
			t.Error("last floor change item left a flag")
		}
	}
}

func TestTileRedirectSelection(t *testing.T) {
	g, _ := newTestGame(t)
	groundID := pick(t, g).ground
	for _, tc := range []struct {
		name string
		kind itemKind
		flag TileFlags
	}{
		{"trash holder", kindTrashHolder, TILESTATE_TRASHHOLDER},
		{"mailbox", kindMailbox, TILESTATE_MAILBOX},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tile := newTile(pos(100, 100, 7), true, nil)
			if tile.HasFlag(tc.flag) || tile.redirectItem(tc.kind) != nil {
				t.Fatal("Redirector present in empty tile")
			}
			ground := g.newItem(groundID, 0, tc.kind)
			first, second := g.newItem(2376, 0, tc.kind), g.newItem(2376, 0, tc.kind)
			for _, it := range []*Item{first, second, ground} {
				tile.InternalAddItem(it)
			}
			if !tile.HasFlag(tc.flag) || tile.redirectItem(tc.kind) != ground {
				t.Fatal("the ground redirector takes precedence")
			}
			tile.removeItem(ground)
			if !tile.HasFlag(tc.flag) || tile.redirectItem(tc.kind) != first {
				t.Fatal("without the floor, the flag must remain and the search must choose the oldest bass item")
			}
			tile.removeItem(first)
			if !tile.HasFlag(tc.flag) || tile.redirectItem(tc.kind) != second {
				t.Fatal("the second item should continue redirecting")
			}
			tile.removeItem(second)
			if tile.HasFlag(tc.flag) || tile.redirectItem(tc.kind) != nil {
				t.Fatal("the last redirector has been removed")
			}
		})
	}
}

func TestTileRedirectControl(t *testing.T) {
	from, at, exit := pos(111, 105, 7), pos(111, 106, 7), pos(110, 106, 7)
	for _, tc := range []struct {
		name       string
		redirect   itemKind
		wantTile   position.Position
		wantEvents []string
	}{
		{name: "plain", wantTile: at},
		{name: "teleport", redirect: kindTeleport, wantTile: exit, wantEvents: teleportEffects([]position.Position{at, exit})},
		{name: "trashholder", redirect: kindTrashHolder, wantEvents: []string{"effect:1@111,106,7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, alice, client := s.g, s.pl("Alice"), clients["Alice"]
				clockAt(g, 10000)
				incoming := placeItem(t, g, from, bootsID)
				switch tc.redirect {
				case kindTeleport:
					placeItem(t, g, at, s.ids.teleport).ext.dest = exit
				case kindTrashHolder:
					tile := g.Map.TileAt(at)
					holder := mustItem(t, g, 493, 1)
					if !g.addThing(nil, cyl{t: tile}, indexWhereever, holder) || tile.redirectItem(kindTrashHolder) != holder {
						t.Fatal("Trash preparation in the tile failed")
					}
				}
				mark := len(client.events())
				g.PlayerMoveThing(alice.id, from, bootsSpr, 1, at, 1)
				if tc.redirect == kindTrashHolder {
					if !incoming.IsRemoved() {
						t.Error("the trash on the map did not discard the item")
					}
				} else if incoming.tile != g.Map.TileAt(tc.wantTile) {
					t.Errorf("item did not reach the Tile %v", tc.wantTile)
				}
				wantEvents(t, "effects on the tile", only(since(client, mark), "effect:", "cancel:"), tc.wantEvents)
			})
		})
	}
}
