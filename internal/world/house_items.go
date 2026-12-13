// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type houseItemLoad struct {
	g        *Game
	staged   *Item
	effects  []func()
	restore  []func()
	sleepers map[*Item]map[uint32]*Item
	failed   error
	strict   bool
	source   persist.TransferHouseItems
	boot     *houseBootItems
}

func (l *houseItemLoad) add(parent cyl, it *Item) bool {
	switch {
	case l.staged != nil && parent.c == l.staged:
		// Keep insertion order until the whole prefix can be added to the depot.
		l.staged.AddItem(it)
	case parent.c != nil:
		parent.c.internalAddThing(it)
	case parent.t != nil:
		if it.IsGroundTile() && parent.t.ground != nil || !it.IsGroundTile() && len(parent.t.items) >= maxTileItems {
			return false
		}
		parent.t.InternalAddItem(it)
	default:
		return false
	}
	return true
}

func (l *houseItemLoad) afterAdd(effect func()) {
	if l.staged != nil {
		l.effects = append(l.effects, effect)
		return
	}
	effect()
}

func (l *houseItemLoad) publish(item *Item, uid bool, sleepers map[uint32]*Item) {
	if !uid && len(sleepers) == 0 {
		return
	}
	l.afterAdd(func() {
		if uid {
			item.addUniqueThing()
		}
		for guid := range sleepers {
			l.g.bedSleepers[guid] = item
		}
	})
}

func (l *houseItemLoad) fail(err error) {
	if l.failed == nil {
		l.failed = err
	}
}

// quarantine keeps the stored rows of a house whose load was incomplete.
func (g *Game) quarantine(h *House, err error) {
	h.invalidateSave()
	h.quarantined = true
	g.warn(fmt.Sprintf("[Error - IOMapSerialize] Items of house %d were not fully loaded and will not be saved: %v", h.id, err))
}

func (g *Game) loadMapRelational(strict bool) error {
	if g.HouseRecords == nil {
		return nil
	}
	world := g.houseWorldID()
	var batch *persist.HouseTileBatch
	var tileOwners map[uint32]uint32
	if reader, ok := g.HouseRecords.(persist.HouseTileBatchReader); strict && ok {
		loaded, err := reader.LoadHouseTileBatch(world)
		if err != nil {
			return fmt.Errorf("load house tiles for world %d: %w", world, err)
		}
		batch = &loaded
		tileOwners = make(map[uint32]uint32)
		for owner, tiles := range batch.TilesByHouse {
			if owner != 0 {
				for _, tile := range tiles {
					tileOwners[tile.ID] = owner
				}
			}
		}
	}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		if h == nil {
			continue
		}
		read := func(l *houseItemLoad) {
			if batch == nil {
				l.loadRelationalHouse(world, h)
			} else {
				l.loadRelationalBatch(batch, h, tileOwners)
			}
		}
		if h.pending {
			if err := g.loadPendingHouseDepot(h, false, strict, read); err != nil && strict {
				return err
			}
			continue
		}
		if strict {
			if err := g.loadBootHouseItems(h, read); err != nil {
				return err
			}
			continue
		}
		l := &houseItemLoad{g: g}
		read(l)
		if l.failed != nil {
			g.quarantine(h, l.failed)
		}
	}
	return nil
}

func (l *houseItemLoad) loadRelationalBatch(batch *persist.HouseTileBatch, h *House, tileOwners map[uint32]uint32) {
	if tiles := batch.TilesByHouse[h.id]; len(tiles) != 0 {
		for _, tile := range tiles {
			l.loadBatchTile(tile, batch.ItemsByTile[tile.ID])
		}
		return
	}
	for _, tile := range h.tiles {
		id, found := batch.TilesAt[tile.pos]
		if !found {
			continue
		}
		if owner := tileOwners[id]; owner != 0 && owner != h.id {
			l.fail(fmt.Errorf("tile at %s belongs to house %d", tile.pos, owner))
			return
		}
		if len(batch.ItemsByTile[id]) == 0 {
			continue
		}
		if h.legacyTiles == nil {
			h.legacyTiles = make(map[uint32]position.Position)
		}
		h.legacyTiles[id] = tile.pos
		l.loadBatchTile(persist.TileRow{ID: id, Pos: tile.pos}, batch.ItemsByTile[id])
	}
}

