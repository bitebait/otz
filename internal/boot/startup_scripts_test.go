// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

func TestManagerScriptsCanReadWorldTimeBeforeWorldInit(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	if err := os.Mkdir(lib, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib, "clock.lua"), []byte(`
		assert(getWorldTime() == 867)
		std.cout("Script manager read 867 minutes before world startup")
	`), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("dataDirectory = %q\n", dir+"/")), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	out := new(syncBuf)
	s := &Server{Config: cfg, out: newConsole(textlog.New(textlog.Options{Console: out}))}
	s.newScriptRuntime(out)
	t.Cleanup(s.Scripts.CloseManager)
	s.Scripts.InitManager()
	if !strings.Contains(out.String(), "Script manager read 867 minutes before world startup") {
		t.Fatalf("Manager library: %s", out.String())
	}
}

// Exercise conditions, item movement, and death using the reference datapack and a SQLite store.
// Use the world clock for condition expiration. Item decay reads the remaining duration stored on the item.
// Shorten item duration on the queue only when the test needs the item to expire.

const creatureThinkMillis = 500

// Move boots from an adjacent tile into the equipment slot and back, starting with spare capacity.
func TestMovingBootsToFeetEquipsThem860(t *testing.T) {
	var floor position.Position
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2195, 1))
		}),
		seed: seedCharacterCapacity(400),
	})
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	boots := gameTestItemSprite(w.gameSessionFixture, 2195)
	if boots != 3079 {
		t.Fatalf("Boot sprite %d, want 3079", boots)
	}
	if alice.V.Stats.Capacity != 40000 {
		t.Fatalf("free capacity %d, want 40000", alice.V.Stats.Capacity)
	}
	self := alice.V.Self
	startA, startB := len(alice.Hist), len(bob.Hist)
	if err := alice.ThrowFromTile(floor, boots, testclient.InventoryPos(8), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(matchesFreeCapacity(39250), 3*time.Second); err != nil {
		t.Fatalf("0xA0 39250: %v\n%s", err, formatGameEventHistory(alice.Hist[startA:]))
	}
	w.settle()
	requireGameEventSequence(t, "outbound (owner)", alice.Hist[startA:], matchesTileItemEvent(0x6C, floor, 1, 0), matchesInventorySlotItem(8, boots, -1), matchesCreatureSpeed(self, 274), matchesFreeCapacity(39250))
	requireGameEventSequence(t, "outbound step (observer)", bob.Hist[startB:], matchesTileItemEvent(0x6C, floor, 1, 0), matchesCreatureSpeed(self, 274))

	startA, startB = len(alice.Hist), len(bob.Hist)
	w.advance(300)
	if err := alice.ThrowFromSlot(8, floor, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(matchesFreeCapacity(40000), 3*time.Second); err != nil {
		t.Fatalf("0xA0 40000: %v\n%s", err, formatGameEventHistory(alice.Hist[startA:]))
	}
	w.settle()
	requireGameEventSequence(t, "return (owner)", alice.Hist[startA:], matchesInventorySlotItem(8, 0, 0), matchesTileItemEvent(0x6A, floor, 1, boots), matchesCreatureSpeed(self, 234), matchesFreeCapacity(40000))
	requireGameEventSequence(t, "return step (observer)", bob.Hist[startB:], matchesTileItemEvent(0x6A, floor, 1, boots), matchesCreatureSpeed(self, 234))
}

func TestEatingFoodAppliesRegeneration860(t *testing.T) {
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_LEFT), 2666, 1}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(alice, levelEightKnight, nil, nil), seed: seedCharacterCapacity(400)})
	a := w.clients["Alice"]
	meat := gameTestItemSprite(w.gameSessionFixture, 2666)
	if meat != 3577 {
		t.Fatalf("meat sprite %d, want 3577", meat)
	}
	munch := func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Class == 0x13 && e.Text == "Munch." && e.Pos == a.V.Pos
	}
	h := w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(int(world.SLOT_LEFT)), meat, 0, 0) }, munch)
	requireGameEventSequence(t, "eating", h["Alice"], matchesGameOpcode(0xA2), matchesInventorySlotItem(int(world.SLOT_LEFT), 0, 0), matchesFreeCapacity(40000), munch)
	requireGameEventSequence(t, "observer", h["Bob"], munch)
	var food int32
	w.onQueue(func(g *world.Game) { food = g.PlayerByName("Alice").Food() })
	// 540000 ms, possibly reduced by a regeneration think between 0xAA and the read.
	if food != 540 && food != 539 {
		t.Fatalf("getPlayerFood %d, want 540", food)
	}

	// Check exact remaining duration on the queue to avoid think ticks: 1021 s refuses,
	// while 1020 s succeeds and leaves 1560 s.
	for _, c := range []struct {
		ticks, after int32
		ok           bool
	}{{1021000, 1021, false}, {1020000, 1560, true}} {
		w.advance(600)
		var got int32
		var still bool
		start := len(a.Hist)
		w.onQueue(func(g *world.Game) {
			p := g.PlayerByName("Alice")
			if it := g.CreateItem(2666, 1); p.InventoryItem(world.SLOT_LEFT) == nil {
				g.AddPlayerItem(p, it, false, world.SLOT_LEFT)
			}
			g.RemoveCondition(p.ID(), uint32(enums.ConditionRegeneration), 0)
			g.ApplyCondition(p.ID(), world.ConditionSpec{Type: uint32(enums.ConditionRegeneration), ID: enums.CONDITIONID_DEFAULT, Ticks: c.ticks})
			g.PlayerUseItem(p.ID(), testclient.InventoryPos(int(world.SLOT_LEFT)), 0, 0, meat, false)
			got, still = p.Food(), p.InventoryItem(world.SLOT_LEFT) != nil
		})
		w.settle()
		if got != c.after || still == c.ok {
			t.Fatalf("with %d ms: food %d (want %d), meat in hand %v", c.ticks, got, c.after, still)
		}
		full := firstMatchingGameEvent(a.Hist[start:], matchesGameText(enums.MSG_STATUS_SMALL, "You are full."))
		if (full >= 0) == c.ok {
			t.Fatalf("with %d ms: \"You are full.\" %v\n%s", c.ticks, full >= 0, formatGameEventHistory(a.Hist[start:]))
		}
	}
}

