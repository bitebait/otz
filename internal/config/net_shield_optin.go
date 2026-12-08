// SPDX-License-Identifier: GPL-3.0-or-later

package config

// NetworkShieldOptIn carries compatibility-sensitive protections that are disabled by default.
type NetworkShieldOptIn struct {
	LoginBlockSameProtocol bool
	EnforceOutfitColorMax  bool
}

// NetworkShieldOptIn returns the enabled login and outfit validation protections.
func (c *Config) NetworkShieldOptIn() NetworkShieldOptIn { return c.shieldOptIn }

func readNetworkShieldOptIn(g *globalReader) NetworkShieldOptIn {
	return NetworkShieldOptIn{
		LoginBlockSameProtocol: g.boolean("loginBlockSameProtocol", false),
		EnforceOutfitColorMax:  g.boolean("enforceOutfitColorMax", false),
	}
}
