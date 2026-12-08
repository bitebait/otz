// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"log/slog"
	"sort"
	"time"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// GetAccountID finds an account by name and reports whether the lookup matched.
func (s *store) GetAccountID(name string) (uint32, bool) {
	if len(name) == 0 {
		return 0, false
	}
	d := s.db
	comparison, name := accountNameLookup(d, name)
	r, _ := d.StoreQuery("SELECT `id` FROM `accounts` WHERE `name` "+comparison+" LIMIT 1", name)
	if r == nil {
		return 0, false
	}
	defer r.Close()
	return uint32(r.Int("id")), true
}

// LoadAccount reads the account header and, unless preloading, includes its characters in the current world.
func (s *store) LoadAccount(id uint32, preLoad bool) Account {
	if !s.schema.salt.known {
		return Account{}
	}
	return loadAccount(s.db, id, preLoad, s.worldID(), s.schema.salt.present)
}

func loadAccount(d db.DB, id uint32, preLoad bool, world string, salted bool) Account {
	a, err := readAccountHeader(d, id, salted)
	if err != nil || a.Number == 0 || preLoad {
		return a
	}
	r, _ := d.StoreQuery("SELECT `name` FROM `players` WHERE `account_id` = " + u(id) + " AND `world_id` = " + world + " AND `deleted` = 0")
	if r == nil {
		return a
	}
	forEach(r, func(r db.Result) { a.Characters = append(a.Characters, r.String("name")) })
	sort.Strings(a.Characters)
	return a
}

func readAccountHeader(d db.DB, id uint32, salted bool) (Account, error) {
	var a Account
	columns := "`name`, `password`, `premdays`, `lastday`, `key`, `warnings`"
	if salted {
		columns += ", `salt`"
	}
	r, err := d.StoreQuery("SELECT "+columns+" FROM `accounts` WHERE `id` = ? LIMIT 1", id)
	if err != nil || r == nil {
		return a, err
	}
	defer r.Close()
	a.Number = id
	a.Name = r.String("name")
	a.Password = r.String("password")
	if salted {
		a.Salt = r.String("salt")
	}
	a.PremiumDays = uint32(r.Int("premdays"))
	a.LastDay = uint32(r.Int("lastday"))
	a.RecoveryKey = r.String("key")
	a.Warnings = int32(r.Int("warnings"))
	return a, nil
}

func forEach(r db.Result, f func(db.Result)) {
	for {
		f(r)
		if !r.Next() {
			break
		}
	}
	r.Close()
}

func saveAccount(d db.DB, a Account) bool {
	_, err := d.Exec("UPDATE `accounts` SET `premdays` = ?, `warnings` = ?, `lastday` = ? WHERE `id` = ?"+d.UpdateLimiter(),
		int64(a.PremiumDays), int64(a.Warnings), int64(a.LastDay), int64(a.Number))
	return err == nil
}

// RemovePremium settles elapsed premium days for one account and advances its accounting date.
func (s *store) RemovePremium(a Account) {
	removePremium(s.db, a, s.now(), s.log)
}

func removePremium(d db.DB, a Account, now time.Time, log *slog.Logger) bool {
	save := false
	timeNow := now.Unix()
	if a.PremiumDays != 0 && a.PremiumDays != 65535 {
		if a.LastDay == 0 {
			a.LastDay = uint32(timeNow)
			save = true
		} else if int64(a.LastDay) <= timeNow {
			elapsed := timeNow - int64(a.LastDay)
			days := uint32(elapsed / 86400)
			if days > 0 {
				if a.PremiumDays >= days {
					a.PremiumDays -= days
					remainder := elapsed % 86400
					a.LastDay = uint32(timeNow - remainder)
				} else {
					a.PremiumDays = 0
					a.LastDay = 0
				}
				save = true
			}
		}
	} else if a.LastDay != 0 {
		a.LastDay = 0
		save = true
	}
	if !save {
		return true
	}
	// Login may have loaded the account before a concurrent warning.
	_, err := d.Exec("UPDATE `accounts` SET `premdays` = ?, `lastday` = ? WHERE `id` = ?"+d.UpdateLimiter(),
		int64(a.PremiumDays), int64(a.LastDay), int64(a.Number))
	if err != nil {
		log.Error("> ERROR: Failed to save account: " + a.Name + "!")
	}
	return err == nil
}

