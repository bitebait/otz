// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func TestMonsterChoosesReachableTarget860(t *testing.T) {
	var ratAt, bobAt position.Position
	place := func(s *Server) []gameTestCharacter {
		clean := unoccupiedCombatTile(s)
		x, y, z, ok := findCombatFixtureTile(s, func(x, y, z int32) bool {
			for _, dx := range []int32{0, 1, 2, 4} {
				if !clean(x+dx, y, z) {
					return false
				}
			}
			for dx := int32(3); dx <= 5; dx++ {
				for dy := int32(-1); dy <= 1; dy++ {
					tile := s.Game.Map.GetTile(x+dx, y+dy, z)
					if tile == nil || tile.Ground() == nil {
						return false
					}
				}
			}
			return true
		})
		if !ok {
			return nil
		}
		ratAt = gameTestPosition(x, y, z)
		bobAt = gameTestPosition(x+4, y, z)
		return []gameTestCharacter{{voc: 1, level: 10, mana: 50, pos: gameTestPosition(x+2, y, z)}, {id: 21, name: "Bob", voc: 1, level: 10, mana: 50, pos: bobAt}}
	}
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, place: place, config: "rateMonsterAttack = 1\n"})
	a, b := w.clients["Alice"], w.clients["Bob"]
	var initialBob int32
	var setup bool
	w.onQueue(func(g *world.Game) {
		g.MonsterRandom = func(lo, hi int32) int32 { return lo }
		g.CombatRandom = func(lo, hi int32, d tools.Distribution) int32 {
			if lo == 0 && hi == -10 {
				return -10
			}
			return lo
		}
		bob := g.PlayerByID(b.V.Self)
		initialBob = bob.Health()
		for dx := int32(-1); dx <= 1; dx++ {
			for dy := int32(-1); dy <= 1; dy++ {
				if dx == 0 && dy == 0 {
					continue
				}
				item := g.CreateItem(1025, 1)
				if item == nil || !item.HasProperty(world.IMMOVABLEBLOCKSOLID) {
					return
				}
				g.Map.TileAt(gameTestPosition(int32(bobAt.X)+dx, int32(bobAt.Y)+dy, int32(bobAt.Z))).InternalAddItem(item)
			}
		}
		uid, result := g.CreateMonster("Rat", ratAt, false, false)
		rat := g.CreatureByID(uid)
		if result == world.MonsterPlaced && rat != nil {
			setup = g.ChallengeCreature(&bob.Creature, rat)
		}
	})
	if !setup {
		t.Fatal("fixture: wall, mouse or challenge failed")
	}
	initial := int32(400)
	if _, err := a.Wait(func(e testclient.Event) bool {
		return e.Op == 0xA0 && e.Stats != nil && int32(e.Stats.Health) < initial
	}, 6*time.Second); err != nil {
		t.Fatalf("rat did not attack Alice reachable: %v; %s", err, formatGameEventHistory(a.Hist))
	}
	w.onQueue(func(g *world.Game) {
		if hp := g.PlayerByID(b.V.Self).Health(); hp != initialBob {
			t.Errorf("Bob fence lost HP: %d→%d", initialBob, hp)
		}
	})
}

func TestMonsterPathRespectsSearchDistanceLimit860(t *testing.T) {
	for _, h := range []int32{12, 13} {
		t.Run(fmt.Sprint(h), func(t *testing.T) {
			start := gameTestPosition(282, 123, 7)
			alice := gameTestPosition(286, 123, 7)
			w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"Alice"}, config: "randomizeTiles = false\n", place: func(s *Server) []gameTestCharacter {
				return []gameTestCharacter{{voc: 1, level: 20, mana: 100, pos: alice}}
			}})
			a := w.clients["Alice"]
			var uid uint32
			var setup bool
			w.onQueue(func(g *world.Game) {
				allowed := make(map[position.Position]bool)
				for y := int32(0); y <= h; y++ {
					allowed[gameTestPosition(282, 123+y, 7)] = true
					allowed[gameTestPosition(286, 123+y, 7)] = true
				}
				for x := int32(282); x <= 286; x++ {
					allowed[gameTestPosition(x, 123+h, 7)] = true
				}
				fences := make(map[position.Position]bool)
				for p := range allowed {
					for dx := int32(-1); dx <= 1; dx++ {
						for dy := int32(-1); dy <= 1; dy++ {
							q := gameTestPosition(int32(p.X)+dx, int32(p.Y)+dy, 7)
							if !allowed[q] {
								fences[q] = true
							}
						}
					}
				}
				for p := range fences {
					tile := g.Map.TileAt(p)
					item := g.CreateItem(1546, 1)
					if tile == nil || tile.Ground() == nil || item == nil || !item.HasProperty(world.IMMOVABLEBLOCKSOLID) {
						return
					}
					tile.InternalAddItem(item)
				}
				g.MonsterRandom = func(lo, hi int32) int32 { return lo }
				var result world.MonsterCreateResult
				uid, result = g.CreateMonster("Rat", start, false, false)
				if result != world.MonsterPlaced {
					return
				}
				rat := g.CreatureByID(uid)
				rat.SetNoMove(true)
				setup = g.ChallengeCreature(&g.PlayerByID(a.V.Self).Creature, rat)
			})
			if !setup {
				t.Fatal("fixture corridor or challenge failed")
			}
			if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Creatures[uid] != nil }, 4*time.Second); err != nil {
				t.Fatal(err)
			}
			next := gameTestPosition(282, 124, 7)
			_, err := a.Wait(func(e testclient.Event) bool { return e.Op == 0x6D && e.Old == start && e.Pos == next }, 5*time.Second)
			if h == 12 && err != nil {
				t.Fatalf("12-step route: %v; %s", err, formatGameEventHistory(a.Hist))
			}
			if h == 13 {
				if err == nil {
					t.Fatal("13-step route caused movement")
				}
				var ne net.Error
				if !(errors.As(err, &ne) && ne.Timeout()) && !strings.Contains(err.Error(), "expected event did not arrive") {
					t.Fatalf("unexpected error in waiting: %v", err)
				}
				w.onQueue(func(g *world.Game) {
					if got := g.CreatureByID(uid).Position(); got != start {
						t.Errorf("position after think: %v", got)
					}
				})
			}
		})
	}
}
