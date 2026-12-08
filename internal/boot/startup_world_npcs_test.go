// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type npcDialogueStep struct {
	say, reply string
}

// Load the named NPC on the world queue before logging in the client.
// The SQL rows seed only Alice's backpack. No original script or XML is replaced.
func startNPCDialogueFixture(t *testing.T, name string, vocation int, inventory ...[2]int) (*observedGameFixture, *testclient.Game) {
	t.Helper()
	alice := levelEightKnight
	alice.voc = vocation
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	var tile position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}, {0, -1}}, func(_ *Server, x, y, z int32) {
			tile = gameTestPosition(x+1, y, z)
		}),
		seed: func(t *testing.T, db *sql.DB) {
			for index, item := range inventory {
				if _, err := db.Exec(
					"INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,?,101,?,?,X'')",
					300+index, item[0], item[1],
				); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	var uid uint32
	var loaded bool
	w.onQueue(func(g *world.Game) {
		// An idle response can change focus before the pending greeting.
		g.SetNPCRandom(func(_, hi int32) int32 { return hi })
		uid, loaded = g.CreateNPC(name, tile)
		if uid != 0 {
			g.CreatureByID(uid).SetNoMove(true)
		}
	})
	if !loaded || uid == 0 {
		t.Fatalf("%s.xml in %v: loaded=%t, uid=%d", name, tile, loaded, uid)
	}
	w.settle()
	return w, w.clients["Alice"]
}

func runNPCDialogue(t *testing.T, c *testclient.Game, lines ...npcDialogueStep) {
	t.Helper()
	for _, line := range lines {
		if err := c.SayToNPC(line.say); err != nil {
			t.Fatalf("%q: %v", line.say, err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool {
			return e.Op == 0xAA && strings.Contains(e.Text, line.reply)
		}, 5*time.Second); err != nil {
			t.Fatalf("%q: expected %q: %v\n%s", line.say, line.reply, err, formatGameEventHistory(c.Hist))
		}
	}
}

func checkNPCTransactionInventory(t *testing.T, w *observedGameFixture, money uint64, counts map[uint16]uint32) {
	t.Helper()
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		if got := p.Money(); got != money {
			t.Errorf("balance=%d, expected %d", got, money)
		}
		for id, want := range counts {
			if got := p.ItemCount(id, -1); got != want {
				t.Errorf("item %d: quantity=%d, expected %d", id, got, want)
			}
		}
	})
}

