// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/bitebait/otz/internal/db"
)

func (s storageSchema) check() error {
	if s.err != nil {
		return s.err
	}
	if s.base.kind == 0 {
		return errors.New("unknown storage key type")
	}
	return nil
}

func (s storageSchema) checkSnapshot(snapshot []StorageEntry) error {
	if err := s.check(); err != nil {
		return err
	}
	seen := make(map[StorageKey]struct{}, len(snapshot))
	for _, entry := range snapshot {
		if !s.textEnabled() {
			if _, numeric := entry.Key.Uint32(); !numeric {
				return fmt.Errorf("%s accepts only numeric storage keys", s.base.name)
			}
		}
		if !entry.Key.Valid() {
			return errors.New("invalid storage key")
		}
		if _, exists := seen[entry.Key]; exists {
			return errors.New("duplicate storage key")
		}
		seen[entry.Key] = struct{}{}
	}
	return nil
}

func (s storageSchema) load(d db.DB, owner int64) (map[StorageKey]string, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	if s.base.kind == storageNumeric {
		empty, epoch := s.coordinator.absence(s.owner(owner))
		if session, ok := d.(db.Session); ok && session.InTransaction() {
			empty = false
		}
		if s.text.name == "" || empty {
			r, err := s.base.loadNumeric(d, owner)
			if err != nil || s.text.name == "" {
				return readStorageRows(r, storageNumeric), err
			}
			// A writer can publish possible text between the absence check and the query.
			if emptyNow, current := s.coordinator.absence(s.owner(owner)); emptyNow && current == epoch {
				return readStorageRows(r, storageNumeric), nil
			}
			if r != nil {
				r.Close()
			}
		}
	}
	q := s.base.selectRows(d.Engine())
	args := []any{owner}
	if s.text.name != "" {
		// Read both physical tables in one statement so a load sees one snapshot.
		q += " UNION ALL " + s.text.selectRows(d.Engine())
		args = append(args, owner)
	}
	r, err := d.StoreQuery(q, args...)
	if err != nil {
		return nil, err
	}
	return readStorageRows(r, 0), nil
}

func (table storageTable) loadNumeric(d db.DB, owner int64) (db.Result, error) {
	if table.owner == "player_id" && d.Engine() == db.EngineMySQL {
		return d.StoreQuery("SELECT `key`, `value` FROM `player_storage` WHERE `player_id` = ?", db.TextProtocolInt64(owner))
	}
	return d.StoreQuery("SELECT `key`, `value` FROM "+table.byOwner(), owner)
}

func readStorageRows(r db.Result, kind storageKeyKind) map[StorageKey]string {
	if r == nil {
		return nil
	}
	var values map[StorageKey]string
	forEach(r, func(r db.Result) {
		rowKind := kind
		if rowKind == 0 {
			rowKind = storageKeyKind(r.Int("kind"))
		}
		if key, ok := readStorageKey(r, rowKind); ok {
			if values == nil {
				values = make(map[StorageKey]string)
			}
			values[key] = r.String("value")
		}
	})
	return values
}

func (table storageTable) byOwner() string {
	return "`" + table.name + "` WHERE `" + table.owner + "` = ?"
}

func (table storageTable) selectRows(engine db.Engine) string {
	key := "`key`"
	if table.kind != storageNumeric {
		key = storageBinaryKey(engine)
	}
	return "SELECT " + key + " AS `key`, `value`, " + strconv.Itoa(int(table.kind)) + " AS kind FROM " + table.byOwner()
}

func storageBinaryKey(engine db.Engine) string {
	if engine == db.EngineMySQL {
		return "CAST(`key` AS BINARY)"
	}
	return "CAST(`key` AS BLOB)"
}

func readStorageKey(r db.Result, kind storageKeyKind) (StorageKey, bool) {
	if kind == storageNumeric {
		return NumericStorageKey(uint32(r.Int("key"))), true
	}
	key := StorageKey(r.Blob("key"))
	_, numeric := key.Uint32()
	return key, key.Valid() && (kind != storageSupplementalText || !numeric)
}

