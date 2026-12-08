// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"encoding/binary"
	"errors"
	"hash/adler32"
)

// Invalid XTEA framing closes the session.
var (
	//lint:ignore ST1005 Preserve the r3777 diagnostic emitted by protocol callers.
	ErrXTEASize = errors.New("Not valid encrypted message size")
	//lint:ignore ST1005 Preserve the r3777 diagnostic emitted by protocol callers.
	ErrXTEAInnerSize = errors.New("Not valid unencrypted message size")
)

const xteaDelta = 0x61C88647 // The subtraction wraps in u32.

func xteaMix(v, roundKey uint32) uint32 {
	return ((v<<4 ^ v>>5) + v) ^ roundKey
}

// XTEAEncryptBlocks operates in place on complete eight-byte blocks.
func XTEAEncryptBlocks(buf []byte, key [4]uint32) {
	// Independent blocks share the round-key calculation and let the CPU overlap their work.
	for len(buf) >= 16 {
		pair := buf[:16]
		v0 := binary.LittleEndian.Uint32(pair)
		v1 := binary.LittleEndian.Uint32(pair[4:])
		w0 := binary.LittleEndian.Uint32(pair[8:])
		w1 := binary.LittleEndian.Uint32(pair[12:])
		var sum uint32
		for i := 0; i < 32; i++ {
			k0 := sum + key[sum&3]
			sum -= xteaDelta
			k1 := sum + key[sum>>11&3]
			v0 += xteaMix(v1, k0)
			w0 += xteaMix(w1, k0)
			v1 += xteaMix(v0, k1)
			w1 += xteaMix(w0, k1)
		}
		binary.LittleEndian.PutUint32(pair, v0)
		binary.LittleEndian.PutUint32(pair[4:], v1)
		binary.LittleEndian.PutUint32(pair[8:], w0)
		binary.LittleEndian.PutUint32(pair[12:], w1)
		buf = buf[16:]
	}
	if len(buf) >= 8 {
		v0 := binary.LittleEndian.Uint32(buf)
		v1 := binary.LittleEndian.Uint32(buf[4:])
		var sum uint32
		for i := 0; i < 32; i++ {
			v0 += xteaMix(v1, sum+key[sum&3])
			sum -= xteaDelta
			v1 += xteaMix(v0, sum+key[sum>>11&3])
		}
		binary.LittleEndian.PutUint32(buf, v0)
		binary.LittleEndian.PutUint32(buf[4:], v1)
	}
}

// XTEADecryptBlocks operates in place on complete eight-byte blocks.
func XTEADecryptBlocks(buf []byte, key [4]uint32) {
	for len(buf) >= 16 {
		pair := buf[:16]
		v0 := binary.LittleEndian.Uint32(pair)
		v1 := binary.LittleEndian.Uint32(pair[4:])
		w0 := binary.LittleEndian.Uint32(pair[8:])
		w1 := binary.LittleEndian.Uint32(pair[12:])
		sum := uint32(0xC6EF3720)
		for i := 0; i < 32; i++ {
			k1 := sum + key[sum>>11&3]
			sum += xteaDelta
			k0 := sum + key[sum&3]
			v1 -= xteaMix(v0, k1)
			w1 -= xteaMix(w0, k1)
			v0 -= xteaMix(v1, k0)
			w0 -= xteaMix(w1, k0)
		}
		binary.LittleEndian.PutUint32(pair, v0)
		binary.LittleEndian.PutUint32(pair[4:], v1)
		binary.LittleEndian.PutUint32(pair[8:], w0)
		binary.LittleEndian.PutUint32(pair[12:], w1)
		buf = buf[16:]
	}
	if len(buf) >= 8 {
		v0 := binary.LittleEndian.Uint32(buf)
		v1 := binary.LittleEndian.Uint32(buf[4:])
		sum := uint32(0xC6EF3720)
		for i := 0; i < 32; i++ {
			v1 -= xteaMix(v0, sum+key[sum>>11&3])
			sum += xteaDelta
			v0 -= xteaMix(v1, sum+key[sum&3])
		}
		binary.LittleEndian.PutUint32(buf, v0)
		binary.LittleEndian.PutUint32(buf[4:], v1)
	}
}

// XTEADecrypt validates the inner length and sets the read limit to the payload.
func (m *NetworkMessage) XTEADecrypt(key [4]uint32) error {
	enc := int(m.end) - int(m.pos)
	if enc < 8 || enc%8 != 0 {
		return ErrXTEASize
	}
	XTEADecryptBlocks(m.buf[m.pos:m.end], key)
	inner := int(binary.LittleEndian.Uint16(m.buf[m.pos:]))
	if inner > enc-2 { // tmp > msg.size() - 8
		return ErrXTEAInnerSize
	}
	start := m.pos + 2
	m.setEnd(start, start+uint16(inner))
	m.over = false
	return nil
}

// AdlerChecksum returns zero for empty data or data larger than MaxSize.
func AdlerChecksum(data []byte) uint32 {
	if len(data) == 0 || len(data) > MaxSize {
		return 0
	}
	return adler32.Checksum(data)
}
