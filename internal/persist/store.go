// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"log/slog"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
)

// Persistence ports are safe for concurrent use. SQL failures are logged by the database.
type AccountAuth interface {
	AccountNameExists(name string) bool
	CreateAccount(name, password string) uint64
	SetPassword(accountID uint32, password string) bool
	ValidRecoveryKey(accountID uint32, key string) bool
	SetRecoveryKey(accountID uint32, key string) bool
	// GetAccountID skips the query for an empty name.
	GetAccountID(name string) (id uint32, ok bool)
	// LoadAccount returns a zero account for a miss. Preload skips the character list.
	LoadAccount(id uint32, preLoad bool) Account
	RemovePremium(a Account)
	UpdatePremiumDays() bool
	// GetPassword accepts an empty character or Account Manager for account-only authentication.
	GetPassword(accountID uint32, character string) (password string, ok bool)
	HasFlag(accountID uint32, flag enums.PlayerFlags) bool
	HasCustomFlag(accountID uint32, flag enums.PlayerCustomFlags) bool
	GetAccountIDByName(name string) uint32
	SaveAccount(a Account) bool
}

// PlayerDirectory provides character identity, creation, and deletion operations.
type PlayerDirectory interface {
	GetGUIDByNameEx(name string) (guid uint32, canonical string, groupID uint32, ok bool)
	ChangeName(guid uint32, newName, oldName string) bool
	CreateCharacter(in CharacterCreation) bool
	// ownsHouse is called after confirming account ownership. The GUID is valid on success.
	DeleteCharacter(accountID uint32, name string, online bool, ownsHouse func(uint32) bool) (uint32, DeleteCharacterResult)
	// IsPremium and GetLevel also find characters in other worlds.
	IsPremium(guid uint32) bool
	GetLevel(guid uint32) uint32
	GetNameByGUID(guid uint32, multiworld bool) (name string, ok bool)
	GetGUIDByName(name string, multiworld bool) (guid uint32, realName string, ok bool)
	PlayerExistsByName(name string, multiworld, checkCache bool) (canonical string, ok bool)
	GetLastIPByName(name string) uint32
}

// PlayerAccountLookup provides account and last IP reads by player GUID across worlds.
type PlayerAccountLookup interface {
	GetLastIPByGUID(guid uint32) uint32
	GetAccountIDByGUID(guid uint32) uint32
}

// PlayerRecords defines the load, save, and online status operations used by the world.
type PlayerRecords interface {
	LoadPlayer(name string, preLoad bool) (rec PlayerRecord, ok bool)
	// SavePlayer commits before returning success. Pre-save may update health and mana in rec.
	// A shallow save writes only the player and skills. Non-saving players update last login and IP.
	// RequireItemSave rejects the save unless the item lists will be written.
	SavePlayer(rec *PlayerRecord, preSave, shallow bool) bool
	UpdateOnlineStatus(guid uint32, login bool) bool
}

// A read is usable only when err is nil. found reports whether a row exists.
type PlayerSnapshotReader interface {
	ReadPlayer(name string, preLoad bool) (PlayerRecord, bool, error)
	ReadNameByGUID(guid uint32, multiworld bool) (string, bool, error)
	ReadGuildOwner(guildID uint32) (uint32, bool, error)
}

// WorldMetadata covers persistent rankings, script values, and server announcements.
type WorldMetadata interface {
	Highscore(skill uint16, top int32) []HighscoreEntry
	// Global storage is scoped to WorldID. Lua checks SAVE_GLOBAL_STORAGE.
	LoadGlobalStorage() (map[uint32]string, bool)
	SaveGlobalStorage(map[uint32]string) bool
	LoadMotd() (id int32, text string, ok bool)
	SaveMotd(id int32, text string) bool
	// LoadRecord reads the record that the Lua globalevent writes.
	LoadRecord() (record uint32, ok bool)
}

