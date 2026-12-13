// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

func testGameChannel(g *Game, p *Player) *chatChannel {
	ch := &chatChannel{
		g: g, id: 8, name: "Game-Chat", flags: chanFlagEnabled | chanFlagActive,
		users: map[uint32]*Player{},
	}
	g.cs().normal[ch.id] = ch
	if p != nil && !ch.addUser(p) {
		return nil
	}
	return ch
}

func enableOpenBarrier(t *testing.T, s *scenario, boot string) {
	t.Helper()
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier(boot, nil); err != nil {
			t.Fatal(err)
		}
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: boot, Epoch: 1})
		if status.Err != nil || !status.OK || status.State != AdmissionStateOpen || status.Epoch != 1 {
			t.Fatalf("open fence: %+v", status)
		}
	})
}

func aliceIdentity() persist.AdmissionRequest {
	return persist.AdmissionRequest{GUID: 1, AccountID: 10, Name: "Alice"}
}

func aliceStore(s *scenario, id persist.AdmissionRequest) admissionTestStore {
	return admissionTestStore{
		image: func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
			return s.record(id.GUID, position.New(110, 105, 7)), true, nil
		},
		resolve: func(context.Context, uint32, string) (persist.AdmissionRequest, bool, error) {
			return id, true, nil
		},
		policy: func(context.Context, persist.AdmissionPolicyQuery) (persist.AdmissionPolicy, error) {
			return persist.AdmissionPolicy{}, nil
		},
	}
}

func TestAdmissionBarrier_DisabledFenceRejectsCommands(t *testing.T) {
	s := newScenario(t, "replaceKickOnLogin = true\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	client := s.login(id.Name, id.AccountID)
	if client.accepted == 0 {
		t.Fatalf("login without the fence: %v", client.events())
	}
	s.must(func() {
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot", Epoch: 1})
		if status.Err == nil || status.OK {
			t.Fatalf("disabled fence returned %+v", status)
		}
		if s.g.playerByGUID(id.GUID).client != client {
			t.Fatal("disabled fence changed the session")
		}
	})
}

func TestAdmissionBarrier_PreProtocolAndListStayPending(t *testing.T) {
	s := newScenario(t, "")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	old := s.login(id.Name, id.AccountID)
	enableOpenBarrier(t, s, "boot-a")
	var listID, earlyID uint64
	var epoch uint64
	s.must(func() {
		var err error
		early := &recClient{name: "early"}
		list := &recClient{name: "list"}
		earlyID, err = s.g.OpenAdmissionTicket(early, AdmissionUnclassified, false)
		if err != nil {
			t.Fatal(err)
		}
		listID, err = s.g.OpenAdmissionTicket(list, AdmissionList, false)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.g.ClassifyAdmissionTicket(earlyID, AdmissionLogin); err != nil {
			t.Fatal(err)
		}
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		epoch = status.Epoch
		if status.Err != nil || status.State != AdmissionStateClosed || status.PublicDrain != AdmissionDrainPending {
			t.Fatalf("close with sockets still open: %+v", status)
		}
		s.g.NoteAdmissionTransportClosed(early)
		s.g.NoteAdmissionTransportClosed(list)
		if !s.g.AdmissionTicketOpen(earlyID) || !s.g.AdmissionTicketOpen(listID) {
			t.Fatal("closed transport retired a ticket")
		}
		refused := &recClient{name: "late"}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id}, refused)
		if !refused.has(loginAdmissionClosed) || s.g.playerByGUID(id.GUID).client != old {
			t.Fatalf("closed fence published or kicked the session: %v", refused.events())
		}
		if err = s.g.FinishAdmissionTicket(earlyID, persist.WorldSaveCommitted, false); err != nil {
			t.Fatal(err)
		}
		if s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}).PublicDrain == AdmissionDrainDrained {
			t.Fatal("one remaining list ticket was acknowledged")
		}
		if err = s.g.FinishAdmissionTicket(listID, persist.WorldSaveCommitted, false); err != nil {
			t.Fatal(err)
		}
		done := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
		if done.PublicDrain != AdmissionDrainDrained || done.Established == 0 || done.Epoch != epoch {
			t.Fatalf("drain after both sockets finished: %+v", done)
		}
	})
}