func (l *houseItemLoad) loadBatchTile(tile persist.TileRow, rows []persist.TileItemRow) {
	if l.strict {
		l.source.Tiles = append(l.source.Tiles, tile)
		l.source.TileItems = append(l.source.TileItems, rows...)
	}
	if l.boot != nil {
		l.planRelationalTile(tile, rows)
		return
	}
	l.loadRelationalTile(tile.Pos, rows)
}

func (l *houseItemLoad) loadRelationalHouse(world uint32, h *House) {
	g := l.g
	if reader, ok := g.HouseRecords.(persist.HouseItemReader); ok {
		l.loadRelationalTyped(reader, world, h)
		return
	}

	if reader, ok := g.HouseRecords.(interface {
		LoadHouseTileItems(worldID, houseID uint32) ([]persist.TileRow, map[uint32][]persist.TileItemRow, bool)
	}); ok {
		if tiles, items, ok := reader.LoadHouseTileItems(world, h.id); ok {
			if len(tiles) == 0 {
				// Legacy rows can exist at these positions without a house ID.
				l.loadRelationalHouseAtPositions(world, h)
				return
			}
			for _, tile := range tiles {
				l.loadBatchTile(tile, items[tile.ID])
			}
			return
		}
	}
	if tiles, ok := g.HouseRecords.LoadHouseTiles(world, h.id); ok {
		for _, tile := range tiles {
			if items, ok := g.HouseRecords.LoadTileItems(world, tile.ID); ok {
				l.loadBatchTile(tile, items)
			}
		}
		return
	}
	l.loadRelationalHouseAtPositions(world, h)
}

// loadRelationalTyped fails the load on a read error. Legacy rows without a house are remembered
// so the first save of the house consumes exactly those rows.
func (l *houseItemLoad) loadRelationalTyped(r persist.HouseItemReader, world uint32, h *House) {
	snapshot, found, err := r.ReadHouseTileItems(world, h.id)
	if err != nil {
		l.fail(err)
		return
	}
	if found && len(snapshot.Tiles) != 0 {
		for _, tile := range snapshot.Tiles {
			l.loadBatchTile(tile, snapshot.Items[tile.ID])
		}
		return
	}
	for _, tile := range h.tiles {
		id, found, err := r.ReadLegacyTileAt(world, tile.pos)
		if err != nil {
			l.fail(err)
			return
		}
		if !found {
			continue
		}
		items, found, err := r.ReadTileItems(world, id)
		if err != nil {
			l.fail(err)
			return
		}
		if !found {
			continue
		}
		l.loadLegacyTile(h, tile.pos, id, items)
	}
}

func (l *houseItemLoad) loadLegacyTile(h *House, pos position.Position, id uint32, items []persist.TileItemRow) {
	if l.strict || len(items) != 0 {
		if h.legacyTiles == nil {
			h.legacyTiles = make(map[uint32]position.Position)
		}
		h.legacyTiles[id] = pos
	}
	l.loadBatchTile(persist.TileRow{ID: id, Pos: pos}, items)
}

