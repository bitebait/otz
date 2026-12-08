// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net"
	"os"
	"time"
)

func (c *observedTCPSocket) SetReadDeadline(deadline time.Time) error {
	if p := c.readProbe; p != nil && deadline.After(time.Now()) {
		p.phase.Add(1)
		select {
		case p.deadlines <- deadline:
		default:
		}
	}
	return c.TCPConn.SetReadDeadline(deadline)
}

func (c *observedTCPSocket) Read(b []byte) (int, error) {
	n, err := c.TCPConn.Read(b)
	if p := c.readProbe; p != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		select {
		case p.timedOut <- p.phase.Load():
		default:
		}
	}
	return n, err
}

func (c *observedTCPSocket) Write(b []byte) (int, error) {
	if c.beforeWrite != nil {
		c.beforeWrite(b)
	}
	n, err := c.TCPConn.Write(b)
	if c.writeTimedOut != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		select {
		case c.writeTimedOut <- struct{}{}:
		default:
		}
	}
	return n, err
}

func (l observedTCPListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	s := l.socket
	s.TCPConn = c.(*net.TCPConn)
	return &s, nil
}
