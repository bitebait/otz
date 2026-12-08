// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestDatapackToolsHandleTargetsAndTileChanges860(t *testing.T) {
	const bag, bagSlot, window = 1988, int(world.SLOT_BACKPACK), 3
	cases := []struct {
		index, line         int
		tool, before, after uint16
		file                string
		dx, dy              int32
	}{
		{13, 21, 2420, 2782, 2781, "machete", -1, -1},
		{14, 22, 2442, 2782, 2781, "machete", 0, -1},
		{18, 26, 2554, 468, 469, "shovel", 1, -1},
		{19, 27, 5710, 468, 469, "shovel", -1, 0},
		{20, 28, 2120, 384, 0, "rope", 0, 1},
		{21, 29, 7731, 384, 0, "rope", 0, 1},
		{22, 30, 2553, 7200, 7236, "pick", 1, 0},
	}
	alice := levelEightKnight
	alice.items = [][3]int{{bagSlot, bag, 1}}
	var start, landing position.Position
	targets := make([]position.Position, len(cases))
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			g := s.Game
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
				if z <= 0 || z >= 15 || !clean(x, y, z) {
					return false
				}
				for _, tc := range cases {
					if !clean(x+tc.dx, y+tc.dy, z) {
						return false
					}
				}
				return (g.Map.GetTile(x, y+2, z-1) == nil || clean(x, y+2, z-1)) &&
					(g.Map.GetTile(x+1, y, z+1) == nil || clean(x+1, y, z+1))
			})
			if !ok {
				return nil
			}
			start = gameTestPosition(x, y, z)
			landing = gameTestPosition(x, y+2, z-1)
			// Rope needs ground at the exit, and the pick checks the ground under the ice.
			for _, pos := range []position.Position{landing, gameTestPosition(x+1, y, z+1)} {
				if g.Map.TileAt(pos) == nil {
					if err := g.LoadTile(pos, 0, 0, []otbm.ItemData{{ID: 103}}); err != nil {
						t.Errorf("floor at %v: %v", pos, err)
						return nil
					}
				}
			}
			for i, tc := range cases {
				targets[i] = gameTestPosition(x+tc.dx, y+tc.dy, z)
				tile := g.Map.TileAt(targets[i])
				if tc.file == "machete" {
					tile.InternalAddItem(g.CreateItem(tc.before, 1))
				} else if ground := g.TransformItem(tile.Ground(), tc.before, -1); ground == nil || ground.ID != tc.before {
					t.Errorf("Node %d: could not mount floor %d", tc.index, tc.before)
					return nil
				}
			}
			alice.pos = start
			return []gameTestCharacter{alice}
		},
		seed: func(t *testing.T, db *sql.DB) {
			for i, tc := range cases {
				// The fixture seeds Alice's backpack with storage ID 101.
				if _, err := db.Exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,?,101,?,1,X'')`, 200+i, tc.tool); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	c := w.clients["Alice"]
	pid := c.V.Self
	sprite := func(id uint16) uint16 { return gameTestItemSprite(w.gameSessionFixture, int32(id)) }
	w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(testclient.InventoryPos(bagSlot), sprite(bag), 0, window)
	}, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window && e.Container != nil })

	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "actions" {
				observed = append(observed, call)
			}
		})
	})
	for i, tc := range cases {
		t.Logf("No. XML %d, tool %d", tc.index, tc.tool)
		if c.V.Pos != start {
			// Return Alice to the use position before the next 0x83 packet.
			var rv enums.ReturnValue
			w.onQueue(func(g *world.Game) { rv = g.TeleportThing(&g.PlayerByID(pid).Creature, nil, start, false, true) })
			if rv != enums.RET_NOERROR {
				t.Fatalf("Return to initial position: %v", rv)
			}
			w.settle()
			if c.V.Pos != start {
				t.Fatalf("position after return: %v, expected %v", c.V.Pos, start)
			}
		}
		w.advance(1000) // World clock in ms, past the previous use cooldown.
		toolSprite := sprite(tc.tool)
		backpack := c.V.Containers[window]
		if backpack == nil {
			t.Fatalf("knot %d: closed backpack window", tc.index)
		}
		toolSlot := -1
		for j, it := range backpack.Items {
			if it.ClientID == toolSprite {
				toolSlot = j
				break
			}
		}
		at, before := targets[i], sprite(tc.before)
		stack, found := c.V.FindItem(at, before)
		if toolSlot == -1 || !found {
			t.Fatalf("Node %d: tool %d or target %d in %v not visible", tc.index, tc.tool, tc.before, at)
		}
		history := w.sendAndObserveGameAction(c, func() error {
			return c.UseItemEx(testclient.ContainerPos(window, toolSlot), toolSprite, int8(toolSlot), at, before, stack)
		}, func(e testclient.Event) bool {
			if tc.file == "rope" {
				return e.Op == 0x64 && e.Pos == landing
			}
			if e.Pos != at {
				return false
			}
			after := sprite(tc.after)
			switch e.Op {
			case 0x69:
				for _, thing := range e.Things {
					if thing.Item != nil && thing.Item.ClientID == after {
						return true
					}
				}
			case 0x6A, 0x6B:
				return e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == after
			}
			return false
		})
		if tc.file != "rope" {
			if _, found := c.V.FindItem(at, before); found {
				t.Fatalf("node %d: item %d still visible in %v", tc.index, tc.before, at)
			}
		}
		if tc.file == "pick" && firstMatchingGameEvent(history["Alice"], func(e testclient.Event) bool {
			return e.Op == 0x83 && e.Pos == at && e.Value == uint32(enums.MAGIC_EFFECT_BLOCKHIT)
		}) < 0 {
			t.Fatalf("node %d: missing ice impact\n%s", tc.index, formatGameEventHistory(history["Alice"]))
		}

		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		want := script.AuditRegistration{
			Mechanism:  "actions",
			Selector:   script.AuditSelector{Kind: "itemid", ID: int32(tc.tool)},
			XMLFile:    "data/actions/actions.xml",
			XMLLine:    tc.line,
			XMLIndex:   tc.index,
			ScriptFile: "data/actions/scripts/tools/" + tc.file + ".lua",
			Callback:   "onUse",
			Mode:       script.AuditScript,
		}
		if len(calls) != 2 || calls[0].Phase != script.AuditEnter || calls[1].Phase != script.AuditExit ||
			calls[0].ID == 0 || calls[0].ID != calls[1].ID ||
			calls[0].Registration != want || calls[1].Registration != want ||
			calls[0].Error != "" || calls[1].Error != "" || calls[1].Result != true {
			t.Fatalf("node %d: expected a successful Enter/Exit pair for %+v, got %+v", tc.index, want, calls)
		}
		for _, call := range calls {
			data, err := json.Marshal(call)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Script call: %s", data)
		}
	}
}

func TestDatapackActionsTransformItemsAndSendFeedback860(t *testing.T) {
	const (
		fish     = 2667
		fishSlot = int(world.SLOT_LEFT)
		scythe   = 2550
		toolSlot = int(world.SLOT_RIGHT)
		ripe     = 2739
		cut      = 2737
		wheat    = 2694
		clock    = 1873
		clockOn  = 1874
	)

	alice := levelEightKnight
	alice.items = [][3]int{{fishSlot, fish, 2}, {toolSlot, scythe, 1}}
	var field, clockTile position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}, {0, -1}}, func(s *Server, x, y, z int32) {
			field, clockTile = gameTestPosition(x+1, y, z), gameTestPosition(x, y-1, z)
			s.Game.Map.TileAt(field).InternalAddItem(s.Game.CreateItem(ripe, 1))
			s.Game.Map.TileAt(clockTile).InternalAddItem(s.Game.CreateItem(clock, 1))
		}),
	})
	c := w.clients["Alice"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }

	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "actions" {
				observed = append(observed, call)
			}
		})
	})
	prove := func(index, line int, itemID int32, mode script.AuditMode, callback, file string) {
		t.Helper()
		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		want := script.AuditRegistration{
			Mechanism:  "actions",
			Selector:   script.AuditSelector{Kind: "itemid", ID: itemID},
			XMLFile:    "data/actions/actions.xml",
			XMLLine:    line,
			XMLIndex:   index,
			ScriptFile: file,
			Callback:   callback,
			Mode:       mode,
		}
		if len(calls) != 2 || calls[0].Phase != script.AuditEnter || calls[1].Phase != script.AuditExit ||
			calls[0].ID == 0 || calls[1].ID != calls[0].ID ||
			calls[0].Registration != want || calls[1].Registration != want ||
			calls[0].Error != "" || calls[1].Error != "" || calls[1].Result != true {
			t.Fatalf("Action XML %d (item %d): expected Enter/Exit without error of %+v, received %+v", index, itemID, want, calls)
		}
		for _, call := range calls {
			data, err := json.Marshal(call)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Script call: %s", data)
		}
	}

	if item := c.V.Inventory[fishSlot]; item == nil || item.ClientID != sprite(fish) || item.Count != 2 {
		t.Fatalf("Initial inventory without stack of two fish: %+v", item)
	}
	history := w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(testclient.InventoryPos(fishSlot), sprite(fish), 0, 0)
	}, matchesInventorySlotItem(fishSlot, sprite(fish), 1))
	if firstMatchingGameEvent(history["Alice"], func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == "Munch."
	}) < 0 {
		t.Fatalf("client did not receive the fish's speech\n%s", formatGameEventHistory(history["Alice"]))
	}
	prove(58, 70, fish, script.AuditScript, "onUse", "data/actions/scripts/foods/food.lua")

	w.advance(1000) // World clock in ms, past the original use cooldown.
	cropStack, ok := c.V.FindItem(field, sprite(ripe))
	if !ok {
		t.Fatal("mature wheat not visible in client")
	}
	w.sendAndObserveGameAction(c, func() error {
		return c.UseItemEx(testclient.InventoryPos(toolSlot), sprite(scythe), 0, field, sprite(ripe), cropStack)
	}, func(e testclient.Event) bool {
		return e.Op == 0x6A && e.Pos == field && e.Thing != nil && e.Thing.Item != nil &&
			e.Thing.Item.ClientID == sprite(wheat) && e.Thing.Item.Count == 1
	})
	if _, ok := c.V.FindItem(field, sprite(cut)); !ok {
		t.Fatal("wheat cut not visible after spooning")
	}
	if _, ok := c.V.FindItem(field, sprite(ripe)); ok {
		t.Fatal("mature wheat still visible after harvesting")
	}
	prove(15, 23, scythe, script.AuditScript, "onUse", "data/actions/scripts/tools/scythe.lua")

	w.advance(1000) // World clock in ms, past the original targeted use cooldown.
	clockStack, ok := c.V.FindItem(clockTile, sprite(clock))
	if !ok {
		t.Fatal("clock not visible in client")
	}
	w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(clockTile, sprite(clock), clockStack, 0)
	}, matchesTileItemEvent(0x6B, clockTile, int(clockStack), sprite(clockOn)))
	prove(142, 156, clock, script.AuditNative, "increaseItemId", "")
}

func observeDatapackScriptCalls(t *testing.T, s *Server) {
	if os.Getenv("TFS_AUD_GAME_OBSERVE") != "1" {
		return
	}
	if os.Getenv("TFS_AUD_GAME_REGISTRATIONS") == "1" {
		for _, reg := range s.Scripts.AuditRegistrations() {
			data, err := json.Marshal(reg)
			if err != nil {
				t.Errorf("Could not encode script registration: %v", err)
				continue
			}
			t.Logf("Script registration: %s", data)
		}
	}
	var mu sync.Mutex
	var calls []script.AuditCall
	s.Scripts.SetAuditObserver(func(call script.AuditCall) {
		mu.Lock()
		calls = append(calls, call)
		mu.Unlock()
	})
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, call := range calls {
			data, err := json.Marshal(call)
			if err != nil {
				t.Errorf("Could not encode script call: %v", err)
				continue
			}
			t.Logf("Script call: %s", data)
		}
	})
}

// Capture fixture console output when running the dynamic datapack audit.
func checkDatapackConsoleDiagnostics(t *testing.T, out *syncBuf) {
	if os.Getenv("TFS_AUD_GAME_CAPTURE") != "1" {
		return
	}
	bad := regexp.MustCompile(`(?i)not implemented|\[error\s*-.*interface\]|\bdebug\b|\bpanic(?:ked)?\b|(?:lua|script).*\berror\b`)
	t.Cleanup(func() {
		output := out.String()
		t.Logf("Fixture console output:\n%s", output)
		for _, line := range strings.Split(output, "\n") {
			if bad.MatchString(line) {
				t.Errorf("Unexpected console diagnostic: %s", line)
			}
		}
	})
}

func TestDatapackGemEnchantsAndFishingDispatch860(t *testing.T) {
	const (
		bag, bagSlot, window = 1988, int(world.SLOT_BACKPACK), 3
		sword                = 2383
		enchantScript        = "other/enchanting.lua"
		fishScript           = "tools/fishing.lua"
	)
	gemCases := []struct {
		raw, shrine, gem, weapon int32
		gemIndex                 int
	}{
		{2146, 7508, 7759, 7763, 9},
		{2147, 7504, 7760, 7744, 10},
		{2150, 7512, 7762, 7869, 12},
		{2149, 7516, 7761, 7854, 11},
	}
	fishCases := []struct {
		rod, bait, water, fish int32
	}{
		{2580, 3976, 4608, 2667},
		{10223, 8309, 4609, 10224},
	}
	shrineOffsets := [][2]int32{{-1, -1}, {0, -1}, {1, -1}, {1, 0}}
	waterOffsets := [][2]int32{{-1, 1}, {1, 1}}
	extra := [][2]int32{{0, 1}}
	extra = append(extra, shrineOffsets...)
	extra = append(extra, waterOffsets...)
	shrines := make([]position.Position, len(gemCases))
	waters := make([]position.Position, len(fishCases))
	var weapons position.Position
	alice := chatTestMage
	alice.mana = 1500
	alice.items = [][3]int{{bagSlot, bag, 1}}
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(alice, chatTestNovice, extra, func(s *Server, x, y, z int32) {
			g := s.Game
			weapons = gameTestPosition(x, y+1, z)
			for i, tc := range gemCases {
				d := shrineOffsets[i]
				shrines[i] = gameTestPosition(x+d[0], y+d[1], z)
				g.Map.TileAt(shrines[i]).InternalAddItem(g.CreateItem(uint16(tc.shrine), 1))
				g.Map.TileAt(weapons).InternalAddItem(g.CreateItem(sword, 1))
			}
			for i, tc := range fishCases {
				d := waterOffsets[i]
				waters[i] = gameTestPosition(x+d[0], y+d[1], z)
				ground := g.Map.TileAt(waters[i]).Ground()
				if it := g.TransformItem(ground, uint16(tc.water), -1); it == nil || it.ID != uint16(tc.water) {
					t.Errorf("could not mount water %d", tc.water)
				}
			}
		}),
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, "UPDATE players SET soul=100 WHERE id=11")
			sid := 200
			put := func(item int32, count int) {
				// The fixture seeds Alice's backpack with storage ID 101.
				if _, err := db.Exec(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,?,101,?,?,X'')`, sid, item, count); err != nil {
					t.Fatal(err)
				}
				sid++
			}
			for _, tc := range gemCases {
				put(tc.raw, 1)
			}
			for _, tc := range fishCases {
				put(tc.rod, 1)
				put(tc.bait, 2)
			}
		},
	})
	c := w.clients["Alice"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(testclient.InventoryPos(bagSlot), sprite(bag), 0, window)
	}, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window && e.Container != nil })

	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "actions" {
				observed = append(observed, call)
			}
		})
	})
	use := func(index, line int, file string, source, target int32, at, effectAt position.Position, effect enums.MagicEffect) ([]testclient.Event, int) {
		t.Helper()
		t.Logf("No. XML %d, item %d", index, source)
		w.advance(1000) // World clock in ms, past the previous use cooldown.
		bag := c.V.Containers[window]
		if bag == nil {
			t.Fatal("backpack window closed")
		}
		sourceSlot := -1
		for i, item := range bag.Items {
			if item.ClientID == sprite(source) {
				sourceSlot = i
				break
			}
		}
		stack, ok := c.V.FindItem(at, sprite(target))
		if !ok || sourceSlot == -1 {
			t.Fatalf("node %d: item of origin %d or target %d in %v not visible", index, source, target, at)
		}
		history := w.sendAndObserveGameAction(c, func() error {
			return c.UseItemEx(testclient.ContainerPos(window, sourceSlot), sprite(source), int8(sourceSlot), at, sprite(target), stack)
		}, func(e testclient.Event) bool {
			return e.Op == 0x83 && e.Pos == effectAt && e.Value == uint32(effect)
		})["Alice"]

		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		want := script.AuditRegistration{
			Mechanism:  "actions",
			Selector:   script.AuditSelector{Kind: "itemid", ID: source},
			XMLFile:    "data/actions/actions.xml",
			XMLLine:    line,
			XMLIndex:   index,
			ScriptFile: "data/actions/scripts/" + file,
			Callback:   "onUse",
			Mode:       script.AuditScript,
		}
		if len(calls) != 2 || calls[0].Phase != script.AuditEnter || calls[1].Phase != script.AuditExit ||
			calls[0].ID == 0 || calls[0].ID != calls[1].ID || calls[0].Registration != want || calls[1].Registration != want ||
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
		return history, sourceSlot
	}
	mustHave := func(history []testclient.Event, effect string, match func(testclient.Event) bool) {
		t.Helper()
		if firstMatchingGameEvent(history, match) < 0 {
			t.Fatalf("%s missing in yarn\n%s", effect, formatGameEventHistory(history))
		}
	}
	for i, tc := range gemCases {
		before := c.V.Stats
		history, slot := use(5+i, 11+i, enchantScript, tc.raw, tc.shrine, shrines[i], c.V.Pos, enums.MAGIC_EFFECT_HOLYDAMAGE)
		mustHave(history, "enchanted gem in backpack", func(e testclient.Event) bool {
			return e.Op == 0x71 && e.CID == window && e.Slot == slot && e.Item != nil && e.Item.ClientID == sprite(tc.gem)
		})
		mustHave(history, "debt of 300 mana and 2 soul", func(e testclient.Event) bool {
			return e.Op == 0xA0 && e.Stats != nil && int(e.Stats.Mana) == int(before.Mana)-300 && int(e.Stats.Soul) == int(before.Soul)-2
		})
	}
	for _, tc := range gemCases {
		history, slot := use(tc.gemIndex, tc.gemIndex+6, enchantScript, tc.gem, sword, weapons, weapons, enums.MAGIC_EFFECT_HOLYDAMAGE)
		mustHave(history, "espada encantada no tile", func(e testclient.Event) bool {
			return e.Op == 0x6B && e.Pos == weapons && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(tc.weapon)
		})
		mustHave(history, "consumption of enchanted gem", func(e testclient.Event) bool {
			return e.Op == 0x72 && e.CID == window && e.Slot == slot
		})
	}

	// The fixed roll applies only to this fixture's Actions VM; callbacks are original.
	var draws int
	w.onQueue(func(*world.Game) {
		L := w.s.Scripts.Actions.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			if L.GetTop() != 0 {
				L.RaiseError("unexpected fishing roll: %d arguments", L.GetTop())
				return 0
			}
			draws++
			L.Push(lua.LNumber(0.9)) // 0.85 * 0.9 clears the 0.7 threshold regardless of skill.
			return 1
		}))
	})
	for i, tc := range fishCases {
		at := waters[i]
		history, _ := use(16+i, 24+i, fishScript, tc.rod, tc.water, at, at, enums.MAGIC_EFFECT_LOSE_ENERGY)
		mustHave(history, "water without fish", matchesTileItemEvent(0x6B, at, 0, sprite(tc.water+6)))
		mustHave(history, "consumption of a bait", func(e testclient.Event) bool {
			return e.Op == 0x71 && e.CID == window && e.Item != nil && e.Item.ClientID == sprite(tc.bait) && e.Item.Count == 1
		})
		mustHave(history, "peixe obtido", func(e testclient.Event) bool {
			return (e.Op == 0x78 || (e.Op == 0x70 && e.CID == window)) && e.Item != nil && e.Item.ClientID == sprite(tc.fish)
		})
		var got int
		w.onQueue(func(*world.Game) { got = draws })
		if got != i+1 {
			t.Fatalf("stick %d: %d accumulated rolls, expected %d", tc.rod, got, i+1)
		}
	}
}

