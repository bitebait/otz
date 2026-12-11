// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/db"
	"github.com/go-sql-driver/mysql"
)

type storageKeyKind uint8

const (
	storageNumeric storageKeyKind = iota + 1
	storageNativeText
	storageSupplementalText
)

type storageTable struct {
	name, owner        string
	kind               storageKeyKind
	charset, collation string
}

type storageSchema struct {
	base, text  storageTable
	ownerType   string
	coordinator *storageCoordinator
	err         error
	// legacyBase marks a non-InnoDB base table: numeric saves stay allowed, but its rows cannot
	// be rolled back together with the InnoDB auxiliary.
	legacyBase bool
}

// StorageLayout describes the two storages prepared for one database.
type StorageLayout struct {
	player, global storageSchema
}

// PlayerTextEnabled reports whether player storage can persist literal keys.
func (s StorageLayout) PlayerTextEnabled() bool { return s.player.textEnabled() }

// GlobalTextEnabled reports whether global storage can persist literal keys.
func (s StorageLayout) GlobalTextEnabled() bool { return s.global.textEnabled() }

func (s storageSchema) textEnabled() bool {
	return s.err == nil && (s.base.kind == storageNativeText || s.text.name != "")
}

// PrepareStorage prepares the storage layout after database migrations.
// A warning identifies each storage limited to numeric keys.
func PrepareStorage(d db.Source) (StorageLayout, []error, error) {
	d = db.SchemaDiagnostics(d)
	s := detectStorageLayout(d)
	if err := s.err(); err != nil {
		return StorageLayout{}, nil, err
	}
	warnings := s.prepare(d)
	if err := s.err(); err != nil {
		return StorageLayout{}, nil, err
	}
	warnings = append(warnings, s.attachCoordinator(d)...)
	return s, warnings, nil
}

// attachCoordinator records which owners may hold auxiliary text rows, so a save
// can prove an owner has none and skip the auxiliary table.
func (s *StorageLayout) attachCoordinator(d db.Source) []error {
	var warnings []error
	c := &storageCoordinator{guards: make(map[storageOwner]storageGuard)}
	for _, schema := range []*storageSchema{&s.player, &s.global} {
		p := c.presence(schema.owner(0))
		p.owners = make(map[int64]struct{})
		if schema.text.name != "" {
			q := "SELECT `" + schema.text.owner + "` AS owner, " + storageBinaryKey(d.Engine()) +
				" AS `key` FROM `" + schema.text.name + "`"
			r, err := d.StoreQuery(q)
			if err == nil {
				if r != nil {
					forEach(r, func(r db.Result) {
						if _, ok := readStorageKey(r, storageSupplementalText); ok {
							p.owners[r.Int("owner")] = struct{}{}
						}
					})
				}
				p.complete = true
			} else {
				warnings = append(warnings, fmt.Errorf("read %s presence: %w", schema.text.name, storageSchemaError(err)))
			}
		}
		schema.coordinator = c
	}
	return warnings
}

// attachLegacyCoordinator gives a layout detected at store creation the same
// presence knowledge as PrepareStorage when a base table is not InnoDB. That
// table cannot reconcile the auxiliary table in one transaction, so a save the
// store cannot prove numeric-only for the owner would be refused.
func (s *StorageLayout) attachLegacyCoordinator(d db.Source) {
	if s.err() == nil && (s.player.legacyBase || s.global.legacyBase) {
		s.attachCoordinator(d)
	}
}

func detectStorageLayout(d db.Source) StorageLayout {
	return StorageLayout{player: detectStorageSchema(d, true), global: detectStorageSchema(d, false)}
}

func (s StorageLayout) err() error { return errors.Join(s.player.err, s.global.err) }

func (s *StorageLayout) prepare(d db.Source) []error {
	allowNumericOnly := s.err() == nil
	var warnings []error
	for _, schema := range []*storageSchema{&s.player, &s.global} {
		if schema.err != nil || schema.base.kind != storageNumeric {
			continue
		}
		text := storageTable{name: "otz_" + schema.base.name + "_text", owner: schema.base.owner, kind: storageSupplementalText}
		warning, err := prepareTextStorage(d, text, schema.ownerType, allowNumericOnly)
		schema.err = err
		if warning != nil {
			warnings = append(warnings, warning)
		} else if err == nil {
			schema.text = text
		}
	}
	return warnings
}

