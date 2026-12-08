// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
)

func (g *Game) monsterCorpse(c *Creature, killers []deathEntry) *Item {
	t := c.monster.typ()
	corpse := g.CreateItem(uint16(t.LookCorpse), 0)
	if corpse == nil {
		return nil
	}
	if t.CorpseUnique != 0 {
		corpse.SetUniqueID(t.CorpseUnique)
	}
	if t.CorpseAction != 0 {
		corpse.SetActionID(t.CorpseAction)
	}
	if len(killers) == 0 || killers[0].killer == nil {
		return corpse
	}
	killer := killers[0].killer
	if len(killers) > 1 && killers[1].damage > killers[0].damage {
		killer = killers[1].killer
	}
	if killer != nil {
		if p := killer.combatPlayer(); p != nil {
			// The configured threshold is in minutes.
			if limit := g.cfgNum(config.StaminaDestroyLoot); limit > 0 && p.Stamina() <= uint64(limit)*STAMINA_MULTIPLIER {
				c.lootDrop = lootDropNone
			}
			corpse.attrs.SetInt("corpseowner", int32(p.guid))
		}
	}
	return corpse
}

func (g *Game) monsterDropLoot(c *Creature, corpse *Item) {
	if !corpse.IsContainer() || c.lootDrop != lootDropFull {
		return
	}
	t := c.monster.typ()
	g.fillMonsterLoot(corpse, t.Loot)
	g.startItemTreeDecay(corpse)
	ownerID, _ := corpse.attrs.Int("corpseowner")
	if ownerID == 0 {
		return
	}
	p := g.playerByGUID(uint32(ownerID))
	if p == nil {
		return
	}
	if g.cfg().AutoLootEnabled() {
		defer g.collectAutoLoot(p, corpse)
	}
	message := t.LootMessage
	if message == datapack.MonsterLootMsgIgnore {
		message = g.cfgNum(config.LootMessage)
	}
	if message < datapack.MonsterLootMsgPlayer {
		return
	}
	class := enums.MessageClasses(g.cfgNum(config.LootMessageType))
	names := []string{}
	queue := []*Item{corpse}
	for len(queue) != 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, item := range parent.Contents() {
			names = append(names, itemNameDescription(item.Type(), item, -1, true))
			if item.IsContainer() && len(item.Contents()) != 0 {
				queue = append(queue, item)
			}
		}
	}
	content := "nothing"
	if len(names) != 0 {
		content = strings.Join(names, ", ")
	}
	text := fmt.Sprintf("Loot of %s: %s.", t.NameDescription, content)
	if party := p.party; party != nil && message > datapack.MonsterLootMsgPlayer {
		party.broadcast(class, text, false)
	} else if message == datapack.MonsterLootMsgPlayer || message == datapack.MonsterLootMsgBoth {
		p.SendTextMessage(class, text)
	}
}

func (g *Game) fillMonsterLoot(parent *Item, blocks []datapack.MonsterLoot) {
	g.addMonsterLoot(parent, blocks, true)
}

func (g *Game) addMonsterLoot(parent *Item, blocks []datapack.MonsterLoot, publishUIDs bool) {
	for _, loot := range blocks {
		if containerFull(parent) {
			return
		}
		if len(loot.IDs) == 0 {
			continue
		}
		random := g.monsterRoll(0, 100000)
		roll := math.Ceil(float64(random) / g.cfgDouble(config.RateLoot))
		id := loot.IDs[g.monsterRoll(0, int32(len(loot.IDs))-1)]
		if !(roll >= 0 && roll < float64(loot.Chance)) {
			continue
		}
		chance := uint32(roll)
		var amount uint16
		if g.Items.Get(int32(id)).Stackable && loot.Count != 0 {
			amount = uint16(chance%uint32(loot.Count)) + 1
		}
		item := g.CreateItem(id, amount)
		if item == nil {
			continue
		}
		if loot.SubType != -1 {
			item.SetSubType(uint16(loot.SubType))
		}
		if loot.ActionID != -1 {
			item.SetActionID(loot.ActionID)
		}
		if loot.UniqueID != -1 {
			item.setUniqueID(loot.UniqueID, false)
		}
		if loot.Text != "" {
			item.attrs.SetString("text", loot.Text)
		}
		if item.IsContainer() && len(loot.Children) != 0 {
			g.addMonsterLoot(item, loot.Children, false)
			if len(item.Contents()) == 0 {
				continue
			}
		}
		if publishUIDs && g.Scripts != nil {
			g.publishLoadedHouseUIDs(item)
		}
		parent.internalAddThing(item)
	}
}

