// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist"
)

func TestAdmissionPipelineReadsBeforeAccept(t *testing.T) {
	checkAdmissionReadDuringPublication(t, false)
}

func TestAdmissionPipelineRetriesReadAfterGUIDWrite(t *testing.T) {
	checkAdmissionReadDuringPublication(t, true)
}

func checkAdmissionReadDuringPublication(t *testing.T, writeGUID bool) {
	t.Helper()
	s := newScenario(t, "")
	alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
	aliceLoading, releaseAliceRead := make(chan struct{}), make(chan struct{})
	alicePublishing, bobReading, releaseBobRead := make(chan struct{}), make(chan struct{}), make(chan struct{})
	publication, releasePublication := context.WithCancel(t.Context())
	defer releasePublication()
	s.must(func() {
		s.g.Scripts = &admissionVetoHooks{
			loginUIDHooks: &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)},
			onLogin: func(p *Player) {
				if p.guid != alice.GUID {
					return
				}
				close(alicePublishing)
				<-publication.Done()
				if writeGUID {
					s.g.admissionWrote(bob.GUID)
				}
			},
		}
	})
	var bobPreloads atomic.Int32
	store := admissionTestStore{image: func(ctx context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
		var release <-chan struct{}
		switch {
		case req.GUID == alice.GUID && !preload:
			close(aliceLoading)
			release = releaseAliceRead
		case req.GUID == bob.GUID && preload && bobPreloads.Add(1) == 1:
			close(bobReading)
			release = releaseBobRead
		}
		if release != nil {
			select {
			case <-release:
			case <-ctx.Done():
				return persist.PlayerRecord{}, false, ctx.Err()
			}
		}
		return s.record(req.GUID, pos(109+uint16(req.GUID), 105, 7)), true, nil
	}}
	enableTestAdmission(s, store, 1, 128, nil)
	first := enqueueTestLogin(s, t.Context(), alice, alice.Name)
	waitAdmissionTestSignal(t, aliceLoading)
	second := enqueueTestLogin(s, t.Context(), bob, bob.Name)
	close(releaseAliceRead)
	waitAdmissionTestSignal(t, alicePublishing)
	waitAdmissionTestSignal(t, bobReading)
	mustEq(t, "Alice accepted during OnLogin", first.has("accept:"), false)
	releasePublication()
	s.waitFor("Alice accepted", 3*time.Second, func() bool { return first.has("accept:") })
	close(releaseBobRead)
	s.waitFor("Bob accepted", 3*time.Second, func() bool { return second.has("accept:") })
	wantPreloads := int32(1)
	if writeGUID {
		wantPreloads++
	}
	mustEq(t, "Bob's preloads", bobPreloads.Load(), wantPreloads)
}

func TestAdmissionPipelinePublishesInOrder(t *testing.T) {
	s := newScenario(t, "")
	alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
	aliceLoading, release := make(chan struct{}), make(chan struct{})
	store := admissionTestStore{image: func(ctx context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
		if req.GUID == alice.GUID && !preload {
			close(aliceLoading)
			select {
			case <-release:
			case <-ctx.Done():
				return persist.PlayerRecord{}, false, ctx.Err()
			}
		}
		return s.record(req.GUID, pos(109+uint16(req.GUID), 105, 7)), true, nil
	}}
	enableTestAdmission(s, store, 2, 128, nil)
	first := enqueueTestLogin(s, t.Context(), alice, alice.Name)
	waitAdmissionTestSignal(t, aliceLoading)
	second := enqueueTestLogin(s, t.Context(), bob, bob.Name)
	waitAdmissionResult(s, second)
	s.must(func() {
		mustEq(t, "Bob's completed read", s.g.admissions.pending[second].result.phase, admissionLoad)
		mustEq(t, "placements while Alice's load is pending", len(s.scripts.logins), 0)
	})
	close(release)
	s.waitFor("both players accepted", 3*time.Second, func() bool { return first.has("accept:") && second.has("accept:") })
	s.must(func() { mustEq(t, "placement order", s.scripts.logins, []string{alice.Name, bob.Name}) })
}

