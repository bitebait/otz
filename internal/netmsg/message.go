// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"encoding/binary"
	"strings"

	"github.com/bitebait/otz/internal/position"
)

const (
	CryptoHeaderSize = 8 // Output starts after all reserved frame headers.
	HeaderSize       = 2 // Packet size prefix, little-endian u16.
	MaxSize          = 15360
	DefaultSize      = 4096
)

// MaxStringSize is the 8.60 limit in bytes.
const MaxStringSize = 8192

// NetworkMessage is a little-endian cursor over one fixed packet buffer. A short read sets Overrun and returns zero so it cannot be mistaken for a stored value.
type NetworkMessage struct {
	buf  [MaxSize]byte
	size uint16 // Bytes written.
	pos  uint16 // Absolute buffer offset.
	end  uint16 // Exclusive read limit.
	over bool
}

// NewNetworkMessage returns a message whose cursor starts after the crypto header.
func NewNetworkMessage() *NetworkMessage {
	m := &NetworkMessage{}
	m.Reset()
	return m
}

// Reset parks the cursor after the crypto header and clears the written length and Overrun.
func (m *NetworkMessage) Reset() { m.ResetTo(CryptoHeaderSize) }

// ResetTo parks the cursor at an absolute offset and clears the written length and Overrun.
func (m *NetworkMessage) ResetTo(pos uint16) {
	m.size = 0
	m.pos = pos
	m.end = pos
	m.over = false
}

// Size reports bytes accepted since the cursor base, not the absolute position.
func (m *NetworkMessage) Size() uint16 { return m.size }

// SetSize overrides the written length without moving the cursor.
func (m *NetworkMessage) SetSize(n uint16) { m.size = n }

// Position is the absolute cursor in the buffer.
func (m *NetworkMessage) Position() uint16 { return m.pos }

// SetPosition moves the absolute cursor and does not clear Overrun.
func (m *NetworkMessage) SetPosition(p uint16) { m.pos = p }

// End is the exclusive read limit.
func (m *NetworkMessage) End() uint16 { return m.end }

// Remaining is the unread byte count from the cursor to End, or zero once the cursor has passed it.
func (m *NetworkMessage) Remaining() int {
	if m.pos >= m.end {
		return 0
	}
	return int(m.end - m.pos)
}

// Overrun reports that a read asked for more bytes than the limit allowed.
func (m *NetworkMessage) Overrun() bool { return m.over }

// Buffer aliases storage reused on the next packet.
func (m *NetworkMessage) Buffer() []byte { return m.buf[:] }

// Bytes aliases the buffer without advancing the cursor.
func (m *NetworkMessage) Bytes(pos, n int) []byte {
	if pos < 0 || n < 0 || pos+n > MaxSize {
		return nil
	}
	return m.buf[pos : pos+n]
}

// BodyBuffer parks the cursor at the frame header and returns the storage after it.
func (m *NetworkMessage) BodyBuffer() []byte {
	m.pos = HeaderSize
	return m.buf[HeaderSize:]
}

// SetReceived includes the two-byte frame header in the absolute read limit.
func (m *NetworkMessage) SetReceived(size int) {
	m.size = uint16(size + HeaderSize)
	m.pos = HeaderSize
	m.end = uint16(size + HeaderSize)
	m.over = false
}

func (m *NetworkMessage) setEnd(pos, end uint16) { m.pos, m.end = pos, end }

func (m *NetworkMessage) can(n int) bool {
	if m.over || int(m.pos)+n > int(m.end) {
		m.over = true
		return false
	}
	return true
}

// GetU8 reads one byte and advances. A short read sets Overrun and returns zero.
func (m *NetworkMessage) GetU8() uint8 {
	if !m.can(1) {
		return 0
	}
	v := m.buf[m.pos]
	m.pos++
	return v
}

// GetI8 reads one byte as a signed value.
func (m *NetworkMessage) GetI8() int8 { return int8(m.GetU8()) }

// GetU16 reads a little-endian uint16 and advances. A short read sets Overrun and returns zero.
func (m *NetworkMessage) GetU16() uint16 {
	if !m.can(2) {
		return 0
	}
	v := binary.LittleEndian.Uint16(m.buf[m.pos:])
	m.pos += 2
	return v
}

// GetU32 reads a little-endian uint32 and advances. A short read sets Overrun and returns zero.
func (m *NetworkMessage) GetU32() uint32 {
	if !m.can(4) {
		return 0
	}
	v := binary.LittleEndian.Uint32(m.buf[m.pos:])
	m.pos += 4
	return v
}

// PeekU8 reads one byte without advancing. A short read sets Overrun and returns zero.
func (m *NetworkMessage) PeekU8() uint8 {
	if !m.can(1) {
		return 0
	}
	return m.buf[m.pos]
}

// PeekU16 reads a little-endian uint16 without advancing.
func (m *NetworkMessage) PeekU16() uint16 {
	if !m.can(2) {
		return 0
	}
	return binary.LittleEndian.Uint16(m.buf[m.pos:])
}

// PeekU32 reads a little-endian uint32 without advancing.
func (m *NetworkMessage) PeekU32() uint32 {
	if !m.can(4) {
		return 0
	}
	return binary.LittleEndian.Uint32(m.buf[m.pos:])
}

// GetString copies a length-prefixed string so it can outlive the receive callback.
func (m *NetworkMessage) GetString() string {
	n := int(m.GetU16())
	if m.over {
		return ""
	}
	return m.getBytesString(n)
}

