// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

type host struct{ s *Server } // s.Game is read per call because runtime initializes before Game

func (h host) bindScriptPorts(d *script.Deps) {
	d.Monster = h
	d.WorldAdmin = h
	d.EntityLookup = h
	d.Map = h
	d.WorldItems = h
	d.CreatureAppearance = h
	d.Effects = h
	d.Spell = h
	d.Combat = h
	d.Housing = h
	d.PlayerDirectory = h
	d.PlayerEconomy = h
	d.MailDepot = h
	d.Channel = h
	d.Guild = h
	d.NPCControl = h
	d.NPCCommerce = h
	d.NPCPlayerServices = h
	d.CurrentModeration = h.Moderation

	d.Cast = h
	d.CreatureIcons = h
	d.PlayerParty = h
	d.CastingPlayers = h
	d.PlayerState = h
	d.ExperienceStageList = h
	d.CreaturePath = h
	d.PlayerFollow = h
	d.WorldQuery = h
	d.TeleportItem = h
	d.ItemRelations = h
	d.SearchString = h
	d.PlayerPartner = h
	d.WorldTime = h

	d.OpenChannel = h.OpenChannel
	d.SteerCreature = h.SteerCreature
	d.ChannelList = h.ChannelList
	d.GroupIDs = h.GroupIDs
	d.ChangePlayerName = h.ChangePlayerName
	d.CreatureStorageList = h.CreatureStorageList
	d.CreatureChannelSay = h.CreatureChannelSay
	d.PlayerClientVersion = h.PlayerClientVersion
	d.PlayerOperatingSystem = h.PlayerOperatingSystem
}

type hCreature struct{ *world.Creature }

type hPlayer struct{ *world.Player }

// SkullType reports the marker this creature shows for the target.
func (c hCreature) SkullType(target script.Creature) enums.Skulls {
	return c.Creature.SkullType(unwrapCreature(target))
}

// AsPlayer returns a player view when the creature is a player.
func (c hCreature) AsPlayer() script.Player {
	if p := c.Creature.Player(); p != nil {
		return hPlayer{p}
	}
	return nil
}

// SkullType reports the target marker from the player's point of view.
func (p hPlayer) SkullType(target script.Creature) enums.Skulls {
	return p.Creature.SkullType(unwrapCreature(target))
}

// AsPlayer returns the existing script player view.
func (p hPlayer) AsPlayer() script.Player { return p }

// Target returns the creature's current attack target, if any.
func (c hCreature) Target() script.Creature { return wrapCreature(c.Creature.Target()) }

// Target returns the player's current attack target, if any.
func (p hPlayer) Target() script.Creature { return wrapCreature(p.Player.Target()) }

// Master returns the creature that controls this summon, if any.
func (c hCreature) Master() script.Creature { return wrapCreature(c.Creature.Master()) }

// Summons returns the creatures this creature controls.
func (c hCreature) Summons() []script.Creature { return wrapCreatures(c.Creature.Summons()) }

// Targets returns the attack candidates exposed to scripts.
func (c hCreature) Targets() []script.Creature { return wrapCreatures(c.Creature.Targets()) }

// Friends returns the friendly creatures exposed to scripts.
func (c hCreature) Friends() []script.Creature { return wrapCreatures(c.Creature.Friends()) }

// Master returns the controller exposed by the player's creature view.
func (p hPlayer) Master() script.Creature { return wrapCreature(p.Player.Master()) }

// Summons returns the creatures summoned by the player.
func (p hPlayer) Summons() []script.Creature { return wrapCreatures(p.Player.Summons()) }

// Targets returns the attack candidates exposed by the player's creature view.
func (p hPlayer) Targets() []script.Creature { return wrapCreatures(p.Player.Targets()) }

// Friends returns the friendly creatures exposed by the player's creature view.
func (p hPlayer) Friends() []script.Creature { return wrapCreatures(p.Player.Friends()) }

func wrapCreatures(list []*world.Creature) []script.Creature {
	if list == nil {
		return nil
	}
	out := make([]script.Creature, len(list))
	for i, c := range list {
		out[i] = wrapCreature(c)
	}
	return out
}

// SendToChannel delivers channel speech to the wrapped player.
func (p hPlayer) SendToChannel(from script.Creature, t enums.SpeakClasses, text string, ch uint16, rvrTime uint32) {
	p.Player.SendToChannel(unwrapCreature(from), t, text, ch, rvrTime)
}

