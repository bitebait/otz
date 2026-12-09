// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

// Target returns the creature's current attack target.
func (c *Creature) Target() *Creature {
	if c.player != nil {
		return c.player.attacked
	}
	if c.monster != nil {
		return c.monster.attacked
	}
	return nil
}

// Outfit returns the creature's current appearance.
func (c *Creature) Outfit() enums.Outfit { return c.currentOutfit }

// HasBlessing accepts a one-based blessing index from Lua.
func (p *Player) HasBlessing(number uint32) bool {
	shift := uint16(number - 1)
	return shift < 32 && int32(int16(p.blessings))&(int32(1)<<shift) != 0
}

// AddBlessing grants the selected blessing and reports whether it was added.
func (p *Player) AddBlessing(number uint32) bool {
	p.g.assertOnQueue("AddBlessing")
	shift := uint16(number - 1)
	if shift >= 32 || p.HasBlessing(number) {
		return false
	}
	p.blessings |= uint16(uint32(1) << shift)
	return true
}

// PromotionLevel returns the player's promotion level.
func (p *Player) PromotionLevel() uint32 { return p.promotion }

// SetPromotionLevel changes the player's promotion level.
func (p *Player) SetPromotionLevel(level uint32) {
	p.g.assertOnQueue("SetPromotionLevel")
	p.setPromotionLevel(level)
}

// SetVocation changes the player's vocation.
func (p *Player) SetVocation(id uint32) {
	p.g.assertOnQueue("SetVocation")
	p.setVocation(id)
}

// SetTown changes the player's respawn position without moving them immediately.
func (p *Player) SetTown(id uint32) bool {
	p.g.assertOnQueue("SetTown")
	t := p.g.Towns.ByID(id)
	if t == nil {
		return false
	}
	p.town, p.masterPos, p.masterRadius = id, t.Position(), 1
	return true
}

// CanWearOutfit checks whether the player may wear the outfit and addons.
func (p *Player) CanWearOutfit(id, addons uint32) bool {
	return p.canWearOutfit(id, addons)
}

// AddOutfit grants access to the supplied outfit and addons.
func (p *Player) AddOutfit(id, addons uint32) bool {
	p.g.assertOnQueue("AddOutfit")
	return p.addOutfit(id, addons)
}

// CanWearOutfitByLookType checks outfit access using the client look type.
func (p *Player) CanWearOutfitByLookType(lookType, addons uint32) bool {
	if p.g.Outfits != nil {
		if o, ok := p.g.Outfits.ByLookType(lookType); ok {
			return p.canWearOutfit(o.OutfitID, addons)
		}
	}
	return false
}

// AddOutfitByLookType grants outfit access using the client look type.
func (p *Player) AddOutfitByLookType(lookType, addons uint32) bool {
	if p.g.Outfits != nil {
		if o, ok := p.g.Outfits.ByLookType(lookType); ok {
			return p.AddOutfit(o.OutfitID, addons)
		}
	}
	return false
}

// SetMarriagePartner sets the persistent identifier of the player's partner.
func (p *Player) SetMarriagePartner(guid uint32) {
	p.g.assertOnQueue("SetMarriagePartner")
	p.rec.Marriage = guid
}

// Balance returns the player's bank balance.
func (p *Player) Balance() uint64 {
	if p.g != nil && !p.g.waitRentPlayer(p.guid, "") {
		return 0
	}
	return p.balanceValue()
}

func (p *Player) setBalance(v uint64) {
	if p.rec == nil {
		p.rec = &persist.PlayerRecord{}
	}
	p.rec.Balance = v
}

// SetBalance replaces the player's bank balance.
func (p *Player) SetBalance(balance uint64) {
	p.g.assertOnQueue("SetBalance")
	if !p.g.waitRentPlayer(p.guid, "") || p.IsRemoved() {
		return
	}
	p.setBalance(balance)
}

