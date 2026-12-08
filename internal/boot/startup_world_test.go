// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// Collect only calls of this registration on the World queue. Parent exits
// let the test synchronize with a command that sends no reply (/clean -1).
func observeScriptTimerCalls(w *observedGameFixture, mechanism, name string) (func() []script.AuditCall, <-chan struct{}) {
	var calls []script.AuditCall
	parentExit := make(chan struct{}, 2)
	w.onQueue(func(*world.Game) {
		w.s.Scripts.SetAuditObserver(func(call script.AuditCall) {
			if call.Registration.Mechanism != mechanism || call.Registration.Selector.Name != name {
				return
			}
			calls = append(calls, call)
			if call.TimerID == 0 && call.Phase == script.AuditExit {
				select {
				case parentExit <- struct{}{}:
				default:
				}
			}
		})
	})
	return func() (out []script.AuditCall) {
		w.onQueue(func(*world.Game) { out = append(out, calls...) })
		return out
	}, parentExit
}

func requireScriptTimerCallPair(t *testing.T, pair []script.AuditCall, callback string) script.AuditCall {
	t.Helper()
	if len(pair) != 2 || pair[0].Phase != script.AuditEnter || pair[1].Phase != script.AuditExit ||
		pair[0].ID == 0 || pair[0].ID != pair[1].ID || pair[0].Registration.Callback != callback ||
		pair[0].Registration != pair[1].Registration || pair[0].Registration.XMLFile == "" ||
		pair[0].TimerVM != pair[1].TimerVM || pair[0].TimerID != pair[1].TimerID ||
		pair[0].ScheduledBy != pair[1].ScheduledBy || pair[0].Error != "" || pair[1].Error != "" {
		t.Fatalf("%s: invalid Enter/Exit pair: %+v", callback, pair)
	}
	return pair[0]
}

func splitParentAndTimerCalls(t *testing.T, calls []script.AuditCall) (parents, timers []script.AuditCall) {
	t.Helper()
	for _, call := range calls {
		data, err := json.Marshal(call)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Script call: %s", data)
		if call.TimerID != 0 {
			timers = append(timers, call)
		} else {
			parents = append(parents, call)
		}
	}
	return parents, timers
}

func TestPlayerRecordTimerPersistsCountAndKeepsScriptOrigin860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		login:           []string{},
		place:           placeChatTestCharacters(chatTestMage),
	})
	trace, _ := observeScriptTimerCalls(w, "globalevents", "record")
	var luaErr error
	w.onQueue(func(*world.Game) {
		luaErr = w.s.Scripts.GlobalEvents.Interface().State().DoString(`
			local schedule = addEvent
			addEvent = function(callback, delay, ...)
				assert(delay == 150)
				return schedule(callback, delay, ...)
			end
		`)
	})
	if luaErr != nil {
		t.Fatal(luaErr)
	}
	c := w.login("Alice")
	notice := matchesGameText(enums.MSG_STATUS_DEFAULT, "New record: 1 players are logged in.")
	if _, err := c.Wait(notice, scriptClientEventTimeout); err != nil {
		t.Fatalf("Record warning: %v\n%s", err, formatGameEventHistory(c.Hist))
	}

	parents, timers := splitParentAndTimerCalls(t, trace())
	parent := requireScriptTimerCallPair(t, parents, "onRecord")
	timer := requireScriptTimerCallPair(t, timers, "onRecord")
	if timer.TimerVM == "" || timer.ScheduledBy != parent.ID || timer.Registration != parent.Registration {
		t.Fatalf("record timer lost origin: parent=%+v, timer=%+v", parent, timer)
	}
	var stored int
	if err := w.db.QueryRow("SELECT record FROM server_record WHERE world_id=0 ORDER BY timestamp DESC LIMIT 1").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("record saved=%d, expected 1", stored)
	}
}

type scriptEventClock struct{ *gameEventClock }

func (c scriptEventClock) AddEvent(delayMS int64, fn func()) uint64 {
	return uint64(c.gameEventClock.AddEvent(time.Duration(delayMS)*time.Millisecond, fn))
}

func (c scriptEventClock) StopEvent(id uint64) bool {
	return c.gameEventClock.StopEvent(dispatch.EventID(id))
}

