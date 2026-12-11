// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
)

// Encryption_t values used by config.lua.
const (
	EncryptionPlain  int32 = 0
	EncryptionMD5    int32 = 1
	EncryptionSHA1   int32 = 2
	EncryptionSHA256 int32 = 3
	EncryptionSHA512 int32 = 4
)

// ManagerConfig supplies the schema name, password policy, and guild management settings used during database setup.
type ManagerConfig struct {
	SQLDB                 string // MySQL schema name in information_schema.
	Encryption            int32
	Bcrypt                bool
	BcryptLegacyType      string
	AccountManager        bool
	GenerateAccountSalt   bool // generateAccountSalt applies to schemas with accounts.salt.
	IngameGuildManagement bool

	// Encrypt may be injected by boot. The fallback uses the same hashes.
	Encrypt func(str string, typ int32, upperCase bool) string
}

// Manager uses its caller's database handle.
type Manager struct {
	db  Source
	cfg ManagerConfig
	log *slog.Logger
}

// NewManager binds startup maintenance to an existing database source.
func NewManager(d Source, cfg ManagerConfig, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{db: d, cfg: cfg, log: log}
}

// ErrDatabaseEmpty reports an uninitialized database.
var ErrDatabaseEmpty error = databaseEmptyError{}

type databaseEmptyError struct{}

// Error tells the operator which schema to import before starting the server.
func (databaseEmptyError) Error() string {
	return "The database you have specified in config.lua is empty, please import schemas/<engine>.sql to the database."
}

// Startup validates the schema, applies migrations, and checks password storage before serving requests.
func (m *Manager) Startup(optimize bool) error {
	m.log.Info(">> Running Database Manager")
	if !m.IsDatabaseSetup() {
		return ErrDatabaseEmpty
	}
	if m.cfg.Bcrypt {
		if err := m.CheckEncryption(); err != nil {
			return err
		}
	}
	for {
		version, err := m.updateDatabase()
		if err != nil {
			return err
		}
		if version == 0 {
			break
		}
		m.log.Info(fmt.Sprintf("> Database has been updated to version: %d.", version))
		if version >= VersionDatabase {
			break
		}
	}
	if err := m.ensureStatementSchema(); err != nil {
		return err
	}
	if err := EnsureWorldSaveSchema(m.db); err != nil {
		return err
	}
	m.CheckTriggers()
	if !m.cfg.Bcrypt {
		if err := m.CheckEncryption(); err != nil {
			return err
		}
	}
	if optimize && !m.OptimizeTables() {
		m.log.Info("> No tables were optimized.")
	}
	return nil
}

// OptimizeTables runs SQLite vacuum or optimizes MySQL tables with reclaimable space.
func (m *Manager) OptimizeTables() bool {
	switch m.db.Engine() {
	case EngineMySQL:
		r := m.store("SELECT `TABLE_NAME` FROM `information_schema`.`tables` WHERE `TABLE_SCHEMA` = " + m.db.EscapeString(m.cfg.SQLDB) + " AND `DATA_FREE` > 0;")
		if r == nil {
			break
		}
		forEachRow(r, func(r Result) {
			name := r.String("TABLE_NAME")
			if m.db.Query("OPTIMIZE TABLE "+quoteIdentifier(name)+";") == nil {
				m.log.Info("> Optimizing table: " + name + "... [success]")
			} else {
				m.log.Info("> Optimizing table: " + name + "... [failure]")
			}
		})
		return true
	case EngineSQLite:
		if m.db.Query("VACUUM;") != nil {
			break
		}
		m.log.Info("> Optimized database.")
		return true
	}
	return false
}

func (m *Manager) exists(q string) bool {
	r := m.store(q)
	if r == nil {
		return false
	}
	r.Close()
	return true
}

// TriggerExists checks the configured schema's catalog for a trigger.
func (m *Manager) TriggerExists(trigger string) bool {
	switch m.db.Engine() {
	case EngineSQLite:
		return m.exists("SELECT `name` FROM `sqlite_master` WHERE `type` = 'trigger' AND `name` = " + m.db.EscapeString(trigger) + ";")
	case EngineMySQL:
		return m.exists("SELECT `TRIGGER_NAME` FROM `information_schema`.`triggers` WHERE `TRIGGER_SCHEMA` = " + m.db.EscapeString(m.cfg.SQLDB) + " AND `TRIGGER_NAME` = " + m.db.EscapeString(trigger) + ";")
	}
	return false
}

// TableExists checks the configured schema's catalog for a table.
func (m *Manager) TableExists(table string) bool {
	switch m.db.Engine() {
	case EngineSQLite:
		return m.exists("SELECT `name` FROM `sqlite_master` WHERE `type` = 'table' AND `name` = " + m.db.EscapeString(table) + ";")
	case EngineMySQL:
		return m.exists("SELECT `TABLE_NAME` FROM `information_schema`.`tables` WHERE `TABLE_SCHEMA` = " + m.db.EscapeString(m.cfg.SQLDB) + " AND `TABLE_NAME` = " + m.db.EscapeString(table) + ";")
	}
	return false
}

