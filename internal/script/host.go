// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// Creature groups the capabilities that scripts use to inspect and modify a creature.
type Creature interface {
	CreatureIdentity
	CreatureMotion
	CreatureAppearance
	CreatureStorage
	CreatureEventRegistration
	CreatureVitals
	CreatureRelations
}

// CreatureIdentity exposes the identifying properties of a creature.
type CreatureIdentity interface {
	ID() uint32
	Name() string
	IsRemoved() bool
	LoggingOut() bool
	Position() position.Position
	StackPos() uint32
	IsMonster() bool
	AsPlayer() Player
}

// CreatureMotion exposes a creature's position and movement controls.
type CreatureMotion interface {
	NoMove() bool
	SetNoMove(bool)
	IsPushable() bool
	Speed() int32
	LastPosition() position.Position
	BaseSpeed() uint32
}

// CreatureAppearance exposes a creature's outfit and other appearance properties.
type CreatureAppearance interface {
	Skull() enums.Skulls
	SkullType(target Creature) enums.Skulls
	Direction() position.Direction
	Outfit() enums.Outfit
	Emblem() enums.GuildEmblems
	HideHealth() bool
	SpeakType() enums.SpeakClasses
	SetSpeakType(enums.SpeakClasses)
}

// CreatureStorage provides access to a creature's script storage values.
type CreatureStorage interface {
	Storage(key uint32) (string, bool)
	SetStorage(key uint32, value string) bool
	EraseStorage(key uint32)
	StorageByKey(key persist.StorageKey) (string, bool)
	SetStorageByKey(key persist.StorageKey, value string) bool
	EraseStorageByKey(key persist.StorageKey)
}

// CreatureEventRegistration controls the script events registered for a creature.
type CreatureEventRegistration interface {
	Events() []string
	RegisterEvent(name string) bool
	UnregisterEvent(name string) bool
}

// CreatureVitals exposes a creature's health and related combat properties.
type CreatureVitals interface {
	HasCondition(condition, subID uint32) bool
	HasConditionSlot(condition, subID uint32, id int32) bool
	Health() int32
	MaxHealth() int32
	BaseMaxHealth() int32
	Mana() int32
	MaxMana() int32
	BaseMaxMana() int32
	SetMaxHealth(uint32)
	SetMaxMana(uint32)
	SetDropLoot(bool)
}

// CreatureRelations exposes a creature's targets, master, and summons.
type CreatureRelations interface {
	Target() Creature
	Master() Creature
	Summons() []Creature
	Targets() []Creature
	Friends() []Creature
}

// Player groups the additional capabilities that scripts use for players.
type Player interface {
	Creature
	PlayerIdentity
	PlayerClient
	PlayerSession
	PlayerEquipment
	PlayerProgression
	PlayerEconomy
	PlayerSocial
}

// PlayerIdentity exposes a player's account and character identity.
type PlayerIdentity interface {
	GUID() uint32
	Access() uint16
	HasFlag(f enums.PlayerFlags) bool
	HasCustomFlag(f enums.PlayerCustomFlags) bool
	Sex(full bool) uint16
	IsAccountManager() bool
	HasClient() bool
	AccountManager() uint8
	LastLogin() int64
	GroupID() uint32
	AccountID() uint32
	AccountName() string
	PremiumDays() int32
	IP() uint32
	GhostAccess() uint16
	SetSex(sex uint16)
	SetGroup(id uint32)
}

// PlayerClient exposes messages and other effects sent to the player's client.
type PlayerClient interface {
	SendTutorial(id uint8)
	SendMapMarker(pos position.Position, mark uint8, description string)
	SendExtendedOpcode(opcode uint8, buffer string)
	SendTextMessage(class enums.MessageClasses, text string)
	SendOutfitWindow()
	SendCancel(text string)
	SendCancelMessage(rv enums.ReturnValue)
	SendFYIBox(text string)
	ShowTextDialog(itemID uint16, text string)
	SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16)
	SendToChannel(from Creature, t enums.SpeakClasses, text string, ch uint16, time uint32)
}

