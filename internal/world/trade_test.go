// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestTradeFromHouseTileIsDurable(t *testing.T) {
	for _, tc := range []struct {
		name        string
		quarantined bool
		wantTile    int64
		wantBuyer   int64
	}{
		{name: "committed", wantBuyer: 1},
		{name: "quarantined", quarantined: true, wantTile: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, h, _ := newHouseScenario(t, "useHouseDataStorage = false\n")
			d, store, writer := crashStore(t, &crashAt{}, false)
			execWorldFixtureSQL(t, d, "UPDATE houses SET owner = 1 WHERE id = 1")
			s.must(func() {
				g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
				g.SetPersistence(store)
				g.saves.transfer = writer
				h.owner = seller.guid
				teleportHouseScenarioPlayer(t, g, buyer, pos(109, 105, 7))
				at := pos(111, 106, 7)
				coin := placeItem(t, g, at, goldCoin)
				giveBackpackWithItems(t, g, seller)
				sword := mustItem(t, g, 2376, 1)
				giveBackpackWithItems(t, g, buyer, sword)
				if !g.saveHouseItems() {
					t.Fatal("could not seed the house")
				}
				tile := g.Map.TileAt(at)
				stack := int16(tile.clientIndexOfItem(coin, seller))
				g.PlayerRequestTrade(seller.id, at, stack, buyer.id, coin.Type().ClientID)
				if seller.trade.item != coin || !g.startTrade(buyer, seller, sword, nil) {
					t.Fatal("could not open the trade")
				}
				h.quarantined = tc.quarantined
				if tc.quarantined {
					if _, ret := g.prepareTradeMove(buyer, coin); ret != enums.RET_NOTPOSSIBLE {
						t.Fatalf("quarantined trade returned %v, want RET_NOTPOSSIBLE", ret)
					}
				}
				g.PlayerAcceptTrade(seller.id)
				g.PlayerAcceptTrade(buyer.id)
				if tc.quarantined && coin.tile != tile {
					t.Fatal("the trade moved an item out of a quarantined house")
				}
			})
			rows := storedCoins(t, d)
			if rows.tile != tc.wantTile || rows.bob != tc.wantBuyer || rows.total() != 1 {
				t.Errorf("stored coins: house=%d, buyer=%d, total=%d", rows.tile, rows.bob, rows.total())
			}
		})
	}
}

type containerOfferState struct {
	name  string
	items []*Item
	ack   bool
}

type containerOfferCaptureClient struct {
	*recClient
	offers []containerOfferState
}

func (c *containerOfferCaptureClient) SendTradeItem(name string, items []*Item, ack bool) {
	c.offers = append(c.offers, containerOfferState{name, slices.Clone(items), ack})
}

func TestContainerTradeOrder(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
	alice := &containerOfferCaptureClient{recClient: s.login("Alice", 10)}
	beto := &containerOfferCaptureClient{recClient: s.login("Beto", 20)}
	s.do(func() {
		g, a, b := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
		a.client, b.client = alice, beto
		group := *b.group
		group.CustomFlags |= 1 << enums.PlayerCustomFlag_CanSeeItemDetails
		b.group = &group

		root, empty, left, right, deep := g.CreateItem(1988, 0), g.CreateItem(1988, 0),
			g.CreateItem(1988, 0), g.CreateItem(1988, 0), g.CreateItem(1988, 0)
		nestedEmpty := g.CreateItem(1988, 0)
		first, middle, last := g.CreateItem(2148, 1), g.CreateItem(2148, 1), g.CreateItem(2148, 1)
		first.SetActionID(101)
		last.SetActionID(202)
		children := []*Item{left, nestedEmpty, right, first}
		for _, it := range children {
			root.AddItem(it)
		}
		left.AddItem(deep)
		right.AddItem(middle)
		deep.AddItem(last)
		g.addThing(nil, cyl{p: a}, int32(SLOT_BACKPACK), root)
		g.addThing(nil, cyl{p: b}, int32(SLOT_BACKPACK), empty)
		if !g.startTrade(a, b, root, nil) || !g.startTrade(b, a, empty, nil) {
			t.Error("failure to start switch")
			return
		}

		full := []*Item{root, left, nestedEmpty, right, first, deep, middle, last}
		isOffer := func(o containerOfferState, name string, items []*Item, ack bool) bool {
			return o.name == name && o.ack == ack && slices.Equal(o.items, items)
		}
		if len(alice.offers) != 2 || !isOffer(alice.offers[0], "Alice", full, true) ||
			!isOffer(alice.offers[1], "Beto", []*Item{empty}, false) {
			t.Error("offers sent to Alice out of order or without the root")
		}
		if len(beto.offers) != 2 || !isOffer(beto.offers[0], "Beto", []*Item{empty}, true) ||
			!isOffer(beto.offers[1], "Alice", full, false) {
			t.Error("offers sent to Beto out of order or without the root")
		}
		mark := len(beto.events())
		g.PlayerLookInTrade(b.id, true, 4)
		g.PlayerLookInTrade(b.id, false, 1)
		g.PlayerLookInTrade(b.id, true, 7)
		g.PlayerLookInTrade(b.id, true, 8)
		g.PlayerLookInTrade(b.id, true, 4)
		const coinDescription = "You see a gold coin.\nIt weighs 0.10 oz.\n"
		wantEvents(t, "descriptions by offer index", since(beto.recClient, mark), []string{
			infoText(coinDescription + "ItemID: [2148], ActionID: [101]."),
			infoText(coinDescription + "ItemID: [2148], ActionID: [202]."),
			infoText(coinDescription + "ItemID: [2148], ActionID: [101]."),
		})
		if tradeItems(nil) != nil || !slices.Equal(tradeItems(root), full) ||
			!slices.Equal(root.Contents(), children) || last.parentContainer() != deep {
			t.Error("exchange queries changed the tree or sequence of items")
		}
	})
}

func TestCrashRecoveryDeedSale(t *testing.T) { sweepCrashes(t, crashDeedSale) }

