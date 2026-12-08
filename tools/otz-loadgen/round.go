// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"sync"
	"time"

	"github.com/bitebait/otz/internal/testclient"
)

type outcome struct {
	admitted, lost bool
	failure        string
	refusal        string
	actions        [len(actionNames)]actionCount
}

type round struct {
	options
	ctx          context.Context
	cancel       context.CancelFunc
	items        testclient.ItemInfo
	grants       chan struct{}
	ready        chan struct{}
	plateau      chan struct{}
	start        time.Time // Published by closing plateau.
	firstFailure *failureDetail
	failureOnce  sync.Once
}

func runRound(ctx context.Context, o options, accounts []account, info testclient.ItemInfo) report {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := round{options: o, ctx: ctx, cancel: cancel, items: info, grants: make(chan struct{}),
		ready: make(chan struct{}, o.bots), plateau: make(chan struct{})}
	rampDone := make(chan struct{})
	go func() {
		defer close(rampDone)
		r.openSlots()
	}()
	results := make(chan outcome, o.bots)
	for i, a := range accounts {
		go func() { results <- r.bot(a, i) }()
	}

	out := report{Seed: o.seed, Requested: o.bots, Actions: make(map[string]actionCount), Failures: make(map[string]int)}
	r.runPlateau(&out)
	r.collectResults(&out, results, len(accounts))
	cancel()
	<-rampDone
	return out
}

func (r *round) runPlateau(out *report) {
	ready := 0
	for ready < r.bots && r.ctx.Err() == nil {
		select {
		case <-r.ready:
			ready++
		case <-r.ctx.Done():
		}
	}
	if ready == r.bots && r.ctx.Err() == nil {
		r.start = time.Now()
		close(r.plateau)
		t := time.NewTimer(r.duration)
		select {
		case <-t.C:
			out.DurationSeconds = r.duration.Seconds()
		case <-r.ctx.Done():
			out.DurationSeconds = min(time.Since(r.start), r.duration).Seconds()
		}
		t.Stop()
		out.PeakActive = ready
	} else {
		out.Failures["admission_incomplete"]++
	}
}

func (r *round) openSlots() {
	for {
		select {
		case r.grants <- struct{}{}:
		case <-r.ctx.Done():
			return
		}
		// Pace both connections together, below the legacy limit of ten per window.
		t := time.NewTimer(time.Second / time.Duration(r.ramp))
		select {
		case <-t.C:
		case <-r.ctx.Done():
			t.Stop()
			return
		}
	}
}

func (r *round) open(ctx context.Context) bool {
	select {
	case <-r.grants:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (r *round) onPlateau() bool {
	select {
	case <-r.plateau:
		return true
	default:
		return false
	}
}

func (r *round) bot(a account, index int) (res outcome) {
	var g *testclient.Game
	var failureErr error
	phase := "login"
	defer func() {
		if res.failure != "" {
			r.failureOnce.Do(func() {
				detail := &failureDetail{Category: res.failure, Phase: phase, Detail: res.refusal}
				if failureErr != nil {
					detail.Error = failureErr.Error()
				}
				r.firstFailure = detail
			})
			if !r.onPlateau() {
				r.cancel()
			}
		}
		if g != nil {
			_ = g.Logout()
			_ = g.Close()
		}
	}()
	if !r.open(r.ctx) {
		return res
	}
	endpoint, a, failure, detail, err := r.loginCharacter(a)
	if failure != "" {
		res.failure, res.refusal, failureErr = failure, detail, err
		return res
	}
	if !r.open(r.ctx) {
		return res
	}
	phase = "game_connect"
	g, err = testclient.DialGameContext(r.ctx, endpoint, testclient.GameParams{Account: a.name, Password: a.password,
		Character: a.character, Timeout: r.timeout, Items: r.items})
	if err != nil {
		res.failure, failureErr = "game_transport", err
		return res
	}
	phase = "game_entry"
	res.failure, res.refusal, failureErr = enterGame(r.ctx, g, r.timeout)
	if res.failure != "" {
		return res
	}
	res.admitted = true
	r.ready <- struct{}{}
	res.failure, failureErr = r.play(g, a, index, &res.actions)
	phase = "ramp"
	if r.onPlateau() {
		phase = "plateau"
	}
	res.lost = res.failure != ""
	return res
}
