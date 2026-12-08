// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"math"

	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

const (
	HouseSyncNone   = 0
	HouseSyncName   = 1 << 0
	HouseSyncTown   = 1 << 1
	HouseSyncSize   = 1 << 2
	HouseSyncGuild  = 1 << 3
	HouseSyncPrice  = 1 << 4
	HouseSyncRent   = 1 << 5
	HouseSyncUpdate = 1 << 6
)

// HouseDefaultName is the fallback for a house without a configured name.
const HouseDefaultName = "Forgotten headquarter (Flat 1, Area 42)"

// RentPeriod represents how often house rent is due, including no collection schedule.
type RentPeriod int

const (
	RentPeriodDaily RentPeriod = iota
	RentPeriodWeekly
	RentPeriodMonthly
	RentPeriodYearly
	RentPeriodNever
)

// ParseRentPeriod parses a rent schedule and disables collection for an unknown name.
func ParseRentPeriod(s string) RentPeriod {
	switch tools.AsLowerCaseString(s) {
	case "yearly":
		return RentPeriodYearly
	case "monthly":
		return RentPeriodMonthly
	case "weekly":
		return RentPeriodWeekly
	case "daily":
		return RentPeriodDaily
	}
	return RentPeriodNever
}

// HouseDef holds the merged metadata for a map house and records which XML fields were supplied.
type HouseDef struct {
	ID        uint32
	Entry     position.Position
	Name      string
	TownID    uint32
	Size      uint32
	Guild     bool
	Rent      uint32
	HasName   bool
	HasTown   bool
	HasSize   bool
	HasGuild  bool
	SyncFlags int
}

// HouseNode holds one house entry and tracks which entry coordinates and rent were supplied.
type HouseNode struct {
	HouseDef
	HasEntryX bool
	HasEntryY bool
	HasEntryZ bool
	HasRent   bool
}

// HousePricing controls how tile price and configured rent contribute to the house price and upkeep.
type HousePricing struct {
	PricePerSquare int32
	RentAsPrice    bool
	PriceAsRent    bool
}

// PriceAndRent applies the pricing policy to the house's rent and number of tiles.
func (h *HouseDef) PriceAndRent(tiles uint32, p HousePricing) (price, rent uint32) {
	return housePriceAndRent(tiles, h.Rent, p)
}

// HousePriceChanged compares the old and new config values as uint32.
func HousePriceChanged(oldPerSquare, newPerSquare int32) bool {
	return uint32(oldPerSquare) != uint32(newPerSquare)
}

// ReloadHousePrice applies the current rent with the same precedence as at startup.
func ReloadHousePrice(tiles, _, curRent uint32, p HousePricing) (price, rent uint32) {
	return housePriceAndRent(tiles, curRent, p)
}

func housePriceAndRent(tiles, rent uint32, p HousePricing) (uint32, uint32) {
	value := uint64(tiles) * uint64(max(0, p.PricePerSquare))
	price := uint32(min(value, math.MaxUint32))
	if p.RentAsPrice && rent != 0 {
		price = rent
	}
	if p.PriceAsRent {
		rent = price
	}
	return price, rent
}

// Houses holds house definitions in load order.
type Houses struct {
	List []*HouseDef
}

// ByID looks up a house and prefers the last definition for a duplicate ID.
func (h *Houses) ByID(id uint32) (*HouseDef, bool) {
	for i := len(h.List) - 1; i >= 0; i-- {
		if h.List[i].ID == id {
			return h.List[i], true
		}
	}
	return nil, false
}

func (h *HouseDef) currentName() string {
	if h.HasName {
		return h.Name
	}
	return HouseDefaultName
}

// Duplicate house IDs update only the fields present in the later entry.

// A fatal entry returns the houses already loaded so the caller can keep them.