func TestHouseTradeConsumesTransferDocument(t *testing.T) {
	for _, guild := range []bool{false, true} {
		name := "casa"
		if guild {
			name = "hall"
		}
		t.Run(name, func(t *testing.T) {
			s := newScenario(t, "houseRentPeriod = 'never'\nguildHalls = true\nbuyableAndSellableHouses = true")
			s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
			s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
			s.login("Alice", 10)
			s.login("Beto", 20)
			s.do(func() {
				g, seller, buyer := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
				h := g.Houses.Get(95, true)
				h.name, h.guild = "Test House", guild
				oldOwner, newOwner := seller.guid, buyer.guid
				if guild {
					seller.guildID, buyer.guildID = 11, 22
					seller.guildLevel, buyer.guildLevel = enums.GUILDLEVEL_LEADER, enums.GUILDLEVEL_LEADER
					oldOwner, newOwner = seller.guildID, buyer.guildID
				}
				h.setOwner(oldOwner)
				for _, p := range []*Player{seller, buyer} {
					g.addThing(nil, cyl{p: p}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
				}
				coin := g.CreateItem(2148, 1)
				g.addThing(nil, cyl{c: buyer.inventory[SLOT_BACKPACK]}, indexWhereever, coin)
				if g.TalkFunction("housesell", &seller.Creature, "alana grav", buyer.name) {
					t.Error("houseSell consumed the speech")
				}
				if seller.trade.item == nil || seller.trade.item.ID != uint16(enums.ITEM_HOUSE_TRANSFER) {
					t.Error("The transfer document was missing.")
					return
				}
				g.PlayerCloseTrade(buyer.id)
				if h.owner != oldOwner || len(seller.transferContainer.Contents()) != 0 || seller.transferContainer.parentPlayer() != nil {
					t.Error("cancellation changed owner or left document")
				}
				g.HouseSell(seller, buyer.name)
				g.startTrade(buyer, seller, coin, nil)
				g.PlayerAcceptTrade(seller.id)
				if h.owner != oldOwner {
					t.Error("first accepted changed owner")
				}
				g.PlayerAcceptTrade(buyer.id)
				if h.owner != newOwner || seller.itemTypeCount(2148, -1) != 1 || len(seller.transferContainer.Contents()) != 0 || seller.transferContainer.parentPlayer() != nil || buyer.itemTypeCount(uint16(enums.ITEM_HOUSE_TRANSFER), -1) != 0 {
					t.Errorf("Exchange: Owner %d, Expected %d, Coins in the Seller %d", h.owner, newOwner, seller.itemTypeCount(2148, -1))
				}
			})
		})
	}
}

func exchangeTestTradeItems(t *testing.T, g *Game, a, b *Player) (*Item, *Item) {
	t.Helper()
	offer := func(p *Player) *Item {
		for _, it := range p.inventory {
			if it != nil {
				return it
			}
		}
		t.Fatalf("missing offer for %s", p.name)
		return nil
	}
	left, right := offer(a), offer(b)
	if !g.startTrade(a, b, left, nil) || !g.startTrade(b, a, right, nil) {
		t.Fatal("could not open both trade offers")
	}
	g.PlayerAcceptTrade(a.id)
	g.PlayerAcceptTrade(b.id)
	return left, right
}

func TestTradeConservesPersistedItemsAfterRejectedSave(t *testing.T) {
	t.Run("Store", func(t *testing.T) {
		s, store, _ := newItemConservationScenario(t)
		assertPersistedTradeRollback(t, s, func(p *Player) persist.PlayerRecord { return store.get(p.guid) }, func(a *Player) {
			store.failGUID, store.rejectPlayer = a.guid, 1
		}, func() {
			if store.playerFailures != 1 {
				t.Fatal("trade did not reach the injected save failure")
			}
		})
	})
	t.Run("SQLite", func(t *testing.T) {
		s, _, _ := newItemConservationScenario(t)
		d, store := newTradeSQLiteStore(t)
		s.must(func() {
			s.g.SetPersistence(store)
			s.g.saves.transfer = fixtureTransfer(d, false, false)
		})
		assertPersistedTradeRollback(t, s, func(p *Player) persist.PlayerRecord { return loadWorldFixturePlayer(t, store, p.name) }, func(_ *Player) {
			// Reject Alice only after the new bag has reached Bob's rows in the transaction.
			execWorldFixtureSQL(t, d, `CREATE TRIGGER reject_second_trade_write BEFORE INSERT ON player_items
				WHEN NEW.player_id = 1 AND EXISTS (SELECT 1 FROM player_items WHERE player_id = 2 AND itemtype = 1988)
				BEGIN SELECT RAISE(ABORT, 'trade item write rejected'); END`)
		}, func() {
			execWorldFixtureSQL(t, d, "DROP TRIGGER reject_second_trade_write")
		})
	})
}

func newTradeSQLiteStore(t *testing.T) (db.Source, testStore) {
	t.Helper()
	d, store := newSQLiteWorldFixtureStore(t)
	dbtest.AddAccount(t, d, dbtest.Account{ID: 20, Name: "bob-account", Password: "pw"})
	dbtest.AddPlayer(t, d, dbtest.Player{ID: 2, AccountID: 20, Name: "Bob", Vocation: 4})
	return d, store
}

func assertPersistedTradeRollback(t *testing.T, s *scenario, load func(*Player) persist.PlayerRecord, reject func(*Player), clearRejection func()) {
	t.Helper()
	s.must(func() {
		g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
		bag := equip(t, g, a, SLOT_BACKPACK, 1988, 1)
		purse := mustItem(t, g, 1987, 1)
		purse.internalAddThing(mustItem(t, g, 2148, 17))
		bag.internalAddThing(purse)
		sword := equip(t, g, b, SLOT_LEFT, 2383, 1)
		if !a.Save(false) || !b.Save(false) {
			t.Fatal("could not save the initial offers")
		}
		durable := func(p *Player) worldItemLedger {
			l := worldItemLedger{units: make(map[uint16]uint64)}
			l.addRecord(g, load(p).Inventory)
			return l
		}
		alice, bob := durable(a), durable(b)
		if alice.gold != 17 || alice.units[1988] != 1 || alice.units[1987] != 1 || bob.units[2383] != 1 {
			t.Fatalf("unexpected initial inventories: Alice %v, Bob %v", alice.units, bob.units)
		}
		check := func(owner *Player, offer *Item, want worldItemLedger) {
			t.Helper()
			if got := durable(owner); !got.equal(want) {
				t.Errorf("%s's stored quantities and gold = %v / %d; want %v / %d", owner.name, got.units, got.gold, want.units, want.gold)
			}
			if offer.HoldingPlayer() != owner || owner.trade.phase != tradeNone {
				t.Errorf("%s does not hold item %d after the trade closed", owner.name, offer.ID)
			}
		}
		reject(a)
		exchangeTestTradeItems(t, g, a, b)
		check(a, bag, alice)
		check(b, sword, bob)
		clearRejection()
		exchangeTestTradeItems(t, g, a, b)
		check(a, sword, bob)
		check(b, bag, alice)
	})
}

func TestHouseTradeConsumesPersistedDocument(t *testing.T) {
	s, _ := combatScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true",
		cfx{"Alice", pos(105, 105, 7), 4}, cfx{"Bob", pos(106, 105, 7), 4})
	d, store := newTradeSQLiteStore(t)
	execWorldFixtureSQL(t, d, "INSERT INTO houses (id, owner, name) VALUES (95, 1, 'House')")
	s.must(func() {
		g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
		g.SetPersistence(store)
		g.saves.transfer = fixtureTransfer(d, false, false)
		house := g.Houses.Get(95, true)
		house.setOwner(seller.guid)
		giveBackpackWithItems(t, g, seller)
		coins := mustItem(t, g, goldCoin, 17)
		nested := mustItem(t, g, 1987, 1)
		nested.internalAddThing(coins)
		giveBackpackWithItems(t, g, buyer, nested)
		g.HouseSell(seller, buyer.name)
		doc := seller.trade.item
		if doc == nil || !g.startTrade(buyer, seller, coins, nil) {
			t.Fatal("could not start the house trade")
		}
		g.PlayerAcceptTrade(seller.id)
		g.PlayerAcceptTrade(buyer.id)
		if house.owner != buyer.guid || !doc.IsRemoved() || seller.itemTypeCount(goldCoin, -1) != 17 {
			t.Fatal("house trade did not complete in memory")
		}
	})
	if got := dbtest.Count(t, d, "SELECT owner AS n FROM houses WHERE id = 95"); got != 2 {
		t.Errorf("stored house owner = %d; want 2", got)
	}
	if got := dbtest.Count(t, d, "SELECT count(*) AS n FROM player_items WHERE itemtype = 1968"); got != 0 {
		t.Errorf("stored copy of consumed house deed: %d", got)
	}
	if got := dbtest.Count(t, d, "SELECT COALESCE(SUM(count), 0) AS n FROM player_items WHERE player_id = 1 AND itemtype = 2148"); got != 17 {
		t.Errorf("stored gold for seller = %d; want 17", got)
	}
}

func TestHouseTradeKeepsDocumentOnOwnerSaveFailure(t *testing.T) {
	s, _ := combatScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true",
		cfx{name: "Alice", at: pos(105, 105, 7)}, cfx{name: "Bob", at: pos(106, 105, 7)})
	s.must(func() {
		g, seller, buyer := s.g, s.pl("Alice"), s.pl("Bob")
		store := newHouseStore(s.store)
		g.SetPersistence(store)
		house := g.Houses.Get(95, true)
		house.setOwner(seller.guid)

		coin := mustItem(t, g, goldCoin, 1)
		giveBackpackWithItems(t, g, seller)
		giveBackpackWithItems(t, g, buyer, coin)
		g.HouseSell(seller, buyer.name)
		doc := seller.trade.item
		if doc == nil || !g.startTrade(buyer, seller, coin, nil) {
			t.Error("could not start the house trade")
			return
		}

		store.saveHouseFail = true
		g.PlayerAcceptTrade(seller.id)
		g.PlayerAcceptTrade(buyer.id)
		if len(store.saveHouse) != 1 || store.saveHouse[0].Owner != buyer.guid {
			t.Error("trade did not attempt to save the buyer as owner")
		}
		if doc.HoldingPlayer() == buyer || house.owner != seller.guid || coin.HoldingPlayer() != buyer {
			t.Error("failed owner save did not roll the whole trade back")
		}
		if seller.transferContainer.parentPlayer() != nil || seller.trade.phase != tradeNone || buyer.trade.phase != tradeNone {
			t.Error("failed owner save left the trade active")
		}
	})
}

type tradeCloseCaptureClient struct {
	*recClient
	beforeClose func()
}

func (c *tradeCloseCaptureClient) SendCloseTrade() {
	c.beforeClose()
	c.recClient.SendCloseTrade()
}

