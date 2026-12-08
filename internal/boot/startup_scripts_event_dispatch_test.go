// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

const scriptClientEventTimeout = 4 * time.Second

func seedAdministratorRole(t *testing.T, db *sql.DB) {
	t.Helper()
	// groups.xml: God = id 6, access 5.
	execFixtureSQL(t, db, "UPDATE players SET group_id=6 WHERE id=11")
}

func sendScriptTestSpeech(c *testclient.Game, text string) func() error {
	return func() error { return c.Say(enums.SPEAK_SAY, text) }
}

func requireScriptClientOpcode(t *testing.T, c *testclient.Game, op byte) testclient.Event {
	t.Helper()
	ev, err := c.WaitOp(op, scriptClientEventTimeout)
	if err != nil {
		t.Fatalf("waiting 0x%02X: %v", op, err)
	}
	return ev
}

func registerScriptTestFixture(t *testing.T, w *observedGameFixture, source string, register func(*tools.XMLNode) bool) {
	t.Helper()
	doc, err := tools.ParseXML("scripts_event_dispatch_test.xml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	var ok bool
	w.onQueue(func(*world.Game) { ok = register(doc.Root) })
	if !ok {
		t.Fatalf("fixture Lua not registered: %s", source)
	}
}

func TestCommandsTalkActionShowsGoldenList860(t *testing.T) {
	golden, err := os.ReadFile(filepath.Join(refRoot(t), "../../internal/script/testdata/commands_golden.txt"))
	if err != nil {
		t.Fatal(err)
	}
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice), seed: seedAdministratorRole})
	a := w.clients["Alice"]
	hist := w.sendAndObserveGameAction(a, sendScriptTestSpeech(a, "/commands"), matchesGameOpcode(0x96))
	sprite := w.s.Items.Get(2160).ClientID
	requireGameEventSequence(t, "/commands window", hist["Alice"], func(e testclient.Event) bool {
		return e.Op == 0x96 && e.Item != nil && e.Item.ClientID == sprite && e.Text == string(golden)
	})
	for _, name := range []string{"Alice", "Bob"} {
		rejectMatchingGameEvents(t, "fala consumida", hist[name], matchesCreatureSpeech("/commands"))
	}
}

func TestChangeGenderTalkActionChecksPremiumAndCost860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config: "freePremium = false\n",
		place:  placeChatTestCharacters(chatTestMage, chatTestNovice),
		seed: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, "UPDATE accounts SET premdays=0 WHERE id=10", "UPDATE players SET sex=0 WHERE id=11")
		},
	})
	const literal = `literal\text "quoted"`
	a := w.clients["Alice"]
	want := matchesGameText(enums.MSG_INFO_DESCR, "Sorry, not enough premium time - changing gender costs 3 premium days.")
	for _, speech := range []string{"!changender", "!changender " + literal} {
		hist := w.sendAndObserveGameAction(a, sendScriptTestSpeech(a, speech), want)
		// The testclient converts the AddMagicEffect byte (effect + 1) to the internal ID.
		requireGameEventSequence(t, speech, hist["Alice"], want, matchesCombatImpactAt(a.V.Pos, uint32(enums.MAGIC_EFFECT_POFF)))
		for _, name := range []string{"Alice", "Bob"} {
			rejectMatchingGameEvents(t, "fala consumida", hist[name], matchesCreatureSpeech(speech))
		}
	}

	// The mod ignores param. A second buffer echoes inert input to observe VM bytes.
	registerScriptTestFixture(t, w, `<talkaction words="!echoliteral" event="buffer"><![CDATA[
		doPlayerSendTextMessage(cid, MESSAGE_INFO_DESCR, param)
	]]></talkaction>`, func(n *tools.XMLNode) bool {
		return w.s.Scripts.TalkActions.ParseEventNode(n, "", false)
	})
	w.sendAndObserveGameAction(a, sendScriptTestSpeech(a, "!echoliteral "+literal), matchesGameText(enums.MSG_INFO_DESCR, literal))
}

