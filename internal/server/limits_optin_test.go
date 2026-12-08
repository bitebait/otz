// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"
	"time"
)

func TestLoginBlockSameProtocolOptIn(t *testing.T) {
	const (
		ip           = uint32(0x0100007F)
		protocol     = int32(0x01)
		gameProtocol = int32(0x0A)
	)
	t.Run("legacy successful logins", func(t *testing.T) {
		ck := &clock{time.Unix(1_700_000_000, 0)}
		m := NewManager(Options{Now: ck.now})
		for i := 0; i < 4; i++ {
			m.AddAttempt(ip, protocol, true)
			ck.t = ck.t.Add(time.Second)
		}
		m.AddAttempt(ip, protocol, true)
		if m.IsDisabled(ip, protocol) || !m.IsDisabled(ip, gameProtocol) {
			t.Fatal("legacy mode must only block a different protocol")
		}
	})

	t.Run("valid logins and mixed protocol failure threshold", func(t *testing.T) {
		limits := DefaultLimits()
		limits.LoginBlockSameProtocol = true
		ck := &clock{time.Unix(1_700_000_000, 0)}
		m := NewManager(Options{Now: ck.now, Limits: limits})
		protocols := [...]int32{protocol, gameProtocol}
		for i := 0; i < 4; i++ {
			if m.IsDisabled(ip, protocol) || m.IsDisabled(ip, gameProtocol) {
				t.Fatal("valid logins within 30s must not block")
			}
			m.AddAttempt(ip, protocols[i%len(protocols)], true)
			ck.t = ck.t.Add(time.Second)
		}
		if m.IsDisabled(ip, protocol) || m.IsDisabled(ip, gameProtocol) {
			t.Fatal("four valid logins within 30s must not block")
		}
		for i := 0; i < limits.LoginTries; i++ {
			m.AddAttempt(ip, protocols[i%len(protocols)], false)
		}
		if m.IsDisabled(ip, protocol) {
			t.Fatal("login blocked at the threshold")
		}
		m.AddAttempt(ip, protocols[limits.LoginTries%len(protocols)], false)
		if !m.IsDisabled(ip, protocol) || !m.IsDisabled(ip, gameProtocol) {
			t.Fatal("login admitted while opt-in block was active")
		}
		ck.t = ck.t.Add(time.Second)
		m.AddAttempt(ip, protocol, false)
		if got := m.logins[ip].loginsAmount; got != int32(limits.LoginTries+2) {
			t.Fatalf("failures during an active block = %d, want %d", got, limits.LoginTries+2)
		}
		m.AddAttempt(ip, gameProtocol, true)
		if m.logins[ip].loginsAmount != 0 || !m.IsDisabled(ip, protocol) {
			t.Fatal("an in-flight success must clear the count and preserve the active block")
		}
		ck.t = ck.t.Add(limits.LoginTimeout - time.Second)
		if m.IsDisabled(ip, protocol) || m.IsDisabled(ip, gameProtocol) {
			t.Fatal("login blocked after the window expired")
		}
	})

	t.Run("block expiry preserves the failure count", func(t *testing.T) {
		limits := DefaultLimits()
		limits.LoginBlockSameProtocol = true
		ck := &clock{time.Unix(1_700_000_000, 0)}
		m := NewManager(Options{Now: ck.now, Limits: limits})
		for i := 0; i <= limits.LoginTries; i++ {
			m.AddAttempt(ip, protocol, false)
		}
		ck.t = ck.t.Add(limits.LoginTimeout)
		if m.IsDisabled(ip, gameProtocol) {
			t.Fatal("login blocked after the window expired")
		}
		m.AddAttempt(ip, gameProtocol, false)
		if !m.IsDisabled(ip, protocol) {
			t.Fatal("a failure within retryTimeout must reapply the block")
		}
		ck.t = ck.t.Add(limits.RetryTimeout)
		m.AddAttempt(ip, gameProtocol, false)
		if m.IsDisabled(ip, protocol) {
			t.Fatal("a failure after retryTimeout must start a fresh count")
		}
	})

	for name, breakStreak := range map[string]func(*Manager, *clock){
		"successful login": func(m *Manager, _ *clock) { m.AddAttempt(ip, gameProtocol, true) },
		"retry timeout":    func(_ *Manager, ck *clock) { ck.t = ck.t.Add(DefaultLimits().RetryTimeout) },
	} {
		t.Run(name, func(t *testing.T) {
			limits := DefaultLimits()
			limits.LoginBlockSameProtocol = true
			ck := &clock{time.Unix(1_700_000_000, 0)}
			m := NewManager(Options{Now: ck.now, Limits: limits})
			for i := 0; i < limits.LoginTries; i++ {
				m.AddAttempt(ip, protocol, false)
			}
			breakStreak(m, ck)
			m.AddAttempt(ip, protocol, false)
			if m.IsDisabled(ip, protocol) {
				t.Fatal("a broken streak must start a new failure count")
			}
		})
	}
}
