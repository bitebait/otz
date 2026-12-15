// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/testclient"
)

const (
	maintenanceRefusal      = "recusado (0x14): Gameworld is under maintenance, please re-connect in a while."
	loginMaintenanceRefusal = "recusado (0x0A): Server is under maintenance, please re-connect in a while."
	maintenanceBackoff      = 200 * time.Millisecond
)

func (r *round) loginCharacter(a account) (string, account, string, string, error) {
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	reply, err := testclient.LoginContext(ctx, r.login, testclient.LoginParams{Account: a.name, Password: a.password, Timeout: r.timeout})
	if err != nil {
		return "", a, "login_transport", "", err
	}
	if reply.Refusal != nil {
		return "", a, "login_refused", reply.Refusal.Error(), nil
	}
	var endpoint string
	for _, char := range reply.Chars {
		if strings.EqualFold(char.Name, a.character) {
			a.character = char.Name
			ip := netip.AddrFrom4([4]byte{byte(char.IP), byte(char.IP >> 8), byte(char.IP >> 16), byte(char.IP >> 24)})
			if ip.IsLoopback() && char.Port != 0 {
				endpoint = netip.AddrPortFrom(ip, char.Port).String()
			} else {
				return "", a, "non_loopback_game", "", nil
			}
			break
		}
	}
	if endpoint == "" {
		return "", a, "character_not_listed", "", nil
	}
	return endpoint, a, "", "", nil
}

func enterGame(ctx context.Context, g *testclient.Game, timeout time.Duration) (failure, detail string, err error) {
	stop := context.AfterFunc(ctx, func() { _ = g.Close() })
	defer func() {
		stop()
		if ctxErr := ctx.Err(); ctxErr != nil && (failure == "" || errors.Is(err, net.ErrClosed)) {
			_ = g.Close()
			failure, detail, err = "game_entry", "", ctxErr
		}
	}()
	if err := ctx.Err(); err != nil {
		return "game_entry", "", err
	}
	var player, worldMap bool
	end := time.Now().Add(timeout)
	for !player || !worldMap {
		event, err := g.Wait(func(e testclient.Event) bool {
			return e.Op == 0x0A || e.Op == 0x64 || e.Op == 0x14 || e.Op == 0x16
		}, time.Until(end))
		g.Hist = nil
		if err != nil {
			return "game_entry", "", err
		}
		switch event.Op {
		case 0x14, 0x16:
			refusal := testclient.Refusal{Code: event.Op, Text: event.Text}
			return "game_refused", refusal.Error(), nil
		case 0x0A:
			player = event.ID != 0
		case 0x64:
			worldMap = true
		}
	}
	return "", "", nil
}

func (r *realisticRun) sourceFor(a account) net.IP {
	if r.sources == nil || r.ipCount < 1 || r.sourceIndex == nil {
		return nil
	}
	index, ok := r.sourceIndex[a.name]
	if !ok {
		return nil
	}
	octet := r.ipFirst + index%r.ipCount
	return net.IPv4(127, 0, 0, byte(octet)).To4()
}

func (r *realisticRun) connect(a account, retrySave bool) (*testclient.Game, string, string, error) {
	ip := r.sourceFor(a)
	reply, failure, detail, err := retryAdmission(r, retrySave, func(ctx context.Context) (*testclient.LoginReply, string, string, error) {
		if err := r.sources.reserve(ctx, ip); err != nil {
			return nil, "login_transport", "", err
		}
		reply, err := testclient.LoginContext(ctx, r.login, testclient.LoginParams{
			Account: a.name, Password: a.password, Timeout: r.timeout, LocalIP: ip,
		})
		if err != nil {
			return nil, "login_transport", "", err
		}
		if reply.Refusal != nil {
			return nil, "login_refused", reply.Refusal.Error(), nil
		}
		return reply, "", "", nil
	})
	if reply == nil {
		return nil, failure, detail, err
	}
	addr, _ := netip.ParseAddrPort(r.login)
	for _, c := range reply.Chars {
		if !strings.EqualFold(c.Name, a.character) {
			continue
		}
		ip := netip.AddrFrom4([4]byte{byte(c.IP), byte(c.IP >> 8), byte(c.IP >> 16), byte(c.IP >> 24)})
		if c.Port == 0 || (ip != addr.Addr() && !(ip.IsLoopback() && addr.Addr().IsLoopback())) {
			return nil, "unexpected_game_address", "", nil
		}
		a.character = c.Name
		return r.connectGame(netip.AddrPortFrom(ip, c.Port).String(), a, retrySave)
	}
	return nil, "character_not_listed", "", nil
}

