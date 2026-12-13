// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

func (c *Creature) onCreatureAppear(who *Creature) {
	if m := c.monster; m != nil {
		if who == c {
			m.walkCacheLoaded = true
			m.refreshWalkCache()
		} else {
			m.cacheWalkTile(who.tile)
		}
		m.appear(who)
	}
	p := c.player
	if p == nil || who != c || p.IsRemoved() {
		return
	}
	g := c.g
	// Start item decay before firing the equip event for that item.
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		if it := p.inventory[s]; it != nil {
			g.startItemTreeDecay(it)
			if p.IsRemoved() {
				return
			}
			g.playerEquipEvent(p, it, s, false)
			if p.IsRemoved() {
				return
			}
		}
	}
	p.updateWeapon()
	if p.provisionalLogin && g.saves.ordered != nil {
		p.appearancePending = true
		if bed := g.bedSleepers[p.guid]; bed != nil && g.wakeLoginBed(p, bed) {
			return
		}
		p.finishPlayerAppearance()
		return
	}
	if bed := g.bedSleepers[p.guid]; bed != nil {
		g.wakeUpBed(bed)
	}
	p.finishPlayerAppearance()
}

func (p *Player) finishPlayerAppearance() {
	g := p.g
	if p.IsRemoved() || g.saves.failure != nil {
		p.completePlayerAppearance()
		return
	}
	p.updateOutfitAttributes()
	if p.lastLogout != 0 && p.stamina < STAMINA_MAX {
		p.regainOfflineStamina()
	}
	g.checkPlayersRecord(p)
	if p.IsRemoved() {
		p.completePlayerAppearance()
		return
	}
	done := func() {
		if g.cfgBool(config.DisplayLogging) {
			g.logPlayerSession(p.name, true)
		}
		p.completePlayerAppearance()
	}
	if p.IsGhost() {
		done()
	} else {
		g.writePlayerPresenceThen(p, true, done)
	}
}

func (p *Player) completePlayerAppearance() {
	p.appearancePending = false
	done := p.appearanceDone
	p.appearanceDone = nil
	if done != nil {
		done()
	}
}

func (c *Creature) onRemovedCreature() {
	c.removed = true
	if c.player != nil {
		c.player.removeList()
		c.player.g.forgetBarrierSession(c.player)
	}
}

func (c *Creature) onCreatureMoveEvent(mover *Creature, newTile *Tile, newPos position.Position, oldTile *Tile, oldPos position.Position, teleport bool) {
	c.onCreatureMove(mover, newPos, oldPos, teleport)
	if m := c.monster; m != nil {
		m.moveWalkCache(mover, oldTile, newTile, teleport)
		m.moved(mover, oldPos, newPos, oldTile.combatZone(), newTile.combatZone())
	}
	if n := c.npc; n != nil {
		n.followMoved(mover, newPos, oldPos) // NPC follow runs before the dialogue handler.
	}
	p := c.player
	if p == nil {
		return
	}
	changedZone := newTile.combatZone() != oldTile.combatZone()
	if mover == c {
		if changedZone {
			if p.attacked != nil && mover.combatZone() == TILESTATE_PROTECTIONZONE && !p.HasFlag(enums.PlayerFlag_IgnoreProtectionZone) {
				p.clearTarget()
				p.targetDisappeared(false)
			}
			p.SendIcons()
		}
	}
	p.onFollowAttackMove(mover, newTile, oldTile, newPos, oldPos)
	if mover != c {
		return
	}
	if p.party != nil {
		p.party.updateShared()
	}
	// Close trade before applying the floor-change or teleport cooldown.
	p.g.checkTradeMove(p)
	// Apply the same stairhop delay to combat exhaustion and pacification. The configured delay is int32 milliseconds.
	if (teleport || oldPos.Z != newPos.Z) && !p.HasCustomFlag(enums.PlayerCustomFlag_CanStairhop) {
		if ticks := p.g.cfgNum(config.StairhopDelay); ticks > 0 {
			p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: exhaustCombat, Ticks: ticks})
			p.addCondition(ConditionSpec{Type: conditionPacified, ID: enums.CONDITIONID_DEFAULT, Ticks: ticks})
		}
	}
	// Leaving a house tile clears the edit target but preserves the window and list IDs.
	if p.editHouse != nil && !newTile.HasFlag(TILESTATE_HOUSE) {
		p.editHouse, p.houseWindow = nil, nil
	}
}

func (p *Player) sendCreatureAppear(c *Creature) {
	if p.client != nil {
		p.client.SendAddCreature(c, c.Position(), uint32(c.tile.clientIndexOfCreature(p, c)))
	}
	for _, viewer := range p.cast.viewers {
		viewer.client.SendAddCreature(c, c.Position(), uint32(c.tile.clientIndexOfCreature(p, c)))
	}
}

func (p *Player) sendCreatureDisappear(c *Creature, stackpos uint32) {
	if p.client != nil {
		p.client.SendRemoveCreature(c, c.Position(), stackpos)
	}
	for _, viewer := range p.cast.viewers {
		viewer.client.SendRemoveCreature(c, c.Position(), stackpos)
	}
}

func (p *Player) sendCreatureMove(c *Creature, newTile *Tile, newPos position.Position, oldTile *Tile, oldPos position.Position, oldStack uint32, teleport bool) {
	if p.client != nil {
		p.client.SendMoveCreature(c, newTile, newPos, uint32(newTile.clientIndexOfCreature(p, c)), oldTile, oldPos, oldStack, teleport)
	}
	for _, viewer := range p.cast.viewers {
		viewer.client.SendMoveCreature(c, newTile, newPos, uint32(newTile.clientIndexOfCreature(p, c)), oldTile, oldPos, oldStack, teleport)
	}
}

func (p *Player) sendCreatureTurn(c *Creature) {
	if p.client != nil {
		p.client.SendCreatureTurn(c, int16(c.tile.clientIndexOfCreature(p, c)))
	}
	for _, viewer := range p.cast.viewers {
		viewer.client.SendCreatureTurn(c, int16(c.tile.clientIndexOfCreature(p, c)))
	}
}

func (p *Player) sendCreatureSay(c *Creature, t enums.SpeakClasses, text string, pos *position.Position) {
	if p.client != nil {
		p.client.SendCreatureSay(c, t, text, pos)
	}
	if c == &p.Creature {
		for _, viewer := range p.cast.viewers {
			viewer.client.SendCreatureSay(c, t, text, pos)
		}
	}
}

// SendIcons sends the player's current status icons to the client.
func (p *Player) SendIcons() {
	if p.client == nil {
		return
	}
	var icons int32
	for _, condition := range p.conditions {
		if condition.Type&p.conditionSuppressions == 0 {
			icons |= condition.icons()
		}
	}
	if p.tile != nil && p.tile.HasFlag(TILESTATE_PROTECTIONZONE) {
		icons |= iconProtectionZone
		icons &^= iconSwords
	}
	if p.pzLocked {
		icons |= iconPZ
	}
	p.client.SendIcons(icons)
	for _, viewer := range p.cast.viewers {
		viewer.client.SendIcons(icons)
	}
}

const (
	iconSwords         int32 = 1 << 7
	iconPZ             int32 = 1 << 13
	iconProtectionZone int32 = 1 << 14
)
