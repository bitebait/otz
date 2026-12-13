// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

func (g *Game) houseWorldID() uint32 {
	// World IDs use the unsigned bits of the signed configuration value.
	return uint32(g.cfgNum(config.WorldId))
}

// UpdateHouses refreshes ownership-related display state for the houses.
func (g *Game) UpdateHouses() bool {
	g.assertOnQueue("UpdateHouses")
	if g.HouseRecords == nil {
		return false
	}
	ids := g.Houses.IDs()
	houses := make([]*House, 0, len(ids))
	syncs := make([]persist.HouseSync, 0, len(ids))
	for _, id := range ids {
		h := g.Houses.Get(id, false)
		if h == nil {
			continue
		}
		houses = append(houses, h)
		syncs = append(syncs, persist.HouseSync{
			ID: h.id, Name: h.name, TownID: h.townID, Size: h.size, Price: h.price, Rent: h.rent,
			Doors: uint32(len(h.doors)), Beds: uint32(len(h.beds)), Tiles: uint32(len(h.tiles)),
			Guild: h.IsGuild(), Flags: h.syncFlags,
		})
	}
	g.invalidateHouseSaves()
	changed, ok := g.HouseRecords.UpdateHouses(g.houseWorldID(), syncs)
	for i, c := range changed {
		if c && i < len(houses) {
			houses[i].syncFlags |= HouseSyncUpdate // Compare the SQL price using its unsigned 32-bit value.
		}
	}
	return ok
}

// UpdateAuctions processes the finished auctions for the world.
func (g *Game) UpdateAuctions(now int64) bool {
	g.assertOnQueue("UpdateAuctions")
	failed, err := g.settleExpiredAuctions(now)
	if err != nil {
		g.log.Warn("Could not read expired house auctions", "error", err)
		return false
	}
	return !failed
}

// UpdateAuctionsAtBoot refuses to start when the expired-auction query fails.
// A settlement that does not commit leaves the auction row for the next boot.
func (g *Game) UpdateAuctionsAtBoot(now int64) error {
	g.assertOnQueue("UpdateAuctionsAtBoot")
	_, err := g.settleExpiredAuctions(now)
	return err
}

func (g *Game) settleExpiredAuctions(now int64) (bool, error) {
	if g.HouseRecords == nil {
		return false, nil
	}
	auctions, ok := g.HouseRecords.ExpiredAuctions(g.cfgNum(config.WorldId), now)
	if !ok {
		return false, errors.New("expired house auctions")
	}
	failed := false
	for _, a := range auctions {
		h := g.Houses.Get(a.HouseID, false)
		if h == nil || !g.settleAuction(h, a, now) {
			failed = true
		}
	}
	return failed, nil
}

func (g *Game) settleAuction(h *House, a persist.Auction, now int64) bool {
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		if h.pending || h.quarantined {
			return persist.TransferBatch{}, errHouseQuarantined
		}
		nextOwner, err := g.auctionWinnerOwner(st, h, a.PlayerID)
		if err != nil {
			return persist.TransferBatch{}, err
		}
		owner, paid, warnings, last := h.owner, h.paidUntil, h.warnings, h.lastWarning
		st.onUndo(func() { h.owner, h.paidUntil, h.warnings, h.lastWarning = owner, paid, warnings, last })
		// Zero the deadline only after the guild is known, so a missing guild cannot clear a paid hall.
		h.owner, h.paidUntil, h.warnings, h.lastWarning = nextOwner, 0, 0, 0

		restore, err := g.stageAuctionRent(st, h, a, now)
		if restore != nil {
			defer restore()
		}
		if err != nil {
			return persist.TransferBatch{}, err
		}
		sh := st.house(h)
		if sh.record == nil {
			rec := h.record()
			sh.record = &rec
			st.after(h.updateDoorDescription)
		}
		batch, err := st.build()
		batch.SettledAuctions = []persist.Auction{a}
		return batch, err
	})
	return g.durableOK(outcome, err, "house auction settlement", h.id)
}

