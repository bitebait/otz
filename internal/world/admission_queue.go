// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func (g *Game) requestAdmission(req LoginRequest, client GameClient) {
	q := g.admissions
	g.assertOnQueue("Login")
	if admissionEnded(req, client) {
		return
	}
	if q.stopped || g.curState() == GAMESTATE_SHUTDOWN {
		client.Disconnect()
		return
	}
	if !g.loginStateAllows(client) {
		return
	}
	if q.pending[client] != nil {
		return
	}
	a := &admissionAttempt{req: req, client: client}
	if req.Identity.GUID != 0 && !g.routeAdmission(a) {
		return
	}
	if q.occupied >= q.cfg.Pending || g.queue == nil {
		refuseLogin(req, client, loginNotLoaded)
		return
	}
	if req.Identity.GUID == 0 {
		// An earlier pending login can publish before this identity is known.
		a.predecessors = slices.Clone(q.order)
	}
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	a.parent = ctx
	a.req.Ctx, a.cancel = context.WithCancel(ctx)
	if watch := q.cfg.WatchAccount; watch != nil {
		watch(req.AccountID)
		trackAdmissionCharacterAccount(req, watch)
	}
	q.pending[client] = a
	q.order = append(q.order, a)
	q.occupied++
	a.stopWatch = context.AfterFunc(a.req.Ctx, func() {
		g.queue.Post(func() {
			if q.pending[client] == a {
				g.pumpAdmissions()
			}
		})
	})
	g.pumpAdmissions()
}

func trackAdmissionCharacterAccount(req LoginRequest, track func(uint32)) {
	if req.Identity.GUID != 0 && req.Identity.AccountID != req.AccountID {
		track(req.Identity.AccountID)
	}
}

func (g *Game) literalManager(req LoginRequest) bool {
	return req.Name == "Account Manager" && req.Identity.Name == req.Name &&
		g.cfgBool(config.AccountManager)
}

func (g *Game) admissionIdentityAllowed(req LoginRequest) bool {
	return g.literalManager(req) || req.Mode != LoginManager && req.AccountID == req.Identity.AccountID
}

func (g *Game) routeAdmission(a *admissionAttempt) bool {
	req, client := a.req, a.client
	if req.Identity.GUID == 0 || !admissionNameMatches(req) || !g.admissionIdentityAllowed(req) {
		refuseLogin(req, client, loginNotLoaded)
		return false
	}
	a.phase = admissionPreload
	if g.literalManager(req) {
		if g.managerTemplateHasAssets(req.Identity.GUID) {
			refuseLogin(req, client, loginDuplicate)
			return false
		}
		return true
	}
	if g.earlierAdmissionForGUID(a) {
		refuseLogin(req, client, loginDuplicate)
		return false
	}
	for _, other := range a.predecessors {
		if other.published && other.req.Identity.GUID == req.Identity.GUID {
			refuseLogin(req, client, loginDuplicate)
			return false
		}
	}
	a.waitingOwner = g.sessionOwnerReserved(durableKey{id: req.Identity.GUID})
	if a.waitingOwner {
		return true
	}
	if p := g.playerByGUID(req.Identity.GUID); p != nil {
		if !admissionMatches(p, req) || p.client != nil && !g.cfgBool(config.ReplaceKickOnLogin) {
			refuseLogin(req, client, loginDuplicate)
			return false
		}
		a.phase, a.liveID = admissionReconnect, p.id
	}
	return true
}

func (g *Game) earlierAdmissionForGUID(a *admissionAttempt) bool {
	for _, other := range g.admissions.order {
		if other == a {
			break
		}
		if other.req.Identity.GUID == a.req.Identity.GUID {
			return true
		}
	}
	return false
}

