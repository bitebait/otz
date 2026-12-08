// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"strings"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
)

const (
	bagWindow    = 0
	depotWindow  = 1
	lootWindow   = 2
	lockerWindow = 3

	scheduledSaveLead     = 28 * time.Second
	scheduledSaveCooldown = 2 * time.Minute
	opsKeepalive          = 5 * time.Minute
)

type realPlayer struct {
	r                        *realisticRun
	account                  account
	index                    int
	profile                  profile
	rng                      *rand.Rand
	game                     *testclient.Game
	partner                  *realPlayer // The other session of this pair, read while this one blocks.
	next, until              time.Time
	step, logins, churnExits int
	xlogPending              bool
	idleWarning, notice      string
	noticeAt                 time.Time
	dead, broken, stockBlind bool
	// stand is the first login tile. A named target that leaves the screen
	// is walked back to that tile instead of a random step.
	stand                   position.Position
	standSet                bool
	standAbandoned          bool
	churnDead               bool
	routeReady              bool
	routeZ                  uint16
	routeNext               int
	deadOffers              map[offerKey]struct{}
	deadTrades              map[[2]uint16]struct{}
	hunterStock, deathStock stock
	hunterLogoutAt          time.Time
	merchantStock           stock
	shopPending             *shopTrade
	depotPending            *depotMove
	depotReconcile          *depotMove
	depotStock              [2]depotSnapshot
	gameStats               testclient.Stats
}

func (r *realisticRun) group(ctx context.Context, players []*realPlayer) {
	defer func() {
		var pending []string
		for _, p := range players {
			if p.game != nil {
				p.disconnect("logout")
			}
			// A hunter who is still dead never reaches the login that counts the return.
			if p.profile == hunter && p.dead && p.account.character != "" {
				pending = append(pending, p.account.character)
			}
			p.depotReconcile = nil
		}
		if len(pending) == 0 {
			return
		}
		r.mu.Lock()
		r.result.DeadAtDeadline = append(r.result.DeadAtDeadline, pending...)
		r.mu.Unlock()
	}()
	for ctx.Err() == nil {
		for i, p := range players {
			if ctx.Err() != nil {
				return
			}
			var peer *realPlayer
			if len(players) == 2 {
				peer = players[1-i]
			}
			r.playerTurn(p, peer)
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(50*time.Millisecond, r.thinkMin)):
		}
	}
}

func (r *realisticRun) playerTurn(p, peer *realPlayer) {
	var partner *realPlayer
	if peer != nil && peer.game != nil && !peer.broken && !peer.game.V.Removed {
		partner = peer
	}
	p.partner = partner
	if partner != nil {
		partner.partner = p
	}
	defer func() {
		p.partner = nil
		if partner != nil && partner.partner == p {
			partner.partner = nil
		}
	}()
	now := time.Now()
	slot := p.index < population(r.options, now.Sub(r.start))
	if p.game != nil {
		switch {
		case p.broken:
			p.disconnect("")
		case p.game.V.Removed:
			p.disconnect("logout")
		case !slot || !p.hunterLogoutAt.IsZero():
			p.disconnect("logout")
		case !now.Before(p.until):
			if p.profile == churn {
				p.expireChurn()
			} else {
				p.disconnect("logout")
			}
		}
	}
	if p.game == nil {
		if slot && !now.Before(p.next) {
			p.login()
		}
		return
	}
	if !p.hunterLogoutAt.IsZero() {
		return
	}
	if !now.Before(p.next) && !p.game.V.Removed {
		if peer != nil && (peer.game == nil || peer.broken || peer.game.V.Removed) {
			peer = nil
		}
		p.play(peer)
		if p.game == nil {
			return
		}
		p.next = time.Now().Add(randomDuration(p.rng, r.thinkMin, r.thinkMax))
	}
	p.poll(time.Millisecond, "idle")
	if p.profile == merchant && (p.merchantStock != nil || p.depotReconcile != nil) {
		p.checkMerchant(false)
	}
	p.pruneMap()
	if p.profile == hunter && !p.game.V.Removed {
		p.checkHunter("idle", "unexpected carried stock change", nil)
	}
}

