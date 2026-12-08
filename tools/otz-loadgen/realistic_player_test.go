// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math/rand"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
)

func TestMeleeStepFacesTheCreature(t *testing.T) {
	from := position.New(100, 100, 7)
	cases := []struct {
		name string
		to   position.Position
		dir  position.Direction
		step bool
		hit  bool
	}{
		{name: "same square", to: from, hit: true},
		{name: "east beside", to: position.New(101, 100, 7), dir: position.EAST, step: true, hit: true},
		{name: "south beside", to: position.New(100, 101, 7), dir: position.SOUTH, step: true, hit: true},
		{name: "west beside", to: position.New(99, 100, 7), dir: position.WEST, step: true, hit: true},
		{name: "north beside", to: position.New(100, 99, 7), dir: position.NORTH, step: true, hit: true},
		{name: "diagonal", to: position.New(101, 101, 7), dir: position.EAST, step: true, hit: true},
		{name: "two east", to: position.New(102, 100, 7), dir: position.EAST, step: true},
		{name: "far south", to: position.New(100, 106, 7), dir: position.SOUTH, step: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, step := directionToward(from, tc.to)
			if step != tc.step || (step && dir != tc.dir) || withinMelee(from, tc.to) != tc.hit {
				t.Fatalf("dir=%v step=%v hit=%v", dir, step, withinMelee(from, tc.to))
			}
		})
	}
}

func TestAlternateTowardUsesTheOtherAxis(t *testing.T) {
	from := position.New(100, 100, 7)
	cases := []struct {
		name    string
		to      position.Position
		primary position.Direction
		want    position.Direction
		ok      bool
	}{
		{name: "east opens south", to: position.New(104, 103, 7), primary: position.EAST, want: position.SOUTH, ok: true},
		{name: "west opens north", to: position.New(96, 97, 7), primary: position.WEST, want: position.NORTH, ok: true},
		{name: "south opens east", to: position.New(103, 104, 7), primary: position.SOUTH, want: position.EAST, ok: true},
		{name: "north opens west", to: position.New(97, 96, 7), primary: position.NORTH, want: position.WEST, ok: true},
		{name: "same square", to: from, primary: position.EAST},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := alternateToward(from, tc.to, tc.primary)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("direction %v ok %v", got, ok)
			}
		})
	}
}

func TestCloseForAttackStopsOnBlockedStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
		var walks atomic.Int32
		netw := servertest.New()
		addr := loadgenListen(t, netw, "xlog", a, new(atomic.Int32), func(c *server.Conn, op byte) {
			if op < 0x65 || op > 0x68 {
				return
			}
			walks.Add(1)
		})
		p := realisticFixturePlayer(t, addr, a, nil)
		r := p.r
		p.profile = churn
		r.target = "Training Monk"
		r.timeout = 80 * time.Millisecond
		r.pacer.ctx = testclient.WithConnDial(t.Context(), netw.Dial)
		for range 4 {
			r.pacer.grants <- struct{}{}
		}
		p.login()
		if p.game == nil {
			t.Fatalf("entry: %+v", r.result.FirstFailure)
		}
		t.Cleanup(func() {
			if p.game != nil {
				_ = p.game.Close()
			}
		})
		var id uint32
		for creature, cpos := range p.game.V.CreaturePos {
			if creature>>30 == 1 {
				id = creature
				p.game.V.CreaturePos[creature] = position.New(cpos.X+4, cpos.Y+2, cpos.Z)
			}
		}
		from := p.game.V.Pos
		p.closeForAttack(id)
		if walks.Load() != 2 || p.game == nil || p.game.V.Pos != from || p.attackReach(id) {
			pos := position.Position{}
			if p.game != nil {
				pos = p.game.V.Pos
			}
			t.Fatalf("walks=%d pos=%v start=%v reach=%v", walks.Load(), pos, from, p.game != nil && p.attackReach(id))
		}
	})
}