func TestAdmissionPipelineMaintenanceOrdering(t *testing.T) {
	for _, when := range []string{"queued", "in OnLogin"} {
		t.Run(when, func(t *testing.T) {
			s := newScenario(t, "")
			alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
			enableTestAdmission(s, admissionTestStore{}, 1, 128, nil)
			s.must(func() {
				_, first := stageAdmissionPipelineResult(s, alice, admissionLoad)
				_, second := stageAdmissionPipelineResult(s, bob, admissionLoad)
				if when == "queued" {
					s.g.SetGameState(GAMESTATE_MAINTAIN)
				} else {
					s.g.Scripts = &admissionVetoHooks{
						loginUIDHooks: &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)},
						onLogin: func(p *Player) {
							if p.guid == alice.GUID {
								s.g.Status.SetState(GAMESTATE_MAINTAIN)
							}
						},
					}
				}
				s.g.pumpAdmissions()
				mustEq(t, "Alice was accepted", first.has("accept:"), true)
				if when == "queued" {
					mustEq(t, "Bob was accepted in the same turn", second.has("accept:"), true)
					mustEq(t, "placement order", s.scripts.logins, []string{alice.Name, bob.Name})
				} else {
					mustEq(t, "Bob was refused in the same turn", second.events(), []string{"disconnectClient:0x14:" + loginMaintenance})
					mustEq(t, "placement order", s.scripts.logins, []string{alice.Name})
				}
			})
			s.must(func() { mustEq(t, "world state", s.g.curState(), GAMESTATE_MAINTAIN) })
		})
	}
}

func TestAdmissionPipelineRechecksPreloadAfterOnLogin(t *testing.T) {
	s := newScenario(t, "maxPlayers = 1\npremiumPlayerSkipWaitList = true\nfreePremium = false\n")
	alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
	bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
	var premium atomic.Bool
	var bobPreloads atomic.Int32
	store := admissionTestStore{image: func(_ context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
		if req == bob && preload {
			bobPreloads.Add(1)
		}
		rec := s.record(req.GUID, pos(111, 105, 7))
		rec.PremiumDays = 0
		if req == bob && premium.Load() {
			rec.PremiumDays = 10
		}
		return rec, true, nil
	}}
	enableTestAdmission(s, store, 1, 128, nil)
	var first, second *admissionTestClient
	s.must(func() {
		s.g.Scripts = &admissionVetoHooks{
			loginUIDHooks: &loginUIDHooks{recScripts: s.scripts, items: make(map[int32]*Item)},
			onLogin: func(p *Player) {
				if p.guid == alice.GUID {
					premium.Store(true)
					s.g.admissionWroteAccount(bob.AccountID)
				}
			},
		}
		_, first = stageAdmissionPipelineResult(s, alice, admissionLoad)
		_, second = stageAdmissionPipelineResult(s, bob, admissionPreload)
		s.g.pumpAdmissions()
	})
	s.waitFor("both decisions", 3*time.Second, func() bool {
		return first.has("accept:") && (second.has("accept:") || second.has("wait:"))
	})
	mustEq(t, "Bob was accepted with renewed premium", second.has("accept:"), true)
	mustEq(t, "Bob's repeated preloads", bobPreloads.Load(), int32(1))
}

