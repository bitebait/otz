// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
)

// durableState is owned by the game queue.
type durableState struct {
	// fx collects client packets and script events while a stage prepares.
	fx             *[]func()
	discard        bool
	links          durableLinks
	ground         map[*Item]groundMark
	groundByOrigin map[durableKey]map[*Item]struct{}
	debt           map[durableKey]uint64
	overflow       map[durableKey]uint64
	orphans        map[uint32]orphanRecord
	virtualEpoch   map[*Player]uint64
}

var maxGroundMarks = 1 << 16

type groundMark struct {
	from [2]durableKey
	n    uint8
}

type orphanRecord struct {
	tp    persist.TransferPlayer
	name  string
	epoch uint64
}

// staging reports whether a stage is preparing. Hot paths test it before building a closure.
func (g *Game) staging() bool { return g != nil && g.saves.durable.fx != nil }

// deferFx records f for the commit. Callers test staging first.
func (g *Game) deferFx(f func()) {
	if d := &g.saves.durable; !d.discard {
		*d.fx = append(*d.fx, f)
	}
}

// stage changes in-memory structure only. Its effects run after the batch commits.
type stage struct {
	g       *Game
	undo    []func()
	fx      []func()
	finish  []func()
	players []stagedPlayer
	houses  []*stagedHouse
	origins []durableKey
}

type stagedPlayer struct {
	p       *Player
	preSave bool
	deed    *Item
}

type stagedHouse struct {
	h         *House
	record    *persist.HouseRecord
	clearOnly bool
	items     bool
}

var errDurableBusy = errors.New("durable transfer blocked by a pending world persistence")

// durable prepares a change, saves it atomically and publishes its effects only once committed.
func (g *Game) durable(prepare func(*stage) (persist.TransferBatch, error)) (persist.WorldSaveOutcome, error) {
	g.assertOnQueue("durable")
	if !g.prepareTransfer() {
		return persist.WorldSaveRolledBack, errDurableBusy
	}
	st := &stage{g: g}
	batch, err := st.prepare(prepare)
	if err == nil {
		if len(batch.Players)+len(batch.Houses) == 0 {
			st.flush()
			return persist.WorldSaveCommitted, nil
		}
		err = g.closeBatch(&batch, st)
	}
	if err != nil {
		st.rollback()
		return persist.WorldSaveRolledBack, err
	}
	outcome := persist.WorldSaveCommitted
	if g.persists() {
		outcome = g.commitTransfer(batch)
	}
	switch outcome {
	case persist.WorldSaveCommitted:
		g.committed(&batch)
		st.flush()
	case persist.WorldSaveRolledBack:
		st.rollback()
	default:
		st.done() // an unknown outcome keeps structure and effects but frees the borrowed players
	}
	return outcome, nil
}

func (g *Game) persists() bool { return g.Players != nil || g.HouseRecords != nil }

func (st *stage) prepare(prepare func(*stage) (persist.TransferBatch, error)) (persist.TransferBatch, error) {
	d := &st.g.saves.durable
	d.fx, d.discard = &st.fx, false
	defer func() { d.fx = nil }()
	return prepare(st)
}

func (st *stage) rollback() {
	d := &st.g.saves.durable
	var dropped []func()
	d.fx, d.discard = &dropped, true
	for _, undo := range slices.Backward(st.undo) {
		undo()
	}
	d.fx, d.discard = nil, false
	st.undo, st.fx = nil, nil
	st.done()
}

// done releases what the stage borrowed, whatever the outcome.
func (st *stage) done() {
	finish := st.finish
	st.finish = nil
	for _, f := range slices.Backward(finish) {
		f()
	}
}

func (st *stage) flush() {
	fx := st.fx
	st.undo, st.fx = nil, nil
	for _, f := range fx {
		f()
	}
	st.done()
}

// release runs when the stage ends, committed or not.
func (st *stage) release(f func()) { st.finish = append(st.finish, f) }