func detectStorageSchema(d db.Source, player bool) storageSchema {
	base := storageTable{name: "global_storage", owner: "world_id"}
	if player {
		base = storageTable{name: "player_storage", owner: "player_id"}
	}
	s := storageSchema{base: base}
	keyType, err := storageColumnType(d, base.name, "key")
	if err != nil {
		s.err = fmt.Errorf("read %s key type: %w", base.name, err)
		return s
	}
	ownerType, err := storageColumnType(d, base.name, base.owner)
	if err != nil {
		s.err = fmt.Errorf("read %s owner type: %w", base.name, err)
		return s
	}
	s.ownerType = integerType(ownerType)
	if s.ownerType == "" {
		s.err = fmt.Errorf("unsupported %s owner type %q", base.name, ownerType)
		return s
	}
	valueType, err := storageColumnType(d, base.name, "value")
	if err != nil {
		s.err = fmt.Errorf("read %s value type: %w", base.name, err)
		return s
	}
	if !nativeStorageType(d.Engine(), valueType) {
		s.err = fmt.Errorf("unsupported %s value type %q", base.name, valueType)
		return s
	}
	if d.Engine() == db.EngineMySQL {
		engines, err := tableEngines(d, []string{base.name})
		if err != nil {
			s.err = fmt.Errorf("verify %s engine: %w", base.name, storageSchemaError(err))
			return s
		}
		s.legacyBase = !strings.EqualFold(engines[base.name], "InnoDB")
	}
	if nativeStorageType(d.Engine(), keyType) {
		s.base.kind = storageNativeText
		if d.Engine() == db.EngineMySQL {
			s.base.charset, s.base.collation, s.err = storageKeyCollation(d, base.name)
		}
		return s
	}
	if integerType(keyType) == "" {
		s.err = fmt.Errorf("unsupported %s key type %q", base.name, keyType)
		return s
	}
	s.base.kind = storageNumeric
	return s
}

func nativeStorageType(engine db.Engine, typ string) bool {
	if engine == db.EngineSQLite {
		return !strings.Contains(typ, "INT") && (strings.Contains(typ, "CHAR") || strings.Contains(typ, "TEXT"))
	}
	name, _, _ := strings.Cut(typ, "(")
	switch name {
	case "CHAR", "VARCHAR", "TINYTEXT", "TEXT", "MEDIUMTEXT", "LONGTEXT":
		return true
	}
	return false
}

func storageColumnType(d db.Source, table, column string) (string, error) {
	if d.Engine() != db.EngineMySQL {
		typ, err := d.ColumnType(table, column)
		return strings.ToUpper(strings.TrimSpace(typ)), storageSchemaError(err)
	}
	r, err := d.StoreQuery("SELECT column_type AS column_type FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?", table, column)
	if err != nil || r == nil {
		return "", storageSchemaError(err)
	}
	defer r.Close()
	return strings.ToUpper(r.String("column_type")), nil
}

func storageKeyCollation(d db.Source, table string) (charset, collation string, err error) {
	r, err := d.StoreQuery("SELECT character_set_name AS character_set_name, collation_name AS collation_name "+
		"FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = 'key'", table)
	if err != nil {
		return "", "", fmt.Errorf("read %s key collation: %w", table, storageSchemaError(err))
	}
	if r != nil {
		charset, collation = r.String("character_set_name"), r.String("collation_name")
		r.Close()
	}
	for _, name := range []string{charset, collation} {
		if name == "" || strings.IndexFunc(name, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_')
		}) >= 0 {
			return "", "", fmt.Errorf("invalid %s key collation", table)
		}
	}
	return charset, collation, nil
}

