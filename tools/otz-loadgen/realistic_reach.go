// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

// partnerReadGap is how long a pair may leave the live session unread.
// The server closes a game connection that sends no client packet for its
// read deadline, which is much longer than this gap.
const partnerReadGap = 50 * time.Millisecond

func (p *realPlayer) servicePartner() {
	peer := p.partner
	if peer == nil || peer.game == nil || peer.broken {
		return
	}
	err := peer.game.Service(time.Millisecond)
	if err == nil || errors.Is(err, testclient.ErrReadTimeout) || peer.broken {
		return
	}
	peer.noteFault("keepalive", err)
}

// admit waits for a connection without starving the live partner.
// The grant is shared by every bot, so one login can outlast the read deadline.
func (p *realPlayer) admit() (*testclient.Game, string, string, error) {
	type admission struct {
		g               *testclient.Game
		failure, detail string
		err             error
	}
	done := make(chan admission, 1)
	go func() {
		g, failure, detail, err := p.r.connect(p.account, true)
		done <- admission{g, failure, detail, err}
	}()
	pulse := time.NewTimer(partnerReadGap)
	defer pulse.Stop()
	for {
		p.servicePartner()
		select {
		case got := <-done:
			return got.g, got.failure, got.detail, got.err
		case <-p.r.pacer.ctx.Done():
			got := <-done
			return got.g, got.failure, got.detail, got.err
		case <-pulse.C:
			pulse.Reset(partnerReadGap)
		}
	}
}

// meleeReach is one square: the soak weapon is a sword.
const meleeReach = 1

func withinMelee(from, to position.Position) bool {
	return position.AreInRange3(meleeReach, meleeReach, 0, from, to)
}

func directionToward(from, to position.Position) (position.Direction, bool) {
	dx := int(to.X) - int(from.X)
	dy := int(to.Y) - int(from.Y)
	adx, ady := dx, dy
	if adx < 0 {
		adx = -adx
	}
	if ady < 0 {
		ady = -ady
	}
	switch {
	case dx == 0 && dy == 0:
		return 0, false
	case adx >= ady && dx > 0:
		return position.EAST, true
	case adx >= ady:
		return position.WEST, true
	case dy > 0:
		return position.SOUTH, true
	default:
		return position.NORTH, true
	}
}

func (p *realPlayer) attackReach(id uint32) bool {
	if p.game == nil || id == 0 {
		return false
	}
	pos, ok := p.game.V.CreaturePos[id]
	if !ok {
		return false
	}
	return withinMelee(p.game.V.Pos, pos)
}

// nearestNamedMonster is the closest living monster of that name on this floor.
// The lowest id can be another creature still on screen, and a sword only reaches the next square.
func nearestNamedMonster(v *testclient.View, name string) uint32 {
	if v == nil || name == "" {
		return 0
	}
	var id uint32
	best := int(^uint(0) >> 1)
	for candidate, pos := range v.CreaturePos {
		c := v.Creatures[candidate]
		if candidate>>30 != 1 || c == nil || c.Health == 0 ||
			!strings.EqualFold(c.Name, name) || !position.AreInRange3(8, 6, 0, v.Pos, pos) {
			continue
		}
		dx := int(pos.X) - int(v.Pos.X)
		dy := int(pos.Y) - int(v.Pos.Y)
		if dx < 0 {
			dx = -dx
		}
		if dy < 0 {
			dy = -dy
		}
		dist := dx
		if dy > dist {
			dist = dy
		}
		if id == 0 || dist < best || (dist == best && candidate < id) {
			id, best = candidate, dist
		}
	}
	return id
}

func chebyshev(from, to position.Position) int {
	dx := int(to.X) - int(from.X)
	dy := int(to.Y) - int(from.Y)
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	if dy > dx {
		return dy
	}
	return dx
}

