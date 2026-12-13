// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func TestIPListLocalAddressLine(t *testing.T) {
	const global = "> Global IP address: 127.0.0.1\n"
	a := netip.MustParseAddr("192.0.2.10")
	b := netip.MustParseAddr("198.51.100.20")
	okHost := func() (string, error) { return "fixture-host", nil }
	for _, tc := range []struct {
		name          string
		bindGlobal    bool
		hostname      func() (string, error)
		addrs         []netip.Addr
		want          string
		wantHostCalls int
		wantAddrCalls int
	}{
		{"two addresses", false, okHost, []netip.Addr{a, b}, global + "> Local IP address(es): 192.0.2.10, 198.51.100.20\n", 1, 1},
		{"one address", false, okHost, []netip.Addr{a}, global + "> Local IP address(es): 192.0.2.10\n", 1, 1},
		{"no addresses", false, okHost, nil, global, 1, 1},
		{"hostname error", false, func() (string, error) { return "", errors.New("no host") }, []netip.Addr{a}, global, 1, 0},
		{"bind only global", true, okHost, []netip.Addr{a}, global, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.lua")
			text := "bindOnlyGlobalAddress = false\n"
			if tc.bindGlobal {
				text = "bindOnlyGlobalAddress = true\n"
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadWith(path, config.Overrides{})
			if err != nil {
				t.Fatal(err)
			}
			var hostCalls, addrCalls int
			opts := Options{
				hostname: func() (string, error) {
					hostCalls++
					return tc.hostname()
				},
				hostAddrs: func(string) []netip.Addr {
					addrCalls++
					return tc.addrs
				},
			}
			var out strings.Builder
			s := &Server{Config: cfg, opts: opts, out: newConsole(&out)}
			if _, err := s.ipList(); err != nil {
				t.Fatal(err)
			}
			if out.String() != tc.want {
				t.Fatalf("console = %q, want %q", out.String(), tc.want)
			}
			if hostCalls != tc.wantHostCalls || addrCalls != tc.wantAddrCalls {
				t.Fatalf("calls hostname=%d hostAddrs=%d, want %d and %d",
					hostCalls, addrCalls, tc.wantHostCalls, tc.wantAddrCalls)
			}
		})
	}
}