func integerType(typ string) string {
	fields := strings.Fields(typ)
	if len(fields) == 0 {
		return ""
	}
	base := fields[0]
	var unsigned, zerofill bool
	for _, field := range fields[1:] {
		switch {
		case field == "UNSIGNED" && !unsigned && !zerofill:
			unsigned = true
		case field == "ZEROFILL" && !zerofill:
			zerofill = true
		default:
			return ""
		}
	}
	if name, width, ok := strings.Cut(base, "("); ok {
		_, err := strconv.ParseUint(strings.TrimSuffix(width, ")"), 10, 8)
		if err != nil || !strings.HasSuffix(width, ")") {
			return ""
		}
		base = name
	}
	switch base {
	case "TINYINT", "SMALLINT", "MEDIUMINT", "INT", "INTEGER", "BIGINT":
		if unsigned || zerofill {
			return base + " UNSIGNED"
		}
		return base
	default:
		return ""
	}
}

func prepareTextStorage(d db.Source, text storageTable, ownerType string, allowNumericOnly bool) (warning, err error) {
	mysqlEngine := d.Engine() == db.EngineMySQL
	player := text.owner == "player_id"
	keyType, engine, foreignKey := "BLOB", "", ""
	if mysqlEngine {
		keyType, engine = "VARBINARY(128)", " ENGINE=InnoDB"
	}
	if player {
		foreignKey = ", FOREIGN KEY (`player_id`) REFERENCES `players` (`id`) ON DELETE CASCADE"
	}
	owner := "`" + text.owner + "`"
	catalog := "SELECT type FROM sqlite_master WHERE name = ? AND type IN ('table', 'view')"
	if mysqlEngine {
		catalog = "SELECT table_type FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?"
	}
	r, err := d.StoreQuery(catalog, text.name)
	if err != nil {
		return nil, fmt.Errorf("inspect %s catalog: %w", text.name, storageSchemaError(err))
	}
	var createDenied error
	if r != nil {
		r.Close()
	} else {
		ddl := "CREATE TABLE IF NOT EXISTS `" + text.name + "` (" + owner + " " + ownerType +
			" NOT NULL, `key` " + keyType + " NOT NULL, `value` VARCHAR(255) NOT NULL DEFAULT '0', PRIMARY KEY (" +
			owner + ", `key`)" + foreignKey + ")" + engine
		if err := d.Query(ddl); err != nil {
			create := fmt.Errorf("create %s: %w", text.name, storageSchemaError(err))
			var driverErr *mysql.MySQLError
			// The CREATE can also be denied for REFERENCES on the parent table.
			if !mysqlEngine || !errors.As(err, &driverErr) || driverErr.Number != 1142 || !strings.HasPrefix(driverErr.Message, "CREATE command denied ") {
				return nil, create
			}
			createDenied = create
		}
	}
	if mysqlEngine {
		r, err := d.StoreQuery("SELECT 1 FROM `" + text.name + "` WHERE 1=0")
		if r != nil {
			r.Close()
		}
		if err != nil {
			var driverErr *mysql.MySQLError
			if allowNumericOnly && createDenied != nil && errors.As(err, &driverErr) && driverErr.Number == 1146 {
				return fmt.Errorf("%w; using numeric storage keys", createDenied), nil
			}
			return nil, fmt.Errorf("probe %s: %w", text.name, storageSchemaError(err))
		}
	}
	if err := verifyTextStorage(d, text, ownerType, keyType); err != nil {
		return nil, fmt.Errorf("verify %s: %w", text.name, storageSchemaError(err))
	}
	if d.Engine() == db.EngineSQLite && player {
		return nil, preparePlayerStorageTriggers(d)
	}
	return nil, nil
}

type storagePermissionError struct{ cause *mysql.MySQLError }

// Error reports the access failure without exposing connection details.
func (e storagePermissionError) Error() string {
	return fmt.Sprintf("MySQL access denied (error %d)", e.cause.Number)
}

// Unwrap preserves the driver's error for classification.
func (e storagePermissionError) Unwrap() error { return e.cause }

func storageSchemaError(err error) error {
	var cause *mysql.MySQLError
	if errors.As(err, &cause) {
		switch cause.Number {
		case 1044, 1045, 1142, 1143, 1227, 1370:
			return storagePermissionError{cause}
		}
	}
	return err
}

