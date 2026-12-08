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
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

// Mod item definitions can override base item names. Reloaded quests continue numbering from the last assigned quest ID.
func TestModItemsAndQuestReloadAreWired(t *testing.T) {
	env := newReservedEnv(t, "statusTimeout=0\naccountManager=false\n")
	var tick *gameEventClock
	env.opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
		tick = &gameEventClock{Queue: s.Queue, now: time.Now().UnixMilli()}
		s.Game.Now = func() int64 { return tick.now }
		s.Game.SetEventScheduler(tick)
	}
	s, run := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case <-run:
		case <-time.After(15 * time.Second):
			t.Error("Run did not return during cleanup")
		}
	})

	if it := s.Items.Get(1981); it == nil || it.Name != "highscore book" {
		name := "<nil>"
		if it != nil {
			name = it.Name
		}
		t.Fatalf("item 1981 after mods = %q, want \"highscore book\" (highscorebook.xml)", name)
	}

	type questsView = struct {
		q           any
		n           int
		first, last uint16
	}
	view := make(chan questsView, 1)
	if !s.Queue.Post(func() {
		q := s.Game.Quests
		if q == nil || q.Len() == 0 {
			view <- questsView{}
			return
		}
		view <- questsView{q, q.Len(), q.All()[0].ID, q.LastID()}
	}) {
		t.Fatal("queue rejected the query")
	}
	v0 := <-view
	if v0.n == 0 {
		t.Fatal("Original quests.xml without loaded missions")
	}
	firstBefore, lastBefore := v0.first, v0.last

	r := removedOnQueue(t, s, func() [3]int {
		if !s.Game.ReloadInfo(world.RELOAD_QUESTS, 0) {
			t.Error("queue rejected the quest reload")
		}
		tick.advance(50)
		q := s.Game.Quests
		if q == v0.q || q.Len() == 0 {
			t.Error("the quest list was not replaced by reload")
			return [3]int{}
		}
		return [3]int{q.Len(), int(q.All()[0].ID), int(q.LastID())}
	})
	if r[0] != v0.n {
		t.Fatalf("reload changed the amount of quests: %d → %d", v0.n, r[0])
	}
	// m_lastId is uint16 in both versions and continues across reloads.
	if r[1] != int(lastBefore) || r[2] <= int(lastBefore) || r[1] == int(firstBefore) {
		t.Fatalf("ids after reload: first %d, last %d; first first %d, last %d", r[1], r[2], firstBefore, lastBefore)
	}
}