func TestCleanMapTimerKeepsScriptOriginAndCancelsPriorTimer860(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name := "dispara"
		if cancel {
			name = "cancela"
		}
		t.Run(name, func(t *testing.T) {
			const (
				itemID       = 2376
				cleanDelayMS = 60000
			)
			alice := levelEightKnight
			alice.items = [][3]int{{int(world.SLOT_RIGHT), itemID, 1}}
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				login:           []string{"Alice"},
				place:           placeObservedGameCharacters(alice, levelEightKnight, nil, nil),
				seed:            seedAdministratorRole,
				config:          "storeTrash = true\n",
			})
			c := w.clients["Alice"]
			pos := c.V.Pos
			sprite := gameTestItemSprite(w.gameSessionFixture, itemID)
			w.sendAndObserveGameAction(c, func() error { return c.ThrowFromSlot(int(world.SLOT_RIGHT), pos, 1) }, func(e testclient.Event) bool {
				return e.Op == 0x6A && e.Pos == pos && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite
			})

			trace, parentExit := observeScriptTimerCalls(w, "talkactions", "/clean")
			in := w.s.Scripts.TalkActions.Interface()
			var before uint32
			var luaErr error
			clock := &gameEventClock{Queue: w.s.Queue}
			w.onQueue(func(*world.Game) {
				w.s.scriptDeps.Scheduler = scriptEventClock{clock}
				before = in.LastTimer
				luaErr = in.State().DoString(fmt.Sprintf(`
					local schedule = addEvent
					addEvent = function(callback, delay, ...)
						assert(delay == %d)
						return schedule(callback, delay, ...)
					end
				`, cleanDelayMS))
			})
			if luaErr != nil {
				t.Fatal(luaErr)
			}
			waitParent := func() {
				t.Helper()
				select {
				case <-parentExit:
				case <-time.After(scriptClientEventTimeout):
					t.Fatal("/clean dispatch did not close")
				}
			}

			if err := sendScriptTestSpeech(c, "/clean 1")(); err != nil {
				t.Fatal(err)
			}
			notice := matchesGameText(enums.MSG_STATUS_WARNING, "Game map cleaning in 1 minute, please pick up all your items.")
			if _, err := c.Wait(notice, scriptClientEventTimeout); err != nil {
				t.Fatalf("Cleaning notice: %v\n%s", err, formatGameEventHistory(c.Hist))
			}
			waitParent()
			var scheduled uint32
			var pending bool
			w.onQueue(func(*world.Game) {
				scheduled = in.LastTimer
				job := in.Timers[scheduled]
				pending = job != nil && job.EventID != 0
			})
			if scheduled != before+1 || !pending {
				t.Fatalf("/clean timer: previous=%d, current=%d, pending=%t", before, scheduled, pending)
			}

			cleaned := matchesGameText(enums.MSG_STATUS_WARNING, "Game map cleaned.")
			if cancel {
				if err := sendScriptTestSpeech(c, "/clean -1")(); err != nil {
					t.Fatal(err)
				}
				waitParent()
				var last uint32
				w.onQueue(func(*world.Game) {
					last, pending = in.LastTimer, in.Timers[scheduled] != nil
				})
				if last != scheduled || pending {
					t.Fatalf("Cancellation: original=%d, current=%d, pending=%t", scheduled, last, pending)
				}
				start := len(c.Hist)
				w.onQueue(func(*world.Game) { clock.advance(cleanDelayMS + 200) })
				w.syncClient(c)
				rejectMatchingGameEvents(t, "cleaning cancelled", c.Hist[start:], cleaned)
			} else {
				w.onQueue(func(*world.Game) { clock.advance(cleanDelayMS) })
				if _, err := c.Wait(cleaned, scriptClientEventTimeout); err != nil {
					t.Fatalf("end of cleaning: %v\n%s", err, formatGameEventHistory(c.Hist))
				}
			}

			var markerPresent bool
			w.onQueue(func(g *world.Game) {
				for _, item := range g.Map.TileAt(pos).Items() {
					if item.ID == itemID {
						markerPresent = true
					}
				}
			})
			if markerPresent != cancel {
				t.Fatalf("sword on the ground=%t, expected %t", markerPresent, cancel)
			}
			parents, timers := splitParentAndTimerCalls(t, trace())
			if len(parents) < 2 {
				t.Fatalf("missing the dispatch scheduled /clean: %+v", parents)
			}
			parent := requireScriptTimerCallPair(t, parents[:2], "onSay")
			if cancel {
				cancellation := requireScriptTimerCallPair(t, parents[2:], "onSay")
				if cancellation.ID == parent.ID || len(timers) != 0 {
					t.Fatalf("cancellation not separate from timer: %+v", timers)
				}
			} else {
				if len(parents) != 2 {
					t.Fatalf("additional /clean dispatches: %+v", parents[2:])
				}
				timer := requireScriptTimerCallPair(t, timers, "onSay")
				if timer.TimerVM == "" || timer.TimerID != scheduled || timer.ScheduledBy != parent.ID ||
					timer.Registration != parent.Registration || timer.TimerSource == "" {
					t.Fatalf("cleanup timer lost its source: parent=%+v, timer=%+v", parent, timer)
				}
			}
		})
	}
}