// TransferMoneyTo transfers bank funds to the named character.
func (p *Player) TransferMoneyTo(name string, amount uint64) bool {
	g := p.g
	g.assertOnQueue("TransferMoneyTo")
	if !g.waitRentPlayer(p.guid, "") || !g.waitRentPlayer(0, name) {
		return false
	}
	if !g.cfgBool(config.BankSystem) {
		return false
	}
	// Rent publication can replace either session before the durable stage runs.
	online := g.PlayerByName(name)
	apply := func(st *stage) bool {
		if g.livePlayer(p.id) != p || !g.cfgBool(config.BankSystem) {
			return false
		}
		balance := p.balanceValue()
		if amount > balance {
			return false
		}
		target := online
		var virtual bool
		if target == nil {
			target, virtual = g.playerByNameEx(name)
		} else if g.PlayerByName(name) != target {
			return false
		}
		if virtual {
			st.release(func() { g.releaseVirtual(target) })
			if g.playerByGUID(target.guid) != nil {
				return false
			}
		}
		if target == nil {
			return false
		}
		if amount == 0 || target == p {
			return true
		}
		targetBalance := target.balanceValue()
		if targetBalance > math.MaxUint64-amount || st != nil && (p.frozen() || target.frozen()) {
			return false
		}
		if st == nil {
			p.setBalance(balance - amount)
			target.setBalance(targetBalance + amount)
			return true
		}
		st.setBalance(p, balance-amount)
		st.setBalance(target, targetBalance+amount)
		st.player(p, false, nil)
		st.player(target, virtual, nil)
		return true
	}
	if online != nil && (amount == 0 || online == p || !g.durableLinksOn()) {
		return apply(nil)
	}
	var accepted bool
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		accepted = apply(st)
		return st.build()
	})
	return g.durableOK(outcome, err, "bank transfer", p.guid) && accepted
}

// MagLevel returns the player's magic level with optional exclusion of buffs.
func (p *Player) MagLevel(ignoreBuffs bool) uint32 {
	if ignoreBuffs {
		return p.magLevel
	}
	return p.MagicLevel()
}

// SkillLevel returns the unmodified skill level for a valid skill ID.
func (p *Player) SkillLevel(id uint32) (uint32, bool) {
	if id > uint32(enums.SKILL_LAST) {
		return 0, false
	}
	return p.skills[id][SKILL_LEVEL], true
}

// SkillLevelWithModifiers returns the effective skill level for a valid skill ID.
func (p *Player) SkillLevelWithModifiers(id uint32) (uint32, bool) {
	if id > uint32(enums.SKILL_LAST) {
		return 0, false
	}
	return uint32(p.skillLevel(enums.Skills(id))), true
}

// Lua item IDs narrow to uint16. A signed subtype of -1 matches any subtype.
func (p *Player) ItemCount(id uint16, subType int32) uint32 { return p.itemTypeCount(id, subType) }

// SendFYIBox sends a modal information message to the player.
func (p *Player) SendFYIBox(text string) {
	if p.client != nil {
		p.client.SendFYIBox(text)
	}
}

// Narrow the internal item ID to uint16 before resolving its client sprite.
func (p *Player) ShowTextDialog(itemID uint16, text string) {
	p.setWriteItem(nil, 0)
	if p.client != nil {
		p.client.SendTextWindowRaw(p.windowTextID, itemID, text)
	}
}

// The Lua sex argument narrows from uint32 to uint16.
func (p *Player) SetSex(sex uint16) { p.setSex(sex) }

// Missing groups fall back to the default group, so a valid player still succeeds.
func (p *Player) SetGroup(id uint32) {
	grp := p.g.Group(id)
	p.setGroup(grp)
}

func (p *Player) setGroup(grp *datapack.Group) {
	if grp == nil {
		return
	}
	p.setGroupWithID(grp, int32(grp.ID))
}

// The /attr group path preserves the requested ID even when the group resolves to the default.
func (p *Player) setGroupID(newID int32) {
	p.setGroupWithID(p.g.Group(uint32(newID)), newID)
}

func (p *Player) setGroupWithID(grp *datapack.Group, id int32) {
	p.group, p.groupID = grp, id
	if !p.canReportStatements() {
		delete(p.g.statements, p.client)
	}
	p.g.publishPlayers()
}

// Save attempts to persist the player and returns false if the save could not run or was rolled back.
func (p *Player) Save(shallow bool) bool {
	if p.g.Players == nil || !p.g.prepareTransfer() || p.IsRemoved() {
		return false
	}
	p.loginPos = p.Position()
	tp := p.transferRecord(false)
	tp.Record.RequireItemSave, tp.Record.Mode = false, persist.PlayerSaveFull
	if shallow {
		tp.Record.Mode = persist.PlayerSaveShallow
	}
	// An unknown commit is not reported as a failure: the service stops and the restart decides.
	return p.g.storeOwners(1, tp) != persist.WorldSaveRolledBack
}