func TestAdmissionBarrier_CloseBeforePublicReplace(t *testing.T) {
	s := newScenario(t, "replaceKickOnLogin = true\nloginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	old := s.login(id.Name, id.AccountID)
	if old.accepted == 0 {
		t.Fatalf("login: %v", old.events())
	}
	enableOpenBarrier(t, s, "boot-a")
	sched := &vsched{}
	var channel *chatChannel
	s.must(func() {
		s.g.SetEventScheduler(sched)
		channel = testGameChannel(s.g, s.g.playerByGUID(id.GUID))
		if channel == nil {
			t.Fatal("player did not join the channel")
		}
	})
	enableTestAdmission(s, aliceStore(s, id), 1, 128, nil)
	next := &admissionTestClient{recClient: &recClient{name: "Alice"}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: "ALICE", AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, next)
	})
	s.waitFor("replacement held", 3*time.Second, func() bool {
		held := false
		s.must(func() {
			attempt := s.g.admissions.pending[next]
			held = attempt != nil && attempt.holdReconnect
		})
		return held
	})
	s.must(func() {
		if old.has("disconnect") {
			t.Fatal("old session was disconnected before the cut")
		}
		first := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		cut := s.g.barrier.sessionCut
		again := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: first.Epoch})
		if first.Err != nil || again.Err != nil || again.Epoch != first.Epoch || s.g.barrier.sessionCut != cut {
			t.Fatalf("repeated close changed the cut: %+v %+v", first, again)
		}
		sched.advance(1000)
		p := s.g.playerByGUID(id.GUID)
		if p == nil || p.client != old || p.IsRemoved() || old.has("disconnect") || next.has("disconnect") || next.accepted != 0 {
			t.Fatalf("public cut client=%v removed=%v old=%v next=%v", p != nil && p.client == old, p != nil && p.IsRemoved(), old.events(), next.events())
		}
		if _, in := channel.users[p.id]; !in || !s.g.IsCurrentPlayerClient(p.id, old) {
			t.Fatal("session left the channel or is not playable")
		}
	})
}

func TestAdmissionBarrier_RevokeBeforePrivateReplace(t *testing.T) {
	s := newScenario(t, "replaceKickOnLogin = true\nloginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	sched := &vsched{}
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier("boot-a", nil); err != nil {
			t.Fatal(err)
		}
		s.g.SetEventScheduler(sched)
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "grant", Boot: "boot-a", Epoch: 1, Lease: 7, TTL: 30 * time.Second})
		if status.Err != nil || !status.OK || status.State != AdmissionStateProbe || status.Lease != 7 {
			t.Fatalf("grant: %+v", status)
		}
		if err := s.g.NoteGrantListeners("boot-a", 1, 7, 2); err != nil {
			t.Fatal(err)
		}
	})
	enableTestAdmission(s, aliceStore(s, id), 1, 128, nil)
	first := &admissionTestClient{recClient: &recClient{name: "Alice"}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(first, AdmissionGame, true); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, first)
	})
	s.waitFor("probe session", 3*time.Second, func() bool { return first.has("accept:") })
	var channel *chatChannel
	s.must(func() {
		channel = testGameChannel(s.g, s.g.PlayerByID(first.accepted))
		if channel == nil {
			t.Fatal("probe session did not join the channel")
		}
	})
	next := &admissionTestClient{recClient: &recClient{name: "Alice"}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, true); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: "ALICE", AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, next)
	})
	s.waitFor("private replacement held", 3*time.Second, func() bool {
		held := false
		s.must(func() {
			attempt := s.g.admissions.pending[next]
			held = attempt != nil && attempt.holdReconnect
		})
		return held
	})
	s.must(func() {
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "revoke", Boot: "boot-a", Epoch: 1, Lease: 7, Online: 0, OnlineKnown: true})
		if status.Err != nil || status.OK || status.ProbeDrain == AdmissionDrainDrained {
			t.Fatalf("revoke before removal acknowledged success: %+v", status)
		}
		sched.advance(1000)
		p := s.g.PlayerByID(first.accepted)
		if p == nil || p.client != first || first.has("disconnect") || next.has("disconnect") || next.accepted != 0 {
			t.Fatalf("private cut published or disconnected: first=%v next=%v client=%v", first.events(), next.events(), p != nil && p.client == first)
		}
		if _, in := channel.users[p.id]; !in {
			t.Fatal("probe session left the channel")
		}
		if s.g.GrantListeners("boot-a", 1, 7) != 0 {
			t.Fatal("revoked grant kept its listener count")
		}
	})
}