// Place a loose item on the door tile to observe item movement when the player steps out.
// Move the exiting player before publishing the item and door updates to observers.
func TestClosingDoorMovesBlockingPlayer860(t *testing.T) {
	var d position.Position
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{0, -1}, {1, 0}}, func(s *Server, x, y, z int32) {
		d = gameTestPosition(x, y, z)
		tl := s.Game.Map.GetTile(x, y, z)
		tl.InternalAddItem(s.Game.CreateItem(1228, 1))
		tl.InternalAddItem(s.Game.CreateItem(2376, 1))
	})})
	a := w.clients["Alice"]
	open, closed, sword := gameTestItemSprite(w.gameSessionFixture, 1228), gameTestItemSprite(w.gameSessionFixture, 1227), gameTestItemSprite(w.gameSessionFixture, 2376)
	if open != 1647 || closed != 1646 {
		t.Fatalf("door sprites %d/%d, want 1647/1646", open, closed)
	}
	east, north := gameTestPosition(int32(d.X)+1, int32(d.Y), int32(d.Z)), gameTestPosition(int32(d.X), int32(d.Y)-1, int32(d.Z))
	h := w.sendAndObserveGameAction(a, func() error { return a.Move(position.NORTH) }, matchesTileItemEvent(0x6A, d, 1, closed))
	for _, name := range []string{"Bob", "Alice"} {
		requireGameEventSequence(t, name, h[name], func(e testclient.Event) bool { return e.Op == 0x6D && e.Old == d && e.Pos == north },
			matchesTileItemEvent(0x6C, d, 2, 0), matchesTileItemEvent(0x6A, east, 1, sword), matchesTileItemEvent(0x6C, d, 1, 0), matchesTileItemEvent(0x6A, d, 1, closed))
	}
	requireGameEventSequence(t, "map track", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x6D }, matchesGameOpcode(0x65))
}

// Door 1246 admits Alice alone (movements.xml:119); walkback.lua backs her out if occupied.
func TestWalkingBackThroughScriptedDoor860(t *testing.T) {
	for _, tc := range []struct {
		name     string
		occupied bool
	}{{"livre", false}, {"ocupada", true}} {
		t.Run(tc.name, func(t *testing.T) {
			var door position.Position
			w := startObservedGame(t, observedGameConfig{
				noAmbientSpawns: true,
				place: func(s *Server) []gameTestCharacter {
					clean := unoccupiedCombatTile(s)
					x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
						return clean(x, y, z) && clean(x+1, y, z) &&
							s.Game.Map.GetTile(x+1, y, z).Ground().Type().WalkStack
					})
					if !ok {
						return nil
					}
					door = gameTestPosition(x+1, y, z)
					// Stackable PZ ground allows the step even with Bob on the tile.
					s.Game.Map.TileAt(door).SetFlag(world.TILESTATE_PROTECTIONZONE)
					alice := levelEightKnight
					alice.pos = gameTestPosition(x, y, z)
					if !tc.occupied {
						return []gameTestCharacter{alice}
					}
					bob := levelEightKnight
					bob.id, bob.name, bob.pos = 21, "Bob", door
					return []gameTestCharacter{alice, bob}
				},
			})
			a := w.clients["Alice"]
			start := a.V.Pos
			var returnStack int
			w.onQueue(func(g *world.Game) {
				want := 0
				if tc.occupied {
					want = 1
				}
				if got := len(g.Map.TileAt(door).Creatures()); got != want {
					t.Errorf("occupants before step = %d, expected %d", got, want)
				}
				// Place the door after login to avoid Bob's StepIn at movements.xml:119.
				if ret, placed := g.TileAddItem(door, g.CreateItem(1246, 1)); ret != enums.RET_NOERROR || !placed {
					t.Errorf("port 1246: ret=%v placed=%t", ret, placed)
				}
				// Bob appears before Alice in the client tile stack, so Alice's return uses the following stack position.
				returnStack = len(g.Map.TileAt(door).TopItems()) + 2
			})
			if t.Failed() {
				t.FailNow()
			}
			w.settle()
			step := func(from, to position.Position, stack int) func(testclient.Event) bool {
				return func(e testclient.Event) bool {
					return e.Op == 0x6D && e.Old == from && e.Pos == to && e.Stack == stack
				}
			}
			entered := step(start, door, 1)
			destination, lastStep := door, entered
			if tc.occupied {
				destination, lastStep = start, step(door, start, returnStack)
			}
			h := w.sendAndObserveGameAction(a, func() error { return a.Move(position.EAST) }, lastStep)["Alice"]
			if tc.occupied {
				// The testclient prepends arriving creatures; check raw 0x6D for this case.
				requireGameEventSequence(t, "enter and step back", h, entered, lastStep)
			} else if a.V.Pos != door {
				t.Errorf("client position = %v, expected %v", a.V.Pos, door)
			}
			w.onQueue(func(g *world.Game) {
				if got := g.PlayerByName("Alice").Position(); got != destination {
					t.Errorf("position at World = %v, expected %v", got, destination)
				}
				if tc.occupied && g.PlayerByName("Bob").Position() != door {
					t.Error("Bob came out of the door tile")
				}
				if doorItems := g.Map.TileAt(door).Items(); len(doorItems) != 1 || doorItems[0].ID != 1246 {
					t.Error("Door 1246 is no longer open")
				}
			})
		})
	}
}

