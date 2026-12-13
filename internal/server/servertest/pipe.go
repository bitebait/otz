// SPDX-License-Identifier: GPL-3.0-or-later

// Package servertest is an in-process net.Listener and net.Conn for tests
// that open a connection on every iteration. net.Pipe does not honor
// deadlines, and the server unblocks its reader by setting one in the past.
package servertest

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// ErrNotListening is returned when Dial's address is not an in-process listener.
var ErrNotListening = errors.New("servertest: no in-process listener")

// Network is one in-process switch. Dial reaches only listeners created on
// the same Network, so tests do not share mutable package state.
type Network struct {
	mu        sync.Mutex
	listeners map[string]*Listener
	nextPort  uint32
	srcSeq    atomic.Uint32
}

// New returns an empty in-process network.
func New() *Network {
	return &Network{listeners: map[string]*Listener{}, nextPort: 1}
}

// Listener accepts connections created by Dial. It does not bind a kernel port.
type Listener struct {
	owner  *Network
	addr   *net.TCPAddr
	key    string
	mu     sync.Mutex
	cond   *sync.Cond
	q      []net.Conn
	closed bool
}

// Listen serves ip on a fresh port of this network. A zero address listens on
// 127.0.0.1. The port is not taken from the operating system, so it cannot be in use.
func (n *Network) Listen(ip netip.Addr) (net.Listener, error) {
	host, err := hostIP(ip)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for range 65535 {
		port := n.nextPort
		if n.nextPort == 65535 {
			n.nextPort = 1
		} else {
			n.nextPort++
		}
		addr := &net.TCPAddr{IP: append(net.IP(nil), host...), Port: int(port)}
		key := addr.String()
		if _, used := n.listeners[key]; used {
			continue
		}
		ln := &Listener{owner: n, addr: addr, key: key}
		ln.cond = sync.NewCond(&ln.mu)
		n.listeners[key] = ln
		return ln, nil
	}
	return nil, errors.New("servertest: no free in-process port")
}

// Dial connects to a listener from Listen on this network. src is the address
// the server observes as RemoteAddr; nil uses 127.0.0.1. ErrNotListening means
// addr is not a listener of this network. The manager only publishes the
// listener address, so the lookup key is that string.
func (n *Network) Dial(addr string, src net.IP) (net.Conn, error) {
	n.mu.Lock()
	ln := n.listeners[addr]
	n.mu.Unlock()
	if ln == nil {
		return nil, ErrNotListening
	}
	return ln.dial(src)
}

func (l *Listener) dial(src net.IP) (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Addr: l.addr, Err: net.ErrClosed}
	}
	client, server := newPair(l.addr, l.owner.peerAddr(src))
	l.q = append(l.q, server)
	l.cond.Broadcast()
	return client, nil
}

// Accept waits for an in-process dial and returns the server end of the pair.
func (l *Listener) Accept() (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for {
		if len(l.q) > 0 {
			c := l.q[0]
			l.q[0] = nil
			l.q = l.q[1:]
			return c, nil
		}
		if l.closed {
			return nil, net.ErrClosed
		}
		l.cond.Wait()
	}
}

// Close rejects further dials and unblocks Accept.
func (l *Listener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	pending := l.q
	l.q = nil
	l.cond.Broadcast()
	l.mu.Unlock()

	l.owner.mu.Lock()
	if l.owner.listeners[l.key] == l {
		delete(l.owner.listeners, l.key)
	}
	l.owner.mu.Unlock()
	for _, c := range pending {
		_ = c.Close()
	}
	return nil
}

// Addr is the local address presented to dialers.
func (l *Listener) Addr() net.Addr { return l.addr }

type pair struct {
	mu   sync.Mutex
	cond *sync.Cond
}

type end struct {
	in          []byte
	localClosed bool
	writeClosed bool
	readClosed  bool
	peerClosed  bool
	local       net.Addr
	remote      net.Addr
	readDL      time.Time
	writeDL     time.Time
	readTimer   *time.Timer
	writeTimer  *time.Timer
	// expireEmpty ends an idle read instead of waiting out a future deadline.
	// A past deadline still returns before queued bytes are copied.
	expireEmpty bool
}

type conn struct {
	p    *pair
	self *end
	peer *end
}

var (
	_ net.Listener = (*Listener)(nil)
	_ interface {
		net.Conn
		CloseWrite() error
	} = (*conn)(nil)
)

func newPair(serverLocal, serverRemote *net.TCPAddr) (client, server *conn) {
	p := &pair{}
	p.cond = sync.NewCond(&p.mu)
	serverEnd := &end{local: serverLocal, remote: serverRemote}
	clientEnd := &end{local: serverRemote, remote: serverLocal}
	return &conn{p: p, self: clientEnd, peer: serverEnd}, &conn{p: p, self: serverEnd, peer: clientEnd}
}

// Queued reports bytes waiting on this end. The count is taken under the pair lock.
func (c *conn) Queued() int {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	return len(c.self.in)
}

