// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

// RentPeriod defines how frequently house rent is due.
type RentPeriod uint8

const (
	RentNever RentPeriod = iota
	RentDaily
	RentWeekly
	RentMonthly
	RentYearly
)

// Read the configured period once. Unknown periods disable rent.
func (g *Game) rentPeriod() RentPeriod {
	if !g.Houses.periodSet {
		g.Houses.periodSet = true
		if c := g.cfg(); c != nil {
			switch tools.AsLowerCaseString(c.String(config.HouseRentPeriod)) {
			case "yearly":
				g.Houses.period = RentYearly
			case "monthly":
				g.Houses.period = RentMonthly
			case "weekly":
				g.Houses.period = RentWeekly
			case "daily":
				g.Houses.period = RentDaily
			}
		}
	}
	return g.Houses.period
}

func fmtSeconds(ms int64) string { return strconv.FormatFloat(float64(ms)/1000., 'g', 6, 64) }

func (g *Game) payHouses() {
	if g.rentPeriod() == RentNever {
		return
	}
	start := g.now()
	g.log.Info("> Paying houses...")
	now := g.nowSeconds()
	for _, id := range g.Houses.IDs() {
		g.payHouse(g.Houses.Get(id, false), now, 0)
	}
	g.log.Info("> Houses paid in " + fmtSeconds(g.now()-start) + " seconds.")
}

func (p *Player) balanceValue() uint64 {
	if p.rec == nil {
		return 0
	}
	return p.rec.Balance
}

func (p *Player) subBalance(n uint64) {
	if p.rec != nil {
		p.rec.Balance -= n
	}
}

func (g *Game) payRent(p *Player, h *House, bid uint32, t int64) bool {
	paid, _ := g.chargeRent(p, h, bid, t)
	return paid
}

func (g *Game) chargeRent(p *Player, h *House, bid uint32, t int64) (paid, charged bool) {
	return g.chargeRentFrom(p, h, bid, t, p.depot)
}

func (g *Game) chargeRentFrom(p *Player, h *House, bid uint32, t int64, depot func(uint32) *Item) (paid, charged bool) {
	period := g.rentPeriod()
	if !houseRentDue(h, period, t) || p.HasCustomFlag(enums.PlayerCustomFlag_IgnoreHouseRent) {
		return true, false
	}
	town := g.Towns.ByID(h.townID)
	if town == nil {
		return false, false
	}
	amount := uint64(h.rent) + uint64(bid) // Add gold amounts in 64 bits to avoid overflow.
	if g.cfgBool(config.BankSystem) && p.balanceValue() >= amount {
		p.subBalance(amount)
		paid = true
	} else if locker := depot(town.ID()); locker != nil {
		paid = g.removeMoney(cyl{c: locker}, int64(amount), FLAG_NOLIMIT)
	}
	if !paid {
		return false, false
	}
	h.paidUntil = g.rentDeadline(period, t)
	return true, true
}

func houseRentDue(h *House, period RentPeriod, now int64) bool {
	return period != RentNever && h.owner != 0 && h.paidUntil <= now && h.rent != 0
}

func (g *Game) rentDeadline(period RentPeriod, t int64) int64 {
	if t == 0 {
		t = g.nowSeconds()
	}
	paidUntil := uint32(t)
	switch period {
	case RentDaily:
		paidUntil += 86400
	case RentWeekly:
		paidUntil += 7 * 86400
	case RentMonthly:
		paidUntil += 30 * 86400
	case RentYearly:
		paidUntil += 365 * 86400
	}
	return int64(paidUntil)
}

func (g *Game) payHouse(h *House, now int64, bid uint32) bool {
	period := g.rentPeriod()
	if !houseRentDue(h, period, now) {
		return true
	}
	town := g.Towns.ByID(h.townID)
	if town == nil {
		return false
	}
	owner := h.owner
	if h.IsGuild() {
		ok := false
		if g.GuildRecords != nil {
			owner, ok = g.GuildRecords.SwapGuildIDToOwner(owner)
		}
		if !ok {
			h.SetOwnerEx(0, true)
			return false
		}
	}
	name, ok := "", false
	if g.Directory != nil {
		name, ok = g.Directory.GetNameByGUID(owner, false)
	}
	if !ok {
		h.SetOwnerEx(0, true)
		return false
	}
	player, virtual := g.playerByNameEx(name)
	if player == nil {
		return false
	}
	release := func() {
		if virtual {
			g.releaseVirtual(player)
		}
	}
	if !g.canKeepHouse(player, now) {
		release()
		h.SetOwnerEx(0, true)
		return false
	}
	paidUntil, warnings, lastWarning := h.paidUntil, h.warnings, h.lastWarning
	paid, save, evict := g.applyHouseRent(player, h, bid, now, player.depot)
	if evict {
		h.SetOwnerEx(0, true)
	}
	if virtual {
		if save && !g.saveOfflineRentPlayer(player, town.ID(), paid) {
			h.paidUntil, h.warnings, h.lastWarning = paidUntil, warnings, lastWarning
			paid = false
		}
		g.releaseVirtual(player)
	}
	return paid
}