// LoadHouseState restores persisted ownership and access lists.
func (g *Game) LoadHouseState() bool {
	g.assertOnQueue("LoadHouseState")
	if g.HouseRecords == nil {
		return false
	}
	worldID := g.houseWorldID()
	rows, ok := g.HouseRecords.LoadHouseState(worldID)
	if !ok {
		return false
	}
	var allLists map[uint32][]persist.HouseAccessList
	var batchOK bool
	if reader, ok := g.HouseRecords.(interface {
		LoadAllHouseLists(uint32) (map[uint32][]persist.HouseAccessList, bool)
	}); ok {
		allLists, batchOK = reader.LoadAllHouseLists(worldID)
	}
	g.applyHouseState(worldID, rows, allLists, batchOK, g.houseLookup())
	return true
}

// LoadHouseStateAtBoot restores house state and reports persistence errors.
func (g *Game) LoadHouseStateAtBoot() error {
	g.assertOnQueue("LoadHouseStateAtBoot")
	reader, ok := g.HouseRecords.(persist.HouseStateReader)
	if !ok {
		g.LoadHouseState()
		return nil
	}
	worldID := g.houseWorldID()
	rows, err := reader.ReadHouseState(worldID)
	if err != nil {
		return err
	}
	lists, err := reader.ReadAllHouseLists(worldID)
	if err != nil {
		return err
	}
	var lookupErr error
	q := g.houseLookup()
	type nameScope struct {
		name       string
		multiworld bool
	}
	memo := make(map[nameScope]tools.NameHit)
	lookup := housePlayerLookup{HouseLookup: q, find: func(name string, multiworld bool) (uint32, string, bool) {
		if lookupErr != nil {
			return 0, "", false
		}
		key := nameScope{name, multiworld}
		hit, cached := memo[key]
		if !cached {
			identity, status, err := g.resolveDirectoryName(name, tools.NameSourceInternal, multiworld)
			lookupErr = err
			if err == nil && status == tools.NameFound {
				hit = identity.NameHit
			}
			memo[key] = hit
		}
		return hit.GUID, hit.Canonical, hit.GUID != 0
	}}
	g.applyHouseState(worldID, rows, lists, true, lookup)
	return lookupErr
}

func (g *Game) applyHouseState(worldID uint32, rows []persist.HouseState, allLists map[uint32][]persist.HouseAccessList, batchOK bool, lookup HouseLookup) {
	g.invalidateHouseSaves()
	for _, row := range rows {
		if h := g.Houses.Get(row.ID, false); h != nil {
			h.ApplyState(row)
		}
	}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		if h == nil || id == 0 || h.owner == 0 {
			continue
		}
		lists := allLists[id]
		if !batchOK {
			var ok bool
			lists, ok = g.HouseRecords.LoadHouseLists(worldID, id)
			if !ok {
				continue
			}
		}
		for _, l := range lists {
			h.SetAccessList(l.ListID, l.Text, lookup)
		}
	}
}

// Choose binary or relational item storage on each load.
func (g *Game) LoadHouseItems() bool {
	g.assertOnQueue("LoadHouseItems")
	return g.loadHouseItems(false) == nil
}

// LoadHouseItemsAtBoot restores persisted items on house tiles during startup.
func (g *Game) LoadHouseItemsAtBoot() error {
	g.assertOnQueue("LoadHouseItemsAtBoot")
	return g.loadHouseItems(true)
}

func (g *Game) loadHouseItems(strict bool) error {
	g.invalidateHouseSaves()
	load := g.loadMapRelational
	if g.cfgBool(config.HouseStorage) {
		load = g.loadMapBinary
	}
	if err := load(strict); err != nil {
		return err
	}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		if h == nil || h.syncFlags&HouseSyncUpdate == 0 {
			continue
		}
		h.syncFlags &^= HouseSyncUpdate
		h.updateDoorDescription()
	}
	return nil
}

func (g *Game) loadBootHouseItems(h *House, read func(*houseItemLoad)) error {
	format := g.houseItemsFormat()
	l := &houseItemLoad{
		g: g, strict: true, source: persist.TransferHouseItems{Format: format},
		boot: &houseBootItems{
			house: h, seen: make(map[position.Position]bool),
			replacement: persist.TransferHouseItems{Format: format},
		},
	}
	read(l)
	if l.failed != nil {
		g.quarantine(h, l.failed)
		return fmt.Errorf("load items for house %d: %w", h.id, l.failed)
	}
	// Keep the remaining source image intact if ordinary items have no valid tile.
	cause := l.boot.unplaced
	if len(l.boot.depot) != 0 {
		if err := g.commitHouseItemRescue(h, l); err != nil {
			cause = fmt.Errorf("recover stored items at %v: %w", l.boot.depotTiles, err)
		}
	}
	if cause != nil {
		g.quarantine(h, cause)
		if g.saves.writer == nil || g.saves.failure != nil {
			return fmt.Errorf("load items for house %d: %w", h.id, cause)
		}
		return nil
	}
	for _, install := range l.boot.install {
		install()
	}
	return nil
}