func TestEnchantGemTransformsItemAndConsumesManaAndSoul860(t *testing.T) {
	alice := chatTestMage
	alice.mana = 600
	alice.items = [][3]int{{int(world.SLOT_LEFT), 2147, 1}}
	var altar = gameTestPosition(0, 0, 0)
	place := placeObservedGameCharacters(alice, chatTestNovice, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
		altar = gameTestPosition(x+1, y, z)
		s.Game.Map.TileAt(altar).InternalAddItem(s.Game.CreateItem(7504, 1))
	})
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, place: place, login: []string{"Alice"}, seed: func(t *testing.T, db *sql.DB) { execFixtureSQL(t, db, "UPDATE players SET soul=100 WHERE id=11") }})
	a := w.clients["Alice"]
	sprite := w.s.Items.Get(7504).ClientID
	stack, ok := a.V.FindItem(altar, sprite)
	if !ok {
		t.Fatal("altar not visible in client")
	}
	var mana0, soul0 int32
	w.onQueue(func(g *world.Game) { p := g.PlayerByID(a.V.Self); mana0, soul0 = p.Mana(), p.Soul() })
	result := w.s.Items.Get(7760).ClientID
	w.sendAndObserveGameAction(a, func() error {
		return a.UseItemEx(testclient.InventoryPos(int(world.SLOT_LEFT)), w.s.Items.Get(2147).ClientID, 0, altar, sprite, stack)
	}, matchesInventorySlotItem(int(world.SLOT_LEFT), result, -1))
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(a.V.Self)
		item := p.InventoryItem(world.SLOT_LEFT)
		if item == nil || item.ID != 7760 || p.Mana() != mana0-300 || p.Soul() != soul0-2 {
			t.Errorf("enchantment: item=%v mana=%d→%d soul=%d→%d", item, mana0, p.Mana(), soul0, p.Soul())
		}
	})
}

