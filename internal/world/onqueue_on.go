// SPDX-License-Identifier: GPL-3.0-or-later

//go:build tfsassert

package world

func (g *Game) assertOnQueue(where string) {
	if g.queue != nil && !g.queue.OnQueue() {
		panic("world: " + where + " called outside the game queue")
	}
}
