// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
)

func TestRealisticMixAndCurve(t *testing.T) {
	mix := mixProfiles(100, 77)
	if !slices.Equal(mix, mixProfiles(100, 77)) || slices.Equal(mix, mixProfiles(100, 78)) {
		t.Fatal("seed must determine the account assignment")
	}
	count := make(map[profile]int)
	for _, p := range mix {
		count[p]++
	}
	want := map[profile]int{hunter: 40, merchant: 20, social: 15, churn: 25}
	if !reflect.DeepEqual(count, want) {
		t.Fatalf("profiles: %v", count)
	}
	for n := 1; n <= 1000; n++ {
		if len(mixProfiles(n, 0)) != n {
			t.Fatalf("profile count for %d", n)
		}
	}
	o := options{bots: 100, ramp: 4, duration: 24 * time.Hour, realisticOptions: realisticOptions{diurnal: true}}
	for i, want := range []int{25, 63, 100, 63, 25} {
		if got := population(o, time.Duration(i)*6*time.Hour); got != want {
			t.Fatalf("cycle step %d: %d, want %d", i, got, want)
		}
	}
	o.burstSize, o.burstEvery = 20, time.Hour
	if population(o, time.Hour) != 46 || population(o, time.Hour+20*time.Second) != 26 {
		t.Fatal("burst must increase the concurrent target in the paced window")
	}
	if _, err := realisticAddress("198.51.100.11:7171"); err == nil {
		t.Fatal("documentation address accepted")
	}
	privateAddr := netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, 0, 1}), 7171)
	if _, err := realisticAddress(privateAddr.String()); err != nil {
		t.Fatal(err)
	}
}

func TestRealisticLedger(t *testing.T) {
	// A coarse clock reports zero for work that finishes inside one tick.
	// An origin one second back keeps a recorded instant distinct from an unset one.
	r := &realisticRun{catalog: realisticCatalog(t), start: time.Now().Add(-time.Second)}
	p := &realPlayer{r: r, account: account{character: "Ledger Tester"}, logins: 4}
	r.result.Conservation.NetNPCItems = make(stock)
	p.reconcileBank("deposit", stock{300: -8}, 8, 8, true, true)
	p.compare("trade", "exchange", "combined stock", stock{300: 3, 303: 1}, nil)
	p.compare("depot", "store", "", stock{303: -1}, nil)
	p.reconcile(ledgerMismatch{Action: "npc", GoldDelta: -5, ItemDelta: stock{7636: 1}, WantGold: -5, WantItems: stock{7636: 1}}, false)
	p.reconcile(ledgerMismatch{Action: "npc", GoldDelta: 4, ItemDelta: stock{7636: -2}, WantGold: 5, WantItems: stock{7636: -1}}, false)
	p.compare("hunter", "loot", "", stock{300: 1}, stock{300: 2})
	l := &r.result.Conservation
	l.finish()
	if l.GoldMismatch != 2 || l.ItemMismatch != 4 || l.BankGoldMismatch != 0 || l.NetNPCGold != 0 || len(l.NetNPCItems) != 0 || l.clean() {
		t.Fatalf("unbalanced ledger: %+v", l)
	}
	m := l.FirstMismatch
	if m == nil || m.Action != "trade" || m.Stage != "exchange" || m.Character != p.account.character ||
		m.Player != p.account.character || m.SessionLogin != 4 || m.Item != 7636 || m.Delta != 1 ||
		m.AtSeconds <= 0 || m.Dead || m.GoldDelta != 3 || m.WantGold != 0 || m.ItemDelta[7636] != 1 || m.Note == "" {
		t.Fatalf("first mismatch: %+v", m)
	}
	if len(l.Mismatches) != 4 || l.MismatchesOmitted != 0 || l.Mismatches[0].Player != p.account.character {
		t.Fatalf("mismatch list: %d %+v", len(l.Mismatches), l.Mismatches)
	}
	capped := &realisticRun{start: time.Now()}
	other := &realPlayer{r: capped, account: account{character: "Cap"}}
	for range maxMismatches + 2 {
		other.reconcile(ledgerMismatch{Action: "hunter", Stage: "idle", ItemDelta: stock{1: 1}}, true)
	}
	if cl := capped.result.Conservation; len(cl.Mismatches) != maxMismatches || cl.MismatchesOmitted != 2 ||
		cl.HunterMismatch != maxMismatches+2 || cl.FirstMismatch == nil || cl.FirstMismatch.Player != other.account.character {
		t.Fatalf("cap list=%d omitted=%d count=%d", len(cl.Mismatches), cl.MismatchesOmitted, cl.HunterMismatch)
	}
	if n, ok := bankAmount("Your account balance is 10,000 gold coins."); !ok || n != 10000 {
		t.Fatalf("bank balance: %d, %v", n, ok)
	}
	if _, ok := bankAmount("Do you want to withdraw 10 gold coins?"); ok {
		t.Fatal("prompt mistaken for balance")
	}
}

func TestRealisticHunterRespawnStock(t *testing.T) {
	catalog := realisticCatalog(t)
	for _, tc := range []struct {
		name          string
		gold          uint8
		item          uint16
		wantDeathGold int64
		wantMismatch  int
	}{
		{name: "losses", gold: 1, item: 303, wantDeathGold: 1},
		{name: "gained gold", gold: 3, item: 303, wantMismatch: 1},
		{name: "gained item", gold: 1, item: 302, wantDeathGold: 1, wantMismatch: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &realisticRun{catalog: catalog, start: time.Now()}
			l := &r.result.Conservation
			l.DeathLosses = make(stock)
			view := &testclient.View{Containers: map[uint8]*testclient.Container{
				bagWindow: {Items: []testclient.Item{{ClientID: 300, Count: tc.gold}, {ClientID: tc.item}}},
			}}
			p := &realPlayer{r: r, game: &testclient.Game{V: view}, deathStock: stock{300: 2, 303: 2}}
			p.hunterBaseline()
			p.hunterBaseline()
			l.finish()
			wantLost := int64(1)
			if tc.item != 303 {
				wantLost = 2
			}
			if l.HunterMismatch != tc.wantMismatch || l.ItemMismatch != tc.wantMismatch || l.clean() != (tc.wantMismatch == 0) ||
				l.DeathGold != tc.wantDeathGold || !reflect.DeepEqual(l.DeathLosses, stock{7636: wantLost}) {
				t.Fatalf("respawn ledger: %+v", l)
			}
			if tc.wantMismatch != 0 && (l.FirstMismatch == nil || l.FirstMismatch.Action != "hunter_respawn") {
				t.Fatalf("respawn mismatch: %+v", l.FirstMismatch)
			}
		})
	}
}

func TestRealisticRefusalDetails(t *testing.T) {
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	for _, tc := range []struct{ mode, category, detail string }{
		{"refused", "login_refused", "recusado (0x0A): fixture refused"},
		{"login-refused-0b", "login_refused", "recusado (0x0B): fixture refused"},
		{"game-refused", "game_refused", "recusado (0x14): fixture refused"},
		{"game-queued", "game_refused", "recusado (0x16): fixture queued"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			addr := loadgenFixture(t, tc.mode, a, new(atomic.Int32))
			p := realisticFixturePlayer(t, addr, a, nil)
			p.r.start = time.Now().Add(-time.Second)
			for range 4 {
				p.r.pacer.grants <- struct{}{}
			}
			for range 2 {
				p.login()
			}
			data, err := json.Marshal(p.r.result)
			if err != nil {
				t.Fatal(err)
			}
			var got realisticReport
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if got.Refusals != 2 || got.FirstFailure == nil || got.FirstFailure.Category != tc.category ||
				got.FirstFailure.Detail != tc.detail || got.FirstFailure.AtSeconds <= 0 ||
				got.FirstFailure.AtSeconds > time.Since(p.r.start).Seconds() ||
				len(got.FailureDetails) != 2 || got.FailureDetails[1].Detail != tc.detail ||
				got.FailureDetails[1].Operation != "login" || got.FailureDetails[1].Character != a.character ||
				bytes.Contains(data, []byte(a.name)) || bytes.Contains(data, []byte(`"account"`)) {
				t.Fatalf("report: %s", data)
			}
		})
	}
}

func TestRealisticFailureDetailsBounded(t *testing.T) {
	a := account{"Fixture Account", "fixture-secret", "Fixture Character"}
	p := realisticFixturePlayer(t, "", a, nil)
	p.r.start = time.Now().Add(-time.Second)
	p.profile = churn
	p.recordFailure("unexpected_disconnect", "walk", "server canceled movement", io.EOF)
	for range maxFailureDetails + 1 {
		p.recordFailure("shop_send", "sell", a.password+" "+a.name,
			errors.New(a.name+" "+a.password+" "+strings.Repeat("x", 2048)))
	}

	data, err := json.Marshal(p.r.result)
	if err != nil {
		t.Fatal(err)
	}
	var got realisticReport
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.FailureDetailsTruncated != 2 || len(got.FailureDetails) != maxFailureDetails ||
		got.Failures["shop_send"] != maxFailureDetails+1 || got.Losses != 1 || got.Refusals != 0 ||
		got.FirstFailure == nil || got.FailureDetails[0] != *got.FirstFailure ||
		bytes.Contains(data, []byte(a.password)) || bytes.Contains(data, []byte(a.name)) {
		t.Fatalf("failure count=%v, stored=%d, truncated=%d, losses=%d, refusals=%d",
			got.Failures, len(got.FailureDetails), got.FailureDetailsTruncated, got.Losses, got.Refusals)
	}
	first, second := got.FailureDetails[0], got.FailureDetails[1]
	if first.Operation != "walk" || first.Phase != "realistic" || first.Profile != churn ||
		first.Character != a.character || first.Error != "EOF" || first.ErrorClass != "EOF" ||
		first.Detail != "server canceled movement" ||
		first.AtSeconds <= 0 || second.AtSeconds < first.AtSeconds || second.Operation != "sell" ||
		len(second.Error) != 1024 || second.Detail != "[redacted] [redacted]" {
		t.Fatal("failure details lost their operation, time, error, or server message")
	}
	for _, tc := range []struct {
		name, class string
		err         error
	}{
		{name: "pipe", class: "EPIPE", err: syscall.EPIPE},
		{name: "reset", class: "ECONNRESET", err: syscall.ECONNRESET},
		{name: "eof", class: "EOF", err: io.EOF},
		{name: "other", class: "", err: errors.New("reset by policy")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := realisticFixturePlayer(t, "", account{character: "Class"}, nil)
			q.recordFailure("unexpected_disconnect", "walk", "", tc.err)
			if got := q.r.result.FailureDetails[0].ErrorClass; got != tc.class {
				t.Fatalf("class %q", got)
			}
		})
	}
}

func TestRealisticGMKeepaliveAndReconnect(t *testing.T) {
	const warning = "You have been idle for 14 minutes, you will be disconnected in one minute if you are still idle."
	const refused = "Could not execute raid. (Raid does not exist or other raid is already running)"
	a := account{"fixture-gm", "fixture-secret", "Fixture GM"}
	for _, mode := range []string{"keepalive", "same-session", "reconnect", "reload-interrupted", "raid-interrupted", "raid-refused"} {
		t.Run(mode, func(t *testing.T) {
			var turns, saves atomic.Int32
			var first atomic.Pointer[server.Conn]
			keptAlive := make(chan struct{})
			raid := make(chan struct{}, 1)
			// One slot: a later turn is only a wake-up to read the counter again.
			turnedAfterRaid := make(chan struct{}, 1)
			var raidSeen atomic.Bool
			addr, _, _ := maintenanceFixture(t, account{}, a, true, nil, func(c *server.Conn, msg *netmsg.NetworkMessage) {
				switch msg.GetU8() {
				case 0x14:
					c.Close()
				case 0x6F, 0x70:
					if c == first.Load() && turns.Add(1) == 2 {
						close(keptAlive)
					}
					if raidSeen.Load() {
						select {
						case turnedAfterRaid <- struct{}{}:
						default:
						}
					}
				case 0x96:
					if msg.GetU8() != byte(enums.SPEAK_SAY) {
						return
					}
					send := func(class enums.MessageClasses, text string) {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xB4)
							o.PutU8(byte(class))
							o.PutString(text)
						})
					}
					switch msg.GetString() {
					case "/save":
						saves.Add(1)
						first.Store(c)
						if mode == "reconnect" {
							send(enums.MSG_STATUS_WARNING, warning)
							c.Close()
						}
					case "/reload monsters":
						originalSession := c == first.Load()
						if mode == "reload-interrupted" && originalSession {
							c.Close()
							return
						}
						if mode != "reload-interrupted" && originalSession == (mode == "reconnect") {
							send(enums.MSG_STATUS_CONSOLE_BLUE, "Failed to reload.")
							return
						}
						send(enums.MSG_STATUS_CONSOLE_BLUE, "Reloading monsters...")
						send(enums.MSG_STATUS_CONSOLE_BLUE, "Reloaded successfully.")
					case "/raid Fixture":
						if mode == "raid-interrupted" && c == first.Load() {
							c.Close()
							return
						}
						reply := "Raid started."
						if mode == "raid-refused" {
							reply = refused
						}
						send(enums.MSG_STATUS_CONSOLE_BLUE, reply)
						// The read loop handles the next packet only after this
						// returns, so the following turn is the one sent after
						// the profile records the reply.
						raidSeen.Store(true)
						select {
						case raid <- struct{}{}:
						default:
						}
					}
				}
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := realisticFixturePlayer(t, addr, a, nil).r
			r.pacer.ctx = ctx
			r.opsEvery, r.raid = 120*time.Millisecond, "Fixture"
			if mode == "keepalive" {
				// Observe keepalives on the save connection without racing the next command timer.
				r.opsEvery = time.Hour
			}
			for range 4 {
				r.pacer.grants <- struct{}{}
			}
			var worker sync.WaitGroup
			worker.Go(func() { r.operate(ctx, a, 25*time.Millisecond) })
			defer func() { cancel(); worker.Wait() }()
			if mode == "keepalive" {
				select {
				case <-keptAlive:
				case <-time.After(3 * time.Second):
					t.Fatal("GM did not send two keepalives on the save connection")
				}
				cancel()
				worker.Wait()
				if saves.Load() != 1 || len(r.result.FailureDetails) != 0 {
					t.Fatalf("save=%d, failures=%+v", saves.Load(), r.result.FailureDetails)
				}
				return
			}
			select {
			case <-raid:
			case <-time.After(3 * time.Second):
				t.Fatal("GM did not execute /raid")
			}
			wantReload, wantRaid := actionCount{Sent: 1, Confirmed: 1}, actionCount{Sent: 1, Confirmed: 1}
			switch mode {
			case "reload-interrupted":
				wantReload.Sent++
			case "raid-interrupted":
				wantRaid.Sent++
			case "raid-refused":
				wantRaid.Confirmed = 0
			}
			// The profile stores the raid result before it turns again.
			// The turn is the signal; the deadline only fails the test.
			lost := failGuard(t)
			for {
				r.mu.Lock()
				got := r.result.Actions["raid"]
				r.mu.Unlock()
				if got == wantRaid {
					break
				}
				select {
				case <-turnedAfterRaid:
				case <-lost:
					t.Fatalf("raid = %+v, want %+v", got, wantRaid)
				}
			}
			cancel()
			worker.Wait()
			if got := r.result.Actions["raid"]; got != wantRaid {
				t.Fatalf("raid = %+v, want %+v", got, wantRaid)
			}

			got := r.result
			if saves.Load() != 1 || got.Actions["reload"] != wantReload || got.Actions["raid"] != wantRaid {
				t.Fatalf("save=%d, reload=%+v, raid=%+v, failures=%+v", saves.Load(), got.Actions["reload"], got.Actions["raid"], got.FailureDetails)
			}
			switch mode {
			case "reconnect":
				if len(got.FailureDetails) != 1 {
					t.Fatalf("raid=%+v, failures=%+v", got.Actions["raid"], got.FailureDetails)
				}
				failure := got.FailureDetails[0]
				if failure.Category != "unexpected_disconnect" || failure.Profile != "gm" ||
					failure.Operation != "reload" || failure.Character != a.character || failure.Detail != warning ||
					!strings.Contains(failure.Error, "EOF") {
					t.Fatalf("lost idle disconnect evidence: %+v", failure)
				}
			case "reload-interrupted", "raid-interrupted":
				op, _, _ := strings.Cut(mode, "-")
				if got.Losses != 1 || len(got.FailureDetails) != 2 ||
					got.FailureDetails[0].Category != "unexpected_disconnect" || got.FailureDetails[0].Operation != op ||
					got.FailureDetails[1].Category != "ops_command_indeterminate" || got.FailureDetails[1].Operation != op {
					t.Fatalf("interrupted %s: losses=%d, failures=%+v", op, got.Losses, got.FailureDetails)
				}
			case "raid-refused":
				if len(got.FailureDetails) != 1 ||
					got.FailureDetails[0].Detail != refused {
					t.Fatalf("raid=%+v, failures=%+v", got.Actions["raid"], got.FailureDetails)
				}
			default:
				if len(got.FailureDetails) != 0 {
					t.Fatalf("raid=%+v, failures=%+v", got.Actions["raid"], got.FailureDetails)
				}
			}
		})
	}
}

