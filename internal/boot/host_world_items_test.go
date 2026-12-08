// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestLuaItemSlotIndexesMatchInventory(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage), noAmbientSpawns: true})
	const (
		boots            = 2643
		anyInventorySlot = -1
		noInventory      = 0
	)
	wantOK := strconv.Itoa(int(enums.RET_NOERROR))
	wantNotPossible := strconv.Itoa(int(enums.RET_NOTPOSSIBLE))
	for _, tc := range []struct {
		name, call, result string
		slot               int
		floor              bool
	}{
		{"ex_explicit", "doPlayerAddItemEx(cid, uid, false, 8)", wantOK, int(world.SLOT_FEET), false},
		{"ex_default", "doPlayerAddItemEx(cid, uid)", wantOK, anyInventorySlot, false},
		{"ex_zero", "doPlayerAddItemEx(cid, uid, false, 0)", wantOK, anyInventorySlot, false},
		{"ex_whereever", "doPlayerAddItemEx(cid, uid, false, -1)", wantOK, anyInventorySlot, false},
		{"ex_wrapped_slot", "doPlayerAddItemEx(cid, uid, false, -248)", wantNotPossible, noInventory, false},
		{"ex_wrapped_zero", "doPlayerAddItemEx(cid, uid, false, -256)", wantNotPossible, noInventory, false},
		{"ex_fallback", "doPlayerAddItemEx(cid, uid, true, -248)", wantOK, noInventory, true},
		{"ex_above_ammo", "doPlayerAddItemEx(cid, uid, false, 11)", "false", noInventory, false},
		{"new_explicit", "type(doPlayerAddItem(cid, itemid, 1, false, 8))", "number", int(world.SLOT_FEET), false},
		{"new_default", "type(doPlayerAddItem(cid, itemid))", "number", anyInventorySlot, false},
		{"new_whereever", "type(doPlayerAddItem(cid, itemid, 1, false, -1))", "number", anyInventorySlot, false},
		{"new_wrapped_slot", "doPlayerAddItem(cid, itemid, 1, false, -248)", "false", noInventory, false},
		{"new_wrapped_slot_with_subtype", "doPlayerAddItem(cid, itemid, 1, false, 1, -2147483640)", "false", noInventory, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var loaded, inventory, explicitSlot, floor bool
			var result string
			var cleanup enums.ReturnValue
			w.onQueue(func(g *world.Game) {
				player := g.PlayerByName("Alice")
				in := w.s.Scripts.Actions.Interface()
				loaded = in.LoadBuffer(fmt.Sprintf(`
					local cid, itemid = %d, %d
					local uid = doCreateItemEx(itemid, 1)
					assert(uid)
					slotResult = tostring(%s)
				`, player.ID(), boots, tc.call))
				result = in.GlobalString("slotResult", "")
				cleanup = enums.RET_NOERROR
				if it := g.FindItemOfType(player, boots, true, -1); it != nil {
					inventory = true
					explicitSlot = tc.slot > 0 && player.InventoryItem(world.Slot(tc.slot)) == it
					cleanup = g.RemoveItem(it, -1)
				}
				for _, it := range g.Map.TileAt(player.Position()).Items() {
					if it.ID == boots {
						floor = true
						if ret := g.RemoveItem(it, -1); ret != enums.RET_NOERROR {
							cleanup = ret
						}
						break
					}
				}
			})
			if cleanup != enums.RET_NOERROR {
				t.Fatalf("cleanup of the item = %v", cleanup)
			}
			if !loaded || result != tc.result || inventory != (tc.slot != noInventory) || (tc.slot > 0 && !explicitSlot) || floor != tc.floor {
				t.Errorf("Lua loaded %t, return %q, inventory %t, in the slot request %t, ground %t; expected return %q, destination %d, ground %t",
					loaded, result, inventory, explicitSlot, floor, tc.result, tc.slot, tc.floor)
			}
		})
	}
}