// When script call tracing is enabled, pair entry and exit by the NPC's script registration.
func TestDatapackNPCsHandleTradesBlessingsAndTravel860(t *testing.T) {
	t.Run("Aldo", func(t *testing.T) {
		w, c := startNPCDialogueFixture(t, "Aldo", 4, [2]int{6530, 1}, [2]int{2160, 1})
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "I am a bootmaker"},
			npcDialogueStep{"soft boots", "repair your worn soft boots for 10000"},
			npcDialogueStep{"yes", "Here you are."},
		)
		checkNPCTransactionInventory(t, w, 0, map[uint16]uint32{6530: 0, 6132: 1})
	})

	t.Run("Alice", func(t *testing.T) {
		w, c := startNPCDialogueFixture(t, "Alice", 4, [2]int{2152, 20})
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "Welcome, Alice!"},
			npcDialogueStep{"first bless", "Do you want to buy the first blessing"},
			npcDialogueStep{"yes", "You have been blessed"},
		)
		checkNPCTransactionInventory(t, w, 0, nil)
		var blessed bool
		w.onQueue(func(g *world.Game) { blessed = g.PlayerByName("Alice").HasBlessing(1) })
		if !blessed {
			t.Error("first blessing absent")
		}
	})

	t.Run("Lola", func(t *testing.T) {
		w, c := startNPCDialogueFixture(t, "Lola", 4, [2]int{2152, 5})
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "I sell chairs"},
			npcDialogueStep{"chairs", "I sell wooden"},
		)
		if err := c.SayToNPC("trade"); err != nil {
			t.Fatal(err)
		}
		offers, err := c.WaitOp(0x7A, 5*time.Second)
		if err != nil {
			t.Fatalf("Lola window: %v\n%s", err, formatGameEventHistory(c.Hist))
		}
		sprite := gameTestItemSprite(w.gameSessionFixture, 3901)
		for _, offer := range offers.ShopOffers {
			if offer.ClientID != sprite || offer.BuyPrice != 500 {
				continue
			}
			if err := c.PurchaseItem(sprite, offer.SubType, 1, false, false); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Wait(func(e testclient.Event) bool {
				return e.Op == 0xB4 && strings.Contains(e.Text, "Bought 1x")
			}, 5*time.Second); err != nil {
				t.Fatalf("Chair purchase: %v\n%s", err, formatGameEventHistory(c.Hist))
			}
			checkNPCTransactionInventory(t, w, 0, map[uint16]uint32{3901: 1})
			return
		}
		t.Fatal("Chair 3901 by 500 gp absent no 0x7A")
	})

	t.Run("Varkhal", func(t *testing.T) {
		_, c := startNPCDialogueFixture(t, "Varkhal", 4)
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "Welcome, Alice!"},
			npcDialogueStep{"druid paws", "Do you want druid paws addon"},
			npcDialogueStep{"no", "Not good enough"},
		)
	})

	t.Run("bankman billy", func(t *testing.T) {
		w, c := startNPCDialogueFixture(t, "bankman billy", 4, [2]int{2148, 100})
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "Hello. How may I help you Alice?"},
			npcDialogueStep{"change gold", "How many platinum coins"},
			npcDialogueStep{"1", "platinum coins for you?"},
			npcDialogueStep{"yes", "Here you are."},
		)
		checkNPCTransactionInventory(t, w, 100, map[uint16]uint32{2148: 0, 2152: 1})
	})

	t.Run("cityguard", func(t *testing.T) {
		_, c := startNPCDialogueFixture(t, "cityguard", 4)
		north := c.V.Pos
		north.Y--
		if err := c.Move(position.NORTH); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(e testclient.Event) bool {
			return e.Op == 0x6D && c.V.Pos == north
		}, 5*time.Second); err != nil {
			t.Fatalf("step in front of the guard: %v\n%s", err, formatGameEventHistory(c.Hist))
		}
		runNPCDialogue(t, c, npcDialogueStep{"hi", "Nothing to see here, move along."})
	})

	for _, name := range []string{"oracle", "oracle the second"} {
		t.Run(name, func(t *testing.T) {
			_, c := startNPCDialogueFixture(t, name, 0)
			runNPCDialogue(t, c,
				npcDialogueStep{"hi", "ARE YOU PREPARED O FACE YOUR DESTINY?"},
				npcDialogueStep{"yes", "IN WHICH TOWN DO YOU WANT TO LIVE"},
				npcDialogueStep{"carlin", "IN CARLIN! AND WHAT PROFESSION"},
			)
		})
	}

	t.Run("ruby", func(t *testing.T) {
		_, c := startNPCDialogueFixture(t, "ruby", 4)
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "Welcome on board"},
			npcDialogueStep{"stupid", "Take this!"},
		)
	})
}

// These NPCs execute native XML actions in World. Record effects separately
// from the Lua Enter/Exit counts, even when the observer is enabled.
func TestXMLNPCsTeachSpellsAndSellMailItems860(t *testing.T) {
	t.Run("helmut", func(t *testing.T) {
		w, c := startNPCDialogueFixture(t, "helmut", 1, [2]int{2148, 80})
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "Oh, be welcome Alice."},
			npcDialogueStep{"find person", "Do you want to learn the spell 'Find person' for 80 gold?"},
			npcDialogueStep{"yes", "Use your knowledge wisely."},
		)
		checkNPCTransactionInventory(t, w, 0, nil)
		var saved bool
		w.onQueue(func(g *world.Game) { saved = g.PlayerByName("Alice").Save(false) })
		if !saved {
			t.Fatal("player recording after learning the magic failed")
		}
		var known int
		if err := w.db.QueryRow("SELECT COUNT(*) FROM player_spells WHERE player_id=11 AND lower(name)='find person'").Scan(&known); err != nil {
			t.Fatal(err)
		}
		if known != 1 {
			t.Fatalf("Find Person at player_spells: %d, expected 1", known)
		}
	})

	t.Run("mailman maily", func(t *testing.T) {
		w, c := startNPCDialogueFixture(t, "mailman maily", 4, [2]int{2148, 23})
		runNPCDialogue(t, c,
			npcDialogueStep{"hi", "Hello. How may I help you Alice?"},
			npcDialogueStep{"parcel", "Do you want to buy a parcel for 15 gold?"},
			npcDialogueStep{"yes", "Here you are. Don't forget"},
		)
		checkNPCTransactionInventory(t, w, 8, map[uint16]uint32{2595: 1, 2599: 1})
		runNPCDialogue(t, c,
			npcDialogueStep{"letter", "Do you want to buy a letter for 8 gold?"},
			npcDialogueStep{"yes", "Here it is. Don't forget"},
		)
		checkNPCTransactionInventory(t, w, 0, map[uint16]uint32{2595: 1, 2599: 1, 2597: 1})
	})
}

