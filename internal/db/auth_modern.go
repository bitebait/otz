// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"errors"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/tools"
)

// UnknownBcryptLegacy indicates that no legacy password mode has been established.
const UnknownBcryptLegacy int32 = -1

// ErrBcryptPasswordColumn reports that the account password column cannot store a bcrypt hash.
var ErrBcryptPasswordColumn = errors.New("bcrypt requires accounts.password to hold a 60-byte hash")

// ResolveBcryptLegacy reconciles the configured and stored modes used to verify passwords that still need upgrading.
func ResolveBcryptLegacy(explicit, stored string, found bool) (int32, error) {
	mode := UnknownBcryptLegacy
	if explicit != "" {
		switch strings.ToLower(explicit) {
		case "plain":
			mode = EncryptionPlain
		case "md5":
			mode = EncryptionMD5
		case "sha1":
			mode = EncryptionSHA1
		case "sha256":
			mode = EncryptionSHA256
		case "sha512":
			mode = EncryptionSHA512
		default:
			return mode, errors.New("invalid bcryptLegacyType")
		}
	}
	if !found {
		return mode, nil
	}
	value, err := strconv.ParseInt(stored, 10, 32)
	if err != nil || value < int64(EncryptionPlain) || value > int64(EncryptionSHA512) {
		return UnknownBcryptLegacy, errors.New("invalid stored encryption mode for bcrypt")
	}
	if mode != UnknownBcryptLegacy && mode != int32(value) {
		return UnknownBcryptLegacy, errors.New("bcryptLegacyType disagrees with stored encryption mode")
	}
	return int32(value), nil
}

// ReadBcryptLegacy looks up the stored encryption mode and reconciles it with the explicit setting.
func ReadBcryptLegacy(d DB, explicit string) (int32, error) {
	r, err := d.StoreQuery("SELECT `value` FROM `server_config` WHERE `config` = ?", "encryption")
	if err != nil {
		return UnknownBcryptLegacy, err
	}
	if r == nil {
		return ResolveBcryptLegacy(explicit, "", false)
	}
	defer r.Close()
	return ResolveBcryptLegacy(explicit, string(r.Blob("value")), true)
}

// BcryptPasswordColumnQuery selects password column metadata as declared_type using the active engine's catalog.
func BcryptPasswordColumnQuery(engine Engine) string {
	if engine == EngineSQLite {
		return "SELECT type AS declared_type FROM pragma_table_info('accounts') WHERE name = 'password' COLLATE NOCASE"
	}
	return "SELECT CASE WHEN data_type IN ('char', 'varchar', 'varbinary', 'tinytext', 'text', 'mediumtext', 'longtext', 'tinyblob', 'blob', 'mediumblob', 'longblob') " +
		"AND character_maximum_length >= 60 OR data_type = 'binary' AND character_maximum_length = 60 THEN 'TEXT' ELSE '' END AS declared_type " +
		"FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'accounts' AND column_name = 'password'"
}

// BcryptPasswordColumnFits reports whether a declared text or blob type can hold a complete hash.
func BcryptPasswordColumnFits(declared string) bool {
	name, width, limited := strings.Cut(strings.ToUpper(declared), "(")
	name = strings.TrimSpace(name)
	if limited {
		width, suffix, ok := strings.Cut(width, ")")
		n, err := strconv.Atoi(strings.TrimSpace(width))
		if !ok || strings.TrimSpace(suffix) != "" || err != nil || n < tools.BcryptHashSize {
			return false
		}
	}
	return strings.Contains(name, "CHAR") || strings.Contains(name, "TEXT") ||
		strings.Contains(name, "CLOB") || strings.Contains(name, "BLOB")
}

// CheckBcryptPasswordColumn validates hash storage before bcrypt can write upgraded passwords.
func CheckBcryptPasswordColumn(d DB) error {
	r, err := d.StoreQuery(BcryptPasswordColumnQuery(d.Engine()))
	if err != nil {
		return err
	}
	if r == nil {
		return ErrBcryptPasswordColumn
	}
	defer r.Close()
	if !BcryptPasswordColumnFits(r.String("declared_type")) {
		return ErrBcryptPasswordColumn
	}
	return nil
}

func (m *Manager) checkBcryptEncryption() error {
	if m.db.TableExists("server_config") {
		if _, err := ReadBcryptLegacy(m.db, m.cfg.BcryptLegacyType); err != nil {
			return err
		}
	} else if _, err := ResolveBcryptLegacy(m.cfg.BcryptLegacyType, "", false); err != nil {
		return err
	}
	return CheckBcryptPasswordColumn(m.db)
}
