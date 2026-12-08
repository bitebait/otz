// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// PlayerFollow handles a player's request to follow a creature.
func (g *Game) PlayerFollow(pid, targetID uint32) {
	g.assertOnQueue("PlayerFollow")
	if p := g.livePlayer(pid); p != nil {
		var target *Creature
		if targetID != 0 {
			target = g.CreatureByID(targetID)
		}
		p.setAttackedTarget(nil)
		g.postPlayerWalkUpdate(pid)
		p.setFollowCreature(target)
	}
}

// PlayerRotateItem handles a player's request to rotate an item.
func (g *Game) PlayerRotateItem(pid uint32, pos position.Position, spriteID uint16, stack int16) {
	g.assertOnQueue("PlayerRotateItem")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	it, cr := g.internalGetThing(p, pos, int32(stack), uint32(spriteID), stackposNormal)
	if it == nil && cr == nil {
		return
	}
	if it == nil || it.Type().ClientID != spriteID || !it.Type().Rotable || it.Type().RotateTo == 0 ||
		(it.IsLoadedFromMap() && (it.UniqueID() != 0 || it.ActionID() != 0 && it.IsContainer())) {
		p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
		return
	}
	if pos.X != 0xFFFF && !position.AreInRange3(1, 1, 0, pos, p.Position()) {
		if !g.walkTo(p, pos, -1, func() { g.PlayerRotateItem(pid, pos, spriteID, stack) }) {
			p.SendCancelMessage(enums.RET_THEREISNOWAY)
		}
		return
	}
	if id := uint16(it.Type().RotateTo); id != 0 {
		g.transformItem(it, id, -1)
	}
	p.idleTime = 0
}

// PlayerRequestOutfit sends the outfit selection window to the player.
func (g *Game) PlayerRequestOutfit(pid uint32) {
	g.assertOnQueue("PlayerRequestOutfit")
	p := g.livePlayer(pid)
	if p == nil {
		return
	}
	const exhaustOutfit = 4
	if p.HasCondition(conditionExhaust, exhaustOutfit) {
		p.SendCancelMessage(enums.RET_YOUHAVETOWAIT)
		return
	}
	p.addCondition(ConditionSpec{Type: conditionExhaust, ID: enums.CONDITIONID_DEFAULT, SubID: exhaustOutfit,
		Ticks: g.cfgNum(config.ExhaustChangeoufit)})
	p.SendOutfitWindow()
}

// PlayerChangeOutfit handles the outfit selected by the player.
func (g *Game) PlayerChangeOutfit(pid uint32, outfit enums.Outfit) {
	g.assertOnQueue("PlayerChangeOutfit")
	p := g.livePlayer(pid)
	if p == nil || !p.changeOutfit(outfit, true) {
		return
	}
	p.idleTime = 0
	if !p.HasCondition(conditionOutfit, anyConditionSubID) {
		g.internalCreatureChangeOutfit(&p.Creature, outfit, false)
	}
}

func (p *Player) questStorage(key uint32) string {
	value, found := p.Storage(key)
	if !found {
		return "-1"
	}
	return value
}

// PlayerQuestLog sends the player's quest log.
func (g *Game) PlayerQuestLog(pid uint32) {
	g.assertOnQueue("PlayerQuestLog")
	p := g.livePlayer(pid)
	if p == nil || p.client == nil || g.Quests == nil {
		return
	}
	var quests []QuestEntry
	for _, q := range g.Quests.All() {
		value := p.questStorage(q.StorageID)
		if tools.Atoi(value) < q.StorageValue {
			continue
		}
		completed := true
		for _, m := range q.Missions {
			value := p.questStorage(m.StorageID)
			if tools.Atoi(value) < m.EndValue {
				completed = false
				break
			}
		}
		quests = append(quests, QuestEntry{ID: q.ID, Name: q.Name, Complete: completed})
	}
	p.client.SendQuestLog(quests)
}

