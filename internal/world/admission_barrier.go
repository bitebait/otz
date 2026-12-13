// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/persist"
)

const loginAdmissionClosed = "The server is not accepting new connections right now."

const (
	admissionProtocolVersion uint8 = 1
	admissionTTLMin                = time.Millisecond
	admissionTTLMax                = 60 * time.Second
)

// AdmissionService is the classification of one accepted connection.
type AdmissionService uint8

const (
	AdmissionUnclassified AdmissionService = iota
	AdmissionList
	AdmissionLogin
	AdmissionGame
)

const (
	AdmissionStateOpen    = "open"
	AdmissionStateClosed  = "closed"
	AdmissionStateProbe   = "probe"
	AdmissionDrainPending = "pending"
	AdmissionDrainDrained = "drained"
	AdmissionDrainFailed  = "failed"
)

// AdmissionControl is one fence command. State ignores boot and numbers; mutations require this boot and epoch.
type AdmissionControl struct {
	Op          string
	Boot        string
	Epoch       uint64
	Lease       uint64
	TTL         time.Duration
	Online      uint64
	OnlineKnown bool
}

// AdmissionStatus is the fence observed on the same queue pass as the command.
type AdmissionStatus struct {
	V           uint8
	Boot        string
	Epoch       uint64
	Lease       uint64
	State       string
	PublicDrain string
	ProbeDrain  string
	Established uint64
	OK          bool
	Err         error
}

var errAdmissionControl = errors.New("admission control")

type admissionFence uint8

const (
	admissionFenceClosed admissionFence = iota
	admissionFenceOpen
	admissionFenceProbe
)

func (s admissionFence) label() string {
	switch s {
	case admissionFenceOpen:
		return AdmissionStateOpen
	case admissionFenceProbe:
		return AdmissionStateProbe
	default:
		return AdmissionStateClosed
	}
}

type grantIdentity struct {
	boot  string
	epoch uint64
	lease uint64
}

type ticketPhase uint8

const (
	ticketLive ticketPhase = iota
	ticketSettled
	ticketFailed
)

// An admission ticket stays until its last effect is published. Closing the transport, or an empty queue, does not retire it.
type admissionTicket struct {
	id                 uint64
	client             SessionClient
	service            AdmissionService
	private            bool
	identity           grantIdentity
	epoch              uint64
	phase              ticketPhase
	revoked            bool
	published          bool
	finished           bool
	attemptEnded       bool
	presenceHeld       bool
	compensationQueued bool
	transportClosed    bool
	removed            bool
	failed             bool
	pending            int
	session            uint32
}

type directReplacement struct {
	player uint32
	owner  SessionClient
	client GameClient
	req    LoginRequest
	event  dispatch.EventID
}

type admissionBarrier struct {
	boot         string
	epoch        uint64
	sessionCut   uint64
	cutFixed     bool
	state        admissionFence
	publicDrain  string
	probeDrain   string
	publicFailed bool
	probeFailed  bool
	grant        grantIdentity
	draining     grantIdentity
	grantCleanup bool
	grantEvent   dispatch.EventID
	// expireGrantTask keeps the closure so a missed StopEvent still matches this deadline.
	expireGrantTask func()
	now             func() time.Time
	onInvalid       func(boot string, epoch, lease uint64)
	nextID          uint64
	tickets         map[uint64]*admissionTicket
	byClient        map[SessionClient]*admissionTicket
	established     map[uint32]struct{}
	probeSessions   map[uint32]grantIdentity
	listeners       map[grantIdentity]int
	direct          map[uint32]*directReplacement
	// publishedIDs keeps a retired ticket until its session leaves. Viewers are keyed by connection.
	publishedIDs       map[uint64]uint32
	publishedBySession map[uint32][]uint64
	publishedClients   map[SessionClient]uint64
}

func (b *admissionBarrier) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

func (g *Game) barrierOn() bool { return g != nil && g.barrier != nil }