func TestSwappingBootsAppliesReplacementSpeed860(t *testing.T) {
	var floor position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_FEET), 2643, 1}}
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2195, 1))
		}),
		seed: seedCharacterCapacity(400),
	})
	a := w.clients["Alice"]
	boots, leather := gameTestItemSprite(w.gameSessionFixture, 2195), gameTestItemSprite(w.gameSessionFixture, 2643)
	if got := a.V.Stats.Capacity; got != 39100 {
		t.Fatalf("free capacity %d, want 39100", got)
	}
	w.dice.arm()
	self := a.V.Self
	h := w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, boots, testclient.InventoryPos(8), 1) }, matchesFreeCapacity(39250))
	requireGameEventSequence(t, "exchange", h["Alice"], matchesInventorySlotItem(8, 0, 0), matchesTileItemEvent(0x6A, floor, 1, leather), matchesFreeCapacity(40000),
		matchesTileItemEvent(0x6C, floor, 2, 0), matchesInventorySlotItem(8, boots, -1), matchesCreatureSpeed(self, 274), matchesFreeCapacity(39250))
	requireGameEventSequence(t, "observer", h["Bob"], matchesTileItemEvent(0x6A, floor, 1, leather), matchesTileItemEvent(0x6C, floor, 2, 0), matchesCreatureSpeed(self, 274))
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d raffles in exchange", n)
	}
}

// Equipping the stealth ring sends the invisibility update before the icons.
// (items.xml:1992-1997,2211-2220).
func TestStealthRingMakesPlayerInvisible860(t *testing.T) {
	var floor position.Position
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2165, 1))
		}),
	})
	a := w.clients["Alice"]
	self := a.V.Self
	h := w.sendAndObserveGameAction(a, func() error {
		return a.ThrowFromTile(floor, gameTestItemSprite(w.gameSessionFixture, 2165), testclient.InventoryPos(9), 1)
	},
		matchesCreatureOutfitVisibility(self, true))
	w.settle()
	requireGameEventSequence(t, "ring", a.Hist[len(a.Hist)-len(h["Alice"]):], matchesInventorySlotItem(9, gameTestItemSprite(w.gameSessionFixture, 2202), -1), matchesCreatureOutfitVisibility(self, true), matchesGameOpcode(0xA2))
	requireGameEventSequence(t, "observer", h["Bob"], matchesCreatureOutfitVisibility(self, true))
}

