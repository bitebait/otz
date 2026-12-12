// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

// The C++ API allows a Lua query result to stay open while the script saves a player and transfers a house.
func TestPersistenceLuaOpenResultDoesNotBlockSave(t *testing.T) {
	r := sessionStart(t)
	_ = dialAlice(t, r.s, r.env.ports[1])
	vm := r.s.Scripts.Spells.Interface()
	cid := removedOnQueue(t, r.s, func() uint32 { return r.s.Game.PlayerByName("Alice").ID() })

	type outcome struct {
		ran          bool
		saved, owned string
	}
	done := make(chan outcome, 1)
	if !r.s.Queue.Post(func() {
		ran := vm.LoadBuffer(fmt.Sprintf(`local r = db.storeQuery("SELECT 1 AS x")
assert(r ~= false)
saved = doPlayerSave(%d)
owned = setHouseOwner(1, %d, true)
result.free(r)`, cid, 11))
		done <- outcome{ran, vm.State().GetGlobal("saved").String(), vm.State().GetGlobal("owned").String()}
	}) {
		t.Fatal("the queue refused the script")
	}
	select {
	case got := <-done:
		if !got.ran || got.saved != "true" || got.owned != "true" {
			t.Errorf("script ran=%t doPlayerSave=%s setHouseOwner=%s, want true", got.ran, got.saved, got.owned)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("doPlayerSave waits for the result the script still holds")
	}
	lease := r.s.persistence.(persistenceSource).gate.lease
	lease.mu.Lock()
	shared, pending := lease.shared, lease.pending
	lease.mu.Unlock()
	if shared != 0 || pending != 0 {
		t.Errorf("lease shared=%d pending=%d after the script", shared, pending)
	}
}

var admissionAlice = persist.AdmissionRequest{GUID: 11, AccountID: 10, Name: "Alice"}

func TestAdmissionLuaRecordDoesNotRetryInFlight(t *testing.T) {
	r := sessionStart(t)
	checkAdmissionRetries(r, []persist.AdmissionRequest{admissionAlice}, []int32{1}, func() {
		admissionLuaWrite(r, "INSERT INTO `server_record` (`record`, `world_id`, `timestamp`) VALUES (50, 0, 1);")
	})
}

func TestAdmissionLuaPlayerWriteRetriesInFlight(t *testing.T) {
	r := sessionStart(t)
	checkAdmissionRetries(r, []persist.AdmissionRequest{admissionAlice}, []int32{2}, func() {
		admissionLuaWrite(r, "UPDATE players SET balance = 4321 WHERE id = 11;")
	})
}

func TestAdmissionRemovePremiumRetriesOnlyOwnAccount(t *testing.T) {
	r := sessionStart(t)
	bob := persist.AdmissionRequest{GUID: 12, AccountID: 1034, Name: "Bob"}
	for _, q := range []string{
		"INSERT INTO accounts (id, name, password, group_id) VALUES (1034, 'bob', 'pw', 1)",
		`INSERT INTO players (id, name, account_id, world_id, group_id, level, vocation, health, healthmax,
			looktype, town_id, posx, posy, posz, conditions, cap, sex, mana, manamax, rank_id)
			SELECT 12, 'Bob', 1034, world_id, group_id, level, vocation, health, healthmax,
			looktype, town_id, posx, posy, posz, conditions, cap, sex, mana, manamax, rank_id FROM players WHERE id = 11`,
	} {
		if _, err := r.s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	checkAdmissionRetries(r, []persist.AdmissionRequest{admissionAlice, bob}, []int32{2, 1}, func() {
		r.s.Store.RemovePremium(persist.Account{Number: admissionAlice.AccountID, PremiumDays: 30,
			LastDay: uint32(time.Now().Add(-48 * time.Hour).Unix())})
	})
}

func admissionLuaWrite(r *sessionRun, q string) {
	r.t.Helper()
	if !removedOnQueue(r.t, r.s, func() bool {
		return r.s.Scripts.Spells.Interface().LoadBuffer(fmt.Sprintf("assert(db.executeQuery(%q))", q))
	}) {
		r.t.Fatalf("Lua write failed: %s", q)
	}
}

type admissionReadProbe struct {
	admissionStore
	reads   map[uint32]*atomic.Int32
	entered chan uint32
	release chan struct{}
}

func (p admissionReadProbe) PreloadAdmission(ctx context.Context, id persist.AdmissionRequest) (persist.PlayerRecord, bool, error) {
	rec, found, err := p.admissionStore.PreloadAdmission(ctx, id)
	if p.reads[id.GUID].Add(1) != 1 || err != nil || !found {
		return rec, found, err
	}
	p.entered <- id.GUID
	select {
	case <-p.release:
		return rec, found, nil
	case <-ctx.Done():
		return persist.PlayerRecord{}, false, ctx.Err()
	}
}

func checkAdmissionRetries(r *sessionRun, ids []persist.AdmissionRequest, want []int32, mutate func()) {
	r.t.Helper()
	base := r.s.Store.(admissionStore)
	probe := admissionReadProbe{admissionStore: base, reads: make(map[uint32]*atomic.Int32),
		entered: make(chan uint32, len(ids)), release: make(chan struct{})}
	for _, id := range ids {
		probe.reads[id.GUID] = new(atomic.Int32)
	}
	gate := r.s.persistence.(persistenceSource).gate
	clients := removedOnQueue(r.t, r.s, func() []*evClient {
		g := r.s.Game
		g.StopAdmissions()
		g.SetAdmission(world.AdmissionConfig{Reader: probe, Policy: base, Resolve: base, Workers: len(ids),
			LuaEpoch: gate.epoch.Load, AccountEpoch: gate.accounts.AccountEpoch,
			WatchAccount: gate.accounts.Watch, UnwatchAccount: gate.accounts.Unwatch})
		clients := make([]*evClient, len(ids))
		for i, id := range ids {
			clients[i] = &evClient{admission: make(chan struct{})}
			g.Login(world.LoginRequest{Name: id.Name, AccountID: id.AccountID}, clients[i])
		}
		return clients
	})
	for range ids {
		select {
		case <-probe.entered:
		case <-time.After(3 * time.Second):
			r.t.Fatal("preload did not finish reading the image")
		}
	}
	mutate()
	close(probe.release)
	for i, id := range ids {
		clients[i].waitAdmission(r.t)
		if !clients[i].has("accept:") || probe.reads[id.GUID].Load() != want[i] {
			r.t.Errorf("%s admission events %v, preloads %d, want acceptance after %d preloads",
				id.Name, clients[i].events(), probe.reads[id.GUID].Load(), want[i])
		}
	}
	// Acceptance is published before the queue releases the account references.
	queueBarrier(r.t, r.s)
	gate.accounts.mu.Lock()
	defer gate.accounts.mu.Unlock()
	if len(gate.accounts.ref) != 0 || len(gate.accounts.ver) != 0 {
		r.t.Errorf("completed admissions retained references %v and epochs %v", gate.accounts.ref, gate.accounts.ver)
	}
}

func queueBarrier(t *testing.T, s *Server) {
	t.Helper()
	removedOnQueue(t, s, func() struct{} { return struct{}{} })
}
