// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Synthetic probe: a five-byte 0xA1 with just the ID.
func TestGodBowAttackConsumesArrowAndClearsTarget860(t *testing.T) {
	for _, tc := range []struct {
		name       string
		distance   int32
		vocation   int
		equipment  [][3]int
		roll       combatRollKey
		projectile bool
	}{
		{"sword", 1, 4, [][3]int{{int(world.SLOT_RIGHT), 2376, 1}}, combatRollKey{0, 22, tools.DistroNormal}, false},
		{"bow", 2, 3, [][3]int{{int(world.SLOT_RIGHT), 2456, 1}, {int(world.SLOT_AMMO), 2544, 5}}, combatRollKey{4, 36, tools.DistroNormal}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ratPos position.Position
			w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"God Teste"}, want: map[combatRollKey]int32{tc.roll: 10},
				place: func(s *Server) []gameTestCharacter {
					clean := unoccupiedCombatTile(s)
					x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
						for d := int32(0); d <= tc.distance; d++ {
							if !clean(x+d, y, z) {
								return false
							}
						}
						return true
					})
					if !ok {
						return nil
					}
					ratPos = gameTestPosition(x+tc.distance, y, z)
					return []gameTestCharacter{{voc: tc.vocation, level: 20, mana: 50, pos: gameTestPosition(x, y, z), items: tc.equipment}}
				},
				seed: func(t *testing.T, d *sql.DB) {
					execFixtureSQL(t, d, `UPDATE players SET name='God Teste',group_id=6 WHERE id=11`)
				},
			})
			client := w.clients["God Teste"]
			var uid uint32
			w.onQueue(func(g *world.Game) {
				var result world.MonsterCreateResult
				uid, result = g.CreateMonster("Rat", ratPos, false, false)
				if result != world.MonsterPlaced {
					t.Errorf("Rat: %v", result)
					return
				}
				rat := g.CreatureByID(uid)
				if rat == nil || rat.Health() != 20 {
					t.Errorf("Rat absent or HP initial other than 20")
					return
				}
				rat.SetNoMove(true)
				g.MonsterRandom = func(lo, hi int32) int32 { return lo }
			})
			if t.Failed() {
				return
			}
			if _, err := client.Wait(func(e testclient.Event) bool { return client.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
				t.Fatalf("Rat not seen: %v", err)
			}
			if err := client.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			attack := binary.LittleEndian.AppendUint32([]byte{0xA1}, uid)
			if err := client.Raw(attack...); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Wait(func(e testclient.Event) bool { return e.Op == 0x8C && e.ID == uid && e.Value < 100 }, 8*time.Second); err != nil {
				t.Fatalf("0xA1 synthetic (%d bytes), undamaged: %v; events %s", len(attack), err, formatGameEventHistory(client.Hist))
			}
			if tc.projectile {
				if _, err := client.Wait(func(e testclient.Event) bool { return e.Op == 0x85 && e.Pos == ratPos }, 4*time.Second); err != nil {
					t.Fatalf("No projectile: %v", err)
				}
				if _, err := client.Wait(func(e testclient.Event) bool {
					return e.Op == 0x78 && e.Slot == int(world.SLOT_AMMO) && e.Item != nil && e.Item.Count == 4
				}, 4*time.Second); err != nil {
					t.Fatalf("Arrow consumption failed: %v", err)
				}
			}
			cancel := binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)
			if err := client.Raw(cancel...); err != nil {
				t.Fatal(err)
			}
			if _, err := client.WaitOp(0xA3, 4*time.Second); err != nil {
				t.Fatalf("Unconfirmed target cancellation: %v", err)
			}
			t.Logf("0xA1 synthetic: selection=%d bytes cancellation=%d bytes", len(attack), len(cancel))
		})
	}
}