func (l *houseItemLoad) loadRelationalTile(pos position.Position, items []persist.TileItemRow) {
	if len(items) == 0 {
		return
	}
	if l.staged != nil {
		if l.strict {
			if _, err := l.readRelationalTree(houseRowsInLoadOrder(items)); err != nil {
				l.fail(fmt.Errorf("tile %s: %w", pos, err))
				return
			}
		}
		// Keep the source rows available if the store is unavailable during rollback.
		l.restore = append(l.restore, func() { (&houseItemLoad{g: l.g}).loadRelationalTile(pos, items) })
		l.loadRows(items, cyl{c: l.staged})
	} else if tile := l.g.Map.TileAt(pos); tile != nil {
		l.loadRows(items, cyl{t: tile})
	} else {
		l.g.warn(fmt.Sprintf("[Error - IOMapSerialize::loadMapRelational] Unserialization of invalid tile at position %s", pos))
	}
}

func (l *houseItemLoad) loadRelationalHouseAtPositions(world uint32, h *House) {
	store := l.g.HouseRecords
	for _, tile := range h.tiles {
		if tid, ok := store.TileIDAt(world, tile.pos); ok {
			if items, ok := store.LoadTileItems(world, tid); ok {
				l.loadLegacyTile(h, tile.pos, tid, items)
			}
		}
	}
}

func (g *Game) findStationary(tile *Tile, id uint16) *Item {
	typ := g.Items.Get(int32(id))
	for i := uint32(0); i < tile.ThingCount(); i++ {
		it, _ := tile.GetThing(i)
		if it == nil {
			continue
		}
		if it.ID == id {
			return it
		}
		if typ.IsDoor() && it.kind == kindDoor {
			return it
		}
		if typ.IsBed() && it.kind == kindBed {
			return it
		}
	}
	return nil
}

type loadedItem struct {
	item      *Item
	pid       int32
	sleepers  map[uint32]*Item
	uid       bool
	movable   bool
	reachable bool
}

func houseRowsInLoadOrder(rows []persist.TileItemRow) []persist.TileItemRow {
	bySIDDesc := func(a, b persist.TileItemRow) int { return cmp.Compare(b.SID, a.SID) }
	if !slices.IsSortedFunc(rows, bySIDDesc) {
		rows = slices.Clone(rows)
		slices.SortStableFunc(rows, bySIDDesc)
	}
	return rows
}

func (l *houseItemLoad) loadRows(rows []persist.TileItemRow, parent cyl) {
	rows = houseRowsInLoadOrder(rows)
	itemMap := make(map[int32]loadedItem, len(rows))
	sids := make([]int32, 0, len(rows))
	for _, row := range rows {
		if _, duplicate := itemMap[row.SID]; duplicate {
			continue
		}
		if entry, ok := l.loadRow(row, parent); ok {
			itemMap[row.SID] = entry
			sids = append(sids, row.SID)
		}
	}
	l.attachRowChildren(itemMap, sids)
}

func (l *houseItemLoad) loadRow(row persist.TileItemRow, parent cyl) (loadedItem, bool) {
	g := l.g
	sid, pid, id := row.SID, row.PID, uint16(row.ItemType)
	typ := g.Items.Get(row.ItemType)
	movable := typ.Moveable || typ.ForceSerialize || pid != 0
	var item *Item
	switch {
	case movable:
		item = g.CreateItem(id, uint16(row.Count))
		if item == nil {
			return loadedItem{}, false
		}
	case parent.t != nil:
		item = g.findStationary(parent.t, id)
		if item == nil {
			if g.CreateItem(id, 0) != nil {
				g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadItems] NULL item at %s (type = %d, sid = %d, pid = %d)",
					parent.t.pos, row.ItemType, sid, pid))
			}
			return loadedItem{}, false
		}
	default:
		if g.CreateItem(id, 0) != nil {
			return loadedItem{item: parent.c, reachable: true}, true
		}
		return loadedItem{}, false
	}
	hadUID := item.UniqueID() != 0
	sleepers, ok := g.readHouseItemAttrs(item, otb.NewPropStream(row.Attrs), false)
	if !ok {
		code := 1
		if movable {
			code = 0
		}
		g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadItems] Unserialization error [%d] for item type %d", code, row.ItemType))
		return loadedItem{}, false
	}
	switch {
	case !movable:
		item = g.transformItem(item, id, -1)
		if item == nil {
			return loadedItem{}, false
		}
	case pid == 0:
		if !l.add(parent, item) {
			return loadedItem{}, false
		}
	}
	return loadedItem{
		item: item, pid: pid, sleepers: sleepers, uid: !hadUID && item.UniqueID() != 0, movable: movable, reachable: pid == 0,
	}, true
}

