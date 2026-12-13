// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

// recentOpsKeep is the tail stored with an apt wait.
// The operation timeout is the caller's deadline and stays unchanged.
const recentOpsKeep = 8

// walkDone reports a step that will not change the player's square.
// Opcode 0xB5 cancels the step. The same refusal is a small-status text when
// that byte is absent. Death (0x28), a login refusal (0x14) and the waiting
// list (0x16) end the session before the square can change.
func (p *realPlayer) walkDone(e testclient.Event) bool {
	switch e.Op {
	case 0xB5:
		return p.markNoEffect("cancel_step")
	case 0x28:
		return p.markNoEffect("death")
	case 0x14:
		return p.markNoEffect("login_refused")
	case 0x16:
		return p.markNoEffect("waiting_list")
	case 0xB4:
		if e.Class == byte(enums.MSG_STATUS_SMALL) && walkRefused(e.Text) {
			return p.markNoEffect("refused")
		}
		return false
	default:
		if p.game != nil && p.game.V != nil && p.game.V.Removed {
			return p.markNoEffect("removed")
		}
		return false
	}
}

func (p *realPlayer) markNoEffect(reason string) bool {
	p.noEffectReason = reason
	return true
}

func (p *realPlayer) takeNoEffect(fallback string) string {
	reason := p.noEffectReason
	p.noEffectReason = ""
	if reason == "" {
		return fallback
	}
	return reason
}

// walkRefused is a move the server rejected without the cancel-step byte.
// Combat and spell lines use other classes or other sentences, so a hit
// received while the step is still queued does not close the walk.
func walkRefused(text string) bool {
	switch text {
	case "Sorry, not possible.",
		"There is not enough room.",
		"You are not invited.",
		"You cannot enter a protection zone after attacking another player.",
		"You cannot enter a pvp zone after attacking another player.",
		"You cannot leave a pvp zone after attacking another player.":
		return true
	default:
		return false
	}
}

func logoutRefused(events []testclient.Event) bool {
	for _, event := range events {
		if event.Op != 0xB4 {
			continue
		}
		if event.Text == "You may not logout during or immediately after a fight!" ||
			event.Text == "You cannot logout here." {
			return true
		}
	}
	return false
}

func attackCancelText(text string) bool {
	switch text {
	case "Too far away.", "You are exhausted.", "Creature is not reachable.",
		"You may not attack this player.", "You may not attack this creature.",
		"You may not attack a person in a protection zone.",
		"You may not attack a person while you are in a protection zone.",
		"This action is not permitted in a protection zone.",
		"Sorry, not possible.":
		return true
	default:
		return false
	}
}

// attackClosed is a swing the server refused, blocked, or whose target is already gone.
// A block is POFF or BLOCKHIT on the target square. Any other effect there, including
// blood, can belong to another attacker, so it does not close this swing.
// The damage line is a separate message and is accepted first, so a block in the
// same read does not hide a hit. A missing square is not a refusal: the damage
// line can still arrive. A known square outside one tile is: a fist returns
// without a packet. Opcode 0xA3 clears the target.
func (p *realPlayer) attackClosed(id uint32) confirmation {
	return func(e testclient.Event) bool {
		if e.Op == 0xA3 {
			return p.markNoEffect("cancel_target")
		}
		if e.Op == 0xB4 && e.Class == byte(enums.MSG_STATUS_SMALL) && attackCancelText(e.Text) {
			return p.markNoEffect("refused")
		}
		if e.Op == 0x83 && blockedSwing(e.Value) && p.effectOnTarget(id, e.Pos) {
			return p.markNoEffect("blocked")
		}
		if p.outOfMelee(id) {
			return p.markNoEffect("out_of_melee")
		}
		if p.game == nil || p.game.V.Creatures == nil {
			return false
		}
		c, ok := p.game.V.Creatures[id]
		if !ok || c == nil || c.Health == 0 {
			return p.markNoEffect("target_gone")
		}
		return false
	}
}

// blockedSwing is an effect that proves this fist was stopped.
// The parser stores the effect id, already one below the byte on the wire.
func blockedSwing(value uint32) bool {
	return value == uint32(enums.MAGIC_EFFECT_POFF) || value == uint32(enums.MAGIC_EFFECT_BLOCKHIT)
}

// outOfMelee is a creature whose square is known and farther than a fist.
// No square at all is left open: the damage line can still be in flight.
func (p *realPlayer) outOfMelee(id uint32) bool {
	if p.game == nil || id == 0 {
		return false
	}
	pos, ok := p.game.V.CreaturePos[id]
	if !ok {
		return false
	}
	return !withinMelee(p.game.V.Pos, pos)
}

func (p *realPlayer) effectOnTarget(id uint32, at position.Position) bool {
	if p.game == nil {
		return false
	}
	spot, ok := p.game.V.CreaturePos[id]
	return ok && spot == at
}

