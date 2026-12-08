// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/protostatus"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestLuaCreatureSquareReachesVisibleClientsAndViewers860(t *testing.T) {
	var npcTile position.Position
	place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {2, 0}, {9, 0}}, func(_ *Server, x, y, z int32) {
		npcTile = gameTestPosition(x+2, y, z)
	})
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		login:           []string{"Alice", "Bob", "Carol"},
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players == nil {
				return nil
			}
			p := players[0].pos
			carol, dave := levelEightKnight, levelEightKnight
			carol.id, carol.name, carol.pos = 22, "Carol", gameTestPosition(int32(p.X)+1, int32(p.Y), int32(p.Z))
			dave.id, dave.name, dave.pos = 23, "Dave", gameTestPosition(int32(p.X)+9, int32(p.Y), int32(p.Z))
			return append(players, carol, dave)
		},
	})
	dave := w.login("Dave")
	const missing = uint32(0xFFFFFFFF)
	var npcID uint32
	w.onQueue(func(g *world.Game) {
		alice, bob, carol, distant := g.PlayerByName("Alice"), g.PlayerByName("Bob"), g.PlayerByName("Carol"), g.PlayerByName("Dave")
		bob.SetCasting(true)
		npcID, _ = g.CreateNPC("XML82Example", npcTile)
		if npc := g.CreatureByID(npcID); npc == nil || npc.Player() != nil {
			t.Error("fixture needs a valid NPC")
		}
		if !bob.CanSee(alice.Position()) || !carol.CanSee(alice.Position()) || distant.CanSee(alice.Position()) {
			t.Error("Bob and Carol must see Alice and Dave must be out of sight.")
		}
		if g.CreatureByID(missing) != nil {
			t.Error("control UID must be absent")
		}
	})

	const timeout = 3 * time.Second
	viewer, err := testclient.DialGame(net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port)), testclient.GameParams{
		Character: "Bob", Timeout: timeout,
		Items: func(cid uint16) testclient.ItemKind {
			it := w.s.Items.ByClientID(int32(cid))
			return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = viewer.Close() })
	bob := w.clients["Bob"]
	if _, err := viewer.WaitOp(0x64, timeout); err != nil || viewer.V.Self != bob.V.Self {
		t.Fatalf("cast map of Bob: id %d, expected %d, error %v", viewer.V.Self, bob.V.Self, err)
	}

	aliceID := w.clients["Alice"].V.Self
	peers := [...]struct {
		name string
		c    *testclient.Game
	}{{"Alice", w.clients["Alice"]}, {"Bob", bob}, {"Bob/viewer", viewer}, {"Carol", w.clients["Carol"]}, {"Dave", dave}}
	area := []string{"Alice", "Bob", "Bob/viewer", "Carol"}
	for _, tc := range []struct {
		name       string
		target, to uint32 // Omit the third argument when to == 0.
		want       []string
	}{
		{name: "area", target: aliceID, want: area},
		{name: "missing recipient", target: aliceID, to: missing, want: area},
		{name: "visible player", target: aliceID, to: bob.V.Self, want: []string{"Bob", "Bob/viewer"}},
		{name: "NPC", target: aliceID, to: npcID},
		{name: "out of sight", target: aliceID, to: dave.V.Self},
		{name: "invalid target", target: missing, to: bob.V.Self},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marks [len(peers)]int
			for i, p := range peers {
				marks[i] = len(p.c.Hist)
			}

			args := fmt.Sprintf("%d, 471", tc.target)
			if tc.to != 0 {
				args += fmt.Sprintf(", %d", tc.to)
			}
			valid := tc.target != missing
			var luaErr error
			var diagnostics []string
			w.onQueue(func(_ *world.Game) {
				vm := w.s.Scripts.TalkActions.Interface()
				if !vm.ReserveEnv() {
					luaErr = fmt.Errorf("environment Lua unavailable")
					return
				}
				defer vm.ReleaseEnv()
				stack := vm.Stack()
				previous := stack.ObserveError
				defer func() { stack.ObserveError = previous }()
				stack.ObserveError = func(function, description string) {
					diagnostics = append(diagnostics, function+": "+description)
				}
				luaErr = vm.State().DoString(fmt.Sprintf("assert(doSendCreatureSquare(%s) == %t)", args, valid))
			})
			if luaErr != nil {
				t.Fatal(luaErr)
			}
			var wantDiagnostics []string
			if !valid {
				wantDiagnostics = []string{"luaDoSendCreatureSquare: Creature not found"}
			}
			if !slices.Equal(diagnostics, wantDiagnostics) {
				t.Errorf("diagnoses Lua = %q, expected %q", diagnostics, wantDiagnostics)
			}

			// Send 0xAB after the action on every session, including the viewer.
			for _, p := range peers {
				if err := p.c.RequestChannels(); err != nil {
					t.Fatalf("%s: 0x97: %v", p.name, err)
				}
			}
			for i, p := range peers {
				if _, err := p.c.WaitOp(0xAB, timeout); err != nil {
					t.Fatalf("%s: 0xAB: %v", p.name, err)
				}
				var count int
				for _, e := range p.c.Hist[marks[i]:] {
					if e.Op != 0x86 {
						continue
					}
					count++
					if e.ID != aliceID || e.Color != 215 {
						t.Errorf("%s: 0x86 target %d color %d, expected %d and 215", p.name, e.ID, e.Color, aliceID)
					}
				}
				want := 0
				if slices.Contains(tc.want, p.name) {
					want = 1
				}
				if count != want {
					t.Errorf("%s: %d packets 0x86, expected %d", p.name, count, want)
				}
			}
		})
	}
}

