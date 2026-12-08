// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/enums"
)

// UnlearnInstantSpell removes a spell from the player's learned spells.
func (p *Player) UnlearnInstantSpell(name string) {
	if p.rec == nil || !p.learnedSpell(name) {
		return
	}
	if i := slices.Index(p.rec.Spells, name); i >= 0 {
		p.rec.Spells = slices.Delete(p.rec.Spells, i, i+1)
	}
}

// RemoveOutfitByLookType revokes outfit access by client look type.
func (p *Player) RemoveOutfitByLookType(lookType, addons uint32) bool {
	if p.g.Outfits == nil {
		return false
	}
	o, ok := p.g.Outfits.ByLookType(lookType)
	return ok && p.RemoveOutfit(o.OutfitID, addons)
}

// RemoveOutfit revokes outfit access by outfit identifier.
func (p *Player) RemoveOutfit(id, addons uint32) bool {
	o, ok := p.outfits[id]
	if !ok {
		return false
	}
	if addons == 0xFF {
		delete(p.outfits, id)
	} else {
		o.Addons &^= uint16(addons)
		p.outfits[id] = o
	}
	return true
}

// SetCapacity sets the player's carrying capacity.
func (p *Player) SetCapacity(capacity float64) {
	if !p.g.sessionPlayerReserved(p) {
		p.capacity = capacity
	}
}

// SetMagicLevel changes the player's magic level.
func (p *Player) SetMagicLevel(value uint64) { p.setMagicLevel(value) }

// SetSkillLevel changes the player's level in the selected skill.
func (p *Player) SetSkillLevel(skill enums.Skills, value uint32) bool {
	if skill < enums.SKILL_FIRST || skill > enums.SKILL_LAST {
		return false
	}
	p.setSkillLevel(skill, value)
	return true
}