func TestLookDescribesContainerAndHotkeyItems860(t *testing.T) {
	alice := levelEightKnight
	alice.items = [][3]int{{int(world.SLOT_BACKPACK), 1988, 1}}
	w := startObservedGame(t, observedGameConfig{place: placeObservedGameCharacters(alice, levelEightKnight, nil, nil), seed: func(t *testing.T, d *sql.DB) {
		execFixtureSQL(t, d, `INSERT INTO player_items (player_id,sid,pid,itemtype,count,attributes) VALUES (11,300,101,2544,10,X'')`)
	}})
	a := w.clients["Alice"]
	bag := gameTestItemSprite(w.gameSessionFixture, 1988)
	w.sendAndObserveGameAction(a, func() error { return a.UseItem(testclient.InventoryPos(3), bag, 0, 3) }, matchesGameOpcode(0x6E))
	arrow := gameTestItemSprite(w.gameSessionFixture, 2544)
	want := func(e testclient.Event) bool {
		return strings.Contains(strings.ToLower(e.Text), "arrow") && strings.Contains(e.Text, "You see")
	}
	w.sendAndObserveGameAction(a, func() error { return a.Look(testclient.ContainerPos(3, 0), arrow, 0) }, want)
	w.sendAndObserveGameAction(a, func() error { return a.Look(testclient.HotkeyPos, arrow, 0) }, want)
}

func TestPongKeepsSessionAliveAndPvEDelaysLogout860(t *testing.T) {
	var ratPos position.Position
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"Bob"}, config: "pzLocked = 70000\n", place: func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) && clean(x+2, y, z) && clean(x+5, y, z) })
		if !ok {
			return nil
		}
		ratPos = gameTestPosition(x+2, y, z)
		return []gameTestCharacter{{voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y, z)}, {id: 21, name: "Bob", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x+5, y, z)}}
	}})
	b := w.clients["Bob"]
	var account string
	if err := w.db.QueryRow(`SELECT a.name FROM accounts a JOIN players p ON p.account_id=a.id WHERE p.name='Alice'`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	a, err := testclient.DialGame(net.JoinHostPort("127.0.0.1", fmt.Sprint(w.port)), testclient.GameParams{Account: account, Password: "pw", Character: "Alice", Timeout: 3 * time.Second, NoPong: true, Items: func(cid uint16) testclient.ItemKind {
		it := w.s.Items.ByClientID(int32(cid))
		return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if _, err := a.WaitOp(0x64, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(func(e testclient.Event) bool { return b.V.Creatures[a.V.Self] != nil }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	var rat uint32
	w.onQueue(func(g *world.Game) {
		var r world.MonsterCreateResult
		rat, r = g.CreateMonster("Rat", ratPos, false, false)
		if r != world.MonsterPlaced {
			t.Errorf("Rat: %v", r)
			return
		}
		g.CreatureByID(rat).SetNoMove(true)
	})
	if t.Failed() {
		return
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Creatures[rat] != nil }, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.Attack(rat); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xA2 && a.V.Icons&uint16(enums.ICON_SWORDS) != 0 }, 4*time.Second); err != nil {
		t.Fatalf("no fighting icon: %v", err)
	}
	if err := a.Attack(0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitOp(0xA3, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(a.V.Self)
		if p.IsPzLocked() || !p.HasCondition(uint32(enums.ConditionInFight), 0) {
			t.Error("PvE did not start a fight without pzLock")
		}
		if rat := g.CreatureByID(rat); rat == nil || !g.RemoveCreature(rat) {
			t.Error("fixing mouse removal failed")
		}
	})
	if err := a.Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xB4 && strings.Contains(e.Text, "You may not logout during or immediately after a fight")
	}, 4*time.Second); err != nil {
		t.Fatalf("logout during fight: %v", err)
	}
	w.offset.Add(60010)
	w.onQueue(func(g *world.Game) { g.PlayerReceivePing(b.V.Self) })
	if _, err := a.WaitOp(0x1E, 4*time.Second); err != nil {
		t.Fatalf("expired ping: %v", err)
	}
	if _, err := a.Drain(800 * time.Millisecond); err != nil {
		t.Fatalf("connection dropped during combat: %v", err)
	}
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(a.V.Self)
		if p == nil || p.IsPzLocked() || !p.HasCondition(uint32(enums.ConditionInFight), 0) {
			t.Error("player left before winning PvE")
		}
	})
	w.offset.Add(11000)
	w.onQueue(func(g *world.Game) { g.PlayerReceivePing(b.V.Self) })
	if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0x6C && e.ID == a.V.Self }, 6*time.Second); err != nil {
		w.onQueue(func(g *world.Game) {
			p := g.PlayerByID(a.V.Self)
			if p == nil {
				t.Log("Alice removed from World")
			} else {
				t.Logf("Alice still in World: pz=%v infight=%v", p.IsPzLocked(), p.HasCondition(uint32(enums.ConditionInFight), 0))
			}
		})
		t.Fatalf("observer did not see removal: %v; %s", err, formatGameEventHistory(b.Hist))
	}
	if err := a.ExpectClosed(5 * time.Second); err != nil {
		t.Fatalf("EOF after combat: %v", err)
	}
	if err := b.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := b.ExpectClosed(5 * time.Second); err != nil {
		t.Fatalf("volunteer logout out of combat: %v", err)
	}
	delete(w.clients, "Bob")
}