func TestLuaWorldTimeTracksLightTicksAndCreatureEffects860(t *testing.T) {
	var npcTile, lootTile, emptyTile, farTile position.Position
	place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {0, 1}, {-1, 1}, {12, 0}}, func(_ *Server, x, y, z int32) {
		npcTile, farTile = gameTestPosition(x+1, y, z), gameTestPosition(x+12, y, z)
		lootTile, emptyTile = gameTestPosition(x, y+1, z), gameTestPosition(x-1, y+1, z)
	})
	w := startObservedGame(t, observedGameConfig{
		realDatapack:    true,
		manualTime:      true,
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		login:           []string{"Alice", "Bob"},
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players == nil {
				return nil
			}
			carol := levelEightKnight
			carol.id, carol.name, carol.pos = 22, "Carol", farTile
			return append(players, carol)
		},
	})
	const timeout = 5 * time.Second
	alice, bob, carol := w.clients["Alice"], w.clients["Bob"], w.login("Carol")
	a, b := alice.V.Self, bob.V.Self
	var npc uint32
	w.onQueue(func(g *world.Game) {
		npc, _ = g.CreateNPC("XML82Example", npcTile)
		g.PlayerByName("Bob").SetCasting(true)
	})
	if npc == 0 {
		t.Fatal("fixture without NPC")
	}
	runLua := func(t *testing.T, code string) {
		t.Helper()
		var err error
		w.onQueue(func(*world.Game) {
			vm := w.s.Scripts.TalkActions.Interface()
			if !vm.ReserveEnv() {
				err = fmt.Errorf("environment Lua unavailable")
				return
			}
			defer vm.ReleaseEnv()
			err = vm.State().DoString(fmt.Sprintf("local a,b,npc=%d,%d,%d; %s", a, b, npc, code))
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("outfit and session", func(t *testing.T) {
		const lookType = 335 // Non-default Warmaster in the original outfits.xml, sex 1.
		checkWindow := func(addons int) {
			t.Helper()
			w.onQueue(func(g *world.Game) { g.PlayerByName("Alice").SendOutfitWindow() })
			event, err := alice.WaitOp(0xC8, timeout)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(event.Outfits, func(o testclient.OutfitChoice) bool { return o.LookType == lookType })
			if addons < 0 && i == -1 {
				return
			}
			if i == -1 || int(event.Outfits[i].Addons) != addons {
				t.Fatalf("outfit %d, expected %d addons; window %+v", lookType, addons, event.Outfits)
			}
		}
		runLua(t, fmt.Sprintf("assert(hasPlayerClient(a) and hasPlayerClient(npc) == false); assert(doPlayerAddOutfit(a,%d,3))", lookType))
		checkWindow(3)
		runLua(t, fmt.Sprintf("assert(doPlayerRemoveOutfit(a,%d,1))", lookType))
		checkWindow(2)
		runLua(t, fmt.Sprintf("assert(doPlayerRemoveOutfit(a,%d)); assert(doPlayerRemoveOutfit(a,%d) == false)", lookType, lookType))
		checkWindow(-1)
	})

	t.Run("marriage", func(t *testing.T) {
		checkStored := func(want uint32) {
			t.Helper()
			var got uint32
			if err := w.db.QueryRow("SELECT marriage FROM players WHERE id=11").Scan(&got); err != nil || got != want {
				t.Fatalf("GUID in SQLite = %d, expected %d; error %v", got, want, err)
			}
		}
		const partner = 4294967200 // Unassigned player GUID within u32.
		runLua(t, fmt.Sprintf("assert(doPlayerSetPartner(a,%d))", partner))
		checkStored(0)
		runLua(t, "assert(doPlayerSave(a))")
		checkStored(partner)
		if err := alice.Logout(); err != nil {
			t.Fatal(err)
		}
		if err := alice.ExpectClosed(timeout); err != nil {
			t.Fatal(err)
		}
		alice = w.login("Alice")
		a = alice.V.Self
		runLua(t, "assert(hasPlayerClient(a) and doPlayerSave(a))")
		checkStored(partner)
		runLua(t, "assert(doPlayerSetPartner(a,0) and doPlayerSave(a))")
		checkStored(0)
	})

	t.Run("player icons", func(t *testing.T) {
		viewer, err := testclient.DialGame(net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port)), testclient.GameParams{
			Character: "Bob", Timeout: timeout,
			Items: func(cid uint16) testclient.ItemKind {
				it := w.s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = viewer.Close() })
		if _, err := viewer.WaitOp(0x64, timeout); err != nil || viewer.V.Self != b {
			t.Fatalf("cast map of Bob: id %d, expected %d, error %v", viewer.V.Self, b, err)
		}
		clients := [...]struct {
			name string
			game *testclient.Game
			sees bool
		}{{"Alice", alice, true}, {"Bob", bob, true}, {"Bob/cast", viewer, true}, {"Carol", carol, false}}
		barrier := func(t *testing.T, name string, c *testclient.Game) {
			t.Helper()
			if err := c.RequestChannels(); err != nil {
				t.Fatal(err)
			}
			if _, err := c.WaitOp(0xAB, timeout); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		for _, c := range clients {
			barrier(t, c.name, c.game)
			if (c.game.V.Creatures[npc] != nil) != c.sees {
				t.Fatalf("%s: incorrect initial visibility", c.name)
			}
		}
		var marks [len(clients)]int
		for i, c := range clients {
			marks[i] = len(c.game.Hist)
		}
		runLua(t, `
			for i=1,2 do
				assert(doCreatureSetPartyShield(npc, 257))
				assert(getCreaturePartyShield(npc) == 257 and getCreaturePartyShield(a,npc) == 257)
				assert(doCreatureSetSkullType(npc, 260))
				assert(getCreatureSkullType(npc) == 260)
			end
		`)
		for i, c := range clients {
			barrier(t, c.name, c.game)
			var got []uint32
			for _, e := range c.game.Hist[marks[i]:] {
				if e.ID == npc && (e.Op == 0x90 || e.Op == 0x91) {
					got = append(got, uint32(e.Op)<<8|e.Value)
				}
			}
			var want []uint32
			if c.sees {
				want = []uint32{0x9101, 0x9004, 0x9101, 0x9004}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: icons %x, expected %x", c.name, got, want)
			}
		}
		runLua(t, `
			assert(doCreatureSetPartyShield(b, 257))
			assert(getCreaturePartyShield(b) == 257 and getCreaturePartyShield(npc,b) == 257)
			assert(getCreaturePartyShield(a,b) == 0)
		`)
		w.onQueue(func(g *world.Game) {
			g.PlayerInviteToParty(a, b)
			g.PlayerJoinParty(b, a)
		})
		runLua(t, `
			assert(getCreaturePartyShield(a,b) == 3 and getCreaturePartyShield(b,a) == 4)
			assert(getCreaturePartyShield(b) == 257)
		`)
	})

	t.Run("loot", func(t *testing.T) {
		corpse := gameTestItemSprite(w.gameSessionFixture, 5964) // Rat corpse from the original XML.
		for i, stage := range []struct {
			pos  position.Position
			drop string
		}{{emptyTile, "false"}, {lootTile, "'2'"}} {
			var rat uint32
			var placed world.MonsterCreateResult
			w.onQueue(func(g *world.Game) {
				rat, placed = g.CreateMonster("Rat", stage.pos, false, false)
				if placed == world.MonsterPlaced {
					g.CreatureByID(rat).SetNoMove(true)
				}
				g.MonsterRandom = func(low, _ int32) int32 { return low }
			})
			if placed != world.MonsterPlaced {
				t.Fatalf("Rat: %v", placed)
			}
			runLua(t, fmt.Sprintf("assert(doCreatureSetDropLoot(%d,%s))", rat, stage.drop))
			w.onQueue(func(g *world.Game) {
				c := g.CreatureByID(rat)
				g.CreatureAddHealth(c, -c.Health(), enums.MAGIC_EFFECT_NONE, enums.COLOR_NONE, true)
			})
			w.advance(1000)
			if _, err := alice.Wait(func(e testclient.Event) bool {
				return e.Pos == stage.pos && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == corpse
			}, timeout); err != nil {
				t.Fatalf("body on the map: %v", err)
			}
			if err := alice.UseAt(stage.pos, corpse, uint8(i)); err != nil {
				t.Fatal(err)
			}
			event, err := alice.WaitOp(0x6E, timeout)
			if err != nil {
				t.Fatal(err)
			}
			if event.Container == nil || event.Container.ClientID != corpse || (len(event.Container.Items) != 0) != (i == 1) {
				t.Errorf("drop=%s, container 8.60: %+v", stage.drop, event.Container)
			}
		}
	})

	t.Run("running world clock", func(t *testing.T) {
		runLua(t, `
			startWorldMinutes = getWorldTime()
			assert(startWorldMinutes >= 867 and (startWorldMinutes-867) % 4 == 0)
			local clock = getTibiaTime()
			assert(clock.hours * 60 + clock.minutes == startWorldMinutes)
		`)
		w.advance(10000)
		runLua(t, "assert(getWorldTime() == startWorldMinutes + 4)")
	})
}

// Status checks timed invisibility against its own clock, so the count updates without waiting for a game-queue task.
// GAMEMASTER_INVISIBLE expires without queue work. World publishes GhostUntil
// and status compares its own clock. Exercise the real logged-in World and
// protostatus while changing only the status clock.
func TestTimedGhostUpdatesWorldAndStatusViews(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config: "statusTimeout = 0\n",
		place:  placeObservedGameCharacters(levelEightKnight, levelEightKnight, nil, nil),
	})
	alice := w.clients["Alice"]
	if alice == nil || w.clients["Bob"] == nil {
		t.Fatal("Alice and Bob logged in")
	}
	var clock atomic.Int64 // status service OTSYS_TIME in ms
	now := func() time.Time { return time.UnixMilli(clock.Load()) }
	addr := startStatusUptimeListener(t, protostatus.Deps{Config: w.s.ConfigHolder, Status: w.s.Status, Now: now})

	var until int64
	w.onQueue(func(g *world.Game) {
		// The real World clock stays below 60 s, so think cannot remove or republish the condition.
		if !g.ApplyCondition(alice.V.Self, world.ConditionSpec{Type: uint32(enums.ConditionGamemaster), ID: enums.CONDITIONID_DEFAULT, Ticks: 60000}) {
			t.Error("the condition was not applied.")
		}
		for _, pl := range w.s.Status.Players() {
			if pl.Name == "Alice" {
				until = pl.GhostUntil
				if pl.Ghost {
					t.Errorf("the vision treats the condition with term as endless: %+v", pl)
				}
			}
		}
	})
	if until == 0 {
		t.Fatal("the published view does not bring the end of the condition")
	}

	names := func(text string) []string {
		var out []string
		for _, f := range strings.Split(text, ";") {
			if f != "" {
				out = append(out, strings.Split(f, ",")[0])
			}
		}
		return out
	}
	ext := func() (count uint32, list []string) {
		reply := queryStatusUptime(t, addr, []byte{0xFF, 0x01, protostatus.RequestExtPlayersInfo, 0})
		if len(reply) < 7 || reply[2] != 0x21 {
			t.Fatalf("Table 0x21 invalid: %x", reply)
		}
		count = binary.LittleEndian.Uint32(reply[3:])
		for off := 7; off < len(reply); off += 2 + int(binary.LittleEndian.Uint16(reply[off:])) + 4 {
			n := int(binary.LittleEndian.Uint16(reply[off:]))
			list = append(list, string(reply[off+2:off+2+n]))
		}
		return count, list
	}
	online := func(name string) bool {
		req := append([]byte{0xFF, 0x01, protostatus.RequestPlayerStatusInfo, 0}, encodeGameUint16(uint16(len(name)))...)
		reply := queryStatusUptime(t, addr, append(req, name...))
		if len(reply) != 4 || reply[2] != 0x22 {
			t.Fatalf("Table 0x22 invalid: %x", reply)
		}
		return reply[3] == 1
	}
	xmlNames := func() []string {
		var info struct {
			Players struct {
				Text string `xml:",chardata"`
			} `xml:"players"`
		}
		if err := xml.Unmarshal(queryStatusUptime(t, addr, []byte("\xff\xffinfo\x01")), &info); err != nil {
			t.Fatalf("status XML: %v", err)
		}
		return names(info.Players.Text)
	}

	for _, tc := range []struct {
		name    string
		at      int64
		visible bool // Alice appears.
	}{
		{"1 ms before expiration", until - 1, false},
		{"at expiration (inclusive)", until, false},
		{"1 ms after expiration", until + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock.Store(tc.at)
			wantXML, wantExt := []string{"Bob"}, []string{"Bob"}
			if tc.visible {
				wantXML, wantExt = []string{"Alice", "Bob"}, []string{"Alice", "Bob"}
			}
			if got := xmlNames(); !slices.Equal(slices.Sorted(slices.Values(got)), wantXML) {
				t.Errorf("XML list %v, expected %v", got, wantXML)
			}
			count, list := ext()
			if int(count) != len(wantExt) || !slices.Equal(slices.Sorted(slices.Values(list)), wantExt) {
				t.Errorf("0x21: count %d and list %v, expected %v", count, list, wantExt)
			}
			if got := online("Alice"); got != tc.visible {
				t.Errorf("0x22 of Alice = %t, expected %t", got, tc.visible)
			}
			if !online("Bob") {
				t.Error("Bob's 0x22 = false")
			}
		})
	}
}

