// SPDX-License-Identifier: GPL-3.0-or-later

// Package persisttest supplies a store stub for tests in other packages.

package persisttest

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

// Stub is stateless and returns zero values. Tests override the methods they use.
type Stub struct{}

var (
	_ persist.AccountAuth     = Stub{}
	_ persist.PlayerDirectory = Stub{}
	_ persist.PlayerRecords   = Stub{}
	_ persist.WorldMetadata   = Stub{}
	_ persist.Moderation      = Stub{}
	_ persist.HouseRecords    = Stub{}
	_ persist.GuildRecords    = Stub{}
)

// Highscore provides an empty ranking for tests without scores.
func (Stub) Highscore(uint16, int32) []persist.HighscoreEntry { return nil }

// GetGUIDByNameEx reports a missing character without supplying canonical name or group metadata.
func (Stub) GetGUIDByNameEx(string) (uint32, string, uint32, bool) { return 0, "", 0, false }

// ChangeName declines name changes without keeping a character directory.
func (Stub) ChangeName(uint32, string, string) bool { return false }

// AccountNameExists treats every account name as available.
func (Stub) AccountNameExists(string) bool { return false }

// CreateAccount returns a zero account ID to indicate that no row was created.
func (Stub) CreateAccount(string, string) uint64 { return 0 }

// SetPassword declines password updates without storing credentials.
func (Stub) SetPassword(uint32, string) bool { return false }

// ValidRecoveryKey rejects recovery attempts for the empty account store.
func (Stub) ValidRecoveryKey(uint32, string) bool { return false }

// SetRecoveryKey declines recovery key updates without storing credentials.
func (Stub) SetRecoveryKey(uint32, string) bool { return false }

// CreateCharacter declines to add a character to the empty directory.
func (Stub) CreateCharacter(persist.CharacterCreation) bool { return false }

// DeleteCharacter returns the internal failure result without invoking the house ownership callback.
func (Stub) DeleteCharacter(uint32, string, bool, func(uint32) bool) (uint32, persist.DeleteCharacterResult) {
	return 0, persist.DeleteCharacterInternal
}

// GetAccountID reports that the empty account store has no matching name.
func (Stub) GetAccountID(string) (uint32, bool) { return 0, false }

// LoadAccount returns a zero-valued account to represent a lookup miss.
func (Stub) LoadAccount(uint32, bool) persist.Account { return persist.Account{} }

// RemovePremium leaves premium state untouched because the stub tracks no account balances.
func (Stub) RemovePremium(persist.Account) {}

// UpdatePremiumDays reports that the premium update did not run.
func (Stub) UpdatePremiumDays() bool { return false }

// LoadGlobalStorage models a successful read of an empty world storage table.
func (Stub) LoadGlobalStorage() (map[persist.StorageKey]string, bool) { return nil, true }

// SaveGlobalStorage declines to persist script values.
func (Stub) SaveGlobalStorage(map[persist.StorageKey]string) bool { return false }

// GetPassword returns no stored credential for the account and character.
func (Stub) GetPassword(uint32, string) (string, bool) { return "", false }

// HasFlag grants no standard group permissions by default.
func (Stub) HasFlag(uint32, enums.PlayerFlags) bool { return false }

// HasCustomFlag grants no custom group permissions by default.
func (Stub) HasCustomFlag(uint32, enums.PlayerCustomFlags) bool { return false }

// IsPremium reports no stored premium entitlement.
func (Stub) IsPremium(uint32) bool { return false }

// GetLevel returns the value used when a character has no stored level.
func (Stub) GetLevel(uint32) uint32 { return 0 }

// GetNameByGUID reports that the character ID has no entry in the directory.
func (Stub) GetNameByGUID(uint32, bool) (string, bool) { return "", false }

// LoadPlayer returns a missing record in both preload and full load modes.
func (Stub) LoadPlayer(string, bool) (persist.PlayerRecord, bool) {
	return persist.PlayerRecord{}, false
}