func (l *houseItemLoad) attachRowChildren(itemMap map[int32]loadedItem, sids []int32) {
	g := l.g
	// The writer numbers parents before children. Check ancestry without walking each tree.
	for _, sid := range slices.Backward(sids) {
		e := itemMap[sid]
		if owner, ok := itemMap[e.pid]; e.pid != 0 && e.pid < sid && ok && owner.reachable && owner.item.IsContainer() {
			e.reachable = true
			itemMap[sid] = e
		}
	}
	for _, sid := range sids {
		e := itemMap[sid]
		if e.reachable {
			l.publish(e.item, e.uid, e.sleepers)
			if e.pid == 0 && e.movable {
				l.afterAdd(func() { g.StartDecay(e.item) })
			}
		}
	}
	for _, sid := range sids {
		e := itemMap[sid]
		if e.reachable && e.pid != 0 {
			l.add(cyl{c: itemMap[e.pid].item}, e.item)
			l.afterAdd(func() { g.StartDecay(e.item) })
		}
	}
}

func (g *Game) loadMapBinary(strict bool) error {
	if g.HouseRecords == nil {
		return errors.New("could not load binary house data")
	}
	world := g.houseWorldID()
	var blobs []persist.HouseBlob
	if reader, ok := g.HouseRecords.(persist.HouseItemReader); ok {
		var found bool
		var err error
		if blobs, found, err = reader.ReadHouseData(world); err != nil {
			// The stored images of every house stay untouched until the next boot.
			for _, id := range g.Houses.IDs() {
				g.quarantine(g.Houses.Get(id, false), err)
			}
			return fmt.Errorf("read binary house data for world %d: %w", world, err)
		} else if !found && !strict {
			return errors.New("could not load binary house data")
		}
	} else if loaded, ok := g.HouseRecords.LoadHouseData(world); ok {
		blobs = loaded
	} else {
		return errors.New("could not load binary house data")
	}
	if strict {
		return g.loadBootHouseBlobs(blobs)
	}
	// Tile-based storage can return several blobs for one pending house.
	pending := make(map[uint32][]persist.HouseBlob)
	for _, b := range blobs {
		if h := g.Houses.Get(b.HouseID, false); h != nil && h.pending {
			pending[b.HouseID] = append(pending[b.HouseID], b)
		}
	}
	for _, b := range blobs {
		batch, transfer := pending[b.HouseID]
		if !transfer {
			l := &houseItemLoad{g: g}
			l.loadBlob(b)
			if h := g.Houses.Get(b.HouseID, false); l.failed != nil && h != nil {
				g.quarantine(h, l.failed)
			}
		} else if len(batch) > 0 {
			pending[b.HouseID] = nil
			_ = g.loadPendingHouseDepot(g.Houses.Get(b.HouseID, false), true, false, func(l *houseItemLoad) {
				for _, b := range batch {
					l.loadBlob(b)
				}
			})
		}
	}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		if _, hasBlobs := pending[id]; h.pending && !hasBlobs {
			_ = g.loadPendingHouseDepot(h, true, false, func(*houseItemLoad) {})
		}
	}
	return nil
}

const houseTileHeaderSize = 2 + 2 + 1 + 4

