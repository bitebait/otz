// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestItemLookAndContainerCapacity860(t *testing.T) {
	const (
		amuletID, zeroID, bagID, swordID = 2198, 10015, 1987, 2376
		zeroWindow, bagWindow            = 4, 5
	)
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_NECKLACE), amuletID, 50}, {int(world.SLOT_BACKPACK), bagID, 1}}
	var floor, corpseFloor position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		place: placeObservedGameCharacters(alice, levelEightKnight, [][2]int32{{1, 0}, {0, 1}}, func(s *Server, x, y, z int32) {
			floor, corpseFloor = gameTestPosition(x+1, y, z), gameTestPosition(x, y+1, z)
			// The 10015 window must stay open for drag tests. Insert the item at rest to avoid
			// starting the loot's 2 s decay.
			s.Game.Map.TileAt(corpseFloor).InternalAddItem(s.Game.CreateItem(zeroID, 1))
			s.Game.Map.TileAt(floor).InternalAddItem(s.Game.CreateItem(swordID, 1))
		}),
	})
	a := w.clients["Alice"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	amulet, zero, bag, sword := sprite(amuletID), sprite(zeroID), sprite(bagID), sprite(swordID)
	w.sendAndObserveGameAction(a, func() error { return a.Look(testclient.InventoryPos(int(world.SLOT_NECKLACE)), amulet, 0) },
		func(e testclient.Event) bool {
			return e.Op == 0xB4 && e.Class == byte(enums.MSG_INFO_DESCR) &&
				strings.Contains(e.Text, "elven amulet") && strings.Contains(e.Text, "(protection all +5%)")
		})

	w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(int(world.SLOT_BACKPACK)), bag, 0, bagWindow) }, matchesGameOpcode(0x6E))
	stack, ok := a.V.FindItem(corpseFloor, zero)
	if !ok {
		t.Fatalf("container 10015 missing in the Tile %v", corpseFloor)
	}
	w.sendAndObserveGameAction(a, func() error { return a.UseItem(corpseFloor, zero, stack, zeroWindow) }, matchesGameOpcode(0x6E))
	for _, tc := range []struct {
		cid    uint8
		sprite uint16
		cap    uint8
	}{{zeroWindow, zero, 1}, {bagWindow, bag, 8}} {
		c := a.V.Containers[tc.cid]
		if c == nil || c.ClientID != tc.sprite || c.Capacity != tc.cap || len(c.Items) != 0 {
			t.Errorf("0x6E window %d: %+v, expected empty with capacity %d", tc.cid, c, tc.cap)
		}
	}

	h := w.sendAndObserveGameAction(a, func() error {
		return a.ThrowFromTile(floor, sword, testclient.ContainerPos(zeroWindow, 255), 1)
	}, matchesGameText(enums.MSG_STATUS_SMALL, "You cannot put more objects in this container."))
	rejectMatchingGameEvents(t, "zero/automatic", h["Alice"], func(e testclient.Event) bool { return e.Op == 0x70 && e.CID == zeroWindow })
	if _, ok := a.V.FindItem(floor, sword); !ok {
		t.Fatal("the refusal removed the sword from the floor")
	}

	added := func(cid uint8) func(testclient.Event) bool {
		return func(e testclient.Event) bool {
			return e.Op == 0x70 && e.CID == cid && e.Item != nil && e.Item.ClientID == sword
		}
	}
	w.advance(1000)
	w.sendAndObserveGameAction(a, func() error { return a.ThrowFromTile(floor, sword, testclient.ContainerPos(zeroWindow, 0), 1) }, added(zeroWindow))
	w.advance(1000)
	w.sendAndObserveGameAction(a, func() error { return a.ThrowFromContainer(zeroWindow, 0, testclient.ContainerPos(bagWindow, 255), 1) }, added(bagWindow))
	if c := a.V.Containers[zeroWindow]; c == nil || len(c.Items) != 0 {
		t.Errorf("0x72: origin after drag was %+v", c)
	}
}