var (
	_ script.Creature = hCreature{}
	_ script.Player   = hPlayer{}
)

func unwrapCreature(c script.Creature) *world.Creature {
	switch v := c.(type) {
	case hCreature:
		return v.Creature
	case hPlayer:
		return &v.Player.Creature
	}
	return nil
}

func unwrapPlayer(p script.Player) *world.Player {
	if v, ok := p.(hPlayer); ok {
		return v.Player
	}
	return nil
}

// WrapCreature exposes an existing world creature to scripts.
func (h host) WrapCreature(c *world.Creature) script.Creature { return wrapCreature(c) }

func wrapCreature(c *world.Creature) script.Creature {
	if c == nil {
		return nil
	}
	if p := c.Player(); p != nil {
		return hPlayer{p}
	}
	return hCreature{c}
}

func wrapPlayers(list []*world.Player) []script.Player {
	out := make([]script.Player, len(list))
	for i, p := range list {
		out[i] = hPlayer{p}
	}
	return out
}

// WrapPlayer exposes an existing world player to scripts.
func (h host) WrapPlayer(p *world.Player) script.Player {
	if p == nil {
		return nil
	}
	return hPlayer{p}
}

// Creature and player lookup.

// CreatureByID wraps the live creature identified by id for scripts.
func (h host) CreatureByID(id uint32) script.Creature {
	if h.s.Game == nil {
		return nil
	}
	return h.WrapCreature(h.s.Game.CreatureByID(id))
}

// RemoveCreature removes a script creature from the live map.
func (h host) RemoveCreature(c script.Creature) {
	if wc := unwrapCreature(c); wc != nil {
		h.s.Game.RemoveCreature(wc)
	}
}

// OnlinePlayers returns the currently connected players exposed to scripts.
func (h host) OnlinePlayers() []script.Player {
	if h.s.Game == nil {
		return []script.Player{}
	}
	return wrapPlayers(h.s.Game.OnlinePlayers())
}

// CreatureByName looks up a live creature by its name.
func (h host) CreatureByName(name string) script.Creature {
	return wrapCreature(h.s.Game.CreatureByName(name))
}

// CreatureByNameFrom resolves player name selectors from scripts and commands.
func (h host) CreatureByNameFrom(name string, source tools.NameSource) script.Creature {
	return wrapCreature(h.s.Game.CreatureByNameFrom(name, source))
}

// PlayerByNameWildcard resolves a player name or prefix and returns the lookup result.
func (h host) PlayerByNameWildcard(name string) (script.Player, enums.ReturnValue) {
	p, rv := h.s.Game.PlayerByNameWildcard(name)
	return h.WrapPlayer(p), rv
}

// PlayerByNameWildcardFrom resolves a selector using its origin.
func (h host) PlayerByNameWildcardFrom(name string, source tools.NameSource) (script.Player, enums.ReturnValue) {
	p, rv := h.s.Game.PlayerByNameWildcardFrom(name, source)
	return h.WrapPlayer(p), rv
}

// Spectators collects creatures in the requested rectangle and floor range.
func (h host) Spectators(pos position.Position, rangeX, rangeY int32, multifloor bool) []script.Creature {
	list := h.s.Game.Spectators(pos, rangeX, rangeY, multifloor)
	out := make([]script.Creature, len(list))
	for i, c := range list {
		out[i] = wrapCreature(c)
	}
	return out
}

// Creature icons, parties and casts.

// CreatureShield returns the creature's stored party shield.
func (h host) CreatureShield(c script.Creature) enums.PartyShields {
	return unwrapCreature(c).Shield()
}

// CreaturePartyShield reports the party marker visible to an observer.
func (h host) CreaturePartyShield(observer, target script.Creature) enums.PartyShields {
	return unwrapCreature(observer).PartyShield(unwrapCreature(target))
}

// SetCreaturePartyShield updates the party marker exposed by the creature.
func (h host) SetCreaturePartyShield(c script.Creature, shield enums.PartyShields) {
	h.s.Game.SetCreaturePartyShield(unwrapCreature(c), shield)
}

// SetCreatureSkullType updates the skull marker exposed by the creature.
func (h host) SetCreatureSkullType(c script.Creature, skull enums.Skulls) {
	h.s.Game.SetCreatureSkullType(unwrapCreature(c), skull)
}