func (l *houseItemLoad) loadBlob(b persist.HouseBlob) {
	if l.boot != nil {
		l.planHouseBlob(b)
		return
	}
	g := l.g
	if l.staged != nil {
		if l.strict {
			l.source.HouseBlobs = append(l.source.HouseBlobs, b)
		} else {
			l.restore = append(l.restore, func() { (&houseItemLoad{g: g}).loadBlob(b) })
		}
	}
	ps := otb.NewPropStream(b.Data)
	for ps.Size() > 0 {
		if ps.Size() < houseTileHeaderSize {
			g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadMapBinary] Invalid or truncated house data for house %d", b.HouseID))
			l.fail(errors.New("truncated house data"))
			return
		}
		x, _ := ps.Short()
		y, _ := ps.Short()
		z, _ := ps.Byte()
		n, _ := ps.Long()
		pos := position.Position{X: x, Y: y, Z: uint16(z)}
		parent := cyl{c: l.staged}
		if l.staged == nil {
			parent.t = g.Map.TileAt(pos)
			if parent.t == nil {
				g.warn(fmt.Sprintf("[Error - IOMapSerialize::loadMapBinary] Unserialization of invalid tile at position %s", pos))
				return
			}
		}
		for ; n > 0; n-- {
			clear(l.sleepers)
			if !l.loadItem(ps, parent, l.staged != nil, false) {
				g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadMapBinary] Invalid or truncated house data for house %d at position %s", b.HouseID, pos))
				l.fail(errors.New("truncated house data"))
				return
			}
		}
	}
}

func (l *houseItemLoad) loadContainer(ps *otb.PropStream, c *Item, detached bool) bool {
	for c.ext.serializationCount > 0 {
		if !l.loadItem(ps, cyl{c: c}, false, detached) {
			l.g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadContainer] Unserialization error [0] for item in container %d", c.ID))
			return false
		}
		c.ext.serializationCount--
	}
	end, ok := ps.Byte()
	if ok && AttrType(end) == ATTR_END {
		return true
	}
	l.g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadContainer] Unserialization error [1] for item in container %d", c.ID))
	return false
}

// Traverse children backward to publish accepted attributes in read order.
func (l *houseItemLoad) publishTree(item *Item) {
	l.publish(item, item.UniqueID() != 0, l.sleepers[item])
	if item.IsContainer() {
		for _, child := range slices.Backward(slices.Clone(item.Contents())) {
			l.publishTree(child)
		}
	}
}

func (g *Game) publishLoadedHouseUIDs(item *Item) {
	(&houseItemLoad{g: g}).publishTree(item)
}

func (l *houseItemLoad) readAttrs(item *Item, ps *otb.PropStream) bool {
	sleepers, ok := l.g.readHouseItemAttrs(item, ps, true)
	if len(sleepers) != 0 {
		if l.sleepers == nil {
			l.sleepers = make(map[*Item]map[uint32]*Item)
		}
		l.sleepers[item] = sleepers
	}
	return ok
}

func (g *Game) loadHouseItem(ps *otb.PropStream, parent cyl, depotTransfer, detached bool) bool {
	return (&houseItemLoad{g: g}).loadItem(ps, parent, depotTransfer, detached)
}

func (l *houseItemLoad) loadItem(ps *otb.PropStream, parent cyl, depotTransfer, detached bool) bool {
	g := l.g
	if depotTransfer && parent.c == nil {
		return false
	}
	id, ok := ps.Short()
	if !ok {
		return false
	}
	tile := parent.t
	typ := g.Items.Get(int32(id))
	if typ.Moveable || typ.ForceSerialize || (!depotTransfer && tile == nil) {
		return l.loadNewItem(ps, parent, id, detached)
	}
	if tile != nil {
		if item := g.findStationary(tile, id); item != nil {
			return l.loadStationaryItem(ps, item, id)
		}
	}
	return l.discardStoredItem(ps, parent, id, depotTransfer)
}

func (l *houseItemLoad) readBinaryItem(ps *otb.PropStream, id uint16) *Item {
	item := l.g.CreateItem(id, 0)
	if item == nil || !l.readAttrs(item, ps) {
		l.g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadItem] Unserialization error [0] for item type %d", id))
		return nil
	}
	if item.IsContainer() && !l.loadContainer(ps, item, true) {
		return nil
	}
	return item
}