type cityguardThinkObserver struct {
	world.GameScripts
	guardID uint32
	first   chan position.Position
}

func (s *cityguardThinkObserver) OnNPCThink(npc *world.NPC) {
	s.GameScripts.OnNPCThink(npc)
	if npc.ID() == s.guardID && s.first != nil {
		s.first <- npc.Position()
		s.first = nil
	}
}

func TestCityguardChasesPlayer860(t *testing.T) {
	const deadline = 5 * time.Second
	const warning = "We do not tolerate people like you here!"
	var post position.Position
	w := startObservedGame(t, observedGameConfig{
		config:          "worldType = \"open\"\nprotectionLevel = 1\n",
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {2, 0}}, func(_ *Server, x, y, z int32) {
			post = gameTestPosition(x+2, y, z)
		}),
		seed: func(t *testing.T, db *sql.DB) {
			// The guard deals up to 300 damage per think after closing in.
			if _, err := db.Exec("UPDATE players SET health=2000, healthmax=2000 WHERE id=11"); err != nil {
				t.Fatal(err)
			}
		},
	})
	client := w.clients["Alice"]
	targetPos := w.players["Alice"].pos
	start := len(client.Hist)
	firstThink := make(chan position.Position, 1)
	var targetID, guardID uint32
	var loaded bool
	w.onQueue(func(g *world.Game) {
		alice, bob := g.PlayerByName("Alice"), g.PlayerByName("Bob")
		targetID = alice.ID()

		params := world.NewCombatParams()
		params.Type = enums.COMBAT_PHYSICALDAMAGE
		before := bob.Health()
		if !g.CombatHealth(targetID, bob.ID(), -2, -2, params) || bob.Health() != before-1 ||
			alice.Skull() != enums.SKULL_WHITE || !alice.IsPzLocked() || bob.Skull() >= enums.SKULL_WHITE {
			t.Errorf("aggression PvP: Alice skull=%v pzLock=%t, Bob skull=%v PV=%d→%d",
				alice.Skull(), alice.IsPzLocked(), bob.Skull(), before, bob.Health())
			return
		}

		// Marking the tile on the queue keeps the target and position identical in both cases.
		alice.Tile().SetFlag(world.TILESTATE_PROTECTIONZONE)
		observer := &cityguardThinkObserver{GameScripts: g.Scripts, first: firstThink}
		g.Scripts = observer
		guardID, loaded = g.CreateNPC("cityguard", post)
		observer.guardID = guardID
	})
	if t.Failed() {
		t.FailNow()
	}
	if !loaded || guardID == 0 {
		t.Fatalf("cityguard.xml in %v: loaded=%t, UID=%d", post, loaded, guardID)
	}

	select {
	case got := <-firstThink:
		if got != post {
			t.Fatalf("control PZ: guard at %v after onThink, post %v", got, post)
		}
	case <-time.After(deadline):
		t.Fatal("Cityguard onThink didn't run.")
	}

	// The 0xAB reply follows the observed onThink on the game queue.
	if err := client.RequestChannels(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WaitOp(0xAB, deadline); err != nil {
		t.Fatalf("8.60 PZ control barrier: %v", err)
	}
	if got := client.V.CreaturePos[guardID]; got != post {
		t.Fatalf("Control PZ: client sees guard %d in %v, post %v", guardID, got, post)
	}
	rejectMatchingGameEvents(t, "Cityguard spoke or moved while the target was in a PZ", client.Hist[start:], func(e testclient.Event) bool {
		return (e.Op == 0xAA && e.Name == "Cityguard") || (e.Op == 0x6D && e.Old == post)
	})

	w.onQueue(func(g *world.Game) {
		alice := g.PlayerByName("Alice")
		if alice.ID() != targetID || alice.Position() != targetPos || alice.Skull() != enums.SKULL_WHITE ||
			!alice.IsPzLocked() || !alice.Tile().HasFlag(world.TILESTATE_PROTECTIONZONE) {
			t.Error("target lost position, skull, pzLock or flag control")
			return
		}
		alice.Tile().ResetFlag(world.TILESTATE_PROTECTIONZONE)
	})
	if t.Failed() {
		t.FailNow()
	}

	var said, moved bool
	var step position.Position
	_, err := client.Wait(func(e testclient.Event) bool {
		if e.Op == 0xAA && e.Class == byte(enums.SPEAK_SAY) && e.Name == "Cityguard" && e.Text == warning {
			said = true
		}
		if e.Op == 0x6D && e.Old == post {
			moved, step = true, e.Pos
		}
		return said && moved
	}, deadline)
	if err != nil {
		t.Fatalf("pursuit outside the PZ: speech=%t step=%t: %v\n%s", said, moved, err, formatGameEventHistory(client.Hist[start:]))
	}
	// 0x6D supplies position and stack; the UID comes from the client's reconstructed map.
	if got := client.V.CreaturePos[guardID]; got != step || step == targetPos ||
		!position.AreInRange3(1, 1, 0, post, step) || !position.AreInRange3(1, 1, 0, targetPos, step) {
		t.Fatalf("Step 0x6D from %v to %v: client sees guard %d in %v, target in %v", post, step, guardID, got, targetPos)
	}
}

