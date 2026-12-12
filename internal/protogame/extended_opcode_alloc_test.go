//go:build !race

// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func TestExtendedOpcodeDiscardAllocatesNothing(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	oversized := &Session{d: &Deps{Now: func() time.Time { return now }}}
	msg := netmsg.NewNetworkMessage()
	n := netmsg.MaxStringSize + 1
	body := msg.BodyBuffer()
	body[0] = 9
	body[1] = byte(n)
	body[2] = byte(n >> 8)
	allocs := testing.AllocsPerRun(100, func() {
		msg.SetReceived(3 + n)
		oversized.parseExtendedOpcode(nil, msg, 5)
	})
	if allocs != 0 {
		t.Fatalf("oversized frame allocations = %v", allocs)
	}

	limited := &Session{d: oversized.d}
	for i := 0; i < extendedOpcodeBurst; i++ {
		if !limited.admitExtendedOpcode(now) {
			t.Fatalf("prime admission %d", i)
		}
	}
	small := netmsg.NewNetworkMessage()
	raw := small.BodyBuffer()
	raw[0] = 1
	raw[1] = 0
	raw[2] = 0
	allocs = testing.AllocsPerRun(100, func() {
		small.SetReceived(3)
		limited.parseExtendedOpcode(nil, small, 5)
	})
	if allocs != 0 {
		t.Fatalf("rate-limited frame allocations = %v", allocs)
	}
}
