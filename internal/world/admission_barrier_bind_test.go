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
	s := newScenario(t, "")
	fixed := time.Unix(1_700_000_000, 0).UTC()
	s.must(func() {
		if _, err := s.g.OpenUnboundAdmissionTicket(false); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("disabled fence: %v", err)
		}
		if s.g.AdmissionTicketCurrent(1) || s.g.AdmissionTicketPublished(1) {
			t.Fatal("disabled fence reported a ticket")
		}
	})
	openBarrierAt(t, s, "boot-a", fixed)
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(nil, AdmissionGame, false); err == nil || !errors.Is(err, errAdmissionControl) {
			t.Fatalf("nil client ticket: %v", err)
		}
		publicID, err := s.g.OpenUnboundAdmissionTicket(false)
		if err != nil {
			t.Fatal(err)
		}
		ticket := s.g.ticketForID(publicID)
		if ticket == nil || ticket.client != nil || ticket.service != AdmissionUnclassified || len(s.g.barrier.byClient) != 0 {
			t.Fatalf("unbound ticket %+v index=%d", ticket, len(s.g.barrier.byClient))
		}
		if !s.g.AdmissionTicketCurrent(publicID) || s.g.AdmissionTicketPublished(publicID) || !s.g.publicDrainBlocked() {
			t.Fatal("open unbound ticket is not current or does not hold the drain")
		}
		closed := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		if closed.Err != nil || closed.PublicDrain != AdmissionDrainPending || s.g.AdmissionTicketCurrent(publicID) {
			t.Fatalf("close: %+v current=%v", closed, s.g.AdmissionTicketCurrent(publicID))
		}
		if s.g.AdmissionTicketPublished(publicID) {
			t.Fatal("close published an unbound ticket")
		}
		if err = s.g.FinishAdmissionTicket(publicID, persist.WorldSaveCommitted, false); err != nil {
			t.Fatal(err)
		}
		done := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
		if done.PublicDrain != AdmissionDrainDrained || s.g.AdmissionTicketOpen(publicID) || s.g.AdmissionTicketPublished(publicID) {
			t.Fatalf("finish by id: %+v", done)
		}

		revokedID, err := s.g.OpenUnboundAdmissionTicket(true)
		if err != nil {
			t.Fatal(err)
		}
		revoked := s.g.ticketForID(revokedID)
		if revoked == nil || !revoked.revoked || revoked.client != nil || len(s.g.barrier.byClient) != 0 || s.g.AdmissionTicketCurrent(revokedID) {
			t.Fatal("private ticket outside a grant was current or indexed by client")
		}
		held := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
		if held.ProbeDrain != AdmissionDrainPending || s.g.AdmissionTicketPublished(revokedID) {
			t.Fatalf("private drain: %+v", held)
		}
		if err = s.g.FinishAdmissionTicket(revokedID, persist.WorldSaveCommitted, false); err != nil {
			t.Fatal(err)
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}); status.ProbeDrain != AdmissionDrainDrained {
			t.Fatalf("private finish: %+v", status)
		}

		grant := s.g.ApplyAdmissionControl(AdmissionControl{
			Op: "grant", Boot: "boot-a", Epoch: done.Epoch, Lease: 3, TTL: 30 * time.Second,
		})
		if grant.Err != nil || !grant.OK || grant.State != AdmissionStateProbe || grant.Lease != 3 {
			t.Fatalf("grant: %+v", grant)
		}
		probeID, err := s.g.OpenUnboundAdmissionTicket(true)
		if err != nil {
			t.Fatal(err)
		}
		probe := s.g.ticketForID(probeID)
		if probe == nil || probe.client != nil || probe.revoked || probe.service != AdmissionUnclassified ||
			probe.identity != s.g.barrier.grant || len(s.g.barrier.byClient) != 0 {
			t.Fatalf("probe ticket %+v", probe)
		}
		if !s.g.AdmissionTicketCurrent(probeID) || s.g.AdmissionTicketPublished(probeID) {
			t.Fatal("current grant did not keep the unbound ticket")
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}); status.ProbeDrain != AdmissionDrainPending {
			t.Fatalf("probe drain: %+v", status)
		}
	})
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
		// A closed transport keeps the ticket after the login effect, so the flag stays readable.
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
