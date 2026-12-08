// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "math"

// HighscoreIntervalMS converts config minutes to scheduler milliseconds. Zero disables the timer.
func (c *Config) HighscoreIntervalMS() uint32 {
	ms := int64(max(0, c.Number(HighscoresUpdatetime))) * 60 * 1000
	return uint32(min(ms, math.MaxUint32))
}
