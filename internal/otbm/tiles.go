// SPDX-License-Identifier: GPL-3.0-or-later

package otbm

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/position"
)

type tileState struct {
	l          *loader
	pos        position.Position
	house      bool
	exists     bool
	hasGround  bool
	ground     ItemData
	list       []ItemData
	tileflags  uint32
	houseID    uint32
	nodeOffset int
}

func (l *loader) posText(p position.Position) string {
	return fmt.Sprintf("[x:%d, y:%d, z:%d]", p.X, p.Y, p.Z)
}

func (l *loader) tileArea(n otb.Node) error {
	ps := n.PropStream()
	c, ok := ps.Bytes(5)
	if !ok {
		return l.fail(n.Offset(), "Invalid map node.")
	}
	baseX, baseY, baseZ := le16(c[0:]), le16(c[2:]), uint16(c[4])

	it := &l.areaChildren
	it.Reset(n)
	for {
		t, ok, err := it.Next()
		if err != nil {
			return l.wrap(n.Offset(), "Could not read node data.", err)
		}
		if !ok {
			return nil
		}
		if t.Type() != NodeTile && t.Type() != NodeHouseTile {
			return l.fail(t.Offset(), "Unknown tile node.")
		}
		if err := l.tile(t, baseX, baseY, baseZ); err != nil {
			return err
		}
	}
}

func (l *loader) tile(t otb.Node, baseX, baseY, baseZ uint16) error {
	ps := t.PropStream()
	c, ok := ps.Bytes(2)
	if !ok {
		return l.fail(t.Offset(), "Could not read tile position.")
	}
	pos := position.Position{X: baseX + uint16(c[0]), Y: baseY + uint16(c[1]), Z: baseZ}
	st := &tileState{l: l, pos: pos, nodeOffset: t.Offset(), list: l.scratch[:0]}

	if t.Type() == NodeHouseTile {
		id, ok := ps.Long()
		if !ok {
			return l.fail(t.Offset(), l.posText(pos)+" Could not read house id.")
		}
		st.house, st.exists, st.houseID = true, true, id
	}

	for {
		attr, ok := ps.Byte()
		if !ok {
			break
		}
		switch attr {
		case AttrTileFlags:
			flags, ok := ps.Long()
			if !ok {
				return l.fail(t.Offset(), l.posText(pos)+" Failed to read tile flags.")
			}
			switch {
			case flags&TileStateProtectionZone == TileStateProtectionZone:
				st.tileflags |= TileStateProtectionZone
			case flags&TileStateOptionalZone == TileStateOptionalZone:
				st.tileflags |= TileStateOptionalZone
			case flags&TileStateHardcoreZone == TileStateHardcoreZone:
				st.tileflags |= TileStateHardcoreZone
			}
			if flags&TileStateNoLogout == TileStateNoLogout {
				st.tileflags |= TileStateNoLogout
			}
			if flags&TileStateRefresh == TileStateRefresh {
				if st.house {
					l.warn("%s House tile flagged as refreshing!", l.posText(pos))
				}
				st.tileflags |= TileStateRefresh
			}
		case AttrItem:
			id, ok := ps.Short()
			if !ok {
				return l.fail(t.Offset(), l.posText(pos)+" Failed to create item.")
			}
			if l.structureOnly {
				continue
			}
			item, created := l.resolveItem(id)
			if !created {
				return l.fail(t.Offset(), l.posText(pos)+" Failed to create item.")
			}
			st.place(ItemData{ID: item.ID, LegacyRemap: item.LegacyRemap}, "at position %d/%d/%d")
		default:
			return l.fail(t.Offset(), l.posText(pos)+" Unknown tile attribute.")
		}
	}

	children := &l.tileChildren
	children.Reset(t)
	for {
		n, ok, err := children.Next()
		if err != nil {
			return l.wrap(t.Offset(), l.posText(pos)+" Unknown node type.", err)
		}
		if !ok {
			break
		}
		if n.Type() != NodeItem {
			l.warn("%s Unknown node type.", l.posText(pos))
			continue
		}
		item, topID, err := l.itemNode(n, 1)
		if err != nil {
			if mapErr, ok := err.(*MapError); ok {
				return mapErr
			}
			if topID == 0 {
				return l.fail(n.Offset(), l.posText(pos)+" Failed to create item.")
			}
			return l.failf(n.Offset(), "%s Failed to load item %d.", l.posText(pos), topID)
		}
		if l.structureOnly {
			continue
		}

		if len(item.Props) != 0 || len(item.Children) != 0 {
			if validator, ok := l.sink.(interface{ ValidateItem(*ItemData) bool }); ok {
				validated := item
				if !validator.ValidateItem(&validated) {
					return l.failf(n.Offset(), "%s Failed to load item %d.", l.posText(pos), topID)
				}
				item = validated
			}
		}
		st.place(item, "pos %d/%d/%d")
	}

	if !st.exists && st.hasGround {
		st.list = append(st.list, st.ground)
	}
	l.scratch = st.list[:0]

	if err := l.sink.Tile(pos, st.tileflags, st.house, st.houseID, st.list); err != nil {
		var ie *ItemError
		if errors.As(err, &ie) {
			return &MapError{Path: l.path, Offset: t.Offset(), Msg: fmt.Sprintf("%s Failed to load item %d.", l.posText(pos), ie.ID), Err: err}
		}
		if st.house {
			return &MapError{Path: l.path, Offset: t.Offset(), Msg: fmt.Sprintf("%s Could not create house id: %d", l.posText(pos), st.houseID), Err: err}
		}
		return &MapError{Path: l.path, Offset: t.Offset(), Msg: l.posText(pos) + " " + err.Error(), Err: err}
	}
	return nil
}