// Follow Alice from first login through relogin on the same server.
func TestWorldSessionObservesTileChangesTorchDecayAndRelog860(t *testing.T) {
	const sword, bow, arrow, rune = 2376, 2456, 2544, 2304
	const shovel, rope, potion, torch, lit, spent = 2554, 2120, 7618, 2050, 2051, 2053
	const bag, window, bucket = 1988, 3, 2005
	var from, target, supplies, hole, holeBelow, ropeSpot, ropeExit, bank, water position.Position
	w := startObservedGame(t, observedGameConfig{
		noAmbientSpawns: true,
		want:            map[combatRollKey]int32{{1, 100, tools.DistroUniform}: 1},
		place: func(s *Server) []gameTestCharacter {
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
				return z > 0 && z < 15 && clean(x, y, z) && clean(x+1, y, z) && clean(x-1, y, z) &&
					clean(x+1, y-1, z) && clean(x, y+1, z) && clean(x, y-1, z) &&
					clean(x, y-3, z) && (s.Game.Map.GetTile(x, y+2, z-1) == nil || clean(x, y+2, z-1)) &&
					(s.Game.Map.GetTile(x+1, y-1, z+1) == nil || clean(x+1, y-1, z+1))
			})
			if !ok {
				return nil
			}
			from, target, supplies = gameTestPosition(x, y, z), gameTestPosition(x+1, y, z), gameTestPosition(x-1, y, z)
			hole, ropeSpot, ropeExit = gameTestPosition(x+1, y-1, z), gameTestPosition(x, y+1, z), gameTestPosition(x, y+2, z-1)
			holeBelow = gameTestPosition(x+1, y-1, z+1)
			bank, water = gameTestPosition(x, y-1, z), gameTestPosition(x, y-3, z)
			g := s.Game
			for _, at := range []position.Position{ropeExit, holeBelow} {
				if g.Map.TileAt(at) == nil {
					if err := g.LoadTile(at, 0, 0, []otbm.ItemData{{ID: 103}}); err != nil {
						t.Error(err)
						return nil
					}
				}
			}
			for at, id := range map[position.Position]uint16{hole: 468, ropeSpot: 384} {
				if tile := g.Map.TileAt(at); g.TransformItem(tile.Ground(), id, -1) == nil {
					return nil
				}
			}
			// The OTB swim edge is an overlay and needs ground underneath.
			g.Map.TileAt(bank).InternalAddItem(g.CreateItem(4828, 1))
			g.Map.TileAt(supplies).InternalAddItem(g.CreateItem(bow, 1))
			// Shorten only fixture durations while exercising the real queue.
			for _, id := range []int32{2016, 2017, 2018, 2019, 2020, 2021} {
				s.Items.Get(id).DecayTime = 1
			}
			return []gameTestCharacter{{voc: 1, level: 80, maglevel: 20, hp: 200, mana: 1500, pos: from,
				items: [][3]int{{int(world.SLOT_BACKPACK), bag, 1}, {int(world.SLOT_RIGHT), sword, 1}, {int(world.SLOT_AMMO), arrow, 5}}}}
		},
		seed: func(t *testing.T, d *sql.DB) {
			for i, id := range []int{rune, shovel, rope, potion, torch, bucket} {
				if _, err := d.Exec("INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,?,101,?,1,X'')", 200+i, id); err != nil {
					t.Fatal(err)
				}
			}
		},
	})
	c := w.clients["Alice"]
	sprite := func(id int32) uint16 { return gameTestItemSprite(w.gameSessionFixture, id) }
	itemStack := func(at position.Position, id int32) int8 {
		t.Helper()
		stack, ok := c.V.FindItem(at, sprite(id))
		if !ok {
			t.Fatalf("item %d absent in %v", id, at)
		}
		return stack
	}
	w.sendAndObserveGameAction(c, func() error {
		return c.UseItem(testclient.InventoryPos(int(world.SLOT_BACKPACK)), sprite(bag), 0, window)
	},
		func(e testclient.Event) bool { return e.Op == 0x6E && e.CID == window && e.Container != nil })
	bagStack := func(id int32) int8 {
		t.Helper()
		for i, item := range c.V.Containers[window].Items {
			if item.ClientID == sprite(id) {
				return int8(i)
			}
		}
		t.Fatalf("item %d missing in backpack", id)
		return 0
	}
	useEx := func(id int32, pos position.Position, targetSprite uint16, stack int8) error {
		slot := bagStack(id)
		return c.UseItemEx(testclient.ContainerPos(window, int(slot)), sprite(id), slot, pos, targetSprite, stack)
	}
	var uid uint32
	var placed world.MonsterCreateResult
	w.onQueue(func(g *world.Game) {
		uid, placed = g.CreateMonster("Orc", target, false, false)
		if placed == world.MonsterPlaced {
			g.CreatureByID(uid).SetNoMove(true)
		}
		g.CombatRandom = func(lo, hi int32, dist tools.Distribution) int32 {
			if lo == 1 && hi == 100 {
				return 1
			}
			if lo >= 0 {
				return hi
			}
			return lo
		}
	})
	if placed != world.MonsterPlaced {
		t.Fatalf("Orc: %v", placed)
	}
	if _, err := c.Wait(func(testclient.Event) bool { return c.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.Raw(0xA0, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	attack := binary.LittleEndian.AppendUint32([]byte{0xA1}, uid)
	t.Logf("Short 0xA1 attack selection: % X", attack)
	hitStart := len(c.Hist)
	if err := c.Raw(attack...); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x8C && e.ID == uid && e.Value < 100 }, 6*time.Second); err != nil {
		t.Fatalf("melee attack did not damage the monster: %v; %s", err, formatGameEventHistory(c.Hist))
	}
	t.Log("Melee attack damaged the monster")
	requireGameEventSequence(t, "blood splash", c.Hist[hitStart:], func(e testclient.Event) bool {
		return e.Op == 0x6A && e.Pos == target && e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(2019)
	})
	if err := c.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)...); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitOp(0xA3, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.sendAndObserveGameAction(c, func() error {
		return c.Throw(testclient.InventoryPos(int(world.SLOT_RIGHT)), sprite(sword), 0, from, 1)
	},
		func(e testclient.Event) bool { return e.Op == 0x79 && e.Slot == int(world.SLOT_RIGHT) })
	stack, ok := c.V.FindItem(supplies, sprite(bow))
	if !ok {
		t.Fatal("bow is not visible")
	}
	w.sendAndObserveGameAction(c, func() error {
		return c.Throw(supplies, sprite(bow), stack, testclient.InventoryPos(int(world.SLOT_RIGHT)), 1)
	},
		func(e testclient.Event) bool {
			return e.Op == 0x78 && e.Slot == int(world.SLOT_RIGHT) && e.Item != nil && e.Item.ClientID == sprite(bow)
		})
	w.advance(2000)
	if err := c.Raw(attack...); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x85 && e.Old == from && e.Pos == target }, 6*time.Second); err != nil {
		t.Fatalf("ranged attack projectile did not reach the target: %v; %s", err, formatGameEventHistory(c.Hist))
	}
	t.Log("Ranged attack sent a projectile to the target")
	if err := c.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)...); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitOp(0xA3, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.advance(3000)
	before := c.V.Stats.Mana
	w.sendAndObserveGameAction(c, func() error { return c.Say(enums.SPEAK_SAY, "exura") },
		func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana < before })
	t.Log("Exura consumed mana")
	w.advance(2000)
	health := c.V.Stats.Health
	selfStack := int8(-1)
	for i, thing := range c.V.Tiles[from] {
		if thing.Creature == c.V.Self {
			selfStack = int8(i)
			break
		}
	}
	if selfStack < 0 {
		t.Fatal("Alice is missing from the potion target tile")
	}
	w.sendAndObserveGameAction(c, func() error { return useEx(potion, from, 0, selfStack) },
		func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Health > health })
	t.Log("Potion healing appeared in the stats packet")
	w.advance(2000)
	w.sendAndObserveGameAction(c, func() error { return c.Turn(position.EAST) }, nil)
	before = c.V.Stats.Mana
	energy := matchesCombatImpactAt(target, uint32(enums.MAGIC_EFFECT_ENERGY_AREA))
	cast := w.sendAndObserveGameAction(c, func() error { return c.Say(enums.SPEAK_SAY, "exori vis") }, energy)
	requireGameEventSequence(t, "exori vis mana cost", cast["Alice"],
		func(e testclient.Event) bool { return e.Op == 0xA0 && e.Stats != nil && e.Stats.Mana == before-20 })
	t.Log("Exori vis hit with energy and consumed mana")
	w.advance(2000)
	w.sendAndObserveGameAction(c, func() error { return useEx(rune, target, 0x63, 1) }, matchesCombatImpactAt(target, 15))
	t.Log("Great Fireball rune hit with fire")
	splashGone := func() bool {
		for _, id := range []int32{2019, 2020, 2021, 2016, 2017, 2018} {
			if _, visible := c.V.FindItem(target, sprite(id)); visible {
				return false
			}
		}
		return true
	}
	if !splashGone() {
		if _, err := c.Wait(func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == target && splashGone() }, 12*time.Second); err != nil {
			t.Fatalf("blood splash is still visible: %v", err)
		}
	}
	requireGameEventSequence(t, "blood splash removal", c.Hist[hitStart:], func(e testclient.Event) bool {
		return e.Op == 0x6C && e.Pos == target
	})
	t.Log("Blood splash appeared and decayed")

	w.advance(1000)
	poolAt := func(id int32) func(testclient.Event) bool {
		return func(e testclient.Event) bool {
			return (e.Op == 0x6A || e.Op == 0x6B) && e.Pos == supplies &&
				e.Thing != nil && e.Thing.Item != nil && e.Thing.Item.ClientID == sprite(id)
		}
	}
	poolStart := len(c.Hist)
	ground := c.V.Tiles[supplies][0].Item.ClientID
	w.sendAndObserveGameAction(c, func() error { return useEx(bucket, supplies, ground, 0) }, poolAt(2016))
	poolRemoved := func(e testclient.Event) bool { return e.Op == 0x6C && e.Pos == supplies }
	if firstMatchingGameEvent(c.Hist[poolStart:], poolRemoved) < 0 {
		if _, err := c.Wait(poolRemoved, 10*time.Second); err != nil {
			t.Fatalf("liquid pool stayed on the map: %v", err)
		}
	}
	requireGameEventSequence(t, "liquid pool decay", c.Hist[poolStart:], poolAt(2016), poolAt(2017), poolAt(2018), poolRemoved)
	t.Log("Spilled liquid decayed through all three stages")

	var rv enums.ReturnValue
	teleport := func(at position.Position) {
		t.Helper()
		w.onQueue(func(g *world.Game) {
			rv = g.TeleportThing(&g.PlayerByID(c.V.Self).Creature, nil, at, false, true)
		})
		if rv != enums.RET_NOERROR {
			t.Fatalf("setup teleport to %v failed: %v", at, rv)
		}
		w.settle()
	}
	w.advance(1000)
	w.sendAndObserveGameAction(c, func() error { return useEx(shovel, hole, sprite(468), itemStack(hole, 468)) },
		func(testclient.Event) bool { _, ok := c.V.FindItem(hole, sprite(469)); return ok })
	teleport(target)
	w.sendAndObserveGameAction(c, func() error { return c.Move(position.NORTH) }, func(testclient.Event) bool { return c.V.Pos == holeBelow })
	t.Log("Shovel opened the hole and stepping into it led downstairs")
	teleport(from)
	w.advance(1000)
	w.sendAndObserveGameAction(c, func() error { return useEx(rope, ropeSpot, sprite(384), itemStack(ropeSpot, 384)) },
		func(testclient.Event) bool { return c.V.Pos == ropeExit })
	t.Log("Rope pulled the player upstairs")
	teleport(from)
	swim := w.sendAndObserveGameAction(c, func() error { return c.Move(position.NORTH) },
		func(e testclient.Event) bool {
			return e.Op == 0x8E && e.ID == c.V.Self && e.Current != nil && e.Current.LookType == 267
		})
	if c.V.Pos != water {
		t.Fatalf("swimming ended at %v, want %v; %s", c.V.Pos, water, formatGameEventHistory(swim["Alice"]))
	}
	t.Log("Stepping into the water changed position and outfit through the script")

	// Reaching the foot of the stairs is setup; change floors using client steps.
	startStairs := gameTestPosition(102, 114, 7)
	teleport(startStairs)
	for _, step := range []struct {
		dir position.Direction
		to  position.Position
	}{{position.WEST, gameTestPosition(100, 114, 6)}, {position.EAST, startStairs}} {
		if err := c.Move(step.dir); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Wait(func(testclient.Event) bool { return c.V.Pos == step.to }, 4*time.Second); err != nil {
			t.Fatalf("stair step did not reach %v: %v; %s", step.to, err, formatGameEventHistory(c.Hist))
		}
	}
	t.Log("Client steps traversed the stairs in both directions")
	grate := gameTestPosition(94, 126, 7)
	grateDown := gameTestPosition(94, 126, 8)
	grateBack := gameTestPosition(94, 127, 7)
	teleport(grateBack)
	w.advance(1000)
	w.sendAndObserveGameAction(c, func() error { return c.UseAt(grate, sprite(430), 0) },
		func(testclient.Event) bool { return c.V.Pos == grateDown })
	w.advance(1000)
	w.sendAndObserveGameAction(c, func() error { return c.UseAt(grateDown, sprite(1386), 0) },
		func(testclient.Event) bool { return c.V.Pos == grateBack })
	t.Log("Using the sewer entrance and exit moved the player down and back up")

	teleport(from)
	right := int(world.SLOT_RIGHT)
	w.sendAndObserveGameAction(c, func() error { return c.Throw(testclient.InventoryPos(right), sprite(bow), 0, from, 1) },
		func(e testclient.Event) bool { return e.Op == 0x79 && e.Slot == right })
	w.sendAndObserveGameAction(c, func() error {
		slot := bagStack(torch)
		return c.Throw(testclient.ContainerPos(window, int(slot)), sprite(torch), slot, testclient.InventoryPos(right), 1)
	},
		// The torch is non-stackable and has no count byte.
		matchesInventorySlotItem(right, sprite(torch), 0))
	w.advance(1000)
	h := w.sendAndObserveGameAction(c, func() error { return c.UseItem(testclient.InventoryPos(right), sprite(torch), 0, 0) },
		matchesInventorySlotItem(right, sprite(lit), 0))
	requireGameEventSequence(t, "luz da tocha", h["Alice"], func(e testclient.Event) bool {
		return e.Op == 0x8D && e.ID == c.V.Self && e.Value > 0
	})
	t.Log("torch: transformation and observed light")

	w.advance(65000)
	w.onQueue(func(g *world.Game) { g.PlayerByID(c.V.Self).SetIdleTime(839500) })
	warning := matchesGameText(enums.MSG_STATUS_WARNING, "You have been idle for 14 minutes, you will be disconnected in one minute if you are still idle.")
	if _, err := c.Wait(warning, 4*time.Second); err != nil {
		t.Fatalf("idle: %v", err)
	}
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(c.V.Self)
		p.InventoryItem(world.SLOT_RIGHT).SetDuration(1000)
		p.SetIdleTime(900000)
	})
	if err := c.ExpectClosed(5 * time.Second); err != nil {
		t.Fatalf("idle did not disconnect: %v", err)
	}
	t.Log("idle: Notice and disconnection observed")
	c = w.login("Alice")
	if _, err := c.Wait(matchesInventorySlotItem(right, sprite(spent), 0), 5*time.Second); err != nil {
		t.Fatalf("relogin: persisted torch decay: %v; %s", err, formatGameEventHistory(c.Hist))
	}
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := c.ExpectClosed(5 * time.Second); err != nil {
		t.Fatalf("final logout: %v", err)
	}
	t.Log("relogin: map, torch decay, and logout observed")
}