func TestHunterStillDeadAtCutoffIsNamed(t *testing.T) {
	r := &realisticRun{result: realisticReport{report: report{Actions: map[string]actionCount{}}}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dead := &realPlayer{r: r, profile: hunter, dead: true, account: account{character: "Lab Player 9"}}
	back := &realPlayer{r: r, profile: hunter, account: account{character: "Lab Player 2"}}
	other := &realPlayer{r: r, profile: merchant, dead: true, account: account{character: "Lab Player 3"}}
	r.group(ctx, []*realPlayer{back, dead, other})
	if !slices.Equal(r.result.DeadAtDeadline, []string{"Lab Player 9"}) {
		t.Fatalf("deadline %v", r.result.DeadAtDeadline)
	}
}

func TestRealisticXlogCounters(t *testing.T) {
	a := account{"fixture-churn", "fixture-secret", "Fixture Churn"}
	for _, mode := range []string{"confirmed", "named_target", "no_target", "no_damage", "closes_gap", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				netw := servertest.New()
				var logouts, attacks, walks atomic.Int32
				var packets []func(*server.Conn, byte)
				if mode == "no_damage" {
					packets = append(packets, func(c *server.Conn, op byte) {
						switch op {
						case 0x14:
							logouts.Add(1)
							c.Close()
						case 0xA1:
							attacks.Add(1)
							put(c, func(o *netmsg.OutputMessage) {
								o.PutU8(0xB4)
								o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
								o.PutString("You deal 3 damage to an unrelated creature.")
							})
						}
					})
				}
				if mode == "blocked" {
					packets = append(packets, func(c *server.Conn, op byte) {
						switch op {
						case 0x14:
							logouts.Add(1)
							c.Close()
						case 0x65, 0x66, 0x67, 0x68:
							walks.Add(1)
						case 0xA1:
							attacks.Add(1)
						}
					})
				}
				fixture, target := "xlog", "Training Monk"
				if mode == "named_target" {
					fixture, target = "xlog-named", "The Old Widow"
				}
				addr := loadgenListen(t, netw, fixture, a, &logouts, packets...)
				p := realisticFixturePlayer(t, addr, a, nil)
				r := p.r
				p.profile, p.rng = churn, rand.New(rand.NewSource(1))
				r.target, r.duration, r.timeout = target, time.Hour, 80*time.Millisecond
				r.sessionMin, r.sessionMax = 10*time.Minute, 90*time.Minute
				if mode == "no_target" {
					r.target = "Missing Target"
				}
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
				if time.Until(p.until) > 10*time.Minute {
					t.Fatalf("first xlog session expires too late: %v", time.Until(p.until))
				}
				if mode == "closes_gap" || mode == "blocked" {
					dy := uint16(0)
					if mode == "blocked" {
						dy = 2
					}
					for id, pos := range p.game.V.CreaturePos {
						if id>>30 == 1 {
							p.game.V.CreaturePos[id] = position.New(pos.X+4, pos.Y+dy, pos.Z)
						}
					}
				}
				bot := p.game.V.Pos
				creature, have := position.Position{}, false
				for id, pos := range p.game.V.CreaturePos {
					if id>>30 == 1 {
						creature, have = pos, true
					}
				}
				p.expireChurn()

				want := xlogCount{}
				attempt := xlogAttempt{Character: a.character, TargetDist: -1}
				attempt.Pos, attempt.TargetDist, attempt.VisibleRotworms, attempt.InRange = expectXlogPlace(bot, creature, have, mode)
				if mode != "no_target" {
					attempt.TargetVisible = true
					want.TargetVisible = 1
					if mode != "blocked" {
						want.Eligible = 1
						attempt.AttackSent = true
					}
				}
				if mode == "confirmed" || mode == "named_target" || mode == "closes_gap" {
					want.DamageConfirmed, want.Executed = 1, 1
					attempt.Damage = true
				}
				if mode == "no_damage" {
					attempt.Deadline = true
				}
				got := r.result.Xlog
				attempts := got.Attempts
				got.Attempts = nil
				if !reflect.DeepEqual(got, want) || len(attempts) != 1 || attempts[0] != attempt {
					t.Fatalf("before reconnect: got %+v attempts %+v, want %+v attempt %+v", got, attempts, want, attempt)
				}
				if mode == "confirmed" || mode == "named_target" || mode == "closes_gap" {
					if logouts.Load() != 0 || r.result.Actions["xlog"] != (actionCount{Sent: 1}) {
						t.Fatalf("xlog sent a logout or confirmed prematurely: %+v", r.result.Actions)
					}
					p.login()
					want.Confirmed = 1
					got = r.result.Xlog
					got.Attempts = nil
					if p.game == nil || !reflect.DeepEqual(got, want) || r.result.Actions["xlog"] != (actionCount{Sent: 1, Confirmed: 1}) {
						t.Fatalf("after reconnect: counters=%+v, actions=%+v", r.result.Xlog, r.result.Actions)
					}
				} else if logouts.Load() != 1 || (mode == "no_damage" && attacks.Load() != 1) ||
					(mode == "blocked" && (walks.Load() != 2 || attacks.Load() != 0)) {
					t.Fatalf("fallback: attacks=%d logouts=%d walks=%d", attacks.Load(), logouts.Load(), walks.Load())
				}
			})
		})
	}
}

func expectXlogPlace(bot, creature position.Position, have bool, mode string) (tilePos, int, int, bool) {
	end := bot
	if !have || mode == "no_target" {
		return tilePos{X: end.X, Y: end.Y, Z: end.Z}, -1, 0, false
	}
	if mode == "closes_gap" {
		for steps := 0; steps < 16 && chebyshev(end, creature) > 1; steps++ {
			dir, ok := directionToward(end, creature)
			if !ok {
				break
			}
			end = end.Add(dirStep(dir))
		}
	}
	dist := chebyshev(end, creature)
	return tilePos{X: end.X, Y: end.Y, Z: end.Z}, dist, 1, dist <= meleeReach
}

func dirStep(dir position.Direction) position.Position {
	switch dir {
	case position.NORTH:
		return position.Position{Y: 0xffff}
	case position.EAST:
		return position.Position{X: 1}
	case position.SOUTH:
		return position.Position{Y: 1}
	default:
		return position.Position{X: 0xffff}
	}
}