// Blocking ground must reject players even when the tile has an allocated, empty item list.
func TestLoadedMapPreservesStaticBlockingGroundTiles(t *testing.T) {
	env := newReservedEnv(t, "")
	s := bootTestServer(t, env)
	var found, blockedFlag int
	var firstAt [3]int32
	town := s.Game.Towns.ByID(1)
	if town == nil {
		t.Fatal("without city temple 1")
	}
	tp := town.Position()
	for dx := int32(-150); dx <= 150; dx++ {
		for dy := int32(-150); dy <= 150; dy++ {
			x, y, z := int32(tp.X)+dx, int32(tp.Y)+dy, int32(tp.Z)
			tl := s.Game.Map.GetTile(x, y, z)
			if tl == nil || tl.Ground() == nil || tl.IsDynamic() || len(tl.Items()) != 0 || len(tl.Creatures()) != 0 {
				continue
			}
			if !s.Game.Items.Get(int32(tl.Ground().ID)).BlockSolid {
				continue
			}
			found++
			if tl.HasFlag(world.TILESTATE_BLOCKSOLID) {
				blockedFlag++
			}
			if found == 1 {
				firstAt = [3]int32{x, y, z}
			}
		}
	}
	if found == 0 {
		t.Fatal("the distributed map should have static tiles only with blocking floor near the temple")
	}
	if blockedFlag != found {
		t.Errorf("all these tiles have TILESTATE_BLOCKSOLID (the C++ refuses): %d of %d", blockedFlag, found)
	}
	t.Logf("%d static tiles only with blocking ground in a radius of 150 of the temple (the first in %v)", found, firstAt)
}

type bootHouseReadFault struct {
	db.Source
	table string
}

func (d bootHouseReadFault) StoreQuery(query string, args ...any) (db.Result, error) {
	if strings.Contains(query, " FROM `"+d.table+"` WHERE `world_id`") {
		return d.Source.StoreQuery("SELECT * FROM missing_house_read_table")
	}
	return d.Source.StoreQuery(query, args...)
}