func TestContainerTradeNotifications(t *testing.T) {
	for _, tc := range []struct {
		name, operation, offer, seller string
		transfer, closes               bool
	}{
		{name: "add-content", operation: "add", offer: "box", seller: "Bob", closes: true},
		{name: "add-descendant-offer", operation: "add", offer: "descendant", seller: "Bob"},
		{name: "add-distant", operation: "add", offer: "box", seller: "Davi"},
		{name: "remove-offer", operation: "remove", offer: "item", seller: "Bob", closes: true},
		{name: "remove-with-nested-offer", operation: "remove", offer: "nested", seller: "Bob", closes: true},
		{name: "remove-distant", operation: "remove", offer: "item", seller: "Davi"},
		{name: "remove-during-transfer", operation: "remove", offer: "item", seller: "Bob", transfer: true},
		{name: "partial-removal", operation: "partial", offer: "item", seller: "Bob", closes: true},
		{name: "replace-with-nested-offer", operation: "replace", offer: "nested", seller: "Bob", closes: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := combatScenario(t, "",
				cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4},
				cfx{"Clara", pos(112, 105, 7), 4}, cfx{"Davi", pos(113, 105, 7), 4})
			s.must(func() {
				g, alice, clara := s.g, s.pl("Alice"), s.pl("Clara")
				box := placeItem(t, g, alice.Position(), bagID)
				item := mustItem(t, g, arrowsID, 2)
				var offer *Item
				switch tc.offer {
				case "box":
					offer = box
				case "item":
					offer = item
				case "descendant", "nested":
					inner := mustItem(t, g, bagID, 1)
					offer = mustItem(t, g, goldCoin, 1)
					inner.internalAddThing(offer)
					if tc.offer == "descendant" {
						item = inner
					} else {
						box.internalAddThing(inner)
					}
				}
				if tc.operation != "add" {
					box.internalAddThing(item)
				}
				viewer := &recClient{name: "cast"}
				alice.cast.viewers = []*castViewer{{client: viewer, owner: alice}}
				defer func() { alice.cast.viewers = nil }()
				alice.addContainer(7, box)
				alice.addContainer(2, box)
				clara.addContainer(4, box)
				s.pl("Davi").addContainer(5, box)
				clients["cast"] = viewer

				seller := s.pl(tc.seller)
				// The out-of-range offer isolates event delivery from the trade distance check.
				if !g.startTrade(seller, clara, offer, nil) {
					t.Fatal("the exchange did not open")
				}
				if tc.transfer {
					seller.trade.phase, clara.trade.phase = tradeTransfer, tradeTransfer
				}
				typ := item.ID
				packet := func(cid uint8) string {
					switch tc.operation {
					case "add":
						return fmt.Sprintf("addcont:%d:%d", cid, typ)
					case "remove":
						return fmt.Sprintf("remcont:%d:0", cid)
					default:
						return fmt.Sprintf("updcont:%d:0:%d", cid, typ)
					}
				}
				packets := map[string][]string{
					"Alice": {packet(7), packet(2)}, "Clara": {packet(4)}, "cast": {packet(7), packet(2)},
				}
				marks := make(map[string]int)
				for name, client := range clients {
					marks[name] = len(client.events())
				}
				checkPackets := func() {
					for name, client := range clients {
						wantEvents(t, name, only(since(client, marks[name]), "addcont:", "updcont:", "remcont:"), packets[name])
					}
				}
				for _, p := range []*Player{seller, clara} {
					p.client = &tradeCloseCaptureClient{clients[p.name], checkPackets}
				}
				switch tc.operation {
				case "add":
					if !g.addThing(nil, cyl{c: box}, indexWhereever, item) {
						t.Fatal("insert failed")
					}
				case "remove", "partial":
					count := int32(-1)
					if tc.operation == "partial" {
						count = 1
					}
					if rv := g.internalRemoveItem(item, count); rv != enums.RET_NOERROR {
						t.Fatalf("removal: %v", rv)
					}
				case "replace":
					g.replaceThing(cyl{c: box}, item, mustItem(t, g, typ, 3))
				}
				checkPackets()
				for name, client := range clients {
					var want []string
					if tc.closes && (name == tc.seller || name == clara.name) {
						want = []string{"text:0x1a:Trade cancelled.", "SendCloseTrade"}
					}
					wantEvents(t, name, only(since(client, marks[name]), "text:0x1a:Trade cancelled.", "SendCloseTrade"), want)
				}
				if (seller.trade.phase == tradeNone) != tc.closes || (clara.trade.phase == tradeNone) != tc.closes {
					t.Error("Final phase of the exchange differs from the notification")
				}
			})
		})
	}
}

func TestInventoryTradeNotifications(t *testing.T) {
	for _, tc := range []struct {
		name, seller, operation string
		transfer, closes        bool
	}{
		{name: "remove-nested-offer", seller: "Alice", operation: "remove", closes: true},
		{name: "remove-by-non-seller", seller: "Bob", operation: "remove"},
		{name: "remove-during-transfer", seller: "Alice", operation: "remove", transfer: true},
		{name: "replace-nested-offer", seller: "Alice", operation: "replace", closes: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				aliceClient, bobClient := clients["Alice"], clients["Bob"]
				aliceClient.verbose = true
				bag := equip(t, g, alice, SLOT_BACKPACK, bagID, 1)
				offer := mustItem(t, g, goldCoin, 1)
				bag.internalAddThing(offer)
				seller, partner := alice, bob
				if tc.seller == "Bob" {
					seller, partner = bob, alice
				}
				if !g.startTrade(seller, partner, offer, nil) {
					t.Fatal("the exchange did not open")
				}
				if tc.transfer {
					seller.trade.phase, partner.trade.phase = tradeTransfer, tradeTransfer
				}
				markAlice, markBob := len(aliceClient.events()), len(bobClient.events())
				wantPacket := "reminv:3"
				if tc.operation == "replace" {
					wantPacket = "updinv:3:1988:1"
				}
				checkPacket := func() {
					wantEvents(t, "Alice's inventory", only(since(aliceClient, markAlice), "reminv:", "updinv:"), []string{wantPacket})
				}
				alice.client = &tradeCloseCaptureClient{aliceClient, checkPacket}
				bob.client = &tradeCloseCaptureClient{bobClient, checkPacket}
				if tc.operation == "replace" {
					g.replaceThing(cyl{p: alice}, bag, mustItem(t, g, bagID, 1))
				} else if rv := g.internalRemoveItem(bag, -1); rv != enums.RET_NOERROR {
					t.Fatalf("removal: %v", rv)
				}
				checkPacket()
				wantEvents(t, "Bob's inventory", only(since(bobClient, markBob), "reminv:", "updinv:"), nil)
				var wantClose []string
				if tc.closes {
					wantClose = []string{"SendCloseTrade"}
				}
				wantEvents(t, "close for Alice", only(since(aliceClient, markAlice), "SendCloseTrade"), wantClose)
				wantEvents(t, "close for Bob", only(since(bobClient, markBob), "SendCloseTrade"), wantClose)
				if (alice.trade.phase == tradeNone) != tc.closes || (bob.trade.phase == tradeNone) != tc.closes {
					t.Error("Final phase of the exchange differs from the notification")
				}
			})
		})
	}
}