func TestXlogAttemptJSONKeepsTheReachFields(t *testing.T) {
	raw, err := json.Marshal(xlogAttempt{
		Character: "A", Pos: tilePos{X: 1, Y: 2, Z: 3}, TargetDist: 1, VisibleRotworms: 4, InRange: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	pos, _ := got["pos"].(map[string]any)
	if pos["x"] != float64(1) || pos["y"] != float64(2) || pos["z"] != float64(3) ||
		got["target_dist"] != float64(1) || got["visible_rotworms"] != float64(4) || got["in_range"] != true {
		t.Fatalf("reach fields: %s", raw)
	}
	// Reach is chosen before the snapshot. A creature that has already
	// left the screen keeps distance unknown and keeps that reach bit.
	missing, err := json.Marshal(xlogAttempt{
		Character: "A", Pos: tilePos{X: 1, Y: 2, Z: 3}, TargetDist: -1, InRange: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(missing, &got); err != nil {
		t.Fatal(err)
	}
	if got["target_dist"] != float64(-1) || got["in_range"] != true {
		t.Fatalf("missing target: %s", missing)
	}
	attempts := []xlogAttempt{{InRange: true}, {}, {InRange: true}}
	if inRangeCount(attempts) != 2 {
		t.Fatalf("eligible %d", inRangeCount(attempts))
	}
}

func TestXlogScheduleClearsTheFightFloor(t *testing.T) {
	short := &realisticRun{options: options{
		bots: 8, ramp: 1, duration: 53 * time.Minute, timeout: 5 * time.Second, target: "Rotworm",
		realisticOptions: realisticOptions{sessionMin: 2 * time.Minute, sessionMax: 6 * time.Minute, thinkMax: 2200 * time.Millisecond},
	}}
	capAt, ok := short.xlogSessionCap()
	fight := short.duration - xlogLoginBlackout(short.duration)
	bots := churnCount(short.bots)
	args := []time.Duration{fight, capAt, short.thinkMax, short.timeout, short.xlogStartSkew()}
	got := xlogAttemptCount(args[0], args[1], args[2], args[3], args[4], bots)
	uncapped := xlogAttemptCount(fight, short.sessionMax, short.thinkMax, short.timeout, short.xlogStartSkew(), bots)
	atMin := xlogAttemptCount(fight, short.sessionMin, short.thinkMax, short.timeout, short.xlogStartSkew(), bots)
	if !ok || fight != 2870*time.Second || xlogLoginBlackout(short.duration) != 310*time.Second ||
		bots != 2 || capAt != 171875000000 || got != 12 || uncapped != 6 || atMin != 16 {
		t.Fatalf("cap=%s ok=%v fight=%s blackout=%s bots=%d attempts=%d uncapped=%d min=%d",
			capAt, ok, fight, xlogLoginBlackout(short.duration), bots, got, uncapped, atMin)
	}
	long := &realisticRun{options: options{
		bots: 8, ramp: 1, duration: 2 * time.Hour, timeout: 5 * time.Second, target: "Rotworm",
		realisticOptions: realisticOptions{sessionMin: 8 * time.Minute, sessionMax: 20 * time.Minute, thinkMax: 2200 * time.Millisecond},
	}}
	if _, capped := long.xlogSessionCap(); capped {
		t.Fatal("a window that cannot host the floor changed the session mix")
	}
}

func TestRealisticMaintenanceRetrySessionTimeout(t *testing.T) {
	player := account{"soak-account", "soak-password", "Soak Hunter"}
	addr, _, entries := maintenanceFixture(t, player, account{}, true, nil)
	p := realisticFixturePlayer(t, addr, player, nil)
	r := p.r
	r.timeout = 2 * time.Second
	r.saveStart = time.Now()
	r.saveUntil = r.saveStart.Add(time.Second)
	// The session arms now+timeout. That has to land after the save window,
	// or the post-retry read expires with the window while the echo is prompt.
	deadlines := &gameDeadlines{}
	r.pacer.ctx = testclient.WithConnDial(t.Context(), func(dialAddr string, src net.IP) (net.Conn, error) {
		if dialAddr == addr {
			return nil, testclient.ErrDialSkipped
		}
		d := net.Dialer{Timeout: r.timeout}
		if src != nil {
			d.LocalAddr = &net.TCPAddr{IP: src}
		}
		c, err := d.DialContext(t.Context(), "tcp", dialAddr)
		if err != nil {
			return nil, err
		}
		return &gameDeadlineConn{Conn: c, log: deadlines}, nil
	})
	for range 3 {
		r.pacer.grants <- struct{}{}
	}
	p.login()
	if p.game == nil {
		t.Fatalf("retry did not enter game: %+v", r.result.FirstFailure)
	}
	defer p.game.Close()
	if entries.Load() != 2 || r.result.Actions["login_maintain_retry"].Sent != 1 {
		t.Fatal("expected admission on the first maintenance retry")
	}
	deadlines.arm()
	if err := p.game.Say(enums.SPEAK_SAY, "post-retry"); err != nil {
		t.Fatal(err)
	}
	events, err := p.game.Recv()
	if err != nil || len(events) != 1 || events[0].Text != "post-retry" {
		t.Fatalf("post-retry reply: events=%+v, err=%v", events, err)
	}
	read, write, late := deadlines.armedAfter(r.saveUntil)
	if read == 0 || write == 0 || len(late) != 0 {
		t.Fatalf("session deadlines read=%d write=%d late=%v window=%s", read, write, late, r.saveUntil)
	}
}

// gameDeadlineConn records deadlines armed on the game socket after login.
// A deadline at the save window would expire the post-retry read while the
// echo is still on time, so every armed deadline has to outlive that window.
type gameDeadlines struct {
	mu    sync.Mutex
	armed bool
	read  int
	write int
	at    []time.Time
}

func (g *gameDeadlines) arm() {
	g.mu.Lock()
	g.armed = true
	g.mu.Unlock()
}

func (g *gameDeadlines) note(read, write bool, at time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.armed {
		return
	}
	g.at = append(g.at, at)
	if read {
		g.read++
	}
	if write {
		g.write++
	}
}

func (g *gameDeadlines) armedAfter(limit time.Time) (read, write int, late []time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, at := range g.at {
		if !at.After(limit) {
			late = append(late, at)
		}
	}
	return g.read, g.write, late
}

type gameDeadlineConn struct {
	net.Conn
	log *gameDeadlines
}

func (c *gameDeadlineConn) SetDeadline(at time.Time) error {
	c.log.note(true, true, at)
	return c.Conn.SetDeadline(at)
}

func (c *gameDeadlineConn) SetReadDeadline(at time.Time) error {
	c.log.note(true, false, at)
	return c.Conn.SetReadDeadline(at)
}

func (c *gameDeadlineConn) SetWriteDeadline(at time.Time) error {
	c.log.note(false, true, at)
	return c.Conn.SetWriteDeadline(at)
}

func (c *gameDeadlineConn) SyscallConn() (syscall.RawConn, error) { return forwardSyscall(c.Conn) }

func (c *gameDeadlineConn) Underlying() net.Conn { return c.Conn }

// An expired read deadline must not hide a payload the kernel has already queued.
// The session exists before the write. An empty queue stays at zero after the
// deadline, and that deadline does not hide bytes that arrive later.
// The probe checks the wrapped socket before the deadline changes. Write only confirms the local send.
func TestGameDeadlineConnCountsKernelBytesAfterReadDeadline(t *testing.T) {
	client, server := testclient.PairTCP(t)
	wrapped := &gameDeadlineConn{Conn: client, log: &gameDeadlines{}}
	payload := []byte{0x02, 0x00, 0x01}
	if got, err := testclient.PeekQueued(wrapped); err != nil || got != 0 {
		if errors.Is(err, testclient.ErrPeekUnsupported) {
			t.Skip(err.Error())
		}
		t.Fatalf("empty queue = %d, err = %v", got, err)
	}
	game := testclient.SessionConn(wrapped, time.Second)
	if n := game.Buffered(); n != 0 {
		t.Fatalf("buffered = %d, want 0", n)
	}
	if err := wrapped.SetReadDeadline(time.Unix(0, 1)); err != nil {
		t.Fatal(err)
	}
	if n := game.Buffered(); n != 0 {
		t.Fatalf("buffered after deadline = %d, want 0", n)
	}
	if err := wrapped.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Write(payload); err != nil {
		t.Fatal(err)
	}
	testclient.WaitRecvQueue(t, wrapped, len(payload))
	if err := wrapped.SetReadDeadline(time.Unix(0, 1)); err != nil {
		t.Fatal(err)
	}
	if n := game.Buffered(); n != len(payload) {
		t.Fatalf("buffered = %d, want %d", n, len(payload))
	}
	if err := wrapped.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	got, err := testclient.PeekQueued(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if got != len(payload) {
		t.Fatalf("queued = %d, want %d", got, len(payload))
	}
	if err := wrapped.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(wrapped, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, payload) {
		t.Fatalf("payload = %v, want %v", buf, payload)
	}
	if err := wrapped.Close(); err != nil {
		t.Fatal(err)
	}
	closed, err := testclient.PeekQueued(wrapped)
	if err == nil {
		t.Fatalf("closed queue = %d, want an error", closed)
	}
	if errors.Is(err, testclient.ErrPeekUnsupported) {
		t.Fatal(err)
	}
}

// partialFrameConn serves a short buffer and then reports a timeout.
// Reads return immediately. The deadline is not a wait.
// onTimeout runs when a read finds no bytes, once per stalled receive.
type partialFrameConn struct {
	net.Conn
	pending   []byte
	reads     int
	onTimeout func()
}

func (c *partialFrameConn) Queued() int { return len(c.pending) }

func (c *partialFrameConn) Read(b []byte) (int, error) {
	c.reads++
	if c.reads > 8 {
		return 0, errors.New("partial frame read did not stop")
	}
	if len(c.pending) == 0 {
		if c.onTimeout != nil {
			c.onTimeout()
		}
		return 0, os.ErrDeadlineExceeded
	}
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *partialFrameConn) SetReadDeadline(time.Time) error { return nil }

// A partial frame stays buffered. The drain reads until three operation
// timeouts elapse on its clock, then leaves the logout unconfirmed.
func TestDrainPendingStopsWhenPartialFrameStalls(t *testing.T) {
	left, right := net.Pipe()
	t.Cleanup(func() {
		_ = left.Close()
		_ = right.Close()
	})
	const stall = 40 * time.Millisecond
	clock := time.Unix(1_700_000_000, 0)
	conn := &partialFrameConn{Conn: left, onTimeout: func() { clock = clock.Add(stall) }}
	game := testclient.SessionConn(conn, time.Second)
	p := &realPlayer{
		r: &realisticRun{
			options: options{timeout: stall},
			result: realisticReport{report: report{
				Actions:  make(map[string]actionCount),
				Failures: make(map[string]int),
			}},
		},
		game:    game,
		profile: hunter,
		now:     func() time.Time { return clock },
	}
	if err := p.drainPending(); err != nil {
		t.Fatalf("idle drain: %v", err)
	}
	if conn.reads != 0 {
		t.Fatalf("idle drain reads = %d, want 0", conn.reads)
	}
	conn.pending = []byte{0x01}
	if n := game.Buffered(); n != 1 {
		t.Fatalf("queued = %d, want 1", n)
	}
	if err := p.drainPending(); !errors.Is(err, errQueuedInputOpen) {
		t.Fatalf("drain: %v", err)
	}
	if conn.reads < 4 {
		t.Fatalf("drain reads = %d, want at least 4", conn.reads)
	}
	if n := game.Buffered(); n != 1 {
		t.Fatalf("buffered = %d, want 1", n)
	}
	if !p.finishQueuedLogout(clock) {
		t.Fatal("stalled queue was treated as an idle logout retry")
	}
	if got := p.r.result.Actions["logout"]; got.Confirmed != 0 || got.Sent != 0 {
		t.Fatalf("logout = %+v", got)
	}
	if p.r.result.Failures["unexpected_disconnect"] != 0 {
		t.Fatalf("failures = %v", p.r.result.Failures)
	}
	if game.Buffered() == 0 || p.game.V.Removed {
		t.Fatalf("buffered = %d removed = %v", game.Buffered(), p.game.V.Removed)
	}
}

const fullSaveNotice = "Full server save within 30 seconds, please mind it may freeze!"

func TestRealisticScheduledSaveBroadcast(t *testing.T) {
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	addr := loadgenFixture(t, "save", a, new(atomic.Int32), func(c *server.Conn, op byte) {
		if op == 0x96 {
			put(c, func(o *netmsg.OutputMessage) {
				o.PutU8(0xB4)
				o.PutU8(byte(enums.MSG_STATUS_WARNING))
				o.PutString(fullSaveNotice)
			})
		}
	})
	p := realisticFixturePlayer(t, addr, a, nil)
	dialRealisticFixture(t, p)
	before := time.Now()
	if err := p.game.Say(enums.SPEAK_SAY, "fixture"); err != nil {
		t.Fatal(err)
	}
	if !p.wait("save_warning", opIs(0xB4), p.r.timeout) {
		t.Fatal("save warning did not arrive")
	}
	r := p.r
	w := r.scheduledSave
	if w.start.Before(before.Add(28*time.Second)) || w.start.After(time.Now().Add(28*time.Second)) ||
		w.until.Sub(w.start) != 2*time.Second+2*r.saveHalfWindow() {
		t.Fatalf("unexpected save interval: %+v", w)
	}
	r.saveStart, r.saveUntil = before, before.Add(5*time.Second)
	r.observeScheduledSave(fullSaveNotice, before.Add(time.Second))
	if r.scheduledSave != w || r.activeSaveUntil(before) != r.saveUntil ||
		!r.activeSaveUntil(w.start.Add(-time.Nanosecond)).IsZero() ||
		r.activeSaveUntil(w.start) != w.until || !r.activeSaveUntil(w.until).IsZero() {
		t.Fatalf("wrong interval boundaries or duplicate extended the window: %+v", r.scheduledSave)
	}
	observed := w.start.Add(-28 * time.Second)
	for _, late := range []time.Time{w.until, w.until.Add(time.Second), observed.Add(119 * time.Second)} {
		r.observeScheduledSave(fullSaveNotice, late)
		if r.scheduledSave != w || !r.activeSaveUntil(late.Add(28*time.Second)).IsZero() {
			t.Fatalf("late copy reopened the save window at %v: %+v", late, r.scheduledSave)
		}
	}
	next := observed.Add(15*time.Minute - time.Second)
	r.observeScheduledSave(fullSaveNotice, next)
	if want := next.Add(28 * time.Second); r.scheduledSave.start != want || r.activeSaveUntil(want).IsZero() {
		t.Fatalf("the next cycle did not open a window: %+v", r.scheduledSave)
	}
}

// stepAdmissionClock starts at start and moves only when a backoff wait runs.
// The handshake then cannot spend the save window, and the cutoff stays put.
func stepAdmissionClock(r *realisticRun, start time.Time) {
	var mu sync.Mutex
	cur := start
	r.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	r.wait = func(d time.Duration) (<-chan time.Time, func()) {
		mu.Lock()
		cur = cur.Add(d)
		fired := cur
		mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- fired
		return ch, func() {}
	}
}

func TestRealisticScheduledSaveRetry(t *testing.T) {
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	for _, tc := range []struct {
		name        string
		noticeAge   time.Duration
		loginRefuse bool
		persistent  bool
		wantRetry   int
	}{
		{name: "both stages recover", noticeAge: 29 * time.Second, loginRefuse: true, wantRetry: 2},
		{name: "before login window", noticeAge: 27 * time.Second, loginRefuse: true},
		{name: "after login window", noticeAge: 36 * time.Second, loginRefuse: true},
		{name: "before game window", noticeAge: 27 * time.Second},
		{name: "after game window", noticeAge: 36 * time.Second},
		{name: "persistent login refusal", noticeAge: 34500 * time.Millisecond, loginRefuse: true, persistent: true, wantRetry: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refusals atomic.Int32
			addr, _, _ := maintenanceFixture(t, a, account{}, true, func() bool {
				return tc.loginRefuse && (refusals.Add(1) == 1 || tc.persistent)
			})
			p := realisticFixturePlayer(t, addr, a, nil)
			r := p.r
			start := time.Now()
			stepAdmissionClock(r, start)
			r.observeScheduledSave("Server save within 30 seconds, please mind it may freeze!", start.Add(-tc.noticeAge))
			for range 4 {
				r.pacer.grants <- struct{}{}
			}
			p.login()
			if p.game != nil {
				t.Cleanup(func() { _ = p.game.Close() })
			}
			got := r.result
			retries := got.Actions["login_maintain_retry"].Sent
			if tc.wantRetry == 2 && !tc.persistent {
				if p.game == nil {
					t.Fatal("session did not recover")
				}
				if retries != tc.wantRetry {
					t.Fatalf("maintain retries = %d, want %d", retries, tc.wantRetry)
				}
				if got.Refusals != 0 {
					t.Fatalf("refusals = %d, want 0", got.Refusals)
				}
				if len(got.Failures) != 0 {
					t.Fatalf("failures = %v, want none", got.Failures)
				}
				return
			}
			stage, detail := "game_refused", maintenanceRefusal
			if tc.loginRefuse {
				stage, detail = "login_refused", loginMaintenanceRefusal
			}
			if p.game != nil {
				t.Fatal("refused login left a game session open")
			}
			if retries != tc.wantRetry {
				t.Fatalf("maintain retries = %d, want %d", retries, tc.wantRetry)
			}
			if got.Refusals != 1 {
				t.Fatalf("refusals = %d, want 1", got.Refusals)
			}
			if got.Failures[stage] != 1 || len(got.Failures) != 1 {
				t.Fatalf("failures = %v, want %s=1", got.Failures, stage)
			}
			if got.FirstFailure == nil {
				t.Fatal("missing first failure")
			}
			if got.FirstFailure.Detail != detail {
				t.Fatalf("detail = %q, want %q", got.FirstFailure.Detail, detail)
			}
		})
	}
}

func TestRealisticSaveTimeoutRetry(t *testing.T) {
	for _, stage := range []string{"game_transport", "game_entry"} {
		t.Run(stage, func(t *testing.T) {
			a := account{"soak-account", "soak-password", "Soak Hunter"}
			game := maintenanceListener(t)
			addr, _ := maintenanceLoginFixture(t, game, a, account{}, nil)
			p := realisticFixturePlayer(t, addr, a, nil)
			r := p.r
			r.timeout = 250 * time.Millisecond
			if err := game.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			r.saveStart, r.saveUntil = time.Now(), time.Now().Add(2*time.Second)
			for range 3 {
				r.pacer.grants <- struct{}{}
			}
			done := make(chan struct{})
			go func() { defer close(done); p.login() }()
			t.Cleanup(func() {
				<-done
				if p.game != nil {
					_ = p.game.Close()
				}
			})
			accept := func() *net.TCPConn {
				t.Helper()
				conn, err := game.AcceptTCP()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.Close() })
				if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatal(err)
				}
				return conn
			}
			stalled := accept()
			if stage == "game_entry" {
				maintenanceHandshake(t, stalled)
			}
			if n, err := stalled.Read(make([]byte, 1)); n != 0 || err != io.EOF {
				t.Fatalf("timed-out connection remained open: %d %v", n, err)
			}
			next := accept()
			flags := maintenanceHandshake(t, next)
			maintenanceFrame(t, next, flags, func(o *netmsg.OutputMessage) {
				fixtureMap(o, position.New(100, 100, 7))
			})
			<-done
			if p.game == nil || r.result.Actions["login_maintain_retry"].Sent != 1 || len(r.result.Failures) != 0 {
				t.Fatalf("timeout did not recover: %+v", r.result.report)
			}
		})
	}
}

func TestRealisticSaveWriteTimeout(t *testing.T) {
	for _, tc := range []struct{ stage, write string }{{"game_transport", "login"}, {"game_entry", "pong"}} {
		t.Run(tc.write, func(t *testing.T) {
			r := realisticFixturePlayer(t, "", account{}, nil).r
			r.saveStart = time.Now()
			r.saveUntil = r.saveStart.Add(2 * time.Second)
			r.pacer.grants <- struct{}{}
			r.pacer.grants <- struct{}{}
			writeErr := fmt.Errorf("sending %s: %w", tc.write, &net.OpError{Op: "write", Err: os.ErrDeadlineExceeded})
			attempts := 0
			_, stage, _, err := retryAdmission(r, true, func(context.Context) (*testclient.Game, string, string, error) {
				attempts++
				if attempts == 1 {
					return nil, tc.stage, "", writeErr
				}
				return &testclient.Game{}, "", "", nil
			})
			if stage != tc.stage || err != writeErr || attempts != 1 || r.result.Actions["login_maintain_retry"].Sent != 0 {
				t.Fatalf("write timeout retried or discarded: stage=%s err=%v attempts=%d", stage, err, attempts)
			}
		})
	}
}

func TestRealisticSaveWrappedDeadline(t *testing.T) {
	for _, stage := range []string{"game_transport", "game_entry"} {
		t.Run(stage, func(t *testing.T) {
			// The fake clock keeps the backoff inside the save window. On the
			// wall clock the race detector can delay the timer until less than
			// half a backoff remains, and the retry is skipped.
			synctest.Test(t, func(t *testing.T) {
				r := realisticFixturePlayer(t, "", account{}, nil).r
				r.saveStart, r.saveUntil = time.Now(), time.Now().Add(2*maintenanceBackoff)
				for range 2 {
					r.pacer.grants <- struct{}{}
				}
				_, failure, _, err := retryAdmission(r, true, func(ctx context.Context) (*testclient.Game, string, string, error) {
					if _, retry := ctx.Deadline(); retry {
						<-ctx.Done()
						return nil, stage, "", fmt.Errorf("admission: %w", ctx.Err())
					}
					return nil, stage, "", testclient.ErrReadTimeout
				})
				if failure != stage || !errors.Is(err, testclient.ErrReadTimeout) ||
					r.result.Actions["login_maintain_retry"].Sent != 1 || time.Now().Before(r.saveUntil) {
					t.Fatalf("want original timeout at save end, got %s %v", failure, err)
				}
			})
		})
	}
}

func TestRetryAdmissionKeepsMaintenanceRefusal(t *testing.T) {
	// 299ms lets the 200ms backoff fire with under half a backoff left.
	const shortWindow = maintenanceBackoff + maintenanceBackoff/2 - time.Millisecond
	const openWindow = 2 * maintenanceBackoff
	dialTimeout := &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}

	run := func(t *testing.T, window time.Duration, retry func(context.Context) (*testclient.Game, string, string, error)) (string, string, int, error) {
		t.Helper()
		r := realisticFixturePlayer(t, "", account{}, nil).r
		r.saveStart, r.saveUntil = time.Now(), time.Now().Add(window)
		r.pacer.grants <- struct{}{}
		r.pacer.grants <- struct{}{}
		attempts := 0
		_, failure, detail, err := retryAdmission(r, true, func(ctx context.Context) (*testclient.Game, string, string, error) {
			attempts++
			if attempts == 1 {
				return nil, "game_refused", maintenanceRefusal, nil
			}
			return retry(ctx)
		})
		if time.Now().Before(r.saveUntil) {
			t.Fatal("returned before the save window ended")
		}
		return failure, detail, attempts, err
	}

	t.Run("short window", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			failure, detail, attempts, err := run(t, shortWindow, func(context.Context) (*testclient.Game, string, string, error) {
				t.Fatal("dialed with less than half a backoff left")
				return nil, "", "", nil
			})
			if attempts != 1 || failure != "game_refused" || detail != maintenanceRefusal || err != nil {
				t.Fatalf("attempts=%d failure=%s detail=%s err=%v", attempts, failure, detail, err)
			}
		})
	})
	t.Run("dial timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			failure, detail, attempts, err := run(t, openWindow, func(ctx context.Context) (*testclient.Game, string, string, error) {
				<-ctx.Done()
				return nil, "game_transport", "", dialTimeout
			})
			if attempts != 2 || failure != "game_refused" || detail != maintenanceRefusal || err != nil ||
				!dialTimeout.Timeout() {
				t.Fatalf("attempts=%d failure=%s detail=%s err=%v", attempts, failure, detail, err)
			}
		})
	})
	t.Run("eof", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			failure, _, attempts, err := run(t, openWindow, func(ctx context.Context) (*testclient.Game, string, string, error) {
				<-ctx.Done()
				return nil, "game_transport", "", io.EOF
			})
			if attempts != 2 || failure != "game_transport" || !errors.Is(err, io.EOF) {
				t.Fatalf("attempts=%d failure=%s err=%v", attempts, failure, err)
			}
		})
	})
}

// stalledDeadline keeps Err nil and Done unset. The poller can report a
// deadline timeout before the context error is published; this is that window.
type stalledDeadline struct {
	mu       sync.Mutex
	deadline time.Time
}

func (s *stalledDeadline) Deadline() (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deadline, true
}

func (s *stalledDeadline) set(deadline time.Time) {
	s.mu.Lock()
	s.deadline = deadline
	s.mu.Unlock()
}

func (s *stalledDeadline) Done() <-chan struct{} { return nil }
func (s *stalledDeadline) Err() error            { return nil }
func (s *stalledDeadline) Value(any) any         { return nil }

func TestRetryAdmissionDropsTimeoutAfterRoundDeadline(t *testing.T) {
	// The bubble clock stands in for the generator clock that stamps at_seconds.
	// Moving the deadline does not wait on the wall clock.
	dialTimeout := &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
	readTimeout := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	for _, tc := range []struct {
		name       string
		save       bool
		passed     bool
		cause      error
		failure    string
		wantFail   string
		wantDetail string
		wantCause  error
		wantTries  int
	}{
		{name: "passed deadline dial timeout", passed: true, cause: dialTimeout, failure: "login_transport", wantTries: 1},
		{name: "open deadline dial timeout", cause: dialTimeout, failure: "login_transport", wantFail: "login_transport", wantCause: dialTimeout, wantTries: 1},
		{name: "passed deadline eof", passed: true, cause: io.EOF, failure: "login_transport", wantFail: "login_transport", wantCause: io.EOF, wantTries: 1},
		{name: "passed deadline save read timeout", save: true, cause: readTimeout, failure: "game_transport", wantFail: "game_refused", wantDetail: maintenanceRefusal, wantTries: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := realisticFixturePlayer(t, "", account{}, nil).r
				now := time.Now()
				deadline := now.Add(time.Hour)
				if tc.passed && !tc.save {
					deadline = now.Add(-time.Nanosecond)
				}
				ctx := &stalledDeadline{deadline: deadline}
				r.pacer.ctx = ctx
				if tc.save {
					r.saveStart, r.saveUntil = now, now.Add(2*time.Hour)
				}
				r.pacer.grants <- struct{}{}
				if tc.save {
					r.pacer.grants <- struct{}{}
				}
				tries := 0
				_, failure, detail, err := retryAdmission(r, tc.save, func(context.Context) (*testclient.Game, string, string, error) {
					tries++
					if tc.save && tries == 1 {
						return nil, "game_refused", maintenanceRefusal, nil
					}
					if tc.save {
						ctx.set(time.Now())
					}
					if tries > tc.wantTries {
						t.Fatalf("attempt %d", tries)
					}
					return nil, tc.failure, "", tc.cause
				})
				if tries != tc.wantTries || failure != tc.wantFail || detail != tc.wantDetail || !errors.Is(err, tc.wantCause) {
					t.Fatalf("tries=%d failure=%s detail=%s err=%v", tries, failure, detail, err)
				}
			})
		})
	}
}

// firedContext ends when the test fires it. A wall-clock deadline would include
// the handshake, and under the race detector that work consumes the admission
// backoff margin before the retry decision.
type firedContext struct {
	parent context.Context
	done   chan struct{}
	mu     sync.Mutex
	err    error
}

func newFiredContext(parent context.Context) *firedContext {
	return &firedContext{parent: parent, done: make(chan struct{})}
}

func (f *firedContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (f *firedContext) Done() <-chan struct{}       { return f.done }
func (f *firedContext) Value(key any) any           { return f.parent.Value(key) }

func (f *firedContext) Err() error {
	select {
	case <-f.done:
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.err
	default:
		return nil
	}
}

func (f *firedContext) fire(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return
	}
	f.err = err
	close(f.done)
}