func TestAdmissionBarrier_ReplaceBeforeCutSparesSuccessor(t *testing.T) {
	s := newScenario(t, "replaceKickOnLogin = true\nloginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	old := s.login(id.Name, id.AccountID)
	enableOpenBarrier(t, s, "boot-a")
	sched := &vsched{}
	s.must(func() { s.g.SetEventScheduler(sched) })
	enableTestAdmission(s, aliceStore(s, id), 1, 128, nil)
	next := &admissionTestClient{recClient: &recClient{name: "Alice"}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: "ALICE", AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, next)
	})
	s.waitFor("replacement held", 3*time.Second, func() bool {
		held := false
		s.must(func() {
			attempt := s.g.admissions.pending[next]
			held = attempt != nil && attempt.holdReconnect
		})
		return held
	})
	s.must(func() {
		oldAdds := addedCreatures(old)
		sched.advance(1000)
		p := s.g.playerByGUID(id.GUID)
		if p == nil || p.client != next || next.accepted != p.id || !old.has("disconnect") {
			t.Fatalf("replacement did not publish: old=%v next=%v", old.events(), next.events())
		}
		if addedCreatures(next.recClient) != 1 || addedCreatures(old) != oldAdds {
			t.Fatalf("login frame old=%v next=%v", old.events(), next.events())
		}
		s.g.ClientDetached(p.id, old)
		if p.client != next || p.IsRemoved() {
			t.Fatal("detach of the old client removed the successor")
		}
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		if status.Err != nil || p.client != next || !s.g.IsCurrentPlayerClient(p.id, next) {
			t.Fatalf("close removed the published session: %+v", status)
		}
	})
}

func TestAdmissionBarrier_StaleGrantExpiryLeavesNewGrant(t *testing.T) {
	s := newScenario(t, "")
	sched := &vsched{}
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier("boot-a", func() time.Time { return time.Unix(1_700_000_000, 0) }); err != nil {
			t.Fatal(err)
		}
		s.g.SetEventScheduler(sched)
		first := s.g.ApplyAdmissionControl(AdmissionControl{Op: "grant", Boot: "boot-a", Epoch: 1, Lease: 1, TTL: time.Second})
		if first.Err != nil || !first.OK {
			t.Fatalf("first grant: %+v", first)
		}
		if err := s.g.NoteGrantListeners("boot-a", 1, 1, 2); err != nil {
			t.Fatal(err)
		}
		stale := s.g.barrier.expireGrantTask
		revoked := s.g.ApplyAdmissionControl(AdmissionControl{Op: "revoke", Boot: "boot-a", Epoch: 1, Lease: 1})
		if revoked.Err != nil {
			t.Fatal(revoked.Err)
		}
		if err := s.g.ConfirmGrantCleanup("boot-a", 1, 1); err != nil {
			t.Fatal(err)
		}
		if s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}).ProbeDrain != AdmissionDrainDrained {
			t.Fatal("probe drain did not finish")
		}
		second := s.g.ApplyAdmissionControl(AdmissionControl{Op: "grant", Boot: "boot-a", Epoch: 1, Lease: 2, TTL: 30 * time.Second})
		if second.Err != nil || !second.OK || second.Lease != 2 {
			t.Fatalf("second grant: %+v", second)
		}
		if err := s.g.NoteGrantListeners("boot-a", 1, 2, 4); err != nil {
			t.Fatal(err)
		}
		stale()
		if s.g.barrier.state != admissionFenceProbe || s.g.barrier.grant.lease != 2 || s.g.GrantListeners("boot-a", 1, 2) != 4 {
			t.Fatalf("stale expiry touched the new grant: state=%s lease=%d listeners=%d", s.g.barrier.state.label(), s.g.barrier.grant.lease, s.g.GrantListeners("boot-a", 1, 2))
		}
	})
}

