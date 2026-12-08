// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"sync"

	"github.com/bitebait/otz/internal/position"
)

// TileFlags is the set of properties attached to a map tile.
type TileFlags uint32

const (
	TILESTATE_NONE                      TileFlags = 0
	TILESTATE_PROTECTIONZONE            TileFlags = 1 << 0
	TILESTATE_TRASHED                   TileFlags = 1 << 1
	TILESTATE_OPTIONALZONE              TileFlags = 1 << 2
	TILESTATE_NOLOGOUT                  TileFlags = 1 << 3
	TILESTATE_HARDCOREZONE              TileFlags = 1 << 4
	TILESTATE_REFRESH                   TileFlags = 1 << 5
	TILESTATE_HOUSE                     TileFlags = 1 << 6
	TILESTATE_FLOORCHANGE               TileFlags = 1 << 7
	TILESTATE_FLOORCHANGE_DOWN          TileFlags = 1 << 8
	TILESTATE_FLOORCHANGE_NORTH         TileFlags = 1 << 9
	TILESTATE_FLOORCHANGE_SOUTH         TileFlags = 1 << 10
	TILESTATE_FLOORCHANGE_EAST          TileFlags = 1 << 11
	TILESTATE_FLOORCHANGE_WEST          TileFlags = 1 << 12
	TILESTATE_FLOORCHANGE_NORTH_EX      TileFlags = 1 << 13
	TILESTATE_FLOORCHANGE_SOUTH_EX      TileFlags = 1 << 14
	TILESTATE_FLOORCHANGE_EAST_EX       TileFlags = 1 << 15
	TILESTATE_FLOORCHANGE_WEST_EX       TileFlags = 1 << 16
	TILESTATE_TELEPORT                  TileFlags = 1 << 17
	TILESTATE_MAGICFIELD                TileFlags = 1 << 18
	TILESTATE_MAILBOX                   TileFlags = 1 << 19
	TILESTATE_TRASHHOLDER               TileFlags = 1 << 20
	TILESTATE_BED                       TileFlags = 1 << 21
	TILESTATE_DEPOT                     TileFlags = 1 << 22
	TILESTATE_BLOCKSOLID                TileFlags = 1 << 23
	TILESTATE_BLOCKPATH                 TileFlags = 1 << 24
	TILESTATE_IMMOVABLEBLOCKSOLID       TileFlags = 1 << 25
	TILESTATE_IMMOVABLEBLOCKPATH        TileFlags = 1 << 26
	TILESTATE_IMMOVABLENOFIELDBLOCKPATH TileFlags = 1 << 27
	TILESTATE_NOFIELDBLOCKPATH          TileFlags = 1 << 28
	TILESTATE_DYNAMIC_TILE              TileFlags = 1 << 29
)

const maxTileItems = 0xFFFF

type tileExt struct {
	house     *House
	creatures []*Creature
	inline    [1]*Creature
}

var tileExtPool = sync.Pool{New: func() any { return &tileExt{} }}

// Tile holds the ground, items, and creatures at one map position.
type Tile struct {
	ground *Item
	ext    *tileExt
	// Down items come first, newest first. Top items follow in increasing top order.
	items []*Item

	pos           position.Position
	downItemCount uint16
	flags         TileFlags
	thingCount    uint32
}

func newTile(pos position.Position, dynamic bool, house *House) *Tile {
	t := new(Tile)
	t.init(pos, dynamic, house)
	return t
}

func (t *Tile) init(pos position.Position, dynamic bool, house *House) {
	t.pos = pos
	if dynamic || house != nil {
		t.flags |= TILESTATE_DYNAMIC_TILE
	}
	if house != nil {
		t.ext = &tileExt{house: house}
		t.flags |= TILESTATE_HOUSE
	}
}

// Position returns the tile's map coordinates.
func (t *Tile) Position() position.Position { return t.pos }

// HasFlag reports whether all supplied tile flags are set.
func (t *Tile) HasFlag(f TileFlags) bool { return t.flags&f == f }

// SetFlag enables the supplied tile flags.
func (t *Tile) SetFlag(f TileFlags) { t.flags |= f }

// ResetFlag clears the supplied tile flags.
func (t *Tile) ResetFlag(f TileFlags) { t.flags &^= f }

// Flags returns all flags set on the tile.
func (t *Tile) Flags() TileFlags { return t.flags }

// IsDynamic reports whether the tile uses dynamic item storage.
func (t *Tile) IsDynamic() bool { return t.flags&TILESTATE_DYNAMIC_TILE != 0 }

// IsHouseTile reports whether the tile belongs to a house.
func (t *Tile) IsHouseTile() bool { return t.HasFlag(TILESTATE_HOUSE) }

// House returns the house that owns the tile, if any.
func (t *Tile) House() *House {
	if t.ext == nil {
		return nil
	}
	return t.ext.house
}

