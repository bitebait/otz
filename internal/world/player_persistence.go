// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"sort"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/persist"
)

func (p *Player) applyPreload(rec *persist.PlayerRecord) {
	p.account = rec.Account
	p.accountID = rec.AccountID
	p.groupID = rec.GroupID
	if p.g.Groups != nil {
		// An unknown group resolves to the default, whose ID replaces the invalid saved ID.
		// Group IDs are uint32 in the catalog and int32 on the player.
		p.group = p.g.Group(uint32(rec.GroupID))
		p.groupID = int32(p.group.ID)
	}
	p.guid = rec.GUID
	p.premiumDays = rec.PremiumDays
}

func (p *Player) applyFull(rec *persist.PlayerRecord) {
	p.applyFullWithUIDs(rec, nil)
}

func (p *Player) applyFullWithUIDs(rec *persist.PlayerRecord, loadedUIDs *[]*Item) {
	g := p.g
	r := *rec
	r.Inventory, r.Depots = nil, nil
	p.rec = &r
	p.applyPreload(rec)

	p.nameDesc += rec.Description
	p.setSex(rec.Sex)
	if g.cfgBool(config.StoreDirection) {
		p.direction = rec.Direction
	}
	p.level = max(1, rec.Level)
	curr, next := expForLevel(p.level), expForLevel(p.level+1)
	exp := rec.Experience
	if exp < curr || exp > next {
		exp = curr
	}
	p.experience = exp
	p.levelPct = 0
	if curr < next {
		p.levelPct = percentLevel(p.experience-curr, next-curr)
	}
	p.soul = rec.Soul
	p.guildID, p.rankID, p.guildLevel = rec.GuildID, rec.RankID, rec.GuildLevel
	p.loadGuild(rec)
	p.capacity = rec.Cap
	p.stamina = min(uint64(STAMINA_MAX), rec.Stamina)
	if !(g.cfgBool(config.Blessings) && (p.IsPremium() || !g.cfgBool(config.BlessingOnlyPremium))) {
		p.rec.Blessings = 0
	}
	p.blessings = uint16(p.rec.Blessings)

	p.vocationID = uint32(rec.Vocation)
	p.setPromotionLevel(rec.Promotion)
	p.health, p.healthMax = rec.Health, rec.HealthMax
	p.mana, p.manaMax = rec.Mana, rec.ManaMax

	p.magLevel = rec.MagLevel
	var nextMana uint64
	if p.vocation != nil {
		nextMana = p.vocation.ReqMana(p.magLevel + 1)
	}
	p.manaSpent = rec.ManaSpent
	if p.manaSpent > nextMana {
		p.manaSpent = 0
	}
	p.magLevelPct = percentLevel(p.manaSpent, nextMana)

	p.loadOutfit(rec)

	sk := enums.SKULL_RED
	if g.cfgBool(config.UseBlackSkull) {
		sk = rec.Skull
	}
	p.setSkullEnd(rec.SkullTime, true, sk)
	p.town = rec.TownID
	if t := g.Towns.ByID(p.town); t != nil {
		p.masterPos, p.masterRadius = t.Position(), 1
	}
	p.lossPercent = [5]uint32{rec.LossExperience, rec.LossMana, rec.LossSkills, rec.LossContainers, rec.LossItems}
	p.loginPos = rec.LoginPos
	p.lastLogin, p.lastLogout = rec.LastLogin, rec.LastLogout
	p.ip = rec.LastIP
	if p.loginPos.X == 0 || p.loginPos.Y == 0 {
		p.loginPos = p.masterPos
	}

	for i, s := range rec.Skills {
		if !s.Present {
			continue
		}
		var nextTries uint64
		if p.vocation != nil {
			nextTries = uint64(p.vocation.ReqSkillTries(int32(i), int32(s.Level)+1))
		}
		tries := s.Tries
		if tries > nextTries {
			tries = 0
		}
		p.skills[i][SKILL_LEVEL] = s.Level
		p.skills[i][SKILL_TRIES] = uint32(tries)
		p.skills[i][SKILL_PERCENT] = uint32(percentLevel(tries, nextTries))
	}

	for _, e := range rec.Storage {
		p.SetStorage(e.Key, e.Value)
	}
	p.vipList = append(p.vipList[:0], rec.VIP...)
	sort.Slice(p.vipList, func(i, j int) bool { return p.vipList[i] < p.vipList[j] })

	// Load inventory roots in reverse SID order, so the last valid row claims a slot first.
	for i := len(rec.Inventory) - 1; i >= 0; i-- {
		root := rec.Inventory[i]
		if root.Slot <= 0 || root.Slot >= 11 {
			continue
		}
		slot := Slot(root.Slot)
		if p.inventory[slot] != nil {
			continue
		}
		if it := g.itemFromRecordWithUIDs(root, loadedUIDs); it != nil {
			p.inventory[slot] = it
			it.setParent(nil, nil, p)
		}
	}
	p.depots = nil
	// The first valid depot in reverse SID order wins.
	for i := len(rec.Depots) - 1; i >= 0; i-- {
		root := rec.Depots[i]
		if root.Slot < 0 || root.Slot >= 100 {
			continue // SQL parent IDs are signed and only 0 through 99 are depot slots.
		}
		id := uint32(root.Slot)
		if _, exists := p.depots[id]; exists || !g.Items.Get(int32(root.ID)).IsDepot() {
			continue
		}
		if locker := g.itemFromRecordWithUIDs(root, loadedUIDs); locker != nil {
			p.addDepot(id, locker)
		}
	}
	p.updateInventoryWeight()
	p.updateItemsLight(true)
	p.updateBaseSpeed()
}

