// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"math"

	lua "github.com/yuin/gopher-lua"
)

const defaultAccountManagerWindowSeconds = 3600

// WorldShield holds account creation limits, invitation throttling, and text filtering settings.
type WorldShield struct {
	AccountManagerMaxAccountsPerIP int32
	AccountManagerWindowSeconds    int32
	InviteExhaustMs                int32
	ReservedNamePatterns           string
	AntiAdvertisingNormalize       bool
}

// WorldShield returns the game-side protection settings, using the default account window for a nil snapshot.
func (c *Config) WorldShield() WorldShield {
	if c == nil {
		return WorldShield{AccountManagerWindowSeconds: defaultAccountManagerWindowSeconds}
	}
	return c.worldShield
}

func readWorldShield(g *globalReader) (WorldShield, error) {
	s := WorldShield{AccountManagerWindowSeconds: defaultAccountManagerWindowSeconds}
	for _, limit := range []struct {
		name string
		dest *int32
		min  float64
	}{
		{"accountManagerMaxAccountsPerIP", &s.AccountManagerMaxAccountsPerIP, 0},
		{"accountManagerWindowSeconds", &s.AccountManagerWindowSeconds, 1},
		{"inviteExhaustMs", &s.InviteExhaustMs, 0},
	} {
		if value := g.get(limit.name); value != lua.LNil {
			n, ok := value.(lua.LNumber)
			f := float64(n)
			if !ok || !(f >= limit.min && f <= math.MaxInt32 && math.Trunc(f) == f) {
				return s, fmt.Errorf("%s: expected a Lua integer from %.0f to %d", limit.name, limit.min, math.MaxInt32)
			}
			*limit.dest = int32(n)
		}
	}
	if value := g.get("reservedNamePatterns"); value != lua.LNil {
		patterns, ok := value.(lua.LString)
		if !ok {
			return s, fmt.Errorf("reservedNamePatterns: expected a Lua string")
		}
		s.ReservedNamePatterns = string(patterns)
	}
	if value := g.get("antiAdvertisingNormalize"); value != lua.LNil {
		normalize, ok := value.(lua.LBool)
		if !ok {
			return s, fmt.Errorf("antiAdvertisingNormalize: expected a Lua boolean")
		}
		s.AntiAdvertisingNormalize = bool(normalize)
	}
	return s, nil
}
