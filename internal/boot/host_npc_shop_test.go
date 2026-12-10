// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestNPCShopCanReopenWithAnotherMerchant860(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "npc", "scripts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "npc", "probe.xml"), []byte(`<npc name="Probe" script="probe.lua"/>`), 0600); err != nil {
		t.Fatal(err)
	}
	const src = `
local offers = {{id=2148,buy=1,sell=1,name="gold"}}
function onCreatureSay(cid, kind, msg)
	if msg == "primeira" then
		assert(openShopWindow(cid, offers,
			function(pid) doPlayerSendTextMessage(pid, MESSAGE_STATUS_CONSOLE_BLUE, "original shop callback") end,
			function() end))
	end
end
function onPlayerCloseChannel(cid) end
function onPlayerEndTrade(cid)
	local function stale(pid) doPlayerSendTextMessage(pid, MESSAGE_STATUS_CONSOLE_BLUE, "stale shop callback") end
	assert(openShopWindow(cid, offers, stale, stale), "reentrant shop opening refused")
end`
	if err := os.WriteFile(filepath.Join(dir, "probe.lua"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	def, _, err := datapack.LoadNpcByName("probe", datapack.NpcOptions{DataDir: root})
	if err != nil {
		t.Fatal(err)
	}
	var first, second position.Position
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {0, 1}}, func(_ *Server, x, y, z int32) {
			first, second = gameTestPosition(x+1, y, z), gameTestPosition(x, y+1, z)
		}),
		login: []string{"Alice"}, noAmbientSpawns: true,
	})
	c := w.clients["Alice"]
	var h *npcShopRecordingHost
	var player *world.Player
	var firstID, secondID uint32
	var audit []script.AuditCall
	w.onQueue(func(g *world.Game) {
		h = &npcShopRecordingHost{NPCCommerceHost: w.s.scriptDeps.NPCCommerce}
		w.s.scriptDeps.NPCCommerce = h
		g.Scripts = &houseTradeScriptFixtures{GameScripts: g.Scripts, def: def}
		player = g.PlayerByName("Alice")
		firstID, _ = g.CreateNPC("Lua82Example", first)
		secondID, _ = g.CreateNPC("merchant glut", second)
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.NPCID == firstID {
				audit = append(audit, call)
			}
		})
	})
	if player == nil || firstID == 0 || secondID == 0 {
		t.Fatal("fixture needs Alice and two NPCs")
	}
	t.Cleanup(func() { w.onQueue(func(*world.Game) { w.s.Scripts.SetAuditObserver(nil) }) })
	say := func(msg string) {
		t.Helper()
		if err := c.SayToNPC(msg); err != nil {
			t.Fatal(err)
		}
	}
	offer := func(id int32) func(testclient.Event) bool {
		sprite := gameTestItemSprite(w.gameSessionFixture, id)
		return func(e testclient.Event) bool {
			return e.Op == 0x7A && slices.ContainsFunc(e.ShopOffers, func(o testclient.ShopOffer) bool {
				return o.ClientID == sprite
			})
		}
	}

	say("primeira")
	if _, err := c.Wait(offer(2148), 4*time.Second); err != nil {
		t.Fatalf("first store: %v", err)
	}
	if err := c.PurchaseItem(gameTestItemSprite(w.gameSessionFixture, 2148), 0, 1, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Wait(matchesGameText(enums.MSG_STATUS_CONSOLE_BLUE, "original shop callback"), 4*time.Second); err != nil {
		t.Fatalf("active callback control: %v", err)
	}
	if err := c.CloseShop(); err != nil {
		t.Fatal(err)
	}
	reopened := false
	if _, err := c.Wait(func(e testclient.Event) bool {
		reopened = reopened || e.Op == 0x7A
		return e.Op == 0x7C
	}, 4*time.Second); err != nil || reopened {
		t.Fatalf("closing 0x7C: reopened=%v error=%v", reopened, err)
	}

	w.onQueue(func(g *world.Game) {
		if len(h.attempts) != 2 || !h.attempts[0].accepted || h.attempts[1].accepted {
			t.Errorf("apertures: %+v", h.attempts)
			return
		}
		ok, failed := h.attempts[0], h.attempts[1]
		if failed.npc != ok.npc || failed.npc.ID() != firstID || failed.buy.ID <= 0 ||
			failed.sell.ID <= 0 || failed.buy == failed.sell || failed.buy == ok.buy || failed.sell == ok.sell ||
			failed.buy.Generation != ok.buy.Generation || failed.sell.Generation != ok.sell.Generation {
			t.Errorf("Refusal references: %+v, previous opening: %+v", failed, ok)
		}
		if !slices.ContainsFunc(audit, func(call script.AuditCall) bool {
			return call.Phase == script.AuditExit && call.Registration.Callback == "onPlayerEndTrade" &&
				strings.Contains(call.Error, "reentrant shop opening refused")
		}) {
			t.Error("the refusal did not produce the error Lua expected in onPlayerEndTrade")
		}
		// Closure is complete. A leaked rejected ref would reach the Lua callback in this dispatch.
		before := len(audit)
		for _, ref := range []world.ShopRef{failed.buy, failed.sell} {
			g.Scripts.OnNPCShop(failed.npc, ref, player, 2148, 0, 1, false, false)
		}
		if len(audit) != before {
			t.Errorf("callback with refused opening reference is still executable: %+v", audit[before:])
		}
	})

	say("hi")
	if _, err := c.Wait(func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == "Hello. How may I help you Alice?"
	}, 4*time.Second); err != nil {
		t.Fatalf("Second NPC: %v", err)
	}
	say("wares")
	if _, err := c.Wait(offer(2467), 4*time.Second); err != nil {
		t.Fatalf("store of the second NPC on the same connection: %v", err)
	}
	w.onQueue(func(g *world.Game) {
		if g.PlayerByName("Alice") != player || len(h.attempts) != 3 ||
			!h.attempts[2].accepted || h.attempts[2].npc.ID() != secondID {
			t.Errorf("second store or divergent session: %+v", h.attempts)
		}
	})
}

