// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// AccountNameExists checks for an existing account using the backend's name comparison rules.
func (s *store) AccountNameExists(name string) bool {
	d := s.db
	comparison, name := accountNameLookup(d, name)
	r, _ := d.StoreQuery("SELECT 1 FROM `accounts` WHERE `name` "+comparison+" LIMIT 1", name)
	if r == nil {
		return false
	}
	r.Close()
	return true
}

func (s *store) encryption() enums.Encryption {
	typ := enums.ENCRYPTION_PLAIN
	if s.cfg.Holder != nil {
		typ = enums.Encryption(s.cfg.Holder.Load().Number(config.Encryption))
	}
	return typ
}

func (s *store) authModern() config.AuthModern {
	if s.cfg.Holder == nil {
		return config.AuthModern{}
	}
	return s.cfg.Holder.Load().AuthModern()
}

func (s *store) recoveryCredential(text string) (string, bool) {
	mode := s.encryption()
	if auth := s.authModern(); auth.Bcrypt {
		legacy, err := db.ReadBcryptLegacy(s.db, auth.LegacyType)
		if err != nil || legacy == db.UnknownBcryptLegacy {
			return "", false
		}
		mode = enums.Encryption(legacy)
	}
	return tools.Encrypt(text, mode, false), true
}

// managerSQLText preserves legacy escapeString semantics before binding text.
func managerSQLText(engine db.Engine, text string) string {
	if engine == db.EngineSQLite {
		return cstr(text)
	}
	if strings.HasPrefix(text, "\x00") {
		return ""
	}
	return text
}

// SetPassword encodes a replacement credential according to the configured policy and account schema.
func (s *store) SetPassword(accountID uint32, password string) bool {
	if !s.schema.salt.known {
		return false
	}
	if s.authModern().Bcrypt {
		hash, err := s.bcryptPasswordHash(password)
		if err != nil {
			return false
		}
		result, err := s.db.Exec("UPDATE `accounts` SET `password` = ? WHERE `id` = ?"+s.db.UpdateLimiter(), hash, accountID)
		return err == nil && result.RowsAffected() == 1
	}
	if s.schema.salt.present {
		return s.setSaltedPassword(accountID, password)
	}
	d := s.db
	_, err := d.Exec("UPDATE `accounts` SET `password` = ? WHERE `id` = ?"+d.UpdateLimiter(),
		managerSQLText(d.Engine(), tools.Encrypt(password, s.encryption(), false)), int64(accountID))
	return err == nil
}

// ValidRecoveryKey checks the recovery credential for one account while treating wildcard characters literally.
func (s *store) ValidRecoveryKey(accountID uint32, key string) bool {
	if strings.ContainsRune(key, 0) {
		return false
	}
	d := s.db
	key, ok := s.recoveryCredential(key)
	if !ok {
		return false
	}
	suffix := " LIMIT 1"
	if d.Engine() == db.EngineSQLite {
		// SQLite's LIKE compares case insensitively. Recovery-key wildcards must be literal.
		key = sqliteLikeLiteral.Replace(key)
		suffix = " ESCAPE '\\'" + suffix
	}
	r, _ := d.StoreQuery("SELECT `id` FROM `accounts` WHERE `id` = "+u(accountID)+" AND `key` "+
		d.StringComparer()+"?"+suffix, key)
	if r == nil {
		return false
	}
	r.Close()
	return true
}

// SetRecoveryKey encodes and stores the recovery credential according to the current authentication policy.
func (s *store) SetRecoveryKey(accountID uint32, key string) bool {
	key, ok := s.recoveryCredential(key)
	if !ok {
		return false
	}
	d := s.db
	_, err := d.Exec("UPDATE `accounts` SET `key` = ? WHERE `id` = ?"+d.UpdateLimiter(),
		managerSQLText(d.Engine(), key), int64(accountID))
	return err == nil
}

// CreateAccount reads the ID from the connection that executed the INSERT.
func (s *store) CreateAccount(name, password string) uint64 {
	if !s.schema.salt.known {
		return 0
	}
	d := s.db
	query := "INSERT INTO `accounts` (`id`, `name`, `password`) VALUES (NULL, ?, ?)"
	salt, err := accountSalt("", s.cfg.GenerateAccountSalt && s.schema.salt.present)
	if err != nil {
		s.log.Error("account salt: " + err.Error())
		return 0
	}
	var hash string
	if s.authModern().Bcrypt {
		hash, err = s.bcryptPasswordHash(password)
		if err != nil {
			return 0
		}
	} else {
		hash = managerSQLText(d.Engine(), tools.Encrypt(salt+password, s.encryption(), false))
	}
	args := []any{managerSQLText(d.Engine(), name), hash}
	if s.schema.salt.present {
		query = "INSERT INTO `accounts` (`id`, `name`, `password`, `salt`) VALUES (NULL, ?, ?, ?)"
		args = append(args, salt)
	}
	r, err := d.Exec(query, args...)
	if err != nil {
		return 0
	}
	return uint64(r.LastInsertID())
}