func (l *houseItemLoad) loadNewItem(ps *otb.PropStream, parent cyl, id uint16, detached bool) bool {
	item := l.readBinaryItem(ps, id)
	if item == nil {
		return false
	}
	if l.add(parent, item) && !detached {
		l.publishTree(item)
		l.afterAdd(func() { l.g.startItemTreeDecay(item) })
	}
	return true
}

func (l *houseItemLoad) loadStationaryItem(ps *otb.PropStream, item *Item, id uint16) bool {
	g := l.g
	if !item.unserializeAttr(ps, true, true) {
		g.warn(fmt.Sprintf("[Warning - IOMapSerialize::loadItem] Unserialization error [1] for item type %d", id))
		return false
	}
	if item.IsContainer() && !l.loadContainer(ps, item, false) {
		return false
	}
	g.transformItem(item, id, -1)
	return true
}

// Consume attributes from the previous map without applying them to the current tile.
func (l *houseItemLoad) discardStoredItem(ps *otb.PropStream, parent cyl, id uint16, depotTransfer bool) bool {
	item := l.readBinaryItem(ps, id)
	if item == nil {
		return false
	}
	if depotTransfer && item.IsContainer() {
		children := item.Contents()
		for _, child := range children {
			l.add(parent, child)
		}
		item.ext.contents = nil
		for _, child := range slices.Backward(children) {
			l.publishTree(child)
		}
	}
	return true
}

func (g *Game) saveHouses() bool {
	if g.HouseRecords == nil {
		return true
	}
	ids := g.Houses.IDs()
	recs := make([]persist.HouseRecord, 0, len(ids))
	for _, id := range ids {
		h := g.Houses.Get(id, false)
		// SaveHouses clears the durable transfer flag for every record it writes.
		if !h.pending && !h.quarantined {
			recs = append(recs, h.record())
		}
	}
	g.invalidateHouseSaves()
	return g.HouseRecords.SaveHouses(recs)
}

func (g *Game) saveMap() bool {
	saved := false
	for tries := 0; tries < 3; tries++ {
		if !g.saveHouses() {
			continue
		}
		saved = true
		break
	}
	if !saved {
		return false
	}
	saved = false
	for tries := 0; tries < 3; tries++ {
		if !g.saveHouseItems() {
			continue
		}
		saved = true
		break
	}
	return saved
}

func (g *Game) saveHouseItems() bool {
	if g.HouseRecords == nil {
		return true
	}
	for _, id := range g.Houses.IDs() {
		if g.Houses.Get(id, false).quarantined {
			return false
		}
	}
	if g.cfgBool(config.HouseStorage) {
		return g.saveMapBinary()
	}
	return g.saveMapRelational()
}

func serializable(it *Item) bool {
	typ := it.Type()
	return typ.Moveable || typ.ForceSerialize || typ.CanWriteText || typ.IsContainer() || typ.IsBed() || typ.IsDoor()
}

func (g *Game) saveMapBinary() bool {
	ids := g.Houses.IDs()
	blobs := make([]persist.HouseBlob, 0, len(ids))
	for _, id := range ids {
		blobs = g.appendHouseBlobs(blobs, g.Houses.Get(id, false))
	}
	g.invalidateHouseSaves()
	return g.HouseRecords.SaveHouseData(g.houseWorldID(), blobs)
}

func (g *Game) tileBasedHouseStorage() bool {
	storage, ok := g.HouseRecords.(interface{ TileBasedHouseStorage() bool })
	return ok && storage.TileBasedHouseStorage()
}

func (g *Game) appendHouseBlobs(blobs []persist.HouseBlob, h *House) []persist.HouseBlob {
	return appendHouseBlobs(blobs, h, g.tileBasedHouseStorage())
}

