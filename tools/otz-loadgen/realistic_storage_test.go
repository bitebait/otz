// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/testclient"
)

func TestDepot_PendingExpires(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, name := range []string{"late confirmation", "expiry", "confirmation_after_deadline", "final check"} {
		t.Run(name, func(t *testing.T) {
			addr := loadgenFixture(t, "depot", a, new(atomic.Int32))
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile = merchant
			dialRealisticFixture(t, p)
			bag := &testclient.Container{}
			depot := &testclient.Container{Items: []testclient.Item{{ClientID: fixtureLeatherHelmet}}}
			p.game.V.Containers[bagWindow], p.game.V.Containers[depotWindow] = bag, depot
			if !p.checkMerchant(false) {
				t.Fatal("merchant baseline was not established")
			}
			now := time.Now()
			move := &depotMove{
				name: "depot_take", from: depotWindow, to: bagWindow, sprite: fixtureLeatherHelmet, source: 1,
				before: p.stock(bagWindow, depotWindow, lockerWindow), started: now.Add(-2 * time.Second), deadline: now.Add(time.Minute),
			}
			p.depotPending = move
			if p.checkMerchant(false) || p.depotPending != move {
				t.Fatal("move stopped waiting before its deadline")
			}
			wantFailures, wantConfirmed := 1, 0
			switch name {
			case "late confirmation":
				bag.Items, depot.Items = depot.Items, nil
				wantFailures, wantConfirmed = 0, 1
			case "expiry":
				move.deadline = now.Add(-time.Second)
			case "confirmation_after_deadline":
				move.deadline = now.Add(-time.Second)
				bag.Items, depot.Items = depot.Items, nil
			}
			if !p.checkMerchant(name == "final check") || p.depotPending != nil || !p.checkMerchant(false) {
				t.Fatal("merchant did not recover after settling the move")
			}
			got := p.r.result
			if action := got.Actions[move.name]; action.Sent != 1 || action.Confirmed != wantConfirmed ||
				got.Failures["depot_missing_confirmation"] != wantFailures || len(got.Failures) != wantFailures || got.Conservation.DepotMismatch != 0 {
				t.Fatalf("wrong settlement: action=%+v failures=%v depot mismatches=%d", action, got.Failures, got.Conservation.DepotMismatch)
			}
			if wantBroken := name == "expiry" || name == "confirmation_after_deadline"; p.broken != wantBroken {
				t.Fatalf("broken = %v, want %v", p.broken, wantBroken)
			}
		})
	}
}

func TestDepot_ExpiryWithClosedBackpack(t *testing.T) {
	catalog := realisticCatalog(t)
	items := []testclient.Item{{ClientID: fixtureLeatherHelmet}}
	for _, tc := range []struct {
		name       string
		bag, depot []testclient.Item
		wantDelta  int64
	}{
		{name: "remains in backpack", bag: items},
		{name: "moved to depot", depot: items},
		{name: "lost", wantDelta: -1},
		{name: "duplicated", bag: items, depot: items, wantDelta: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := realisticFixturePlayer(t, "", account{}, catalog)
			windows := map[uint8]*testclient.Container{bagWindow: {Items: items}, depotWindow: {}, lockerWindow: {}}
			p.game = &testclient.Game{V: &testclient.View{Containers: windows}}
			if !p.checkMerchant(false) {
				t.Fatal("merchant baseline was not established")
			}
			carried, storage := p.merchantStock, p.depotStock
			now := time.Now()
			p.depotPending = &depotMove{
				name: "depot_store", from: bagWindow, to: depotWindow, sprite: fixtureLeatherHelmet, source: 1,
				before: p.stock(bagWindow, depotWindow, lockerWindow), started: now.Add(-2 * time.Second),
				deadline: now.Add(-time.Second), lockerOpen: true,
			}
			delete(windows, bagWindow)
			delete(windows, lockerWindow)
			windows[depotWindow].Items = tc.depot
			if p.checkMerchant(false) || p.depotPending != nil || !p.broken {
				t.Fatal("merchant did not expire the move while its storage was closed")
			}
			windows[bagWindow] = &testclient.Container{Items: tc.bag}
			if p.checkMerchant(false) || !reflect.DeepEqual(p.merchantStock, carried) || !reflect.DeepEqual(p.depotStock, storage) {
				t.Fatal("partially visible storage changed the merchant baselines")
			}
			windows[lockerWindow] = &testclient.Container{}
			if !p.checkMerchant(false) || p.depotReconcile != nil {
				t.Fatal("merchant did not reconcile the reopened storage")
			}
			if !p.checkMerchant(false) {
				t.Fatal("merchant did not retain the reconciled baselines")
			}
			got := p.r.result
			if action := got.Actions["depot_store"]; action.Sent != 1 || action.Confirmed != 0 ||
				got.Failures["depot_missing_confirmation"] != 1 || got.Failures["merchant_storage_unobservable"] != 1 || len(got.Failures) != 2 {
				t.Fatalf("wrong settlement after reopening: action=%+v failures=%v", action, got.Failures)
			}
			m := got.Conservation.FirstMismatch
			if tc.wantDelta == 0 {
				if m != nil || got.Conservation.DepotMismatch != 0 {
					t.Fatalf("conserved stock reported a mismatch: %+v", m)
				}
			} else if m == nil || m.Action != "depot" || m.Stage != "depot_store" || m.ItemDelta[2461] != tc.wantDelta || got.Conservation.DepotMismatch != 1 {
				t.Fatalf("want one depot mismatch of %d, got %+v", tc.wantDelta, got.Conservation)
			}
		})
	}
}