func admissionNameMatches(req LoginRequest) bool {
	source := tools.NameSourceInternal
	if req.NameSource != nil {
		source = *req.NameSource
	}
	_, status, err := tools.ResolveName(source, req.Name, []tools.NameCandidate{
		{GUID: req.Identity.GUID, Name: req.Identity.Name},
	})
	return err == nil && status == tools.NameFound
}

func admissionMatches(p *Player, req LoginRequest) bool {
	if p == nil || p.guid != req.Identity.GUID || p.accountID != req.Identity.AccountID ||
		p.IsAccountManager() && p.authAccountID != req.AccountID {
		return false
	}
	if p.acctManager == managerNamelock {
		name := p.manager.oldName
		if p.manager.renamedTo != "" {
			name = p.manager.renamedTo
		}
		return name == req.Identity.Name || req.NameSource == nil && strings.EqualFold(name, req.Identity.Name)
	}
	return p.name == req.Identity.Name || req.NameSource == nil && strings.EqualFold(p.name, req.Identity.Name)
}

func (g *Game) admissionVersion(a *admissionAttempt) admissionVersion {
	v := a.version
	v.groups = g.Groups
	cfg := &g.admissions.cfg
	if cfg.LuaEpoch != nil {
		v.lua = cfg.LuaEpoch()
	}
	if cfg.AccountEpoch != nil {
		v.authEpoch = cfg.AccountEpoch(a.req.AccountID)
		if a.phase != admissionPreload && a.req.Identity.AccountID != a.req.AccountID {
			v.characterEpoch = cfg.AccountEpoch(a.req.Identity.AccountID)
		}
	}
	return v
}

func (g *Game) admissionWrote(guids ...uint32) {
	if q := g.admissions; q != nil && len(q.order) != 0 {
		for _, guid := range guids {
			q.writeSeq++
			q.guidWrites[guid] = q.writeSeq
		}
	}
}

func (q *admissionQueue) pruneAdmissionWrites() {
	if len(q.guidWrites) == 0 {
		return
	}
	seq := q.writeSeq
	for _, job := range q.active {
		seq = min(seq, job.seq)
	}
	for _, a := range q.order {
		if a.result != nil {
			seq = min(seq, a.result.seq)
		}
	}
	for guid, written := range q.guidWrites {
		if written <= seq {
			delete(q.guidWrites, guid)
		}
	}
}

func (g *Game) admissionWroteAccount(ids ...uint32) {
	if q := g.admissions; q != nil {
		for _, a := range q.order {
			if slices.Contains(ids, a.req.AccountID) || slices.Contains(ids, a.req.Identity.AccountID) {
				a.version.account++
			}
		}
	}
}

func (g *Game) pumpAdmissions() {
	q := g.admissions
	if q == nil {
		return
	}
	defer q.pruneAdmissionWrites()
	for !q.stopped && len(q.order) != 0 {
		state := g.curState()
		if g.loginPersistenceFailed() || state == GAMESTATE_SHUTDOWN {
			g.rejectAdmissions("")
			return
		}
		if state == GAMESTATE_MAINTAIN {
			g.rejectAdmissions(loginMaintenance)
			return
		}
		ready := g.advanceAdmissions(q)
		g.dispatchAdmissionReads(q)
		if ready == nil {
			return
		}
		// Publication removes the attempt or consumes its result.
		g.publishAdmission(ready)
		g.dispatchAdmissionReads(q)
	}
}

func (g *Game) advanceAdmissions(q *admissionQueue) *admissionAttempt {
	canTriage, canPlace := true, true
	for _, a := range slices.Clone(q.order) {
		if q.pending[a.client] != a {
			continue
		}
		if admissionEnded(a.req, a.client) {
			g.endAdmission(a)
			continue
		}
		if a.phase == admissionPreload && g.literalManager(a.req) && g.managerTemplateHasAssets(a.req.Identity.GUID) {
			g.refuseAdmission(a, loginDuplicate)
			continue
		}
		if (a.admitted || canTriage) && g.advanceAdmission(a, canPlace) {
			// Publication can invalidate later results through OnLogin.
			return a
		}
		if q.pending[a.client] == a && a.phase != admissionReconnect {
			canTriage = canTriage && a.admitted
			canPlace = false
		}
	}
	return nil
}