// Moderation stores sanctions, moderation history, and the death records used to enforce unjustified kills.
type Moderation interface {
	// Use MaskAll for the default IP mask. The check may deactivate expired bans.
	IsIPBanished(ip, mask uint32) bool
	IsPlayerBanished(guid uint32, typ PlayerBan) bool
	// IsAccountBanished accepts playerID zero for any character.
	IsAccountBanished(account, playerID uint32) bool
	GetBanData(b BanRecord) (BanRecord, bool)
	GetUnjustifiedDates(guid uint32, now int64) (dates []int64, ok bool)
	// PlayerDeath takes the pre-loss level. The World already limits the killer list.
	// fragSaved reports whether the optional guild-kill INSERT and the commit succeeded.
	PlayerDeath(guid, level uint32, now int64, killers []DeathKiller, frag *GuildKill) (ok, fragSaved bool)
	AddAccountBanishment(account uint32, expires int64, reason uint32, action enums.ViolationAction, comment string, admin, playerGUID uint32, statement string) bool
	// ApplyUnknownByteBan commits the sanction and warning together.
	// now is in Unix seconds. banSecs and finalSecs are durations in seconds.
	ApplyUnknownByteBan(accountID, guid uint32, now int64, finalAt, deleteAt, banSecs, finalSecs int32) bool
	IsPlayerBanishedByName(name string, typ PlayerBan) bool
	AddIPBanishment(ip uint32, banTime int64, reason uint32, comment string, gamemaster, mask uint32, statement string) bool
	AddPlayerBanishment(playerID uint32, banTime int64, reason uint32, action enums.ViolationAction, comment string, gamemaster uint32, typ PlayerBan, statement string) bool
	AddPlayerBanishmentByName(name string, banTime int64, reason uint32, action enums.ViolationAction, comment string, gamemaster uint32, typ PlayerBan, statement string) bool
	AddNotation(account, reason uint32, comment string, gamemaster, playerID uint32, statement string) bool
	AddStatement(playerID, reason uint32, comment string, gamemaster uint32, channelID int16, statement string) bool
	AddStatementByName(name string, reason uint32, comment string, gamemaster uint32, channelID int16, statement string) bool
	RemoveIPBanishment(ip, mask uint32) bool
	RemovePlayerBanishment(guid uint32, typ PlayerBan) bool
	RemovePlayerBanishmentByName(name string, typ PlayerBan) bool
	RemoveAccountBanishment(account, playerID uint32) bool
	RemoveNotations(account, playerID uint32) bool
	RemoveStatements(playerID uint32, channelID int16) bool
	RemoveStatementsByName(name string, channelID int16) bool
	GetBanList(typ BanType, value, param uint32) []BanRecord
	GetNotationsCount(account, playerID uint32) uint32
	GetStatementsCount(playerID uint32, channelID int16) uint32
	GetStatementsCountByName(name string, channelID int16) uint32
	ClearTemporials() bool
}

// HouseStateReader is the optional error-reporting form of the house loaders:
// an empty result is (nil, nil), a failed query is (nil, err).
type HouseStateReader interface {
	ReadHouseState(worldID uint32) ([]HouseState, error)
	ReadAllHouseLists(worldID uint32) (map[uint32][]HouseAccessList, error)
}

// HouseRecords loads and saves house ownership, access lists, auctions, and stored items.
type HouseRecords interface {
	// A missing house result ends house-state loading without stopping boot.
	LoadHouseState(worldID uint32) (rows []HouseState, ok bool)
	LoadHouseLists(worldID, houseID uint32) (lists []HouseAccessList, ok bool)
	UpdateHouses(worldID uint32, h []HouseSync) (priceChanged []bool, ok bool)
	ExpiredAuctions(world int32, now int64) (auctions []Auction, ok bool)
	SaveHouse(rec HouseRecord) bool
	// SaveHouses ignores per-house failures. The SQLite trigger can roll back the
	// transaction, while a MySQL foreign-key violation rolls back only the statement.
	SaveHouses(recs []HouseRecord) bool
	LoadHouseData(worldID uint32) (blobs []HouseBlob, ok bool)
	SaveHouseData(worldID uint32, b []HouseBlob) bool
	// A missing LoadHouseTiles result prompts the World to use TileIDAt.
	LoadHouseTiles(worldID, houseID uint32) (tiles []TileRow, ok bool)
	TileIDAt(worldID uint32, pos position.Position) (id uint32, ok bool)
	LoadTileItems(worldID, tileID uint32) (items []TileItemRow, ok bool)
	SaveTiles(worldID uint32, t []TileRow, it []TileItemRow) bool
}

// HouseItemReader exposes house item reads that let callers distinguish database errors from empty results.
type HouseItemReader interface {
	ReadHouseData(worldID uint32) ([]HouseBlob, bool, error)
	ReadHouseTiles(worldID, houseID uint32) ([]TileRow, bool, error)
	ReadHouseTileItems(worldID, houseID uint32) (HouseTileSnapshot, bool, error)
	ReadLegacyTileAt(worldID uint32, pos position.Position) (uint32, bool, error)
	ReadTileItems(worldID, tileID uint32) ([]TileItemRow, bool, error)
}

