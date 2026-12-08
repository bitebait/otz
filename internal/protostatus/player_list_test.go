// SPDX-License-Identifier: GPL-3.0-or-later

package protostatus

import (
	"fmt"

	"github.com/bitebait/otz/internal/world"
)

func statusListPlayers(count int) []world.PlayerInfo {
	players := make([]world.PlayerInfo, count)
	for i := range players {
		players[i] = world.PlayerInfo{Name: fmt.Sprintf("Player %03d & café explorer", i), Vocation: 4, Level: uint32(100 + i)}
	}
	players[0].Ghost = true
	return players
}