func (p *realPlayer) login() {
	started := time.Now()
	g, failure, detail, err := p.admit()
	if g == nil {
		if failure != "" {
			p.recordFailure(failure, "login", detail, err)
			p.r.action("login", true, false, 0)
		}
		p.next = time.Now().Add(time.Second)
		return
	}
	p.game = g
	p.broken = false
	p.clearNotices()
	p.stockBlind = false
	p.merchantStock = nil
	p.shopPending = nil
	p.deadOffers = nil
	p.deadTrades = nil
	p.depotPending = nil
	p.depotStock = [2]depotSnapshot{}
	p.gameStats = g.V.Stats
	p.r.activePlayer(p.index, 1)
	p.r.action("login", true, true, time.Since(started))
	if p.logins > 0 {
		p.r.action("reconnect", true, true, time.Since(started))
	}
	if p.xlogPending {
		p.r.action("xlog", false, true, 0)
		p.xlogPending = false
	}
	if p.dead {
		p.r.action("return", true, true, time.Since(started))
		p.dead = false
	}
	if p.profile == hunter && p.hunterStock != nil && g.V.Inventory[backpackSlot] == nil {
		p.checkHunter("login", "", nil)
	}
	p.logins++
	low := p.r.sessionMin
	longest := p.r.sessionMax
	if p.profile == churn {
		p.churnDead = false
		p.standAbandoned = false
		p.routeReady = false
		p.noteHunt()
		p.r.noteChurnLogin(p.account.character, g.V.Pos)
		// A long exit cannot be repeated often enough once login is refused
		// for the global-save close and each announced save.
		if capAt, ok := p.r.xlogSessionCap(); ok && capAt < longest {
			longest = capAt
		}
		if p.xlogSession() {
			longest = min(longest, max(low, p.r.duration/6))
		}
		if longest < low {
			longest = low
		}
	}
	p.until = time.Now().Add(randomDuration(p.rng, low, longest))
	p.next = time.Now().Add(randomDuration(p.rng, p.r.thinkMin, p.r.thinkMax))
}

func (p *realPlayer) disconnect(reason string) {
	g := p.game
	if p.profile == merchant && (p.merchantStock != nil || p.depotPending != nil || p.depotReconcile != nil) {
		if reason == "logout" {
			if p.shopPending != nil {
				p.wait(p.shopPending.name, func(testclient.Event) bool { return p.checkMerchant(false) }, p.r.timeout)
			}
			if p.depotPending != nil {
				p.wait(p.depotPending.name, func(testclient.Event) bool { return p.checkMerchant(false) }, p.r.timeout)
			}
			p.settle(nil)
		}
		p.checkMerchant(true)
	}
	started := time.Now()
	sent := true
	confirmed := false
	switch reason {
	case "logout":
		switch {
		case g.V.Removed:
			p.noteRemoval()
			reason = ""
		case p.profile == hunter && p.r.pacer.ctx.Err() == nil:
			if !p.hunterLogout() {
				return
			}
			reason = ""
		default:
			err := g.Logout()
			sent = err == nil
			if err != nil {
				p.noteFault("logout", err)
			} else {
				confirmed = g.ExpectClosed(min(p.r.timeout, 250*time.Millisecond)) == nil
			}
			p.noteRemoval()
		}
		_ = g.Close()
	case "drop":
		confirmed = g.Close() == nil
		if confirmed {
			p.r.noteUnclean(p.account.character, "drop")
		}
	case "xlog":
		err := g.Close()
		sent = err == nil
		if sent {
			// The next game admission is the server-side confirmation of the cycle.
			p.xlogPending = true
			p.r.noteUnclean(p.account.character, "xlog")
		} else {
			p.failure("xlog_close", "xlog", err)
		}
	default:
		_ = g.Close()
	}
	if reason != "" {
		p.r.action(reason, sent, confirmed, time.Since(started))
	}
	p.game = nil
	p.hunterLogoutAt = time.Time{}
	p.r.activePlayer(p.index, -1)
	p.next = time.Now().Add(randomDuration(p.rng, p.r.thinkMin, p.r.thinkMax))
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
			p.noteFault("logout", err)
			return true
		}
		p.hunterLogoutAt = now
		wait = min(25*time.Millisecond, p.r.timeout)
	}
	_, err := p.receiveEvents(wait)
	if !p.game.V.Removed {
		p.checkHunter("logout", "unexpected carried stock change during logout", nil)
	}
	confirmed := errors.Is(err, io.EOF)
	if confirmed || send {
		p.r.action("logout", send, confirmed, time.Since(now))
	}
	if err != nil && !confirmed && !errors.Is(err, testclient.ErrReadTimeout) {
		p.noteFault("logout", err)
		return true
	}
	if p.noteRemoval() {
		return true
	}
	// A refused logout leaves the hunter in combat. Keep receiving until logout or death.
	return confirmed && !p.game.V.Removed
}

