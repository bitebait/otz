// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

func TestAdmissionRefusedCounts(t *testing.T) {
	tests := []struct {
		label    string
		maxConns int
		perIP    int32
		hold     int
		wantPer  uint64
		wantMax  uint64
	}{
		{label: "fifth connection from one address", maxConns: 8, perIP: 4, hold: 4, wantPer: 1},
		{label: "above the process ceiling", maxConns: 2, perIP: 8, hold: 2, wantMax: 1},
	}
	for _, tc := range tests {
		t.Run(tc.label, func(t *testing.T) {
			m, addr := start(t, loopbackOpts(func(o *Options) {
				o.MaxConns = tc.maxConns
				o.MaxConnectionsPerIP = tc.perIP
			}), echo("e", nil))
			payload := frame([]byte("\x42a"), netmsg.SendFlags{Checksum: true})
			for range tc.hold {
				c := dial(t, addr)
				if _, err := c.Write(payload); err != nil {
					t.Fatal(err)
				}
				readFrame(t, c, netmsg.SendFlags{})
			}
			expectClosed(t, dial(t, addr))
			perIP, maxConns := m.AdmissionRefusals()
			if perIP != tc.wantPer || maxConns != tc.wantMax {
				t.Fatalf("per_ip=%d max_conns=%d, want %d and %d", perIP, maxConns, tc.wantPer, tc.wantMax)
			}
		})
	}
}

func TestAdmissionRefusedIgnoresShutdown(t *testing.T) {
	m := NewManager(Options{MaxConns: 1, MaxConnectionsPerIP: 1})
	held, peer := net.Pipe()
	t.Cleanup(func() {
		held.Close()
		peer.Close()
		m.Stop()
		m.Wait()
	})
	if m.reserveConnection(held, false) == nil {
		t.Fatal("reserve")
	}
	m.Stop()
	m.Wait()
	extra, extraPeer := net.Pipe()
	t.Cleanup(func() { extra.Close(); extraPeer.Close() })
	if m.reserveConnection(extra, false) != nil {
		t.Fatal("reserved after stop")
	}
	if m.createConnection(extra, &port{m: m}, time.Time{}, nil) != nil {
		t.Fatal("created after stop")
	}
	perIP, maxConns := m.AdmissionRefusals()
	if perIP != 0 || maxConns != 0 {
		t.Fatalf("per_ip=%d max_conns=%d, want 0 and 0", perIP, maxConns)
	}
}

func TestMaxConnsRefusalDoesNotAllocate(t *testing.T) {
	m := NewManager(Options{MaxConns: 1})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	held, peer := net.Pipe()
	t.Cleanup(func() { held.Close(); peer.Close() })
	if m.reserveConnection(held, false) == nil {
		t.Fatal("reserve")
	}
	extra, extraPeer := net.Pipe()
	t.Cleanup(func() { extra.Close(); extraPeer.Close() })
	var accepted bool
	allocs := testing.AllocsPerRun(100, func() {
		if m.reserveConnection(extra, false) != nil {
			accepted = true
		}
	})
	if accepted {
		t.Fatal("accepted past the ceiling")
	}
	if allocs != 0 {
		t.Fatalf("allocs/op = %g, want 0", allocs)
	}
	if _, maxConns := m.AdmissionRefusals(); maxConns != 101 {
		t.Fatalf("max_conns = %d, want 101", maxConns)
	}
}
