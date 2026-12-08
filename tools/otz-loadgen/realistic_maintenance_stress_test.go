//go:build stress

// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestRealisticMaintenanceRetry(t *testing.T) {
	player := account{"soak-account", "soak-password", "Soak Hunter"}
	ops := account{"ops-account", "ops-password", "Soak GM"}
	for _, tc := range []struct {
		name          string
		save, recover bool
	}{
		{name: "recovers-during-save", save: true, recover: true},
		{name: "persistent-during-save", save: true},
		{name: "outside-save"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr, save, entries := maintenanceFixture(t, player, ops, tc.recover, nil)
			p := realisticFixturePlayer(t, addr, player, nil)
			r := p.r
			r.bots, r.duration, r.opsEvery = 1, 7*time.Second, 50*time.Millisecond
			if !tc.save {
				r.duration = 4 * time.Second
			}
			r.pacer.ramp = 8
			ctx, cancel := context.WithTimeout(t.Context(), r.duration)
			r.pacer.ctx = ctx
			var workers sync.WaitGroup
			workers.Go(r.pacer.openSlots)
			defer func() { cancel(); workers.Wait() }()
			workers.Go(func() { r.operate(ctx, ops, opsKeepalive) })
			if tc.save {
				select {
				case <-save:
				case <-ctx.Done():
					t.Fatal("GM did not send /save")
				}
			}
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				r.mu.Lock()
				reloaded := r.result.Actions["reload"].Confirmed > 0
				r.mu.Unlock()
				if reloaded {
					break
				}
				select {
				case <-tick.C:
				case <-ctx.Done():
					t.Fatal("GM did not confirm /reload")
				}
			}
			p.login()
			if p.game != nil {
				defer p.game.Close()
			}
			if ctx.Err() != nil {
				t.Fatal("login returned after the round deadline")
			}
			cancel()
			workers.Wait()
			r.result.DurationSeconds = r.duration.Seconds()
			r.result.Admitted = len(r.admitted)
			got := r.finishReport(t.Context(), true)
			retries := got.Actions["login_maintain_retry"].Sent
			if sent := got.Actions["save"].Sent; (sent == 1) != tc.save || sent > 1 {
				t.Fatalf("unexpected /save count: %d", sent)
			}
			if tc.recover {
				if !got.Complete || len(got.Failures) != 0 || retries != 1 || entries.Load() != 2 {
					t.Fatalf("entries=%d, report=%+v", entries.Load(), got)
				}
				return
			}
			if got.Complete || got.Failures["game_refused"] != 1 || got.FirstFailure == nil ||
				got.FirstFailure.Detail != maintenanceRefusal || (retries > 0) != tc.save ||
				(!tc.save && entries.Load() != 1) || (tc.save && time.Now().Before(r.saveUntil)) {
				t.Fatalf("entries=%d, report=%+v", entries.Load(), got)
			}
		})
	}
}
