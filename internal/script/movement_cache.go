// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"slices"

	"github.com/bitebait/otz/internal/world"
)

func stepItemAt(tile *world.Tile, i int) *world.Item {
	if ground := tile.Ground(); ground != nil {
		if i == 0 {
			return ground
		}
		i--
	}
	top := tile.TopItems()
	if i < len(top) {
		return top[i]
	}
	i -= len(top) + len(tile.Creatures())
	if down := tile.DownItems(); i >= 0 && i < len(down) {
		return down[i]
	}
	return nil
}

func (m *MoveEvents) hasTileEvent(item *world.Item) bool {
	for _, t := range [...]MoveEventType{MoveEventStepIn, MoveEventStepOut, MoveEventAddTileItem, MoveEventRemoveTileItem} {
		if m.stepItemEvent(item, t) != nil {
			return true
		}
	}
	return false
}

type moveTileReplay struct {
	tile    *world.Tile
	parent  *moveTileReplay
	removed map[*world.Item]struct{}
}

func (m *MoveEvents) onAddTileItem(tile *world.Tile, item *world.Item) {
	if m.lastCacheTile != tile || slices.Contains(m.lastCacheItems, item) || !m.hasTileEvent(item) {
		return
	}
	m.lastCacheItems = append(m.lastCacheItems, item)
}

func (m *MoveEvents) onRemoveTileItem(tile *world.Tile, item *world.Item) {
	if m.lastCacheTile == tile {
		if i := slices.Index(m.lastCacheItems, item); i >= 0 {
			m.lastCacheItems = slices.Delete(m.lastCacheItems, i, i+1)
		}
	}
}

func (m *MoveEvents) scanTile(tile *world.Tile, t MoveEventType, skip *world.Item, fire func(e *MoveEvent, tileItem *world.Item, key AuditSelector)) {
	m.lastCacheTile, m.lastCacheItems = tile, nil
	for i := 0; i < int(tile.ThingCount()); i++ {
		tileItem := stepItemAt(tile, i)
		if tileItem != nil && m.hasTileEvent(tileItem) {
			m.lastCacheItems = append(m.lastCacheItems, tileItem)
		}
	}
	m.replayCache(t, skip, fire)
}

func (m *MoveEvents) replayCache(t MoveEventType, skip *world.Item, fire func(e *MoveEvent, tileItem *world.Item, key AuditSelector)) {
	if len(m.lastCacheItems) == 0 {
		return
	}
	var items [8]*world.Item
	snapshot := append(items[:0], m.lastCacheItems...)
	replay := moveTileReplay{tile: m.lastCacheTile, parent: m.activeReplay}
	m.activeReplay = &replay
	defer func() { m.activeReplay = replay.parent }()
	for _, item := range snapshot {
		if _, removed := replay.removed[item]; removed || item == skip {
			continue
		}
		if e, key := m.findStepItemEvent(item, t); e != nil {
			fire(e, item, key)
		}
	}
}
