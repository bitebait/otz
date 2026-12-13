// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/textlog"
)

// outFrame snapshots the protocol flags at enqueue time.
// queuedAt is nanoseconds from the manager origin, so a slot has no location pointer.
type outFrame struct {
	msg      *netmsg.OutputMessage
	flags    netmsg.SendFlags
	queuedAt int64
}

// r3777 drops queued output older than 10 s.
const maxQueuedFrameAge = 10 * time.Second

var readPool = sync.Pool{New: func() any { return netmsg.NewNetworkMessage() }}
var readerPool = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, netmsg.DefaultSize) }}

const (
	maxWriteBurstFrames = 64
	maxWriteBurstBytes  = 32 * 1024
)

// The last frame may cross the batch limit, but is never split.
var writeBurstPool = sync.Pool{New: func() any { return new([maxWriteBurstBytes + netmsg.MaxSize]byte) }}

// Conn is one accepted TCP session. Its reader and writer are goroutines tracked by the manager.
type Conn struct {
	m       *Manager
	nc      net.Conn
	port    *port
	ip      uint32
	addr    netip.Addr
	peer    netip.AddrPort
	proxied bool
	packets packetBucket

	proto Protocol // Reader-owned after start.

	flagsMu sync.Mutex
	flags   atomic.Pointer[netmsg.SendFlags]

	mu        sync.Mutex // output queue admission and the close transition
	closing   atomic.Bool
	out       chan outFrame
	outStaged int // Frames prepared for a burst behind the active frame.

	// qSlots counts frames that still occupy an admission slot.
	// Nil means observation is off, so Send does not touch the ring.
	qSlots []writeQueueSlot
	qHead  int
	qCount int

	ctx    context.Context // Cancelled when closing starts, before queued writes drain.
	cancel context.CancelFunc

	aborted       atomic.Bool
	readerDone    chan struct{}
	done          chan struct{}
	firstDone     bool                  // Reader-owned.
	firstDeadline time.Time             // Reader-owned after start.
	pending       *netmsg.OutputMessage // Game dispatcher-owned.

	// serviceID is zero until a service is selected. closeReason is the first decision.
	serviceID   atomic.Uint32
	closeReason atomic.Uint32

	// The fence ticket outlives removal from the controller map so a later effect
	// can still be reported. admissionDeliver orders Finish for this ticket: a
	// worse result replaces silence or a commit, and silence never replaces one.
	admissionID      uint64
	admissionRank    uint32
	admissionSent    bool
	admissionDeliver sync.Mutex
}

func newConn(m *Manager, nc net.Conn, p *port) *Conn {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Conn{
		m: m, nc: nc, port: p, ctx: ctx, cancel: cancel,
		out:        make(chan outFrame, m.opts.WriteQueue),
		readerDone: make(chan struct{}),
		done:       make(chan struct{}),
	}
	if m.opts.ObserveWriteQueue {
		c.qSlots = make([]writeQueueSlot, cap(c.out))
	}
	c.peer = tcpAddr(nc.RemoteAddr())
	_, c.proxied = nc.(*forwardedConn)
	c.addr = effectiveAddr(nc)
	c.ip = addrToUint32(c.addr)
	if rate := m.opts.MaxPacketsPerSecond; rate > 0 {
		c.packets = packetBucket{credit: int64(rate) * int64(time.Second), last: m.now()}
	}
	zero := netmsg.SendFlags{}
	c.flags.Store(&zero)
	return c
}

// IP encodes the first IPv4 octet in the least significant byte. Zero means unknown.
func (c *Conn) IP() uint32 { return c.ip }

// Addr is the client IP used for admission, without the port.
func (c *Conn) Addr() netip.Addr { return c.addr }

// PeerAddr is the remote TCP address, including the port.
func (c *Conn) PeerAddr() netip.AddrPort { return c.peer }

// Manager returns the server that owns the connection.
func (c *Conn) Manager() *Manager { return c.m }

// AdmissionTicketID returns the fence ticket recorded for this socket.
// The copy is taken under the controller lock that records the ticket. Zero means there is none.
func (c *Conn) AdmissionTicketID() uint64 {
	if c == nil || c.m == nil {
		return 0
	}
	a := c.m.admission()
	if a == nil {
		return 0
	}
	a.mu.Lock()
	id := c.admissionID
	a.mu.Unlock()
	return id
}