// player joins p to the batch; a deed document is left out of its image.
func (st *stage) player(p *Player, preSave bool, deed *Item) {
	for i := range st.players {
		if st.players[i].p.guid == p.guid {
			st.players[i].preSave = st.players[i].preSave || preSave
			if deed != nil {
				st.players[i].deed = deed
			}
			return
		}
	}
	st.players = append(st.players, stagedPlayer{p: p, preSave: preSave, deed: deed})
}

func (st *stage) house(h *House) *stagedHouse {
	for _, sh := range st.houses {
		if sh.h == h {
			return sh
		}
	}
	sh := &stagedHouse{h: h}
	st.houses = append(st.houses, sh)
	return sh
}

// build snapshots the staged owners after every mutation.
func (st *stage) build() (persist.TransferBatch, error) {
	g := st.g
	d := &g.saves.durable
	var batch persist.TransferBatch
	var orphans []persist.TransferPlayer
	for _, sp := range st.players {
		// A session still on the map keeps its own record. Any other player is
		// an offline photo: absence from virtualEpoch is not a live session, so
		// a retained orphan accepts only the generation registered for this pointer.
		var orphan orphanRecord
		if !g.sessionOnMap(sp.p) {
			if retained, ok := d.orphans[sp.p.guid]; ok {
				if d.virtualEpoch[sp.p] != retained.epoch {
					return batch, fmt.Errorf("player %d needs a newer offline snapshot", sp.p.guid)
				}
				orphan = retained
			} else if d.virtualEpoch[sp.p] != 0 {
				return batch, fmt.Errorf("player %d needs a newer offline snapshot", sp.p.guid)
			}
		}
		tp, ok := sp.p.transferRecordWithout(sp.preSave, sp.deed)
		if !ok {
			return batch, fmt.Errorf("deed of player %d is not part of its inventory", sp.p.guid)
		}
		if orphan.epoch != 0 {
			// Keep logout metadata that a virtual player cannot reconstruct.
			rec := orphan.tp.Record
			tp.Record.LoginPos, tp.Record.Virtual = rec.LoginPos, rec.Virtual
			tp.Record.Description, tp.Record.SaveDescription = rec.Description, rec.SaveDescription
			tp.PreSave = orphan.tp.PreSave
			orphans = append(orphans, tp)
		} else {
			batch.Players = append(batch.Players, tp)
		}
	}
	batch.Players = slices.Insert(batch.Players, 0, orphans...)
	if g.HouseRecords == nil {
		return batch, nil
	}
	for _, sh := range st.houses {
		th := persist.TransferHouse{ID: sh.h.id}
		if sh.items {
			th = g.houseTransfer(sh.h)
		}
		th.Record, th.ClearOnly = sh.record, sh.clearOnly
		batch.Houses = append(batch.Houses, th)
	}
	return batch, nil
}

func (st *stage) onUndo(f func()) { st.undo = append(st.undo, f) }

// after queues an effect in the order it must be published.
func (st *stage) after(f func()) { st.fx = append(st.fx, f) }

func (st *stage) addThing(d cyl, index int32, it *Item) bool {
	if !st.g.addThing(nil, d, index, it) {
		return false
	}
	st.onUndo(func() { st.g.removeThing(d, it, uint32(it.ItemCount())) })
	return true
}

func (st *stage) transformItem(it *Item, id uint16, count int32) *Item {
	oldID, oldCount := it.ID, int32(it.SubType())
	out := st.g.transformItem(it, id, count)
	if out != nil {
		st.onUndo(func() { st.g.transformItem(out, oldID, oldCount) })
	}
	return out
}

// removeMoney restores the removed value, not the initial coin layout, when the stage rolls back.
func (st *stage) removeMoney(d cyl, money int64) bool {
	if !st.g.removeMoney(d, money, 0) {
		return false
	}
	st.onUndo(func() { st.g.addMoney(d, money, 0) })
	return true
}

func (st *stage) setBalance(p *Player, balance uint64) {
	before := p.balanceValue()
	st.onUndo(func() { p.setBalance(before) })
	p.setBalance(balance)
}

