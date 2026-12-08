// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
)

func FuzzLoginFirstPacket(f *testing.F) {
	const credentialBytes = netmsg.RSABlockSize - 1 - 4*4
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff})
	f.Add([]byte{0, 0, 0xff, 0xff})
	f.Add(cat(lstr("fixture"), lstr("password")))
	f.Add(cat(lstr(""), lstr(strings.Repeat("x", credentialBytes-4))))
	f.Add(cat(lstr(""), lstr(strings.Repeat("x", credentialBytes-3)))[:credentialBytes])
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > credentialBytes {
			t.Skip()
		}
		var fields [credentialBytes]byte
		copy(fields[:], body)
		nameEnd := 2 + int(binary.LittleEndian.Uint16(fields[:]))
		truncated := nameEnd+2 > len(fields)
		if !truncated {
			passwordEnd := nameEnd + 2 + int(binary.LittleEndian.Uint16(fields[nameEnd:]))
			truncated = passwordEnd > len(fields)
		}
		e := newEnv(t, newStore(), nil)
		got := dialSend(t, e, loginPacketWithCredentials(1, 860, body, true))
		if (len(got) == 0) != truncated || strings.Contains(e.logs.String(), " panicked: ") {
			t.Fatalf("login reply length=%d, truncated=%v", len(got), truncated)
		}
	})
}