// SavePlayer declines character writes regardless of save depth.
func (Stub) SavePlayer(*persist.PlayerRecord, bool, bool) bool { return false }

// UpdateOnlineStatus declines to store an online marker or clone count.
func (Stub) UpdateOnlineStatus(uint32, bool) bool { return false }

// IsIPBanished models an empty record set for address bans.
func (Stub) IsIPBanished(uint32, uint32) bool { return false }

// IsPlayerBanished models an empty record set for character sanctions.
func (Stub) IsPlayerBanished(uint32, persist.PlayerBan) bool { return false }

// IsAccountBanished models an empty record set for account sanctions.
func (Stub) IsAccountBanished(uint32, uint32) bool { return false }

// GetBanData returns the supplied filters unchanged and reports that no moderation row matched.
func (Stub) GetBanData(b persist.BanRecord) (persist.BanRecord, bool) { return b, false }

// LoadMotd returns no stored announcement or revision.
func (Stub) LoadMotd() (int32, string, bool) { return 0, "", false }

// SaveMotd declines to store a server announcement.
func (Stub) SaveMotd(int32, string) bool { return false }

// LoadRecord returns no stored peak player count.
func (Stub) LoadRecord() (uint32, bool) { return 0, false }

// LoadHouseState reports that house state is unavailable from the stub.
func (Stub) LoadHouseState(uint32) ([]persist.HouseState, bool) { return nil, false }

// LoadHouseLists reports that the stub has no persisted access lists.
func (Stub) LoadHouseLists(uint32, uint32) ([]persist.HouseAccessList, bool) {
	return nil, false
}

// GetGUIDByName reports a name lookup miss in both local and cross-world modes.
func (Stub) GetGUIDByName(string, bool) (uint32, string, bool) { return 0, "", false }

// PlayerExistsByName reports no match regardless of the scope or cache policy.
func (Stub) PlayerExistsByName(string, bool, bool) (string, bool) { return "", false }

// GetGuildIDByName reports that there is no matching guild in the fixture.
func (Stub) GetGuildIDByName(string) (uint32, bool) { return 0, false }

// GetRankIDByName returns zero to indicate the guild has no matching rank.
func (Stub) GetRankIDByName(uint32, string) uint32 { return 0 }

// GetUnjustifiedDates supplies no persisted history for counting unjustified kills.
func (Stub) GetUnjustifiedDates(uint32, int64) ([]int64, bool) { return nil, false }

// PlayerDeath reports that neither the death nor the optional guild kill was saved.
func (Stub) PlayerDeath(uint32, uint32, int64, []persist.DeathKiller, *persist.GuildKill) (bool, bool) {
	return false, false
}

// AddAccountBanishment declines to record an account sanction.
func (Stub) AddAccountBanishment(uint32, int64, uint32, enums.ViolationAction, string, uint32, uint32, string) bool {
	return false
}

// ApplyUnknownByteBan reports failure to persist the sanction and warning.
func (Stub) ApplyUnknownByteBan(uint32, uint32, int64, int32, int32, int32, int32) bool {
	return false
}

// UpdateHouses returns no update results because house metadata is never written.
func (Stub) UpdateHouses(uint32, []persist.HouseSync) ([]bool, bool) { return nil, false }

// ExpiredAuctions reports that no auction query was performed.
func (Stub) ExpiredAuctions(int32, int64) ([]persist.Auction, bool) { return nil, false }

// SaveHouse declines to persist a single house and its lists.
func (Stub) SaveHouse(persist.HouseRecord) bool { return false }

// SaveHouses declines to persist a batch of house records.
func (Stub) SaveHouses([]persist.HouseRecord) bool { return false }

// LoadHouseData reports that serialized house contents are unavailable.
func (Stub) LoadHouseData(uint32) ([]persist.HouseBlob, bool) { return nil, false }