// A life ring accumulates regeneration in a protection zone before granting it on exit.
// Regeneration time accumulates in a protection zone, but leaving grants at most one tick per resource.
func TestLifeRingBehaviorInProtectionZone860(t *testing.T) {
	var floor, pz position.Position
	var in, out position.Direction
	w := startObservedGame(t, observedGameConfig{
		manualTime: true,
		place: func(s *Server) []gameTestCharacter {
			clean := walkableCombatTile(s) // Temple PZ edge has nonblocking items.
			bad := world.TILESTATE_BLOCKSOLID | world.TILESTATE_BLOCKPATH | world.TILESTATE_FLOORCHANGE | world.TILESTATE_TELEPORT |
				world.TILESTATE_MAGICFIELD | world.TILESTATE_HOUSE | world.TILESTATE_IMMOVABLEBLOCKSOLID | world.TILESTATE_IMMOVABLEBLOCKPATH
			isPZ := func(x, y, z int32) bool {
				p := s.Game.Map.GetTile(x, y, z)
				return p != nil && p.Ground() != nil && p.Flags()&world.TILESTATE_PROTECTIONZONE != 0 && p.Flags()&bad == 0 &&
					len(p.Creatures()) == 0
			}
			dirs := []struct {
				dx, dy  int32
				in, out position.Direction
			}{{1, 0, position.EAST, position.WEST}, {-1, 0, position.WEST, position.EAST}, {0, 1, position.SOUTH, position.NORTH}, {0, -1, position.NORTH, position.SOUTH}}
			var free [][2]int32
			// Trekolt (town 1) has no outdoor PZ on its temple floor; search around every temple.
			x, y, z, ok := findFixtureTileInAnyTown(s, func(x, y, z int32) bool {
				if !clean(x, y, z) {
					return false
				}
				free = free[:0]
				var pzAt *[2]int32
				for k, d := range dirs {
					switch {
					case pzAt == nil && isPZ(x+d.dx, y+d.dy, z):
						pzAt = &[2]int32{x + d.dx, y + d.dy}
						in, out = dirs[k].in, dirs[k].out
					case clean(x+d.dx, y+d.dy, z):
						free = append(free, [2]int32{x + d.dx, y + d.dy})
					}
				}
				if pzAt == nil || len(free) < 2 {
					return false
				}
				pz = gameTestPosition(pzAt[0], pzAt[1], z)
				return true
			})
			if !ok {
				return nil
			}
			floor = gameTestPosition(free[0][0], free[0][1], z)
			s.Game.Map.TileAt(floor).InternalAddItem(s.Game.CreateItem(2168, 1))
			return []gameTestCharacter{
				{voc: 4, level: 8, mana: 50, pos: gameTestPosition(x, y, z)},
				{id: 21, name: "Bob", voc: 4, level: 8, mana: 50, pos: gameTestPosition(free[1][0], free[1][1], z)},
			}
		},
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `UPDATE players SET health=100, healthmax=150, mana=20, manamax=100, cap=400 WHERE id=11`)
		},
	})
	a := w.clients["Alice"]
	w.sendAndObserveGameAction(a, func() error {
		return a.ThrowFromTile(floor, gameTestItemSprite(w.gameSessionFixture, 2168), testclient.InventoryPos(9), 1)
	},
		matchesInventorySlotItem(9, gameTestItemSprite(w.gameSessionFixture, 2205), -1))
	w.sendAndObserveGameAction(a, func() error { return a.Move(in) }, func(e testclient.Event) bool { return e.Op == 0x6D && e.Pos == pz })
	start := len(a.Hist)
	w.advance(7000)
	w.syncClient(a)
	rejectMatchingGameEvents(t, "PZ", a.Hist[start:], func(e testclient.Event) bool { return e.Op == 0xA0 && (e.Stats.Health != 100 || e.Stats.Mana != 20) })
	start = len(a.Hist)
	w.sendAndObserveGameAction(a, func() error { return a.Move(out) }, func(e testclient.Event) bool { return e.Op == 0x6D && e.Old == pz })
	w.advance(500)
	if firstMatchingGameEvent(a.Hist[start:], matchesPlayerMana(24)) < 0 {
		if _, err := a.Wait(matchesPlayerMana(24), 2*time.Second); err != nil {
			t.Fatalf("leaving PZ: %v\n%s", err, formatGameEventHistory(a.Hist[start:]))
		}
	}
	paid := w.events.now
	// Next normal payout is 3000 ms later, with no gain in between.
	w.advance(2000)
	w.syncClient(a)
	if elapsed := w.events.now - paid; elapsed != 2000 {
		t.Fatalf("window after gain = %d ms, want 2000 ms", elapsed)
	}
	h := a.Hist[start:]
	requireGameEventSequence(t, "Pays once", h, func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats.Health == 101 }, matchesPlayerMana(24))
	rejectMatchingGameEvents(t, "once", h, func(e testclient.Event) bool { return e.Op == 0xA0 && (e.Stats.Health > 101 || e.Stats.Mana > 24) })
}

func TestBloodRageAppliesCombatCondition860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(gameTestCharacter{voc: 4, level: 60, mana: 295, maglevel: 1}, levelEightKnight, nil, nil),
		seed:            seedCharacterSkills(map[int]int{1: 10, 2: 70, 3: 10, 5: 60}),
	})
	a := w.clients["Alice"]
	pos := a.V.Pos
	w.dice.arm()
	h := w.castSpellAndObserve("utito tempo")
	requireGameEventSequence(t, "caster", h["Alice"],
		func(e testclient.Event) bool {
			return e.Op == 0xA1 && e.Skills != nil && e.Skills[1][0] == 13 && e.Skills[2][0] == 94 && e.Skills[3][0] == 13 && e.Skills[5][0] == 60
		},
		matchesPlayerIcons(0x1000), matchesCombatImpactAt(pos, 12), matchesCombatImpactAt(pos, 12), matchesPlayerIcons(0x1000), matchesPlayerMana(5), matchesMagicLevelProgress(18), matchesCreatureSpeech("utito tempo"))
	requireGameEventSequence(t, "observer", h["Bob"], matchesCombatImpactAt(pos, 12), matchesCombatImpactAt(pos, 12), matchesCreatureSpeech("utito tempo"))
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d rolls", n)
	}
	// Expiring 1000 ms DEFAULT exhaustion only resends icons.
	start := len(a.Hist)
	if _, err := a.Wait(matchesGameOpcode(0xA2), 3*time.Second); err != nil {
		t.Fatalf("End of exhaustion: %v", err)
	}
	if e := a.Hist[start+firstMatchingGameEvent(a.Hist[start:], matchesGameOpcode(0xA2))]; e.Value != 0x1000 {
		t.Fatalf("icons at the end of exhaustion 0x%X", e.Value)
	}
	w.settle()
	requireOnlyGameOpcodesWithView(t, "End of exhaustion", a.Hist[start:], a.V, 0xA2)
	// Buff expires at 10000 ms on the advanced World clock.
	start = len(a.Hist)
	w.advance(10000)
	if _, err := a.Wait(matchesPlayerIcons(0), 3*time.Second); err != nil {
		t.Fatalf("Buff end: %v\n%s", err, formatGameEventHistory(a.Hist[start:]))
	}
	requireGameEventSequence(t, "Buff end", a.Hist[start:], func(e testclient.Event) bool {
		return e.Op == 0xA1 && e.Skills[1][0] == 10 && e.Skills[2][0] == 70 && e.Skills[3][0] == 10 && e.Skills[5][0] == 60
	}, matchesPlayerIcons(0))
}