func appendHouseBlobs(blobs []persist.HouseBlob, h *House, tileBased bool) []persist.HouseBlob {
	var w otb.PropWriteStream
	for _, t := range h.tiles {
		saveTile(&w, t)
		if tileBased && w.Len() != 0 {
			blobs = append(blobs, persist.HouseBlob{HouseID: h.id, Data: w.Bytes()})
			w = otb.PropWriteStream{}
		}
	}
	if !tileBased {
		blobs = append(blobs, persist.HouseBlob{HouseID: h.id, Data: w.Bytes()})
	}
	return blobs
}

func saveTile(w *otb.PropWriteStream, t *Tile) {
	var list []*Item
	for i := int(t.ThingCount()) - 1; i >= 0; i-- {
		if it, _ := t.GetThing(uint32(i)); it != nil && serializable(it) {
			list = append(list, it)
		}
	}
	if len(list) == 0 {
		return
	}
	w.AddShort(t.pos.X)
	w.AddShort(t.pos.Y)
	w.AddByte(uint8(t.pos.Z))
	w.AddLong(uint32(len(list)))
	for _, it := range list {
		saveItem(w, it)
	}
}

func saveItem(w *otb.PropWriteStream, it *Item) {
	w.AddShort(it.ID)
	it.SerializeAttr(w)
	if it.IsContainer() {
		w.AddByte(uint8(ATTR_CONTAINER_ITEMS))
		kids := it.Contents()
		w.AddLong(uint32(len(kids)))
		for i := len(kids) - 1; i >= 0; i-- {
			saveItem(w, kids[i])
		}
	}
	w.AddByte(uint8(ATTR_END))
}

func (g *Game) saveMapRelational() bool {
	var tiles []persist.TileRow
	var rows []persist.TileItemRow
	for _, id := range g.Houses.IDs() {
		tiles, rows = appendHouseRows(tiles, rows, g.Houses.Get(id, false))
	}
	g.invalidateHouseSaves()
	return g.HouseRecords.SaveTiles(g.houseWorldID(), tiles, rows)
}

func appendHouseRows(tiles []persist.TileRow, rows []persist.TileItemRow, h *House) ([]persist.TileRow, []persist.TileItemRow) {
	for _, t := range h.tiles {
		id, start := uint32(len(tiles)), len(rows)
		rows = appendTileItems(rows, id, t)
		if len(rows) != start {
			tiles = append(tiles, persist.TileRow{ID: id, HouseID: h.id, Pos: t.pos})
		}
	}
	return tiles, rows
}

// Assign SIDs from 1 separately for each tile. Top-level rows have PID 0.
func appendTileItems(rows []persist.TileItemRow, tileID uint32, t *Tile) []persist.TileItemRow {
	type stackEntry struct {
		c   *Item
		sid int32
	}
	var stack []stackEntry
	start := len(rows)
	add := func(it *Item, parentID int32) {
		sid := int32(len(rows) - start + 1)
		rows = append(rows, serializeTileItem(it, tileID, sid, parentID))
		if it.IsContainer() {
			stack = append(stack, stackEntry{it, sid})
		}
	}
	for i := uint32(0); i < t.ThingCount(); i++ {
		it, _ := t.GetThing(i)
		if it == nil || !serializable(it) {
			continue
		}
		add(it, 0)
	}
	for k := 0; k < len(stack); k++ {
		entry := stack[k]
		for _, child := range entry.c.Contents() {
			add(child, entry.sid)
		}
	}
	return rows
}

func serializeTileItem(it *Item, tileID uint32, sid, parentID int32) persist.TileItemRow {
	var w otb.PropWriteStream
	it.SerializeAttr(&w)
	return persist.TileItemRow{TileID: tileID, SID: sid, PID: parentID, ItemType: int32(it.ID),
		Count: int32(it.SubType()), Attrs: w.Bytes()}
}