func TestAdmissionBarrier_InvisibleProbeCloseWaitsForRemoval(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier("boot-a", nil); err != nil {
			t.Fatal(err)
		}
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "grant", Boot: "boot-a", Epoch: 1, Lease: 3, TTL: 30 * time.Second})
		if status.Err != nil || !status.OK {
			t.Fatalf("grant: %+v", status)
		}
	})
	enableTestAdmission(s, aliceStore(s, id), 1, 128, nil)
	client := &admissionTestClient{recClient: &recClient{name: "Alice"}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(client, AdmissionGame, true); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, client)
	})
	s.waitFor("probe login", 3*time.Second, func() bool { return client.has("accept:") })
	s.must(func() {
		p := s.g.PlayerByID(client.accepted)
		flags := uint64(1) << uint64(enums.PlayerFlag_CannotBeSeen)
		if p.group == nil {
			p.group = &datapack.Group{Flags: flags}
		} else {
			cloned := *p.group
			cloned.Flags |= flags
			p.group = &cloned
		}
		if !p.IsGhost() {
			t.Fatal("probe session is not invisible")
		}
		held := s.g.ApplyAdmissionControl(AdmissionControl{Op: "revoke", Boot: "boot-a", Epoch: 1, Lease: 3, Online: 0, OnlineKnown: true})
		if held.Err != nil || held.OK || held.ProbeDrain != AdmissionDrainPending {
			t.Fatalf("invisible probe acknowledged before removal: %+v", held)
		}
		s.g.PlayerLogout(p.id)
		if left := s.g.PlayerByID(p.id); left != nil && !s.g.RemoveCreature(&left.Creature) {
			t.Fatal("probe session was not removed")
		}
		if s.g.PlayerByID(client.accepted) != nil {
			t.Fatal("removal left the probe session")
		}
		if err := s.g.ConfirmGrantCleanup("boot-a", 1, 3); err != nil {
			t.Fatal(err)
		}
		again := s.g.ApplyAdmissionControl(AdmissionControl{Op: "revoke", Boot: "boot-a", Epoch: 1, Lease: 3, Online: 0, OnlineKnown: true})
		if again.Err != nil || !again.OK || again.ProbeDrain != AdmissionDrainDrained {
			t.Fatalf("probe close after removal: %+v", again)
		}
	})
}

