// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func (c *evClient) SendTutorial(id uint8) {
	c.rec("tutorial:%d", id)
}

func (c *evClient) SendMapMarker(pos position.Position, mark uint8, description string) {
	c.rec("mapmark:%v:%d:%s", pos, mark, description)
}

func (c *evClient) SendExtendedOpcode(opcode uint8, buffer string) {
	c.rec("extended:%d:%s", opcode, buffer)
}

func TestClientOSHandshakeAndFirstFrames860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
		login:           []string{},
		noAmbientSpawns: true,
	})
	// Reusing the player confirms the filter follows the current session's OS.
	for _, os := range []uint16{9, 10, 0x0D, 9} {
		isOTClient := os >= uint16(enums.CLIENTOS_OTCLIENT_LINUX)
		c := w.loginWithOS("Alice", os)
		w.settle()
		var handshake []byte
		for _, e := range c.Hist {
			if e.Op == 0x0A || e.Op == 0x32 {
				handshake = append(handshake, e.Op)
			}
			if e.Op == 0x32 && (e.Dir != 0 || e.Text != "") {
				t.Fatalf("OS %d: unexpected negotiation: %+v", os, e)
			}
		}
		wantHandshake := []byte{0x0A}
		if isOTClient {
			wantHandshake = []byte{0x32, 0x0A}
		}
		if !slices.Equal(handshake, wantHandshake) {
			t.Fatalf("OS %d: negotiation and acceptance % X, expected % X", os, handshake, wantHandshake)
		}

		mark := c.V.Pos
		start := len(c.Hist)
		var luaErr error
		w.onQueue(func(g *world.Game) {
			p := g.PlayerByName("Alice")
			if p == nil {
				luaErr = fmt.Errorf("Alice missing after login")
				return
			}
			code := fmt.Sprintf(`
				local cid = %d
				assert(hasPlayerClient(cid) and isPlayerUsingOtclient(cid) == %t)
				assert(doPlayerSendTutorial(cid, 257))
				assert(doPlayerAddMapMark(cid, {x=%d, y=%d, z=%d}, 258, "Mapa"))
				assert(doPlayerSendExtendedOpcode(cid, 325, "X") == true)
			`, p.ID(), isOTClient, mark.X, mark.Y, mark.Z)
			vm := w.s.Scripts.TalkActions.Interface()
			if !vm.ReserveEnv() {
				luaErr = fmt.Errorf("environment Lua unavailable")
				return
			}
			defer vm.ReleaseEnv()
			luaErr = vm.State().DoString(code)
		})
		if luaErr != nil {
			t.Fatalf("OS %d: %v", os, luaErr)
		}
		last := byte(0xDD)
		if isOTClient {
			last = 0x32
		}
		if _, err := c.WaitOp(last, 3*time.Second); err != nil {
			t.Fatalf("OS %d: waiting 0x%X: %v", os, last, err)
		}
		w.settle()

		var seen []byte
		for _, e := range c.Hist[start:] {
			switch e.Op {
			case 0xDC:
				if e.Value != 1 {
					t.Fatalf("OS %d: tutorial %d", os, e.Value)
				}
			case 0xDD:
				if e.Pos != mark || e.Value != 2 || e.Text != "Mapa" {
					t.Fatalf("OS %d: marker %+v", os, e)
				}
			case 0x32:
				if e.Dir != 0x45 || e.Text != "X" {
					t.Fatalf("OS %d: extended opcode %+v", os, e)
				}
			default:
				continue
			}
			seen = append(seen, e.Op)
		}
		want := []byte{0xDC, 0xDD}
		if isOTClient {
			want = append(want, 0x32)
		}
		if !slices.Equal(seen, want) {
			t.Fatalf("OS %d: received % X, expected % X", os, seen, want)
		}

		if err := c.Logout(); err != nil {
			t.Fatal(err)
		}
		if err := c.ExpectClosed(3 * time.Second); err != nil {
			t.Fatal(err)
		}
		w.onQueue(func(*world.Game) {})
	}
}