// EnableAdmissionBarrier turns on the optional fence, closed. Nil now uses time.Now for grant deadlines.
func (g *Game) EnableAdmissionBarrier(boot string, now func() time.Time) error {
	g.assertOnQueue("EnableAdmissionBarrier")
	if boot == "" {
		return fmt.Errorf("admission boot is empty: %w", errAdmissionControl)
	}
	if g.barrier != nil {
		return fmt.Errorf("admission control is already enabled: %w", errAdmissionControl)
	}
	b := &admissionBarrier{
		boot: boot, epoch: 1, state: admissionFenceClosed,
		publicDrain: AdmissionDrainDrained, probeDrain: AdmissionDrainDrained,
		cutFixed: true, grantCleanup: true, now: now,
		tickets:            make(map[uint64]*admissionTicket),
		byClient:           make(map[SessionClient]*admissionTicket),
		established:        make(map[uint32]struct{}),
		probeSessions:      make(map[uint32]grantIdentity),
		listeners:          make(map[grantIdentity]int),
		direct:             make(map[uint32]*directReplacement),
		publishedIDs:       make(map[uint64]uint32),
		publishedBySession: make(map[uint32][]uint64),
		publishedClients:   make(map[SessionClient]uint64),
	}
	g.barrier = b
	for _, p := range g.playerOrder {
		if p != nil && !p.IsRemoved() && p.client != nil {
			b.established[p.id] = struct{}{}
		}
	}
	return nil
}

// SetAdmissionGrantCleanup schedules work after a grant identity is invalidated. It runs on the game queue.
func (g *Game) SetAdmissionGrantCleanup(fn func(boot string, epoch, lease uint64)) {
	g.assertOnQueue("SetAdmissionGrantCleanup")
	if g.barrierOn() {
		g.barrier.onInvalid = fn
	}
}

// ApplyAdmissionControl runs one command and returns the cut it observed.
func (g *Game) ApplyAdmissionControl(cmd AdmissionControl) AdmissionStatus {
	g.assertOnQueue("ApplyAdmissionControl")
	if !g.barrierOn() {
		return AdmissionStatus{Err: fmt.Errorf("admission control is not enabled: %w", errAdmissionControl)}
	}
	switch cmd.Op {
	case "state":
		return g.barrierStatus(true)
	case "close":
		return g.closeAdmissionFence(cmd)
	case "grant":
		return g.grantAdmission(cmd)
	case "revoke":
		return g.revokeAdmission(cmd)
	case "open":
		return g.openAdmissionFence(cmd)
	default:
		status := g.barrier.snapshot()
		status.Err = fmt.Errorf("admission operation is unknown: %w", errAdmissionControl)
		return status
	}
}

func (g *Game) barrierStatus(ok bool) AdmissionStatus {
	status := g.barrier.snapshot()
	status.OK = ok && status.Err == nil
	return status
}

func (b *admissionBarrier) snapshot() AdmissionStatus {
	return AdmissionStatus{
		V: admissionProtocolVersion, Boot: b.boot, Epoch: b.epoch, Lease: b.grant.lease,
		State: b.state.label(), PublicDrain: b.publicDrain, ProbeDrain: b.probeDrain,
		Established: uint64(len(b.established)),
	}
}

func (g *Game) requireCommandEpoch(cmd AdmissionControl) error {
	b := g.barrier
	if cmd.Boot != b.boot || cmd.Epoch != b.epoch {
		return fmt.Errorf("admission identity does not match: %w", errAdmissionControl)
	}
	return nil
}

func (g *Game) closeAdmissionFence(cmd AdmissionControl) AdmissionStatus {
	if err := g.requireCommandEpoch(cmd); err != nil {
		status := g.barrier.snapshot()
		status.Err = err
		return status
	}
	b := g.barrier
	if b.state == admissionFenceOpen {
		b.epoch++
		if issued := g.saves.session.issued; issued > b.sessionCut {
			b.sessionCut = issued
		}
		b.cutFixed = true
		b.state = admissionFenceClosed
	}
	g.revokeUnpublishedPublic()
	g.recomputeDrains()
	return g.barrierStatus(b.state != admissionFenceOpen)
}

func (g *Game) revokeUnpublishedPublic() {
	for _, ticket := range g.barrier.tickets {
		if ticket.private || ticket.published || ticket.phase != ticketLive {
			continue
		}
		ticket.revoked = true
	}
}

