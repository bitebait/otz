// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"log"
	"slices"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

type guildState struct {
	name, rankName, nick string
	invites              []uint32
	wars                 map[uint32]enums.War
}

func (p *Player) loadGuild(rec *persist.PlayerRecord) {
	p.guild = guildState{name: rec.GuildName, rankName: rec.RankName, nick: rec.GuildNick}
	p.guild.invites = append([]uint32(nil), rec.GuildInvites...)
	for _, w := range rec.Wars {
		p.addEnemy(w.Guild, enums.War{War: w.War, Type: w.Type})
	}
}

// GuildName returns the name of the player's guild.
func (p *Player) GuildName() string { return p.guild.name }

// RankName returns the name of the player's guild rank.
func (p *Player) RankName() string { return p.guild.rankName }

// GuildNick returns the player's nickname within the guild.
func (p *Player) GuildNick() string { return p.guild.nick }

func (p *Player) isGuildInvited(guildID uint32) bool {
	return slices.Contains(p.guild.invites, guildID)
}

func (p *Player) hasEnemy() bool { return len(p.guild.wars) != 0 }
func (p *Player) addEnemy(guild uint32, w enums.War) {
	if p.guild.wars == nil {
		p.guild.wars = make(map[uint32]enums.War)
	}
	p.guild.wars[guild] = w
}
func (p *Player) removeEnemy(guild uint32) { delete(p.guild.wars, guild) }

func (p *Player) getEnemy(o *Player) (enums.War, bool) {
	if p.guildID == 0 || o == nil || o.IsRemoved() {
		return enums.War{}, false
	}
	guild := o.guildID
	if guild == 0 {
		return enums.War{}, false
	}
	w, ok := p.guild.wars[guild]
	return w, ok
}

func (p *Player) isEnemy(o *Player, allies bool) bool {
	if p.guildID == 0 || o == nil || o.IsRemoved() {
		return false
	}
	guild := o.guildID
	if guild == 0 {
		return false
	}
	if len(p.guild.wars) == 0 {
		return false
	}
	if (p.g.worldType != WORLDTYPE_OPTIONAL || p.g.cfgBool(config.OptionalWarAttackAlly)) && allies && p.guildID == guild {
		return true
	}
	_, inWar := p.guild.wars[guild]
	return inWar
}

func (p *Player) isAlly(o *Player) bool {
	return len(p.guild.wars) != 0 && o != nil && o.guildID == p.guildID
}

// GuildEmblemFor returns the relationship emblem this player sees for the creature.
func (p *Player) GuildEmblemFor(c *Creature) enums.GuildEmblems {
	op := c.player
	if op == nil || !op.hasEnemy() {
		return c.guildEmblem
	}
	if op.isEnemy(p, false) {
		return enums.EMBLEM_RED
	}
	if op.guildID == p.guildID {
		return enums.EMBLEM_GREEN
	}
	return enums.EMBLEM_BLUE
}

func (p *Player) leaveGuild() {
	p.closeGuildChannel()
	p.guild.wars = nil
	p.g.updateCreatureEmblem(&p.Creature)
	p.guildLevel = enums.GUILDLEVEL_NONE
	p.guildID, p.rankID = 0, 0
	p.guild.name, p.guild.rankName, p.guild.nick = "", "", ""
}

func (p *Player) setGuildLevel(level enums.GuildLevel, rank uint32) bool {
	if p.g.GuildRecords == nil {
		return false
	}
	id, name, ok := p.g.GuildRecords.GetRankEx(rank, p.guildID, level)
	if !ok {
		return false
	}
	p.guildLevel = level
	p.guild.rankName = name
	p.rankID = id
	return true
}

func (p *Player) sendCreatureEmblem(c *Creature) {
	if p.client == nil || c.removed || !p.CanSeeCreature(c) || !p.CanSee(c.Position()) || c.tile == nil {
		return
	}
	stackpos := c.tile.clientIndexOfCreature(p, c)
	if stackpos >= 10 {
		return
	}
	p.sendMapToCast(func(client MapCreatureClient) { client.SendCreatureEmblem(c, c.Position(), uint32(stackpos)) })
}

func (g *Game) updateCreatureEmblem(c *Creature) {
	for _, s := range g.spectators(c.Position()) {
		if sp := s.player; sp != nil {
			sp.sendCreatureEmblem(c)
		}
	}
}

func (g *Game) applyGuildJoin(p *Player, guildID, rankID uint32, guildName string, creation bool) {
	p.guildID, p.guild.name = guildID, guildName
	level := enums.GUILDLEVEL_MEMBER
	if creation {
		level = enums.GUILDLEVEL_LEADER
	}
	p.setGuildLevel(level, rankID)
	p.guild.invites = nil
}

func (g *Game) joinGuild(p *Player, guildID uint32) bool {
	if g.GuildRecords == nil {
		return false
	}
	rankID, name, ok := g.GuildRecords.JoinGuild(p.guid, guildID)
	if !ok {
		return false
	}
	g.applyGuildJoin(p, guildID, rankID, name, false)
	return true
}

func (g *Game) createGuild(p *Player, name string) bool {
	if g.GuildRecords == nil {
		return false
	}
	guildID, rankID, ok := g.GuildRecords.CreateGuild(name, p.guid)
	if !ok {
		return false
	}
	g.applyGuildJoin(p, guildID, rankID, name, true)
	return true
}