func TestChurnStepsTowardVisibleCreature(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
		var last atomic.Uint32
		pos := position.New(100, 100, 7)
		netw := servertest.New()
		addr := loadgenListen(t, netw, "xlog", a, new(atomic.Int32), func(c *server.Conn, op byte) {
			last.Store(uint32(op))
			if op < 0x65 || op > 0x68 {
				return
			}
			offset := [...]position.Position{{Y: 0xffff}, {X: 1}, {Y: 1}, {X: 0xffff}}
			dest := pos.Add(offset[op-0x65])
			from := pos
			pos = dest
			put(c, func(o *netmsg.OutputMessage) {
				o.PutU8(0x6D)
				o.PutPosition(from)
				o.PutU8(9)
				o.PutPosition(dest)
			})
		})
		p := realisticFixturePlayer(t, addr, a, nil)
		r := p.r
		p.profile = churn
		p.churnExits = 1
		r.target = "Training Monk"
		r.timeout = 80 * time.Millisecond
		r.pacer.ctx = testclient.WithConnDial(t.Context(), netw.Dial)
		for range 4 {
			r.pacer.grants <- struct{}{}
		}
		p.login()
		if p.game == nil {
			t.Fatalf("entry: %+v", r.result.FirstFailure)
		}
		t.Cleanup(func() {
			if p.game != nil {
				_ = p.game.Close()
			}
		})
		start := p.game.V.Pos
		for id, cpos := range p.game.V.CreaturePos {
			if id>>30 == 1 {
				p.game.V.CreaturePos[id] = position.New(cpos.X+4, cpos.Y, cpos.Z)
			}
		}
		p.step = 0
		p.play(nil)
		if p.game == nil || last.Load() != 0x66 || p.game.V.Pos.X <= start.X {
			pos := position.Position{}
			if p.game != nil {
				pos = p.game.V.Pos
			}
			t.Fatalf("step opcode=%#x pos=%v start=%v", last.Load(), pos, start)
		}
	})
}

func TestChurnWalksBackWhenTheTargetIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
		var last atomic.Uint32
		pos := position.New(100, 100, 7)
		netw := servertest.New()
		addr := loadgenListen(t, netw, "xlog", a, new(atomic.Int32), func(c *server.Conn, op byte) {
			last.Store(uint32(op))
			if op < 0x65 || op > 0x68 {
				return
			}
			offset := [...]position.Position{{Y: 0xffff}, {X: 1}, {Y: 1}, {X: 0xffff}}
			dest := pos.Add(offset[op-0x65])
			from := pos
			pos = dest
			put(c, func(o *netmsg.OutputMessage) {
				o.PutU8(0x6D)
				o.PutPosition(from)
				o.PutU8(9)
				o.PutPosition(dest)
			})
		})
		p := realisticFixturePlayer(t, addr, a, nil)
		r := p.r
		p.profile = churn
		r.target = "Training Monk"
		r.timeout = 80 * time.Millisecond
		r.pacer.ctx = testclient.WithConnDial(t.Context(), netw.Dial)
		for range 4 {
			r.pacer.grants <- struct{}{}
		}
		p.login()
		if p.game == nil || !p.standSet {
			t.Fatalf("entry stand=%v failure=%+v", p.standSet, r.result.FirstFailure)
		}
		t.Cleanup(func() {
			if p.game != nil {
				_ = p.game.Close()
			}
		})
		stand := p.stand
		for id := range p.game.V.CreaturePos {
			if id>>30 == 1 {
				delete(p.game.V.CreaturePos, id)
				delete(p.game.V.Creatures, id)
			}
		}
		for range 3 {
			if !p.stepOnce(position.EAST) {
				t.Fatal("east step did not move")
			}
		}
		if p.game.V.Pos.X != stand.X+3 {
			t.Fatalf("drift pos=%v stand=%v", p.game.V.Pos, stand)
		}
		p.step = 0
		p.play(nil)
		if last.Load() != 0x68 || p.game == nil || p.game.V.Pos.X != stand.X+2 {
			got := position.Position{}
			if p.game != nil {
				got = p.game.V.Pos
			}
			t.Fatalf("return opcode=%#x pos=%v stand=%v", last.Load(), got, stand)
		}
		p.returnToHunt()
		if p.game == nil || p.game.V.Pos != stand || p.xlogTarget() != 0 {
			t.Fatalf("stand pos=%v target=%d", p.game.V.Pos, p.xlogTarget())
		}
	})
}