func TestContainerListDuringTradeClose(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replace bool
	}{
		{name: "remove"},
		{name: "replace", replace: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				root := placeItem(t, g, alice.Position(), bagID)
				box, old := mustItem(t, g, bagID, 1), mustItem(t, g, bagID, 1)
				offer := mustItem(t, g, goldCoin, 2)
				old.internalAddThing(offer)
				first, last := mustItem(t, g, goldCoin, 3), mustItem(t, g, goldCoin, 4)
				box.internalAddThing(last)
				box.internalAddThing(old)
				box.internalAddThing(first)
				root.internalAddThing(box)
				alice.addContainer(7, box)
				if !g.startTrade(alice, bob, offer, nil) {
					t.Fatal("the exchange did not open")
				}

				var replacement *Item
				during := []*Item{first, old, last}
				after := []*Item{first, last}
				packet := "remcont:7:1"
				delta := -old.Weight()
				boxDuring := box.Weight()
				if tc.replace {
					replacement = mustItem(t, g, goldCoin, 5)
					during = []*Item{first, replacement, old, last}
					after = []*Item{first, replacement, last}
					packet = fmt.Sprintf("updcont:7:1:%d", replacement.ID)
					delta += replacement.Weight()
					boxDuring += delta
				}
				boxAfter, rootDuring := box.Weight()+delta, root.Weight()+delta
				client := clients["Alice"]
				mark := len(client.events())
				calls := 0
				alice.client = &tradeCloseCaptureClient{client, func() {
					calls++
					wantEvents(t, "packet before trade closes", only(since(client, mark), "updcont:", "remcont:"), []string{packet})
					if !slices.Equal(box.Contents(), during) {
						t.Errorf("List during %s: %d items, wanted %d in original positions", tc.name, len(box.Contents()), len(during))
					}
					if old.parentContainer() != box || offer.parentContainer() != old || (replacement != nil && replacement.parentContainer() != box) {
						t.Error("incorrect parent chain during closing")
					}
					if math.Abs(box.Weight()-boxDuring) > 0.000001 || math.Abs(root.Weight()-rootDuring) > 0.000001 {
						t.Errorf("weights during %s: %g container, ancestral %g; wanted %g and %g", tc.name, box.Weight(), root.Weight(), boxDuring, rootDuring)
					}
				}}
				if replacement == nil {
					if ret := g.internalRemoveItem(old, -1); ret != enums.RET_NOERROR {
						t.Fatalf("removal: %d", ret)
					}
				} else {
					g.replaceThing(cyl{c: box}, old, replacement)
				}
				if calls != 1 || alice.trade.phase != tradeNone || bob.trade.phase != tradeNone {
					t.Errorf("close: %d callbacks, phases %d and %d", calls, alice.trade.phase, bob.trade.phase)
				}
				if !slices.Equal(box.Contents(), after) || old.parentContainer() != nil {
					t.Error("the final list still contains the removed item or lost order")
				}
				if math.Abs(box.Weight()-boxAfter) > 0.000001 || math.Abs(root.Weight()-rootDuring) > 0.000001 {
					t.Error("the final mutation left incorrect weights.")
				}
			})
		})
	}
}

func TestCloseTradeTransferWarning(t *testing.T) {
	const warning = "[Warning - Game::internalCloseTrade] TradeState == TRADE_TRANSFER, "
	for _, tc := range []struct {
		name       string
		actor      tradePhase
		partner    tradePhase
		remove     bool
		wantNotice []string
	}{
		{name: "partner-only", actor: tradeAcknowledge, partner: tradeTransfer, wantNotice: []string{warning + "Alice 3, Bob 4"}},
		{name: "actor-only", actor: tradeTransfer, partner: tradeAccept, wantNotice: []string{warning + "Alice 4, Bob 2"}},
		{name: "both", actor: tradeTransfer, partner: tradeTransfer, wantNotice: []string{warning + "Alice 4, Bob 4"}},
		{name: "item-notification", actor: tradeInitiated, partner: tradeTransfer, remove: true, wantNotice: []string{warning + "Alice 1, Bob 4"}},
		{name: "neither", actor: tradeInitiated, partner: tradeAcknowledge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				logs := &logBuf{}
				g.log = slog.New(slog.NewTextHandler(logs, nil))
				box := placeItem(t, g, alice.Position(), bagID)
				offer := mustItem(t, g, goldCoin, 1)
				box.internalAddThing(offer)
				alice.addContainer(7, box)
				a := playerTrade{phase: tc.actor, partner: bob, item: offer}
				b := playerTrade{phase: tc.partner, partner: alice}
				alice.trade, bob.trade = a, b
				amark, bmark := len(clients["Alice"].events()), len(clients["Bob"].events())
				var packet []string
				if tc.remove {
					if ret := g.internalRemoveItem(offer, -1); ret != enums.RET_NOERROR || len(box.Contents()) != 0 {
						t.Fatalf("withdrawal from offer: %d, list with %d items", ret, len(box.Contents()))
					}
					packet = []string{"remcont:7:0"}
				} else {
					g.PlayerCloseTrade(alice.ID())
				}
				wantEvents(t, "notice", logs.lines(), tc.wantNotice)
				wantEvents(t, "removal packet", only(since(clients["Alice"], amark), "remcont:"), packet)
				var closeEvents []string
				if len(tc.wantNotice) == 0 {
					a, b = playerTrade{}, playerTrade{}
					closeEvents = []string{"text:0x1a:Trade cancelled.", "SendCloseTrade"}
				}
				if alice.trade != a || bob.trade != b {
					t.Error("the close attempt changed the state incorrectly")
				}
				wantEvents(t, "close for Alice", only(since(clients["Alice"], amark), "text:", "SendCloseTrade"), closeEvents)
				wantEvents(t, "close for Bob", only(since(clients["Bob"], bmark), "text:", "SendCloseTrade"), closeEvents)
			})
		})
	}
}

type tradeWarningRecorder struct {
	logBuf
	beforeWrite func()
}

func (l *tradeWarningRecorder) Write(line []byte) (int, error) {
	l.beforeWrite()
	return l.logBuf.Write(line)
}

func TestTradeWarningOnItemRemoval(t *testing.T) {
	const warning = "[Warning - Game::internalCloseTrade] TradeState == TRADE_TRANSFER, Alice 1, Bob 4"
	for _, tc := range []struct {
		name                           string
		inventory, descendant, replace bool
	}{
		{name: "tile-offer"},
		{name: "inventory-offer", inventory: true},
		{name: "tile-descendant", descendant: true},
		{name: "inventory-descendant", inventory: true, descendant: true},
		{name: "tile-replace-offer", replace: true},
		{name: "tile-replace-descendant", replace: true, descendant: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				var removed *Item
				alicePacket, bobPacket := []string{"remtile@111,105,7#1"}, []string{"remtile@111,105,7#1"}
				if tc.inventory {
					removed = equip(t, g, alice, SLOT_BACKPACK, bagID, 1)
					alicePacket, bobPacket = []string{"reminv:3"}, nil
				} else {
					removed = placeItem(t, g, pos(111, 105, 7), bagID)
				}
				offer := removed
				if tc.descendant {
					sub := mustItem(t, g, bagID, 1)
					offer = mustItem(t, g, goldCoin, 1)
					sub.internalAddThing(offer)
					removed.internalAddThing(sub)
				}
				if !g.startTrade(alice, bob, offer, nil) {
					t.Fatal("the exchange did not open")
				}
				bob.trade.phase = tradeTransfer
				wantAlice, wantBob := alice.trade, bob.trade
				ac, bc := clients["Alice"], clients["Bob"]
				ac.verbose, bc.verbose = true, true
				am, bm := len(ac.events()), len(bc.events())
				tile := removed.tile
				var replacement *Item
				wantWarnings := []string{warning}
				if tc.replace {
					replacement = mustItem(t, g, goldCoin, 1)
					alicePacket = []string{"updtile:2148@111,105,7#1:1"}
					bobPacket = alicePacket
					if !tc.descendant {
						wantWarnings = append(wantWarnings, warning)
					}
				}
				checkPackets := func() {
					wantEvents(t, "packet for Alice", only(since(ac, am), "remtile@", "reminv:", "updtile:"), alicePacket)
					wantEvents(t, "packet for Bob", only(since(bc, bm), "remtile@", "reminv:", "updtile:"), bobPacket)
				}
				logs := &tradeWarningRecorder{beforeWrite: func() {
					checkPackets()
					if tc.replace && (removed.tile != tile || tile.TopDownItem() != replacement) {
						t.Error("the replacement should publish the new item and keep the old item's parent during the warnings")
					}
				}}
				g.log = slog.New(slog.NewTextHandler(logs, nil))
				if tc.replace {
					g.replaceThing(cyl{t: tile}, removed, replacement)
					if replacement.tile != tile || tile.TopDownItem() != replacement {
						t.Error("the substitute did not stay on the tile")
					}
				} else if ret := g.internalRemoveItem(removed, -1); ret != enums.RET_NOERROR {
					t.Fatalf("removal: %d", ret)
				}
				if removed.HasParent() {
					t.Error("the old item still has a parent")
				}
				checkPackets()
				wantEvents(t, "transfer warning", logs.lines(), wantWarnings)
				if alice.trade != wantAlice || bob.trade != wantBob {
					t.Error("the withdrawal closed the exchange despite the transfer of the partner")
				}
				wantEvents(t, "close for Alice", only(since(ac, am), "SendCloseTrade", "text:"), nil)
				wantEvents(t, "close for Bob", only(since(bc, bm), "SendCloseTrade", "text:"), nil)
			})
		})
	}
}