// Apply and remove the conditions through the same world API used by Lua, with an active client observing the changes.
func TestDirectConditionsAffectMovementAndSpeech860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		want:            map[combatRollKey]int32{{0, 1, tools.DistroUniform}: 1},
		place:           placeObservedGameCharacters(gameTestCharacter{voc: 4, level: 20, mana: 50}, levelEightKnight, [][2]int32{{0, -1}, {1, -1}}, nil),
	})
	a, b := w.clients["Alice"], w.clients["Bob"]
	self, start := a.V.Self, a.V.Pos
	dice := &scriptedCombatRolls{want: map[combatRollKey][]int32{{0, 16, tools.DistroUniform}: {0, 6}, {0, 1, tools.DistroUniform}: {1}}}
	w.onQueue(func(g *world.Game) { g.CombatRandom = dice.roll })
	drunk := world.ConditionSpec{Type: uint32(enums.ConditionDrunk), ID: enums.CONDITIONID_COMBAT, Ticks: 60000}
	var ok bool
	h := w.sendAndObserveGameAction(a, func() error { w.onQueue(func(g *world.Game) { ok = g.ApplyCondition(self, drunk) }); return nil }, matchesPlayerIcons(8))
	if !ok {
		t.Fatal("doAddCondition(DRUNK) returned false")
	}
	requireOnlyGameOpcodes(t, "DRUNK", h["Alice"], 0xA2)
	dice.mu.Lock()
	dice.armed = true
	dice.mu.Unlock()
	north := gameTestPosition(int32(start.X), int32(start.Y)-1, int32(start.Z))
	ne := gameTestPosition(int32(start.X)+1, int32(start.Y)-1, int32(start.Z))
	h = w.sendAndObserveGameAction(a, func() error { return a.Move(position.EAST) }, func(e testclient.Event) bool { return e.Op == 0x6D })
	requireGameEventSequence(t, "first step", h["Alice"], matchesCreatureSpeech("Hicks!"), func(e testclient.Event) bool { return e.Op == 0x6D && e.Old == start && e.Pos == north })
	requireGameEventSequence(t, "first step (observer)", h["Bob"], matchesCreatureSpeech("Hicks!"))
	w.advance(600)
	h = w.sendAndObserveGameAction(a, func() error { return a.Move(position.EAST) }, func(e testclient.Event) bool { return e.Op == 0x6D })
	requireGameEventSequence(t, "second step", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x6D && e.Old == north && e.Pos == ne })
	rejectMatchingGameEvents(t, "second step", h["Alice"], matchesCreatureSpeech("Hicks!"))
	if got, want := dice.seen(), []combatRollKey{{0, 16, tools.DistroUniform}, {0, 16, tools.DistroUniform}}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rolls %v, want %v", got, want)
	}
	h = w.sendAndObserveGameAction(a, func() error {
		w.onQueue(func(g *world.Game) { ok = g.RemoveCondition(self, uint32(enums.ConditionDrunk), 0) })
		return nil
	}, matchesPlayerIcons(0))
	if !ok {
		t.Fatal("doRemoveCondition returned false")
	}
	requireOnlyGameOpcodes(t, "removal", h["Alice"], 0xA2)
	h = w.sendAndObserveGameAction(a, func() error {
		w.onQueue(func(g *world.Game) { ok = g.RemoveCondition(self, uint32(enums.ConditionDrunk), 0) })
		return nil
	}, nil)
	if !ok {
		t.Fatal("second removal returned false")
	}
	requireOnlyGameOpcodes(t, "second removal", h["Alice"])

	// With two OUTFIT models, U(0,1)=1 picks 267. 0x8E precedes 0xA2; removal restores the original.
	orig := a.V.Creatures[self].Outfit
	outfit := world.ConditionSpec{Type: uint32(enums.ConditionOutfit), ID: enums.CONDITIONID_COMBAT, Ticks: 60000,
		Outfits: []enums.Outfit{{LookType: 128}, {LookType: 267}}}
	dice.mu.Lock()
	dice.calls = nil
	dice.mu.Unlock()
	h = w.sendAndObserveGameAction(a, func() error { w.onQueue(func(g *world.Game) { ok = g.ApplyCondition(self, outfit) }); return nil }, matchesGameOpcode(0xA2))
	requireGameEventSequence(t, "outfit", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x8E && e.ID == self && e.Current.LookType == 267 }, matchesGameOpcode(0xA2))
	requireGameEventSequence(t, "outfit (observer)", h["Bob"], func(e testclient.Event) bool { return e.Op == 0x8E && e.ID == self && e.Current.LookType == 267 })
	if got := dice.seen(); fmt.Sprint(got) != fmt.Sprint([]combatRollKey{{0, 1, tools.DistroUniform}}) {
		t.Fatalf("Outfit %v rolls", got)
	}
	h = w.sendAndObserveGameAction(a, func() error {
		w.onQueue(func(g *world.Game) { g.RemoveCondition(self, uint32(enums.ConditionOutfit), 0) })
		return nil
	}, matchesGameOpcode(0xA2))
	requireGameEventSequence(t, "end of outfit", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x8E && e.ID == self && *e.Current == orig }, matchesGameOpcode(0xA2))
	_ = b

	// With 5000 ms MUTED, first regular speech only sends the notice. Run on one task so think cannot subtract ticks.
	muted := world.ConditionSpec{Type: uint32(enums.ConditionMuted), ID: enums.CONDITIONID_COMBAT, Ticks: 5000}
	h = w.sendAndObserveGameAction(a, func() error {
		w.onQueue(func(g *world.Game) {
			g.ApplyCondition(self, muted)
			g.PlayerSay(self, 0, enums.SPEAK_SAY, "", "oi")
		})
		return nil
	}, matchesGameText(enums.MSG_STATUS_SMALL, "You are still muted for 5 seconds."))
	rejectMatchingGameEvents(t, "muted", h["Alice"], matchesGameOpcode(0xAA))
	rejectMatchingGameEvents(t, "muted (observer)", h["Bob"], matchesGameOpcode(0xAA))
}

