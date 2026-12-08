// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

// Weapon returns the weapon selected from the player's equipment.
func (p *Player) Weapon(ignoreAmmo bool) *Item { return p.getWeapon(ignoreAmmo) }

// AppendNameDescription appends the player's name and profile for a look description.
func (p *Player) AppendNameDescription(desc string) { p.nameDesc += desc }

// SetLossSkill controls whether death can remove experience and skill progress.
func (p *Player) SetLossSkill(lose bool) { p.skillLoss = lose }

// LossSkill reports whether death can remove experience and skill progress.
func (p *Player) LossSkill() bool { return p.skillLoss }

// IsSaving reports whether saving is enabled for this player.
func (p *Player) IsSaving() bool { return p.saving }

func (p *Player) frozen() bool {
	return !p.saving || (p.rec != nil && p.rec.SaveDisabled)
}

// LastLoad returns the timestamp of the last player load.
func (p *Player) LastLoad() int64 { return p.lastLoad }

// Rates returns the player's progression rate settings.
func (p *Player) Rates() [enums.SKILL__LAST + 1]float64 { return p.skillRates }

// SwitchSaving settles pending item dependencies before freezing a player. A frozen online player
// may hold items whose source still has a stored copy, so saving can only resume after a reload.
func (p *Player) SwitchSaving() {
	if p.g != nil {
		if !p.g.waitRentPlayer(p.guid, "") {
			return
		}
		if !p.saving && p.listed && p.g.durableLinksOn() {
			return
		}
		if p.saving && !p.g.freeLinkedOwners(p) {
			return
		}
	}
	p.saving = !p.saving
}
