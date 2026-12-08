// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
)

// IsIPBanished deactivates expired bans it encounters.
func (s *store) IsIPBanished(ip, mask uint32) bool {
	if ip == 0 {
		return false
	}
	r, _ := s.db.StoreQuery("SELECT `id`, `value`, `param`, `expires` FROM `bans` WHERE `type` = " + strconv.Itoa(int(BanIP)) + " AND `active` = 1")
	if r == nil {
		return false
	}
	ret := false
	now := s.now().Unix()
	forEach(r, func(r db.Result) {
		value, param := uint32(r.Int("value")), uint32(r.Int("param"))
		if (ip & mask & param) == (value & param & mask) {
			if s.activeBan(r, now) {
				ret = true
			}
		}
	})
	return ret
}

// RemoveIPBanishment deactivates the record matching the exact IP address and mask.
func (s *store) RemoveIPBanishment(ip, mask uint32) bool {
	d := s.db
	_, err := d.Exec("UPDATE `bans` SET `active` = 0 WHERE `value` = ? AND `param` = ? AND `type` = ? AND `active` = 1"+d.UpdateLimiter(),
		int64(ip), int64(mask), int64(BanIP))
	return err == nil
}

// IsPlayerBanished reports whether an active record matches the character and ban subtype.
func (s *store) IsPlayerBanished(guid uint32, typ PlayerBan) bool {
	r, _ := s.db.StoreQuery("SELECT `id` FROM `bans` WHERE `type` = " + strconv.Itoa(int(BanPlayer)) + " AND `value` = " + u(guid) + " AND `param` = " + strconv.Itoa(int(typ)) + " AND `active` = 1 LIMIT 1")
	if r == nil {
		return false
	}
	r.Close()
	return true
}

// IsAccountBanished deactivates expired bans it encounters.
func (s *store) IsAccountBanished(account, playerID uint32) bool {
	q := "SELECT `id`, `expires` FROM `bans` WHERE `type` = " + strconv.Itoa(int(BanAccount)) + " AND `value` = " + u(account)
	if playerID > 0 {
		q += " AND `param` = " + u(playerID)
	}
	q += " AND `active` = 1"
	r, _ := s.db.StoreQuery(q)
	if r == nil {
		return false
	}
	ret := false
	now := s.now().Unix()
	forEach(r, func(r db.Result) {
		if s.activeBan(r, now) {
			ret = true
		}
	})
	return ret
}

func (s *store) activeBan(r db.Result, now int64) bool {
	expires := r.Int("expires")
	if expires <= 0 || expires > now {
		return true
	}
	_, _ = s.db.Exec("UPDATE `bans` SET `active` = 0 WHERE `id` = ? AND `active` = 1 AND `expires` = ?", r.Int("id"), expires)
	return false
}

// RemoveAccountBanishment filters by param when playerID is nonzero.
func (s *store) RemoveAccountBanishment(account, playerID uint32) bool {
	d := s.db
	q := "UPDATE `bans` SET `active` = 0 WHERE `value` = ?"
	args := []any{int64(account)}
	if playerID > 0 {
		q += " AND `param` = ?"
		args = append(args, int64(playerID))
	}
	q += " AND `type` = ? AND `active` = 1" + d.UpdateLimiter()
	args = append(args, int64(BanAccount))
	_, err := d.Exec(q, args...)
	return err == nil
}

// GetBanData fills details from an active, unexpired row matching the supplied filters.
func (s *store) GetBanData(b BanRecord) (BanRecord, bool) {
	q := "SELECT * FROM `bans` WHERE `value` = " + u(b.Value)
	if b.Param != 0 {
		q += " AND `param` = " + u(b.Param)
	}
	if b.Type != BanNone {
		q += " AND `type` = " + strconv.Itoa(int(b.Type))
	}
	now := strconv.FormatInt(s.now().Unix(), 10)
	q += " AND `active` = 1 AND (`expires` > " + now + " OR `expires` <= 0) LIMIT 1"
	r, _ := s.db.StoreQuery(q)
	if r == nil {
		return b, false
	}
	defer r.Close()
	b = readBan(r)
	return b, true
}

