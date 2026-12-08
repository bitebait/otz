// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"bytes"
	"fmt"
	"testing"
)

func BenchmarkXTEA_Encrypt(b *testing.B) {
	for _, size := range []int{8, 64, 1024} {
		for _, op := range []struct {
			name string
			run  func([]byte, [4]uint32)
		}{
			{"encrypt", XTEAEncryptBlocks},
			{"decrypt", XTEADecryptBlocks},
		} {
			b.Run(fmt.Sprintf("%s/%dB", op.name, size), func(b *testing.B) {
				b.SetBytes(int64(size))
				buf := make([]byte, size)
				for b.Loop() {
					op.run(buf, testKey)
				}
			})
		}
	}
}

func BenchmarkAdler32_Checksum(b *testing.B) {
	for _, size := range []int{64, 1024, 8192} {
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			buf := make([]byte, size)
			for i := range buf {
				buf[i] = byte(i)
			}
			b.SetBytes(int64(size))
			var sum uint32
			for b.Loop() {
				sum = AdlerChecksum(buf)
			}
			if sum == 0 {
				b.Fatal("unexpected zero checksum")
			}
		})
	}
}

func TestXTEA_PairedBlocks(t *testing.T) {
	plain := unhex(t, "000102030405060708090a0b0c0d0e0f101112131415161718191a")
	// Independent scalar XTEA vector: one pair, an odd block, and a three-byte tail.
	cipher := unhex(t, "22dea0e70ff83facdbc7f55af60602b527e7ef7d8138bd6e18191a")
	buf := bytes.Clone(plain)
	XTEAEncryptBlocks(buf, testKey)
	if !bytes.Equal(buf, cipher) {
		t.Fatalf("ciphertext = %x, want %x", buf, cipher)
	}
	copy(buf, cipher)
	XTEADecryptBlocks(buf, testKey)
	if !bytes.Equal(buf, plain) {
		t.Fatalf("plaintext = %x, want %x", buf, plain)
	}
}
