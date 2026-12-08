// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

const (
	loginNotLoaded   = "Your character could not be loaded."
	loginDuplicate   = "You are already logged in."
	loginIPBan       = "Your IP is banished!"
	loginSameAccount = "You may only login with one character\nof your account at the same time."
	loginMaintenance = "Gameworld is under maintenance, please re-connect in a while."
)

// AdmissionConfig sets admission worker limits and the services used to check logins.
type AdmissionConfig struct {
	Reader         persist.PlayerAdmissionReader
	Policy         persist.AdmissionPolicyReader
	Resolve        persist.AdmissionIdentityResolver
	Workers        int
	Pending        int
	LuaEpoch       func() uint64
	AccountEpoch   func(uint32) uint64
	WatchAccount   func(uint32)
	UnwatchAccount func(uint32)
	BanAdminName   func(context.Context, uint32) (string, error)
}

type admissionPhase uint8

const (
	admissionPreload admissionPhase = iota
	admissionLoad
	admissionReconnect
)

type admissionVersion struct {
	account, lua, authEpoch, characterEpoch uint64
	groups                                  *datapack.Groups
}

type admissionResult struct {
	identity                        persist.AdmissionRequest
	record                          persist.PlayerRecord
	policy                          persist.AdmissionPolicy
	vipNames                        map[uint32]string
	playerBanAdmin, accountBanAdmin string
	found                           bool
	err                             error
}

type admissionJob struct {
	req     LoginRequest
	phase   admissionPhase
	version admissionVersion
	seq     uint64
	vip     []uint32
	result  admissionResult
	done    chan struct{}
	notify  func()
}

type admissionAttempt struct {
	req           LoginRequest
	client        GameClient
	parent        context.Context
	cancel        context.CancelFunc
	stopWatch     func() bool
	phase         admissionPhase
	version       admissionVersion
	job           *admissionJob
	result        *admissionJob
	admitted      bool
	slot          bool
	bypass        bool
	capacity      uint32
	liveID        uint32
	reconnect     dispatch.EventID
	replacing     bool
	predecessors  []*admissionAttempt
	published     bool
	waitingOwner  bool
	writingOrphan bool
	placing       bool
}

type admissionQueue struct {
	cfg        AdmissionConfig
	vipName    func(uint32, bool) (string, bool)
	jobs       chan *admissionJob
	drained    chan struct{}
	pending    map[SessionClient]*admissionAttempt
	order      []*admissionAttempt
	active     map[*admissionAttempt]*admissionJob
	guidWrites map[uint32]uint64
	writeSeq   uint64
	free       int
	occupied   int
	slots      uint32
	stopped    bool
}

// SetAdmission starts the workers that load admission data off the game queue.
func (g *Game) SetAdmission(cfg AdmissionConfig) {
	cfg.Workers = max(cfg.Workers, 1)
	if cfg.Pending <= 0 {
		cfg.Pending = 128
	}
	q := &admissionQueue{
		cfg: cfg, jobs: make(chan *admissionJob, cfg.Workers), drained: make(chan struct{}),
		pending: make(map[SessionClient]*admissionAttempt), active: make(map[*admissionAttempt]*admissionJob), free: cfg.Workers,
		guidWrites: make(map[uint32]uint64),
	}
	// Use the admission reader's network store, which is safe to use outside the dispatcher.
	if reader, ok := cfg.Reader.(interface {
		GetNameByGUID(uint32, bool) (string, bool)
	}); ok {
		q.vipName = reader.GetNameByGUID
	}
	g.admissions = q
	var workers sync.WaitGroup
	for range cfg.Workers {
		workers.Go(q.work)
	}
	go func() {
		workers.Wait()
		close(q.drained)
	}()
}

func (q *admissionQueue) work() {
	for job := range q.jobs {
		job.result = q.read(job.req, job.phase)
		if q.vipName != nil && job.result.err == nil && job.result.found && job.phase != admissionPreload {
			q.readAdmissionVIPs(job)
		}
		close(job.done)
		job.notify()
	}
}

func (q *admissionQueue) readAdmissionVIPs(job *admissionJob) {
	guids := job.result.record.VIP
	if job.phase == admissionReconnect {
		guids = job.vip
	}
	job.result.vipNames = make(map[uint32]string, len(guids))
	for _, guid := range guids {
		if err := job.req.Ctx.Err(); err != nil {
			job.result.err = err
			return
		}
		if name, ok := q.vipName(guid, false); ok {
			job.result.vipNames[guid] = name
		}
	}
}

func (q *admissionQueue) resolveAdmission(req LoginRequest) (persist.AdmissionRequest, bool, error) {
	if q.cfg.Resolve == nil {
		return persist.AdmissionRequest{}, false, nil
	}
	accountID := req.AccountID
	if req.Mode == LoginManager && req.Name == "Account Manager" {
		accountID = persist.AnyAccount
	}
	if req.NameSource != nil {
		resolver, ok := q.cfg.Resolve.(interface {
			ResolveAdmissionName(context.Context, uint32, string, tools.NameSource) (persist.AdmissionRequest, tools.NameStatus, error)
		})
		if !ok {
			return persist.AdmissionRequest{}, false, errors.New("admission name resolver is unavailable")
		}
		identity, status, err := resolver.ResolveAdmissionName(req.Ctx, accountID, req.Name, *req.NameSource)
		return identity, status == tools.NameFound, err
	}
	return q.cfg.Resolve.ResolveAdmission(req.Ctx, accountID, req.Name)
}