// houseBootItems replays the validated items in the normal loader's order to preserve fixture transforms and effects.
type houseBootItems struct {
	house       *House
	seen        map[position.Position]bool
	install     []func()
	replacement persist.TransferHouseItems
	depot       []*Item
	depotTiles  []position.Position
	unplaced    error
}

type houseStoredRoot struct {
	item      *Item
	fixed     bool
	matched   bool
	recovered []*Item
}

func (l *houseItemLoad) houseTile(pos position.Position) (*Tile, error) {
	if l.boot.seen[pos] {
		return nil, fmt.Errorf("duplicate stored tile at %s", pos)
	}
	l.boot.seen[pos] = true
	tile := l.g.Map.TileAt(pos)
	if tile == nil || tile.House() != l.boot.house {
		return nil, nil
	}
	return tile, nil
}

func (l *houseItemLoad) storedRoot(tile *Tile, id uint16, item *Item) houseStoredRoot {
	typ := l.g.Items.Get(int32(id))
	fixed := !typ.Moveable && !typ.ForceSerialize
	root := houseStoredRoot{item: item, fixed: fixed, matched: fixed && tile != nil && l.g.findStationary(tile, id) != nil}
	if root.fixed && !root.matched {
		root.recovered = recoverFixtureContents(nil, item)
	}
	return root
}

func recoverFixtureContents(dst []*Item, fixture *Item) []*Item {
	for _, child := range slices.Backward(fixture.Contents()) {
		typ := child.Type()
		if typ.Moveable || typ.ForceSerialize {
			dst = append(dst, child)
		} else if child.IsContainer() {
			dst = recoverFixtureContents(dst, child)
		}
	}
	return dst
}

func (l *houseItemLoad) placeRecoveredRoots(pos position.Position, tile *Tile, roots []houseStoredRoot) bool {
	var recovered []*Item
	for _, root := range roots {
		recovered = append(recovered, root.recovered...)
	}
	if tile == nil {
		for _, root := range roots {
			if !root.fixed {
				l.boot.unplaced = fmt.Errorf("stored item %d has no house tile at %s", root.item.ID, pos)
				break
			}
		}
	} else {
		room, ground := maxTileItems-len(tile.items), tile.ground == nil
		reserve := func(item *Item) bool {
			if item.IsGroundTile() {
				free := ground
				ground = false
				return free
			}
			room--
			return room >= 0
		}
		count := tile.ThingCount()
		for _, root := range roots {
			if !root.fixed {
				if !reserve(root.item) {
					l.boot.unplaced = fmt.Errorf("stored items exceed tile capacity at %s", pos)
					goto depot
				}
				count++
			}
		}
		limit := uint32(l.g.cfgNum(config.HouseTileLimit))
		for _, item := range recovered {
			if limit != 0 && count > limit || !reserve(item) {
				goto depot
			}
			count++
		}
		return false
	}
depot:
	if len(recovered) == 0 {
		return false
	}
	l.boot.depot = append(l.boot.depot, recovered...)
	l.boot.depotTiles = append(l.boot.depotTiles, pos)
	return true
}

