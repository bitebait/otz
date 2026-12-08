//go:build stress

// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"sync/atomic"
	"testing"
	"time"
)

// The five-second round is the scenario. The logout is a channel from the
// fixture, not a wall-clock poll.
func TestLoadgenRoundWireComplete(t *testing.T) {
	normal := account{"example", "dummy", "Alice"}
	var logouts atomic.Int32
	loggedOut := make(chan struct{}, 1)
	loadgenLogoutNotes.Store(&logouts, loggedOut)
	t.Cleanup(func() { loadgenLogoutNotes.Delete(&logouts) })
	addr := loadgenFixture(t, "complete", normal, &logouts)
	o := options{login: addr, ramp: 8, seed: 1, target: "Training Monk",
		spell: "utevo lux", duration: 5 * time.Second, timeout: time.Second, bots: 1}
	got := runRound(t.Context(), o, []account{normal}, nil)
	if !got.Complete || got.DurationSeconds != 5 || got.Admitted != 1 || got.PeakActive != 1 ||
		got.MinActive != 1 || got.Losses != 0 || got.Refusals != 0 {
		t.Fatalf("report = %+v", got)
	}
	for _, action := range actionNames {
		if stat := got.Actions[action]; stat.Confirmed == 0 || stat.Confirmed > stat.Sent {
			t.Fatalf("%s: %+v", action, stat)
		}
	}
	select {
	case <-loggedOut:
	case <-failGuard(t):
		t.Fatal("the complete session did not send logout")
	}
	if logouts.Load() != 1 {
		t.Fatalf("logouts = %d", logouts.Load())
	}
}
