// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"sort"
	"strconv"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

const (
	storageOutfitsStart   = 10000000 + 1000
	storageOutfitsSize    = 500
	storageOutfitsIDStart = 10000000 + 1500
	storageOutfitsIDSize  = 500
)

// OutfitInfo describes an outfit option shown to the client.
type OutfitInfo struct {
	LookType uint16
	Name     string
	Addons   uint8
}

func (p *Player) setSex(sex uint16) {
	outfits := p.g.Outfits
	refresh := p.sex != sex && outfits != nil
	if refresh && p.outfitAttributes {
		p.applyOutfitAttributes(outfits.OutfitID(uint32(p.defaultOutfit.LookType)), true)
	}
	p.sex = sex
	if outfits == nil {
		return
	}
	for _, o := range outfits.ForSex(sex) {
		if o.IsDefault {
			p.addOutfit(o.OutfitID, uint32(o.Addons))
		}
	}
	if refresh {
		p.updateOutfitAttributes()
	}
}

// Outfit removal uses the old outfit without rechecking addon requirements.
func (p *Player) applyOutfitAttributes(outfitID uint32, remove bool) bool {
	if p.g.Outfits == nil || p.g.PlayerByID(p.id) != p {
		return false
	}
	o, ok := p.g.Outfits.ByIDAndSex(outfitID, p.sex)
	if !ok {
		return false
	}
	addons := uint16(p.defaultOutfit.LookAddons)
	if !remove && uint16(o.Requirement) != addons && (o.Requirement != datapack.RequirementAny || addons == 0) {
		return false
	}
	p.g.applyWearableAbilities(p, &items.Abilities{
		Invisible: o.Invisible, ManaShield: o.ManaShield, Regeneration: o.Regeneration,
		Speed: o.Speed, ConditionSuppressions: o.ConditionSuppressions,
		HealthGain: o.HealthGain, HealthTicks: o.HealthTicks, ManaGain: o.ManaGain, ManaTicks: o.ManaTicks,
		Skills: o.Skills, SkillsPercent: o.SkillsPercent, Stats: o.Stats, StatsPercent: o.StatsPercent,
	}, enums.CONDITIONID_OUTFIT, remove)
	return true
}

func (p *Player) addOutfit(outfitID, addons uint32) bool {
	if p.g.Outfits == nil {
		return false
	}
	o, ok := p.g.Outfits.ByIDAndSex(outfitID, p.sex)
	if !ok {
		return false
	}
	out := *o
	if cur, has := p.outfits[outfitID]; has {
		out.Addons |= cur.Addons
	}
	out.Addons |= uint16(addons)
	if p.outfits == nil {
		p.outfits = map[uint32]datapack.Outfit{}
	}
	p.outfits[outfitID] = out
	return true
}

func (p *Player) canWearOutfit(outfitID, addons uint32) bool {
	o, ok := p.outfits[outfitID]
	if !ok || (o.IsPremium && !p.IsPremium()) || p.Access() < o.AccessLevel ||
		((uint32(o.Addons)&addons) != addons && !p.HasCustomFlag(enums.PlayerCustomFlag_CanWearAllAddons)) {
		return false
	}
	if o.StorageID == 0 {
		return true
	}
	value, found := p.storage[o.StorageID]
	if !found {
		value = "-1"
	}
	if value == o.StorageValue {
		return true
	}
	tmp := int(tools.Atoi(value))
	if tmp == 0 && value != "0" {
		return false
	}
	want := int(tools.Atoi(o.StorageValue))
	if want == 0 && o.StorageValue != "0" {
		return false
	}
	return tmp >= want
}

// WearableOutfits lists the outfit options currently available to the player.
func (p *Player) WearableOutfits() []OutfitInfo {
	ids := make([]uint32, 0, len(p.outfits))
	for id := range p.outfits {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []OutfitInfo
	for _, id := range ids {
		o := p.outfits[id]
		if p.canWearOutfit(id, uint32(o.Addons)) {
			out = append(out, OutfitInfo{LookType: uint16(o.LookType), Name: o.Name, Addons: uint8(o.Addons)})
		}
	}
	return out
}

// (ProtocolGame::sendOutfitWindow a liga).
func (p *Player) RequestedOutfit() bool { return p.requestedOutfit }

// SetRequestedOutfit records the outfit requested by the player's client.
func (p *Player) SetRequestedOutfit(v bool) { p.requestedOutfit = v }

// Reserved outfit storage unlocks outfits without persisting the input key.
func (p *Player) setReservedStorage(key uint32, value string) bool {
	n := tools.Atoi(value)
	// Apply the reserved offset to the signed atoi result before converting it.
	shifted, addons := uint32(n>>16), uint32(n)&0xFF
	switch {
	case key >= storageOutfitsStart && key-storageOutfitsStart < storageOutfitsSize:
		if addons < 4 {
			if p.g.Outfits != nil {
				if o, ok := p.g.Outfits.ByLookType(shifted); ok {
					return p.addOutfit(o.OutfitID, addons)
				}
			}
		} else {
			log.Printf("[Warning - Player::setStorage] Invalid addons value key: %d, value: %s for player: %s", key, value, p.name)
		}
	case key >= storageOutfitsIDStart && key-storageOutfitsIDStart <= storageOutfitsIDSize:
		// The old writer used the inclusive upper bound for the last outfit.
		if addons < 4 {
			return p.addOutfit(shifted, addons)
		}
		log.Printf("[Warning - Player::setStorage] Invalid addons value key: %d, value: %s for player: %s", key, value, p.name)
	default:
		log.Printf("[Warning - Player::setStorage] Unknown reserved key: %d for player: %s", key, p.name)
	}
	return false
}

// Walk extra outfits and addons in outfit ID order.
func (p *Player) generateReservedStorage() {
	if p.g.Outfits == nil {
		return
	}
	for key := uint32(storageOutfitsIDStart); key <= storageOutfitsIDStart+storageOutfitsIDSize; key++ {
		delete(p.storage, key)
	}
	defaults := map[uint32]*datapack.Outfit{}
	for _, o := range p.g.Outfits.ForSex(p.sex) {
		defaults[o.OutfitID] = o
	}
	ids := make([]uint32, 0, len(p.outfits))
	for id := range p.outfits {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	next := uint32(1)
	for _, id := range ids {
		o := p.outfits[id]
		d, ok := defaults[id]
		if !ok || (d.IsDefault && (d.Addons&o.Addons) == o.Addons) {
			continue
		}
		if next > storageOutfitsIDSize {
			log.Printf("[Warning - Player::genReservedStorageRange] Player %s with more than 500 outfits!", p.name)
			break
		}
		// Preserve existing offsets and use the first reserved key for the final slot.
		key := storageOutfitsIDStart + next%storageOutfitsIDSize
		p.storage[key] = strconv.FormatUint(uint64(id<<16|uint32(o.Addons&0xFF)), 10)
		next++
	}
}