func (p *Player) loadOutfit(rec *persist.PlayerRecord) {
	if p.group == nil || p.group.Outfit == 0 {
		p.defaultOutfit.LookType = rec.LookType
		if o := p.g.Outfits; o != nil {
			wearable := true
			if id := o.OutfitID(uint32(rec.LookType)); id > 0 {
				if out, ok := o.ByIDAndSex(id, p.sex); ok {
					if uint32(p.defaultOutfit.LookType) != out.LookType {
						p.defaultOutfit.LookType = uint16(out.LookType)
					}
				} else {
					wearable = false
				}
			}
			if !wearable {
				if list := o.ForSex(p.sex); len(list) > 0 {
					p.defaultOutfit.LookType = uint16(list[0].LookType)
				}
			}
		}
	} else {
		p.defaultOutfit.LookType = p.group.Outfit
	}
	p.defaultOutfit.LookHead = rec.LookHead
	p.defaultOutfit.LookBody = rec.LookBody
	p.defaultOutfit.LookLegs = rec.LookLegs
	p.defaultOutfit.LookFeet = rec.LookFeet
	p.defaultOutfit.LookAddons = rec.LookAddons
	p.currentOutfit = p.defaultOutfit
}

func (g *Game) itemFromRecord(r persist.ItemRecord) *Item {
	return g.itemFromRecordWithUIDs(r, nil)
}

// An unknown item type discards its whole subtree.
func (g *Game) itemFromRecordWithUIDs(r persist.ItemRecord, loadedUIDs *[]*Item) *Item {
	root := g.loadRecordItem(r, loadedUIDs)
	if root == nil || !root.IsContainer() || len(r.Items) == 0 {
		return root
	}

	type frame struct {
		item     *Item
		children []persist.ItemRecord
	}
	stack := []frame{{item: root, children: r.Items}}
	for len(stack) > 0 {
		current := &stack[len(stack)-1]
		if len(current.children) == 0 {
			child := current.item
			stack = stack[:len(stack)-1]
			// Attach completed subtrees so their weight is propagated once.
			if len(stack) > 0 {
				stack[len(stack)-1].item.internalAddThing(child)
			}
			continue
		}

		// Insertion prepends children, so visit them in reverse SID order.
		last := len(current.children) - 1
		record := current.children[last]
		current.children = current.children[:last]
		child := g.loadRecordItem(record, loadedUIDs)
		if child == nil {
			continue
		}
		if child.IsContainer() && len(record.Items) > 0 {
			stack = append(stack, frame{item: child, children: record.Items})
		} else {
			current.item.internalAddThing(child)
		}
	}
	return root
}

func (g *Game) loadRecordItem(r persist.ItemRecord, loadedUIDs *[]*Item) *Item {
	it := g.CreateItem(r.ID, r.Count)
	if it == nil {
		return nil
	}
	if !it.UnserializeAttr(otb.NewPropStream(r.Attrs)) {
		log.Printf("[Warning - IOLoginData::loadItems] Unserialize error for item with id %d", it.ID)
	}
	if loadedUIDs != nil && it.UniqueID() != 0 {
		*loadedUIDs = append(*loadedUIDs, it)
	}
	return it
}