// Exercise both spells through the stock datapack.
func TestProtectorAppliesCombatCondition860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		place:           placeObservedGameCharacters(gameTestCharacter{voc: 4, level: 55, mana: 250, maglevel: 1}, levelEightKnight, nil, nil),
		seed:            seedCharacterSkills(map[int]int{5: 60}),
		noAmbientSpawns: true,
	})
	a := w.clients["Alice"]
	pos := a.V.Pos
	w.dice.arm()
	h := w.castSpellAndObserve("utamo tempo")
	requireGameEventSequence(t, "caster", h["Alice"], matchesSkillLevel(5, 132), matchesGameOpcode(0xA2), matchesGameOpcode(0xA2), matchesGameOpcode(0xA2), matchesCombatImpactAt(pos, 12), matchesCombatImpactAt(pos, 12),
		matchesGameOpcode(0xA2), matchesPlayerMana(50), matchesMagicLevelProgress(12), matchesCreatureSpeech("utamo tempo"))
	requireGameEventSequence(t, "observer", h["Bob"], matchesCombatImpactAt(pos, 12), matchesCombatImpactAt(pos, 12), matchesCreatureSpeech("utamo tempo"))
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d rolls", n)
	}
	start := len(a.Hist)
	if _, err := a.Wait(matchesGameOpcode(0xA2), 3*time.Second); err != nil {
		t.Fatalf("End of exhaustion of the postSpell: %v", err)
	}
	w.settle()
	requireOnlyGameOpcodesWithView(t, "1000 ms", a.Hist[start:], a.V, 0xA2)
	if n := len(a.Hist) - start; n != 1 {
		t.Fatalf("at 1000 ms %d packets, want only 0xA2 of postSpell\n%s", n, formatGameEventHistory(a.Hist[start:], a.V))
	}
	start = len(a.Hist)
	w.advance(10000)
	if _, err := a.Wait(matchesSkillLevel(5, 60), 3*time.Second); err != nil {
		t.Fatalf("End of Protector: %v", err)
	}
	w.settle()
	requireGameEventSequence(t, "end", a.Hist[start:], matchesSkillLevel(5, 60), matchesGameOpcode(0xA2), matchesGameOpcode(0xA2), matchesGameOpcode(0xA2))
}

func TestSharpshooterAppliesCombatCondition860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		place:           placeObservedGameCharacters(gameTestCharacter{voc: 3, level: 60, mana: 500, maglevel: 1}, levelEightKnight, nil, nil),
		seed:            seedCharacterSkills(map[int]int{4: 60}),
		noAmbientSpawns: true,
	})
	a := w.clients["Alice"]
	pos, self := a.V.Pos, a.V.Self
	if cr := a.V.Creatures[self]; cr == nil || cr.Speed != 338 {
		t.Fatalf("initial speed %+v, want 338", cr)
	}
	w.dice.arm()
	h := w.castSpellAndObserve("utito tempo san")
	requireGameEventSequence(t, "caster", h["Alice"], matchesSkillLevel(4, 90), matchesPlayerIcons(0x1000), matchesCreatureSpeed(self, 158), matchesPlayerIcons(0x1000|0x20),
		matchesGameText(enums.MSG_STATUS_DEFAULT, "You are paralyzed."), matchesGameOpcode(0xA2), matchesCombatImpactAt(pos, 12), matchesCombatImpactAt(pos, 12),
		matchesGameOpcode(0xA2), matchesPlayerMana(50), matchesMagicLevelProgress(60), matchesCreatureSpeech("utito tempo san"))
	requireGameEventSequence(t, "observer", h["Bob"], matchesCreatureSpeed(self, 158), matchesCombatImpactAt(pos, 12), matchesCombatImpactAt(pos, 12), matchesCreatureSpeech("utito tempo san"))
	if got := w.dice.seen(); len(got) != 0 {
		t.Fatalf("rolls %v, want none (equal bounds)", got)
	}
	start := len(a.Hist)
	if _, err := a.Wait(matchesGameOpcode(0xA2), 3*time.Second); err != nil {
		t.Fatalf("End of exhaustion of the postSpell: %v", err)
	}
	w.settle()
	if n := len(a.Hist) - start; n != 1 {
		t.Fatalf("at 1000 ms %d packets, want only 0xA2 of postSpell\n%s", n, formatGameEventHistory(a.Hist[start:], a.V))
	}
	start = len(a.Hist)
	w.advance(10000)
	if _, err := a.Wait(matchesCreatureSpeed(self, 338), 3*time.Second); err != nil {
		t.Fatalf("End of Sharpshooter: %v", err)
	}
	w.settle()
	requireGameEventSequence(t, "end", a.Hist[start:], matchesSkillLevel(4, 60), matchesGameOpcode(0xA2), matchesCreatureSpeed(self, 338), matchesGameOpcode(0xA2), matchesGameOpcode(0xA2))
}