func TestModCatalogOverridesAndReloadRollback860(t *testing.T) {
	const modID = 42
	const modQuest = "Catalog Mod Quest"
	const xmlQuest = "Example Quest I"
	root := refRoot(t)
	env := newReservedEnv(t, "accountManager=false\nfreePremium=false\nchangeOutfit=0\n")
	xmlDir := linkDatapackForReload(t, root, env.dir)
	t.Chdir(env.dir)
	if err := os.Mkdir("mods", 0o700); err != nil {
		t.Fatal(err)
	}
	const modPath = "mods/catalog_override.xml"
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	writeMod := func(revision string, maxVIPs int) {
		t.Helper()
		write(modPath, fmt.Sprintf(`<mod name="Catalog Mod" enabled="yes">
			<quest name="Catalog Mod Quest" startstorageid="61070" startstoragevalue="1">
				<mission name="Catalog Mod Mission" storageid="61070" startvalue="1" endvalue="2" description="%[1]s"/>
			</quest>
			<outfit id="42" override="yes"><list gender="1" looktype="300" name="Catalog Mod %[1]s"/></outfit>
			<vocation id="42" fromvoc="42" name="Catalog Mod %[1]s"/>
			<group id="42" name="Catalog Mod %[1]s" maxVips="%[2]d"/>
			<channel id="42" name="Catalog Mod %[1]s" override="yes"><vocation name="Catalog Mod %[1]s"/></channel>
		</mod>`, revision, maxVIPs))
	}
	writeMod("Inicial", 2)
	write("spawns.xml", "<spawns/>")
	env.opts.beforeLoadSpawns = func(_ *Server, header *otbm.Header) {
		header.SpawnFile = filepath.Join(env.dir, "spawns.xml")
	}

	db, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	seedAlice(t, db)
	execFixtureSQL(t, db,
		`UPDATE players SET vocation=42, group_id=42 WHERE id=11`,
		`INSERT INTO player_storage (player_id, key, value) VALUES (11, 30031, '1'), (11, 61070, '1')`,
		`INSERT INTO players (id, name, account_id, group_id, town_id, conditions, rank_id) VALUES
			(101, 'VIP A', 10, 1, 1, X'', 0), (102, 'VIP B', 10, 1, 1, X'', 0),
			(103, 'VIP C', 10, 1, 1, X'', 0)`,
		`INSERT INTO account_viplist (account_id, world_id, player_id) VALUES (10, 0, 101), (10, 0, 102), (10, 0, 103)`,
	)

	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	queue := &observedGameFixture{t: t, gameSessionFixture: &gameSessionFixture{s: s}}
	client := dialAlice(t, s, env.ports[1])
	request := func(send func() error, op byte) testclient.Event {
		t.Helper()
		if err := send(); err != nil {
			t.Fatal(err)
		}
		return requireGameOpcode(t, client, op)
	}
	checkQuest := func(id uint16, revision string) {
		t.Helper()
		quests := request(client.RequestQuests, 0xF0).Quests
		if len(quests) != 2 || !slices.ContainsFunc(quests, func(q testclient.QuestEntry) bool {
			return q.Name == modQuest && q.ID == id
		}) || !slices.ContainsFunc(quests, func(q testclient.QuestEntry) bool {
			return q.Name == xmlQuest && q.ID == 2
		}) {
			t.Fatalf("0xF0: expected %s id=%d and %s id=2, received %+v", modQuest, id, xmlQuest, quests)
		}
		missions := request(func() error { return client.RequestQuest(id) }, 0xF1).Missions
		if len(missions) != 1 || missions[0].Description != revision {
			t.Fatalf("0xF1: expected mission %q, received %+v", revision, missions)
		}
	}
	checkOutfit := func(revision string) {
		t.Helper()
		outfits := request(client.RequestOutfit, 0xC8).Outfits
		if !slices.ContainsFunc(outfits, func(o testclient.OutfitChoice) bool {
			return o.LookType == 300 && o.Name == "Catalog Mod "+revision
		}) {
			t.Fatalf("0xC8: outfit mod %q missing", revision)
		}
	}
	checkChat := func(revision string, hasHelp, hasXMLChannel bool) {
		t.Helper()
		channels := request(client.RequestChannels, 0xAB).Channels
		if !slices.Contains(channels, testclient.ChannelInfo{ID: modID, Name: "Catalog Mod " + revision}) ||
			slices.Contains(channels, testclient.ChannelInfo{ID: 9, Name: "Help"}) != hasHelp ||
			slices.Contains(channels, testclient.ChannelInfo{ID: 91, Name: "Canal XML"}) != hasXMLChannel {
			t.Fatalf("0xAB: unexpected mod/XML channels: %+v", channels)
		}
		queue.onQueue(func(g *world.Game) {
			channel, ok := s.Channels.Get(modID)
			_, hasBase := s.Channels.Get(91)
			if !ok || !channel.CheckVocation(modID) || channel.CheckVocation(4) || hasBase != hasXMLChannel {
				t.Errorf("Server catalog: mod=%+v, XML present=%t", channel, hasBase)
			}
			if s.Quests != g.Quests || s.Outfits != g.Outfits || s.Vocations != g.Vocations || s.Groups != g.Groups {
				t.Error("Game and Server published different catalogues")
			}
		})
	}
	reload := func(kind world.ReloadKind, want string) {
		t.Helper()
		var queued bool
		queue.onQueue(func(g *world.Game) { queued = g.ReloadInfo(kind, client.V.Self) })
		if !queued {
			t.Fatalf("recharge %d refused", kind)
		}
		event, err := client.Wait(func(e testclient.Event) bool {
			return e.Op == 0xB4 && (e.Text == "Reloaded successfully." || e.Text == "Failed to reload.")
		}, 5*time.Second)
		if err != nil || event.Text != want {
			t.Fatalf("recharge %d: received %q (%v), expected %q", kind, event.Text, err, want)
		}
	}

	checkQuest(1, "Inicial")
	checkOutfit("Inicial")
	checkChat("Inicial", true, false)
	// A lower configured VIP limit preserves entries already stored for the account.
	if len(client.V.VIP) != 3 {
		t.Fatalf("0xD2: %d VIPs on login, expected 3", len(client.V.VIP))
	}

	writeMod("Recarga", 1)
	channelsXML := filepath.Join(xmlDir, "channels.xml")
	remove(channelsXML)
	write(channelsXML, `<channels><channel id="91" name="Canal XML"/></channels>`)
	reload(world.RELOAD_CHAT, "Reloaded successfully.")
	checkQuest(3, "Recarga")
	checkChat("Recarga", false, true)
	if err := client.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := client.ExpectClosed(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	client = dialAlice(t, s, env.ports[1])
	checkOutfit("Recarga")
	checkChat("Recarga", false, true)
	if len(client.V.VIP) != 2 {
		t.Fatalf("0xD2: %d VIPs after relogin, expected 2", len(client.V.VIP))
	}

	remove(channelsXML)
	reload(world.RELOAD_CHAT, "Failed to reload.")
	checkChat("Recarga", false, false)
	checkQuest(4, "Recarga")

	// Without the mod nodes, the Server mirror relies on the XML reload.
	write(modPath, `<mod name="Catalog Mod" enabled="yes"/>`)
	remove(filepath.Join(xmlDir, "quests.xml"))
	reload(world.RELOAD_QUESTS, "Failed to reload.")
	if quests := request(client.RequestQuests, 0xF0).Quests; len(quests) != 0 {
		t.Fatalf("0xF0 after failure of XML: %+v", quests)
	}
	queue.onQueue(func(g *world.Game) {
		if s.Quests != g.Quests || g.Quests.LastID() != 5 {
			t.Errorf("reload of quests: Server/Game must share the empty list with next ID 5, Game=%d", g.Quests.LastID())
		}
	})
	reload(world.RELOAD_VOCATIONS, "Reloaded successfully.")
	var vocationCatalog *datapack.Vocations
	queue.onQueue(func(g *world.Game) {
		vocationCatalog = g.Vocations
		if _, found := g.Vocations.Lookup(modID); found || s.Vocations != g.Vocations {
			t.Error("reload vocations XML must remove the mod vocation and publish the list in Server")
		}
	})
	remove(filepath.Join(xmlDir, "vocations.xml"))
	reload(world.RELOAD_VOCATIONS, "Failed to reload.")
	queue.onQueue(func(g *world.Game) {
		if g.Vocations != vocationCatalog || s.Vocations != g.Vocations {
			t.Error("Failure in XML vocations must preserve the previous list in Game and Server")
		}
	})
}

func TestApocalypseModWaves860(t *testing.T) {
	checkApocalypseWaves860(t, false)
}

func checkApocalypseWaves860(t *testing.T, wallClock bool) {
	const mana, remainingMana, words = 1500, 600, "exevo mas lux"
	const waves, delayMS = 5, 1000 // apocalypse.lua:20-29; original interval is 1000 to 4000 ms per wave.
	caster := gameTestCharacter{voc: 1, level: 40, mana: mana}
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{"Alice"},
		place:           placeObservedGameCharacters(caster, levelEightKnight, [][2]int32{{1, 0}}, nil),
	})
	c := w.clients["Alice"]
	at := gameTestPosition(int32(c.V.Pos.X)+1, int32(c.V.Pos.Y), int32(c.V.Pos.Z))
	reg := script.AuditRegistration{
		Mechanism: "spells", Selector: script.AuditSelector{Kind: "words", Name: words},
		XMLFile: "mods/customspells.xml", XMLIndex: 7, XMLLine: 12,
		ScriptFile: "mods/scripts/customspells/apocalypse.lua", Callback: "onCastSpell", Mode: script.AuditScript,
	}
	type schedule struct {
		id           uint32
		count, delay int
		at           time.Time
	}
	var scheduled []schedule
	var parent []script.AuditCall
	type timedCall struct {
		call script.AuditCall
		at   time.Time
	}
	var timers []timedCall
	var setupErr error
	clock := &gameEventClock{Queue: w.s.Queue}
	now := time.Now
	tolerance := 25 * time.Millisecond
	if !wallClock {
		now = func() time.Time { return time.UnixMilli(clock.now) }
		tolerance = 0
	}
	w.onQueue(func(*world.Game) {
		if !wallClock {
			w.s.scriptDeps.Scheduler = scriptEventClock{clock}
		}
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration == reg {
				if call.TimerID == 0 {
					parent = append(parent, call)
				} else {
					timers = append(timers, timedCall{call, now()})
				}
			}
		})
		L := w.s.Scripts.Spells.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			switch {
			case L.GetTop() == 2 && L.Get(1) == lua.LNumber(0) && L.Get(2) == lua.LNumber(1):
				L.Push(lua.LNumber(0)) // Exclude the immediate wave from the control.
			case L.GetTop() == 2 && L.Get(1) == lua.LNumber(1000) && L.Get(2) == lua.LNumber(4000):
				L.Push(lua.LNumber(delayMS))
			default:
				L.RaiseError("unexpected Apocalypse RNG range")
				return 0
			}
			return 1
		}))
		L.SetGlobal("observeApocalypseSchedule", L.NewFunction(func(L *lua.LState) int {
			if L.CheckInt(4) == int(at.X) && L.CheckInt(5) == int(at.Y) && L.CheckInt(6) == int(at.Z) {
				scheduled = append(scheduled, schedule{uint32(L.CheckInt(1)), L.CheckInt(2), L.CheckInt(3), now()})
			}
			return 0
		}))
		// Use the position parameter to distinguish concurrent area chains.
		setupErr = L.DoString(`
			local schedule = addEvent
			addEvent = function(callback, delay, param)
				local id = schedule(callback, delay, param)
				observeApocalypseSchedule(id, param.count, delay, param.pos.x, param.pos.y, param.pos.z)
				return id
			end
		`)
	})
	if setupErr != nil {
		t.Fatal(setupErr)
	}

	start := len(c.Hist)
	hist := w.sendAndObserveGameAction(c, func() error { return c.Say(enums.SPEAK_SAY, words) }, func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == remainingMana
	})["Alice"]
	fire := matchesMagicEffectAt(at, enums.MAGIC_EFFECT_HITBY_FIRE)
	explosion := matchesMagicEffectAt(at, enums.MAGIC_EFFECT_EXPLOSION_DAMAGE)
	// The first roll of zero suppresses both immediate effects.
	rejectMatchingGameEvents(t, "fogo imediato de Apocalypse", hist, fire)
	rejectMatchingGameEvents(t, "Immediate explosion of Apocalypse", hist, explosion)
	deadline := time.Now().Add(9 * time.Second)
	for i := 0; i < waves; i++ {
		if !wallClock {
			w.onQueue(func(*world.Game) { clock.advance(delayMS) })
		}
		if _, err := c.Wait(explosion, time.Until(deadline)); err != nil {
			t.Fatalf("Explosion %d/%d at %v: %v\n%s", i+1, waves, at, err, formatGameEventHistory(c.Hist[start:]))
		}
	}
	w.syncClient(c)
	var effects []uint32
	for _, e := range c.Hist[start:] {
		if fire(e) || explosion(e) {
			effects = append(effects, e.Value)
		}
	}
	if len(effects) != 2*waves {
		t.Fatalf("want five fire/explosion pairs in %v, received %v", at, effects)
	}
	for i := 0; i < len(effects); i += 2 {
		if effects[i] != uint32(enums.MAGIC_EFFECT_HITBY_FIRE) || effects[i+1] != uint32(enums.MAGIC_EFFECT_EXPLOSION_DAMAGE) {
			t.Fatalf("Wave order: %v", effects)
		}
	}

	var parentCalls []script.AuditCall
	var schedules []schedule
	var timerCalls []timedCall
	w.onQueue(func(*world.Game) {
		parentCalls = append(parentCalls, parent...)
		schedules = append(schedules, scheduled...)
		timerCalls = append(timerCalls, timers...)
	})
	checkScriptCallEnterExit(t, parentCalls, reg, true)
	if len(schedules) != waves {
		t.Fatalf("schedules at %v: %+v", at, schedules)
	}
	previous := parentCalls[0].ID
	var last time.Time
	for i, s := range schedules {
		if s.id == 0 || s.count != i+1 || s.delay != delayMS {
			t.Fatalf("Scheduled %d in %v: %+v", i+1, at, s)
		}
		var pair []script.AuditCall
		for _, tc := range timerCalls {
			if tc.call.TimerID == s.id {
				pair = append(pair, tc.call)
				if tc.call.Phase == script.AuditEnter {
					last = tc.at
				}
			}
		}
		_, _ = splitParentAndTimerCalls(t, pair)
		timer := requireScriptTimerCallPair(t, pair, reg.Callback)
		if timer.Registration != reg || timer.ScheduledBy != previous || timer.TimerVM != "Spell Interface" {
			t.Fatalf("origin of wave %d: %+v, expected father %d", i+1, timer, previous)
		}
		previous = timer.ID
		// The schedule timestamp is captured immediately after addEvent.
		if elapsed := last.Sub(s.at); elapsed < time.Duration(delayMS)*time.Millisecond-tolerance {
			t.Fatalf("wave %d fired early: %v for delay of %d ms", i+1, elapsed, s.delay)
		}
	}
	if elapsed := last.Sub(schedules[0].at); elapsed < waves*delayMS*time.Millisecond-tolerance {
		t.Fatalf("five wave duration: %v, want at least 5 s with capture tolerance", elapsed)
	} else {
		t.Logf("Apocalypse: %d waves in %v at the Tile %v", waves, elapsed, at)
	}
}