func TestAdmissionBarrier_DrainAckFollowsCommit(t *testing.T) {
	cases := []struct {
		name     string
		outcome  persist.WorldSaveOutcome
		want     string
		reopenOK bool
		finish   bool
	}{
		{name: "committed", outcome: persist.WorldSaveCommitted, want: AdmissionDrainDrained, reopenOK: true, finish: true},
		{name: "rolled back", outcome: persist.WorldSaveRolledBack, want: AdmissionDrainFailed},
		{name: "indeterminate", outcome: persist.WorldSaveIndeterminate, want: AdmissionDrainFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "")
			s.must(func() {
				if err := s.g.EnableAdmissionBarrier("boot-a", nil); err != nil {
					t.Fatal(err)
				}
				opened := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: "boot-a", Epoch: 1})
				if opened.Err != nil || !opened.OK {
					t.Fatal(opened.Err)
				}
				client := &recClient{name: "Ada"}
				ticketID, err := s.g.OpenAdmissionTicket(client, AdmissionLogin, false)
				if err != nil {
					t.Fatal(err)
				}
				player := s.g.newPlayer("Ada", client)
				s.g.holdTicketPresence(player)
				held := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
				if held.Err != nil || held.PublicDrain != AdmissionDrainPending || held.OK && held.PublicDrain == AdmissionDrainDrained {
					t.Fatalf("delay acknowledged the drain: %+v", held)
				}
				s.g.releaseTicketPresence(player, tc.outcome)
				if tc.finish {
					if err = s.g.FinishAdmissionTicket(ticketID, tc.outcome, true); err != nil {
						t.Fatal(err)
					}
				}
				status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
				if status.PublicDrain != tc.want {
					t.Fatalf("drain = %s, want %s", status.PublicDrain, tc.want)
				}
				reopen := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: "boot-a", Epoch: status.Epoch})
				if reopen.OK != tc.reopenOK {
					t.Fatalf("reopen ok=%v, want %v (%v)", reopen.OK, tc.reopenOK, reopen.Err)
				}
			})
		})
	}
}

type holdingWriter struct {
	presence     chan persist.WorldSaveOutcome
	transfer     chan persist.WorldSaveOutcome
	sawPresence  chan struct{}
	sawTransfer  chan struct{}
	heldPresence bool
}

func (w *holdingWriter) SaveWorld(context.Context, persist.WorldSaveBatch) persist.WorldSaveResult {
	return persist.WorldSaveResult{Outcome: persist.WorldSaveCommitted}
}

func (w *holdingWriter) Transfer(_ context.Context, batch persist.TransferBatch) persist.WorldSaveResult {
	w.sawTransfer <- struct{}{}
	outcome := <-w.transfer
	return persist.WorldSaveResult{ID: batch.ID, Outcome: outcome}
}

func (w *holdingWriter) ExecuteSessionWrite(_ context.Context, write persist.SessionWrite) persist.WorldSaveResult {
	if _, ok := write.Payload.(persist.PresenceWrite); !ok || w.heldPresence {
		return persist.WorldSaveResult{ID: write.ID.Sequence, Outcome: persist.WorldSaveCommitted}
	}
	w.heldPresence = true
	w.sawPresence <- struct{}{}
	outcome := <-w.presence
	return persist.WorldSaveResult{ID: write.ID.Sequence, Outcome: outcome}
}