// PartyLeader returns the wrapped leader of the player's party, if any.
func (h host) PartyLeader(p script.Player) script.Player {
	if wp := unwrapPlayer(p); wp != nil {
		return h.WrapPlayer(wp.PartyLeader())
	}
	return nil
}

// PlayerJoinParty handles acceptance of an invitation from the given leader.
func (h host) PlayerJoinParty(pid, leaderID uint32) {
	h.s.Game.PlayerJoinParty(pid, leaderID)
}

// PlayerLeaveParty removes the player from the party, honoring the forced flag.
func (h host) PlayerLeaveParty(pid uint32, forced bool) {
	h.s.Game.PlayerLeavePartyForced(pid, forced)
}

// CastDetails returns the settings of the player's current broadcast.
func (h host) CastDetails(p script.Player) world.CastDetails {
	if wp := unwrapPlayer(p); wp != nil {
		return wp.CastDetails()
	}
	return world.CastDetails{}
}

// SetCasting enables or disables the player's broadcast.
func (h host) SetCasting(p script.Player, active bool) {
	if wp := unwrapPlayer(p); wp != nil {
		wp.SetCasting(active)
	}
}

// SetCastPassword updates the password required to join the player's broadcast.
func (h host) SetCastPassword(p script.Player, password string) {
	if wp := unwrapPlayer(p); wp != nil {
		wp.SetCastPassword(password)
	}
}

// SetCastDescription updates the description shown for the player's broadcast.
func (h host) SetCastDescription(p script.Player, description string) {
	if wp := unwrapPlayer(p); wp != nil {
		wp.SetCastDescription(description)
	}
}

// SetCastAccess adds or removes a name from the selected cast access list.
func (h host) SetCastAccess(p script.Player, name string, ban, enable bool) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.SetCastAccess(name, ban, enable)
}

// CastAccess lists the named entries in the selected cast access list.
func (h host) CastAccess(p script.Player, ban bool) []world.CastAccessEntry {
	wp := unwrapPlayer(p)
	if wp == nil {
		return nil
	}
	return wp.CastAccess(ban)
}

// CastViewers lists the viewers watching the player's broadcast.
func (h host) CastViewers(p script.Player) []world.CastViewerEntry {
	wp := unwrapPlayer(p)
	if wp == nil {
		return nil
	}
	return wp.CastViewers()
}

// KickCastViewer disconnects the named viewer from the player's broadcast.
func (h host) KickCastViewer(p script.Player, name string) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.KickCastViewer(name)
}

// CastingPlayers returns the script views of players with an active broadcast.
func (h host) CastingPlayers() []script.Player {
	if h.s.Game == nil {
		return nil
	}
	return wrapPlayers(h.s.Game.CastingPlayers())
}

// Player state and directory.

// SetPlayerPzLocked sets whether the player is barred from entering protection zones.
func (h host) SetPlayerPzLocked(p script.Player, locked bool) {
	if wp := unwrapPlayer(p); wp != nil {
		h.s.Game.SetPlayerPzLocked(wp, locked)
	}
}

// PlayerTradeState returns the player's current trade phase.
func (h host) PlayerTradeState(p script.Player) uint8 {
	if wp := unwrapPlayer(p); wp != nil {
		return h.s.Game.PlayerTradeState(wp)
	}
	return 0
}

// PlayerModes returns the player's chase, fight, and secure modes in that order.
func (h host) PlayerModes(p script.Player) (world.ChaseMode, world.FightMode, world.SecureMode) {
	if wp := unwrapPlayer(p); wp != nil {
		return h.s.Game.PlayerModes(wp)
	}
	return 0, 0, 0
}

// PlayerPartner returns the persistent identifier of the player's spouse.
func (h host) PlayerPartner(p script.Player) uint32 {
	if wp := unwrapPlayer(p); wp != nil {
		return h.s.Game.PlayerPartner(wp)
	}
	return 0
}

// SetPlayerPartner records the spouse's persistent identifier on the player.
func (h host) SetPlayerPartner(p script.Player, guid uint32) {
	if wp := unwrapPlayer(p); wp != nil {
		wp.SetMarriagePartner(guid)
	}
}

// PlayerGUIDByName resolves a player name with the requested world scope.
func (h host) PlayerGUIDByName(name string, multiworld bool) (uint32, bool) {
	return h.s.Game.PlayerGUIDByName(name, multiworld)
}

