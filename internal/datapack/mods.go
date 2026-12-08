// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"maps"
	"slices"

	"github.com/bitebait/otz/internal/tools"
)

// WithModQuest loads a quest in mod order. On reload it replaces quests with
func (q *Quests) WithModQuest(p *tools.XMLNode, modsLoaded bool) (*Quests, []Warning) {
	var w warner
	last := q.LastID()
	quest := parseQuestNode(p, &w, &last)
	if quest == nil {
		return q, w.list
	}
	out := &Quests{lastID: last, hasID: true}
	if q != nil {
		out.list = slices.Clone(q.list)
		if modsLoaded {
			out.list = slices.DeleteFunc(out.list, func(old *Quest) bool {
				return old.Name == quest.Name
			})
		}
	}
	out.list = append(out.list, quest)
	return out, w.list
}

// WithModOutfit loads a mod outfit with the same per-gender override rule as outfits.xml.
func (o *Outfits) WithModOutfit(p *tools.XMLNode) (*Outfits, []Warning) {
	out := &Outfits{bySex: make(map[uint16]map[uint32]*Outfit)}
	if o != nil {
		out.all = slices.Clone(o.all)
		for sex, byID := range o.bySex {
			out.bySex[sex] = maps.Clone(byID)
		}
	}
	var w warner
	before := len(out.all)
	out.parseOutfitNode(p, &w)
	if len(out.all) == before {
		return o, w.list
	}
	return out, w.list
}

// WithModVocation loads a mod vocation, replacing any entry with the same ID.
func (v *Vocations) WithModVocation(p *tools.XMLNode) (*Vocations, []Warning) {
	var w warner
	vocation := parseVocationNode(p, &w)
	if vocation == nil {
		return v, w.list
	}
	out := &Vocations{byID: make(map[uint32]*Vocation)}
	if v != nil {
		maps.Copy(out.byID, v.byID)
		out.def = v.def
	}
	if out.def == nil {
		out.def = newVocation(0)
	}
	out.byID[vocation.ID] = vocation
	out.ids = slices.Sorted(maps.Keys(out.byID))
	return out, w.list
}

// WithModGroup loads a mod group, replacing any entry with the same ID.
func (g *Groups) WithModGroup(p *tools.XMLNode) (*Groups, []Warning) {
	var w warner
	group := parseGroupNode(p, &w)
	if group == nil {
		return g, w.list
	}
	out := &Groups{byID: make(map[uint32]*Group)}
	if g != nil {
		maps.Copy(out.byID, g.byID)
		out.def = g.def
	}
	if out.def == nil {
		out.def = &Group{}
	}
	out.byID[group.ID] = group
	out.ids = slices.Sorted(maps.Keys(out.byID))
	return out, w.list
}

// WithModChannel returns the catalog and the live-chat update for the changed
// channel. The update is nil on rejection and carries a party name only when
// the mod defines the party channel. Vocations are resolved in mod order.
func (c *Channels) WithModChannel(p *tools.XMLNode, voc *Vocations) (next, changes *Channels, warnings []Warning) {
	out := &Channels{normal: make(map[uint16]*Channel)}
	if c != nil {
		maps.Copy(out.normal, c.normal)
		out.PartyName, out.PartyNameDefined = c.PartyName, c.PartyNameDefined
		out.Private = c.Private
	}
	if voc == nil {
		voc = &Vocations{}
	}
	var w warner
	id, ok := parseChannelNode(p, out, voc, &w)
	if !ok {
		return c, nil, w.list
	}
	out.ids = slices.Sorted(maps.Keys(out.normal))
	changes = &Channels{}
	switch id {
	case ChannelParty:
		changes.PartyName, changes.PartyNameDefined = out.PartyName, true
	case ChannelPrivate:
		changes.Private = out.Private
	default:
		changes.normal = map[uint16]*Channel{id: out.normal[id]}
		changes.ids = []uint16{id}
	}
	return out, changes, w.list
}
