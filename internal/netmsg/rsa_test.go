// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"bytes"
	"errors"
	"math/big"
	"testing"
)

// FuzzRSADecrypt feeds arbitrary blocks to the CRT decryption, both plain and blinded, and to the
// message wrapper that enforces the 128-byte block.
func FuzzRSADecrypt(f *testing.F) {
	plain := DefaultRSA()
	blinded, err := NewConfiguredRSA("", "", "", "", "")
	if err != nil {
		f.Fatal(err)
	}
	pub := blinded.PublicKey()
	mod := new(big.Int).SetBytes(pub[:])
	modBytes := pub[:]
	plus1 := new(big.Int).Add(mod, big.NewInt(1)).FillBytes(make([]byte, RSABlockSize))
	f.Add([]byte{}, uint8(0))
	f.Add(make([]byte, RSABlockSize), uint8(0))
	f.Add(bytes.Repeat([]byte{0xFF}, RSABlockSize), uint8(1))
	f.Add(modBytes, uint8(0))
	f.Add(plus1, uint8(1))
	f.Add(append([]byte{0}, bytes.Repeat([]byte{7}, RSABlockSize-1)...), uint8(1))
	f.Add(make([]byte, RSABlockSize+1), uint8(0))
	f.Add(make([]byte, RSABlockSize-1), uint8(1))
	f.Fuzz(func(t *testing.T, block []byte, variant uint8) {
		if len(block) > MaxSize-HeaderSize {
			t.Skip()
		}
		key := plain
		if variant&1 != 0 {
			key = blinded
		}

		got := bytes.Clone(block)
		err := key.Decrypt(got)
		if len(block) < RSABlockSize {
			if !errors.Is(err, ErrRSASize) || !bytes.Equal(got, block) {
				t.Fatalf("short block: err=%v, changed=%v", err, !bytes.Equal(got, block))
			}
		} else {
			if err != nil || len(got) != len(block) || !bytes.Equal(got[RSABlockSize:], block[RSABlockSize:]) {
				t.Fatalf("decrypt err=%v or touched bytes past the block", err)
			}
			if new(big.Int).SetBytes(got[:RSABlockSize]).Cmp(mod) >= 0 {
				t.Fatal("plaintext is not below the modulus")
			}
			if new(big.Int).SetBytes(block[:RSABlockSize]).Cmp(mod) < 0 {
				back := bytes.Clone(got)
				key.EncryptPublic(back)
				if !bytes.Equal(back[:RSABlockSize], block[:RSABlockSize]) {
					t.Fatal("EncryptPublic(Decrypt(c)) != c")
				}
			}
		}

		m := NewNetworkMessage()
		copy(m.BodyBuffer(), block)
		m.SetReceived(len(block))
		err = m.RSADecrypt(key)
		switch {
		case len(block) != RSABlockSize:
			if !errors.Is(err, ErrRSASize) || m.Position() != HeaderSize || !bytes.Equal(m.Buffer()[HeaderSize:HeaderSize+len(block)], block) {
				t.Fatalf("wrong size: err=%v pos=%d", err, m.Position())
			}
		case err == nil && got[0] != 0, errors.Is(err, ErrRSAFirstByte) && got[0] == 0:
			t.Fatalf("first-byte check disagrees with the plaintext: err=%v first=%d", err, got[0])
		case err != nil && !errors.Is(err, ErrRSAFirstByte):
			t.Fatalf("unexpected error %v", err)
		case m.Position() != HeaderSize+1 || !bytes.Equal(m.Buffer()[HeaderSize:HeaderSize+RSABlockSize], got):
			t.Fatalf("wrapper position %d or plaintext differs from Decrypt", m.Position())
		}
	})
}
