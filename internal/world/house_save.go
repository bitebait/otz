// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/persist"
)

const (
	houseSaveMeta uint8 = 1 << iota
	houseSaveItems
)

const (
	houseRows uint8 = iota
	houseBlob
	houseTileBlobs
)

type houseSaveDigest struct {
	metaHash, itemsHash [sha256.Size]byte
	valid               uint8
}

type houseSaveDigestCut struct {
	house      *House
	generation uint64
	sent       houseSaveDigest
	migration  bool
}

type houseSaveScope struct {
	worldID int32
	format  persist.HouseItemsFormat
	layout  uint8
}

func (h *House) invalidateSave() {
	h.lastSaved.valid = 0
	h.saveGeneration++
}

func (h *House) setPending(pending bool) {
	if h.pending != pending {
		h.invalidateSave()
		h.pending = pending
	}
}

func (g *Game) invalidateHouseSaves() {
	if g.Houses != nil {
		for _, h := range g.Houses.m {
			h.invalidateSave()
		}
	}
}

func (g *Game) invalidateHouseSave(id uint32) {
	if h := g.Houses.Get(id, false); h != nil {
		h.invalidateSave()
	}
}

func (g *Game) invalidateTransferHouses(houses []persist.TransferHouse) {
	for _, h := range houses {
		g.invalidateHouseSave(h.ID)
	}
}

func (g *Game) refreshHouseSaveScope() houseSaveScope {
	scope := houseSaveScope{worldID: g.cfgNum(config.WorldId), format: g.houseItemsFormat()}
	if scope.format == persist.HouseItemsBinary {
		scope.layout = houseBlob
		if g.tileBasedHouseStorage() {
			scope.layout = houseTileBlobs
		}
	}
	if g.saves.houseScope != scope {
		g.invalidateHouseSaves()
		g.saves.houseScope = scope
	}
	return scope
}

func (g *Game) snapshotHouseChanges(batch *persist.WorldSaveBatch, owners *savedOwners) {
	if batch.HouseItems == persist.HouseItemsDisabled {
		return
	}
	batch.HouseItemUpdates = &persist.HouseItemUpdates{}
	snapshot := houseSaveSnapshot{scope: owners.houseScope}
	for _, id := range g.Houses.IDs() {
		h := g.Houses.Get(id, false)
		if h.quarantined {
			batch.PreserveHouses = append(batch.PreserveHouses, persist.PreservedHouse{ID: h.id, Positions: h.tilePositions()})
			continue
		}
		sent := snapshot.appendChanges(g, h, batch, owners)
		if sent.valid != 0 {
			owners.houseCuts = append(owners.houseCuts, houseSaveDigestCut{
				house: h, generation: h.saveGeneration, sent: sent,
				migration: sent.valid&houseSaveItems != 0 && snapshot.scope.layout == houseRows && len(h.legacyTiles) != 0,
			})
		}
	}
}

type houseSaveSnapshot struct {
	scope houseSaveScope
	bytes []byte
	lists []persist.HouseAccessList
	items persist.TransferHouseItems
}

func (s *houseSaveSnapshot) appendChanges(g *Game, h *House, batch *persist.WorldSaveBatch, owners *savedOwners) houseSaveDigest {
	var sent houseSaveDigest
	if !h.pending {
		start := len(s.lists)
		rec := h.recordWithLists(s.lists)
		s.lists = rec.Lists
		rec.Lists = slices.Clip(s.lists[start:])
		s.bytes = encodeHouseMeta(s.bytes[:0], rec)
		sent.metaHash = sha256.Sum256(s.bytes)
		if h.lastSaved.valid&houseSaveMeta == 0 || sent.metaHash != h.lastSaved.metaHash {
			sent.valid |= houseSaveMeta
			batch.Houses = append(batch.Houses, rec)
		} else {
			clear(s.lists[start:])
			s.lists = s.lists[:start]
		}
	}

	// Keep sent rows in the backing arrays and reuse only the omitted suffix.
	prev := s.items
	if s.scope.layout == houseRows {
		s.items.Tiles, s.items.TileItems = appendHouseRows(prev.Tiles, prev.TileItems, h)
	} else {
		s.items.HouseBlobs = appendHouseBlobs(prev.HouseBlobs, h, s.scope.layout == houseTileBlobs)
	}
	items := persist.TransferHouseItems{
		Format:     s.scope.format,
		Tiles:      slices.Clip(s.items.Tiles[len(prev.Tiles):]),
		TileItems:  slices.Clip(s.items.TileItems[len(prev.TileItems):]),
		HouseBlobs: slices.Clip(s.items.HouseBlobs[len(prev.HouseBlobs):]),
	}
	s.bytes = encodeHouseItems(s.bytes[:0], s.scope.layout, items)
	sent.itemsHash = sha256.Sum256(s.bytes)
	key := durableKey{house: true, id: h.id}
	migrate := s.scope.layout == houseRows && len(h.legacyTiles) != 0
	if h.lastSaved.valid&houseSaveItems == 0 || sent.itemsHash != h.lastSaved.itemsHash ||
		migrate || g.saves.durable.needsItemSave(key) {
		sent.valid |= houseSaveItems
		change := persist.TransferHouse{ID: h.id, Items: items}
		if migrate {
			change.LegacyTileIDs = maps.Clone(h.legacyTiles)
		}
		batch.HouseItemUpdates.Houses = append(batch.HouseItemUpdates.Houses, change)
		owners.keys[key] = true
	} else {
		clear(items.TileItems)
		clear(items.HouseBlobs)
		s.items.Tiles = s.items.Tiles[:len(prev.Tiles)]
		s.items.TileItems = s.items.TileItems[:len(prev.TileItems)]
		s.items.HouseBlobs = s.items.HouseBlobs[:len(prev.HouseBlobs)]
	}
	return sent
}