func TestBootRecoversAfterHouseStateReadFailure(t *testing.T) {
	env := newGameplayEnv(t, "\nuseHouseDataStorage = false\nhouseRentPeriod = 'never'\n")
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seedAlice(t, d)
	execFixtureSQL(t, d,
		"INSERT INTO houses (id, owner, name, clear) VALUES (95, 11, 'Snowcapped Street 2', 1)",
		"INSERT INTO house_lists (house_id, listid, list) VALUES (95, 256, 'Alice')")

	checkAssets := func(wantClear, wantTile, wantDepot int) {
		t.Helper()
		var owner, clear, tile, depot int
		var guests string
		err := d.QueryRow(`SELECT owner, clear,
			(SELECT list FROM house_lists WHERE house_id = 95 AND world_id = 0 AND listid = 256),
			(SELECT COALESCE(SUM(count), 0) FROM tile_items WHERE tile_id = 70 AND world_id = 0 AND itemtype = 2148),
			(SELECT COALESCE(SUM(count), 0) FROM player_depotitems WHERE player_id = 11 AND itemtype = 2148)
			FROM houses WHERE id = 95 AND world_id = 0`).Scan(&owner, &clear, &guests, &tile, &depot)
		if err != nil || owner != 11 || guests != "Alice" || clear != wantClear || tile != wantTile || depot != wantDepot {
			t.Fatalf("stored house: owner=%d clear=%d guests=%q tile=%d depot=%d, err=%v", owner, clear, guests, tile, depot, err)
		}
	}

	for _, fault := range []struct{ table, label string }{
		{"houses", "read house state"},
		{"house_lists", "read house lists"},
	} {
		opts := env.opts
		opts.beforeLoadSpawns = func(s *Server, _ *otbm.Header) {
			if fault.table == "houses" {
				h := s.Game.HouseByID(95)
				if h == nil || len(h.Tiles()) == 0 {
					t.Fatal("house 95 has no tiles")
				}
				pos := h.Tiles()[0].Position()
				execFixtureSQL(t, d,
					fmt.Sprintf("INSERT INTO tiles (id, house_id, x, y, z) VALUES (70, 95, %d, %d, %d)", pos.X, pos.Y, pos.Z),
					"INSERT INTO tile_items (tile_id, sid, itemtype, count, attributes) VALUES (70, 1, 2148, 25, X'')")
			}
			s.Game.HouseRecords = persist.New(bootHouseReadFault{s.persistence, fault.table}, persist.Config{Holder: s.ConfigHolder})
		}
		server, err := Boot(opts)
		if server != nil {
			server.Close()
		}
		if err == nil || !strings.Contains(err.Error(), fault.label) || !strings.Contains(err.Error(), "missing_house_read_table") {
			t.Fatalf("boot with failed %s query: %v", fault.table, err)
		}
		checkAssets(1, 25, 0)
	}

	server, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("restart after house read recovered: %v", err)
	}
	server.Close()
	checkAssets(0, 0, 25)
}