// finishQueuedLogout reports whether the retry must not write.
// EOF without a removal is the close of the logout already sent.
func (p *realPlayer) finishQueuedLogout(now time.Time) bool {
	err := p.drainPending()
	if p.noteRemoval() {
		return true
	}
	if errors.Is(err, io.EOF) {
		p.r.action("logout", false, true, time.Since(now))
		return true
	}
	if err != nil {
		p.noteFault("logout", err)
		return true
	}
	return false
}

// drainPending applies frames already buffered on the socket.
// A frame count is not an idle socket: the next logout write must wait until
// the read times out, the creature is removed, or the read fails.
func (p *realPlayer) drainPending() error {
	if p.game == nil {
		return nil
	}
	for {
		_, err := p.receiveEvents(time.Millisecond)
		if p.game != nil && p.game.V.Removed {
			return nil
		}
		if err == nil {
			continue
		}
		if errors.Is(err, testclient.ErrReadTimeout) {
			return nil
		}
		return err
	}
}

// noteRemoval records a hunter death when the server has removed the creature.
// The caller must not write after it returns true.
func (p *realPlayer) noteRemoval() bool {
	if p.game == nil || !p.game.V.Removed {
		return false
	}
	if p.profile == hunter && !p.dead {
		p.hunterDeath()
	} else if p.profile == churn && !p.churnDead {
		// Same removal the hunter counts, without the hunter death action.
		p.churnDead = true
		p.r.noteChurnDeath()
	}
	return true
}

// noteFault reads what is still queued after a write or pong error.
// Removal in that backlog is not a lost session.
func (p *realPlayer) noteFault(operation string, err error) {
	if p.game != nil && !p.game.V.Removed {
		_ = p.drainPending()
	}
	p.broken = true
	if p.noteRemoval() || p.r.pacer.ctx.Err() != nil {
		return
	}
	p.failure("unexpected_disconnect", operation, err)
}

func (p *realPlayer) xlogSession() bool { return p.churnExits%3 == 0 }

func (p *realPlayer) xlogTarget() uint32 {
	if p.r.target != "" {
		return nearestNamedMonster(p.game.V, p.r.target)
	}
	return p.monster(false)
}