func TestTempleLoginReachesTheStandOnTheNextFloor(t *testing.T) {
	a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
	var logouts, walks atomic.Int32
	stair := position.New(101, 100, 7)
	stand := position.New(100, 100, 8)
	pos := position.New(100, 100, 7)
	addr := loadgenFixture(t, "xlog", a, &logouts, func(c *server.Conn, op byte) {
		if op == 0x14 {
			logouts.Add(1)
			c.Close()
			return
		}
		if op < 0x65 || op > 0x68 {
			return
		}
		walks.Add(1)
		offset := [...]position.Position{{Y: 0xffff}, {X: 1}, {Y: 1}, {X: 0xffff}}
		dest := pos.Add(offset[op-0x65])
		if dest == stair {
			put(c, func(o *netmsg.OutputMessage) { fixtureRelocate(o, stand, "Training Monk") })
			pos = stand
			return
		}
		from := pos
		pos = dest
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(0x6D)
			o.PutPosition(from)
			o.PutU8(9)
			o.PutPosition(dest)
		})
	})
	p := realisticFixturePlayer(t, addr, a, nil)
	p.profile = churn
	p.rng = rand.New(rand.NewSource(1))
	p.r.target = "Training Monk"
	p.r.timeout = 200 * time.Millisecond
	p.r.pacer.ctx = t.Context()
	for range 4 {
		p.r.pacer.grants <- struct{}{}
	}
	// The locked tile is the hunt point. This login is the temple, one floor up.
	p.stand = stand
	p.standSet = true
	p.r.returnRoutes = &routeBook{
		temple: pos,
		byStand: map[position.Position][]routeSegment{
			stand: {
				{fromZ: 7, waypoints: []position.Position{pos, stair}},
				{fromZ: 8, waypoints: []position.Position{stand}},
			},
		},
	}
	p.login()
	if p.game == nil {
		t.Fatalf("entry: %+v", p.r.result.FirstFailure)
	}
	t.Cleanup(func() {
		if p.game != nil {
			_ = p.game.Close()
		}
	})
	p.returnToHunt()
	tel := p.r.result.Churn
	if p.game == nil || p.game.V.Pos != stand || walks.Load() == 0 || logouts.Load() != 0 ||
		tel == nil || tel.StandLost != 0 || len(tel.Logins) != 1 ||
		tel.Logins[0].Pos != (tilePos{X: 100, Y: 100, Z: 7}) || tel.Logins[0].Character != a.character ||
		tel.Logins[0].AtSeconds < 0 {
		got := position.Position{}
		if p.game != nil {
			got = p.game.V.Pos
		}
		t.Fatalf("pos=%v walks=%d logouts=%d telemetry=%+v", got, walks.Load(), logouts.Load(), tel)
	}
}

