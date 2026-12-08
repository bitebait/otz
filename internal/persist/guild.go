// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"math"
	"strconv"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
)

// GetGuildByID looks up the guild's name within the configured world.
func (s *store) GetGuildByID(id uint32) (string, bool) {
	r, _ := s.db.StoreQuery("SELECT `name` FROM `guilds` WHERE `id` = " + u(id) + " AND `world_id` = " + s.worldID() + " LIMIT 1")
	if r == nil {
		return "", false
	}
	defer r.Close()
	return r.String("name"), true
}

// SwapGuildIDToOwner resolves a guild ID to its owner's character ID.
func (s *store) SwapGuildIDToOwner(guildID uint32) (uint32, bool) {
	owner, found, err := s.ReadGuildOwner(guildID)
	return owner, found && err == nil
}

// ReadGuildOwner reads the owner's character ID and distinguishes a missing guild from a query error.
func (s *store) ReadGuildOwner(guildID uint32) (uint32, bool, error) {
	r, err := s.db.StoreQuery("SELECT `ownerid` FROM `guilds` WHERE `id` = " + u(guildID) + " AND `world_id` = " + s.worldID() + " LIMIT 1")
	if err != nil || r == nil {
		return 0, false, err
	}
	defer r.Close()
	return uint32(int32(r.Int("ownerid"))), true, nil
}

// GuildExists checks whether the guild ID is present in the store's world.
func (s *store) GuildExists(id uint32) bool {
	r, _ := s.db.StoreQuery("SELECT `id` FROM `guilds` WHERE `id` = " + u(id) + " AND `world_id` = " + s.worldID() + " LIMIT 1")
	if r == nil {
		return false
	}
	r.Close()
	return true
}

// GetRankIDByLevel maps a guild's permission level to its stored rank ID.
func (s *store) GetRankIDByLevel(guildID uint32, level enums.GuildLevel) uint32 {
	r, _ := s.db.StoreQuery("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = " + u(guildID) + " AND `level` = " + i(int32(level)) + " LIMIT 1")
	if r == nil {
		return 0
	}
	defer r.Close()
	return uint32(int32(r.Int("id")))
}

// GetRankEx uses a nonzero rankID as a filter and returns the matching ID.
func (s *store) GetRankEx(rankID, guildID uint32, level enums.GuildLevel) (uint32, string, bool) {
	q := "SELECT `id`, `name` FROM `guild_ranks` WHERE `guild_id` = " + u(guildID) + " AND `level` = " + i(int32(level))
	if rankID != 0 {
		q += " AND `id` = " + u(rankID)
	}
	q += " LIMIT 1"
	r, _ := s.db.StoreQuery(q)
	if r == nil {
		return rankID, "", false
	}
	defer r.Close()
	if rankID == 0 {
		rankID = uint32(int32(r.Int("id")))
	}
	return rankID, r.String("name"), true
}

// GetRank reads the name of the rank attached to a character.
func (s *store) GetRank(guid uint32) string {
	r, _ := s.db.StoreQuery("SELECT `guild_ranks`.`name` FROM `players`, `guild_ranks` WHERE `players`.`id` = " + u(guid) + " AND `guild_ranks`.`id` = `players`.`rank_id` LIMIT 1")
	if r == nil {
		return ""
	}
	defer r.Close()
	return r.String("name")
}

// ChangeRank persists the name. The World updates online members.
func (s *store) ChangeRank(guildID uint32, oldName, newName string) (uint32, bool) {
	d := s.db
	comparison, value := accountNameLookup(d, oldName)
	r, _ := d.StoreQuery("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = "+u(guildID)+" AND `name` "+comparison+" LIMIT 1", value)
	if r == nil {
		return 0, false
	}
	id := uint32(int32(r.Int("id")))
	r.Close()
	if _, err := d.Exec("UPDATE `guild_ranks` SET `name` = ? WHERE `id` = ?"+d.UpdateLimiter(), newName, int64(id)); err != nil {
		return 0, false
	}
	return id, true
}

const createGuildMotd = "Your guild has been successfully created, to view all available commands type: !commands. If you would like to remove this message use !cleanmotd and to set new motd use !setmotd text."