func (p *realPlayer) expireChurn() {
	xlog := p.xlogSession()
	p.churnExits++
	if !xlog {
		if p.churnExits%3 == 0 {
			p.disconnect("drop")
		} else {
			p.disconnect("logout")
		}
		return
	}

	id := p.xlogTarget()
	if id == 0 {
		p.returnToHunt()
		if p.game == nil {
			return
		}
		id = p.xlogTarget()
	}
	// A sword only hits the next square. A long session can leave the creature
	// on screen but farther away, so close that gap before the swing.
	if id != 0 && !p.attackReach(id) {
		p.closeForAttack(id)
	}
	reached := id != 0 && p.attackReach(id)
	damage := false
	attackSent := false
	if reached {
		attack := pendingAction{kind: attack, target: strings.ToLower(p.game.V.Creatures[id].Name)}
		started := time.Now()
		attackSent = p.send("attack", func() error { return p.game.Attack(id) })
		if attackSent {
			damage = p.wait("attack", func(e testclient.Event) bool {
				return attack.observe(p.game.V, p.account.character, e)
			}, p.r.timeout)
			p.r.action("attack", true, damage, time.Since(started))
		}
	}
	attempt := p.xlogSnapshot(id, reached)
	attempt.AttackSent = attackSent
	attempt.Damage = damage
	attempt.Deadline = attackSent && !damage
	p.r.mu.Lock()
	if id != 0 {
		p.r.result.Xlog.TargetVisible++
	}
	if damage {
		p.r.result.Xlog.DamageConfirmed++
	}
	p.r.result.Xlog.Attempts = append(p.r.result.Xlog.Attempts, attempt)
	p.r.result.Xlog.Eligible = inRangeCount(p.r.result.Xlog.Attempts)
	p.r.mu.Unlock()
	switch {
	case p.broken:
		p.disconnect("")
	case damage && !p.game.V.Removed && p.r.pacer.ctx.Err() == nil:
		p.disconnect("xlog")
	default:
		p.disconnect("logout")
	}
}

func (p *realPlayer) recordFailure(category, operation, detail string, err error) {
	const maxFailureText = 1024
	replacements := make([]string, 0, 4)
	for _, credential := range []string{p.account.password, p.account.name} {
		if credential != "" {
			replacements = append(replacements, credential, "[redacted]")
		}
	}
	redact := strings.NewReplacer(replacements...)
	clean := func(text string) string {
		text = redact.Replace(text)
		return text[:min(len(text), maxFailureText)]
	}
	failure := failureDetail{Category: category, Phase: "realistic", Profile: p.profile,
		Character: clean(p.account.character), Operation: operation, Detail: clean(detail),
		ErrorClass: ioErrorClass(err)}
	if err != nil {
		failure.Error = clean(err.Error())
	}
	if p.game != nil {
		if op, at, ok := p.game.LastInput(); ok {
			failure.LastOpcode = int(op)
			if !p.r.start.IsZero() {
				if secs := at.Sub(p.r.start).Seconds(); secs > 0 {
					failure.LastOpcodeAt = secs
				}
			}
		}
		failure.LocalPort = p.game.LocalPort()
	}
	p.r.recordFailure(failure)
}

func ioErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.EPIPE):
		return "EPIPE"
	case errors.Is(err, syscall.ECONNRESET):
		return "ECONNRESET"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "EOF"
	default:
		return ""
	}
}

func (p *realPlayer) failure(category, operation string, err error) {
	detail := ""
	if time.Since(p.noticeAt) <= p.r.timeout {
		detail = p.notice
	}
	if category == "unexpected_disconnect" && p.idleWarning != "" && p.idleWarning != detail {
		if detail == "" {
			detail = p.idleWarning
		} else {
			detail = p.idleWarning + " | " + detail
		}
	}
	p.recordFailure(category, operation, detail, err)
}

func (p *realPlayer) clearNotices() {
	p.idleWarning, p.notice = "", ""
	p.noticeAt = time.Time{}
}

func (p *realPlayer) poll(wait time.Duration, operation string) []testclient.Event {
	p.servicePartner()
	events, err := p.receiveEvents(wait)
	if err != nil && !errors.Is(err, testclient.ErrReadTimeout) && !p.broken {
		p.noteFault(operation, err)
	}
	return events
}