// PlayerQuestLine sends the missions for the selected quest.
func (g *Game) PlayerQuestLine(pid uint32, questID uint16) {
	g.assertOnQueue("PlayerQuestLine")
	p := g.livePlayer(pid)
	if p == nil || p.client == nil || g.Quests == nil {
		return
	}
	q, ok := g.Quests.ByID(questID)
	if !ok {
		return
	}
	var missions []QuestMission
	for _, m := range q.Missions {
		value := p.questStorage(m.StorageID)
		progress := tools.Atoi(value)
		if progress >= m.StartValue {
			missions = append(missions, QuestMission{m.DisplayName(progress >= m.EndValue), m.Description(value)})
		}
	}
	p.client.SendQuestLine(questID, missions)
}

// PlayerAddVIP adds the named character to the player's VIP list.
func (g *Game) PlayerAddVIP(pid uint32, name string) {
	g.PlayerAddVIPFrom(pid, name, tools.NameSourceInternal)
}

// PlayerAddVIPFrom adds the selected local-world character to the player's VIP list.
func (g *Game) PlayerAddVIPFrom(pid uint32, name string, source tools.NameSource) {
	g.assertOnQueue("PlayerAddVIP")
	p := g.livePlayer(pid)
	if p == nil || g.Directory == nil || len(name) > 32 {
		return
	}
	if !g.takeNameLookup(p) {
		p.SendCancelMessage(enums.RET_YOUAREEXHAUSTED)
		return
	}
	var guid, groupID uint32
	var canonical string
	var ok bool
	if _, typed := g.Directory.(persist.PlayerNameResolver); typed {
		hit, status, err := g.resolveDirectoryName(name, source, false)
		guid, groupID, canonical, ok = hit.GUID, hit.GroupID, hit.Canonical, err == nil && status == tools.NameFound
	} else {
		guid, canonical, groupID, ok = g.Directory.GetGUIDByNameEx(name)
	}
	if !ok {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "A player with that name does not exist.")
		return
	}
	if g.Groups != nil {
		if group := g.Groups.Get(groupID); group != nil && group.HasFlag(uint64(enums.PlayerFlag_SpecialVIP)) &&
			!p.HasFlag(enums.PlayerFlag_SpecialVIP) {
			p.SendTextMessage(enums.MSG_STATUS_SMALL, "You cannot add this player.")
			return
		}
	}
	if guid == p.guid {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "You cannot add yourself.")
		return
	}
	limit := uint32(g.cfgNum(config.ViplistDefaultLimit))
	if p.group != nil {
		limit = p.group.MaxVips(p.IsPremium(), g.cfgNum(config.ViplistDefaultLimit), g.cfgNum(config.ViplistDefaultPremiumLimit))
	}
	if uint32(len(p.vipList)) >= limit {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "You cannot add more buddies.")
		return
	}
	at, has := slices.BinarySearch(p.vipList, guid)
	if has {
		p.SendTextMessage(enums.MSG_STATUS_SMALL, "This player is already in your list.")
		return
	}
	p.vipList = slices.Insert(p.vipList, at, guid)
	if p.client != nil {
		t := g.playerByGUID(guid)
		p.client.SendVIP(guid, canonical, t != nil && p.CanSeeCreature(&t.Creature))
	}
}

// PlayerRemoveVIP removes the selected character from the player's VIP list.
func (g *Game) PlayerRemoveVIP(pid, guid uint32) {
	g.assertOnQueue("PlayerRemoveVIP")
	if p := g.livePlayer(pid); p != nil {
		p.removeVIP(guid)
	}
}

func (p *Player) removeVIP(guid uint32) {
	if i, found := slices.BinarySearch(p.vipList, guid); found {
		p.vipList = slices.Delete(p.vipList, i, i+1)
	}
}

func (p *Player) notifyLogIn(other *Player) {
	if p.client != nil && slices.Contains(p.vipList, other.guid) {
		p.client.SendVIPLogIn(other.guid)
	}
}

func (p *Player) notifyLogOut(other *Player) {
	if p.client != nil && slices.Contains(p.vipList, other.guid) {
		p.client.SendVIPLogOut(other.guid)
	}
}
