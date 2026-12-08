// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
)

func readL6LoginList(t *testing.T, e *env, packet []byte, motd string, names []string, days uint16) {
	t.Helper()
	data := decodeLogin(t, dialSend(t, e, packet))
	got := netmsg.NewNetworkMessage()
	copy(got.BodyBuffer(), data)
	got.SetReceived(len(data))
	if op, text := got.GetU8(), got.GetString(); op != 0x14 || text != motd {
		t.Fatalf("MOTD: opcode %#x, size %d, expected %d", op, len(text), len(motd))
	}
	if op, count := got.GetU8(), int(got.GetU8()); op != 0x64 || count != len(names) {
		t.Fatalf("list of login: opcode %#x, count %d, expected %d", op, count, len(names))
	}
	for i, want := range names {
		name, label := got.GetString(), got.GetString()
		ip, port := got.GetU32(), got.GetU16()
		if name != want || label == "" || ip == 0 || port == 0 {
			t.Fatalf("entry %d: name %q, label with %d bytes, IP %#x, port %d", i, name, len(label), ip, port)
		}
	}
	if premium := got.GetU16(); premium != days || got.Overrun() || got.Remaining() != 0 {
		t.Fatalf("footer: premium %d, expected %d, overrun=%v, remain %d bytes",
			premium, days, got.Overrun(), got.Remaining())
	}
}