func TestTradeVetoAndContainerChange(t *testing.T) {
	s := newScenario(t, "")
	s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
	s.store.add("Beto", s.record(2, position.New(107, 105, 7)))
	s.store.add("Clara", s.record(3, position.New(106, 106, 7)))
	wallID := find(t, s.g, "blocks projectiles", func(it *items.ItemType) bool { return it.BlockProjectile && !it.IsGroundTile() })
	s.login("Alice", 10)
	s.login("Beto", 20)
	s.login("Clara", 30)
	s.do(func() {
		g, a, b := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
		bag, coin := g.CreateItem(1988, 1), g.CreateItem(2148, 1)
		g.addThing(nil, cyl{p: a}, int32(SLOT_BACKPACK), bag)
		g.addThing(nil, cyl{p: b}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
		g.addThing(nil, cyl{c: b.inventory[SLOT_BACKPACK]}, indexWhereever, coin)
		var calls int
		g.Scripts = commerceHooks{recScripts: s.scripts, accept: func(p, partner *Player, offered, counter *Item) bool {
			calls++
			if p != b || partner != a || offered != coin || counter != bag {
				t.Error("accepted called the event with inverted offers")
			}
			return false
		}}
		g.startTrade(a, b, bag, nil)
		g.startTrade(b, a, coin, nil)
		at := g.Map.GetTile(106, 105, 7)
		wall := g.CreateItem(wallID, 1)
		at.InternalAddItem(wall)
		g.PlayerAcceptTrade(a.id)
		if a.trade.phase != tradeInitiated || calls != 0 {
			t.Error("Accepted passed through the blocked firing line")
		}
		group := *a.group
		group.CustomFlags |= 1 << enums.PlayerCustomFlag_CanThrowAnywhere
		a.group = &group
		g.PlayerAcceptTrade(a.id)
		if a.trade.phase != tradeAccept || calls != 0 {
			t.Error("CanThrowAnywhere did not preserve the exception in the first accepted")
		}
		g.internalRemoveItem(wall, 1)
		g.PlayerAcceptTrade(b.id)
		if calls != 1 || a.trade.phase != tradeAccept || b.trade.phase != tradeAccept || bag.parentPlayer() != a || coin.parentContainer() != b.inventory[SLOT_BACKPACK] {
			t.Error("veto moved items or closed the exchange")
		}
		g.PlayerCloseTrade(a.id)
		if a.trade.phase != tradeNone || b.trade.phase != tradeNone {
			t.Error("vetoed exchange could not be cancelled")
		}
		g.startTrade(a, b, bag, nil)
		g.addThing(nil, cyl{c: bag}, indexWhereever, g.CreateItem(2148, 1))
		if a.trade.phase != tradeNone || b.trade.phase != tradeNone {
			t.Error("insertion changed the content of an active offer")
		}
		g.startTrade(a, b, bag, nil)
		c := g.PlayerByName("Clara")
		g.internalTeleport(&c.Creature, nil, position.New(120, 106, 7), false, 0, false)
		if a.trade.phase != tradeInitiated || b.trade.phase != tradeAcknowledge {
			t.Error("third-party movement closed the exchange")
		}
		g.internalTeleport(&b.Creature, nil, position.New(111, 105, 7), false, 0, false)
		if a.trade.phase != tradeNone || b.trade.phase != tradeNone {
			t.Error("Partner movement out of reach left the exchange open")
		}
	})
}

type tradeCancelCaptureClient struct {
	*recClient
	record func(string)
}

func (c *tradeCancelCaptureClient) SendTextMessage(class enums.MessageClasses, text string) {
	if class == enums.MSG_STATUS_SMALL && text == "Trade cancelled." {
		c.record("aviso")
	}
	c.recClient.SendTextMessage(class, text)
}

func (c *tradeCancelCaptureClient) SendCloseTrade() {
	c.record("0x7F")
	c.recClient.SendCloseTrade()
}

func (c *tradeCancelCaptureClient) SendRemoveContainerItem(cid, slot uint8) {
	c.record("0x72")
	c.recClient.SendRemoveContainerItem(cid, slot)
}

func (c *tradeCancelCaptureClient) SendStats() {
	c.record("0xA0")
	c.recClient.SendStats()
}

func TestCancelHouseDeedTradeRemovesDeedFromDepotAndNotifiesViewers(t *testing.T) {
	for _, tc := range []struct {
		name        string
		buyerStarts bool
	}{
		{name: "Alice"},
		{name: "Beto", buyerStarts: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "houseRentPeriod = 'never'\nbuyableAndSellableHouses = true")
			s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
			s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
			sellerClient, buyerClient := s.login("Alice", 10), s.login("Beto", 20)

			s.must(func() {
				g := s.g
				seller, buyer := g.PlayerByName("Alice"), g.PlayerByName("Beto")
				house := g.Houses.Get(95, true)
				house.name = "Test House"
				house.setOwner(seller.guid)
				g.HouseSell(seller, buyer.name)
				deed, locker := seller.trade.item, seller.transferContainer
				if deed == nil || locker == nil || locker.parentPlayer() != seller || deed.parentContainer() != locker ||
					len(locker.Contents()) != 1 || locker.Contents()[0] != deed {
					t.Error("No deed in the container linked to the seller")
					return
				}
				// An open observation window captures removal while the container is still attached.
				seller.addContainer(0, locker)
				if !slices.Contains(g.containerSpectators(locker), &seller.Creature) {
					t.Error("seller outside the viewers of your container")
					return
				}

				first, second := seller, buyer
				if tc.buyerStarts {
					first, second = buyer, seller
				}
				var events []string
				wrap := func(p *Player, client *recClient) *tradeCancelCaptureClient {
					return &tradeCancelCaptureClient{client, func(event string) {
						events = append(events, p.name+":"+event)
						if event != "aviso" && event != "0x7F" {
							return
						}
						if p.trade != (playerTrade{}) {
							t.Errorf("%s received %s before clearing the exchange", p.name, event)
						}
						if p == seller || first == seller {
							if locker.parentPlayer() != nil || deed.parentContainer() != nil || len(locker.Contents()) != 0 || locker.ext.totalWeight != 0 {
								t.Errorf("%s received %s before deed removal", p.name, event)
							}
						} else if locker.parentPlayer() != seller || deed.parentContainer() != locker {
							t.Errorf("%s received %s after removing the partner's deed", p.name, event)
						}
					}}
				}
				seller.client, buyer.client = wrap(seller, sellerClient), wrap(buyer, buyerClient)
				g.PlayerCloseTrade(first.id)
				seller.client, buyer.client = sellerClient, buyerClient

				want := []string{first.name + ":aviso", first.name + ":0x7F", second.name + ":aviso", second.name + ":0x7F"}
				if !slices.Equal(events, want) {
					t.Errorf("cancellation issued %v, expected %v", events, want)
				}
				if house.owner != seller.guid || seller.trade != (playerTrade{}) || buyer.trade != (playerTrade{}) {
					t.Error("cancellation changed the owner or left the exchange active")
				}
			})
		})
	}
}