func (p *realPlayer) receiveEvents(wait time.Duration) ([]testclient.Event, error) {
	events, err := p.game.RecvFor(wait)
	p.game.Hist = nil
	for _, event := range events {
		switch {
		case event.Op == 0xB4 && event.Class == byte(enums.MSG_STATUS_WARNING):
			p.r.observeScheduledSave(event.Text, time.Now())
			if strings.HasPrefix(event.Text, "You have been idle for ") {
				p.idleWarning = event.Text
			}
		case event.Op == 0x14 || event.Op == 0x15 || event.Op == 0x16 ||
			event.Op == 0xB4 && event.Class == byte(enums.MSG_STATUS_SMALL):
			p.notice, p.noticeAt = event.Text, time.Now()
		}
		p.observeMerchant(event)
		if event.Stats == nil || p.profile != hunter {
			continue
		}
		previous := p.gameStats
		p.gameStats = *event.Stats
		if previous.Level != 0 && event.Stats.Level > previous.Level {
			p.r.action("level", false, true, 0)
		}
		if previous.Level != 0 && event.Stats.Experience > previous.Experience {
			p.r.action("experience", false, true, 0)
		}
	}
	return events, err
}

type confirmation func(testclient.Event) bool

func (p *realPlayer) wait(operation string, match confirmation, timeout time.Duration, observe ...func([]testclient.Event)) bool {
	deadline := time.Now().Add(timeout)
	for p.canReceive() {
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		events := p.poll(min(left, 100*time.Millisecond), operation)
		if len(events) > 0 {
			for _, observer := range observe {
				observer(events)
			}
		}
		for _, event := range events {
			if match(event) {
				return true
			}
		}
	}
	return false
}

func (p *realPlayer) canReceive() bool {
	// In-flight stock changes can arrive after the run is canceled.
	return !p.broken && !p.game.V.Removed && (p.profile == merchant || p.profile == hunter || p.r.pacer.ctx.Err() == nil)
}

func opIs(op byte) confirmation {
	return func(e testclient.Event) bool { return e.Op == op }
}

func (p *realPlayer) send(name string, send func() error) bool {
	if p.r.pacer.ctx.Err() != nil || p.broken {
		return false
	}
	if err := send(); err != nil {
		p.noteFault(name, err)
		p.r.action(name, false, false, 0)
		return false
	}
	return true
}

func (p *realPlayer) do(name string, send func() error, receiver *realPlayer, match confirmation, observe ...func([]testclient.Event)) bool {
	started := time.Now()
	if !p.send(name, send) {
		return false
	}
	ok := match != nil && receiver.wait(name, match, p.r.timeout, observe...)
	p.r.action(name, true, ok, time.Since(started))
	return ok
}

func (p *realPlayer) play(peer *realPlayer) {
	switch p.profile {
	case hunter:
		p.hunt()
	case merchant, social:
		// Speech, trade, and channels leave the idle timer running. A facing change clears it.
		p.do("turn", func() error { return p.game.Turn(position.Direction(p.step % 4)) }, p, nil)
		if p.broken {
			break
		}
		if p.profile == merchant {
			p.merchantTurn(peer)
		} else {
			p.socialTurn(peer)
		}
	case churn:
		// The sword only reaches the next square. A random step with nothing
		// on screen walks off the stand where the named creature spawns.
		p.noteHunt()
		if p.step%2 == 0 {
			id := p.xlogTarget()
			switch {
			case id != 0 && p.attackReach(id):
				direction := position.Direction((p.step / 2) % 2)
				p.do("turn", func() error { return p.game.Turn(direction) }, p, nil)
			case id != 0:
				p.stepToward(id)
			default:
				p.returnTowardHunt()
			}
		} else {
			p.speak()
		}
	}
	p.step++
}