// ReadTimeout is the per-read deadline of this connection.
func (c *Conn) ReadTimeout() time.Duration { return c.m.opts.ReadTimeout }

// Log is safe to use even when its pointer is nil.
func (c *Conn) Log() *textlog.Logger { return c.m.log }

func (c *Conn) ipSuffix() string {
	if c.ip == 0 {
		return ""
	}
	if c.proxied {
		return " (IP: " + IPString(c.ip) + ", TCP peer: " + c.peer.String() + ")"
	}
	return " (IP: " + IPString(c.ip) + ")"
}

func (c *Conn) updateFlags(fn func(f *netmsg.SendFlags)) {
	c.flagsMu.Lock()
	n := *c.flags.Load()
	fn(&n)
	c.flags.Store(&n)
	c.flagsMu.Unlock()
}

// SetRaw disables framing for XML status replies.
func (c *Conn) SetRaw(v bool) { c.updateFlags(func(f *netmsg.SendFlags) { f.Raw = v }) }

// EnableChecksum adds an Adler checksum to later frames.
func (c *Conn) EnableChecksum() { c.updateFlags(func(f *netmsg.SendFlags) { f.Checksum = true }) }

// DisableChecksum sends later frames without a checksum.
func (c *Conn) DisableChecksum() { c.updateFlags(func(f *netmsg.SendFlags) { f.Checksum = false }) }

// EnableXTEA applies to subsequent reads and writes.
func (c *Conn) EnableXTEA(key [4]uint32) {
	c.updateFlags(func(f *netmsg.SendFlags) { f.Encrypt = true; f.Key = key })
}

// DisableXTEA sends later frames in the clear.
func (c *Conn) DisableXTEA() { c.updateFlags(func(f *netmsg.SendFlags) { f.Encrypt = false }) }

// SendFlags is a copy of the checksum and encryption flags for the next frame.
func (c *Conn) SendFlags() netmsg.SendFlags { return *c.flags.Load() }

// Send transfers msg ownership to the writer. A full queue closes the session.
func (c *Conn) Send(msg *netmsg.OutputMessage) bool {
	if msg == nil {
		return false
	}
	if c.m.stopFlag.Load() {
		msg.Release()
		return false
	}
	f := outFrame{msg: msg, flags: c.SendFlags(), queuedAt: c.m.queueStamp(c.m.now())}
	var wire uint16
	if c.qSlots != nil {
		wire = msg.WireSize(f.flags)
	}
	c.mu.Lock()
	if c.closing.Load() {
		c.mu.Unlock()
		msg.Release()
		return false
	}
	if len(c.out)+c.outStaged < cap(c.out) {
		c.out <- f
		if c.qSlots != nil {
			c.pushQueueLocked(f.queuedAt, wire)
		}
		c.mu.Unlock()
		return true
	}
	c.finishCloseLocked(true, CloseWriteQueueFull)
	c.mu.Unlock()
	msg.Release()
	c.m.log.Printf("NOTICE: Forcing slow connection to disconnect!%s\n", c.ipSuffix())
	_ = c.nc.Close()
	return false
}

// OutputBuffer is game dispatcher-owned and allocated on demand.
func (c *Conn) OutputBuffer() *netmsg.OutputMessage {
	if c.pending != nil {
		return c.pending
	}
	if c.m.stopFlag.Load() || c.Closing() {
		return nil
	}
	c.pending = netmsg.GetOutputMessage()
	return c.pending
}

// Flush hands the pending frame to the writer on the game dispatcher.
func (c *Conn) Flush() bool {
	p := c.pending
	if p == nil {
		return true
	}
	c.pending = nil
	if p.Size() == 0 {
		p.Release()
		return true
	}
	return c.Send(p)
}

// Closing reports whether close has already been requested.
// It reads the published flag and does not take the queue lock.
func (c *Conn) Closing() bool { return c.closing.Load() }

// Context is cancelled as soon as Close, Abort or the end of the read loop starts closing the
// connection, so blocking work started on the reader can stop without waiting for the reader.
func (c *Conn) Context() context.Context { return c.ctx }

// Done closes after both loops and OnClose finish.
func (c *Conn) Done() <-chan struct{} { return c.done }