// SaveHouseData declines to replace the world's serialized house contents.
func (Stub) SaveHouseData(uint32, []persist.HouseBlob) bool { return false }

// LoadHouseTiles reports that there are no stored tile rows for the house.
func (Stub) LoadHouseTiles(uint32, uint32) ([]persist.TileRow, bool) { return nil, false }

// TileIDAt reports that the coordinates have no stored tile ID.
func (Stub) TileIDAt(uint32, position.Position) (uint32, bool) { return 0, false }

// LoadTileItems reports that the stub has no stored items for the tile.
func (Stub) LoadTileItems(uint32, uint32) ([]persist.TileItemRow, bool) { return nil, false }

// SaveTiles declines to persist the relational map data.
func (Stub) SaveTiles(uint32, []persist.TileRow, []persist.TileItemRow) bool {
	return false
}

// GuildWar reports that no war transition or settlement occurred.
func (Stub) GuildWar(uint32, persist.WarType) (persist.WarResult, bool) {
	return persist.WarResult{}, false
}

// GetGuildByID reports that there is no guild name for the requested ID.
func (Stub) GetGuildByID(uint32) (string, bool) { return "", false }

// SwapGuildIDToOwner reports that the guild has no owner in the fixture.
func (Stub) SwapGuildIDToOwner(uint32) (uint32, bool) { return 0, false }

// GuildExists treats the fixture as having no guild rows.
func (Stub) GuildExists(uint32) bool { return false }

// GetRankIDByLevel returns zero to indicate no rank for the requested level.
func (Stub) GetRankIDByLevel(uint32, enums.GuildLevel) uint32 { return 0 }

// GetRankEx returns no matching rank metadata, whether selected by ID or level.
func (Stub) GetRankEx(uint32, uint32, enums.GuildLevel) (uint32, string, bool) {
	return 0, "", false
}

// GetRank returns an empty name because the fixture tracks no character ranks.
func (Stub) GetRank(uint32) string { return "" }

// ChangeRank returns no rank ID and declines the requested rename.
func (Stub) ChangeRank(uint32, string, string) (uint32, bool) { return 0, false }

// CreateGuild returns zero IDs because no guild or leader rank is created.
func (Stub) CreateGuild(string, uint32) (uint32, uint32, bool) { return 0, 0, false }

// JoinGuild returns no rank or guild name because membership is never assigned.
func (Stub) JoinGuild(uint32, uint32) (uint32, string, bool) { return 0, "", false }

// ClearGuildMembers declines to write changes to character ranks and nicknames.
func (Stub) ClearGuildMembers(uint32) bool { return false }

// DisbandGuild reports that no guild or membership rows were removed.
func (Stub) DisbandGuild(uint32) bool { return false }

// HasGuild treats the character as having no guild rank.
func (Stub) HasGuild(uint32) bool { return false }

// IsInvited reports no pending membership invitation.
func (Stub) IsInvited(uint32, uint32) bool { return false }

// InvitePlayer declines to store a membership invitation.
func (Stub) InvitePlayer(uint32, uint32) bool { return false }

// RevokeInvite declines to remove a membership invitation.
func (Stub) RevokeInvite(uint32, uint32) bool { return false }

// GetGuildIDByGUID returns zero to represent no guild membership.
func (Stub) GetGuildIDByGUID(uint32) uint32 { return 0 }

// GetGuildLevel returns the level for a character without guild membership.
func (Stub) GetGuildLevel(uint32) enums.GuildLevel { return enums.GUILDLEVEL_NONE }

// SetGuildLevel declines to change the character's guild rank.
func (Stub) SetGuildLevel(uint32, enums.GuildLevel) bool { return false }

// UpdateOwnerID declines to update the guild's owner field.
func (Stub) UpdateOwnerID(uint32, uint32) bool { return false }

// SetGuildNick declines to store a guild nickname.
func (Stub) SetGuildNick(uint32, string) bool { return false }