func (l *loader) resolveItem(id uint16) (items.ItemCreation, bool) {
	return l.cat.ResolveItemCreation(l.cat.Randomized(id))
}

func (st *tileState) place(item ItemData, where string) {
	it := st.l.cat.Get(int32(item.ID))
	switch {
	case st.house && it.Moveable:
		p := st.pos
		if where == "at position %d/%d/%d" {
			st.l.warn("[Warning - IOMap::loadMap] Movable item in house: %d, item type: %d, at position %d/%d/%d", st.houseID, item.ID, p.X, p.Y, p.Z)
		} else {
			st.l.warn("[Warning - IOMap::loadMap] Movable item in house: %d, item type: %d, pos %d/%d/%d", st.houseID, item.ID, p.X, p.Y, p.Z)
		}
	case st.exists:
		st.list = append(st.list, item)
	case it.IsGroundTile():
		st.ground, st.hasGround = item, true // A new pending ground replaces the previous one.
	default:
		st.exists = true
		if st.hasGround {
			st.list = append(st.list, st.ground)
			st.hasGround = false
		}
		st.list = append(st.list, item)
	}
}

const maxItemDepth = 256

func (l *loader) itemNode(n otb.Node, depth int) (ItemData, uint16, error) {
	if depth > maxItemDepth {
		return ItemData{}, 0, l.failf(n.Offset(), "Item nesting exceeds %d levels.", maxItemDepth)
	}
	ps := n.PropStream()
	id, ok := ps.Short()
	if !ok {
		return ItemData{}, 0, errors.New("no item id")
	}
	if l.structureOnly {
		return ItemData{}, id, nil
	}
	item, created := l.resolveItem(id)
	if !created {
		return ItemData{}, 0, errors.New("cannot create item")
	}
	props := ps.Rest()
	if l.prepared && len(props) > 0 {
		props = bytes.Clone(props)
	}
	d := ItemData{ID: item.ID, LegacyRemap: item.LegacyRemap, Props: props}
	if item.Container {
		ch := n.Children()
		for {
			c, ok, err := ch.Next()
			if err != nil {
				return ItemData{}, item.ID, err
			}
			if !ok {
				break
			}
			if c.Type() != NodeItem {
				return ItemData{}, item.ID, errors.New("unexpected node in container")
			}
			sub, _, err := l.itemNode(c, depth+1)
			if err != nil {
				return ItemData{}, item.ID, err
			}
			d.Children = append(d.Children, sub)
		}
	}
	return d, item.ID, nil
}
