// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strings"

	"github.com/bitebait/otz/internal/config"
)

const reservedCharacterName = "That name is reserved, please choose another name."

func (g *Game) isReservedName(name string) bool {
	patterns := g.cfg().WorldShield().ReservedNamePatterns
	if patterns == "" {
		return false
	}
	name = config.NormalizeForFilter(name)
	for pattern := range strings.SplitSeq(patterns, ",") {
		if token := config.NormalizeForFilter(pattern); token != "" && strings.Contains(name, token) {
			return true
		}
	}
	return false
}