// CreateGuild creates the guild and assigns its owner the leader rank in one transaction.
func (s *store) CreateGuild(name string, ownerGUID uint32) (uint32, uint32, bool) {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return 0, 0, false
	}
	defer tx.Rollback()

	columns, values := "", ""
	if s.schema.guildCheckData {
		// Strict MySQL requires the zero that permissive mode supplied implicitly.
		columns, values = ", `checkdata`", ", 0"
	}
	query := "INSERT INTO `guilds` (`id`, `world_id`, `name`, `ownerid`, `creationdata`, `motd`" + columns +
		") VALUES (NULL, ?, ?, ?, ?, ?" + values + ")"
	inserted, err := tx.Exec(query, int64(s.cfg.WorldID), name, int64(ownerGUID), s.now().Unix(), createGuildMotd)
	if err != nil {
		return 0, 0, false
	}
	id := inserted.LastInsertID()
	if id <= 0 || id > math.MaxUint32 {
		return 0, 0, false
	}
	guildID := uint32(id)
	rankID, _, ok := joinGuild(tx, ownerGUID, guildID, true)
	if !ok || tx.Commit() != nil {
		return 0, 0, false
	}
	return guildID, rankID, true
}

// JoinGuild assigns the member rank and returns the rank ID and guild name.
func (s *store) JoinGuild(guid, guildID uint32) (uint32, string, bool) {
	return joinGuild(s.db, guid, guildID, false)
}

func joinGuild(d db.DB, guid, guildID uint32, creation bool) (uint32, string, bool) {
	level := "1"
	if creation {
		level = "3"
	}
	r, _ := d.StoreQuery("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = " + u(guildID) + " AND `level` = " + level + " LIMIT 1")
	if r == nil {
		return 0, "", false
	}
	rankID := uint32(int32(r.Int("id")))
	r.Close()
	var name string
	if !creation {
		r, _ = d.StoreQuery("SELECT `name` FROM `guilds` WHERE `id` = " + u(guildID) + " LIMIT 1")
		if r == nil {
			return 0, "", false
		}
		name = r.String("name")
		r.Close()
	}
	updated, err := d.Exec("UPDATE `players` SET `rank_id` = ? WHERE `id` = ?"+d.UpdateLimiter(), int64(rankID), int64(guid))
	if err != nil || creation && updated.RowsAffected() != 1 {
		return 0, "", false
	}
	return rankID, name, true
}

// ClearGuildMembers clears rank and nickname for characters whose rank belongs to the guild.
func (s *store) ClearGuildMembers(guildID uint32) bool {
	_, err := s.db.Exec("UPDATE `players` SET `rank_id` = 0, `guildnick` = '' WHERE `rank_id` <> 0 AND `rank_id` IN (SELECT `id` FROM `guild_ranks` WHERE `guild_id` = ?)", guildID)
	return err == nil
}

// DisbandGuild commits the guild removal before World updates online players.
func (s *store) DisbandGuild(guildID uint32) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()

	id := int64(guildID)
	if _, err := tx.Exec("DELETE FROM `guilds` WHERE `id` = ?"+tx.UpdateLimiter(), id); err != nil {
		return false
	}
	if _, err := tx.Exec("DELETE FROM `guild_invites` WHERE `guild_id` = ?", id); err != nil {
		return false
	}
	if _, err := tx.Exec("DELETE FROM `guild_ranks` WHERE `guild_id` = ?", id); err != nil {
		return false
	}
	if tx.Engine() == db.EngineSQLite {
		// The SQLite guild trigger clears memberships, but foreign key cascades are off by default.
		if _, err := tx.Exec("DELETE FROM `guild_kills` WHERE `guild_id` = ? OR `war_id` IN (SELECT `id` FROM `guild_wars` WHERE `guild_id` = ? OR `enemy_id` = ?)", id, id, id); err != nil {
			return false
		}
		if _, err := tx.Exec("DELETE FROM `guild_wars` WHERE `guild_id` = ? OR `enemy_id` = ?", id, id); err != nil {
			return false
		}
	}
	return tx.Commit() == nil
}

// HasGuild reports whether the character row has a nonzero guild rank.
func (s *store) HasGuild(guid uint32) bool {
	r, _ := s.db.StoreQuery("SELECT `rank_id` FROM `players` WHERE `id` = " + u(guid) + " LIMIT 1")
	if r == nil {
		return false
	}
	defer r.Close()
	return int32(r.Int("rank_id")) != 0
}