// markClosed tells the writer to discard queued output on a read timeout.
func (c *Conn) markClosed(abort bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing.Load() {
		return false
	}
	c.closeQueueLocked(abort)
	return true
}

func (c *Conn) closeQueueLocked(abort bool) {
	c.finishCloseLocked(abort, CloseRequested)
}

// The first transition records one reason, cancels the context, then publishes closing.
// A reason stored earlier replaces the fallback. Callers hold c.mu.
func (c *Conn) finishCloseLocked(abort bool, fallback CloseReason) {
	if abort {
		c.aborted.Store(true)
	}
	if c.closing.Load() {
		c.cancel()
		return
	}
	close(c.out)
	reason := fallback
	if !c.closeReason.CompareAndSwap(0, uint32(reason)+1) {
		reason = CloseReason(c.closeReason.Load() - 1)
	}
	c.countClose(reason)
	c.cancel()
	c.closing.Store(true)
}

// Close stops reads and drains queued writes within their write deadline.
func (c *Conn) Close() {
	c.markClosed(false)
	// Publish closing before waking the reader, which rechecks after setting its deadline.
	_ = c.nc.SetReadDeadline(time.Now())
}

// Abort discards queued writes and closes the socket immediately.
func (c *Conn) Abort() {
	c.mu.Lock()
	c.closeQueueLocked(true)
	c.mu.Unlock()
	_ = c.nc.Close()
}

func (c *Conn) start() {
	go func() { defer c.m.wg.Done(); c.writeLoop() }() // writeLoop calls finish before Done.
	go func() { defer c.m.wg.Done(); c.readLoop() }()
}

func (c *Conn) handle(p Protocol) {
	c.proto = p
	c.safe("OnConnect", func() { p.OnConnect(c) })
	c.start()
}

func (c *Conn) safe(what string, fn func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			c.m.log.Log("Conn.safe", textlog.LogTypeError, what+" panicked: "+fmt.Sprint(r)+"\n"+string(debug.Stack()), "NETWORK")
			ok = false
			c.abortWith(ClosePanic)
		}
	}()
	fn()
	return true
}

func (c *Conn) readLoop() {
	defer func() {
		c.Close()
		// Release the protocol before waiting for queued writes.
		if p := c.proto; p != nil {
			c.proto = nil
			c.safe("OnClose", func() { p.OnClose(c) })
		}
		close(c.readerDone)
	}()
	var r *bufio.Reader
	if fc, ok := c.nc.(*forwardedConn); ok {
		r = fc.reader
	} else {
		r = readerPool.Get().(*bufio.Reader)
		r.Reset(c.nc)
		defer func() {
			r.Reset(nil)
			readerPool.Put(r)
		}()
	}
	for c.readPacket(r) {
	}
}

func nextReadDeadline(timeout time.Duration, firstDeadline time.Time) time.Time {
	deadline := time.Now().Add(timeout)
	if !firstDeadline.IsZero() && firstDeadline.Before(deadline) {
		return firstDeadline
	}
	return deadline
}

// beginReadFor arms the socket only when this read can block or the first
// packet deadline is still running. Bytes already buffered skip the poller.
func (c *Conn) beginReadFor(r *bufio.Reader, need int) bool {
	if !c.firstDeadline.IsZero() || r.Buffered() < need {
		_ = c.nc.SetReadDeadline(nextReadDeadline(c.m.opts.ReadTimeout, c.firstDeadline))
	}
	return !c.Closing()
}

func (c *Conn) readOK(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		c.recordReason(CloseReadTimeout)
		if c.markClosed(true) {
			_ = c.nc.Close()
		}
		return false
	}
	c.recordReason(CloseReadError)
	return false
}

// An Adler mismatch on the first frame leaves those bytes for protocol selection.
func consumeChecksum(msg *netmsg.NetworkMessage, body []byte) bool {
	if len(body) < 4 || msg.PeekU32() != netmsg.AdlerChecksum(body[4:]) {
		return false
	}
	msg.Skip(4)
	return true
}