// PlayerSession exposes player session state and controls.
type PlayerSession interface {
	IdleTime() uint32
	SetIdleTime(amount uint32)
	SkullEnd() int64
	SetSkullEnd(t int64, login bool, skull enums.Skulls)
	SwitchSaving()
	IsSaving() bool
	LastLoad() int64
	IsPzLocked() bool
	Kick(displayEffect, forceLogout bool)
	Save(shallow bool) bool
}

// PlayerEquipment provides access to items held or worn by a player.
type PlayerEquipment interface {
	FreeCapacity() float64
	CreatureLight() enums.LightInfo
	Weapon(ignoreAmmo bool) *world.Item
	NameDescription() string
	AppendNameDescription(string)
	SpecialDescription() string
	SetSpecialDescription(string)
	RemoveOutfitByLookType(lookType, addons uint32) bool
	RemoveOutfit(id, addons uint32) bool
	SetCapacity(float64)
	ItemCount(id uint16, subType int32) uint32
	SlotItem(slot uint32) *world.Item
}

// PlayerProgression exposes a player's level, skills, and experience.
type PlayerProgression interface {
	LossPercent(kind int) uint32
	SetLossSkill(bool)
	LossSkill() bool
	Rates() [enums.SKILL__LAST + 1]float64
	SetLossPercent(kind enums.LossTypes, percent uint32)
	// Food reports seconds. Feed adds 3000 ms of regeneration per Lua unit.
	Food() int32
	Feed(food int32)
	Level() uint32
	VocationID() uint32
	LearnInstantSpell(name string)
	LearnedSpell(name string) bool
	UnlearnInstantSpell(name string)
	SetMagicLevel(uint64)
	SetSkillLevel(skill enums.Skills, value uint32) bool
	Town() uint32
	MagLevel(ignoreBuffs bool) uint32
	SkillLevel(id uint32) (uint32, bool)
	SkillLevelWithModifiers(id uint32) (uint32, bool)
	Experience() uint64
	Soul() int32
	BaseSoul() int32
	ChangeSoul(change int32)
	StaminaMinutes() uint32
	SpentMana() uint64
	SkillTries(skill uint32) (uint32, bool)
	RequiredMana(level uint32) uint64
	RequiredSkillTries(skill, level int32) uint32
	AddSpentMana(amount uint32, multiplier bool)
	AddSkillTry(skill, amount uint32, multiplier bool)
	AddExperienceFromScript(amount int64) bool
	SetRate(skill uint32, value float32) bool
	SetStaminaMinutes(minutes uint32)
}

// PlayerEconomy exposes operations on a player's money and balances.
type PlayerEconomy interface {
	Balance() uint64
	SetBalance(balance uint64)
	TransferMoneyTo(name string, amount uint64) bool
	Money() uint64
}

// PlayerSocial exposes a player's social relationships and affiliations.
type PlayerSocial interface {
	PartyMembers() []*world.Player
	GuildID() uint32
	GuildName() string
	RankID() uint32
	RankName() string
	GuildNick() string
	GuildLevel() enums.GuildLevel
}

// ModerationStore provides the moderation operations used by scripts.
type ModerationStore interface {
	GetBanData(b persist.BanRecord) (persist.BanRecord, bool)
	GetBanList(typ persist.BanType, value, param uint32) []persist.BanRecord
	GetNotationsCount(account, playerID uint32) uint32
	GetStatementsCount(playerID uint32, channelID int16) uint32
	GetStatementsCountByName(name string, channelID int16) uint32
	IsAccountBanished(account, playerID uint32) bool
	IsIPBanished(ip, mask uint32) bool
	IsPlayerBanished(guid uint32, typ persist.PlayerBan) bool
	IsPlayerBanishedByName(name string, typ persist.PlayerBan) bool
	RemoveAccountBanishment(account, playerID uint32) bool
	RemoveIPBanishment(ip, mask uint32) bool
	RemoveNotations(account, playerID uint32) bool
	RemovePlayerBanishment(guid uint32, typ persist.PlayerBan) bool
	RemovePlayerBanishmentByName(name string, typ persist.PlayerBan) bool
	RemoveStatements(playerID uint32, channelID int16) bool
	RemoveStatementsByName(name string, channelID int16) bool
}