func TestTradeItemTransform(t *testing.T) {
	for _, tc := range []struct {
		name, location, relation string
		transfer, wantClose      bool
	}{
		{name: "tile", location: "tile", wantClose: true},
		{name: "inventory", location: "inventory", wantClose: true},
		{name: "container", location: "container", wantClose: true},
		{name: "nested-content-closed-window", location: "container", relation: "content", wantClose: true},
		{name: "tile-ancestor", location: "tile", relation: "ancestor"},
		{name: "inventory-ancestor", location: "inventory", relation: "ancestor"},
		{name: "container-ancestor", location: "container", relation: "ancestor"},
		{name: "tile-transfer", location: "tile", transfer: true},
		{name: "inventory-transfer", location: "inventory", transfer: true},
		{name: "container-transfer", location: "container", relation: "content", transfer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.store.add("Alice", s.record(1, pos(105, 105, 7)))
			s.store.add("Beto", s.record(2, pos(106, 105, 7)))
			ac, bc := s.login("Alice", 10), s.login("Beto", 20)
			s.must(func() {
				g, a, b := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
				torch := mustItem(t, g, 2050, 1)
				changed, offered, toID := torch, torch, uint16(2051)
				d, index := cyl{p: a}, int32(SLOT_LEFT)
				switch tc.location {
				case "tile":
					d, index = cyl{t: a.tile}, indexWhereever
				case "container":
					bag := mustItem(t, g, 1988, 1)
					g.addThing(nil, cyl{p: a}, int32(SLOT_BACKPACK), bag)
					d, index = cyl{c: bag}, indexWhereever
				}
				switch tc.relation {
				case "content":
					offered = d.c
					inner := mustItem(t, g, 1988, 1)
					g.addThing(nil, d, index, inner)
					d = cyl{c: inner}
				case "ancestor":
					changed, toID = mustItem(t, g, 1988, 1), 1987
					if d.p != nil {
						index = int32(SLOT_BACKPACK)
					}
					g.addThing(nil, d, index, changed)
					d, index = cyl{c: changed}, indexWhereever
				}
				if !g.addThing(nil, d, index, torch) || !g.startTrade(a, b, offered, nil) {
					t.Error("fixture did not put the item on offer")
					return
				}
				if tc.transfer {
					a.trade.phase, b.trade.phase = tradeTransfer, tradeTransfer
				}
				beforeA, beforeB := a.trade, b.trade
				if g.TransformItem(changed, toID, -1) != changed || changed.ID != toID {
					t.Error("fixture did not transform the item in place")
				}
				if tc.wantClose {
					if a.trade != (playerTrade{}) || b.trade != (playerTrade{}) ||
						ac.count("SendCloseTrade") != 1 || bc.count("SendCloseTrade") != 1 {
						t.Error("transformation did not close the offer on both customers")
					}
				} else if a.trade != beforeA || b.trade != beforeB ||
					ac.has("SendCloseTrade") || bc.has("SendCloseTrade") {
					t.Error("transformation closed an offer that should remain open")
				}
			})
		})
	}
}

// Trade preflight leaves the UID registered until both transfers succeed.
func TestTradeCompletionUnregistersUniqueID(t *testing.T) {
	const uid = 65000
	for _, tc := range []struct {
		name   string
		refuse bool
	}{{"success", false}, {"insufficient capacity", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.store.add("Alice", s.record(1, position.New(105, 105, 7)))
			s.store.add("Beto", s.record(2, position.New(106, 105, 7)))
			s.login("Alice", 10)
			s.login("Beto", 20)
			s.do(func() {
				g, a, b := s.g, s.g.PlayerByName("Alice"), s.g.PlayerByName("Beto")
				a.capacity, b.capacity = 40000, 40000
				sword, helmet := mustItem(t, g, 2383, 1), mustItem(t, g, 2459, 1)
				sword.attrs.SetInt("uid", uid)
				g.addThing(nil, cyl{p: a}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
				g.addThing(nil, cyl{p: b}, int32(SLOT_BACKPACK), g.CreateItem(1988, 1))
				g.addThing(nil, cyl{c: a.inventory[SLOT_BACKPACK]}, indexWhereever, sword)
				g.addThing(nil, cyl{c: b.inventory[SLOT_BACKPACK]}, indexWhereever, helmet)
				if tc.refuse {
					b.capacity = b.inventoryWt + sword.Weight() - 1
				}
				if (b.FreeCapacity() <= sword.Weight()) != tc.refuse || a.FreeCapacity() <= helmet.Weight() {
					t.Fatalf("fixture capacity: Beto free %.2f, sword %.2f", b.FreeCapacity(), sword.Weight())
				}
				before := len(s.scripts.uniqueRemoves)
				g.startTrade(a, b, sword, nil)
				g.startTrade(b, a, helmet, nil)
				g.PlayerAcceptTrade(a.id)
				g.PlayerAcceptTrade(b.id)
				removed := s.scripts.uniqueRemoves[before:]
				if sword.UniqueID() != uid {
					t.Errorf("the uid attribute should stay in the item: %d", sword.UniqueID())
				}
				wantOwner := a
				if !tc.refuse {
					wantOwner = b
				}
				if sword.HoldingPlayer() != wantOwner || sword.IsRemoved() || helmet.IsRemoved() {
					t.Errorf("Sword owner=%v, expected %s", sword.HoldingPlayer() == a, wantOwner.name)
				}
				if tc.refuse {
					if len(removed) != 0 || helmet.HoldingPlayer() != b {
						t.Errorf("capacity refusal cannot unregister or move: %d calls", len(removed))
					}
					return
				}
				if len(removed) != 1 || removed[0] != sword || helmet.HoldingPlayer() != a {
					t.Errorf("the completed exchange must unregister only the uniqueid of the sword once: %d calls", len(removed))
				}

				// Ordinary removal still unregisters the item once.
				other := mustItem(t, g, 2383, 1)
				other.attrs.SetInt("uid", uid+1)
				g.addThing(nil, cyl{c: a.inventory[SLOT_BACKPACK]}, indexWhereever, other)
				before = len(s.scripts.uniqueRemoves)
				g.internalRemoveItem(other, 1)
				if got := s.scripts.uniqueRemoves[before:]; len(got) != 1 || got[0] != other {
					t.Errorf("internalRemoveItem must unregister once: %d calls", len(got))
				}
			})
		})
	}
}

func TestNestedTradeContainerRemoval(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		direct, unrelated, transfer, wantClose bool
	}{
		{name: "inner offer", wantClose: true},
		{name: "direct offer", direct: true},
		{name: "unrelated container", unrelated: true},
		{name: "transfer", transfer: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g := s.g
				alice, bob := s.pl("Alice"), s.pl("Bob")
				at := pos(111, 105, 7)
				parent := placeItem(t, g, at, bagID)
				inner := mustItem(t, g, bagID, 1)
				parent.internalAddThing(inner)
				offer := mustItem(t, g, goldCoin, 1)
				if tc.direct {
					parent.internalAddThing(offer)
				} else {
					inner.internalAddThing(offer)
				}
				source := parent
				if tc.unrelated {
					source = placeItem(t, g, at, bagID)
				}
				removed := mustItem(t, g, 2376, 1)
				source.internalAddThing(removed)
				if !g.startTrade(alice, bob, offer, nil) {
					t.Error("the exchange did not open")
					return
				}
				if tc.transfer {
					alice.trade.phase, bob.trade.phase = tradeTransfer, tradeTransfer
				}
				if rv := g.internalRemoveItem(removed, 1); rv != enums.RET_NOERROR {
					t.Errorf("removal: %v", rv)
				}
				for name, p := range map[string]*Player{"Alice": alice, "Bob": bob} {
					sent := clients[name].count("SendCloseTrade")
					if (p.trade.phase == tradeNone) != tc.wantClose || sent > 1 || (sent == 1) != tc.wantClose {
						t.Errorf("%s phase=%v, close=%d, expected to close=%t", name, p.trade.phase, sent, tc.wantClose)
					}
				}
			})
		})
	}
}

func TestTileTradeNotificationOrder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		packet string
		change func(*testing.T, *Game, *Tile, *Item)
	}{
		{"merge", "updtile:2148@111,105,7#1:5", func(_ *testing.T, g *Game, tile *Tile, item *Item) {
			g.updateStack(cyl{t: tile}, item, 5)
		}},
		{"partial", "updtile:2148@111,105,7#1:1", func(t *testing.T, g *Game, _ *Tile, item *Item) {
			if ret := g.internalRemoveItem(item, 1); ret != enums.RET_NOERROR {
				t.Fatalf("Partial removal=%v", ret)
			}
		}},
		{"replace", "updtile:2148@111,105,7#1:3", func(t *testing.T, g *Game, tile *Tile, item *Item) {
			newItem := mustItem(t, g, 2148, 3)
			g.replaceThing(cyl{t: tile}, item, newItem)
			if newItem.tile != tile || item.tile != nil || tile.TopDownItem() != newItem {
				t.Fatal("replacement did not change the tile item")
			}
		}},
		{"remove", "remtile@111,105,7#1", func(t *testing.T, g *Game, _ *Tile, item *Item) {
			if ret := g.internalRemoveItem(item, -1); ret != enums.RET_NOERROR {
				t.Fatalf("complete removal=%v", ret)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			s.must(func() {
				g := s.g
				tile := g.Map.TileAt(pos(111, 105, 7))
				item := mustItem(t, g, 2148, 2)
				tile.InternalAddItem(item)
				alice, bob := s.pl("Alice"), s.pl("Bob")
				if !g.startTrade(alice, bob, item, nil) {
					t.Fatal("did not open the exchange")
				}
				ac, bc := clients["Alice"], clients["Bob"]
				ac.verbose, bc.verbose = true, true
				am, bm := len(ac.events()), len(bc.events())

				tc.change(t, g, tile, item)

				want := []string{tc.packet, "SendCloseTrade"}
				wantEvents(t, "Alice", only(since(ac, am), "updtile:", "remtile@", "SendCloseTrade"), want)
				wantEvents(t, "Bob", only(since(bc, bm), "updtile:", "remtile@", "SendCloseTrade"), want)
				if alice.trade != (playerTrade{}) || bob.trade != (playerTrade{}) {
					t.Error("the exchange remained active")
				}
			})
		})
	}
}

