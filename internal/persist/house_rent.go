// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/bitebait/otz/internal/db"
)

// ErrHouseRentChanged signals that persisted data no longer matches the state used to plan a rent change.
var ErrHouseRentChanged = errors.New("house rent persistence precondition changed")

// ErrHouseRentSaveDisabled signals that a rent operation needs a player save that the database has disabled.
var ErrHouseRentSaveDisabled = errors.New("house rent requires an enabled player save")

// HouseRentStore provides the snapshots and atomic writes needed to collect rent or evict an owner.
type HouseRentStore interface {
	LoadHouseRentOwners(ctx context.Context, worldID int32, keys []HouseRentOwnerKey) (map[HouseRentOwnerKey]HouseRentOwner, error)
	LoadHouseRentDepot(ctx context.Context, guid uint32, slot int32) ([]ItemRecord, error)
	LoadHouseRentSleepers(ctx context.Context, worldID int32, guids []uint32) (map[uint32]HouseRentSleeperSource, error)
	LoadHouseRentHouse(ctx context.Context, worldID int32, houseID uint32, format HouseItemsFormat, fallbackTiles []uint32) (HouseRentHouse, error)
	CommitHouseRent(context.Context, HouseRentBatch) WorldSaveResult
}

// HouseRentBatch owns SQL preconditions and isolated changes until the worker returns.
type HouseRentBatch struct {
	ID        uint64
	WorldID   int32
	HouseID   uint32
	Before    HouseRentHouse
	Owner     *HouseRentOwner
	BankDebit uint64
	Depot     *HouseRentDepot
	PaidUntil *int64
	Warning   *HouseRentWarning
	Eviction  *TransferHouse
	Sleepers  []HouseRentSleeper
}

// HouseRentWarning holds the updated warning count and the time the warning was issued.
type HouseRentWarning struct {
	Count uint32
	At    int64
}

// CommitHouseRent checks the observed state and commits the chosen rent action together with any dependent writes.
func (w *worldSaveWriter) CommitHouseRent(ctx context.Context, plan HouseRentBatch) WorldSaveResult {
	return w.commitBatch(ctx, worldSaveOperation{
		id: plan.ID, world: plan.WorldID, tables: w.rentTables(plan),
		legacyTileStore: w.writesLegacyTileStore(plan.Before.Items.Format),
		validate:        func() error { return plan.validate(w.schema.tileStore) },
		write:           func(tx db.Tx, _ *WorldSaveTimings) (WorldSaveStage, error) { return w.writeHouseRent(tx, plan) },
	})
}

func (b HouseRentBatch) validate(tileStore bool) error {
	if b.HouseID != b.Before.State.ID || b.HouseID == 0 {
		return errors.New("rent plan requires the observed house")
	}
	if b.Owner == nil || b.Owner.Key.ID != b.Before.State.Owner {
		return errors.New("rent plan requires the observed owner of the house")
	}
	switch {
	case b.PaidUntil != nil && b.Warning == nil && b.Eviction == nil:
	case b.Warning != nil && b.PaidUntil == nil && b.Eviction == nil:
	case b.Eviction != nil && b.PaidUntil == nil && b.Warning == nil:
		if b.Eviction.ID != b.HouseID || b.Eviction.Items.Format != b.Before.Items.Format ||
			b.Before.Items.Format == HouseItemsDisabled || (b.Eviction.Record == nil && !b.Eviction.ClearOnly) {
			return errors.New("rent eviction requires the observed house items and a metadata change")
		}
		if b.Eviction.ClearOnly && !b.Before.State.Clear {
			return errors.New("rent clear requires a pending transfer")
		}
		if err := b.Eviction.validate(tileStore); err != nil {
			return err
		}
	default:
		return errors.New("rent plan requires exactly one house change")
	}
	if len(b.Before.FallbackTiles) != 0 && b.Before.Items.Format != HouseItemsRelational {
		return errors.New("positional sources require a relational rent eviction")
	}
	if b.Eviction == nil && b.Before.Items.Format != HouseItemsDisabled {
		return errors.New("only a rent eviction can replace house items")
	}
	if err := b.validateSleepers(); err != nil {
		return err
	}
	if b.BankDebit != 0 && (b.PaidUntil == nil || b.Depot != nil) {
		return errors.New("bank debit requires a payment without a depot change")
	}
	if b.BankDebit != 0 || b.Depot != nil {
		if !b.Owner.PlayerFound || !b.Owner.AccountFound || b.Owner.GUID == 0 {
			return errors.New("rent asset change requires a persisted player and account")
		}
		if !b.Owner.Save {
			return ErrHouseRentSaveDisabled
		}
	}
	if b.Depot != nil {
		if b.Depot.Slot < 0 || b.Depot.Slot >= 100 {
			return fmt.Errorf("invalid depot slot %d", b.Depot.Slot)
		}
		for _, root := range b.Depot.After {
			if root.Slot != b.Depot.Slot {
				return fmt.Errorf("rent depot root belongs to slot %d", root.Slot)
			}
		}
	}
	return nil
}