func TestAdmissionBarrier_PresenceHoldKeepsDrainPending(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	writer := &holdingWriter{
		presence: make(chan persist.WorldSaveOutcome), transfer: make(chan persist.WorldSaveOutcome),
		sawPresence: make(chan struct{}), sawTransfer: make(chan struct{}),
	}
	t.Cleanup(func() {
		for range 3 {
			select {
			case writer.presence <- persist.WorldSaveCommitted:
			default:
			}
			select {
			case writer.transfer <- persist.WorldSaveCommitted:
			default:
			}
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
		if !s.g.AdmissionTicketOpen(ticketID) {
			t.Fatal("ticket retired while compensation was in flight")
		}
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		if status.PublicDrain != AdmissionDrainPending {
			t.Fatalf("drain acknowledged during compensation: %+v", status)
		}
	})
	writer.transfer <- persist.WorldSaveCommitted
	s.waitFor("compensated removal", 3*time.Second, func() bool {
		gone := false
		s.must(func() {
			gone = !s.g.AdmissionTicketOpen(ticketID) && s.g.playerByGUID(id.GUID) == nil
		})
		return gone
	})
	observed := make(chan string, 1)
	s.must(func() {
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"})
		if status.PublicDrain != AdmissionDrainDrained {
			t.Fatalf("drain after commit and removal: %+v", status)
		}
		s.g.drainSessionWrites(func(error) {
			observed <- s.g.ApplyAdmissionControl(AdmissionControl{Op: "state"}).PublicDrain
		})
	})
	select {
	case drain := <-observed:
		if drain != AdmissionDrainDrained {
			t.Fatalf("session drain callback saw %s", drain)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("session drain callback has not run")
	}
}

func addedCreatures(c *recClient) int {
	return c.count("add(own):") + c.count("add:")
}

func startQueuedReplacement(t *testing.T) (*scenario, *recClient, *admissionTestClient, *vsched, persist.AdmissionRequest) {
	t.Helper()
	s := newScenario(t, "replaceKickOnLogin = true\nloginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	old := s.login(id.Name, id.AccountID)
	enableOpenBarrier(t, s, "boot-a")
	sched := &vsched{}
	s.must(func() { s.g.SetEventScheduler(sched) })
	enableTestAdmission(s, aliceStore(s, id), 1, 128, nil)
	next := &admissionTestClient{recClient: &recClient{name: id.Name}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, next)
	})
	s.waitFor("replacement held", 3*time.Second, func() bool {
		held := false
		s.must(func() {
			attempt := s.g.admissions.pending[next]
			held = attempt != nil && attempt.holdReconnect
		})
		return held
	})
	return s, old, next, sched, id
}

func TestAdmissionBarrier_BlockedReplacementKeepsSession(t *testing.T) {
	cases := []struct {
		name    string
		direct  bool
		closing bool
		persist bool
		cancel  bool
	}{
		{name: "queued transport closed", closing: true},
		{name: "queued save failed", persist: true},
		{name: "queued context cancelled", cancel: true},
		{name: "direct transport closed", direct: true, closing: true},
		{name: "direct save failed", direct: true, persist: true},
		{name: "direct context cancelled", direct: true, cancel: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newScenario(t, "replaceKickOnLogin = true\nloginProtectionPeriod = 0\n")
			id := aliceIdentity()
			s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
			old := s.login(id.Name, id.AccountID)
			enableOpenBarrier(t, s, "boot-a")
			sched := &vsched{}
			s.must(func() { s.g.SetEventScheduler(sched) })
			stop := func() {}
			req := LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, IP: 0x0100007f}
			if tc.cancel {
				var ctx context.Context
				ctx, stop = context.WithCancel(context.Background())
				t.Cleanup(stop)
				req.Ctx = ctx
			}
			next := &admissionTestClient{recClient: &recClient{name: id.Name}}
			if !tc.direct {
				enableTestAdmission(s, aliceStore(s, id), 1, 128, nil)
			}
			s.must(func() {
				if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, false); err != nil {
					t.Fatal(err)
				}
				s.g.Login(req, next)
			})
			if !tc.direct {
				s.waitFor("replacement held", 3*time.Second, func() bool {
					held := false
					s.must(func() {
						attempt := s.g.admissions.pending[next]
						held = attempt != nil && attempt.holdReconnect
					})
					return held
				})
			}
			s.must(func() {
				if tc.direct && s.g.barrier.direct[old.accepted] == nil {
					t.Fatal("direct replacement was not held")
				}
				if tc.closing {
					next.closing.Store(true)
				}
				if tc.persist {
					s.g.saves.failure = errors.New("save failed")
				}
				if tc.cancel {
					stop()
				}
				oldAdds := addedCreatures(old)
				sched.advance(1000)
				p := s.g.playerByGUID(id.GUID)
				if p == nil || p.client != old || p.IsRemoved() || old.has("disconnect") || next.accepted != 0 || addedCreatures(next.recClient) != 0 || addedCreatures(old) != oldAdds {
					t.Fatalf("blocked replacement changed the session: old=%v next=%v", old.events(), next.events())
				}
			})
		})
	}
}