func TestRealisticAdmissionDeadline(t *testing.T) {
	player := account{"soak-account", "soak-password", "Soak Hunter"}
	const otherRefusal = "recusado (0x14): fixture refused"
	for _, stage := range []string{"game_transport", "game_entry"} {
		for _, tc := range []struct {
			name, failure, detail string
			retryBlocked          string
			first, retry          bool
			roundEnds, saveEnds   bool
			peerEOF, ownTimeout   bool
			protocolError         bool
			deadlineAfterError    bool
			fakeClock             bool
		}{
			{name: "round-end", roundEnds: true},
			{name: "first-round-end", first: true, roundEnds: true},
			{name: "peer-eof", failure: stage, peerEOF: true},
			{name: "peer-eof-before-round-end", failure: stage, peerEOF: true, deadlineAfterError: true},
			{name: "own-timeout", failure: stage, ownTimeout: true},
			{name: "protocol-error", failure: stage, protocolError: true},
			{name: "retry-save-end", retry: true, saveEnds: true, fakeClock: true, failure: "game_refused", detail: maintenanceRefusal},
			{name: "retry-round-end", retry: true, roundEnds: true, failure: "game_refused", detail: maintenanceRefusal},
			{name: "retry-peer-eof", retry: true, failure: stage, peerEOF: true},
			{name: "retry-own-timeout", retry: true, failure: stage, ownTimeout: true, fakeClock: true},
			{name: "retry-protocol-error", retry: true, failure: stage, protocolError: true},
			{name: "retry-new-refusal", retry: true, failure: "game_refused", detail: otherRefusal},
			{name: "retry-backoff", retry: true, saveEnds: true, retryBlocked: "backoff", failure: "game_refused", detail: maintenanceRefusal},
			{name: "retry-slot", retry: true, saveEnds: true, retryBlocked: "slot", failure: "game_refused", detail: maintenanceRefusal},
		} {
			if stage == "game_transport" && tc.detail == otherRefusal || stage == "game_entry" && tc.retryBlocked != "" {
				continue
			}
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.fakeClock {
					// Both keep a prior admission result across one retry and then
					// stop. On the wall clock the race detector can move the backoff
					// across the half-backoff cutoff, so the fake clock decides it.
					synctest.Test(t, func(t *testing.T) {
						parent := t.Context()
						r := realisticFixturePlayer(t, "", account{}, nil).r
						r.pacer.ctx = parent
						r.start = time.Now()
						r.duration = time.Hour
						window := 2 * maintenanceBackoff
						if tc.ownTimeout {
							// One backoff leaves exactly half a backoff, so the retry
							// runs. The following backoff then hits the save deadline.
							window = maintenanceBackoff + maintenanceBackoff/2
						}
						r.saveStart, r.saveUntil = r.start, r.start.Add(window)
						for range 3 {
							r.pacer.grants <- struct{}{}
						}
						attempts := 0
						_, failure, detail, err := retryAdmission(r, true, func(ctx context.Context) (*testclient.Game, string, string, error) {
							attempts++
							if attempts == 1 {
								return nil, "game_refused", maintenanceRefusal, nil
							}
							if attempts > 2 {
								t.Fatal("dialed after the save window could not fit another backoff")
							}
							if tc.ownTimeout {
								return nil, stage, "", testclient.ErrReadTimeout
							}
							<-ctx.Done()
							return nil, stage, "", fmt.Errorf("admission: %w", ctx.Err())
						})
						wantFailure, wantDetail := "game_refused", maintenanceRefusal
						if tc.ownTimeout {
							wantFailure, wantDetail = stage, ""
						}
						if failure != wantFailure || detail != wantDetail || attempts != 2 ||
							r.result.Actions["login_maintain_retry"].Sent != 1 ||
							time.Now().Before(r.saveUntil) || parent.Err() != nil ||
							(tc.ownTimeout && !errors.Is(err, testclient.ErrReadTimeout)) ||
							(!tc.ownTimeout && err != nil) {
							t.Fatalf("save deadline changed the admission result: attempts=%d %s %s %v", attempts, failure, detail, err)
						}
					})
					return
				}
				game := maintenanceListener(t)
				addr, _ := maintenanceLoginFixture(t, game, player, account{}, nil)
				p := realisticFixturePlayer(t, addr, player, nil)
				r := p.r
				r.bots, r.timeout = 1, time.Hour
				// Bounds a stuck login. The admission decision itself does not use this clock.
				const loginReturnLimit = 30 * time.Second
				if err := game.SetDeadline(time.Now().Add(loginReturnLimit)); err != nil {
					t.Fatal(err)
				}
				// Accept before the client dials, so a read timeout starts after
				// the handshake instead of including scheduler delay.
				conns := make(chan *net.TCPConn, 4)
				go func() {
					for {
						peer, err := game.AcceptTCP()
						if err != nil {
							return
						}
						select {
						case conns <- peer:
						default:
							_ = peer.Close()
							return
						}
					}
				}()
				startLogin := func(grants int, returned *atomic.Bool, unblock func()) func() {
					for range grants {
						r.pacer.grants <- struct{}{}
					}
					done := make(chan struct{})
					go func() {
						defer close(done)
						p.login()
						if returned != nil {
							returned.Store(true)
						}
					}()
					t.Cleanup(func() {
						if unblock != nil {
							unblock()
						}
						select {
						case <-done:
						case <-time.After(loginReturnLimit):
						}
					})
					return func() {
						t.Helper()
						select {
						case <-done:
						case <-time.After(loginReturnLimit):
							t.Fatal("login did not return")
						}
					}
				}
				accept := func() *net.TCPConn {
					t.Helper()
					var peer *net.TCPConn
					select {
					case peer = <-conns:
					case <-time.After(loginReturnLimit):
						t.Fatal("client did not connect")
					}
					t.Cleanup(func() { _ = peer.Close() })
					if err := peer.SetDeadline(time.Now().Add(loginReturnLimit)); err != nil {
						t.Fatal(err)
					}
					return peer
				}
				expectEOF := func(peer *net.TCPConn) {
					t.Helper()
					var packet [1]byte
					if n, err := peer.Read(packet[:]); n != 0 || err != io.EOF {
						t.Fatalf("server read %d bytes, err=%v, want EOF", n, err)
					}
				}
				if !tc.first {
					wait := startLogin(2, nil, nil)
					peer := accept()
					flags := maintenanceHandshake(t, peer)
					maintenanceFrame(t, peer, flags, func(o *netmsg.OutputMessage) {
						fixtureMap(o, position.New(100, 100, 7))
					})
					wait()
					if p.game == nil {
						t.Fatalf("first admission failed: %+v", r.result.FirstFailure)
					}
					p.disconnect("")
					expectEOF(peer)
				}

				// A coarse clock can report zero for work that finishes inside one tick.
				r.start = time.Now().Add(-time.Second)
				r.duration = time.Hour
				if tc.ownTimeout {
					// Long enough for the handshake the test answers immediately,
					// then the withheld map makes the read time out on its own.
					r.timeout = time.Second
				}
				round := newFiredContext(t.Context())
				r.pacer.ctx = round
				var loginReturned atomic.Bool
				roundEnded := false
				endRound := func() {
					t.Helper()
					if loginReturned.Load() {
						t.Fatal("login returned before the round ended")
					}
					round.fire(context.DeadlineExceeded)
					roundEnded = true
				}
				grants := 2
				if tc.retry {
					if tc.retryBlocked != "slot" {
						grants++
					}
					// Far past the backoff, so handshake time cannot skip the retry.
					// The cases that must stop inside the window arm a shorter one
					// after the handshake, once the client is blocked in its read.
					now := time.Now()
					r.saveStart, r.saveUntil = now, now.Add(time.Hour)
				}
				wait := startLogin(grants, &loginReturned, func() { round.fire(context.DeadlineExceeded) })
				if tc.retry {
					refused := accept()
					flags := maintenanceHandshake(t, refused)
					switch tc.retryBlocked {
					case "backoff":
						r.saveMu.Lock()
						r.saveUntil = time.Now().Add(maintenanceBackoff / 2)
						r.saveMu.Unlock()
					case "slot":
						r.saveMu.Lock()
						r.saveUntil = time.Now().Add(maintenanceBackoff)
						r.saveMu.Unlock()
					}
					maintenanceFrame(t, refused, flags, func(o *netmsg.OutputMessage) {
						o.PutU8(0x14)
						o.PutString("Gameworld is under maintenance, please re-connect in a while.")
					})
					expectEOF(refused)
				}
				if tc.retryBlocked == "" {
					peer := accept()
					flags := netmsg.SendFlags{Checksum: true}
					if stage == "game_entry" {
						flags = maintenanceHandshake(t, peer)
						maintenanceFrame(t, peer, flags, func(o *netmsg.OutputMessage) { o.PutU8(0x1E) })
						// The pong confirms the client is reading while the map is withheld.
						var pong [2 + 4 + 8]byte
						if _, err := io.ReadFull(peer, pong[:]); err != nil {
							t.Fatal(err)
						}
					}
					var releaseRecording func()
					if tc.deadlineAfterError {
						// Hold recording until the round ends after the client closes its socket on EOF.
						r.mu.Lock()
						releaseRecording = sync.OnceFunc(r.mu.Unlock)
						defer releaseRecording()
					}
					switch {
					case tc.detail == otherRefusal:
						maintenanceFrame(t, peer, flags, func(o *netmsg.OutputMessage) { o.PutU8(0x14); o.PutString("fixture refused") })
					case tc.peerEOF:
						if err := peer.CloseWrite(); err != nil {
							t.Fatal(err)
						}
					case tc.protocolError:
						maintenanceFrame(t, peer, flags, func(o *netmsg.OutputMessage) { o.PutU8(0x64) })
					}
					if tc.roundEnds {
						endRound()
					}
					expectEOF(peer)
					if releaseRecording != nil {
						if round.Err() != nil {
							t.Fatal("client did not observe EOF before the round ended")
						}
						endRound()
						releaseRecording()
					}
				}
				wait()
				if tc.roundEnds && !roundEnded ||
					tc.saveEnds && (time.Now().Before(r.saveUntil) || round.Err() != nil) ||
					(tc.peerEOF || tc.ownTimeout || tc.protocolError) && !tc.deadlineAfterError && round.Err() != nil {
					t.Fatalf("wrong deadline: roundEnded=%v saveUntil=%s context=%v", roundEnded, r.saveUntil, round.Err())
				}
				if p.game != nil {
					_ = p.game.Close()
					t.Fatal("stalled login was admitted")
				}
				r.result.DurationSeconds, r.result.Admitted = r.duration.Seconds(), len(r.admitted)
				got := r.finishReport(t.Context(), false)
				wantLogin := actionCount{}
				if !tc.first {
					wantLogin.Sent, wantLogin.Confirmed = 1, 1
				}
				if tc.failure != "" {
					wantLogin.Sent++
				}
				wantRetries := 0
				if tc.retry && tc.retryBlocked == "" {
					wantRetries = 1
				}
				login := got.Actions["login"]
				if login.Sent != wantLogin.Sent || login.Confirmed != wantLogin.Confirmed ||
					got.Actions["login_maintain_retry"].Sent != wantRetries ||
					got.Complete != (!tc.first && tc.failure == "") {
					t.Fatalf("unexpected admission result: %+v", got)
				}
				if tc.failure == "" {
					if len(got.Failures) != 0 || got.FirstFailure != nil {
						t.Fatalf("deadline was recorded as a failure: %+v", got)
					}
				} else if len(got.Failures) != 1 || got.Failures[tc.failure] != 1 || got.FirstFailure == nil ||
					got.FirstFailure.Category != tc.failure || got.FirstFailure.Detail != tc.detail || got.FirstFailure.AtSeconds <= 0 {
					t.Fatalf("want one %s %q: %+v", tc.failure, tc.detail, got)
				}
				if tc.detail != "" {
					if got.Refusals != 1 || len(got.FailureDetails) != 1 || got.FailureDetails[0].Detail != tc.detail || got.FirstFailure.Error != "" {
						t.Fatalf("want one refusal without a transport error: %+v", got)
					}
				} else if got.Refusals != 0 {
					t.Fatalf("unexpected refusal: %+v", got)
				}
				if (tc.peerEOF || tc.ownTimeout || tc.protocolError) && got.FirstFailure.Error == "" {
					t.Fatalf("want the original error for %s: %+v", tc.failure, got.FirstFailure)
				}
				if tc.peerEOF && !strings.Contains(got.FirstFailure.Error, io.EOF.Error()) {
					t.Fatalf("want EOF, got %q", got.FirstFailure.Error)
				}
			})
		}
	}
}

func TestRealisticAdmissionTimeout(t *testing.T) {
	dialTimeout := &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
	readTimeout := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	writeTimeout := &net.OpError{Op: "write", Net: "tcp", Err: os.ErrDeadlineExceeded}
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	wrappedRead := fmt.Errorf("%w: %w", testclient.ErrReadTimeout, readTimeout)
	for _, tc := range []struct {
		name, failure string
		err           error
		ended, drop   bool
	}{
		{name: "dial-after-deadline", failure: "login_transport", err: dialTimeout, ended: true, drop: true},
		{name: "read-after-deadline", failure: "login_transport", err: readTimeout, ended: true, drop: true},
		{name: "wrapped-read-after-deadline", failure: "game_entry", err: wrappedRead, ended: true, drop: true},
		{name: "game-dial-after-deadline", failure: "game_transport", err: dialTimeout, ended: true, drop: true},
		{name: "deadline-error", failure: "login_transport", err: fmt.Errorf("admission: %w", context.DeadlineExceeded), ended: true, drop: true},
		{name: "dial-while-open", failure: "login_transport", err: dialTimeout},
		{name: "read-while-open", failure: "game_transport", err: readTimeout},
		{name: "write-after-deadline", failure: "game_transport", err: writeTimeout, ended: true},
		{name: "refused-after-deadline", failure: "login_transport", err: refused, ended: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			round := newFiredContext(t.Context())
			r := realisticFixturePlayer(t, "", account{}, nil).r
			r.pacer.ctx = round
			r.pacer.grants <- struct{}{}
			_, failure, _, err := retryAdmission(r, true, func(context.Context) (*testclient.Game, string, string, error) {
				if tc.ended {
					round.fire(context.DeadlineExceeded)
				}
				return nil, tc.failure, "", tc.err
			})
			if tc.drop {
				if failure != "" || err != nil || r.result.Actions["login_maintain_retry"].Sent != 0 {
					t.Fatalf("timeout after the deadline was kept: %s %v", failure, err)
				}
				return
			}
			if failure != tc.failure || err != tc.err || r.result.Actions["login_maintain_retry"].Sent != 0 {
				t.Fatalf("open timeout changed: failure=%s err=%v", failure, err)
			}
		})
	}
}

func maintenanceHandshake(t *testing.T, peer *net.TCPConn) netmsg.SendFlags {
	t.Helper()
	maintenanceFrame(t, peer, netmsg.SendFlags{Checksum: true}, func(o *netmsg.OutputMessage) {
		o.PutU8(0x1F)
		o.PutU32(0)
		o.PutU8(0)
	})
	var login [2 + 4 + 5 + netmsg.RSABlockSize]byte
	if _, err := io.ReadFull(peer, login[:]); err != nil {
		t.Fatal(err)
	}
	block := login[len(login)-netmsg.RSABlockSize:]
	if err := netmsg.DefaultRSA().Decrypt(block); err != nil {
		t.Fatal(err)
	}
	flags := netmsg.SendFlags{Checksum: true, Encrypt: true}
	for i := range flags.Key {
		flags.Key[i] = binary.LittleEndian.Uint32(block[1+i*4:])
	}
	return flags
}

func maintenanceFrame(t *testing.T, peer *net.TCPConn, flags netmsg.SendFlags, write func(*netmsg.OutputMessage)) {
	t.Helper()
	o := netmsg.GetOutputMessage()
	defer o.Release()
	write(o)
	if _, err := peer.Write(o.Finish(flags)); err != nil {
		t.Fatal(err)
	}
}