func (g *Game) openAdmissionFence(cmd AdmissionControl) AdmissionStatus {
	if err := g.requireCommandEpoch(cmd); err != nil {
		status := g.barrier.snapshot()
		status.Err = err
		return status
	}
	b := g.barrier
	status := b.snapshot()
	if b.state != admissionFenceClosed || b.grant.lease != 0 || b.publicFailed || b.probeFailed ||
		b.publicDrain != AdmissionDrainDrained || b.probeDrain != AdmissionDrainDrained {
		status.Err = fmt.Errorf("admission cannot open: %w", errAdmissionControl)
		return status
	}
	b.state = admissionFenceOpen
	b.cutFixed = false
	g.recomputeDrains()
	return g.barrierStatus(true)
}

func (g *Game) grantAdmission(cmd AdmissionControl) AdmissionStatus {
	if err := g.requireCommandEpoch(cmd); err != nil {
		status := g.barrier.snapshot()
		status.Err = err
		return status
	}
	b := g.barrier
	status := b.snapshot()
	if cmd.TTL < admissionTTLMin || cmd.TTL > admissionTTLMax || cmd.Lease == 0 || cmd.Lease <= b.grant.lease && b.grant.lease != 0 {
		status.Err = fmt.Errorf("admission grant was rejected: %w", errAdmissionControl)
		return status
	}
	if cmd.Lease <= b.draining.lease && b.draining.lease != 0 {
		status.Err = fmt.Errorf("admission lease cannot return: %w", errAdmissionControl)
		return status
	}
	if b.state != admissionFenceClosed || b.publicDrain != AdmissionDrainDrained || b.probeDrain != AdmissionDrainDrained ||
		b.publicFailed || b.probeFailed || b.grant.lease != 0 {
		status.Err = fmt.Errorf("admission is not ready for a grant: %w", errAdmissionControl)
		return status
	}
	id := grantIdentity{boot: b.boot, epoch: b.epoch, lease: cmd.Lease}
	deadline := b.clock().Add(cmd.TTL)
	b.grant = id
	b.state = admissionFenceProbe
	b.grantCleanup = false
	fire := func() { g.expireGrant(id, deadline) }
	event := g.addEvent(cmd.TTL, fire)
	if event == 0 {
		b.grant = grantIdentity{}
		b.state = admissionFenceClosed
		b.grantCleanup = true
		status.Err = fmt.Errorf("admission grant timer was not armed: %w", errAdmissionControl)
		return status
	}
	b.grantEvent = event
	b.expireGrantTask = fire
	g.recomputeDrains()
	return g.barrierStatus(true)
}

func (g *Game) expireGrant(id grantIdentity, deadline time.Time) {
	b := g.barrier
	if b == nil || b.grant != id {
		return
	}
	// The scheduler can fire before the grant clock. Rearm the remainder and keep the handle.
	if remaining := deadline.Sub(b.clock()); remaining >= time.Millisecond && b.expireGrantTask != nil {
		if event := g.addEvent(remaining, b.expireGrantTask); event != 0 {
			b.grantEvent = event
			return
		}
	}
	g.invalidateGrant(id)
}

func (g *Game) revokeAdmission(cmd AdmissionControl) AdmissionStatus {
	if err := g.requireCommandEpoch(cmd); err != nil {
		status := g.barrier.snapshot()
		status.Err = err
		return status
	}
	b := g.barrier
	id := grantIdentity{boot: b.boot, epoch: b.epoch, lease: cmd.Lease}
	if b.grant.lease == 0 && b.draining == id {
		return g.revokeQuery(cmd)
	}
	if b.grant != id {
		status := b.snapshot()
		status.Err = fmt.Errorf("admission lease is not current: %w", errAdmissionControl)
		return status
	}
	g.invalidateGrant(id)
	return g.revokeQuery(cmd)
}

func (g *Game) revokeQuery(cmd AdmissionControl) AdmissionStatus {
	status := g.barrier.snapshot()
	// A missing read is not a fresh zero. OnlineKnown separates the two.
	if g.barrier.probeDrain != AdmissionDrainDrained || !cmd.OnlineKnown || cmd.Online != 0 {
		return status
	}
	status.OK = true
	return status
}