func TestScheduledServerSaveWarnsAndCleansMap860(t *testing.T) {
	alice := chatTestMage
	alice.items = [][3]int{{int(world.SLOT_RIGHT), 2376, 1}, {int(world.SLOT_LEFT), 2406, 1}}
	place := placeChatTestCharacters(alice)
	w := startObservedGame(t, observedGameConfig{manualTime: true, config: "storeTrash = true\n", place: func(s *Server) []gameTestCharacter {
		players := place(s)
		if players != nil {
			// Mark the movable item as OTBM-loaded on the same tile.
			item := s.Game.CreateItem(2382, 1)
			item.SetLoadedFromMap(true)
			s.Game.Map.TileAt(players[0].pos).InternalAddItem(item)
		}
		return players
	}})
	a := w.clients["Alice"]
	epoch := time.UnixMilli(w.events.now)
	clock := &gameEventClock{Queue: w.s.Queue}
	pos := a.V.Pos
	var luaErr error
	w.onQueue(func(*world.Game) {
		w.s.scriptDeps.Scheduler = scriptEventClock{clock}
		luaErr = w.s.Scripts.GlobalEvents.Interface().State().DoString(`
			local schedule = addEvent
			addEvent = function(callback, delay, ...)
				assert(delay == 30000)
				return schedule(callback, delay, ...)
			end
		`)
	})
	if luaErr != nil {
		t.Fatal(luaErr)
	}

	moved := []struct {
		slot   world.Slot
		sprite uint16
	}{
		{world.SLOT_RIGHT, w.s.Items.Get(2376).ClientID},
		{world.SLOT_LEFT, w.s.Items.Get(2406).ClientID},
	}
	for _, item := range moved {
		w.sendAndObserveGameAction(a, func() error {
			return a.ThrowFromSlot(int(item.slot), pos, 1)
		}, matchesTileItemEvent(0x6A, pos, 2, item.sprite))
	}

	tickAt := func(at time.Time) {
		w.onQueue(func(g *world.Game) { g.Scripts.GlobalThink(at.UnixMilli()) })
	}
	advanceScheduled := func(elapsed time.Duration) {
		w.onQueue(func(*world.Game) { clock.advance(elapsed.Milliseconds()) })
	}
	console := w.s.opts.Stdout.(*syncBuf)
	before := len(console.String())
	from := len(a.Hist)
	tickAt(epoch.Add(901 * time.Second))
	for _, countdown := range []string{"120", "30"} {
		if countdown == "30" {
			advanceScheduled(90 * time.Second)
		}
		want := matchesGameText(enums.MSG_STATUS_WARNING, "Full server save within "+countdown+" seconds, please mind it may freeze!")
		if _, err := a.Wait(want, scriptClientEventTimeout); err != nil {
			t.Fatalf("Save warning (%s s): %v\n%s", countdown, err, formatGameEventHistory(a.Hist[from:]))
		}
	}
	advanceScheduled(30 * time.Second)
	console.waitFor(t, before, "> SAVE: Complete in ", scriptClientEventTimeout)
	requireInOrder(t, console.String()[before:], "> Saving server...", "> SAVE: Complete in ")

	tickAt(epoch.Add(7201 * time.Second))
	for _, msg := range []string{
		"Game map cleaning within 30 seconds, please pick up your items!",
		"Game map cleaned, next clean in 2 hours.",
	} {
		if strings.HasPrefix(msg, "Game map cleaned") {
			advanceScheduled(30 * time.Second)
		}
		if _, err := a.Wait(matchesGameText(enums.MSG_STATUS_WARNING, msg), scriptClientEventTimeout); err != nil {
			t.Fatalf("%s: %v", msg, err)
		}
	}
	var remaining []uint16
	w.onQueue(func(g *world.Game) {
		for _, item := range g.Map.TileAt(pos).Items() {
			remaining = append(remaining, item.ID)
		}
	})
	if !slices.Equal(remaining, []uint16{2382}) {
		t.Fatalf("items after cleaning: %v, want [2382]", remaining)
	}
}