func (g *Game) dispatchAdmissionReads(q *admissionQueue) {
	if q.stopped || g.luaSaveBusy() {
		return
	}
	for _, a := range q.order {
		if q.free == 0 {
			break
		}
		if g.literalManager(a.req) && g.earlierAdmissionForGUID(a) {
			continue
		}
		if a.job == nil && a.result == nil && a.reconnect == 0 && !a.waitingOwner && !a.writingOrphan && !a.placing &&
			!g.sessionOwnerReserved(durableKey{id: a.req.Identity.GUID}) && !g.rentReservesPlayer(a.req.Identity.GUID, a.req.Name) {
			g.startAdmissionRead(a)
		}
	}
}

func (g *Game) startAdmissionRead(a *admissionAttempt) {
	q := g.admissions
	job := &admissionJob{req: a.req, phase: a.phase, version: g.admissionVersion(a), seq: q.writeSeq, done: make(chan struct{})}
	if a.phase == admissionReconnect && q.vipName != nil {
		if p := g.livePlayer(a.liveID); p != nil {
			job.vip = p.VIPList()
		}
	}
	job.notify = func() {
		g.queue.Post(func() { g.admissionDone(a, job) })
	}
	a.job = job
	q.active[a] = job
	q.free--
	q.jobs <- job
}

func (g *Game) admissionDone(a *admissionAttempt, job *admissionJob) {
	q := g.admissions
	if q.stopped {
		return
	}
	<-job.done
	delete(q.active, a)
	q.free++
	a.job = nil
	if q.pending[a.client] != a {
		q.occupied--
	} else if job.phase == a.phase {
		a.result = job
	}
	g.pumpAdmissions()
}

func (g *Game) retryStaleAdmission(a *admissionAttempt) bool {
	job := a.result
	if g.admissions.guidWrites[job.result.identity.GUID] <= job.seq && job.version == g.admissionVersion(a) {
		return false
	}
	a.result = nil
	if a.phase == admissionLoad {
		a.phase = admissionPreload
	}
	return true
}

func (g *Game) routeResolvedAdmission(a *admissionAttempt, identity persist.AdmissionRequest) bool {
	a.req.Identity = identity
	if watch := g.admissions.cfg.WatchAccount; watch != nil {
		trackAdmissionCharacterAccount(a.req, watch)
	}
	routed := g.routeAdmission(a)
	a.predecessors = nil
	if !routed {
		g.endAdmission(a)
		return false
	}
	if !g.literalManager(a.req) {
		order := g.admissions.order
		for _, later := range slices.Clone(order[slices.Index(order, a)+1:]) {
			if later.req.Identity.GUID == identity.GUID {
				g.refuseAdmission(later, loginDuplicate)
			}
		}
	}
	if a.phase == admissionReconnect {
		a.result = nil
		return false
	}
	return true
}