func TestOriginalNPCDialogue860(t *testing.T) {
	t.Run("Donald", func(t *testing.T) {
		const bread = 2691
		w, c := startNPCDialogueFixture(t, "Donald", 4, [2]int{2148, 8})
		checkTrace := traceNPCDialogue(w)

		runNPCDialogue(t, c, npcDialogueStep{"hi", "I sell ham, meat"})
		if err := c.SayToNPC("trade"); err != nil {
			t.Fatal(err)
		}
		shop, err := c.WaitOp(0x7A, 5*time.Second)
		if err != nil {
			t.Fatalf("Donald window: %v\n%s", err, formatGameEventHistory(c.Hist))
		}
		sprite := gameTestItemSprite(w.gameSessionFixture, bread)
		i := slices.IndexFunc(shop.ShopOffers, func(offer testclient.ShopOffer) bool {
			return offer.ClientID == sprite && offer.BuyPrice == 8
		})
		if i < 0 {
			t.Fatalf("bread %d to 8 gp absent no 0x7A: %+v", bread, shop.ShopOffers)
		}
		subtype := shop.ShopOffers[i].SubType

		buy := func(amount uint8, reply string) {
			t.Helper()
			w.sendAndObserveGameAction(c, func() error {
				return c.PurchaseItem(sprite, subtype, amount, false, false)
			}, func(e testclient.Event) bool {
				return e.Op == 0xB4 && e.Text == reply
			})
		}
		buy(2, "You do not have enough money.")
		checkNPCTransactionInventory(t, w, 8, map[uint16]uint32{bread: 0})

		w.advance(5000) // World clock in ms to expire the shop delay.
		buy(1, "Bought 1x brown bread for 8 gold.")
		checkNPCTransactionInventory(t, w, 0, map[uint16]uint32{bread: 1})

		checkTrace("Donald.xml", "onCreatureSay", "onCreatureSay", "onPlayerTrade", "onPlayerTrade")
	})

	t.Run("Eryn", func(t *testing.T) {
		const rod, starterStorage = 2182, 30002
		const gift = "Here you are young adept, take care yourself."
		w, c := startNPCDialogueFixture(t, "Eryn", 2, [2]int{2148, 20})
		checkTrace := traceNPCDialogue(w)

		checkState := func(count uint32, storage string, exists bool) {
			t.Helper()
			checkNPCTransactionInventory(t, w, 20, map[uint16]uint32{rod: count})
			var got string
			var found bool
			w.onQueue(func(g *world.Game) {
				got, found = g.PlayerByName("Alice").Storage(starterStorage)
			})
			if got != storage || found != exists {
				t.Fatalf("storage %d: value=%q present=%t, expected %q/%t", starterStorage, got, found, storage, exists)
			}
		}
		// An explicit creature ID makes the NPC reply privately to that player.
		say := func(text, reply string) {
			t.Helper()
			w.sendAndObserveGameAction(c, func() error { return c.SayToNPC(text) }, func(e testclient.Event) bool {
				return e.Op == 0xAA && e.Name == "Eryn" && e.Class == byte(enums.SPEAK_PRIVATE_NP) && e.Text == reply
			})
		}

		checkState(0, "", false)
		runNPCDialogue(t, c, npcDialogueStep{"hi", "I sell runes, potions, wands and rods."})
		say("first rod", "So you ask me for a {snakebite rod} to begin your advanture?")
		say("yes", gift)
		checkState(1, "1", true)

		say("first rod", "What? I have already gave you one {snakebite rod}!")
		start := len(c.Hist)
		if err := c.SayToNPC("yes"); err != nil {
			t.Fatal(err)
		}
		// The channel reply confirms the server processed the second "yes".
		if err := c.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := c.WaitOp(0xAB, 5*time.Second); err != nil {
			t.Fatalf("barrier after Eryn's refusal: %v", err)
		}
		rejectMatchingGameEvents(t, "Eryn's second delivery", c.Hist[start:], matchesCreatureSpeech(gift))
		checkState(1, "1", true)

		checkTrace("Eryn.xml", "onCreatureSay", "onCreatureSay", "onCreatureSay", "onCreatureSay", "onCreatureSay")
	})
}