// Creation runs through the real Lua API and the queue owning both the VM and World.
func TestLuaCreatesNPCInWorld860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	var before, after uint32
	var err error
	w.onQueue(func(g *world.Game) {
		before = g.Status.NpcsOnline()
		code := fmt.Sprintf(`local p={x=%d,y=%d,z=%d}; local n=doCreateNpc("XML82Example", p); assert(type(n)=="number" and n>=2147483648); assert(doCreateNpc("__missing_npc_fixture__",p)==false); assert(doCreateNpc("XML82Example",{x=0,y=0,z=0})==true)`, tile.X, tile.Y, tile.Z)
		err = w.s.Scripts.TalkActions.Interface().State().DoString(code)
		after = g.Status.NpcsOnline()
	})
	if err != nil {
		t.Fatalf("doCreateNpc: %v", err)
	}
	if after != before+1 {
		t.Fatalf("counter NPC: %d -> %d", before, after)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x6A }, 3*time.Second); err != nil {
		t.Fatalf("creature created absent in client: %v", err)
	}
}

func TestLuaShopBuysAndSellsItems860(t *testing.T) {
	var tile position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{manualTime: true, place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) }), seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,2152,3,X''),(11,301,101,2148,60,X'')`)
	}})
	a := w.clients["Alice"]
	var uid uint32
	w.onQueue(func(g *world.Game) { uid, _ = g.CreateNPC("XML82Example", tile) })
	if uid == 0 {
		t.Fatal("NPC was not created")
	}
	w.settle()
	if err := a.SayToNPC("hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && strings.Contains(e.Text, "Hello Alice") }, 4*time.Second); err != nil {
		t.Fatalf("greeting: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	tradeMark := len(a.Hist)
	if err := a.SayToNPC("trade"); err != nil {
		t.Fatal(err)
	}
	shop, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7A }, 4*time.Second)
	if err != nil {
		t.Fatalf("offer: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	sprite := gameTestItemSprite(w.gameSessionFixture, 2455)
	found := false
	for _, offer := range shop.ShopOffers {
		if offer.ClientID == sprite && offer.BuyPrice == 360 && offer.SellPrice == 150 {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing crossbow or incorrect price: %+v", shop.ShopOffers)
	}
	goods, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7B }, 4*time.Second)
	if err != nil || goods.Value != 360 {
		t.Fatalf("Balance: %+v; %v", goods, err)
	}

	w.settle()
	requireGameEventSequence(t, "offer order", a.Hist[tradeMark:], matchesGameOpcode(0x7A), matchesGameOpcode(0x7B), func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == "I buy and sell various kind of distance equipment. Take a look at the list."
	})

	if err := a.LookInShop(sprite, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && strings.HasPrefix(e.Text, "You see") }, 4*time.Second); err != nil {
		t.Fatalf("look: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	mark := len(a.Hist)
	if err := a.PurchaseItem(sprite, 1, 1, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "Bought 1x crossbow for 360 gold.")
	}, 4*time.Second); err != nil {
		t.Fatalf("purchase: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	var count uint32
	w.onQueue(func(g *world.Game) { count = g.PlayerByName("Alice").ItemCount(2455, -1) })
	if count != 1 {
		t.Fatalf("crossbows after purchase=%d", count)
	}

	w.settle()
	zero := false
	for _, e := range a.Hist[mark:] {
		if e.Op == 0x7B && e.Value == 0 {
			zero = true
		}
	}
	if !zero {
		t.Fatalf("7B without zero balance: %s", formatGameEventHistory(a.Hist[mark:]))
	}
	w.advance(400)
	if err := a.SellItem(sprite, 1, 1, false); err != nil {
		t.Fatal(err)
	}
	w.syncClient(a)
	w.onQueue(func(g *world.Game) { count = g.PlayerByName("Alice").ItemCount(2455, -1) })
	if count != 1 {
		t.Fatalf("sale during exhaust removed item: %d", count)
	}
	w.advance(200)
	mark = len(a.Hist)
	if err := a.SellItem(sprite, 1, 1, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "Sold 1x crossbow for 150 gold.")
	}, 4*time.Second); err != nil {
		t.Fatalf("Sale: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.onQueue(func(g *world.Game) { count = g.PlayerByName("Alice").ItemCount(2455, -1) })

	if count != 0 {
		t.Fatalf("crossbows after sale=%d", count)
	}
	w.settle()
	got150 := false
	for _, e := range a.Hist[mark:] {
		if e.Op == 0x7B && e.Value == 150 {
			got150 = true
		}
	}
	if !got150 {
		t.Fatalf("7B without balance 150: %s", formatGameEventHistory(a.Hist[mark:]))
	}

	w.advance(5000)
	if err := a.PurchaseItem(sprite, 1, 1, false, false); err != nil {
		t.Fatal(err)
	}
	w.settle()
	if err := a.PurchaseItem(gameTestItemSprite(w.gameSessionFixture, 2643), 1, 1, false, false); err != nil {
		t.Fatal(err)
	}
	w.settle()
	var money uint32
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		count = p.ItemCount(2455, -1)
		money = p.ItemCount(2148, -1) + 100*p.ItemCount(2152, -1) + 10000*p.ItemCount(2160, -1)
	})
	if count != 0 || money != 150 {
		t.Fatalf("refusals: crossbows=%d money=%d", count, money)
	}

}

func TestXMLMerchantKeepsPlayerStateIsolated860(t *testing.T) {
	var tile, other, far position.Position
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {2, 0}, {4, 0}}, func(_ *Server, x, y, z int32) {
		tile = gameTestPosition(x+1, y, z)
		other = gameTestPosition(x+2, y, z)
		far = gameTestPosition(x+4, y, z)
	})})
	var uid uint32
	var ret enums.ReturnValue
	w.onQueue(func(g *world.Game) {
		uid, _ = g.CreateNPC("merchant glut", tile)
		ret = g.TeleportThing(&g.PlayerByName("Bob").Creature, nil, other, false, true)
	})
	if uid == 0 || ret != enums.RET_NOERROR {
		t.Fatalf("preparation uid=%d ret=%v", uid, ret)
	}
	w.settle()
	for _, name := range []string{"Alice", "Bob"} {
		c := w.clients[name]
		otherClient := w.clients["Bob"]
		otherMark := len(otherClient.Hist)
		if err := c.SayToNPC("hi"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Hello. How may I help you "+name+"?" }, 5*time.Second); err != nil {
			t.Fatalf("%s hi: %v; %s", name, err, formatGameEventHistory(c.Hist))
		}
		if name == "Alice" {
			w.settle()
			rejectMatchingGameEvents(t, "private greeting", otherClient.Hist[otherMark:], func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Hello. How may I help you Alice?" })
		}
		if err := c.SayToNPC("wares"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x7A }, 5*time.Second); err != nil {
			t.Fatalf("%s wares: %v; %s", name, err, formatGameEventHistory(c.Hist))
		}
	}
	w.settle()
	a, b := w.clients["Alice"], w.clients["Bob"]
	mark := len(b.Hist)
	if err := a.CloseShop(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7C }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.syncClient(b)

	rejectMatchingGameEvents(t, "Bob after closing of Alice", b.Hist[mark:], func(e testclient.Event) bool { return e.Op == 0x7C })
	w.onQueue(func(g *world.Game) { ret = g.TeleportThing(&g.PlayerByName("Alice").Creature, nil, far, false, true) })
	if ret != enums.RET_NOERROR {
		t.Fatal("remote teleport failed")
	}
	w.settle()
	mark = len(a.Hist)
	if err := a.SayToNPC("job"); err != nil {
		t.Fatal(err)
	}
	w.syncClient(a)
	rejectMatchingGameEvents(t, "job to three tiles", a.Hist[mark:], func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == "I am a merchant, my job is to serve you!"
	})
	original := w.players["Alice"].pos
	w.onQueue(func(g *world.Game) {
		ret = g.TeleportThing(&g.PlayerByName("Alice").Creature, nil, original, false, true)
	})
	if ret != enums.RET_NOERROR {
		t.Fatal("Teleport back failed.")
	}
	w.settle()
	if err := a.SayToNPC("job"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == "I am a merchant, my job is to serve you!"
	}, 5*time.Second); err != nil {
		t.Fatalf("job from one tile away: %v; %s", err, formatGameEventHistory(a.Hist))
	}
}

type houseOwnerChangeScriptProbe struct {
	world.GameScripts
	record func(string)
	game   *world.Game
}

func (h houseOwnerChangeScriptProbe) LoadNPC(n *world.NPC, d *datapack.NpcType) bool {
	h.record("load")
	return h.GameScripts.LoadNPC(n, d)
}

func (h houseOwnerChangeScriptProbe) OnNPCAppear(n *world.NPC, c *world.Creature) {
	if &n.Creature == c {
		if n.Tile() == nil || h.game.CreatureByID(n.ID()) != c || n.Position() != n.MasterPosition() {
			h.record("invalid-appear")
		}
		if n.Direction() != position.NORTH {
			h.record("invalid-direction")
		}
		h.record(fmt.Sprintf("appear:%d,%d,%d", n.Position().X, n.Position().Y, n.Position().Z))
	}
	h.GameScripts.OnNPCAppear(n, c)
}

func (h houseOwnerChangeScriptProbe) LoadGlobalStorage() bool {
	h.record("storage")
	return h.GameScripts.LoadGlobalStorage()
}

func (h houseOwnerChangeScriptProbe) GlobalStartup() {
	h.record("startup")
	h.GameScripts.GlobalStartup()
}

type houseOwnerChangeRecords interface {
	persist.HouseRecords
	persist.HouseStateReader
	persist.HouseItemReader
}

type houseOwnerChangeRecordingStore struct {
	houseOwnerChangeRecords
	record func(string)
}

type npcItemBuyScriptProbe struct {
	world.GameScripts
	seen bool
	pos  position.Position
	dir  position.Direction
}

func (h *npcItemBuyScriptProbe) OnNPCAppear(n *world.NPC, c *world.Creature) {
	if &n.Creature == c && n.Name() == "Deruno" && n.MasterPosition() == (position.Position{X: 110, Y: 365, Z: 5}) {
		h.seen = true
		h.pos = n.Position()
		h.dir = n.Direction()
	}
	h.GameScripts.OnNPCAppear(n, c)
}

func (h houseOwnerChangeRecordingStore) ReadHouseState(id uint32) ([]persist.HouseState, error) {
	h.record("houses")
	return h.houseOwnerChangeRecords.ReadHouseState(id)
}

func TestShopRetainsLiveCallbacks860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	var h *datapackNPCFixture
	w.onQueue(func(g *world.Game) {
		h = &datapackNPCFixture{GameScripts: g.Scripts}
		g.Scripts = h
		g.CreateNPC("Lua82Example", tile)
	})
	w.settle()
	open := func() {
		t.Helper()
		if err := a.SayToNPC("hi"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.WaitOp(0xAA, 4*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := a.SayToNPC("wares"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.WaitOp(0x7A, 4*time.Second); err != nil {
			t.Fatal(err)
		}
		w.settle()
	}
	check := func(n int) {
		t.Helper()
		w.onQueue(func(*world.Game) {})
		if len(h.released) != n {
			t.Fatalf("releases=%v", h.released)
		}
		r := h.released[n-1]
		if r[0].ID < 0 || r[1].ID < 0 || r[0] == r[1] {
			t.Fatalf("actual refs=%v", r)
		}
	}
	open()
	if err := a.CloseShop(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7C, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	check(1)
	// Closing the channel clears focus so a new conversation can start.
	if err := a.CloseNPCChannel(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	open()
	w.onQueue(func(g *world.Game) {
		if !g.ReloadInfo(world.RELOAD_NPCS, 0) {
			t.Error("reload failed")
		}
	})
	if _, err := a.WaitOp(0x7C, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	check(2)
	open()
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := a.ExpectClosed(4 * time.Second); err != nil {
		t.Fatalf("logout did not close the connection: %v", err)
	}
	w.onQueue(func(g *world.Game) {
		if g.PlayerByName("Alice") != nil {
			t.Error("logout left Alice in the world")
		}
	})
	check(3)
}

func TestReplacingShopReleasesPreviousCallbacks860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {0, 1}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	var h *datapackNPCFixture
	w.onQueue(func(g *world.Game) {
		h = &datapackNPCFixture{GameScripts: g.Scripts}
		g.Scripts = h
		g.CreateNPC("Lua82Example", tile)
	})
	w.settle()
	if err := a.SayToNPC("hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0xAA, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.SayToNPC("wares"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7A, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	var accepted bool
	w.onQueue(func(g *world.Game) {
		accepted = g.OpenShop(nil, g.PlayerByName("Alice").ID(), nil, world.ShopRef{ID: -1}, world.ShopRef{ID: -1})
	})
	if accepted || len(h.released) != 0 {
		t.Fatalf("opening failure: accepted=%v released=%v", accepted, h.released)
	}
	if err := a.PurchaseItem(gameTestItemSprite(w.gameSessionFixture, 2148), 0, 1, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Stfu noob, you don't have money." }, 4*time.Second); err != nil {
		t.Fatalf("previous store without callback: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.onQueue(func(g *world.Game) {
		g.CreateNPC("merchant glut", gameTestPosition(int32(tile.X)-1, int32(tile.Y)+1, int32(tile.Z)))
	})
	w.settle()
	if err := a.SayToNPC("hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Hello. How may I help you Alice?" }, 4*time.Second); err != nil {
		t.Fatalf("shopkeeper: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	if err := a.SayToNPC("wares"); err != nil {
		t.Fatal(err)
	}
	armor := gameTestItemSprite(w.gameSessionFixture, 2467)
	if _, err := a.Wait(func(e testclient.Event) bool {
		if e.Op == 0x7A {
			for _, o := range e.ShopOffers {
				if o.ClientID == armor {
					return true
				}
			}
		}
		return false
	}, 4*time.Second); err != nil {
		t.Fatalf("New store: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.onQueue(func(*world.Game) {})
	// Both NPCs hear "wares". The Lua callback reopens the shop before the merchant.
	if len(h.released) != 2 || h.released[0][0].ID < 0 || h.released[0][1].ID < 0 || h.released[1][0].ID < 0 || h.released[1][1].ID < 0 || h.released[0] == h.released[1] {
		t.Fatalf("old refs: %v", h.released)
	}
}

type npcShopCallRecorder struct {
	world.GameScripts
	npc      *world.NPC
	calls    []npcShopCall
	releases [][2]world.ShopRef
}

type npcShopCall struct {
	item uint32
	sub  uint8
}

func (h *npcShopCallRecorder) LoadNPC(n *world.NPC, d *datapack.NpcType) bool {
	h.npc = n
	return h.GameScripts.LoadNPC(n, d)
}

func (h *npcShopCallRecorder) OnNPCShop(_ *world.NPC, _ world.ShopRef, _ *world.Player, id uint32, sub, _ uint8, _, _ bool) {
	h.calls = append(h.calls, npcShopCall{id, sub})
}

func (h *npcShopCallRecorder) ReleaseShopRefs(_ *world.NPC, buy, sell world.ShopRef) {
	h.releases = append(h.releases, [2]world.ShopRef{buy, sell})
}

func TestClosingShopReleasesCallbacks860(t *testing.T) {
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{realDatapack: true, noAmbientSpawns: true, place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) })})
	a := w.clients["Alice"]
	var h *npcShopCallRecorder
	w.onQueue(func(g *world.Game) {
		h = &npcShopCallRecorder{GameScripts: g.Scripts}
		g.Scripts = h
		g.CreateNPC("XML82Example", tile)
	})
	w.settle()
	buy, sell := world.ShopRef{ID: 11}, world.ShopRef{ID: 12}
	open := func() {
		t.Helper()
		var ok bool
		w.onQueue(func(g *world.Game) {
			ok = g.OpenShop(h.npc, g.PlayerByName("Alice").ID(), []world.ShopOffer{{ItemID: 2148, Name: "gold", BuyPrice: 1, SellPrice: 1}}, buy, sell)
		})
		if !ok {
			t.Fatal("shop didn't open")
		}
		if _, err := a.WaitOp(0x7B, 4*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	check := func(n int) {
		t.Helper()
		w.onQueue(func(*world.Game) {})
		if len(h.releases) != n || h.releases[n-1] != ([2]world.ShopRef{buy, sell}) {
			t.Fatalf("releases: %+v", h.releases)
		}
	}
	open()
	if err := a.CloseShop(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7C, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	check(1)
	open()
	w.onQueue(func(g *world.Game) {
		if !g.ReloadInfo(world.RELOAD_NPCS, 0) {
			t.Error("reload failed")
		}
	})
	if _, err := a.WaitOp(0x7C, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	check(2)
	open()
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := a.ExpectClosed(4 * time.Second); err != nil {
		t.Fatalf("logout did not close the connection: %v", err)
	}
	w.onQueue(func(g *world.Game) {
		if g.PlayerByName("Alice") != nil {
			t.Error("logout left Alice in the world")
		}
	})
	check(3)
}
