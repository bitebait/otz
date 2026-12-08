// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

type itemExt struct {
	contents           []*Item
	contentsPrefix     []*Item
	depotOwner         *Player
	owner              *Player
	container          *Item
	doorHouse          *House
	doorAccess         *accessList
	bedHouse           *House
	raid               *raidRun
	totalWeight        float64
	createTime         int64
	decayRefs          int
	trashEffect        enums.MagicEffect
	containerLimit     uint32
	serializationCount uint32
	depotLimit         uint32
	sleeper            uint32
	dest               position.Position
}

func (e *itemExt) prependContent(child *Item) {
	// Reserve space before the logical slice so repeated prepends reuse its backing array.
	prefix := len(e.contentsPrefix)
	contiguous := prefix > 0 && len(e.contents) > 0 &&
		cap(e.contentsPrefix)-prefix >= len(e.contents) &&
		&e.contentsPrefix[:prefix+1][prefix] == &e.contents[0]
	if !contiguous {
		spare := max(1, len(e.contents))
		buf := make([]*Item, spare+len(e.contents))
		copy(buf[spare:], e.contents)
		e.contentsPrefix = buf[:spare]
	}
	head := len(e.contentsPrefix) - 1
	e.contents = e.contentsPrefix[head : head+1+len(e.contents)]
	e.contents[0] = child
	e.contentsPrefix = e.contentsPrefix[:head]
}

type itemFlags uint8

const (
	itemLoadedFromMap itemFlags = 1 << iota
	itemVirtual
	itemCannotTransform
)

func (it *Item) ensureExt() *itemExt {
	if it.ext == nil {
		it.ext = &itemExt{}
	}
	return it.ext
}

func (it *Item) setFlag(flag itemFlags, on bool) {
	if on {
		it.flags |= flag
	} else {
		it.flags &^= flag
	}
}

func (it *Item) isVirtual() bool { return it.flags&itemVirtual != 0 }

func (it *Item) parentContainer() *Item {
	if it.ext == nil {
		return nil
	}
	return it.ext.container
}

func (it *Item) parentPlayer() *Player {
	if it.ext == nil {
		return nil
	}
	return it.ext.owner
}

func (it *Item) doorHouse() *House {
	if it.ext == nil {
		return nil
	}
	return it.ext.doorHouse
}

func (it *Item) doorAccess() *accessList {
	if it.ext == nil {
		return nil
	}
	return it.ext.doorAccess
}

func (it *Item) bedHouse() *House {
	if it.ext == nil {
		return nil
	}
	return it.ext.bedHouse
}

func (it *Item) raidRun() *raidRun {
	if it.ext == nil {
		return nil
	}
	return it.ext.raid
}

func (it *Item) trashEffect() enums.MagicEffect {
	if it.ext == nil {
		return 0
	}
	return it.ext.trashEffect
}

func (it *Item) setWorldParent(tile *Tile, container *Item, owner *Player) {
	it.setParent(tile, container, owner)
	it.setFlag(itemVirtual, false)
}

func (it *Item) setParent(tile *Tile, container *Item, owner *Player) {
	it.tile = tile
	if container != nil || owner != nil {
		it.ensureExt()
	}
	if it.ext != nil {
		it.ext.container, it.ext.owner = container, owner
	}
}

func (it *Item) clearParentContainer() {
	if it.ext != nil {
		it.ext.container = nil
	}
}

func (it *Item) setParentPlayer(owner *Player) {
	if owner != nil {
		it.ensureExt()
	}
	if it.ext != nil {
		it.ext.owner = owner
	}
}
