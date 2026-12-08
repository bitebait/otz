// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

// A completed trade unregisters the unique ID from global lookup while preserving the item's unique ID attribute.
func TestUniqueIDItemTradeRules860(t *testing.T) {
	const bag, slot, cid = 1988, int(world.SLOT_BACKPACK), 3
	const sword, helmet, uid = 2383, 2459, 65000
	for _, tc := range []struct {
		name   string
		bobCap int
		refuse bool
	}{
		{"success", 400, false},
		{"capacity", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			player := gameTestCharacter{voc: 4, level: 30, items: [][3]int{{slot, bag, 1}}}
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				place:           placeObservedGameCharacters(player, player, nil, nil),
				seed: func(t *testing.T, db *sql.DB) {
					execFixtureSQL(t, db, fmt.Sprintf(`UPDATE players SET cap=%d WHERE id=21`, tc.bobCap),
						`UPDATE players SET cap=400 WHERE id=11`,
						fmt.Sprintf(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes)
							VALUES (11,300,101,%d,1,X''),(21,300,102,%d,1,X'')`, sword, helmet))
				},
			})
			alice, bob := w.clients["Alice"], w.clients["Bob"]
			for _, c := range []*testclient.Game{alice, bob} {
				w.sendAndObserveGameAction(c, func() error {
					return c.UseItem(testclient.InventoryPos(slot), gameTestItemSprite(w.gameSessionFixture, bag), 0, cid)
				}, func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == cid })
			}

			var swordItem, helmetItem *world.Item
			var setupOK bool
			w.onQueue(func(g *world.Game) {
				a, b := g.PlayerByName("Alice"), g.PlayerByName("Bob")
				swordItem = g.FindItemOfType(a, sword, true, -1)
				helmetItem = g.FindItemOfType(b, helmet, true, -1)
				if swordItem == nil || helmetItem == nil || !swordItem.IsMoveable() || swordItem.IsStackable() ||
					swordItem.IsLoadedFromMap() || swordItem.UniqueID() != 0 ||
					(b.FreeCapacity() <= swordItem.Weight()) != tc.refuse || a.FreeCapacity() <= helmetItem.Weight() {
					return
				}
				setupOK = w.s.Scripts.Actions.Interface().LoadBuffer(fmt.Sprintf(`
					local item = getPlayerItemById(%d, true, %d)
					assert(item.itemid == %d)
					assert(doItemSetAttribute(item.uid, "uid", %d))
				`, alice.V.Self, sword, sword, uid))
			})
			if !setupOK {
				t.Fatal("UID offers, capacity or allocation Lua do not correspond to fixture")
			}

			check := func(stage, swordOwner, helmetOwner string, resolves bool) {
				t.Helper()
				var matchObjects, ran bool
				var attribute int32
				var gotUID, gotID, gotAttribute lua.LValue
				w.onQueue(func(g *world.Game) {
					in := w.s.Scripts.Actions.Interface()
					// LoadBuffer reserves a different environment. Find the object first by UID
					// without exposing it through inventory.
					ran = in.LoadBuffer(fmt.Sprintf(`
						uniqueTradeItem = getThing(%d)
						uniqueTradeAttribute = uniqueTradeItem.uid ~= 0 and getItemAttribute(%d, "uid") or nil
					`, uid, uid))
					if !ran {
						return
					}
					L := in.State()
					thing := L.GetGlobal("uniqueTradeItem")
					gotUID, gotID = L.GetField(thing, "uid"), L.GetField(thing, "itemid")
					gotAttribute = L.GetGlobal("uniqueTradeAttribute")
					L.SetGlobal("uniqueTradeItem", lua.LNil)
					L.SetGlobal("uniqueTradeAttribute", lua.LNil)
					attribute = swordItem.UniqueID()
					matchObjects = !swordItem.IsRemoved() && !helmetItem.IsRemoved() &&
						swordItem.HoldingPlayer() == g.PlayerByName(swordOwner) &&
						helmetItem.HoldingPlayer() == g.PlayerByName(helmetOwner)
				})
				var wantUID, wantID lua.LNumber
				var wantAttribute lua.LValue = lua.LNil
				if resolves {
					wantUID, wantID, wantAttribute = uid, sword, lua.LNumber(uid)
				}
				if !ran || gotUID != wantUID || gotID != wantID || gotAttribute != wantAttribute || attribute != uid || !matchObjects {
					t.Fatalf("%s: getThing.uid=%v itemid=%v attribute Lua=%v attribute in the object=%d same objects with expected owners=%t",
						stage, gotUID, gotID, gotAttribute, attribute, matchObjects)
				}
				t.Logf("%s: query Lua uid=%v itemid=%v, attribute=%d, sword=%s, helmet=%s",
					stage, gotUID, gotID, attribute, swordOwner, helmetOwner)
			}
			check("before", "Alice", "Bob", true)

			offer := func(from, to *testclient.Game, id int32) {
				t.Helper()
				sprite := gameTestItemSprite(w.gameSessionFixture, id)
				w.sendAndObserveGameAction(from, func() error {
					return from.RequestTrade(testclient.ContainerPos(cid, 0), sprite, 0, to.V.Self)
				}, func(e testclient.Event) bool {
					return e.Op == 0x7D && len(e.TradeItems) == 1 && e.TradeItems[0].ClientID == sprite
				})
			}
			offer(alice, bob, sword)
			offer(bob, alice, helmet)
			w.sendAndObserveGameAction(alice, alice.AcceptTrade, nil)
			hist := w.sendAndObserveGameAction(bob, bob.AcceptTrade, matchesGameOpcode(0x7F))
			if firstMatchingGameEvent(hist["Alice"], matchesGameOpcode(0x7F)) < 0 {
				t.Fatal("The exchange didn't close to Alice")
			}
			capacityRefusal := firstMatchingGameEvent(hist["Bob"], func(e testclient.Event) bool {
				return e.Op == 0xB4 && strings.HasPrefix(e.Text, "You do not have enough capacity to carry this object.")
			}) >= 0
			if capacityRefusal != tc.refuse {
				t.Fatalf("capacity refusal=%t, expected %t\n%s", capacityRefusal, tc.refuse, formatGameEventHistory(hist["Bob"]))
			}
			if tc.refuse {
				check("after refusal", "Alice", "Bob", true)
			} else {
				check("after the exchange", "Bob", "Alice", false)
			}
		})
	}
}

func TestStepInRemovalCancelsHouseTradeWithoutTransferringOwnership860(t *testing.T) {
	const (
		before = "step-in: before doRemoveCreature"
		after  = "step-in: removed before returning from onStepIn"
	)
	w := startObservedGame(t, observedGameConfig{
		config:          "\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n",
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, nil),
		preBoot: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `INSERT INTO houses (id,world_id,owner,name) VALUES (95,0,11,'Snowcapped Street 2')`)
		},
	})
	seller, buyer := w.clients["Alice"], w.clients["Bob"]
	sellerID := seller.V.Self
	from := seller.V.Pos
	dest := position.New(from.X+1, from.Y, from.Z)
	w.sendAndObserveGameAction(seller, sendScriptTestSpeech(seller, "alana grav Bob"), matchesGameOpcode(0x7D))

	// The partner sees the Lua call begin and end on the same socket as the cancellation.
	registerScriptTestFixture(t, w, fmt.Sprintf(`<movevent type="stepin" pos="%d,%d,%d" event="buffer"><![CDATA[
		assert(cid == %d and isCreature(cid))
		assert(doPlayerSendTextMessage(%d, %d, %q))
		assert(doRemoveCreature(cid))
		assert(not isCreature(cid))
		assert(doPlayerSendTextMessage(%d, %d, %q))
		_result = true
	]]></movevent>`, dest.X, dest.Y, dest.Z, sellerID,
		buyer.V.Self, enums.MSG_INFO_DESCR, before, buyer.V.Self, enums.MSG_INFO_DESCR, after),
		func(n *tools.XMLNode) bool { return w.s.Scripts.MoveEvents.ParseEventNode(n, "", false) })

	stack := slices.IndexFunc(buyer.V.Tiles[from], func(thing testclient.Thing) bool { return thing.Creature == sellerID })
	if stack < 0 {
		t.Fatal("Buyer doesn't see the seller before step")
	}
	move := func(e testclient.Event) bool {
		return e.Op == 0x6D && e.Old == from && e.Pos == dest && e.Stack == stack
	}
	remove := func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == dest && e.ID == sellerID }
	cancelled := matchesGameText(enums.MSG_STATUS_SMALL, "Trade cancelled.")
	closeTrade := matchesGameOpcode(0x7F)
	poff := func(e testclient.Event) bool {
		return e.Op == 0x83 && e.Pos == dest && e.Value == uint32(enums.MAGIC_EFFECT_POFF)
	}
	finished := matchesGameText(enums.MSG_INFO_DESCR, after)
	start := len(buyer.Hist)
	if err := seller.Move(position.EAST); err != nil {
		t.Fatal(err)
	}
	if _, err := buyer.Wait(remove, 4*time.Second); err != nil {
		t.Fatalf("buyer did not see the seller removed: %v; %s", err, formatGameEventHistory(buyer.Hist[start:]))
	}
	if err := seller.ExpectClosed(4 * time.Second); err != nil {
		t.Fatalf("player session removed: %v", err)
	}

	hist := buyer.Hist[start:]
	// The callback returns before the departure runs. The departure closes the trade first,
	// and the logout effect follows the commit, just before the creature disappears.
	requireGameEventSequence(t, "cancellation in motion callback", hist,
		move, matchesGameText(enums.MSG_INFO_DESCR, before), finished, cancelled, closeTrade, poff, remove)
	for _, pred := range []func(testclient.Event) bool{poff, cancelled, closeTrade, remove} {
		count := 0
		for _, event := range hist {
			if pred(event) {
				count++
			}
		}
		if count != 1 {
			t.Errorf("expected one event of each type in cancellation: %s", formatGameEventHistory(hist))
		}
	}
	t.Logf("sequence observed by the trade partner: %s", formatGameEventHistory(hist))

	w.onQueue(func(g *world.Game) {
		tile := g.Map.TileAt(dest)
		if g.CreatureByID(sellerID) != nil || g.PlayerByName("Alice") != nil ||
			slices.ContainsFunc(tile.Creatures(), func(c *world.Creature) bool { return c.ID() == sellerID }) {
			t.Error("player removed is still in the list or in the tile")
		}
		if g.HouseByID(95).Owner() != 11 {
			t.Error("removal cancellation changed the owner of the house")
		}
	})
}

func TestHouseTradeRejectsDistantPartnerSQLite860(t *testing.T) {
	var far, near position.Position
	alice, bob := levelEightKnight, levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	bob.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{config: "\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n", place: placeObservedGameCharacters(alice, bob, [][2]int32{{3, 0}, {4, 0}}, func(_ *Server, x, y, z int32) { near = gameTestPosition(x+3, y, z); far = gameTestPosition(x+4, y, z) }), preBoot: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO houses (id,world_id,owner,name) VALUES (95,0,11,'Snowcapped Street 2')`)
	}, seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (21,300,102,2148,1,X'')`)
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	teleport := func(p position.Position) {
		t.Helper()
		var result enums.ReturnValue
		w.onQueue(func(g *world.Game) { result = g.TeleportThing(&g.PlayerByName("Bob").Creature, nil, p, false, true) })
		if result != enums.RET_NOERROR {
			t.Fatalf("Teleportation: %v", result)
		}
		w.settle()
	}
	teleport(far)
	start := len(a.Hist)
	if err := a.Say(enums.SPEAK_SAY, "alana grav Bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "Trade player is too far away." }, 4*time.Second); err != nil {
		t.Fatalf("four tiles: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	requireObservedMagicEffect(t, a.Hist[start:], uint32(enums.MAGIC_EFFECT_POFF))
	rejectMatchingGameEvents(t, "no document from four tiles away", a.Hist[start:], func(e testclient.Event) bool { return e.Op == 0x7D })
	teleport(near)
	if err := a.Say(enums.SPEAK_SAY, "alana grav Bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7D }, 4*time.Second); err != nil {
		t.Fatalf("three tiles: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	if err := b.UseItem(testclient.InventoryPos(3), gameTestItemSprite(w.gameSessionFixture, 1988), 0, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x6E }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	mark := len(b.Hist)
	if err := b.RequestTrade(testclient.ContainerPos(3, 0), gameTestItemSprite(w.gameSessionFixture, 2148), 0, a.V.Self); err != nil {
		t.Fatal(err)
	}
	w.settle()
	rejectMatchingGameEvents(t, "counteroffer to three tiles", b.Hist[mark:], func(e testclient.Event) bool { return e.Op == 0x7D })
}

func TestHouseTradeResetsAcceptanceWhenCounterofferChanges860(t *testing.T) {
	var floor position.Position
	alice, bob := levelEightKnight, levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	bob.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{config: "\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n", place: placeObservedGameCharacters(alice, bob, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { floor = gameTestPosition(x+1, y, z) }), preBoot: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO houses (id,world_id,owner,name) VALUES (95,0,11,'Snowcapped Street 2')`)
	}, seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (21,300,102,2148,1,X'')`)
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	bag, coin := gameTestItemSprite(w.gameSessionFixture, 1988), gameTestItemSprite(w.gameSessionFixture, 2148)
	if err := b.UseItem(testclient.InventoryPos(3), bag, 0, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x6E, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.Say(enums.SPEAK_SAY, "alana grav Bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7D, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := b.RequestTrade(testclient.InventoryPos(3), bag, 0, a.V.Self); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x7D, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.AcceptTrade(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	if err := b.Throw(testclient.ContainerPos(3, 0), coin, 0, floor, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x7F, 4*time.Second); err != nil {
		t.Fatalf("Amendment did not close the exchange: %v", err)
	}
	w.settle()
	var owner uint32
	w.onQueue(func(g *world.Game) { owner = g.HouseByID(95).Owner() })
	if owner != 11 {
		t.Fatalf("change transferred home to %d", owner)
	}
	var stored uint32
	if err := w.db.QueryRow(`SELECT owner FROM houses WHERE id=95 AND world_id=0`).Scan(&stored); err != nil || stored != 11 {
		t.Fatalf("Owner SQL=%d error=%v", stored, err)
	}
}

func TestHouseTradeDisabledByConfig860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{config: "\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = false\n", place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil), preBoot: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO houses (id,world_id,owner,name) VALUES (95,0,11,'Snowcapped Street 2')`)
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	markA, markB := len(a.Hist), len(b.Hist)
	if err := a.Say(enums.SPEAK_SAY, "alana grav Bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "alana grav Bob" }, 4*time.Second); err != nil {
		t.Fatalf("speech did not arrive: %v; %s", err, formatGameEventHistory(b.Hist))
	}
	w.settle()
	rejectMatchingGameEvents(t, "no trade for seller", a.Hist[markA:], func(e testclient.Event) bool { return e.Op == 0x7D })
	rejectMatchingGameEvents(t, "no trade for buyer", b.Hist[markB:], func(e testclient.Event) bool { return e.Op == 0x7D })
	var owner uint32
	w.onQueue(func(g *world.Game) { owner = g.HouseByID(95).Owner() })
	if owner != 11 {
		t.Fatalf("Amended owner: %d", owner)
	}
}