// AddAccountBanishment rejects an active ban and deactivates an expired one first.
func (s *store) AddAccountBanishment(account uint32, expires int64, reason uint32, action enums.ViolationAction, comment string, admin, playerGUID uint32, statement string) bool {
	if s.IsAccountBanished(account, 0) {
		return false
	}
	_, err := insertAccountBanishment(s.db, account, expires, s.now().Unix(), reason, action, comment, admin, playerGUID, statement)
	return err == nil
}

func insertAccountBanishment(d db.DB, account uint32, expires, added int64, reason uint32, action enums.ViolationAction, comment string, admin, playerGUID uint32, statement string) (db.ExecResult, error) {
	return d.Exec("INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		int64(BanAccount), int64(account), int64(playerGUID), expires, added, int64(admin), cstr(comment), int64(reason), int64(action), cstr(statement))
}

// ApplyUnknownByteBan records the protocol violation and its warning increment in the same transaction.
func (s *store) ApplyUnknownByteBan(accountID, guid uint32, now int64, finalAt, deleteAt, banSecs, finalSecs int32) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()

	account := int64(accountID)
	q := "SELECT `warnings` FROM `accounts` WHERE `id` = ?"
	if tx.Engine() == db.EngineMySQL {
		q += " FOR UPDATE"
	} else {
		// Start SQLite's write transaction before reading without updating any rows.
		if _, err := tx.Exec("UPDATE `accounts` SET `id` = `id` WHERE 0"); err != nil {
			return false
		}
	}
	r, err := tx.StoreQuery(q, account)
	if err != nil || r == nil {
		return false
	}
	warnings := int32(r.Int("warnings")) + 1 // Account::warnings and its increment are signed 32-bit.
	r.Close()

	if !clearExpiredAccountBans(tx, account, now) {
		return false
	}

	// Ban expiry and duration use Unix seconds.
	expires, action := now+int64(banSecs), enums.ACTION_BANISHMENT
	switch {
	case warnings >= deleteAt:
		expires, action = -1, enums.ACTION_DELETION
	case warnings >= finalAt:
		expires, action = now+int64(finalSecs), enums.ACTION_BANFINAL
	}
	inserted, err := insertAccountBanishment(tx, accountID, expires, now, 13, action, "Sending unknown packets to the server.", 0, guid, "")
	if err != nil || inserted.RowsAffected() != 1 {
		return false
	}
	updated, err := tx.Exec("UPDATE `accounts` SET `warnings` = ? WHERE `id` = ?"+tx.UpdateLimiter(), int64(warnings), account)
	if err != nil || updated.RowsAffected() != 1 {
		return false
	}
	return tx.Commit() == nil
}

// clearExpiredAccountBans allows a new ban only when no existing ban is active.
func clearExpiredAccountBans(tx db.Tx, account, now int64) bool {
	const active = " WHERE `type` = ? AND `value` = ? AND `active` = 1"
	r, err := tx.StoreQuery("SELECT `id`, `expires` FROM `bans`"+active, int64(BanAccount), account)
	if err != nil {
		return false
	}
	if r == nil {
		return true
	}
	var expired []int64
	for {
		expires := r.Int("expires")
		if expires <= 0 || expires > now {
			r.Close()
			return false
		}
		expired = append(expired, r.Int("id"))
		if !r.Next() {
			break
		}
	}
	r.Close()
	for _, id := range expired {
		if _, err := tx.Exec("UPDATE `bans` SET `active` = 0 WHERE `id` = ? AND `active` = 1", id); err != nil {
			return false
		}
	}
	return true
}

// cstr mirrors constructing a std::string from the original char*.
func cstr(s string) string {
	s, _, _ = strings.Cut(s, "\x00")
	return s
}

// IsPlayerBanishedByName resolves a local character before looking up the requested ban subtype.
func (s *store) IsPlayerBanishedByName(name string, typ PlayerBan) bool {
	guid, _, ok := s.GetGUIDByName(name, false)
	return ok && s.IsPlayerBanished(guid, typ)
}