// bufferedFrameWait is the one read after the deadline.
// A zero deadline returns before a frame already in the socket is copied.
// readSlice is the longest read while the action deadline is still ahead.
// logoutProbe is the one read after a logout write.
const (
	bufferedFrameWait = 20 * time.Millisecond
	readSlice         = 100 * time.Millisecond
	logoutProbe       = 25 * time.Millisecond
)

// doUntil records a refusal as soon as it arrives.
// A session that can no longer receive is closed as no effect.
// A deadline while the session can still receive is not a refusal: it stays
// out of that counter so a gate can require the apt wait to be zero.
func (p *realPlayer) doUntil(name string, send func() error, receiver *realPlayer, success, terminal confirmation) bool {
	started := time.Now()
	if !p.send(name, send) {
		return false
	}
	p.rememberOp(name)
	deadline := time.Now().Add(p.r.timeout)
	drained := false
	var seen []string
	for receiver.canReceive() {
		left := time.Until(deadline)
		// A past deadline still has to read a frame that is already buffered.
		// A zero deadline returns before that frame is copied out of the socket.
		if left <= 0 {
			drained = true
			left = bufferedFrameWait
		}
		events := receiver.poll(min(left, readSlice), name)
		seen = rememberTokens(seen, events)
		if success != nil {
			for _, event := range events {
				if success(event) {
					p.r.action(name, true, true, time.Since(started))
					return true
				}
			}
		}
		if terminal != nil {
			for _, event := range events {
				if terminal(event) {
					p.r.action(name, true, false, time.Since(started))
					p.r.noteNoEffect(name, p.takeNoEffect("refused"))
					return false
				}
			}
			if terminal(testclient.Event{}) {
				p.r.action(name, true, false, time.Since(started))
				p.r.noteNoEffect(name, p.takeNoEffect("refused"))
				return false
			}
		}
		// One read after the deadline. A second pass would wait again.
		if drained {
			break
		}
	}
	p.r.action(name, true, false, time.Since(started))
	if !receiver.canReceive() {
		p.r.noteNoEffect(name, "session")
	} else {
		p.r.noteDeadlineApt(p.account.character, name, p.aptOps(seen))
	}
	return false
}

func (p *realPlayer) rememberOp(name string) {
	p.recentOps = append(p.recentOps, name)
	if len(p.recentOps) > recentOpsKeep {
		p.recentOps = append([]string(nil), p.recentOps[len(p.recentOps)-recentOpsKeep:]...)
	}
}

func (p *realPlayer) aptOps(seen []string) []string {
	ops := make([]string, 0, len(p.recentOps)+len(seen))
	ops = append(ops, p.recentOps...)
	return append(ops, seen...)
}

func rememberTokens(seen []string, events []testclient.Event) []string {
	for _, event := range events {
		token := eventToken(event)
		if token == "" {
			continue
		}
		seen = append(seen, token)
	}
	if len(seen) > recentOpsKeep {
		seen = append([]string(nil), seen[len(seen)-recentOpsKeep:]...)
	}
	return seen
}

func eventToken(e testclient.Event) string {
	if e.Op == 0 {
		return ""
	}
	if e.Op == 0xB4 && e.Text != "" {
		text := strings.ReplaceAll(e.Text, "\n", " ")
		if len(text) > 80 {
			text = text[:80]
		}
		return fmt.Sprintf("B4/%d/%s", e.Class, text)
	}
	return fmt.Sprintf("%02X", e.Op)
}

// openChannel waits for the server to show the channel.
// A public join is 0xAC and a report window is 0xAE. Both land on the view.
// The join writes nothing when the player cannot enter. That reply is produced
// with the request, so once the bytes already buffered are drained, a read
// with no channel is the refusal. A quiet socket is the same refusal.
// A zero run timeout does not block: only a frame already queued counts,
// and the view decides the refusal.
func (p *realPlayer) openChannel(id uint16) bool {
	return p.openChannelWithPoll(id, p.poll)
}

// openChannelWithPoll reads through poll so a fixture can stage the next
// frame between calls. The live path passes the player's own poll.
func (p *realPlayer) openChannelWithPoll(id uint16, poll func(time.Duration, string) []testclient.Event) bool {
	started := time.Now()
	if !p.send("open_channel", func() error { return p.game.OpenChannel(id) }) {
		return false
	}
	wait := p.r.timeout
	if wait > readSlice {
		wait = readSlice
	}
	drained := false
	for p.canReceive() {
		events := poll(wait, "open_channel")
		if p.channelJoined(id) || channelShown(events, id) {
			p.r.action("open_channel", true, true, time.Since(started))
			return true
		}
		if drained || len(events) == 0 {
			p.r.action("open_channel", true, false, time.Since(started))
			p.r.noteNoEffect("open_channel", "quiet")
			return false
		}
		// A later frame has to be queued already. Another wait would be a deadline.
		drained = true
		wait = 0
	}
	p.r.action("open_channel", true, false, time.Since(started))
	if !p.canReceive() {
		p.r.noteNoEffect("open_channel", "session")
	}
	return false
}

