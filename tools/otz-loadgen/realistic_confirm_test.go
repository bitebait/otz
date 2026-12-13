// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math/rand"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
)

// firstStepOpcode is the autowalk sent while the step counter is still zero.
const firstStepOpcode = 0x64

func armTarget(p *realPlayer) uint32 {
	const id = uint32(1<<30 | 1)
	at := position.Position{X: 101, Y: 100, Z: 7}
	p.game.V.Creatures = map[uint32]*testclient.Creature{id: {Name: "rat", Health: 100}}
	p.game.V.CreaturePos = map[uint32]position.Position{id: at}
	p.r.timeout = 2 * time.Second
	return id
}

func putEffect(o *netmsg.OutputMessage, at position.Position, effect enums.MagicEffect) {
	o.PutU8(0x83)
	o.PutPosition(at)
	o.PutU8(byte(effect) + 1)
}

func putCancel(o *netmsg.OutputMessage, text string) {
	o.PutU8(0xB4)
	o.PutU8(byte(enums.MSG_STATUS_SMALL))
	o.PutString(text)
}

func TestBlockedHitClosesOnTargetEffect(t *testing.T) {
	cases := []struct {
		name   string
		effect enums.MagicEffect
		closes bool
		queued bool
	}{
		{name: "block hit", effect: enums.MAGIC_EFFECT_BLOCKHIT, closes: true},
		{name: "poff", effect: enums.MAGIC_EFFECT_POFF, closes: true},
		{name: "drawn blood", effect: enums.MAGIC_EFFECT_DRAW_BLOOD, closes: false, queued: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			removalTest(t, func(t *testing.T, s *removalSession) {
				p := s.p
				id := armTarget(p)
				if !tc.closes {
					p.r.timeout = 0
					p.r.start = time.Now().Add(-time.Second)
				}
				at := p.game.V.CreaturePos[id]
				effect := tc.effect
				if tc.queued {
					s.push(t, func(o *netmsg.OutputMessage) { putEffect(o, at, effect) })
					stopIdle(t, s)
				} else {
					s.armReply(t, 0xA1, func(o *netmsg.OutputMessage) { putEffect(o, at, effect) })
				}
				waits := watchReads(s)
				got := p.hit(id)
				if tc.closes {
					if got || p.r.result.Actions["attack"] != (actionCount{Sent: 1}) ||
						p.r.result.NoEffect["attack"] != 1 || p.r.result.NoEffectReason["attack"]["blocked"] != 1 ||
						len(p.r.result.DeadlineNotes) != 0 {
						t.Fatalf("attack=%+v noeffect=%v reason=%v notes=%v", p.r.result.Actions["attack"], p.r.result.NoEffect, p.r.result.NoEffectReason, p.r.result.DeadlineNotes)
					}
					wantReads(t, waits, p.r.timeout, readSlice)
					return
				}
				note := deadlineNote(t, p)
				if got || p.r.result.Actions["attack"] != (actionCount{Sent: 1}) ||
					p.r.result.NoEffect["attack"] != 0 || p.r.result.DeadlineApt["attack"] != 1 ||
					note.Action != "attack" || note.AtSeconds <= 0 || !hasOp(note.Ops, "attack") || !hasOp(note.Ops, "83") {
					t.Fatalf("attack=%+v noeffect=%v deadline=%v note=%+v", p.r.result.Actions["attack"], p.r.result.NoEffect, p.r.result.DeadlineApt, note)
				}
				wantReads(t, waits, p.r.timeout, bufferedFrameWait)
			})
		})
	}
}

func TestDeadlineNoteKeepsTheRecentOps(t *testing.T) {
	p := &realPlayer{
		account: account{character: "Lab Player 1"},
		r:       &realisticRun{start: time.Now().Add(-2 * time.Second)},
	}
	for _, name := range []string{"walk", "attack", "potion", "walk", "open_channel", "logout", "trade", "spell", "walk"} {
		p.rememberOp(name)
	}
	p.r.noteDeadlineApt(p.account.character, "walk", p.aptOps([]string{"6D"}))
	note := deadlineNote(t, p)
	want := []string{"attack", "potion", "walk", "open_channel", "logout", "trade", "spell", "walk", "6D"}
	if note.Character != "Lab Player 1" || note.Action != "walk" || note.AtSeconds <= 0 || p.r.result.DeadlineApt["walk"] != 1 ||
		len(note.Ops) != len(want) {
		t.Fatalf("note=%+v count=%v", note, p.r.result.DeadlineApt)
	}
	for i := range want {
		if note.Ops[i] != want[i] {
			t.Fatalf("ops=%v want=%v", note.Ops, want)
		}
	}
}