// Host bridges the world integration fixtures until they wire the ports directly.
type Host interface {
	EntityLookupHost
	CombatHost
}

// MonsterHost exposes monster information and monster-specific operations.
type MonsterHost interface {
	CreateMonster(name string, pos position.Position, extend, force bool) (uint32, world.MonsterCreateResult)
	SummonSpell(pid uint32, rules world.SpellRules, name string) bool
	ConvinceSpell(pid uint32, rules world.SpellRules, pos position.Position) bool
	ConvinceCreature(master, target Creature) bool
	ChallengeCreature(challenger, target Creature) bool
	MonsterCanThrowSpell(caster, target Creature, distance int32, checkLineOfSight bool) bool
	MonsterSetTarget(m, target Creature) bool
	MonsterChangeTarget(m Creature) bool
	PlaceSummon(c Creature, name string) enums.ReturnValue
	MonsterType(name string) (*datapack.MonsterType, bool)
}

// WorldAdminHost exposes administrative operations on the game world.
type WorldAdminHost interface {
	ExecuteRaid(name string) (started, missing bool)
	RefreshMap()
	HighscoreString(skill uint16) (string, bool)
	SaveServer(shallow bool)
	CleanMap() uint32
	GameState() world.GameState
	SetGameState(s world.GameState)
	// Schedule reload after 50 ms so it cannot replace a running script's interface.
	ReloadInfo(kind world.ReloadKind, pid uint32)
	WorldUpTime() uint32
	WorldType() uint8
	SetWorldType(t uint8)
	TalkFunction(name string, c Creature, words, param string) bool
}

// TalkActionSourceHost dispatches native talk actions with the origin of their arguments.
type TalkActionSourceHost interface {
	TalkFunctionFrom(name string, c Creature, words, param string, source tools.NameSource) bool
}

// EntityLookupHost resolves script lookups for creatures and players.
type EntityLookupHost interface {
	WrapCreature(c *world.Creature) Creature
	WrapPlayer(p *world.Player) Player
	CreatureByID(id uint32) Creature
	RemoveCreature(c Creature)
	// OnlinePlayers returns players in ascending ID order, matching Player::autoList.
	OnlinePlayers() []Player
	CreatureByName(name string) Creature
	PlayerByNameWildcard(name string) (Player, enums.ReturnValue)
	Spectators(pos position.Position, rangeX, rangeY int32, multifloor bool) []Creature
}

// EntityNameSourceHost resolves online selectors using their origin.
type EntityNameSourceHost interface {
	CreatureByNameFrom(name string, source tools.NameSource) Creature
	PlayerByNameWildcardFrom(name string, source tools.NameSource) (Player, enums.ReturnValue)
}

// MapHost exposes tile and position operations to scripts.
type MapHost interface {
	Tile(pos position.Position) *world.Tile
	TileQueryAdd(pos position.Position, it *world.Item, c Creature, flags uint32) enums.ReturnValue
	MoveCreature(c Creature, dir position.Direction, flags uint32) enums.ReturnValue
	TurnCreature(c Creature, dir position.Direction)
	TeleportThing(creatureID uint32, it *world.Item, to position.Position, pushMove, fullTeleport bool) enums.ReturnValue
	InternalGetThing(pid uint32, pos position.Position, stackpos int32) (*world.Item, Creature)
	Relocate(from, to position.Position, creatures, unmovable bool) bool
	Temple(townID uint32) (position.Position, bool)
	ClosestFreeTile(c Creature, pos position.Position, extended, ignoreHouse bool) (position.Position, bool)
	Waypoint(name string) (position.Position, bool)
	Waypoints() []world.Waypoint
	AddWaypoint(name string, pos position.Position)
	CleanTile(pos position.Position, force bool) bool
	TileAddItem(pos position.Position, it *world.Item) (enums.ReturnValue, bool)
}

