// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/persist"
)

const rentOwnerWindow = 128

type rentRequest struct {
	order uint64
	done  func(error)
}

type rentRound struct {
	order                                   uint64
	ids                                     []uint32
	index, loaded, recuts                   int
	balanceReplanned                        bool
	owners                                  map[persist.HouseRentOwnerKey]persist.HouseRentOwner
	now, start                              int64
	worldID                                 int32
	requests                                []rentRequest
	next                                    func()
	read                                    *rentRead
	commit                                  *rentCommit
	payments, letters, evictions, protected int
}

type rentRead struct {
	done   chan struct{}
	cancel context.CancelFunc
	apply  func()
}

type rentCommit struct {
	job     *saveJob
	house   uint32
	players map[uint32]string
	publish func() error
	finish  func(error)
}

func (g *Game) requestRent(done func(error)) {
	if g.saves.shuttingDown || g.curState() == GAMESTATE_SHUTDOWN {
		done(errors.New("server is shutting down"))
		return
	}
	if g.saves.rentStore == nil {
		g.payHouses()
		done(nil)
		return
	}
	request := rentRequest{order: g.nextSessionOrder(), done: done}
	if g.saves.rentRound != nil {
		g.saves.rentPending = append(g.saves.rentPending, request)
		return
	}
	g.startRent([]rentRequest{request})
}

func (g *Game) startRent(requests []rentRequest) {
	g.log.Info("> Paying houses...")
	r := &rentRound{
		ids: g.Houses.IDs(), now: g.nowSeconds(), start: g.now(),
		worldID: g.cfgNum(config.WorldId), requests: requests,
	}
	if len(requests) > 0 {
		r.order = requests[0].order
	}
	if r.order == 0 {
		r.order = g.nextSessionOrder()
	}
	g.saves.rentRound = r
	if g.rentPeriod() == RentNever {
		g.finishRent(r, nil)
		return
	}
	g.nextRent(r, func() { g.rentHouse(r) })
	if g.queue == nil {
		_ = g.drainRent()
	}
}

func (g *Game) nextRent(r *rentRound, next func()) {
	r.next = next
	if g.queue != nil {
		g.queue.PostCompletion(func() { g.runRent(r, false) })
	}
}

func (g *Game) runRent(r *rentRound, wait bool) {
	if r != g.saves.rentRound {
		return
	}
	switch {
	case r.commit != nil:
		if wait || rentReady(r.commit.job.done) {
			g.finishRentCommit(r)
		}
	case r.read != nil:
		job := r.read
		if wait {
			<-job.done
		} else if !rentReady(job.done) {
			return
		}
		r.read = nil
		job.apply()
	case r.next != nil && !g.luaSaveBusy():
		if !wait && (g.saves.session.inFlight != nil || g.sessionWritesBefore(r.order) || g.startPendingWorldSave()) {
			return
		}
		if job := g.saves.inFlight; job != nil {
			if !wait {
				return
			}
			_ = g.finishWorldSave(job, false)
		}
		next := r.next
		r.next = nil
		next()
	}
}

func rentReady(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (g *Game) drainRent() error {
	return g.drainRentWithGrace(30 * time.Second)
}

func (g *Game) drainRentWithGrace(grace time.Duration) error {
	ctx := context.Background()
	if g.saves.shuttingDown {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, grace)
		defer cancel()
	}
	for r := g.saves.rentRound; r != nil; r = g.saves.rentRound {
		if r.commit == nil && r.read == nil && g.luaSaveBusy() {
			err := errors.New("house rent blocked by an open Lua transaction")
			g.finishRent(r, err)
			return err
		}
		if job := r.read; job != nil && !rentReady(job.done) {
			select {
			case <-job.done:
			case <-ctx.Done():
				job.cancel()
				// Wait for the read to release its lease before the final save.
				<-job.done
				r.read = nil
				err := fmt.Errorf("house rent read exceeded shutdown grace: %w", ctx.Err())
				g.log.Error("House rent round aborted", "error", err)
				g.finishRent(r, err)
				return err
			}
		}
		g.runRent(r, true)
	}
	return g.saves.rentError
}

