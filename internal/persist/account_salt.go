// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

// CheckPassword verifies the credential with the account's salt and selected legacy encryption mode.
func (a Account) CheckPassword(password string, typ enums.Encryption) bool {
	return a.Number != 0 && tools.EncryptTest(a.Salt+password, a.Password, typ)
}

// CharacterPasswordChecker allows character authentication to verify ownership and account salts through the same store.
type CharacterPasswordChecker interface {
	CheckCharacterPassword(accountID uint32, character, password string, typ enums.Encryption) bool
}

type passwordReader interface {
	GetPassword(accountID uint32, character string) (password string, ok bool)
}

// CheckCharacterPassword uses salted authentication when the store supports it.
// Other stores retain the legacy GetPassword comparison.
func CheckCharacterPassword(s passwordReader, accountID uint32, character, password string, typ enums.Encryption) bool {
	if checker, ok := s.(CharacterPasswordChecker); ok {
		return checker.CheckCharacterPassword(accountID, character, password, typ)
	}
	hash, ok := s.GetPassword(accountID, character)
	return ok && tools.EncryptTest(password, hash, typ)
}

// CheckCharacterPassword also verifies character ownership.
func (s *store) CheckCharacterPassword(accountID uint32, character, password string, typ enums.Encryption) bool {
	hash, salt, ok := s.getPassword(accountID, character)
	return ok && (Account{Number: accountID, Password: hash, Salt: salt}).CheckPassword(password, typ)
}

func accountSalt(existing string, generate bool) (string, error) {
	if existing != "" || !generate {
		return existing, nil
	}
	return db.NewAccountSalt()
}

func (s *store) setSaltedPassword(id uint32, password string) bool {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()

	query := "SELECT `salt` FROM `accounts` WHERE `id` = ?"
	if tx.Engine() == db.EngineMySQL {
		query += " FOR UPDATE"
	}
	r, err := tx.StoreQuery(query, id)
	if err != nil || r == nil {
		return err == nil
	}
	existing := r.String("salt")
	r.Close()
	typ := s.encryption()
	salt, err := accountSalt(existing, s.cfg.GenerateAccountSalt)
	if err != nil {
		s.log.Error("account salt: " + err.Error())
		return false
	}
	hash := managerSQLText(tx.Engine(), tools.Encrypt(salt+password, typ, false))
	_, err = tx.Exec("UPDATE `accounts` SET `password` = ?, `salt` = ? WHERE `id` = ?"+tx.UpdateLimiter(), hash, salt, id)
	return err == nil && tx.Commit() == nil
}

// CheckAccountPassword selects the configured credential verifier for the account list login.
func CheckAccountPassword(s passwordReader, account Account, password string, cfg *config.Config) bool {
	if auth := cfg.AuthModern(); auth.Bcrypt {
		return checkModernPassword(s, account.Number, "", password, auth)
	}
	return account.CheckPassword(password, enums.Encryption(cfg.Number(config.Encryption)))
}

// CheckWorldPassword selects the configured verifier for entry into the game world as the named character.
func CheckWorldPassword(s passwordReader, accountID uint32, character, password string, cfg *config.Config) bool {
	if auth := cfg.AuthModern(); auth.Bcrypt {
		return character != "" && checkModernPassword(s, accountID, character, password, auth)
	}
	return CheckCharacterPassword(s, accountID, character, password, enums.Encryption(cfg.Number(config.Encryption)))
}

// WorldCharacterAuthenticator binds game credentials to one canonical admission identity.
type WorldCharacterAuthenticator interface {
	AuthenticateWorldCharacter(ctx context.Context, accountID uint32, name, password string, source tools.NameSource, cfg *config.Config) (AdmissionRequest, bool, error)
}

// The production store must keep this method. Without it, login skips the identity and reports no error.
var _ WorldCharacterAuthenticator = (*store)(nil)

