// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "time"

// writeQueueSlot is one queued frame that still occupies an admission slot.
// It stores no pointer, so the ring does not keep the message alive.
type writeQueueSlot struct {
	at   int64
	wire uint16
}

// WriteQueueSnapshot is one sample of frames still waiting to be written.
// Frames is how many admission slots are occupied. Bytes is their framed size.
// OldestAgeNanoseconds is the age of the oldest occupied slot.
// A clock step backwards is reported as zero.
type WriteQueueSnapshot struct {
	Frames               uint64
	Bytes                uint64
	OldestAgeNanoseconds uint64
}

// WriteQueueSnapshot samples every connection once.
// Observation off, or any connection lock that is busy, returns false and a zero sample.
// Zero connections with observation on returns zeros and true.
// The connection list is copied under the manager lock and that lock is released before each connection.
func (m *Manager) WriteQueueSnapshot() (WriteQueueSnapshot, bool) {
	if m == nil || !m.opts.ObserveWriteQueue {
		return WriteQueueSnapshot{}, false
	}
	now := m.now()
	m.mu.Lock()
	conns := make([]*Conn, 0, len(m.conns))
	for c := range m.conns {
		conns = append(conns, c)
	}
	m.mu.Unlock()
	var dst WriteQueueSnapshot
	for _, c := range conns {
		if !c.appendWriteQueueSnapshot(now, &dst) {
			return WriteQueueSnapshot{}, false
		}
	}
	return dst, true
}

// appendWriteQueueSnapshot adds one connection to dst.
// The scratch buffer is allocated before the connection lock. Sums run after it is released.
// A busy lock returns false and leaves dst unchanged for the caller to discard.
func (c *Conn) appendWriteQueueSnapshot(now time.Time, dst *WriteQueueSnapshot) bool {
	if c == nil || dst == nil || c.qSlots == nil {
		return false
	}
	scratch := make([]writeQueueSlot, cap(c.out))
	if !c.mu.TryLock() {
		return false
	}
	n := c.qCount
	if n > len(scratch) {
		n = len(scratch)
	}
	head := c.qHead
	slots := c.qSlots
	for i := 0; i < n; i++ {
		idx := head + i
		if idx >= len(slots) {
			idx -= len(slots)
		}
		scratch[i] = slots[idx]
	}
	c.mu.Unlock()

	stamp := c.m.queueStamp(now)
	var oldest uint64
	var bytes uint64
	for i := 0; i < n; i++ {
		bytes += uint64(scratch[i].wire)
		delta := stamp - scratch[i].at
		if delta > 0 && uint64(delta) > oldest {
			oldest = uint64(delta)
		}
	}
	dst.Frames += uint64(n)
	dst.Bytes += bytes
	if oldest > dst.OldestAgeNanoseconds {
		dst.OldestAgeNanoseconds = oldest
	}
	return true
}

// pushQueueLocked records one frame under the admission lock already held by Send.
func (c *Conn) pushQueueLocked(at int64, wire uint16) {
	if c.qSlots == nil || c.qCount >= len(c.qSlots) {
		return
	}
	i := c.qHead + c.qCount
	if i >= len(c.qSlots) {
		i -= len(c.qSlots)
	}
	c.qSlots[i] = writeQueueSlot{at: at, wire: wire}
	c.qCount++
}

// popQueueLocked drops n oldest slots. The caller holds c.mu.
// n is the number of admission slots that stopped counting, not the active frame.
func (c *Conn) popQueueLocked(n int) {
	if c.qSlots == nil || n <= 0 || c.qCount == 0 {
		return
	}
	if n > c.qCount {
		n = c.qCount
	}
	for range n {
		c.qSlots[c.qHead] = writeQueueSlot{}
		c.qHead++
		if c.qHead == len(c.qSlots) {
			c.qHead = 0
		}
	}
	c.qCount -= n
}

// popQueueHead drops the frame that just left the channel and became active.
func (c *Conn) popQueueHead() {
	if c.qSlots == nil {
		return
	}
	c.mu.Lock()
	c.popQueueLocked(1)
	c.mu.Unlock()
}
