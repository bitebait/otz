// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

type nullLookup struct{}

// GetGUIDByName reports no player match when the lookup service is unavailable.
func (nullLookup) GetGUIDByName(string, bool) (uint32, string, bool) { return 0, "", false }

// GetGuildIDByName reports no guild match when the lookup service is unavailable.
func (nullLookup) GetGuildIDByName(string) (uint32, bool) { return 0, false }

// GetRankIDByName reports no rank match when the lookup service is unavailable.
func (nullLookup) GetRankIDByName(uint32, string) uint32 { return 0 }

type housePlayerLookup struct {
	HouseLookup
	find func(string, bool) (uint32, string, bool)
}

// GetGUIDByName uses the selector chosen for the current list read or edit.
func (q housePlayerLookup) GetGUIDByName(name string, multiworld bool) (uint32, string, bool) {
	return q.find(name, multiworld)
}

func (g *Game) houseLookup() HouseLookup {
	var lookup HouseLookup = nullLookup{}
	if g.Directory != nil && g.GuildRecords != nil {
		lookup = struct {
			persist.PlayerDirectory
			persist.GuildRecords
		}{g.Directory, g.GuildRecords}
	}
	if _, ok := g.Directory.(persist.PlayerNameResolver); !ok {
		return lookup
	}
	return housePlayerLookup{HouseLookup: lookup, find: func(name string, multiworld bool) (uint32, string, bool) {
		hit, status, err := g.resolveDirectoryName(name, tools.NameSourceInternal, multiworld)
		if err != nil {
			g.log.Warn("Could not resolve house access list name", "error", err)
		}
		return hit.GUID, hit.Canonical, err == nil && status == tools.NameFound
	}}
}

// playerByGuidEx is for callers that make no destructive decision from a miss.
func (g *Game) playerByGuidEx(guid uint32) (p *Player, virtual bool) {
	p, virtual, _ = g.lookupPlayerByGUID(guid)
	return p, virtual
}

func (g *Game) playerByNameEx(name string) (p *Player, virtual bool) {
	if o := g.PlayerByName(name); o != nil {
		return o, false
	}
	if orphan := g.orphanByName(name); orphan.epoch != 0 {
		return g.offlinePlayer(orphan.name, &orphan.tp.Record, orphan.epoch), true
	}
	if g.Directory == nil || g.Players == nil {
		return nil, false
	}
	canonical, ok := g.Directory.PlayerExistsByName(name, false, true)
	if !ok {
		return nil, false
	}
	return g.loadVirtualPlayer(canonical)
}

func (g *Game) loadVirtualPlayer(name string) (*Player, bool) {
	if orphan := g.orphanByName(name); orphan.epoch != 0 {
		return g.offlinePlayer(orphan.name, &orphan.tp.Record, orphan.epoch), true
	}
	rec, ok, err := g.readStoredPlayer(name)
	if err != nil || !ok {
		return nil, false
	}
	return g.offlinePlayer(name, &rec, 0), true
}

func (g *Game) releaseVirtual(p *Player) {
	delete(g.saves.durable.virtualEpoch, p)
	p.discard()
}

func (g *Game) saveVirtual(p *Player) bool {
	if g.Players == nil {
		return false
	}
	d := &g.saves.durable
	if d.virtualEpoch[p] != 0 || d.orphans[p.guid].epoch != 0 {
		outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
			st.player(p, true, nil)
			return st.build()
		})
		return g.durableOK(outcome, err, "offline player save", p.guid)
	}
	rec := p.toRecord()
	g.admissionWrote(rec.GUID)
	g.admissionWroteAccount(rec.AccountID)
	return g.Players.SavePlayer(&rec, true, false)
}

func (h *House) removePlayer(p *Player, ignoreRights bool) {
	if !ignoreRights && p.HasFlag(enums.PlayerFlag_CanEditHouses) {
		return
	}
	g := h.g
	cur := p.Position()
	newPos := g.getClosestFreeTile(&p.Creature, h.entry, false, false)
	if g.internalTeleport(&p.Creature, nil, newPos, false, FLAG_NOLIMIT, true) == enums.RET_NOERROR && !p.IsGhost() {
		g.addMagicEffect(cur, uint8(enums.MAGIC_EFFECT_POFF))
		g.addMagicEffect(newPos, uint8(enums.MAGIC_EFFECT_TELEPORT))
	}
}

func (h *House) removePlayers(ignoreInvites bool) {
	if h.g == nil {
		return
	}
	var kick []*Player
	for _, t := range h.tiles {
		for _, c := range t.Creatures() {
			if p := c.player; p != nil && !p.IsRemoved() && (ignoreInvites || !h.IsInvited(p)) {
				kick = append(kick, p)
			}
		}
	}
	for _, p := range kick {
		h.removePlayer(p, false)
	}
}

