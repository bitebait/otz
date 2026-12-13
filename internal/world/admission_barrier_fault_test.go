// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func TestAdmissionBarrier_EarlyGrantCallbackRearms(t *testing.T) {
	cases := []struct {
		name    string
		elapsed time.Duration
		rearm   bool
	}{
		{name: "remainder at least a millisecond", elapsed: time.Second - time.Millisecond, rearm: true},
		{name: "remainder under a millisecond", elapsed: time.Second - time.Millisecond + time.Microsecond, rearm: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			sched := &vsched{}
			now := time.Unix(1_700_000_000, 0)
			s.must(func() {
				if err := s.g.EnableAdmissionBarrier("boot-a", func() time.Time { return now }); err != nil {
					t.Fatal(err)
				}
				s.g.SetEventScheduler(sched)
				granted := s.g.ApplyAdmissionControl(AdmissionControl{Op: "grant", Boot: "boot-a", Epoch: 1, Lease: 4, TTL: time.Second})
				if granted.Err != nil || !granted.OK || s.g.barrier.grantEvent == 0 {
					t.Fatalf("grant: %+v event=%d", granted, s.g.barrier.grantEvent)
				}
				if err := s.g.NoteGrantListeners("boot-a", 1, 4, 2); err != nil {
					t.Fatal(err)
				}
				armed := s.g.barrier.grantEvent
				now = now.Add(tc.elapsed)
				sched.advance(1000)
				if tc.rearm {
					if s.g.barrier.state != admissionFenceProbe || s.g.barrier.grant.lease != 4 || s.g.barrier.grantEvent == 0 || s.g.barrier.grantEvent == armed || s.g.GrantListeners("boot-a", 1, 4) != 2 {
						t.Fatalf("early callback dropped the grant: state=%s lease=%d event=%d listeners=%d", s.g.barrier.state.label(), s.g.barrier.grant.lease, s.g.barrier.grantEvent, s.g.GrantListeners("boot-a", 1, 4))
					}
					now = now.Add(time.Second)
					sched.advance(1000)
				}
				if s.g.barrier.state != admissionFenceClosed || s.g.barrier.grant.lease != 0 || s.g.GrantListeners("boot-a", 1, 4) != 0 {
					t.Fatalf("grant after the deadline: state=%s lease=%d listeners=%d", s.g.barrier.state.label(), s.g.barrier.grant.lease, s.g.GrantListeners("boot-a", 1, 4))
				}
			})
		})
	}
}

func TestAdmissionBarrier_RevokeRequiresFreshOnline(t *testing.T) {
	cases := []struct {
		name   string
		known  bool
		online uint64
		ok     bool
	}{
		{name: "missing read", known: false, ok: false},
		{name: "players remain", known: true, online: 1, ok: false},
		{name: "fresh zero", known: true, ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.must(func() {
				if err := s.g.EnableAdmissionBarrier("boot-a", nil); err != nil {
					t.Fatal(err)
				}
				granted := s.g.ApplyAdmissionControl(AdmissionControl{Op: "grant", Boot: "boot-a", Epoch: 1, Lease: 3, TTL: time.Second})
				if granted.Err != nil || !granted.OK {
					t.Fatal(granted.Err)
				}
				revoked := s.g.ApplyAdmissionControl(AdmissionControl{Op: "revoke", Boot: "boot-a", Epoch: 1, Lease: 3})
				if revoked.Err != nil || revoked.OK {
					t.Fatalf("revoke before cleanup: %+v", revoked)
				}
				if err := s.g.ConfirmGrantCleanup("boot-a", 1, 3); err != nil {
					t.Fatal(err)
				}
				if s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}).ProbeDrain != AdmissionDrainDrained {
					t.Fatal("probe drain did not finish")
				}
				status := s.g.ApplyAdmissionControl(AdmissionControl{
					Op: "revoke", Boot: "boot-a", Epoch: 1, Lease: 3, Online: tc.online, OnlineKnown: tc.known,
				})
				if status.Err != nil || status.OK != tc.ok || status.ProbeDrain != AdmissionDrainDrained {
					t.Fatalf("probe close ok=%v want %v: %+v", status.OK, tc.ok, status)
				}
			})
		})
	}
}

func TestAdmissionBarrier_IndeterminateCompensationKeepsSession(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	writer := &holdingWriter{
		presence: make(chan persist.WorldSaveOutcome), transfer: make(chan persist.WorldSaveOutcome),
		sawPresence: make(chan struct{}), sawTransfer: make(chan struct{}),
	}
	t.Cleanup(func() {
		select {
		case writer.presence <- persist.WorldSaveCommitted:
		default:
		}
		select {
		case writer.transfer <- persist.WorldSaveCommitted:
		default:
		}
	})
	var ticketID uint64
	client := &admissionTestClient{recClient: &recClient{name: id.Name}}
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier("boot-a", nil); err != nil {
			t.Fatal(err)
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: "boot-a", Epoch: 1}); status.Err != nil || !status.OK {
			t.Fatal(status.Err)
		}
		var err error
		ticketID, err = s.g.OpenAdmissionTicket(client, AdmissionGame, false)
		if err != nil {
			t.Fatal(err)
		}
		s.g.SetWorldSaveWriter(writer, nil)
		s.g.StartWorldWriter()
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, IP: 0x0100007f}, client)
	})
	select {
	case <-writer.sawPresence:
	case <-time.After(3 * time.Second):
		t.Fatal("presence write was not started")
	}
	client.closing.Store(true)
	writer.presence <- persist.WorldSaveCommitted
	select {
	case <-writer.sawTransfer:
	case <-time.After(3 * time.Second):
		t.Fatal("compensation was not queued before the presence effect retired")
	}
	s.must(func() {
		p := s.g.playerByGUID(id.GUID)
		if p == nil || p.IsRemoved() || p.tile == nil {
			t.Fatal("player missing while compensation is in flight")
		}
		// A closed transport skips login publication. The live player is still registered.
		s.g.markPublished(client, p)
		if _, in := s.g.barrier.established[p.id]; !in || !s.g.AdmissionTicketOpen(ticketID) {
			t.Fatal("live player was not registered")
		}
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		if status.Err != nil || status.PublicDrain != AdmissionDrainPending {
			t.Fatalf("drain acknowledged during compensation: %+v", status)
		}
	})
	writer.transfer <- persist.WorldSaveIndeterminate
	s.waitFor("indeterminate compensation", 3*time.Second, func() bool {
		kept := false
		s.must(func() {
			p := s.g.playerByGUID(id.GUID)
			status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
			ticket := s.g.ticketForID(ticketID)
			registered := false
			if p != nil {
				_, registered = s.g.barrier.established[p.id]
			}
			kept = p != nil && !p.IsRemoved() && registered && status.PublicDrain == AdmissionDrainFailed &&
				status.Established == 1 && ticket != nil && ticket.phase == ticketFailed && !ticket.removed
		})
		return kept
	})
	s.must(func() {
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
		reopen := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: "boot-a", Epoch: status.Epoch})
		if reopen.OK || status.PublicDrain != AdmissionDrainFailed {
			t.Fatalf("open after indeterminate compensation: %+v drain=%s", reopen, status.PublicDrain)
		}
	})
}