func deadlineNote(t *testing.T, p *realPlayer) deadlineAptNote {
	t.Helper()
	if len(p.r.result.DeadlineNotes) != 1 {
		t.Fatalf("notes=%v", p.r.result.DeadlineNotes)
	}
	return p.r.result.DeadlineNotes[0]
}

func hasOp(ops []string, want string) bool {
	for _, op := range ops {
		if op == want {
			return true
		}
	}
	return false
}

func watchReads(s *removalSession) *[]time.Duration {
	w := make([]time.Duration, 0, 2)
	c := s.client.Load()
	if c == nil {
		return &w
	}
	c.mu.Lock()
	c.reads = &w
	c.mu.Unlock()
	return &w
}

func stopIdle(t *testing.T, s *removalSession) {
	t.Helper()
	if !servertest.ExpireEmptyRead(s.pipe, true) {
		t.Fatal("idle read was not armed")
	}
}

func wantReads(t *testing.T, got *[]time.Duration, timeout time.Duration, want ...time.Duration) {
	t.Helper()
	if got == nil {
		t.Fatal("no reads recorded")
	}
	have := *got
	if len(have) != len(want) {
		t.Fatalf("reads=%v want=%v", have, want)
	}
	var sum time.Duration
	for i := range want {
		if have[i] != want[i] {
			t.Fatalf("reads=%v want=%v", have, want)
		}
		sum += have[i]
	}
	if timeout > 0 && sum >= timeout {
		t.Fatalf("reads %v reached %s", have, timeout)
	}
}

func TestDrawBloodOnTheTargetStaysApt(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		p.r.timeout = 0
		p.r.start = time.Now().Add(-time.Second)
		at := p.game.V.CreaturePos[id]
		s.push(t, func(o *netmsg.OutputMessage) { putEffect(o, at, enums.MAGIC_EFFECT_DRAW_BLOOD) })
		stopIdle(t, s)
		waits := watchReads(s)
		if p.hit(id) ||
			p.r.result.Actions["attack"] != (actionCount{Sent: 1}) ||
			p.r.result.NoEffect["attack"] != 0 || p.r.result.DeadlineApt["attack"] != 1 {
			t.Fatalf("attack=%+v noeffect=%v deadline=%v", p.r.result.Actions["attack"], p.r.result.NoEffect, p.r.result.DeadlineApt)
		}
		wantReads(t, waits, p.r.timeout, bufferedFrameWait)
		note := deadlineNote(t, p)
		if note.Character != p.account.character || note.Action != "attack" || note.AtSeconds <= 0 || !hasOp(note.Ops, "83") {
			t.Fatalf("note=%+v", note)
		}
	})
}