func (s storageSchema) owner(id int64) storageOwner {
	return storageOwner{player: s.base.owner == "player_id", id: id}
}

func (s storageSchema) reconcileAuxiliary(owner int64, entries []StorageEntry) bool {
	if s.text.name == "" {
		return false
	}
	if empty, _ := s.coordinator.absence(s.owner(owner)); !empty {
		return true
	}
	for _, entry := range entries {
		if _, numeric := entry.Key.Uint32(); !numeric {
			return true
		}
	}
	return false
}

func (s storageSchema) save(tx db.Tx, owner int64, snapshot []StorageEntry, changes *storageChanges) error {
	entries := slices.Clone(snapshot)
	sortStorageEntries(entries)
	return s.saveSorted(tx, owner, entries, changes)
}

// saveSorted may normalize values in the caller-owned entries.
func (s storageSchema) saveSorted(tx db.Tx, owner int64, entries []StorageEntry, changes *storageChanges) error {
	if s.base.owner == "world_id" {
		for i := range entries {
			entries[i].Value = globalStorageValue(tx.Engine(), entries[i].Value)
		}
	}
	if s.base.kind == storageNativeText {
		return s.base.saveText(tx, owner, entries)
	}
	firstText := 0
	for _, entry := range entries {
		if _, ok := entry.Key.Uint32(); !ok {
			break
		}
		firstText++
	}
	literals := entries[firstText:]
	reconcile := s.reconcileAuxiliary(owner, literals)
	if reconcile && s.legacyBase {
		return fmt.Errorf("storage table %s must be InnoDB to save with %s", s.base.name, s.text.name)
	}
	if err := s.base.saveNumeric(tx, owner, entries[:firstText]); err != nil {
		return err
	}
	if !reconcile {
		return nil
	}
	changes.start(s.coordinator, s.owner(owner), len(literals) != 0)
	return s.text.saveText(tx, owner, literals)
}

func beginStorageSave(scope db.Scope, reconcile bool) (db.Tx, error) {
	if reconcile {
		return db.BeginReadCommitted(scope)
	}
	return scope.Begin()
}

func finishStorageSave(tx db.Tx, c *storageCoordinator, changes storageChanges, writeErr error) bool {
	if writeErr != nil {
		outcome := WorldSaveRolledBack
		if tx.Rollback() != nil {
			outcome = WorldSaveIndeterminate
		}
		changes.finish(c, outcome)
		return false
	}
	if tx.Commit() != nil {
		_ = tx.Rollback()
		changes.finish(c, WorldSaveIndeterminate)
		return false
	}
	changes.finish(c, WorldSaveCommitted)
	return true
}

func globalStorageValue(engine db.Engine, value string) string {
	if engine == db.EngineSQLite {
		return cstr(value)
	}
	if len(value) > 0 && value[0] == 0 {
		return ""
	}
	return value
}

func (table storageTable) saveNumeric(tx db.Tx, owner int64, entries []StorageEntry) error {
	var del, prefix string
	global := table.owner == "world_id"
	if global {
		del = "DELETE FROM `global_storage` WHERE `world_id` = ?;"
		prefix = "INSERT INTO `global_storage` (`key`, `world_id`, `value`) VALUES "
	} else {
		del = "DELETE FROM `player_storage` WHERE `player_id` = ?"
		prefix = "INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES "
	}
	if _, err := tx.Exec(del, owner); err != nil {
		return fmt.Errorf("clear %s: %w", table.name, err)
	}
	insert := newInserter(tx, prefix)
	for _, entry := range entries {
		n, _ := entry.Key.Uint32()
		first, second := owner, int64(n)
		if global {
			first, second = second, first
		}
		if err := insert.addRow(first, second, entry.Value); err != nil {
			return fmt.Errorf("insert %s: %w", table.name, err)
		}
	}
	if err := insert.flushRows(); err != nil {
		return fmt.Errorf("flush %s: %w", table.name, err)
	}
	return nil
}

