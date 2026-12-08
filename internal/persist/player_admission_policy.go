// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"fmt"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
)

// ReadAdmissionPolicy applies the legacy IsIPBanished, GetBanData, IsPlayerBanished,
// IsAccountBanished and group flag rules in one cancelable read-only snapshot.
// Expired IP and account bans are ignored but, unlike the legacy readers, not
// deactivated: the view cannot write.
func (s *store) ReadAdmissionPolicy(ctx context.Context, q AdmissionPolicyQuery) (AdmissionPolicy, error) {
	tx, err := db.BeginReadSnapshotContext(ctx, s.db.NewScope())
	if err != nil {
		return AdmissionPolicy{}, fmt.Errorf("begin admission policy snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	policy, err := s.readAdmissionPolicy(ctx, tx, q)
	if err != nil {
		return AdmissionPolicy{}, err
	}
	if err := tx.Commit(); err != nil {
		return AdmissionPolicy{}, fmt.Errorf("close admission policy snapshot: %w", err)
	}
	return policy, nil
}

func (s *store) readAdmissionPolicy(ctx context.Context, tx db.Tx, q AdmissionPolicyQuery) (AdmissionPolicy, error) {
	var policy AdmissionPolicy
	now := s.now().Unix()
	steps := [...]func() error{
		func() error {
			if q.Character.GUID == 0 {
				return nil
			}
			// The identity is checked in the policy snapshot so that a change after the image was read is seen.
			query := "SELECT `name` FROM `players` WHERE `id` = ? AND `world_id` = ? AND `deleted` = 0"
			args := []any{int64(q.Character.GUID), int64(s.cfg.WorldID)}
			if q.Character.AccountID != AnyAccount {
				query += " AND `account_id` = ?"
				args = append(args, int64(q.Character.AccountID))
			}
			r, err := tx.StoreQuery(query+" LIMIT 1", args...)
			if err != nil {
				return fmt.Errorf("read character identity: %w", err)
			}
			if r == nil {
				policy.CharacterMissing = true
				return nil
			}
			name := string(r.Blob("name"))
			r.Close()
			policy.CharacterMissing = name != q.Character.Name
			return nil
		},
		func() error {
			if q.IP == 0 {
				return nil
			}
			r, err := tx.StoreQuery("SELECT `value`, `param`, `expires` FROM `bans` WHERE `type` = ? AND `active` = 1", int64(BanIP))
			if err != nil {
				return fmt.Errorf("read ip bans: %w", err)
			}
			if r != nil {
				forEach(r, func(r db.Result) {
					value, param := uint32(r.Int("value")), uint32(r.Int("param"))
					if expires := r.Int("expires"); (expires <= 0 || expires > now) &&
						q.IP&q.IPMask&param == value&param&q.IPMask {
						policy.IPBanned = true
					}
				})
			}
			return nil
		},
		func() error {
			r, err := tx.StoreQuery("SELECT * FROM `bans` WHERE `value` = ? AND `param` = ? AND `type` = ? AND `active` = 1 "+
				"AND (`expires` > ? OR `expires` <= 0) LIMIT 1", int64(q.Character.GUID), int64(PlayerBanBanishment), int64(BanPlayer), now)
			if err != nil {
				return fmt.Errorf("read player ban: %w", err)
			}
			if r != nil {
				policy.PlayerBan, policy.PlayerBanFound = readBan(r), true
				r.Close()
			}
			return nil
		},
		func() error {
			r, err := tx.StoreQuery("SELECT `id` FROM `bans` WHERE `type` = ? AND `value` = ? AND `param` = ? AND `active` = 1 LIMIT 1",
				int64(BanPlayer), int64(q.Character.GUID), int64(PlayerBanLock))
			if err != nil {
				return fmt.Errorf("read name lock: %w", err)
			}
			if r != nil {
				policy.NameLocked = true
				r.Close()
			}
			return nil
		},
		func() error {
			r, err := tx.StoreQuery("SELECT * FROM `bans` WHERE `type` = ? AND `value` = ? AND `active` = 1 ORDER BY `id`",
				int64(BanAccount), int64(q.AuthAccountID))
			if err != nil {
				return fmt.Errorf("read account ban: %w", err)
			}
			if r != nil {
				forEach(r, func(r db.Result) {
					if expires := r.Int("expires"); !policy.AccountBanned && (expires <= 0 || expires > now) {
						policy.AccountBan, policy.AccountBanned = readBan(r), true
					}
				})
			}
			return nil
		},
		func() error {
			r, err := tx.StoreQuery("SELECT `group_id` FROM `accounts` WHERE `id` = ? LIMIT 1", int64(q.AuthAccountID))
			if err != nil {
				return fmt.Errorf("read account group: %w", err)
			}
			if r == nil {
				return nil
			}
			group := int32(r.Int("group_id"))
			r.Close()
			if g := s.cfg.Groups; g != nil {
				policy.CannotBeBanned = g.HasFlag(group, enums.PlayerFlag_CannotBeBanned)
				policy.CanLoginMulti = g.HasCustomFlag(group, enums.PlayerCustomFlag_CanLoginMultipleCharacters)
			}
			return nil
		},
	}
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return AdmissionPolicy{}, err
		}
		if err := step(); err != nil {
			return AdmissionPolicy{}, err
		}
	}
	return policy, nil
}