// AddIPBanishment records a masked address ban unless an existing ban already covers the address.
func (s *store) AddIPBanishment(ip uint32, banTime int64, reason uint32, comment string, gamemaster, mask uint32, statement string) bool {
	if s.IsIPBanished(ip, MaskAll) {
		return false
	}
	_, err := s.db.Exec("INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		int64(BanIP), int64(ip), int64(mask), banTime, s.now().Unix(), int64(gamemaster), cstr(comment), int64(reason), cstr(statement))
	return err == nil
}

// AddPlayerBanishment records a character sanction unless the same subtype is already active.
func (s *store) AddPlayerBanishment(playerID uint32, banTime int64, reason uint32, action enums.ViolationAction, comment string, gamemaster uint32, typ PlayerBan, statement string) bool {
	if s.IsPlayerBanished(playerID, typ) {
		return false
	}
	_, err := s.db.Exec("INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `action`, `statement`) VALUES (NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		int64(BanPlayer), int64(playerID), int64(typ), banTime, s.now().Unix(), int64(gamemaster), cstr(comment), int64(reason), int64(action), cstr(statement))
	return err == nil
}

// AddPlayerBanishmentByName resolves a local character before recording the requested sanction.
func (s *store) AddPlayerBanishmentByName(name string, banTime int64, reason uint32, action enums.ViolationAction, comment string, gamemaster uint32, typ PlayerBan, statement string) bool {
	guid, _, ok := s.GetGUIDByName(name, false)
	return ok && s.AddPlayerBanishment(guid, banTime, reason, action, comment, gamemaster, typ, statement)
}

// AddNotation keeps the original text literal '-1' for expires.
func (s *store) AddNotation(account, reason uint32, comment string, gamemaster, playerID uint32, statement string) bool {
	_, err := s.db.Exec("INSERT INTO `bans` (`id`, `type`, `value`, `param`, `expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?, ?, '-1', ?, ?, ?, ?, ?)",
		int64(BanNotation), int64(account), int64(playerID), s.now().Unix(), int64(gamemaster), cstr(comment), int64(reason), cstr(statement))
	return err == nil
}

// AddStatement writes param only when channelID is nonnegative.
func (s *store) AddStatement(playerID, reason uint32, comment string, gamemaster uint32, channelID int16, statement string) bool {
	q := "INSERT INTO `bans` (`id`, `type`, `value`, "
	args := []any{int64(BanStatement), int64(playerID)}
	if channelID >= 0 {
		q += "`param`, "
	}
	q += "`expires`, `added`, `admin_id`, `comment`, `reason`, `statement`) VALUES (NULL, ?, ?"
	if channelID >= 0 {
		q += ", ?"
		args = append(args, int64(channelID))
	}
	q += ", '-1', ?, ?, ?, ?, ?)"
	args = append(args, s.now().Unix(), int64(gamemaster), cstr(comment), int64(reason), cstr(statement))
	_, err := s.db.Exec(q, args...)
	return err == nil
}

// AddStatementByName resolves a local character before recording a moderation statement.
func (s *store) AddStatementByName(name string, reason uint32, comment string, gamemaster uint32, channelID int16, statement string) bool {
	guid, _, ok := s.GetGUIDByName(name, false)
	return ok && s.AddStatement(guid, reason, comment, gamemaster, channelID, statement)
}

// RemovePlayerBanishment deactivates the active sanction for a character and subtype.
func (s *store) RemovePlayerBanishment(guid uint32, typ PlayerBan) bool {
	d := s.db
	_, err := d.Exec("UPDATE `bans` SET `active` = 0 WHERE `value` = ? AND `param` = ? AND `type` = ? AND `active` = 1"+d.UpdateLimiter(),
		int64(guid), int64(typ), int64(BanPlayer))
	return err == nil
}

// RemovePlayerBanishmentByName resolves a local name before deactivating the requested sanction.
func (s *store) RemovePlayerBanishmentByName(name string, typ PlayerBan) bool {
	guid, _, ok := s.GetGUIDByName(name, false)
	return ok && s.RemovePlayerBanishment(guid, typ)
}

// RemoveNotations updates every match without the dialect's row limit.
func (s *store) RemoveNotations(account, playerID uint32) bool {
	q := "UPDATE `bans` SET `active` = 0 WHERE `value` = ?"
	args := []any{int64(account)}
	if playerID > 0 {
		q += " AND `param` = ?"
		args = append(args, int64(playerID))
	}
	q += " AND `type` = ? AND `active` = 1"
	args = append(args, int64(BanNotation))
	_, err := s.db.Exec(q, args...)
	return err == nil
}

// RemoveStatements filters by param only when channelID is nonnegative.
func (s *store) RemoveStatements(playerID uint32, channelID int16) bool {
	q := "UPDATE `bans` SET `active` = 0 WHERE `value` = ?"
	args := []any{int64(playerID)}
	if channelID >= 0 {
		q += " AND `param` = ?"
		args = append(args, int64(channelID))
	}
	q += " AND `type` = ? AND `active` = 1"
	args = append(args, int64(BanStatement))
	_, err := s.db.Exec(q, args...)
	return err == nil
}

// RemoveStatementsByName deactivates statements for the named local character with an optional channel filter.
func (s *store) RemoveStatementsByName(name string, channelID int16) bool {
	guid, _, ok := s.GetGUIDByName(name, false)
	return ok && s.RemoveStatements(guid, channelID)
}

// GetNotationsCount counts active account notations with an optional character filter.
func (s *store) GetNotationsCount(account, playerID uint32) uint32 {
	q := "SELECT COUNT(`id`) AS `count` FROM `bans` WHERE `value` = " + u(account)
	if playerID > 0 {
		q += " AND `param` = " + u(playerID)
	}
	q += " AND `type` = " + strconv.Itoa(int(BanNotation)) + " AND `active` = 1"
	return s.count(q)
}

// GetStatementsCount counts active statements for a character, optionally limited to a channel.
func (s *store) GetStatementsCount(playerID uint32, channelID int16) uint32 {
	q := "SELECT COUNT(`id`) AS `count` FROM `bans` WHERE `value` = " + u(playerID)
	if channelID >= 0 {
		q += " AND `param` = " + strconv.Itoa(int(channelID))
	}
	q += " AND `type` = " + strconv.Itoa(int(BanStatement)) + " AND `active` = 1"
	return s.count(q)
}

// GetStatementsCountByName resolves the local character before counting matching statements.
func (s *store) GetStatementsCountByName(name string, channelID int16) uint32 {
	guid, _, ok := s.GetGUIDByName(name, false)
	if !ok {
		return 0
	}
	return s.GetStatementsCount(guid, channelID)
}

func (s *store) count(q string) uint32 {
	r, _ := s.db.StoreQuery(q)
	if r == nil {
		return 0
	}
	defer r.Close()
	return uint32(int32(r.Int("count"))) // getDataInt becomes uint32.
}

// GetBanList returns active, unexpired records of one type with optional value and parameter filters.
func (s *store) GetBanList(typ BanType, value, param uint32) []BanRecord {
	q := "SELECT * FROM `bans` WHERE "
	if value != 0 {
		q += "`value` = " + u(value) + " AND "
	}
	if param != 0 {
		q += "`param` = " + u(param) + " AND "
	}
	now := strconv.FormatInt(s.now().Unix(), 10)
	q += "`type` = " + strconv.Itoa(int(typ)) + " AND `active` = 1 AND (`expires` > " + now + " OR `expires` <= 0)"
	r, _ := s.db.StoreQuery(q)
	if r == nil {
		return nil
	}
	var out []BanRecord
	forEach(r, func(r db.Result) { out = append(out, readBan(r)) })
	return out
}

// readBan casts getDataInt through int32 and getDataLong to int32 for expires
// and uint32 for added.
func readBan(r db.Result) BanRecord {
	return BanRecord{
		ID:        uint32(r.Int("id")),
		Type:      BanType(int32(r.Int("type"))),
		Value:     uint32(r.Int("value")),
		Param:     uint32(r.Int("param")),
		Expires:   int32(r.Int("expires")),
		Added:     uint32(r.Int("added")),
		AdminID:   uint32(r.Int("admin_id")),
		Comment:   r.String("comment"),
		Reason:    uint32(r.Int("reason")),
		Action:    enums.ViolationAction(int32(r.Int("action"))),
		Statement: r.String("statement"),
	}
}

// ClearTemporials deactivates sanctions whose expiry has passed while preserving indefinite records.
func (s *store) ClearTemporials() bool {
	d := s.db
	_, err := d.Exec("UPDATE `bans` SET `active` = 0 WHERE `expires` <= ? AND `expires` >= 0 AND `active` = 1", s.now().Unix())
	return err == nil
}