// visibleNamed counts living creatures of name on the same 8 by 6 screen
// the sword target uses.
func visibleNamed(v *testclient.View, name string) int {
	if v == nil || name == "" {
		return 0
	}
	n := 0
	for id, pos := range v.CreaturePos {
		c := v.Creatures[id]
		if id>>30 != 1 || c == nil || c.Health == 0 ||
			!strings.EqualFold(c.Name, name) || !position.AreInRange3(8, 6, 0, v.Pos, pos) {
			continue
		}
		n++
	}
	return n
}

// noteHunt locks the first login tile. Later logins keep that stand.
// Steps back follow x and y, so they stay on this floor. Another floor
// uses the offline route: walking toward the stand from here would not
// change floors.
func (p *realPlayer) noteHunt() {
	if p.profile != churn || p.game == nil || p.r.target == "" || p.standSet {
		return
	}
	p.stand = p.game.V.Pos
	p.standSet = true
}

func (p *realPlayer) stepToward(id uint32) {
	pos, ok := p.game.V.CreaturePos[id]
	if !ok {
		p.walk()
		return
	}
	p.stepTowardPos(pos)
}

func (p *realPlayer) stepTowardPos(pos position.Position) {
	if p.game == nil {
		return
	}
	from := p.game.V.Pos
	dir, ok := directionToward(from, pos)
	if !ok {
		return
	}
	if p.stepOnce(dir) || p.game == nil || p.broken || p.game.V.Pos != from {
		return
	}
	// The straight step can be blocked. The other axis still reduces the gap.
	alt, ok := alternateToward(from, pos, dir)
	if !ok {
		return
	}
	p.stepOnce(alt)
}

// returnTowardHunt takes one step back to the login tile.
// With no locked tile, the step stays random so an unnamed run is unchanged.
// Another floor follows the offline route and never takes that random step.
func (p *realPlayer) returnTowardHunt() {
	if p.game == nil || !p.standSet {
		p.walk()
		return
	}
	if p.game.V.Pos == p.stand {
		return
	}
	if p.game.V.Pos.Z != p.stand.Z {
		p.stepRoute()
		return
	}
	p.stepTowardPos(p.stand)
}

// returnToHunt walks back until the named creature is on screen, the login
// tile is reached, or a step does not move. Sixteen steps cover the screen twice.
// A different floor follows the offline route instead of those sixteen steps.
func (p *realPlayer) returnToHunt() {
	if p.game != nil && p.standSet && p.game.V.Pos.Z != p.stand.Z {
		p.followRoute()
		return
	}
	const maxSteps = 16
	for range maxSteps {
		if p.game == nil || p.broken || p.xlogTarget() != 0 {
			return
		}
		if !p.standSet || p.game.V.Pos == p.stand {
			return
		}
		from := p.game.V.Pos
		p.stepTowardPos(p.stand)
		if p.game == nil || p.broken || p.game.V.Pos == from {
			return
		}
	}
}

// stepRoute takes one step along the segment for this floor.
// No segment, or a segment that is already finished, leaves the stand and logs out.
func (p *realPlayer) stepRoute() {
	target, ok := p.nextWaypoint()
	if !ok {
		p.abandonStand()
		return
	}
	p.stepTowardPos(target)
}

// followRoute walks the offline route until the stand. The sixteen-step
// screen return cannot cross a floor. A step that does not move, or a
// finished segment that is still on the wrong floor, logs out.
func (p *realPlayer) followRoute() {
	const maxSteps = 256
	for range maxSteps {
		if p.game == nil || p.broken || !p.standSet || p.game.V.Pos == p.stand {
			return
		}
		target, ok := p.nextWaypoint()
		if !ok {
			p.abandonStand()
			return
		}
		from := p.game.V.Pos
		p.stepTowardPos(target)
		if p.game == nil || p.broken {
			return
		}
		if p.game.V.Pos == from {
			p.abandonStand()
			return
		}
	}
	if p.game != nil && p.standSet && p.game.V.Pos != p.stand {
		p.abandonStand()
	}
}

