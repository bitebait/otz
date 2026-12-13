// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// GameClient is the player or cast session whose Send methods buffer output on the game queue.
type GameClient interface {
	SessionClient
	ViewerClient
	MapCreatureClient
	InventoryClient
	PlayerStatusClient
	ChannelClient
	DialogClient
	CommerceClient
	QuestClient
}

// SessionClient implementations must be comparable because the game uses them as session keys.
type SessionClient interface {
	// Accept attaches the player and enables incoming packets.
	Accept(playerID uint32, accountManager bool)
	DisconnectClient(code uint8, text string)
	Disconnect()
	SendPing()
	SendReLoginWindow()
	SendWaitingList(slot uint32, retry uint8)
}

// ViewerClient sends packets to a client watching a cast.
type ViewerClient interface {
	AcceptViewer(ownerID uint32)
	SendViewerSay(owner *Player, name string, class enums.SpeakClasses, text string, channelID uint16)
}

// MapCreatureClient sends map and creature updates to a client.
type MapCreatureClient interface {
	SendAddCreature(c *Creature, pos position.Position, stackpos uint32)
	SendRemoveCreature(c *Creature, pos position.Position, stackpos uint32)
	SendMoveCreature(c *Creature, newTile *Tile, newPos position.Position, newStack uint32,
		oldTile *Tile, oldPos position.Position, oldStack uint32, teleport bool)
	SendCreatureTurn(c *Creature, stackpos int16)
	SendCreatureSay(c *Creature, t enums.SpeakClasses, text string, pos *position.Position)
	SendCancelTarget()
	SendAnimatedText(pos position.Position, color uint8, text string)
	SendCreatureHealth(c *Creature)
	SendCreatureSkull(c *Creature)
	SendCreatureSquare(c *Creature, color uint8)
	SendCreatureLight(c *Creature)
	SendChangeSpeed(c *Creature, speed uint32)
	SendMagicEffect(pos position.Position, effect uint8)
	SendDistanceShoot(from, to position.Position, effect uint8)
	SendWorldLight(l enums.LightInfo)
	SendAddTileItem(t *Tile, pos position.Position, stackpos uint32, it *Item)
	SendUpdateTileItem(t *Tile, pos position.Position, stackpos uint32, it *Item)
	SendRemoveTileItem(t *Tile, pos position.Position, stackpos uint32)
	SendCreatureOutfit(c *Creature, outfit enums.Outfit)
	SendUpdateTile(t *Tile, pos position.Position)
	SendCreatureEmblem(c *Creature, pos position.Position, stackpos uint32)
	SendCreatureShield(c *Creature)
	SendCreatureImpassable(c *Creature)
}

// InventoryClient sends inventory and container updates to a client.
type InventoryClient interface {
	SendAddInventoryItem(slot Slot, it *Item)
	SendUpdateInventoryItem(slot Slot, it *Item)
	SendRemoveInventoryItem(slot Slot)
	SendContainer(cid uint8, container *Item, hasParent bool)
	SendCloseContainer(cid uint8)
	SendAddContainerItem(cid uint8, it *Item)
	SendUpdateContainerItem(cid, slot uint8, it *Item)
	SendRemoveContainerItem(cid, slot uint8)
}

// PlayerStatusClient sends player status and progression updates to a client.
type PlayerStatusClient interface {
	SendStats()
	SendSkills()
	SendIcons(icons int32)
	SendTextMessage(class enums.MessageClasses, text string)
	SendCancel(text string)
	SendCancelWalk()
	SendVIP(guid uint32, name string, online bool)
	SendOutfitWindow()
	SendFYIBox(text string)
	SendVIPLogIn(guid uint32)
	SendVIPLogOut(guid uint32)
	SendTutorial(id uint8)
	SendMapMarker(pos position.Position, mark uint8, description string)
	SendExtendedOpcode(opcode uint8, buffer string)
}