func maintenanceListener(t *testing.T) *net.TCPListener {
	t.Helper()
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func maintenanceLoginFixture(t *testing.T, game *net.TCPListener, player, ops account, refuse func() bool) (string, *server.Manager) {
	t.Helper()
	login := maintenanceListener(t)
	lp, gp := login.Addr().(*net.TCPAddr).AddrPort().Port(), game.Addr().(*net.TCPAddr).AddrPort().Port()
	m := server.NewManager(server.Options{Listen: func(addr netip.AddrPort) (net.Listener, error) {
		if addr.Port() == lp {
			return login, nil
		}
		return game, nil
	}})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	loop := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	err := m.Add(server.Service{ID: 0x01, Checksum: true, New: func(*server.Conn) server.Protocol {
		return &wireFixture{first: func(c *server.Conn, msg *netmsg.NetworkMessage) {
			if !fixtureKey(c, msg, 16) {
				c.Abort()
				return
			}
			a := player
			if msg.GetString() == ops.name {
				a = ops
			}
			if msg.GetString() != a.password {
				c.Abort()
				return
			}
			put(c, func(o *netmsg.OutputMessage) {
				if a == player && refuse != nil && refuse() {
					o.PutU8(0x0A)
					o.PutString("Server is under maintenance, please re-connect in a while.")
					return
				}
				o.PutU8(0x14)
				o.PutString("1\nfixture")
				o.PutU8(0x64)
				o.PutU8(1)
				o.PutString(a.character)
				o.PutString("fixture")
				o.PutU32(0x0100007F)
				o.PutU16(gp)
				o.PutU16(0)
			})
			c.Close()
		}}
	}}, lp, loop)
	if err != nil {
		t.Fatal(err)
	}
	return login.Addr().String(), m
}

func maintenanceFixture(t *testing.T, player, ops account, recover bool, loginRefuse func() bool,
	packets ...func(*server.Conn, *netmsg.NetworkMessage)) (string, <-chan struct{}, *atomic.Int32) {
	t.Helper()
	game := maintenanceListener(t)
	addr, m := maintenanceLoginFixture(t, game, player, ops, loginRefuse)
	gp := game.Addr().(*net.TCPAddr).AddrPort().Port()
	loop := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	saved := make(chan struct{}, 1)
	entries := new(atomic.Int32)
	err := m.Add(server.Service{ID: 0x0A, Checksum: true, SingleSocket: true, New: func(*server.Conn) server.Protocol {
		return &wireFixture{
			connect: func(c *server.Conn) {
				c.EnableChecksum()
				put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x1F); o.PutU32(0); o.PutU8(0) })
			},
			first: func(c *server.Conn, msg *netmsg.NetworkMessage) {
				if !fixtureKey(c, msg, 4) || msg.GetU8() != 0 {
					c.Abort()
					return
				}
				a := player
				if msg.GetString() == ops.name {
					a = ops
				}
				if msg.GetString() != a.character || msg.GetString() != a.password {
					c.Abort()
					return
				}
				if a == player && (entries.Add(1) == 1 || !recover) {
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x14)
						o.PutString("Gameworld is under maintenance, please re-connect in a while.")
					})
					c.Close()
					return
				}
				put(c, func(o *netmsg.OutputMessage) { fixtureMap(o, position.New(100, 100, 7)) })
			},
			packet: func(c *server.Conn, msg *netmsg.NetworkMessage) {
				if len(packets) != 0 {
					packets[0](c, msg)
					return
				}
				switch msg.GetU8() {
				case 0x14:
					c.Close()
				case 0x96:
					if msg.GetU8() != byte(enums.SPEAK_SAY) {
						return
					}
					switch msg.GetString() {
					case "/save":
						select {
						case saved <- struct{}{}:
						default:
						}
					case "/reload monsters":
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xB4)
							o.PutU8(byte(enums.MSG_STATUS_CONSOLE_BLUE))
							o.PutString("Reloaded successfully.")
						})
					case "post-retry":
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xB4)
							o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
							o.PutString("post-retry")
						})
					}
				}
			},
		}
	}}, gp, loop)
	if err != nil {
		t.Fatal(err)
	}
	return addr, saved, entries
}

func TestRealisticPruneMap(t *testing.T) {
	pos := position.New(100, 100, 7)
	near := pos.Add(position.Position{X: 1})
	far := pos.Add(position.Position{X: 100})
	const player, npc, monster = 0x10000001, 0x80000001, 0x40000001
	for _, trigger := range []string{"tiles", "creatures"} {
		t.Run(trigger, func(t *testing.T) {
			v := &testclient.View{Pos: pos, Tiles: map[position.Position][]testclient.Thing{near: nil, far: nil},
				CreaturePos: map[uint32]position.Position{player: near, npc: far, monster: far},
				Creatures:   map[uint32]*testclient.Creature{player: {Name: "Player"}, npc: {Name: "Merchant"}, monster: {Name: "Rat"}},
			}
			for i := range 5000 {
				if trigger == "tiles" {
					v.Tiles[position.New(uint16(1000+i), 100, 7)] = nil
				} else {
					v.Creatures[uint32(monster+1+i)] = &testclient.Creature{}
				}
			}
			p := &realPlayer{game: &testclient.Game{V: v}}
			p.pruneMap()
			if len(v.Tiles) != 1 || len(v.CreaturePos) != 1 || len(v.Creatures) != 2 ||
				v.CreaturePos[player] != near || v.Creatures[player].Name != "Player" || v.Creatures[npc].Name != "Merchant" {
				t.Fatalf("retained %d tiles, %d positions, %d creatures", len(v.Tiles), len(v.CreaturePos), len(v.Creatures))
			}
		})
	}
}

func realisticFixturePlayer(t *testing.T, addr string, a account, catalog *items.Catalog) *realPlayer {
	t.Helper()
	o := options{login: addr, timeout: time.Second}
	info := func(cid uint16) testclient.ItemKind {
		return testclient.ItemKind{HasCount: cid == 300}
	}
	r := &realisticRun{options: o, start: time.Now(), catalog: catalog, admitted: make(map[int]bool),
		pacer:   &round{options: o, ctx: t.Context(), items: info, grants: make(chan struct{}, 4)},
		latency: make(map[time.Duration]int),
		result: realisticReport{report: report{Actions: make(map[string]actionCount), Failures: make(map[string]int)},
			Conservation: ledger{NetNPCItems: make(stock), LootItems: make(stock), DeathLosses: make(stock)}, LatencyMS: make(map[string]float64)},
	}
	return &realPlayer{r: r, account: a}
}

func dialRealisticFixture(t *testing.T, p *realPlayer) {
	t.Helper()
	p.r.pacer.grants <- struct{}{}
	p.r.pacer.grants <- struct{}{}
	g, fail, detail, err := p.r.connect(p.account, false)
	if fail != "" || g == nil {
		t.Fatalf("fixture entry: %s %s %v", fail, detail, err)
	}
	p.game = g
	t.Cleanup(func() { _ = g.Close() })
}

func TestRealisticHunterActionDuringDeath(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	for _, tc := range []struct {
		name         string
		usePotion    bool
		noVial       bool
		loseCarried  bool
		bagItem      uint16
		count        uint8
		closeWithAck bool
		dropGear     bool
		sameFrame    bool
		dropBackpack bool
		wantMismatch int
		wantBlind    int
	}{
		{name: "potion", usePotion: true, bagItem: 303},
		{name: "potion-same-frame", usePotion: true, bagItem: 303, dropGear: true, sameFrame: true},
		{name: "potion-backpack-drop", usePotion: true, dropBackpack: true, sameFrame: true},
		{name: "potion-backpack-drop-split", usePotion: true, dropBackpack: true},
		{name: "potion-missing-vial", usePotion: true, noVial: true},
		{name: "loot", bagItem: 300, count: 2},
		{name: "loot-with-death-drop", bagItem: 300, count: 2, dropGear: true},
		{name: "loot-same-frame", bagItem: 300, count: 2, dropGear: true, sameFrame: true},
		{name: "loot-backpack-drop", dropBackpack: true},
		{name: "loot-loss", bagItem: 300, count: 2, loseCarried: true},
		{name: "loot-dupe", bagItem: 300, count: 3, wantMismatch: 1},
		{name: "loot-bag-unobservable", bagItem: 300, count: 2, closeWithAck: true, wantBlind: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			potion := tc.usePotion
			addr := loadgenFixture(t, "action", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if (potion && op != 0x84) || (!potion && op != 0x78) {
					return
				}
				ack := func(o *netmsg.OutputMessage) {
					o.PutU8(0x72)
					if potion {
						o.PutU8(bagWindow)
					} else {
						o.PutU8(lootWindow)
					}
					o.PutU8(0)
					if tc.loseCarried {
						o.PutU8(0x72)
						o.PutU8(bagWindow)
						o.PutU8(0)
					}
					if tc.bagItem != 0 && !tc.closeWithAck {
						fixtureBagItem(o, tc.bagItem, tc.count)
					}
				}
				if !tc.sameFrame && !tc.dropBackpack {
					put(c, ack)
				}
				dropBackpack := func(o *netmsg.OutputMessage) {
					o.PutU8(0x79)
					o.PutU8(backpackSlot)
					o.PutU8(0x6F)
					o.PutU8(bagWindow)
				}
				if tc.dropBackpack && !tc.sameFrame {
					put(c, dropBackpack)
				}
				put(c, func(o *netmsg.OutputMessage) {
					if tc.sameFrame && !tc.dropBackpack {
						ack(o)
					}
					if tc.closeWithAck {
						fixtureBagItem(o, tc.bagItem, tc.count)
					}
					if tc.dropBackpack {
						if tc.sameFrame {
							dropBackpack(o)
						}
					} else {
						o.PutU8(0x6F)
						if tc.closeWithAck {
							o.PutU8(bagWindow)
						} else {
							o.PutU8(lootWindow)
						}
					}
					if tc.dropGear {
						o.PutU8(0x79)
						o.PutU8(5)
						o.PutU8(0x79)
						o.PutU8(5)
					}
					if tc.dropBackpack {
						o.PutU8(0x78)
						o.PutU8(backpackSlot)
						o.PutU16(200)
					}
					o.PutU8(0x28)
				})
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			dialRealisticFixture(t, p)
			p.game.V.Containers[bagWindow] = &testclient.Container{}
			p.game.V.Containers[lootWindow] = &testclient.Container{}
			p.game.V.Inventory[backpackSlot] = &testclient.Item{ClientID: 200}
			if potion {
				p.game.V.Containers[bagWindow].Items = []testclient.Item{{ClientID: 302}}
			} else {
				p.game.V.Containers[lootWindow].Items = []testclient.Item{{ClientID: 300, Count: 2}}
				if tc.loseCarried {
					p.game.V.Containers[bagWindow].Items = []testclient.Item{{ClientID: 303}}
				}
			}
			if tc.dropGear {
				p.game.V.Inventory[5] = &testclient.Item{ClientID: 304}
			}
			p.checkHunter("idle", "", nil)
			var confirmed bool
			var want stock
			if potion {
				confirmed, want = p.potion(), stock{303: 1}
			} else {
				confirmed, want = p.loot(), stock{300: 2}
			}
			if tc.dropGear {
				want[304] = 1
			}
			var wantPotions, wantLoot int64
			switch {
			case tc.dropBackpack || tc.closeWithAck:
				want = stock{}
				if potion {
					want[302] = 1
				}
			case tc.noVial:
				want = stock{}
				wantPotions = 1
			case potion:
				wantPotions = 1
			default:
				wantLoot = 2
			}
			if tc.loseCarried {
				want[303] = 1
			}
			wantConfirmed := !tc.dropBackpack && !tc.closeWithAck
			if confirmed != wantConfirmed || !p.game.V.Removed {
				t.Fatalf("confirmation=%v removed=%v", confirmed, p.game.V.Removed)
			}
			p.hunterDeath()
			l := p.r.result.Conservation
			if !reflect.DeepEqual(p.deathStock, want) || l.HunterMismatch != tc.wantMismatch ||
				p.r.result.Failures["hunter_death_stock_unobservable"] != tc.wantBlind ||
				l.Potions != wantPotions || l.LootGold != wantLoot {
				t.Fatalf("death stock=%v ledger=%+v failures=%v", p.deathStock, l, p.r.result.Failures)
			}
			if tc.wantMismatch != 0 && (l.FirstMismatch == nil || !l.FirstMismatch.Dead) {
				t.Fatalf("death mismatch: %+v", l.FirstMismatch)
			}
		})
	}
}

func TestRealisticHunterSharedLoot(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{character: "Shared Loot Hunter"}
	for _, tc := range []struct {
		name                string
		removed, gained     uint8
		close, extra, wrong bool
	}{
		{name: "shared partial", removed: 5, gained: 1},
		{name: "shared no gain", removed: 5},
		{name: "decay", close: true},
		{name: "gain exceeds removal", removed: 1, gained: 2, wrong: true},
		{name: "gain exceeds request", removed: 5, gained: 3, wrong: true},
		{name: "unexpected item", removed: 2, gained: 2, extra: true, wrong: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := loadgenFixture(t, "action", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op != 0x78 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					switch tc.removed {
					case 1:
						o.PutU8(0x71)
						o.PutU8(lootWindow)
						o.PutU8(0)
						o.PutU16(300)
						o.PutU8(1)
					case 2, 5:
						o.PutU8(0x72)
						o.PutU8(lootWindow)
						o.PutU8(0)
						if tc.removed == 5 {
							o.PutU8(0x72)
							o.PutU8(lootWindow)
							o.PutU8(0)
						}
					}
					if tc.close {
						o.PutU8(0x6F)
						o.PutU8(lootWindow)
					}
					if tc.gained > 0 {
						fixtureBagItem(o, 300, tc.gained)
					}
					if tc.extra {
						fixtureBagItem(o, 303, 1)
					}
				})
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.r.timeout = 100 * time.Millisecond
			dialRealisticFixture(t, p)
			p.game.V.Containers[bagWindow] = &testclient.Container{}
			p.game.V.Containers[lootWindow] = &testclient.Container{
				Items: []testclient.Item{{ClientID: 300, Count: 2}, {ClientID: 300, Count: 3}},
			}
			p.checkHunter("idle", "", nil)
			p.loot()
			report := p.r.finishReport(context.Background(), false)
			l := report.Conservation
			if report.Complete == tc.wrong || (l.HunterMismatch != 0) != tc.wrong {
				t.Fatalf("complete=%v ledger=%+v", report.Complete, l)
			}
			if tc.wrong {
				m := l.FirstMismatch
				if m == nil || m.Stage != "loot" || m.GoldDelta != int64(tc.gained) ||
					m.WantGold != int64(min(tc.gained, tc.removed, 2)) || (m.ItemDelta[7636] == 1) != tc.extra {
					t.Fatalf("loot mismatch: %+v", m)
				}
			} else if l.FirstMismatch != nil || l.LootGold != int64(tc.gained) {
				t.Fatalf("ledger: %+v", l)
			}
		})
	}
}

func TestRealisticHunterPotionSplitFrames(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{character: "Potion Hunter"}
	for _, tc := range []struct {
		name         string
		extra, drain bool
		vial         bool
	}{
		{name: "exchange", vial: true},
		{name: "extra vial", extra: true, vial: true},
		{name: "in flight at shutdown", drain: true, vial: true},
		{name: "consumed without a vial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			addr := loadgenFixture(t, "action", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op != 0x84 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(0x72)
					o.PutU8(bagWindow)
					o.PutU8(0)
				})
				if tc.drain {
					cancel()
				}
				if tc.vial {
					put(c, func(o *netmsg.OutputMessage) {
						fixtureBagItem(o, 303, 1)
						if tc.extra {
							fixtureBagItem(o, 303, 1)
						}
					})
				}
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile = hunter
			p.r.pacer.ctx = ctx
			dialRealisticFixture(t, p)
			p.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 302}}}
			p.checkHunter("idle", "", nil)
			if !p.potion() {
				t.Fatal("potion exchange was not confirmed")
			}
			report := p.r.finishReport(context.Background(), false)
			l := report.Conservation
			if report.Complete == tc.extra || (l.HunterMismatch != 0) != tc.extra || l.Potions != 1 {
				t.Fatalf("complete=%v ledger=%+v", report.Complete, l)
			}
			if tc.extra {
				m := l.FirstMismatch
				if m == nil || m.Stage != "potion" || m.ItemDelta[7636] != 2 || m.WantItems[7636] != 1 {
					t.Fatalf("potion mismatch: %+v", m)
				}
			}
		})
	}
}

