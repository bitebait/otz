// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"fmt"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/tools"
)

// AdmissionRequest names the character a login read may return. The identity
// was validated beforehand: a row that no longer matches all of it is not found.
type AdmissionRequest struct {
	AccountID uint32
	GUID      uint32
	Name      string // Canonical stored name.
}

// PlayerAdmissionReader reads login images in one cancelable, consistent
// snapshot and returns values that share nothing with the store. Credentials
// are never read. found is false when the character was renamed, deleted,
// moved to another world or account, or its account vanished.
type PlayerAdmissionReader interface {
	// PreloadAdmission returns the fields of a legacy preload.
	PreloadAdmission(ctx context.Context, req AdmissionRequest) (rec PlayerRecord, found bool, err error)
	// LoadAdmission returns the fields of a legacy full load, without Password.
	LoadAdmission(ctx context.Context, req AdmissionRequest) (rec PlayerRecord, found bool, err error)
}

// AnyAccount makes ResolveAdmission skip the account filter. It is valid only
// for the literal name "Account Manager", whose template the legacy loader
// finds by name alone; any other name with AnyAccount is not found.
const AnyAccount uint32 = 0

// accountManagerName is the template character of the account manager.
const accountManagerName = "Account Manager"

// AdmissionIdentityResolver maps an authenticated account and a character
// name to the identity a login read may return.
type AdmissionIdentityResolver interface {
	// ResolveAdmission matches players.name with the account name rules, in the
	// store world and not deleted. found is true only when the row belongs to
	// accountID (or to any account for AnyAccount and the manager template);
	// req carries the GUID, the account of the row and the canonical stored name.
	ResolveAdmission(ctx context.Context, accountID uint32, name string) (req AdmissionRequest, found bool, err error)
}

// AdmissionNameResolver resolves a name selector in the active account and world.
type AdmissionNameResolver interface {
	ResolveAdmissionName(ctx context.Context, accountID uint32, name string, source tools.NameSource) (AdmissionRequest, tools.NameStatus, error)
}

// AdmissionPolicyQuery names what a policy read revalidates. Character carries
// the loaded row (the template's own account for the account manager), while
// AuthAccountID is the account that authenticated the session.
type AdmissionPolicyQuery struct {
	Character     AdmissionRequest
	AuthAccountID uint32
	IP            uint32 // Zero skips the IP check, as IsIPBanished does.
	IPMask        uint32
}

// AdmissionPolicy is the moderation state a login revalidates after its load.
type AdmissionPolicy struct {
	// CharacterMissing means the loaded row no longer matches Character: it was
	// deleted, renamed, or moved to another world or account. A zero GUID is not checked.
	CharacterMissing bool
	IPBanned         bool      // An active IP ban matches IP and IPMask.
	PlayerBan        BanRecord // Character banishment (PlayerBanBanishment).
	PlayerBanFound   bool
	NameLocked       bool // PlayerBanLock.
	AccountBan       BanRecord
	AccountBanned    bool
	CannotBeBanned   bool // Auth account group has PlayerFlag_CannotBeBanned.
	CanLoginMulti    bool // Auth account has PlayerCustomFlag_CanLoginMultipleCharacters.
}

// AdmissionPolicyReader reads AdmissionPolicy in a fresh cancelable view with
// the rules of the legacy ban and flag readers.
type AdmissionPolicyReader interface {
	ReadAdmissionPolicy(ctx context.Context, q AdmissionPolicyQuery) (AdmissionPolicy, error)
}

var (
	_ PlayerAdmissionReader     = (*store)(nil)
	_ AdmissionIdentityResolver = (*store)(nil)
	_ AdmissionNameResolver     = (*store)(nil)
	_ AdmissionPolicyReader     = (*store)(nil)
)

// PreloadAdmission reads the character header for admission using a cancelable database snapshot.
func (s *store) PreloadAdmission(ctx context.Context, req AdmissionRequest) (PlayerRecord, bool, error) {
	return s.readAdmission(ctx, req, true)
}

// LoadAdmission loads the full character image for admission using a cancelable database snapshot.
func (s *store) LoadAdmission(ctx context.Context, req AdmissionRequest) (PlayerRecord, bool, error) {
	return s.readAdmission(ctx, req, false)
}

func (s *store) readAdmission(ctx context.Context, req AdmissionRequest, preload bool) (PlayerRecord, bool, error) {
	tx, err := db.BeginReadSnapshotContext(ctx, s.db.NewScope())
	if err != nil {
		return PlayerRecord{}, false, fmt.Errorf("begin admission snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	rec, found, err := s.readAdmissionImage(ctx, tx, req, preload)
	if err != nil || !found {
		return PlayerRecord{}, found, err
	}
	if err := tx.Commit(); err != nil {
		return PlayerRecord{}, true, fmt.Errorf("close admission snapshot: %w", err)
	}
	return rec, true, nil
}

func (s *store) readAdmissionImage(ctx context.Context, tx db.Tx, req AdmissionRequest, preload bool) (PlayerRecord, bool, error) {
	r, err := tx.StoreQuery("SELECT "+playerColumns+" FROM `players` WHERE `id` = ? AND `account_id` = ? AND `world_id` = ? AND `deleted` = 0 LIMIT 1",
		int64(req.GUID), int64(req.AccountID), int64(s.cfg.WorldID))
	if err != nil || r == nil {
		return PlayerRecord{}, false, err
	}
	if string(r.Blob("name")) != req.Name {
		r.Close()
		return PlayerRecord{}, false, nil
	}
	rec := PlayerRecord{
		AccountID:    req.AccountID,
		GroupID:      int32(r.Int("group_id")),
		GUID:         req.GUID,
		Name:         req.Name,
		SaveDisabled: int32(r.Int("save")) == 0,
	}
	var rankID uint32
	var nick string
	if !preload {
		readPlayerFields(r, &rec)
		rankID, nick = uint32(r.Int("rank_id")), r.String("guildnick")
	}
	r.Close()

	a, err := tx.StoreQuery("SELECT `name`, `premdays` FROM `accounts` WHERE `id` = ? LIMIT 1", int64(req.AccountID))
	if err != nil || a == nil {
		return PlayerRecord{}, false, err
	}
	rec.Account, rec.PremiumDays = a.String("name"), int32(uint32(a.Int("premdays")))
	a.Close()
	if preload {
		return rec, true, nil
	}

	for _, phase := range [...]func() error{
		func() error {
			return s.loadPlayerGuild(tx, &rec, rankID, nick, true)
		},
		func() error { return loadPlayerProgress(tx, &rec) },
		func() error { return loadPlayerItems(tx, &rec) },
		func() error { return s.loadPlayerStorage(tx, &rec) },
		func() error { return s.loadPlayerVIP(tx, &rec, false) },
	} {
		if err := ctx.Err(); err != nil {
			return PlayerRecord{}, true, err
		}
		if err := phase(); err != nil {
			return PlayerRecord{}, true, err
		}
	}
	return rec, true, nil
}
