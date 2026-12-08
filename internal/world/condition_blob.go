// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"encoding/binary"
	"math"
	"slices"

	"github.com/bitebait/otz/internal/enums"
)

const (
	conditionAttrDelayed      = 8
	conditionAttrOwner        = 9
	conditionAttrIntervalData = 10
	conditionAttrPeriodDamage = 25
	conditionAttrEnd          = 254
)

type storedCondition struct {
	raw    []byte
	active *activeCondition
	tail   bool
}

// Condition headers use signed 32-bit values. The raw outfit occupies ten bytes including padding.
const outfitBlobSize = 10

var conditionHeader = [...]byte{1, 2, 3, 26, 27}

const conditionHeaderSize = len(conditionHeader) * 5

// The C++ factory reads the five ordered header pairs before the body.
func validConditionHeader(blob []byte) bool {
	if len(blob) < conditionHeaderSize || !supportedCondition(binary.LittleEndian.Uint32(blob[1:5])) {
		return false
	}
	for i, tag := range conditionHeader {
		if blob[i*5] != tag {
			return false
		}
	}
	return true
}

// The validated header supplies the factory type before body attributes can override values.
func readConditionHeader(blob []byte) ConditionSpec {
	s := ConditionSpec{
		Type:  binary.LittleEndian.Uint32(blob[1:]),
		ID:    enums.ConditionId(binary.LittleEndian.Uint32(blob[6:])),
		Buff:  binary.LittleEndian.Uint32(blob[16:]) != 0,
		SubID: binary.LittleEndian.Uint32(blob[21:]),
	}
	if isDamageCondition(s.Type) {
		s.Damage = &DamageSpec{}
	} else {
		s.Ticks = int32(binary.LittleEndian.Uint32(blob[11:]))
	}
	return s
}

func readCondition(blob []byte) (int, ConditionSpec, bool) {
	s := readConditionHeader(blob)
	var count [28]int
	for _, tag := range conditionHeader {
		count[tag] = 1
	}
	var end bool
	i := conditionHeaderSize
	for i < len(blob) {
		tag := blob[i]
		i++
		if tag == conditionAttrEnd {
			end = true
			break
		}
		var width int
		switch tag {
		case conditionAttrDelayed:
			width = 1
		case conditionAttrIntervalData:
			width = 12
		case 24:
			width = outfitBlobSize
		default:
			if tag == 0 || tag > 27 {
				return 0, s, false
			}
			width = 4
		}
		if len(blob)-i < width {
			return 0, s, false
		}
		count[tag]++
		data := blob[i : i+width]
		if width == 4 {
			readConditionScalar(&s, tag, binary.LittleEndian.Uint32(data), count[tag]-1)
		} else {
			readConditionExtra(&s, tag, data)
		}
		i += width
	}
	// Unserialize accepts a clean EOF after an attribute value.
	if !end && s.Type != conditionAttributes && !isDamageCondition(s.Type) {
		return 0, s, false
	}
	known := conditionTagsAllowed(s.Type, &count)
	for _, tag := range conditionHeader {
		// Body ticks override header ticks.
		if count[tag] != 1 && !(tag == 3 && s.Type == conditionAttributes) {
			known = false
		}
	}
	if s.Type == conditionAttributes && (count[22] > len(s.Skills) || count[23] > len(s.Stats)) {
		known = false // Overflow stays opaque to keep both vectors within their constructor bounds.
	}
	if s.Type == conditionLight && s.LightLevel == 0 {
		known = false
	}
	if s.Type == conditionRegeneration { // Missing regeneration periods default to 1000 ms.
		if count[4] == 0 {
			s.HealthTicks = 1000
		}
		if count[6] == 0 {
			s.ManaTicks = 1000
		}
	}
	return i, s, known
}

