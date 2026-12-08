// SPDX-License-Identifier: GPL-3.0-or-later

package world

// GetThing looks up an item or creature by stack index.
func (t *Tile) GetThing(index uint32) (*Item, *Creature) {
	if t.ground != nil {
		if index == 0 {
			return t.ground, nil
		}
		index--
	}
	top := t.TopItems()
	if int(index) < len(top) {
		return top[index], nil
	}
	index -= uint32(len(top))
	if int(index) < len(t.Creatures()) {
		return nil, t.Creatures()[index]
	}
	index -= uint32(len(t.Creatures()))
	if down := t.DownItems(); int(index) < len(down) {
		return down[index], nil
	}
	return nil, nil
}

// TopCreature returns the top creature in the tile stack.
func (t *Tile) TopCreature() *Creature {
	if len(t.Creatures()) > 0 {
		return t.Creatures()[0]
	}
	return nil
}

// TopDownItem returns the first item in the lower tile item stack.
func (t *Tile) TopDownItem() *Item {
	if down := t.DownItems(); len(down) > 0 {
		return down[0]
	}
	return nil
}

// TopTopItem returns the highest item in the upper tile item stack.
func (t *Tile) TopTopItem() *Item {
	if top := t.TopItems(); len(top) > 0 {
		return top[len(top)-1]
	}
	return nil
}

// FieldItem returns the magic field item present on the tile.
func (t *Tile) FieldItem() *Item {
	if !t.HasFlag(TILESTATE_MAGICFIELD) {
		return nil
	}
	if t.ground != nil && t.ground.IsMagicField() {
		return t.ground
	}
	for i := len(t.items) - 1; i >= 0; i-- {
		if t.items[i].IsMagicField() {
			return t.items[i]
		}
	}
	return nil
}