// Run the save hook against the real store while the client remains logged in.
func TestGlobalSaveHookPersistsActivePlayerSQLite(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage)})
	a := w.clients["Alice"]
	execFixtureSQL(t, w.db, "UPDATE players SET online=1 WHERE id=11")
	for _, step := range []struct {
		state  world.GameState
		online int
	}{
		{world.GAMESTATE_CLOSING, 1},
		{world.GAMESTATE_NORMAL, 0},
	} {
		var inWorld bool
		w.onQueue(func(g *world.Game) {
			g.SetGameStateNow(step.state)
			g.Scripts.GlobalSave()
			inWorld = g.PlayerByID(a.V.Self) != nil
		})
		var stored int
		err := w.db.QueryRow("SELECT online FROM players WHERE id=11").Scan(&stored)
		if !inWorld || stored != step.online || err != nil {
			t.Fatalf("onGlobalSave in %d: player in the world=%v, online=%d, error=%v", step.state, inWorld, stored, err)
		}
	}
}

func TestPlayerAdvanceSavesAndServerSaveWarns860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{place: placeChatTestCharacters(chatTestMage, chatTestNovice), seed: seedAdministratorRole})
	a, b := w.clients["Alice"], w.clients["Bob"]
	advance := matchesGameText(enums.MSG_EVENT_ADVANCE, "You advanced from Level 10 to Level 11.")
	w.sendAndObserveGameAction(a, sendScriptTestSpeech(a, "/addskill Alice, level, 1"), advance)
	var level int
	if err := w.db.QueryRow("SELECT level FROM players WHERE id=11").Scan(&level); err != nil || level != 11 {
		t.Fatalf("level recorded by advancesave.lua in session: %d, %v", level, err)
	}

	// Advance active-session idle near the config.lua.dist limits in ms.
	w.onQueue(func(g *world.Game) { g.PlayerByID(b.V.Self).SetIdleTime(839500) })
	warn := matchesGameText(enums.MSG_STATUS_WARNING, "You have been idle for 14 minutes, you will be disconnected in one minute if you are still idle.")
	if _, err := b.Wait(warn, scriptClientEventTimeout); err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(g *world.Game) { g.PlayerByID(b.V.Self).SetIdleTime(900000) })
	if err := b.ExpectClosed(scriptClientEventTimeout); err != nil {
		t.Fatal(err)
	}
}

// Check callback order and the timer boundary while a client is connected.
func TestGlobalTimerFiresAtConfiguredTime860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{manualTime: true, place: placeChatTestCharacters(chatTestMage)})
	a := w.clients["Alice"]
	registerScriptTestFixture(t, w, `<globalevent name="clocktimer" time="21:35:11" event="buffer"><![CDATA[
		doBroadcastMessage("timer tick " .. time)
	]]></globalevent>`, func(n *tools.XMLNode) bool {
		return w.s.Scripts.GlobalEvents.ParseEventNode(n, "", false)
	})

	target := time.Date(2026, 11, 23, 21, 35, 11, 0, time.Local)
	w.onQueue(func(g *world.Game) { g.Scripts.GlobalTimer(target) })
	want := matchesGameText(enums.MSG_STATUS_WARNING, "timer tick "+strconv.Itoa(0x15230B)) // The timer callback packs the hour, minute, and second into three bytes, with the hour first.
	if _, err := a.Wait(want, scriptClientEventTimeout); err != nil {
		t.Fatal(err)
	}
	mark := len(a.Hist)
	w.onQueue(func(g *world.Game) { g.Scripts.GlobalTimer(target.Add(time.Second)) })
	w.syncClient(a)
	rejectMatchingGameEvents(t, "timer after 21:35:11", a.Hist[mark:], want)
}

