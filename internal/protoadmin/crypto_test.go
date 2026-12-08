// SPDX-License-Identifier: GPL-3.0-or-later

package protoadmin

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/netmsg"
)

// FuzzAdminEncryption fuzzes the key exchange and encryption request. A refused request must leave the
// session able to complete a valid one, which then enables XTEA exactly once.
func FuzzAdminEncryption(f *testing.F) {
	f.Add(uint8(1), uint8(1), bytes.Repeat([]byte{0xFF}, netmsg.RSABlockSize), false)
	f.Add(uint8(1), uint8(1), []byte{}, false)
	f.Add(uint8(0), uint8(2), []byte{1, 2, 3}, true)
	f.Add(uint8(1), uint8(1), []byte{9, 8, 7, 6, 5, 4, 3, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1}, true)
	f.Add(uint8(255), uint8(1), make([]byte, netmsg.RSABlockSize+1), false)
	f.Fuzz(func(t *testing.T, exchangeKind, encryptionKind uint8, block []byte, plaintext bool) {
		if len(block) > 256 {
			t.Skip()
		}
		path := filepath.Join(t.TempDir(), "admin.key")
		keyFile := strings.Join([]string{netmsg.DefaultRSAP, netmsg.DefaultRSAQ, netmsg.DefaultRSAD}, "\n")
		if err := os.WriteFile(path, []byte(keyFile), 0o600); err != nil {
			t.Fatal(err)
		}
		fx := startAdmin(t, fmt.Sprintf("adminEncryption = 'RsA1024XtEa'\nadminEncryptionData = %q\n", path), Deps{})
		c := fx.dialAdmin(t)
		c.hello(requireLogin|requireEncryption, supportsRSA)

		c.send(apMsgKeyExchange, exchangeKind)
		if exchangeKind == 1 {
			pub := netmsg.DefaultRSA().PublicKey()
			if got := c.recv(); !bytes.Equal(got, append([]byte{apMsgKeyExchangeOK, 1}, pub[:]...)) {
				t.Fatalf("key exchange reply %x", got)
			}
		} else {
			c.expect(apMsgKeyExchangeFailed)
		}

		// The client-side block: raw bytes, or a plaintext (leading zero plus XTEA key) under the public key.
		wire := bytes.Clone(block)
		var key [4]uint32
		if plaintext {
			plain := make([]byte, netmsg.RSABlockSize)
			copy(plain[1:], block)
			for i := range key {
				key[i] = binary.LittleEndian.Uint32(plain[1+4*i:])
			}
			netmsg.DefaultRSA().EncryptPublic(plain)
			wire = plain
		}
		if plaintext && key == [4]uint32{} {
			t.Skip() // The test client treats an all-zero key as plaintext.
		}
		accepted := encryptionKind == 1 && len(wire) == netmsg.RSABlockSize && adminOldPlaintextOK(wire)
		c.send(append([]byte{apMsgEncryption, encryptionKind}, wire...)...)
		switch {
		case encryptionKind != 1:
			c.reason(apMsgEncryptionFailed, "no valid key type")
		case !accepted:
			c.reason(apMsgEncryptionFailed, "wrong encrypted packet")
		case !plaintext:
			// The XTEA key is unknown to the client; the session is encrypted from here on.
			checkAdminNoPanic(t, fx)
			return
		default:
			c.key = key
			c.expect(apMsgEncryptionOK)
			c.login()
			// A second request must be refused and must not change the key.
			c.send(append([]byte{apMsgEncryption, 1}, wire...)...)
			c.reason(apMsgEncryptionFailed, "cannot set encryption")
			c.send(apMsgKeyExchange, 1)
			c.reason(apMsgKeyExchangeFailed, "cannot get public key")
			c.send(apMsgPing)
			c.expect(apMsgPingOK)
			checkAdminNoPanic(t, fx)
			return
		}

		// A refused request leaves the state untouched: a valid one still completes.
		plain := make([]byte, netmsg.RSABlockSize)
		for i, k := range [4]uint32{0xA1A2A3A4, 0xB1B2B3B4, 0xC1C2C3C4, 0xD1D2D3D4} {
			binary.LittleEndian.PutUint32(plain[1+4*i:], k)
		}
		netmsg.DefaultRSA().EncryptPublic(plain)
		c.send(append([]byte{apMsgEncryption, 1}, plain...)...)
		c.key = [4]uint32{0xA1A2A3A4, 0xB1B2B3B4, 0xC1C2C3C4, 0xD1D2D3D4}
		c.expect(apMsgEncryptionOK)
		c.login()
		checkAdminNoPanic(t, fx)
	})
}

// adminOldPlaintextOK reports whether the block decrypts to a plaintext that starts with a zero byte.
func adminOldPlaintextOK(wire []byte) bool {
	block := bytes.Clone(wire)
	return netmsg.DefaultRSA().Decrypt(block) == nil && block[0] == 0
}
