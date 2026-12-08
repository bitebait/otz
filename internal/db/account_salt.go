// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// NewAccountSalt returns random ASCII that fits in VARCHAR(32).
func NewAccountSalt() (string, error) {
	var raw [16]byte
	_, err := rand.Read(raw[:])
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// convertSaltedPasswords hashes passwords and recovery keys independently.
// It commits the credentials and the encryption marker together.
func (m *Manager) convertSaltedPasswords(to int32, managerOnly bool) bool {
	tx, err := m.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()

	query := "SELECT `id`, `password`, `key`, `salt` FROM `accounts`"
	if managerOnly {
		query += " WHERE `id` = 1 AND `password` = '1'"
	}
	if tx.Engine() == EngineMySQL {
		query += " FOR UPDATE"
	}
	r, err := tx.StoreQuery(query)
	if err != nil {
		return false
	}
	if r != nil {
		defer r.Close()
		need := len(hashHex(to, ""))
		for {
			salt := r.String("salt")
			password := r.String("password")
			// A row already stored as the destination digest must stay as-is.
			// Hashing it again would change a credential the site wrote while
			// the encryption marker was still plain.
			passDone := alreadyDigest(password, need)
			if !passDone {
				if !managerOnly {
					password = strings.TrimPrefix(password, salt)
				}
				if salt == "" && m.cfg.GenerateAccountSalt {
					salt, err = NewAccountSalt()
					if err != nil {
						m.log.Error("account salt: " + err.Error())
						return false
					}
				}
				password = m.cfg.hash(to, salt+password)
			}
			if managerOnly {
				if passDone {
					if !r.Next() {
						break
					}
					continue
				}
				_, err = tx.Exec("UPDATE `accounts` SET `password` = ?, `salt` = ? WHERE `id` = ?", password, salt, r.Int("id"))
			} else {
				key := r.String("key")
				if !alreadyDigest(key, need) {
					key = m.cfg.hash(to, key)
				}
				_, err = tx.Exec("UPDATE `accounts` SET `password` = ?, `salt` = ?, `key` = ? WHERE `id` = ?", password, salt, key, r.Int("id"))
			}
			if err != nil {
				return false
			}
			if !r.Next() {
				break
			}
		}
	}
	return registerInt(tx, "encryption", to) == nil && tx.Commit() == nil
}
