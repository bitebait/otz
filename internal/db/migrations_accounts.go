// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"fmt"
	"strconv"
)

func (m *Manager) migrate22() uint32 {
	m.step("> Updating database to version %d...", 23)
	if m.cfg.AccountManager {
		forEachRow(m.store(recoveryKeysQuery(m.db)+" '0';"), func(r Result) {
			key := m.encrypt(r.String("key"), false)
			_ = m.db.Query("UPDATE `accounts` SET `key` = " + m.db.EscapeString(key) + " WHERE `id` = " + strconv.Itoa(int(int32(r.Int("id")))) + m.db.UpdateLimiter())
		})
	}

	_ = m.db.Query("DELETE FROM `server_config` WHERE `config` " + m.db.StringComparer() + "'password_type';")

	m.RegisterDatabaseConfigInt("encryption", m.cfg.Encryption)
	m.RegisterDatabaseConfigInt("db_version", 23)
	return 23
}

func recoveryKeysQuery(d DB) string {
	q := "SELECT `id`, `key` FROM `accounts` WHERE `key` "
	if d.Engine() == EngineSQLite {
		return q + "NOT LIKE"
	}
	return q + "!="
}

func (m *Manager) migrate22Bcrypt() error {
	m.step("> Updating database to version %d...", 23)
	tx, err := m.db.NewScope().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	query := "SELECT `value` FROM `server_config` WHERE `config` = ?"
	if tx.Engine() == EngineMySQL {
		query += " FOR UPDATE"
	}
	version, err := tx.StoreQuery(query, "db_version")
	if err != nil {
		return err
	}
	if version == nil {
		return fmt.Errorf("missing db_version marker")
	}
	current := version.Int("value")
	version.Close()
	if current != 22 {
		return nil
	}

	mode, err := ReadBcryptLegacy(tx, m.cfg.BcryptLegacyType)
	if err != nil {
		return err
	}
	if m.cfg.AccountManager {
		if err := m.migrateBcryptRecoveryKeys(tx, mode); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("DELETE FROM `server_config` WHERE `config` "+tx.StringComparer()+"?", "password_type"); err != nil {
		return err
	}
	if mode != UnknownBcryptLegacy {
		if err := registerInt(tx, "encryption", mode); err != nil {
			return err
		}
	}
	if err := registerInt(tx, "db_version", 23); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) migrateBcryptRecoveryKeys(tx Tx, mode int32) error {
	keys, err := tx.StoreQuery(recoveryKeysQuery(tx)+" ?", "0")
	if err != nil || keys == nil {
		return err
	}
	defer keys.Close()

	if mode == UnknownBcryptLegacy {
		return fmt.Errorf("recovery keys require bcryptLegacyType when the encryption marker is missing")
	}
	if mode == EncryptionPlain {
		return nil
	}
	if tx.Engine() == EngineMySQL {
		const query = "SELECT CHARACTER_MAXIMUM_LENGTH AS key_len FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'accounts' AND column_name = 'key'"
		column, err := tx.StoreQuery(query)
		if err != nil {
			return err
		}
		if column == nil {
			return fmt.Errorf("missing accounts.key column")
		}
		width := column.Int("key_len")
		column.Close()
		if size := len(m.cfg.hash(mode, "")); width < int64(size) {
			return fmt.Errorf("accounts.key must hold at least %d characters for the legacy recovery key digest", size)
		}
	}
	for {
		key := m.cfg.hash(mode, keys.String("key"))
		if _, err := tx.Exec("UPDATE `accounts` SET `key` = ? WHERE `id` = ?"+tx.UpdateLimiter(), key, keys.Int("id")); err != nil {
			return err
		}
		if !keys.Next() {
			return nil
		}
	}
}