func (w *worldSaveWriter) rentTables(plan HouseRentBatch) []string {
	tables := []string{"houses", "players", "accounts"}
	if plan.Owner != nil && plan.Owner.Key.Guild {
		tables = append(tables, "guilds")
	}
	if plan.Depot != nil {
		tables = append(tables, "player_depotitems")
	}
	if plan.Eviction != nil {
		tables = append(tables, "house_lists")
		tables = append(tables, w.houseItemTables(plan.Before.Items.Format)...)
	}
	return tables
}

func (w *worldSaveWriter) writeHouseRent(tx db.Tx, plan HouseRentBatch) (WorldSaveStage, error) {
	if err := w.checkRentHouse(tx, plan); err != nil {
		return WorldSaveHouses, err
	}
	owner := *plan.Owner
	owners, err := readHouseRentOwners(tx, plan.WorldID, []HouseRentOwnerKey{owner.Key}, true)
	if err != nil {
		return WorldSavePlayers, err
	}
	if owner != owners[owner.Key] {
		return WorldSavePlayers, fmt.Errorf("%w: owner %d", ErrHouseRentChanged, owner.Key.ID)
	}
	if plan.BankDebit > owner.Balance {
		return WorldSavePlayers, fmt.Errorf("%w: persisted balance of player %d is insufficient", ErrHouseRentChanged, owner.GUID)
	}
	if plan.Depot != nil {
		depot := plan.Depot
		rows, err := readRentDepot(tx, owner.GUID, depot.Slot, true)
		if err != nil {
			return WorldSavePlayers, err
		}
		if !sameRentDepot(depot.Before, rows.records) {
			return WorldSavePlayers, fmt.Errorf("%w: player %d depot %d", ErrHouseRentChanged, owner.GUID, depot.Slot)
		}
		if err := writeRentDepot(tx, owner.GUID, rows, depot.After); err != nil {
			return WorldSavePlayers, err
		}
	}
	if plan.BankDebit != 0 {
		const query = "UPDATE `players` SET `balance` = ? WHERE `id` = ? AND `world_id` = ?"
		res, err := tx.Exec(query, int64(owner.Balance-plan.BankDebit), owner.GUID, plan.WorldID)
		if err != nil {
			return WorldSavePlayers, err
		}
		if res.RowsAffected() != 1 {
			return WorldSavePlayers, fmt.Errorf("%w: debit for player %d", ErrHouseRentChanged, owner.GUID)
		}
	}
	if err := w.writeRentSleepers(tx, plan); err != nil {
		return WorldSavePlayers, err
	}
	if plan.Eviction != nil {
		return w.writeRentEviction(tx, plan)
	}
	if plan.PaidUntil != nil {
		_, err = tx.Exec("UPDATE `houses` SET `paid` = ? WHERE `id` = ? AND `world_id` = ?", *plan.PaidUntil, plan.HouseID, plan.WorldID)
	} else {
		_, err = tx.Exec("UPDATE `houses` SET `warnings` = ?, `lastwarning` = ? WHERE `id` = ? AND `world_id` = ?",
			plan.Warning.Count, plan.Warning.At, plan.HouseID, plan.WorldID)
	}
	return WorldSaveHouses, err
}

func (w *worldSaveWriter) checkRentHouse(tx db.Tx, plan HouseRentBatch) error {
	before := plan.Before
	got, err := w.readRentHouse(tx, plan.WorldID, plan.HouseID, before.Items.Format, before.FallbackTiles, true)
	if err != nil {
		return err
	}
	if got.State != before.State || !slices.Equal(got.Lists, before.Lists) || !sameRentHouseItems(got.Items, before.Items) {
		return fmt.Errorf("%w: house %d", ErrHouseRentChanged, plan.HouseID)
	}
	return nil
}
