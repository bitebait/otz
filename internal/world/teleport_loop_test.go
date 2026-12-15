// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Layouts, one row each:
//
//	A <-> B          the second entry of A is cut
//	A -> B -> C -> B the second entry of B is cut
func TestTeleportLoop_RepeatedEdgeWarnsOnce(t *testing.T) {
	type hop struct{ from, to position.Position }
	for _, tc := range []struct {
		hops   []hop
		stay   position.Position
		warnAt position.Position
	}{
		{
			hops:   []hop{{pos(90, 120, 7), pos(91, 120, 7)}, {pos(91, 120, 7), pos(90, 120, 7)}},
			stay:   pos(90, 120, 7),
			warnAt: pos(90, 120, 7),
		},
		{
			hops: []hop{
				{pos(90, 121, 7), pos(91, 121, 7)},
				{pos(91, 121, 7), pos(92, 121, 7)},
				{pos(92, 121, 7), pos(91, 121, 7)},
			},
			stay:   pos(91, 121, 7),
			warnAt: pos(91, 121, 7),
		},
	} {
		t.Run(tc.warnAt.String(), func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g := s.g
				now := clockAt(g, 10_000)
				logs := captureWorldLog(g)
				neutral := pos(tc.stay.X+5, tc.stay.Y, tc.stay.Z)
				for _, hop := range tc.hops {
					placeItem(t, g, hop.from, s.ids.teleport).ext.dest = hop.to
				}
				launch := func() {
					t.Helper()
					it := placeItem(t, g, neutral, 2597)
					if rv := g.TeleportThing(nil, it, tc.hops[0].from, false, false); rv != enums.RET_NOERROR || it.Position() != tc.stay {
						t.Fatalf("cycle: %v at %v, want %v", rv, it.Position(), tc.stay)
					}
					g.internalRemoveItem(it, -1)
				}
				want := teleportLoopWarning(tc.warnAt)
				for range 3 {
					launch()
				}
				if got := strings.Count(logs.String(), want); got != 1 {
					t.Fatalf("warnings inside the minute = %d\n%s", got, logs.String())
				}
				*now += teleportLoopWarnGap - 1
				launch()
				if got := strings.Count(logs.String(), want); got != 1 {
					t.Fatalf("warnings before a full minute = %d", got)
				}
				*now++
				launch()
				if got := strings.Count(logs.String(), want); got != 2 {
					t.Fatalf("warnings after a minute = %d\n%s", got, logs.String())
				}
			})
		})
	}
}

func TestTeleportLoop_ReentrantStopsAfter64(t *testing.T) {
	for _, tc := range []struct {
		via      string
		creature bool
		call     func(g *Game, c *Creature, it *Item, to position.Position) enums.ReturnValue
	}{
		{via: "creature public", creature: true, call: func(g *Game, c *Creature, _ *Item, to position.Position) enums.ReturnValue {
			return g.TeleportThing(c, nil, to, false, false)
		}},
		{via: "creature direct", creature: true, call: func(g *Game, c *Creature, _ *Item, to position.Position) enums.ReturnValue {
			return g.internalTeleport(c, nil, to, true, FLAG_NOLIMIT, false)
		}},
		{via: "item public", creature: false, call: func(g *Game, _ *Creature, it *Item, to position.Position) enums.ReturnValue {
			return g.TeleportThing(nil, it, to, false, false)
		}},
		{via: "item direct", creature: false, call: func(g *Game, _ *Creature, it *Item, to position.Position) enums.ReturnValue {
			return g.internalTeleport(nil, it, to, true, FLAG_NOLIMIT, false)
		}},
	} {
		t.Run(tc.via, func(t *testing.T) {
			s, _ := moveScenario(t)
			s.must(func() {
				g, bob := s.g, s.pl("Bob")
				logs := captureWorldLog(g)
				path := teleportHopPath(64+1, 123)
				it := placeItem(t, g, pos(95, 119, 7), 2597)
				var steps int
				refuse := func(to position.Position) {
					t.Helper()
					steps++
					// The nested call advances steps before this frame returns.
					step := steps
					var rv enums.ReturnValue
					if step > maxTeleportDepth {
						t.Fatalf("step %d passed the cap", step)
					}
					if tc.creature {
						rv = tc.call(g, &bob.Creature, nil, to)
					} else {
						rv = tc.call(g, nil, it, to)
					}
					if step < maxTeleportDepth && rv != enums.RET_NOERROR {
						t.Fatalf("hop %d: %v", step+1, rv)
					}
					if step == maxTeleportDepth && rv != enums.RET_NOTPOSSIBLE {
						t.Fatalf("hop %d: %v, want not possible", step+1, rv)
					}
				}
				if tc.creature {
					s.scripts.onMove = func(_, creature *Creature, _, _ *Tile, stepping bool) uint32 {
						if stepping && creature == &bob.Creature {
							refuse(path[steps+1])
						}
						return 1
					}
					if rv := tc.call(g, &bob.Creature, nil, path[0]); rv != enums.RET_NOERROR || bob.Position() != path[maxTeleportDepth-1] {
						t.Fatalf("creature stopped at %v (%v), want %v", bob.Position(), rv, path[maxTeleportDepth-1])
					}
				} else {
					s.scripts.onItemMove = func(_ *Creature, moved *Item, _ *Tile, add bool) uint32 {
						if add && moved == it {
							refuse(path[steps+1])
						}
						return 1
					}
					if rv := tc.call(g, nil, it, path[0]); rv != enums.RET_NOERROR || it.Position() != path[maxTeleportDepth-1] {
						t.Fatalf("item stopped at %v (%v), want %v", it.Position(), rv, path[maxTeleportDepth-1])
					}
				}
				if steps != maxTeleportDepth {
					t.Fatalf("steps = %d, want %d", steps, maxTeleportDepth)
				}
				if got := strings.Count(logs.String(), "[Warning - Teleport]"); got != 1 {
					t.Fatalf("warnings = %d\n%s", got, logs.String())
				}
			})
		})
	}
}