func (p *realPlayer) nextWaypoint() (position.Position, bool) {
	if p.game == nil || p.r.returnRoutes == nil {
		return position.Position{}, false
	}
	here := p.game.V.Pos
	segment, ok := p.r.returnRoutes.segment(p.stand, here.Z)
	if !ok {
		return position.Position{}, false
	}
	if !p.routeReady || p.routeZ != here.Z {
		p.routeZ = here.Z
		p.routeReady = true
		p.routeNext = nearestUnreached(segment, here)
	}
	for p.routeNext < len(segment.waypoints) && segment.waypoints[p.routeNext] == here {
		p.routeNext++
	}
	if p.routeNext >= len(segment.waypoints) {
		return position.Position{}, false
	}
	return segment.waypoints[p.routeNext], true
}

// abandonStand counts one hunt point the route could not reach and logs out.
// A later think must not take a random step in its place.
func (p *realPlayer) abandonStand() {
	if !p.standAbandoned {
		p.standAbandoned = true
		p.r.noteStandLost()
	}
	if p.game != nil {
		p.disconnect("logout")
	}
}

func (p *realPlayer) stepOnce(dir position.Direction) bool {
	if p.game == nil || p.broken {
		return false
	}
	from := p.game.V.Pos
	return p.doUntil("walk", func() error { return p.game.Move(dir) }, p, func(e testclient.Event) bool {
		return (e.Op == 0x6D || e.Op == 0x64 || e.Op == 0xBE || e.Op == 0xBF) && p.game.V.Pos != from
	}, p.walkDone)
}

func alternateToward(from, to position.Position, primary position.Direction) (position.Direction, bool) {
	dx := int(to.X) - int(from.X)
	dy := int(to.Y) - int(from.Y)
	switch primary {
	case position.EAST, position.WEST:
		if dy > 0 {
			return position.SOUTH, true
		}
		if dy < 0 {
			return position.NORTH, true
		}
	default:
		if dx > 0 {
			return position.EAST, true
		}
		if dx < 0 {
			return position.WEST, true
		}
	}
	return 0, false
}

// closeForAttack walks up to a creature that is still on screen.
// Sixteen steps cover the 8 by 6 viewport twice. A step that does not
// change position stops the walk: repeating a blocked tile does not open it.
func (p *realPlayer) closeForAttack(id uint32) {
	const maxSteps = 16
	for range maxSteps {
		if p.game == nil || p.broken || p.attackReach(id) {
			break
		}
		if _, ok := p.game.V.CreaturePos[id]; !ok {
			break
		}
		from := p.game.V.Pos
		p.stepToward(id)
		if p.game == nil || p.broken || p.game.V.Pos == from {
			break
		}
	}
}

func (p *realPlayer) walk() {
	if p.game == nil || p.broken {
		return
	}
	from := p.game.V.Pos
	dirs := []position.Direction{position.NORTH, position.EAST, position.SOUTH, position.WEST}
	d := dirs[p.rng.Intn(len(dirs))]
	p.doUntil("walk", func() error {
		if p.step%3 == 0 {
			return p.game.AutoWalk([]position.Direction{d})
		}
		return p.game.Move(d)
	}, p, func(e testclient.Event) bool {
		return (e.Op == 0x6D || e.Op == 0x64 || e.Op == 0xBE || e.Op == 0xBF) && p.game.V.Pos != from
	}, p.walkDone)
}

func (p *realPlayer) monster(preferred bool) uint32 {
	if preferred {
		if id := visibleTarget(p.game.V, p.r.target); id != 0 {
			return id
		}
	}
	var id uint32
	v := p.game.V
	for candidate, pos := range v.CreaturePos {
		c := v.Creatures[candidate]
		if candidate>>30 == 1 && c != nil && c.Health > 0 &&
			position.AreInRange3(7, 5, 0, v.Pos, pos) && (id == 0 || candidate < id) {
			id = candidate
		}
	}
	return id
}

func (p *realPlayer) hit(id uint32) bool {
	return p.doUntil("attack", func() error { return p.game.Attack(id) }, p, func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Class == byte(enums.MSG_STATUS_DEFAULT) && strings.HasPrefix(e.Text, "You deal ")
	}, p.attackClosed(id))
}
