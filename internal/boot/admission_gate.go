// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/world"
)

var errAdmissionQueueClosed = errors.New("admission control: game queue is closed")

// admissionGate runs the fence on the game queue for the control socket.
// On the queue every method runs inline. Elsewhere it posts a completion task
// and waits, so the socket side never holds a lock the queue needs.
// It never reads a Conn and never calls FinishAdmission.
type admissionGate struct {
	queue *dispatch.Queue
	game  *world.Game
	// posted, when set, runs once the queue has accepted a completion task.
	posted func()
}

var _ server.AdmissionGate = admissionGate{}

// run executes fn on the queue and reports whether it ran.
// A completion post still succeeds while the queue drains for shutdown, so a
// Finish racing Stop reaches the flush. After Shutdown it returns false.
func (g admissionGate) run(fn func()) bool {
	if g.queue.OnQueue() {
		fn()
		return true
	}
	done := make(chan struct{})
	if !g.queue.PostCompletion(func() {
		defer close(done)
		fn()
	}) {
		return false
	}
	if g.posted != nil {
		g.posted()
	}
	<-done
	return true
}

// Apply runs one control command on the queue and returns the fence status.
func (g admissionGate) Apply(cmd server.AdmissionCommand) server.AdmissionDecision {
	var st world.AdmissionStatus
	if !g.run(func() {
		st = g.game.ApplyAdmissionControl(world.AdmissionControl{
			Op: cmd.Op, Boot: cmd.Boot, Epoch: cmd.Epoch, Lease: cmd.Lease, TTL: cmd.TTL,
			Online: cmd.Online, OnlineKnown: cmd.OnlineKnown,
		})
	}) {
		return server.AdmissionDecision{Err: errAdmissionQueueClosed}
	}
	return server.AdmissionDecision{
		V: st.V, Boot: st.Boot, Epoch: st.Epoch, Lease: st.Lease, State: st.State,
		PublicDrain: st.PublicDrain, ProbeDrain: st.ProbeDrain, Established: st.Established,
		OK: st.OK, Err: st.Err,
	}
}

// OpenTicket opens an unbound ticket for a socket accepted before a client exists.
func (g admissionGate) OpenTicket(private bool) (id uint64, err error) {
	if !g.run(func() { id, err = g.game.OpenUnboundAdmissionTicket(private) }) {
		return 0, errAdmissionQueueClosed
	}
	return id, err
}

// Classify narrows a ticket to the service its first message selected.
func (g admissionGate) Classify(id uint64, class server.AdmissionClass) (err error) {
	if !g.run(func() { err = g.game.ClassifyAdmissionTicket(id, admissionService(class)) }) {
		return errAdmissionQueueClosed
	}
	return err
}

// admissionService maps a server class to the fence classification.
// The fence has no manager class, so that service stays unclassified; the
// call still fails for a ticket that is no longer live.
func admissionService(class server.AdmissionClass) world.AdmissionService {
	switch class {
	case server.AdmissionExempt:
		return world.AdmissionList
	case server.AdmissionLogin:
		return world.AdmissionLogin
	case server.AdmissionGame:
		return world.AdmissionGame
	default:
		return world.AdmissionUnclassified
	}
}

// Finish settles a ticket with its save outcome; a worse later effect is an error.
func (g admissionGate) Finish(id uint64, outcome server.AdmissionOutcome) (err error) {
	result := persist.WorldSaveRolledBack
	switch {
	case outcome.Indeterminate:
		result = persist.WorldSaveIndeterminate
	case outcome.Committed:
		result = persist.WorldSaveCommitted
	}
	if !g.run(func() { err = g.game.FinishAdmissionTicket(id, result, outcome.Persistent) }) {
		return errAdmissionQueueClosed
	}
	return err
}

// Current reports whether the ticket may still attempt a login.
func (g admissionGate) Current(id uint64) (ok bool) {
	return g.run(func() { ok = g.game.AdmissionTicketCurrent(id) }) && ok
}

// Published reports whether the ticket stays published until its session leaves.
func (g admissionGate) Published(id uint64) (ok bool) {
	return g.run(func() { ok = g.game.AdmissionTicketPublished(id) }) && ok
}

// ConfirmCleanup records that the grant streams, listeners and paths are gone.
func (g admissionGate) ConfirmCleanup(boot string, epoch, lease uint64) (err error) {
	if !g.run(func() { err = g.game.ConfirmGrantCleanup(boot, epoch, lease) }) {
		return errAdmissionQueueClosed
	}
	return err
}

// NoteListeners stores the listener count of the current grant only.
func (g admissionGate) NoteListeners(boot string, epoch, lease uint64, n int) (err error) {
	if !g.run(func() { err = g.game.NoteGrantListeners(boot, epoch, lease, n) }) {
		return errAdmissionQueueClosed
	}
	return err
}

// SetCleanup installs the hook that runs on the queue once a grant is invalidated.
func (g admissionGate) SetCleanup(fn func(boot string, epoch, lease uint64)) {
	g.run(func() { g.game.SetAdmissionGrantCleanup(fn) })
}

// admissionBootID returns a random identity that names this process instance.
func admissionBootID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("admission boot identity: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// enableAdmissionControl starts the opt-in control socket on the game queue.
// Both fences start closed, before StartAccepting runs.
func (s *Server) enableAdmissionControl(sm *server.Manager) error {
	sockPath := s.opts.AdmissionControlSocket
	if sockPath == "" {
		return nil
	}
	boot, err := admissionBootID()
	if err != nil {
		return err
	}
	if err := s.Game.EnableAdmissionBarrier(boot, nil); err != nil {
		return err
	}
	return sm.EnableAdmissionControl(sockPath, admissionGate{queue: s.Queue, game: s.Game})
}

// admissionFlagProblem explains why --admission-control-socket cannot start, or returns "".
// After rejecting non-Linux targets, POSIX slash semantics apply regardless of the host OS.
func admissionFlagProblem(goos string, cli cliArgs) string {
	if !cli.admissionSet {
		return ""
	}
	switch {
	case cli.mode != cliServe:
		return "--admission-control-socket applies only when the server runs."
	case goos != "linux":
		return "--admission-control-socket is supported only on Linux."
	case !path.IsAbs(cli.admissionSocket):
		return "--admission-control-socket requires an absolute path."
	}
	return ""
}