func TestAdmissionBarrier_DirectReplaceSendsLoginFrame(t *testing.T) {
	s := newScenario(t, "replaceKickOnLogin = true\nloginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	old := s.login(id.Name, id.AccountID)
	enableOpenBarrier(t, s, "boot-a")
	sched := &vsched{}
	next := &admissionTestClient{recClient: &recClient{name: id.Name}}
	s.must(func() {
		s.g.SetEventScheduler(sched)
		if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, next)
		if s.g.barrier.direct[old.accepted] == nil {
			t.Fatal("direct replacement was not held")
		}
		oldAdds := addedCreatures(old)
		sched.advance(1000)
		p := s.g.playerByGUID(id.GUID)
		if p == nil || p.client != next || next.accepted != p.id || !old.has("disconnect") {
			t.Fatalf("direct replacement did not publish: old=%v next=%v", old.events(), next.events())
		}
		if addedCreatures(next.recClient) != 1 || addedCreatures(old) != oldAdds {
			t.Fatalf("login frame old=%v next=%v", old.events(), next.events())
		}
		s.g.ClientDetached(p.id, old)
		if p.client != next || p.IsRemoved() {
			t.Fatal("detach of the old client removed the successor")
		}
	})
}

func TestAdmissionBarrier_RevokedLoginSkipsPlacement(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	enableOpenBarrier(t, s, "boot-a")
	release := make(chan struct{})
	var once sync.Once
	entered := make(chan struct{}, 1)
	store := aliceStore(s, id)
	store.image = func(context.Context, persist.AdmissionRequest, bool) (persist.PlayerRecord, bool, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return s.record(id.GUID, position.New(110, 105, 7)), true, nil
	}
	enableTestAdmission(s, store, 1, 128, nil)
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	client := &admissionTestClient{recClient: &recClient{name: id.Name}}
	s.must(func() {
		if _, err := s.g.OpenAdmissionTicket(client, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		s.g.Login(LoginRequest{Name: id.Name, AccountID: id.AccountID, Identity: id, IP: 0x0100007f}, client)
	})
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("admission read did not start")
	}
	s.must(func() {
		status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1})
		if status.Err != nil || status.State != AdmissionStateClosed {
			t.Fatalf("close: %+v", status)
		}
	})
	once.Do(func() { close(release) })
	s.waitFor("revoked login refused", 3*time.Second, func() bool { return client.has(loginAdmissionClosed) })
	s.must(func() {
		if s.g.playerByGUID(id.GUID) != nil || client.accepted != 0 || len(s.scripts.logins) != 0 || addedCreatures(client.recClient) != 0 {
			t.Fatalf("revoked login was placed: logins=%v events=%v", s.scripts.logins, client.events())
		}
	})
}

func TestAdmissionBarrier_FinishLoginRefusesAfterClose(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	enableOpenBarrier(t, s, "boot-a")
	s.must(func() {
		client := &admissionTestClient{recClient: &recClient{name: "Alice"}}
		if _, err := s.g.OpenAdmissionTicket(client, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		p := s.g.newPlayer("Alice", client)
		p.guid, p.accountID = 1, 10
		p.setID()
		p.provisionalLogin = true
		if !s.g.placeCreature(&p.Creature, position.New(110, 105, 7), false) {
			t.Fatal("player was not placed")
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1}); status.Err != nil {
			t.Fatal(status.Err)
		}
		s.g.finishLogin(p, LoginRequest{Name: "Alice", AccountID: 10}, client)
		if client.accepted != 0 || !client.has("disconnect") || s.g.playerByGUID(1) != nil || len(s.scripts.logins) != 1 {
			t.Fatalf("closed fence published finishLogin: accepted=%d logins=%v events=%v", client.accepted, s.scripts.logins, client.events())
		}
	})
}

func TestAdmissionBarrier_AttachLoginRefusesAfterClose(t *testing.T) {
	s := newScenario(t, "loginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	old := s.login(id.Name, id.AccountID)
	enableOpenBarrier(t, s, "boot-a")
	s.must(func() {
		next := &admissionTestClient{recClient: &recClient{name: id.Name}}
		if _, err := s.g.OpenAdmissionTicket(next, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1}); status.Err != nil {
			t.Fatal(status.Err)
		}
		p := s.g.playerByGUID(id.GUID)
		s.g.attachLogin(p, LoginRequest{Name: id.Name, AccountID: id.AccountID}, next)
		if p.client != old || next.accepted != 0 || !next.has(loginAdmissionClosed) || addedCreatures(next.recClient) != 0 {
			t.Fatalf("attach published after close: old=%v next=%v", old == p.client, next.events())
		}
	})
}

