// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"

	"github.com/bitebait/otz/internal/db"
)

// LoadGlobalStorage reads the persistent script values belonging to the configured world.
func (s *store) LoadGlobalStorage() (map[StorageKey]string, bool) {
	values, err := s.schema.globalKey.load(s.db, int64(s.cfg.WorldID))
	return values, err == nil
}

// SaveGlobalStorage replaces the configured world's script values atomically.
func (s *store) SaveGlobalStorage(values map[StorageKey]string) bool {
	storage := s.schema.globalKey
	world := int64(s.cfg.WorldID)
	owners := [...]storageOwner{storage.owner(world)}
	if err := storage.coordinator.lock(context.Background(), owners[:]); err != nil {
		return false
	}
	defer storage.coordinator.unlock(owners[:])
	var scratch [8]StorageEntry
	entries := storageEntriesInto(scratch[:], values)
	if storage.checkSnapshot(entries) != nil {
		return false
	}
	reconcile := storage.reconcileAuxiliary(world, entries)
	if reconcile && storage.legacyBase {
		return false
	}
	lockMarker := s.db.Engine() == db.EngineMySQL && (reconcile || storage.base.kind == storageNativeText)
	if lockMarker && db.EnsureWorldSaveMarker(s.db) != nil {
		return false
	}
	tx, err := beginStorageSave(s.db.NewScope(), reconcile)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	var changes storageChanges
	if lockMarker {
		_, err = lockWorldSaveMarker(tx, s.cfg.WorldID)
	}
	if err == nil {
		err = storage.saveSorted(tx, world, entries, &changes)
	}
	return finishStorageSave(tx, storage.coordinator, changes, err)
}