// ChannelClient sends chat and channel updates to a client.
type ChannelClient interface {
	SendToChannel(c *Creature, t enums.SpeakClasses, text string, ch uint16, rvrTime uint32)
	SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16)
	SendChannelsDialog(list []ChannelEntry)
	SendChannel(id uint16, name string)
	SendOpenPrivateChannel(name string)
	SendRuleViolationsChannel(ch uint16, open []RuleViolationEntry)
	SendRemoveReport(name string)
	SendRuleViolationCancel(name string)
	SendLockRuleViolation()
	SendCreatePrivateChannel(id uint16, name string)
	SendClosePrivate(id uint16)
}

// DialogClient sends dialog windows to a client.
type DialogClient interface {
	SendTextWindow(windowTextID uint32, it *Item, maxLen uint16, canWrite bool)
	SendTextWindowRaw(windowTextID uint32, itemID uint16, text string)
	SendHouseWindow(windowTextID uint32, text string)
}

// CommerceClient sends trade and shop updates to a client.
type CommerceClient interface {
	SendShop(offers []ShopOffer)
	SendGoods(money uint32, goods []ShopGoods)
	SendCloseShop()
	SendTradeItem(name string, offer []*Item, ack bool)
	SendCloseTrade()
}

// QuestClient sends quest log and mission data to a client.
type QuestClient interface {
	SendQuestLog(quests []QuestEntry)
	SendQuestLine(questID uint16, missions []QuestMission)
}

// GameScripts dispatches the script runtime's callbacks on the game queue.
type GameScripts interface {
	ItemScripts
	CreatureScripts
	ChatSpellScripts
	GlobalScripts
	NPCScripts
	TradeScripts
	MonsterSpellScripts
	RaidScripts
}

// ItemScripts handles script callbacks for item interactions.
type ItemScripts interface {
	AddUniqueThing(item *Item)
	RemoveUniqueThing(item *Item)
	Weapon(itemID uint16) *WeaponSpec
	// A nil target sends VARIANT_TARGETPOSITION at pos.
	OnUseWeapon(p *Player, w *WeaponSpec, target *Creature, pos position.Position)
	HasEquipEvent(it *Item) bool
	HasAction(it *Item) bool
	// Run the item action check before any cooldown.
	CanUseItem(p *Player, it *Item, to position.Position) enums.ReturnValue
	UseItem(p *Player, it *Item, pos position.PositionEx, creatureID uint32) bool
	UseItemEx(p *Player, it *Item, from, to position.PositionEx, isHotkey bool, creatureID uint32) enums.ReturnValue
	OnPlayerEquip(p *Player, it *Item, slot Slot, isCheck bool) bool
	OnPlayerDeEquip(p *Player, it *Item, slot Slot, isRemoval bool) bool
	OnItemMove(actor *Creature, it *Item, t *Tile, isAdd bool) uint32
	// Movement dispatch stops at the first veto. Positions refer to the cylinders.
	OnMoveItem(actor *Creature, it *Item, from, to position.Position) bool
	OnMailReceive(receiver, sender *Player, item *Item, openBox bool) bool
	OnMailSend(sender, receiver *Player, item *Item, openBox bool) bool
}

