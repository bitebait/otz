// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

// FuzzMessageReaders drives the receive-side readers with a byte script. The script selects
// the reader and its argument, so any reader sequence is reachable from any packet body.
func FuzzMessageReaders(f *testing.F) {
	f.Add([]byte{}, []byte{0, 2, 7})
	f.Add([]byte{0xff, 0xff, 'a'}, []byte{7})
	f.Add([]byte{3, 0, 'a', 'b', 'c', 1, 2, 3, 4, 5, 6, 7, 8}, []byte{7, 3, 6, 9})
	f.Add([]byte{1, 0, 2, 0, 3}, []byte{10, 8, 1, 2, 3})
	f.Add(bytes.Repeat([]byte{0xAA}, 64), []byte{11, 200, 11, 0xff, 4, 4, 4, 4})
	f.Add(bytes.Repeat([]byte{'x'}, MaxSize-HeaderSize), []byte{9, 7, 9})
	f.Fuzz(func(t *testing.T, body, script []byte) {
		if len(body) > MaxSize-HeaderSize {
			t.Skip()
		}
		m := NewNetworkMessage()
		copy(m.BodyBuffer(), body)
		m.SetReceived(len(body))
		end := m.End()
		skipped := false
		for i := 0; i < len(script); i++ {
			op := script[i] % 13
			arg := 0
			if op == 8 || op == 12 {
				if i+1 >= len(script) {
					break
				}
				i++
				arg = int(script[i])
				if op == 12 && i+1 < len(script) {
					i++
					arg = arg<<8 | int(script[i])
				}
			}
			wasOver, before := m.Overrun(), m.Position()
			zero, peek, read := true, false, true
			consumed := -1
			switch op {
			case 0:
				zero = m.GetU8() == 0
			case 1:
				zero = m.GetI8() == 0
			case 2:
				zero = m.GetU16() == 0
			case 3:
				zero = m.GetU32() == 0
			case 4:
				zero, peek = m.PeekU8() == 0, true
			case 5:
				zero, peek = m.PeekU16() == 0, true
			case 6:
				zero, peek = m.PeekU32() == 0, true
			case 7:
				s := m.GetString()
				zero = s == ""
				if !m.Overrun() {
					consumed = 2 + len(s)
				}
			case 8:
				s := m.GetStringN(arg)
				zero = s == ""
				if !m.Overrun() && arg != 0 {
					consumed = len(s)
				}
			case 9:
				zero = m.GetRaw() == ""
			case 10:
				p := m.GetPosition()
				zero = p.X == 0 && p.Y == 0 && p.Z == 0
			case 11:
				zero = m.PeekString() == ""
				peek = true
			case 12:
				m.Skip(arg - 32768)
				read, skipped = false, true
			}
			switch {
			case m.End() != end:
				t.Fatalf("op %d moved the read limit: %d -> %d", op, end, m.End())
			case int(m.Position()) > MaxSize:
				t.Fatalf("position %d beyond MaxSize", m.Position())
			case wasOver && !m.Overrun():
				t.Fatalf("op %d cleared the overrun flag", op)
			case !skipped && m.Position() > m.End():
				t.Fatalf("position %d beyond the read limit %d", m.Position(), m.End())
			case peek && m.Position() != before:
				t.Fatalf("peek op %d moved the position %d -> %d", op, before, m.Position())
			case read && wasOver && (!zero || m.Position() != before):
				t.Fatalf("read op %d after overrun returned data or advanced (%d -> %d)", op, before, m.Position())
			case consumed >= 0 && int(m.Position())-int(before) != consumed:
				t.Fatalf("op %d consumed %d bytes, want %d", op, int(m.Position())-int(before), consumed)
			case m.Position() < m.End() && m.Remaining() != int(m.End()-m.Position()), m.Position() >= m.End() && m.Remaining() != 0:
				t.Fatalf("remaining %d does not match position %d and end %d", m.Remaining(), m.Position(), m.End())
			}
		}
	})
}

func TestPutPositionWritableTail(t *testing.T) {
	points := []position.Position{
		{X: 0, Y: 65535, Z: 255},
		{X: 65535, Y: 0, Z: 0},
	}
	for _, p := range points {
		wire := positionWire(p)
		roomy := NewNetworkMessage()
		roomy.PutPosition(p)
		fields := NewNetworkMessage()
		fields.PutU16(p.X)
		fields.PutU16(p.Y)
		fields.PutU8(uint8(p.Z))
		if !bytes.Equal(roomy.Payload(), fields.Payload()) || !bytes.Equal(roomy.Payload(), wire) {
			t.Fatalf("position %+v fast %x fields %x", p, roomy.Payload(), fields.Payload())
		}
		for k := 0; k <= 5; k++ {
			m := NewNetworkMessage()
			start := uint16(MaxSize - 17 - k)
			m.ResetTo(start)
			m.PutPosition(p)
			want := legacyPositionTail(k, p)
			n := len(want)
			if int(m.Position()-start) != n || int(m.Size()) != n {
				t.Fatalf("k=%d cursor=%d size=%d, want %d", k, m.Position()-start, m.Size(), n)
			}
			if n > 0 && !bytes.Equal(m.buf[start:start+uint16(n)], want) {
				t.Fatalf("k=%d wrote %x, want %x", k, m.buf[start:start+uint16(n)], want)
			}
			if int(start)+n < MaxSize && m.buf[start+uint16(n)] != 0 {
				t.Fatalf("k=%d wrote past the tail", k)
			}
		}
	}
}

// legacyPositionTail is the field order: a uint16 that does not fit is skipped and a later byte may still fit.
func legacyPositionTail(k int, p position.Position) []byte {
	rem := k
	var out []byte
	take := func(b []byte) {
		if len(b) > rem {
			return
		}
		out = append(out, b...)
		rem -= len(b)
	}
	var x, y [2]byte
	binary.LittleEndian.PutUint16(x[:], p.X)
	binary.LittleEndian.PutUint16(y[:], p.Y)
	take(x[:])
	take(y[:])
	take([]byte{uint8(p.Z)})
	return out
}

func positionWire(p position.Position) []byte {
	var wire [5]byte
	binary.LittleEndian.PutUint16(wire[0:], p.X)
	binary.LittleEndian.PutUint16(wire[2:], p.Y)
	wire[4] = uint8(p.Z)
	return wire[:]
}

func BenchmarkPutPosition(b *testing.B) {
	m := NewNetworkMessage()
	p := position.Position{X: 32000, Y: 31000, Z: 7}
	b.ReportAllocs()
	for b.Loop() {
		m.SetPosition(CryptoHeaderSize)
		m.SetSize(0)
		m.PutPosition(p)
	}
}
