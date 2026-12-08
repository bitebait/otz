// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
)

type rentAction uint8

const (
	rentSkip rentAction = iota
	rentBank
	rentDepot
	rentEvict
)

type rentDecision struct {
	action       rentAction
	period       RentPeriod
	state        persist.HouseState
	player       *Player
	balance      uint64
	saving       bool
	town, amount uint32
	canEvict     bool
}

func (g *Game) decideRent(h *House, owner persist.HouseRentOwner, now int64) (rentDecision, error) {
	key, due := g.rentKey(h, now)
	if !due {
		return rentDecision{}, nil
	}
	if key != owner.Key {
		return rentDecision{}, persist.ErrHouseRentChanged
	}
	d := rentDecision{action: rentEvict, period: g.rentPeriod(), state: h.rentState(), town: h.townID, amount: h.rent}
	if !owner.PlayerFound {
		return d, nil
	}
	if !owner.AccountFound {
		return d, fmt.Errorf("%w: account %d of player %d is missing", errRentHouseProtected, owner.AccountID, owner.GUID)
	}
	player := g.playerByGUID(owner.GUID)
	p := player
	if p == nil {
		p = &Player{premiumDays: owner.PremiumDays, lastLogin: owner.LastLogin}
		p.g = g
		if g.Groups != nil {
			p.group = g.Group(uint32(owner.GroupID))
		}
	} else if p.accountID != owner.AccountID || !strings.EqualFold(p.name, owner.Name) || h.IsGuild() && p.guildID != h.owner {
		return d, fmt.Errorf("%w: live identity of player %d", persist.ErrHouseRentChanged, owner.GUID)
	}
	d.player, d.balance, d.saving = player, owner.Balance, owner.Save
	if player != nil {
		d.balance, d.saving = player.balanceValue(), player.saving
	}
	loginClean := g.cfgNum(config.HouseCleanOld)
	switch {
	case !p.IsPremium() && g.cfgBool(config.HouseNeedPremium):
	case loginClean != 0 && now >= p.lastLogin+int64(loginClean):
	case p.HasCustomFlag(enums.PlayerCustomFlag_IgnoreHouseRent):
		d.action = rentSkip
	case g.cfgBool(config.BankSystem) && d.balance >= uint64(d.amount):
		d.action = rentBank
	default:
		d.action = rentDepot
		d.canEvict = now >= h.lastWarning+86400 && h.warnings >= rentWarningLimit(d.period)
	}
	return d, nil
}

func (h *House) rentState() persist.HouseState {
	return persist.HouseState{ID: h.id, Owner: h.owner, Clear: h.pending,
		PaidUntil: h.paidUntil, Warnings: h.warnings, LastWarning: h.lastWarning}
}

type rentReadSpec struct {
	worldID   int32
	houseID   uint32
	format    persist.HouseItemsFormat
	legacy    []uint32
	depotGUID uint32
	slot      int32
	sleepers  []uint32
}

type rentSnapshot struct {
	house    persist.HouseRentHouse
	depot    []persist.ItemRecord
	sleepers map[uint32]persist.HouseRentSleeperSource
}

func (g *Game) prepareRentHouse(r *rentRound, h *House, owner persist.HouseRentOwner) {
	decision, err := g.decideRent(h, owner, r.now)
	if errors.Is(err, persist.ErrHouseRentChanged) {
		g.recutRent(r, owner.Key, false, err)
		return
	}
	if errors.Is(err, errRentHouseProtected) {
		g.protectRentHouse(r, err)
		return
	}
	if err != nil {
		g.failRentHouse(r, "decide", err)
		return
	}
	if decision.action == rentSkip {
		g.advanceRent(r)
		return
	}
	spec := g.rentReadSpec(r.worldID, h, owner, decision)
	store := g.saves.rentStore
	rentReadAsync(g, r, func(ctx context.Context) (rentSnapshot, error) {
		return readRentSnapshot(ctx, store, spec)
	}, func(snapshot rentSnapshot, err error) {
		if errors.Is(err, persist.ErrHouseRentChanged) {
			g.recutRent(r, owner.Key, false, err)
			return
		}
		if err != nil {
			g.failRentHouse(r, "read house plan", err)
			return
		}
		g.nextRent(r, func() { g.cutRentHouse(r, h, owner, decision, spec, snapshot) })
	})
}