func (table storageTable) saveText(tx db.Tx, owner int64, entries []StorageEntry) error {
	engine := tx.Engine()
	selectRows := table.selectRows(engine)
	if engine == db.EngineMySQL && table.kind == storageNativeText {
		selectRows += " FOR UPDATE"
	}
	r, err := tx.StoreQuery(selectRows, owner)
	if err != nil {
		return fmt.Errorf("read %s before save: %w", table.name, err)
	}
	var current map[StorageKey]string
	if r != nil {
		forEach(r, func(r db.Result) {
			if key, ok := readStorageKey(r, table.kind); ok {
				if current == nil {
					current = make(map[StorageKey]string)
				}
				current[key] = string(r.Blob("value"))
			}
		})
	}

	for _, entry := range entries {
		before, exists := current[entry.Key]
		delete(current, entry.Key)
		if exists {
			if before != entry.Value {
				q := "UPDATE `" + table.name + "` SET `value` = ? WHERE `" + table.owner + "` = ?"
				predicate, args := table.exactKey(engine, entry.Key, entry.Value, owner)
				if _, err := tx.Exec(q+predicate, args...); err != nil {
					return fmt.Errorf("update %s: %w", table.name, err)
				}
			}
		} else if err := table.insertText(tx, owner, entry); err != nil {
			return err
		}
	}
	// Keep existing keys in the index until inserts succeed so collation
	// collisions cannot silently exchange one spelling for another.
	for _, entry := range storageEntries(current) {
		predicate, args := table.exactKey(engine, entry.Key, owner)
		if _, err := tx.Exec("DELETE FROM "+table.byOwner()+predicate, args...); err != nil {
			return fmt.Errorf("remove %s key: %w", table.name, err)
		}
	}
	return nil
}

func (table storageTable) exactKey(engine db.Engine, key StorageKey, args ...any) (string, []any) {
	// The first condition can use the owner/key index. The second checks identity.
	if engine == db.EngineSQLite {
		raw := []byte(key)
		return " AND `key` IN (?, CAST(? AS TEXT)) AND CAST(`key` AS BLOB) = ?", append(args, raw, raw, raw)
	}
	raw := hex.EncodeToString([]byte(key))
	if table.kind == storageSupplementalText {
		return " AND `key` = UNHEX(?)", append(args, raw)
	}
	return " AND `key` = CONVERT(UNHEX(?) USING " + table.charset + ") COLLATE " + table.collation +
		" AND CAST(`key` AS BINARY) = UNHEX(?)", append(args, raw, raw)
}

func (table storageTable) insertText(tx db.Tx, owner int64, entry StorageEntry) error {
	q := "INSERT INTO `" + table.name + "` (`" + table.owner + "`, `key`, `value`) VALUES "
	var err error
	switch {
	case tx.Engine() == db.EngineMySQL:
		// Decode inside SQL so the connection charset cannot transcode key bytes.
		key := hex.EncodeToString([]byte(entry.Key))
		_, err = tx.Exec(q+"(?, UNHEX(?), ?)", owner, key, entry.Value)
	case table.kind == storageSupplementalText:
		_, err = tx.Exec(q+"(?, ?, ?)", owner, []byte(entry.Key), entry.Value)
	default:
		_, err = tx.Exec(q+"(?, ?, ?)", owner, string(entry.Key), entry.Value)
	}
	if err != nil {
		return fmt.Errorf("insert %s: %w", table.name, err)
	}
	if table.kind == storageNativeText {
		predicate, args := table.exactKey(tx.Engine(), entry.Key, owner)
		r, err := tx.StoreQuery("SELECT 1 FROM "+table.byOwner()+predicate, args...)
		if err != nil {
			return fmt.Errorf("verify inserted %s key: %w", table.name, err)
		}
		if r == nil {
			return fmt.Errorf("insert %s: storage key bytes changed during write", table.name)
		}
		r.Close()
	}
	return nil
}