func traceNPCDialogue(w *observedGameFixture) func(string, ...string) {
	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			reg := call.Registration
			if reg.Mechanism == "npc" && (reg.Callback == "onCreatureSay" || reg.Callback == "onPlayerTrade") {
				observed = append(observed, call)
			}
		})
	})
	return func(xml string, callbacks ...string) {
		t := w.t
		t.Helper()
		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls = slices.Clone(observed) })
		if len(calls) != 2*len(callbacks) {
			t.Fatalf("%s: expected %d pairs of callbacks, received %+v", xml, len(callbacks), calls)
		}
		for i, callback := range callbacks {
			enter, exit := calls[2*i], calls[2*i+1]
			reg := enter.Registration
			if enter.Phase != script.AuditEnter || exit.Phase != script.AuditExit ||
				enter.ID == 0 || enter.ID != exit.ID || enter.NPCID == 0 || enter.NPCID != exit.NPCID ||
				reg.XMLFile != "data/npc/"+xml || reg.Callback != callback || reg.Mode != script.AuditScript ||
				reg != exit.Registration || enter.Error != "" || exit.Error != "" {
				t.Fatalf("%s %s: Invalid enter/exit: %+v / %+v", xml, callback, enter, exit)
			}
			for _, call := range calls[2*i : 2*i+2] {
				data, err := json.Marshal(call)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("Script call: %s", data)
			}
		}
	}
}

type npcShopAttempt struct {
	npc       *world.NPC
	buy, sell world.ShopRef
	accepted  bool
}

type npcShopRecordingHost struct {
	script.NPCCommerceHost
	attempts []npcShopAttempt
}

func (h *npcShopRecordingHost) OpenShop(npc *world.NPC, pid uint32, offers []world.ShopOffer, buy, sell world.ShopRef) bool {
	accepted := h.NPCCommerceHost.OpenShop(npc, pid, offers, buy, sell)
	h.attempts = append(h.attempts, npcShopAttempt{npc: npc, buy: buy, sell: sell, accepted: accepted})
	return accepted
}