func (g *Game) rentReadSpec(worldID int32, h *House, owner persist.HouseRentOwner, d rentDecision) rentReadSpec {
	spec := rentReadSpec{worldID: worldID, houseID: h.id, slot: int32(h.townID)}
	if d.action == rentEvict || d.canEvict {
		spec.format = g.houseItemsFormat()
		spec.legacy = slices.Sorted(maps.Keys(h.legacyTiles))
		for _, guid := range h.rentSleepers() {
			if g.playerByGUID(guid) == nil {
				spec.sleepers = append(spec.sleepers, guid)
			}
		}
	}
	if h.townID < 100 && (d.action == rentDepot || d.action == rentEvict && len(h.transferableHouseItems()) != 0) {
		spec.depotGUID = owner.GUID
	}
	return spec
}

func readRentSnapshot(ctx context.Context, store persist.HouseRentStore, spec rentReadSpec) (rentSnapshot, error) {
	var s rentSnapshot
	var err error
	s.house, err = store.LoadHouseRentHouse(ctx, spec.worldID, spec.houseID, spec.format, spec.legacy)
	if err == nil && spec.depotGUID != 0 {
		s.depot, err = store.LoadHouseRentDepot(ctx, spec.depotGUID, spec.slot)
	}
	if err == nil && len(spec.sleepers) != 0 {
		s.sleepers, err = store.LoadHouseRentSleepers(ctx, spec.worldID, spec.sleepers)
	}
	return s, err
}

func sameRentRead(a, b rentReadSpec) bool {
	return a.format == b.format && a.slot == b.slot && a.depotGUID == b.depotGUID &&
		slices.Equal(a.legacy, b.legacy) && slices.Equal(a.sleepers, b.sleepers)
}

func changedRentBalance(before, after rentDecision) bool {
	if before.balance == after.balance {
		return false
	}
	before.balance = after.balance
	if (before.action == rentBank || before.action == rentDepot) && (after.action == rentBank || after.action == rentDepot) {
		before.action, before.canEvict = after.action, after.canEvict
	}
	return before == after
}

func (g *Game) cutRentHouse(r *rentRound, h *House, owner persist.HouseRentOwner, before rentDecision, spec rentReadSpec, snapshot rentSnapshot) {
	if g.saves.inFlight != nil {
		r.next = func() { g.cutRentHouse(r, h, owner, before, spec, snapshot) }
		return
	}
	if g.saves.failure != nil {
		g.finishRent(r, g.saves.failure)
		return
	}
	decision, err := g.decideRent(h, owner, r.now)
	if err == nil && decision.action == rentSkip {
		g.advanceRent(r)
		return
	}
	if errors.Is(err, errRentHouseProtected) {
		g.protectRentHouse(r, err)
		return
	}
	if err == nil && changedRentBalance(before, decision) {
		if !sameRentRead(spec, g.rentReadSpec(r.worldID, h, owner, decision)) {
			if r.balanceReplanned {
				g.recutRent(r, owner.Key, false, persist.ErrHouseRentChanged)
				return
			}
			// No durable precondition has failed, so keep the SQL retry available.
			r.balanceReplanned = true
			g.prepareRentHouse(r, h, owner)
			return
		}
		before = decision
	}
	if err != nil || decision != before || !sameRentRead(spec, g.rentReadSpec(r.worldID, h, owner, decision)) {
		g.recutRent(r, owner.Key, false, persist.ErrHouseRentChanged)
		return
	}
	if decision.state != snapshot.house.State {
		g.recutRent(r, owner.Key, false, fmt.Errorf("%w: live house metadata", persist.ErrHouseRentChanged))
		return
	}
	prepared, err := g.buildRentPlan(r, h, owner, decision, snapshot)
	switch {
	case errors.Is(err, errRentNeedsFullSave):
		g.recutRent(r, owner.Key, true, err)
	case errors.Is(err, errRentHouseProtected):
		g.protectRentHouse(r, err)
	case errors.Is(err, persist.ErrHouseRentChanged):
		g.recutRent(r, owner.Key, false, err)
	case errors.Is(err, persist.ErrHouseRentSaveDisabled):
		g.log.Warn("House rent left unchanged", "house", h.id, "cause", err)
		g.advanceRent(r)
	case err != nil:
		g.failRentHouse(r, "prepare house plan", err)
	case prepared.publish == nil:
		g.advanceRent(r)
	default:
		g.commitRent(r, prepared)
	}
}