func (c *Conn) readFrame(r *bufio.Reader) (*netmsg.NetworkMessage, []byte) {
	if !c.beginReadFor(r, netmsg.HeaderSize) {
		return nil, nil
	}
	header, err := r.Peek(netmsg.HeaderSize)
	if !c.readOK(err) {
		return nil, nil
	}
	size := int(binary.LittleEndian.Uint16(header))
	if size <= 0 || size >= netmsg.MaxSize-16 {
		c.recordReason(CloseFrameInvalid)
		return nil, nil
	}
	msg := readPool.Get().(*netmsg.NetworkMessage)
	copy(msg.Buffer(), header)
	_, _ = r.Discard(netmsg.HeaderSize)
	if !c.beginReadFor(r, size) {
		readPool.Put(msg)
		return nil, nil
	}
	body := msg.BodyBuffer()[:size]
	if _, err := io.ReadFull(r, body); !c.readOK(err) {
		readPool.Put(msg)
		return nil, nil
	}
	if !c.firstDeadline.IsZero() {
		// Buffered bytes can be returned after the socket deadline.
		if !time.Now().Before(c.firstDeadline) {
			c.readOK(os.ErrDeadlineExceeded)
			readPool.Put(msg)
			return nil, nil
		}
		c.firstDeadline = time.Time{}
	}
	return msg, body
}

func (c *Conn) readPacket(r *bufio.Reader) bool {
	msg, body := c.readFrame(r)
	if msg == nil {
		return false
	}
	defer readPool.Put(msg)
	if rate := c.m.opts.MaxPacketsPerSecond; rate > 0 && !c.packets.take(rate, c.m.now()) {
		c.abortWith(ClosePacketRate)
		return false
	}
	msg.SetReceived(len(body))
	checksumOK := consumeChecksum(msg, body)

	var ok bool
	if !c.firstDone {
		ok = c.firstPacket(msg, checksumOK)
	} else {
		ok = c.nextPacket(msg, checksumOK)
	}
	if c.m.opts.PoisonRecv { // Poison the reused buffer to catch aliases that escaped the callback.
		poison(msg.Buffer()[:netmsg.HeaderSize+len(body)])
	}
	return ok && !c.Closing()
}

func (c *Conn) firstPacket(msg *netmsg.NetworkMessage, checksumOK bool) bool {
	c.firstDone = true
	if c.proto == nil {
		svc := c.port.makeService(checksumOK, msg)
		if svc == nil {
			c.recordReason(CloseProtocolRejected)
			return false
		}
		p := c.newProtocol(svc)
		if p == nil {
			return false
		}
		c.proto = p
	} else {
		msg.Skip(1) // Skip the service ID on single-socket connections.
	}
	p := c.proto
	return c.safe("OnRecvFirstMessage", func() { p.OnRecvFirstMessage(c, msg) })
}

func (c *Conn) newProtocol(svc *Service) Protocol {
	if !c.allowAdmission(svc) {
		c.recordReason(CloseProtocolRejected)
		return nil
	}
	c.rememberProtocol(svc.ID)
	if svc.LoopbackOnly {
		addr := tcpAddr(c.nc.LocalAddr()).Addr()
		if c.proxied || !addr.IsLoopback() || !c.peer.Addr().IsLoopback() || (c.port.bindLoopback && addr != ipv4Loopback) {
			if svc.OnLoopbackRejected != nil {
				c.safe("OnLoopbackRejected", func() { svc.OnLoopbackRejected(c) })
			}
			c.recordReason(CloseProtocolRejected)
			return nil
		}
	}
	var p Protocol
	if !c.safe("New", func() { p = svc.New(c) }) {
		return nil
	}
	if p == nil {
		c.recordReason(CloseProtocolRejected)
	}
	return p
}

func (c *Conn) nextPacket(msg *netmsg.NetworkMessage, checksumOK bool) bool {
	if fl := c.SendFlags(); fl.Encrypt {
		if !checksumOK {
			c.m.log.Printf("[Failure - Connection::parsePacket] Not valid checksum on an encrypted connection%s\n", c.ipSuffix())
			c.recordReason(CloseFrameInvalid)
			return false
		}
		if err := msg.XTEADecrypt(fl.Key); err != nil {
			c.m.log.Printf("[Failure - Protocol::XTEA_decrypt] %s%s\n", err.Error(), c.ipSuffix())
			c.recordReason(CloseFrameInvalid)
			return false
		}
		// r3777 ignores an encrypted frame whose inner payload is empty.
		if msg.Remaining() == 0 {
			return true
		}
	}
	p := c.proto
	return c.safe("ParsePacket", func() { p.ParsePacket(c, msg) })
}