func (g *Game) disbandGuild(guildID uint32) bool {
	// Update online memberships and wars after the store commits the disband.
	if g.GuildRecords == nil || !g.GuildRecords.DisbandGuild(guildID) {
		return false
	}
	for _, o := range g.OnlinePlayers() {
		if o.guildID == guildID {
			o.leaveGuild()
		} else if _, atWar := o.guild.wars[guildID]; atWar {
			o.removeEnemy(guildID)
			g.updateCreatureEmblem(&o.Creature)
		}
		o.guild.invites = slices.DeleteFunc(o.guild.invites, func(id uint32) bool { return id == guildID })
	}
	g.chat.deleteGuildChannel(guildID)
	return true
}

func (g *Game) changeRank(guildID uint32, oldName, newName string) bool {
	if g.GuildRecords == nil {
		return false
	}
	rankID, ok := g.GuildRecords.ChangeRank(guildID, oldName, newName)
	if !ok {
		return false
	}
	for _, o := range g.OnlinePlayers() {
		if o.rankID == rankID {
			o.guild.rankName = newName
		}
	}
	return true
}

func (g *Game) war(enemy *enums.War) bool {
	if g.GuildRecords == nil {
		return false
	}
	res, ok := g.GuildRecords.GuildWar(enemy.War, enemy.Type)
	if !ok {
		return false
	}
	*enemy = res.War
	if !res.Ended {
		return true
	}
	for _, o := range g.OnlinePlayers() {
		if o.IsRemoved() {
			continue
		}
		update := false
		if o.guildID == enemy.IDs[enums.WAR_GUILD] {
			o.removeEnemy(enemy.IDs[enums.WAR_ENEMY])
			update = true
		} else if o.guildID == enemy.IDs[enums.WAR_ENEMY] {
			o.removeEnemy(enemy.IDs[enums.WAR_GUILD])
			update = true
		}
		if update {
			g.updateCreatureEmblem(&o.Creature)
		}
	}
	winner, loser := enemy.Names[enemy.Type], enemy.Names[warOther(enemy.Type)]
	g.broadcastWarEnd(winner + " has just won the war against " + loser + ".")
	return true
}

func warOther(t enums.WarType) enums.WarType {
	if t == enums.WAR_GUILD {
		return enums.WAR_ENEMY
	}
	return enums.WAR_GUILD
}

func (g *Game) broadcastWarEnd(text string) {
	log.Printf("> Broadcasted message: \"%s\".", text)
	for _, o := range g.OnlinePlayers() {
		o.SendTextMessage(enums.MSG_EVENT_ADVANCE, text)
	}
}

// SetPlayerGuildID changes the player's guild membership.
func (g *Game) SetPlayerGuildID(p *Player, id uint32) bool {
	g.assertOnQueue("SetPlayerGuildID")
	if g.GuildRecords == nil {
		return false
	}
	if p.guildID != 0 {
		p.leaveGuild()
		if id == 0 {
			return true
		}
		if g.GuildRecords.GuildExists(id) {
			return g.joinGuild(p, id)
		}
		return false
	}
	if id != 0 && g.GuildRecords.GuildExists(id) {
		return g.joinGuild(p, id)
	}
	return false
}

// SetPlayerGuildLevel changes the player's level within the guild.
func (g *Game) SetPlayerGuildLevel(p *Player, level enums.GuildLevel, rank uint32) bool {
	g.assertOnQueue("SetPlayerGuildLevel")
	return p.setGuildLevel(level, rank)
}

// SetPlayerGuildNick changes the player's nickname within the guild.
func (g *Game) SetPlayerGuildNick(p *Player, nick string) {
	g.assertOnQueue("SetPlayerGuildNick")
	p.guild.nick = nick
}

// GuildIDByName looks up a guild identifier by name.
func (g *Game) GuildIDByName(name string) (uint32, bool) {
	g.assertOnQueue("GuildIDByName")
	if g.GuildRecords == nil {
		return 0, false
	}
	return g.GuildRecords.GetGuildIDByName(name)
}

// GuildMotd looks up a guild's message of the day.
func (g *Game) GuildMotd(guildID uint32) (string, bool) {
	g.assertOnQueue("GuildMotd")
	if g.GuildRecords == nil || !g.GuildRecords.GuildExists(guildID) {
		return "", false
	}
	return g.GuildRecords.GetMotd(guildID), true
}

// GuildAddEnemy updates the online guild members' war state and emblems.
func (g *Game) GuildAddEnemy(guild, enemy uint32, w enums.War) uint32 {
	g.assertOnQueue("GuildAddEnemy")
	if w.Type != enums.WAR_GUILD && w.Type != enums.WAR_ENEMY {
		return 0
	}
	var count uint32
	for _, o := range g.OnlinePlayers() {
		if o.IsRemoved() || o.guildID != guild {
			continue
		}
		count++
		o.addEnemy(enemy, w)
		g.updateCreatureEmblem(&o.Creature)
	}
	return count
}

// GuildRemoveEnemy clears the enemy guild from online members' war state.
func (g *Game) GuildRemoveEnemy(guild, enemy uint32) uint32 {
	g.assertOnQueue("GuildRemoveEnemy")
	var count uint32
	for _, o := range g.OnlinePlayers() {
		if o.IsRemoved() || o.guildID != guild {
			continue
		}
		count++
		o.removeEnemy(enemy)
		g.updateCreatureEmblem(&o.Creature)
	}
	return count
}

// GuildEmblemFor returns the guild relationship emblem between two creatures.
func (g *Game) GuildEmblemFor(c, target *Creature) enums.GuildEmblems {
	g.assertOnQueue("GuildEmblemFor")
	return c.GuildEmblem(target)
}

// SetGuildEmblem sets the creature's guild emblem.
func (g *Game) SetGuildEmblem(c *Creature, e enums.GuildEmblems) {
	g.assertOnQueue("SetGuildEmblem")
	c.guildEmblem = e
	g.updateCreatureEmblem(c)
}