var (
	errRentNeedsFullSave  = errors.New("rent source has unsaved durable changes")
	errRentHouseProtected = errors.New("house protected from rent changes")
)

type preparedRent struct {
	plan    persist.HouseRentBatch
	publish func() error
	players map[uint32]string
}

func (g *Game) buildRentPlan(r *rentRound, h *House, owner persist.HouseRentOwner, d rentDecision, s rentSnapshot) (preparedRent, error) {
	if g.rentPlayerNeedsFullSave(owner.GUID) {
		return preparedRent{}, errRentNeedsFullSave
	}
	out := preparedRent{
		plan:    persist.HouseRentBatch{WorldID: r.worldID, HouseID: h.id, Before: s.house, Owner: &owner},
		players: map[uint32]string{owner.GUID: owner.Name},
	}
	switch d.action {
	case rentBank:
		return g.buildBankRent(r, h, d, out)
	case rentDepot:
		return g.buildDepotRent(r, h, d, s, out)
	default:
		return g.buildRentEviction(r, h, d, s, out)
	}
}

func (g *Game) buildBankRent(r *rentRound, h *House, d rentDecision, out preparedRent) (preparedRent, error) {
	if !d.saving || !out.plan.Owner.Save {
		return out, persist.ErrHouseRentSaveDisabled
	}
	amount := uint64(d.amount)
	if out.plan.Owner.Balance < amount {
		return out, errRentNeedsFullSave
	}
	until := g.rentDeadline(d.period, r.now)
	out.plan.PaidUntil, out.plan.BankDebit = &until, amount
	out.publish = func() error {
		if d.player != nil {
			d.player.subBalance(amount)
		}
		h.paidUntil = until
		return nil
	}
	return out, nil
}

func (g *Game) detachedRentDepot(owner persist.HouseRentOwner, slot uint32, rows []persist.ItemRecord) (*Item, error) {
	if slot >= 100 {
		return nil, nil
	}
	if len(rows) == 0 {
		player := &Player{}
		player.g, player.name = g, owner.Name
		return player.depot(slot), nil
	}
	if len(rows) != 1 {
		return nil, fmt.Errorf("%w: player %d has %d depot roots in slot %d", errRentHouseProtected, owner.GUID, len(rows), slot)
	}
	scripts := g.Scripts
	defer func() { g.Scripts = scripts }()
	g.Scripts = nil
	depot := g.itemFromRecord(rows[0])
	if depot == nil || !depot.IsDepot() || !sameRentItem(rows[0], itemToRecord(int32(slot), depot)) {
		return nil, fmt.Errorf("%w: cannot reproduce player %d depot %d", errRentHouseProtected, owner.GUID, slot)
	}
	return depot, nil
}

func sameRentItem(a, b persist.ItemRecord) bool {
	type level struct{ a, b []persist.ItemRecord }
	stack := []level{{[]persist.ItemRecord{a}, []persist.ItemRecord{b}}}
	for len(stack) != 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(top.a) != len(top.b) {
			return false
		}
		for i, x := range top.a {
			y := top.b[i]
			if x.ID != y.ID || x.Count != y.Count || !bytes.Equal(x.Attrs, y.Attrs) {
				return false
			}
			if len(x.Items)+len(y.Items) != 0 {
				stack = append(stack, level{x.Items, y.Items})
			}
		}
	}
	return true
}