func TestInvalidEquipmentSlotWarning860(t *testing.T) {
	place := placeChatTestCharacters(chatTestMage, chatTestNovice, chatTestNovice)
	w := startObservedGame(t, observedGameConfig{
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players != nil {
				players[2].name = "Bobby"
			}
			return players
		},
		seed: func(t *testing.T, db *sql.DB) {
			// 192.0.2.1 in inet_addr order, outside the clients' loopback.
			execFixtureSQL(t, db, "INSERT INTO bans(type,value,param,expires,added,comment) VALUES(1,16908480,4294967295,0,0,'fixture')")
		},
	})
	registerScriptTestFixture(t, w, `<talkaction words="!scriptapis" event="buffer"><![CDATA[
		assert(getPlayerByNameWildcard("bo~", true) == 60)
		assert(doPlayerAddItemEx(cid, 1, false, 11) == false)
		local bans = getBanList(1)
		assert(#bans == 1 and bans[1].param == -1)
		assert(db.storeQuery("SELECT id FROM players WHERE id = 0") == false)
		local id = db.storeQuery("SELECT x'61620063' AS payload")
		local text, size = result.getDataStream(id, "payload")
		assert(text == "ab" and size == 4)
		assert(result.free(id))
		assert(doPlayerSetGroupId(cid, 99) and getPlayerGroupId(cid) == 0)
		doPlayerSendTextMessage(cid, MESSAGE_INFO_DESCR, "script APIs OK")
	]]></talkaction>`, func(n *tools.XMLNode) bool {
		return w.s.Scripts.TalkActions.ParseEventNode(n, "", false)
	})
	a := w.clients["Alice"]
	w.sendAndObserveGameAction(a, sendScriptTestSpeech(a, "!scriptapis"), matchesGameText(enums.MSG_INFO_DESCR, "script APIs OK"))
	if !strings.Contains(w.s.opts.Stdout.(*syncBuf).String(), "(luaDoPlayerAddItemEx) Invalid slot.") {
		t.Fatal("invalid slot warning missing")
	}
}

func TestWritableLetterAndBugReportCallbacks860(t *testing.T) {
	alice := chatTestMage
	alice.items = [][3]int{{int(world.SLOT_LEFT), 2597, 1}}
	place := placeChatTestCharacters(alice)
	w := startObservedGame(t, observedGameConfig{config: "timeBetweenActions = 50\n", place: func(s *Server) []gameTestCharacter {
		// Grant the bug-report permission explicitly so the request reaches the event handler.
		s.Groups.Get(6).Flags |= uint64(1) << enums.PlayerFlag_CanReportBugs
		return place(s)
	}, seed: seedAdministratorRole})
	a := w.clients["Alice"]
	sprite := w.s.Items.Get(2597).ClientID
	open := func() testclient.Event {
		t.Helper()
		if err := a.UseItem(testclient.InventoryPos(int(world.SLOT_LEFT)), sprite, 0, 0); err != nil {
			t.Fatal(err)
		}
		ev := requireScriptClientOpcode(t, a, 0x96)
		if ev.Item == nil || ev.Item.ClientID != sprite || ev.Value != 512 {
			t.Fatalf("card window: %+v", ev)
		}
		return ev
	}
	write := func(id uint32, s string) {
		t.Helper()
		if err := a.WriteText(id, s); err != nil {
			t.Fatal(err)
		}
	}
	stamp := time.Now().Truncate(time.Second)
	w.onQueue(func(g *world.Game) { g.Now = stamp.UnixMilli })

	const letter = "Fulano\nThais"
	first := open()
	write(first.ID, letter)
	second := open()
	if second.ID == first.ID || second.Text != letter || second.Writer != "Alice" || second.Date == "" {
		t.Fatalf("letter after writing: %+v", second)
	}
	w.onQueue(func(g *world.Game) { g.Now = stamp.Add(time.Second).UnixMilli })
	write(second.ID, letter)
	third := open()
	var savedDate int64
	w.onQueue(func(g *world.Game) { savedDate = g.PlayerByID(a.V.Self).InventoryItem(world.SLOT_LEFT).Date() })
	if third.Text != second.Text || third.Writer != second.Writer || third.Date != second.Date || savedDate != stamp.Unix() {
		t.Fatalf("rewrite equal text changed attribute: %+v; date = %d", third, savedDate)
	}
	write(second.ID, "janela vencida")
	fourth := open()
	if fourth.Text != letter || fourth.Writer != "Alice" {
		t.Fatalf("ancient id changed the letter: %+v", fourth)
	}
	write(fourth.ID, "")
	if blank := open(); blank.Text != "" || blank.Writer != "" || blank.Date != "" {
		t.Fatalf("card after reset: %+v", blank)
	}

	const report = "fixture bug report"
	if err := a.ReportBug(report); err != nil {
		t.Fatal(err)
	}
	// The channel list confirms the queue processed the preceding 0xE6.
	if err := a.RequestChannels(); err != nil {
		t.Fatal(err)
	}
	requireScriptClientOpcode(t, a, 0xAB)
	var count int
	if err := w.db.QueryRow("SELECT COUNT(*) FROM server_reports").Scan(&count); err != nil || count != 0 {
		t.Fatalf("reports with the original record: %d, %v", count, err)
	}
	var registered bool
	w.onQueue(func(g *world.Game) {
		const name = "SaveReportBug"
		registered = g.Scripts.HasCreatureEvent(name) && g.PlayerByID(a.V.Self).RegisterEvent(name)
	})
	if !registered {
		t.Fatal("SaveReportBug absent or already registered")
	}
	server := w.s.Config.String(config.ServerName)
	w.sendAndObserveGameAction(a, func() error { return a.ReportBug(report) },
		matchesGameText(enums.MSG_EVENT_DEFAULT, "Your report has been sent to "+server+"."))
	var got string
	if err := w.db.QueryRow("SELECT report FROM server_reports WHERE player_id=11 AND world_id=0").Scan(&got); err != nil || got != report {
		t.Fatalf("recorded report: %q, %v", got, err)
	}
}