func (c *Conn) writeLoop() {
	defer func() {
		_ = c.nc.Close()
		<-c.readerDone
		c.finish()
	}()
	nc := c.nc
	if fc, ok := nc.(*forwardedConn); ok {
		nc = fc.Conn
	}
	c.writeQueued(socketBurstWriter(nc))
}

// writeBacklog is the writer's FIFO of frames already removed from the channel.
// A byte-limited burst leaves its suffix here, ahead of frames that arrive later.
type writeBacklog struct {
	frames [maxWriteBurstFrames - 1]outFrame
	head   int
	size   int
}

func (b *writeBacklog) push(f outFrame) {
	i := b.head + b.size
	if i >= len(b.frames) {
		i -= len(b.frames)
	}
	b.frames[i] = f
	b.size++
}

func (b *writeBacklog) pop() (outFrame, bool) {
	if b.size == 0 {
		return outFrame{}, false
	}
	i := b.head
	f := b.frames[i]
	b.frames[i] = outFrame{}
	b.head++
	if b.head == len(b.frames) {
		b.head = 0
	}
	b.size--
	return f, true
}

func (c *Conn) writeQueued(tryBurst func([]byte) (int, error)) {
	var backlog writeBacklog
	for {
		f, ok := c.nextOutFrame(&backlog)
		if !ok {
			return
		}
		if c.dropFrame(f) {
			f.msg.Release()
			continue
		}
		buf := f.msg.Finish(f.flags)
		queued := len(c.out)
		if tryBurst != nil && len(buf) < maxWriteBurstBytes && (queued > 0 || backlog.size > 0) {
			c.writeBurst(buf, f.queuedAt, queued, tryBurst, &backlog)
		} else {
			c.write(buf)
		}
		f.msg.Release()
	}
}

// nextOutFrame promotes a staged suffix before it reads the channel.
func (c *Conn) nextOutFrame(backlog *writeBacklog) (outFrame, bool) {
	if f, ok := backlog.pop(); ok {
		c.releaseStaged(1)
		return f, true
	}
	f, ok := <-c.out
	if ok {
		c.popQueueHead()
	}
	return f, ok
}

func (c *Conn) dropFrame(f outFrame) bool {
	// Aborted output is not an age drop, so it does not touch the age series.
	return c.aborted.Load() || c.countIfAged(f.queuedAt)
}

// countIfAged records one frame past the queue limit. A frame already started on
// the socket is finished instead, and an aborted connection never reaches here.
func (c *Conn) countIfAged(queuedAt int64) bool {
	if c.m.queueStamp(c.m.now())-queuedAt <= int64(maxQueuedFrameAge) {
		return false
	}
	c.m.addClose(c.currentProtocol(), CloseWriteQueueAge)
	return true
}

func (c *Conn) releaseStaged(n int) {
	if n > 0 {
		c.mu.Lock()
		c.outStaged -= n
		c.popQueueLocked(n)
		c.mu.Unlock()
	}
}

type frameBoundary struct {
	end      int
	queuedAt int64
}

type writeBatch struct {
	buf        []byte
	oldest     int64
	boundaries [maxWriteBurstFrames]frameBoundary
	count      int
	pooled     *[maxWriteBurstBytes + netmsg.MaxSize]byte
}

func (c *Conn) writeBurst(buf []byte, firstQueuedAt int64, queued int, tryBurst func([]byte) (int, error), backlog *writeBacklog) {
	batch := writeBatch{buf: buf, oldest: firstQueuedAt, count: 1}
	batch.boundaries[0] = frameBoundary{len(buf), firstQueuedAt}
	c.collectWriteBatch(&batch, queued, backlog)
	if batch.pooled != nil {
		defer writeBurstPool.Put(batch.pooled)
	}
	boundaries := batch.boundaries[:batch.count]
	bytesWritten, completedFrames, ok := c.writeBurstPrefix(batch.buf, boundaries, batch.oldest, tryBurst)
	if ok && completedFrames < len(boundaries) {
		c.writeBurstRemainder(batch.buf, boundaries, bytesWritten, completedFrames)
	}
}