func (p *Player) canOpenCorpse(guid uint32) bool {
	if p.guid == guid || p.HasCustomFlag(enums.PlayerCustomFlag_GamemasterPrivileges) {
		return true
	}
	if p.party == nil {
		return false
	}
	owner := p.g.playerByGUID(guid)
	return owner != nil && owner.party == p.party
}

func (g *Game) distributeKillExperience(victim *Creature) {
	if !victim.skillLoss || (victim.player == nil && victim.monster == nil) {
		return
	}
	ids := make([]uint32, 0, len(victim.damageMap))
	for id := range victim.damageMap {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var damage killDamage
	for _, id := range ids {
		if attacker := g.CreatureByID(id); attacker != nil && attacker != victim {
			g.creditKillExperience(victim, attacker, &damage)
		}
	}
}

type killDamage struct {
	total float64
	valid bool
}

func (d *killDamage) ratio(victim, attacker *Creature) float64 {
	if !d.valid {
		d.total = 0
		for _, entry := range victim.damageMap {
			d.total += float64(uint32(entry.total))
		}
		d.valid = true
	}
	if d.total == 0 {
		return 0
	}
	return float64(uint32(victim.damageMap[attacker.id].total)) / d.total
}

// creditKillExperience ports Creature::onAttackedCreatureKilled and the victim's damage ratio.
func (g *Game) creditKillExperience(victim, attacker *Creature, damage *killDamage) {
	var exp float64
	fromMonster := victim.player == nil
	switch {
	case victim.monster != nil:
		if !victim.skillLoss || victim.monster.typ().Experience == 0 {
			return
		}
		exp = damage.ratio(victim, attacker) * float64(victim.monster.typ().Experience)
	case victim.player != nil:
		v, a := victim.player, attacker.player
		rate := g.cfgDouble(config.RatePvpExperience)
		if !v.skillLoss || rate <= 0 || a == nil || v.level == 0 {
			return
		}
		level := float64(a.level)
		if lo, hi := g.cfgDouble(config.EfpMinThreshold), g.cfgDouble(config.EfpMaxThreshold); lo > 0 && v.level < uint32(math.Floor(level*lo)) ||
			hi > 0 && v.level > uint32(math.Floor(level*hi)) {
			return
		}
		exp = math.Floor(damage.ratio(victim, attacker)*max(0, 1-math.Floor(level*.9)/float64(v.level))*.05*float64(v.experience)) * rate
	default:
		return
	}
	if damage.total > 0 {
		g.gainCreatureExperience(attacker, exp, fromMonster, damage)
	}
}

func (g *Game) creatureGainExperience(c *Creature, exp float64, fromMonster bool) float64 {
	return g.gainCreatureExperience(c, exp, fromMonster, nil)
}

func (g *Game) gainCreatureExperience(c *Creature, exp float64, fromMonster bool, damage *killDamage) float64 {
	if exp <= 0 {
		return exp
	}
	if p := c.player; p != nil {
		if s := p.party; s != nil && s.active && s.enabled {
			s.shareKillExperience(exp, fromMonster, damage)
			exp, _ = p.rateKillExperience(exp, fromMonster)
			return exp
		}
		return p.gainKillExperience(exp, fromMonster, damage)
	}
	if c.master != nil {
		exp = g.gainCreatureExperience(c.master, exp/2, fromMonster, damage)
	} else {
		exp *= g.cfgDouble(config.RateExperience)
	}
	g.showKillExperience(c, exp)
	return exp
}

func (g *Game) showKillExperience(c *Creature, exp float64) {
	color := int16(g.cfgNum(config.ExperienceColor))
	if color < 0 {
		color = int16(g.monsterRoll(0, 255))
	}
	g.animatedText(c.Position(), enums.Color(uint8(color)), strconv.FormatUint(uint64(exp), 10))
}

func (p *Player) rateKillExperience(exp float64, fromMonster bool) (float64, bool) {
	if exp <= 0 || p.HasFlag(enums.PlayerFlag_NotGainExperience) {
		return exp, false
	}
	if !fromMonster {
		return exp, true
	}
	g, mult := p.g, float64(1)
	if p.vocation != nil {
		mult = p.vocation.ExperienceMultiplier()
	}
	exp *= p.skillRates[enums.SKILL__LEVEL] * g.ExperienceStage(p.level, mult)
	if g.cfg() == nil {
		return exp, true
	}
	minutes := int32(p.StaminaMinutes())
	staminaBonus := p.IsPremium() || !g.cfgBool(config.StaminaBonusPremium)
	switch {
	case p.HasFlag(enums.PlayerFlag_HasInfiniteStamina), minutes >= g.cfgNum(config.StaminaLimitTop):
		if staminaBonus {
			exp *= g.cfgDouble(config.RateStaminaAbove)
		}
	case minutes <= 0:
		exp = 0
	case minutes < g.cfgNum(config.StaminaLimitBottom):
		exp *= g.cfgDouble(config.RateStaminaUnder)
	}
	return exp, true
}

func (p *Player) gainKillExperience(exp float64, fromMonster bool, damage *killDamage) float64 {
	exp, ok := p.rateKillExperience(exp, fromMonster)
	if !ok {
		return exp
	}
	if fromMonster && p.cast.active && len(p.cast.viewers) != 0 {
		if percent := p.g.cfg().ChatCast().ExpBonusPercent; percent != 0 {
			exp += exp * (float64(percent) / 100)
		}
	}
	if exp >= float64(p.level) && p.vocation != nil {
		p.addCondition(ConditionSpec{Type: conditionSoul, ID: enums.CONDITIONID_DEFAULT, Ticks: 4 * 60 * 1000,
			SoulGain: p.vocation.GainAmount[datapack.GainSoul], SoulTicks: p.vocation.GainTicks[datapack.GainSoul] * 1000})
	}
	award := uint64(exp)
	// A level-advance script can change the victim's damage history before the next credit.
	if damage != nil && p.g.Scripts != nil && p.experience+award >= expForLevel(p.level+1) {
		damage.valid = false
	}
	p.addExperience(award)
	if exp > 0 { // Player calls Creature::onGainExperience after its own rate adjustment.
		p.g.showKillExperience(&p.Creature, exp)
	}
	return exp
}

func (s *party) shareExperience(exp float64, fromMonster bool) {
	s.shareKillExperience(exp, fromMonster, nil)
}

func (s *party) shareKillExperience(exp float64, fromMonster bool, damage *killDamage) {
	if exp >= float64(s.leader.g.cfgNum(config.ExtraPartyLimit)) {
		exp += exp * (float64(s.leader.g.cfgNum(config.ExtraPartyPercent)) / 100)
	}
	exp /= float64(len(s.members) + 1)
	s.leader.gainKillExperience(exp, fromMonster, damage)
	// The leader's advance callback can change the party before the member list is read.
	members := append([]*Player(nil), s.members...)
	for _, p := range members {
		p.gainKillExperience(exp, fromMonster, damage)
	}
}