// LoadHouses merges definitions with the same ID and returns the records loaded before any fatal error.
func LoadHouses(path string) (*Houses, []Warning, error) {
	nodes, warns, err := LoadHouseNodes(path)
	var w warner
	out := &Houses{}
	byID := map[uint32]*HouseDef{}
	for _, node := range nodes {
		h := byID[node.ID]
		if h == nil {
			h = &HouseDef{ID: node.ID, SyncFlags: houseInitialSyncFlags}
			byID[h.ID] = h
			out.List = append(out.List, h)
		}
		h.Entry = node.Entry
		if h.Entry.X == 0 || h.Entry.Y == 0 {
			w.warn("[Warning - Houses::loadFromXml] House entry not set for: %s (%d)", h.currentName(), int32(node.ID))
		}
		if node.HasName {
			h.Name, h.HasName = node.Name, true
		}
		if node.HasTown {
			h.TownID, h.HasTown = node.TownID, true
		}
		if node.HasSize {
			h.Size, h.HasSize = node.Size, true
		}
		if node.HasGuild {
			h.Guild, h.HasGuild = node.Guild, true
		}
		h.SyncFlags &= node.SyncFlags
		h.Rent = node.Rent
	}
	return out, append(w.list, warns...), err
}

const houseInitialSyncFlags = HouseSyncName | HouseSyncTown | HouseSyncSize | HouseSyncPrice | HouseSyncRent | HouseSyncGuild

// LoadHouseNodes reads house entries individually so callers can apply them in XML order.
func LoadHouseNodes(path string) ([]HouseNode, []Warning, error) {
	return XMLLoader(nil).LoadHouseNodes(path)
}

// LoadHouseNodes uses the supplied XML loader and preserves each entry's explicitly present fields.
func (load XMLLoader) LoadHouseNodes(path string) ([]HouseNode, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Houses::loadFromXml] Cannot load houses file.",
		"[Error - Houses::loadFromXml] Malformed houses file.", "houses")
	if err != nil {
		return nil, w.list, err
	}
	var out []HouseNode
	for _, n := range root.Children {
		if n.Name != "house" {
			continue
		}
		id, ok := n.ReadInteger("houseid")
		if !ok {
			w.warn("[Error - Houses::loadFromXml] Could not read houseId")
			return out, w.list, &XMLContentError{Path: path, Line: n.Line, Msg: "Could not read houseId"}
		}
		h := HouseNode{HouseDef: HouseDef{ID: uint32(id), SyncFlags: houseInitialSyncFlags}}

		x, hasX := n.ReadInteger("entryx")
		y, hasY := n.ReadInteger("entryy")
		z, hasZ := n.ReadInteger("entryz")
		h.Entry = position.New(uint16(x), uint16(y), uint16(z))
		h.HasEntryX, h.HasEntryY, h.HasEntryZ = hasX, hasY, hasZ
		if s, ok := n.ReadString("name"); ok {
			h.Name, h.HasName = s, true
		} else {
			h.SyncFlags &^= HouseSyncName
		}
		if v, ok := n.ReadInteger("townid"); ok {
			h.TownID, h.HasTown = uint32(v), true
		} else {
			h.SyncFlags &^= HouseSyncTown
		}
		if v, ok := n.ReadInteger("size"); ok {
			h.Size, h.HasSize = uint32(v), true
		} else {
			h.SyncFlags &^= HouseSyncSize
		}
		if s, ok := n.ReadString("guildhall"); ok {
			h.Guild, h.HasGuild = tools.BooleanString(s), true
		} else {
			h.SyncFlags &^= HouseSyncGuild
		}
		if v, ok := n.ReadInteger("rent"); ok {
			h.Rent, h.HasRent = uint32(v), true
		}
		out = append(out, h)
	}
	return out, w.list, nil
}

// XMLContentError identifies invalid datapack content by source file and line.
type XMLContentError struct {
	Path string
	Line int
	Msg  string
}

// Error formats the XML content diagnostic with its file and line.
func (e *XMLContentError) Error() string {
	return e.Path + ": line " + strconvItoa(e.Line) + ": " + e.Msg
}