// UpdatePremiumDays settles finite premium balances in one transaction.
func (s *store) UpdatePremiumDays() bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	return updatePremiumDays(tx, s.cfg, s.log)
}

func updatePremiumDays(tx db.Tx, cfg Config, log *slog.Logger) bool {
	now := cfg.now()
	cutoff := now.Unix() - 86400
	const eligible = " FROM `accounts` WHERE `lastday` <= ?"
	result, err := tx.StoreQuery("SELECT `id`, `name`, `premdays`, `lastday`"+eligible+
		" AND (`lastday` <> 0 OR `premdays` NOT IN (0, 65535))", cutoff)
	if err != nil {
		return false
	}
	if result == nil {
		// Preserve the return value for an empty cutoff.
		any, err := tx.StoreQuery("SELECT `id`"+eligible+" LIMIT 1", cutoff)
		if err != nil || any == nil {
			return false
		}
		any.Close()
	} else {
		defer result.Close()
		for {
			a := Account{Number: uint32(result.Int("id")), Name: result.String("name"),
				PremiumDays: uint32(result.Int("premdays")), LastDay: uint32(result.Int("lastday"))}
			if !removePremium(tx, a, now, log) {
				return false
			}
			if !result.Next() {
				break
			}
		}
	}
	return tx.Commit() == nil
}

// LoadAccountGUIDs lists the account's nondeleted character IDs for the configured world.
func (s *store) LoadAccountGUIDs(accountID uint32) ([]uint32, bool) {
	r, err := s.db.StoreQuery("SELECT `id` FROM `players` WHERE `account_id` = ? AND `world_id` = ? AND `deleted` = 0",
		accountID, s.cfg.WorldID)
	if err != nil {
		return nil, false
	}
	var guids []uint32
	if r != nil {
		forEach(r, func(r db.Result) { guids = append(guids, uint32(r.Int("id"))) })
	}
	return guids, true
}

// GetPassword returns the stored credential after checking ownership when a character is supplied.
func (s *store) GetPassword(accountID uint32, character string) (string, bool) {

	password, _, ok := s.getPassword(accountID, character)
	return password, ok
}

func (s *store) getPassword(accountID uint32, character string) (string, string, bool) {
	if !s.schema.salt.known {
		return "", "", false
	}
	d := s.db
	columns := "`password`"
	if s.schema.salt.present {
		columns += ", `salt`"
	}
	r, _ := d.StoreQuery("SELECT " + columns + " FROM `accounts` WHERE `id` = " + u(accountID) + " LIMIT 1")
	if r == nil {
		return "", "", false
	}
	pw := r.String("password")
	var salt string
	if s.schema.salt.present {
		salt = r.String("salt")
	}
	r.Close()
	if character == "" || character == "Account Manager" {
		return pw, salt, true
	}
	r, _ = d.StoreQuery("SELECT `name` FROM `players` WHERE `account_id` = " + u(accountID))
	if r == nil {
		return "", "", false
	}
	found := false
	forEach(r, func(r db.Result) {
		if !found && r.String("name") == character {
			found = true
		}
	})
	if found {
		return pw, salt, true
	}
	return "", "", false
}

func (s *store) accountGroup(accountID uint32) (int32, bool) {
	r, _ := s.db.StoreQuery("SELECT `group_id` FROM `accounts` WHERE `id` = " + u(accountID) + " LIMIT 1")
	if r == nil {
		return 0, false
	}
	defer r.Close()
	return int32(r.Int("group_id")), true
}

// HasFlag resolves standard permissions through the account's configured group.
func (s *store) HasFlag(accountID uint32, flag enums.PlayerFlags) bool {
	g, ok := s.accountGroup(accountID)
	return ok && s.cfg.Groups != nil && s.cfg.Groups.HasFlag(g, flag)
}

// HasCustomFlag resolves custom permissions through the account's configured group.
func (s *store) HasCustomFlag(accountID uint32, flag enums.PlayerCustomFlags) bool {
	g, ok := s.accountGroup(accountID)
	return ok && s.cfg.Groups != nil && s.cfg.Groups.HasCustomFlag(g, flag)
}

