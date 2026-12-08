// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"bytes"
	"encoding/binary"
	"hash/adler32"
	"testing"
)

func FuzzFrameXTEAAdler(f *testing.F) {
	f.Add(true, []byte{})
	f.Add(true, []byte{0x14})
	f.Add(true, []byte{0x96, 1, 5, 0, 'e', 'x', 'u', 'r', 'a'})
	f.Add(false, []byte{12})
	f.Add(false, []byte{5, 0, 0, 0, 0, 0, 1})
	f.Add(false, []byte{5, 0, 2, 0, 2, 0, 1})
	f.Add(false, []byte{12, 0, 1, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, roundTrip bool, data []byte) {
		if len(data) >= MaxSize-16-CryptoHeaderSize {
			t.Skip()
		}

		frame := data
		if roundTrip {
			out := GetOutputMessage()
			defer out.Release()
			for _, b := range data {
				out.PutU8(b)
			}
			frame = out.Finish(SendFlags{Encrypt: true, Checksum: true, Key: testKey})
		}
		if len(frame) < 6 {
			return
		}
		m := NewNetworkMessage()
		copy(m.Buffer(), frame)
		n := int(binary.LittleEndian.Uint16(frame[:HeaderSize]))
		if n != len(frame)-HeaderSize {
			if roundTrip {
				t.Fatalf("frame size = %d, want %d", n, len(frame)-HeaderSize)
			}
			return
		}
		m.SetReceived(n)
		wireSum, cipher := m.GetU32(), frame[6:]
		if got := AdlerChecksum(cipher); len(cipher) > 0 && got != adler32.Checksum(cipher) {
			t.Fatalf("Adler = %#08x, want %#08x", got, adler32.Checksum(cipher))
		}
		if wireSum != AdlerChecksum(cipher) {
			if roundTrip {
				t.Fatal("encoder wrote an invalid checksum")
			}
			return
		}
		err := m.XTEADecrypt(testKey)
		if len(cipher) < 8 || len(cipher)%8 != 0 {
			if err != ErrXTEASize {
				t.Fatalf("XTEA block size %d: %v", len(cipher), err)
			}
			return
		}
		if roundTrip {
			if err != nil {
				t.Fatal(err)
			}
			if got := m.GetRaw(); !bytes.Equal([]byte(got), data) {
				t.Fatal("decrypted payload differs from input")
			}
			return
		}
		if err != ErrXTEAInnerSize && (err != nil || m.Remaining() > len(cipher)-HeaderSize) {
			t.Fatalf("invalid decryption result: %d bytes, %v", m.Remaining(), err)
		}
	})
}

func FuzzXTEAInnerLength(f *testing.F) {
	for _, size := range []uint16{0, 1, 8, 16, MaxSize - 16, MaxSize} {
		f.Add(size, uint16(0), []byte{0x14})
	}
	f.Add(uint16(8), uint16(6), []byte{1, 2, 3, 4, 5, 6})
	f.Add(uint16(8), uint16(7), []byte{1, 2, 3, 4, 5, 6})
	f.Fuzz(func(t *testing.T, size, inner uint16, payload []byte) {
		m := NewNetworkMessage()
		n := int(size)
		if n > MaxSize-HeaderSize {
			return
		}
		body := m.BodyBuffer()[:n]
		if n >= 8 && n%8 == 0 {
			binary.LittleEndian.PutUint16(body, inner)
			copy(body[HeaderSize:], payload)
			XTEAEncryptBlocks(body, testKey)
		}
		m.SetReceived(n)
		err := m.XTEADecrypt(testKey)
		switch {
		case n < 8 || n%8 != 0:
			if err != ErrXTEASize {
				t.Fatalf("XTEA block size %d: %v", n, err)
			}
		case int(inner) > n-HeaderSize:
			if err != ErrXTEAInnerSize {
				t.Fatalf("XTEA inner size %d in %d bytes: %v", inner, n, err)
			}
		default:
			if err != nil || m.Remaining() != int(inner) {
				t.Fatalf("XTEA inner size %d in %d bytes: remaining=%d, err=%v", inner, n, m.Remaining(), err)
			}
		}
	})
}
