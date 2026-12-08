// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"encoding/json"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestDatapackSkinningAndFluidsApplyItemChanges860(t *testing.T) {
	const (
		bag, bagSlot, window = 1988, int(world.SLOT_BACKPACK), 3
		cask                 = 1776 // Lemonade's original source in items.xml.
	)
	skinning := []struct {
		tool, corpse, reward uint16
		slot                 int
	}{
		{5908, 2830, 5878, int(world.SLOT_LEFT)},
		{5942, 2916, 5906, int(world.SLOT_RIGHT)},
	}
	vessels := []struct {
		id     uint16
		fluid  bool
		dx, dy int32
	}{
		{1775, true, -1, -1},
		{2005, true, 0, -1},
		{2006, false, 1, -1}, // The original OTB supplies no vial subtype.
		{2007, false, 1, 0},  // The blue bottle also has no OTB subtype.
		{2008, true, 1, 1},
		{2009, true, 0, 1},
		{2011, true, -1, 1},
	}
	alice := levelEightKnight
	alice.items = [][3]int{{bagSlot, bag, 1}}
	for _, tc := range skinning {
		alice.items = append(alice.items, [3]int{tc.slot, int(tc.tool), 1})
	}
	var target position.Position
	tiles := make([]position.Position, len(vessels))
	extra := make([][2]int32, len(vessels))
	for i, tc := range vessels {
		extra[i] = [2]int32{tc.dx, tc.dy}
	}
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(alice, levelEightKnight, extra, func(s *Server, x, y, z int32) {
			g := s.Game
			target = gameTestPosition(x-1, y, z)
			tile := g.Map.TileAt(target)
			tile.InternalAddItem(g.CreateItem(cask, 1))
			for _, tc := range skinning {
				tile.InternalAddItem(g.CreateItem(tc.corpse, 1))
			}
			for i, tc := range vessels {
				tiles[i] = gameTestPosition(x+tc.dx, y+tc.dy, z)
				g.Map.TileAt(tiles[i]).InternalAddItem(g.CreateItem(tc.id, 0))
			}
		}),
	})
	c := w.clients["Alice"]
	sprite := func(id uint16) uint16 { return gameTestItemSprite(w.gameSessionFixture, int32(id)) }
	w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(testclient.InventoryPos(bagSlot), sprite(bag), 0, window)
	}, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window && e.Container != nil })

	var observed []script.AuditCall
	var draws int
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "actions" {
				observed = append(observed, call)
			}
		})
		L := w.s.Scripts.Actions.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			if L.GetTop() != 2 || L.Get(1) != lua.LNumber(1) || L.Get(2) != lua.LNumber(100000) {
				L.RaiseError("unexpected skinning RNG range")
				return 0
			}
			draws++
			L.Push(lua.LNumber(25000)) // Last value that still gives the reward.
			return 1
		}))
	})

	use := func(index, line int, file string, id uint16, from position.Position, fromStack int8, toID uint16, effect func(testclient.Event) bool) []testclient.Event {
		t.Helper()
		t.Logf("No. XML %d, item %d", index, id)
		toStack, ok := c.V.FindItem(target, sprite(toID))
		if !ok {
			t.Fatalf("node %d: target %d absent in %v", index, toID, target)
		}
		w.advance(1000) // World clock in ms, past the previous use cooldown.
		history := w.sendAndObserveGameAction(c, func() error {
			return c.UseItemEx(from, sprite(id), fromStack, target, sprite(toID), toStack)
		}, effect)["Alice"]

		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		want := script.AuditRegistration{
			Mechanism:  "actions",
			Selector:   script.AuditSelector{Kind: "itemid", ID: int32(id)},
			XMLFile:    "data/actions/actions.xml",
			XMLLine:    line,
			XMLIndex:   index,
			ScriptFile: "data/actions/scripts/" + file,
			Callback:   "onUse",
			Mode:       script.AuditScript,
		}
		if len(calls) != 2 || calls[0].Phase != script.AuditEnter || calls[1].Phase != script.AuditExit ||
			calls[0].ID == 0 || calls[0].ID != calls[1].ID ||
			calls[0].Registration != want || calls[1].Registration != want ||
			calls[0].Error != "" || calls[1].Error != "" || calls[1].Result != true {
			t.Fatalf("node %d: expected Enter/Exit without error of %+v, received %+v", index, want, calls)
		}
		for _, call := range calls {
			data, err := json.Marshal(call)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Script call: %s", data)
		}
		return history
	}

	for i, tc := range skinning {
		if it := c.V.Inventory[tc.slot]; it == nil || it.ClientID != sprite(tc.tool) {
			t.Fatalf("tool %d missing on slot %d", tc.tool, tc.slot)
		}
		stack, ok := c.V.FindItem(target, sprite(tc.corpse))
		if !ok {
			t.Fatalf("body %d absent in %v", tc.corpse, target)
		}
		history := use(23, 31, "tools/skinning.lua", tc.tool, testclient.InventoryPos(tc.slot), 0, tc.corpse,
			matchesTileItemEvent(0x6B, target, int(stack), sprite(tc.corpse+1)))
		if firstMatchingGameEvent(history, func(e testclient.Event) bool {
			return e.Op == 0x83 && e.Pos == target && e.Value == uint32(enums.MAGIC_EFFECT_WRAPS_GREEN)
		}) < 0 || firstMatchingGameEvent(history, func(e testclient.Event) bool {
			return (e.Op == 0x78 || (e.Op == 0x70 && e.CID == window)) &&
				e.Item != nil && e.Item.ClientID == sprite(tc.reward) && e.Item.Count == 1
		}) < 0 {
			t.Fatalf("%d tool: green effect or reward %d missing in yarn\n%s", tc.tool, tc.reward, formatGameEventHistory(history))
		}
		var got int
		w.onQueue(func(*world.Game) { got = draws })
		if got != i+1 {
			t.Fatalf("tool %d: %d accumulated rolls, expected %d", tc.tool, got, i+1)
		}
	}

	if got := w.s.Items.Get(cask).FluidSource; got != enums.FLUID_LEMONADE {
		t.Fatalf("cask %d has source %d, expected lemonade", cask, got)
	}
	for i, tc := range vessels {
		at := tiles[i]
		stack, ok := c.V.FindItem(at, sprite(tc.id))
		if !ok {
			t.Fatalf("container %d absent in %v", tc.id, at)
		}
		if before := c.V.Tiles[at][stack].Item; before.HasCount != tc.fluid || before.Count != 0 {
			t.Fatalf("item %d should start empty: %+v", tc.id, before)
		}
		use(24+i, 34+i, "liquids/containers.lua", tc.id, at, stack, cask, func(e testclient.Event) bool {
			return e.Op == 0x6B && e.Pos == at && e.Stack == int(stack) &&
				e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(tc.id)
		})
		after := c.V.Tiles[at][stack].Item
		want := uint8(0)
		if tc.fluid {
			want = uint8(enums.CLIENTFLUID_YELLOW)
		}
		if after == nil || after.HasCount != tc.fluid || after.Count != want {
			t.Fatalf("item %d after filling: %+v, expected HasCount=%t Count=%d", tc.id, after, tc.fluid, want)
		}
	}
}