func (r *realisticRun) connectGame(addr string, a account, retrySave bool) (*testclient.Game, string, string, error) {
	return retryAdmission(r, retrySave, func(ctx context.Context) (*testclient.Game, string, string, error) {
		return r.enterCharacter(ctx, addr, a)
	})
}

func (r *realisticRun) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// admissionWait waits out one backoff. The stop func releases a wall timer.
func (r *realisticRun) admissionWait(d time.Duration) (<-chan time.Time, func()) {
	if r.wait != nil {
		return r.wait(d)
	}
	timer := time.NewTimer(d)
	return timer.C, func() { timer.Stop() }
}

func retryAdmission[T any](r *realisticRun, retrySave bool, attempt func(context.Context) (*T, string, string, error)) (*T, string, string, error) {
	ctx := r.pacer.ctx
	if !r.pacer.open(ctx) {
		return nil, "", "", nil
	}
	result, failure, detail, err := attempt(ctx)
	if roundEnded(ctx, time.Now()) && admissionInterrupted(err) {
		return nil, "", "", nil
	}
	if !retrySave || !saveAdmissionFailure(failure, detail, err) {
		return result, failure, detail, err
	}
	until := r.activeSaveUntil(r.clock())
	if until.IsZero() {
		return result, failure, detail, err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A wall deadline follows the wall clock. An injected clock has none:
	// the handshake must not spend the window, and the cutoff below uses that clock.
	if r.now == nil {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, until)
		defer stop()
	}
	for ctx.Err() == nil {
		ch, stopWait := r.admissionWait(maintenanceBackoff)
		select {
		case <-ctx.Done():
			stopWait()
			return nil, failure, detail, err
		case <-ch:
		}
		// select can take the timer when the save deadline is also due.
		// A dial with less than half a backoff left is cut by that deadline;
		// under the race detector it becomes a transport timeout and erases the refusal.
		if ctx.Err() != nil {
			break
		}
		var left time.Duration
		if r.now != nil {
			left = until.Sub(r.clock())
		} else if deadline, ok := ctx.Deadline(); ok {
			left = time.Until(deadline)
		} else {
			left = time.Until(until)
		}
		if left < maintenanceBackoff/2 {
			if r.now == nil {
				<-ctx.Done()
			}
			break
		}
		if !r.pacer.open(ctx) {
			break
		}
		r.action("login_maintain_retry", true, false, 0)
		result, nextFailure, nextDetail, nextErr := attempt(ctx)
		if roundEnded(ctx, time.Now()) && (admissionInterrupted(nextErr) || saveAdmissionFailure(nextFailure, nextDetail, nextErr)) {
			break
		}
		if !saveAdmissionFailure(nextFailure, nextDetail, nextErr) {
			return result, nextFailure, nextDetail, nextErr
		}
		failure, detail, err = nextFailure, nextDetail, nextErr
	}
	return nil, failure, detail, err
}

// roundEnded reports that the round is over for admission.
// now is the generator clock that stamps failure time. The context error is
// published from another goroutine, so it can still be nil after now has
// reached the deadline and a dial or read has already timed out.
func roundEnded(ctx context.Context, now time.Time) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && !now.Before(deadline)
}

// admissionInterrupted reports an admission cut short by the caller's context.
// A dial or read can end as an I/O timeout instead of the context error when
// both deadlines expire together. Callers require that context to have ended,
// so a timeout from an open round is unchanged.
func admissionInterrupted(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || deadlineTimeout(err)
}

// deadlineTimeout reports a dial or read stopped by a socket deadline.
// The poller returns that as an I/O timeout and does not wrap the context error.
func deadlineTimeout(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Timeout() && (op.Op == "dial" || op.Op == "read")
}

func saveAdmissionFailure(failure, detail string, err error) bool {
	switch failure {
	case "login_refused":
		return detail == loginMaintenanceRefusal
	case "game_refused":
		return detail == maintenanceRefusal
	case "game_transport", "game_entry":
		return errors.Is(err, testclient.ErrReadTimeout) || deadlineTimeout(err)
	default:
		return false
	}
}

func (r *realisticRun) enterCharacter(ctx context.Context, addr string, a account) (*testclient.Game, string, string, error) {
	ip := r.sourceFor(a)
	if err := r.sources.reserve(ctx, ip); err != nil {
		return nil, "game_transport", "", err
	}
	params := testclient.GameParams{
		Account: a.name, Password: a.password, Character: a.character, Timeout: r.timeout, Items: r.pacer.items,
		LocalIP: ip,
	}
	g, err := testclient.DialGameContext(ctx, addr, params)
	if err != nil {
		return nil, "game_transport", "", err
	}
	if fail, detail, err := enterGame(ctx, g, r.timeout); fail != "" {
		_ = g.Close()
		return nil, fail, detail, err
	}
	return g, "", "", nil
}