// Move the ground item into the backpack with enough space and carrying capacity.
// Container moves must enforce space and carrying capacity even when the container window is closed.
func TestBackpackUseOpensContainer860(t *testing.T) {
	t.Run("datapack_isolation", testPreparedDatapackIsolation)
	var floor position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	setup := func(s *Server, x, y, z int32) {
		floor = gameTestPosition(x+1, y, z)
		s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2195, 1))
	}
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, setup), seed: seedCharacterCapacity(400)})
	a := w.clients["Alice"]
	boots, bag := gameTestItemSprite(w.gameSessionFixture, 2195), gameTestItemSprite(w.gameSessionFixture, 1988)
	if bag != 2854 {
		t.Fatalf("Sprite from backpack %d, want 2854", bag)
	}
	if got := a.V.Stats.Capacity; got != 38200 {
		t.Fatalf("free capacity %d, want 38200 (400 − 18,00)", got)
	}
	// Closed: 0x6C then 0xA0 (-750), with no 0x70 or speed change.
	h := w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, boots, testclient.InventoryPos(3), 1) }, matchesFreeCapacity(37450))
	requireGameEventSequence(t, "closed", h["Alice"], matchesTileItemEvent(0x6C, floor, 1, 0), matchesFreeCapacity(37450))
	rejectMatchingGameEvents(t, "closed", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x70 || e.Op == 0x8F || e.Op == 0x78 })

	// 0x82 requests backpack cid 3: 0x6E cid 3, 2854, "backpack", 20, no parent, one 3079.
	w.advance(1000)
	h = w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(3), bag, 0, 3) }, matchesGameOpcode(0x6E))
	open := h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6E))]
	if cn := open.Container; open.CID != 3 || cn == nil || cn.ClientID != 2854 || cn.Name != "backpack" || cn.Capacity != 20 ||
		cn.HasParent || len(cn.Items) != 1 || cn.Items[0].ClientID != 3079 {
		t.Fatalf("0x6E: cid %d %+v", open.CID, open.Container)
	}
	// (65535,67,0) to ground: 0x72 cid 3 index 0, ground 0x6A, 0xA0.
	w.advance(1000)
	h = w.sendAndObserveGameAction(a, func() error { return a.Throw(testclient.ContainerPos(3, 0), boots, 0, floor, 1) }, matchesFreeCapacity(38200))
	requireGameEventSequence(t, "window", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x72 && e.CID == 3 && e.Slot == 0 },
		matchesTileItemEvent(0x6A, floor, 1, boots), matchesFreeCapacity(38200))
	// Open: 0x6C, then cid 3 0x70, then 0xA0.
	h = w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, boots, testclient.InventoryPos(3), 1) }, matchesFreeCapacity(37450))
	requireGameEventSequence(t, "opened", h["Alice"], matchesTileItemEvent(0x6C, floor, 1, 0),
		func(e testclient.Event) bool {
			return e.Op == 0x70 && e.CID == 3 && e.Item != nil && e.Item.ClientID == boots
		},
		matchesFreeCapacity(37450))
	// Source window 5 is closed: only "Sorry, not possible.".
	h = w.sendAndObserveGameAction(a, func() error { return a.Throw(testclient.ContainerPos(5, 0), boots, 0, floor, 1) },
		matchesGameText(enums.MSG_STATUS_SMALL, "Sorry, not possible."))
	requireOnlyGameOpcodes(t, "window closed", h["Alice"], 0xB4)

	t.Run("full", func(t *testing.T) {
		alice := levelEightKnight
		alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
		w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, setup), seed: func(t *testing.T, d *sql.DB) {
			seedCharacterCapacity(400)(t, d)
			for k := 0; k < 20; k++ {
				if _, err := d.Exec(`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (11, ?, 101, 2643, 1, X'')`, 200+k); err != nil {
					t.Fatal(err)
				}
			}
		}})
		a := w.clients["Alice"]
		h := w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, boots, testclient.InventoryPos(3), 1) },
			matchesGameText(enums.MSG_STATUS_SMALL, "You cannot put more objects in this container."))
		requireOnlyGameOpcodes(t, "full", h["Alice"], 0xB4)
	})
	t.Run("too heavy", func(t *testing.T) {
		alice := levelEightKnight
		alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
		w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2643, 1))
		}), seed: seedCharacterCapacity(27)})
		a := w.clients["Alice"]
		if got := a.V.Stats.Capacity; got != 900 {
			t.Fatalf("free capacity %d, want 900", got)
		}
		h := w.sendAndObserveGameAction(a, func() error {
			return a.ThrowFromTile(floor, gameTestItemSprite(w.gameSessionFixture, 2643), testclient.InventoryPos(3), 1)
		},
			matchesGameText(enums.MSG_STATUS_SMALL, "This object is too heavy for you to carry."))
		requireOnlyGameOpcodes(t, "too heavy", h["Alice"], 0xB4)
	})
}

