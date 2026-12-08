// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"slices"

	"github.com/bitebait/otz/internal/db"
)

// LoadGlobalStorage reads the persistent script values belonging to the configured world.
func (s *store) LoadGlobalStorage() (map[uint32]string, bool) {
	if !s.schema.globalKey.known {
		return nil, false
	}
	result, err := s.db.StoreQuery("SELECT `key`, `value` FROM `global_storage` WHERE `world_id` = " + s.worldID() + ";")
	if err != nil {
		return nil, false
	}
	if result == nil {
		return nil, true
	}
	values := make(map[uint32]string)
	forEach(result, func(r db.Result) {
		if key, ok := storageKey(r, s.schema.globalKey); ok {
			values[key] = cstr(r.String("value"))
		}
	})
	return values, true
}

// SaveGlobalStorage replaces the configured world's script values atomically.
func (s *store) SaveGlobalStorage(values map[uint32]string) bool {
	column := s.schema.globalKey
	if !column.known {
		return false
	}
	tx, err := s.db.NewScope().Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	return saveGlobalStorage(tx, int64(s.cfg.WorldID), column, values) == nil && tx.Commit() == nil
}

func saveGlobalStorage(tx db.Tx, world int64, column schemaColumn, values map[uint32]string) error {
	if !column.known {
		return errors.New("unknown global storage key type")
	}
	if _, err := tx.Exec("DELETE FROM `global_storage` WHERE `world_id` = ?"+storageKeyFilter(tx.Engine(), column)+";", world); err != nil {
		return err
	}
	keys := make([]uint32, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys) // StorageMap is a std::map<uint32_t, std::string>.

	insert := newInserter(tx, "INSERT INTO `global_storage` (`key`, `world_id`, `value`) VALUES ")
	for _, key := range keys {
		value := values[key]
		if tx.Engine() == db.EngineSQLite {
			value = cstr(value) // sqlite3_snprintf("%Q", s.c_str()) stops at the first NUL.
		} else if len(value) > 0 && value[0] == 0 {
			value = "" // The original MySQL escapeBlob returns an empty literal for a leading NUL.
		}
		if err := insert.addRow(storageKeyParam(column, key), world, value); err != nil {
			return err
		}
	}
	return insert.flushRows()
}