// IsDatabaseSetup treats SQLite as preconfigured. MySQL needs at least one table.
func (m *Manager) IsDatabaseSetup() bool {
	switch m.db.Engine() {
	case EngineMySQL:
		return m.exists("SELECT `TABLE_NAME` FROM `information_schema`.`tables` WHERE `TABLE_SCHEMA` = " + m.db.EscapeString(m.cfg.SQLDB) + ";")
	case EngineSQLite:
		return true
	}
	return false
}

// GetDatabaseVersion returns zero without server_config and one without db_version.
func (m *Manager) GetDatabaseVersion() int32 {
	if !m.TableExists("server_config") {
		return 0
	}
	if v, ok := m.GetDatabaseConfigInt("db_version"); ok {
		return v
	}
	return 1
}

// GetDatabaseConfigString reads a server setting as stored and reports whether it was found.
func (m *Manager) GetDatabaseConfigString(config string) (string, bool) {
	value, found, _ := databaseConfigString(m.db, config)
	return value, found
}

func databaseConfigString(d DB, config string) (string, bool, error) {
	r, err := d.StoreQuery("SELECT `value` FROM `server_config` WHERE `config` = " + d.EscapeString(config) + ";")
	if err != nil || r == nil {
		return "", false, err
	}
	defer r.Close()
	return r.String("value"), true, nil
}

// GetDatabaseConfigInt parses the decimal prefix as atoi does.
func (m *Manager) GetDatabaseConfigInt(config string) (int32, bool) {
	s, ok := m.GetDatabaseConfigString(config)
	if !ok {
		return 0, false
	}
	return int32(atoll(s)), true
}

// RegisterDatabaseConfigInt stores the number as text.
func (m *Manager) RegisterDatabaseConfigInt(config string, value int32) {
	_ = registerInt(m.db, config, value)
}

func registerInt(d DB, config string, value int32) error {
	return register(d, config, "'"+strconv.Itoa(int(value))+"'")
}

// RegisterDatabaseConfigString inserts or updates a server setting while escaping its text for the active engine.
func (m *Manager) RegisterDatabaseConfigString(config, value string) {
	_ = register(m.db, config, m.db.EscapeString(value))
}

func register(d DB, config, valueSQL string) error {
	_, found, err := databaseConfigString(d, config)
	if err != nil {
		return err
	}
	var q string
	if !found {
		q = "INSERT INTO `server_config` VALUES (" + d.EscapeString(config) + ", " + valueSQL + ");"
	} else {
		q = "UPDATE `server_config` SET `value` = " + valueSQL + " WHERE `config` = " + d.EscapeString(config) + ";"
	}
	return d.Query(q)
}

// hash uses the injected implementation or the equivalent standard-library hash.
func (c ManagerConfig) hash(enc int32, s string) string {
	if c.Encrypt != nil {
		return c.Encrypt(s, enc, false)
	}
	return hashHex(enc, s)
}

// hashHex uses lowercase hex. Plain and unknown modes return the input.
func hashHex(enc int32, s string) string {
	switch enc {
	case EncryptionMD5:
		h := md5.Sum([]byte(s))
		return hex.EncodeToString(h[:])
	case EncryptionSHA1:
		h := sha1.Sum([]byte(s))
		return hex.EncodeToString(h[:])
	case EncryptionSHA256:
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])
	case EncryptionSHA512:
		h := sha512.Sum512([]byte(s))
		return hex.EncodeToString(h[:])
	}
	return s
}

// encrypt uses the configured mode. Uppercase affects only plain text.
func (m *Manager) encrypt(s string, upper bool) string {
	if m.cfg.Encrypt != nil {
		return m.cfg.Encrypt(s, m.cfg.Encryption, upper)
	}
	if m.cfg.Encryption >= EncryptionMD5 && m.cfg.Encryption <= EncryptionSHA512 {
		out := hashHex(m.cfg.Encryption, s)
		if upper {
			return upperASCII(out)
		}
		return out
	}
	if upper {
		return upperASCII(s)
	}
	return s
}

func upperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

var encryptionNames = map[int32]string{EncryptionMD5: "MD5", EncryptionSHA1: "SHA1", EncryptionSHA256: "SHA256", EncryptionSHA512: "SHA512"}