func TestTeleportLoop_TwoCreaturesKeepSeparateDepth(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, alice, bob := s.g, s.pl("Alice"), s.pl("Bob")
		alicePath := teleportHopPath(maxTeleportDepth+1, 125)
		bobPath := teleportHopPath(maxTeleportDepth+1, 127)
		var aliceSteps, bobSteps int
		s.scripts.onMove = func(_, creature *Creature, _, _ *Tile, stepping bool) uint32 {
			if !stepping {
				return 1
			}
			switch creature {
			case &alice.Creature:
				aliceSteps++
				step := aliceSteps
				if step == 1 {
					if rv := g.TeleportThing(&bob.Creature, nil, bobPath[0], false, false); rv != enums.RET_NOERROR || bob.Position() != bobPath[maxTeleportDepth-1] {
						t.Fatalf("bob chain: %v at %v", rv, bob.Position())
					}
				}
				rv := g.TeleportThing(&alice.Creature, nil, alicePath[step], false, false)
				if step < maxTeleportDepth && rv != enums.RET_NOERROR {
					t.Fatalf("alice hop %d: %v", step+1, rv)
				}
				if step == maxTeleportDepth && rv != enums.RET_NOTPOSSIBLE {
					t.Fatalf("alice hop %d: %v, want not possible", step+1, rv)
				}
			case &bob.Creature:
				bobSteps++
				step := bobSteps
				if step > maxTeleportDepth {
					t.Fatalf("bob step %d passed the cap", step)
				}
				rv := g.TeleportThing(&bob.Creature, nil, bobPath[step], false, false)
				if step < maxTeleportDepth && rv != enums.RET_NOERROR {
					t.Fatalf("bob hop %d: %v", step+1, rv)
				}
				if step == maxTeleportDepth && rv != enums.RET_NOTPOSSIBLE {
					t.Fatalf("bob hop %d: %v, want not possible", step+1, rv)
				}
			}
			return 1
		}
		if rv := g.TeleportThing(&alice.Creature, nil, alicePath[0], false, false); rv != enums.RET_NOERROR || alice.Position() != alicePath[maxTeleportDepth-1] {
			t.Fatalf("alice stopped at %v (%v), want %v", alice.Position(), rv, alicePath[maxTeleportDepth-1])
		}
		if aliceSteps != maxTeleportDepth || bobSteps != maxTeleportDepth {
			t.Fatalf("steps alice=%d bob=%d", aliceSteps, bobSteps)
		}
		// The chain has returned, so the next teleport must not re-enter it.
		s.scripts.onMove = nil
		if rv := g.TeleportThing(&bob.Creature, nil, bobPath[maxTeleportDepth], false, false); rv != enums.RET_NOERROR || bob.Position() != bobPath[maxTeleportDepth] {
			t.Fatalf("bob after the chain: %v at %v", rv, bob.Position())
		}
	})
}