// move stages one house, mail or depot movement; see stageHouseMove.
func (st *stage) move(it, depot *Item) (tradeMove, bool) {
	move, ok := st.g.stageHouseMove(it, depot)
	if ok {
		st.onUndo(func() { st.g.undoTradeMove(move) })
	}
	return move, ok
}

// Durable owners of items. Plain ground is not an owner: its items are lost on restart.
type durableKey struct {
	house bool
	id    uint32
}

type ownerState uint8

const (
	ownerNone ownerState = iota
	ownerDurable
	ownerFrozen
)

func (g *Game) durableLinksOn() bool {
	return g.Players != nil && (g.saves.writer != nil || g.saves.transfer != nil)
}

func (g *Game) durableOwner(d cyl) (durableKey, ownerState) {
	var p *Player
	var h *House
	switch {
	case d.p != nil:
		p = d.p
	case d.c != nil:
		root := rootItem(d.c)
		switch {
		case root.IsDepot() && root.ext.depotOwner != nil:
			p = root.ext.depotOwner
		case root.parentPlayer() != nil:
			p = root.parentPlayer()
		case root.tile != nil:
			h = root.tile.House()
		}
	case d.t != nil:
		h = d.t.House()
	}
	switch {
	case p != nil:
		if p.guid == 0 || !p.listed || p.IsRemoved() {
			return durableKey{}, ownerNone
		}
		if p.frozen() {
			return durableKey{id: p.guid}, ownerFrozen
		}
		return durableKey{id: p.guid}, ownerDurable
	case h != nil && g.HouseRecords != nil:
		if h.quarantined {
			return durableKey{house: true, id: h.id}, ownerFrozen
		}
		return durableKey{house: true, id: h.id}, ownerDurable
	}
	return durableKey{}, ownerNone
}

// durableMoveCheck keeps frozen owners' stored items from leaving their inventory.
func (g *Game) durableMoveCheck(from, to cyl) enums.ReturnValue {
	if !g.durableLinksOn() {
		return enums.RET_NOERROR
	}
	a, from2 := g.durableOwner(from)
	b, to2 := g.durableOwner(to)
	if a == b {
		return enums.RET_NOERROR
	}
	// Quarantined houses also refuse items from the ground.
	if from2 == ownerFrozen || to2 == ownerFrozen && (from2 == ownerDurable || b.house) {
		return enums.RET_NOTPOSSIBLE
	}
	return enums.RET_NOERROR
}

// moveDurable tracks which stored images must change together after a move.
func (g *Game) moveDurable(from, to cyl, item, moveItem, updateItem *Item, complete bool) {
	if !g.durableLinksOn() {
		return
	}
	a, sa := g.durableOwner(from)
	b, sb := g.durableOwner(to)
	d := &g.saves.durable
	switch {
	case sa == ownerDurable && sb == ownerDurable:
		if a != b {
			d.links.union(a, b)
		}
	case sa == ownerDurable && sb == ownerNone:
		d.links.epoch++
		if d.debt == nil {
			d.debt = make(map[durableKey]uint64)
		}
		d.debt[a] = d.links.epoch
		g.markGroundMove(to, moveItem, updateItem, groundMark{from: [2]durableKey{a}, n: 1})
	case sa == ownerNone:
		switch sb {
		case ownerDurable:
			d.visitGroundOrigins(from, item, func(k durableKey) { d.linkGroundOwner(k, b) })
		case ownerNone:
			direct, root := d.groundMarks(from, item)
			g.markGroundMove(to, moveItem, updateItem, direct, root)
		}
		if complete && (sb != ownerNone || item != moveItem || item.tile == nil) {
			d.forgetGround(item)
		}
	case sb == ownerFrozen && complete:
		d.forgetGround(item)
	}
}

func (d *durableState) groundMarks(from cyl, item *Item) (direct, root groundMark) {
	direct = d.ground[item]
	if from.c != nil {
		root = d.ground[rootItem(from.c)]
	}
	return direct, root
}