// WorldItemsHost exposes item access and manipulation in the game world.
type WorldItemsHost interface {
	ItemHasProperty(*world.Item, world.ItemProperty) bool
	PlayerItemByID(p Player, id uint16, deep bool, subType int32) *world.Item
	CanUse(pid uint32, pos position.Position) enums.ReturnValue
	CanUseFar(pid uint32, pos position.Position, checkLineOfSight bool) enums.ReturnValue
	TransformItem(it *world.Item, id uint16, count int32) *world.Item
	StartDecay(it *world.Item)
	RemoveItem(it *world.Item, count int32) enums.ReturnValue
	EquipItem(pid uint32, it *world.Item, slot world.Slot, isCheck bool, w world.WieldReq) bool
	DeEquipItem(pid uint32, it *world.Item, slot world.Slot, isRemoval bool) bool
	CreateItemAt(id uint16, count uint32, pos position.Position) (last *world.Item, result world.CreateItemResult)
	ItemOwner(item *world.Item) Player
	CreateItem(id uint16, count uint16) *world.Item
	// The second result reports whether the item has a parent after insertion. A merged stack has none.
	AddPlayerItem(p Player, item *world.Item, canDropOnMap bool, slot world.Slot) (enums.ReturnValue, bool)
	AddContainerItem(container, item *world.Item) (enums.ReturnValue, bool)
	ItemIDByName(name string) (uint16, bool)
}

// CreatureAppearanceHost applies script requests that change creature appearance.
type CreatureAppearanceHost interface {
	SetCreatureOutfit(c Creature, outfit enums.Outfit, durationMS int32) bool
	SetHideHealth(c Creature, hide bool)
	ChangeOutfit(c Creature, o enums.Outfit)
	IllusionItem(c Creature, id uint16, time int32) enums.ReturnValue
	IllusionMonster(c Creature, name string, time int32) enums.ReturnValue
}

// EffectsHost emits visual effects and animated text from scripts.
type EffectsHost interface {
	AddMagicEffect(pos position.Position, effect uint8, to Creature)
	SayAt(cid uint32, class enums.SpeakClasses, text string, ghost bool, targetID uint32, pos *position.Position) bool
	AddCreatureSquare(target Creature, color uint8, to Creature)
	AnimatedText(pos position.Position, text string, color uint8, to Creature)
	DistanceShoot(from, to position.Position, effect uint8, creature Creature)
}

// SpellHost supplies the world operations that spell scripts require.
type SpellHost interface {
	CheckInstantTarget(pid uint32, r world.SpellRules, param string, hasParam, allowDirection bool) (uint32, bool)
	SearchPlayerSpell(pid uint32, param string) bool
	LevitateSpell(pid uint32, param string) bool
	IllusionSpell(pid uint32, param string) bool
	ChameleonSpell(pid uint32, pos position.Position) bool
	CheckSelfSpell(pid uint32, rules world.SpellRules) bool
	PostSpell(pid uint32, rules world.SpellRules)
	SaySpell(pid uint32, class enums.SpeakClasses, text string, pos *position.Position) bool
	CheckPositionSpell(pid uint32, rules world.SpellRules) (position.Position, bool)
	CheckSpell(pid uint32, rules world.SpellRules) bool
	CheckRuneSpell(pid uint32, rules world.SpellRules, to position.Position) bool
	ConjureItem(pid uint32, rules world.SpellRules, spec world.ConjureSpec) bool
}