// Creatures returns the creatures occupying the tile. The slice is borrowed
// until the next creature change on the tile.
func (t *Tile) Creatures() []*Creature {
	if t.ext == nil {
		return nil
	}
	return t.ext.creatures
}

// Ground returns the tile's ground item.
func (t *Tile) Ground() *Item { return t.ground }

// Items returns the tile items above the ground.
func (t *Tile) Items() []*Item {
	if cap(t.items) == 0 {
		return nil
	}
	return t.items
}

// DownItems returns the lower stack of items on the tile.
func (t *Tile) DownItems() []*Item { return t.Items()[:t.downItemCount] }

// TopItems returns the upper stack of items on the tile.
func (t *Tile) TopItems() []*Item { return t.Items()[t.downItemCount:] }

// ThingCount returns the total number of items and creatures on the tile.
func (t *Tile) ThingCount() uint32 { return t.thingCount }

// InternalAddItem places an item directly on the tile without gameplay notifications.
func (t *Tile) InternalAddItem(item *Item) { t.addItem(item, false) }

func (t *Tile) hasItemList() bool { return t.IsDynamic() || t.items != nil }

func (t *Tile) addItem(item *Item, runtime bool) {
	ground := item.IsGroundTile()
	if ground {
		if t.ground != nil {
			return
		}
	} else if len(t.items) >= maxTileItems {
		return
	}
	if t.items == nil && (!runtime || !ground) {
		t.items = []*Item{}
	}
	item.setWorldParent(t, nil, nil)
	switch {
	case ground:
		t.ground = item
		t.thingCount++
	case item.IsAlwaysOnTop():
		order := item.Type().AlwaysOnTopOrder
		inserted := false
		for i := int(t.downItemCount); i < len(t.items); i++ {
			if other := t.items[i].Type().AlwaysOnTopOrder; other < order || (other == order && !runtime) {
				continue
			}
			t.items = append(t.items, nil)
			copy(t.items[i+1:], t.items[i:])
			t.items[i] = item
			t.thingCount++
			inserted = true
			break
		}
		if !inserted {
			t.items = append(t.items, item)
			t.thingCount++
		}
	default:
		t.items = append(t.items, nil)
		copy(t.items[1:], t.items)
		t.items[0] = item
		t.downItemCount++
		t.thingCount++
	}
	t.updateTileFlags(item)
	if house := t.House(); house != nil && item.tile == t {
		house.registerHouseItem(t, item, runtime)
	}
}

var floorChangeFlags = [...]TileFlags{
	TILESTATE_FLOORCHANGE_DOWN,
	TILESTATE_FLOORCHANGE_NORTH,
	TILESTATE_FLOORCHANGE_EAST,
	TILESTATE_FLOORCHANGE_SOUTH,
	TILESTATE_FLOORCHANGE_WEST,
	TILESTATE_FLOORCHANGE_NORTH_EX,
	TILESTATE_FLOORCHANGE_EAST_EX,
	TILESTATE_FLOORCHANGE_SOUTH_EX,
	TILESTATE_FLOORCHANGE_WEST_EX,
}

func (t *Tile) updateTileFlags(item *Item) {
	if !t.HasFlag(TILESTATE_FLOORCHANGE) {
		for i, bit := range floorChangeFlags {
			if item.FloorChange(i) {
				t.SetFlag(TILESTATE_FLOORCHANGE)
				t.SetFlag(bit)
			}
		}
	}
	if item.IsTeleport() {
		t.SetFlag(TILESTATE_TELEPORT)
	}
	if item.IsMagicField() {
		t.SetFlag(TILESTATE_MAGICFIELD)
	}
	if item.IsMailbox() {
		t.SetFlag(TILESTATE_MAILBOX)
	}
	if item.IsTrashHolder() {
		t.SetFlag(TILESTATE_TRASHHOLDER)
	}
	if item.IsBed() {
		t.SetFlag(TILESTATE_BED)
	}
	if item.IsDepot() {
		t.SetFlag(TILESTATE_DEPOT)
	}
	if item.HasProperty(BLOCKSOLID) {
		t.SetFlag(TILESTATE_BLOCKSOLID)
	}
	if item.HasProperty(IMMOVABLEBLOCKSOLID) {
		t.SetFlag(TILESTATE_IMMOVABLEBLOCKSOLID)
	}
	if item.HasProperty(BLOCKPATH) {
		t.SetFlag(TILESTATE_BLOCKPATH)
	}
	if item.HasProperty(NOFIELDBLOCKPATH) {
		t.SetFlag(TILESTATE_NOFIELDBLOCKPATH)
	}
	if item.HasProperty(IMMOVABLENOFIELDBLOCKPATH) {
		t.SetFlag(TILESTATE_IMMOVABLENOFIELDBLOCKPATH)
	}
}
