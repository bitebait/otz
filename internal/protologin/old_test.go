// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/world"
)

// FuzzOldLoginFirstPacket drives the legacy login (0x01) and game (0x0A) services, which answer
// every client with the version refusal and never enable checksums.
func FuzzOldLoginFirstPacket(f *testing.F) {
	f.Add(uint8(0), uint16(860), []byte{}, false, uint8(0))
	f.Add(uint8(1), uint16(860), make([]byte, netmsg.RSABlockSize), false, uint8(0))
	f.Add(uint8(0), uint16(760), []byte{}, false, uint8(0))
	f.Add(uint8(1), uint16(761), make([]byte, netmsg.RSABlockSize), false, uint8(0))
	f.Add(uint8(0), uint16(822), []byte{1, 2, 3}, true, uint8(0))
	f.Add(uint8(1), uint16(823), []byte{9}, true, uint8(0))
	f.Add(uint8(0), uint16(0), []byte{}, true, uint8(0))
	f.Add(uint8(0), uint16(860), []byte{}, true, uint8(1))
	f.Add(uint8(0), uint16(860), []byte{}, true, uint8(2))
	f.Fuzz(func(t *testing.T, service uint8, version uint16, block []byte, encrypt bool, state uint8) {
		if len(block) > 512 {
			t.Skip()
		}
		e := newEnv(t, newStore(), nil)
		states := []world.GameState{world.GAMESTATE_NORMAL, world.GAMESTATE_SHUTDOWN, world.GAMESTATE_STARTUP, world.GAMESTATE_MAINTAIN}
		e.board.SetState(states[int(state)%len(states)])
		shutdown := e.board.State() == world.GAMESTATE_SHUTDOWN

		serviceID := []byte{0x01, 0x0A}[service%2]
		wire := bytes.Clone(block)
		var key [4]uint32
		if encrypt {
			// Build a block that decrypts to a leading zero and a known XTEA key.
			plain := make([]byte, netmsg.RSABlockSize)
			copy(plain[1:], block)
			for i := range key {
				key[i] = binary.LittleEndian.Uint32(plain[1+4*i:])
			}
			netmsg.DefaultRSA().EncryptPublic(plain)
			wire = plain
		}
		body := cat([]byte{serviceID, 2, 0}, u16(version), make([]byte, 12), wire)
		got := dialSend(t, e, cat(u16(uint16(len(body))), body))

		if strings.Contains(e.logs.String(), " panicked: ") {
			t.Fatalf("legacy login handler panicked: %s", e.logs.String())
		}
		text := disc("Only clients with protocol 8.6 allowed!")
		switch {
		case shutdown:
			if len(got) != 0 {
				t.Fatalf("SHUTDOWN answered %x", got)
			}
		case version <= 760:
			if want := cat(u16(uint16(len(text))), text); !bytes.Equal(got, want) {
				t.Fatalf("version %d: got %x, want the plaintext refusal %x", version, got, want)
			}
		case !oldLoginBlockOK(wire):
			if len(got) != 0 {
				t.Fatalf("rejected RSA block answered %x", got)
			}
		default:
			// Legacy replies are bare XTEA blocks: no outer length and no checksum.
			if len(got) == 0 || len(got)%8 != 0 {
				t.Fatalf("expected one encrypted refusal, got %x", got)
			}
			if encrypt {
				buf := bytes.Clone(got)
				netmsg.XTEADecryptBlocks(buf, key)
				inner := int(binary.LittleEndian.Uint16(buf))
				if inner > len(buf)-2 || !bytes.Equal(buf[2:2+inner], text) {
					t.Fatalf("decrypted refusal %x, want %x", buf, text)
				}
			}
		}
	})
}

// oldLoginBlockOK reports whether the legacy services accept wire as the RSA block.
func oldLoginBlockOK(wire []byte) bool {
	if len(wire) != netmsg.RSABlockSize {
		return false
	}
	block := bytes.Clone(wire)
	return netmsg.DefaultRSA().Decrypt(block) == nil && block[0] == 0
}
