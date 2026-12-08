// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"

	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/position"
)

const loadableFlags = TILESTATE_PROTECTIONZONE | TILESTATE_OPTIONALZONE | TILESTATE_NOLOGOUT |
	TILESTATE_HARDCOREZONE | TILESTATE_REFRESH

var errCreateItem error = createItemError{}

type createItemError struct{}

// Error returns the client-facing item creation error.
func (createItemError) Error() string { return "Failed to create item." }

func (g *Game) newMapItem(typ uint16, amount uint16, storage *mapLoadStorage) *Item {
	if storage != nil {
		t := g.Items.Get(int32(typ))
		// A live item keeps its slab alive, so pool only plain items expected to stay on the map.
		if !t.Moveable && t.DecayTime == 0 && t.Charges == 0 {
			return g.initItem(storage.nextItem(), typ, amount, kindItem)
		}
	}
	return g.newItem(typ, amount, kindItem)
}

func (g *Game) loadItem(d *otbm.ItemData, storage *mapLoadStorage) (*Item, error) {
	if len(d.Props) != 0 || len(d.Children) != 0 {
		storage = nil
	}
	var item *Item
	// A legacy remap retains the plain item class chosen for the original ID.
	if d.LegacyRemap {
		item = g.newMapItem(d.ID, 0, storage)
	} else {
		item = g.createItem(d.ID, 0, storage)
	}
	if item == nil {
		return nil, errCreateItem
	}
	if !item.UnserializeAttr(otb.NewPropStream(d.Props)) {
		return nil, &otbm.ItemError{ID: item.ID}
	}
	if !item.IsContainer() {
		return item, nil
	}
	for i := range d.Children {
		child, err := g.loadItem(&d.Children[i], nil)
		if err != nil {
			return nil, &otbm.ItemError{ID: item.ID}
		}
		item.AddItem(child)
		item.updateItemWeight(child.Weight())
	}
	return item, nil
}

func (g *Game) createTile(pos position.Position, ground, first *Item, storage *mapLoadStorage) *Tile {
	if ground == nil {
		return storage.newTile(pos, false, nil)
	}
	blocking := (first != nil && first.IsBlocking()) || ground.IsBlocking()
	tile := storage.newTile(pos, !blocking, nil)
	tile.InternalAddItem(ground)
	if ground.Decaying() != DECAYING_TRUE {
		g.startItemTreeDecay(ground)
		ground.SetLoadedFromMap(true)
	}
	return tile
}

// LoadTile places a decoded map tile and its contents in the world.
func (g *Game) LoadTile(pos position.Position, flags uint32, houseID uint32, specs []otbm.ItemData) error {
	g.assertOnQueue("LoadTile")
	return g.loadTile(pos, flags, houseID != 0, houseID, specs, nil)
}

func (g *Game) loadTile(pos position.Position, flags uint32, isHouse bool, houseID uint32, specs []otbm.ItemData, storage *mapLoadStorage) error {
	if isHouse && g.Map.TileAt(pos) != nil {
		g.fail(fmt.Sprintf("[Error - Map::setTile] Tile already exists - pos %d/%d/%d", pos.X&floorMask, pos.Y&floorMask, pos.Z))
		return nil
	}

	// Validate all items before adding a tile or house to the map.
	var small [8]*Item
	loaded := small[:]
	if len(specs) > len(loaded) {
		loaded = make([]*Item, len(specs))
	}
	loaded = loaded[:len(specs)]
	for i := range specs {
		it, err := g.loadItem(&specs[i], storage)
		if err != nil {
			return err
		}
		if it.ItemCount() == 0 {
			it.SetItemCount(1)
		}
		loaded[i] = it
	}

	var tile *Tile
	rest := loaded
	if isHouse {
		house := g.Houses.Get(houseID, true)
		tile = storage.newTile(pos, true, house)
		house.AddTile(tile)
	} else if len(loaded) > 0 && loaded[0].IsGroundTile() {
		var first *Item
		if len(loaded) > 1 {
			first = loaded[1]
		}
		tile = g.createTile(pos, loaded[0], first, storage)
		rest = loaded[1:]
	} else {
		tile = g.createTile(pos, nil, nil, storage)
	}

	for _, it := range rest {
		tile.InternalAddItem(it)
		g.startItemTreeDecay(it)
		it.SetLoadedFromMap(true)
	}

	tile.SetFlag(TileFlags(flags) & loadableFlags)
	g.setTile(pos.X, pos.Y, pos.Z, tile)
	return nil
}

// AddTown registers a town from the loaded map.
func (g *Game) AddTown(id uint32, name string, temple position.Position) {
	town := g.Towns.ByID(id)
	if town == nil {
		town = NewTown(id)
		g.Towns.Add(id, town)
	}
	town.SetName(name)
	town.SetPosition(temple)
}

// AddWaypoint registers a waypoint from the loaded map.
func (g *Game) AddWaypoint(name string, pos position.Position) {
	g.Map.Waypoints.Add(&Waypoint{Name: name, Pos: pos})
}