func TestDepot_ReconcileSurvivesReconnect(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, tc := range []struct {
		name            string
		bag, depot      uint16
		lockerAtCapture bool
		wantDelta       int64
	}{
		{name: "item at source", depot: fixtureLeatherHelmet, lockerAtCapture: true},
		{name: "item at destination", bag: fixtureLeatherHelmet, lockerAtCapture: true},
		{name: "lost", lockerAtCapture: true, wantDelta: -1},
		{name: "duplicated", bag: fixtureLeatherHelmet, depot: fixtureLeatherHelmet, lockerAtCapture: true, wantDelta: 1},
		{name: "locker outside capture", depot: fixtureLeatherHelmet},
	} {
		t.Run(tc.name, func(t *testing.T) {
			windows := []struct {
				id   uint8
				item uint16
			}{{bagWindow, tc.bag}, {depotWindow, tc.depot}, {lockerWindow, 0}}
			if !tc.lockerAtCapture {
				windows[1], windows[2] = windows[2], windows[1]
				windows[1].item = fixtureLeatherHelmet
			}
			var opens atomic.Int32
			addr := loadgenFixture(t, "depot", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				switch op {
				case 0x78:
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x6F)
						o.PutU8(bagWindow)
					})
				case 0x82:
					i := int(opens.Add(1)) - 1
					if i >= len(windows) {
						return
					}
					w := windows[i]
					put(c, func(o *netmsg.OutputMessage) {
						o.PutU8(0x6E)
						o.PutU8(w.id)
						o.PutU16(200)
						o.PutString("fixture")
						o.PutU8(10)
						o.PutU8(0)
						if w.item == 0 {
							o.PutU8(0)
							return
						}
						o.PutU8(1)
						o.PutU16(w.item)
					})
				}
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile = merchant
			p.r.timeout = 250 * time.Millisecond
			dialRealisticFixture(t, p)
			p.logins = 1
			oldGame := p.game
			oldGame.V.Containers[bagWindow] = &testclient.Container{}
			oldGame.V.Containers[depotWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: fixtureLeatherHelmet}}}
			if tc.lockerAtCapture {
				oldGame.V.Containers[lockerWindow] = &testclient.Container{}
			}
			p.depot(false)
			move := p.depotPending
			if move == nil || oldGame.V.Containers[bagWindow] != nil || p.checkMerchant(false) || p.depotPending != move {
				t.Fatal("closed window did not leave the move pending on the old socket")
			}
			move.deadline = time.Now().Add(-time.Second)
			if p.checkMerchant(false) || !p.broken || p.depotPending != nil || p.depotReconcile != move {
				t.Fatal("expiry did not close the pending move and retain its stock reference")
			}
			p.disconnect("")
			p.r.pacer.grants <- struct{}{}
			p.r.pacer.grants <- struct{}{}
			p.login()
			if p.game != nil {
				g := p.game
				t.Cleanup(func() { _ = g.Close() })
			}
			if p.game == nil || p.game == oldGame || p.broken || p.depotPending != nil || p.depotReconcile != move ||
				p.merchantStock != nil || !reflect.DeepEqual(p.depotStock, [2]depotSnapshot{}) || p.r.result.Actions["reconnect"].Confirmed != 1 {
				t.Fatal("reconnect did not retain only the stock reference from the old socket")
			}
			for i, w := range windows {
				if !p.openContainer(w.id, func() error { return p.game.UseItem(testclient.InventoryPos(backpackSlot), 200, 0, w.id) }) {
					t.Fatalf("window %d did not reopen", w.id)
				}
				complete := i == len(windows)-1
				if p.checkMerchant(false) != complete || (p.depotReconcile == nil) != complete {
					t.Fatalf("wrong reconciliation state after opening window %d", w.id)
				}
				if !complete && (p.merchantStock != nil || !reflect.DeepEqual(p.depotStock, [2]depotSnapshot{}) || p.r.result.Conservation.DepotMismatch != 0) {
					t.Fatal("partial view changed the stock reference or report")
				}
			}
			p.checkMerchant(false)
			got := p.r.completeRun(t.Context(), false)
			if action := got.Actions["depot_take"]; action.Sent != 1 || action.Confirmed != 0 ||
				got.Failures["depot_missing_confirmation"] != 1 || got.Failures["merchant_storage_unobservable"] != 1 || len(got.Failures) != 2 {
				t.Fatalf("wrong report after reconnect: action=%+v failures=%v", action, got.Failures)
			}
			m := got.Conservation.FirstMismatch
			if tc.wantDelta == 0 {
				if got.Conservation.DepotMismatch != 0 || m != nil {
					t.Fatalf("conserved stock reported a mismatch: %+v", got.Conservation)
				}
			} else if got.Conservation.DepotMismatch != 1 || m == nil || m.Action != "depot" || m.Stage != "depot_take" || m.ItemDelta[2461] != tc.wantDelta {
				t.Fatalf("want one depot_take mismatch of %d, got %+v", tc.wantDelta, got.Conservation)
			}
		})
	}
}