func TestNativeArrowsConsumeOneRoundAndClearTarget860(t *testing.T) {
	for _, id := range []int{7838, 7839, 7840, 7850, 7365, 7363, 2547, 6529} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			var ratPos position.Position
			launcher := 2456
			if id == 7363 || id == 2547 || id == 6529 {
				launcher = 2455
			}
			w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"Alice"}, want: map[combatRollKey]int32{{1, 100, tools.DistroUniform}: 1}, place: func(s *Server) []gameTestCharacter {
				clean := unoccupiedCombatTile(s)
				x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z) })
				if !ok {
					return nil
				}
				ratPos = gameTestPosition(x+2, y, z)
				return []gameTestCharacter{{voc: 3, level: 70, mana: 100, pos: gameTestPosition(x, y, z), items: [][3]int{{int(world.SLOT_RIGHT), launcher, 1}, {int(world.SLOT_AMMO), id, 5}}}}
			}})
			a := w.clients["Alice"]
			var uid uint32
			w.onQueue(func(g *world.Game) {
				var res world.MonsterCreateResult
				uid, res = g.CreateMonster("Rat", ratPos, false, false)
				if res != world.MonsterPlaced {
					t.Errorf("Rat: %v", res)
					return
				}
				g.CreatureByID(uid).SetNoMove(true)
				g.MonsterRandom = func(lo, hi int32) int32 { return lo }
			})
			if t.Failed() {
				return
			}
			if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
				t.Fatal(err)
			}
			if err := a.Raw(0xA0, 1, 0, 0); err != nil {
				t.Fatal(err)
			}
			if err := a.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, uid)...); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Wait(func(e testclient.Event) bool {
				return e.Op == 0x78 && e.Slot == int(world.SLOT_AMMO) && e.Item != nil && e.Item.Count == 4
			}, 6*time.Second); err != nil {
				t.Fatalf("consumption %d: %v; %s", id, err, formatGameEventHistory(a.Hist))
			}
			if err := a.Raw(binary.LittleEndian.AppendUint32([]byte{0xA1}, 0)...); err != nil {
				t.Fatal(err)
			}
			if _, err := a.WaitOp(0xA3, 4*time.Second); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPartyCombatAppliesSkullProtectionAndFragRules860(t *testing.T) {
	for _, partner := range []bool{true, false} {
		t.Run(fmt.Sprintf("partner=%v", partner), func(t *testing.T) {
			w, dice := startObservedDuel(t, "useFragHandler = true\n", nil, nil, map[combatRollKey][]int32{
				{1, 100, tools.DistroUniform}: {100}, {0, 22, tools.DistroNormal}: {20}, {0, 100, tools.DistroUniform}: {100},
			})
			a, b := w.clients["Alice"], w.clients["Bob"]
			if partner {
				if err := a.InviteParty(b.V.Self); err != nil {
					t.Fatal(err)
				}
				if _, err := b.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && strings.Contains(e.Text, "has invited you") }, 4*time.Second); err != nil {
					t.Fatal(err)
				}
				if err := b.JoinParty(a.V.Self); err != nil {
					t.Fatal(err)
				}
				if _, err := a.Wait(func(e testclient.Event) bool {
					return e.Op == 0x90 && e.ID == b.V.Self && e.Value == uint32(enums.SKULL_GREEN)
				}, 4*time.Second); err != nil {
					t.Fatalf("Green skull: %v", err)
				}
			} else {
				if err := a.Attack(b.V.Self); err != nil {
					t.Fatal(err)
				}
				if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0xB4 && strings.Contains(e.Text, "Turn secure mode off") }, 4*time.Second); err != nil {
					t.Fatalf("Safe mode refusal: %v", err)
				}
				if err := a.Raw(0xA0, 1, 0, 0); err != nil {
					t.Fatal(err)
				}
			}
			dice.mu.Lock()
			dice.armed = true
			dice.mu.Unlock()
			if err := a.Attack(b.V.Self); err != nil {
				t.Fatal(err)
			}
			if _, err := b.WaitOp(0x28, 8*time.Second); err != nil {
				t.Fatalf("death: %v; %s", err, formatGameEventHistory(b.Hist))
			}
			white := false
			for _, e := range b.Hist {
				if e.Op == 0x90 && e.ID == a.V.Self && e.Value == uint32(enums.SKULL_WHITE) {
					white = true
				}
			}
			if white == partner {
				t.Errorf("White skull on the wire=%v partner=%v", white, partner)
			}
			var pz bool
			w.onQueue(func(g *world.Game) { pz = g.PlayerByID(a.V.Self).IsPzLocked() })
			if pz == partner {
				t.Errorf("pzLocked=%v partner=%v", pz, partner)
			}
			if err := b.Raw(0x14); err != nil {
				t.Fatal(err)
			}
			if err := b.ExpectClosed(5 * time.Second); err != nil {
				t.Fatal(err)
			}
			delete(w.clients, "Bob")
			var unjust int
			if err := w.db.QueryRow(`SELECT k.unjustified FROM killers k JOIN player_deaths d ON d.id=k.death_id WHERE d.player_id=21 AND k.final_hit=1`).Scan(&unjust); err != nil {
				t.Fatal(err)
			}
			want := 1
			if partner {
				want = 0
			}
			if unjust != want {
				t.Fatalf("Frag unjustified=%d, want %d", unjust, want)
			}
		})
	}
}

