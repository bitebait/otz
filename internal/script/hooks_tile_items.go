// SPDX-License-Identifier: GPL-3.0-or-later

package script

import "github.com/bitebait/otz/internal/world"

var _ world.TileItemObserver = (*Hooks)(nil)

// Keep the movement cache in sync with items added to or removed from its tile.
func (h *Hooks) OnTileItemAdded(tile *world.Tile, it *world.Item) {
	if h.m.MoveEvents != nil {
		h.m.MoveEvents.onAddTileItem(tile, it)
	}
}

// OnTileItemRemoved removes the item from the movement event cache for its tile.
func (h *Hooks) OnTileItemRemoved(tile *world.Tile, it *world.Item) {
	if h.m.MoveEvents != nil {
		h.m.MoveEvents.onRemoveTileItem(tile, it)
	}
}