func (g *Game) canKeepHouse(p *Player, now int64) bool {
	loginClean := g.cfgNum(config.HouseCleanOld)
	return (p.IsPremium() || !g.cfgBool(config.HouseNeedPremium)) &&
		(loginClean == 0 || now < p.lastLogin+int64(loginClean))
}

func (g *Game) applyHouseRent(p *Player, h *House, bid uint32, now int64, depot func(uint32) *Item) (paid, save, evict bool) {
	paid, save = g.chargeRentFrom(p, h, bid, now, depot)
	if !paid && now >= h.lastWarning+86400 { // Warnings are at least 24 hours (86,400 seconds) apart.
		period := g.rentPeriod()
		warningsLimit := rentWarningLimit(period)
		if h.warnings >= warningsLimit {
			return paid, save, true
		}
		save = g.addRentWarning(h, depot(h.townID), period, warningsLimit-h.warnings) || save
		h.warnings++
		h.lastWarning = now
	}
	return paid, save, false
}

// errGuildAuctionUnresolved leaves the auction row and the previous owner in place.
var errGuildAuctionUnresolved = errors.New("guild hall auction winner has no guild")

// auctionWinnerOwner is the bidder for a house and that player's guild for a hall.
// The bidder id is never stored as a guild id.
func (g *Game) auctionWinnerOwner(st *stage, h *House, playerID uint32) (uint32, error) {
	if !h.IsGuild() {
		return playerID, nil
	}
	p, virtual, err := g.lookupPlayerByGUID(playerID)
	if err != nil {
		return 0, err
	}
	if p == nil {
		return 0, fmt.Errorf("auction winner %d is unavailable", playerID)
	}
	if virtual {
		winner := p
		st.release(func() { g.releaseVirtual(winner) })
	}
	if p.guildID == 0 {
		return 0, errGuildAuctionUnresolved
	}
	leader, found, err := g.readGuildOwner(p.guildID)
	if err != nil {
		return 0, err
	}
	if !found || leader == 0 {
		return 0, errGuildAuctionUnresolved
	}
	return p.guildID, nil
}

func (g *Game) stageAuctionRent(st *stage, h *House, a persist.Auction, now int64) (func(), error) {
	if !houseRentDue(h, g.rentPeriod(), now) || g.Towns.ByID(h.townID) == nil {
		return nil, nil
	}
	p, virtual, err := g.lookupPlayerByGUID(a.PlayerID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("auction winner %d is unavailable", a.PlayerID)
	}
	if virtual {
		winner := p
		st.release(func() { g.releaseVirtual(winner) })
	}

	if h.IsGuild() {
		leader, found, err := g.readGuildOwner(h.owner)
		if err != nil {
			return nil, err
		}
		// Absence is not an eviction: clearing here consumed the auction and the previous owner.
		if !found || leader == 0 {
			return nil, errGuildAuctionUnresolved
		}
		if leader != p.guid {
			p, virtual, err = g.lookupPlayerByGUID(leader)
			if err != nil || p == nil {
				if err == nil {
					err = fmt.Errorf("guild leader %d is unavailable", leader)
				}
				return nil, err
			}
			if virtual {
				st.release(func() { g.releaseVirtual(p) })
			}
		}
	}
	if !g.canKeepHouse(p, now) {
		return nil, h.stageSetOwnerItems(st, 0, true, false)
	}
	if virtual {
		if _, save, _ := g.applyHouseRent(p, h, a.Bid, now, p.depot); save {
			st.player(p, true, nil)
		}
		return nil, nil
	}
	return g.stageOnlineAuctionRent(st, p, h, a.Bid, now)
}