// invalidateGrant drops the identity before any cleanup hook runs.
func (g *Game) invalidateGrant(id grantIdentity) {
	b := g.barrier
	if b.grant == id {
		if b.grantEvent != 0 {
			g.stopEvent(b.grantEvent)
			b.grantEvent = 0
		}
		b.grant = grantIdentity{}
		if b.state == admissionFenceProbe {
			b.state = admissionFenceClosed
		}
	}
	b.draining = id
	b.grantCleanup = false
	delete(b.listeners, id)
	for _, ticket := range b.tickets {
		if ticket.private && ticket.identity == id && ticket.phase == ticketLive {
			ticket.revoked = true
		}
	}
	g.recomputeDrains()
	if b.onInvalid != nil {
		b.onInvalid(id.boot, id.epoch, id.lease)
	}
}

// OpenAdmissionTicket records one accepted connection that already has a client. The id is unique for this boot.
func (g *Game) OpenAdmissionTicket(client SessionClient, service AdmissionService, private bool) (uint64, error) {
	g.assertOnQueue("OpenAdmissionTicket")
	if client == nil || !g.barrierOn() || service > AdmissionGame {
		return 0, fmt.Errorf("admission ticket: %w", errAdmissionControl)
	}
	if g.barrier.byClient[client] != nil {
		return 0, fmt.Errorf("admission ticket already exists: %w", errAdmissionControl)
	}
	return g.admitTicket(client, service, private).id, nil
}

// OpenUnboundAdmissionTicket records one connection before a client exists, with the same epoch and grant rules, unclassified until bind.
func (g *Game) OpenUnboundAdmissionTicket(private bool) (uint64, error) {
	g.assertOnQueue("OpenUnboundAdmissionTicket")
	if !g.barrierOn() {
		return 0, fmt.Errorf("admission ticket: %w", errAdmissionControl)
	}
	return g.admitTicket(nil, AdmissionUnclassified, private).id, nil
}

// BindAdmissionClient attaches the client for an open ticket. The same pair may bind again; a nil, dead, or other client fails.
func (g *Game) BindAdmissionClient(id uint64, client SessionClient) error {
	g.assertOnQueue("BindAdmissionClient")
	if client == nil {
		return fmt.Errorf("admission ticket %d: %w", id, errAdmissionControl)
	}
	ticket, err := g.liveTicket(id)
	if err != nil {
		return err
	}
	if ticket.client == client {
		g.barrier.byClient[client] = ticket
		return nil
	}
	if ticket.client != nil || g.barrier.byClient[client] != nil {
		return fmt.Errorf("admission ticket %d: %w", id, errAdmissionControl)
	}
	ticket.client = client
	g.barrier.byClient[client] = ticket
	return nil
}

// AdmissionTicketCurrent reports whether this id may still attempt a login. A ticket with no client stays current while its epoch or grant is valid.
func (g *Game) AdmissionTicketCurrent(id uint64) bool {
	g.assertOnQueue("AdmissionTicketCurrent")
	return g.ticketCurrent(g.ticketForID(id))
}

// AdmissionTicketPublished stays true after the ticket is retired, until that session leaves.
func (g *Game) AdmissionTicketPublished(id uint64) bool {
	g.assertOnQueue("AdmissionTicketPublished")
	if !g.barrierOn() {
		return false
	}
	_, ok := g.barrier.publishedIDs[id]
	return ok
}

func (g *Game) admitTicket(client SessionClient, service AdmissionService, private bool) *admissionTicket {
	b := g.barrier
	b.nextID++
	ticket := &admissionTicket{
		id: b.nextID, client: client, service: service, private: private,
		epoch: b.epoch, phase: ticketLive,
	}
	if private {
		ticket.identity = b.grant
		if b.state != admissionFenceProbe || b.grant.lease == 0 {
			ticket.revoked = true
		}
	} else if b.state != admissionFenceOpen {
		ticket.revoked = true
	}
	b.tickets[ticket.id] = ticket
	if client != nil {
		b.byClient[client] = ticket
	}
	g.recomputeDrains()
	return ticket
}