// PlayerGUIDByNameFrom resolves a selector in the requested world scope.
func (h host) PlayerGUIDByNameFrom(name string, multiworld bool, source tools.NameSource) (uint32, bool) {
	return h.s.Game.PlayerGUIDByNameFrom(name, multiworld, source)
}

// PlayerNameByGUID resolves a persistent player ID with the requested world scope.
func (h host) PlayerNameByGUID(guid uint32, multiworld bool) (string, bool) {
	return h.s.Game.NameByGUID(guid, multiworld)
}

// IPByName returns the last known IP address for the named player.
func (h host) IPByName(name string) uint32 { return h.s.Game.IPByName(name) }

// AccountIDByName resolves the account that owns the named character.
func (h host) AccountIDByName(name string) uint32 { return h.s.Game.AccountIDByName(name) }

// AccountIDByAccount resolves an account ID from the login name.
func (h host) AccountIDByAccount(account string) uint32 { return h.s.Game.AccountIDByAccount(account) }

// Group finds the configured group for the numeric ID.
func (h host) Group(id uint32) *datapack.Group { return h.s.Game.Group(id) }

// Vocation finds the configured vocation for the numeric ID.
func (h host) Vocation(id uint32) *datapack.Vocation { return h.s.Game.Vocation(id) }

// PromotedVocation returns the promotion defined for the given vocation.
func (h host) PromotedVocation(id uint32) int32 {
	if h.s.Game.Vocations == nil {
		return -1
	}
	return h.s.Game.Vocations.PromotedVocation(id)
}

// ExperienceStage returns the configured experience multiplier divided by divider.
func (h host) ExperienceStage(level uint32, divider float64) float64 {
	return h.s.Game.ExperienceStage(level, divider)
}

// AddPremiumDays adjusts the player's remaining premium time.
func (h host) AddPremiumDays(p script.Player, days int32) {
	if wp := unwrapPlayer(p); wp != nil {
		h.s.Game.AddPremiumDays(wp, days)
	}
}

// AddMoney adds the requested currency to the player's possessions.
func (h host) AddMoney(p script.Player, money int64) {
	if wp := unwrapPlayer(p); wp != nil {
		h.s.Game.AddMoney(wp, money)
	}
}

// RemoveMoney charges the player's possessions and reports whether payment succeeded.
func (h host) RemoveMoney(p script.Player, money int64) bool {
	wp := unwrapPlayer(p)
	return wp != nil && h.s.Game.RemoveMoney(wp, money)
}

// ExperienceStageList exposes the level ranges configured for experience scaling.
func (h host) ExperienceStageList() ([]world.ExperienceStageEntry, bool) {
	if h.s.Game == nil {
		return nil, h.s.ConfigHolder != nil && h.s.ConfigHolder.Load().Bool(config.ExperienceStages)
	}
	return h.s.Game.ExperienceStageList()
}

// Housing, mail, channels and guilds.

// HouseByID looks up a house by its map ID.
func (h host) HouseByID(id uint32) *world.House { return h.s.Game.HouseByID(id) }

// HouseByPlayerGUID looks up a house owned by the persistent player ID.
func (h host) HouseByPlayerGUID(guid uint32) (uint32, bool) {
	hs, ok := h.s.Game.HouseByPlayerGUID(guid)
	if !ok || hs == nil {
		return 0, false
	}
	return hs.ID(), true
}

// Houses returns house references for script enumeration.
func (h host) Houses() []script.HouseRef {
	ids := h.s.Game.Houses.IDs()
	out := make([]script.HouseRef, 0, len(ids))
	for _, id := range ids {
		if hs := h.s.Game.Houses.Get(id, false); hs != nil {
			out = append(out, script.HouseRef{ID: id, TownID: hs.TownID()})
		}
	}
	return out
}

// Towns returns town references for script enumeration.
func (h host) Towns() []script.TownRef {
	ids := h.s.Game.Towns.IDs()
	out := make([]script.TownRef, 0, len(ids))
	for _, id := range ids {
		if t := h.s.Game.Towns.ByID(id); t != nil {
			out = append(out, script.TownRef{ID: id, Name: t.Name()})
		}
	}
	return out
}

