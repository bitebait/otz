// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func openBarrierAt(t *testing.T, s *scenario, boot string, now time.Time) {
	t.Helper()
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier(boot, func() time.Time { return now }); err != nil {
			t.Fatal(err)
		}
		s.g.SetEventScheduler(&vsched{})
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: boot, Epoch: 1})
		if status.Err != nil || !status.OK || status.State != AdmissionStateOpen || status.Epoch != 1 {
			t.Fatalf("open fence: %+v", status)
		}
	})
}

func TestAdmissionBarrier_UnboundTicketHoldsDrainWithoutClient(t *testing.T) {
	fixed := time.Unix(1_700_000_000, 0).UTC()
	cases := []struct {
		name        string
		enable      bool
		private     bool
		grant       bool
		nilClient   bool
		closeFence  bool
		finish      bool
		wantCurrent bool
		wantRevoked bool
		wantBlocked bool
		matchGrant  bool
	}{
		{name: "disabled fence"},
		{name: "public ticket holds the drain", enable: true, nilClient: true, wantCurrent: true, wantBlocked: true},
		{name: "private ticket outside a grant", enable: true, private: true, wantRevoked: true, wantBlocked: true, finish: true},
		{name: "private ticket inside a grant", enable: true, private: true, grant: true, wantCurrent: true, wantBlocked: true, matchGrant: true},
		{name: "finish by id releases the drain", enable: true, closeFence: true, finish: true, wantCurrent: true, wantBlocked: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			if !tc.enable {
				s.must(func() {
					if _, err := s.g.OpenUnboundAdmissionTicket(false); err == nil || !errors.Is(err, errAdmissionControl) {
						t.Fatalf("disabled fence: %v", err)
					}
					if s.g.AdmissionTicketCurrent(1) || s.g.AdmissionTicketPublished(1) {
						t.Fatal("disabled fence reported a ticket")
					}
				})
				return
			}
			openBarrierAt(t, s, "boot-a", fixed)
			s.must(func() {
				if tc.nilClient {
					if _, err := s.g.OpenAdmissionTicket(nil, AdmissionGame, false); err == nil || !errors.Is(err, errAdmissionControl) {
						t.Fatalf("nil client ticket: %v", err)
					}
				}
				if tc.grant {
					closed := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
					if closed.Err != nil || closed.PublicDrain != AdmissionDrainDrained {
						t.Fatalf("close before grant: %+v", closed)
					}
					grant := s.g.ApplyAdmissionControl(AdmissionControl{
						Op: "grant", Boot: "boot-a", Epoch: closed.Epoch, Lease: 3, TTL: 30 * time.Second,
					})
					if grant.Err != nil || !grant.OK || grant.State != AdmissionStateProbe || grant.Lease != 3 {
						t.Fatalf("grant: %+v", grant)
					}
				}
				id, err := s.g.OpenUnboundAdmissionTicket(tc.private)
				if err != nil {
					t.Fatal(err)
				}
				ticket := s.g.ticketForID(id)
				if ticket == nil || ticket.client != nil || ticket.service != AdmissionUnclassified || len(s.g.barrier.byClient) != 0 {
					t.Fatalf("unbound ticket %+v index=%d", ticket, len(s.g.barrier.byClient))
				}
				if ticket.revoked != tc.wantRevoked || s.g.AdmissionTicketCurrent(id) != tc.wantCurrent || s.g.AdmissionTicketPublished(id) {
					t.Fatalf("id=%d current=%v published=%v revoked=%v", id, s.g.AdmissionTicketCurrent(id), s.g.AdmissionTicketPublished(id), ticket.revoked)
				}
				if tc.matchGrant && ticket.identity != s.g.barrier.grant {
					t.Fatalf("probe ticket %+v", ticket)
				}
				if tc.wantBlocked && !tc.closeFence {
					if tc.private {
						if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}); status.ProbeDrain != AdmissionDrainPending {
							t.Fatalf("probe drain: %+v", status)
						}
					} else if !s.g.publicDrainBlocked() {
						t.Fatal("open unbound ticket does not hold the drain")
					}
				}
				if tc.closeFence {
					if !s.g.publicDrainBlocked() {
						t.Fatal("open unbound ticket does not hold the drain")
					}
					closed := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
					if closed.Err != nil || closed.PublicDrain != AdmissionDrainPending || s.g.AdmissionTicketCurrent(id) || s.g.AdmissionTicketPublished(id) {
						t.Fatalf("close: %+v current=%v", closed, s.g.AdmissionTicketCurrent(id))
					}
				}
				if !tc.finish {
					return
				}
				if err = s.g.FinishAdmissionTicket(id, persist.WorldSaveCommitted, false); err != nil {
					t.Fatal(err)
				}
				done := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
				if tc.private {
					if done.ProbeDrain != AdmissionDrainDrained || s.g.AdmissionTicketPublished(id) {
						t.Fatalf("private finish: %+v", done)
					}
					return
				}
				if done.PublicDrain != AdmissionDrainDrained || s.g.AdmissionTicketOpen(id) || s.g.AdmissionTicketPublished(id) {
					t.Fatalf("finish by id: %+v", done)
				}
			})
		})
	}
}