func TestRealisticHunterCombatLogout(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Combat Logout Hunter"}
	for _, tc := range []struct {
		name            string
		dead, endRound  bool
		missingBackpack bool
		initialGold     uint8
		wantLoss        int64
	}{
		{name: "confirmed logout preserves baseline", initialGold: 2, wantLoss: 1},
		{name: "confirmed logout missing backpack", missingBackpack: true, initialGold: 2, wantLoss: 2},
		{name: "confirmed logout missing empty backpack", missingBackpack: true},
		{name: "end of round after reconnect without backpack", missingBackpack: true, endRound: true, initialGold: 2, wantLoss: 2},
		{name: "refused logout preserves death observation", dead: true, initialGold: 2},
		{name: "end of round observes pending logout death", dead: true, endRound: true, initialGold: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var logouts, entries atomic.Int32
			game := maintenanceListener(t)
			addr, m := maintenanceLoginFixture(t, game, a, account{}, nil)
			packet := func(c *server.Conn, msg *netmsg.NetworkMessage) {
				op := msg.GetU8()
				switch op {
				case 0x14:
					if !tc.dead {
						c.Close()
						return
					}
					if logouts.Add(1) != 1 {
						if tc.endRound {
							put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
						}
						c.Close()
						return
					}
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0xB4)
						o.PutU8(byte(enums.MSG_STATUS_SMALL))
						o.PutString("You may not logout during or immediately after a fight!")
					})
					if !tc.endRound {
						put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
					}
				case 0x82:
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x6E)
						o.PutU8(bagWindow)
						o.PutU16(200)
						o.PutString("bag")
						o.PutU8(10)
						o.PutU8(0)
						o.PutU8(1)
						o.PutU16(300)
						o.PutU8(1)
					})
				}
			}
			err := m.Add(server.Service{ID: 0x0A, Checksum: true, SingleSocket: true, New: func(*server.Conn) server.Protocol {
				return &wireFixture{
					connect: func(c *server.Conn) {
						c.EnableChecksum()
						put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x1F); o.PutU32(0); o.PutU8(0) })
					},
					first: func(c *server.Conn, msg *netmsg.NetworkMessage) {
						if !fixtureKey(c, msg, 4) || msg.GetU8() != 0 || msg.GetString() != a.name ||
							msg.GetString() != a.character || msg.GetString() != a.password {
							c.Abort()
							return
						}
						missing := entries.Add(1) > 1 && tc.missingBackpack
						put(c, func(o *netmsg.OutputMessage) {
							fixtureMap(o, position.New(100, 100, 7))
							if missing {
								o.PutU8(0x79)
								o.PutU8(backpackSlot)
								return
							}
							o.PutU8(0x78)
							o.PutU8(backpackSlot)
							o.PutU16(200)
						})
					},
					packet: packet,
				}
			}}, game.Addr().(*net.TCPAddr).AddrPort().Port(), []netip.Addr{netip.MustParseAddr("127.0.0.1")})
			if err != nil {
				t.Fatal(err)
			}
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile = hunter
			p.r.pacer.ctx = ctx
			p.r.pacer.grants <- struct{}{}
			p.r.pacer.grants <- struct{}{}
			p.login()
			if p.game == nil {
				t.Fatal("initial login failed")
			}
			t.Cleanup(func() {
				if p.game != nil {
					_ = p.game.Close()
				}
			})
			bag := &testclient.Container{}
			if tc.initialGold != 0 {
				bag.Items = []testclient.Item{{ClientID: 300, Count: tc.initialGold}}
			}
			p.game.V.Containers[bagWindow] = bag
			p.checkHunter("idle", "", nil)
			p.disconnect("logout")
			if tc.dead && (p.game == nil || p.hunterLogoutAt.IsZero()) {
				t.Fatal("refused logout did not leave a pending hunter connection")
			}
			if tc.dead && tc.endRound {
				cancel()
				p.r.group(ctx, []*realPlayer{p})
				if p.game != nil || !p.dead || p.deathStock[300] != 2 || p.hunterStock != nil ||
					p.r.result.Actions["death"].Confirmed != 1 {
					t.Fatalf("shutdown: dead=%v stock=%v death stock=%v actions=%v", p.dead, p.hunterStock, p.deathStock, p.r.result.Actions)
				}
				return
			}
			deadline := time.Now().Add(time.Second)
			for p.game != nil && time.Now().Before(deadline) {
				p.disconnect("logout")
			}
			if p.game != nil {
				t.Fatal("logout did not finish")
			}
			p.r.pacer.grants <- struct{}{}
			p.r.pacer.grants <- struct{}{}
			p.login()
			if p.game == nil {
				t.Fatal("reconnect failed")
			}
			if tc.endRound {
				cancel()
				p.r.group(ctx, []*realPlayer{p})
				if p.game != nil || p.step != 0 || p.r.result.Actions["logout"].Confirmed != 2 {
					t.Fatalf("shutdown after reconnect: step=%d logout=%+v", p.step, p.r.result.Actions["logout"])
				}
			} else {
				if !tc.missingBackpack && !p.backpack() {
					t.Fatal("reconnected backpack did not open")
				}
				p.hunterBaseline()
				p.checkHunter("idle", "", nil)
			}
			report := p.r.finishReport(context.Background(), false)
			l := report.Conservation
			if tc.dead {
				if !report.Complete || l.HunterMismatch != 0 || l.DeathGold != 1 || report.Actions["return"].Confirmed != 1 {
					t.Fatalf("death: ledger=%+v actions=%v failures=%v", l, report.Actions, report.Failures)
				}
			} else {
				m := l.FirstMismatch
				if report.Complete || l.HunterMismatch != 1 || m == nil || m.GoldDelta != -tc.wantLoss ||
					m.Character != a.character || m.Dead ||
					(tc.missingBackpack && (m.Stage != "login" || m.Note != "equipped backpack missing")) {
					t.Fatalf("reconnect loss: complete=%v mismatch=%+v count=%d", report.Complete, m, l.HunterMismatch)
				}
			}
		})
	}
}

func fixtureBagItem(o *netmsg.OutputMessage, id uint16, count uint8) {
	o.PutU8(0x70)
	o.PutU8(bagWindow)
	o.PutU16(id)
	if id == 300 {
		o.PutU8(count)
	}
}

func TestRealisticShopDrain(t *testing.T) {
	const npc = "Fixture Shop"
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, name := range []string{"cancel after sell", "late between turns", "late before logout", "shop cooldown refusal", "missing reply"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			late := name == "late between turns" || name == "late before logout"
			refused := name == "shop cooldown refusal"
			var speech int
			var logouts atomic.Int32
			goods := func(c *server.Conn) {
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(0x7B)
					o.PutU32(2)
					o.PutU8(0)
				})
			}
			inventory := func(c *server.Conn) {
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(0x72)
					o.PutU8(bagWindow)
					o.PutU8(0)
					fixtureBagItem(o, 300, 2)
				})
			}
			addr := loadgenFixture(t, "shop", a, &logouts, func(c *server.Conn, op byte) {
				switch op {
				case 0x96:
					speech++
					if speech == 1 {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xAA)
							o.PutU32(1)
							o.PutString(npc)
							o.PutU16(0)
							o.PutU8(byte(enums.SPEAK_PRIVATE_NP))
							o.PutPosition(position.New(100, 100, 7))
							o.PutString("Welcome")
						})
					} else if speech == 2 {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0x7A)
							o.PutU8(1)
							o.PutU16(303)
							o.PutU8(0)
							o.PutString("vial")
							o.PutU32(0)
							o.PutU32(0)
							o.PutU32(2)
						})
					}
				case 0x7B:
					if name == "cancel after sell" {
						cancel()
						put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x1E) })
						goods(c)
						inventory(c)
					}
					if refused {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xB4)
							o.PutU8(byte(enums.MSG_STATUS_SMALL))
							o.PutString("Sorry, you have to wait.")
						})
					}
				case 0x7C:
					if late {
						goods(c)
						inventory(c)
					}
				case 0x14:
					logouts.Add(1)
					c.Close()
				}
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.r.pacer.ctx = ctx
			p.r.shopNPC = npc
			p.r.timeout = 250 * time.Millisecond
			p.profile = merchant
			dialRealisticFixture(t, p)
			v := p.game.V
			v.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 303}}}
			v.Creatures[2] = &testclient.Creature{Name: npc}
			v.CreaturePos[2] = v.Pos
			p.shop(false)
			if late && p.shopPending == nil {
				t.Fatal("sale did not remain pending after its first deadline")
			}
			if name == "late between turns" {
				for deadline := time.Now().Add(p.r.timeout); p.shopPending != nil && time.Now().Before(deadline); {
					p.poll(10*time.Millisecond, "settle")
					p.step = 6
					p.merchantTurn(nil)
				}
			}
			checkSale := func() {
				l := &p.r.result.Conservation
				if l.NetNPCGold != 2 || !reflect.DeepEqual(l.NetNPCItems, stock{7636: -1}) || l.NPCMismatch != 0 ||
					p.r.result.Actions["sell"].Sent != 1 || p.r.result.Actions["sell"].Confirmed != 1 || len(p.r.result.Failures) != 0 {
					t.Fatalf("sale: %+v, ledger: %+v, failures: %v", p.r.result.Actions["sell"], l, p.r.result.Failures)
				}
			}
			if refused || name == "missing reply" {
				p.disconnect("logout")
				r := &p.r.result
				want := 1
				if refused {
					want = 0
				}
				if r.Actions["sell"] != (actionCount{Sent: 1}) || r.Failures["npc_missing_confirmation"] != want ||
					len(r.Failures) != want || r.Conservation.NetNPCGold != 0 || len(r.Conservation.NetNPCItems) != 0 {
					t.Fatalf("sale: %+v, ledger: %+v, failures: %v", r.Actions["sell"], r.Conservation, r.Failures)
				}
				return
			}
			if name != "late before logout" {
				checkSale()
			}
			cancel()
			p.disconnect("logout")
			checkSale()
			if logouts.Load() != 1 {
				t.Fatalf("logout count: %d", logouts.Load())
			}
		})
	}
}

func TestRealisticShopStaleGoods(t *testing.T) {
	const npc = "Fixture Shop"
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	cases := []struct {
		name           string
		sendLateStock  bool
		wantGold       int64
		wantItems      stock
		wantSell       actionCount
		wantNoEffect   int
		wantRemembered bool
	}{
		{
			name:          "late stock",
			sendLateStock: true,
			wantGold:      2,
			wantItems:     stock{7636: -1},
			wantSell:      actionCount{Sent: 1, Confirmed: 1},
		},
		{
			name:           "silent miss",
			wantItems:      stock{},
			wantSell:       actionCount{Sent: 1},
			wantNoEffect:   1,
			wantRemembered: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sendLateStock := tc.sendLateStock
			var speech int
			addr := loadgenFixture(t, "shop", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				switch op {
				case 0x96:
					speech++
					if speech == 1 {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0xAA)
							o.PutU32(1)
							o.PutString(npc)
							o.PutU16(0)
							o.PutU8(byte(enums.SPEAK_PRIVATE_NP))
							o.PutPosition(position.New(100, 100, 7))
							o.PutString("Welcome")
						})
					} else if speech == 2 {
						put(c, func(o *netmsg.OutputMessage) {
							o.PutU8(0x7A)
							o.PutU8(1)
							o.PutU16(303)
							o.PutU8(0)
							o.PutString("vial")
							o.PutU32(0)
							o.PutU32(0)
							o.PutU32(2)
						})
					}
				case 0x7B:
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x7B)
						o.PutU32(0)
						o.PutU8(0)
					})
				case 0x7C:
					if !sendLateStock {
						return
					}
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x72)
						o.PutU8(bagWindow)
						o.PutU8(0)
						fixtureBagItem(o, 300, 2)
					})
				}
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.r.shopNPC = npc
			p.r.timeout = 300 * time.Millisecond
			p.profile = merchant
			dialRealisticFixture(t, p)
			v := p.game.V
			v.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 303}}}
			v.Creatures[2] = &testclient.Creature{Name: npc}
			v.CreaturePos[2] = v.Pos
			p.shop(false)
			if p.shopPending == nil {
				t.Fatal("stale goods closed the sale before the stock moved")
			}
			// The shop deadline decides the miss. The extra second only stops a hung poll.
			for deadline := time.Now().Add(p.r.timeout + time.Second); p.shopPending != nil && time.Now().Before(deadline); {
				p.poll(10*time.Millisecond, "settle")
				p.checkMerchant(false)
			}
			r := p.r.result
			l := &r.Conservation
			if p.shopPending != nil || l.NetNPCGold != tc.wantGold || !reflect.DeepEqual(l.NetNPCItems, tc.wantItems) ||
				l.NPCMismatch != 0 || r.Actions["sell"] != tc.wantSell || r.NoEffect["sell"] != tc.wantNoEffect ||
				r.Failures["merchant_unexpected_delta"] != 0 || len(r.Failures) != 0 ||
				p.offerDead(false, 303, 0) != tc.wantRemembered {
				t.Fatalf("%s: pending=%v sell=%+v ledger=%+v no_effect=%v failures=%v remembered=%v",
					tc.name, p.shopPending != nil, r.Actions["sell"], l, r.NoEffect, r.Failures, p.offerDead(false, 303, 0))
			}
		})
	}
}

// waitClose treats the test deadline as a hang guard. The caller decides
// success from the packets the operation observed.
func waitClose(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-failGuard(t):
		t.Fatal("close did not return")
	}
}

// heldConn blocks a game read until the test delivers a frame or the read
// deadline passes. The deadline uses the bubble clock, so a withheld frame
// does not move the shop timeout.
type heldConn struct {
	mu       sync.Mutex
	buf      []byte
	deadline time.Time
	closed   bool
	once     bool
	writes   int
	kick     chan struct{}
}

func newHeldConn() *heldConn {
	return &heldConn{kick: make(chan struct{}, 1)}
}

func (c *heldConn) signal() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func (c *heldConn) deliver(frame []byte) {
	c.mu.Lock()
	c.buf = append(c.buf, frame...)
	c.mu.Unlock()
	c.signal()
}

// endRead finishes one blocked read with a timeout. A settle poll treats that
// empty read as quiet. The shop deadline does not move.
func (c *heldConn) endRead() {
	c.mu.Lock()
	c.once = true
	c.mu.Unlock()
	c.signal()
}

func (c *heldConn) Read(b []byte) (int, error) {
	for {
		c.mu.Lock()
		if len(c.buf) > 0 {
			n := copy(b, c.buf)
			c.buf = c.buf[n:]
			c.mu.Unlock()
			return n, nil
		}
		if c.closed {
			c.mu.Unlock()
			return 0, io.EOF
		}
		if c.once {
			c.once = false
			c.mu.Unlock()
			return 0, os.ErrDeadlineExceeded
		}
		deadline := c.deadline
		kick := c.kick
		c.mu.Unlock()
		if deadline.IsZero() {
			<-kick
			continue
		}
		wait := time.Until(deadline)
		if wait <= 0 {
			return 0, os.ErrDeadlineExceeded
		}
		timer := time.NewTimer(wait)
		select {
		case <-kick:
			if !timer.Stop() {
				<-timer.C
			}
		case <-timer.C:
			return 0, os.ErrDeadlineExceeded
		}
	}
}

func (c *heldConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	c.writes++
	c.mu.Unlock()
	return len(b), nil
}

func (c *heldConn) writeCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writes
}

func (c *heldConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.signal()
	return nil
}

func (c *heldConn) LocalAddr() net.Addr  { return servedAddr{} }
func (c *heldConn) RemoteAddr() net.Addr { return servedAddr{} }

func (c *heldConn) SetDeadline(deadline time.Time) error { return c.SetReadDeadline(deadline) }

func (c *heldConn) SetReadDeadline(deadline time.Time) error {
	c.mu.Lock()
	c.deadline = deadline
	c.mu.Unlock()
	return nil
}

func (c *heldConn) SetWriteDeadline(time.Time) error { return nil }

func plainFrame(payload []byte) []byte {
	return append(binary.LittleEndian.AppendUint16(nil, uint16(len(payload))), payload...)
}

func appendU16(b []byte, n int) []byte {
	return binary.LittleEndian.AppendUint16(b, uint16(n))
}

func appendU32(b []byte, n uint32) []byte {
	return binary.LittleEndian.AppendUint32(b, n)
}

func appendString(b []byte, s string) []byte {
	return append(appendU16(b, len(s)), s...)
}

func npcLine(name, text string) []byte {
	b := appendString([]byte{0xAA, 1, 0, 0, 0}, name)
	b = append(b, 0, 0, byte(enums.SPEAK_PRIVATE_NP))
	b = append(appendU16(appendU16(b, 100), 100), 7)
	return appendString(b, text)
}

func TestIdenticalGoodsCloseOnTheShopWindow(t *testing.T) {
	// The window stays withheld until the purchase blocks on its reply read.
	// The bubble clock does not advance across that read, so the shop deadline
	// cannot be what closes the purchase. A predicate that still requires a
	// stock change leaves the goroutine blocked and fails.
	synctest.Test(t, func(t *testing.T) {
		const npc = "Fixture Shop"
		const miss = "You do not have enough capacity."
		catalog := realisticCatalog(t)
		conn := newHeldConn()
		t.Cleanup(func() { _ = conn.Close() })
		p := realisticFixturePlayer(t, "", account{"soak-account", "soak-password", "Soak Merchant"}, catalog)
		p.r.shopNPC = npc
		p.r.timeout = 5 * time.Second
		p.profile = merchant
		p.game = testclient.SessionConn(conn, time.Second)
		v := p.game.V
		v.Pos = position.New(100, 100, 7)
		v.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 300, Count: 5}}}
		v.Creatures[2] = &testclient.Creature{Name: npc}
		v.CreaturePos[2] = v.Pos

		greet := npcLine(npc, "Welcome")
		offers := append(appendU16([]byte{0x7A, 1}, 303), 0)
		offers = appendString(offers, "vial")
		offers = appendU32(offers, 0)
		offers = appendU32(offers, 1)
		offers = appendU32(offers, 0)
		window := append(appendU32([]byte{0x7B}, 5), 0)
		window = append(window, npcLine(npc, miss)...)

		open := func() {
			t.Helper()
			synctest.Wait()
			conn.deliver(plainFrame(greet))
			synctest.Wait()
			conn.deliver(plainFrame(offers))
			synctest.Wait()
			conn.endRead()
			synctest.Wait()
		}
		release := func(done <-chan struct{}) {
			t.Helper()
			select {
			case <-done:
			default:
				_ = conn.Close()
				synctest.Wait()
				<-done
			}
		}
		failOpen := func(done <-chan struct{}, format string, args ...any) {
			t.Helper()
			release(done)
			t.Fatalf(format, args...)
		}

		done := make(chan struct{})
		sent := conn.writeCount()
		go func() {
			defer close(done)
			p.shop(true)
		}()
		open()
		select {
		case <-done:
			t.Fatal("purchase closed before the shop window")
		default:
		}
		// hi, trade, and the purchase. Close and bye run only after the window.
		if got := conn.writeCount() - sent; got != 3 {
			failOpen(done, "purchase was not sent: writes=%d", got)
		}
		windowAt := time.Now()
		conn.deliver(plainFrame(window))
		synctest.Wait()
		conn.endRead()
		synctest.Wait()
		select {
		case <-done:
		default:
			failOpen(done, "purchase stayed open after the shop window")
		}
		if time.Since(windowAt) >= p.r.timeout {
			t.Fatal("purchase closed on the deadline")
		}
		if p.shopPending != nil || p.r.result.NoEffect["purchase"] != 1 ||
			p.r.result.NPCMessages[miss] != 1 ||
			p.r.result.Actions["purchase"] != (actionCount{Sent: 1}) || len(p.r.result.Failures) != 0 ||
			!p.offerDead(true, 303, 0) {
			t.Fatalf("purchase=%+v no_effect=%v npc=%v failures=%v pending=%v",
				p.r.result.Actions["purchase"], p.r.result.NoEffect, p.r.result.NPCMessages, p.r.result.Failures, p.shopPending != nil)
		}
		// Close and bye follow the miss. Another purchase would be a sixth write.
		if got := conn.writeCount() - sent; got != 5 {
			t.Fatalf("purchase writes=%d", got)
		}

		sent = conn.writeCount()
		again := make(chan struct{})
		go func() {
			defer close(again)
			p.shop(true)
		}()
		open()
		select {
		case <-again:
		default:
			failOpen(again, "remembered offer waited for another window")
		}
		// The remembered offer skips the purchase: hi, trade, close, bye.
		if got := conn.writeCount() - sent; got != 4 {
			t.Fatalf("offer was sent again: writes=%d", got)
		}
	})
}