func TestExhaustedReturnRouteLogsOut(t *testing.T) {
	cases := []struct {
		name   string
		routes *routeBook
	}{
		{name: "no file"},
		{name: "no segment", routes: &routeBook{byStand: map[position.Position][]routeSegment{
			position.New(100, 100, 8): {{fromZ: 8, waypoints: []position.Position{position.New(100, 100, 8)}}},
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
			var logouts, walks atomic.Int32
			addr := loadgenFixture(t, "xlog", a, &logouts, func(c *server.Conn, op byte) {
				if op >= 0x65 && op <= 0x68 {
					walks.Add(1)
				}
				if op == 0x14 {
					logouts.Add(1)
					c.Close()
				}
			})
			p := realisticFixturePlayer(t, addr, a, nil)
			p.profile = churn
			p.rng = rand.New(rand.NewSource(1))
			p.r.timeout = 200 * time.Millisecond
			p.r.pacer.ctx = t.Context()
			for range 4 {
				p.r.pacer.grants <- struct{}{}
			}
			p.stand = position.New(100, 100, 8)
			p.standSet = true
			p.r.returnRoutes = tc.routes
			p.login()
			if p.game == nil {
				t.Fatalf("entry: %+v", p.r.result.FirstFailure)
			}
			t.Cleanup(func() {
				if p.game != nil {
					_ = p.game.Close()
				}
			})
			p.returnTowardHunt()
			tel := p.r.result.Churn
			if p.game != nil || walks.Load() != 0 || logouts.Load() != 1 || tel == nil || tel.StandLost != 1 {
				t.Fatalf("game=%v walks=%d logouts=%d telemetry=%+v", p.game != nil, walks.Load(), logouts.Load(), tel)
			}
		})
	}
}

func TestChurnRemovalCountsADeath(t *testing.T) {
	r := &realisticRun{start: time.Now(), result: realisticReport{
		report: report{Actions: map[string]actionCount{}, Failures: map[string]int{}},
	}}
	p := &realPlayer{
		r: r, profile: churn, account: account{character: "C"},
		game: &testclient.Game{V: &testclient.View{Removed: true}},
	}
	if !p.noteRemoval() || r.result.Churn == nil || r.result.Churn.Deaths != 1 || r.result.Actions["death"].Confirmed != 0 {
		t.Fatalf("death %+v actions=%v", r.result.Churn, r.result.Actions)
	}
	if !p.noteRemoval() || r.result.Churn.Deaths != 1 {
		t.Fatalf("counted twice: %+v", r.result.Churn)
	}
}

func TestCloseWithoutLogoutIsRecorded(t *testing.T) {
	for _, reason := range []string{"drop", "xlog"} {
		t.Run(reason, func(t *testing.T) {
			a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
			var logouts atomic.Int32
			addr := loadgenFixture(t, "xlog", a, &logouts)
			p := realisticFixturePlayer(t, addr, a, nil)
			p.profile = churn
			p.rng = rand.New(rand.NewSource(1))
			p.r.timeout = 80 * time.Millisecond
			dialRealisticFixture(t, p)
			p.disconnect(reason)
			tel := p.r.result.Churn
			if logouts.Load() != 0 || tel == nil || len(tel.UncleanCloses) != 1 ||
				tel.UncleanCloses[0].Kind != reason || tel.UncleanCloses[0].Character != a.character ||
				tel.UncleanCloses[0].AtSeconds < 0 {
				t.Fatalf("logouts=%d telemetry=%+v", logouts.Load(), tel)
			}
		})
	}
}

func TestStationaryProfileTurnsBeforeAction(t *testing.T) {
	catalog := realisticCatalog(t)
	cases := []struct {
		name    string
		profile profile
		step    int
		ops     []byte
	}{
		{"merchant north", merchant, 0, []byte{0x6F}},
		{"merchant east", merchant, 1, []byte{0x70}},
		{"merchant south", merchant, 2, []byte{0x71}},
		{"merchant west", merchant, 3, []byte{0x72}},
		{"social north", social, 0, []byte{0x6F, 0x96}},
		{"social east", social, 5, []byte{0x70, 0x96}},
		{"social south", social, 10, []byte{0x71, 0x96}},
		{"social west", social, 15, []byte{0x72, 0x96}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := account{"soak-account", "soak-password", "Soak Station"}
			seen := make(chan byte, 8)
			var logouts atomic.Int32
			addr := loadgenFixture(t, "shop", a, &logouts, func(c *server.Conn, op byte) {
				seen <- op
				if op != 0x96 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(0xAA)
					o.PutU32(1)
					o.PutString(a.character)
					o.PutU16(20)
					o.PutU8(byte(enums.SPEAK_SAY))
					o.PutPosition(position.New(100, 100, 7))
					o.PutString("hello from soak")
				})
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.r.timeout = time.Second
			p.profile = tc.profile
			p.step = tc.step
			dialRealisticFixture(t, p)
			for len(seen) > 0 {
				<-seen
			}
			p.play(nil)
			got := make([]byte, 0, len(tc.ops))
			// The test context is canceled only after this function returns.
			lost := failGuard(t)
			for len(got) < len(tc.ops) {
				select {
				case op := <-seen:
					got = append(got, op)
				case <-lost:
					t.Fatalf("broken=%v failures=%v ops=%x want=%x", p.broken, p.r.result.Failures, got, tc.ops)
				}
			}
			if p.broken || len(p.r.result.Failures) != 0 || string(got) != string(tc.ops) {
				t.Fatalf("broken=%v failures=%v ops=%x want=%x", p.broken, p.r.result.Failures, got, tc.ops)
			}
		})
	}
}

