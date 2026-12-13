// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "math"

// GameplayOptIn contains optional gameplay rules.
type GameplayOptIn struct{ AntiPushDelay int32 }

// GameplayOptIn returns the reloadable gameplay settings.
func (c *Config) GameplayOptIn() GameplayOptIn { return c.gameplayOptIn }

func readGameplayOptIn(g *globalReader) (GameplayOptIn, error) {
	delay, err := strictGlobalInteger(g, "antiPushDelay", 0, 0, math.MaxInt32)
	return GameplayOptIn{AntiPushDelay: int32(delay)}, err
}