func (d *durableState) visitGroundOrigins(from cyl, item *Item, visit func(durableKey)) {
	direct, root := d.groundMarks(from, item)
	for _, mark := range [...]groundMark{direct, root} {
		for _, k := range mark.from[:mark.n] {
			visit(k)
		}
	}
	for k := range d.overflow {
		visit(k)
	}
}

func (d *durableState) linkGroundOwner(from, to durableKey) {
	if from != to && d.debt[from] != 0 {
		d.links.union(from, to)
	}
}

func (g *Game) markGroundMove(to cyl, moved, updated *Item, marks ...groundMark) {
	if to.c != nil {
		g.markGround(rootItem(to.c), marks)
		return
	}
	if to.t != nil {
		g.markGround(updated, marks)
		g.markGround(moved, marks)
	}
}

func (g *Game) markGround(item *Item, marks []groundMark) {
	if item == nil || item.tile == nil {
		return
	}
	d := &g.saves.durable
	for _, origins := range marks {
		for _, k := range origins.from[:origins.n] {
			g.addGroundOrigin(d, item, k)
		}
	}
}

func (g *Game) addGroundOrigin(d *durableState, item *Item, k durableKey) {
	if d.debt[k] == 0 {
		return
	}
	mark := d.ground[item]
	if slices.Contains(mark.from[:mark.n], k) {
		return
	}
	if int(mark.n) == len(mark.from) {
		// The first origin's batch covers every further origin.
		d.links.union(mark.from[0], k)
		return
	}
	if mark.n == 0 && len(d.ground) >= maxGroundMarks {
		g.pruneGround()
		if len(d.ground) >= maxGroundMarks {
			if d.overflow == nil {
				d.overflow = make(map[durableKey]uint64)
			}
			d.overflow[k] = d.debt[k]
			return
		}
	}
	if d.ground == nil {
		d.ground = make(map[*Item]groundMark)
		d.groundByOrigin = make(map[durableKey]map[*Item]struct{})
	}
	if d.groundByOrigin[k] == nil {
		d.groundByOrigin[k] = make(map[*Item]struct{})
	}
	mark.from[mark.n] = k
	mark.n++
	d.ground[item] = mark
	d.groundByOrigin[k][item] = struct{}{}
}

func (d *durableState) forgetGround(item *Item) {
	mark := d.ground[item]
	for _, k := range mark.from[:mark.n] {
		items := d.groundByOrigin[k]
		delete(items, item)
		if len(items) == 0 {
			delete(d.groundByOrigin, k)
		}
	}
	delete(d.ground, item)
}

func (d *durableState) settleGround(k durableKey) {
	for item := range d.groundByOrigin[k] {
		mark := d.ground[item]
		i := slices.Index(mark.from[:mark.n], k)
		mark.n--
		if mark.n == 0 {
			delete(d.ground, item)
		} else {
			mark.from[i] = mark.from[mark.n]
			mark.from[mark.n] = durableKey{}
			d.ground[item] = mark
		}
	}
	delete(d.groundByOrigin, k)
}

func (g *Game) pruneGround() {
	d := &g.saves.durable
	for item := range d.ground {
		if item.tile == nil || item.tile.House() != nil && g.HouseRecords != nil {
			d.forgetGround(item)
		}
	}
}

func (d *durableState) needsItemSave(k durableKey) bool {
	_, linked := d.links.parent[k]
	return linked || d.debt[k] != 0
}

func (g *Game) keepOrphan(p *Player, tp persist.TransferPlayer) {
	d := &g.saves.durable
	if !d.needsItemSave(durableKey{id: p.guid}) {
		return
	}
	if tp.Record.GUID == 0 {
		tp = p.logoutRecord(g.nowSeconds())
		tp.Record.LoginPos = p.Position()
	}
	tp.Record.Mode, tp.Record.RequireItemSave = persist.PlayerSaveFull, true
	tp.Record.Spells = slices.Clone(tp.Record.Spells)
	d.links.epoch++
	if d.orphans == nil {
		d.orphans = make(map[uint32]orphanRecord)
	}
	d.orphans[p.guid] = orphanRecord{tp: tp, name: p.name, epoch: d.links.epoch}
}