func (p *realPlayer) pruneMap() {
	v := p.game.V
	if len(v.Tiles) < 5000 && len(v.Creatures) < 5000 {
		return
	}
	for spot := range v.Tiles {
		if !position.AreInRange3(22, 20, 7, v.Pos, spot) {
			delete(v.Tiles, spot)
		}
	}
	for id, spot := range v.CreaturePos {
		if !position.AreInRange3(22, 20, 7, v.Pos, spot) {
			delete(v.CreaturePos, id)
		}
	}
	for id := range v.Creatures {
		if _, ok := v.CreaturePos[id]; !ok && id>>30 == 1 {
			delete(v.Creatures, id)
		}
	}
}

func (p *realPlayer) walk() {
	from := p.game.V.Pos
	dirs := []position.Direction{position.NORTH, position.EAST, position.SOUTH, position.WEST}
	d := dirs[p.rng.Intn(len(dirs))]
	p.do("walk", func() error {
		if p.step%3 == 0 {
			return p.game.AutoWalk([]position.Direction{d})
		}
		return p.game.Move(d)
	}, p, func(e testclient.Event) bool {
		return (e.Op == 0x6D || e.Op == 0x64 || e.Op == 0xBE || e.Op == 0xBF) && p.game.V.Pos != from
	})
}

func (p *realPlayer) monster(preferred bool) uint32 {
	if preferred {
		if id := visibleTarget(p.game.V, p.r.target); id != 0 {
			return id
		}
	}
	var id uint32
	v := p.game.V
	for candidate, pos := range v.CreaturePos {
		c := v.Creatures[candidate]
		if candidate>>30 == 1 && c != nil && c.Health > 0 &&
			position.AreInRange3(7, 5, 0, v.Pos, pos) && (id == 0 || candidate < id) {
			id = candidate
		}
	}
	return id
}

func (p *realPlayer) hit(id uint32) bool {
	return p.do("attack", func() error { return p.game.Attack(id) }, p, func(e testclient.Event) bool {
		return e.Op == 0xB4 && e.Class == byte(enums.MSG_STATUS_DEFAULT) && strings.HasPrefix(e.Text, "You deal ")
	})
}

func (p *realPlayer) speak() {
	const words = "hello from soak"
	p.do("chat", func() error { return p.game.Say(enums.SPEAK_SAY, words) }, p, func(e testclient.Event) bool {
		return e.Op == 0xAA && e.Text == words && strings.EqualFold(e.Name, p.account.character)
	})
}

func (r *realisticRun) operate(ctx context.Context, a account, keepalive time.Duration) {
	p := &realPlayer{r: r, account: a, profile: "gm"}
	closeGame := func(graceful bool) {
		if graceful {
			_ = p.game.Logout()
		}
		_ = p.game.Close()
		p.game = nil
	}
	defer func() {
		if p.game != nil {
			closeGame(!p.broken)
		}
	}()

	type command struct{ name, text, ack string }
	commands := []command{{"save", "/save", ""}, {"reload", "/reload monsters", "Reloaded successfully."}}
	if r.raid != "" {
		commands = append(commands, command{"raid", "/raid " + r.raid, "Raid started."})
	}
	next, nextTurn, retryAt := time.Now(), time.Time{}, time.Time{}
	dir := position.NORTH
	for i := 0; ctx.Err() == nil; {
		cmd := commands[i%len(commands)]
		now := time.Now()
		if p.game == nil {
			if now.Before(retryAt) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Until(retryAt)):
				}
			}
			game, fail, detail, err := r.connect(a, false)
			if game == nil {
				if fail != "" {
					p.recordFailure("ops_"+fail, cmd.name, detail, err)
				}
				retryAt = time.Now().Add(time.Second)
				continue
			}
			p.game, p.broken = game, false
			p.clearNotices()
			nextTurn = time.Now().Add(keepalive)
			continue
		}
		switch {
		case p.game.V.Removed:
			p.failure("unexpected_disconnect", cmd.name, errors.New("server removed the GM character"))
			closeGame(true)
		case p.broken:
			closeGame(false)
		case !now.Before(next):
			send := func() error { return p.game.Say(enums.SPEAK_SAY, cmd.text) }
			if cmd.name == "save" {
				r.sendSave(ctx, p, send)
			} else if !p.confirmGMCommand(cmd.name, cmd.ack, send) {
				continue
			}
			i++
			next = time.Now().Add(r.opsEvery)
		case !now.Before(nextTurn):
			p.do("keepalive", func() error { return p.game.Turn(dir) }, p, nil)
			if dir == position.NORTH {
				dir = position.EAST
			} else {
				dir = position.NORTH
			}
			nextTurn = time.Now().Add(keepalive)
		default:
			p.poll(min(100*time.Millisecond, next.Sub(now), nextTurn.Sub(now)), cmd.name)
		}
	}
}

