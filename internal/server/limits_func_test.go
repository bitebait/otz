// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync"
	"testing"
	"time"
)

// r3777 reads the current login limits at each use.
func TestLimitsFuncIsReadAtEachUse(t *testing.T) {
	ip := uint32(0x0100007F)
	lenient := Limits{LoginTries: 1000, RetryTimeout: 0, LoginTimeout: 0}

	t.Run("loginTries", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		cur := lenient
		cur.LoginTimeout = 5 * time.Second
		m := NewManager(Options{Now: ck.now, LimitsFunc: func() Limits { return cur }})
		for i := 0; i < 5; i++ {
			m.AddAttempt(ip, 1, false)
		}
		if m.IsDisabled(ip, 2) {
			t.Fatal("loginTries 1000 blocked")
		}
		cur.LoginTries = 3
		if !m.IsDisabled(ip, 2) {
			t.Error("loginTries reloaded 3 did not block the IP with 5 errors")
		}
		cur.LoginTries = 0
		if m.IsDisabled(ip, 2) {
			t.Error("reloaded loginTries 0 should stop blocking")
		}
	})

	t.Run("loginTimeout", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		cur := Limits{LoginTries: 3, RetryTimeout: 30 * time.Second, LoginTimeout: 0}
		m := NewManager(Options{Now: ck.now, LimitsFunc: func() Limits { return cur }})
		for i := 0; i < 4; i++ {
			m.AddAttempt(ip, 1, false)
		}
		if m.IsDisabled(ip, 2) {
			t.Fatal("loginTimeout 0 blocked")
		}
		cur.LoginTimeout = 5 * time.Second
		if !m.IsDisabled(ip, 2) {
			t.Error("loginTimeout 5 reloaded s did not block")
		}
		ck.t = ck.t.Add(6 * time.Second)
		if m.IsDisabled(ip, 2) {
			t.Error("the block should expire with the current loginTimeout")
		}
	})

	t.Run("retryTimeout", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		cur := Limits{LoginTries: 3, RetryTimeout: 0, LoginTimeout: 5 * time.Second}
		m := NewManager(Options{Now: ck.now, LimitsFunc: func() Limits { return cur }})
		for i := 0; i < 6; i++ {
			m.AddAttempt(ip, 1, true)
		}
		if m.IsDisabled(ip, 2) || m.logins[ip].loginsAmount != 0 {
			t.Fatalf("retryTimeout 0: count %d", m.logins[ip].loginsAmount)
		}
		cur.RetryTimeout = 30 * time.Second
		for i := 0; i < 4; i++ {
			m.AddAttempt(ip, 1, true) // A success within the retry interval still increments the attempt count.
		}
		if !m.IsDisabled(ip, 2) {
			t.Errorf("retryTimeout 30 reloaded s did not accumulate: count %d", m.logins[ip].loginsAmount)
		}
	})

	t.Run("SetLimits applies without LimitsFunc", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		m := NewManager(Options{Now: ck.now})
		for i := 0; i < 4; i++ {
			m.AddAttempt(ip, 1, false)
		}
		if !m.IsDisabled(ip, 2) {
			t.Fatal("the original default should block")
		}
		m.SetLimits(Limits{LoginTries: 0, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second})
		if m.IsDisabled(ip, 2) {
			t.Error("SetLimits stopped being valid without LimitsFunc")
		}
	})
}

type limitsSwitch struct {
	mu  sync.Mutex
	cur Limits
}

func (l *limitsSwitch) get() Limits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cur
}

func (l *limitsSwitch) set(v Limits) {
	l.mu.Lock()
	l.cur = v
	l.mu.Unlock()
}

// r3777 reads the current limits and failure history under the same lock.
func TestLimitsAndHistoryAreReadInTheSameCriticalSection(t *testing.T) {
	ip := uint32(0x0100007F)

	t.Run("limit read under limMu", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		var m *Manager
		var reads, lockFree int
		m = NewManager(Options{Now: ck.now, LimitsFunc: func() Limits {
			reads++
			if m.limMu.TryLock() {
				lockFree++
				m.limMu.Unlock()
			}
			return Limits{LoginTries: 3, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second}
		}})
		m.AddAttempt(ip, 1, false)
		m.IsDisabled(ip, 2)
		if reads != 2 {
			t.Fatalf("reads = %d, expected 2 (AddAttempt and IsDisabled)", reads)
		}
		if lockFree != 0 {
			t.Errorf("%d read(s) of the limits outside of limMu", lockFree)
		}
	})

	// Pause IsDisabled after loading the limits to test concurrent updates deterministically.
	t.Run("concurrent probe, limit 3, count 3 or 4, then limit 10", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		lim := &limitsSwitch{cur: Limits{LoginTries: 3, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second}}
		var armed bool
		paused, resume := make(chan struct{}), make(chan struct{})
		m := NewManager(Options{Now: ck.now, LimitsFunc: func() Limits {
			l := lim.get()
			if armed {
				armed = false
				close(paused)
				<-resume
			}
			return l
		}})
		for i := 0; i < 3; i++ {
			m.AddAttempt(ip, 1, false)
		}

		result := make(chan bool, 1)
		armed = true
		go func() { result <- m.IsDisabled(ip, 2) }()
		<-paused
		if m.limMu.TryLock() {
			m.limMu.Unlock()
			lim.set(Limits{LoginTries: 10, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second})
			m.AddAttempt(ip, 1, false)
		}
		close(resume)
		select {
		case disabled := <-result:
			if disabled {
				t.Error("IsDisabled refused with the limit read 3 before and the count stored 4 after: the two valid orders allow")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("IsDisabled did not return")
		}
		lim.set(Limits{LoginTries: 10, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second})
		m.AddAttempt(ip, 1, false)
		if m.IsDisabled(ip, 2) {
			t.Error("4 failures with loginTries 10 should not refuse")
		}
	})
}