// settleDurable retires item debt for owners whose confirmed row wrote items.
// An older orphan is that same generation and is deleted with the debt. A row
// that did not write items, or an orphan born after the snapshot, keeps both.
func (g *Game) settleDurable(saved map[durableKey]bool, epoch, orphanEpoch uint64) {
	d := &g.saves.durable
	if len(d.links.edges) != 0 {
		d.links.release(saved, epoch)
	}
	for k, items := range saved {
		if !items {
			continue
		}
		if !k.house {
			if orphan, ok := d.orphans[k.id]; ok && orphan.epoch > orphanEpoch {
				continue
			}
			delete(d.orphans, k.id)
		}
		if debt := d.debt[k]; debt != 0 && debt <= epoch {
			delete(d.debt, k)
			delete(d.overflow, k)
			d.settleGround(k)
		}
	}
}

// sessionOnMap reports that p itself is still placed. Another object with the
// same GUID is an offline photo even when a live session of that GUID remains.
func (g *Game) sessionOnMap(p *Player) bool {
	if p == nil || p.guid == 0 || p.IsRemoved() || p.tile == nil {
		return false
	}
	for _, live := range g.playerOrder {
		if live == p {
			return true
		}
	}
	return false
}

// playerOnMap reports a session of guid that is still placed.
func (g *Game) playerOnMap(guid uint32) bool {
	if guid == 0 {
		return false
	}
	for _, p := range g.playerOrder {
		if p.guid == guid && !p.IsRemoved() && p.tile != nil {
			return true
		}
	}
	return false
}

// durableLinks is a union-find over owners whose stored images depend on each other.
// Edges keep their order so a save can release exactly the links it covered.
type durableLinks struct {
	parent    map[durableKey]durableKey
	edges     []durableEdge
	edgeIndex map[durablePair]int
	epoch     uint64
}

type durablePair [2]durableKey

func orderedDurablePair(a, b durableKey) durablePair {
	if a.house && !b.house || a.house == b.house && a.id > b.id {
		a, b = b, a
	}
	return durablePair{a, b}
}

type durableEdge struct {
	a, b  durableKey
	epoch uint64
}

func (l *durableLinks) find(k durableKey) durableKey {
	p, ok := l.parent[k]
	if !ok {
		return k
	}
	for p != k {
		gp := l.parent[p]
		l.parent[k] = gp
		k, p = p, gp
	}
	return k
}

func (l *durableLinks) union(a, b durableKey) {
	if l.parent == nil {
		l.parent = make(map[durableKey]durableKey)
	}
	for _, k := range []durableKey{a, b} {
		if _, ok := l.parent[k]; !ok {
			l.parent[k] = k
		}
	}
	l.epoch++
	pair := orderedDurablePair(a, b)
	// A repeated move renews the edge, so a save cut before it cannot release it.
	if i, ok := l.edgeIndex[pair]; ok {
		l.edges[i].epoch = l.epoch
	} else {
		if l.edgeIndex == nil {
			l.edgeIndex = make(map[durablePair]int)
		}
		l.edgeIndex[pair] = len(l.edges)
		l.edges = append(l.edges, durableEdge{a, b, l.epoch})
	}
	if ra, rb := l.find(a), l.find(b); ra != rb {
		l.parent[ra] = rb
	}
}

// component lists every owner joined to k, including k.
func (l *durableLinks) component(k durableKey) []durableKey {
	root := l.find(k)
	out := []durableKey{k}
	for member := range l.parent {
		if member != k && l.find(member) == root {
			out = append(out, member)
		}
	}
	slices.SortFunc(out, func(x, y durableKey) int {
		if x.house != y.house {
			if x.house {
				return 1
			}
			return -1
		}
		return int(x.id) - int(y.id)
	})
	return out
}

