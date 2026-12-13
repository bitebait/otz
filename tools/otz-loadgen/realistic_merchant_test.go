// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/testclient"
)

func TestMerchantRemovalWithoutBaselineIsUnconfirmed(t *testing.T) {
	r := &realisticRun{result: realisticReport{report: report{
		Actions:  map[string]actionCount{},
		Failures: map[string]int{},
	}}}
	p := &realPlayer{
		profile: merchant,
		r:       r,
		game: &testclient.Game{V: &testclient.View{
			Removed:    true,
			Containers: map[uint8]*testclient.Container{bagWindow: {}},
		}},
		shopPending: &shopTrade{name: "purchase", started: time.Now()},
	}
	p.checkShop(true)
	if r.result.NoEffect["purchase"] != 0 || r.result.Failures["npc_missing_confirmation"] != 1 ||
		r.result.Actions["purchase"] != (actionCount{Sent: 1}) {
		t.Fatalf("actions=%v noeffect=%v failures=%v", r.result.Actions, r.result.NoEffect, r.result.Failures)
	}
}
