// SPDX-License-Identifier: GPL-3.0-or-later

package otb

import (
	"encoding/binary"
	"math"
)

// PropStream reads little-endian fields. String reads consume the length even if the text is incomplete.
type PropStream struct {
	b []byte
}

// NewPropStream borrows the original buffer.
func NewPropStream(b []byte) *PropStream { return &PropStream{b: b} }

// Size returns the number of unread bytes.
func (p *PropStream) Size() int { return len(p.b) }

// Byte consumes an unsigned 8-bit value if enough data remains.
func (p *PropStream) Byte() (uint8, bool) {
	if len(p.b) < 1 {
		return 0, false
	}
	v := p.b[0]
	p.b = p.b[1:]
	return v, true
}

// Short consumes an unsigned 16-bit little-endian value.
func (p *PropStream) Short() (uint16, bool) {
	if len(p.b) < 2 {
		return 0, false
	}
	v := binary.LittleEndian.Uint16(p.b)
	p.b = p.b[2:]
	return v, true
}

// Long consumes an unsigned 32-bit little-endian value.
func (p *PropStream) Long() (uint32, bool) {
	if len(p.b) < 4 {
		return 0, false
	}
	v := binary.LittleEndian.Uint32(p.b)
	p.b = p.b[4:]
	return v, true
}

// Time consumes a signed 64-bit little-endian value.
func (p *PropStream) Time() (int64, bool) {
	if len(p.b) < 8 {
		return 0, false
	}
	v := int64(binary.LittleEndian.Uint64(p.b))
	p.b = p.b[8:]
	return v, true
}

// Float consumes an IEEE 754 single-precision value stored in little-endian order.
func (p *PropStream) Float() (float32, bool) {
	v, ok := p.Long()
	return math.Float32frombits(v), ok
}

// String consumes a string with a 16-bit length prefix.
func (p *PropStream) String() (string, bool) {
	n, ok := p.Short()
	if !ok {
		return "", false
	}
	if len(p.b) < int(n) {
		return "", false
	}
	s := string(p.b[:n])
	p.b = p.b[n:]
	return s, true
}

// LongString rejects lengths that exceed the remaining bytes, including values above INT32_MAX.
func (p *PropStream) LongString() (string, bool) {
	n, ok := p.Long()
	if !ok {
		return "", false
	}
	if uint64(len(p.b)) < uint64(n) {
		return "", false
	}
	s := string(p.b[:n])
	p.b = p.b[n:]
	return s, true
}

// Bytes borrows the next n bytes from the source buffer.
func (p *PropStream) Bytes(n int) ([]byte, bool) {
	if n < 0 || len(p.b) < n {
		return nil, false
	}
	v := p.b[:n]
	p.b = p.b[n:]
	return v, true
}

// Skip rejects negative offsets, which would move the original reader backward.
func (p *PropStream) Skip(n int) bool {
	if n < 0 || len(p.b) < n {
		return false
	}
	p.b = p.b[n:]
	return true
}

// Rest exposes the unread portion of the stream.
func (p *PropStream) Rest() []byte { return p.b }

// PropWriteStream appends values in the binary layout used by node attributes.
type PropWriteStream struct {
	b []byte
}

// Bytes exposes the encoded attribute buffer.
func (w *PropWriteStream) Bytes() []byte { return w.b }

// Len returns the length of the encoded buffer in bytes.
func (w *PropWriteStream) Len() int { return len(w.b) }

// AddByte appends an unsigned 8-bit value.
func (w *PropWriteStream) AddByte(v uint8) { w.b = append(w.b, v) }

// AddShort appends an unsigned 16-bit value in little-endian order.
func (w *PropWriteStream) AddShort(v uint16) { w.b = binary.LittleEndian.AppendUint16(w.b, v) }

// AddLong appends an unsigned 32-bit value in little-endian order.
func (w *PropWriteStream) AddLong(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }

// AddTime appends a signed 64-bit value in little-endian order.
func (w *PropWriteStream) AddTime(v int64) { w.b = binary.LittleEndian.AppendUint64(w.b, uint64(v)) }

// AddFloat appends the little-endian bit representation of a float32.
func (w *PropWriteStream) AddFloat(v float32) { w.AddLong(math.Float32bits(v)) }

// AddString truncates the payload to the narrowed 16-bit length.
func (w *PropWriteStream) AddString(s string) {
	n := uint16(len(s))
	w.AddShort(n)
	w.b = append(w.b, s[:n]...)
}

// AddLongString writes a 32-bit length that was narrowed to 16 bits first.
func (w *PropWriteStream) AddLongString(s string) {
	n := uint16(len(s))
	w.AddLong(uint32(n))
	w.b = append(w.b, s[:n]...)
}