func TestHuntingRewardsExcludeSummonsAndUnarmedSkillGain860(t *testing.T) {
	var ratAt position.Position
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, manualTime: true, config: "huntingDuration = 1200\nrateStaminaLoss = 2\nrateExperience = 1\nrateStaminaAboveNormal = 1\nexperienceStages = false\n", place: func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool { return clean(x, y, z) && clean(x+1, y, z) && clean(x+2, y, z) })
		if !ok {
			return nil
		}
		ratAt = gameTestPosition(x+2, y, z)
		return []gameTestCharacter{{voc: 4, level: 20, mana: 50, pos: gameTestPosition(x, y, z)}, {id: 21, name: "Bob", voc: 4, level: 20, mana: 50, pos: gameTestPosition(x+1, y, z)}}
	}})
	a, b := w.clients["Alice"], w.clients["Bob"]
	var xp, stamina uint64
	var skillLevel, skillTries int32
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByID(a.V.Self)
		p.SetStaminaMinutes(2400)
		xp, stamina = p.Experience(), p.Stamina()
		skillLevel, skillTries = p.Skill(enums.SKILL_SWORD, world.SKILL_LEVEL), p.Skill(enums.SKILL_SWORD, world.SKILL_TRIES)
	})
	for _, summoned := range []bool{true, false} {
		var uid uint32
		w.onQueue(func(g *world.Game) {
			if summoned {
				master := g.PlayerByID(b.V.Self)
				if rv := g.PlaceSummon(&master.Creature, "Rat"); rv != enums.RET_NOERROR {
					t.Errorf("Invocation: %v", rv)
					return
				}
				ss := master.Summons()
				if len(ss) != 1 {
					t.Errorf("Invocations: %d", len(ss))
					return
				}
				uid = ss[0].ID()
			} else {
				var rv world.MonsterCreateResult
				uid, rv = g.CreateMonster("Rat", ratAt, false, false)
				if rv != world.MonsterPlaced {
					t.Errorf("wild rat: %v", rv)
					return
				}
			}
			g.CreatureByID(uid).SetNoMove(true)
		})
		if t.Failed() {
			return
		}
		if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
			t.Fatalf("visible rat: %v", err)
		}
		w.onQueue(func(g *world.Game) {
			if !g.CombatHealth(a.V.Self, uid, -20, -20, world.CombatParams{Type: enums.COMBAT_PHYSICALDAMAGE, Aggressive: true}) {
				t.Error("fixture damage refused")
			}
		})
		// The kill schedules the death and the hunting tick on the fixture clock.
		w.advance(2000)
		if _, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x6C && e.ID == uid }, 5*time.Second); err != nil {
			t.Fatalf("removal of the monster on the wire: %v", err)
		}
		if _, err := a.Drain(100 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		w.onQueue(func(g *world.Game) {
			p := g.PlayerByID(a.V.Self)
			if summoned && (p.Experience() != xp || p.Stamina() != stamina) {
				t.Errorf("Invocation XP=%d stamina=%d", p.Experience()-xp, p.Stamina())
			}
			if !summoned && (p.Experience() != xp+5 || p.Stamina() >= stamina) {
				t.Errorf("wild creature XP=%d stamina=%d initial=%d", p.Experience()-xp, p.Stamina(), stamina)
			}
			if p.Skill(enums.SKILL_SWORD, world.SKILL_LEVEL) != skillLevel || p.Skill(enums.SKILL_SWORD, world.SKILL_TRIES) != skillTries {
				t.Error("skill changed without using a weapon")
			}
		})
		if !summoned {
			found := false
			for _, e := range a.Hist {
				if e.Op == 0xA0 && e.Stats != nil && e.Stats.Experience == uint32(xp+5) {
					found = true
				}
			}
			if !found {
				t.Errorf("XP wild mouse didn't show up on the wire")
			}
		}
	}
}