func readConditionScalar(s *ConditionSpec, tag byte, v uint32, index int) {
	switch tag {
	case 1:
		s.Type = v
	case 2:
		s.ID = enums.ConditionId(v)
	case 3:
		// Damage conditions accumulate their duration from intervals.
		if s.Damage == nil {
			s.Ticks = int32(v)
		}
	case 4:
		s.HealthTicks = v
	case 5:
		s.HealthGain = v
	case 6:
		s.ManaTicks = v
	case 7:
		s.ManaGain = v
	case conditionAttrOwner:
		s.Owner = v
	case conditionAttrPeriodDamage:
		if s.Damage != nil {
			s.Damage.Period = int32(v)
		}
	case 11:
		s.SpeedDelta = int32(v)
	case 12:
		s.MinA = math.Float32frombits(v)
	case 13:
		s.MinB = math.Float32frombits(v)
	case 14:
		s.MaxA = math.Float32frombits(v)
	case 15:
		s.MaxB = math.Float32frombits(v)
	case 16:
		s.LightColor = v
	case 17:
		s.LightLevel = v
	case 20:
		s.SoulTicks = v
	case 21:
		s.SoulGain = v
	case 22:
		if index < len(s.Skills) {
			s.Skills[index] = int32(v)
		}
	case 23:
		if index < len(s.Stats) {
			s.Stats[index] = int32(v)
		}
	case 26:
		s.Buff = v != 0
	case 27:
		s.SubID = v
	}
}

func readConditionExtra(s *ConditionSpec, tag byte, blob []byte) {
	switch {
	case tag == conditionAttrDelayed:
		s.Delayed = blob[0] != 0
	case tag == conditionAttrIntervalData && s.Damage != nil:
		// IntervalInfo stores three little-endian int32 values. Time left and interval are milliseconds.
		e := damageEntry{
			timeLeft: int32(binary.LittleEndian.Uint32(blob)),
			value:    int32(binary.LittleEndian.Uint32(blob[4:])),
			interval: int32(binary.LittleEndian.Uint32(blob[8:])),
		}
		s.Damage.savedList = append(s.Damage.savedList, e)
		if s.Ticks != -1 {
			s.Ticks += e.interval
		}
	case tag == 24:
		s.Outfits = append(s.Outfits, enums.Outfit{
			LookType: binary.LittleEndian.Uint16(blob), LookTypeEx: binary.LittleEndian.Uint16(blob[2:]),
			LookHead: blob[4], LookBody: blob[5], LookLegs: blob[6], LookFeet: blob[7], LookAddons: blob[8],
		})
	}
}

func conditionTagsAllowed(typ uint32, count *[28]int) bool {
	var scalars, repeated []byte
	switch {
	case isDamageCondition(typ):
		scalars, repeated = []byte{conditionAttrDelayed, conditionAttrOwner, conditionAttrPeriodDamage}, []byte{conditionAttrIntervalData}
	case typ == conditionLight:
		scalars = []byte{16, 17, 18, 19}
	case typ == conditionHaste || typ == conditionParalyze:
		scalars, repeated = []byte{11, 12, 13, 14, 15}, []byte{24}
	case typ == conditionOutfit:
		repeated = []byte{24}
	case typ == conditionRegeneration:
		scalars = []byte{4, 5, 6, 7}
	case typ == conditionSoul:
		scalars = []byte{20, 21}
	case typ == conditionAttributes:
		repeated = []byte{22, 23}
	}
	for tag, n := range count {
		if n == 0 {
			continue
		}
		switch byte(tag) {
		case 1, 2, 3, 26, 27:
			continue
		}
		switch {
		case slices.Contains(scalars, byte(tag)):
			if n != 1 {
				return false
			}
		case slices.Contains(repeated, byte(tag)):
		default:
			return false
		}
	}
	return true
}

func (a *activeCondition) persistable() bool {
	return (a.Ticks > 0 && a.ID != enums.CONDITIONID_COMBAT) || a.Type == conditionGamemaster
}