const demonicBloodItemID = 6558

type fluidActionTarget struct {
	id    uint16
	fluid bool // GroupFluid in the original items.otb.
}

func TestDatapackFluidContainers31To40Actions860(t *testing.T) {
	checkDatapackFluidActions(t, 31, []fluidActionTarget{
		{2012, true}, {2013, true}, {2014, false}, {2015, true}, {2023, true},
		{2031, false}, {2032, true}, {2033, true}, {2034, true}, {2562, true},
	})
}

func TestDatapackFluidContainers41To49Actions860(t *testing.T) {
	checkDatapackFluidActions(t, 41, []fluidActionTarget{
		{2574, true}, {2575, true}, {2576, true}, {2577, true}, {3941, true},
		{3942, true}, {5553, true}, {10150, true}, {demonicBloodItemID, false},
	})
}

func checkDatapackFluidActions(t *testing.T, firstIndex int, vessels []fluidActionTarget) {
	t.Helper()
	const cask = 1776
	var source, at position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			source, at = gameTestPosition(x-1, y, z), gameTestPosition(x+1, y, z)
			s.Game.Map.TileAt(source).InternalAddItem(s.Game.CreateItem(cask, 1))
		}),
	})
	c := w.clients["Alice"]
	caskSprite := gameTestItemSprite(w.gameSessionFixture, cask)
	caskStack, ok := c.V.FindItem(source, caskSprite)
	if !ok || w.s.Items.Get(cask).FluidSource != enums.FLUID_LEMONADE {
		t.Fatalf("original source of missing lemonade in %v", source)
	}
	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism == "actions" {
				observed = append(observed, call)
			}
		})
	})
	var current *world.Item
	for i, tc := range vessels {
		index := firstIndex + i
		t.Logf("No. XML %d, item %d", index, tc.id)
		if got := w.s.Items.Get(int32(tc.id)).IsFluidContainer(); got != tc.fluid {
			t.Fatalf("node %d: GroupFluid=%t, expected %t", index, got, tc.fluid)
		}
		sprite := gameTestItemSprite(w.gameSessionFixture, int32(tc.id))
		removed := enums.RET_NOERROR
		var placed world.CreateItemResult
		w.sendAndObserveGameAction(c, func() error {
			w.onQueue(func(g *world.Game) {
				if current != nil {
					removed = g.RemoveItem(current, -1)
				}
				current, placed = g.CreateItemAt(tc.id, 0, at)
			})
			return nil
		}, func(e testclient.Event) bool {
			return e.Op == 0x6A && e.Pos == at && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite
		})
		if removed != enums.RET_NOERROR || placed != world.CreateItemPlaced || current == nil {
			t.Fatalf("node %d: container exchange failed: removal=%v creation=%v", index, removed, placed)
		}
		stack, ok := c.V.FindItem(at, sprite)
		if !ok {
			t.Fatalf("node %d: container %d missing in %v", index, tc.id, at)
		}
		if before := c.V.Tiles[at][stack].Item; before.HasCount != tc.fluid || before.Count != 0 {
			t.Fatalf("Node %d: container in yarn before use: %+v", index, before)
		}
		w.advance(1000)
		file := "data/actions/scripts/liquids/containers.lua"
		if tc.id == demonicBloodItemID {
			file = "data/actions/scripts/liquids/demonic_blood.lua"
			shakeDemonicBloodAndCheckOutcome(t, w, c, at, sprite, stack, 1, 7588)
		} else {
			w.sendAndObserveGameAction(c, func() error {
				return c.UseItemEx(at, sprite, stack, source, caskSprite, caskStack)
			}, matchesTileItemEvent(0x6B, at, int(stack), sprite))
			wantCount := uint8(0)
			if tc.fluid {
				wantCount = uint8(enums.CLIENTFLUID_YELLOW)
			}
			if after := c.V.Tiles[at][stack].Item; after == nil || after.HasCount != tc.fluid || after.Count != wantCount {
				t.Fatalf("node %d: after filling: %+v, expected HasCount=%t Count=%d", index, after, tc.fluid, wantCount)
			}
		}
		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		checkScriptCallEnterExit(t, calls, script.AuditRegistration{
			Mechanism:  "actions",
			Selector:   script.AuditSelector{Kind: "itemid", ID: int32(tc.id)},
			XMLFile:    "data/actions/actions.xml",
			XMLLine:    index + 10,
			XMLIndex:   index,
			ScriptFile: file,
			Callback:   "onUse",
			Mode:       script.AuditScript,
		}, true)
	}
}

