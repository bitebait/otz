// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/bitebait/otz/internal/persist"
)

func (g *Game) loadPendingHouseDepot(h *House, townOfPlayer, strict bool, read func(*houseItemLoad)) error {
	l := &houseItemLoad{g: g, strict: strict, staged: &Item{g: g, kind: kindContainer, ext: &itemExt{}}}
	l.source.Format = g.houseItemsFormat()
	read(l)
	if l.failed != nil {
		g.quarantine(h, l.failed)
		return fmt.Errorf("pending transfer for house %d: %w", h.id, l.failed)
	}
	if strict && g.saves.rentStore != nil {
		if err := g.commitPendingHouseDepot(h, townOfPlayer, l); err != nil {
			return fmt.Errorf("pending transfer for house %d: %w", h.id, err)
		}
		return nil
	}
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		return g.stagePendingHouseItems(st, h, townOfPlayer, l)
	})
	if outcome == persist.WorldSaveCommitted {
		return nil
	}
	if err == nil {
		err = fmt.Errorf("persistence %s", outcome)
	}
	if outcome == persist.WorldSaveRolledBack && !strict {
		g.warn(fmt.Sprintf("[Warning - IOMapSerialize] Could not save pending depot transfer for house %d: %v", h.id, err))
		for _, restore := range l.restore {
			restore()
		}
	}
	return fmt.Errorf("pending transfer for house %d: %w", h.id, err)
}

func (g *Game) commitPendingHouseDepot(h *House, townOfPlayer bool, l *houseItemLoad) error {
	ctx := context.Background()
	plan, err := g.houseDepotPlan(ctx, h, l, g.houseTransfer(h), l.staged.Contents(), townOfPlayer)
	if err != nil {
		return err
	}
	plan.ID = g.nextSaveID()
	plan.Eviction.ClearOnly = true
	g.admissionWrote(plan.Owner.GUID)
	g.admissionWroteAccount(plan.Owner.AccountID)
	h.invalidateSave()
	result := g.saves.rentStore.CommitHouseRent(ctx, plan)
	if result.Outcome != persist.WorldSaveCommitted {
		return saveResultError(result)
	}
	h.setPending(false)
	h.legacyTiles = nil
	return nil
}

func (g *Game) houseDepotPlan(ctx context.Context, h *House, l *houseItemLoad, change persist.TransferHouse, items []*Item, townOfPlayer bool) (persist.HouseRentBatch, error) {
	store, world := g.saves.rentStore, int32(g.houseWorldID())
	key := persist.HouseRentOwnerKey{ID: h.owner, Guild: h.IsGuild()}
	owners, err := store.LoadHouseRentOwners(ctx, world, []persist.HouseRentOwnerKey{key})
	if err != nil {
		return persist.HouseRentBatch{}, err
	}
	owner := owners[key]
	before, err := store.LoadHouseRentHouse(ctx, world, h.id, l.source.Format, slices.Sorted(maps.Keys(h.legacyTiles)))
	if err != nil {
		return persist.HouseRentBatch{}, err
	}
	if h.rentState() != before.State || !sameRentHouseItems(l.source, before.Items) {
		return persist.HouseRentBatch{}, persist.ErrHouseRentChanged
	}
	plan := persist.HouseRentBatch{WorldID: world, HouseID: h.id, Before: before, Owner: &owner, Eviction: &change}
	if len(items) == 0 {
		return plan, nil
	}
	if !owner.PlayerFound || !owner.AccountFound || !owner.Save {
		return persist.HouseRentBatch{}, errDepotUnavailable
	}
	town := h.townID
	if townOfPlayer {
		sources, err := store.LoadHouseRentSleepers(ctx, world, []uint32{owner.GUID})
		if err != nil {
			return persist.HouseRentBatch{}, err
		}
		if !sources[owner.GUID].Found {
			return persist.HouseRentBatch{}, persist.ErrHouseRentChanged
		}
		town = sources[owner.GUID].Record.TownID
	}
	slot := int32(town)
	beforeDepot, err := store.LoadHouseRentDepot(ctx, owner.GUID, slot)
	if err != nil {
		return persist.HouseRentBatch{}, err
	}
	locker, err := g.detachedRentDepot(owner, town, beforeDepot)
	if err != nil {
		return persist.HouseRentBatch{}, err
	}
	if locker == nil {
		return persist.HouseRentBatch{}, errDepotUnavailable
	}
	locker.ext.contents = slices.Concat(items, locker.Contents())
	slices.Reverse(locker.ext.contents[:len(items)])
	plan.Depot = &persist.HouseRentDepot{Slot: slot, Before: beforeDepot, After: []persist.ItemRecord{itemToRecord(slot, locker)}}
	return plan, nil
}

func (g *Game) commitHouseItemRescue(h *House, l *houseItemLoad) error {
	if g.saves.rentStore == nil {
		return errDepotUnavailable
	}
	if _, found := g.Temple(h.townID); h.townID == 0 || h.townID >= 100 || !found {
		return errDepotUnavailable
	}
	change := persist.TransferHouse{ID: h.id, Items: l.boot.replacement, LegacyTileIDs: maps.Clone(h.legacyTiles)}
	ctx := context.Background()
	plan, err := g.houseDepotPlan(ctx, h, l, change, l.boot.depot, false)
	if err != nil {
		return err
	}
	g.admissionWrote(plan.Owner.GUID)
	g.admissionWroteAccount(plan.Owner.AccountID)
	result := g.commitTransferResult(persist.TransferBatch{
		Houses: []persist.TransferHouse{change},
		Rescue: &persist.HouseRescue{Before: plan.Before, Owner: *plan.Owner, Depot: *plan.Depot},
	})
	if result.Outcome != persist.WorldSaveCommitted {
		return saveResultError(result)
	}
	h.legacyTiles = nil
	return nil
}

func (g *Game) stagePendingHouseItems(st *stage, h *House, townOfPlayer bool, l *houseItemLoad) (persist.TransferBatch, error) {
	sh := st.house(h)
	sh.clearOnly, sh.items = true, true
	st.after(func() { h.setPending(false) })
	staged := l.staged.Contents()
	if len(staged) == 0 {
		return st.build()
	}
	player, virtual, err := h.depotOwner()
	if err != nil {
		return persist.TransferBatch{}, err
	}
	if player == nil {
		if l.strict {
			return persist.TransferBatch{}, errDepotUnavailable
		}
		// The owner is confirmed missing: the items are discarded, as the C++ server does.
		return st.build()
	}
	if virtual {
		st.release(func() { g.releaseVirtual(player) })
	}
	townID := h.townID
	if townOfPlayer {
		townID = player.town
	}
	if townID >= 100 || !player.saving {
		return persist.TransferBatch{}, errDepotUnavailable
	}
	depot := player.depot(townID)
	if depot == nil {
		return persist.TransferBatch{}, errDepotUnavailable
	}
	previous := depot.Contents()
	slices.Reverse(staged)
	depot.ext.contents = slices.Concat(staged, previous)
	for _, item := range staged {
		item.setWorldParent(nil, depot, nil)
		depot.updateItemWeight(item.Weight())
	}
	st.onUndo(func() {
		depot.ext.contents = previous
		for _, item := range staged {
			item.setWorldParent(nil, l.staged, nil)
			depot.updateItemWeight(-item.Weight())
		}
	})
	st.player(player, virtual, nil)
	if !virtual {
		st.after(func() {
			for _, effect := range l.effects {
				effect()
			}
		})
	}
	return st.build()
}