// SetHouseOwner changes ownership and optionally clears the house.
func (h host) SetHouseOwner(houseID, owner uint32, clean bool) (bool, bool) {
	return h.s.Game.SetHouseOwner(houseID, owner, clean)
}

// SetHouseAccessList replaces the selected list for the house.
func (h host) SetHouseAccessList(houseID, listID uint32, text string) bool {
	return h.s.Game.SetHouseAccessList(houseID, listID, text)
}

// CleanHouse requests cleanup of movable contents for the given house.
func (h host) CleanHouse(houseID uint32) bool { return h.s.Game.CleanHouse(houseID) }

// UpdateHouseAuctions settles house auctions through world persistence.
func (h host) UpdateHouseAuctions() bool { return h.s.Game.UpdateHouseAuctions() }

// PlayerMail routes an item to the recipient's depot in the specified town.
func (h host) PlayerMail(actor script.Creature, name string, townID uint32, item *world.Item) bool {
	return h.s.Game.PlayerMail(unwrapCreature(actor), name, townID, item)
}

// PlayerDepotItems counts the items stored under the given depot ID.
func (h host) PlayerDepotItems(p script.Player, depotID uint32) (uint32, bool) {
	return h.s.Game.PlayerDepotItems(unwrapPlayer(p), depotID)
}

// ChannelUsers lists the live players in the channel, if it exists.
func (h host) ChannelUsers(ch uint16) ([]script.Player, bool) {
	list, ok := h.s.Game.ChannelUsers(ch)
	if !ok {
		return nil, false
	}
	return wrapPlayers(list), true
}

// SetPlayerGuildID updates the player's guild membership.
func (h host) SetPlayerGuildID(p script.Player, id uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && h.s.Game.SetPlayerGuildID(wp, id)
}

// SetPlayerGuildLevel updates the member's guild level and rank.
func (h host) SetPlayerGuildLevel(p script.Player, level enums.GuildLevel, rank uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && h.s.Game.SetPlayerGuildLevel(wp, level, rank)
}

// SetPlayerGuildNick updates the member's nickname in the guild.
func (h host) SetPlayerGuildNick(p script.Player, nick string) {
	if wp := unwrapPlayer(p); wp != nil {
		h.s.Game.SetPlayerGuildNick(wp, nick)
	}
}

// GuildIDByName resolves the persistent ID for a guild name.
func (h host) GuildIDByName(name string) (uint32, bool) { return h.s.Game.GuildIDByName(name) }

// GuildMotd returns the message of the day stored for the guild.
func (h host) GuildMotd(guildID uint32) (string, bool) { return h.s.Game.GuildMotd(guildID) }

// GuildAddEnemy records the opposing guild and its war data.
func (h host) GuildAddEnemy(guild, enemy uint32, war enums.War) uint32 {
	return h.s.Game.GuildAddEnemy(guild, enemy, war)
}

// GuildRemoveEnemy removes the opposing guild from the war state.
func (h host) GuildRemoveEnemy(guild, enemy uint32) uint32 {
	return h.s.Game.GuildRemoveEnemy(guild, enemy)
}

// GuildEmblemFor reports how the target's guild relationship appears to the creature.
func (h host) GuildEmblemFor(c, target script.Creature) enums.GuildEmblems {
	return h.s.Game.GuildEmblemFor(unwrapCreature(c), unwrapCreature(target))
}

// SetGuildEmblem sets the guild marker exposed by the creature.
func (h host) SetGuildEmblem(c script.Creature, e enums.GuildEmblems) {
	if wc := unwrapCreature(c); wc != nil {
		h.s.Game.SetGuildEmblem(wc, e)
	}
}

// NPC control, commerce and player services.

// CreateNPC places the named NPC and reports its ID and whether placement succeeded.
func (h host) CreateNPC(name string, pos position.Position) (uint32, bool) {
	return h.s.Game.CreateNPC(name, pos)
}

// NPCFocus updates the creature the NPC faces.
func (h host) NPCFocus(npc *world.NPC, targetID uint32) {
	h.s.Game.NPCFocus(npc, targetID)
}

// NPCSay sends NPC speech to spectators or to the chosen target.
func (h host) NPCSay(npc *world.NPC, text string, class enums.SpeakClasses, targetID uint32) {
	h.s.Game.NPCSay(npc, text, class, targetID)
}

// NPCTurn turns the NPC without moving it to another tile.
func (h host) NPCTurn(npc *world.NPC, dir position.Direction) { h.s.Game.NPCTurn(npc, dir) }