func TestAdmissionBarrier_BindBeforeLoginPublishes(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	fixed := time.Unix(1_700_000_000, 0).UTC()
	openBarrierAt(t, s, "boot-a", fixed)
	client := &recClient{name: id.Name}
	other := &recClient{name: "other"}
	held := &recClient{name: "held"}
	s.must(func() {
		ticketID, err := s.g.OpenUnboundAdmissionTicket(false)
		if err != nil {
			t.Fatal(err)
		}
		if s.g.AdmissionTicketPublished(ticketID) || s.g.clientMayAttempt(client) {
			t.Fatal("unbound ticket was published or allowed a login")
		}
		req := LoginRequest{Name: id.Name, AccountID: id.AccountID, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007f}
		s.g.Login(req, client)
		if !client.has(loginAdmissionClosed) || client.accepted != 0 {
			t.Fatalf("login before bind: %v", client.events())
		}
		if _, err = s.g.OpenAdmissionTicket(held, AdmissionLogin, false); err != nil {
			t.Fatal(err)
		}
		if err = s.g.BindAdmissionClient(ticketID, nil); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("nil client: %v", err)
		}
		if err = s.g.BindAdmissionClient(0, client); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("dead id: %v", err)
		}
		if err = s.g.BindAdmissionClient(ticketID, held); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("client already indexed: %v", err)
		}
		if err = s.g.BindAdmissionClient(ticketID, client); err != nil {
			t.Fatal(err)
		}
		if err = s.g.BindAdmissionClient(ticketID, client); err != nil {
			t.Fatalf("same pair: %v", err)
		}
		if !s.g.clientMayAttempt(client) || s.g.barrier.byClient[client] == nil || s.g.barrier.byClient[client].id != ticketID {
			t.Fatal("bind did not release the client")
		}
		if err = s.g.BindAdmissionClient(ticketID, other); err == nil || !errors.Is(err, errAdmissionControl) || s.g.clientMayAttempt(other) {
			t.Fatalf("second client: %v", err)
		}
		extraID, err := s.g.OpenUnboundAdmissionTicket(false)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.g.BindAdmissionClient(extraID, client); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("second ticket for the same client: %v", err)
		}
		if err = s.g.FinishAdmissionTicket(extraID, persist.WorldSaveCommitted, false); err != nil {
			t.Fatal(err)
		}
		if s.g.AdmissionTicketPublished(ticketID) {
			t.Fatal("ticket was published before login")
		}
		// A closed transport keeps the ticket record after login.
		s.g.NoteAdmissionTransportClosed(client)
		s.g.Login(req, client)
		ticket := s.g.ticketForID(ticketID)
		if client.accepted == 0 || ticket == nil || !ticket.published || !s.g.AdmissionTicketPublished(ticketID) {
			published := false
			if ticket != nil {
				published = ticket.published
			}
			t.Fatalf("login after bind accepted=%d published=%v events=%v", client.accepted, published, client.events())
		}
	})
}

func TestAdmissionBarrier_LiveTransportKeepsPublishedSession(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	fixed := time.Unix(1_700_000_000, 0).UTC()
	openBarrierAt(t, s, "boot-a", fixed)
	client := &recClient{name: id.Name}
	s.must(func() {
		ticketID, err := s.g.OpenUnboundAdmissionTicket(false)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.g.BindAdmissionClient(ticketID, client); err != nil {
			t.Fatal(err)
		}
		req := LoginRequest{Name: id.Name, AccountID: id.AccountID, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007f}
		s.g.Login(req, client)
		p := s.g.playerByGUID(id.GUID)
		if client.accepted == 0 || s.g.ticketForID(ticketID) != nil || !s.g.AdmissionTicketPublished(ticketID) {
			t.Fatalf("live login accepted=%d ticket=%v published=%v events=%v", client.accepted, s.g.ticketForID(ticketID) != nil, s.g.AdmissionTicketPublished(ticketID), client.events())
		}
		if p == nil || p.IsRemoved() || p.client != client || p.tile == nil {
			t.Fatal("published session is not in the world")
		}
		if _, in := s.g.barrier.established[p.id]; !in {
			t.Fatal("published session was not established")
		}
		closed := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		if closed.Err != nil || !s.g.AdmissionTicketPublished(ticketID) || p.client != client || p.IsRemoved() {
			t.Fatalf("close: %+v published=%v", closed, s.g.AdmissionTicketPublished(ticketID))
		}
		s.g.PlayerSay(p.id, 0, enums.SPEAK_SAY, "", "still here")
		if !client.has("say:Alice:") || client.has("disconnect") {
			t.Fatalf("session not playable: %v", client.events())
		}
		s.g.NoteAdmissionTransportClosed(client)
		if !s.g.AdmissionTicketPublished(ticketID) || p.client != client || p.IsRemoved() {
			t.Fatal("transport close dropped the live session")
		}
		if !s.g.removePlacedCreature(&p.Creature) || !p.IsRemoved() || s.g.AdmissionTicketPublished(ticketID) {
			t.Fatal("publication outlived the session")
		}
		if _, in := s.g.barrier.established[p.id]; in {
			t.Fatal("removed session stayed established")
		}
	})
}

func TestAdmissionBarrier_FinishBeforeBindDoesNotPublish(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	fixed := time.Unix(1_700_000_000, 0).UTC()
	openBarrierAt(t, s, "boot-a", fixed)
	client := &recClient{name: id.Name}
	s.must(func() {
		ticketID, err := s.g.OpenUnboundAdmissionTicket(false)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.g.FinishAdmissionTicket(ticketID, persist.WorldSaveCommitted, false); err != nil {
			t.Fatal(err)
		}
		if err = s.g.BindAdmissionClient(ticketID, client); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("bind after finish: %v", err)
		}
		if s.g.AdmissionTicketPublished(ticketID) || s.g.clientMayAttempt(client) || len(s.g.barrier.byClient) != 0 {
			t.Fatal("finish before bind published a session")
		}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, OS: enums.CLIENTOS_WINDOWS, Version: 860, IP: 0x0100007f}, client)
		if !client.has(loginAdmissionClosed) || client.accepted != 0 {
			t.Fatalf("login after lost bind: %v", client.events())
		}
	})
}