func (a *activeCondition) appendBlob(blob []byte) []byte {
	attr := func(tag byte, v uint32) {
		blob = binary.LittleEndian.AppendUint32(append(blob, tag), v)
	}
	outfits := func() {
		for _, o := range a.Outfits {
			blob = append(blob, 24)
			blob = binary.LittleEndian.AppendUint16(blob, o.LookType)
			blob = binary.LittleEndian.AppendUint16(blob, o.LookTypeEx)
			blob = append(blob, o.LookHead, o.LookBody, o.LookLegs, o.LookFeet, o.LookAddons, 0)
		}
	}
	attr(1, a.Type)
	attr(2, uint32(a.ID))
	attr(3, uint32(a.Ticks))
	var buff uint32
	if a.Buff {
		buff = 1
	}
	attr(26, buff)
	attr(27, a.SubID)
	if a.dmg != nil {
		delayed := byte(0)
		if a.dmg.delayed {
			delayed = 1
		}
		blob = append(blob, conditionAttrDelayed, delayed)
		attr(conditionAttrPeriodDamage, uint32(a.dmg.period))
		attr(conditionAttrOwner, a.dmg.owner)
		for _, e := range a.dmg.list {
			attr(conditionAttrIntervalData, uint32(e.timeLeft))
			blob = binary.LittleEndian.AppendUint32(blob, uint32(e.value))
			blob = binary.LittleEndian.AppendUint32(blob, uint32(e.interval))
		}
	}
	switch a.Type {
	case conditionLight:
		attr(16, a.LightColor)
		attr(17, a.LightLevel)
		attr(18, a.lightTicks)
		attr(19, a.lightInterval)
	case conditionHaste, conditionParalyze: // Speed serialization writes the outfit before the speed fields.
		outfits()
		attr(11, uint32(a.SpeedDelta))
		attr(12, math.Float32bits(a.MinA))
		attr(13, math.Float32bits(a.MinB))
		attr(14, math.Float32bits(a.MaxA))
		attr(15, math.Float32bits(a.MaxB))
	case conditionOutfit:
		outfits()
	case conditionRegeneration:
		attr(4, a.HealthTicks)
		attr(5, a.HealthGain)
		attr(6, a.ManaTicks)
		attr(7, a.ManaGain)
	case conditionSoul:
		attr(21, a.SoulGain)
		attr(20, a.SoulTicks)
	case conditionAttributes:
		for _, v := range a.Skills {
			attr(22, uint32(v))
		}
		for _, v := range a.Stats {
			attr(23, uint32(v))
		}
	}
	return append(blob, conditionAttrEnd)
}

func (p *Player) restoreConditions() {
	if p.conditionsRestored || p.rec == nil {
		return
	}
	blob := p.rec.Conditions
	for validConditionHeader(blob) {
		n, spec, known := readCondition(blob)
		if n == 0 {
			p.storedConditions = append(p.storedConditions, storedCondition{raw: blob, tail: true})
			break
		}
		raw := blob[:n]
		blob = blob[n:]
		if !known {
			p.storedConditions = append(p.storedConditions, storedCondition{raw: raw})
			continue
		}
		// Muting can expire offline based on elapsed time without decrementing stored ticks.
		if spec.Type == conditionMuted && int64(spec.Ticks)-(p.g.nowSeconds()-int64(p.lastLogout))*1000 <= 0 {
			continue
		}
		if a, ok := p.addCondition(spec); ok && slices.Contains(p.conditions, a) {
			p.storedConditions = append(p.storedConditions, storedCondition{active: a})
		}
	}
	p.conditionsRestored = true
}

func (p *Player) conditionBlob() []byte {
	active := make(map[*activeCondition]bool, len(p.conditions))
	for _, a := range p.conditions {
		active[a] = a.persistable()
	}
	var blob, tail []byte
	for _, r := range p.storedConditions {
		switch {
		case r.tail:
			tail = r.raw
		case r.raw != nil:
			blob = append(blob, r.raw...)
		case active[r.active]:
			blob = r.active.appendBlob(blob)
			delete(active, r.active)
		}
	}
	for _, a := range p.conditions {
		if active[a] {
			blob = a.appendBlob(blob)
		}
	}
	return append(blob, tail...)
}
