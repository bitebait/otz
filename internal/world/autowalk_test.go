// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
)

func TestAutoWalkWall(t *testing.T) {
	e := stateScenario(t, "", time.Unix(10, 0))
	wall := find(t, e.s.g, "wall", func(it *items.ItemType) bool {
		return it.BlockSolid && !it.IsGroundTile() && !it.Moveable
	})
	e.s.must(func() {
		g, p := e.s.g, e.s.pl("Alice")
		placeItem(t, g, pos(111, 104, 7), wall)
		cl := e.cl["Alice"]
		g.PlayerAutoWalk(p.id, []position.Direction{position.NORTH, position.EAST, position.NORTH})
		step := int64(p.stepDuration())
		e.vs.advance(step)
		beforeWall := pos(110, 104, 7)
		mustEq(t, "step before the wall", p.Position(), beforeWall)

		start := mark(cl)
		e.vs.advance(step)
		mustEq(t, "step against the wall", p.Position(), beforeWall)
		wantEvents(t, "step blocked", only(since(cl, start), "cancelwalk"), []string{"cancelwalk"})

		e.vs.advance(step)
		mustEq(t, "free step after blocking", p.Position(), pos(110, 103, 7))
	})
}

func TestAutoWalkRespectsStepSpeed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		speed uint32
	}{{"normal", 200}, {"rapido", 400}} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, p := e.s.g, e.s.pl("Alice")
				p.baseSpeed, p.varSpeed = tc.speed, 0
				groundSpeed := int64(g.Items.Get(int32(p.tile.ground.ID)).Speed)
				step := 1000 * groundSpeed / int64(tc.speed)
				if step <= dispatch.MinTicks.Milliseconds() {
					t.Errorf("fixture step duration below minimum scheduler: %d ms", step)
					return
				}
				g.PlayerAutoWalk(p.id, []position.Direction{position.NORTH, position.NORTH})
				for y := uint16(105); y > 103; y-- {
					e.vs.advance(step - 1)
					mustEq(t, "position before the interval", p.Position(), pos(110, y, 7))
					e.vs.advance(1)
					mustEq(t, "position at end of interval", p.Position(), pos(110, y-1, 7))
				}
			})
		})
	}
}

func TestAutoWalkInterruption(t *testing.T) {
	for _, tc := range []struct {
		name           string
		interrupt      func(*Game, *Player)
		want           position.Position
		wantCancel     bool
		checkNextRoute bool
	}{
		{
			name: "replace_route",
			interrupt: func(g *Game, p *Player) {
				g.PlayerAutoWalk(p.id, []position.Direction{position.WEST, position.WEST})
			},
			want: pos(108, 104, 7),
		},
		{
			name:       "stop",
			interrupt:  func(g *Game, p *Player) { g.PlayerStopAutoWalk(p.id) },
			want:       pos(110, 103, 7),
			wantCancel: true,
		},
		{
			name:           "movement_disabled",
			interrupt:      func(_ *Game, p *Player) { p.SetNoMove(true) },
			want:           pos(110, 103, 7),
			wantCancel:     true,
			checkNextRoute: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stateScenario(t, "", time.Unix(10, 0))
			e.s.must(func() {
				g, p := e.s.g, e.s.pl("Alice")
				cl := e.cl["Alice"]
				g.PlayerAutoWalk(p.id, []position.Direction{position.NORTH, position.NORTH, position.NORTH})
				step := int64(p.stepDuration())
				e.vs.advance(step)
				mustEq(t, "original route in progress", p.Position(), pos(110, 104, 7))

				start := mark(cl)
				tc.interrupt(g, p)
				// A due step runs before the stop flag is consumed.
				e.vs.advance(4 * step)
				mustEq(t, "position after interruption", p.Position(), tc.want)
				mustEq(t, "remaining steps", len(p.walkDirs), 0)
				if tc.wantCancel {
					wantEvents(t, "route cancelled", only(since(cl, start), "cancelwalk"), []string{"cancelwalk"})
				}
				if tc.checkNextRoute {
					start = mark(cl)
					g.PlayerAutoWalk(p.id, []position.Direction{position.NORTH, position.NORTH})
					e.vs.advance(3 * step)
					mustEq(t, "new route with noMove", p.Position(), tc.want)
					wantEvents(t, "new route refused", only(since(cl, start), "cancelwalk"), []string{"cancelwalk"})
				}
			})
		})
	}
}
