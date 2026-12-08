// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestConfirmedAndUnconfirmedActionsPublishPercentiles(t *testing.T) {
	r := &realisticRun{
		latency: make(map[time.Duration]int),
		result: realisticReport{
			report:    report{Actions: make(map[string]actionCount)},
			LatencyMS: make(map[string]float64),
		},
	}
	for i := 1; i <= 10; i++ {
		r.action("attack", true, true, time.Duration(i)*time.Millisecond)
	}
	r.action("walk", true, false, 4*time.Millisecond)
	r.action("login", false, false, time.Millisecond)
	r.action("attack", true, false, 0)
	r.action("attack", true, false, 400*time.Microsecond)
	r.action("login_maintain_retry", true, false, 0)
	got := r.finishReport(context.Background(), false)

	attackAction := got.Actions["attack"]
	attack := attackAction.LatencyMS
	if attackAction.Sent != 12 || attack == nil || attack.Count != 10 || attack.P50 != 5 || attack.P95 != 10 || attack.P99 != 10 ||
		attack.P50 > attack.P95 || attack.P95 > attack.P99 {
		t.Fatalf("attack latency sent=%d %+v", attackAction.Sent, attack)
	}
	walk := got.Actions["walk"].LatencyMS
	if walk == nil || walk.Count != 1 || walk.P50 != 4 || walk.P95 != 4 || walk.P99 != 4 {
		t.Fatalf("unconfirmed walk latency %+v", walk)
	}
	if got.Actions["login"].LatencyMS != nil || got.Actions["login"].Sent != 0 {
		t.Fatal("unsent login published latency")
	}
	retry := got.Actions["login_maintain_retry"]
	if retry.Sent != 1 || retry.LatencyMS != nil {
		t.Fatalf("untimed retry published latency: %+v", retry)
	}
	if got.LatencyMS["p50"] != 5 || got.LatencyMS["p95"] != 10 || got.LatencyMS["p99"] != 10 {
		t.Fatalf("global latency %v", got.LatencyMS)
	}
	raw, err := json.Marshal(attack)
	if err != nil || !bytes.Contains(raw, []byte(`"count":10`)) {
		t.Fatalf("count must be an integer: %s %v", raw, err)
	}
}