// NPCMove attempts a step in the indicated direction.
func (h host) NPCMove(npc *world.NPC, dir position.Direction) { h.s.Game.NPCMove(npc, dir) }

// NPCMoveTo sends the NPC toward a map position.
func (h host) NPCMoveTo(npc *world.NPC, pos position.Position) { h.s.Game.NPCMoveTo(npc, pos) }

// NPCFollow sets or clears the NPC's follow target.
func (h host) NPCFollow(npc *world.NPC, targetID uint32) bool {
	return h.s.Game.NPCFollow(npc, targetID)
}

// NPCParameter looks up a named value from the NPC's XML configuration.
func (h host) NPCParameter(npc *world.NPC, key string) (string, bool) {
	return h.s.Game.NPCParameter(npc, key)
}

// NPCState reads the conversation and shop state for one NPC customer.
func (h host) NPCState(npc *world.NPC, pid uint32) world.NPCState {
	return h.s.Game.NPCState(npc, pid)
}

// SetNPCState replaces the conversation and shop state for one NPC customer.
func (h host) SetNPCState(npc *world.NPC, pid uint32, state world.NPCState) {
	h.s.Game.SetNPCState(npc, pid, state)
}

// OpenShop opens a shop for the player with the supplied offers and callbacks.
func (h host) OpenShop(npc *world.NPC, pid uint32, offers []world.ShopOffer, buy, sell world.ShopRef) bool {
	return h.s.Game.OpenShop(npc, pid, offers, buy, sell)
}

// CloseShop closes the shop session between the NPC and the player.
func (h host) CloseShop(npc *world.NPC, pid uint32) bool { return h.s.Game.CloseShop(npc, pid) }

// RemoveItemOfType consumes the matching inventory items, optionally preserving equipment.
func (h host) RemoveItemOfType(p script.Player, itemID uint16, count uint32, subType int32, ignoreEquipped bool) bool {
	return h.s.Game.RemoveItemOfType(unwrapPlayer(p), itemID, count, subType, ignoreEquipped)
}

// HasBlessing reports whether the player has the numbered blessing.
func (h host) HasBlessing(p script.Player, number uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.HasBlessing(number)
}

// AddBlessing grants the numbered blessing when it is valid for the player.
func (h host) AddBlessing(p script.Player, number uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.AddBlessing(number)
}

// PromotionLevel returns the player's current promotion level.
func (h host) PromotionLevel(p script.Player) uint32 {
	if wp := unwrapPlayer(p); wp != nil {
		return wp.PromotionLevel()
	}
	return 0
}

// SetPromotionLevel updates the player's promotion level.
func (h host) SetPromotionLevel(p script.Player, level uint32) {
	if wp := unwrapPlayer(p); wp != nil {
		wp.SetPromotionLevel(level)
	}
}

// SetVocation changes the player's vocation to the configured ID.
func (h host) SetVocation(p script.Player, id uint32) {
	if wp := unwrapPlayer(p); wp != nil {
		wp.SetVocation(id)
	}
}

// SetTown assigns the player to an existing town.
func (h host) SetTown(p script.Player, id uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.SetTown(id)
}

// CanWearOutfit checks access to the outfit ID and requested addons.
func (h host) CanWearOutfit(p script.Player, id, addons uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.CanWearOutfit(id, addons)
}

// CanWearOutfitByLookType checks outfit access using the client's look type.
func (h host) CanWearOutfitByLookType(p script.Player, lookType, addons uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.CanWearOutfitByLookType(lookType, addons)
}

// AddOutfit grants the requested outfit and addons by outfit ID.
func (h host) AddOutfit(p script.Player, id, addons uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.AddOutfit(id, addons)
}

// AddOutfitByLookType grants the requested outfit and addons by client look type.
func (h host) AddOutfitByLookType(p script.Player, lookType, addons uint32) bool {
	wp := unwrapPlayer(p)
	return wp != nil && wp.AddOutfitByLookType(lookType, addons)
}

var (
	_ script.CastHost           = host{}
	_ script.CastingPlayersHost = host{}
)

var (
	_ script.PlayerPartyHost         = host{}
	_ script.EntityNameSourceHost    = host{}
	_ script.DirectoryNameSourceHost = host{}
	_ script.TalkActionSourceHost    = host{}
)
