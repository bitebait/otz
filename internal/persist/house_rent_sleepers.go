// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
)

// rentSleeperLimit bounds the characters one eviction plan may read or guard.
const rentSleeperLimit = 512

// HouseRentSleeperImage is the durable row state an eviction guards. A rental
// writes only if the row still equals the image the plan was built from.
type HouseRentSleeperImage struct {
	ID         uint32
	WorldID    int32
	Save       bool
	Online     bool
	Health     int32
	HealthMax  int32
	Mana       int32
	ManaMax    int32
	Soul       int32
	Skull      enums.Skulls
	Conditions []byte
	LastLogin  int64
	LastLogout int64
}

// HouseRentSleeperVitals is the only state an eviction writes for a sleeper.
type HouseRentSleeperVitals struct {
	Health     int32
	Mana       int32
	Soul       int32
	Conditions []byte
}

// HouseRentSleeper guards one bed occupant. After is nil exactly when the
// character has saving disabled: the guard then runs and nothing is written.
type HouseRentSleeper struct {
	GUID   uint32
	Before HouseRentSleeperImage
	After  *HouseRentSleeperVitals
}

// HouseRentSleeperSource is a character read outside the dispatcher queue.
// Found is false only when the absence was proven by the query.
type HouseRentSleeperSource struct {
	Found  bool
	Record PlayerRecord
	Image  HouseRentSleeperImage
}

func (i HouseRentSleeperImage) equal(o HouseRentSleeperImage) bool {
	return i.ID == o.ID && i.WorldID == o.WorldID && i.Save == o.Save && i.Online == o.Online &&
		i.Health == o.Health && i.HealthMax == o.HealthMax && i.Mana == o.Mana && i.ManaMax == o.ManaMax &&
		i.Soul == o.Soul && i.Skull == o.Skull && i.LastLogin == o.LastLogin && i.LastLogout == o.LastLogout &&
		bytes.Equal(i.Conditions, o.Conditions)
}

func (b HouseRentBatch) validateSleepers() error {
	if len(b.Sleepers) == 0 {
		return nil
	}
	if b.Eviction == nil {
		return errors.New("rent sleepers require an eviction")
	}
	if len(b.Sleepers) > rentSleeperLimit {
		return fmt.Errorf("rent plan has more than %d sleepers", rentSleeperLimit)
	}
	for i, s := range b.Sleepers {
		switch {
		case s.GUID == 0 || s.Before.ID != s.GUID || s.Before.WorldID != b.WorldID:
			return fmt.Errorf("rent sleeper %d does not match its image", s.GUID)
		case i > 0 && s.GUID <= b.Sleepers[i-1].GUID:
			return errors.New("rent sleepers must have unique ascending GUIDs")
		case (s.After == nil) == s.Before.Save:
			return fmt.Errorf("rent sleeper %d vitals must be present exactly when it saves", s.GUID)
		case b.Owner.PlayerFound && b.Owner.GUID == s.GUID && b.Owner.Save != s.Before.Save:
			return fmt.Errorf("rent sleeper %d disagrees with the owner on saving", s.GUID)
		}
	}
	return nil
}