// Read fails a local close, then a past deadline, before copying buffered
// bytes. A half-close still drains the queue and then returns EOF.
func (c *conn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	for {
		if c.self.localClosed {
			return 0, net.ErrClosed
		}
		if err := deadlineErr("read", c.self.readDL); err != nil {
			return 0, err
		}
		if n := copy(p, c.self.in); n > 0 {
			c.self.in = c.self.in[n:]
			if len(c.self.in) == 0 {
				c.self.in = nil
			}
			return n, nil
		}
		if c.self.readClosed {
			return 0, io.EOF
		}
		if c.self.expireEmpty {
			return 0, opErr("read", os.ErrDeadlineExceeded)
		}
		c.p.cond.Wait()
	}
}

// Write delivers bytes to the paired connection.
func (c *conn) Write(p []byte) (int, error) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	if c.self.localClosed || c.self.writeClosed || c.self.peerClosed {
		return 0, opErr("write", net.ErrClosed)
	}
	if err := deadlineErr("write", c.self.writeDL); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	c.peer.in = append(c.peer.in, p...)
	c.p.cond.Broadcast()
	return len(p), nil
}

// CloseWrite ends this write side. The peer reads the bytes already queued
// and then io.EOF, and can still write.
func (c *conn) CloseWrite() error {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	if c.self.localClosed || c.self.writeClosed {
		return opErr("close", net.ErrClosed)
	}
	c.self.writeClosed = true
	c.peer.readClosed = true
	c.p.cond.Broadcast()
	return nil
}

// Close unblocks the peer's pending reads and writes.
func (c *conn) Close() error {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	if c.self.localClosed {
		return nil
	}
	c.self.localClosed = true
	c.self.writeClosed = true
	stopTimer(&c.self.readTimer)
	stopTimer(&c.self.writeTimer)
	c.peer.readClosed = true
	c.peer.peerClosed = true
	c.p.cond.Broadcast()
	return nil
}

// LocalAddr is this end of the pair.
func (c *conn) LocalAddr() net.Addr { return c.self.local }

// RemoteAddr is the peer end of the pair.
func (c *conn) RemoteAddr() net.Addr { return c.self.remote }

// SetDeadline applies one instant to reads and writes. A zero time clears both.
func (c *conn) SetDeadline(t time.Time) error {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.setReadLocked(t)
	c.setWriteLocked(t)
	return nil
}

// ExpireEmptyRead makes an idle read return a timeout instead of waiting
// for its deadline. Bytes already queued are still copied while the deadline
// is in the future. A deadline that has passed still returns before those
// bytes are copied. c must be a connection this package returned.
func ExpireEmptyRead(c net.Conn, on bool) bool {
	pc, ok := c.(*conn)
	if !ok || pc == nil {
		return false
	}
	pc.p.mu.Lock()
	pc.self.expireEmpty = on
	if on {
		pc.p.cond.Broadcast()
	}
	pc.p.mu.Unlock()
	return true
}

// SetReadDeadline limits the next read. A zero time clears it.
func (c *conn) SetReadDeadline(t time.Time) error {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.setReadLocked(t)
	return nil
}

// SetWriteDeadline limits the next write. A zero time clears it.
func (c *conn) SetWriteDeadline(t time.Time) error {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.setWriteLocked(t)
	return nil
}

func (c *conn) setReadLocked(t time.Time) {
	c.self.readDL = t
	armTimer(&c.self.readTimer, t, c.p)
	c.p.cond.Broadcast()
}

func (c *conn) setWriteLocked(t time.Time) {
	c.self.writeDL = t
	armTimer(&c.self.writeTimer, t, c.p)
	c.p.cond.Broadcast()
}

func armTimer(slot **time.Timer, deadline time.Time, p *pair) {
	stopTimer(slot)
	if deadline.IsZero() {
		return
	}
	wait := time.Until(deadline)
	if wait < 0 {
		wait = 0
	}
	*slot = time.AfterFunc(wait, func() {
		p.mu.Lock()
		p.cond.Broadcast()
		p.mu.Unlock()
	})
}

func stopTimer(slot **time.Timer) {
	if *slot != nil {
		(*slot).Stop()
		*slot = nil
	}
}

func deadlineErr(op string, deadline time.Time) error {
	if deadline.IsZero() || time.Now().Before(deadline) {
		return nil
	}
	return opErr(op, os.ErrDeadlineExceeded)
}

func opErr(op string, err error) error {
	return &net.OpError{Op: op, Net: "tcp", Err: err}
}

// A zero address is IPv4 loopback. Any other non-IPv4 address is an error,
// so a listen cannot silently move onto loopback.
func hostIP(ip netip.Addr) (net.IP, error) {
	if !ip.IsValid() {
		return net.IP{127, 0, 0, 1}, nil
	}
	if ip.Is4() {
		b := ip.As4()
		return net.IP{b[0], b[1], b[2], b[3]}, nil
	}
	if ip.Is4In6() {
		b := ip.Unmap().As4()
		return net.IP{b[0], b[1], b[2], b[3]}, nil
	}
	return nil, fmt.Errorf("servertest: %s is not an IPv4 address", ip)
}

func (n *Network) peerAddr(src net.IP) *net.TCPAddr {
	ip := net.IP{127, 0, 0, 1}
	if v4 := src.To4(); v4 != nil {
		ip = net.IP{v4[0], v4[1], v4[2], v4[3]}
	}
	seq := n.srcSeq.Add(1)
	port := int(seq % 65535)
	if port == 0 {
		port = 65535
	}
	return &net.TCPAddr{IP: ip, Port: port}
}