func (g *Game) advanceAdmission(a *admissionAttempt, canPlace bool) bool {
	if a.placing || a.writingOrphan || g.sessionOwnerReserved(durableKey{id: a.req.Identity.GUID}) ||
		g.cfgBool(config.OnePlayerOnAccount) && g.sessionAccountReserved(a.req.AccountID) {
		return false
	}
	if a.waitingOwner {
		a.result = nil
		if !g.routeAdmission(a) {
			g.endAdmission(a)
		}
		return false
	}
	if a.phase == admissionReconnect && g.livePlayer(a.liveID) == nil {
		if a.reconnect != 0 {
			g.stopEvent(a.reconnect)
			a.reconnect = 0
		}
		a.holdReconnect = false
		a.result, a.liveID, a.replacing = nil, 0, false
		if !g.routeAdmission(a) {
			g.endAdmission(a)
		}
		return false
	}
	if a.result == nil || g.retryStaleAdmission(a) {
		return false
	}
	job := a.result
	if a.req.Identity.GUID == 0 && job.result.identity.GUID != 0 && !g.routeResolvedAdmission(a, job.result.identity) {
		return false
	}
	if job.result.err != nil || !job.result.found {
		g.refuseAdmission(a, loginNotLoaded)
		return false
	}
	switch a.phase {
	case admissionPreload:
		if g.literalManager(a.req) && g.earlierAdmissionForGUID(a) {
			return false
		}
		// A session still on the map owns this GUID. Writing the orphan would replace it and clear its debt.
		if orphan, ok := g.saves.durable.orphans[a.req.Identity.GUID]; ok && !g.playerOnMap(a.req.Identity.GUID) {
			if g.saves.inFlight != nil || g.rentReserved() || g.luaSaveBusy() {
				return false
			}
			if g.saves.ordered != nil {
				guid := a.req.Identity.GUID
				snapshot := func() (persist.TransferPlayer, bool) {
					photo, ok := g.saves.durable.orphans[guid]
					return photo.tp, ok && !g.playerOnMap(guid)
				}
				finish := func(outcome persist.WorldSaveOutcome) {
					a.writingOrphan = false
					if g.admissions.pending[a.client] != a {
						return
					}
					if outcome == persist.WorldSaveCommitted {
						g.retryStaleAdmission(a)
					} else {
						g.refuseAdmission(a, loginNotLoaded)
					}
				}
				a.writingOrphan = g.queueOwnerTransfer(guid, a.req.AccountID, 0, false, snapshot, finish)
				return false
			}
			if g.storeOwners(logoutCommits, orphan.tp) == persist.WorldSaveCommitted {
				// Retire the old read before the dispatcher looks for more work.
				g.retryStaleAdmission(a)
			} else {
				g.refuseAdmission(a, loginNotLoaded)
			}
			return false
		}
		profile := g.checkAdmission(a, &job.result.record, nil, job.result)
		if g.admitLogin(a, profile) {
			a.result = nil
			a.phase = admissionLoad
		}
	case admissionLoad, admissionReconnect:
		return (canPlace || a.phase == admissionReconnect) && g.saves.inFlight == nil && !g.rentReserved() && !g.luaSaveBusy()
	}
	return false
}

func (g *Game) admissionAccountOccupied(a *admissionAttempt) bool {
	for _, p := range g.playerOrder {
		if p.authAccountID == a.req.AccountID && p.guid != a.req.Identity.GUID && !p.IsRemoved() {
			return true
		}
	}
	for _, other := range g.admissions.order {
		if other != a && other.admitted && other.req.AccountID == a.req.AccountID &&
			other.req.Identity.GUID != a.req.Identity.GUID {
			return true
		}
	}
	return false
}

func (g *Game) admitLogin(a *admissionAttempt, p admissionProfile) bool {
	if p.refusal != "" {
		g.refuseAdmission(a, p.refusal)
		return false
	}
	q := g.admissions
	capacity := g.loginCapacity()
	lostCapacity := capacity < a.capacity && uint32(len(g.playerOrder))+q.slots > capacity
	if !a.admitted || !p.bypass && (a.bypass || lostCapacity) {
		reserved := q.slots
		if a.slot {
			reserved--
		}
		if slot, retry := g.waitForLoginProfile(p.name, a.req.IP, p.premium, p.bypass, reserved); slot != 0 {
			if !admissionEnded(a.req, a.client) {
				a.client.SendWaitingList(slot, retry)
			}
			g.endAdmission(a)
			return false
		}
	}
	if !a.slot {
		q.slots++
		a.slot = true
	}
	a.admitted, a.bypass, a.capacity = true, p.bypass, capacity
	return true
}