func TestTwoTradeHandlersCanVetoRequest860(t *testing.T) {
	aSpec, bSpec := levelEightKnight, levelEightKnight
	aSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	bSpec.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(aSpec, bSpec, nil, nil), seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,2148,1,X''),(21,300,102,2152,1,X'')`)
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	doc, err := tools.ParseXML("trade-fixture.xml", []byte(`<creaturescripts><event type="tradeaccept" name="RejectTradeOnAccept" event="script"><![CDATA[function onTradeAccept(cid,target,item,other) veto_trace=(veto_trace or '')..'1'; return false end]]></event><event type="tradeaccept" name="AllowTradeOnAccept" event="script"><![CDATA[function onTradeAccept(cid,target,item,other) veto_trace=(veto_trace or '')..'2'; return true end]]></event></creaturescripts>`))
	if err != nil {
		t.Fatal(err)
	}
	var setup bool
	w.onQueue(func(g *world.Game) {
		setup = true
		for _, n := range doc.Root.Children {
			if n.Type == tools.ElementNode && !w.s.Scripts.CreatureEvents.ParseEventNode(n, "", false) {
				setup = false
			}
		}
		for _, name := range []string{"RejectTradeOnAccept", "AllowTradeOnAccept"} {
			if !g.PlayerByName("Bob").RegisterEvent(name) {
				setup = false
			}
		}
	})
	if !setup {
		t.Fatal("event log failed")
	}
	bag := gameTestItemSprite(w.gameSessionFixture, 1988)
	for _, c := range []*testclient.Game{a, b} {
		if err := c.UseItem(testclient.InventoryPos(3), bag, 0, 3); err != nil {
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
	if err := a.AcceptTrade(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	markA, markB := len(a.Hist), len(b.Hist)
	if err := b.AcceptTrade(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	var trace string
	var ac, bc uint32
	w.onQueue(func(g *world.Game) {
		trace = w.s.Scripts.CreatureEvents.Interface().State().GetGlobal("veto_trace").String()
		ac = g.PlayerByName("Alice").ItemCount(2148, -1)
		bc = g.PlayerByName("Bob").ItemCount(2152, -1)
	})
	if trace != "12" || ac != 1 || bc != 1 {
		t.Fatalf("trace=%q coins=%d/%d", trace, ac, bc)
	}
	rejectMatchingGameEvents(t, "veto keeps Alice's window open", a.Hist[markA:], func(e testclient.Event) bool { return e.Op == 0x7F })
	rejectMatchingGameEvents(t, "veto keeps Bob's window open", b.Hist[markB:], func(e testclient.Event) bool { return e.Op == 0x7F })
	if err := b.CloseTrade(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0x7F, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WaitOp(0x7F, 4*time.Second); err != nil {
		t.Fatal(err)
	}
}