func TestMonsterWithZeroExperienceOmitsExperienceText860(t *testing.T) {
	var winner, victim position.Position
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, config: "rateExperience = 0\ngainExperienceColor = 215\n", place: func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z) })
		if !ok {
			return nil
		}
		winner = gameTestPosition(x+1, y, z)
		victim = gameTestPosition(x+2, y, z)
		return []gameTestCharacter{{voc: 4, level: 20, pos: gameTestPosition(x, y, z)}}
	}})
	c := w.clients["Alice"]
	var a, b uint32
	w.onQueue(func(g *world.Game) {
		var ra, rb world.MonsterCreateResult
		a, ra = g.CreateMonster("Orc", winner, false, false)
		b, rb = g.CreateMonster("Rat", victim, false, false)
		if ra != world.MonsterPlaced || rb != world.MonsterPlaced {
			t.Errorf("placement: %v %v", ra, rb)
			return
		}
		g.CreatureByID(a).SetNoMove(true)
		g.CreatureByID(b).SetNoMove(true)
	})
	if t.Failed() {
		return
	}
	if _, err := c.Wait(func(testclient.Event) bool { return c.V.Creatures[a] != nil && c.V.Creatures[b] != nil }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(g *world.Game) {
		if !g.CombatHealth(a, b, -100, -100, world.CombatParams{Type: enums.COMBAT_PHYSICALDAMAGE, Aggressive: true}) {
			t.Error("blow refused")
		}
	})
	if _, err := c.Wait(func(e testclient.Event) bool {
		return e.Op == 0x84 && e.Pos == winner && e.Text == "0" && e.Color == 215
	}, 4*time.Second); err != nil {
		t.Fatalf("text from XP missing zero: %v; %s", err, formatGameEventHistory(c.Hist))
	}
}