// release drops edges up to epoch whose owners were all saved.
func (l *durableLinks) release(covered map[durableKey]bool, epoch uint64) {
	kept := l.edges[:0]
	for _, e := range l.edges {
		if e.epoch > epoch || !covered[e.a] || !covered[e.b] {
			kept = append(kept, e)
		}
	}
	l.edges = kept
	l.rebuild()
}

func (l *durableLinks) rebuild() {
	l.parent = nil
	if len(l.edges) == 0 {
		l.edgeIndex = nil
		return
	}
	l.edgeIndex = make(map[durablePair]int, len(l.edges))
	for i, e := range l.edges {
		l.edgeIndex[orderedDurablePair(e.a, e.b)] = i
		if l.parent == nil {
			l.parent = make(map[durableKey]durableKey)
		}
		for _, k := range []durableKey{e.a, e.b} {
			if _, ok := l.parent[k]; !ok {
				l.parent[k] = k
			}
		}
		if ra, rb := l.find(e.a), l.find(e.b); ra != rb {
			l.parent[ra] = rb
		}
	}
}

// linkedOwners lists every owner that is part of a link.
func (g *Game) linkedOwners() map[durableKey]bool {
	l := &g.saves.durable.links
	if len(l.edges) == 0 {
		return nil
	}
	out := make(map[durableKey]bool, len(l.parent))
	for k := range l.parent {
		out[k] = true
	}
	return out
}

// freeLinkedOwners settles item dependencies before p stops saving.
func (g *Game) freeLinkedOwners(p *Player) bool {
	if !g.durableLinksOn() || !p.listed || !g.saves.durable.needsItemSave(durableKey{id: p.guid}) {
		return true
	}
	if g.prepareTransfer() && g.storeOwners(1, p.transferRecord(false)) == persist.WorldSaveCommitted {
		return true
	}
	g.log.Error("Cannot stop saving a player with pending item dependencies", "player", p.name)
	return false
}

// playerWroteItems reports an effective full item write. A login-only or shallow
// row must not retire an older orphan.
func playerWroteItems(rec persist.PlayerRecord, shallow bool) bool {
	if !rec.Saving {
		return false
	}
	if rec.Mode == persist.PlayerSaveShallow || rec.Mode == persist.PlayerSaveDefault && shallow {
		return false
	}
	return true
}

func batchKeys(b *persist.TransferBatch) map[durableKey]bool {
	keys := make(map[durableKey]bool, len(b.Players)+len(b.Houses))
	for _, p := range b.Players {
		// Present with false: the row committed, but it did not write items.
		keys[durableKey{id: p.Record.GUID}] = playerWroteItems(p.Record, false)
	}
	for _, h := range b.Houses {
		keys[durableKey{house: true, id: h.ID}] = true
	}
	return keys
}