// GetNameByGUID uses the local name cache when eligible and queries the database for cross-world lookups.
func (s *store) GetNameByGUID(guid uint32, multiworld bool) (string, bool) {
	if multiworld || !s.canCacheNames() {
		return s.queryNameByGUID(guid, multiworld)
	}

	s.nameChange.RLock()
	defer s.nameChange.RUnlock()
	if n, ok := s.cachedName(guid); ok {
		return n, true
	}
	name, ok := s.queryNameByGUID(guid, multiworld)
	if ok {
		s.mu.Lock()
		s.names[guid] = name
		s.mu.Unlock()
	}
	return name, ok
}

func (s *store) queryNameByGUID(guid uint32, multiworld bool) (string, bool) {
	name, found, err := s.ReadNameByGUID(guid, multiworld)
	return name, found && err == nil
}

// ReadNameByGUID reads the name of a nondeleted character and distinguishes absence from a database error.
func (s *store) ReadNameByGUID(guid uint32, multiworld bool) (string, bool, error) {
	q := "SELECT `name` FROM `players` WHERE `id` = " + u(guid) + " AND `deleted` = 0"
	if !multiworld {
		q += " AND `world_id` = " + s.worldID()
	}
	q += " LIMIT 1"
	r, err := s.db.StoreQuery(q)
	if err != nil || r == nil {
		return "", false, err
	}
	defer r.Close()
	return r.String("name"), true, nil
}

// UpdateOnlineStatus adjusts the online marker or clone count according to the configured login policy.
func (s *store) UpdateOnlineStatus(guid uint32, login bool) bool {
	d := s.db
	var value uint16
	if login {
		value = 1
	}
	if s.conf().AllowClones != 0 {
		r, _ := d.StoreQuery("SELECT `online` FROM `players` WHERE `id` = " + u(guid) + " AND `deleted` = 0 LIMIT 1")
		if r == nil {
			return false
		}
		value = uint16(r.Int("online"))
		r.Close()
		if login {
			value++
		} else if value > 0 {
			value--
		}
	}
	_, err := d.Exec("UPDATE `players` SET `online` = ? WHERE `id` = ?"+d.UpdateLimiter(), int64(value), int64(guid))
	return err == nil
}

// GetLastIPByName returns the last IP of an unambiguously resolved player across worlds.
func (s *store) GetLastIPByName(name string) uint32 {
	player, status, err := s.resolvePlayerName(s.db, name, tools.NameSourceInternal, AnyAccount, true)
	if err != nil || status != tools.NameFound {
		return 0
	}
	return s.GetLastIPByGUID(player.GUID)
}

// GetAccountIDByName returns the account of an unambiguously resolved player across worlds.
func (s *store) GetAccountIDByName(name string) uint32 {
	player, status, err := s.resolvePlayerName(s.db, name, tools.NameSourceInternal, AnyAccount, true)
	if err != nil || status != tools.NameFound {
		return 0
	}
	return player.accountID
}

// GetLastIPByGUID returns the last IP of an undeleted player in any world.
func (s *store) GetLastIPByGUID(guid uint32) uint32 {
	r, err := s.db.StoreQuery("SELECT `lastip` FROM `players` WHERE `id` = ? AND `deleted` = 0 LIMIT 1", guid)
	if err != nil || r == nil {
		return 0
	}
	defer r.Close()
	return uint32(int32(r.Int("lastip")))
}

// GetAccountIDByGUID returns the account of an undeleted player in any world.
func (s *store) GetAccountIDByGUID(guid uint32) uint32 {
	r, err := s.db.StoreQuery("SELECT `account_id` FROM `players` WHERE `id` = ? AND `deleted` = 0 LIMIT 1", guid)
	if err != nil || r == nil {
		return 0
	}
	defer r.Close()
	return uint32(int32(r.Int("account_id")))
}

// SaveAccount stores premium days, the last premium update, and moderation warnings.
func (s *store) SaveAccount(a Account) bool { return saveAccount(s.db, a) }