func rentLiveDepot(p *Player, slot uint32, rows []persist.ItemRecord) (*Item, error) {
	if p == nil || slot >= 100 {
		return nil, nil
	}
	live := p.depots[slot].locker
	if live == nil && len(rows) == 0 || live != nil && len(rows) == 1 && sameRentItem(rows[0], itemToRecord(int32(slot), live)) {
		return live, nil
	}
	return nil, errRentNeedsFullSave
}

func (g *Game) buildDepotRent(r *rentRound, h *House, d rentDecision, s rentSnapshot, out preparedRent) (preparedRent, error) {
	depot, err := g.detachedRentDepot(*out.plan.Owner, d.town, s.depot)
	if err != nil {
		return out, err
	}
	if depot != nil {
		if _, err := rentLiveDepot(d.player, d.town, s.depot); err != nil {
			return out, err
		}
	}
	if depot != nil && g.removeMoney(cyl{c: depot}, int64(d.amount), FLAG_NOLIMIT) {
		until := g.rentDeadline(d.period, r.now)
		out.plan.PaidUntil = &until
		return setRentDepotChange(d, s, out, depot, func(box *Item) bool {
			return g.removeMoney(cyl{c: box}, int64(d.amount), FLAG_NOLIMIT)
		}, func() { h.paidUntil = until })
	}
	if r.now < d.state.LastWarning+86400 {
		return out, nil
	}
	if d.canEvict {
		return g.buildRentEviction(r, h, d, s, out)
	}
	warning := persist.HouseRentWarning{Count: d.state.Warnings + 1, At: r.now}
	out.plan.Warning = &warning
	publish := func() { h.warnings, h.lastWarning = warning.Count, warning.At }
	days := rentWarningLimit(d.period) - d.state.Warnings
	if g.addRentWarning(h, depot, d.period, days) {
		return setRentDepotChange(d, s, out, depot, func(box *Item) bool {
			return g.addRentWarning(h, box, d.period, days)
		}, publish)
	}
	out.publish = func() error { publish(); return nil }
	return out, nil
}

func setRentDepotChange(d rentDecision, s rentSnapshot, out preparedRent, depot *Item, apply func(*Item) bool, publish func()) (preparedRent, error) {
	if !d.saving || !out.plan.Owner.Save {
		return out, persist.ErrHouseRentSaveDisabled
	}
	slot := int32(d.town)
	out.plan.Before = persist.HouseRentHouse{State: s.house.State}
	out.plan.Depot = &persist.HouseRentDepot{Slot: slot, Before: s.depot, After: []persist.ItemRecord{itemToRecord(slot, depot)}}
	out.publish = func() error {
		if d.player != nil {
			if live := d.player.depot(d.town); live == nil || !apply(live) {
				return fmt.Errorf("cannot publish depot %d of player %d", slot, d.player.guid)
			}
		}
		publish()
		return nil
	}
	return out, nil
}

