// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
)

func FuzzParsePacket860(f *testing.F) {
	for _, pkt := range [][]byte{
		{}, {0x14}, {0x1E}, {0x64, 2, 1, 2}, {0x64, 2, 1},
		{0x96, 1, 5, 0, 'e', 'x', 'u', 'r', 'a'}, {0x96, 1, 2, 0, 'a'},
		{0x7D, 0, 0, 0, 0, 7, 1, 0, 0, 1, 0, 0, 0}, {0xD3, 0x80, 0, 1, 2, 3, 4, 1}, {0xD3, 0x80},
	} {
		f.Add(pkt)
	}
	f.Fuzz(func(t *testing.T, pkt []byte) {
		if len(pkt) >= netmsg.MaxSize-16-netmsg.CryptoHeaderSize {
			t.Skip()
		}
		e, c := acceptedEnv(t, false)
		c.sendOp(pkt...)
		// Half-close after the packet so detach follows any command queued by the decoder.
		w, ok := c.nc.(interface{ CloseWrite() error })
		if !ok {
			t.Fatal("connection has no half-close")
		}
		if err := w.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		if got := e.next(); got != "Detached(5)" {
			if got = e.next(); got != "Detached(5)" {
				t.Fatalf("expected detach after at most one command, got %s", got)
			}
		}
		if strings.Contains(e.console.String(), "panicked:") {
			t.Fatal(e.console.String())
		}
	})
}