// The hotkey origin can resolve the boots by sprite, but the move cannot remove them as a top-level inventory item.
func TestHotkeyUsesInventoryItemAsOrigin860(t *testing.T) {
	var floor position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) { floor = gameTestPosition(x+1, y, z) }),
		seed: func(t *testing.T, d *sql.DB) {
			seedCharacterCapacity(400)(t, d)
			if _, err := d.Exec(`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (11, 200, 101, 2195, 1, X'')`); err != nil {
				t.Fatal(err)
			}
		},
	})
	a := w.clients["Alice"]
	boots, bag := gameTestItemSprite(w.gameSessionFixture, 2195), gameTestItemSprite(w.gameSessionFixture, 1988)
	// 400 - (18.00 for the backpack + 7.50 for the boots inside), set by updateInventoryWeight
	// At login, subtract the weight of both the backpack and the boots it contains from the carrying capacity.
	if got := a.V.Stats.Capacity; got != 37450 {
		t.Errorf("free capacity on login %d, want 37450", got)
	}
	h := w.sendAndObserveGameAction(a, func() error { return a.Throw(testclient.HotkeyPos, boots, 0, floor, 1) },
		matchesGameText(enums.MSG_STATUS_SMALL, "Sorry, not possible."))
	requireOnlyGameOpcodes(t, "origin (65535,0,0)", h["Alice"], 0xB4)
	w.advance(1000)
	w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(3), bag, 0, 3) }, matchesGameOpcode(0x6E))
	if c := a.V.Containers[3]; c == nil || len(c.Items) != 1 || c.Items[0].ClientID != boots {
		t.Fatalf("boot came out of backpack: %+v", c)
	}
	w.advance(1000)
	h = w.sendAndObserveGameAction(a, func() error { return a.ThrowFromContainer(3, 0, floor, 1) }, matchesTileItemEvent(0x6A, floor, 1, boots))
	requireGameEventSequence(t, "window", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x72 && e.CID == 3 && e.Slot == 0 },
		matchesTileItemEvent(0x6A, floor, 1, boots), matchesGameOpcode(0xA0))
	if got := a.V.Stats.Capacity; got != 38200 {
		t.Errorf("free capacity after taking off boot %d, want 38200", got)
	}
}

// Window ID 15 opens the backpack. ID 16 leaves it closed and sends no open-container packet.
func TestContainerMoveResolvesWindowAndSlotIndexes860(t *testing.T) {
	var floor position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2195, 1))
		}),
		seed: func(t *testing.T, d *sql.DB) {
			seedCharacterCapacity(400)(t, d)
			// Backpack sid 101 contains bag 1987 and two equal stacks of five arrows 2544.
			execFixtureSQL(t, d,
				`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (11, 200, 101, 1987, 1, X'')`,
				`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (11, 201, 101, 2544, 5, X'')`,
				`INSERT INTO player_items (player_id, sid, pid, itemtype, count, attributes) VALUES (11, 202, 101, 2544, 5, X'')`)
		},
	})
	a := w.clients["Alice"]
	bag := gameTestItemSprite(w.gameSessionFixture, 1988)
	h := w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(3), bag, 0, 16) }, nil)
	rejectMatchingGameEvents(t, "cid 16", h["Alice"], matchesGameOpcode(0x6E))
	w.advance(1000)
	h = w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(3), bag, 0, 15) }, matchesGameOpcode(0x6E))
	if e := h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6E))]; e.CID != 15 || a.V.Containers[15] == nil {
		t.Fatalf("0x6E with cid %d", e.CID)
	}

	// contents reads item IDs in both containers on the queue.
	contents := func() (outer, inner []string) {
		w.onQueue(func(g *world.Game) {
			for _, it := range g.PlayerByName("Alice").InventoryItem(world.SLOT_BACKPACK).Contents() {
				outer = append(outer, fmt.Sprintf("%d×%d", it.ID, it.ItemCount()))
				if it.ID == 1987 {
					for _, c := range it.Contents() {
						inner = append(inner, fmt.Sprintf("%d×%d", c.ID, c.ItemCount()))
					}
				}
			}
		})
		return
	}
	index := func(clientID uint16) int {
		for i, it := range a.V.Containers[15].Items {
			if it.ClientID == clientID {
				return i
			}
		}
		t.Fatalf("item %d out of window 15: %+v", clientID, a.V.Containers[15].Items)
		return -1
	}
	boots, small, arrow := gameTestItemSprite(w.gameSessionFixture, 2195), gameTestItemSprite(w.gameSessionFixture, 1987), gameTestItemSprite(w.gameSessionFixture, 2544)
	// WHEREEVER (slot 3) adds to the outer backpack and sends 0x70 on window 15.
	w.advance(1000)
	_ = w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, boots, testclient.InventoryPos(3), 1) },
		func(e testclient.Event) bool { return e.Op == 0x70 && e.CID == 15 && e.Item.ClientID == boots })
	if outer, inner := contents(); len(inner) != 0 || outer[0] != "2195×1" {
		t.Fatalf("WHEREEVER: backpack %v, bag %v", outer, inner)
	}
	// An explicit slot occupied by a bag routes the move into that bag.
	w.advance(1000)
	h = w.sendAndObserveGameAction(a, func() error {
		return a.ThrowFromContainer(15, index(boots), testclient.ContainerPos(15, index(small)), 1)
	},
		func(e testclient.Event) bool { return e.Op == 0x72 && e.CID == 15 })
	rejectMatchingGameEvents(t, "for the bag", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x70 && e.CID == 15 })
	if outer, inner := contents(); len(inner) != 1 || inner[0] != "2195×1" || len(outer) != 3 {
		t.Fatalf("Bag index: backpack %v, bag %v", outer, inner)
	}
	// An explicit empty index within the same backpack skips the matching stack.
	// Autostack applies only when moving between parents.
	w.advance(1000)
	n := len(a.V.Containers[15].Items)
	w.sendAndObserveGameAction(a, func() error { return a.ThrowFromContainer(15, index(arrow), testclient.ContainerPos(15, n), 5) },
		func(e testclient.Event) bool { return e.Op == 0x70 && e.CID == 15 })
	outer, _ := contents()
	piles := 0
	for _, s := range outer {
		if s == "2544×5" {
			piles++
		}
	}
	if piles != 2 {
		t.Fatalf("stacks after empty index: %v, want two of 5", outer)
	}
}