func TestAdmissionPipelineMissingReconnectKeepsPlace(t *testing.T) {
	for _, phase := range []string{"completed", "in flight", "timer pending"} {
		t.Run(phase, func(t *testing.T) {
			s := newScenario(t, "maxPlayers = 1\nreplaceKickOnLogin = true\n")
			alice := persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
			bob := persist.AdmissionRequest{GUID: 2, AccountID: 20, Name: "Bob"}
			var liveID uint32
			var releaseAliceRead chan struct{}
			if phase == "timer pending" {
				s.store.add(alice.Name, s.record(alice.GUID, pos(110, 105, 7)))
				liveID = s.login(alice.Name, alice.AccountID).accepted
				releaseAliceRead = make(chan struct{})
			}
			var alicePreloads atomic.Int32
			store := admissionTestStore{image: func(ctx context.Context, req persist.AdmissionRequest, preload bool) (persist.PlayerRecord, bool, error) {
				if req == alice && preload {
					alicePreloads.Add(1)
					if releaseAliceRead != nil {
						select {
						case <-releaseAliceRead:
						case <-ctx.Done():
							return persist.PlayerRecord{}, false, ctx.Err()
						}
					}
				}
				return s.record(req.GUID, pos(110, 105, 7)), true, nil
			}}
			enableTestAdmission(s, store, 1, 128, nil)
			var first, second *admissionTestClient
			s.must(func() {
				var a *admissionAttempt
				a, first = stageAdmissionPipelineResult(s, alice, admissionReconnect)
				a.liveID = liveID
				job := a.result
				var scheduler *vsched
				switch phase {
				case "in flight":
					q := s.g.admissions
					a.job, a.result = job, nil
					q.active[a] = job
					q.free--
					job.done = make(chan struct{})
					close(job.done)
				case "timer pending":
					scheduler = &vsched{}
					s.g.SetEventScheduler(scheduler)
					s.g.pumpAdmissions()
					if a.reconnect == 0 || len(scheduler.evs) != 1 {
						t.Error("replacement timer was not scheduled")
						return
					}
					mustEq(t, "live replacement delay in ms", scheduler.evs[0].due, time.Second.Milliseconds())
					s.g.KickPlayer(liveID, false)
				}
				b, client := stageAdmissionPipelineResult(s, bob, admissionPreload)
				second = client
				s.g.pumpAdmissions()
				switch phase {
				case "in flight":
					s.g.admissionDone(a, job)
				case "timer pending":
					mustEq(t, "replacement timer ID", a.reconnect, 0)
					mustEq(t, "scheduled events after fallback", len(scheduler.evs), 0)
					mustEq(t, "Alice's phase", a.phase, admissionPreload)
					mustEq(t, "Alice is first", s.g.admissions.order[0] == a, true)
					mustEq(t, "Alice's fresh preload started", a.job != nil && a.job.phase == admissionPreload, true)
					mustEq(t, "Bob's preload awaits triage", b.result != nil && !b.admitted, true)
				}
			})
			if second == nil {
				return
			}
			if releaseAliceRead != nil {
				close(releaseAliceRead)
			}
			s.waitFor("both decisions", 3*time.Second, func() bool {
				return (first.has("accept:") || first.has("wait:")) && (second.has("accept:") || second.has("wait:"))
			})
			mustEq(t, "Alice kept her place", first.has("accept:"), true)
			mustEq(t, "Bob was waitlisted", second.has("wait:1:5"), true)
			mustEq(t, "Alice switched to a fresh preload", alicePreloads.Load(), int32(1))
		})
	}
}

func stageAdmissionPipelineResult(s *scenario, id persist.AdmissionRequest, phase admissionPhase) (*admissionAttempt, *admissionTestClient) {
	q := s.g.admissions
	ctx, cancel := context.WithCancel(s.t.Context())
	client := &admissionTestClient{recClient: &recClient{name: id.Name}}
	a := &admissionAttempt{
		req:    LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, Ctx: ctx, IP: 0x0100007f},
		client: client, parent: s.t.Context(), cancel: cancel, stopWatch: func() bool { return true }, phase: phase,
	}
	result := admissionResult{identity: id, found: true}
	if phase != admissionReconnect {
		result.record = s.record(id.GUID, pos(109+uint16(id.GUID), 105, 7))
		result.record.PremiumDays = 0
	}
	a.result = &admissionJob{phase: phase, version: s.g.admissionVersion(a), seq: q.writeSeq, result: result}
	if phase == admissionLoad {
		a.admitted, a.slot, a.capacity = true, true, s.g.loginCapacity()
		q.slots++
	}
	q.pending[client] = a
	q.order = append(q.order, a)
	q.occupied++
	return a, client
}