func rentReadAsync[T any](g *Game, r *rentRound, read func(context.Context) (T, error), apply func(T, error)) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &rentRead{done: make(chan struct{}), cancel: cancel}
	r.read = job
	queue := g.queue
	go func() {
		value, err := read(ctx)
		cancel()
		job.apply = func() { apply(value, err) }
		close(job.done)
		if queue != nil {
			queue.PostCompletion(func() { g.runRent(r, false) })
		}
	}()
}

func (g *Game) finishRent(r *rentRound, err error) {
	g.saves.rentError = err
	r.next = nil
	g.log.Info("> Houses paid in "+fmtSeconds(g.now()-r.start)+" seconds.",
		"payments", r.payments, "letters", r.letters, "evictions", r.evictions, "protected", r.protected, "error", err)
	for _, req := range r.requests {
		req.done(err)
	}
	g.saves.rentRound = nil
	if len(g.saves.rentPending) != 0 {
		pending := g.saves.rentPending
		g.saves.rentPending = nil
		if !g.saves.shuttingDown && g.curState() != GAMESTATE_SHUTDOWN {
			g.startRent(pending)
		} else {
			for _, req := range pending {
				req.done(errors.New("server is shutting down"))
			}
		}
	}
	if g.queue != nil {
		g.queue.PostCompletion(g.pumpSessionWrites)
	}
}

func (g *Game) rentKey(h *House, now int64) (persist.HouseRentOwnerKey, bool) {
	if h == nil || g.rentPeriod() == RentNever || h.owner == 0 || h.paidUntil > now || h.rent == 0 ||
		g.Towns.ByID(h.townID) == nil {
		return persist.HouseRentOwnerKey{}, false
	}
	return persist.HouseRentOwnerKey{ID: h.owner, Guild: h.IsGuild()}, true
}

func (g *Game) rentHouse(r *rentRound) {
	if g.saves.failure != nil || r.index == len(r.ids) {
		g.finishRent(r, g.saves.failure)
		return
	}
	id := r.ids[r.index]
	h := g.Houses.Get(id, false)
	key, due := g.rentKey(h, r.now)
	if !due {
		g.advanceRent(r)
		return
	}
	if r.index >= r.loaded {
		g.prefetchRentOwners(r)
		return
	}
	owner, ok := r.owners[key]
	if !ok {
		g.readRentOwner(r, key)
		return
	}
	g.prepareRentHouse(r, h, owner)
}

func (g *Game) advanceRent(r *rentRound) {
	r.index++
	r.recuts, r.balanceReplanned = 0, false
	g.nextRent(r, func() { g.rentHouse(r) })
}

func (g *Game) prefetchRentOwners(r *rentRound) {
	end := min(r.index+rentOwnerWindow, len(r.ids))
	keys := make([]persist.HouseRentOwnerKey, 0, end-r.index)
	for _, id := range r.ids[r.index:end] {
		if key, due := g.rentKey(g.Houses.Get(id, false), r.now); due {
			keys = append(keys, key)
		}
	}
	store, worldID := g.saves.rentStore, r.worldID
	rentReadAsync(g, r, func(ctx context.Context) (map[persist.HouseRentOwnerKey]persist.HouseRentOwner, error) {
		return store.LoadHouseRentOwners(ctx, worldID, keys)
	}, func(owners map[persist.HouseRentOwnerKey]persist.HouseRentOwner, err error) {
		if err != nil {
			g.failRentHouse(r, "read owners", err)
			return
		}
		r.owners, r.loaded = owners, end
		g.nextRent(r, func() { g.rentHouse(r) })
	})
}