func TestInvisibilitySpellUpdatesObservers860(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		manualTime: true,
		place: placeObservedGameCharacters(gameTestCharacter{voc: 1, level: 35, mana: 500, maglevel: 1}, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2165, 1))
		}),
	})
	a, b := w.clients["Alice"], w.clients["Bob"]
	pos, self := a.V.Pos, a.V.Self
	w.dice.arm()
	h := w.castSpellAndObserve("utana vid")
	requireGameEventSequence(t, "caster", h["Alice"], matchesCreatureOutfitVisibility(self, true), matchesPlayerIcons(0), matchesCombatImpactAt(pos, 13), matchesCombatImpactAt(pos, 13), matchesPlayerIcons(0),
		matchesPlayerMana(60), matchesMagicLevelProgress(75), matchesCreatureSpeech("utana vid"))
	requireGameEventSequence(t, "observer", h["Bob"], matchesCreatureOutfitVisibility(self, true), matchesCombatImpactAt(pos, 13), matchesCombatImpactAt(pos, 13), matchesCreatureSpeech("utana vid"))
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d rolls", n)
	}
	start := len(a.Hist)
	w.advance(2000)
	if _, err := a.Wait(matchesGameOpcode(0xA2), 3*time.Second); err != nil {
		t.Fatalf("End of exhaustion: %v", err)
	}
	w.settle()
	rejectMatchingGameEvents(t, "exhaustion", a.Hist[start:], matchesGameOpcode(0x8E))
	startA, startB := len(a.Hist), len(b.Hist)
	w.advance(200000)
	if _, err := a.Wait(matchesCreatureOutfitVisibility(self, false), 3*time.Second); err != nil {
		t.Fatalf("end of invisibility: %v", err)
	}
	w.settle()
	requireGameEventSequence(t, "end (owner)", a.Hist[startA:], matchesCreatureOutfitVisibility(self, false), matchesGameOpcode(0xA2))
	requireGameEventSequence(t, "end (observer)", b.Hist[startB:], matchesCreatureOutfitVisibility(self, false))
	rejectMatchingGameEvents(t, "end (observer)", b.Hist[startB:], matchesGameOpcode(0xA2))

	// Use a fresh server for the stealth ring because the first case has too little mana
	// to cast again. When the spell expires the ring preserves invisibility until removed.
	w = startObservedGame(t, observedGameConfig{
		manualTime: true,
		place: placeObservedGameCharacters(gameTestCharacter{voc: 1, level: 35, mana: 500, maglevel: 1}, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2165, 1))
		}),
	})
	a = w.clients["Alice"]
	pos, self = a.V.Pos, a.V.Self
	ring := gameTestItemSprite(w.gameSessionFixture, 2165)
	floor := gameTestPosition(int32(pos.X)+1, int32(pos.Y), int32(pos.Z))
	w.castSpellAndObserve("utana vid")
	w.advance(300)
	h = w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, ring, testclient.InventoryPos(9), 1) }, matchesInventorySlotItem(9, gameTestItemSprite(w.gameSessionFixture, 2202), -1))
	rejectMatchingGameEvents(t, "ring with magic", h["Alice"], matchesCreatureOutfitVisibility(self, false))
	startA = len(a.Hist)
	w.advance(201500)
	w.settle()
	rejectMatchingGameEvents(t, "magic expired with the ring", a.Hist[startA:], matchesCreatureOutfitVisibility(self, false))
	h = w.sendAndObserveGameAction(a, func() error { return a.ThrowFromSlot(9, floor, 1) }, matchesCreatureOutfitVisibility(self, false))
	requireGameEventSequence(t, "remove the ring", h["Bob"], matchesCreatureOutfitVisibility(self, false))
}

func TestLifeRingRegeneratesOnSixthThink(t *testing.T) {
	var floor position.Position
	w := startObservedGame(t, observedGameConfig{
		manualTime: true,
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2168, 1))
		}),
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `UPDATE players SET health=100, healthmax=150, mana=20, manamax=100, cap=400 WHERE id=11`)
		},
	})
	a := w.clients["Alice"]
	self := a.V.Self
	off, on := gameTestItemSprite(w.gameSessionFixture, 2168), gameTestItemSprite(w.gameSessionFixture, 2205)
	// Let the creature check rotation start before equipping the ring.
	w.advance(creatureThinkMillis)
	w.dice.arm()
	h := w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, off, testclient.InventoryPos(9), 1) }, matchesInventorySlotItem(9, on, -1))
	requireGameEventSequence(t, "equip", h["Alice"], matchesTileItemEvent(0x6C, floor, 1, 0), matchesInventorySlotItem(9, off, -1), matchesGameOpcode(0xA0), matchesInventorySlotItem(9, on, -1),
		matchesGameOpcode(0xA2), matchesGameOpcode(0xA0), matchesGameOpcode(0xA0))
	hp := func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health == 101 }
	// The first five thinks give nothing. The sixth lands by 3000 ms.
	start := len(a.Hist)
	w.advance(5 * creatureThinkMillis)
	w.syncClient(a)
	rejectMatchingGameEvents(t, "before the sixth think", a.Hist[start:], func(e testclient.Event) bool {
		return e.Op == 0xA0 && (e.Stats.Health != 100 || e.Stats.Mana != 20)
	})
	w.advance(creatureThinkMillis)
	if _, err := a.Wait(hp, 5*time.Second); err != nil {
		t.Fatalf("without HP 101: %v", err)
	}
	w.settle()
	at := firstMatchingGameEvent(a.Hist, hp)
	requireGameEventSequence(t, "gain", a.Hist[at-1:], func(e testclient.Event) bool { return e.Op == 0x8C && e.ID == self }, hp, matchesPlayerMana(24))
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d rolls", n)
	}
	// Shorten the equipped ring's duration to exercise expiry.
	var dur int32
	w.onQueue(func(g *world.Game) {
		it := g.PlayerByName("Alice").InventoryItem(world.SLOT_RING)
		dur = it.Duration()
		it.SetDuration(1000)
	})
	if dur <= 1190000 || dur > 1200000 {
		t.Fatalf("Duration of 2205 %d ms, want close to 1200000", dur)
	}
	start = len(a.Hist)
	// One full decay rotation guarantees a visit to the ring's bucket.
	w.advance(16000)
	if _, err := a.Wait(matchesInventorySlotItem(9, 0, 0), 3*time.Second); err != nil {
		t.Fatalf("ring expiration: %v", err)
	}
	w.settle()
	requireGameEventSequence(t, "expiration", a.Hist[start:], matchesInventorySlotItem(9, 0, 0), matchesGameOpcode(0xA2), matchesGameOpcode(0xA0))
}

