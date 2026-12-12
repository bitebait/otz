// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"time"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
)

const (
	extendedOpcodeRate  = 32
	extendedOpcodeBurst = 64
)

// parseExtendedOpcode admits one client extended opcode.
// A short header or a length past the frame closes the session.
// A longer payload or a spent burst returns before the copy and before post.
func (s *Session) parseExtendedOpcode(c *server.Conn, msg *netmsg.NetworkMessage, pid uint32) {
	op := msg.GetU8()
	n := int(msg.GetU16())
	// The length field can fit while the payload does not. That read sets Overrun and copies nothing.
	if !msg.Overrun() && n > msg.Remaining() {
		_ = msg.GetStringN(n)
	}
	if msg.Overrun() {
		closeInvalid(c)
		return
	}
	if n > netmsg.MaxStringSize || !s.admitExtendedOpcode(s.d.Now()) {
		msg.Skip(n)
		return
	}
	var buf string
	if n > 0 {
		buf = msg.GetStringN(n)
	}
	s.post(func() {
		// The frame waited on the queue. A closed socket must not deliver it.
		if s.conn.Closing() {
			return
		}
		s.d.Cmds.PlayerExtendedOpcode(pid, op, buf)
	})
}

// admitExtendedOpcode spends one admission from a bucket that starts full.
// Time moving backward adds no credit and does not move the refill mark.
func (s *Session) admitExtendedOpcode(now time.Time) bool {
	const unit = int64(time.Second)
	const capacity = int64(extendedOpcodeBurst) * unit
	if !s.extInit {
		s.extInit = true
		s.extCredit = capacity
		s.extLast = now
	} else if elapsed := now.Sub(s.extLast); elapsed > 0 {
		// A full burst refills in two seconds. Cap the step so a jump cannot overflow.
		fill := time.Duration(extendedOpcodeBurst) * time.Second / extendedOpcodeRate
		if elapsed > fill {
			elapsed = fill
		}
		s.extCredit = min(capacity, s.extCredit+int64(elapsed)*int64(extendedOpcodeRate))
		s.extLast = now
	}
	if s.extCredit < unit {
		return false
	}
	s.extCredit -= unit
	return true
}