func TestDepot_ReconcileAtRoundEnd(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, name := range []string{"complete view", "partial view", "no session"} {
		t.Run(name, func(t *testing.T) {
			logouts := new(atomic.Int32)
			addr := loadgenFixture(t, "depot", a, logouts)
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile = merchant
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p.r.pacer.ctx = ctx
			dialRealisticFixture(t, p)
			p.game.V.Containers[bagWindow] = &testclient.Container{}
			p.game.V.Containers[depotWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: fixtureLeatherHelmet}}}
			p.depotPending = &depotMove{
				name: "depot_take", before: p.stock(bagWindow, depotWindow), started: time.Now(), deadline: time.Now().Add(-time.Second),
			}
			delete(p.game.V.Containers, bagWindow)
			p.game.V.Containers[depotWindow].Items = nil
			if p.checkMerchant(false) || p.depotReconcile == nil {
				t.Fatal("expiry did not retain the stock reference")
			}
			wantMismatch, wantLogouts := 0, int32(1)
			switch name {
			case "complete view":
				p.game.V.Containers[bagWindow] = &testclient.Container{}
				wantMismatch = 1
			case "no session":
				p.disconnect("")
				wantLogouts = 0
			}
			cancel()
			p.r.group(ctx, []*realPlayer{p})
			got := p.r.result
			action := got.Actions["depot_take"]
			if p.game != nil || p.depotPending != nil || p.depotReconcile != nil || logouts.Load() != wantLogouts ||
				action.Sent != 1 || action.Confirmed != 0 ||
				got.Actions["login"].Sent != 0 || got.Conservation.DepotMismatch != wantMismatch ||
				got.Failures["depot_missing_confirmation"] != 1 || got.Failures["merchant_storage_unobservable"] != 1 || len(got.Failures) != 2 {
				t.Fatalf("wrong settlement at round end: actions=%+v mismatches=%d failures=%v", got.Actions, got.Conservation.DepotMismatch, got.Failures)
			}
		})
	}
}