func TestWorldUptimeTruncatesToWholeSeconds(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		config: "statusTimeout = 0\n",
		place:  func(*Server) []gameTestCharacter { return []gameTestCharacter{} },
	})

	// The status clock truncates each timestamp to whole milliseconds before subtracting. A timestamp half a millisecond before the epoch therefore truncates to zero.
	minusHalfMS := time.Unix(0, -500_000)
	plus999MS := time.UnixMilli(999)
	type step struct {
		query string
		at    time.Time
		want  uint32 // truncated seconds
	}
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"Lua first", []step{{"Lua", minusHalfMS, 0}, {"XML", plus999MS, 0}, {"0x12", time.UnixMilli(1000), 1}}},
		{"XML first", []step{{"XML", minusHalfMS, 0}, {"Lua", plus999MS, 0}}},
		{"Lua reads before the epoch", []step{{"XML", time.UnixMilli(-1000), 0}, {"Lua", minusHalfMS, 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board := world.NewStatusBoard()
			var clock atomic.Int64 // ns preserves fractions of ms through queue and network.
			clock.Store(tc.steps[0].at.UnixNano())
			now := func() time.Time { return time.Unix(0, clock.Load()) }
			var previousBoard *world.StatusBoard
			var previousNow func() time.Time
			w.onQueue(func(g *world.Game) {
				previousBoard, previousNow = g.Status, g.StatusNow
				board.SetState(g.GameState())
				g.Status, g.StatusNow = board, now
			})
			t.Cleanup(func() {
				w.onQueue(func(g *world.Game) { g.Status, g.StatusNow = previousBoard, previousNow })
			})
			addr := startStatusUptimeListener(t, protostatus.Deps{Config: w.s.ConfigHolder, Status: board, Now: now})

			for _, st := range tc.steps {
				clock.Store(st.at.UnixNano())
				switch st.query {
				case "Lua":
					var got lua.LValue
					var err error
					w.onQueue(func(*world.Game) {
						L := w.s.Scripts.TalkActions.Interface().State()
						defer L.SetTop(L.GetTop())
						err = L.CallByParam(lua.P{Fn: L.GetGlobal("getWorldUpTime"), NRet: 1, Protect: true})
						if err == nil {
							got = L.Get(-1)
						}
					})
					if err != nil || got != lua.LNumber(st.want) {
						t.Errorf("getWorldUpTime in %d ns = %v, want %d s (error %v)", st.at.UnixNano(), got, st.want, err)
					}
				case "XML":
					var info struct {
						ServerInfo struct {
							Uptime string `xml:"uptime,attr"`
						} `xml:"serverinfo"`
					}
					reply := queryStatusUptime(t, addr, []byte("\xff\xffinfo"))
					if err := xml.Unmarshal(reply, &info); err != nil {
						t.Fatalf("status XML: %v", err)
					}
					if got := info.ServerInfo.Uptime; got != strconv.FormatUint(uint64(st.want), 10) {
						t.Errorf("serverinfo/@uptime at %d ns = %q, want %d s", st.at.UnixNano(), got, st.want)
					}
				case "0x12":
					ask := []byte{0xFF, 0x01, protostatus.RequestMiscServerInfo, 0}
					reply := queryStatusUptime(t, addr, ask)
					// The binary status response places uptime after three strings, with the high 32 bits before the low 32 bits.
					if len(reply) < 17 || int(binary.LittleEndian.Uint16(reply)) != len(reply)-2 || reply[2] != 0x12 {
						t.Fatalf("Table 0x12 invalid: %x", reply)
					}
					hi := binary.LittleEndian.Uint32(reply[len(reply)-8:])
					lo := binary.LittleEndian.Uint32(reply[len(reply)-4:])
					if hi != 0 || lo != st.want {
						t.Errorf("0x12 in %d ns: high=%d low=%d, high=0 low=%d", st.at.UnixNano(), hi, lo, st.want)
					}
				}
			}
		})
	}
}