func (g *Game) readRentOwner(r *rentRound, key persist.HouseRentOwnerKey) {
	store, worldID := g.saves.rentStore, r.worldID
	rentReadAsync(g, r, func(ctx context.Context) (persist.HouseRentOwner, error) {
		owners, err := store.LoadHouseRentOwners(ctx, worldID, []persist.HouseRentOwnerKey{key})
		if err == nil {
			if _, ok := owners[key]; !ok {
				err = fmt.Errorf("missing rent owner result for %v", key)
			}
		}
		return owners[key], err
	}, func(owner persist.HouseRentOwner, err error) {
		if err != nil {
			g.failRentHouse(r, "read owner", err)
			return
		}
		if r.owners == nil {
			r.owners = make(map[persist.HouseRentOwnerKey]persist.HouseRentOwner)
		}
		r.owners[key] = owner
		g.nextRent(r, func() { g.rentHouse(r) })
	})
}

func (g *Game) protectRentHouse(r *rentRound, err error) {
	r.protected++
	g.log.Warn("House rent retained property", "house", r.ids[r.index], "cause", err)
	g.advanceRent(r)
}

func (g *Game) failRentHouse(r *rentRound, stage string, err error) {
	g.finishRent(r, fmt.Errorf("world %d house %d, %s: %w", r.worldID, r.ids[r.index], stage, err))
}

func (g *Game) recutRent(r *rentRound, key persist.HouseRentOwnerKey, save bool, err error) {
	if r.recuts >= 1 {
		g.failRentHouse(r, "revalidate", err)
		return
	}
	r.recuts++
	if save {
		if g.saves.writer == nil {
			g.failRentHouse(r, "revalidate", err)
			return
		}
		// Complete this cut before re-reading SQL. Its worker never needs the dispatcher.
		job := g.startWorldSave(saveRequest{accepted: time.Now()})
		r.next = func() {
			if job.result.Outcome != persist.WorldSaveCommitted {
				g.failRentHouse(r, "full save for revalidation", saveResultError(job.result))
				return
			}
			g.rentHouse(r)
		}
		delete(r.owners, key)
		return
	}
	delete(r.owners, key)
	g.nextRent(r, func() { g.rentHouse(r) })
}

func (g *Game) commitRent(r *rentRound, p preparedRent) {
	p.plan.ID = g.nextSaveID()
	job := &saveJob{done: make(chan struct{})}
	r.commit = &rentCommit{job: job, house: p.plan.HouseID, players: p.players, publish: p.publish, finish: func(err error) {
		if g.saves.failure != nil {
			g.finishRent(r, g.saves.failure)
			return
		}
		if errors.Is(err, persist.ErrHouseRentChanged) {
			g.recutRent(r, p.plan.Owner.Key, false, err)
			return
		}
		if err != nil {
			g.failRentHouse(r, "commit", err)
			return
		}
		switch {
		case p.plan.PaidUntil != nil:
			r.payments++
			if p.plan.BankDebit != 0 {
				owner := *p.plan.Owner
				owner.Balance -= p.plan.BankDebit
				r.owners[owner.Key] = owner
			}
		case p.plan.Warning != nil && p.plan.Depot != nil:
			r.letters++
		case p.plan.Eviction != nil:
			r.evictions++
		}
		g.advanceRent(r)
	}}
	for guid := range p.players {
		g.admissionWrote(guid)
	}
	if p.plan.Owner != nil {
		g.admissionWroteAccount(p.plan.Owner.AccountID)
	}
	g.invalidateHouseSave(p.plan.HouseID)
	g.saves.active.Store(job)
	g.submitWorldWrite(job, p.plan.ID, p.plan, func() { g.runRent(r, false) })
}