// ClassifyAdmissionTicket narrows a connection that was accepted before protocol selection.
func (g *Game) ClassifyAdmissionTicket(id uint64, service AdmissionService) error {
	g.assertOnQueue("ClassifyAdmissionTicket")
	ticket, err := g.liveTicket(id)
	if err != nil {
		return err
	}
	if service > AdmissionGame {
		return fmt.Errorf("admission ticket %d: %w", id, errAdmissionControl)
	}
	ticket.service = service
	return nil
}

// FinishAdmissionTicket publishes the caller's final result for a ticket with no further effect.
func (g *Game) FinishAdmissionTicket(id uint64, outcome persist.WorldSaveOutcome, persistent bool) error {
	g.assertOnQueue("FinishAdmissionTicket")
	ticket, err := g.liveTicket(id)
	if err != nil {
		return err
	}
	ticket.finished = true
	if outcome == persist.WorldSaveIndeterminate || persistent && outcome != persist.WorldSaveCommitted {
		g.failTicket(ticket)
		return nil
	}
	g.settleTicket(ticket)
	return nil
}

// NoteAdmissionTransportClosed records a closed stream. That fact alone does not retire the ticket.
func (g *Game) NoteAdmissionTransportClosed(client SessionClient) {
	g.assertOnQueue("NoteAdmissionTransportClosed")
	if ticket := g.ticketFor(client); ticket != nil {
		ticket.transportClosed = true
		g.recomputeDrains()
	}
}

// AdmissionTicketOpen reports whether the ticket is still waiting for a published effect.
func (g *Game) AdmissionTicketOpen(id uint64) bool {
	g.assertOnQueue("AdmissionTicketOpen")
	ticket := g.ticketForID(id)
	return ticket != nil && ticket.phase == ticketLive
}

// ConfirmGrantCleanup records that the grant's streams, listeners and paths are gone.
func (g *Game) ConfirmGrantCleanup(boot string, epoch, lease uint64) error {
	g.assertOnQueue("ConfirmGrantCleanup")
	if !g.barrierOn() {
		return fmt.Errorf("admission control is not enabled: %w", errAdmissionControl)
	}
	id := grantIdentity{boot: boot, epoch: epoch, lease: lease}
	if g.barrier.draining != id {
		return fmt.Errorf("admission cleanup does not match the grant: %w", errAdmissionControl)
	}
	g.barrier.grantCleanup = true
	g.recomputeDrains()
	return nil
}

// NoteGrantListeners stores the listener count of the current grant only.
func (g *Game) NoteGrantListeners(boot string, epoch, lease uint64, n int) error {
	g.assertOnQueue("NoteGrantListeners")
	if !g.barrierOn() || n < 0 {
		return fmt.Errorf("grant listeners: %w", errAdmissionControl)
	}
	id := grantIdentity{boot: boot, epoch: epoch, lease: lease}
	if g.barrier.grant != id {
		return fmt.Errorf("grant listeners: %w", errAdmissionControl)
	}
	g.barrier.listeners[id] = n
	return nil
}

// GrantListeners returns the listener count recorded for an identity.
func (g *Game) GrantListeners(boot string, epoch, lease uint64) int {
	g.assertOnQueue("GrantListeners")
	if !g.barrierOn() {
		return 0
	}
	return g.barrier.listeners[grantIdentity{boot: boot, epoch: epoch, lease: lease}]
}

func (g *Game) liveTicket(id uint64) (*admissionTicket, error) {
	if !g.barrierOn() {
		return nil, fmt.Errorf("admission control is not enabled: %w", errAdmissionControl)
	}
	ticket := g.barrier.tickets[id]
	if ticket == nil || ticket.phase != ticketLive {
		return nil, fmt.Errorf("admission ticket %d: %w", id, errAdmissionControl)
	}
	return ticket, nil
}

func (g *Game) ticketFor(client SessionClient) *admissionTicket {
	if !g.barrierOn() || client == nil {
		return nil
	}
	return g.barrier.byClient[client]
}

func (g *Game) ticketForID(id uint64) *admissionTicket {
	if !g.barrierOn() {
		return nil
	}
	return g.barrier.tickets[id]
}

func (g *Game) ticketBySession(id uint32) *admissionTicket {
	if !g.barrierOn() || id == 0 {
		return nil
	}
	for _, ticket := range g.barrier.tickets {
		if ticket.session == id && ticket.phase == ticketLive {
			return ticket
		}
	}
	return nil
}