func (g *Game) settleHouseSaves(cuts []houseSaveDigestCut) {
	for _, cut := range cuts {
		h := cut.house
		if g.Houses.Get(h.id, false) != h || h.saveGeneration != cut.generation {
			continue
		}
		if cut.sent.valid&houseSaveMeta != 0 {
			h.lastSaved.metaHash = cut.sent.metaHash
		}
		if cut.sent.valid&houseSaveItems != 0 {
			h.lastSaved.itemsHash = cut.sent.itemsHash
			if cut.migration {
				h.legacyTiles = nil
			}
		}
		h.lastSaved.valid |= cut.sent.valid
	}
}

func encodeHouseMeta(dst []byte, rec persist.HouseRecord) []byte {
	dst = append(dst, "OTZ/house-save/meta/v1\x00"...)
	dst = binary.LittleEndian.AppendUint32(dst, rec.ID)
	dst = binary.LittleEndian.AppendUint32(dst, rec.Owner)
	dst = binary.LittleEndian.AppendUint32(dst, rec.Warnings)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(rec.Paid))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(rec.LastWarning))
	// recordWithLists already omits empty lists in the same order as the writer.
	dst = binary.LittleEndian.AppendUint64(dst, uint64(len(rec.Lists)))
	for _, list := range rec.Lists {
		dst = binary.LittleEndian.AppendUint32(dst, list.ListID)
		dst = binary.LittleEndian.AppendUint64(dst, uint64(len(list.Text)))
		dst = append(dst, list.Text...)
	}
	return dst
}

func encodeHouseItems(dst []byte, layout uint8, items persist.TransferHouseItems) []byte {
	dst = append(dst, "OTZ/house-save/items/v1\x00"...)
	dst = append(dst, uint8(items.Format), layout)
	if layout != houseRows {
		dst = binary.LittleEndian.AppendUint64(dst, uint64(len(items.HouseBlobs)))
		for _, blob := range items.HouseBlobs {
			dst = binary.LittleEndian.AppendUint64(dst, uint64(len(blob.Data)))
			dst = append(dst, blob.Data...)
		}
		return dst
	}

	dst = binary.LittleEndian.AppendUint64(dst, uint64(len(items.Tiles)))
	rows := items.TileItems
	for _, tile := range items.Tiles {
		dst = binary.LittleEndian.AppendUint16(dst, tile.Pos.X)
		dst = binary.LittleEndian.AppendUint16(dst, tile.Pos.Y)
		dst = binary.LittleEndian.AppendUint16(dst, tile.Pos.Z)
		n := 0
		for n < len(rows) && rows[n].TileID == tile.ID {
			n++
		}
		dst = binary.LittleEndian.AppendUint64(dst, uint64(n))
		for _, item := range rows[:n] {
			dst = binary.LittleEndian.AppendUint32(dst, uint32(item.SID))
			dst = binary.LittleEndian.AppendUint32(dst, uint32(item.PID))
			dst = binary.LittleEndian.AppendUint32(dst, uint32(item.ItemType))
			dst = binary.LittleEndian.AppendUint32(dst, uint32(item.Count))
			dst = binary.LittleEndian.AppendUint64(dst, uint64(len(item.Attrs)))
			dst = append(dst, item.Attrs...)
		}
		rows = rows[n:]
	}
	return dst
}