func (g *Game) loadBootHouseBlobs(blobs []persist.HouseBlob) error {
	byHouse := make(map[uint32][]persist.HouseBlob)
	for _, b := range blobs {
		if g.Houses.Get(b.HouseID, false) == nil {
			if len(b.Data) == 0 {
				continue
			}
			return fmt.Errorf("binary items belong to unknown house %d", b.HouseID)
		}
		byHouse[b.HouseID] = append(byHouse[b.HouseID], b)
	}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		read := func(l *houseItemLoad) {
			for _, b := range byHouse[id] {
				l.loadBlob(b)
				if l.failed != nil {
					return
				}
			}
		}
		if h.pending {
			if err := g.loadPendingHouseDepot(h, true, true, read); err != nil {
				return err
			}
		} else if len(byHouse[id]) != 0 {
			if err := g.loadBootHouseItems(h, read); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *houseItemLoad) planHouseBlob(b persist.HouseBlob) {
	l.source.HouseBlobs = append(l.source.HouseBlobs, b)
	var replacement []byte
	ps := otb.NewPropStream(b.Data)
	for ps.Size() > 0 {
		if ps.Size() < houseTileHeaderSize {
			l.fail(errors.New("truncated binary house tile header"))
			return
		}
		x, _ := ps.Short()
		y, _ := ps.Short()
		z, _ := ps.Byte()
		n, _ := ps.Long()
		pos := position.New(x, y, uint16(z))
		installed, retained, err := l.planBinaryTile(pos, n, ps, b.Data)
		if err != nil {
			l.fail(fmt.Errorf("tile %s: %w", pos, err))
			return
		}
		replacement = append(replacement, retained...)
		if len(installed) != 0 {
			l.boot.install = append(l.boot.install, func() {
				(&houseItemLoad{g: l.g}).loadBlob(persist.HouseBlob{HouseID: b.HouseID, Data: installed})
			})
		}
	}
	if len(replacement) != 0 || len(b.Data) == 0 {
		l.boot.replacement.HouseBlobs = append(l.boot.replacement.HouseBlobs, persist.HouseBlob{HouseID: b.HouseID, Data: replacement})
	}
}

func (l *houseItemLoad) planBinaryTile(pos position.Position, n uint32, ps *otb.PropStream, data []byte) ([]byte, []byte, error) {
	tile, err := l.houseTile(pos)
	if err != nil {
		return nil, nil, err
	}
	tileStart := len(data) - ps.Size() - houseTileHeaderSize
	var roots []houseStoredRoot
	var encoded [][]byte
	for ; n > 0; n-- {
		start := len(data) - ps.Size()
		id, ok := ps.Short()
		if !ok {
			return nil, nil, errors.New("truncated binary item ID")
		}
		clear(l.sleepers)
		item := l.readBinaryItem(ps, id)
		if item == nil {
			return nil, nil, fmt.Errorf("invalid binary item %d", id)
		}
		roots = append(roots, l.storedRoot(tile, id, item))
		encoded = append(encoded, data[start:len(data)-ps.Size()])
	}
	toDepot := l.placeRecoveredRoots(pos, tile, roots)
	original := data[tileStart : len(data)-ps.Size()]
	var install, retain []byte
	var installing, retaining uint32
	for i, root := range roots {
		if tile != nil && (!root.fixed || root.matched) {
			install = append(install, encoded[i]...)
			installing++
		}
		if !toDepot {
			for _, child := range root.recovered {
				var w otb.PropWriteStream
				saveItem(&w, child)
				install = append(install, w.Bytes()...)
				installing++
			}
		} else if len(root.recovered) == 0 {
			retain = append(retain, encoded[i]...)
			retaining++
		}
	}
	if toDepot {
		original = encodeHouseTile(pos, retaining, retain)
	}
	return encodeHouseTile(pos, installing, install), original, nil
}

func encodeHouseTile(pos position.Position, count uint32, data []byte) []byte {
	if count == 0 {
		return nil
	}
	header := binary.LittleEndian.AppendUint16(nil, pos.X)
	header = binary.LittleEndian.AppendUint16(header, pos.Y)
	header = append(header, byte(pos.Z))
	return append(binary.LittleEndian.AppendUint32(header, count), data...)
}

type relationalHouseItem struct {
	item *Item
	root int32
}

func (l *houseItemLoad) readRelationalTree(rows []persist.TileItemRow) (map[int32]relationalHouseItem, error) {
	entries := make(map[int32]relationalHouseItem, len(rows))
	for _, row := range slices.Backward(rows) {
		if _, duplicate := entries[row.SID]; row.SID <= 0 || duplicate {
			return nil, fmt.Errorf("invalid or duplicate SID %d", row.SID)
		}
		if row.ItemType <= 0 || row.ItemType > 65535 {
			return nil, fmt.Errorf("invalid item ID %d at SID %d", row.ItemType, row.SID)
		}
		item := l.g.CreateItem(uint16(row.ItemType), uint16(row.Count))
		if item == nil {
			return nil, fmt.Errorf("unknown item %d at SID %d", row.ItemType, row.SID)
		}
		ps := otb.NewPropStream(row.Attrs)
		if _, ok := l.g.readHouseItemAttrs(item, ps, false); !ok || ps.Size() != 0 || item.SerializationCount() != 0 {
			return nil, fmt.Errorf("invalid attributes at SID %d", row.SID)
		}
		entry := relationalHouseItem{item: item, root: row.SID}
		if row.PID != 0 {
			parent, found := entries[row.PID]
			if !found || !parent.item.IsContainer() {
				return nil, fmt.Errorf("invalid PID %d for SID %d", row.PID, row.SID)
			}
			entry.root = parent.root
		}
		entries[row.SID] = entry
	}
	for _, row := range rows {
		if row.PID != 0 {
			entries[row.PID].item.internalAddThing(entries[row.SID].item)
		}
	}
	return entries, nil
}

func (l *houseItemLoad) planRelationalTile(stored persist.TileRow, rows []persist.TileItemRow) {
	if l.failed != nil {
		return
	}
	if err := l.prepareRelationalTile(stored, rows); err != nil {
		l.fail(fmt.Errorf("tile %s: %w", stored.Pos, err))
	}
}

func (l *houseItemLoad) prepareRelationalTile(stored persist.TileRow, rows []persist.TileItemRow) error {
	tile, err := l.houseTile(stored.Pos)
	if err != nil {
		return err
	}
	rows = houseRowsInLoadOrder(rows)
	entries, err := l.readRelationalTree(rows)
	if err != nil {
		return err
	}
	var roots []houseStoredRoot
	for _, row := range rows {
		if row.TileID != stored.ID {
			return fmt.Errorf("SID %d belongs to tile %d", row.SID, row.TileID)
		}
		if row.PID == 0 {
			roots = append(roots, l.storedRoot(tile, uint16(row.ItemType), entries[row.SID].item))
		}
	}
	toDepot := l.placeRecoveredRoots(stored.Pos, tile, roots)
	var installed []*Item
	dropped := make(map[*Item]bool)
	for _, root := range roots {
		switch {
		case !root.fixed || root.matched:
			installed = append(installed, root.item)
		case toDepot && len(root.recovered) != 0:
			dropped[root.item] = true
		case !toDepot:
			installed = append(installed, root.recovered...)
		}
	}
	if tile != nil && len(installed) != 0 {
		install := rows
		if len(installed) != len(roots) || slices.ContainsFunc(roots, func(root houseStoredRoot) bool {
			return root.fixed && !root.matched
		}) {
			install = promotedHouseRows(rows, entries, installed)
		}
		l.boot.install = append(l.boot.install, func() {
			(&houseItemLoad{g: l.g}).loadRows(install, cyl{t: tile})
		})
	}
	stored.HouseID = l.boot.house.id
	l.boot.replacement.Tiles = append(l.boot.replacement.Tiles, stored)
	for _, row := range rows {
		if !dropped[entries[entries[row.SID].root].item] {
			l.boot.replacement.TileItems = append(l.boot.replacement.TileItems, row)
		}
	}
	return nil
}

func promotedHouseRows(rows []persist.TileItemRow, entries map[int32]relationalHouseItem, roots []*Item) []persist.TileItemRow {
	byItem := make(map[*Item]persist.TileItemRow, len(rows))
	for _, row := range rows {
		byItem[entries[row.SID].item] = row
	}
	newSID := make(map[int32]int32, len(rows))
	var installed []persist.TileItemRow
	add := func(row persist.TileItemRow, pid int32) {
		sid := int32(len(installed) + 1)
		newSID[row.SID] = sid
		row.SID, row.PID = sid, pid
		installed = append(installed, row)
	}
	for _, item := range slices.Backward(roots) {
		add(byItem[item], 0)
	}
	for _, row := range slices.Backward(rows) {
		if pid := newSID[row.PID]; pid != 0 && newSID[row.SID] == 0 {
			add(row, pid)
		}
	}
	return installed
}
