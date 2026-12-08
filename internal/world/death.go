// SPDX-License-Identifier: GPL-3.0-or-later

// Handle death on the victim's think turn to preserve packet and script ordering.

package world

import (
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

// DeathEntry identifies a contributor to a creature's death.
type DeathEntry struct {
	CreatureID                 uint32
	Name                       string
	Damage                     int32
	Last, Justify, Unjustified bool
	WarID                      uint32
}

type lootDropKind uint8

const (
	lootDropNone lootDropKind = iota
	lootDropFull
	lootDropPrevent
)

type deathEntry struct {
	killer                     *Creature
	name                       string
	damage                     int32
	last, justify, unjustified bool
	war                        uint32
	warInfo                    enums.War
}

func (e *deathEntry) setWar(w enums.War) { e.warInfo, e.war = w, w.War }

func (e *deathEntry) public() DeathEntry {
	out := DeathEntry{Name: e.name, Damage: e.damage, Last: e.last, Justify: e.justify, Unjustified: e.unjustified, WarID: e.war}
	if e.killer != nil {
		out.CreatureID, out.Name = e.killer.id, ""
	}
	return out
}

func publicEntries(list []deathEntry) []DeathEntry {
	out := make([]DeathEntry, len(list))
	for i := range list {
		out[i] = list[i].public()
	}
	return out
}

func (g *Game) creatureOnDeath(c *Creature) bool {
	if p := c.player; p != nil {
		return g.playerOnDeath(p)
	}
	if c.monster != nil {
		if !g.creatureDeathCommon(c, func(list []deathEntry) { g.creatureDropCorpse(c, list) }) {
			return false
		}
		c.destroySummons()
		c.monster.targets, c.monster.friends = nil, nil
		c.setAttackedCreature(nil)
		c.onIdleStatus()
		c.monster.releaseRaid()
		g.removePlacedCreature(c)
		return true
	}
	if c.npc != nil {
		if !g.creatureDeathCommon(c, func(list []deathEntry) {
			if g.Scripts != nil {
				g.Scripts.OnDeath(c, nil, publicEntries(list))
			}
		}) {
			return false
		}
		if c.health <= 0 && !c.IsRemoved() && c.tile != nil {
			g.removePlacedCreature(c)
		}
		return true
	}
	return false
}

// Collect recent attackers in creature ID order, including the exact millisecond cutoff.
func (c *Creature) getKillers() []deathEntry {
	g := c.g
	var list []deathEntry
	lhc := g.CreatureByID(c.lastHitID)
	if lhc != nil {
		list = append(list, deathEntry{killer: lhc, damage: c.damageMap[c.lastHitID].total})
	} else {
		list = append(list, deathEntry{name: tools.GetCombatName(c.lastDamageSource)})
	}
	required := int64(g.cfgNum(config.DeathlistRequiredTime))
	now := g.now()
	ids := make([]uint32, 0, len(c.damageMap))
	for id := range c.damageMap {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		cb := c.damageMap[id]
		if now-cb.ticks > required {
			continue
		}
		mdc := g.CreatureByID(id)
		if mdc == nil || mdc == lhc || (lhc != nil && (mdc.master == lhc || lhc.master == mdc)) {
			continue
		}
		deny := false
		for _, f := range list {
			if f.killer == nil {
				continue
			}
			tmp := f.killer
			if !(mdc.name == tmp.name && mdc.master == tmp.master) &&
				(mdc.master == nil || (mdc.master != tmp && mdc.master != tmp.master)) &&
				(len(mdc.summons) == 0 || tmp.master != mdc) {
				continue
			}
			deny = true
			break
		}
		if !deny {
			list = append(list, deathEntry{killer: mdc, damage: cb.total})
		}
	}
	if len(list) > 1 {
		rest := list[1:]
		sort.SliceStable(rest, func(i, j int) bool { return rest[i].damage > rest[j].damage })
	}
	return list
}

func (c *Creature) onIdleStatus() {
	if c.health > 0 {
		clear(c.damageMap)
		clear(c.healMap)
	}
	if p := c.player; p != nil && p.party != nil {
		p.party.clearPlayerPoints(p)
	}
}

// Notify the master first. Only the final blow's kill veto can prevent death.
func (c *Creature) onKilledCreatureBase(target *Creature, e *deathEntry) bool {
	ret := true
	if c.master != nil {
		ret = c.master.onKilledCreatureDispatch(target, e)
	}
	if c.g.Scripts == nil {
		return ret
	}
	ok := c.g.Scripts.OnKill(c, target, e.public())
	if !e.last {
		return true
	}
	if !ok && ret {
		ret = false
	}
	return ret
}

func (c *Creature) onKilledCreatureDispatch(target *Creature, e *deathEntry) bool {
	if c.player != nil {
		return c.player.onKilledCreature(target, e)
	}
	return c.onKilledCreatureBase(target, e)
}

func (g *Game) creatureDeathCommon(c *Creature, dropCorpse func([]deathEntry)) bool {
	list := c.getKillers()
	if g.Scripts != nil && !g.Scripts.OnPrepareDeath(c, publicEntries(list)) {
		return false
	}
	if !g.notifyKillers(c, list) {
		return false
	}
	g.distributeKillExperience(c)
	dropCorpse(list)
	if c.master != nil {
		c.setMaster(nil)
	}
	return true
}

func (g *Game) notifyKillers(c *Creature, list []deathEntry) bool {
	size, limit := len(list), int(g.cfgNum(config.DeathAssists))+1
	if limit > 0 && size > limit {
		size = limit
	}
	var justified []*Creature
	for i := range list {
		e := &list[i]
		if e.killer == nil {
			continue
		}
		if i == 0 {
			e.last = true
		}
		if i < size {
			killer := e.killer
			if killer.player == nil {
				killer = killer.master
			}
			if killer != nil && killer.player != nil && !slices.Contains(justified, killer) {
				e.justify = true
				justified = append(justified, killer)
			}
		}
		if !e.killer.onKilledCreatureDispatch(c, e) && e.last {
			return false
		}
	}
	return true
}

func (g *Game) playerOnDeath(p *Player) bool {
	// Disconnect cast viewers before applying death vetoes.
	p.closeCast()
	preventLoss, preventDrop := g.deathProtection(p)
	if !g.creatureDeathCommon(&p.Creature, func(l []deathEntry) { g.playerDropCorpse(p, l) }) {
		if preventDrop != nil {
			p.lootDrop = lootDropFull
		}
		return false
	}
	if p.IsRemoved() {
		return true
	}
	g.applyPlayerDeath(p, preventLoss, preventDrop)
	return true
}

func (g *Game) deathProtection(p *Player) (preventLoss, preventDrop *Item) {
	if p.combatZone() == TILESTATE_HARDCOREZONE {
		p.lootDrop, p.skillLoss = lootDropNone, false
	} else if p.skull < enums.SKULL_RED {
		for i := SLOT_FIRST; (p.skillLoss || p.lootDrop == lootDropFull) && i < SLOT_LAST; i++ {
			item := p.inventory[i]
			if item == nil || item.IsRemoved() || (g.Scripts != nil && g.Scripts.HasEquipEvent(item) && !p.abilityEnabled[i]) {
				continue
			}
			ab := &item.Type().Abilities
			if p.lootDrop == lootDropFull && ab.PreventDrop {
				p.lootDrop = lootDropPrevent
				preventDrop = item
			}
			if p.skillLoss && preventLoss == nil && ab.PreventLoss {
				preventLoss = item
			}
		}
	}
	return preventLoss, preventDrop
}

func (g *Game) applyPlayerDeath(p *Player, preventLoss, preventDrop *Item) {
	if preventLoss != nil {
		p.skillLoss = false
		g.consumeProtection(preventLoss, preventDrop)
	}
	if preventDrop != nil && preventDrop != preventLoss {
		g.consumeProtection(preventDrop, preventDrop)
	}
	p.removeConditionsDeath()
	if p.skillLoss {
		p.applyDeathLosses()
		p.blessings = 0
		p.loginPos = p.masterPos
		if p.inventory[SLOT_BACKPACK] == nil {
			if it := g.CreateItem(uint16(g.cfgNum(config.DeathContainer)), 0); it != nil {
				it.setParent(nil, nil, p)
				p.inventory[SLOT_BACKPACK] = it
			}
		}
		p.SendIcons()
		p.sendCombatStats()
		p.sendStatusToCast(PlayerStatusClient.SendSkills)
		g.finishDeathLogout(p)
	} else {
		p.skillLoss = true
		if preventLoss != nil {
			p.loginPos = p.masterPos
			g.finishDeathLogout(p)
		}
	}
}

func (g *Game) finishDeathLogout(p *Player) {
	if p.IsRemoved() {
		return
	}
	if g.Scripts != nil {
		g.Scripts.OnLogout(p, true)
	}
	if !p.IsRemoved() {
		if g.saves.ordered != nil {
			g.queueDeparture(p, departureDeath, false, func(removed bool) {
				if removed {
					p.sendReLoginWindow()
				}
			})
			return
		}
		g.removeCreatureDeath(p)
		p.sendReLoginWindow()
	}
}

// A nil item removal returns RET_NOTPOSSIBLE when preventLoss has no preventDrop item.
func (g *Game) consumeProtection(item, removeTarget *Item) {
	if item.Charges() > 1 {
		g.transformItem(item, item.ID, int32(max(0, int(item.Charges())-1)))
		return
	}
	g.internalRemoveItem(removeTarget, -1)
}

func (c *Creature) removeConditionsDeath() {
	for i := 0; i < len(c.conditions); {
		if a := c.conditions[i]; a.Ticks > 0 && (a.ID == enums.CONDITIONID_DEFAULT || a.ID != enums.CONDITIONID_COMBAT) {
			c.endCondition(i)
			continue
		}
		i++
	}
}

func (p *Player) getBlessings() uint32 {
	g := p.g
	if !g.cfgBool(config.Blessings) || (!p.IsPremium() && g.cfgBool(config.BlessingOnlyPremium)) {
		return 0
	}
	var n uint32
	for i := 0; i < 16; i++ {
		if p.blessings&(1<<i) != 0 {
			n++
		}
	}
	return n
}

func (p *Player) lostExperience() uint64 {
	if !p.skillLoss {
		return 0
	}
	var lessLoss int32
	if p.vocation != nil {
		lessLoss = p.vocation.LessLoss
	}
	pct := int64(p.lossPercent[enums.LOSS_EXPERIENCE]) - int64(lessLoss) -
		int64(p.getBlessings())*int64(p.g.cfgNum(config.BlessReduction))
	if pct <= 0 {
		return 0
	}
	percent := float64(pct) / 100.
	if p.level <= 25 {
		return uint64(math.Floor(float64(p.experience) * percent / 10.))
	}
	base := int64(p.level)
	levels := float64(base+50) / 100.
	var lost uint64
	for levels > 1.0 {
		lost += expForLevel(uint32(base)) - expForLevel(uint32(base-1))
		base--
		levels -= 1.
	}
	if levels > 0. {
		lost += uint64(math.Floor(float64(expForLevel(uint32(base))-expForLevel(uint32(base-1))) * levels))
	}
	return uint64(math.Floor(float64(lost) * percent))
}

// Lower the level across each threshold and clamp the vocation stat losses to zero.
func (p *Player) removeExperience(exp uint64, updateStats bool) {
	prev := p.level
	p.experience -= min(exp, p.experience)
	for p.level > 1 && p.experience < expForLevel(p.level) {
		p.level--
		if v := p.vocation; v != nil {
			p.healthMax = max(0, p.healthMax-int32(v.Gain[0]))
			p.manaMax = max(0, p.manaMax-int32(v.Gain[1]))
			p.capacity = max(0, p.capacity-float64(v.GainCap))
		}
	}
	if prev != p.level {
		p.g.publishPlayers()
		if updateStats {
			p.updateBaseSpeed()
			p.g.changeSpeed(&p.Creature, 0)
			p.g.addCreatureHealth(&p.Creature)
		}
		p.SendTextMessage(enums.MSG_EVENT_ADVANCE, fmt.Sprintf("You were downgraded from Level %d to Level %d.", prev, p.level))
	}
	cur, next := expForLevel(p.level), expForLevel(p.level+1)
	if next > cur {
		p.levelPct = percentLevel(p.experience-cur, next-cur)
	} else {
		p.levelPct = 0
	}
	if updateStats {
		p.sendCombatStats()
	}
}

// Apply experience, magic and skill losses in order. Skill percent retains its previous value until reload.
func (p *Player) applyDeathLosses() {
	v := p.vocation
	loss := p.lostExperience()
	p.removeExperience(loss, false)
	percent := 0.0
	if loss != 0 {
		percent = 1.
		if remaining := p.experience; remaining > 0 {
			percent -= float64(remaining-min(loss, remaining)) / float64(remaining)
		}
	}

	var sumMana uint32
	for i := uint32(1); i <= p.magLevel; i++ {
		sumMana += uint32(v.ReqMana(i))
	}
	sumMana += uint32(p.manaSpent)
	lostMana := uint64(math.Ceil(float64(sumMana) * (percent * float64(p.lossPercent[enums.LOSS_MANA]) / 100.)))
	for lostMana > p.manaSpent && p.magLevel > 0 {
		lostMana -= p.manaSpent
		p.manaSpent = v.ReqMana(p.magLevel)
		p.magLevel--
	}
	p.manaSpent -= uint64(max(0, int32(lostMana)))
	if next := v.ReqMana(p.magLevel + 1); next > v.ReqMana(p.magLevel) {
		p.magLevelPct = percentLevel(p.manaSpent, next)
	} else {
		p.magLevelPct = 0
	}

	for i := 0; i < 7; i++ {
		var sumTries uint32
		for c := uint32(11); c <= p.skills[i][SKILL_LEVEL]; c++ {
			sumTries += v.ReqSkillTries(int32(i), int32(c))
		}
		sumTries += p.skills[i][SKILL_TRIES]
		lost := uint32(math.Ceil(float64(sumTries) * (percent * float64(p.lossPercent[enums.LOSS_SKILLS]) / 100.)))
		for lost > p.skills[i][SKILL_TRIES] {
			lost -= p.skills[i][SKILL_TRIES]
			p.skills[i][SKILL_TRIES] = v.ReqSkillTries(int32(i), int32(p.skills[i][SKILL_LEVEL]))
			if p.skills[i][SKILL_LEVEL] < 11 {
				p.skills[i][SKILL_LEVEL] = 10
				p.skills[i][SKILL_TRIES], lost = 0, 0
				break
			}
			p.skills[i][SKILL_LEVEL]--
		}
		p.skills[i][SKILL_TRIES] -= min(lost, p.skills[i][SKILL_TRIES])
	}
}

func (g *Game) playerDropCorpse(p *Player, list []deathEntry) {
	if p.lootDrop == lootDropNone {
		p.pzLocked = false
		if p.health <= 0 {
			p.health, p.mana = p.healthMax, p.manaMax
		}
		p.lootDrop = lootDropFull
		p.sendCombatStats()
		p.SendIcons()
		p.onIdleStatus()
		g.addCreatureHealth(&p.Creature)
		g.internalTeleport(&p.Creature, nil, p.masterPos, false, FLAG_NOLIMIT, true)
		return
	}
	g.creatureDropCorpse(&p.Creature, list)
	if g.cfgBool(config.DeathList) && g.Moderation != nil {
		// The guild frag follows the killers in the same database transaction.
		frag, wl, war := g.fragList(p, list)
		ok, fragSaved := g.Moderation.PlayerDeath(p.guid, p.level, g.nowSeconds(), g.deathKillers(p, list), frag)
		if fragSaved {
			g.guildFragMessages(p, wl, war)
		}
		if !ok {
			g.fail(fmt.Sprintf("[Error - IOLoginData::playerDeath] Cannot save death of %s.", p.name))
		} else if frag != nil && !fragSaved {
			g.fail(fmt.Sprintf("[Error - IOGuild::frag] Cannot save guild kill of %s (war %d).", p.name, frag.WarID))
		}
	}
}

func (g *Game) fragList(victim *Player, list []deathEntry) (frag *persist.GuildKill, wl []deathEntry, war enums.War) {
	size, limit := uint32(len(list)), uint32(g.cfgNum(config.DeathAssists))+1
	if size > limit {
		size = limit
	}
	for i := 0; i < int(size); i++ {
		e := list[i]
		if e.killer == nil {
			continue
		}
		pl := e.killer.player
		if e.killer.master != nil {
			pl = e.killer.master.player
		}
		if pl != nil && victim.isEnemy(pl, false) {
			wl = append(wl, e)
		}
	}
	for _, e := range wl {
		if e.last {
			war = e.warInfo
		}
	}
	if len(wl) == 0 {
		return nil, nil, war
	}
	return &persist.GuildKill{GuildID: war.IDs[war.Type], WarID: war.War}, wl, war
}

func (g *Game) guildFragMessages(victim *Player, wl []deathEntry, war enums.War) {
	var names strings.Builder
	for i, e := range wl {
		if i > 0 {
			if i == len(wl)-1 {
				names.WriteString(" and ")
			} else {
				names.WriteString(", ")
			}
		}
		names.WriteString(e.killer.name)
	}
	self, other := war.Frags[war.Type], war.Frags[warOther(war.Type)]
	if ch := g.guildChatChannel(victim); ch != nil {
		g.guildTalkNick(ch, "", enums.SPEAK_CHANNEL_RA, fmt.Sprintf("Guild member %s was killed by %s. The new score is %d:%d frags (limit %d).",
			victim.name, names.String(), other, self, war.Limit))
	}
	if first := wl[0].killer.player; first != nil {
		if ch := g.guildChatChannel(first); ch != nil {
			g.guildTalkNick(ch, "", enums.SPEAK_CHANNEL_RA, fmt.Sprintf("Opponent %s was killed by %s. The new score is %d:%d frags (limit %d).",
				victim.name, names.String(), self, other, war.Limit))
		}
	}
}

func (g *Game) deathKillers(victim *Player, list []deathEntry) []persist.DeathKiller {
	// Cap the list using DEATH_ASSISTS + 1 as uint32.
	size, limit := uint32(len(list)), uint32(g.cfgNum(config.DeathAssists))+1
	if size > limit {
		size = limit
	}
	out := make([]persist.DeathKiller, 0, size)
	for i := 0; i < int(size); i++ {
		e := list[i]
		k := persist.DeathKiller{Last: e.last, Unjustified: e.unjustified, WarID: e.war}
		switch {
		case e.killer == nil:
			k.Environment = e.name
		default:
			cr, pl := e.killer, e.killer.player
			if cr.master != nil {
				pl = cr.master.player
				k.Environment = cr.NameDescription()
			}
			if pl != nil {
				k.PlayerGUID = pl.guid
			} else {
				k.Environment = cr.NameDescription()
			}
		}
		out = append(out, k)
	}
	return out
}

func (g *Game) creatureDropCorpse(c *Creature, list []deathEntry) {
	var corpse *Item
	if c.monster != nil {
		corpse = g.monsterCorpse(c, list)
	} else {
		corpse = g.playerCreateCorpse(c, list)
	}
	var deny bool
	if g.Scripts != nil {
		deny = !g.Scripts.OnDeath(c, corpse, publicEntries(list))
	}
	if corpse != nil {
		corpse.setFlag(itemVirtual, false) // Clear the virtual cylinder after the death callbacks.
	}
	if corpse == nil || deny {
		return
	}
	g.placeDeathCorpse(c, corpse)
}

func (g *Game) placeDeathCorpse(c *Creature, corpse *Item) {
	tile := c.tile
	if tile == nil {
		return
	}
	var splash *Item
	switch c.race() {
	case enums.RACE_VENOM:
		splash = g.CreateItem(uint16(enums.ITEM_FULLSPLASH), uint16(enums.FLUID_GREEN))
	case enums.RACE_BLOOD:
		splash = g.CreateItem(uint16(enums.ITEM_FULLSPLASH), uint16(enums.FLUID_BLOOD))
	}
	var remainder uint32
	var stack *Item
	if splash != nil {
		g.internalAddItem(cyl{t: tile}, splash, indexWhereever, FLAG_NOLIMIT, &remainder, &stack)
		g.StartDecay(splash)
	}
	g.internalAddItem(cyl{t: tile}, corpse, indexWhereever, FLAG_NOLIMIT, &remainder, &stack)
	if p := c.player; p != nil {
		p.dropLoot(corpse)
	} else if c.monster != nil {
		g.monsterDropLoot(c, corpse)
	}
	g.StartDecay(corpse)
}

func (g *Game) playerCreateCorpse(c *Creature, list []deathEntry) *Item {
	p := c.player
	id := enums.ITEM_FEMALE_CORPSE
	pronoun := "She"
	if p.sex%2 != 0 {
		id, pronoun = enums.ITEM_MALE_CORPSE, "He"
	}
	corpse := g.CreateItem(uint16(id), 0)
	if corpse == nil {
		return nil
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "You recognize %s. %s was killed by ", c.nameDesc, pronoun)
	name := func(e *deathEntry) {
		if e.killer != nil {
			sb.WriteString(e.killer.NameDescription())
			if e.killer.master != nil {
				sb.WriteString(" summoned by " + e.killer.master.NameDescription())
			}
		} else {
			sb.WriteString(e.name)
		}
	}
	name(&list[0])
	if len(list) > 1 {
		a, b := &list[0], &list[1]
		kindA, kindB := a.killer != nil, b.killer != nil
		switch {
		case kindA != kindB:
			sb.WriteString(" and by ")
			name(b)
		case kindB:
			if a.killer.name != b.killer.name {
				sb.WriteString(" and by ")
				name(b)
			}
		case tools.ToLower(a.name) != tools.ToLower(b.name):
			sb.WriteString(" and by " + b.name)
		}
	}
	sb.WriteString(".")
	corpse.attrs.SetString("description", sb.String())
	return corpse
}

// Send the explicit slot removal packet after moving the item.
func (p *Player) dropLoot(corpse *Item) {
	if corpse == nil || !corpse.IsContainer() || p.lootDrop != lootDropFull {
		return
	}
	g := p.g
	if p.frozen() && g.durableLinksOn() {
		return
	}
	loss := p.lossPercent[enums.LOSS_CONTAINERS]
	if g.cfgBool(config.Blessings) {
		start, bless := uint32(g.cfgNum(config.BlessReductionBase)), p.getBlessings()
		decrement := uint32(g.cfgNum(config.BlessReductionDecrement))
		for bless > 0 && loss > 0 {
			loss -= min(loss, start)
			start -= min(start, decrement)
			bless--
		}
	}
	itemLoss := uint32(math.Floor((5. + float64(loss)) * float64(p.lossPercent[enums.LOSS_ITEMS]) / 1000.))
	for i := SLOT_FIRST; i < SLOT_LAST; i++ {
		item := p.inventory[i]
		if item == nil {
			continue
		}
		tmp := uint32(g.roll(1, 100, tools.DistroUniform))
		if p.skull > enums.SKULL_WHITE || (item.IsContainer() && tmp < loss) || (!item.IsContainer() && tmp < itemLoss) {
			from, _ := itemCyl(item)
			g.internalMoveItem(nil, from, cyl{c: corpse}, item, indexWhereever, uint32(item.ItemCount()), 0)
			p.sendInventoryToCast(func(c InventoryClient) { c.SendRemoveInventoryItem(i) })
		}
	}
}

// After three failed saves, still remove the dead player from the map. The session stays open for 0x28.
func (g *Game) removeCreatureDeath(p *Player) {
	if !g.waitRentPlayer(p.guid, "") {
		return
	}
	if p.IsRemoved() || p.tile == nil || !p.closeLogoutShop() {
		return
	}
	p.closeLogoutTradeAndParty()
	saved := false
	var tp persist.TransferPlayer
	if g.Players != nil {
		tp = p.transferRecord(true)
		rec := &tp.Record
		rec.LoginPos, rec.LastLogout = p.loginPos, p.lastLogout
		rec.Mode, rec.RequireItemSave = persist.PlayerSaveFull, false
		p.preSaveVitals(rec)
		if g.storeOwners(logoutCommits, tp) == persist.WorldSaveCommitted {
			p.health, p.mana = rec.Health, rec.Mana
			saved = true
		}
	}
	if !saved {
		log.Printf("Error while saving player: %s.", p.name)
		g.keepOrphan(p, tp)
	}
	p.finishLogout()
	g.removePlacedCreature(&p.Creature)
}

func (p *Player) sendReLoginWindow() {
	if p.client != nil {
		p.client.SendReLoginWindow()
	}
}

func (p *Player) onKilledCreature(target *Creature, e *deathEntry) bool {
	if !p.Creature.onKilledCreatureBase(target, e) {
		return false
	}
	if p.HasFlag(enums.PlayerFlag_NotGenerateLoot) {
		target.lootDrop = lootDropNone
	}
	if target.monster != nil && !target.isPlayerSummon() && !p.HasFlag(enums.PlayerFlag_HasInfiniteStamina) {
		p.addCondition(ConditionSpec{Type: conditionHunting, ID: enums.CONDITIONID_DEFAULT, Ticks: p.g.cfgNum(config.HuntingDuration)})
	}
	if p.HasFlag(enums.PlayerFlag_NotGainInFight) || p.combatZone() != target.combatZone() {
		return true
	}
	tp := target.player
	if tp == nil || inPvPZone(&p.Creature, target) || p.isPartner(tp) || p.isAlly(tp) {
		return true
	}
	// Only the last hit performs the database war lookup.
	var enemy enums.War
	if w, ok := tp.getEnemy(p); ok {
		enemy = w
		if !e.last || p.g.war(&enemy) {
			e.setWar(enemy)
		}
	}
	if !e.justify || !p.HasCondition(conditionInFight, anyConditionSubID) {
		return true
	}
	if !tp.hasAttacked(p.id) && target.Skull() == enums.SKULL_NONE && tp != p && (p.addUnjustifiedKill(tp, enemy.War == 0) || e.last) {
		e.unjustified = true
	}
	p.addInFightTicksFor(true, p.g.cfgNum(config.WhiteSkullTime))
	return true
}

func (p *Player) addInFightTicksFor(pzLock bool, ticks int32) {
	if p.HasFlag(enums.PlayerFlag_NotGainInFight) {
		return
	}
	if pzLock {
		p.pzLocked = true
	}
	if ticks == 0 {
		ticks = p.g.cfgNum(config.PzLocked)
	} else {
		ticks = max(-1, ticks)
	}
	p.addCondition(ConditionSpec{Type: conditionInFight, ID: enums.CONDITIONID_DEFAULT, Ticks: ticks})
}

func (p *Player) addUnjustifiedKill(attacked *Player, countNow bool) bool {
	g := p.g
	if !g.cfgBool(config.UseFragHandler) || p.HasFlag(enums.PlayerFlag_NotGainInFight) || g.worldType != WORLDTYPE_OPEN ||
		p.HasCustomFlag(enums.PlayerCustomFlag_NotGainUnjustified) || p.HasCustomFlag(enums.PlayerCustomFlag_NotGainSkull) || attacked == p {
		return false
	}
	if p.client != nil && countNow {
		p.SendTextMessage(enums.MSG_STATUS_WARNING, "Warning! The murder of "+attacked.name+" was not justified.")
	}
	now := g.nowSeconds()
	const secondsPerDay = 24 * 60 * 60
	today, week := now-secondsPerDay, now-7*secondsPerDay
	var dates []int64
	if g.Moderation != nil {
		dates, _ = g.Moderation.GetUnjustifiedDates(p.guid, now)
	}
	if countNow {
		dates = append(dates, now)
	}
	var tc, wc, mc uint32 = 0, 0, uint32(len(dates))
	for _, d := range dates {
		if d > week {
			wc++
		}
		if d > today {
			tc++
		}
	}
	u := func(k config.NumberKey) uint32 { return uint32(g.cfgNum(k)) }
	d, w, m := u(config.RedDailyLimit), u(config.RedWeeklyLimit), u(config.RedMonthlyLimit)
	if p.skull < enums.SKULL_RED && ((d > 0 && tc >= d) || (w > 0 && wc >= w) || (m > 0 && mc >= m)) {
		p.setSkullEnd(now+int64(g.cfgNum(config.RedSkullLength)), false, enums.SKULL_RED)
	}
	if !g.cfgBool(config.UseBlackSkull) {
		d += u(config.BanDailyLimit)
		w += u(config.BanWeeklyLimit)
		m += u(config.BanMonthlyLimit)
		if (d == 0 || tc < d) && (w == 0 || wc < w) && (m == 0 || mc < m) {
			return true
		}
		if g.Moderation == nil || !g.Moderation.AddAccountBanishment(p.accountID, now+int64(g.cfgNum(config.KillsBanLength)), 20,
			enums.ACTION_BANISHMENT, "Unjustified player killing.", 0, p.guid, "") {
			return true
		}
		p.SendTextMessage(enums.MSG_INFO_DESCR, "You have been banished.")
		g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_GREEN))
		pid := p.id
		g.addEvent(time.Second, func() { g.KickPlayer(pid, false) })
		return true
	}
	d += u(config.BlackDailyLimit)
	w += u(config.BlackWeeklyLimit)
	m += u(config.BlackMonthlyLimit)
	if p.skull < enums.SKULL_BLACK && ((d > 0 && tc >= d) || (w > 0 && wc >= w) || (m > 0 && mc >= m)) {
		p.setSkullEnd(now+int64(g.cfgNum(config.BlackSkullLength)), false, enums.SKULL_BLACK)
		p.clearTarget() // Clearing the target during death sends no explicit 0xA3.
		p.destroySummons()
	}
	return true
}

var _ = strconv.Itoa
var _ = items.GroupNone