func (h *House) kickPlayer(player, target *Player) bool {
	if target == nil || target.IsRemoved() {
		return false
	}
	if target.tile == nil || target.tile.House() != h {
		return false
	}
	self := player == target
	if h.AccessLevel(player) < h.AccessLevel(target) && !self {
		return false
	}
	h.removePlayer(target, self)
	return true
}

func (h *House) record() persist.HouseRecord {
	return h.recordWithLists(nil)
}

func (h *House) recordWithLists(lists []persist.HouseAccessList) persist.HouseRecord {
	rec := persist.HouseRecord{ID: h.id, Owner: h.owner, Warnings: h.warnings, Paid: h.paidUntil, LastWarning: h.lastWarning, Lists: lists}
	if h.guestList.raw != "" {
		rec.Lists = append(rec.Lists, persist.HouseAccessList{ListID: GuestList, Text: h.guestList.raw})
	}
	if h.subOwnerList.raw != "" {
		rec.Lists = append(rec.Lists, persist.HouseAccessList{ListID: SubOwnerList, Text: h.subOwnerList.raw})
	}
	for i := range h.doors {
		d := &h.doors[i]
		if raw, ok := d.getAccessList(); ok && raw != "" {
			rec.Lists = append(rec.Lists, persist.HouseAccessList{ListID: d.number(), Text: raw})
		}
	}
	return rec
}

var (
	errHouseQuarantined = errors.New("house items were not fully loaded")
	errDepotUnavailable = errors.New("depot of the house owner is unavailable")
)

// SetOwnerEx changes the house owner with optional cleanup of the previous owner's items.
func (h *House) SetOwnerEx(guid uint32, transfer bool) bool {
	if !h.g.waitRentHouse(h.id) {
		return false
	}
	g := h.g
	g.assertOnQueue("SetOwnerEx")
	if h.owner == guid {
		return true
	}
	outcome, err := g.durable(func(st *stage) (persist.TransferBatch, error) {
		if err := h.stageSetOwner(st, guid, transfer); err != nil {
			return persist.TransferBatch{}, err
		}
		return st.build()
	})
	return g.durableOK(outcome, err, "house owner change", h.id)
}

// durableOK reports whether a durable operation committed and logs why it did not.
func (g *Game) durableOK(outcome persist.WorldSaveOutcome, err error, what string, id uint32) bool {
	if err != nil {
		g.log.Warn("Durable operation refused", "operation", what, "id", id, "error", err)
	}
	return err == nil && outcome == persist.WorldSaveCommitted
}

// stageSetOwner prepares the owner change. Lists, owner and warnings change once it commits.
func (h *House) stageSetOwner(st *stage, guid uint32, transfer bool) error {
	return h.stageSetOwnerItems(st, guid, transfer, true)
}

// stageSetOwnerItems prepares the owner change. moveItems is false when a refused
// auction must leave items loaded before the winner replaced the previous owner
// in the house, instead of delivering them to that winner's depot.
func (h *House) stageSetOwnerItems(st *stage, guid uint32, transfer, moveItems bool) error {
	g := h.g
	if h.quarantined {
		return errHouseQuarantined
	}
	if h.IsGuild() && guid != 0 {
		player, virtual, err := g.lookupPlayerByGUID(guid)
		if err != nil {
			return err
		}
		if player == nil {
			return errors.New("guild leader not found")
		}
		guildID := player.guildID
		if virtual {
			g.releaseVirtual(player)
		}
		// Owner 0 would clear the hall. A player id is not a guild id.
		if guildID == 0 {
			return errors.New("player has no guild")
		}
		guid = guildID
	}
	previous := h.record()
	next := previous
	next.Owner = guid
	next.LastWarning = 0
	if guid != 0 {
		next.LastWarning = g.nowSeconds()
	}
	if previous.Owner != 0 {
		next.Warnings, next.Paid, next.Lists = 0, 0, nil
	}
	sh := st.house(h)
	sh.record = &next
	if previous.Owner != 0 && transfer {
		if err := h.stageCleanItems(st, moveItems); err != nil {
			return err
		}
	}
	st.after(func() { h.publishOwner(next, previous.Owner, transfer) })
	return nil
}

func (h *House) publishOwner(next persist.HouseRecord, previous uint32, transfer bool) {
	h.setPending(false)
	if previous != 0 {
		q := h.g.houseLookup()
		h.SetAccessListEx(SubOwnerList, "", q, !transfer)
		h.SetAccessListEx(GuestList, "", q, !transfer)
		for i := range h.doors {
			h.doors[i].setAccessList("", q)
		}
	}
	h.warnings, h.paidUntil, h.lastWarning = next.Warnings, next.Paid, next.LastWarning
	h.setOwner(next.Owner)
}

// Clean moves house items to the owner's depot and wakes sleepers.
func (h *House) Clean() { h.clean() }