// AuthenticateWorldCharacter verifies the account credential after selecting a single active character.
func (s *store) AuthenticateWorldCharacter(ctx context.Context, accountID uint32, name, password string, source tools.NameSource, cfg *config.Config) (AdmissionRequest, bool, error) {
	if accountID == AnyAccount {
		return AdmissionRequest{}, false, nil
	}
	owner := accountID
	if name == accountManagerName {
		owner = AnyAccount
	}
	req, status, err := s.ResolveAdmissionName(ctx, owner, name, source)
	if err != nil || status != tools.NameFound {
		return AdmissionRequest{}, false, err
	}
	var valid bool
	if auth := cfg.AuthModern(); auth.Bcrypt {
		valid = s.checkModernPassword(accountID, "", password, auth)
	} else {
		valid = s.CheckCharacterPassword(accountID, "", password, enums.Encryption(cfg.Number(config.Encryption)))
	}
	if err := ctx.Err(); err != nil || !valid {
		return AdmissionRequest{}, false, err
	}
	return req, true, nil
}

func checkModernPassword(s passwordReader, accountID uint32, character, password string, auth config.AuthModern) bool {
	checker, ok := s.(interface {
		checkModernPassword(uint32, string, string, config.AuthModern) bool
	})
	return ok && accountID != 0 && checker.checkModernPassword(accountID, character, password, auth)
}

func (s *store) checkModernPassword(id uint32, character, password string, auth config.AuthModern) bool {
	if !s.schema.salt.known {
		return false
	}
	if character != "" {
		if _, _, owned := s.getPassword(id, character); !owned {
			return false
		}
	}

	columns := "`password`, `password` IS NULL AS password_null"
	if s.schema.salt.present {
		columns += ", `salt`, `salt` IS NULL AS salt_null"
	}
	var replacement string
	const maxUpgradeAttempts = 3
	for attempt := 0; ; attempt++ {
		r, err := s.db.StoreQuery("SELECT "+columns+" FROM `accounts` WHERE `id` = ?", id)
		if err != nil || r == nil {
			return false
		}
		old := authBytes(r, "password", "password_null")
		var salt []byte
		if s.schema.salt.present {
			salt = authBytes(r, "salt", "salt_null")
		}
		r.Close()

		if strings.HasPrefix(string(old), "$2") {
			return tools.CheckBcrypt(password, string(old))
		}
		mode, err := db.ReadBcryptLegacy(s.db, auth.LegacyType)
		if err != nil || mode == db.UnknownBcryptLegacy ||
			!tools.EncryptTest(cstr(string(salt))+password, cstr(string(old)), enums.Encryption(mode)) {
			return false
		}
		if !auth.UpgradeOnLogin || attempt == maxUpgradeAttempts || !tools.BcryptPasswordValid(password) {
			return true
		}
		if replacement == "" {
			replacement, err = s.bcryptPasswordHash(password)
			if err != nil {
				return false
			}
		}
		changed, err := s.upgradePassword(id, old, salt, replacement)
		if err != nil || changed {
			return err == nil
		}
	}
}

func authBytes(r db.Result, col, nullCol string) []byte {
	value := r.Blob(col)
	if value == nil && r.Int(nullCol) == 0 {
		return []byte{}
	}
	return value
}

func (s *store) upgradePassword(id uint32, old, salt []byte, replacement string) (bool, error) {
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	comparison := " AS BLOB) IS ?"
	if tx.Engine() == db.EngineMySQL {
		comparison = " AS BINARY) <=> CAST(? AS BINARY)"
	}
	query := "UPDATE `accounts` SET `password` = ? WHERE `id` = ? AND CAST(`password`" + comparison
	args := []any{replacement, id, old}
	if s.schema.salt.present {
		query += " AND CAST(`salt`" + comparison
		args = append(args, salt)
	}
	result, err := tx.Exec(query, args...)
	if err != nil || result.RowsAffected() == 0 {
		return false, err
	}
	return true, tx.Commit()
}

func (s *store) bcryptPasswordHash(password string) (string, error) {
	if err := db.CheckBcryptPasswordColumn(s.db); err != nil {
		return "", err
	}
	return tools.HashBcrypt(password)
}