func exerciseDatapackNPCDialogue(t *testing.T, w *observedGameFixture, c *testclient.Game, path string, at position.Position, self uint32, trace *[]script.AuditCall) (datapackScriptCheck, string) {
	t.Helper()
	doc, err := tools.ParseXMLFile(path)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := doc.Root.ReadString("name")
	prompt := readNPCKeywordPrompt(doc.Root, name)
	keyword := prompt.word
	var uid uint32
	var loaded, speechHook bool
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(self)
		p.SetVocation(1)
		home := position.New(at.X, at.Y+1, at.Z)
		defer p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckEndMarker)
		if p.Position() != home && g.TeleportThing(&p.Creature, nil, home, false, false) != enums.RET_NOERROR {
			return
		}
		uid, loaded = g.CreateNPC(strings.TrimSuffix(filepath.Base(path), ".xml"), at)
		for _, reg := range w.s.Scripts.AuditRegistrations() {
			if reg.Callback == "onCreatureSay" && filepath.Base(reg.XMLFile) == filepath.Base(path) {
				speechHook = true
			}
		}
	})
	var got datapackScriptCheck
	if _, err := c.Wait(matchesGameText(enums.MSG_STATUS_CONSOLE_BLUE, scriptCheckEndMarker), 2*time.Second); err != nil {
		t.Fatalf("%s: 8.60 spawn barrier: %v", path, err)
	}
	if !loaded {
		got.cause = "NPC: definition or script unavailable"
		return got, keyword
	}
	if uid == 0 {
		got.cause = "fixture: NPC was not placed"
		return got, keyword
	}
	defer w.onQueue(func(g *world.Game) { g.RemoveCreature(g.CreatureByID(uid)) })
	if _, visible := c.V.CreaturePos[uid]; !visible {
		got.cause = "NPC: spawn missing in 8.60 client"
		return got, keyword
	}
	var calls []script.AuditCall
	var sayPairs int
	replies := 0
	for i, words := range []string{"hi", keyword} {
		w.onQueue(func(*world.Game) { *trace = (*trace)[:0] })
		start := len(c.Hist)
		if err := c.SayToNPC(words); err != nil {
			t.Fatal(err)
		}
		// Stock greet() can send two messages before the same speech turn ends.
		if err := c.RequestChannels(); err != nil {
			t.Fatal(err)
		}
		if _, err := c.WaitOp(0xAB, 2*time.Second); err != nil {
			t.Fatalf("%s, %q: speech barrier: %v", path, words, err)
		}
		history := c.Hist[start:]
		at := firstMatchingGameEvent(history, func(e testclient.Event) bool {
			if i == 1 {
				return prompt.matches(e, name)
			}
			return e.Op == 0xAA && e.Name == name && e.Text != ""
		})
		if at >= 0 {
			replies++
			event := history[at]
			t.Logf("NPC speech %s %q 0x%02x %q offers=%d", filepath.Base(path), words, event.Op, event.Text, len(event.ShopOffers))
		} else if got.cause == "" {
			if i == 0 {
				got.cause = "NPC greeting missing on 8.60"
			} else {
				got.cause = "NPC keyword response missing on 8.60"
			}
		}
		w.onQueue(func(*world.Game) {
			for _, call := range *trace {
				if call.NPCID != uid {
					continue
				}
				calls = append(calls, call)
				if call.Registration.Callback == "onCreatureSay" && call.Phase == script.AuditExit && call.Error == "" {
					sayPairs++
				}
			}
		})
	}
	// Declarative XML uses native speech. Npc::executeResponse skips Lua Enter/Exit
	// for responses without a script.
	got.effect = replies == 2
	recordScriptDispatchResult(&got, calls)
	if speechHook && sayPairs != 2 && got.cause == "" {
		got.cause = "NPC: an interaction is missing its onCreatureSay pair"
	}
	got.pass = got.cause == ""
	return got, keyword
}

type npcInteractionPrompt struct {
	word    string
	replies []string
	prefix  string
}

func (p npcInteractionPrompt) matches(e testclient.Event, name string) bool {
	if p.word == "trade" {
		return e.Op == 0x7A && len(e.ShopOffers) != 0
	}
	return e.Op == 0xAA && e.Name == name &&
		(slices.Contains(p.replies, e.Text) || p.prefix != "" && strings.HasPrefix(e.Text, p.prefix))
}