func TestRingOfHealingRegeneratesEverySecondThink(t *testing.T) {
	var floor position.Position
	w := startObservedGame(t, observedGameConfig{
		manualTime: true,
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2214, 1))
		}),
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `UPDATE players SET health=100, healthmax=150, mana=20, manamax=100, cap=400 WHERE id=11`)
		},
	})
	a := w.clients["Alice"]
	off, on := gameTestItemSprite(w.gameSessionFixture, 2214), gameTestItemSprite(w.gameSessionFixture, 2216)
	// Let the creature check rotation start before equipping the ring.
	w.advance(creatureThinkMillis)
	start := len(a.Hist)
	w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, off, testclient.InventoryPos(9), 1) }, matchesInventorySlotItem(9, on, -1))
	health, mana := uint16(100), uint16(20)
	for _, want := range []struct {
		name         string
		health, mana uint16
	}{
		{"first regeneration", 101, 24},
		{"second regeneration", 102, 28},
	} {
		w.advance(creatureThinkMillis)
		w.syncClient(a)
		rejectMatchingGameEvents(t, "premature "+want.name, a.Hist[start:], func(e testclient.Event) bool {
			return e.Op == 0xA0 && e.Stats != nil && (e.Stats.Health != health || e.Stats.Mana != mana)
		})
		start = len(a.Hist)
		w.advance(creatureThinkMillis)
		w.syncClient(a)
		requireGameEventSequence(t, want.name, a.Hist[start:], func(e testclient.Event) bool {
			return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health == want.health
		}, matchesPlayerMana(want.mana))
		start = len(a.Hist)
		health, mana = want.health, want.mana
	}
	var dur int32
	w.onQueue(func(g *world.Game) { dur = g.PlayerByName("Alice").InventoryItem(world.SLOT_RING).Duration() })
	if dur <= 440000 || dur > 450000 {
		t.Fatalf("active ring duration = %d ms, want near 450000 ms", dur)
	}
}

func TestRingOfHealingDeEquipStopsRegeneration(t *testing.T) {
	const slot = int(world.SLOT_RING)
	const regen = uint32(enums.ConditionRegeneration)
	var floor position.Position
	alice := levelEightKnight
	alice.items = [][3]int{{slot, 2216, 1}}
	w := startObservedGame(t, observedGameConfig{
		manualTime:      true,
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			floor = gameTestPosition(x+1, y, z)
		}),
		seed: func(t *testing.T, d *sql.DB) {
			execFixtureSQL(t, d, `UPDATE players SET health=100, healthmax=150, mana=20, manamax=100 WHERE id=11`)
		},
		login: []string{"Alice"},
	})
	a := w.clients["Alice"]
	on, off := gameTestItemSprite(w.gameSessionFixture, 2216), gameTestItemSprite(w.gameSessionFixture, 2214)
	if ring := a.V.Inventory[slot]; ring == nil || ring.ClientID != on {
		t.Fatalf("active ring missing from slot %d", slot)
	}
	// Allow the creature check rotation to start and visit the player twice.
	w.advance(3 * creatureThinkMillis)
	w.syncClient(a)
	if a.V.Stats.Health < 101 || a.V.Stats.Mana < 24 {
		t.Fatalf("equipped ring: HP/mana = %d/%d, want at least 101/24", a.V.Stats.Health, a.V.Stats.Mana)
	}
	w.onQueue(func(g *world.Game) {
		if !g.PlayerByName("Alice").HasCondition(regen, 0) {
			t.Error("regeneration condition missing before removing the ring")
		}
	})

	start := len(a.Hist)
	if err := a.ThrowFromSlot(slot, floor, 1); err != nil {
		t.Fatal(err)
	}
	w.syncClient(a)
	requireGameEventSequence(t, "remove ring", a.Hist[start:], matchesInventorySlotItem(slot, 0, 0), matchesTileItemEvent(0x6A, floor, 1, on), matchesTileItemEvent(0x6B, floor, 1, off))
	if a.V.Inventory[slot] != nil {
		t.Error("ring slot is still occupied")
	}
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		dropped := g.Map.TileAt(floor).Items()
		if p.InventoryItem(world.SLOT_RING) != nil || len(dropped) != 1 || dropped[0].ID != 2214 {
			t.Error("expected only the inactive ring on the floor and an empty ring slot")
		}
		if p.HasCondition(regen, 0) {
			t.Error("regeneration condition is still active after removing the ring")
		}
	})
	hp, mana := a.V.Stats.Health, a.V.Stats.Mana
	w.advance(3 * creatureThinkMillis)
	w.syncClient(a)
	if a.V.Stats.Health != hp || a.V.Stats.Mana != mana {
		t.Errorf("HP/mana after removing the ring = %d/%d, want %d/%d", a.V.Stats.Health, a.V.Stats.Mana, hp, mana)
	}
}

