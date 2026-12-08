// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"sort"

	"github.com/bitebait/otz/internal/tools"
)

// Group attributes narrow to the original integer widths.
type Group struct {
	ID                      uint32
	Name, FullName          string
	ViolationReasons        uint8
	NameViolationFlags      int16
	StatementViolationFlags int16
	Access, GhostAccess     uint16
	Outfit                  uint16
	DepotLimitValue         uint32
	MaxVipsValue            uint32
	Flags, CustomFlags      uint64
}

// HasFlag tests a standard privilege by its bit index.
func (g *Group) HasFlag(value uint64) bool { return value < 64 && g.Flags&(uint64(1)<<value) != 0 }

// HasCustomFlag tests a custom privilege by its bit index.
func (g *Group) HasCustomFlag(value uint64) bool {
	return value < 64 && g.CustomFlags&(uint64(1)<<value) != 0
}

// DepotLimit uses the group's override if set, otherwise the account-tier default.
func (g *Group) DepotLimit(premium bool) uint32 {
	if g.DepotLimitValue > 0 {
		return g.DepotLimitValue
	}
	if premium {
		return 1000
	}
	return 500
}

// MaxVips uses the group's override if set, otherwise the nonnegative account-tier limit.
func (g *Group) MaxVips(premium bool, vipDefault, vipDefaultPremium int32) uint32 {
	if g.MaxVipsValue > 0 {
		return g.MaxVipsValue
	}
	if premium {
		return uint32(max(0, vipDefaultPremium))
	}
	return uint32(max(0, vipDefault))
}

// Groups indexes player permission groups by ID and provides a fallback group.
type Groups struct {
	byID map[uint32]*Group
	ids  []uint32
	def  *Group
}

// Len counts the groups registered in the loaded definitions.
func (g *Groups) Len() int { return len(g.byID) }

// IDs returns an independent copy of the group IDs.
func (g *Groups) IDs() []uint32 { return append([]uint32(nil), g.ids...) }

// Lookup retrieves a registered group without applying the fallback.
func (g *Groups) Lookup(id uint32) (*Group, bool) {
	x, ok := g.byID[id]
	return x, ok
}

// Get retrieves a group by ID, falling back to the default group when absent.
func (g *Groups) Get(id uint32) *Group {
	if x, ok := g.byID[id]; ok {
		return x
	}
	return g.def
}

// IDByName returns the group ID using case-insensitive matching, or -1 if it is absent.
func (g *Groups) IDByName(name string) int32 {
	for _, id := range g.ids {
		if tools.AsLowerCaseString(g.byID[id].Name) == tools.AsLowerCaseString(name) {
			return int32(id)
		}
	}
	return -1
}

// LoadGroups reads the group and privilege definitions from an XML file.
func LoadGroups(path string) (*Groups, []Warning, error) {
	return XMLLoader(nil).LoadGroups(path)
}

// LoadGroups reads group and privilege definitions with the supplied XML loader.
func (load XMLLoader) LoadGroups(path string) (*Groups, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Groups::loadFromXml] Cannot load groups file.",
		"[Error - Groups::loadFromXml] Malformed groups file.", "groups")
	if err != nil {
		return nil, w.list, err
	}
	out := &Groups{byID: map[uint32]*Group{}, def: &Group{}}
	for _, p := range root.Children {
		if g := parseGroupNode(p, &w); g != nil {
			out.byID[g.ID] = g
		}
	}
	for id := range out.byID {
		out.ids = append(out.ids, id)
	}
	sort.Slice(out.ids, func(i, j int) bool { return out.ids[i] < out.ids[j] })
	return out, w.list, nil
}

func parseGroupNode(p *tools.XMLNode, w *warner) *Group {
	if p.Name != "group" {
		return nil
	}
	id, ok := p.ReadInteger("id")
	if !ok {
		w.warn("[Warning - Groups::parseGroupNode] Missing group id.")
		return nil
	}
	g := &Group{ID: uint32(id)}
	if s, ok := p.ReadString("name"); ok {
		g.FullName = s
		g.Name = tools.AsLowerCaseString(s)
	}
	if v, ok := p.ReadInteger64("flags"); ok {
		g.Flags = uint64(v)
	}
	if v, ok := p.ReadInteger64("customFlags"); ok {
		g.CustomFlags = uint64(v)
	}
	if v, ok := p.ReadInteger("access"); ok {
		g.Access = uint16(v)
	}
	if v, ok := p.ReadInteger("ghostAccess"); ok {
		g.GhostAccess = uint16(v)
	} else {
		g.GhostAccess = g.Access
	}
	if v, ok := p.ReadInteger("violationReasons"); ok {
		g.ViolationReasons = uint8(v)
	}
	if v, ok := p.ReadInteger("nameViolationFlags"); ok {
		g.NameViolationFlags = int16(uint8(v))
	}
	if v, ok := p.ReadInteger("statementViolationFlags"); ok {
		g.StatementViolationFlags = int16(uint8(v))
	}
	if v, ok := p.ReadInteger("depotLimit"); ok {
		g.DepotLimitValue = uint32(max(0, v))
	}
	if v, ok := p.ReadInteger("maxVips"); ok {
		g.MaxVipsValue = uint32(max(0, v))
	}
	if v, ok := p.ReadInteger("outfit"); ok {
		g.Outfit = uint16(v)
	}
	return g
}