// GuildRecords provides guild lookup, membership management, and war settlement.
type GuildRecords interface {
	GetGuildIDByName(name string) (id uint32, ok bool)
	GetRankIDByName(guildID uint32, name string) uint32
	GuildWar(warID uint32, t WarType) (res WarResult, ok bool)
	GetGuildByID(id uint32) (name string, ok bool)
	SwapGuildIDToOwner(guildID uint32) (ownerID uint32, ok bool)
	GuildExists(id uint32) bool
	GetRankIDByLevel(guildID uint32, level enums.GuildLevel) uint32
	GetRankEx(rankID, guildID uint32, level enums.GuildLevel) (id uint32, name string, ok bool)
	GetRank(guid uint32) string
	ChangeRank(guildID uint32, oldName, newName string) (rankID uint32, ok bool)
	CreateGuild(name string, ownerGUID uint32) (guildID, rankID uint32, ok bool)
	JoinGuild(guid, guildID uint32) (rankID uint32, guildName string, ok bool)
	// ClearGuildMembers is the legacy rank update. DisbandGuild clears memberships in its own transaction.
	ClearGuildMembers(guildID uint32) bool
	DisbandGuild(guildID uint32) bool
	HasGuild(guid uint32) bool
	IsInvited(guildID, guid uint32) bool
	InvitePlayer(guildID, guid uint32) bool
	RevokeInvite(guildID, guid uint32) bool
	GetGuildIDByGUID(guid uint32) uint32
	GetGuildLevel(guid uint32) enums.GuildLevel
	SetGuildLevel(guid uint32, level enums.GuildLevel) bool
	UpdateOwnerID(guildID, guid uint32) bool
	SetGuildNick(guid uint32, nick string) bool
	SetMotd(guildID uint32, message string) bool
	GetMotd(guildID uint32) string
	ResetGuildInformation(guid uint32) bool
}

var (
	_ AccountAuth              = (*store)(nil)
	_ PlayerDirectory          = (*store)(nil)
	_ PlayerAccountLookup      = (*store)(nil)
	_ PlayerNameResolver       = (*store)(nil)
	_ PlayerNameBatchResolver  = (*store)(nil)
	_ PlayerRecords            = (*store)(nil)
	_ WorldMetadata            = (*store)(nil)
	_ Moderation               = (*store)(nil)
	_ HouseRecords             = (*store)(nil)
	_ GuildRecords             = (*store)(nil)
	_ CharacterPasswordChecker = (*store)(nil)
	_ PlayerPairSaver          = (*store)(nil)
	_ HouseTileWriter          = (*store)(nil)
)

// HighscoreEntry pairs a character name with its stored value in the selected ranking.
type HighscoreEntry struct {
	Name  string
	Value uint32
}

// CharacterCreation supplies the account, appearance, and starting progression inputs for a new character.
type CharacterCreation struct {
	AccountID uint32
	Name      string
	Vocation  int32
	Sex       uint16
	TownID    uint32
	Position  position.Position
	RookGains CharacterGains
	VocGains  CharacterGains
}

// CharacterGains specifies per-level increases used to calculate a new character's initial stats.
type CharacterGains struct {
	Health, Mana uint32
	Capacity     int32
}

// DeleteCharacterResult identifies why deletion was refused or whether it succeeded.
type DeleteCharacterResult uint8

const (
	DeleteCharacterInternal DeleteCharacterResult = iota
	DeleteCharacterLeader
	DeleteCharacterHouse
	DeleteCharacterOnline
	DeleteCharacterSuccess
)

// WarType aliases the guild war side used by the persistence interface.
type WarType = enums.WarType

// House sync flags keep the original bit values.
const (
	HouseSyncName  = 1 << 0
	HouseSyncTown  = 1 << 1
	HouseSyncSize  = 1 << 2
	HouseSyncGuild = 1 << 3
	HouseSyncPrice = 1 << 4
	HouseSyncRent  = 1 << 5
)

// HouseSync describes house metadata and marks which fields may be updated.
type HouseSync struct {
	ID                        uint32
	Name                      string
	TownID, Size, Price, Rent uint32
	Doors, Beds, Tiles        uint32
	Guild                     bool
	Flags                     int // Write flags only.
}

// Auction holds the values read for settlement. EndTime is in Unix seconds.
type Auction struct {
	HouseID, PlayerID, Bid uint32
	EndTime                int64
}