// The client starts following a target five tiles away and requests a stop before the first step runs.
// Canceling a pending follow path lets its next scheduled step complete, then clears the path and reports the final facing to the client.
func TestCancelFollowStopsMovementAndSendsCancelWalk860(t *testing.T) {
	var start, ratPos position.Position
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"Alice"},
		place: func(s *Server) []gameTestCharacter {
			clean := unoccupiedCombatTile(s)
			x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
				for d := int32(0); d <= 6; d++ {
					if !clean(x+d, y, z) {
						return false
					}
				}
				return true
			})
			if !ok {
				return nil
			}
			start, ratPos = gameTestPosition(x, y, z), gameTestPosition(x+5, y, z)
			return []gameTestCharacter{{voc: 4, level: 20, mana: 50, pos: start}}
		},
	})
	client := w.clients["Alice"]
	var uid uint32
	w.onQueue(func(g *world.Game) {
		var result world.MonsterCreateResult
		uid, result = g.CreateMonster("Rat", ratPos, false, false)
		if result != world.MonsterPlaced {
			t.Errorf("Rat: %v", result)
			return
		}
		if rat := g.CreatureByID(uid); rat != nil {
			rat.SetNoMove(true)
		}
	})
	if t.Failed() {
		return
	}
	if _, err := client.Wait(func(e testclient.Event) bool { return client.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
		t.Fatalf("Rat not seen: %v", err)
	}
	mark := len(client.Hist)
	if err := client.Follow(uid); err != nil {
		t.Fatal(err)
	}
	if err := client.CancelMove(); err != nil {
		t.Fatal(err)
	}
	ev, err := client.Wait(func(e testclient.Event) bool { return e.Op == 0xB5 }, 6*time.Second)
	if err != nil {
		t.Fatalf("missing 0xB5 cancellation packet: %v; events %s", err, formatGameEventHistory(client.Hist[mark:]))
	}
	if ev.Dir != 1 {
		t.Errorf("0xB5 eastbound (1): %d", ev.Dir)
	}
	// Drain until quiet to check for no further steps or 0xB5.
	if _, err := client.Drain(1500 * time.Millisecond); err != nil {
		t.Fatalf("socket drain: %v", err)
	}
	b5 := 0
	for _, e := range client.Hist[mark:] {
		if e.Op == 0xB5 {
			b5++
		}
	}
	if b5 != 1 {
		t.Errorf("a single 0xB5: %d; events %s", b5, formatGameEventHistory(client.Hist[mark:]))
	}
	want := position.Position{X: start.X + 1, Y: start.Y, Z: start.Z}
	if client.V.Pos != want {
		t.Errorf("in client, exactly one step: from %v to %v, expected %v; events %s", start, client.V.Pos, want, formatGameEventHistory(client.Hist[mark:]))
	}
	var server position.Position
	w.onQueue(func(g *world.Game) {
		p := g.PlayerByName("Alice")
		if p == nil {
			t.Error("Alice is not on the server")
			return
		}
		server = p.Position()
	})
	if server != want {
		t.Errorf("on the server, exactly one step: %v, expected %v", server, want)
	}
}