func TestOriginalModsLoadCatalogsAndHandlers860(t *testing.T) {
	const book, mana = 1981, 1500
	const words = "exevo mas lux"
	var validBook, invalidBook position.Position
	var bookPlaced bool
	sorcerer := gameTestCharacter{voc: 1, level: 40, mana: mana}
	knight := sorcerer
	knight.voc = 4
	w := startObservedGame(t, observedGameConfig{
		config:          "highscoreDisplayPlayers = 1\n",
		noAmbientSpawns: true,
		preBoot: func(t *testing.T, db *sql.DB) {
			execFixtureSQL(t, db, `UPDATE player_skills SET value=67 WHERE player_id=11 AND skillid=0`)
		},
		place: placeObservedGameCharacters(sorcerer, knight, [][2]int32{{1, 0}, {0, -1}}, func(s *Server, x, y, z int32) {
			validBook, invalidBook = gameTestPosition(x+1, y, z), gameTestPosition(x, y-1, z)
			valid, invalid := s.Game.CreateItem(book, 1), s.Game.CreateItem(book, 1)
			if valid == nil || invalid == nil {
				return
			}
			valid.SetActionID(150) // Fist fighting (skill 0).
			invalid.SetActionID(149)
			s.Game.Map.TileAt(validBook).InternalAddItem(valid)
			s.Game.Map.TileAt(invalidBook).InternalAddItem(invalid)
			bookPlaced = true
		}),
	})
	if !bookPlaced {
		t.Fatal("could not place the books 1981")
	}
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	bookRegistration := script.AuditRegistration{
		Mechanism: "actions", Selector: script.AuditSelector{Kind: "itemid", ID: book},
		XMLFile: "mods/highscorebook.xml", XMLIndex: 1, XMLLine: 3,
		Callback: "onUse", Mode: script.AuditBuffer,
	}
	spellRegistration := script.AuditRegistration{
		Mechanism: "spells", Selector: script.AuditSelector{Kind: "words", Name: words},
		XMLFile: "mods/customspells.xml", XMLIndex: 7, XMLLine: 12,
		ScriptFile: "mods/scripts/customspells/apocalypse.lua", Callback: "onCastSpell", Mode: script.AuditScript,
	}
	var observed []script.AuditCall
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.TimerID == 0 && (call.Registration.Selector == bookRegistration.Selector ||
				call.Registration.Selector == spellRegistration.Selector) {
				observed = append(observed, call)
			}
		})
		L := w.s.Scripts.Spells.Interface().State()
		L.SetField(L.GetGlobal("math"), "random", L.NewFunction(func(L *lua.LState) int {
			switch {
			case L.GetTop() == 2 && L.Get(1) == lua.LNumber(0) && L.Get(2) == lua.LNumber(1):
				L.Push(lua.LNumber(1)) // Produce fire on the first wave.
			case L.GetTop() == 2 && L.Get(1) == lua.LNumber(1000) && L.Get(2) == lua.LNumber(4000):
				L.Push(lua.LNumber(4000)) // Keep the original maximum delay for later waves.
			default:
				L.RaiseError("unexpected Apocalypse RNG range")
				return 0
			}
			return 1
		}))
	})
	takeCalls := func() []script.AuditCall {
		var calls []script.AuditCall
		w.onQueue(func(*world.Game) { calls, observed = observed, nil })
		return calls
	}
	bookSprite := gameTestItemSprite(w.gameSessionFixture, book)
	bookDialog := func(e testclient.Event) bool {
		return e.Op == 0x96 && e.Item != nil && e.Item.ClientID == bookSprite
	}
	readBook := func(at position.Position) testclient.Event {
		t.Helper()
		stack, ok := alice.V.FindItem(at, bookSprite)
		if !ok {
			t.Fatalf("book absent in %v", at)
		}
		hist := w.sendAndObserveGameAction(alice, func() error { return alice.UseItem(at, bookSprite, stack, 0) }, bookDialog)["Alice"]
		index := firstMatchingGameEvent(hist, bookDialog)
		if index < 0 {
			t.Fatalf("missing book window on yarn\n%s", formatGameEventHistory(hist))
		}
		return hist[index]
	}
	if dialog := readBook(validBook); !strings.HasPrefix(dialog.Text, "Highscore for fist fighting\n") ||
		!strings.Contains(dialog.Text, "\n1.  67  -  Alice\n") {
		t.Fatalf("AID 150: dialogue without ranking SQLite expected: %q", dialog.Text)
	}
	checkScriptCallEnterExit(t, takeCalls(), bookRegistration, true)
	w.advance(1000)
	// OTB marks the book readable. The buffer returns false and normal use opens an empty window.
	if dialog := readBook(invalidBook); dialog.Text != "" {
		t.Fatalf("AID 149: expected empty common window, received %q", dialog.Text)
	}
	checkScriptCallEnterExit(t, takeCalls(), bookRegistration, false)

	if alice.V.Stats.Mana != mana || alice.V.Stats.MaxMana != mana || bob.V.Stats.Mana != mana || bob.V.Stats.MaxMana != mana {
		t.Fatalf("initial mana totals: Alice=%+v Bob=%+v", alice.V.Stats, bob.V.Stats)
	}
	refused := matchesGameText(enums.MSG_STATUS_SMALL, "Your vocation cannot use this spell.")
	hist := w.sendAndObserveGameAction(bob, func() error { return bob.Say(enums.SPEAK_SAY, words) }, refused)["Bob"]
	if firstMatchingGameEvent(hist, func(e testclient.Event) bool {
		return e.Op == 0x83 && e.Pos == bob.V.Pos && e.Value == uint32(enums.MAGIC_EFFECT_POFF)
	}) < 0 || bob.V.Stats.Mana != mana {
		t.Fatalf("Apocalypse refused: without POFF or changed mana\n%s", formatGameEventHistory(hist))
	}
	rejectMatchingGameEvents(t, "rejected Apocalypse cast produced an impact", hist, func(e testclient.Event) bool {
		return e.Op == 0x83 && (e.Value == uint32(enums.MAGIC_EFFECT_HITBY_FIRE) || e.Value == uint32(enums.MAGIC_EFFECT_EXPLOSION_DAMAGE))
	})
	if calls := takeCalls(); len(calls) != 0 {
		t.Fatalf("Apocalypse refused to call Lua: %+v", calls)
	}
	const remainingMana = mana - mana*60/100
	hist = w.sendAndObserveGameAction(alice, func() error { return alice.Say(enums.SPEAK_SAY, words) }, func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == remainingMana
	})["Alice"]
	for _, effect := range []enums.MagicEffect{enums.MAGIC_EFFECT_HITBY_FIRE, enums.MAGIC_EFFECT_EXPLOSION_DAMAGE} {
		if firstMatchingGameEvent(hist, func(e testclient.Event) bool {
			return e.Op == 0x83 && e.Pos == validBook && e.Value == uint32(effect)
		}) < 0 {
			t.Fatalf("accepted Apocalypse cast: effect %d missing at %v\n%s", effect, validBook, formatGameEventHistory(hist))
		}
	}
	checkScriptCallEnterExit(t, takeCalls(), spellRegistration, true)
}