func (p *realPlayer) channelJoined(id uint16) bool {
	if p.game == nil || p.game.V == nil {
		return false
	}
	_, ok := p.game.V.Channels[id]
	return ok
}

func channelShown(events []testclient.Event, id uint16) bool {
	for _, event := range events {
		if (event.Op == 0xAC || event.Op == 0xAE) && event.Channel == id {
			return true
		}
	}
	return false
}

func (p *realPlayer) finishLogout(sent, confirmed, noEffect bool, elapsed time.Duration) {
	if sent || confirmed {
		p.r.action("logout", sent, confirmed, elapsed)
	}
	if noEffect {
		p.r.noteNoEffect("logout", "refused")
	}
	p.logoutPending = false
}

func (p *realPlayer) hunterLogout() bool {
	now := time.Now()
	retry := !p.hunterLogoutAt.IsZero() && now.Sub(p.hunterLogoutAt) >= time.Second
	// Frames already queued have to be applied before another logout write.
	// A removal still in that backlog closes the socket if the retry is sent first.
	if retry && p.finishQueuedLogout(now) {
		return true
	}
	send := p.hunterLogoutAt.IsZero() || retry
	wait := time.Millisecond
	if send {
		if err := p.game.Logout(); err != nil {
			if p.confirmPendingLogoutClose(err, now) {
				return true
			}
			p.noteFault("logout", err)
			return true
		}
		p.hunterLogoutAt = now
		p.logoutPending = true
		wait = min(logoutProbe, p.r.timeout)
	}
	events, err := p.receiveEvents(wait)
	if p.game != nil && !p.game.V.Removed {
		p.checkHunter("logout", "unexpected carried stock change during logout", nil)
	}
	confirmed := errors.Is(err, io.EOF)
	// The attempt time stays set, so the next logout write waits one second.
	if p.game != nil && !p.game.V.Removed && logoutRefused(events) {
		p.finishLogout(p.logoutPending || send, false, true, time.Since(now))
		return false
	}
	switch {
	case p.game != nil && p.game.V.Removed && (p.logoutPending || send):
		p.finishLogout(true, false, true, time.Since(now))
	case confirmed:
		p.finishLogout(p.logoutPending || send, true, false, time.Since(now))
	}
	if err != nil && !confirmed && !errors.Is(err, testclient.ErrReadTimeout) {
		p.noteFault("logout", err)
		return true
	}
	if p.noteRemoval() {
		return true
	}
	// A refused logout leaves the hunter in combat. Keep receiving until logout or death.
	return confirmed && p.game != nil && !p.game.V.Removed
}

// finishRemovedLogout closes a pending logout that ended in removal.
// The reset is not confirmation, and the attempt must not stay pending.
func (p *realPlayer) finishRemovedLogout(now time.Time) bool {
	if p.game == nil || !p.game.V.Removed {
		return false
	}
	p.finishLogout(true, false, true, time.Since(now))
	p.noteRemoval()
	return true
}

// confirmPendingLogoutClose accepts a reset on a logout the server already closed.
// The effect can leave the buffer before FIN. EPIPE or ECONNRESET plus a later
// EOF, while the creature is still present, is that close. Removal in the same
// window is death: the pending attempt is closed and is not confirmed.
func (p *realPlayer) confirmPendingLogoutClose(writeErr error, now time.Time) bool {
	if !p.logoutPending || p.game == nil || !writeReset(writeErr) {
		return false
	}
	if p.finishRemovedLogout(now) {
		return true
	}
	err := p.drainPending()
	if p.finishRemovedLogout(now) {
		return true
	}
	if err == nil && p.game != nil {
		_, err = p.receiveEvents(min(logoutProbe, p.r.timeout))
		if p.finishRemovedLogout(now) {
			return true
		}
	}
	if !errors.Is(err, io.EOF) {
		return false
	}
	p.finishLogout(true, true, false, time.Since(now))
	return true
}

func writeReset(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

// finishQueuedLogout reports whether the retry must not write.
// EOF without a removal is the close of the logout already sent.
func (p *realPlayer) finishQueuedLogout(now time.Time) bool {
	err := p.drainPending()
	if p.noteRemoval() {
		if p.logoutPending {
			p.finishLogout(true, false, true, time.Since(now))
		}
		return true
	}
	if errors.Is(err, io.EOF) {
		p.finishLogout(p.logoutPending, true, false, time.Since(now))
		return true
	}
	if errors.Is(err, errQueuedInputOpen) {
		// The queued bytes never became a frame, so logout stays unconfirmed.
		return true
	}
	if err != nil {
		p.noteFault("logout", err)
		return true
	}
	return false
}