func (q *admissionQueue) read(req LoginRequest, phase admissionPhase) (r admissionResult) {
	if r.err = req.Ctx.Err(); r.err != nil {
		return r
	}
	r.identity = req.Identity
	if req.NameSource != nil {
		if r.identity.GUID == 0 {
			return r
		}
		// Recheck that the wire selector still selects the authenticated row.
		identity, found, err := q.resolveAdmission(req)
		if err != nil || !found || identity != r.identity {
			r.err = err
			return r
		}
	}
	switch phase {
	case admissionPreload:
		if r.identity.GUID == 0 {
			r.identity, r.found, r.err = q.resolveAdmission(req)
			if r.err != nil || !r.found {
				r.identity = persist.AdmissionRequest{}
				return r
			}
			if r.err = req.Ctx.Err(); r.err != nil {
				return r
			}
		}
		r.record, r.found, r.err = q.cfg.Reader.PreloadAdmission(req.Ctx, r.identity)
	case admissionLoad:
		r.record, r.found, r.err = q.cfg.Reader.LoadAdmission(req.Ctx, r.identity)
	case admissionReconnect:
		if req.NameSource != nil {
			r.found = r.identity.GUID != 0
		} else if q.cfg.Resolve != nil {
			identity, found, err := q.cfg.Resolve.ResolveAdmission(req.Ctx, req.Identity.AccountID, req.Identity.Name)
			r.found, r.err = found && identity == req.Identity, err
		}
	}
	if r.err == nil && r.found {
		r.policy, r.err = q.cfg.Policy.ReadAdmissionPolicy(req.Ctx, persist.AdmissionPolicyQuery{
			Character: r.identity, AuthAccountID: req.AccountID, IP: req.IP, IPMask: persist.MaskAll,
		})
		if r.policy.CharacterMissing {
			r.found = false
			return r
		}
	}
	if r.err == nil && q.cfg.BanAdminName != nil && !r.policy.IPBanned {
		if id := r.policy.AccountBan.AdminID; r.policy.AccountBanned && !r.policy.CannotBeBanned && id != 0 {
			r.accountBanAdmin, r.err = q.cfg.BanAdminName(req.Ctx, id)
		} else if id := r.policy.PlayerBan.AdminID; r.policy.PlayerBanFound && id != 0 {
			r.playerBanAdmin, r.err = q.cfg.BanAdminName(req.Ctx, id)
		}
	}
	return r
}

func admissionTransportClosing(client SessionClient) bool {
	transport, ok := client.(interface{ Closing() bool })
	return ok && transport.Closing()
}

func admissionEnded(req LoginRequest, client SessionClient) bool {
	if admissionTransportClosing(client) {
		return true
	}
	if req.Ctx != nil && req.Ctx.Err() != nil {
		if errors.Is(req.Ctx.Err(), context.DeadlineExceeded) {
			client.DisconnectClient(0x14, loginNotLoaded)
		}
		return true
	}
	return false
}

// CancelLogin cancels the pending admission for a session.
func (g *Game) CancelLogin(client SessionClient) {
	g.assertOnQueue("CancelLogin")
	if q := g.admissions; q != nil {
		if a := q.pending[client]; a != nil {
			g.endAdmission(a)
			g.pumpAdmissions()
		}
	}
}

// StopAdmissions rejects new admissions and cancels pending attempts.
func (g *Game) StopAdmissions() {
	if q := g.admissions; q != nil && !q.stopped {
		g.assertOnQueue("StopAdmissions")
		q.stopped = true
		g.rejectAdmissions("")
		clear(q.active)
		clear(q.guidWrites)
		q.free, q.occupied = q.cfg.Workers, 0
		close(q.jobs)
	}
}

func (g *Game) wakeAdmissions() {
	if q := g.admissions; q != nil && !q.stopped && len(q.order) != 0 && g.queue != nil {
		g.queue.Post(g.pumpAdmissions)
	}
}

// DrainAdmissions waits for stopped admission workers to finish or for ctx to expire.
func (g *Game) DrainAdmissions(ctx context.Context) error {
	if q := g.admissions; q != nil {
		select {
		case <-q.drained:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (g *Game) rejectAdmissions(message string) {
	if q := g.admissions; q != nil {
		for len(q.order) > 0 {
			a := q.order[0]
			if !admissionEnded(a.req, a.client) {
				if message == "" {
					a.client.Disconnect()
				} else {
					a.client.DisconnectClient(0x14, message)
				}
			}
			g.endAdmission(a)
		}
	}
}

func (g *Game) endAdmission(a *admissionAttempt) {
	q := g.admissions
	delete(q.pending, a.client)
	i := slices.Index(q.order, a)
	q.order = slices.Delete(q.order, i, i+1)
	a.stopWatch()
	a.cancel()
	if unwatch := q.cfg.UnwatchAccount; unwatch != nil {
		unwatch(a.req.AccountID)
		trackAdmissionCharacterAccount(a.req, unwatch)
	}
	a.result = nil
	a.predecessors = nil
	if a.job == nil {
		q.occupied--
	}
	if a.slot {
		q.slots--
	}
	if a.reconnect != 0 {
		g.stopEvent(a.reconnect)
	}
	if a.replacing {
		if p := g.livePlayer(a.liveID); p != nil {
			p.pendingReconnects--
			p.isConnecting = p.pendingReconnects != 0
		}
	}
}

func refuseLogin(req LoginRequest, client GameClient, message string) {
	if !admissionEnded(req, client) {
		client.DisconnectClient(0x14, message)
	}
}

func (g *Game) refuseAdmission(a *admissionAttempt, message string) {
	refuseLogin(a.req, a.client, message)
	g.endAdmission(a)
}

// WaitForAdmissionReads lets a queue-owned Lua transaction take its turn before opening SQL.
func (g *Game) WaitForAdmissionReads() {
	if q := g.admissions; q != nil && g.queue != nil && g.queue.OnQueue() {
		for _, job := range q.active {
			<-job.done
		}
	}
}