// IsInvited checks whether a pending invitation exists for the character and guild.
func (s *store) IsInvited(guildID, guid uint32) bool {
	r, _ := s.db.StoreQuery("SELECT `guild_id` FROM `guild_invites` WHERE `player_id` = " + u(guid) + " AND `guild_id`= " + u(guildID) + " LIMIT 1")
	if r == nil {
		return false
	}
	r.Close()
	return true
}

// InvitePlayer inserts a membership invitation and reports whether the database accepted it.
func (s *store) InvitePlayer(guildID, guid uint32) bool {
	_, err := s.db.Exec("INSERT INTO `guild_invites` (`player_id`, `guild_id`) VALUES (?, ?)", int64(guid), int64(guildID))
	return err == nil
}

// RevokeInvite removes the invitation for the specified character and guild.
func (s *store) RevokeInvite(guildID, guid uint32) bool {
	_, err := s.db.Exec("DELETE FROM `guild_invites` WHERE `player_id` = ? AND `guild_id` = ?", int64(guid), int64(guildID))
	return err == nil
}

// GetGuildIDByGUID resolves a character's guild through its stored rank.
func (s *store) GetGuildIDByGUID(guid uint32) uint32 {
	r, _ := s.db.StoreQuery("SELECT `guild_ranks`.`guild_id` FROM `players`, `guild_ranks` WHERE `players`.`id` = " + u(guid) + " AND `guild_ranks`.`id` = `players`.`rank_id` LIMIT 1")
	if r == nil {
		return 0
	}
	defer r.Close()
	return uint32(int32(r.Int("guild_id")))
}

// GetGuildLevel reads the permission level associated with a character's rank.
func (s *store) GetGuildLevel(guid uint32) enums.GuildLevel {
	r, _ := s.db.StoreQuery("SELECT `guild_ranks`.`level` FROM `players`, `guild_ranks` WHERE `players`.`id` = " + u(guid) + " AND `guild_ranks`.`id` = `players`.`rank_id` LIMIT 1")
	if r == nil {
		return enums.GUILDLEVEL_NONE
	}
	defer r.Close()
	return enums.GuildLevel(int32(r.Int("level")))
}

// SetGuildLevel assigns the rank associated with the requested level in the character's current guild.
func (s *store) SetGuildLevel(guid uint32, level enums.GuildLevel) bool {
	d := s.db
	r, _ := d.StoreQuery("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = " + u(s.GetGuildIDByGUID(guid)) + " AND `level` = " + i(int32(level)) + " LIMIT 1")
	if r == nil {
		return false
	}
	rankID := int64(int32(r.Int("id")))
	r.Close()
	_, err := d.Exec("UPDATE `players` SET `rank_id` = ? WHERE `id` = ?"+d.UpdateLimiter(), rankID, int64(guid))
	return err == nil
}

// UpdateOwnerID writes the guild's owner field independently of rank changes.
func (s *store) UpdateOwnerID(guildID, guid uint32) bool {
	d := s.db
	_, err := d.Exec("UPDATE `guilds` SET `ownerid` = ? WHERE `id` = ?"+d.UpdateLimiter(), int64(guid), int64(guildID))
	return err == nil
}

// SetGuildNick stores the character's nickname within the guild.
func (s *store) SetGuildNick(guid uint32, nick string) bool {
	d := s.db
	_, err := d.Exec("UPDATE `players` SET `guildnick` = ? WHERE `id` = ?"+d.UpdateLimiter(), nick, int64(guid))
	return err == nil
}

// SetMotd replaces the guild message shown to members.
func (s *store) SetMotd(guildID uint32, message string) bool {
	d := s.db
	_, err := d.Exec("UPDATE `guilds` SET `motd` = ? WHERE `id` = ?"+d.UpdateLimiter(), message, int64(guildID))
	return err == nil
}

// GetMotd reads the guild's message, returning empty text when no row is available.
func (s *store) GetMotd(guildID uint32) string {
	r, _ := s.db.StoreQuery("SELECT `motd` FROM `guilds` WHERE `id` = " + u(guildID) + " LIMIT 1")
	if r == nil {
		return ""
	}
	defer r.Close()
	return r.String("motd")
}