// CreateCharacter persists a new character with configured starting stats and rejects a name already in use.
func (s *store) CreateCharacter(in CharacterCreation) bool {
	s.nameChange.Lock()
	defer s.nameChange.Unlock()
	if _, exists := s.cachedGUID(in.Name); exists {
		return false
	}
	// SQLite's unique index can distinguish spellings that LIKE treats as equal.
	if _, exists := s.queryPlayerExistsByName(in.Name, false, false); exists {
		return false
	}
	var magic int32
	level := uint32(1)
	if s.cfg.Holder != nil {
		cfg := s.cfg.Holder.Load()
		level = uint32(cfg.Number(config.StartLevel))
		magic = cfg.Number(config.StartMagiclevel)
	}
	look := uint16(136)
	if in.Sex%2 != 0 {
		look = 128
	}
	var exp uint64
	if level > 1 {
		lv := uint64(level - 1)
		exp = (50*lv*lv*lv - 150*lv*lv + 400*lv) / 3 // Experience required to reach this level.
	}
	// level-1 wraps as uint32. Convert each gain to uint16 before adding.
	rookLevels := min(uint32(7), level-1)
	health := uint16(150) + uint16(in.RookGains.Health*rookLevels)
	mana := uint16(in.RookGains.Mana * rookLevels)
	capacity := uint16(400) + uint16(uint32(in.RookGains.Capacity)*rookLevels)
	if level > 8 {
		vocLevels := level - 8
		health += uint16(in.VocGains.Health * vocLevels)
		mana += uint16(in.VocGains.Mana * vocLevels)
		capacity += uint16(uint32(in.VocGains.Capacity) * vocLevels)
	}
	d := s.db
	name := managerSQLText(d.Engine(), in.Name)
	_, err := d.Exec("INSERT INTO `players` (`id`, `name`, `world_id`, `group_id`, `account_id`, `level`, `vocation`, `health`, `healthmax`, `experience`, "+
		"`lookbody`, `lookfeet`, `lookhead`, `looklegs`, `looktype`, `lookaddons`, `maglevel`, `mana`, `manamax`, `manaspent`, `soul`, `town_id`, `posx`, `posy`, `posz`, "+
		"`conditions`, `cap`, `sex`, `lastlogin`, `lastip`, `skull`, `skulltime`, `save`, `rank_id`, `guildnick`, `lastlogout`, `blessings`, `online`) "+
		"VALUES (NULL, ?, ?, 1, ?, ?, ?, ?, ?, "+strconv.FormatUint(exp, 10)+", 68, 76, 78, 39, ?, 0, ?, ?, ?, 0, 100, ?, ?, ?, ?, 0, ?, ?, 0, 0, 0, 0, 1, 0, '', 0, 0, 0)",
		name, s.cfg.WorldID, in.AccountID, level, in.Vocation, health, health, look, magic, mana, mana, in.TownID,
		in.Position.X, in.Position.Y, in.Position.Z, capacity, in.Sex)
	if err != nil {
		return false
	}
	s.mu.Lock()
	// The database collation can match names with different cache keys.
	clear(s.missing)
	s.mu.Unlock()
	return true
}

// DeleteCharacter marks an eligible character as deleted and returns the reason when removal is refused.
func (s *store) DeleteCharacter(accountID uint32, name string, online bool, ownsHouse func(uint32) bool) (uint32, DeleteCharacterResult) {
	if online {
		return 0, DeleteCharacterOnline
	}
	d := s.db
	comparison, value := accountNameLookup(d, name)
	r, _ := d.StoreQuery("SELECT `id`, `name` FROM `players` WHERE `name` "+comparison+
		" AND `account_id` = "+u(accountID)+" AND `deleted` = 0 LIMIT 1", value)
	if r == nil {
		return 0, DeleteCharacterInternal
	}
	guid := uint32(r.Int("id"))
	canonical := r.String("name")
	r.Close()
	if ownsHouse != nil && ownsHouse(guid) {
		return 0, DeleteCharacterHouse
	}
	if s.GetGuildLevel(guid) == enums.GUILDLEVEL_LEADER {
		return 0, DeleteCharacterLeader
	}
	s.nameChange.Lock()
	defer s.nameChange.Unlock()
	updated, err := d.Exec("UPDATE `players` SET `deleted` = ? WHERE `id` = ? AND `name` = ? AND `deleted` = 0"+d.UpdateLimiter(),
		s.now().Unix(), int64(guid), canonical)
	if err != nil || updated.RowsAffected() != 1 {
		return 0, DeleteCharacterInternal
	}
	s.mu.Lock()
	s.evictNameGUIDLocked(guid, canonical)
	s.mu.Unlock()
	_, _ = d.Exec("DELETE FROM `guild_invites` WHERE `player_id` = ?", int64(guid))
	_, _ = d.Exec("DELETE FROM `player_viplist` WHERE `vip_id` = ?", int64(guid))
	return guid, DeleteCharacterSuccess
}