func TestHouseTradeCancelsWhenPartnerMoves860(t *testing.T) {
	aSpec, bSpec := levelEightKnight, levelEightKnight
	aSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	bSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{config: "\nhouseRentPeriod = 'never'\nbuyableAndSellableHouses = true\n", place: placeObservedGameCharacters(aSpec, bSpec, [][2]int32{{-2, 0}, {-3, 0}}, nil), preBoot: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO houses (id,world_id,owner,name) VALUES (95,0,11,'Snowcapped Street 2')`)
	}, seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (21,300,102,2148,1,X'')`)
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	if err := a.Say(enums.SPEAK_SAY, "alana grav Bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7D, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := b.UseItem(testclient.InventoryPos(3), gameTestItemSprite(w.gameSessionFixture, 1988), 0, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x6E, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := b.RequestTrade(testclient.ContainerPos(3, 0), gameTestItemSprite(w.gameSessionFixture, 2148), 0, a.V.Self); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x7D, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.AcceptTrade(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	for i := 0; i < 2; i++ {
		var before position.Position
		w.onQueue(func(g *world.Game) { before = g.PlayerByName("Bob").Position() })
		if err := b.Move(position.WEST); err != nil {
			t.Fatal(err)
		}
		if _, err := b.WaitOp(0x6D, 4*time.Second); err != nil {
			t.Fatalf("Bob did not walk: %v", err)
		}
		var after position.Position
		w.onQueue(func(g *world.Game) { after = g.PlayerByName("Bob").Position() })
		if after.X+1 != before.X || after.Y != before.Y {
			t.Fatalf("Bob did not walk: %v -> %v", before, after)
		}
	}
	if _, err := a.WaitOp(0x7F, 4*time.Second); err != nil {
		t.Fatalf("closing Alice: %v", err)
	}
	if _, err := b.WaitOp(0x7F, 4*time.Second); err != nil {
		t.Fatalf("closing Bob: %v", err)
	}
	var owner, coins uint32
	w.onQueue(func(g *world.Game) {
		owner = g.HouseByID(95).Owner()
		coins = g.PlayerByName("Bob").ItemCount(2148, -1)
	})
	if owner != 11 || coins != 1 {
		t.Fatalf("Owner=%d coins=%d", owner, coins)
	}
}