// closeBatch adds every owner linked to the batch so one commit stores them together.
func (g *Game) closeBatch(b *persist.TransferBatch, st *stage) error {
	if !g.durableLinksOn() {
		return nil
	}
	d := &g.saves.durable
	var orphans []persist.TransferPlayer
	players := b.Players[:0]
	for _, player := range b.Players {
		// Never replace a session that is still on the map with another session's photo.
		guid := player.Record.GUID
		orphan, retained := d.orphans[guid]
		retained = retained && st == nil && !g.playerOnMap(guid)
		if retained {
			player = orphan.tp
		}
		if d.needsItemSave(durableKey{id: guid}) {
			player.Record.Mode, player.Record.RequireItemSave = persist.PlayerSaveFull, true
		}
		if retained {
			orphans = append(orphans, player)
		} else {
			players = append(players, player)
		}
	}
	b.Players = slices.Insert(players, 0, orphans...)
	orphanCount := len(orphans)
	orphans = orphans[:0]
	for i := range b.Houses {
		th := &b.Houses[i]
		if th.Items.Format == persist.HouseItemsDisabled && d.needsItemSave(durableKey{house: true, id: th.ID}) {
			h := g.Houses.Get(th.ID, false)
			if h == nil || h.quarantined {
				return fmt.Errorf("durable link to unavailable house %d", th.ID)
			}
			items := g.houseTransfer(h)
			th.Items, th.LegacyTileIDs = items.Items, items.LegacyTileIDs
		}
	}
	var origins []durableKey
	if st != nil {
		origins = st.origins
	}
	if len(d.links.edges) == 0 && len(origins) == 0 {
		return nil
	}
	have := batchKeys(b)
	roots := maps.Clone(have)
	for _, origin := range origins {
		roots[origin] = true
	}
	for key := range roots {
		for _, member := range d.links.component(key) {
			if _, inBatch := have[member]; inBatch {
				continue
			}
			have[member] = true
			if member.house {
				h := g.Houses.Get(member.id, false)
				if h == nil || h.quarantined {
					return fmt.Errorf("durable link to unavailable house %d", member.id)
				}
				b.Houses = append(b.Houses, g.houseTransfer(h))
				continue
			}
			p := g.playerByGUID(member.id)
			if p != nil && p.saving {
				b.Players = append(b.Players, p.transferRecord(false))
			} else if orphan, ok := d.orphans[member.id]; ok {
				orphans = append(orphans, orphan.tp)
			} else {
				return fmt.Errorf("durable link to player %d that is neither online nor staged", member.id)
			}
		}
	}
	// Retained snapshots must write before the online sessions sharing their account.
	b.Players = slices.Insert(b.Players, orphanCount, orphans...)
	return nil
}

// houseTransfer snapshots the items of one house. Legacy rows read for it are consumed by the write.
func (g *Game) houseTransfer(h *House) persist.TransferHouse {
	th := persist.TransferHouse{ID: h.id, Items: g.transferHouseItems(h)}
	if th.Items.Format == persist.HouseItemsRelational && len(h.legacyTiles) != 0 {
		th.LegacyTileIDs = maps.Clone(h.legacyTiles)
	}
	return th
}

// committed forgets the links and legacy rows that the batch stored.
func (g *Game) committed(b *persist.TransferBatch) {
	g.settleTransferred(b, batchKeys(b), ^uint64(0))
}

func (g *Game) settleTransferred(b *persist.TransferBatch, owners map[durableKey]bool, epoch uint64) {
	g.settleDurable(owners, epoch, epoch)
	for _, th := range b.Houses {
		if th.Items.Format == persist.HouseItemsRelational && len(th.LegacyTileIDs) != 0 {
			if h := g.Houses.Get(th.ID, false); h != nil {
				h.legacyTiles = nil
			}
		}
	}
}

const logoutCommits = 3

// storeOwners saves players, and every owner linked to them, in one transaction. A proven
// rollback is retried until maxCommits commits were attempted for the request.
func (g *Game) storeOwners(maxCommits int, players ...persist.TransferPlayer) persist.WorldSaveOutcome {
	g.assertOnQueue("storeOwners")
	for attempts := 0; attempts < maxCommits; {
		if !g.prepareTransfer() {
			return persist.WorldSaveRolledBack
		}
		batch := persist.TransferBatch{Players: slices.Clone(players)}
		if err := g.closeBatch(&batch, nil); err != nil {
			g.log.Error("Durable links cannot be saved", "error", err)
			return persist.WorldSaveRolledBack
		}
		if len(batch.Players) > 1 || len(batch.Houses) != 0 {
			// Linked owners are stored together, so every item list must be written.
			for i := range batch.Players {
				batch.Players[i].Record.Mode = persist.PlayerSaveFull
			}
		}
		result := g.commitTransferResult(batch)
		attempts += max(result.Attempts, 1)
		switch result.Outcome {
		case persist.WorldSaveCommitted:
			g.committed(&batch)
			return persist.WorldSaveCommitted
		case persist.WorldSaveIndeterminate:
			return persist.WorldSaveIndeterminate
		}
	}
	return persist.WorldSaveRolledBack
}