func TestTradeClosesBeforeStairhopIcons(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	e.s.must(func() {
		g, alice, bob := e.s.g, e.s.pl("Alice"), e.s.pl("Bob")
		alice.trade, bob.trade = playerTrade{phase: tradeInitiated, partner: bob}, playerTrade{phase: tradeAcknowledge, partner: alice}
		mark := len(e.cl["Alice"].events())
		if rv := g.internalTeleport(&alice.Creature, nil, pos(110, 109, 7), true, FLAG_NOLIMIT, false); rv != enums.RET_NOERROR {
			t.Fatalf("teleporte: %d", rv)
		}
		ev := since(e.cl["Alice"], mark)
		idx := func(want string) int {
			for i, e := range ev {
				if e == want {
					return i
				}
			}
			return -1
		}
		text, closeTrade := idx("text:0x1a:Trade cancelled."), idx("SendCloseTrade")
		firstIcons := -1
		for i, e := range ev {
			if len(e) >= 6 && e[:6] == "icons:" {
				firstIcons = i
				break
			}
		}
		if text < 0 || closeTrade < 0 || firstIcons < 0 {
			t.Fatalf("missing events: cancellation=%d closing=%d icons=%d in %v", text, closeTrade, firstIcons, ev)
		}
		if !(text < closeTrade && closeTrade < firstIcons) {
			t.Errorf("the cancellation of the exchange (%d, %d) comes before the first 0xA2 of the stairhop (%d): %v", text, closeTrade, firstIcons, ev)
		}
		if alice.trade.phase != tradeNone || bob.trade.phase != tradeNone {
			t.Error("The exchange closes on both sides")
		}
	})
}

func TestTradeWeightUsesShowCount(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		arrow := mustItem(t, s.g, arrowsID, 2)
		typ := arrow.Type()
		weight, showCount := typ.Weight, typ.ShowCount
		defer func() { typ.Weight, typ.ShowCount = weight, showCount }()
		typ.Weight, typ.ShowCount = 0.75, false
		const capacity = "You do not have enough capacity to carry these objects.\n "
		if got := tradeError(enums.RET_NOTENOUGHCAPACITY, arrow); got != capacity+"It weighs 1.50 oz." {
			t.Errorf("Fake ShowCount: %q", got)
		}
		typ.ShowCount = true
		if got := tradeError(enums.RET_NOTENOUGHCAPACITY, arrow); got != capacity+"They weigh 1.50 oz." {
			t.Errorf("True ShowCount: %q", got)
		}
		if got := tradeError(enums.RET_NOTENOUGHROOM, arrow); got != "You do not have enough room to carry these objects." {
			t.Errorf("no space: %q", got)
		}
	})
}

func TestAutoDestinationSkipsTradeOffer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		nested   bool
		offerBag bool
	}{
		{name: "slot-stack"},
		{name: "nested-stack", nested: true},
		{name: "slot-bag", offerBag: true},
		{name: "nested-bag", nested: true, offerBag: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
				bag := equip(t, g, alice, SLOT_BACKPACK, bagID, 1)
				var offer, stack *Item
				switch {
				case !tc.nested && !tc.offerBag:
					stack = equip(t, g, alice, SLOT_AMMO, arrowsID, 5)
					offer = stack
				case !tc.offerBag:
					stack = mustItem(t, g, arrowsID, 5)
					bag.internalAddThing(stack)
					offer = stack
				case !tc.nested:
					offer = bag
					stack = mustItem(t, g, arrowsID, 5)
					bag.internalAddThing(stack)
				default:
					offer = mustItem(t, g, bagID, 1)
					bag.internalAddThing(offer)
					stack = mustItem(t, g, arrowsID, 5)
					offer.internalAddThing(stack)
				}

				incoming := mustItem(t, g, arrowsID, 3)
				var dest *Item
				var flags uint32
				index := indexWhereever
				alice.playerQueryDestination(&index, incoming, &dest, &flags)
				if dest != stack || !g.startTrade(alice, bob, offer, nil) {
					t.Error("the probe requires the stack to be the destination before the trade opens")
					return
				}

				if ret, inserted := g.AddPlayerItem(alice, incoming, false, SLOT_WHEREEVER); ret != enums.RET_NOERROR || !inserted {
					t.Errorf("the item should enter by another destination: return=%v insertion=%t", ret, inserted)
				}
				if stack.ItemCount() != 5 || alice.trade.item != offer || alice.trade.phase != tradeInitiated {
					t.Errorf("stack offered has %d units, exchange phase=%v", stack.ItemCount(), alice.trade.phase)
				}
			})
		})
	}
}

func TestSplitMoveAndTradeConserveInventory(t *testing.T) {
	s, _ := combatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		clockAt(g, 10_000)
		from := pos(110, 104, 7)
		source := placeItem(t, g, from, arrowsID)
		source.SetItemCount(5)
		stack := equip(t, g, alice, SLOT_AMMO, arrowsID, 99)
		payment := equip(t, g, bob, SLOT_AMMO, 2152, 3)
		check := func(stage string, ground, left, right uint32, aliceMoney, bobMoney uint64) {
			t.Helper()
			if uint32(source.ItemCount()) != ground || alice.ItemCount(arrowsID, -1) != left ||
				bob.ItemCount(arrowsID, -1) != right || left+right+ground != 104 ||
				alice.Money() != aliceMoney || bob.Money() != bobMoney || aliceMoney+bobMoney != 300 {
				t.Errorf("%s: ground=%d arrows=%d/%d money=%d/%d", stage, source.ItemCount(),
					alice.ItemCount(arrowsID, -1), bob.ItemCount(arrowsID, -1), alice.Money(), bob.Money())
			}
		}
		check("before move", 5, 99, 0, 0, 300)
		g.PlayerMoveThing(alice.id, from, arrowSpr, 1, slotPos(SLOT_AMMO), 5)
		check("after partial merge", 4, 100, 0, 0, 300)

		if !g.startTrade(alice, bob, stack, nil) || !g.startTrade(bob, alice, payment, nil) {
			t.Error("could not open both trade offers")
			return
		}
		g.PlayerAcceptTrade(alice.id)
		check("single confirmation", 4, 100, 0, 0, 300)
		g.PlayerAcceptTrade(bob.id)
		check("completed trade", 4, 0, 100, 300, 0)
		if alice.trade.phase != tradeNone || bob.trade.phase != tradeNone ||
			!stack.IsRemoved() || !payment.IsRemoved() {
			t.Error("trade did not retire the original stacks and clear both offers")
		}
		g.PlayerMoveThing(alice.id, from, arrowSpr, 1, slotPos(SLOT_AMMO), 2)
		check("after split into empty slot", 2, 2, 100, 300, 0)
		split := alice.inventory[SLOT_AMMO]
		if split == nil || split == source || split.ID != arrowsID || split.ItemCount() != 2 || source.Position() != from {
			t.Error("split did not leave two distinct stacks with correct ownership")
		}
	})
}

func seedRollbackTradeOffers(t *testing.T, s *scenario) {
	t.Helper()
	s.must(func() {
		for i, name := range []string{"Alice", "Bob"} {
			p := s.pl(name)
			offer := mustItem(t, s.g, bagID, 1)
			nestTestContainers(t, s.g, offer, 1).internalAddThing(mustItem(t, s.g, goldCoin, uint16(17+i*26)))
			giveBackpackWithItems(t, s.g, p, offer)
			if !p.Save(false) {
				t.Errorf("could not seed %s's inventory", name)
			}
		}
	})
}

func openRollbackTrade(g *Game, a, b *Player) (*Item, *Item, error) {
	findOffer := func(p *Player) *Item {
		for _, it := range p.inventory {
			if it == nil || it.ID != bagID || len(it.Contents()) != 1 {
				continue
			}
			if it == p.inventory[SLOT_BACKPACK] {
				return it.Contents()[0]
			}
			return it
		}
		return nil
	}
	offerA, offerB := findOffer(a), findOffer(b)
	if offerA == nil || offerB == nil || !g.startTrade(a, b, offerA, nil) || !g.startTrade(b, a, offerB, nil) {
		return nil, nil, errors.New("could not open both nested trade offers")
	}
	g.PlayerAcceptTrade(b.id)
	if b.trade.phase != tradeAccept {
		return nil, nil, errors.New("trade lost its first confirmation")
	}
	return offerA, offerB, nil
}