// CheckEncryption converts credentials only when switching from plain text.
// The original accidentally stacked UPDATE statements. Write one per account
// and commit them with the encryption marker so a failure rolls everything back.
func (m *Manager) CheckEncryption() error {
	if m.cfg.Bcrypt {
		return m.checkBcryptEncryption()
	}
	newValue := m.cfg.Encryption
	stored, found, err := databaseConfigString(m.db, "encryption")
	if err != nil {
		return nil
	}
	if !found {
		_, hashed := encryptionNames[newValue]
		if hashed && m.cfg.AccountManager {
			typ, err := m.db.ColumnType("accounts", "salt")
			if err != nil {
				return nil
			}
			if typ != "" {
				m.convertSaltedPasswords(newValue, true)
			} else {
				m.initializeAccountManagerEncryption(newValue)
			}
			return nil
		}
		m.RegisterDatabaseConfigInt("encryption", newValue)
		return nil
	}
	value := int32(atoll(stored))
	if newValue == value {
		return nil
	}
	name, hashed := encryptionNames[newValue]
	switch {
	case !hashed:
		m.log.Warn("> WARNING: You cannot switch from hashed passwords to plain text, change back the passwordType in config.lua to the passwordType you were previously using.")
	case value != EncryptionPlain:
		m.log.Warn("> WARNING: You cannot change the encryption to " + name + ", change it back in config.lua.")
	default:
		if err := m.ensureRecoveryKeyWidth(newValue); err != nil {
			return err
		}
		if m.convertPasswords(newValue) {
			if newValue == EncryptionMD5 {
				m.log.Info("> Encryption updated to MD5.")
			} else {
				m.log.Info("> Encryption set to " + name + ".")
			}
		}
	}
	return nil
}

// The first boot records the mode and converts account 1's default password atomically.
func (m *Manager) initializeAccountManagerEncryption(to int32) {
	tx, err := m.db.NewScope().Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	if registerInt(tx, "encryption", to) != nil {
		return
	}
	if _, err := tx.Exec("UPDATE `accounts` SET `password` = ? WHERE `id` = 1 AND `password` = '1';", m.cfg.hash(to, "1")); err != nil {
		return
	}

	_ = tx.Commit()
}

// convertPasswords uses server-side MD5 and SHA1 on MySQL, as the original does.
func (m *Manager) convertPasswords(to int32) bool {
	typ, err := m.db.ColumnType("accounts", "salt")
	if err != nil {
		return false
	}
	if typ != "" {
		return m.convertSaltedPasswords(to, false)
	}
	tx, err := m.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	return convertPasswords(tx, m.cfg, to)
}

// alreadyDigest reports a value that already has the destination hex length.
func alreadyDigest(value string, n int) bool {
	if n <= 0 || len(value) != n {
		return false
	}
	for _, c := range value {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// ensureRecoveryKeyWidth widens a MySQL accounts.key that cannot store the digest.
// SQLite does not enforce VARCHAR length. A failed widen is returned before any hash.
func (m *Manager) ensureRecoveryKeyWidth(to int32) error {
	need := len(hashHex(to, ""))
	if need == 0 || m.db.Engine() != EngineMySQL {
		return nil
	}
	const query = "SELECT CHARACTER_MAXIMUM_LENGTH AS key_len FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'accounts' AND column_name = 'key'"
	column, err := m.db.StoreQuery(query)
	if err != nil {
		return err
	}
	if column == nil {
		return fmt.Errorf("missing accounts.key column")
	}
	width := column.Int("key_len")
	column.Close()
	if width >= int64(need) {
		return nil
	}
	if err := m.db.Query("ALTER TABLE `accounts` MODIFY `key` VARCHAR(128) NOT NULL DEFAULT '0'"); err != nil {
		return fmt.Errorf("accounts.key must hold at least %d characters for the legacy recovery key digest: %w", need, err)
	}
	return nil
}

func serverDigestUpdate(fn string, n int) string {
	keep := "CHAR_LENGTH(`%s`) = %d AND `%s` REGEXP '^[0-9a-fA-F]{%d}$'"
	return fmt.Sprintf("UPDATE `accounts` SET `password` = CASE WHEN "+keep+" THEN `password` ELSE %s(`password`) END, `key` = CASE WHEN "+keep+" THEN `key` ELSE %s(`key`) END;",
		"password", n, "password", n, fn, "key", n, "key", n, fn)
}

func convertPasswords(tx Tx, cfg ManagerConfig, to int32) bool {
	n := len(hashHex(to, ""))
	if fn := encryptionNames[to]; (to == EncryptionMD5 || to == EncryptionSHA1) && tx.Engine() == EngineMySQL {
		if tx.Query(serverDigestUpdate(fn, n)) != nil {
			return false
		}
	} else {
		type acc struct {
			id        int32
			pass, key string
		}
		var list []acc
		r, err := tx.StoreQuery("SELECT `id`, `password`, `key` FROM `accounts`;")
		if err != nil {
			return false
		}
		forEachRow(r, func(r Result) {
			list = append(list, acc{int32(r.Int("id")), r.String("password"), r.String("key")})
		})
		for _, a := range list {
			pass, key := a.pass, a.key
			if !alreadyDigest(pass, n) {
				pass = cfg.hash(to, pass)
			}
			if !alreadyDigest(key, n) {
				key = cfg.hash(to, key)
			}
			if _, err := tx.Exec("UPDATE `accounts` SET `password` = ?, `key` = ? WHERE `id` = ?;", pass, key, a.id); err != nil {
				return false
			}
		}
	}

	if registerInt(tx, "encryption", to) != nil {
		return false
	}
	return tx.Commit() == nil
}
