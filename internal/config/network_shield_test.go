// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestNetworkShieldDefaultsAndReload(t *testing.T) {
	const off = `maxPacketsPerSecond=0; maxConnectionsPerIP=0; maxConnections=0;
		firstPacketTimeoutMs=0; readTimeoutMs=0; writeTimeoutMs=0;
		proxyProtocol=false; proxyTrustedCIDRs=""`
	for _, body := range []string{"", off} {
		c, err := Load(writeCfg(t, body))
		if err != nil {
			t.Fatal(err)
		}
		if got := c.NetworkShield(); !reflect.DeepEqual(got, NetworkShield{}) {
			t.Fatalf("shield = %+v", got)
		}
	}
	path := writeCfg(t, `maxPacketsPerSecond=2147483647; maxConnectionsPerIP=10; maxConnections=512;
		firstPacketTimeoutMs=5000; readTimeoutMs=30000; writeTimeoutMs=2147483647;
		proxyProtocol=true; proxyTrustedCIDRs=" 192.0.2.51/24 , ::ffff:127.0.0.1/128 "`)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := NetworkShield{
		MaxPacketsPerSecond:  2147483647,
		MaxConnectionsPerIP:  10,
		MaxConnections:       512,
		FirstPacketTimeoutMs: 5000,
		ReadTimeoutMs:        30000,
		WriteTimeoutMs:       2147483647,
		ProxyProtocol:        true,
		ProxyTrustedCIDRs: []netip.Prefix{
			netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("127.0.0.1/32"),
		},
	}
	got := c.NetworkShield()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shield = %+v, want %+v", got, want)
	}
	got.ProxyTrustedCIDRs[0] = netip.Prefix{}
	if err := os.WriteFile(path, []byte(off), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := c.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.NetworkShield(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reloaded shield = %+v, want %+v", got, want)
	}
}

func TestNetworkShieldRejectsInvalidStartupValues(t *testing.T) {
	for _, tc := range []struct{ key, value, detail string }{
		{"maxPacketsPerSecond", "-1", ""},
		{"maxPacketsPerSecond", "0/0", ""},
		{"maxConnectionsPerIP", "1.5", ""},
		{"maxConnectionsPerIP", "2147483648", ""},
		{"maxConnectionsPerIP", `"3"`, ""},
		{"maxConnections", "-1", ""},
		{"firstPacketTimeoutMs", "1.5", ""},
		{"readTimeoutMs", "2147483648", ""},
		{"writeTimeoutMs", `"10000"`, ""},
		{"proxyProtocol", `"true"`, ""},
		{"proxyTrustedCIDRs", "false", ""},
		{"proxyTrustedCIDRs", `"127.0.0.1/32,"`, ""},
		{"proxyTrustedCIDRs", `"127.0.0.1"`, ""},
		{"proxyProtocol", "true", "proxyTrustedCIDRs"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			_, err := Load(writeCfg(t, tc.key+"="+tc.value))
			var e *LoadError
			key := tc.key
			if tc.detail != "" {
				key = tc.detail
			}
			if !errors.As(err, &e) || !strings.Contains(e.Detail(), key) {
				t.Fatalf("error = %v, want detail identifying %s", err, key)
			}
		})
	}
}
