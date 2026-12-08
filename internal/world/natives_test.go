// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestScriptItemLookupAndProperties(t *testing.T) {
	e := stateScenario(t, "", time.Unix(0, 0))
	wall := find(t, e.s.g, "parede", func(it *items.ItemType) bool { return !it.IsGroundTile() && it.BlockSolid })
	e.s.must(func() {
		g, alice := e.s.g, e.s.pl("Alice")
		tile := g.Map.TileAt(pos(111, 105, 7))
		tile.InternalAddItem(mustItem(t, g, wall, 1))
		if tile.ground.HasProperty(BLOCKSOLID) || !g.ItemHasProperty(tile.ground, BLOCKSOLID) {
			t.Error("hasItemProperty on the ground should consult the whole stack")
		}
		stack := mustItem(t, g, 2148, 7)
		bag := giveBackpackWithItems(t, g, alice, stack)
		if alice.SlotItem(uint32(SLOT_BACKPACK)) != bag ||
			g.FindItemOfType(alice, 2148, false, -1) != nil ||
			g.FindItemOfType(alice, 2148, true, 6) != nil ||
			g.FindItemOfType(alice, 2148, true, 7) != stack {
			t.Error("backpack search ignored depth, slot or subtype")
		}
		stack.SetActionID(1234)
		if stack.ActionID() != 1234 {
			t.Error("Action ID unrecorded")
		}
		stack.ResetActionID()
		if stack.ActionID() != 0 {
			t.Error("Action ID not removed")
		}
	})
}

func TestPlayerAttributeTutorialNotification(t *testing.T) {
	s, clients := combatScenario(t, "", cfx{"Alice", pos(108, 105, 7), 4}, cfx{"Bob", pos(109, 105, 7), 4})
	s.must(func() {
		alice := s.pl("Alice")
		alice.direction = position.EAST
		aliceMark, bobMark := mark(clients["Alice"]), mark(clients["Bob"])

		if !s.g.TalkFunction("thingProporties", &alice.Creature, "/attr", "tutorial 498 fyi instrução") {
			t.Fatal("/attr should consume speech")
		}
		wantEvents(t, "tutorial uint8 and the next action on the target",
			only(since(clients["Bob"], bobMark), "tutorial:", "fyi:"),
			[]string{"tutorial:242", "fyi:instrução"})
		wantEvents(t, "no tutorial for the creature that used /attr",
			only(since(clients["Alice"], aliceMark), "tutorial:"), nil)
	})
}