func (c *Conn) collectWriteBatch(batch *writeBatch, queued int, backlog *writeBacklog) {
	// Only this goroutine receives, so the queued snapshot can be drained without waiting.
	room := maxWriteBurstFrames - 1 - backlog.size
	n := queued
	if n > room {
		n = room
	}
	if n > 0 {
		c.mu.Lock()
		for range n {
			backlog.push(<-c.out)
		}
		c.outStaged += n
		c.mu.Unlock()
	}
	for backlog.size > 0 && len(batch.buf) < maxWriteBurstBytes && batch.count < maxWriteBurstFrames {
		f, _ := backlog.pop()
		if c.dropFrame(f) {
			c.releaseStaged(1)
			f.msg.Release()
			continue
		}
		next := f.msg.Finish(f.flags)
		// The writer owns the first message, including its unused capacity.
		if len(next) > cap(batch.buf)-len(batch.buf) {
			batch.pooled = writeBurstPool.Get().(*[maxWriteBurstBytes + netmsg.MaxSize]byte)
			batch.buf = append(batch.pooled[:0], batch.buf...)
		}
		batch.buf = append(batch.buf, next...)
		batch.boundaries[batch.count] = frameBoundary{len(batch.buf), f.queuedAt}
		batch.count++
		if f.queuedAt < batch.oldest {
			batch.oldest = f.queuedAt
		}
		f.msg.Release()
	}
}

func (c *Conn) writeBurstPrefix(buf []byte, boundaries []frameBoundary, oldest int64, tryBurst func([]byte) (int, error)) (bytesWritten, completedFrames int, ok bool) {
	var now time.Time
	if c.m.opts.Now == nil {
		c.mu.Lock()
		now = time.Now()
	} else {
		// An injected clock may inspect the connection. Avoid waiting with a stale sample.
		now = c.m.now()
		if !c.mu.TryLock() {
			return 0, 0, true
		}
	}
	// The remainder records each aged frame. Counting the batch here would record those frames twice.
	aged := c.m.queueStamp(now)-oldest > int64(maxQueuedFrameAge)
	if len(boundaries) < 2 || len(buf) == 0 || c.aborted.Load() || aged {
		c.mu.Unlock()
		return 0, 0, true
	}

	// Send must see the prefix write and the released slots as one operation.
	bytesWritten, err := tryBurst(buf)
	if err == syscall.EAGAIN || err == syscall.EINTR {
		bytesWritten, err = 0, nil
	}
	staged := len(boundaries) - 1
	if err != nil {
		c.finishCloseLocked(true, CloseWriteError)
		c.outStaged -= staged
		c.popQueueLocked(staged)
		c.mu.Unlock()
		_ = c.nc.Close()
		return 0, 0, false
	}
	if bytesWritten == len(buf) {
		completedFrames = len(boundaries)
	} else if bytesWritten > 0 {
		for boundaries[completedFrames].end <= bytesWritten {
			completedFrames++
		}
	}
	released := min(completedFrames, staged)
	c.outStaged -= released
	c.popQueueLocked(released)
	c.mu.Unlock()
	return bytesWritten, completedFrames, true
}

func (c *Conn) writeBurstRemainder(buf []byte, boundaries []frameBoundary, bytesWritten, completedFrames int) {
	staged := len(boundaries) - completedFrames - 1
	defer func() { c.releaseStaged(staged) }()

	// Finish any frame already started on the wire, then check each waiting frame again.
	start := 0
	if completedFrames > 0 {
		start = boundaries[completedFrames-1].end
	}
	for i, f := range boundaries[completedFrames:] {
		if c.aborted.Load() {
			return
		}
		if i > 0 {
			// The previous frame is sent or discarded, so this one can become active.
			c.releaseStaged(1)
			staged--
		}
		if f.end > bytesWritten && (start < bytesWritten || !c.countIfAged(f.queuedAt)) {
			c.write(buf[max(start, bytesWritten):f.end])
		}
		start = f.end
	}
}

func (c *Conn) write(buf []byte) {
	if c.aborted.Load() {
		return
	}
	_ = c.nc.SetWriteDeadline(time.Now().Add(c.m.opts.WriteTimeout))
	if n, err := c.nc.Write(buf); err != nil || n != len(buf) {
		c.abortWith(CloseWriteError)
	}
}

// The pending frame stays with the game dispatcher and is reclaimed by the garbage collector.
func (c *Conn) finish() {
	c.m.finishAdmission(c)
	c.m.removeConn(c)
	close(c.done)
}

func poison(b []byte) {
	for i := range b {
		b[i] = 0xDD
	}
}