func TestStoreFailureTrade(t *testing.T) {
	s, _ := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
	_, store := newPersistenceFaultFixture(t, s)
	rng := rand.New(rand.NewPCG(persistenceFaultSeed, 4))
	seedRollbackTradeOffers(t, s)
	countA, countB := uint64(17), uint64(43)
	checkPersistenceFaultCycles(t, s, persistenceFaultCycles, "trade", func() error {
		g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
		offerA, offerB, err := openRollbackTrade(g, a, b)
		if err != nil {
			return err
		}
		wantA, wantB := a.toRecord(), b.toRecord()
		mode := rng.IntN(5)
		switch mode {
		case 0:
			beforeA, beforeB := itemToRecord(0, offerA), itemToRecord(0, offerB)
			g.PlayerAcceptTrade(a.id)
			countA, countB = countB, countA
			if offerA.HoldingPlayer() != b || offerB.HoldingPlayer() != a ||
				!samePersistedItem(itemToRecord(0, offerA), beforeA) || !samePersistedItem(itemToRecord(0, offerB), beforeB) {
				return errors.New("accepted offers did not change owners with their payload intact")
			}
			wantA, wantB = a.toRecord(), b.toRecord()
		case 1:
			g.PlayerCloseTrade(a.id)
		case 2:
			if rv := g.internalTeleport(&a.Creature, nil, pos(107, 105, 7), true, 0, false); rv != enums.RET_NOERROR {
				return fmt.Errorf("walking out of trade range: %v", rv)
			}
			if rv := g.internalTeleport(&a.Creature, nil, pos(110, 105, 7), true, 0, false); rv != enums.RET_NOERROR {
				return fmt.Errorf("returning to trade range: %v", rv)
			}
		case 3, 4:
			if mode == 4 {
				store.fault = randomPlayerSaveFault(rng, a.guid, 3)
				g.PlayerLogout(a.id)
				if g.PlayerByName(a.name) != a || b.trade.phase != tradeAccept || store.fault.hit != 3 {
					return errors.New("failed logout changed the session or pending trade")
				}
				if err := checkPlayerRollbackRecord(store.testStore, a.name, wantA); err != nil {
					return err
				}
				store.fault = persistenceWriteFault{}
			}
			g.PlayerLogout(a.id)
			if g.PlayerByName(a.name) != nil || a.trade != (playerTrade{}) {
				return errors.New("successful logout kept the old session or its offer")
			}
			reloaded, err := relogRollbackPlayer(g, a)
			if err != nil {
				return err
			}
			a = reloaded
		}
		if a.trade != (playerTrade{}) || b.trade != (playerTrade{}) || a.Money() != countA || b.Money() != countB {
			return fmt.Errorf("trade mode=%d ended with pending offers or incorrect gold: %d/%d, want %d/%d", mode, a.Money(), b.Money(), countA, countB)
		}
		if !samePersistedPlayer(a.toRecord(), wantA) || !samePersistedPlayer(b.toRecord(), wantB) {
			return fmt.Errorf("trade mode=%d changed a live item tree or payload", mode)
		}
		return errors.Join(checkPlayerRollbackRecord(store.testStore, a.name, wantA), checkPlayerRollbackRecord(store.testStore, b.name, wantB))
	})
}

func TestStoreFailureTradeRollback(t *testing.T) {
	for _, tc := range []struct {
		name, write string
		skipExec    int
	}{
		{"first-player-write", "DELETE FROM `player_storage`", 0},
		{"second-player-write", "DELETE FROM `player_storage`", 1},
		{"shared-commit", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := combatScenario(t, useCfg, cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
			_, store := newPersistenceFaultFixture(t, s)
			seedRollbackTradeOffers(t, s)
			checkPersistenceFaultCycles(t, s, 1, "trade rollback", func() error {
				g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
				if _, _, err := openRollbackTrade(g, a, b); err != nil {
					return err
				}
				wantA, wantB := a.toRecord(), b.toRecord()
				store.fault = persistenceWriteFault{at: "trade", write: tc.write, skipExec: tc.skipExec, left: 1}
				g.PlayerAcceptTrade(a.id)
				if store.fault.hit != 1 {
					return errors.New("trade save failure was not injected")
				}
				if a.trade != (playerTrade{}) || b.trade != (playerTrade{}) ||
					!samePersistedPlayer(a.toRecord(), wantA) || !samePersistedPlayer(b.toRecord(), wantB) {
					return errors.New("trade rollback changed a live record or left a pending offer")
				}
				return errors.Join(checkPlayerRollbackRecord(store.testStore, a.name, wantA), checkPlayerRollbackRecord(store.testStore, b.name, wantB))
			})
		})
	}
}

func TestTradeCancellationConservesOffers(t *testing.T) {
	const depth = 6
	for _, tc := range []struct {
		name     string
		moveAway bool
	}{
		{name: "distance", moveAway: true},
		{name: "relog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clients := moveScenario(t)
			aWant := map[uint16]uint32{bagID: depth, goldCoin: 29}
			bWant := map[uint16]uint32{platinumCoin: 4}
			check := func(stage string, a, b *Player) {
				t.Helper()
				assertContainerItemCounts(t, stage+" Alice", a.inventory[SLOT_BACKPACK], aWant)
				assertContainerItemCounts(t, stage+" Bob", b.inventory[SLOT_BACKPACK], bWant)
				if a.Money() != 29 || b.Money() != 400 {
					t.Errorf("%s: money changed hands, Alice=%d Bob=%d", stage, a.Money(), b.Money())
				}
			}
			var previous *Player
			s.must(func() {
				g, a, b := s.g, s.pl("Alice"), s.pl("Bob")
				previous = a
				clockAt(g, 1_700_000_000_000)
				bagA := giveBackpackWithItems(t, g, a)
				nestTestContainers(t, g, bagA, depth).internalAddThing(mustItem(t, g, goldCoin, 29))
				bagB := giveBackpackWithItems(t, g, b, mustItem(t, g, platinumCoin, 4))
				g.PlayerRequestTrade(a.id, slotPos(SLOT_BACKPACK), int16(SLOT_BACKPACK), b.id, bagSpr)
				g.PlayerRequestTrade(b.id, slotPos(SLOT_BACKPACK), int16(SLOT_BACKPACK), a.id, bagSpr)
				g.PlayerAcceptTrade(b.id)
				if a.trade.item != bagA || b.trade.item != bagB || b.trade.phase != tradeAccept {
					t.Error("both offers and one confirmation should be pending")
					return
				}
				check("one confirmation", a, b)

				if tc.moveAway {
					if ret := g.internalTeleport(&a.Creature, nil, pos(110, 104, 7), true, 0, false); ret != enums.RET_NOERROR || b.trade.phase != tradeAccept {
						t.Errorf("within two squares: trade should remain pending, got %v", ret)
					}
					if ret := g.internalTeleport(&a.Creature, nil, pos(109, 104, 7), true, 0, false); ret != enums.RET_NOERROR {
						t.Errorf("out-of-range movement: %v", ret)
					}
				} else {
					g.PlayerLogout(a.id)
					if !a.IsRemoved() || g.PlayerByName(a.name) != nil {
						t.Error("logout left Alice online")
					}
				}
				if a.trade != (playerTrade{}) || b.trade != (playerTrade{}) ||
					clients["Bob"].count("SendCloseTrade") != 1 {
					t.Error("cancellation must clear both offers and close the other player's trade exactly once")
				}
				g.PlayerAcceptTrade(b.id)
				if tc.moveAway {
					check("out of range", a, b)
				}
			})
			if tc.moveAway || t.Failed() {
				return
			}
			if c := s.login("Alice", 10); c.accepted == 0 {
				t.Fatal("Alice could not log back in")
			}
			s.must(func() {
				a, b := s.pl("Alice"), s.pl("Bob")
				if a == nil || a == previous || a.trade != (playerTrade{}) {
					t.Error("relogin did not restore a fresh player with no pending offer")
					return
				}
				check("after relogin", a, b)
			})
		})
	}
}