func TestDepot_ExpiredReplyDoesNotConfirmRetry(t *testing.T) {
	catalog := realisticCatalog(t)
	a := account{"soak-account", "soak-password", "Soak Merchant"}
	for _, name := range []string{"refusal with delta", "refusal during settle", "clean reconnect"} {
		t.Run(name, func(t *testing.T) {
			var moves atomic.Int32
			refuse := func(o *netmsg.OutputMessage) {
				o.PutU8(0xB4)
				o.PutU8(byte(enums.MSG_STATUS_SMALL))
				o.PutString("Sorry, not possible.")
			}
			addr := loadgenFixture(t, "depot", a, new(atomic.Int32), func(c *server.Conn, op byte) {
				if op != 0x78 || moves.Add(1) == 1 {
					return
				}
				put(c, func(o *netmsg.OutputMessage) {
					o.PutU8(0x72)
					o.PutU8(depotWindow)
					o.PutU8(0)
					fixtureBagItem(o, fixtureLeatherHelmet, 1)
					if name == "refusal with delta" {
						fixtureBagItem(o, 300, 1)
						refuse(o)
					}
				})
				if name == "refusal during settle" {
					put(c, refuse)
				}
			})
			p := realisticFixturePlayer(t, addr, a, catalog)
			p.profile, p.step = merchant, 5
			login := func() {
				p.r.pacer.grants <- struct{}{}
				p.r.pacer.grants <- struct{}{}
				p.login()
				if p.game == nil {
					t.Fatalf("fixture login failed: %v", p.r.result.Failures)
				}
			}
			setWindows := func() {
				p.game.V.Containers[bagWindow] = &testclient.Container{}
				p.game.V.Containers[depotWindow] = &testclient.Container{Items: []testclient.Item{{ClientID: fixtureLeatherHelmet}}}
			}
			login()
			setWindows()
			t.Cleanup(func() {
				if p.game != nil {
					p.disconnect("")
				}
			})
			p.r.timeout = 250 * time.Millisecond
			p.depot(false)
			if p.depotPending == nil {
				t.Fatal("move without a response should be pending")
			}
			p.depotPending.deadline = time.Now().Add(-time.Second)
			oldGame := p.game
			wantConfirmed, wantMismatch := 0, 0
			if name == "clean reconnect" {
				delete(p.game.V.Containers, bagWindow)
				p.checkMerchant(false)
				if !p.broken || p.depotReconcile == nil {
					t.Fatal("expiry with closed storage did not invalidate the session and retain the baseline")
				}
				before := p.depotReconcile
				p.disconnect("")
				p.r.login = loadgenFixture(t, "refused", a, new(atomic.Int32))
				p.r.pacer.grants <- struct{}{}
				p.login()
				if p.game != nil || p.depotPending != nil || p.depotReconcile != before || p.r.result.Failures["login_refused"] != 1 {
					t.Fatal("refused login did not retain the stock reference")
				}
				p.r.login = addr
				login()
				if p.game == oldGame || p.broken || p.depotPending != nil || p.depotReconcile != before ||
					p.checkMerchant(false) || p.r.result.Actions["reconnect"].Confirmed != 1 {
					t.Fatal("reconnect did not preserve the baseline until the storage was visible")
				}
				setWindows()
				if !p.checkMerchant(false) || p.depotReconcile != nil {
					t.Fatal("reconnected merchant did not reconcile before the retry")
				}
				wantConfirmed = 1
			} else {
				p.merchantTurn(nil)
				if !p.broken || p.depotPending != nil || p.r.result.Actions["depot_take"].Sent != 1 {
					t.Fatal("a merchant turn retried the expired move on the old session")
				}
				// Bypass reconnection to exercise the refusal guard on the old session.
				p.broken = false
				if name == "refusal with delta" {
					wantMismatch = 1
				}
			}
			p.depot(false)
			got := p.r.result
			if action := got.Actions["depot_take"]; p.depotPending != nil || p.broken || action.Sent != 2 || action.Confirmed != wantConfirmed ||
				got.Failures["depot_missing_confirmation"] != 1 || got.Failures["merchant_unexpected_delta"] != 0 || got.Conservation.DepotMismatch != wantMismatch {
				t.Fatalf("wrong retry settlement: action=%+v failures=%v mismatch=%+v", action, got.Failures, got.Conservation.FirstMismatch)
			}
		})
	}
}
