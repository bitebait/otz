// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "time"

// xlogConfirmedFloor is the number of confirmed fights the window is asked to host.
// The schedule keeps half again as many attempts, after the login refusals below.
const xlogConfirmedFloor = 8

const (
	// globalSaveClose is the closing warning: new logins are refused until the world opens.
	globalSaveClose = 5 * time.Minute
	// announcedSavePeriod is the closest spacing of an announced world save.
	// announcedSaveHold is the maintenance refusal that follows each warning.
	announcedSavePeriod = 5 * time.Minute
	announcedSaveHold   = time.Second
)

// xlogLoginBlackout is the time a new login can be refused: one global-save
// close, plus one maintenance hold for every announced save in the open time.
func xlogLoginBlackout(window time.Duration) time.Duration {
	if window <= 0 {
		return 0
	}
	closed := globalSaveClose
	if closed > window {
		closed = window
	}
	open := window - closed
	holds := 0
	if open > 0 {
		holds = int(open/announcedSavePeriod) + 1
	}
	return closed + time.Duration(holds)*announcedSaveHold
}

func (r *realisticRun) xlogStartSkew() time.Duration {
	if r.bots <= 1 || r.ramp <= 0 {
		return 0
	}
	return time.Duration(r.bots-1) * time.Second / time.Duration(r.ramp)
}

// xlogAttemptCount is how many fight exits finish inside window when every
// session lasts session, every login lasts login, and the gap between them is gap.
// Fights are every third exit. The first exit is a fight.
func xlogAttemptCount(window, session, gap, login, skew time.Duration, bots int) int {
	if bots <= 0 || session <= 0 || window <= 0 {
		return 0
	}
	const stride = 3
	n := 0
	for k := 1; k <= 10000; k++ {
		between := time.Duration(stride * (k - 1))
		done := skew + (between+1)*(login+session) + between*gap
		if done > window || done < 0 {
			break
		}
		n = k
	}
	return n * bots
}

// xlogSessionCap shortens every churn session when the longest configured
// session cannot host half again as many attempts as the confirmed floor,
// and the shortest one can. Runs that cannot reach that floor keep their mix.
func (r *realisticRun) xlogSessionCap() (time.Duration, bool) {
	floor := xlogConfirmedFloor * 3 / 2
	bots := churnCount(r.bots)
	if r.target == "" || bots == 0 || r.sessionMin <= 0 || r.sessionMax < r.sessionMin {
		return 0, false
	}
	fight := r.duration - xlogLoginBlackout(r.duration)
	if fight < 0 {
		fight = 0
	}
	gap, login, skew := r.thinkMax, r.timeout, r.xlogStartSkew()
	if xlogAttemptCount(fight, r.sessionMax, gap, login, skew, bots) >= floor {
		return 0, false
	}
	if xlogAttemptCount(fight, r.sessionMin, gap, login, skew, bots) < floor {
		return 0, false
	}
	lo, hi := r.sessionMin, r.sessionMax
	best := r.sessionMin
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if xlogAttemptCount(fight, mid, gap, login, skew, bots) >= floor {
			best = mid
			lo = mid + 1
			continue
		}
		if mid == 0 {
			break
		}
		hi = mid - 1
	}
	return best, true
}

func churnCount(bots int) int {
	if bots <= 0 {
		return 0
	}
	n := 0
	for _, p := range mixProfiles(bots, 0) {
		if p == churn {
			n++
		}
	}
	return n
}

func (p *realPlayer) xlogSnapshot(id uint32, inRange bool) xlogAttempt {
	attempt := xlogAttempt{
		Character: p.account.character, TargetDist: -1, InRange: inRange, TargetVisible: id != 0,
	}
	if p.game == nil {
		return attempt
	}
	at := p.game.V.Pos
	attempt.Pos = tilePos{X: at.X, Y: at.Y, Z: at.Z}
	attempt.VisibleRotworms = visibleNamed(p.game.V, p.r.target)
	if id != 0 {
		if pos, ok := p.game.V.CreaturePos[id]; ok {
			attempt.TargetDist = chebyshev(at, pos)
		}
	}
	return attempt
}