// The first harvest adds a berry stack. A second harvest on the same tile updates that stack in place.
func TestBlueberryBushUseHarvestsBerries860(t *testing.T) {
	var bush position.Position
	w := startObservedGame(t, observedGameConfig{
		place: placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}}, func(s *Server, x, y, z int32) {
			bush = gameTestPosition(x+1, y, z)
			s.Game.Map.GetTile(x+1, y, z).InternalAddItem(s.Game.CreateItem(2785, 1))
		}),
	})
	a := w.clients["Alice"]
	full, empty, berry := gameTestItemSprite(w.gameSessionFixture, 2785), gameTestItemSprite(w.gameSessionFixture, 2786), gameTestItemSprite(w.gameSessionFixture, 2677)
	berries := func(n int) func(testclient.Event) bool {
		return func(e testclient.Event) bool {
			return (e.Op == 0x6A || e.Op == 0x6B) && e.Pos == bush && e.Thing != nil && e.Thing.Item != nil &&
				e.Thing.Item.ClientID == berry && int(e.Thing.Item.Count) == n
		}
	}
	// The client's tile order places the bush before the berries, so use must target the bush's stack position.
	const berryStack, bushStack = 2, 1
	w.dice.arm()
	h := w.sendAndObserveGameAction(a, func() error { return a.UseAt(bush, full, 0) }, matchesTileItemEvent(0x6B, bush, bushStack, empty))
	at := requireGameEventSequence(t, "first", h["Alice"], berries(3), matchesTileItemEvent(0x6B, bush, bushStack, empty))
	if e := h["Alice"][at[0]]; e.Op != 0x6A || e.Stack != berryStack {
		t.Fatalf("stack of 3: 0x%02X stack %d, want 0x6A stack %d", e.Op, e.Stack, berryStack)
	}
	w.advance(500)
	w.onQueue(func(g *world.Game) {
		for _, it := range g.Map.TileAt(bush).Items() {
			if it.ID == 2786 {
				g.TransformItem(it, 2785, -1)
				return
			}
		}
	})
	w.settle()
	h = w.sendAndObserveGameAction(a, func() error { return a.UseAt(bush, full, 0) }, matchesTileItemEvent(0x6B, bush, bushStack, empty))
	at = requireGameEventSequence(t, "second", h["Alice"], berries(6), matchesTileItemEvent(0x6B, bush, bushStack, empty))
	if e := h["Alice"][at[0]]; e.Op != 0x6B || e.Stack != berryStack {
		t.Fatalf("stack of 6: 0x%02X stack %d, want 0x6B stack %d", e.Op, e.Stack, berryStack)
	}
	rejectMatchingGameEvents(t, "second", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x6A && e.Pos == bush })
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d rolls", n)
	}
}

func TestSoulRegeneratesAfterTwoMinutesOfThinks(t *testing.T) {
	w := startObservedGame(t, observedGameConfig{
		manualTime:      true,
		noAmbientSpawns: true,
		place:           placeObservedGameCharacters(gameTestCharacter{voc: 4, level: 20, mana: 50}, levelEightKnight, nil, nil),
		seed:            func(t *testing.T, d *sql.DB) { execFixtureSQL(t, d, `UPDATE players SET soul=50 WHERE id=11`) },
	})
	a := w.clients["Alice"]
	if a.V.Stats.Soul != 50 {
		t.Fatalf("Soul %d, want 50", a.V.Stats.Soul)
	}
	// Let the creature check rotation start before applying the condition.
	w.advance(creatureThinkMillis)
	w.dice.arm()
	self := a.V.Self
	w.onQueue(func(g *world.Game) {
		g.ApplyCondition(self, world.ConditionSpec{Type: uint32(enums.ConditionSoul), ID: enums.CONDITIONID_DEFAULT, Ticks: 240000,
			SoulGain: 1, SoulTicks: 120000})
	})
	w.advance(120000 - creatureThinkMillis)
	w.syncClient(a)
	if a.V.Stats.Soul != 50 {
		t.Fatalf("Soul %d before 120 s, want 50", a.V.Stats.Soul)
	}
	w.advance(creatureThinkMillis)
	soul := func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats.Soul == 51 }
	if _, err := a.Wait(soul, 4*time.Second); err != nil {
		t.Fatalf("Soul 51 to 120 s: %v", err)
	}
	if n := len(w.dice.seen()); n != 0 {
		t.Fatalf("%d rolls", n)
	}
}