// LoadHouseRentSleepers reads each character in one consistent snapshot, with
// the same world and deleted filters as a login read.
func (w *worldSaveWriter) LoadHouseRentSleepers(ctx context.Context, worldID int32, guids []uint32) (map[uint32]HouseRentSleeperSource, error) {
	guids = slices.Compact(slices.Sorted(slices.Values(guids)))
	if len(guids) == 0 {
		return nil, nil
	}
	if len(guids) > rentSleeperLimit {
		return nil, fmt.Errorf("rent plan reads more than %d sleepers", rentSleeperLimit)
	}
	tx, err := db.BeginReadSnapshotContext(ctx, w.db.NewScope())
	if err != nil {
		return nil, fmt.Errorf("begin rent sleeper snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	cfg := w.cfg
	cfg.WorldID = worldID
	reader := newStore(nil, cfg, w.schema)
	out := make(map[uint32]HouseRentSleeperSource, len(guids))
	for _, guid := range guids {
		source, err := reader.readRentSleeper(tx, guid)
		if err != nil {
			return nil, fmt.Errorf("read rent sleeper %d: %w", guid, err)
		}
		out[guid] = source
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("close rent sleeper snapshot: %w", err)
	}
	return out, nil
}

// The image columns are a subset of playerColumns plus online.
const rentSleeperImageColumns = "`id`, `world_id`, `save`, `online`, `health`, `healthmax`, `mana`, `manamax`, `soul`, `skull`, `conditions`, `lastlogin`, `lastlogout`"

func rentSleeperImage(r db.Result) HouseRentSleeperImage {
	return HouseRentSleeperImage{
		ID: uint32(r.Int("id")), WorldID: int32(r.Int("world_id")), Save: r.Int("save") != 0, Online: r.Int("online") != 0,
		Health: int32(r.Int("health")), HealthMax: int32(r.Int("healthmax")), Mana: int32(r.Int("mana")),
		ManaMax: int32(r.Int("manamax")), Soul: int32(r.Int("soul")), Skull: enums.Skulls(int32(r.Int("skull"))),
		Conditions: r.Blob("conditions"), LastLogin: r.Int("lastlogin"), LastLogout: r.Int("lastlogout"),
	}
}

// readRentSleeper mirrors the legacy full player read, except that credentials
// stay unread and the name cache untouched.
func (s *store) readRentSleeper(tx db.Tx, guid uint32) (HouseRentSleeperSource, error) {
	r, err := tx.StoreQuery("SELECT "+playerColumns+", `online` FROM `players` WHERE `id` = ? AND `world_id` = ? AND `deleted` = 0 LIMIT 1",
		int64(guid), int64(s.cfg.WorldID))
	if err != nil || r == nil {
		return HouseRentSleeperSource{}, err
	}
	image := rentSleeperImage(r)
	rec := PlayerRecord{
		AccountID:    uint32(r.Int("account_id")),
		GroupID:      int32(r.Int("group_id")),
		GUID:         guid,
		Name:         r.String("name"),
		SaveDisabled: !image.Save,
	}
	readPlayerFields(r, &rec)
	rankID, nick := uint32(r.Int("rank_id")), r.String("guildnick")
	r.Close()

	a, err := tx.StoreQuery("SELECT `name`, `premdays` FROM `accounts` WHERE `id` = ? LIMIT 1", int64(rec.AccountID))
	if err != nil {
		return HouseRentSleeperSource{}, err
	}
	if a == nil {
		return HouseRentSleeperSource{}, fmt.Errorf("player account %d not found", rec.AccountID)
	}
	rec.Account, rec.PremiumDays = a.String("name"), int32(uint32(a.Int("premdays")))
	a.Close()

	for _, phase := range [...]func() error{
		func() error { return s.loadPlayerGuild(tx, &rec, rankID, nick, false) },
		func() error { return loadPlayerProgress(tx, &rec) },
		func() error { return loadPlayerItems(tx, &rec) },
		func() error { return s.loadPlayerStorage(tx, &rec) },
		func() error { return s.loadPlayerVIP(tx, &rec, false) },
	} {
		if err := phase(); err != nil {
			return HouseRentSleeperSource{}, err
		}
	}
	return HouseRentSleeperSource{Found: true, Record: rec, Image: image}, nil
}

// writeRentSleepers re-reads each sleeper under the transaction's exclusion and
// writes only vitals, so items, depots, skills and storages stay untouched.
func (w *worldSaveWriter) writeRentSleepers(tx db.Tx, plan HouseRentBatch) error {
	for _, sleeper := range plan.Sleepers {
		r, err := tx.StoreQuery("SELECT "+rentSleeperImageColumns+" FROM `players` WHERE `id` = ? AND `world_id` = ? AND `deleted` = 0 LIMIT 1"+rentReadLock(tx, true),
			int64(sleeper.GUID), int64(plan.WorldID))
		if err != nil {
			return err
		}
		if r == nil {
			return fmt.Errorf("%w: sleeper %d is gone", ErrHouseRentChanged, sleeper.GUID)
		}
		image := rentSleeperImage(r)
		r.Close()
		if !image.equal(sleeper.Before) {
			return fmt.Errorf("%w: sleeper %d", ErrHouseRentChanged, sleeper.GUID)
		}
		after := sleeper.After
		if after == nil {
			continue
		}
		rec := PlayerRecord{Health: after.Health, Mana: after.Mana, HealthMax: image.HealthMax, ManaMax: image.ManaMax, Skull: image.Skull}
		preSavePlayer(&rec, w.cfg)
		if _, err := tx.Exec("UPDATE `players` SET `health` = ?, `mana` = ?, `soul` = ?, `conditions` = ? WHERE `id` = ? AND `world_id` = ?",
			int64(rec.Health), int64(rec.Mana), int64(after.Soul), blob(after.Conditions), int64(sleeper.GUID), int64(plan.WorldID)); err != nil {
			return err
		}
	}
	return nil
}
