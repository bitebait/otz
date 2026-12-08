// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"sync"
	"time"
)

func (e *engine) windowTimer(d time.Duration) (<-chan time.Time, func()) {
	if e.newTimer != nil {
		return e.newTimer(d)
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (e *engine) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

// waitDialTurn spaces new session dials across workers.
// The admission window counts the attempt that closes it, so a pace of one
// dial per 100ms still blocks a single address; the interval has to stay slower.
func (e *engine) waitDialTurn() bool {
	if e.cfg.dialInterval <= 0 {
		return e.ctx.Err() == nil
	}
	e.paceMu.Lock()
	now := e.clock()
	granted := now
	if !e.nextDial.IsZero() && now.Before(e.nextDial) {
		granted = e.nextDial
	}
	e.nextDial = granted.Add(e.cfg.dialInterval)
	wait := granted.Sub(now)
	notify := e.onDialSlot
	e.paceMu.Unlock()
	if notify != nil {
		notify(granted)
	}
	if wait <= 0 {
		return e.ctx.Err() == nil
	}
	ch, stop := e.paceWait(wait)
	if stop != nil {
		defer stop()
	}
	select {
	case <-e.ctx.Done():
		return false
	case <-ch:
		return e.ctx.Err() == nil
	}
}

func (e *engine) paceWait(d time.Duration) (<-chan time.Time, func()) {
	if e.paceTimer != nil {
		return e.paceTimer(d)
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (e *engine) execute(start time.Time) resilienceReport {
	var timer sync.WaitGroup
	timer.Add(1)
	go func() {
		defer timer.Done()
		wait, stop := e.windowTimer(e.cfg.duration)
		if stop != nil {
			defer stop()
		}
		select {
		case <-wait:
			e.ranFull.Store(true)
			e.cancel()
		case <-e.ctx.Done():
		}
	}()
	e.run()
	e.holdWindow()
	e.cancel()
	timer.Wait()
	return e.report(start, time.Now())
}

// holdWindow keeps a refused run until the deadline. A fatal error has already
// cancelled the context, so that run must not count as a full window.
func (e *engine) holdWindow() {
	if !e.stopNew.Load() || e.counts.fatal.Load() {
		return
	}
	if e.onWindowWait != nil {
		e.onWindowWait()
	}
	<-e.ctx.Done()
}