func (p *realPlayer) confirmGMCommand(name, ack string, send func() error) bool {
	started := time.Now()
	if !p.send(name, send) {
		return false
	}
	var refusal string
	replied := p.wait(name, func(e testclient.Event) bool {
		if e.Op != 0xB4 || e.Class != byte(enums.MSG_STATUS_CONSOLE_BLUE) {
			return false
		}
		switch {
		case e.Text == ack:
			return true
		case name == "reload" && e.Text == "Failed to reload.",
			name == "raid" && strings.HasPrefix(e.Text, "Could not execute raid."):
			refusal = e.Text
			return true
		}
		return false
	}, p.r.timeout)
	ok := replied && refusal == ""
	p.r.action(name, true, ok, time.Since(started))
	if replied {
		if refusal != "" {
			p.recordFailure("ops_command_refused", name, refusal, nil)
		}
		return true
	}
	if p.r.pacer.ctx.Err() != nil {
		return false
	}
	if p.broken || p.game.V.Removed {
		p.recordFailure("ops_command_indeterminate", name, "Connection closed after send and before confirmation.", nil)
		return false
	}
	p.failure("ops_missing_confirmation", name, testclient.ErrReadTimeout)
	return true
}

type saveWindow struct {
	start, until time.Time
}

func (r *realisticRun) activeSaveUntil(at time.Time) time.Time {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	var until time.Time
	for _, w := range []saveWindow{{r.saveStart, r.saveUntil}, r.scheduledSave} {
		if !at.Before(w.start) && at.Before(w.until) && w.until.After(until) {
			until = w.until
		}
	}
	return until
}

func (r *realisticRun) saveHalfWindow() time.Duration {
	return max(r.timeout, 2500*time.Millisecond)
}

func (r *realisticRun) observeScheduledSave(text string, at time.Time) {
	switch text {
	case "Full server save within 30 seconds, please mind it may freeze!",
		"Server save within 30 seconds, please mind it may freeze!":
	default:
		return
	}
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	w := r.scheduledSave
	// Copies can arrive after the save, and read jitter can shorten the observed cycle.
	if w.start.IsZero() || !at.Before(w.start.Add(scheduledSaveCooldown-scheduledSaveLead)) {
		r.scheduledSave = saveWindow{at.Add(scheduledSaveLead), at.Add(30*time.Second + 2*r.saveHalfWindow())}
	}
}

func (r *realisticRun) sendSave(ctx context.Context, p *realPlayer, send func() error) {
	r.saveSendMu.Lock()
	defer r.saveSendMu.Unlock()

	start := time.Now()
	// The GM command sends no acknowledgement of completion.
	until := start.Add(2 * r.saveHalfWindow())
	deadline, ok := ctx.Deadline()
	r.saveMu.Lock()
	skip := start.Before(r.saveUntil) || (ok && !until.Before(deadline))
	r.saveMu.Unlock()
	if skip {
		return
	}
	p.do("save", func() error {
		if err := send(); err != nil {
			return err
		}
		r.saveMu.Lock()
		r.saveStart, r.saveUntil = start, until
		r.saveMu.Unlock()
		return nil
	}, p, nil)
}
