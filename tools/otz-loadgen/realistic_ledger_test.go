// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "testing"

func TestLossBeyondAndDeathCoverage(t *testing.T) {
	const potion uint16 = 7618
	cases := []struct {
		name     string
		got      stock
		expected stock
		loss     bool
		covered  bool
	}{
		{name: "deeper loss of an expected item", got: stock{potion: -5}, expected: stock{potion: -1}, loss: true, covered: true},
		{name: "loss of an item outside the action", got: stock{2050: -1}, expected: stock{potion: -1}, loss: true, covered: true},
		{name: "missing expected gain", got: stock{}, expected: stock{potion: 1}, loss: false, covered: false},
		{name: "unexpected gain", got: stock{potion: 1}, expected: stock{potion: -1}, loss: false, covered: false},
		{name: "exact expected loss", got: stock{potion: -1}, expected: stock{potion: -1}, loss: false, covered: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lossBeyond(tc.got, tc.expected); got != tc.loss {
				t.Fatalf("lossBeyond = %v, want %v", got, tc.loss)
			}
			if got := coveredByDeath(tc.got, tc.expected); got != tc.covered {
				t.Fatalf("coveredByDeath = %v, want %v", got, tc.covered)
			}
		})
	}
}