// Fir3element/3777#7: two /i calls crashed via doCreateItemEx, doPlayerAddItemEx and
// doDecayItem. Run original createitem.lua over 8.60 with no backpack. Hands and
// ammo fill, then canDropOnMap places remaining items on the tile.
func TestLuaCreateItemTwicePlacesItemsAndKeepsSessionResponsive860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, nil),
		seed: func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET group_id=6 WHERE id=11`) }})
	alice := w.clients["Alice"]
	// total sums item counts in inventory and on Alice's tile separately.
	total := func(id uint16) (inv, floor uint32) {
		w.onQueue(func(g *world.Game) {
			p := g.PlayerByName("Alice")
			inv = p.ItemCount(id, -1)
			if tl := g.Map.TileAt(p.Position()); tl != nil {
				for _, it := range tl.Items() {
					if it.ID == id {
						floor += uint32(max(1, int(it.ItemCount())))
					}
				}
			}
		})
		return
	}
	for _, c := range []struct {
		cmd     string
		id      uint16
		want    uint32
		wantInv bool // An inventory slot is still available.
	}{
		{"/i 2051,1", 2051, 1, true}, {"/i 2051,1", 2051, 1, true}, // Decaying torches in both hands.
		{"/i gold coin,50", 2148, 50, true}, {"/i gold coin,50", 2148, 50, true}, // Ammo slot; the second item merges.
		{"/i 2148,100", 2148, 100, false}, {"/i 2148,100", 2148, 100, false}, // No free slot; drops to ground.
		{"/i 2051,1", 2051, 1, false},
	} {
		i0, f0 := total(c.id)
		mark := len(alice.Hist)
		if err := alice.Say(enums.SPEAK_SAY, c.cmd); err != nil {
			t.Fatal(err)
		}
		if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0x83 && e.Value == 13 }, 4*time.Second); err != nil {
			t.Fatalf("%s: effect MAGIC_RED did not arrive: %v", c.cmd, err)
		}
		for _, e := range alice.Hist[mark:] {
			if strings.Contains(e.Text, "Couldn't add item") || strings.Contains(e.Text, "does not exists") {
				t.Fatalf("%s: %q", c.cmd, e.Text)
			}
		}
		i1, f1 := total(c.id)
		if (i1+f1)-(i0+f0) != c.want {
			t.Fatalf("%s: inv %d->%d ground %d->%d, want +%d in total", c.cmd, i0, i1, f0, f1, c.want)
		}
		if c.wantInv && i1-i0 != c.want {
			t.Fatalf("%s: expected in the inventory; inv %d->%d ground %d->%d", c.cmd, i0, i1, f0, f1)
		}
	}
	// The server still responds after the items are created.
	if err := alice.Say(enums.SPEAK_SAY, "/i 2148,1"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0x83 && e.Value == 13 }, 4*time.Second); err != nil {
		t.Fatalf("server stopped responding: %v", err)
	}
}

// A stack absorbed by doPlayerAddItemEx leaves its source under VirtualCylinder
// in C++. Check that doDecayItem enqueues it; controlled World tests cover expiry.
func TestVirtualItemStartsDecayAndKeepsSessionResponsive860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, nil)})
	var decaying bool
	w.onQueue(func(g *world.Game) {
		it := g.CreateItem(2051, 1)
		it.SetVirtualParent()
		g.StartDecay(it)
		decaying = it.Decaying() == world.DECAYING_TRUE
	})
	if !decaying {
		t.Fatal("virtual item did not enter the decay")
	}
	alice := w.clients["Alice"]
	if err := alice.Say(enums.SPEAK_SAY, "oi"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0xAA }, 4*time.Second); err != nil {
		t.Fatalf("server stopped responding: %v", err)
	}
}

// Move two arrows from a five-arrow ground stack into the ammunition slot.
// Check updates for the ground stack, the ammunition slot, and remaining capacity.
// A partial move can fill the destination stack to its limit while leaving the remainder on the ground.
func TestMovingArrowsMergesStacks860(t *testing.T) {
	for _, c := range []struct {
		name               string
		ammo               int
		ground, slot, capA uint32
		left, full         int
		msg                bool
	}{
		{"3+2", 3, 3, 5, 39790 - 140, 3, 5, false},
		{"99+1", 99, 4, 100, 40000 - 99*70 - 70, 4, 100, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var floor position.Position
			alice := levelEightKnight
			alice.items = [][3]int{{int(world.SLOT_AMMO), 2544, c.ammo}}
			w := startObservedGame(t, observedGameConfig{
				place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
					floor = gameTestPosition(x+1, y, z)
					s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2544, 5))
				}),
				seed: seedCharacterCapacity(400),
			})
			a := w.clients["Alice"]
			arrow := gameTestItemSprite(w.gameSessionFixture, 2544)
			if arrow != 3447 {
				t.Fatalf("sprite of the arrow %d, wants 3447", arrow)
			}
			if got := a.V.Stats.Capacity; got != 40000-uint32(c.ammo)*70 {
				t.Fatalf("initial capacity %d", got)
			}
			h := w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, arrow, testclient.InventoryPos(10), 2) }, matchesFreeCapacity(c.capA))
			at := requireGameEventSequence(t, "owner", h["Alice"],
				func(e testclient.Event) bool {
					return matchesTileItemEvent(0x6B, floor, 1, arrow)(e) && int(e.Thing.Item.Count) == c.left
				},
				matchesInventorySlotItem(10, arrow, c.full), matchesFreeCapacity(c.capA))
			requireGameEventSequence(t, "observer", h["Bob"], func(e testclient.Event) bool {
				return matchesTileItemEvent(0x6B, floor, 1, arrow)(e) && int(e.Thing.Item.Count) == c.left
			})
			msg := firstGameEventAfter(h["Alice"], at[2], matchesGameText(enums.MSG_STATUS_SMALL, "There is not enough room."))
			if c.msg != (msg >= 0) {
				t.Fatalf("\"There is not enough room.\" after the 0xA0: %v, wants %v\n%s", msg >= 0, c.msg, formatGameEventHistory(h["Alice"]))
			}
			if c.msg {
				rejectMatchingGameEvents(t, "limite", h["Alice"][:at[2]], matchesGameOpcode(0xB4))
			}
		})
	}
}

// A visitor tries to drop an item in a house without being on its access list.
// Seed players, houses, and access lists in foreign-key order so admission is tested against saved lists.
func TestHouseItemThrowRespectsPermissions860(t *testing.T) {
	for _, c := range []struct {
		name, list string
		ok         bool
	}{{"name absent from list", "Outro", false}, {"lowercase name in list", "Outro\nvisitante", true}} {
		t.Run(c.name, func(t *testing.T) {
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				preBoot: func(t *testing.T, d *sql.DB) {
					seedHouseTradeCharacters(t, d, map[int]string{100: "Dono", 101: "Visitante"})
					execFixtureSQL(t, d,
						`INSERT INTO houses (id, world_id, owner, name) VALUES (1, 0, 100, 'Rhyves Flats 14')`,
						`INSERT INTO houses (id, world_id, owner, name) VALUES (1, 1, 101, 'Rhyves Flats 14')`,
						`INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (1, 0, 256, '`+c.list+`')`,
						`INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (1, 0, 257, 'Fulano')`,
						`INSERT INTO house_lists (house_id, world_id, listid, list) VALUES (1, 1, 256, 'visitante')`)
				},
				place: func(s *Server) []gameTestCharacter {
					if !populateHouseTradeFixture(s, 2376) {
						return nil
					}
					return []gameTestCharacter{{id: 101, name: "Visitante", voc: 4, level: 8, mana: 50, pos: tradeTestStreetTile}}
				},
			})
			v := w.clients["Visitante"]
			sword := gameTestItemSprite(w.gameSessionFixture, 2376)
			w.dice.arm()
			if c.ok {
				h := w.sendAndObserveGameAction(v, func() error { return v.ThrowFromTile(tradeTestItemPile, sword, tradeTestHouseTile, 1) }, matchesTileItemEvent(0x6A, tradeTestHouseTile, 1, sword))
				requireGameEventSequence(t, "throw", h["Visitante"], matchesTileItemEvent(0x6C, tradeTestItemPile, 1, 0), matchesTileItemEvent(0x6A, tradeTestHouseTile, 1, sword))
				rejectMatchingGameEvents(t, "arremesso", h["Visitante"], matchesGameOpcode(0xB4))
				var n int
				w.onQueue(func(g *world.Game) {
					for _, it := range g.Map.TileAt(tradeTestHouseTile).Items() {
						if it.ID == 2376 {
							n++
						}
					}
				})
				if n != 1 {
					t.Fatalf("%d swords in the house, want 1", n)
				}
			} else {
				h := w.sendAndObserveGameAction(v, func() error { return v.ThrowFromTile(tradeTestItemPile, sword, tradeTestHouseTile, 1) },
					matchesGameText(enums.MSG_STATUS_SMALL, "You cannot throw there."))
				requireOnlyGameOpcodes(t, "veto", h["Visitante"], 0xB4)
				if _, ok := v.V.FindItem(tradeTestItemPile, sword); !ok {
					t.Fatal("the sword left the origin")
				}
			}
			if n := len(w.dice.seen()); n != 0 {
				t.Fatalf("%d sorteios", n)
			}
		})
	}
}

// With a house tile limit of two, ground plus one item meets the boundary. Ground plus two exceeds it.
func TestHouseTileRejectsItemsOverLimit860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		config:          "houseTileLimit = 2\n",
		preBoot: func(t *testing.T, d *sql.DB) {
			seedHouseTradeCharacters(t, d, map[int]string{100: "Dono"})
			execFixtureSQL(t, d, `INSERT INTO houses (id, world_id, owner, name) VALUES (1, 0, 100, 'Rhyves Flats 14')`)
		},
		place: func(s *Server) []gameTestCharacter {
			if !populateHouseTradeFixture(s, 2376, 2376, 2376) {
				return nil
			}
			s.Game.Map.TileAt(tradeTestHouseTile).InternalAddItem(s.Game.CreateItem(2398, 1))
			return []gameTestCharacter{{id: 100, name: "Dono", voc: 4, level: 8, mana: 50, pos: tradeTestStreetTile}}
		},
	})
	o := w.clients["Dono"]
	sword := gameTestItemSprite(w.gameSessionFixture, 2376)
	h := w.sendAndObserveGameAction(o, func() error { return o.ThrowFromTile(tradeTestItemPile, sword, tradeTestHouseTile, 1) }, matchesTileItemEvent(0x6A, tradeTestHouseTile, 1, sword))
	rejectMatchingGameEvents(t, "tile item limit plus one", h["Dono"], matchesGameOpcode(0xB4))
	w.advance(300)
	h = w.sendAndObserveGameAction(o, func() error { return o.ThrowFromTile(tradeTestItemPile, sword, tradeTestHouseTile, 1) },
		matchesGameText(enums.MSG_STATUS_SMALL, "You cannot add more items on this tile."))
	requireOnlyGameOpcodes(t, "tile item limit plus two", h["Dono"], 0xB4)
}

// If the wall is out of reach, pick up the picture, walk into range, and retry the move from the inventory slot.
func TestHangingItemUsesWallOrientation860(t *testing.T) {
	var wall, pic position.Position
	w := startObservedGame(t, observedGameConfig{
		place: func(s *Server) []gameTestCharacter {
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
				tl := s.Game.Map.GetTile(x, y, z)
				if tl == nil || tl.Ground() == nil || len(tl.Items()) != 1 || !tl.Items()[0].Type().IsVertical ||
					tl.Items()[0].Type().IsHorizontal || tl.IsHouseTile() || len(tl.Creatures()) != 0 {
					return false
				}
				return clean(x+1, y, z) && clean(x+2, y, z) && clean(x+3, y, z) && clean(x+2, y+1, z)
			})
			if !ok {
				return nil
			}
			wall, pic = gameTestPosition(x, y, z), gameTestPosition(x+3, y, z)
			s.Game.Map.GetTile(x+3, y, z).InternalAddItem(s.Game.CreateItem(1852, 1))
			return []gameTestCharacter{
				{voc: 4, level: 8, mana: 50, pos: gameTestPosition(x+2, y, z)},
				{id: 21, name: "Bob", voc: 4, level: 8, mana: 50, pos: gameTestPosition(x+2, y+1, z)},
			}
		},
		seed: seedCharacterCapacity(400),
	})
	a := w.clients["Alice"]
	sprite := gameTestItemSprite(w.gameSessionFixture, 1852)
	if sprite != 2639 || !w.s.Items.Get(1852).IsHangable {
		t.Fatalf("frame 1852: sprite %d, hangable %v", sprite, w.s.Items.Get(1852).IsHangable)
	}
	walk := gameTestPosition(int32(wall.X)+1, int32(wall.Y), int32(wall.Z))
	onWall := func(e testclient.Event) bool {
		return e.Op == 0x6A && e.Pos == wall && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite
	}
	w.dice.arm()
	h := w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(pic, sprite, wall, 1) }, onWall)
	slot := -1
	for _, e := range h["Alice"] {
		if e.Op == 0x78 && e.Item != nil && e.Item.ClientID == sprite {
			slot = e.Slot
			break
		}
	}
	requireGameEventSequence(t, "owner", h["Alice"], matchesTileItemEvent(0x6C, pic, 1, 0), matchesInventorySlotItem(slot, sprite, -1), matchesGameOpcode(0xA0),
		func(e testclient.Event) bool { return e.Op == 0x6D && e.Pos == walk }, matchesInventorySlotItem(slot, 0, 0), onWall, matchesGameOpcode(0xA0))
	requireGameEventSequence(t, "observer", h["Bob"], matchesTileItemEvent(0x6C, pic, 1, 0),
		func(e testclient.Event) bool { return e.Op == 0x6D && e.Pos == walk }, onWall)
	rejectMatchingGameEvents(t, "dono", h["Alice"], matchesGameOpcode(0xB4))
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d sorteios", n)
	}
}