func TestAdmissionBarrier_ViewerRefusesAfterClose(t *testing.T) {
	s := newScenario(t, "enableCast = true\nloginProtectionPeriod = 0\n")
	id := aliceIdentity()
	s.store.add(id.Name, s.record(id.GUID, position.New(110, 105, 7)))
	s.login(id.Name, id.AccountID)
	enableOpenBarrier(t, s, "boot-a")
	s.must(func() {
		owner := s.g.playerByGUID(id.GUID)
		owner.SetCasting(true)
		ticket, failure := s.g.AuthenticateCast(owner.name, "")
		if failure != "" {
			t.Fatal(failure)
		}
		viewer := &admissionTestClient{recClient: &recClient{name: "Viewer"}}
		if _, err := s.g.OpenAdmissionTicket(viewer, AdmissionGame, false); err != nil {
			t.Fatal(err)
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "close", Boot: "boot-a", Epoch: 1}); status.Err != nil {
			t.Fatal(status.Err)
		}
		s.g.loginViewer(LoginRequest{Mode: LoginViewer, Cast: ticket, IP: 1}, viewer)
		if !viewer.has(loginAdmissionClosed) || len(owner.cast.viewers) != 0 || viewer.accepted != 0 || viewer.has("viewer ") {
			t.Fatalf("viewer published after close: %v", viewer.events())
		}
	})
}

func TestAdmissionBarrier_ClosedTransportWithoutTileWaitsForForget(t *testing.T) {
	s := newScenario(t, "")
	s.must(func() {
		if err := s.g.EnableAdmissionBarrier("boot-a", nil); err != nil {
			t.Fatal(err)
		}
		if status := s.g.ApplyAdmissionControl(AdmissionControl{Op: "open", Boot: "boot-a", Epoch: 1}); status.Err != nil || !status.OK {
			t.Fatal(status.Err)
		}
		client := &admissionTestClient{recClient: &recClient{name: "Ada"}}
		ticketID, err := s.g.OpenAdmissionTicket(client, AdmissionLogin, false)
		if err != nil {
			t.Fatal(err)
		}
		player := s.g.newPlayer("Ada", client)
		player.setID()
		client.closing.Store(true)
		s.g.NoteAdmissionTransportClosed(client)
		s.g.holdTicketPresence(player)
		ticket := s.g.ticketForID(ticketID)
		if ticket == nil || !ticket.presenceHeld || player.tile != nil {
			t.Fatal("presence was not held for a closed transport")
		}
		s.g.releaseTicketPresence(player, persist.WorldSaveCommitted)
		if !s.g.AdmissionTicketOpen(ticketID) || ticket.compensationQueued || ticket.removed {
			t.Fatal("nil tile settled or compensated the closed ticket")
		}
		s.g.forgetBarrierSession(player)
		if s.g.AdmissionTicketOpen(ticketID) {
			t.Fatal("forget left the closed ticket open")
		}
	})
}

func TestAdmissionBarrier_MissingPlayerClearsReconnectHold(t *testing.T) {
	s, old, next, _, id := startQueuedReplacement(t)
	s.must(func() {
		p := s.g.playerByGUID(id.GUID)
		if p == nil || p.client != old || !s.g.RemoveCreature(&p.Creature) {
			t.Fatal("player was not removed")
		}
		s.g.pumpAdmissions()
		attempt := s.g.admissions.pending[next]
		if attempt == nil || attempt.holdReconnect || attempt.reconnect != 0 || attempt.phase == admissionReconnect {
			t.Fatal("reconnect hold survived removal")
		}
	})
}