func TestTradeListsNestedItemsInOrder860(t *testing.T) {
	aSpec, bSpec := levelEightKnight, levelEightKnight
	aSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	bSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(aSpec, bSpec, nil, nil), seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,1987,1,X''),(11,301,101,2544,1,X''),(11,302,300,2148,1,X''),(21,300,102,2148,1,X'')`)
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	bag := gameTestItemSprite(w.gameSessionFixture, 1988)
	if err := a.RequestTrade(testclient.InventoryPos(3), bag, 0, b.V.Self); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7D, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := b.UseItem(testclient.InventoryPos(3), bag, 0, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x6E, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := b.RequestTrade(testclient.ContainerPos(3, 0), gameTestItemSprite(w.gameSessionFixture, 2148), 0, a.V.Self); err != nil {
		t.Fatal(err)
	}
	e, err := b.WaitOp(0x7E, 4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]uint16, len(e.TradeItems))
	for i, it := range e.TradeItems {
		got[i] = it.ClientID
	}
	want := []uint16{bag, gameTestItemSprite(w.gameSessionFixture, 1987), gameTestItemSprite(w.gameSessionFixture, 2544), gameTestItemSprite(w.gameSessionFixture, 2148)}
	if !slices.Equal(got, want) {
		t.Fatalf("7E in width: %v; expected %v", got, want)
	}
}

func TestTradeRejectsOverOneHundredItems860(t *testing.T) {
	aSpec := levelEightKnight
	aSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(aSpec, levelEightKnight, nil, nil), seed: func(t *testing.T, d *sql.DB) {
		for bag := 0; bag < 5; bag++ {
			sid := 300 + bag
			execFixtureSQL(t, d, fmt.Sprintf(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,%d,101,1988,1,X'')`, sid))
			for i := 0; i < 19; i++ {
				execFixtureSQL(t, d, fmt.Sprintf(`INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,%d,%d,2467,1,X'')`, 400+bag*19+i, sid))
			}
		}
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	mark := len(a.Hist)
	if err := a.RequestTrade(testclient.InventoryPos(3), gameTestItemSprite(w.gameSessionFixture, 1988), 0, b.V.Self); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Text == "You cannot trade more than 100 items."
	}, 4*time.Second); err != nil {
		t.Fatalf("refusal 101 items: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.settle()
	rejectMatchingGameEvents(t, "no window for 101 items", a.Hist[mark:], func(e testclient.Event) bool { return e.Op == 0x7D })
}

func TestTradeAppliesReachAndSightRules860(t *testing.T) {
	for _, kind := range []string{"wall", "floor"} {
		t.Run(kind, func(t *testing.T) {
			spec := levelEightKnight
			spec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
			base := placeObservedGameCharacters(spec, spec, [][2]int32{{-2, 0}}, nil)
			w := startObservedGame(t, observedGameConfig{place: func(s *Server) []gameTestCharacter {
				p := base(s)
				if p != nil {
					p[1].pos.X--
				}
				return p
			}, seed: func(t *testing.T, d *sql.DB) {
				execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,2148,1,X''),(21,300,102,2152,1,X'')`)
			}})
			a, b := w.clients["Alice"], w.clients["Bob"]
			for _, c := range []*testclient.Game{a, b} {
				if err := c.UseItem(testclient.InventoryPos(3), gameTestItemSprite(w.gameSessionFixture, 1988), 0, 3); err != nil {
					t.Fatal(err)
				}
				if _, err := c.WaitOp(0x6E, 4*time.Second); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.RequestTrade(testclient.ContainerPos(3, 0), gameTestItemSprite(w.gameSessionFixture, 2148), 0, b.V.Self); err != nil {
				t.Fatal(err)
			}
			if _, err := a.WaitOp(0x7D, 4*time.Second); err != nil {
				t.Fatal(err)
			}
			if err := b.RequestTrade(testclient.ContainerPos(3, 0), gameTestItemSprite(w.gameSessionFixture, 2152), 0, a.V.Self); err != nil {
				t.Fatal(err)
			}
			if _, err := b.WaitOp(0x7D, 4*time.Second); err != nil {
				t.Fatal(err)
			}
			w.settle()
			if kind == "wall" {
				var wall uint16
				var wallItem *world.Item
				w.onQueue(func(g *world.Game) {
					g.Items.ForEach(func(it *items.ItemType) {
						if wall == 0 && it.BlockProjectile && !it.IsGroundTile() {
							wall = it.ID
						}
					})
					p := g.PlayerByName("Alice").Position()
					wallItem = g.CreateItem(wall, 1)
					g.Map.GetTile(int32(p.X)-1, int32(p.Y), int32(p.Z)).InternalAddItem(wallItem)
				})
				if wall == 0 {
					t.Fatal("no wall in the catalog")
				}
				start := len(a.Hist)
				if err := a.AcceptTrade(); err != nil {
					t.Fatal(err)
				}
				if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "Creature is not reachable." }, 4*time.Second); err != nil {
					t.Fatalf("without refusal of line: %v; %s", err, formatGameEventHistory(a.Hist[start:]))
				}
				if err := b.AcceptTrade(); err != nil {
					t.Fatal(err)
				}
				w.settle()
				var ac, bc uint32
				w.onQueue(func(g *world.Game) {
					ac = g.PlayerByName("Alice").ItemCount(2148, -1)
					bc = g.PlayerByName("Bob").ItemCount(2152, -1)
				})
				if ac != 1 || bc != 1 {
					t.Fatalf("Locked line transferred coins %d/%d", ac, bc)
				}
				w.onQueue(func(g *world.Game) {
					if g.RemoveItem(wallItem, 1) != enums.RET_NOERROR {
						t.Error("wall removal")
					}
				})
				markA, markB := len(a.Hist), len(b.Hist)
				if err := b.AcceptTrade(); err != nil {
					t.Fatal(err)
				}
				w.settle()
				rejectMatchingGameEvents(t, "first accepted after unlocking Alice", a.Hist[markA:], func(e testclient.Event) bool { return e.Op == 0x7F })
				rejectMatchingGameEvents(t, "first accepted after unlocking Bob", b.Hist[markB:], func(e testclient.Event) bool { return e.Op == 0x7F })
				if err := a.AcceptTrade(); err != nil {
					t.Fatal(err)
				}
			} else {
				var dest position.Position
				found := false
				w.onQueue(func(g *world.Game) {
					p := g.PlayerByName("Bob")
					at := p.Position()
					clean := unoccupiedCombatTile(w.s)
					for _, dz := range []int32{-1, 1} {
						z := int32(at.Z) + dz
						for dx := int32(-2); dx <= 2 && !found; dx++ {
							for dy := int32(-2); dy <= 2 && !found; dy++ {
								x, y := int32(at.X)+dx, int32(at.Y)+dy
								if z >= 0 && clean(x, y, z) && position.AreInRange2(2, 2, g.PlayerByName("Alice").Position(), gameTestPosition(x, y, z)) {
									q := gameTestPosition(x, y, z)
									if g.TeleportThing(&p.Creature, nil, q, false, true) == enums.RET_NOERROR {
										dest = q
										found = true
									}
								}
							}
						}
					}
				})
				if !found {
					t.Fatal("no valid destination on another floor")
				}
				if dest.Z == a.V.Pos.Z {
					t.Fatalf("Same floor: %v", dest)
				}
			}
			if _, err := a.WaitOp(0x7F, 4*time.Second); err != nil {
				t.Fatalf("Alice did not receive the trade window close packet: %v", err)
			}
			if _, err := b.WaitOp(0x7F, 4*time.Second); err != nil {
				t.Fatalf("Bob did not receive the trade window close packet: %v", err)
			}
			var aliceCoin, bobCoin uint32
			w.onQueue(func(g *world.Game) {
				aliceCoin = g.PlayerByName("Alice").ItemCount(2148, -1)
				bobCoin = g.PlayerByName("Bob").ItemCount(2152, -1)
			})
			want := uint32(1)
			if kind == "wall" {
				want = 0
			}
			if aliceCoin != want || bobCoin != want {
				t.Fatalf("closing original currencies %d/%d, expected %d", aliceCoin, bobCoin, want)
			}
		})
	}
}