// CombatHost supplies the engine operations that scripted combat requires.
type CombatHost interface {
	RemoveConditions(c Creature, onlyPersistent bool)
	DoCombat(casterID uint32, c *world.Combat, v world.CombatVariant) bool
	CombatHealth(casterID, targetID uint32, min, max int32, p world.CombatParams) bool
	CombatAreaHealth(casterID uint32, pos position.Position, a *world.CombatArea, min, max int32, p world.CombatParams) bool
	CombatMana(casterID, targetID uint32, min, max int32, p world.CombatParams) bool
	CombatCondition(casterID, targetID uint32, p world.CombatParams) bool
	CombatAreaCondition(casterID uint32, pos position.Position, a *world.CombatArea, p world.CombatParams) bool
	CombatAreaDispel(casterID uint32, pos position.Position, a *world.CombatArea, p world.CombatParams) bool
	CombatDispel(casterID, targetID uint32, p world.CombatParams) bool
	ChangeSpeed(c Creature, delta int32)
	CreatureAddHealth(c Creature, change int32, effect enums.MagicEffect, color enums.Color, force bool)
	CreatureAddMana(c Creature, change int32, aggressive bool)
	CombatAreaMana(casterID uint32, pos position.Position, a *world.CombatArea, min, max int32, p world.CombatParams) bool
	StepInField(creatureID uint32, field *world.Item, purposeful bool)
	ApplyCondition(cid uint32, spec world.ConditionSpec) bool
	RemoveCondition(cid, typ, subID uint32) bool
}

// HousingHost exposes house lookups and housing operations.
type HousingHost interface {
	HouseByID(id uint32) *world.House
	// Houses and Towns are ordered by numeric ID.
	HouseByPlayerGUID(guid uint32) (houseID uint32, ok bool)
	Houses() []HouseRef
	Towns() []TownRef
	SetHouseOwner(houseID, owner uint32, clean bool) (ok, found bool)
	SetHouseAccessList(houseID, listID uint32, text string) bool
	CleanHouse(houseID uint32) bool
	UpdateHouseAuctions() bool
}

// PlayerDirectoryHost provides character lookups, including characters who are offline.
type PlayerDirectoryHost interface {
	PlayerGUIDByName(name string, multiworld bool) (uint32, bool)
	PlayerNameByGUID(guid uint32, multiworld bool) (string, bool)
	IPByName(name string) uint32
	AccountIDByName(name string) uint32
	AccountIDByAccount(account string) uint32
	// Group and Vocation supply the original defaults for missing IDs.
	Group(id uint32) *datapack.Group
	Vocation(id uint32) *datapack.Vocation
	PromotedVocation(id uint32) int32
	ExperienceStage(level uint32, divider float64) float64
}

// DirectoryNameSourceHost resolves a selector in the persistent character directory.
type DirectoryNameSourceHost interface {
	PlayerGUIDByNameFrom(name string, multiworld bool, source tools.NameSource) (uint32, bool)
}

// PlayerEconomyHost provides world operations for player transactions.
type PlayerEconomyHost interface {
	AddPremiumDays(p Player, days int32)
	AddMoney(p Player, money int64)
	RemoveMoney(p Player, money int64) bool
}

// MailDepotHost exposes mail delivery and depot operations.
type MailDepotHost interface {
	// Mail accepts a nil actor and zero town ID. Depot counts include nested items.
	PlayerMail(actor Creature, name string, townID uint32, item *world.Item) bool
	PlayerDepotItems(p Player, depotID uint32) (uint32, bool)
}

// ChannelHost exposes chat channel operations to scripts.
type ChannelHost interface {
	// ChannelUsers accepts normal channels and returns users in creature ID order.
	ChannelUsers(ch uint16) (users []Player, ok bool)
}

// GuildHost exposes guild lookups and updates to scripts.
type GuildHost interface {
	SetPlayerGuildID(p Player, id uint32) bool
	SetPlayerGuildLevel(p Player, level enums.GuildLevel, rank uint32) bool
	SetPlayerGuildNick(p Player, nick string)
	GuildIDByName(name string) (uint32, bool)
	GuildMotd(guildID uint32) (string, bool)
	GuildAddEnemy(guild, enemy uint32, war enums.War) uint32
	GuildRemoveEnemy(guild, enemy uint32) uint32
	GuildEmblemFor(c, target Creature) enums.GuildEmblems
	SetGuildEmblem(c Creature, e enums.GuildEmblems)
}

