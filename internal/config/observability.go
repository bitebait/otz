// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"math"
	"net/netip"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const (
	slowScriptThresholdKey = "slowScriptThresholdMs"
	slowTickThresholdKey   = "slowTickThresholdMs"
	metricsListenKey       = "metricsListen"
	enablePprofKey         = "enablePprof"
)

// Observability contains startup-only settings. Its zero value disables all features.
type Observability struct {
	SlowScriptThreshold time.Duration
	SlowTickThreshold   time.Duration
	MetricsListen       netip.AddrPort
	EnablePprof         bool
}

// Observability returns the configured diagnostic settings.
func (c *Config) Observability() Observability { return c.obs }

func readObservability(g *globalReader) (Observability, error) {
	var obs Observability
	var err error
	if obs.SlowScriptThreshold, err = readSlowThreshold(g, slowScriptThresholdKey); err != nil {
		return Observability{}, err
	}
	if obs.SlowTickThreshold, err = readSlowThreshold(g, slowTickThresholdKey); err != nil {
		return Observability{}, err
	}
	if value := g.get(metricsListenKey); value != lua.LNil {
		listen, ok := value.(lua.LString)
		if !ok {
			return Observability{}, fmt.Errorf("%s: expected a string", metricsListenKey)
		}
		if listen != "" {
			addr, err := netip.ParseAddrPort(string(listen))
			ip := addr.Addr().Unmap()
			if err != nil || addr.Port() == 0 || ip.IsUnspecified() || ip.IsMulticast() {
				return Observability{}, fmt.Errorf("%s: expected a specific unicast IP and a port from 1 to 65535", metricsListenKey)
			}
			obs.MetricsListen = addr
		}
	}
	if value := g.get(enablePprofKey); value != lua.LNil {
		enabled, ok := value.(lua.LBool)
		if !ok {
			return Observability{}, fmt.Errorf("%s: expected a boolean", enablePprofKey)
		}
		obs.EnablePprof = bool(enabled)
	}
	return obs, nil
}

func readSlowThreshold(g *globalReader, key string) (time.Duration, error) {
	value := g.get(key)
	if value == lua.LNil {
		return 0, nil
	}
	number, ok := value.(lua.LNumber)
	ms := float64(number)
	if !ok || ms < 0 || ms > math.MaxInt32 || math.Trunc(ms) != ms {
		return 0, fmt.Errorf("%s: expected an integer from 0 to %d milliseconds", key, math.MaxInt32)
	}
	return time.Duration(ms) * time.Millisecond, nil
}