func (g *Game) clientMayAttempt(client SessionClient) bool {
	return g.ticketCurrent(g.ticketFor(client))
}

func (g *Game) ticketCurrent(ticket *admissionTicket) bool {
	if !g.barrierOn() || ticket == nil || ticket.revoked || ticket.phase != ticketLive {
		return false
	}
	b := g.barrier
	if ticket.private {
		return b.state == admissionFenceProbe && ticket.identity == b.grant && b.grant.lease != 0
	}
	return b.state == admissionFenceOpen && ticket.epoch == b.epoch
}

func (g *Game) publicationAllowed(client SessionClient, p *Player) bool {
	if !g.barrierOn() {
		return true
	}
	ticket := g.ticketFor(client)
	if !g.ticketCurrent(ticket) {
		return false
	}
	if p == nil || !ticket.private {
		return true
	}
	if session, ok := g.barrier.probeSessions[p.id]; ok && session != ticket.identity {
		return false
	}
	if _, common := g.barrier.established[p.id]; common {
		if _, probe := g.barrier.probeSessions[p.id]; !probe {
			return false
		}
	}
	return true
}

func (g *Game) markConnectionPublished(client SessionClient) {
	if !g.barrierOn() {
		return
	}
	ticket := g.ticketFor(client)
	if ticket == nil || ticket.phase != ticketLive {
		return
	}
	ticket.published = true
	g.retainPublished(ticket, 0, client)
	g.settleTicket(ticket)
}

func (g *Game) markPublished(client SessionClient, p *Player) {
	if !g.barrierOn() || p == nil {
		return
	}
	ticket := g.ticketFor(client)
	if ticket == nil || ticket.phase != ticketLive {
		return
	}
	ticket.published = true
	ticket.session = p.id
	g.retainPublished(ticket, p.id, nil)
	if ticket.private {
		g.barrier.probeSessions[p.id] = ticket.identity
		delete(g.barrier.established, p.id)
	} else {
		g.barrier.established[p.id] = struct{}{}
	}
	g.settleTicket(ticket)
}

func (g *Game) replacementAllowed(client GameClient, p *Player) bool {
	if p == nil || p.IsRemoved() || !g.ticketCurrent(g.ticketFor(client)) {
		return false
	}
	ticket := g.ticketFor(client)
	if ticket.private {
		session, ok := g.barrier.probeSessions[p.id]
		return ok && session == ticket.identity
	}
	_, probe := g.barrier.probeSessions[p.id]
	return !probe
}

func (g *Game) noteAttemptEnded(a *admissionAttempt) {
	ticket := g.ticketFor(a.client)
	if ticket == nil {
		return
	}
	ticket.attemptEnded = true
	if admissionTransportClosing(a.client) {
		ticket.transportClosed = true
	}
	g.recomputeDrains()
}

func (g *Game) holdTicketPresence(p *Player) {
	ticket := g.ticketFor(p.client)
	if ticket == nil || ticket.phase != ticketLive {
		return
	}
	ticket.presenceHeld = true
	ticket.pending++
	ticket.session = p.id
	g.recomputeDrains()
}

func (g *Game) releaseTicketPresence(p *Player, outcome persist.WorldSaveOutcome) {
	ticket := g.ticketFor(p.client)
	if ticket == nil && p.id != 0 {
		ticket = g.ticketBySession(p.id)
	}
	if ticket == nil || !ticket.presenceHeld {
		return
	}
	closed := ticket.transportClosed || admissionTransportClosing(p.client)
	if closed {
		ticket.transportClosed = true
		g.compensateClosedTicket(p, ticket)
	}
	ticket.presenceHeld = false
	if outcome == persist.WorldSaveCommitted {
		if ticket.pending > 0 {
			ticket.pending--
		}
		g.settleTicket(ticket)
		return
	}
	g.failTicket(ticket)
}