// HouseRecord timestamps are signed time_t values in seconds. Access lists are
// ordered guests, subowners, then doors. Empty lists are omitted on save.
type HouseRecord struct {
	ID, Owner, Warnings uint32
	Paid, LastWarning   int64
	Lists               []HouseAccessList
}

// PlayerPairSaver commits two full player records together, or rolls back both.
type PlayerPairSaver interface {
	SavePlayers(first, second *PlayerRecord) bool
}

// HouseTileWriter replaces one house's data in either storage format.
type HouseTileWriter interface {
	SaveHouseTiles(worldID, houseID uint32, tiles []TileRow, items []TileItemRow) bool
	SaveHouseTileBlobs(worldID, houseID uint32, blobs []HouseBlob) bool
}

// HouseBlob contains serialized World data for a house or a tile.
type HouseBlob struct {
	HouseID uint32 // getDataInt (int32) becomes a uint32 house ID.
	Data    []byte
}

// TileRow.ID links input items to their tile. The stored ID is assigned by saveMapRelational.
type TileRow struct {
	ID, HouseID uint32
	Pos         position.Position
}

// TileItemRow uses breadth-first SID/PID numbering. PID zero identifies a root.
// Count is int32 getSubType. Attrs is the opaque Item::serializeAttr blob.
type TileItemRow struct {
	TileID          uint32
	SID, PID        int32
	ItemType, Count int32
	Attrs           []byte
}

// WarResult carries the updated war and whether it ended.
type WarResult struct {
	War   enums.War
	Ended bool
}

// GuildKill uses the last war entry or zero IDs when there is no war entry.
type GuildKill struct{ GuildID, WarID uint32 }

// HouseState uses the original int32 getDataInt reads.
type HouseState struct {
	ID          uint32
	Owner       uint32
	Warnings    uint32
	LastWarning int64 // lastwarning in Unix seconds.
	PaidUntil   int64 // paid in Unix seconds.
	Clear       bool
}

// HouseAccessList stores the permission text for guests, subowners, or one door.
type HouseAccessList struct {
	ListID uint32 // 0x100 for guests, 0x101 for subowners, otherwise a door ID.
	Text   string
}

// DeathKiller can name both a summon's owner and its environment source.
type DeathKiller struct {
	PlayerGUID, WarID uint32
	Environment       string
	Last, Unjustified bool
}

// MaskAll is the default IOBan mask.
const MaskAll uint32 = 0xFFFFFFFF

// GroupFlags resolves account flags. Unknown groups return false.
type GroupFlags interface {
	HasFlag(groupID int32, flag enums.PlayerFlags) bool
	HasCustomFlag(groupID int32, flag enums.PlayerCustomFlags) bool
}

// GroupVIPLimits is optional. Treating a missing provider as a limit would drop
// VIPs on the next save.
type GroupVIPLimits interface {
	MaxVips(groupID int32, premium bool, vipDefault, vipDefaultPremium int32) (limit uint32, known bool)
}

// Config supplies world identity and persistence policies, with optional runtime settings and a clock.
type Config struct {
	GenerateAccountSalt   bool // generateAccountSalt applies when accounts.salt exists.
	TileBasedHouseStorage bool // binary-tilebased storage requires tile_store.

	WorldID                int32 // WORLD_ID is fixed after boot.
	StoreDirection         bool
	UseBlackSkull          bool // USE_BLACK_SKULL falls back to SKULL_RED when disabled.
	Blessings              bool
	BlessingOnlyPremium    bool
	FreePremium            bool
	IngameGuildManagement  bool
	VIPListPerPlayer       bool  // Store VIPs in player_viplist instead of account_viplist.
	VIPDefaultLimit        int32 // Fallback limit for groups without maxVips.
	VIPDefaultPremiumLimit int32
	AllowClones            int32
	BlackSkullDeathHealth  int32
	BlackSkullDeathMana    int32

	// Holder supplies reloadable values. WorldID remains fixed.
	Holder *config.Holder

	Groups GroupFlags // Required for HasFlag and HasCustomFlag.
	// Clock supplies timestamps for premium and bans. Nil uses time.Now.
	Clock  func() time.Time
	Logger *slog.Logger // Nil uses slog.Default().
}

// Account holds stored login and premium data, optionally accompanied by local character names.
type Account struct {
	Number      uint32 // accounts.id, or zero for a miss.
	PremiumDays uint32
	LastDay     uint32 // lastday in Unix seconds, stored as int32 by the original.
	Warnings    int32
	Name        string
	Password    string
	Salt        string // Populated for schemas with accounts.salt.
	RecoveryKey string
	Characters  []string // Sorted undeleted character names in the configured world.
}