func itemToRecord(slot int32, it *Item) persist.ItemRecord {
	root := saveRecordItem(slot, it)
	children := it.Contents()
	if !it.IsContainer() || len(children) == 0 {
		return root
	}

	type frame struct {
		record   *persist.ItemRecord
		children []*Item
		next     int
	}
	root.Items = make([]persist.ItemRecord, len(children))
	stack := []frame{{record: &root, children: children}}
	for len(stack) > 0 {
		current := &stack[len(stack)-1]
		if current.next == len(current.children) {
			stack = stack[:len(stack)-1]
			continue
		}
		child := current.children[current.next]
		record := &current.record.Items[current.next]
		current.next++
		*record = saveRecordItem(0, child)
		if children := child.Contents(); child.IsContainer() && len(children) > 0 {
			record.Items = make([]persist.ItemRecord, len(children))
			stack = append(stack, frame{record: record, children: children})
		}
	}
	return root
}

func saveRecordItem(slot int32, it *Item) persist.ItemRecord {
	w := &otb.PropWriteStream{}
	it.SerializeAttr(w)
	return persist.ItemRecord{Slot: slot, ID: it.ID, Count: it.SubType(), Attrs: append([]byte(nil), w.Bytes()...)}
}

// Overlay live values on the loaded record to preserve fields owned by other subsystems.
func (p *Player) toRecord() persist.PlayerRecord {
	var r persist.PlayerRecord
	if p.rec != nil {
		r = *p.rec
	}
	r.GUID, r.AccountID, r.GroupID = p.guid, p.accountID, p.groupID
	r.Account = p.account
	r.PremiumDays = p.premiumDays
	r.Sex = p.sex
	r.Vocation = p.baseVocationID()
	r.Promotion = p.promotion
	r.Experience = p.experience
	r.Level = max(1, p.level)
	r.MagLevel = p.magLevel
	r.Conditions = p.conditionBlob()
	r.Health, r.HealthMax = p.health, p.healthMax
	r.Mana, r.ManaMax, r.ManaSpent = p.mana, p.manaMax, p.manaSpent
	r.Soul = p.soul
	r.Blessings = int16(p.blessings)
	r.LookBody, r.LookFeet = p.defaultOutfit.LookBody, p.defaultOutfit.LookFeet
	r.LookHead, r.LookLegs = p.defaultOutfit.LookHead, p.defaultOutfit.LookLegs
	r.LookType, r.LookAddons = p.defaultOutfit.LookType, p.defaultOutfit.LookAddons
	r.LoginPos = p.loginPos
	r.Cap = p.capacity
	r.LastLogin, r.LastLogout, r.LastIP = p.lastLogin, p.lastLogout, p.ip
	r.Skull = p.Skull()
	r.SkullTime = p.skullEnd
	r.GuildID, r.GuildLevel, r.GuildNick = p.guildID, p.guildLevel, p.guild.nick
	r.GuildInvites = append([]uint32(nil), p.guild.invites...)
	r.TownID = p.town
	r.Stamina = p.Stamina()
	r.Direction = p.direction
	r.LossExperience, r.LossMana, r.LossSkills = p.lossPercent[0], p.lossPercent[1], p.lossPercent[2]
	r.LossContainers, r.LossItems = p.lossPercent[3], p.lossPercent[4]
	if len(p.nameDesc) > len(p.name) {
		r.Description = p.nameDesc[len(p.name):]
		r.SaveDescription = true
	} else {
		r.SaveDescription = false
	}
	r.Saving = p.saving
	r.Virtual = p.id == 0
	r.AccountManager = p.IsAccountManager()
	r.Premium = p.IsPremium()
	for i := range r.Skills {
		r.Skills[i] = persist.SkillRecord{Level: p.skills[i][SKILL_LEVEL], Tries: uint64(p.skills[i][SKILL_TRIES]), Present: true}
	}
	p.generateReservedStorage()
	r.Storage = nil
	for _, k := range p.StorageKeys() {
		r.Storage = append(r.Storage, persist.StorageEntry{Key: k, Value: p.storage[k]})
	}
	r.VIP = append([]uint32(nil), p.vipList...)
	r.Inventory = nil
	for s := SLOT_FIRST; s < SLOT_LAST; s++ {
		if it := p.inventory[s]; it != nil {
			r.Inventory = append(r.Inventory, itemToRecord(int32(s), it))
		}
	}
	r.Depots = nil
	ids := make([]uint32, 0, len(p.depots))
	for id := range p.depots {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		r.Depots = append(r.Depots, itemToRecord(int32(id), p.depots[id].locker))
	}
	return r
}