// Open a nested container, return to its parent, and close the window through the client.
func TestNestedContainersTrackOpenWindows860(t *testing.T) {
	var floor position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { floor = gameTestPosition(x+1, y, z) }),
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,1987,1,X''),(11,301,300,2544,10,X'')`)
		},
	})
	a := w.clients["Alice"]
	backpack, bag := gameTestItemSprite(w.gameSessionFixture, 1988), gameTestItemSprite(w.gameSessionFixture, 1987)
	h := w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(3), backpack, 0, 3) }, matchesGameOpcode(0x6E))
	e := h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6E))]
	if e.CID != 3 || e.Container == nil || e.Container.HasParent || len(e.Container.Items) != 1 || e.Container.Items[0].ClientID != bag {
		t.Fatalf("backpack: %+v", e.Container)
	}
	w.advance(1000)
	h = w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.ContainerPos(3, 0), bag, 0, 3) }, matchesGameOpcode(0x6E))
	e = h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6E))]
	if e.CID != 3 || e.Container == nil || !e.Container.HasParent || e.Container.ClientID != bag {
		t.Fatalf("Bag: %+v", e.Container)
	}
	h = w.sendAndObserveGameAction(a, func() error { return a.UpdateContainer(3) }, matchesGameOpcode(0x6E))
	e = h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6E))]
	if e.Container == nil || e.Container.ClientID != bag || !e.Container.HasParent || len(e.Container.Items) != 1 {
		t.Fatalf("bag refresh: %+v", e.Container)
	}

	arrow := gameTestItemSprite(w.gameSessionFixture, 2544)
	_ = w.sendAndObserveGameAction(a, func() error { return a.Throw(testclient.ContainerPos(3, 0), arrow, 0, floor, 3) }, func(e testclient.Event) bool { return e.Op == 0x71 && e.CID == 3 && e.Slot == 0 })
	_ = w.sendAndObserveGameAction(a, func() error { return a.Throw(testclient.ContainerPos(3, 0), arrow, 0, floor, 7) }, func(e testclient.Event) bool { return e.Op == 0x72 && e.CID == 3 && e.Slot == 0 })
	_ = w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, arrow, testclient.ContainerPos(3, 0), 10) }, func(e testclient.Event) bool {
		return e.Op == 0x70 && e.CID == 3 && e.Item != nil && e.Item.ClientID == arrow
	})
	h = w.sendAndObserveGameAction(a, func() error { return a.MoveUpContainer(3) }, matchesGameOpcode(0x6E))
	e = h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6E))]
	if e.Container == nil || e.Container.ClientID != backpack || e.Container.HasParent {
		t.Fatalf("parent: %+v", e.Container)
	}
	h = w.sendAndObserveGameAction(a, func() error { return a.CloseContainer(3) }, matchesGameOpcode(0x6F))
	e = h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6F))]
	if e.CID != 3 {
		t.Fatalf("closing: cid=%d", e.CID)
	}
	h = w.sendAndObserveGameAction(a, func() error { return a.UpdateContainer(3) }, nil)
	rejectMatchingGameEvents(t, "refresh closed", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x6E })
	h = w.sendAndObserveGameAction(a, func() error { return a.CloseContainer(3) }, matchesGameOpcode(0x6F))
	e = h["Alice"][firstMatchingGameEvent(h["Alice"], matchesGameOpcode(0x6F))]
	if e.CID != 3 {
		t.Fatalf("Repeated closure: cid=%d", e.CID)
	}
}
