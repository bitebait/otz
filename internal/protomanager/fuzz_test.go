// SPDX-License-Identifier: GPL-3.0-or-later

package protomanager

import (
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
)

func FuzzManagerRequest(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{login, 2, 0, 'x'})
	f.Add([]byte{lua, 1, 0, 'x'})
	f.Add([]byte{userInfo, 1, 2, 3, 4})
	f.Add([]byte{chatOpen, 1, 0})
	f.Add([]byte{chatClose, 1})
	f.Add([]byte{chatTalk, 1, 0, 'a', 1, 0, 2, 1, 0, 'b'})
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) >= netmsg.MaxSize-16 {
			t.Skip()
		}
		m := netmsg.NewNetworkMessage()
		copy(m.BodyBuffer(), body)
		m.SetReceived(len(body))
		r := readRequest(m)
		if m.Position() > m.End() || (len(body) == 0 && !r.overrun) {
			t.Fatalf("invalid request bounds: pos=%d end=%d overrun=%v", m.Position(), m.End(), r.overrun)
		}
		if len(body) > 0 && r.op != body[0] {
			t.Fatalf("opcode = %d, want %d", r.op, body[0])
		}
	})
}