func shakeDemonicBloodAndCheckOutcome(t *testing.T, w *observedGameFixture, c *testclient.Game, at position.Position, sprite uint16, stack int8, choice, potionID int32) {
	t.Helper()
	var draws int
	w.onQueue(func(*world.Game) {
		L := w.s.Scripts.Actions.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			if L.GetTop() != 2 || L.Get(1) != lua.LNumber(1) || L.Get(2) != lua.LNumber(2) {
				L.RaiseError("unexpected demon blood RNG range")
				return 0
			}
			draws++
			L.Push(lua.LNumber(choice))
			return 1
		}))
	})
	potion := gameTestItemSprite(w.gameSessionFixture, potionID)
	hist := w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(at, sprite, stack, 0)
	}, matchesTileItemEvent(0x6B, at, int(stack), potion))["Alice"]
	if after := c.V.Tiles[at][stack].Item; after == nil || after.ClientID != potion || !after.HasCount || after.Count != 1 {
		t.Fatalf("node 49: expected a stackable potion unit %d, received %+v", potionID, after)
	}
	if firstMatchingGameEvent(hist, func(e testclient.Event) bool {
		return e.Op == 0x83 && e.Pos == at && e.Value == uint32(enums.MAGIC_EFFECT_WRAPS_RED)
	}) < 0 {
		t.Fatalf("node 49: missing red effect on the wire\n%s", formatGameEventHistory(hist))
	}
	var got int
	w.onQueue(func(*world.Game) { got = draws })
	if got != 1 {
		t.Fatalf("node 49: %d RNG rolls, expected one", got)
	}
}

func checkScriptCallEnterExit(t *testing.T, calls []script.AuditCall, want script.AuditRegistration, result bool) {
	t.Helper()
	if len(calls) != 2 || calls[0].Phase != script.AuditEnter || calls[1].Phase != script.AuditExit ||
		calls[0].ID == 0 || calls[0].ID != calls[1].ID ||
		calls[0].Registration != want || calls[1].Registration != want ||
		calls[0].Error != "" || calls[1].Error != "" || calls[1].Result != result {
		t.Fatalf("expected Enter/Exit of %+v with result %t, received %+v", want, result, calls)
	}
	for _, call := range calls {
		data, err := json.Marshal(call)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Script call: %s", data)
	}
}