func (g *Game) stageOnlineAuctionRent(st *stage, p *Player, h *House, bid uint32, now int64) (restore func(), err error) {
	balance, initial := p.balanceValue(), *h
	var locker *Item
	depot := func(id uint32) *Item {
		if restore != nil || err != nil {
			return locker
		}
		original, exists := p.depots[id]
		if exists {
			copy := original.locker.Clone()
			if copy == nil || !sameRentItem(itemToRecord(int32(id), original.locker), itemToRecord(int32(id), copy)) {
				err = fmt.Errorf("cannot stage depot %d of player %d", id, p.guid)
				return nil
			}
			locker = copy
			p.depots[id] = playerDepot{locker: locker}
		} else {
			locker = p.depot(id)
			if locker == nil {
				return nil
			}
			locker.ext.depotOwner = nil
		}
		// Snapshot the detached depot while preserving the live container and its viewers.
		restore = func() {
			if exists {
				p.depots[id] = original
			} else {
				delete(p.depots, id)
			}
		}
		return locker
	}
	effects := len(st.fx)
	_, save, _ := g.applyHouseRent(p, h, bid, now, depot)
	if save {
		st.player(p, false, nil)
	}
	if p.balanceValue() != balance {
		st.onUndo(func() { p.setBalance(balance) })
	}
	if restore != nil {
		st.fx = st.fx[:effects]
		if save {
			st.after(func() { g.applyHouseRent(p, &initial, bid, now, p.depot) })
		}
	}
	return restore, err
}

func rentWarningLimit(period RentPeriod) uint32 {
	switch period {
	case RentDaily:
		return 1
	case RentWeekly:
		return 3
	case RentYearly:
		return 14
	default:
		return 7
	}
}

func (g *Game) addRentWarning(h *House, depot *Item, period RentPeriod, days uint32) bool {
	if depot == nil {
		return false
	}
	letter := g.CreateItem(uint16(enums.ITEM_LETTER_STAMPED), 0)
	if letter == nil {
		return false
	}
	word := [...]string{RentDaily: "daily", RentWeekly: "weekly", RentMonthly: "monthly", RentYearly: "annual"}[period]
	kind := "house"
	if h.IsGuild() {
		kind = "guild hall"
	}
	letter.attrs.SetString("text", fmt.Sprintf("Warning!\nThe %s rent of %d gold for your %s \"%s\" has to be paid. Have it within %d days or you will lose your %s.",
		word, h.rent, kind, h.name, days, kind))
	var remainder uint32
	var stack *Item
	return g.internalAddItem(cyl{c: depot}, letter, indexWhereever, FLAG_NOLIMIT, &remainder, &stack) == enums.RET_NOERROR
}

func (g *Game) saveOfflineRentPlayer(player *Player, townID uint32, charged bool) bool {
	if !player.saving {
		return false
	}
	d := &g.saves.durable
	if d.virtualEpoch[player] != 0 || d.orphans[player.guid].epoch != 0 {
		return g.saveVirtual(player)
	}
	written := g.saveVirtual(player)
	if !charged {
		return written
	}
	// A commit error can hide a successful debit, and a disabled save can report success.
	saved, ok := g.loadVirtualPlayer(player.name)
	if !ok {
		g.log.Warn("Could not verify offline rent debit", "player", player.guid)
		return written
	}
	defer g.releaseVirtual(saved)
	return saved.balanceValue() == player.balanceValue() &&
		g.getMoney(cyl{c: saved.depots[townID].locker}) == g.getMoney(cyl{c: player.depots[townID].locker})
}

// Return the first non-guild house in ID order.
func (g *Game) houseByPlayerID(guid uint32) *House {
	for _, id := range g.Houses.IDs() {
		if h := g.Houses.Get(id, false); !h.IsGuild() && h.owner == guid {
			return h
		}
	}
	return nil
}

func (g *Game) houseByGuildID(guildID uint32) *House {
	for _, id := range g.Houses.IDs() {
		if h := g.Houses.Get(id, false); h.IsGuild() && h.owner == guildID {
			return h
		}
	}
	return nil
}

func (g *Game) houseByPlayer(p *Player) *House {
	if p == nil || p.IsRemoved() || p.tile == nil {
		return nil
	}
	return p.tile.House()
}

func (g *Game) housesCount(accountID uint32) uint32 {
	if g.Accounts == nil || g.Directory == nil {
		return 0
	}
	owners := make(map[uint32]struct{})
	for _, house := range g.Houses.m {
		if house.owner != 0 && !house.IsGuild() {
			owners[house.owner] = struct{}{}
		}
	}
	if len(owners) == 0 {
		return 0
	}
	var count uint32
	if reader, ok := g.Accounts.(interface{ LoadAccountGUIDs(uint32) ([]uint32, bool) }); ok {
		if guids, ok := reader.LoadAccountGUIDs(accountID); ok {
			for _, guid := range guids {
				if _, owns := owners[guid]; owns {
					count++
				}
			}
			return count
		}
	}
	account := g.Accounts.LoadAccount(accountID, false)
	for _, name := range account.Characters {
		var guid uint32
		if player := g.PlayerByName(name); player != nil && player.accountID == accountID {
			guid = player.guid
		} else {
			var ok bool
			guid, _, ok = g.Directory.GetGUIDByName(name, false)
			if !ok {
				continue
			}
		}
		if _, owns := owners[guid]; owns {
			count++
		}
	}
	return count
}