func TestDamageLineWinsOverEffectInTheSameRead(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		at := p.game.V.CreaturePos[id]
		s.armReply(t, 0xA1, func(o *netmsg.OutputMessage) {
			putEffect(o, at, enums.MAGIC_EFFECT_DRAW_BLOOD)
			o.PutU8(0xB4)
			o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
			o.PutString("You deal 5 damage to a rat.")
		})
		waits := watchReads(s)
		if !p.hit(id) || p.r.result.NoEffect["attack"] != 0 ||
			p.r.result.Actions["attack"] != (actionCount{Sent: 1, Confirmed: 1}) {
			t.Fatalf("attack=%+v noeffect=%v", p.r.result.Actions["attack"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestProtectionZoneCancelClosesTheHit(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		s.armReply(t, 0xA1, func(o *netmsg.OutputMessage) {
			putCancel(o, "This action is not permitted in a protection zone.")
		})
		waits := watchReads(s)
		if p.hit(id) || p.r.result.NoEffect["attack"] != 1 {
			t.Fatalf("attack=%+v noeffect=%v", p.r.result.Actions["attack"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestDeadTargetClosesWithoutTheDeadline(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		p.game.V.Creatures[id].Health = 0
		stopIdle(t, s)
		waits := watchReads(s)
		if p.hit(id) || p.r.result.NoEffect["attack"] != 1 || p.r.result.Actions["attack"].Confirmed != 0 {
			t.Fatalf("attack=%+v noeffect=%v", p.r.result.Actions["attack"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestCancelledWalkClosesOnCancelStep(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.rng = rand.New(rand.NewSource(1))
		p.r.timeout = 2 * time.Second
		s.armReply(t, firstStepOpcode, func(o *netmsg.OutputMessage) {
			o.PutU8(0xB5)
			o.PutU8(byte(position.EAST))
		})
		waits := watchReads(s)
		p.walk()
		if p.r.result.Actions["walk"] != (actionCount{Sent: 1}) || p.r.result.NoEffect["walk"] != 1 ||
			p.r.result.NoEffectReason["walk"]["cancel_step"] != 1 {
			t.Fatalf("walk=%+v noeffect=%v reason=%v", p.r.result.Actions["walk"], p.r.result.NoEffect, p.r.result.NoEffectReason)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestWalkDoneClassifiesTheStep(t *testing.T) {
	p := &realPlayer{game: &testclient.Game{V: &testclient.View{}}}
	small := byte(enums.MSG_STATUS_SMALL)
	cases := []struct {
		name    string
		event   testclient.Event
		removed bool
		want    bool
	}{
		{name: "cancel step", event: testclient.Event{Op: 0xB5, Dir: byte(position.EAST)}, want: true},
		{name: "blocked tile", event: testclient.Event{Op: 0xB4, Class: small, Text: "Sorry, not possible."}, want: true},
		{name: "no room", event: testclient.Event{Op: 0xB4, Class: small, Text: "There is not enough room."}, want: true},
		{name: "not invited", event: testclient.Event{Op: 0xB4, Class: small, Text: "You are not invited."}, want: true},
		{name: "protection zone", event: testclient.Event{Op: 0xB4, Class: small, Text: "You cannot enter a protection zone after attacking another player."}, want: true},
		{name: "enter pvp zone", event: testclient.Event{Op: 0xB4, Class: small, Text: "You cannot enter a pvp zone after attacking another player."}, want: true},
		{name: "leave pvp zone", event: testclient.Event{Op: 0xB4, Class: small, Text: "You cannot leave a pvp zone after attacking another player."}, want: true},
		{name: "exhaust is not a step", event: testclient.Event{Op: 0xB4, Class: small, Text: "You are exhausted."}, want: false},
		{name: "damage line", event: testclient.Event{Op: 0xB4, Class: byte(enums.MSG_STATUS_DEFAULT), Text: "You deal 5 damage to a rat."}, want: false},
		{name: "death window", event: testclient.Event{Op: 0x28}, want: true},
		{name: "relogin", event: testclient.Event{Op: 0x14, Text: "You are already logged in."}, want: true},
		{name: "other login refusal", event: testclient.Event{Op: 0x14, Text: "Invalid password."}, want: true},
		{name: "waiting list", event: testclient.Event{Op: 0x16, Text: "Too many players online.\nYou are at 2 place on the waiting list."}, want: true},
		{name: "empty read", want: false},
		{name: "removed player", removed: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p.game.V.Removed = tc.removed
			if got := p.walkDone(tc.event); got != tc.want {
				t.Fatalf("walkDone = %v, want %v", got, tc.want)
			}
		})
	}
}

func putSelfStep(o *netmsg.OutputMessage, from, dest position.Position) {
	o.PutU8(0x6D)
	o.PutPosition(from)
	o.PutU8(9)
	o.PutPosition(dest)
}

func TestWalkOutcomesCloseWithoutTheDeadline(t *testing.T) {
	cases := []struct {
		name        string
		timeout     time.Duration
		confirmed   bool
		noEffect    int
		deadlineApt int
		reply       func(*realPlayer) func(*netmsg.OutputMessage)
	}{
		{
			name: "blocked tile text", timeout: 2 * time.Second, noEffect: 1,
			reply: func(*realPlayer) func(*netmsg.OutputMessage) {
				return func(o *netmsg.OutputMessage) { putCancel(o, "Sorry, not possible.") }
			},
		},
		{
			name: "death window", timeout: 2 * time.Second, noEffect: 1,
			reply: func(*realPlayer) func(*netmsg.OutputMessage) {
				return func(o *netmsg.OutputMessage) { o.PutU8(0x28) }
			},
		},
		{
			name: "relogin", timeout: 2 * time.Second, noEffect: 1,
			reply: func(*realPlayer) func(*netmsg.OutputMessage) {
				return func(o *netmsg.OutputMessage) {
					o.PutU8(0x14)
					o.PutString("You are already logged in.")
				}
			},
		},
		{
			name: "waiting list", timeout: 2 * time.Second, noEffect: 1,
			reply: func(*realPlayer) func(*netmsg.OutputMessage) {
				return func(o *netmsg.OutputMessage) {
					o.PutU8(0x16)
					o.PutString("Too many players online.\nYou are at 2 place on the waiting list.")
					o.PutU8(60)
				}
			},
		},
		{
			name: "queued step at the deadline", timeout: 0, deadlineApt: 1,
		},
		{
			name: "exhaust then the step", timeout: 2 * time.Second, confirmed: true,
			reply: func(p *realPlayer) func(*netmsg.OutputMessage) {
				from := p.game.V.Pos
				dest := from
				dest.X++
				return func(o *netmsg.OutputMessage) {
					putCancel(o, "You are exhausted.")
					putSelfStep(o, from, dest)
				}
			},
		},
		{
			name: "step changes the square", timeout: 2 * time.Second, confirmed: true,
			reply: func(p *realPlayer) func(*netmsg.OutputMessage) {
				from := p.game.V.Pos
				dest := from
				dest.X++
				return func(o *netmsg.OutputMessage) { putSelfStep(o, from, dest) }
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			removalTest(t, func(t *testing.T, s *removalSession) {
				p := s.p
				p.rng = rand.New(rand.NewSource(1))
				p.r.timeout = tc.timeout
				if tc.reply != nil {
					s.armReply(t, firstStepOpcode, tc.reply(p))
				}
				stopIdle(t, s)
				waits := watchReads(s)
				p.walk()
				want := actionCount{Sent: 1}
				if tc.confirmed {
					want.Confirmed = 1
				}
				if p.r.result.Actions["walk"] != want || p.r.result.NoEffect["walk"] != tc.noEffect || p.r.result.DeadlineApt["walk"] != tc.deadlineApt {
					t.Fatalf("walk=%+v noeffect=%v deadline=%v", p.r.result.Actions["walk"], p.r.result.NoEffect, p.r.result.DeadlineApt)
				}
				probe := readSlice
				if tc.timeout == 0 {
					probe = bufferedFrameWait
				}
				wantReads(t, waits, tc.timeout, probe)
			})
		})
	}
}

func TestDescentAfterSameFloorStepConfirmsTheWalk(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.rng = rand.New(rand.NewSource(1))
		p.r.timeout = 0
		from := p.game.V.Pos
		stair := from
		stair.Y++
		s.push(t, func(o *netmsg.OutputMessage) {
			o.PutU8(0x6D)
			o.PutPosition(from)
			o.PutU8(9)
			o.PutPosition(stair)
			o.PutU8(0xBF)
			o.PutU8(0x67)
			o.PutU8(0)
			o.PutU8(0xFF)
			o.PutU8(0xFF)
			o.PutU8(0xFF)
			o.PutU8(0xFF)
			o.PutU8(0xF3)
			o.PutU8(0xFF)
			o.PutU8(0x66)
			o.PutU8(0x45)
			o.PutU8(0xFF)
			o.PutU8(0x67)
			o.PutU8(0x59)
			o.PutU8(0xFF)
		})
		stopIdle(t, s)
		waits := watchReads(s)
		p.walk()
		below := stair
		below.Z++
		if p.r.result.Actions["walk"] != (actionCount{Sent: 1, Confirmed: 1}) ||
			p.r.result.NoEffect["walk"] != 0 || p.r.result.DeadlineApt["walk"] != 0 || p.game.V.Pos != below {
			t.Fatalf("walk=%+v noeffect=%v deadline=%v pos=%v", p.r.result.Actions["walk"], p.r.result.NoEffect, p.r.result.DeadlineApt, p.game.V.Pos)
		}
		wantReads(t, waits, p.r.timeout, bufferedFrameWait)
	})
}

func TestBufferedStepIsNotAnAptDeadline(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.rng = rand.New(rand.NewSource(1))
		p.r.timeout = 0
		from := p.game.V.Pos
		dest := from
		dest.X++
		s.push(t, func(o *netmsg.OutputMessage) { putSelfStep(o, from, dest) })
		stopIdle(t, s)
		waits := watchReads(s)
		p.walk()
		if p.r.result.Actions["walk"] != (actionCount{Sent: 1, Confirmed: 1}) ||
			p.r.result.NoEffect["walk"] != 0 || p.r.result.DeadlineApt["walk"] != 0 {
			t.Fatalf("walk=%+v noeffect=%v deadline=%v", p.r.result.Actions["walk"], p.r.result.NoEffect, p.r.result.DeadlineApt)
		}
		wantReads(t, waits, p.r.timeout, bufferedFrameWait)
	})
}

func TestQuietAttackDeadlineStaysApt(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		p.r.timeout = 0
		p.r.start = time.Now().Add(-time.Second)
		stopIdle(t, s)
		waits := watchReads(s)
		if p.hit(id) ||
			p.r.result.Actions["attack"] != (actionCount{Sent: 1}) ||
			p.r.result.NoEffect["attack"] != 0 || p.r.result.DeadlineApt["attack"] != 1 {
			t.Fatalf("attack=%+v noeffect=%v deadline=%v", p.r.result.Actions["attack"], p.r.result.NoEffect, p.r.result.DeadlineApt)
		}
		wantReads(t, waits, p.r.timeout, bufferedFrameWait)
		note := deadlineNote(t, p)
		if note.Character != p.account.character || note.Action != "attack" || note.AtSeconds <= 0 || !hasOp(note.Ops, "attack") {
			t.Fatalf("note=%+v", note)
		}
	})
}

func TestRefusedLogoutKeepsTheAttemptTime(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.r.timeout = 2 * time.Second
		p.game.V.Containers = map[uint8]*testclient.Container{bagWindow: {}}
		s.armReply(t, 0x14, func(o *netmsg.OutputMessage) {
			putCancel(o, "You may not logout during or immediately after a fight!")
		})
		waits := watchReads(s)
		if p.hunterLogout() || p.hunterLogoutAt.IsZero() ||
			p.r.result.Actions["logout"] != (actionCount{Sent: 1}) || p.r.result.NoEffect["logout"] != 1 {
			t.Fatalf("at=%v logout=%+v noeffect=%v", p.hunterLogoutAt, p.r.result.Actions["logout"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, logoutProbe)
	})
}

func TestCancelTargetClosesTheHit(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		s.armReply(t, 0xA1, func(o *netmsg.OutputMessage) {
			o.PutU8(0xA3)
			o.PutU32(0)
		})
		waits := watchReads(s)
		if p.hit(id) || p.r.result.NoEffect["attack"] != 1 ||
			p.r.result.Actions["attack"] != (actionCount{Sent: 1}) {
			t.Fatalf("attack=%+v noeffect=%v", p.r.result.Actions["attack"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestStandOutsideMeleeClosesTheHit(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		p.game.V.CreaturePos[id] = position.Position{X: 104, Y: 100, Z: 7}
		stopIdle(t, s)
		waits := watchReads(s)
		if p.hit(id) || p.r.result.NoEffect["attack"] != 1 ||
			p.r.result.Actions["attack"].Confirmed != 0 {
			t.Fatalf("attack=%+v noeffect=%v", p.r.result.Actions["attack"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestDamageLineWinsWhenTheTargetStepsAway(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		p.game.V.CreaturePos[id] = position.Position{X: 104, Y: 100, Z: 7}
		s.armReply(t, 0xA1, func(o *netmsg.OutputMessage) {
			o.PutU8(0xB4)
			o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
			o.PutString("You deal 5 damage to a rat.")
		})
		waits := watchReads(s)
		if !p.hit(id) || p.r.result.NoEffect["attack"] != 0 ||
			p.r.result.Actions["attack"] != (actionCount{Sent: 1, Confirmed: 1}) {
			t.Fatalf("attack=%+v noeffect=%v", p.r.result.Actions["attack"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func putShownChannel(o *netmsg.OutputMessage, op byte, id uint16, name string) {
	o.PutU8(op)
	o.PutU16(id)
	if op == 0xAC {
		o.PutString(name)
	}
}

func TestOpenChannelConfirmsOnChannelPacket(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.r.timeout = 2 * time.Second
		s.armReply(t, 0x98, func(o *netmsg.OutputMessage) { putShownChannel(o, 0xAC, 5, "Game-Chat") })
		waits := watchReads(s)
		if !p.openChannel(5) || p.r.result.NoEffect["open_channel"] != 0 ||
			p.r.result.Actions["open_channel"] != (actionCount{Sent: 1, Confirmed: 1}) || p.game.V.Channels[5] != "Game-Chat" {
			t.Fatalf("open=%+v noeffect=%v channels=%v", p.r.result.Actions["open_channel"], p.r.result.NoEffect, p.game.V.Channels)
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestRuleReportOpensTheChannel(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.r.timeout = 2 * time.Second
		s.armReply(t, 0x98, func(o *netmsg.OutputMessage) { putShownChannel(o, 0xAE, 3, "") })
		waits := watchReads(s)
		if !p.openChannel(3) || p.r.result.NoEffect["open_channel"] != 0 ||
			p.r.result.Actions["open_channel"] != (actionCount{Sent: 1, Confirmed: 1}) {
			t.Fatalf("open=%+v noeffect=%v channels=%v", p.r.result.Actions["open_channel"], p.r.result.NoEffect, p.game.V.Channels)
		}
		if _, ok := p.game.V.Channels[3]; !ok {
			t.Fatal("report window was not recorded")
		}
		wantReads(t, waits, p.r.timeout, readSlice)
	})
}

func TestSilentChannelOpenIsNoEffect(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		// Nothing is queued. A zero timeout ends the read without a deadline.
		p.r.timeout = 0
		stopIdle(t, s)
		waits := watchReads(s)
		if p.openChannel(5) || p.r.result.NoEffect["open_channel"] != 1 ||
			p.r.result.Actions["open_channel"] != (actionCount{Sent: 1}) {
			t.Fatalf("open=%+v noeffect=%v", p.r.result.Actions["open_channel"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout, 0)
	})
}

func stageQueuedText(t *testing.T, s *removalSession, p *realPlayer) *[]time.Duration {
	t.Helper()
	p.r.timeout = 2 * time.Second
	s.push(t, func(o *netmsg.OutputMessage) {
		o.PutU8(0xB4)
		o.PutU8(byte(enums.MSG_STATUS_SMALL))
		o.PutString("queued")
	})
	stopIdle(t, s)
	return watchReads(s)
}

func channelPoll(p *realPlayer, waits *[]time.Duration, stage func()) (func(time.Duration, string) []testclient.Event, *[]time.Duration, *[]testclient.Event, *int) {
	asked := make([]time.Duration, 0, 2)
	var zero []testclient.Event
	extra := 0
	call := 0
	poll := func(wait time.Duration, name string) []testclient.Event {
		call++
		asked = append(asked, wait)
		before := len(*waits)
		if call == 2 && stage != nil {
			stage()
			before = len(*waits)
		}
		ev := p.poll(wait, name)
		if call == 2 {
			extra = len(*waits) - before
			zero = append([]testclient.Event(nil), ev...)
		}
		return ev
	}
	return poll, &asked, &zero, &extra
}

func TestChannelOpenAfterAnotherPacketIsNoEffect(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		waits := stageQueuedText(t, s, p)
		poll, asked, zero, extra := channelPoll(p, waits, func() {
			s.push(t, func(o *netmsg.OutputMessage) { putShownChannel(o, 0xAC, 5, "Game-Chat") })
		})
		if p.openChannelWithPoll(5, poll) || p.notice != "queued" || p.r.result.NoEffect["open_channel"] != 1 ||
			p.r.result.Actions["open_channel"].Confirmed != 0 {
			t.Fatalf("open=%+v noeffect=%v notice=%q", p.r.result.Actions["open_channel"], p.r.result.NoEffect, p.notice)
		}
		if _, ok := p.game.V.Channels[5]; ok {
			t.Fatal("zero wait copied the next frame")
		}
		if len(*zero) != 0 || *extra != 1 {
			t.Fatalf("zero=%+v socketReads=%d", *zero, *extra)
		}
		wantReads(t, asked, p.r.timeout, readSlice, 0)
		wantReads(t, waits, p.r.timeout, readSlice, 0)
		evs, err := p.game.RecvFor(time.Second)
		if err != nil || len(evs) != 1 || evs[0].Op != 0xAC || evs[0].Channel != 5 || p.game.V.Channels[5] != "Game-Chat" {
			t.Fatalf("leftover=%+v err=%v channels=%v", evs, err, p.game.V.Channels)
		}
	})
}

func TestChannelOpenReadsQueuedEventsWithNoWait(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		waits := stageQueuedText(t, s, p)
		poll, asked, zero, extra := channelPoll(p, waits, func() {
			c := s.client.Load()
			c.mu.Lock()
			saved := c.reads
			c.reads = nil
			c.mu.Unlock()
			s.push(t, func(o *netmsg.OutputMessage) { putShownChannel(o, 0xAC, 5, "Game-Chat") })
			if err := p.game.Service(time.Second); err != nil {
				t.Fatal(err)
			}
			delete(p.game.V.Channels, 5)
			s.push(t, func(o *netmsg.OutputMessage) {
				o.PutU8(0xB4)
				o.PutU8(byte(enums.MSG_STATUS_CONSOLE_BLUE))
				o.PutString("later")
			})
			c.mu.Lock()
			c.reads = saved
			c.mu.Unlock()
		})
		if !p.openChannelWithPoll(5, poll) || p.notice != "queued" || p.r.result.NoEffect["open_channel"] != 0 ||
			p.r.result.Actions["open_channel"] != (actionCount{Sent: 1, Confirmed: 1}) {
			t.Fatalf("open=%+v noeffect=%v notice=%q channels=%v", p.r.result.Actions["open_channel"], p.r.result.NoEffect, p.notice, p.game.V.Channels)
		}
		if *extra != 0 || len(*zero) != 1 || (*zero)[0].Op != 0xAC || (*zero)[0].Channel != 5 {
			t.Fatalf("zero=%+v socketReads=%d", *zero, *extra)
		}
		wantReads(t, asked, p.r.timeout, readSlice, 0)
		wantReads(t, waits, p.r.timeout, readSlice)
		evs, err := p.game.RecvFor(time.Second)
		if err != nil || len(evs) != 1 || evs[0].Text != "later" {
			t.Fatalf("leftover=%+v err=%v", evs, err)
		}
	})
}

func TestArmedReplyFollowsTheObservedOpcode(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		id := armTarget(p)
		s.armReply(t, 0xA1, func(o *netmsg.OutputMessage) {
			o.PutU8(0xB4)
			o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
			o.PutString("You deal 5 damage to a rat.")
		})
		if s.replies.Load() != 0 || p.r.result.Actions["attack"].Confirmed != 0 {
			t.Fatalf("before: frames=%d confirmed=%d", s.replies.Load(), p.r.result.Actions["attack"].Confirmed)
		}
		if err := p.game.StopWalk(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if s.replies.Load() != 0 || p.r.result.Actions["attack"].Confirmed != 0 {
			t.Fatalf("wrong opcode: frames=%d confirmed=%d", s.replies.Load(), p.r.result.Actions["attack"].Confirmed)
		}
		if !p.hit(id) || s.replies.Load() != 1 ||
			p.r.result.Actions["attack"] != (actionCount{Sent: 1, Confirmed: 1}) {
			t.Fatalf("hit frames=%d attack=%+v", s.replies.Load(), p.r.result.Actions["attack"])
		}
		if err := p.game.Attack(id); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if s.replies.Load() != 1 || p.r.result.Actions["attack"].Confirmed != 1 {
			t.Fatalf("repeat frames=%d attack=%+v", s.replies.Load(), p.r.result.Actions["attack"])
		}
	})
}

func TestRemovedPlayerDoesNotWaitForTheChannel(t *testing.T) {
	removalTest(t, func(t *testing.T, s *removalSession) {
		p := s.p
		p.r.timeout = 2 * time.Second
		p.game.V.Removed = true
		stopIdle(t, s)
		waits := watchReads(s)
		if p.openChannel(5) || p.r.result.NoEffect["open_channel"] != 1 ||
			p.r.result.Actions["open_channel"] != (actionCount{Sent: 1}) {
			t.Fatalf("open=%+v noeffect=%v", p.r.result.Actions["open_channel"], p.r.result.NoEffect)
		}
		wantReads(t, waits, p.r.timeout)
	})
}
