// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"

	"github.com/yuin/gopher-lua"
)

// NetworkShield holds connection quotas, timeouts, and trusted proxy ranges.
type NetworkShield struct {
	MaxPacketsPerSecond  int32
	MaxConnectionsPerIP  int32
	MaxConnections       int32
	FirstPacketTimeoutMs int32
	ReadTimeoutMs        int32
	WriteTimeoutMs       int32
	ProxyProtocol        bool
	ProxyTrustedCIDRs    []netip.Prefix
}

// NetworkShield returns the connection policy with a private copy of its trusted proxy ranges.
func (c *Config) NetworkShield() NetworkShield {
	s := c.shield
	s.ProxyTrustedCIDRs = slices.Clone(s.ProxyTrustedCIDRs)
	return s
}

func readNetworkShield(g *globalReader) (NetworkShield, error) {
	var s NetworkShield
	for _, limit := range []struct {
		name string
		dest *int32
	}{
		{"maxPacketsPerSecond", &s.MaxPacketsPerSecond},
		{"maxConnectionsPerIP", &s.MaxConnectionsPerIP},
		{"maxConnections", &s.MaxConnections},
		{"firstPacketTimeoutMs", &s.FirstPacketTimeoutMs},
		{"readTimeoutMs", &s.ReadTimeoutMs},
		{"writeTimeoutMs", &s.WriteTimeoutMs},
	} {
		if value := g.get(limit.name); value != lua.LNil {
			n, ok := value.(lua.LNumber)
			f := float64(n)
			if !ok || f < 0 || f > math.MaxInt32 || math.Trunc(f) != f {
				return s, fmt.Errorf("%s: expected a Lua integer from 0 to %d", limit.name, math.MaxInt32)
			}
			*limit.dest = int32(n)
		}
	}
	if value := g.get("proxyProtocol"); value != lua.LNil {
		b, ok := value.(lua.LBool)
		if !ok {
			return s, fmt.Errorf("proxyProtocol: expected a Lua boolean")
		}
		s.ProxyProtocol = bool(b)
	}
	if value := g.get("proxyTrustedCIDRs"); value != lua.LNil {
		raw, ok := value.(lua.LString)
		if !ok {
			return s, fmt.Errorf("proxyTrustedCIDRs: expected a Lua string")
		}
		if list := strings.TrimSpace(string(raw)); list != "" {
			for _, field := range strings.Split(list, ",") {
				p, err := netip.ParsePrefix(strings.TrimSpace(field))
				if err != nil {
					return s, fmt.Errorf("proxyTrustedCIDRs: %w", err)
				}
				if p.Addr().Is4In6() && p.Bits() >= 96 {
					p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
				}
				s.ProxyTrustedCIDRs = append(s.ProxyTrustedCIDRs, p.Masked())
			}
		}
	}
	if s.ProxyProtocol && len(s.ProxyTrustedCIDRs) == 0 {
		return s, fmt.Errorf("proxyTrustedCIDRs: at least one prefix is required with proxyProtocol enabled")
	}
	return s, nil
}