func TestLoadMapReportsTileWarningsBeforeInvalidItemError(t *testing.T) {
	itemsDir := filepath.Join(refRoot(t), "data", "items")
	cat, _, err := items.Load(filepath.Join(itemsDir, "items.otb"), filepath.Join(itemsDir, "items.xml"), items.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mapDir := filepath.Join(dir, "world")
	if err := os.Mkdir(mapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte{
		0, 0, 0, 0,
		0xfe, otbm.NodeRootV2, 2, 0, 0, 0, 16, 0, 16, 0, 3, 0, 0, 0, 0, 0, 1, 0, // itemsMinor above the catalog version
		0xfe, otbm.NodeMapData,
		0xfe, otbm.NodeTileArea, 10, 0, 10, 0, 7,
		0xfe, otbm.NodeHouseTile, 0, 0, 7, 0, 0, 0,
		otbm.AttrTileFlags, byte(otbm.TileStateRefresh), 0, 0, 0,
		0xfe, otbm.NodeItem, 0xc3, 0x07, 0xff, // movable bag 1987 discarded
		0xfe, otbm.NodeItem, 0x82, 0x01, 33, 1, 0xff, // wall 386 with truncated ATTR_ATTACK
		0xff, 0xff, 0xff, 0xff,
	}
	if err := os.WriteFile(filepath.Join(mapDir, "fatal.otbm"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(cfgPath, []byte(`mapName = "fatal.otbm"`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWith(cfgPath, config.Overrides{DataDirectory: dir})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	srv := &Server{Config: cfg, Game: &world.Game{Items: cat}, out: newConsole(&out)}
	if err := srv.loadMap(); err == nil {
		t.Fatal("invalid map accepted")
	}
	console := out.String()
	if strings.Contains(console, "This map needs an updated items.otb.") {
		t.Fatalf("minor above the catalog was displayed on the console:\n%s", console)
	}
	requireInOrder(t, console,
		"[x:10, y:10, z:7] House tile flagged as refreshing!",
		"[Warning - IOMap::loadMap] Movable item in house: 7, item type: 1987, pos 10/10/7",
		"> FATAL: OTBM Loader - ", "[x:10, y:10, z:7] Failed to load item 386.")
}

// House definitions take effect in file order. Boot reports the previous house name and keeps prior definitions if a later entry fails.
func TestLoadHousesAppliesNodesUntilFirstError(t *testing.T) {
	const prefix = `<houses>
		<house houseid="2" name="Primeira" townid="4" size="8" guildhall="yes" rent="99"/>
		<house houseid="2" name="Segunda"/>
		<house houseid="2" entryx="65537" entryy="2" entryz="3" rent="123"/>
	`
	for _, tc := range []struct {
		name, remaining, lastError string
	}{
		{"unknown", `<house houseid="-1"/><house/><house houseid="1" name="Depois"/>`,
			"Unknown house with id: -1"},
		{"missing ID", `<house/><house houseid="1" name="Depois"/>`, "Could not read houseId"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := loadHouseTestConfig(t, dir)
			file := filepath.Join(dir, "houses.xml")
			if err := os.WriteFile(file, []byte(prefix+tc.remaining+"</houses>"), 0600); err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			s := &Server{Config: cfg, Game: world.NewGame(nil, nil), out: newConsole(&log)}
			h1 := s.Game.Houses.Get(1, true)
			h2 := s.Game.Houses.Get(2, true)
			s.loadHouses(otbm.Header{HouseFile: file})

			wantLog := "[Warning - Houses::loadFromXml] House entry not set for: Forgotten headquarter (Flat 1, Area 42) (2)\n" +
				"[Warning - Houses::loadFromXml] House entry not set for: Primeira (2)\n" +
				"[Error - Houses::loadFromXml] " + tc.lastError + "\n" +
				"> WARNING: Could not load house data.\n"
			if got := log.String(); got != wantLog {
				t.Fatalf("log = %q, want %q", got, wantLog)
			}
			if h1.Name() == "Depois" || len(s.Houses.List) != 1 {
				t.Fatalf("cargo continued after error: box 1 = %q, applied houses = %d", h1.Name(), len(s.Houses.List))
			}
			if h2.Name() != "Segunda" || h2.Entry() != position.New(1, 2, 3) ||
				h2.TownID() != 4 || h2.Size() != 8 || !h2.GuildFlag() || h2.Price() != 123 || h2.Rent() != 123 {
				t.Fatalf("house 2: name=%q entry=%v city=%d size=%d guild=%v price=%d rent=%d",
					h2.Name(), h2.Entry(), h2.TownID(), h2.Size(), h2.GuildFlag(), h2.Price(), h2.Rent())
			}
		})
	}
}

func loadHouseTestConfig(t *testing.T, dir string) *config.Config {
	t.Helper()
	file := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(file, []byte("worldId = 7\nhouseRentAsPrice = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

type bootHouseStore struct {
	persist.HouseRecords
	calls []string
}

func (s *bootHouseStore) LoadHouseState(worldID uint32) ([]persist.HouseState, bool) {
	s.calls = append(s.calls, "state") // The store uses Config.WorldID; the parameter satisfies the signature.
	return []persist.HouseState{
		{ID: 4, Owner: 42, PaidUntil: 123, Warnings: 2, LastWarning: 45, Clear: true},
		{ID: 2, Owner: 21},
		{ID: 0, Owner: 99},
		{ID: 99, Owner: 1},
	}, true
}

func (s *bootHouseStore) LoadHouseLists(worldID, houseID uint32) ([]persist.HouseAccessList, bool) {
	s.calls = append(s.calls, fmt.Sprintf("lists:%d", houseID))
	return []persist.HouseAccessList{{ListID: world.GuestList, Text: "# convidados"}}, true
}

// Load saved ownership before attaching access lists to houses by ID.
func TestBootRestoresStateOnlyForMapHouses(t *testing.T) {
	store := &bootHouseStore{}
	s := &Server{Config: loadHouseTestConfig(t, t.TempDir()), Game: world.NewGame(nil, nil)}
	for _, id := range []uint32{4, 0, 3, 2} {
		s.Game.Houses.Get(id, true)
	}
	s.Game.HouseRecords = store
	s.Game.LoadHouseState()

	if want := []string{"state", "lists:2", "lists:4"}; !slices.Equal(store.calls, want) {
		t.Fatalf("queries = %v, want %v", store.calls, want)
	}
	h := s.Game.Houses.Get(4, false)
	if h.Owner() != 42 || h.PaidUntil() != 123 || h.Warnings() != 2 || h.LastWarning() != 45 || !h.PendingTransfer() {
		t.Fatalf("status: owner=%d paid=%d notices=%d last notice=%d pending=%v",
			h.Owner(), h.PaidUntil(), h.Warnings(), h.LastWarning(), h.PendingTransfer())
	}
	if text, ok := h.AccessList(world.GuestList); !ok || text != "# convidados" {
		t.Fatalf("guest list = %q, %v", text, ok)
	}
	if s.Game.Houses.Get(99, false) != nil {
		t.Fatal("a bank line created a missing house from the map")
	}
}

var testTemplePosition = position.Position{X: 95, Y: 117, Z: 7} // Use the Trekolt temple as the expected position when the victim logs in after death.

// Search outward from each temple in town ID order.
func findFixtureTileInAnyTown(s *Server, ok func(x, y, z int32) bool) (int32, int32, int32, bool) {
	for id := uint32(1); id <= uint32(s.Game.Towns.Len())+8; id++ {
		town := s.Game.Towns.ByID(id)
		if town == nil {
			continue
		}
		tp := town.Position()
		for r := int32(1); r <= 120; r++ {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					x, y, z := int32(tp.X)+dx, int32(tp.Y)+dy, int32(tp.Z)
					if ok(x, y, z) {
						return x, y, z, true
					}
				}
			}
		}
	}
	return 0, 0, 0, false
}

func TestXMLMerchantLoadsShopAndTrades860(t *testing.T) {
	var tile position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(_ *Server, x, y, z int32) { tile = gameTestPosition(x+1, y, z) }), seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,2152,1,X'')`)
	}})
	a := w.clients["Alice"]
	var uid uint32
	w.onQueue(func(g *world.Game) { uid, _ = g.CreateNPC("merchant glut", tile) })
	if uid == 0 {
		t.Fatal("non-created glutant")
	}
	w.settle()
	if err := a.SayToNPC("hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Hello. How may I help you Alice?" }, 5*time.Second); err != nil {
		t.Fatalf("hi: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	if err := a.SayToNPC("wares"); err != nil {
		t.Fatal(err)
	}
	offer, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7A }, 5*time.Second)
	if err != nil {
		t.Fatalf("wares: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	sprite := gameTestItemSprite(w.gameSessionFixture, 2467)
	found := false
	for _, o := range offer.ShopOffers {
		if o.ClientID == sprite && o.BuyPrice == 100 && o.SellPrice == 10 {
			found = true
		}
	}
	if !found {
		t.Fatalf("Armor absent: %+v", offer.ShopOffers)
	}
	if err := a.PurchaseItem(sprite, 1, 1, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Here you are." }, 5*time.Second); err != nil {
		t.Fatalf("purchase: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	var count uint32
	w.onQueue(func(g *world.Game) { count = g.PlayerByName("Alice").ItemCount(2467, -1) })

	if count != 1 {
		t.Fatalf("armor after purchase=%d", count)
	}
	var money uint32
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		money = p.ItemCount(2148, -1) + 100*p.ItemCount(2152, -1) + 10000*p.ItemCount(2160, -1)
	})
	if money != 0 {
		t.Fatalf("balance after purchase=%d", money)
	}
	w.advance(5000)
	if err := a.SellItem(sprite, 1, 1, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xAA && e.Text == "Here you are." }, 5*time.Second); err != nil {
		t.Fatalf("Sale: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.onQueue(func(g *world.Game) { count = g.PlayerByName("Alice").ItemCount(2467, -1) })

	if count != 0 {
		t.Fatalf("armor after sale=%d", count)
	}
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		money = p.ItemCount(2148, -1) + 100*p.ItemCount(2152, -1) + 10000*p.ItemCount(2160, -1)
	})
	if money != 10 {
		t.Fatalf("balance after sale=%d", money)
	}
	if err := a.CloseShop(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x7C }, 5*time.Second); err != nil {
		t.Fatalf("closing: %v; %s", err, formatGameEventHistory(a.Hist))
	}

}