func (h *House) rentSleepers() []uint32 {
	guids := make(map[uint32]struct{})
	for _, entry := range h.beds {
		if entry.item != nil && entry.item.Sleeper() != 0 {
			guids[entry.item.Sleeper()] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(guids))
}

func (g *Game) rentSleeperVitals(source persist.HouseRentSleeperSource, slept int32) *persist.HouseRentSleeperVitals {
	if !source.Image.Save {
		return nil
	}
	p := g.loadMailReceiver("", &source.Record)
	defer g.releaseVirtual(p)
	g.regenerateSleeper(p, slept)
	rec, _ := p.transferRecordWithout(false, nil)
	return &persist.HouseRentSleeperVitals{
		Health: rec.Record.Health, Mana: rec.Record.Mana, Soul: rec.Record.Soul, Conditions: rec.Record.Conditions,
	}
}

func (g *Game) rentPlayerNeedsFullSave(guid uint32) bool {
	d := &g.saves.durable
	_, orphan := d.orphans[guid]
	return orphan || d.needsItemSave(durableKey{id: guid})
}

func sameRentHouseItems(live, saved persist.TransferHouseItems) bool {
	if live.Format != saved.Format {
		return false
	}
	if live.Format == persist.HouseItemsBinary {
		sortBlobs := func(blobs []persist.HouseBlob) []persist.HouseBlob {
			out := slices.Clone(blobs)
			slices.SortFunc(out, func(a, b persist.HouseBlob) int { return bytes.Compare(a.Data, b.Data) })
			return out
		}
		return slices.EqualFunc(sortBlobs(live.HouseBlobs), sortBlobs(saved.HouseBlobs), func(a, b persist.HouseBlob) bool {
			return bytes.Equal(a.Data, b.Data)
		})
	}
	a, b := rentTileRows(live), rentTileRows(saved)
	return maps.EqualFunc(a, b, func(x, y []persist.TileItemRow) bool {
		return slices.EqualFunc(x, y, func(l, r persist.TileItemRow) bool {
			return l.PID == r.PID && l.ItemType == r.ItemType && l.Count == r.Count && bytes.Equal(l.Attrs, r.Attrs)
		})
	})
}

// Compare order and parentage independently of the database's tile and row IDs.
func rentTileRows(items persist.TransferHouseItems) map[position.Position][]persist.TileItemRow {
	positions := make(map[uint32]position.Position, len(items.Tiles))
	for _, tile := range items.Tiles {
		positions[tile.ID] = tile.Pos
	}
	byTile := make(map[position.Position][]persist.TileItemRow, len(positions))
	for _, row := range items.TileItems {
		pos := positions[row.TileID]
		byTile[pos] = append(byTile[pos], row)
	}
	for _, rows := range byTile {
		slices.SortFunc(rows, func(a, b persist.TileItemRow) int { return cmp.Compare(a.SID, b.SID) })
		sids := make(map[int32]int32, len(rows))
		for i := range rows {
			sids[rows[i].SID] = int32(i + 1)
		}
		for i := range rows {
			if rows[i].PID != 0 {
				parent, ok := sids[rows[i].PID]
				if !ok {
					parent = -1
				}
				rows[i].PID = parent
			}
		}
	}
	return byTile
}

func (g *Game) buildRentEviction(r *rentRound, h *House, d rentDecision, s rentSnapshot, out preparedRent) (preparedRent, error) {
	if h.quarantined {
		return out, fmt.Errorf("%w: %v", errRentHouseProtected, errHouseQuarantined)
	}
	for _, guid := range h.rentSleepers() {
		if g.rentPlayerNeedsFullSave(guid) {
			return out, errRentNeedsFullSave
		}
	}
	moveList := h.transferableHouseItems()
	owner := out.plan.Owner
	var depot *Item
	if len(moveList) != 0 {
		if d.town == 0 || d.town >= 100 || !owner.PlayerFound || !owner.AccountFound || !owner.Save || !d.saving {
			return out, errRentHouseProtected
		}
		var err error
		depot, err = g.detachedRentDepot(*owner, d.town, s.depot)
		if err != nil {
			return out, err
		}
		if depot == nil {
			return out, fmt.Errorf("%w: %w", errRentHouseProtected, errDepotUnavailable)
		}
		if _, err := rentLiveDepot(d.player, d.town, s.depot); err != nil {
			return out, err
		}
	}
	_, linked := g.saves.durable.links.parent[durableKey{house: true, id: h.id}]
	if linked || !sameRentHouseItems(g.transferHouseItems(h), s.house.Items) {
		return out, errRentNeedsFullSave
	}
	sleepers, wake := g.prepareRentSleepers(r, h, s, out.players)
	for _, sleeper := range sleepers {
		if sleeper.GUID == owner.GUID && sleeper.Before.Save != owner.Save {
			return out, fmt.Errorf("%w: save flag of owner and sleeper %d", persist.ErrHouseRentChanged, owner.GUID)
		}
	}
	out.plan.Sleepers = sleepers
	var eviction persist.TransferHouse
	st := &stage{g: g}
	_, err := st.prepare(func(st *stage) (persist.TransferBatch, error) {
		if err := g.stageRentEviction(st, h, moveList, depot, wake); err != nil {
			return persist.TransferBatch{}, err
		}
		eviction = g.houseTransfer(h)
		eviction.Record = &persist.HouseRecord{ID: h.id}
		if depot != nil {
			slot := int32(d.town)
			out.plan.Depot = &persist.HouseRentDepot{Slot: slot, Before: s.depot, After: []persist.ItemRecord{itemToRecord(slot, depot)}}
		}
		return persist.TransferBatch{}, nil
	})
	st.rollback()
	if err != nil {
		return out, err
	}
	out.plan.Eviction = &eviction
	out.publish = func() error {
		destination := depot
		if depot != nil && d.player != nil {
			destination = d.player.depot(d.town)
		}
		if depot != nil && destination == nil {
			return errDepotUnavailable
		}
		st := &stage{g: g}
		if destination != nil && d.player == nil {
			st.release(func() { destination.releaseContents() })
		}
		_, err := st.prepare(func(st *stage) (persist.TransferBatch, error) {
			return persist.TransferBatch{}, g.stageRentEviction(st, h, moveList, destination, wake)
		})
		if err != nil {
			st.rollback()
			return err
		}
		previous := h.owner
		st.after(func() {
			h.legacyTiles = nil
			h.removePlayers(true)
			h.publishOwner(*eviction.Record, previous, true)
		})
		st.flush()
		return nil
	}
	return out, nil
}

func (g *Game) prepareRentSleepers(r *rentRound, h *House, s rentSnapshot, players map[uint32]string) ([]persist.HouseRentSleeper, []func()) {
	byGUID := make(map[uint32]persist.HouseRentSleeper)
	var wake []func()
	for _, entry := range h.beds {
		bed := entry.item
		if bed == nil || bed.Sleeper() == 0 {
			continue
		}
		guid := bed.Sleeper()
		if _, seen := byGUID[guid]; seen {
			continue
		}
		byGUID[guid] = persist.HouseRentSleeper{}
		start, _ := bed.attrs.Int("sleepstart")
		slept := int32(r.now) - start
		if p := g.playerByGUID(guid); p != nil {
			players[guid] = p.name
			wake = append(wake, func() {
				g.regenerateSleeper(p, slept)
				g.addCreatureHealth(&p.Creature)
			})
		} else {
			source := s.sleepers[guid]
			players[guid] = ""
			if source.Found {
				byGUID[guid] = persist.HouseRentSleeper{GUID: guid, Before: source.Image, After: g.rentSleeperVitals(source, slept)}
			}
		}
	}
	var sleepers []persist.HouseRentSleeper
	for _, guid := range slices.Sorted(maps.Keys(byGUID)) {
		if sleeper := byGUID[guid]; sleeper.GUID != 0 {
			sleepers = append(sleepers, sleeper)
		}
	}
	return sleepers, wake
}

func (g *Game) stageRentEviction(st *stage, h *House, items []*Item, depot *Item, wake []func()) error {
	for _, item := range items {
		move, ok := st.move(item, depot)
		if !ok {
			return fmt.Errorf("cannot transfer item %d", item.ID)
		}
		st.after(func() { g.notifyTradeMove(nil, move) })
	}
	for _, entry := range h.beds {
		if bed := entry.item; bed != nil && bed.Sleeper() != 0 {
			g.stageFreeBed(st, bed)
		}
	}
	for _, f := range wake {
		st.after(f)
	}
	return nil
}
