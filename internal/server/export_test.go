// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "net"

// NewConnWithTicket is a socket whose fence ticket is id.
// Zero leaves the ticket unset. A positive id is stored under the controller lock.
func NewConnWithTicket(m *Manager, nc net.Conn, id uint64) *Conn {
	if nc == nil {
		nc = &closeStubSocket{}
	}
	c := newConn(m, nc, nil)
	if id == 0 {
		return c
	}
	noteTicket(c, id)
	return c
}

// SetConnTicket stores id under the controller lock that AdmissionTicketID reads.
func SetConnTicket(c *Conn, id uint64) {
	noteTicket(c, id)
}

func noteTicket(c *Conn, id uint64) {
	a := c.m.admission()
	if a == nil {
		a = newAdmission(c.m, nil)
		c.m.fence.Store(a)
	}
	a.mu.Lock()
	c.admissionID = id
	a.mu.Unlock()
}