// failGuard fires before the test binary's deadline. t.Context() stays
// active until the test function returns, so a select on it cannot fail
// a blocked wait.
func failGuard(t *testing.T) <-chan time.Time {
	t.Helper()
	wait := 2 * time.Minute
	if deadline, ok := t.Deadline(); ok {
		remaining := time.Until(deadline)
		wait = remaining - min(5*time.Second, remaining/5)
		if wait < 0 {
			wait = 0
		}
	}
	timer := time.NewTimer(wait)
	t.Cleanup(func() { timer.Stop() })
	return timer.C
}

func TestTurnWriteErrorStopsTheProfile(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Station"}
	var logouts atomic.Int32
	addr := loadgenFixture(t, "shop", a, &logouts)
	p := realisticFixturePlayer(t, addr, a, catalog)
	p.r.timeout = time.Second
	p.profile = merchant
	dialRealisticFixture(t, p)
	if err := p.game.Close(); err != nil {
		t.Fatal(err)
	}
	p.play(nil)
	details := p.r.result.FailureDetails
	turn := p.r.result.Actions["turn"]
	if !p.broken || p.step != 1 || p.r.result.Failures["unexpected_disconnect"] != 1 || p.r.result.Losses != 1 ||
		len(details) != 1 || details[0].Operation != "turn" || len(p.r.result.Actions) != 1 || turn.Sent != 0 || turn.Confirmed != 0 {
		t.Fatalf("broken=%v step=%d losses=%d actions=%v failures=%+v", p.broken, p.step, p.r.result.Losses, p.r.result.Actions, details)
	}
}

func TestPlayer_SaveWriteDoesNotBlockSessions(t *testing.T) {
	// A wall-clock bound races scheduling under the race detector. The bubble
	// clock advances only when every goroutine is durably blocked, so a write
	// that still held the save lock would stop the other session from finishing.
	synctest.Test(t, func(t *testing.T) {
		p := realisticFixturePlayer(t, "", account{}, nil)
		r := p.r
		r.timeout = 2 * time.Second
		conn, peer := net.Pipe()
		defer conn.Close()
		if err := conn.SetWriteDeadline(time.Now().Add(r.timeout)); err != nil {
			_ = peer.Close()
			t.Fatal(err)
		}
		writing, done := make(chan struct{}), make(chan struct{})
		defer func() {
			_ = peer.Close()
			<-done
		}()
		go func() {
			defer close(done)
			r.sendSave(t.Context(), p, func() error {
				close(writing)
				_, err := conn.Write([]byte("/save"))
				return err
			})
		}()
		synctest.Wait()
		select {
		case <-writing:
		default:
			t.Fatal("save did not start writing")
		}
		checked := make(chan bool, 1)
		go func() {
			at := time.Now()
			before := r.activeSaveUntil(at)
			r.observeScheduledSave(fullSaveNotice, at)
			after := r.activeSaveUntil(at.Add(scheduledSaveLead))
			checked <- before.IsZero() && !after.IsZero()
		}()
		synctest.Wait()
		select {
		case ok := <-checked:
			if !ok {
				t.Fatal("pending write changed the save window or hid the scheduled save")
			}
		default:
			t.Fatal("save write blocked another session")
		}
		_ = peer.Close()
		<-done
		if !p.broken || !r.saveStart.IsZero() || !r.saveUntil.IsZero() || r.result.Actions["save"].Sent != 0 {
			t.Fatal("failed save write published a save window or was counted as sent")
		}
	})
}