// ItemRecord.Slot is the root pid for inventory slots 1–10 or depot IDs 0–99.
// A child carries its read sid. Saves renumber the tree breadth-first from 101.
type ItemRecord struct {
	Slot  int32
	ID    uint16
	Count uint16
	Attrs []byte
	Items []ItemRecord // Container items in ascending sid order.
}

// SkillRecord holds saved progress and distinguishes a missing row from a saved zero value.
type SkillRecord struct {
	Level   uint32
	Tries   uint64
	Present bool // A missing row keeps the World constructor's default.
}

// StorageEntry rows are saved in key order, like std::map.
type StorageEntry struct {
	Key   uint32
	Value string
}

// WarRecord covers active wars with status 1 or 4.
type WarRecord struct {
	War   uint32
	Type  enums.WarType // WAR_ENEMY for a declaration by the player's guild, WAR_GUILD otherwise.
	Guild uint32
}

// SkillCount sizes the player's skill array to include every supported skill ID.
const SkillCount = int(enums.SKILL_LAST) + 1

// PlayerRecord holds persisted values. The World applies gameplay rules on load.
type PlayerRecord struct {
	GUID                                                            uint32
	AccountID                                                       uint32
	Name                                                            string // Canonical stored name, load-only.
	GroupID                                                         int32
	WorldID                                                         int32 // Load-only.
	Sex                                                             uint16
	Vocation                                                        int32 // Base vocation. The World applies promotion after loading.
	Experience                                                      uint64
	Level                                                           uint32
	MagLevel                                                        uint32
	Health                                                          int32
	HealthMax                                                       int32
	Blessings                                                       int16
	Mana                                                            int32
	ManaMax                                                         int32
	ManaSpent                                                       uint64
	Soul                                                            int32
	LookBody                                                        uint8
	LookFeet                                                        uint8
	LookHead                                                        uint8
	LookLegs                                                        uint8
	LookType                                                        uint16
	LookAddons                                                      uint8
	LoginPos                                                        position.Position
	Cap                                                             float64
	LastLogin                                                       int64
	LastLogout                                                      int64
	LastIP                                                          uint32
	Conditions                                                      []byte // Opaque Condition::serialize blob.
	Skull                                                           enums.Skulls
	SkullTime                                                       int64 // Unix timestamp in seconds.
	TownID                                                          uint32
	Balance                                                         uint64
	Stamina                                                         uint64
	Direction                                                       position.Direction
	LossExperience, LossMana, LossSkills, LossContainers, LossItems uint32
	Marriage                                                        uint32
	Promotion                                                       uint32
	Description                                                     string // Suffix used by nameDescription.

	Account     string
	Password    string
	PremiumDays int32

	GuildID    uint32
	GuildName  string
	GuildLevel enums.GuildLevel
	RankID     uint32
	RankName   string
	GuildNick  string
	Wars       []WarRecord // Load-only.

	GuildInvites []uint32

	Skills  [SkillCount]SkillRecord
	Spells  []string // Learned spell names in player order.
	Storage []StorageEntry

	VIP []uint32

	Inventory []ItemRecord
	Depots    []ItemRecord

	Saving          bool
	Mode            PlayerSaveMode
	SaveDisabled    bool // The persisted players.save setting disables full saves.
	RequireItemSave bool // Reject shallow or disabled saves when transferring items.
	Virtual         bool // Virtual players omit description on save.
	AccountManager  bool // Account Managers omit description on save.
	Premium         bool // Controls whether blessings are saved.
	// Description already holds the suffix to save.
	SaveDescription bool
}

// BanType identifies which kind of moderation record a bans row represents.
type BanType int32

const (
	BanNone      BanType = 0
	BanIP        BanType = 1
	BanPlayer    BanType = 2
	BanAccount   BanType = 3
	BanNotation  BanType = 4
	BanStatement BanType = 5
)

// PlayerBan distinguishes character-specific reports, locks, and banishments.
type PlayerBan int32

const (
	PlayerBanNone       PlayerBan = 0
	PlayerBanReport     PlayerBan = 1
	PlayerBanLock       PlayerBan = 2
	PlayerBanBanishment PlayerBan = 3
)

// BanRecord carries moderation row filters and the details returned by a lookup.
type BanRecord struct {
	Type      BanType
	Action    enums.ViolationAction
	ID        uint32
	Value     uint32
	Param     uint32
	Added     uint32
	AdminID   uint32
	Reason    uint32
	Expires   int32
	Comment   string
	Statement string
}
