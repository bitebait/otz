// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"runtime"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
)

func TestRSAFailure_ClosesAsInvalidAndSuppressesRepeats(t *testing.T) {
	e := newEnv(t, newStore(), nil)
	cases := []struct {
		name    string
		frame   []byte
		repeats int
	}{
		{name: "checksum login", frame: badRSAFrame(0x01, true), repeats: 4},
		{name: "old login", frame: badRSAFrame(0x01, false), repeats: 1},
		{name: "old game", frame: badRSAFrame(0x0A, false), repeats: 1},
		{name: "nonzero first byte", frame: nonzeroFirstByteFrame(), repeats: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for range tc.repeats {
				if got := dialSend(t, e, tc.frame); len(got) != 0 {
					t.Fatalf("replied %x", got)
				}
			}
		})
	}
	// The close total is stored before the connection leaves the manager.
	// Sample it only after every tracked connection has finished, so a close
	// still in flight is not missed. The deadline is only a hang guard.
	waitTrackedConnections(t, e.m.Conns)

	log := e.logs.String()
	if strings.Count(log, "Not valid packet size (IP: 127.0.0.1)") != 1 {
		t.Fatalf("size warnings = %d\n%s", strings.Count(log, "Not valid packet size (IP: 127.0.0.1)"), log)
	}
	if strings.Count(log, "First byte != 0 (IP: 127.0.0.1)") != 1 {
		t.Fatalf("first-byte warnings = %d\n%s", strings.Count(log, "First byte != 0 (IP: 127.0.0.1)"), log)
	}
	if got := e.m.CloseCount("login", "decode_invalid"); got != 6 {
		t.Fatalf("login decode_invalid = %d", got)
	}
	if got := e.m.CloseCount("game", "decode_invalid"); got != 1 {
		t.Fatalf("game decode_invalid = %d", got)
	}
	if got := e.m.CloseCount("login", "requested") + e.m.CloseCount("game", "requested"); got != 0 {
		t.Fatalf("generic close replaced the invalid-packet reason: %d", got)
	}
}

func waitTrackedConnections(t *testing.T, conns func() int) {
	t.Helper()
	deadline := testWaitDeadline(t)
	for conns() != 0 {
		select {
		case <-deadline:
			return
		default:
			runtime.Gosched()
		}
	}
}

func nonzeroFirstByteFrame() []byte {
	plain := make([]byte, netmsg.RSABlockSize)
	plain[0] = 1
	netmsg.DefaultRSA().EncryptPublic(plain)
	body := cat([]byte{0x01, 0x02, 0x00}, u16(860), make([]byte, 12), plain)
	body = cat(u32(netmsg.AdlerChecksum(body)), body)
	return cat(u16(uint16(len(body))), body)
}

func badRSAFrame(proto byte, adler bool) []byte {
	body := cat([]byte{proto, 0x02, 0x00}, u16(860), make([]byte, 12), make([]byte, netmsg.RSABlockSize-1))
	if adler {
		body = cat(u32(netmsg.AdlerChecksum(body)), body)
	}
	return cat(u16(uint16(len(body))), body)
}