func readNPCKeywordPrompt(root *tools.XMLNode, name string) npcInteractionPrompt {
	scriptName, _ := root.ReadString("script")
	// Responses from the corresponding branches in data/npc/scripts.
	switch scriptName {
	case "bootmaker.lua":
		return npcInteractionPrompt{word: "boots", prefix: "Do you want to repair your worn soft boots"}
	case "bless.lua":
		return npcInteractionPrompt{word: "first bless", prefix: "Do you want to buy the first blessing"}
	case "runes.lua":
		return npcInteractionPrompt{word: "first rod", prefix: "So you ask me for a {"}
	case "loot.lua":
		return npcInteractionPrompt{word: "helmets", prefix: "I buy royal (40k), warrior (6k)"}
	case "furniture.lua":
		return npcInteractionPrompt{word: "chairs", prefix: "I sell wooden, sofa, red cushioned"}
	case "promotion.lua":
		return npcInteractionPrompt{word: "promot", prefix: "I can promote you for "}
	case "oracle.lua":
		return npcInteractionPrompt{word: "yes", prefix: "What city do you wish to live in?"}
	case "example82.lua":
		return npcInteractionPrompt{word: "trade"}
	}

	fallback := npcInteractionPrompt{word: "bye", replies: []string{"Good bye, Alice!"}}
	var declaration *tools.XMLNode
	for _, child := range root.Children {
		for _, entry := range child.Children {
			key, _ := entry.ReadString("key")
			value, _ := entry.ReadString("value")
			switch key {
			case "module_shop":
				if tools.BooleanString(value) {
					fallback = npcInteractionPrompt{word: "trade"}
				}
			case "travel_destinations":
				dest, _, _ := strings.Cut(value, ",")
				return npcInteractionPrompt{word: dest, prefix: "Do you want to travel to " + dest + " for "}
			case "outfits":
				outfit, _, _ := strings.Cut(value, ",")
				return npcInteractionPrompt{word: outfit, prefix: "Do you want " + outfit + " "}
			}
			words, _ := entry.ReadString("keywords")
			if words == "bye" && declaration == nil {
				declaration = entry
			}
			if words != "" && words != "hi" && words != "bye" && words != "|*|" &&
				!strings.ContainsAny(words, ";|") {
				return readNPCInteractionPrompt(entry, words, name)
			}
		}
	}
	if fallback.word == "bye" && declaration != nil {
		return readNPCInteractionPrompt(declaration, "bye", name)
	}
	return fallback
}

func readNPCInteractionPrompt(interaction *tools.XMLNode, words, name string) npcInteractionPrompt {
	prompt := npcInteractionPrompt{word: words}
	for _, response := range interaction.Children {
		text, _ := response.ReadString("text")
		if response.Name != "response" || text == "" {
			continue
		}
		price := "0"
		for _, action := range response.Children {
			if key, _ := action.ReadString("name"); action.Name == "action" && key == "price" {
				price, _ = action.ReadString("value")
			}
		}
		render := strings.NewReplacer("|NAME|", "Alice", "|NPCNAME|", name, "|PRICE|", price)
		prompt.replies = append(prompt.replies, render.Replace(text))
	}
	return prompt
}

func TestOriginalDerunoSpawnsAtConfiguredPosition860(t *testing.T) {
	at := position.Position{X: 110, Y: 364, Z: 5}
	w := startObservedGame(t, observedGameConfig{place: placeAliceAt(levelEightKnight, at)})
	a := w.clients["Alice"]
	var deruno *testclient.Creature
	for _, c := range a.V.Creatures {
		if c.Name == "Deruno" {
			deruno = c
			break
		}
	}
	if deruno == nil {
		t.Fatal("Derum not visible on the map")
	}
	if deruno.Outfit.LookType != 132 {
		t.Fatalf("Deruno's appearance=%d", deruno.Outfit.LookType)
	}
	var n uint32
	w.onQueue(func(g *world.Game) { n = g.Status.NpcsOnline() })
	if n == 0 {
		t.Fatal("NPC counter is empty")
	}
}

