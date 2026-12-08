// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

func TestTransformedGroundControlsFloorChange860(t *testing.T) {
	west := gameTestPosition(82, 124, 7)
	upper := gameTestPosition(83, 124, 7)
	lower := gameTestPosition(83, 124, 8)
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"Alice"}, config: "randomizeTiles = false\n", place: func(s *Server) []gameTestCharacter {
		tile := s.Game.Map.TileAt(upper)
		if tile == nil || tile.Ground() == nil || s.Game.Map.TileAt(lower) == nil {
			return nil
		}
		if s.Game.TransformItem(tile.Ground(), 293, -1) == nil {
			return nil
		}
		return []gameTestCharacter{{voc: 1, level: 20, mana: 100, pos: west}}
	}})
	a := w.clients["Alice"]
	for _, tc := range []struct {
		id   uint16
		want position.Position
		down bool
	}{{293, lower, false}, {294, lower, true}, {293, lower, false}} {
		reset := a.V.Pos != west
		w.onQueue(func(g *world.Game) {
			tile := g.Map.TileAt(upper)
			if g.TransformItem(tile.Ground(), tc.id, -1) == nil {
				t.Error("transformation failed")
			}
			if got := tile.HasFlag(world.TILESTATE_FLOORCHANGE_DOWN); got != tc.down {
				t.Errorf("id %d flag DOWN=%v", tc.id, got)
			}
			if reset {
				g.TeleportThing(&g.PlayerByID(a.V.Self).Creature, nil, west, false, true)
			}
		})
		if reset {
			if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Pos == west }, 4*time.Second); err != nil {
				t.Fatalf("Return: %v", err)
			}
		}
		if err := a.Move(position.EAST); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Pos == tc.want }, 5*time.Second); err != nil {
			t.Fatalf("floor %d destination %v: %v; %s", tc.id, tc.want, err, formatGameEventHistory(a.Hist))
		}
	}
}

func TestShovelTransformedGroundControlsFloorChange860(t *testing.T) {
	west, upper, lower := gameTestPosition(82, 124, 7), gameTestPosition(83, 124, 7), gameTestPosition(83, 124, 8)
	w := startObservedGame(t, observedGameConfig{noAmbientSpawns: true, login: []string{"Alice"}, config: "randomizeTiles = false\n", place: func(s *Server) []gameTestCharacter {
		tile := s.Game.Map.TileAt(upper)
		if tile == nil || tile.Ground() == nil || s.Game.Map.TileAt(lower) == nil || s.Game.TransformItem(tile.Ground(), 468, -1) == nil {
			return nil
		}
		return []gameTestCharacter{{voc: 1, level: 20, mana: 100, pos: west}}
	}})
	a := w.clients["Alice"]
	for _, tc := range []struct {
		id   uint16
		want position.Position
		down bool
	}{{468, upper, false}, {469, lower, true}, {468, upper, false}} {
		reset := a.V.Pos != west
		w.onQueue(func(g *world.Game) {
			tile := g.Map.TileAt(upper)
			if g.TransformItem(tile.Ground(), tc.id, -1) == nil {
				t.Error("transformation failed")
			}
			if got := tile.HasFlag(world.TILESTATE_FLOORCHANGE_DOWN); got != tc.down {
				t.Errorf("id %d flag DOWN=%v", tc.id, got)
			}
			if reset {
				g.TeleportThing(&g.PlayerByID(a.V.Self).Creature, nil, west, false, true)
			}
		})
		if reset {
			if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Pos == west }, 4*time.Second); err != nil {
				t.Fatalf("Return: %v", err)
			}
		}
		if err := a.Move(position.EAST); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Wait(func(e testclient.Event) bool { return a.V.Pos == tc.want }, 5*time.Second); err != nil {
			t.Fatalf("floor %d destination %v: %v; %s", tc.id, tc.want, err, formatGameEventHistory(a.Hist))
		}
	}
}