// CreatureScripts handles script callbacks for creature lifecycle events.
type CreatureScripts interface {
	OnLogin(p *Player) bool
	OnLogout(p *Player, force bool) bool
	OnThink(c *Creature, interval uint32)
	OnCreatureMove(actor, creature *Creature, from, to *Tile, stepping bool) uint32
	// Push dispatch runs every registered handler and combines their vetoes.
	OnPush(actor, target *Creature) bool
	// The corpse may be nil during death callbacks.
	OnPrepareDeath(v *Creature, killers []DeathEntry) bool
	OnKill(killer, victim *Creature, entry DeathEntry) bool
	OnDeath(v *Creature, corpse *Item, killers []DeathEntry) bool
	// Target events run before the remaining target checks.
	OnTarget(actor, target *Creature) bool
	// Handlers run in registration order and any false vetoes the action.
	OnDirection(actor *Creature, next position.Direction) bool
	OnOutfit(actor *Creature, next enums.Outfit) bool
	OnStatsChange(victim, attacker *Creature, kind uint32, combat enums.CombatType, value int32) bool
	OnAreaCombat(caster *Creature, tile *Tile, aggressive bool) bool
	OnCombat(attacker, target *Creature) bool
	// Each attack handler sees the current target. A veto clears it immediately.
	// The clearTarget callback is valid only during dispatch.
	OnAttack(actor *Creature, clearTarget func())
	OnFollow(actor, target *Creature) bool
	OnAdvance(p *Player, skill uint8, old, new uint32)
	OnReportBug(p *Player, comment string)
	OnExtendedOpcode(p *Player, op uint8, buffer string)
	OnTextEdit(p *Player, it *Item, text string) bool
	OnLook(p *Player, thing Thing, pos position.Position, stack int16, lookDistance int32) bool
	HasCreatureEvent(name string) bool
}

// ChatSpellScripts handles scripted speech, spells, and actions.
type ChatSpellScripts interface {
	OnTalkAction(p *Player, channelID uint16, words string, ignoreAccess bool) bool
	OnSpellSay(p *Player, words string) enums.ReturnValue
	// Channel handlers receive users in creature ID order, including the joining player and excluding the leaving one.
	OnJoinChannel(p *Player, ch uint16, users []*Player)
	OnLeaveChannel(p *Player, ch uint16, users []*Player)
}

// TalkActionSourceScripts dispatches talk actions with the origin of their arguments.
type TalkActionSourceScripts interface {
	OnTalkActionFrom(p *Player, channelID uint16, words string, ignoreAccess bool, source tools.NameSource) bool
}

// GlobalScripts handles server-wide script events and persistent global storage.
type GlobalScripts interface {
	OnRecord(current, old uint32, p *Player)
	GlobalStartup()
	GlobalShutdown()
	GlobalSave()
	GlobalThink(now int64)     // Milliseconds on the game clock.
	GlobalTimer(now time.Time) // Local time packed as h<<16 | m<<8 | s.
	LoadGlobalStorage() bool
	SaveGlobalStorage() bool
	// ReloadSystem returns false if reloading the Lua system failed.
	ReloadSystem(kind ReloadKind) bool
}

// NPCScripts handles scripted NPC events.
type NPCScripts interface {
	LoadNPC(npc *NPC, def *datapack.NpcType) bool
	// DiscardNPC releases script bindings for an NPC that could not be loaded or placed.
	DiscardNPC(npc *NPC)
	ResetNPCVM()
	OnNPCAppear(npc *NPC, c *Creature)
	OnNPCDisappear(npc *NPC, c *Creature)
	OnNPCMove(npc *NPC, c *Creature, oldPos, newPos position.Position)
	OnNPCSay(npc *NPC, c *Creature, class enums.SpeakClasses, text string)
	OnNPCThink(npc *NPC)
	OnNPCCloseChannel(npc *NPC, p *Player)
	OnNPCEndTrade(npc *NPC, p *Player)
	OnNPCShop(npc *NPC, ref ShopRef, p *Player, itemID uint32, subType, amount uint8, ignore, backpacks bool)
	ReleaseShopRefs(npc *NPC, buy, sell ShopRef)
	RunNPCAction(npc *NPC, p *Player, action NPCActionContext) (NPCState, bool)
}

// TradeScripts handles script callbacks during player trades.
type TradeScripts interface {
	OnTradeRequest(p, partner *Player, item *Item) bool
	OnTradeAccept(p, partner *Player, item, counterOffer *Item) bool
}

// MonsterSpellScripts handles scripted monster spells.
type MonsterSpellScripts interface {
	CastMonsterSpell(caster, target *Creature, spell datapack.MonsterSpell, min, max int32) bool
}

