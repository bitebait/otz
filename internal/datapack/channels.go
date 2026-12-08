// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"math"
	"sort"
	"strconv"

	"github.com/bitebait/otz/internal/tools"
)

const (
	ChannelFlagNone    uint16 = 0
	ChannelFlagEnabled uint16 = 1 << 0
	ChannelFlagActive  uint16 = 1 << 1
	ChannelFlagLogged  uint16 = 1 << 2
)

const (
	ChannelGuild   = 0x00
	ChannelParty   = 0x01
	ChannelRVR     = 0x03
	ChannelHelp    = 0x09
	ChannelPrivate = 0xFFFF
)

const channelStaticFlags = ChannelFlagEnabled | ChannelFlagActive

func itoa(v uint32) string { return strconv.FormatUint(uint64(v), 10) }

// Channel defines a chat channel's admission rules, flags, and mute settings.
type Channel struct {
	ID               uint16
	Name             string
	Flags            uint16
	Access, Level    uint32
	ConditionID      int32
	ConditionMessage string
	MutedTicks       int32 // Mute duration in milliseconds, used only when ConditionID is set.
	Vocations        map[int32]bool
}

// HasFlag reports whether all requested channel flag bits are set.
func (c *Channel) HasFlag(value uint16) bool { return c.Flags&value == value }

// CheckVocation tests the vocation restriction and allows all vocations when the list is empty.
func (c *Channel) CheckVocation(vocationID uint32) bool {
	if len(c.Vocations) == 0 {
		return true
	}
	return c.Vocations[int32(vocationID)]
}

// Channels indexes normal channels and holds definitions for special chat channels.
type Channels struct {
	normal           map[uint16]*Channel
	ids              []uint16
	PartyName        string
	PartyNameDefined bool
	Private          *Channel
}

// Len counts normal channels only.
func (c *Channels) Len() int { return len(c.normal) }

// Get looks up a normal channel by ID.
func (c *Channels) Get(id uint16) (*Channel, bool) {
	x, ok := c.normal[id]
	return x, ok
}

// All returns the normal channels in ID order.
func (c *Channels) All() []*Channel {
	out := make([]*Channel, len(c.ids))
	for i, id := range c.ids {
		out[i] = c.normal[id]
	}
	return out
}

// LoadChannels reads channel definitions and resolves vocation restrictions against voc.
func LoadChannels(path string, voc *Vocations) (*Channels, []Warning, error) {
	return XMLLoader(nil).LoadChannels(path, voc)
}

// LoadChannels reads channel definitions with the supplied XML loader.
func (load XMLLoader) LoadChannels(path string, voc *Vocations) (*Channels, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Chat::loadFromXml] Cannot load channels file.",
		"[Error - Chat::loadFromXml] Malformed channels file", "channels")
	if err != nil {
		return nil, w.list, err
	}
	out := &Channels{normal: map[uint16]*Channel{}}
	for _, p := range root.Children {
		parseChannelNode(p, out, voc, &w)
	}
	for id := range out.normal {
		out.ids = append(out.ids, id)
	}
	sort.Slice(out.ids, func(i, j int) bool { return out.ids[i] < out.ids[j] })
	return out, w.list, nil
}

func parseChannelNode(p *tools.XMLNode, out *Channels, voc *Vocations, w *warner) (uint16, bool) {
	if p.Name != "channel" {
		return 0, false
	}
	iv, ok := p.ReadInteger64("id")
	if !ok || iv <= ChannelGuild || iv > math.MaxUint16 {
		w.warn("[Warning - Chat::loadFromXml] Invalid or not specified channel id.")
		return 0, false
	}
	id := uint16(iv)
	if _, dup := out.normal[id]; dup {
		if ov, ok := p.ReadString("override"); !ok || !tools.BooleanString(ov) {
			w.warn("[Warning - Chat::loadFromXml] Duplicated channel with id: %d.", id)
			return 0, false
		}
	}
	name, ok := p.ReadString("name")
	if !ok {
		w.warn("[Warning - Chat::loadFromXml] Missing name for channel with id: %d.", id)
		return 0, false
	}

	flags := channelStaticFlags
	if s, ok := p.ReadString("enabled"); ok && !tools.BooleanString(s) {
		flags &^= ChannelFlagEnabled
	}
	if s, ok := p.ReadString("active"); ok && !tools.BooleanString(s) {
		flags &^= ChannelFlagActive
	}
	s, ok := p.ReadString("logged")
	if !ok {
		s, ok = p.ReadString("log")
	}
	if ok && tools.BooleanString(s) {
		flags |= ChannelFlagLogged
	}

	var access uint32
	if v, ok := p.ReadInteger("access"); ok {
		access = uint32(v)
	}
	level := uint32(1)
	if v, ok := p.ReadInteger("level"); ok {
		level = uint32(v)
	}

	conditionID := int32(-1)
	conditionMessage := "You are muted."
	var mutedTicks int32
	if seconds, ok := p.ReadInteger64("muted"); ok {
		conditionID = 2
		if seconds > math.MaxInt32/1000 {
			mutedTicks = math.MaxInt32
		} else {
			mutedTicks = int32(max(0, seconds) * 1000)
		}
		if c, ok := p.ReadInteger("conditionId"); ok {
			conditionID = c
			if conditionID < 2 {
				w.warn("[Warning - Chat::parseChannelNode] Using reserved muted condition sub id (%d)", conditionID)
			}
		}
		if s, ok := p.ReadString("conditionMessage"); ok {
			conditionMessage = s
		}
	}

	if voc == nil {
		voc = &Vocations{}
	}
	// compat:xml:data/XML/channels.xml|channels/channel/vocation
	vocMap := map[int32]bool{}
	var vocNames []string
	for _, t := range p.Children {
		if errStr, ok := voc.ParseVocationNode(t, vocMap, &vocNames, func(m string) { w.warn("%s", m) }); !ok {
			w.warn("[Warning - Chat::loadFromXml] %s", errStr)
		}
	}
	var vocations map[int32]bool
	if len(vocMap) > 0 {
		vocations = vocMap
	}

	switch id {
	case ChannelParty:
		out.PartyName, out.PartyNameDefined = name, true
	case ChannelPrivate:
		out.Private = &Channel{ID: ChannelPrivate, Name: name, Flags: flags, Level: 1, ConditionID: -1}
	default:
		out.normal[id] = &Channel{ID: id, Name: name, Flags: flags, Access: access, Level: level,
			ConditionID: conditionID, ConditionMessage: conditionMessage, MutedTicks: mutedTicks, Vocations: vocations}
	}
	return id, true
}

func strconvItoa(i int) string { return strconv.Itoa(i) }
