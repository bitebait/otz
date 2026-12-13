// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "testing"

func TestConn_AdmissionTicketIDReadsTheTrackedTicket(t *testing.T) {
	if (*Conn)(nil).AdmissionTicketID() != 0 {
		t.Fatal("nil connection returned a ticket")
	}
	m := NewManager(Options{})
	t.Cleanup(func() { m.Stop(); m.Wait() })
	c := newConn(m, &closeStubSocket{}, nil)
	if c.AdmissionTicketID() != 0 {
		t.Fatal("disabled fence returned a ticket")
	}
	gate := newFence("boot")
	gate.state = "open"
	a := installFence(t, m, gate)
	if !a.track(c, false, AdmissionGame, grantKey{}) {
		t.Fatal("track failed")
	}
	a.mu.Lock()
	want := c.admissionID
	a.mu.Unlock()
	if want == 0 || c.AdmissionTicketID() != want {
		t.Fatalf("ticket = %d, want %d", c.AdmissionTicketID(), want)
	}
	a.mu.Lock()
	c.admissionID = want + 3
	a.mu.Unlock()
	if got := c.AdmissionTicketID(); got != want+3 {
		t.Fatalf("ticket = %d, want %d", got, want+3)
	}
}
