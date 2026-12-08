// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"maps"
	"reflect"
	"slices"

	"github.com/bitebait/otz/internal/tools"
)

// ParseModItem publishes a complete snapshot after applying the mod node and any reciprocal transforms.
func (c *Catalog) ParseModItem(node *tools.XMLNode, id uint32) []Warning {
	c.modMu.Lock()
	defer c.modMu.Unlock()

	if c.scratch == nil {
		c.scratch = newItemType()
	}
	old := c.state()
	work := &catalogState{types: slices.Clone(old.types), gap: old.gap, money: maps.Clone(old.money)}
	if work.money == nil {
		work.money = map[int32]int32{}
	}
	l := &loader{c: c, st: work, opt: Options{RandomizeTiles: c.randomizeTiles}, scratch: c.scratch, cow: map[int32]*ItemType{}}
	l.parseItemNode(node, id)

	changed := !maps.Equal(work.money, old.money)
	for pos, published := range l.cow {
		if published != nil && reflect.DeepEqual(*work.types[pos], *published) {
			work.types[pos] = published
			continue
		}
		changed = true
	}
	if l.gapCopy != nil && !reflect.DeepEqual(*l.gapCopy, *old.gap) {
		for pos, item := range work.types {
			if item == old.gap {
				work.types[pos] = l.gapCopy
			}
		}
		work.gap = l.gapCopy
		changed = true
	}
	if changed {
		work.index()
		c.cur.Store(work)
	}
	return l.warnings
}