func TestTeleportLoop_OpenChainOfSeventeen(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		logs := captureWorldLog(g)
		var path []position.Position
		for i := range 18 {
			x, y := uint16(103+i), uint16(108)
			if i >= 9 {
				x, y = uint16(120-i), 109
			}
			path = append(path, pos(x, y, 7))
		}
		for i := range len(path) - 1 {
			placeItem(t, g, path[i], s.ids.teleport).ext.dest = path[i+1]
		}
		letter := placeItem(t, g, pos(112, 108, 7), 2597)
		if rv := g.TeleportThing(nil, letter, path[0], false, false); rv != enums.RET_NOERROR || letter.Position() != path[17] {
			t.Fatalf("item chain: %v %v", rv, letter.Position())
		}
		if rv := g.TeleportThing(&bob.Creature, nil, path[0], false, false); rv != enums.RET_NOERROR || bob.Position() != path[17] {
			t.Fatalf("creature chain: %v %v", rv, bob.Position())
		}
		if strings.Contains(logs.String(), "[Warning - Teleport]") {
			t.Fatalf("open chain warned:\n%s", logs.String())
		}
	})
}

func TestTeleportLoop_DynamicDestinationStillLands(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		logs := captureWorldLog(g)
		a, b, c := pos(109, 106, 7), pos(110, 106, 7), pos(111, 106, 7)
		first := placeItem(t, g, a, s.ids.teleport)
		second := placeItem(t, g, b, s.ids.teleport)
		first.ext.dest, second.ext.dest = b, a
		arrivals := 0
		s.scripts.onItemMove = func(_ *Creature, it *Item, tile *Tile, add bool) uint32 {
			if add && tile.pos == a && it.ID == 2597 {
				arrivals++
				if arrivals == 2 {
					first.ext.dest = c
				}
			}
			return 1
		}
		it := placeItem(t, g, c, 2597)
		if rv := g.TeleportThing(nil, it, a, false, false); rv != enums.RET_NOERROR || it.Position() != c || arrivals != 2 {
			t.Fatalf("dynamic redirect: %v at %v, arrivals %d", rv, it.Position(), arrivals)
		}
		if strings.Contains(logs.String(), "[Warning - Teleport]") {
			t.Fatalf("changed edge warned:\n%s", logs.String())
		}
	})
}

func TestTeleportLoop_ClockStepBackwardWarnsAgain(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		now := clockAt(g, 50_000)
		logs := captureWorldLog(g)
		a, b := pos(90, 128, 7), pos(91, 128, 7)
		placeItem(t, g, a, s.ids.teleport).ext.dest = b
		placeItem(t, g, b, s.ids.teleport).ext.dest = a
		neutral := pos(95, 128, 7)
		want := teleportLoopWarning(a)
		launch := func() {
			t.Helper()
			it := placeItem(t, g, neutral, 2597)
			if rv := g.TeleportThing(nil, it, a, false, false); rv != enums.RET_NOERROR || it.Position() != a {
				t.Fatalf("cycle: %v at %v, want %v", rv, it.Position(), a)
			}
			g.internalRemoveItem(it, -1)
		}
		launch()
		if got := strings.Count(logs.String(), want); got != 1 {
			t.Fatalf("first warning = %d\n%s", got, logs.String())
		}
		// A step backward is outside the quiet minute, so the guard warns again.
		*now = 1_000
		launch()
		if got := strings.Count(logs.String(), want); got != 2 {
			t.Fatalf("warnings after the clock steps backward = %d\n%s", got, logs.String())
		}
	})
}

func TestTeleportLoop_FullBufferRefusesNextSubject(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g := s.g
		logs := captureWorldLog(g)
		subjects := len(g.teleportDepth) + 1
		items := make([]*Item, subjects)
		from := make([]position.Position, subjects)
		to := make([]position.Position, subjects)
		for i := range items {
			from[i] = pos(uint16(90+i%40), uint16(96+i/40), 7)
			to[i] = pos(uint16(90+i%40), uint16(120+i/40), 7)
			items[i] = placeItem(t, g, from[i], 2597)
		}
		var held int
		s.scripts.onItemMove = func(_ *Creature, moved *Item, _ *Tile, add bool) uint32 {
			if !add || held >= len(g.teleportDepth) || moved != items[held] {
				return 1
			}
			held++
			// Nested calls advance held before this frame checks its own result.
			step := held
			rv := g.TeleportThing(nil, items[step], to[step], false, false)
			if step < len(g.teleportDepth) && rv != enums.RET_NOERROR {
				t.Fatalf("subject %d: %v", step+1, rv)
			}
			if step == len(g.teleportDepth) && rv != enums.RET_NOTPOSSIBLE {
				t.Fatalf("subject %d: %v, want not possible", step+1, rv)
			}
			return 1
		}
		if rv := g.TeleportThing(nil, items[0], to[0], false, false); rv != enums.RET_NOERROR || items[0].Position() != to[0] {
			t.Fatalf("first subject: %v at %v", rv, items[0].Position())
		}
		if held != len(g.teleportDepth) {
			t.Fatalf("held subjects = %d, want %d", held, len(g.teleportDepth))
		}
		for i := range items {
			want := to[i]
			if i == len(items)-1 {
				want = from[i]
			}
			if items[i].Position() != want {
				t.Fatalf("subject %d at %v, want %v", i+1, items[i].Position(), want)
			}
		}
		if g.teleportDepthN != 0 {
			t.Fatalf("depth left = %d", g.teleportDepthN)
		}
		if got := strings.Count(logs.String(), "[Warning - Teleport]"); got != 1 {
			t.Fatalf("warnings = %d\n%s", got, logs.String())
		}
	})
}