func (g *Game) finishRentCommit(r *rentRound) {
	commit := r.commit
	<-commit.job.done
	r.commit = nil
	result := commit.job.result
	var err error
	if result.Outcome == persist.WorldSaveCommitted {
		err = commit.publish()
		if err != nil {
			result.Outcome, result.Err = persist.WorldSaveIndeterminate, err
			failed := &saveJob{done: make(chan struct{}), result: result}
			close(failed.done)
			g.reportSaveFailure(failed)
		}
	} else {
		err = saveResultError(result)
		if result.Outcome == persist.WorldSaveIndeterminate {
			g.reportSaveFailure(commit.job)
		}
	}
	if result.Outcome != persist.WorldSaveIndeterminate {
		g.saves.active.CompareAndSwap(commit.job, nil)
	}
	commit.finish(err)
	g.pumpSessionWrites()
	g.wakeAdmissions()
}

func (g *Game) rentReserved() bool {
	r := g.saves.rentRound
	return r != nil && r.commit != nil
}

func (g *Game) waitRent(matches func(*rentCommit) bool) bool {
	if r := g.saves.rentRound; r != nil && r.commit != nil && matches(r.commit) {
		if g.saves.ordered != nil && !rentReady(r.commit.job.done) {
			return false
		}
		g.finishRentCommit(r)
	}
	return g.saves.failure == nil
}

func (g *Game) waitRentHouse(id uint32) bool {
	return !g.sessionOwnerReserved(durableKey{house: true, id: id}) && g.waitRent(func(c *rentCommit) bool { return c.house == id })
}

func (g *Game) waitRentPlayer(guid uint32, name string) bool {
	if g.sessionOwnerReserved(durableKey{id: guid}) {
		return false
	}
	if guid == 0 && name != "" {
		for _, p := range g.playerOrder {
			if strings.EqualFold(p.name, name) && g.sessionPlayerReserved(p) {
				return false
			}
		}
	}
	return g.waitRent(func(c *rentCommit) bool { return c.reservesPlayer(guid, name) })
}

func (g *Game) rentReservesPlayer(guid uint32, name string) bool {
	r := g.saves.rentRound
	return r != nil && r.commit != nil && r.commit.reservesPlayer(guid, name)
}

func (c *rentCommit) reservesPlayer(guid uint32, name string) bool {
	if _, found := c.players[guid]; found && guid != 0 {
		return true
	}
	if name != "" {
		for _, n := range c.players {
			if strings.EqualFold(name, n) {
				return true
			}
		}
	}
	return false
}

func (g *Game) rentIncludesCylinder(c *rentCommit, d cyl) bool {
	key, _ := g.durableOwner(d)
	if key.house {
		return key.id == c.house
	}
	_, found := c.players[key.id]
	return key.id != 0 && found
}

func (g *Game) waitRentCylinder(d cyl) bool {
	if key, state := g.durableOwner(d); state != ownerNone && g.sessionOwnerReserved(key) {
		return false
	}
	return g.waitRent(func(c *rentCommit) bool { return g.rentIncludesCylinder(c, d) })
}

type cylinderBinding struct {
	root   *Item
	holder cyl
}

func (d cyl) binding() cylinderBinding {
	if d.c == nil {
		return cylinderBinding{}
	}
	root := rootItem(d.c)
	holder, _ := itemCyl(root)
	return cylinderBinding{root: root, holder: holder}
}

func (g *Game) waitRentMove(from, to cyl, item, target *Item) bool {
	if len(g.saves.session.owners)+len(g.saves.session.departures) != 0 {
		for _, d := range []cyl{from, to} {
			if key, state := g.durableOwner(d); state != ownerNone && g.sessionOwnerReserved(key) {
				return false
			}
		}
	}
	if !g.rentReserved() {
		return g.saves.failure == nil
	}
	src, dst := from.binding(), to.binding()
	attached := hasParent(item)
	return g.waitRent(func(c *rentCommit) bool {
		return g.rentIncludesCylinder(c, from) || g.rentIncludesCylinder(c, to)
	}) && from.binding() == src && to.binding() == dst &&
		(!attached || from.present(item)) && (target == nil || to.present(target)) &&
		(to.p == nil || !to.p.IsRemoved())
}