func TestRefusedTradeClosesOnTheTradeEnd(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"first", "fixture", "First Merchant"}
	b := account{"second", "fixture", "Second Merchant"}
	first := make(chan *server.Conn, 1)
	var offers atomic.Int32
	offer := func(c *server.Conn, op byte) {
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(op)
			o.PutString("fixture")
			o.PutU8(0)
		})
	}
	aAddr := loadgenFixture(t, "trade", a, new(atomic.Int32), func(c *server.Conn, op byte) {
		if op == 0x7D {
			offers.Add(1)
			first <- c
			offer(c, 0x7D)
		}
	})
	var firstConn *server.Conn
	bAddr := loadgenFixture(t, "trade", b, new(atomic.Int32), func(c *server.Conn, op byte) {
		switch op {
		case 0x7D:
			firstConn = <-first
			offer(firstConn, 0x7E)
		case 0x7F:
			refuse := func(conn *server.Conn) {
				put(conn, func(o *netmsg.OutputMessage) {
					o.PutU8(0xB4)
					o.PutU8(byte(enums.MSG_INFO_DESCR))
					o.PutString("Trade could not be completed.")
					o.PutU8(0x7F)
				})
			}
			refuse(firstConn)
			refuse(c)
		}
	})
	p := realisticFixturePlayer(t, aAddr, a, catalog)
	peer := realisticFixturePlayer(t, bAddr, b, catalog)
	for _, player := range []*realPlayer{p, peer} {
		player.profile = merchant
		// Bounds a missing reply. Passing does not depend on how soon the trade ends.
		player.r.timeout = 5 * time.Second
		dialRealisticFixture(t, player)
	}
	x, y := testclient.Item{ClientID: fixtureLeatherHelmet}, testclient.Item{ClientID: 303}
	p.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{x}}
	peer.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{y}}
	waitClose(t, func() { p.exchange(peer, offerItem{item: x}, offerItem{item: y}) })
	if p.r.result.NoEffect["trade"] != 1 ||
		p.r.result.Actions["trade"] != (actionCount{Sent: 1}) || len(p.r.result.Failures) != 0 ||
		!p.tradeDead(x.ClientID, y.ClientID) {
		t.Fatalf("trade=%+v no_effect=%v failures=%v remembered=%v",
			p.r.result.Actions["trade"], p.r.result.NoEffect, p.r.result.Failures, p.tradeDead(x.ClientID, y.ClientID))
	}
	waitClose(t, func() { p.trade(peer) })
	if offers.Load() != 1 {
		t.Fatalf("refused pair was offered again: %d", offers.Load())
	}
}

func TestRealisticBankDrain(t *testing.T) {
	const npc = "Fixture Banker"
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, tc := range []struct {
		name, prompt string
		cancelAt     int32
		silent       bool
	}{
		{"before amount", "How much would you like to deposit?", 3, false},
		{"before confirmation", "Deposit 1 gold coin?", 3, false},
		{"after confirmation", "Deposit 1 gold coin?", 4, false},
		{"silence after confirmation", "Deposit 1 gold coin?", 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var speech, logouts atomic.Int32
			addr := loadgenFixture(t, "bank", a, &logouts, func(c *server.Conn, op byte) {
				switch op {
				case 0x96:
					n := speech.Add(1)
					if n == tc.cancelAt {
						cancel()
					}
					var reply string
					switch n {
					case 1:
						reply = "Welcome"
					case 2:
						reply = "Your account balance is 5 gold coins."
					case 3:
						reply = tc.prompt
					case 4:
						if n != tc.cancelAt || tc.silent {
							return
						}
						reply = "Deposit successful."
					default:
						return
					}
					put(c, func(o *netmsg.OutputMessage) {
						if n == 4 {
							o.PutU8(0x72)
							o.PutU8(bagWindow)
							o.PutU8(0)
							fixtureBagItem(o, 300, 1)
						}
						o.PutU8(0xAA)
						o.PutU32(1)
						o.PutString(npc)
						o.PutU16(0)
						o.PutU8(byte(enums.SPEAK_PRIVATE_NP))
						o.PutPosition(position.New(100, 100, 7))
						o.PutString(reply)
					})
				case 0x14:
					logouts.Add(1)
					c.Close()
				}
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.r.pacer.ctx = ctx
			p.r.bankNPC = npc
			p.r.timeout = 250 * time.Millisecond
			p.profile = merchant
			dialRealisticFixture(t, p)
			v := p.game.V
			v.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 300, Count: 2}}}
			v.Creatures[2] = &testclient.Creature{Name: npc}
			v.CreaturePos[2] = v.Pos
			p.bank(true)
			wantGold, wantUnobservable := int64(2), 0
			var wantConfirm actionCount
			if tc.cancelAt == 4 {
				wantUnobservable = 1
				wantConfirm.Sent = 1
				if !tc.silent {
					wantGold = 1
					wantConfirm.Confirmed = 1
				}
			}
			if got := p.carried()[300]; got != wantGold {
				t.Fatalf("carried gold: got %d, want %d", got, wantGold)
			}
			p.disconnect("logout")
			p.r.bots, p.r.duration = 1, time.Second
			p.r.result.Admitted, p.r.result.DurationSeconds = 1, p.r.duration.Seconds()
			r := p.r.finishReport(t.Context(), false)
			balance, deposit, confirm := r.Actions["bank_balance"], r.Actions["deposit"], r.Actions["bank_confirm"]
			// The closing balance is still asked after cancel. This fixture does not answer it.
			if speech.Load() != tc.cancelAt+1 || logouts.Load() != 1 ||
				balance.Sent != 2 || balance.Confirmed != 1 || deposit.Sent != 1 || deposit.Confirmed != 0 ||
				confirm.Sent != wantConfirm.Sent || confirm.Confirmed != wantConfirm.Confirmed ||
				r.Complete != (wantUnobservable == 0) ||
				r.Failures["bank_balance_unobservable"] != wantUnobservable || len(r.Failures) != wantUnobservable {
				t.Fatalf("speech=%d logouts=%d complete=%v actions=%v failures=%v", speech.Load(), logouts.Load(), r.Complete, r.Actions, r.Failures)
			}
		})
	}
}

func TestRealisticBankClosingBalance(t *testing.T) {
	// The closing balance read still goes out after the run context ends.
	// The report fails when that answer is missing or does not match the coins.
	const npc = "Fixture Banker"
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, tc := range []struct {
		name         string
		finalText    string
		wantBalance  actionCount
		wantDeposit  actionCount
		wantFailure  int
		wantGoldMiss int
		wantComplete bool
	}{
		{
			name:         "reconciled after cancel",
			finalText:    "Your account balance is 6 gold coins.",
			wantBalance:  actionCount{Sent: 2, Confirmed: 2},
			wantDeposit:  actionCount{Sent: 1, Confirmed: 1},
			wantComplete: true,
		},
		{
			name:        "omitted balance",
			wantBalance: actionCount{Sent: 2, Confirmed: 1},
			wantDeposit: actionCount{Sent: 1},
			wantFailure: 1,
		},
		{
			name:         "diverged balance",
			finalText:    "Your account balance is 5 gold coins.",
			wantBalance:  actionCount{Sent: 2, Confirmed: 2},
			wantDeposit:  actionCount{Sent: 1, Confirmed: 1},
			wantGoldMiss: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var speech atomic.Int32
			var closingAfterCancel atomic.Bool
			addr := loadgenFixture(t, "bank", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op == 0x14 {
					c.Close()
					return
				}
				if op != 0x96 {
					return
				}
				n := speech.Add(1)
				if n == 4 {
					cancel()
				}
				if n == 5 && ctx.Err() != nil {
					closingAfterCancel.Store(true)
				}
				var reply string
				switch n {
				case 1:
					reply = "Welcome"
				case 2:
					reply = "Your account balance is 5 gold coins."
				case 3:
					reply = "Deposit 1 gold coin?"
				case 4:
					reply = "You have deposited 1 gold coin."
				case 5:
					reply = tc.finalText
				default:
					return
				}
				if reply == "" {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					if n == 4 {
						o.PutU8(0x72)
						o.PutU8(bagWindow)
						o.PutU8(0)
						fixtureBagItem(o, 300, 1)
					}
					o.PutU8(0xAA)
					o.PutU32(1)
					o.PutString(npc)
					o.PutU16(0)
					o.PutU8(byte(enums.SPEAK_PRIVATE_NP))
					o.PutPosition(position.New(100, 100, 7))
					o.PutString(reply)
				})
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.r.pacer.ctx = ctx
			p.r.bankNPC = npc
			p.r.timeout = 200 * time.Millisecond
			p.profile = merchant
			dialRealisticFixture(t, p)
			v := p.game.V
			v.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 300, Count: 2}}}
			v.Creatures[2] = &testclient.Creature{Name: npc}
			v.CreaturePos[2] = v.Pos
			p.bank(true)
			if got := p.carried()[300]; got != 1 {
				t.Fatalf("carried gold: got %d, want 1", got)
			}
			p.disconnect("logout")
			p.r.bots, p.r.duration = 1, time.Second
			p.r.result.Admitted, p.r.result.DurationSeconds = 1, p.r.duration.Seconds()
			r := p.r.finishReport(t.Context(), false)
			balance, deposit := r.Actions["bank_balance"], r.Actions["deposit"]
			confirm := r.Actions["bank_confirm"]
			same := func(got, want actionCount) bool { return got.Sent == want.Sent && got.Confirmed == want.Confirmed }
			if !closingAfterCancel.Load() || speech.Load() != 5 ||
				!same(balance, tc.wantBalance) || !same(deposit, tc.wantDeposit) ||
				!same(confirm, actionCount{Sent: 1, Confirmed: 1}) ||
				r.Complete != tc.wantComplete ||
				r.Failures["bank_balance_unobservable"] != tc.wantFailure || len(r.Failures) != tc.wantFailure ||
				r.Conservation.BankGoldMismatch != tc.wantGoldMiss {
				t.Fatalf("speech=%d after=%v complete=%v balance=%+v deposit=%+v confirm=%+v goldMiss=%d failures=%v",
					speech.Load(), closingAfterCancel.Load(), r.Complete, balance, deposit, confirm,
					r.Conservation.BankGoldMismatch, r.Failures)
			}
		})
	}
}

func TestRealisticMerchantUnexpectedDelta(t *testing.T) {
	p := realisticFixturePlayer(t, "", account{}, realisticCatalog(t))
	bag := &testclient.Container{}
	p.game = &testclient.Game{V: &testclient.View{Containers: map[uint8]*testclient.Container{bagWindow: bag}}}
	if !p.checkMerchant(false) {
		t.Fatal("merchant baseline was not established")
	}
	bag.Items = []testclient.Item{{ClientID: 300, Count: 2}}
	if p.checkMerchant(false) || !p.checkMerchant(false) || p.r.result.Failures["merchant_unexpected_delta"] != 1 {
		t.Fatalf("unexpected stock delta was not reported exactly once: %v", p.r.result.Failures)
	}
}

func TestRealisticMerchantDeathDrop(t *testing.T) {
	catalog := realisticCatalog(t)
	conn := newHeldConn()
	t.Cleanup(func() { _ = conn.Close() })
	p := realisticFixturePlayer(t, "", account{"soak-account", "soak-password", "Soak Merchant"}, catalog)
	p.profile = merchant
	p.game = testclient.SessionConn(conn, time.Second)
	bag := &testclient.Container{Items: []testclient.Item{{ClientID: 303}}}
	p.game.V.Containers[bagWindow] = bag
	if !p.checkMerchant(false) {
		t.Fatal("merchant baseline was not established")
	}
	bag.Items = nil
	conn.deliver(plainFrame([]byte{0x28}))
	if p.checkMerchant(false) || p.r.result.Failures["merchant_unexpected_delta"] != 0 || len(p.r.result.Failures) != 0 ||
		!p.dead || p.r.result.Actions["death"].Confirmed != 1 {
		t.Fatalf("death drop: dead=%v death=%+v failures=%v", p.dead, p.r.result.Actions["death"], p.r.result.Failures)
	}
}

func TestRealisticMerchantLossWithoutRemoval(t *testing.T) {
	catalog := realisticCatalog(t)
	conn := newHeldConn()
	t.Cleanup(func() { _ = conn.Close() })
	p := realisticFixturePlayer(t, "", account{"soak-account", "soak-password", "Soak Merchant"}, catalog)
	p.profile = merchant
	p.game = testclient.SessionConn(conn, time.Second)
	bag := &testclient.Container{Items: []testclient.Item{{ClientID: 303}}}
	p.game.V.Containers[bagWindow] = bag
	if !p.checkMerchant(false) {
		t.Fatal("merchant baseline was not established")
	}
	bag.Items = nil
	started := time.Now()
	if p.checkMerchant(false) || !p.checkMerchant(false) || p.r.result.Failures["merchant_unexpected_delta"] != 1 || p.dead {
		t.Fatalf("unexplained loss: dead=%v failures=%v", p.dead, p.r.result.Failures)
	}
	if waited := time.Since(started); waited < deathDrainLimit {
		t.Fatalf("loss was reported before the removal window: %s", waited)
	}
}

func TestRealisticDepotWindowCloses(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, tc := range []struct {
		name           string
		opened, closed byte
	}{
		{"locker closes", lockerWindow, lockerWindow},
		{"depot closes", depotWindow, depotWindow},
		{"bag closes", depotWindow, bagWindow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var moves atomic.Int32
			addr := loadgenFixture(t, "depot", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op == 0x78 {
					moves.Add(1)
					return
				}
				if op != 0x82 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(0x6E)
					o.PutU8(tc.opened)
					o.PutU16(200)
					o.PutString("fixture")
					o.PutU8(10)
					o.PutU8(0)
					o.PutU8(1)
					o.PutU16(303)
					o.PutU8(0x6F)
					o.PutU8(tc.closed)
				})
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			dialRealisticFixture(t, p)
			v := p.game.V
			v.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 303}}}
			if tc.opened == lockerWindow {
				v.Tiles[v.Pos] = []testclient.Thing{{Item: &testclient.Item{ClientID: 304}}}
			} else {
				v.Containers[lockerWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: 304}}}
			}
			p.depot(tc.closed == bagWindow)
			if v.Containers[tc.closed] != nil || moves.Load() != 0 || p.r.result.Actions["open_container"].Sent != 1 {
				t.Fatalf("closed window=%v moves=%d actions=%v", v.Containers[tc.closed], moves.Load(), p.r.result.Actions)
			}
		})
	}
}

const fixtureLeatherHelmet = 305