// A -> A  the second entry of A is cut.
func TestTeleportLoop_SelfTargetWarnsOnce(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		now := clockAt(g, 20_000)
		logs := captureWorldLog(g)
		a := pos(90, 122, 7)
		home := pos(95, 122, 7)
		placeItem(t, g, a, s.ids.teleport).ext.dest = a
		want := teleportLoopWarning(a)
		launch := func() {
			t.Helper()
			if bob.Position() != home {
				if rv := g.TeleportThing(&bob.Creature, nil, home, false, false); rv != enums.RET_NOERROR || bob.Position() != home {
					t.Fatalf("reset: %v at %v", rv, bob.Position())
				}
			}
			if rv := g.TeleportThing(&bob.Creature, nil, a, false, false); rv != enums.RET_NOERROR || bob.Position() != a {
				t.Fatalf("self target: %v at %v, want %v", rv, bob.Position(), a)
			}
		}
		for range 3 {
			launch()
		}
		if got := strings.Count(logs.String(), want); got != 1 {
			t.Fatalf("warnings inside the minute = %d\n%s", got, logs.String())
		}
		*now += teleportLoopWarnGap
		launch()
		if got := strings.Count(logs.String(), want); got != 2 {
			t.Fatalf("warnings after a minute = %d\n%s", got, logs.String())
		}
	})
}

func TestTeleportLoop_MixedEntrySharesDepth(t *testing.T) {
	s, _ := moveScenario(t)
	s.must(func() {
		g, bob := s.g, s.pl("Bob")
		logs := captureWorldLog(g)
		path := teleportHopPath(maxTeleportDepth+1, 129)
		var steps int
		s.scripts.onMove = func(_, creature *Creature, _, _ *Tile, stepping bool) uint32 {
			if !stepping || creature != &bob.Creature {
				return 1
			}
			steps++
			step := steps
			if step > maxTeleportDepth {
				t.Fatalf("step %d passed the cap", step)
			}
			var rv enums.ReturnValue
			if step%2 == 1 {
				rv = g.internalTeleport(&bob.Creature, nil, path[step], true, FLAG_NOLIMIT, false)
			} else {
				rv = g.TeleportThing(&bob.Creature, nil, path[step], false, false)
			}
			if step < maxTeleportDepth && rv != enums.RET_NOERROR {
				t.Fatalf("hop %d: %v", step+1, rv)
			}
			if step == maxTeleportDepth && rv != enums.RET_NOTPOSSIBLE {
				t.Fatalf("hop %d: %v, want not possible", step+1, rv)
			}
			return 1
		}
		if rv := g.TeleportThing(&bob.Creature, nil, path[0], false, false); rv != enums.RET_NOERROR || bob.Position() != path[maxTeleportDepth-1] {
			t.Fatalf("creature stopped at %v (%v), want %v", bob.Position(), rv, path[maxTeleportDepth-1])
		}
		if steps != maxTeleportDepth {
			t.Fatalf("steps = %d, want %d", steps, maxTeleportDepth)
		}
		if got := strings.Count(logs.String(), "[Warning - Teleport]"); got != 1 {
			t.Fatalf("warnings = %d\n%s", got, logs.String())
		}
		if g.teleportDepthN != 0 {
			t.Fatalf("depth left = %d", g.teleportDepthN)
		}
	})
}

func teleportHopPath(n int, y uint16) []position.Position {
	path := make([]position.Position, n)
	for i := range path {
		col := i % 40
		row := i / 40
		path[i] = pos(uint16(90+col), y+uint16(row), 7)
	}
	return path
}

func captureWorldLog(g *Game) *bytes.Buffer {
	logs := &bytes.Buffer{}
	g.log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey || a.Key == slog.LevelKey {
			return slog.Attr{}
		}
		return a
	}}))
	return logs
}