// 8.60 duel outside PZ: spectators see the white skull before the hit; the victim
// sees the unarmed hit. 0xBE cancels combat and logout is refused in battle.
func TestTwoPlayersCompletePvPDuel860(t *testing.T) {
	env := newGameplayEnv(t, "loginProtectionPeriod = 0\nfistBaseAttack = 100\ncriticalHitChance = 0\nsquareColor = 0\n")
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedAlice(t, d)
	today := time.Now().Unix() / 86400
	if _, err := d.Exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (20, 'tester2', 'pw', 30, ?, 1)`, today); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
		looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
		VALUES (21, 'Bob', 0, 1, 20, 20, 4, 400, 400, 5000, 128, 1, 0, 0, 0, X'', 500, 1, 0, 50, 60, 2)`); err != nil {
		t.Fatal(err)
	}

	s, done := startRun(t, env)
	defer func() {
		s.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	}()

	// Find two empty, adjacent non-PZ tiles near town 1's temple on the queue.
	var a, b position.Position
	found := make(chan bool, 1)
	if !s.Queue.Post(func() {
		town := s.Game.Towns.ByID(1)
		if town == nil {
			found <- false
			return
		}
		bad := world.TILESTATE_PROTECTIONZONE | world.TILESTATE_OPTIONALZONE | world.TILESTATE_HARDCOREZONE |
			world.TILESTATE_BLOCKSOLID | world.TILESTATE_BLOCKPATH | world.TILESTATE_FLOORCHANGE |
			world.TILESTATE_TELEPORT | world.TILESTATE_MAGICFIELD | world.TILESTATE_HOUSE | world.TILESTATE_NOLOGOUT
		free := func(x, y, z int32) bool {
			tl := s.Game.Map.GetTile(x, y, z)
			return tl != nil && tl.Ground() != nil && tl.Flags()&bad == 0 && len(tl.Creatures()) == 0
		}
		tp := town.Position()
		for r := int32(1); r <= 30; r++ {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					x, y, z := int32(tp.X)+dx, int32(tp.Y)+dy, int32(tp.Z)
					if free(x, y, z) && free(x+1, y, z) {
						a = position.Position{X: uint16(x), Y: uint16(y), Z: uint16(z)}
						b = position.Position{X: uint16(x + 1), Y: uint16(y), Z: uint16(z)}
						found <- true
						return
					}
				}
			}
		}
		found <- false
	}) || !<-found {
		t.Fatal("without a pair of free tiles outside PZ near the temple")
	}
	for name, p := range map[string]position.Position{"Alice": a, "Bob": b} {
		if _, err := d.Exec(`UPDATE players SET posx=?, posy=?, posz=? WHERE name=?`, p.X, p.Y, p.Z, name); err != nil {
			t.Fatal(err)
		}
	}

	alice := dialAlice(t, s, env.ports[1])
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(env.ports[1]))
	bob, err := testclient.DialGame(addr, testclient.GameParams{
		Account: "tester2", Password: "pw", Character: "Bob", Timeout: 3 * time.Second,
		Items: func(cid uint16) testclient.ItemKind {
			it := s.Items.ByClientID(int32(cid))
			return testclient.ItemKind{
				HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
				Ground:   it.IsGroundTile(), OnTop: it.AlwaysOnTop,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bob.Close() })
	for _, c := range []*testclient.Game{alice, bob} {
		if _, err := c.WaitOp(0x64, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if alice.V.Pos != a || bob.V.Pos != b {
		t.Fatalf("positions: Alice %v (want %v), Bob %v (want %v)", alice.V.Pos, a, bob.V.Pos, b)
	}
	bobID := bob.V.Self
	if _, err := alice.Wait(func(e testclient.Event) bool { return alice.V.Creatures[bobID] != nil }, 3*time.Second); err != nil && alice.V.Creatures[bobID] == nil {
		t.Fatalf("Alice doesn't see Bob: %v", err)
	}
	for _, c := range []*testclient.Game{alice, bob} {
		if _, err := c.Drain(50 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}

	attack := func() {
		t.Helper()
		payload := make([]byte, 13)
		payload[0] = 0xA1
		binary.LittleEndian.PutUint32(payload[1:], bobID)
		if err := alice.Raw(payload...); err != nil {
			t.Fatal(err)
		}
	}
	// Default safe mode refuses with the original message and 0xA3.
	attack()
	if _, err := alice.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "Turn secure mode off")
	}, 3*time.Second); err != nil {
		t.Fatalf("Safe mode refusal: %v", err)
	}
	if _, err := alice.WaitOp(0xA3, 3*time.Second); err != nil {
		t.Fatalf("0xA3 after refusal: %v", err)
	}
	// Full attack, stand still, safe mode off (0x01 0x00 0x00).
	if err := alice.Raw(0xA0, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	startA, startB := len(alice.Hist), len(bob.Hist)
	attack()
	aliceID := alice.V.Self
	if _, err := bob.Wait(func(e testclient.Event) bool {
		return e.Op == 0x90 && e.ID == aliceID && e.Value == uint32(enums.SKULL_WHITE)
	}, 3*time.Second); err != nil {
		t.Fatalf("Bob did not see the white skull of Alice: %v", err)
	}
	// Every hit sends Bob 0x86 over Alice in squareColor, including blocked hits.
	if _, err := bob.Wait(func(e testclient.Event) bool { return e.Op == 0x86 && e.ID == aliceID && e.Color == 0 }, 6*time.Second); err != nil {
		t.Fatalf("0x86 on the attacker: %v", err)
	}
	// Within five hits, the first damage produces Bob's loss and Alice's "You deal" with the same amount.
	lose := func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.HasPrefix(e.Text, "You lose ") && strings.HasSuffix(e.Text, " due to an attack by Alice.")
	}
	ev, err := bob.Wait(lose, 11*time.Second)
	if err != nil {
		t.Fatalf("No blow with damage: %v", err)
	}
	var n int
	if _, err := fmt.Sscanf(ev.Text, "You lose %d", &n); err != nil || n <= 0 {
		t.Fatalf("loss text %q: %v", ev.Text, err)
	}
	// On the first damaging hit, the last 0xA0 before the text already shows HP 400-n.
	statsHP := -1
	for _, e := range bob.Hist[startB:] {
		if e.Op == 0xA0 {
			statsHP = int(e.Stats.Health)
		}
		if lose(e) {
			break
		}
	}
	if statsHP != 400-n {
		t.Fatalf("HP of Bob in the stats before the text: %d, want %d", statsHP, 400-n)
	}
	deal := fmt.Sprintf("You deal %d damage to Bob.", n)
	if _, err := alice.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && e.Text == deal }, 3*time.Second); err != nil {
		t.Fatalf("Alice without %q: %v", deal, err)
	}
	hit := func(e testclient.Event) bool { return e.Op == 0x86 && e.ID == aliceID }
	skullAt, hitAt := -1, -1
	for i, e := range bob.Hist[startB:] {
		if skullAt < 0 && e.Op == 0x90 && e.ID == aliceID {
			skullAt = i
		}
		if hitAt < 0 && hit(e) {
			hitAt = i
		}
	}
	if skullAt < 0 || hitAt < skullAt {
		t.Fatalf("skull (%d) after the first blow (%d)", skullAt, hitAt)
	}
	selfSkull := func(e testclient.Event) bool {
		return e.Op == 0x90 && e.ID == aliceID && e.Value == uint32(enums.SKULL_WHITE)
	}
	seen := false
	for _, e := range alice.Hist[startA:] {
		seen = seen || selfSkull(e)
	}
	if !seen {
		if _, err := alice.Wait(selfSkull, 3*time.Second); err != nil {
			t.Fatalf("Alice did not see his own white skull: %v", err)
		}
	}
	if _, err := alice.Drain(50 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, e := range alice.Hist[startA:] {
		if e.Op == 0xA3 {
			t.Fatal("Accepted attack received 0xA3")
		}
	}

	// 0xBE cancellation sends 0xA3 and stops subsequent hits.
	if err := alice.CancelMove(); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.WaitOp(0xA3, 3*time.Second); err != nil {
		t.Fatalf("0xA3 of cancellation: %v", err)
	}
	if _, err := bob.Drain(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	after := len(bob.Hist)
	if _, err := bob.Drain(2500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, e := range bob.Hist[after:] {
		if e.Op == 0xB4 && strings.Contains(e.Text, "due to an attack by Alice") {
			t.Fatalf("coup after cancellation: %q", e.Text)
		}
	}

	// Combat logout outside PZ is refused with the original message.
	if err := alice.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "You may not logout during or immediately after a fight!")
	}, 3*time.Second); err != nil {
		t.Fatalf("logout in combat: %v", err)
	}
}