// CastHost exposes live broadcast operations to scripts.
type CastHost interface {
	CastDetails(Player) world.CastDetails
	SetCasting(Player, bool)
	SetCastPassword(Player, string)
	SetCastDescription(Player, string)
	SetCastAccess(p Player, name string, ban, enable bool) bool
	// CastAccess preserves insertion order, including repeated IP addresses.
	CastAccess(p Player, ban bool) []world.CastAccessEntry
	CastViewers(Player) []world.CastViewerEntry
	KickCastViewer(Player, string) bool
}

// NPCControlHost exposes NPC state and movement operations.
type NPCControlHost interface {
	CreateNPC(name string, pos position.Position) (uid uint32, loaded bool)
	NPCFocus(npc *world.NPC, targetID uint32)
	NPCSay(npc *world.NPC, text string, class enums.SpeakClasses, targetID uint32)
	NPCTurn(npc *world.NPC, direction position.Direction)
	NPCMove(npc *world.NPC, direction position.Direction)
	NPCMoveTo(npc *world.NPC, pos position.Position)
	NPCFollow(npc *world.NPC, targetID uint32) bool
	NPCParameter(npc *world.NPC, key string) (string, bool)
	NPCState(npc *world.NPC, pid uint32) world.NPCState
	SetNPCState(npc *world.NPC, pid uint32, state world.NPCState)
}

// NPCCommerceHost supports the shop operations requested by NPC scripts.
type NPCCommerceHost interface {
	OpenShop(npc *world.NPC, pid uint32, offers []world.ShopOffer, buy, sell world.ShopRef) bool
	CloseShop(npc *world.NPC, pid uint32) bool
	RemoveItemOfType(p Player, itemID uint16, count uint32, subType int32, ignoreEquipped bool) bool
}

// NPCPlayerServicesHost supports NPC interactions that provide services to players.
type NPCPlayerServicesHost interface {
	HasBlessing(p Player, number uint32) bool
	AddBlessing(p Player, number uint32) bool
	PromotionLevel(p Player) uint32
	SetPromotionLevel(p Player, level uint32)
	SetVocation(p Player, id uint32)
	SetTown(p Player, id uint32) bool
	CanWearOutfit(p Player, id, addons uint32) bool
	CanWearOutfitByLookType(p Player, lookType, addons uint32) bool
	AddOutfit(p Player, id, addons uint32) bool
	AddOutfitByLookType(p Player, lookType, addons uint32) bool
}

// HouseRef identifies a house and the town it belongs to.
type HouseRef struct{ ID, TownID uint32 }

// TownRef identifies a town by ID and name.
type TownRef struct {
	ID   uint32
	Name string
}

type luaError int

const (
	luaErrPlayerNotFound luaError = iota
	luaErrMonsterNotFound
	luaErrNpcNotFound
	luaErrCreatureNotFound
	luaErrItemNotFound
	luaErrThingNotFound
	luaErrTileNotFound
	luaErrHouseNotFound
	luaErrCombatNotFound
	luaErrConditionNotFound
	luaErrAreaNotFound
	luaErrContainerNotFound
	luaErrVariantNotFound
	luaErrVariantUnknown
	luaErrSpellNotFound
)

var luaErrorText = [...]string{
	luaErrPlayerNotFound:    "Player not found",
	luaErrMonsterNotFound:   "Monster not found",
	luaErrNpcNotFound:       "NPC not found",
	luaErrCreatureNotFound:  "Creature not found",
	luaErrItemNotFound:      "Item not found",
	luaErrThingNotFound:     "Thing not found",
	luaErrTileNotFound:      "Tile not found",
	luaErrHouseNotFound:     "House not found",
	luaErrCombatNotFound:    "Combat not found",
	luaErrConditionNotFound: "Condition not found",
	luaErrAreaNotFound:      "Area not found",
	luaErrContainerNotFound: "Container not found",
	luaErrVariantNotFound:   "Variant not found",
	luaErrVariantUnknown:    "Unknown variant type",
	luaErrSpellNotFound:     "Spell not found",
}

// String returns the message associated with the Lua error code.
func (e luaError) String() string {
	if int(e) < len(luaErrorText) {
		return luaErrorText[e]
	}
	return "Invalid error code!"
}