// RaidScripts handles script steps executed by raids.
type RaidScripts interface {
	ConfigureRaidScript(source datapack.RaidScriptSource) (bool, []datapack.Warning)
	RunRaidScript(buffer string) bool
	ResetRaidVM()
}

type adminMailStore interface {
	DefaultTownByName(name string) (uint32, bool)
}

// Thing represents either an item or a creature selected in the world.
type Thing struct {
	Creature *Creature
	Item     *Item
}

// ReloadKind identifies the runtime data subsystem to reload.
type ReloadKind uint8

const (
	RELOAD_ACTIONS        ReloadKind = 1
	RELOAD_CHAT           ReloadKind = 2
	RELOAD_CONFIG         ReloadKind = 3
	RELOAD_CREATUREEVENTS ReloadKind = 4
	RELOAD_GAMESERVERS    ReloadKind = 5
	RELOAD_GLOBALEVENTS   ReloadKind = 6
	RELOAD_GROUPS         ReloadKind = 7
	RELOAD_HIGHSCORES     ReloadKind = 8
	RELOAD_ITEMS          ReloadKind = 10
	RELOAD_MONSTERS       ReloadKind = 11
	RELOAD_MOVEEVENTS     ReloadKind = 12
	RELOAD_NPCS           ReloadKind = 13
	RELOAD_OUTFITS        ReloadKind = 14
	RELOAD_QUESTS         ReloadKind = 15
	RELOAD_RAIDS          ReloadKind = 16
	RELOAD_SPELLS         ReloadKind = 17
	RELOAD_STAGES         ReloadKind = 18
	RELOAD_TALKACTIONS    ReloadKind = 19
	RELOAD_VOCATIONS      ReloadKind = 20
	RELOAD_WEAPONS        ReloadKind = 21
	RELOAD_MODS           ReloadKind = 22
	RELOAD_ALL            ReloadKind = 23
)

// CatalogReloader returns replacement catalogs for the game queue to install.
type CatalogReloader interface {
	Channels() (*datapack.Channels, bool)
	Quests() (*datapack.Quests, bool)
	Stages() (*datapack.Stages, bool)
	Vocations() (*datapack.Vocations, bool)
}

// MonsterRaidReloader is an optional capability of the catalog loader.
type MonsterRaidReloader interface {
	Monsters() (*datapack.Monsters, bool)
	Raids() (*datapack.Raids, bool)
}

// MonsterXMLReloader applies monster documents supplied for one reload.
// Isolated monster and spell commands keep using MonsterRaidReloader.Monsters.
type MonsterXMLReloader interface {
	MonsterReloadXML() (dataDir string, read datapack.XMLLoader)
	MonstersWithXML(read datapack.XMLLoader) (*datapack.Monsters, bool)
}

// MonsterXMLIdentity pins the monster source for one prepared reload.
// path is the data directory. root is the datapack instance that supplies the reader.
type MonsterXMLIdentity interface {
	MonsterXMLRoot() (path string, root any)
}

// TileItemObserver invalidates the movements cache when tile items change.
type TileItemObserver interface {
	OnTileItemAdded(tile *Tile, it *Item)
	OnTileItemRemoved(tile *Tile, it *Item)
}

// LoginRequest carries the credentials and session information needed for world login.
type LoginRequest struct {
	Mode       LoginMode
	Cast       CastTicket
	Name       string
	AccountID  uint32
	OS         enums.OperatingSystem
	Version    uint16
	GameMaster bool
	IP         uint32
	// Identity is the character the network resolved for normal and manager
	// logins. It is zero for viewers and for callers that leave it to the game.
	Identity persist.AdmissionRequest
	// NameSource records the wire mode when Name contains the client selector as received.
	// A nil source denotes an internal caller.
	NameSource *tools.NameSource
	// Ctx ends when the connection closes or its read deadline passes. Nil means context.Background().
	Ctx context.Context
}