func TestOriginalNPCCommandLoadsNPC860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil), seed: func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET group_id=6 WHERE id=11`) }})
	a := w.clients["Alice"]
	var before, after uint32
	w.onQueue(func(g *world.Game) { before = g.Status.NpcsOnline() })
	mark := len(a.Hist)
	if err := a.Say(enums.SPEAK_SAY, "/n XML82Example"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == "Sorry, not possible." }, 4*time.Second); err != nil {
		t.Fatalf("/n: %v; %s", err, formatGameEventHistory(a.Hist[mark:]))
	}
	w.settle()
	w.onQueue(func(g *world.Game) { after = g.Status.NpcsOnline() })
	if after != before {
		t.Fatalf("/n created NPC: %d -> %d", before, after)
	}
	requireObservedMagicEffect(t, a.Hist[mark:], uint32(enums.MAGIC_EFFECT_POFF))
}

func TestOriginalDerunoInitialState860(t *testing.T) {
	env := newReservedEnv(t, "")
	var observer *npcItemBuyScriptProbe
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		observer = &npcItemBuyScriptProbe{GameScripts: s.Game.Scripts}
		s.Game.Scripts = observer
	}
	s, done := startRun(t, env)
	t.Cleanup(func() { s.Shutdown(); <-done })
	if observer == nil || !observer.seen || observer.pos != (position.Position{X: 110, Y: 365, Z: 5}) || observer.dir != position.NORTH {
		t.Fatalf("initial Deruno: %+v", observer)
	}
}

func TestBootLoadsNPCsInDatapackOrder860(t *testing.T) {
	env := newReservedEnv(t, "")
	file := filepath.Join(t.TempDir(), "spawns.xml")
	xml := `<spawns><spawn centerx="110" centery="365" centerz="5" radius="1"><npc name="Deruno" x="0" y="0" z="5" spawntime="60"/></spawn><spawn centerx="0" centery="0" centerz="0" radius="1"><npc name="Deruno" x="0" y="0" z="0" spawntime="60"/></spawn><spawn centerx="99" centery="139" centerz="6" radius="1"><npc name="The Oracle" x="0" y="0" z="6" spawntime="60"/></spawn></spawns>`
	if err := os.WriteFile(file, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	var events []string
	var offQueue bool
	env.opts.beforeLoadSpawns = func(s *Server, hdr *otbm.Header) {
		hdr.SpawnFile = file
		record := func(name string) {
			if !s.Queue.OnQueue() {
				offQueue = true
			}
			events = append(events, name)
		}
		s.Game.Scripts = houseOwnerChangeScriptProbe{GameScripts: s.Game.Scripts, record: record, game: s.Game}
		s.Game.HouseRecords = houseOwnerChangeRecordingStore{s.Game.HouseRecords.(houseOwnerChangeRecords), record}
		// Load raids after NPC startup, start the raid scheduler, then load quests.
		afterNPC := s.Game.AfterNPCStartup
		s.Game.AfterNPCStartup = func() {
			if s.Raids != nil || s.Quests != nil {
				record("premature-raids-quests")
			}
			record("before-raids")
			afterNPC()
			if s.Raids == nil || s.Quests != nil {
				record("wrong-raids-quests")
			}
			record("after-raids")
		}
		afterRaid := s.Game.AfterRaidStartup
		s.Game.AfterRaidStartup = func() {
			record("before-quests")
			afterRaid()
			if s.Quests == nil {
				record("missing-quests")
			}
			record("after-quests")
		}
	}
	s, done := startRun(t, env)
	t.Cleanup(func() { s.Shutdown(); <-done })
	want := []string{"load", "load", "load", "houses", "appear:110,365,5", "appear:99,139,6",
		"before-raids", "after-raids", "before-quests", "after-quests", "storage", "startup"}
	if offQueue || !slices.Equal(events, want) {
		t.Fatalf("outside the queue=%v; events=%v; expected=%v", offQueue, events, want)
	}
}

type datapackNPCFixture struct {
	world.GameScripts
	released [][2]world.ShopRef
}

func (h *datapackNPCFixture) ReleaseShopRefs(n *world.NPC, buy, sell world.ShopRef) {
	h.released = append(h.released, [2]world.ShopRef{buy, sell})
	h.GameScripts.ReleaseShopRefs(n, buy, sell)
}
