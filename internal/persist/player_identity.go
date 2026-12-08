// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"fmt"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/tools"
)

// ResolveAdmission resolves an internal name in the current admission scope.
func (s *store) ResolveAdmission(ctx context.Context, accountID uint32, name string) (AdmissionRequest, bool, error) {
	req, status, err := s.ResolveAdmissionName(ctx, accountID, name, tools.NameSourceInternal)
	return req, status == tools.NameFound, err
}

// ResolveAdmissionName selects a canonical identity in the active account and world.
// AnyAccount is reserved for the literal account manager template.
func (s *store) ResolveAdmissionName(ctx context.Context, accountID uint32, name string, source tools.NameSource) (AdmissionRequest, tools.NameStatus, error) {
	if accountID == AnyAccount && name != accountManagerName {
		return AdmissionRequest{}, tools.NameAbsent, ctx.Err()
	}
	tx, err := db.BeginReadSnapshotContext(ctx, s.db.NewScope())
	if err != nil {
		return AdmissionRequest{}, tools.NameReadError, fmt.Errorf("begin identity snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	row, status, err := s.resolvePlayerName(tx, name, source, accountID, false)
	if err != nil {
		return AdmissionRequest{}, status, err
	}
	if err := tx.Commit(); err != nil {
		return AdmissionRequest{}, tools.NameReadError, fmt.Errorf("close identity snapshot: %w", err)
	}
	if status != tools.NameFound {
		return AdmissionRequest{}, status, nil
	}
	if accountID == AnyAccount && row.Name != accountManagerName {
		return AdmissionRequest{}, tools.NameAbsent, nil
	}
	return AdmissionRequest{AccountID: row.accountID, GUID: row.GUID, Name: row.Name}, tools.NameFound, nil
}

// GetGUIDByNameEx resolves a local VIP target with its canonical name and group.
func (s *store) GetGUIDByNameEx(name string) (uint32, string, uint32, bool) {
	hit, status, err := s.ResolvePlayerName(name, tools.NameSourceInternal, false)
	return hit.GUID, hit.Canonical, hit.GroupID, status == tools.NameFound && err == nil
}

// ChangeName retains the history row if the player UPDATE fails.
func (s *store) ChangeName(guid uint32, newName, oldName string) bool {
	s.nameChange.Lock()
	defer s.nameChange.Unlock()

	d := s.db
	newText := managerSQLText(d.Engine(), newName)
	oldText := managerSQLText(d.Engine(), oldName)
	if _, err := d.Exec("INSERT INTO `player_namelocks` (`player_id`, `name`, `new_name`, `date`) VALUES (?, ?, ?, ?)",
		int64(guid), oldText, newText, s.now().Unix()); err != nil {
		return false
	}
	if _, err := d.Exec("UPDATE `players` SET `name` = ? WHERE `id` = ?"+d.UpdateLimiter(), newText, int64(guid)); err != nil {
		return false
	}
	var canonical string
	var local bool
	if s.canCacheNames() {
		canonical, local = s.queryNameByGUID(guid, false)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	oldKey, newKey := asciiLower(oldName), asciiLower(newText)
	clear(s.missing)
	_, hadGUID := s.guids[oldKey]
	delete(s.guids, oldKey)
	s.evictNameGUIDLocked(guid, oldName)
	if local {
		if hadGUID {
			s.guids[asciiLower(canonical)] = guidCacheEntry{name: canonical, guid: guid}
		}
		s.names[guid] = canonical
	} else if entry, ok := s.guids[newKey]; ok && entry.guid == guid {
		delete(s.guids, newKey)
	}
	return true
}