// ResetGuildInformation clears a character's rank and guild nickname.
func (s *store) ResetGuildInformation(guid uint32) bool {
	d := s.db
	_, err := d.Exec("UPDATE `players` SET `rank_id` = 0, `guildnick` = '' WHERE `id` = ? AND `deleted` = 0"+d.UpdateLimiter(), int64(guid))
	return err == nil
}

// GuildWar applies a war status transition and returns the resulting settlement details.
func (s *store) GuildWar(warID uint32, t WarType) (WarResult, bool) {
	if t != enums.WAR_GUILD && t != enums.WAR_ENEMY {
		return WarResult{}, false
	}
	war := enums.War{War: warID, Type: t}
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return WarResult{War: war}, false
	}
	defer tx.Rollback()

	const active = "`status` IN (1, 4)"
	query := "SELECT `g`.`name` AS `guild_name`, `e`.`name` AS `enemy_name`, `w`.* FROM `guild_wars` w INNER JOIN `guilds` g ON `w`.`guild_id` = `g`.`id` INNER JOIN `guilds` e ON `w`.`enemy_id` = `e`.`id` WHERE `w`.`id` = ? AND `w`." + active
	if tx.Engine() == db.EngineMySQL {
		query += " FOR UPDATE"
	} else {
		// Reserve the SQLite writer before taking the war snapshot.
		if _, err := tx.Exec("UPDATE `guild_wars` SET `id` = `id` WHERE 0"); err != nil {
			return WarResult{War: war}, false
		}
	}
	r, err := tx.StoreQuery(query, int64(warID))
	if err != nil || r == nil {
		return WarResult{War: war}, false
	}
	war.IDs[enums.WAR_GUILD] = uint32(r.Int("guild_id"))
	war.IDs[enums.WAR_ENEMY] = uint32(r.Int("enemy_id"))
	war.Names[enums.WAR_GUILD] = r.String("guild_name")
	war.Names[enums.WAR_ENEMY] = r.String("enemy_name")
	war.Frags[enums.WAR_GUILD] = uint16(r.Int("guild_kills"))
	war.Frags[enums.WAR_ENEMY] = uint16(r.Int("enemy_kills"))
	war.Frags[t]++
	war.Limit = uint16(r.Int("frags"))
	war.End = r.Int("end")
	war.Status = int8(r.Int("status"))
	war.Payment, err = strconv.ParseUint(r.String("payment"), 10, 64)
	r.Close()
	if err != nil {
		return WarResult{War: war}, false
	}

	now := s.now().Unix()
	const update = "UPDATE `guild_wars` SET `guild_kills` = ?, `enemy_kills` = ?"
	const where = " WHERE `id` = ? AND " + active
	guildKills, enemyKills := int64(war.Frags[enums.WAR_GUILD]), int64(war.Frags[enums.WAR_ENEMY])
	if war.Frags[enums.WAR_GUILD] < war.Limit && war.Frags[enums.WAR_ENEMY] < war.Limit && (war.Status != 1 || war.End == 0 || war.End > now) {
		updated, err := tx.Exec(update+where, guildKills, enemyKills, int64(warID))
		return WarResult{War: war}, err == nil && updated.RowsAffected() == 1 && tx.Commit() == nil
	}
	if war.Payment > math.MaxUint64/2 {
		return WarResult{War: war}, false
	}
	payout := war.Payment * 2
	updated, err := tx.Exec(update+", `end` = ?, `status` = 5"+where, guildKills, enemyKills, now, int64(warID))
	if err != nil || updated.RowsAffected() != 1 {
		return WarResult{War: war}, false
	}
	credit := "UPDATE `guilds` SET `balance` = `balance` + " + strconv.FormatUint(payout, 10) + " WHERE `id` = ?"
	args := []any{int64(war.IDs[t])}
	if tx.Engine() == db.EngineSQLite {
		if payout > math.MaxInt64 {
			return WarResult{War: war}, false
		}
		credit += " AND `balance` <= ?"
		args = append(args, math.MaxInt64-int64(payout))
	}
	credited, err := tx.Exec(credit, args...)
	if err != nil || payout != 0 && credited.RowsAffected() != 1 || tx.Commit() != nil {
		return WarResult{War: war}, false
	}
	return WarResult{War: war, Ended: true}, true
}