// Send the updated party shield before the skull when refreshing both icons for a visible creature.
func TestPartyIconUpdateOrder860(t *testing.T) {
	var distant position.Position
	place := placeObservedGameCharacters(levelEightKnight, levelEightKnight, [][2]int32{{1, 0}, {11, 0}}, func(_ *Server, x, y, z int32) {
		distant = gameTestPosition(x+11, y, z)
	})
	w := startObservedGame(t, observedGameConfig{
		config:          "enableCast=true\n",
		noAmbientSpawns: true,
		place: func(s *Server) []gameTestCharacter {
			players := place(s)
			if players == nil {
				return nil
			}
			pos := players[0].pos
			carol := levelEightKnight
			carol.id, carol.name, carol.pos = 22, "Carol", gameTestPosition(int32(pos.X)+1, int32(pos.Y), int32(pos.Z))
			return append(players, carol)
		},
	})
	owners := [...]string{"Alice", "Bob", "Carol"}
	w.onQueue(func(g *world.Game) {
		for _, name := range owners {
			g.PlayerByName(name).SetCasting(true)
		}
	})

	const timeout = 3 * time.Second
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.port))
	type peer struct {
		name   string
		owner  string
		client *testclient.Game
	}
	var peers []peer
	for _, name := range owners {
		owner := w.clients[name]
		viewer, err := testclient.DialGame(addr, testclient.GameParams{
			Character: name, Timeout: timeout,
			Items: func(cid uint16) testclient.ItemKind {
				it := w.s.Items.ByClientID(int32(cid))
				return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
			},
		})
		if err != nil {
			t.Fatalf("login to %s's cast: %v", name, err)
		}
		t.Cleanup(func() { _ = viewer.Close() })
		if _, err := viewer.WaitOp(0x64, timeout); err != nil || viewer.V.Self != owner.V.Self {
			t.Fatalf("cast map of %s: id %d, expected %d, error %v", name, viewer.V.Self, owner.V.Self, err)
		}
		peers = append(peers, peer{name, name, owner}, peer{name + "/viewer", name, viewer})
	}
	alice, bob := w.clients["Alice"], w.clients["Bob"]
	aliceID, bobID := alice.V.Self, bob.V.Self

	const channelList, shieldOp, skullOp = 0xAB, 0x91, 0x90
	barrier := func(stage string, p peer) {
		t.Helper()
		if err := p.client.RequestChannels(); err != nil {
			t.Fatalf("%s/%s: request from channel list: %v", stage, p.name, err)
		}
		if _, err := p.client.WaitOp(channelList, timeout); err != nil {
			t.Fatalf("%s/%s: channel list: %v", stage, p.name, err)
		}
	}
	for _, p := range peers {
		barrier("entry", p)
		if p.client.V.CreaturePos[aliceID] != alice.V.Pos || p.client.V.CreaturePos[bobID] != bob.V.Pos {
			t.Fatalf("%s should see Alice and Bob before the action", p.name)
		}
	}

	type icon struct {
		op    byte
		value uint32
	}
	check := func(stage string, actor *testclient.Game, act func() error, visible bool, aliceShield, bobShield enums.PartyShields, skull enums.Skulls) {
		t.Helper()
		marks := make([]int, len(peers))
		for i, p := range peers {
			marks[i] = len(p.client.Hist)
		}
		if err := act(); err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		// The actor's socket reply confirms the action ran before the other barriers.
		for _, p := range peers {
			if p.client == actor {
				barrier(stage, p)
				break
			}
		}
		for i, p := range peers {
			if p.client != actor {
				barrier(stage, p)
			}
			var target uint32
			var want []icon
			switch p.owner {
			case "Alice":
				target = bobID
				if visible {
					want = []icon{{shieldOp, uint32(aliceShield)}, {skullOp, uint32(skull)}}
				}
			case "Bob":
				target = aliceID
				if visible {
					want = []icon{{shieldOp, uint32(bobShield)}, {skullOp, uint32(skull)}}
				}
			}
			var got []icon
			for _, e := range p.client.Hist[marks[i]:] {
				if e.Op == channelList {
					break
				}
				// Carol and her viewer see both players without taking part in the party update.
				if (e.Op == shieldOp || e.Op == skullOp) && (target == 0 || e.ID == target) {
					got = append(got, icon{e.Op, e.Value})
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s/%s: Target icons %d = %x, expected %x", stage, p.name, target, got, want)
			}
		}
	}

	invite := func() error { return alice.InviteParty(bobID) }
	check("convite", alice, invite, true, enums.SHIELD_WHITEBLUE, enums.SHIELD_WHITEYELLOW, enums.SKULL_NONE)
	check("ingresso", bob, func() error { return bob.JoinParty(aliceID) }, true, enums.SHIELD_BLUE, enums.SHIELD_YELLOW, enums.SKULL_GREEN)

	w.onQueue(func(g *world.Game) {
		g.PlayerLeaveParty(bobID)
		a, b := g.PlayerByID(aliceID), g.PlayerByID(bobID)
		if ret := g.TeleportThing(&b.Creature, nil, distant, false, false); ret != enums.RET_NOERROR {
			t.Errorf("Teleport of Bob: %v", ret)
		}
		if a.CanSee(b.Position()) || b.CanSee(a.Position()) {
			t.Error("Alice and Bob must be out of each other's sight")
		}
		if a.PartyLeader() != nil || b.PartyLeader() != nil {
			t.Error("the previous party must be undone")
		}
	})
	for _, p := range peers {
		barrier("fim da party e teleporte", p)
	}
	check("invitation out of sight", alice, invite, false, enums.SHIELD_NONE, enums.SHIELD_NONE, enums.SKULL_NONE)
	w.onQueue(func(g *world.Game) {
		a, b := g.PlayerByID(aliceID), g.PlayerByID(bobID)
		// 0xA3 drops the invite when the target is outside the viewport.
		if a.PartyLeader() != nil || b.PartyLeader() != nil ||
			a.PartyShield(&b.Creature) != enums.SHIELD_NONE || b.PartyShield(&a.Creature) != enums.SHIELD_NONE {
			t.Error("invitation out of sight should be refused and maintain SHIELD_NONE")
		}
	})
}