func verifyTextStorage(d db.DB, table storageTable, ownerType, keyType string) error {
	q := "SELECT name, type, `notnull` AS required FROM pragma_table_info(?)"
	index := "SELECT seqno + 1 AS position, CASE WHEN info.coll = 'BINARY' THEN info.name END AS name FROM pragma_index_list(?) AS idx " +
		"JOIN pragma_index_xinfo(idx.name) AS info WHERE idx.origin = 'pk' AND info.`key` = 1"
	if d.Engine() == db.EngineMySQL {
		q = "SELECT column_name AS name, column_type AS type, is_nullable = 'NO' AS required " +
			"FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ?"
		index = "SELECT seq_in_index AS position, CASE WHEN sub_part IS NULL THEN column_name END AS name FROM information_schema.statistics " +
			"WHERE table_schema = DATABASE() AND table_name = ? AND index_name = 'PRIMARY'"
	}
	columns := map[string]string{table.owner: ownerType, "key": keyType, "value": "VARCHAR(255)"}
	r, err := d.StoreQuery(q, table.name)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("missing storage columns")
	}
	count := 0
	forEach(r, func(r db.Result) {
		count++
		name, typ := r.String("name"), strings.ToUpper(r.String("type"))
		if name == table.owner {
			typ = integerType(typ)
		}
		if want, ok := columns[name]; ok && want == typ && r.Int("required") == 1 {
			delete(columns, name)
		}
	})
	if count != 3 || len(columns) != 0 {
		return fmt.Errorf("unexpected storage columns")
	}
	r, err = d.StoreQuery(index, table.name)
	if err != nil {
		return err
	}
	primary := map[int64]string{}
	if r != nil {
		forEach(r, func(r db.Result) { primary[r.Int("position")] = r.String("name") })
	}
	if len(primary) != 2 || primary[1] != table.owner || primary[2] != "key" {
		return fmt.Errorf("unexpected storage primary key")
	}
	if d.Engine() != db.EngineMySQL {
		return nil
	}
	if err := requireInnoDB(d, []string{table.name}); err != nil {
		return err
	}
	if table.owner == "player_id" {
		return verifyPlayerStorageCascade(d, table.name)
	}
	return nil
}

func verifyPlayerStorageCascade(d db.DB, table string) error {
	const query = "SELECT 1 FROM information_schema.key_column_usage AS k " +
		"JOIN information_schema.referential_constraints AS fk ON fk.constraint_schema = k.constraint_schema " +
		"AND fk.constraint_name = k.constraint_name AND fk.table_name = k.table_name " +
		"WHERE k.table_schema = DATABASE() AND k.table_name = ? AND k.column_name = 'player_id' " +
		"AND k.referenced_table_schema = DATABASE() AND k.referenced_table_name = 'players' " +
		"AND k.referenced_column_name = 'id' AND fk.delete_rule = 'CASCADE'"
	r, err := d.StoreQuery(query, table)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("missing player storage delete cascade")
	}
	r.Close()
	return nil
}

func preparePlayerStorageTriggers(d db.Source) error {
	// Legacy SQLite installations rely on triggers with foreign_keys disabled.
	for _, event := range []string{"INSERT", "UPDATE"} {
		q := "CREATE TRIGGER IF NOT EXISTS `otz_player_storage_owner_" + strings.ToLower(event) + "` BEFORE " + event +
			" ON `otz_player_storage_text` FOR EACH ROW WHEN NOT EXISTS (SELECT 1 FROM `players` WHERE `id` = NEW.`player_id`) " +
			"BEGIN SELECT RAISE(ABORT, 'Player storage owner does not exist'); END"
		if err := d.Query(q); err != nil {
			return fmt.Errorf("create player storage owner trigger: %w", err)
		}
	}
	if err := d.Query("CREATE TRIGGER IF NOT EXISTS `otz_player_storage_delete` AFTER DELETE ON `players` FOR EACH ROW " +
		"BEGIN DELETE FROM `otz_player_storage_text` WHERE `player_id` = OLD.`id`; END"); err != nil {
		return fmt.Errorf("create player storage cleanup trigger: %w", err)
	}
	return nil
}