// GetStringN reads a u16 length when size is zero.
func (m *NetworkMessage) GetStringN(n int) string {
	if n == 0 {
		return m.GetString()
	}
	return m.getBytesString(n)
}

func (m *NetworkMessage) getBytesString(n int) string {
	if !m.can(n) {
		return ""
	}
	s := string(m.buf[m.pos : int(m.pos)+n])
	m.pos += uint16(n)
	return s
}

// PeekString reads a length-prefixed string and restores the cursor.
func (m *NetworkMessage) PeekString() string {
	save := m.pos
	s := m.GetString()
	m.pos = save
	return s
}

// GetRaw consumes the unread bytes as a string.
func (m *NetworkMessage) GetRaw() string {
	return m.getBytesString(m.Remaining())
}

// GetPosition sign-extends Z from a byte into u16, matching signed char on GCC x86-64.
func (m *NetworkMessage) GetPosition() position.Position {
	x := m.GetU16()
	y := m.GetU16()
	z := m.GetU8()
	return position.Position{X: x, Y: y, Z: uint16(int8(z))}
}

// Skip advances without setting Overrun.
func (m *NetworkMessage) Skip(count int) {
	n := int(m.pos) + count
	if n < 0 {
		n = 0
	}
	if n > MaxSize {
		n = MaxSize
	}
	m.pos = uint16(n)
}

func (m *NetworkMessage) hasSpace(n int) bool { return n+int(m.pos) < MaxSize-16 }

// HasSpace reports whether n more bytes fit. Writes that do not fit are discarded and do not move the cursor.
func (m *NetworkMessage) HasSpace(n int) bool { return m.hasSpace(n) }

// PutU8 appends one byte when it fits.
func (m *NetworkMessage) PutU8(v uint8) {
	if !m.hasSpace(1) {
		return
	}
	m.buf[m.pos] = v
	m.pos++
	m.size++
}

// PutI8 appends one signed byte.
func (m *NetworkMessage) PutI8(v int8) { m.PutU8(uint8(v)) }

// PutU16 appends a little-endian uint16 when it fits.
func (m *NetworkMessage) PutU16(v uint16) {
	if !m.hasSpace(2) {
		return
	}
	binary.LittleEndian.PutUint16(m.buf[m.pos:], v)
	m.pos += 2
	m.size += 2
}

// PutU32 appends a little-endian uint32 when it fits.
func (m *NetworkMessage) PutU32(v uint32) {
	if !m.hasSpace(4) {
		return
	}
	binary.LittleEndian.PutUint32(m.buf[m.pos:], v)
	m.pos += 4
	m.size += 4
}

// PutString stops at the first NUL. Oversized strings are omitted.
func (m *NetworkMessage) PutString(s string) { m.putString(s, true) }

// PutStringRaw appends the string without a length prefix.
func (m *NetworkMessage) PutStringRaw(s string) { m.putString(s, false) }

func (m *NetworkMessage) putString(s string, addSize bool) {
	n := stringLength(s)
	extra := 0
	if addSize {
		extra = 2
	}
	if !m.hasSpace(n+extra) || n > MaxStringSize {
		return
	}
	if addSize {
		m.PutU16(uint16(n))
	}
	copy(m.buf[m.pos:], s[:n])
	m.pos += uint16(n)
	m.size += uint16(n)
}

func stringLength(s string) int {
	if end := strings.IndexByte(s, 0); end >= 0 {
		return end
	}
	return len(s)
}

// StringFieldsSize applies the wire limits to length-prefixed strings.
func StringFieldsSize(fixed int, fields ...string) (int, bool) {
	for _, field := range fields {
		n := stringLength(field)
		if n > MaxStringSize {
			return 0, false
		}
		fixed += 2 + n
	}
	return fixed, true
}

// FittingPrefix leaves room for reserved header and trailer bytes.
func FittingPrefix[T any](m *OutputMessage, entries []T, limit, reserved int, size func(T) (int, bool)) []T {
	entries = entries[:min(len(entries), limit)]
	for i, entry := range entries {
		n, valid := size(entry)
		if !valid || !m.HasSpace(reserved+n) {
			return entries[:i]
		}
		reserved += n
	}
	return entries
}

// PutPadding writes 0x33 without advancing the cursor.
func (m *NetworkMessage) PutPadding(amount int) {
	if !m.hasSpace(amount) {
		return
	}
	for i := 0; i < amount; i++ {
		m.buf[int(m.pos)+i] = 0x33
	}
	m.size += uint16(amount)
}

// PutPosition appends X and Y as uint16 and Z as a byte.
// One check covers the common five-byte write. A short tail keeps the field order, so a later byte can still fit alone.
func (m *NetworkMessage) PutPosition(p position.Position) {
	if !m.hasSpace(5) {
		m.PutU16(p.X)
		m.PutU16(p.Y)
		m.PutU8(uint8(p.Z))
		return
	}
	b := m.buf[m.pos : int(m.pos)+5]
	b[0] = byte(p.X)
	b[1] = byte(p.X >> 8)
	b[2] = byte(p.Y)
	b[3] = byte(p.Y >> 8)
	b[4] = byte(p.Z)
	m.pos += 5
	m.size += 5
}

// Payload aliases the written bytes.
func (m *NetworkMessage) Payload() []byte {
	return m.buf[CryptoHeaderSize : CryptoHeaderSize+int(m.size)]
}