func (h *House) clean() bool {
	outcome, err := h.g.durable(func(st *stage) (persist.TransferBatch, error) {
		if err := h.stageClean(st); err != nil {
			return persist.TransferBatch{}, err
		}
		return st.build()
	})
	return h.g.durableOK(outcome, err, "house clean", h.id)
}

// stageClean moves the house items to the owner's depot and wakes every sleeper in one image.
func (h *House) stageClean(st *stage) error {
	return h.stageCleanItems(st, true)
}

// stageCleanItems wakes sleepers and kicks guests. moveItems is false when the
// items must stay in the house, as on an auction the winner cannot keep.
func (h *House) stageCleanItems(st *stage, moveItems bool) error {
	if h.quarantined {
		return errHouseQuarantined
	}
	if moveItems && h.townID != 0 {
		if err := h.stageTransferToDepot(st); err != nil {
			return err
		}
	}
	if err := h.stageWakeUpBeds(st); err != nil {
		return err
	}
	st.house(h).items = true
	st.after(func() { h.removePlayers(true) })
	return nil
}

// depotOwner separates a confirmed missing owner (nil, nil) from a failed read.
func (h *House) depotOwner() (p *Player, virtual bool, err error) {
	guid := h.owner
	if h.IsGuild() && guid != 0 {
		owner, found, err := h.g.readGuildOwner(guid)
		if err != nil || !found {
			return nil, false, err
		}
		guid = owner
	}
	if guid == 0 {
		return nil, false, nil
	}
	return h.g.lookupPlayerByGUID(guid)
}

func (h *House) stageTransferToDepot(st *stage) error {
	g := h.g
	player, virtual, err := h.depotOwner()
	if err != nil {
		return err
	}
	if virtual {
		st.release(func() { g.releaseVirtual(player) })
	}
	moveList := h.transferableHouseItems()
	var depot *Item
	if player != nil && len(moveList) != 0 {
		depot = player.depot(h.townID)
		if depot == nil || g.Players != nil && (!player.saving || h.townID >= 100) {
			return errDepotUnavailable
		}
	}
	moves := make([]tradeMove, 0, len(moveList))
	for _, it := range moveList {
		if move, ok := st.move(it, depot); ok {
			moves = append(moves, move)
		}
	}
	if g.Players != nil && depot != nil && len(moves) > 0 {
		st.player(player, virtual, nil)
	}
	st.after(func() {
		for _, move := range moves {
			g.notifyTradeMove(nil, move)
			if player == nil {
				if move.item.IsRemoved() {
					g.deferContainerRelease(move.item)
				}
				g.itemOnRemoved(move.item)
			}
		}
	})
	return nil
}

func (h *House) transferableHouseItems() []*Item {
	var moveList []*Item
	for _, t := range h.tiles {
		for i := uint32(0); i < t.ThingCount(); i++ {
			it, _ := t.GetThing(i)
			if it == nil {
				continue
			}
			if it.Type().Pickupable {
				moveList = append(moveList, it)
			} else if it.IsContainer() {
				moveList = append(moveList, it.Contents()...)
			}
		}
	}
	return moveList
}

func (g *Game) stageHouseMove(it, depot *Item) (tradeMove, bool) {
	from, ok := itemCyl(it)
	count := uint32(it.ItemCount())
	if !ok || count == 0 {
		return tradeMove{}, false
	}
	move := tradeMove{from: from, item: it, fromIndex: g.indexOfThing(from, it), slot: g.slotBefore(from, it)}
	if depot == nil {
		if !it.canRemove() {
			return tradeMove{}, false
		}
		g.removeThing(from, it, count)
		return move, true
	}
	move.to = cyl{c: depot}
	index, flags := indexWhereever, uint32(FLAG_NOLIMIT)
	containerQueryDestination(depot, &index, it, &move.stack, &flags, true)
	if g.queryAdd(move.to, index, it, count, flags) != enums.RET_NOERROR ||
		g.queryRemove(from, it, count, flags) != enums.RET_NOERROR {
		return tradeMove{}, false
	}
	move.moved = it
	if it.IsStackable() {
		if move.stack != nil {
			move.stackBefore = move.stack.ItemCount()
			if move.stackBefore < 100 {
				move.stackAdd = min(uint16(count), 100-move.stackBefore)
			} else {
				move.stack = nil
			}
		}
		if move.stackAdd == uint16(count) {
			move.moved = nil
		}
	}
	g.removeThing(from, it, count)
	if move.moved != nil && move.stackAdd != 0 {
		move.fromCount = uint16(count)
		it.SetItemCount(move.fromCount - move.stackAdd)
	}
	if move.stack != nil {
		g.updateStack(move.to, move.stack, move.stackBefore+move.stackAdd)
	}
	if move.moved != nil {
		g.addThing(nil, move.to, indexWhereever, move.moved)
	}
	return move, true
}