func TestRealisticDepotDelayedStock(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, tc := range []struct {
		name           string
		received       int
		late           bool
		lateDuplicate  bool
		refusal        string
		closeOnRefusal bool
		refusalDelta   int64
	}{
		{name: "split frames", received: 1},
		{name: "after timeout", received: 1, late: true},
		{name: "full container", refusal: "You cannot put more objects in this container."},
		{name: "out of reach", refusal: "Destination is out of reach."},
		{name: "refusal with closed backpack, conserved", refusal: "Sorry, not possible.", closeOnRefusal: true},
		{name: "refusal with closed backpack, lost", refusal: "Sorry, not possible.", closeOnRefusal: true, refusalDelta: -1},
		{name: "refusal with closed backpack, duplicated", refusal: "Sorry, not possible.", closeOnRefusal: true, refusalDelta: 1},
		{name: "duplicate", received: 2},
		{name: "depot-only duplicate after settlement", received: 1, lateDuplicate: true},
		{name: "loss"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			addr := loadgenFixture(t, "depot", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op == 0x82 && tc.closeOnRefusal {
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x6E)
						o.PutU8(bagWindow)
						o.PutU16(200)
						o.PutString("fixture")
						o.PutU8(10)
						o.PutU8(0)
						o.PutU8(0)
					})
					return
				}
				if op != 0x78 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					if tc.refusal != "" {
						if tc.closeOnRefusal {
							o.PutU8(0x6F)
							o.PutU8(bagWindow)
							switch tc.refusalDelta {
							case -1:
								o.PutU8(0x72)
								o.PutU8(depotWindow)
								o.PutU8(0)
							case 1:
								o.PutU8(0x70)
								o.PutU8(depotWindow)
								o.PutU16(fixtureLeatherHelmet)
							}
						}
						o.PutU8(0xB4)
						o.PutU8(byte(enums.MSG_STATUS_SMALL))
						o.PutString(tc.refusal)
						return
					}
					o.PutU8(0x72)
					o.PutU8(depotWindow)
					o.PutU8(0)
				})
				if tc.refusal != "" {
					return
				}
				if tc.late {
					<-release
				}
				if tc.received != 0 {
					put(c, func(o *netmsg.OutputMessage) {
						for range tc.received {
							fixtureBagItem(o, fixtureLeatherHelmet, 1)
						}
					})
				}
				if tc.lateDuplicate {
					<-release
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x70)
						o.PutU8(depotWindow)
						o.PutU16(fixtureLeatherHelmet)
					})
				}
			})
			t.Cleanup(unblock)
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile = merchant
			p.r.timeout = 300 * time.Millisecond
			dialRealisticFixture(t, p)
			p.game.V.Containers[bagWindow] = &testclient.Container{}
			p.game.V.Containers[depotWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: fixtureLeatherHelmet}}}
			if !p.checkMerchant(false) {
				t.Fatal("merchant baseline was not established")
			}
			before := p.stock(bagWindow, depotWindow)
			storage := p.depotStock
			p.depot(false)
			if tc.refusal != "" {
				if p.depotPending != nil || p.broken {
					t.Fatal("refusal did not settle depot move")
				}
				if tc.closeOnRefusal {
					move := p.depotReconcile
					if move == nil || !reflect.DeepEqual(move.before, before) || p.checkMerchant(false) || p.depotReconcile != move ||
						!reflect.DeepEqual(p.depotStock, storage) || p.r.result.Conservation.DepotMismatch != 0 {
						t.Fatal("refusal with closed backpack did not retain the full stock baseline")
					}
					if !p.openContainer(bagWindow, func() error { return p.game.UseItem(testclient.InventoryPos(backpackSlot), 200, 0, bagWindow) }) ||
						!p.checkMerchant(false) || p.depotReconcile != nil {
						t.Fatal("reopened backpack did not resolve the refused move's stock check")
					}
					if tc.refusalDelta != 0 {
						m := p.r.result.Conservation.FirstMismatch
						if m == nil || m.Action != "depot" || m.Stage != "depot_take" || m.ItemDelta[2461] != tc.refusalDelta {
							t.Fatalf("want a depot_take mismatch of %d, got %+v", tc.refusalDelta, m)
						}
					}
				} else {
					p.depot(false)
					if p.depotPending != nil || p.r.result.Actions["depot_take"].Sent != 2 {
						t.Fatal("merchant could not send a new move after a refusal")
					}
				}
			}
			if tc.late {
				if p.depotPending == nil || p.checkMerchant(false) {
					t.Fatal("unsettled transfer stopped being tracked")
				}
				unblock()
				if !p.wait("settle", func(testclient.Event) bool { return p.checkMerchant(false) }, p.r.timeout) {
					t.Fatal("late transfer was not reconciled")
				}
			}
			if tc.lateDuplicate {
				if p.depotPending != nil || p.r.result.Actions["depot_take"].Confirmed != 1 || p.r.result.Conservation.DepotMismatch != 0 {
					t.Fatal("initial frames did not settle a clean move")
				}
				unblock()
				if !p.wait("depot", containerChange(depotWindow), p.r.timeout) {
					t.Fatal("separate depot update did not arrive")
				}
				p.checkMerchant(false)
				if m := p.r.result.Conservation.FirstMismatch; m == nil || m.Action != "depot" || m.ItemDelta[2461] != 1 {
					t.Fatalf("late duplicate was not reconciled as a depot delta: %+v", m)
				}
			}
			p.checkMerchant(true)
			p.checkMerchant(false)
			got := p.r.result
			wantMismatch, wantMissing := 0, 0
			if tc.received != 1 && tc.refusal == "" {
				wantMissing = 1
			}
			if tc.lateDuplicate || wantMissing != 0 || tc.refusalDelta != 0 {
				wantMismatch = 1
			}
			if action := got.Actions["depot_take"]; tc.closeOnRefusal && (action.Sent != 1 || action.Confirmed != 0) {
				t.Fatalf("refused move changed its counters after reconciliation: %+v", action)
			}
			if got.Failures["merchant_unexpected_delta"] != 0 ||
				got.Failures["merchant_storage_unobservable"] != 0 ||
				got.Failures["depot_missing_confirmation"] != wantMissing ||
				got.Conservation.DepotMismatch != wantMismatch ||
				(got.Actions["depot_take"].Confirmed == 1) != (tc.received == 1) {
				t.Fatalf("wrong result for delayed depot stock: %+v", got)
			}
		})
	}
}

func TestRealisticExchangeDelayedStock(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"first", "fixture", "First Merchant"}
	b := account{"second", "fixture", "Second Merchant"}
	for _, tc := range []struct {
		name       string
		received   int
		wrongOwner bool
	}{
		{name: "split frames", received: 1},
		{name: "duplicate", received: 2},
		{name: "loss"},
		{name: "wrong ownership", wrongOwner: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := make(chan *server.Conn, 1)
			offer := func(c *server.Conn, op byte) {
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(op)
					o.PutString("fixture")
					o.PutU8(0)
				})
			}
			aAddr := loadgenFixture(t, "trade", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op == 0x7D {
					first <- c
					offer(c, 0x7D)
				}
			})
			var firstConn *server.Conn
			bAddr := loadgenFixture(t, "trade", b, new(atomic.Int32), func(c *server.Conn, op byte) {
				switch op {
				case 0x7D:
					firstConn = <-first
					offer(firstConn, 0x7E)
				case 0x7F:
					put(firstConn, func(o *netmsg.OutputMessage) { o.PutU8(0x7F) })
					put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x7F) })
					put(firstConn, func(o *netmsg.OutputMessage) {
						if !tc.wrongOwner {
							o.PutU8(0x72)
							o.PutU8(bagWindow)
							o.PutU8(0)
						}
						fixtureBagItem(o, 303, 1)
					})
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x72)
						o.PutU8(bagWindow)
						o.PutU8(0)
						for range tc.received {
							fixtureBagItem(o, fixtureLeatherHelmet, 1)
						}
					})
				}
			})
			p := realisticFixturePlayer(t, aAddr, a, catalog)
			peer := realisticFixturePlayer(t, bAddr, b, catalog)
			for _, player := range []*realPlayer{p, peer} {
				player.profile = merchant
				player.r.timeout = 300 * time.Millisecond
				dialRealisticFixture(t, player)
			}
			x, y := testclient.Item{ClientID: fixtureLeatherHelmet}, testclient.Item{ClientID: 303}
			p.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{x}}
			peer.game.V.Containers[bagWindow] = &testclient.Container{Items: []testclient.Item{y}}
			p.exchange(peer, offerItem{item: x}, offerItem{item: y})
			p.checkMerchant(false)
			peer.checkMerchant(false)
			got := p.r.result
			if got.Failures["merchant_unexpected_delta"] != 0 || peer.r.result.Failures["merchant_unexpected_delta"] != 0 ||
				(got.Conservation.TradeItemMismatch != 0) != (tc.received != 1 && !tc.wrongOwner) ||
				(got.Failures["trade_wrong_ownership"] != 0) != tc.wrongOwner ||
				(got.Actions["trade"].Confirmed == 1) != (tc.received == 1) {
				t.Fatalf("wrong result for delayed trade stock: %+v", got)
			}
		})
	}
}

func TestRealisticBankUnobservable(t *testing.T) {
	catalog := realisticCatalog(t)
	for _, tc := range []struct {
		name         string
		delta        stock
		wantMismatch int
		wantFailure  int
	}{
		{name: "unchanged"},
		{name: "item change", delta: stock{303: 1}, wantMismatch: 1, wantFailure: 1},
		{name: "gold change", delta: stock{300: -1}, wantFailure: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &realisticRun{catalog: catalog, start: time.Now()}
			r.result.Failures = make(map[string]int)
			p := &realPlayer{r: r}
			p.reconcileBank("deposit", tc.delta, 0, 1, false, false)
			l := &r.result.Conservation
			l.finish()
			if l.BankItemMismatch != tc.wantMismatch || l.ItemMismatch != tc.wantMismatch || l.GoldMismatch != 0 ||
				l.clean() != (tc.wantMismatch == 0) || r.result.Failures["bank_balance_unobservable"] != tc.wantFailure {
				t.Fatalf("bank ledger: %+v, failures: %v", l, r.result.Failures)
			}
		})
	}
}

func TestRealisticCLIWire(t *testing.T) {
	a := account{"soak-account", "soak-password", "Soak Hunter"}
	dir := realisticData(t)
	csv := filepath.Join(dir, "accounts.csv")
	if err := os.WriteFile(csv, []byte("account,password,character\n"+a.name+","+a.password+","+a.character+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, injected := range []bool{false, true} {
		mode := "realistic"
		if injected {
			mode += "-loss"
		}
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logouts atomic.Int32
				netw := servertest.New()
				addr := loadgenListen(t, netw, mode, a, &logouts)
				// The duration stays 1300ms. The bubble clock advances it, so the
				// report still means the full round and the test does not wait on the wall.
				ctx := testclient.WithConnDial(context.Background(), netw.Dial)
				var out, stderr bytes.Buffer
				exit := run(ctx, []string{"--realistic", "--login", addr, "--accounts", csv, "--data", dir,
					"--duration", "1300ms", "--timeout", "80ms", "--ramp", "8", "--think-min", "10ms", "--think-max", "10ms",
				}, &out, &stderr)
				var got realisticReport
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatalf("%v (exit=%d stderr=%s)", err, exit, &stderr)
				}
				wantVialLoss := int64(1)
				if injected {
					wantVialLoss = 0
				}
				// A removal closes the session, so the server sees one logout and the report counts death.
				if got.Complete == injected || (exit == 0) == injected || got.Profiles[hunter] != 1 ||
					logouts.Load() != 1 || got.Actions["death"].Confirmed != 1 || got.Actions["logout"].Confirmed != 1 ||
					got.Actions["walk"].Confirmed < 2 || got.Actions["return"].Confirmed != 1 ||
					got.Actions["experience"].Confirmed != 1 || got.Actions["level"].Confirmed != 1 ||
					got.Conservation.LootGold != 2 || got.Conservation.Potions != 1 || got.Conservation.DeathLosses[7636] != wantVialLoss {
					t.Fatalf("exit=%d logouts=%d, report=%s", exit, logouts.Load(), &out)
				}
				if got.Conservation.HunterMismatch != got.Conservation.ItemMismatch ||
					(got.Conservation.HunterMismatch == 1) != injected || got.LatencyMS["p99"] <= 0 {
					t.Fatalf("ledger or latency: %s", &out)
				}
				m := got.Conservation.FirstMismatch
				if injected {
					if m == nil || m.Action != "hunter" || m.Stage != "loot" || m.Character != a.character ||
						m.AtSeconds <= 0 || m.AtSeconds > got.DurationSeconds || m.ItemDelta[7636] != -1 || m.Note == "" {
						t.Fatalf("first mismatch in JSON: %+v", m)
					}
				} else if m != nil {
					t.Fatalf("unexpected mismatch: %+v", m)
				}
			})
		})
	}
}

func realisticCatalog(t *testing.T) *items.Catalog {
	t.Helper()
	data := realisticData(t)
	catalog, _, err := items.Load(filepath.Join(data, "items", "items.otb"), filepath.Join(data, "items", "items.xml"), items.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func realisticData(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "items")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte{0, 0, 0, 0, 0xFE, 0, 0, 0, 0, 0, 1, 140, 0}
	body = binary.LittleEndian.AppendUint32(body, 3)
	body = binary.LittleEndian.AppendUint32(body, 20)
	body = append(body, make([]byte, 132)...)
	for _, item := range []struct {
		id, cid      uint16
		group, flags byte
	}{
		{100, 200, 2, 0}, {101, 201, 2, 0}, {1987, 2853, 2, 0}, {2148, 300, 0, 128},
		{2461, fixtureLeatherHelmet, 0, 0}, {2594, 304, 2, 0}, {7618, 302, 0, 0}, {7636, 303, 0, 0},
	} {
		body = append(body, 0xFE, item.group, item.flags, 0, 0, 0, 0x10, 2, 0)
		body = binary.LittleEndian.AppendUint16(body, item.id)
		body = append(body, 0x11, 2, 0)
		body = binary.LittleEndian.AppendUint16(body, item.cid)
		body = append(body, 0xFF)
	}
	body = append(body, 0xFF)
	xml := `<items><item id="100" name="bag"/><item id="1987" name="brown bag"/><item id="101" name="dead rat"/>
	<item id="2148" name="gold coin"><attribute key="worth" value="1"/></item>
	<item id="2461" name="leather helmet"/>
	<item id="2594" name="depot"><attribute key="type" value="depot"/></item>
	<item id="7618" name="potion"/><item id="7636" name="vial"/></items>`
	for name, data := range map[string][]byte{"items.otb": body, "items.xml": []byte(xml), "randomization.xml": []byte(`<randomization/>`)} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type realisticWire struct {
	pos                                                position.Position
	entry                                              int32
	attacked, cured, drank, looted, dead, injectedLoss bool
}

func (w *realisticWire) enter(o *netmsg.OutputMessage, n int32) {
	w.entry = n
	o.PutU8(0x78)
	o.PutU8(backpackSlot)
	o.PutU16(200)
	w.stats(o, 100, 100, 0, 8)
}

func (*realisticWire) stats(o *netmsg.OutputMessage, hp, mana uint16, xp uint32, level uint16) {
	o.PutU8(0xA0)
	o.PutU16(hp)
	o.PutU16(100)
	o.PutU32(10000)
	o.PutU32(xp)
	o.PutU16(level)
	o.PutU8(0)
	o.PutU16(mana)
	o.PutU16(100)
	o.PutU8(0)
	o.PutU8(0)
	o.PutU8(0)
	o.PutU16(2520)
}

func (w *realisticWire) handle(c *server.Conn, op byte, msg *netmsg.NetworkMessage) {
	if w.dead || (w.entry == 1 && w.looted && (op == 0x64 || op >= 0x65 && op <= 0x68 || op == 0xA1)) {
		if !w.dead {
			w.dead = true
			put(c, func(o *netmsg.OutputMessage) { o.PutU8(0x28) })
		}
		return
	}
	switch op {
	case 0x64, 0x65, 0x66, 0x67, 0x68:
		dirs := [...]position.Position{{Y: 0xffff}, {X: 1}, {Y: 1}, {X: 0xffff}}
		if op == 0x64 {
			if msg.GetU8() != 1 {
				return
			}
			d := msg.GetU8()
			index := map[uint8]byte{1: 0x66, 3: 0x65, 5: 0x68, 7: 0x67}
			op = index[d]
			if op == 0 {
				return
			}
		}
		dest := w.pos.Add(dirs[op-0x65])
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(0x6D)
			o.PutPosition(w.pos)
			o.PutU8(9)
			o.PutPosition(dest)
		})
		w.pos = dest
	case 0x82:
		pos, cid := msg.GetPosition(), msg.GetU16()
		_, window := msg.GetU8(), msg.GetU8()
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(0x6E)
			o.PutU8(window)
			o.PutU16(cid)
			o.PutString("fixture")
			o.PutU8(10)
			o.PutU8(0)
			switch {
			case pos == position.New(0xffff, backpackSlot, 0) && w.entry == 1:
				o.PutU8(1)
				o.PutU16(302)
			case window == lootWindow && !w.looted:
				o.PutU8(1)
				o.PutU16(300)
				o.PutU8(2)
			default:
				o.PutU8(0)
			}
		})
	case 0x84:
		if w.entry != 1 || !w.attacked || w.drank {
			return
		}
		w.drank = true
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(0x71)
			o.PutU8(bagWindow)
			o.PutU8(0)
			o.PutU16(303)
			w.stats(o, 65, 100, 20, 9)
		})
	case 0x96:
		if w.entry != 1 || w.cured || !w.drank {
			return
		}
		class, text := msg.GetU8(), msg.GetString()
		if class != byte(enums.SPEAK_SAY) || text != "exura" {
			return
		}
		w.cured = true
		put(c, func(o *netmsg.OutputMessage) { w.stats(o, 100, 80, 20, 9) })
	case 0xA1:
		if w.entry != 1 || w.attacked || msg.GetU32() != 0x40000001 {
			return
		}
		w.attacked = true
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(0xB4)
			o.PutU8(byte(enums.MSG_STATUS_DEFAULT))
			o.PutString("You deal 3 damage to a training monk.")
			w.stats(o, 50, 100, 20, 9)
			o.PutU8(0x6A)
			o.PutPosition(w.pos)
			o.PutU8(0)
			o.PutU16(201)
		})
	case 0x78:
		w.looted = true
		put(c, func(o *netmsg.OutputMessage) {
			o.PutU8(0x72)
			o.PutU8(lootWindow)
			o.PutU8(0)
			if w.injectedLoss {
				o.PutU8(0x72)
				o.PutU8(bagWindow)
				o.PutU8(0)
			}
			fixtureBagItem(o, 300, 2)
		})
	}
}