// compensateClosedTicket enqueues the removal before the presence effect is retired.
func (g *Game) compensateClosedTicket(p *Player, ticket *admissionTicket) {
	if ticket.compensationQueued || p == nil || p.IsRemoved() || p.tile == nil {
		return
	}
	ticket.compensationQueued = true
	ticket.pending++
	ok := g.queueDeparture(p, departureRejected, false, func(removed bool) {
		if ticket.pending > 0 {
			ticket.pending--
		}
		// The session leaves the registry only when the creature is removed.
		// An indeterminate departure keeps the player and fails the epoch.
		if !removed && !p.IsRemoved() {
			g.failTicket(ticket)
			return
		}
		ticket.removed = true
		g.settleTicket(ticket)
	})
	if !ok {
		if ticket.pending > 0 {
			ticket.pending--
		}
		g.failTicket(ticket)
	}
}

func (g *Game) failTicket(ticket *admissionTicket) {
	if ticket == nil || ticket.phase == ticketFailed {
		g.recomputeDrains()
		return
	}
	ticket.failed = true
	ticket.phase = ticketFailed
	if ticket.private {
		g.barrier.probeFailed = true
	} else {
		g.barrier.publicFailed = true
	}
	g.recomputeDrains()
}

func (g *Game) settleTicket(ticket *admissionTicket) {
	if ticket == nil || ticket.phase != ticketLive || ticket.pending > 0 || ticket.presenceHeld || ticket.failed {
		g.recomputeDrains()
		return
	}
	if ticket.transportClosed && !ticket.removed && ticket.session != 0 {
		g.recomputeDrains()
		return
	}
	// A live transport retires a published ticket. A closed transport waits until removal.
	ready := ticket.finished || (ticket.published && !ticket.transportClosed) || (ticket.transportClosed && ticket.removed)
	if !ready {
		g.recomputeDrains()
		return
	}
	ticket.phase = ticketSettled
	delete(g.barrier.tickets, ticket.id)
	if g.barrier.byClient[ticket.client] == ticket {
		delete(g.barrier.byClient, ticket.client)
	}
	g.recomputeDrains()
}

func (g *Game) forgetBarrierSession(p *Player) {
	if !g.barrierOn() || p == nil {
		return
	}
	delete(g.barrier.established, p.id)
	delete(g.barrier.probeSessions, p.id)
	for _, id := range g.barrier.publishedBySession[p.id] {
		delete(g.barrier.publishedIDs, id)
	}
	delete(g.barrier.publishedBySession, p.id)
	if ticket := g.ticketBySession(p.id); ticket != nil {
		ticket.removed = true
		g.settleTicket(ticket)
	} else {
		g.recomputeDrains()
	}
}

func (g *Game) observeSessionDrain(err error) {
	if !g.barrierOn() {
		return
	}
	if err != nil {
		g.barrier.publicFailed = true
		g.barrier.probeFailed = true
	}
	g.recomputeDrains()
}

func (g *Game) publicDrainBlocked() bool {
	b := g.barrier
	for _, ticket := range b.tickets {
		if !ticket.private && ticket.phase == ticketLive {
			return true
		}
	}
	return b.cutFixed && b.state != admissionFenceOpen && g.sessionWritesBefore(b.sessionCut)
}

func (g *Game) probeDrainBlocked() bool {
	b := g.barrier
	if b.state == admissionFenceProbe {
		return true
	}
	if b.draining.lease != 0 && !b.grantCleanup {
		return true
	}
	for _, identity := range b.probeSessions {
		if b.draining.lease == 0 || identity == b.draining {
			return true
		}
	}
	for _, ticket := range b.tickets {
		if ticket.private && ticket.phase == ticketLive {
			return true
		}
	}
	return false
}

func (g *Game) recomputeDrains() {
	if !g.barrierOn() {
		return
	}
	b := g.barrier
	switch {
	case b.publicFailed:
		b.publicDrain = AdmissionDrainFailed
	case b.state != admissionFenceOpen && g.publicDrainBlocked():
		b.publicDrain = AdmissionDrainPending
	default:
		b.publicDrain = AdmissionDrainDrained
	}
	switch {
	case b.probeFailed:
		b.probeDrain = AdmissionDrainFailed
	case g.probeDrainBlocked():
		b.probeDrain = AdmissionDrainPending
	default:
		b.probeDrain = AdmissionDrainDrained
	}
}