// SetMotd declines to store a guild message.
func (Stub) SetMotd(uint32, string) bool { return false }

// GetMotd returns empty text because guild announcements are not stored.
func (Stub) GetMotd(uint32) string { return "" }

// ResetGuildInformation declines to write changes to a character's guild fields.
func (Stub) ResetGuildInformation(uint32) bool { return false }

// GetLastIPByName returns zero because the fixture tracks no last login addresses.
func (Stub) GetLastIPByName(string) uint32 { return 0 }

// GetAccountIDByName returns zero because the fixture has no character ownership data.
func (Stub) GetAccountIDByName(string) uint32 { return 0 }

// SaveAccount declines to write account fields such as premium balance and warnings.
func (Stub) SaveAccount(persist.Account) bool { return false }

// IsPlayerBanishedByName models an empty record set for character sanctions by name.
func (Stub) IsPlayerBanishedByName(string, persist.PlayerBan) bool { return false }

// AddIPBanishment declines to store a masked address ban.
func (Stub) AddIPBanishment(uint32, int64, uint32, string, uint32, uint32, string) bool {
	return false
}

// AddPlayerBanishment declines to store a sanction for a character ID.
func (Stub) AddPlayerBanishment(uint32, int64, uint32, enums.ViolationAction, string, uint32, persist.PlayerBan, string) bool {
	return false
}

// AddPlayerBanishmentByName declines to store a sanction for a character name.
func (Stub) AddPlayerBanishmentByName(string, int64, uint32, enums.ViolationAction, string, uint32, persist.PlayerBan, string) bool {
	return false
}

// AddNotation declines to store an account warning entry.
func (Stub) AddNotation(uint32, uint32, string, uint32, uint32, string) bool { return false }

// AddStatement declines to store a moderation statement for a character ID.
func (Stub) AddStatement(uint32, uint32, string, uint32, int16, string) bool { return false }

// AddStatementByName declines to store a moderation statement for a character name.
func (Stub) AddStatementByName(string, uint32, string, uint32, int16, string) bool {
	return false
}

// RemoveIPBanishment declines to deactivate a masked address ban.
func (Stub) RemoveIPBanishment(uint32, uint32) bool { return false }

// RemovePlayerBanishment declines to deactivate a sanction for a character ID.
func (Stub) RemovePlayerBanishment(uint32, persist.PlayerBan) bool { return false }

// RemovePlayerBanishmentByName declines to deactivate a sanction for a character name.
func (Stub) RemovePlayerBanishmentByName(string, persist.PlayerBan) bool { return false }

// RemoveAccountBanishment declines to deactivate an account sanction.
func (Stub) RemoveAccountBanishment(uint32, uint32) bool { return false }

// RemoveNotations declines to deactivate account warning entries.
func (Stub) RemoveNotations(uint32, uint32) bool { return false }

// RemoveStatements declines to deactivate statements for a character ID.
func (Stub) RemoveStatements(uint32, int16) bool { return false }

// RemoveStatementsByName declines to deactivate statements for a character name.
func (Stub) RemoveStatementsByName(string, int16) bool { return false }

// GetBanList supplies an empty list regardless of the moderation filters.
func (Stub) GetBanList(persist.BanType, uint32, uint32) []persist.BanRecord { return nil }

// GetNotationsCount returns zero because the fixture keeps no account warning entries.
func (Stub) GetNotationsCount(uint32, uint32) uint32 { return 0 }

// GetStatementsCount returns zero because the fixture keeps no statements by character ID.
func (Stub) GetStatementsCount(uint32, int16) uint32 { return 0 }

// GetStatementsCountByName returns zero because the fixture keeps no statements by character name.
func (Stub) GetStatementsCountByName(string, int16) uint32 { return 0 }

// ClearTemporials reports that no expiry cleanup was performed.
func (Stub) ClearTemporials() bool { return false }
