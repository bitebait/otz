// SPDX-License-Identifier: GPL-3.0-or-later

package otb

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"testing"
)

func FuzzOTBPropStream(f *testing.F) {
	var writer PropWriteStream
	writer.AddByte(42)
	writer.AddShort(513)
	writer.AddLong(0xabcdef)
	writer.AddTime(-110)
	writer.AddFloat(1.5)
	writer.AddString("short")
	writer.AddLongString("long")
	f.Add(writer.Bytes(), []byte{0, 1, 2, 3, 4, 5, 6}, int16(0))
	f.Add([]byte{7, 0, 0, 0}, []byte{6, 5, 1}, int16(-1))
	f.Add([]byte{2}, []byte{5, 7, 8}, int16(32767))
	f.Fuzz(func(t *testing.T, data, ops []byte, count int16) {
		if len(data) > 2048 || len(ops) > 128 {
			t.Skip()
		}
		stream := NewPropStream(data)
		cursor := data
		for _, op := range ops {
			var got, want any
			var ok, wantOK bool
			switch op % 9 {
			case 0:
				got, ok = stream.Byte()
				var v uint64
				v, wantOK = fuzzOTBReadWord(&cursor, 1)
				want = uint8(v)
			case 1:
				got, ok = stream.Short()
				var v uint64
				v, wantOK = fuzzOTBReadWord(&cursor, 2)
				want = uint16(v)
			case 2:
				got, ok = stream.Long()
				var v uint64
				v, wantOK = fuzzOTBReadWord(&cursor, 4)
				want = uint32(v)
			case 3:
				got, ok = stream.Time()
				var v uint64
				v, wantOK = fuzzOTBReadWord(&cursor, 8)
				want = int64(v)
			case 4:
				v, valid := stream.Float()
				got, ok = math.Float32bits(v), valid
				var bits uint64
				bits, wantOK = fuzzOTBReadWord(&cursor, 4)
				want = uint32(bits)
			case 5, 6:
				width := 2
				if op%9 == 5 {
					got, ok = stream.String()
				} else {
					got, ok = stream.LongString()
					width = 4
				}
				size, prefix := fuzzOTBReadWord(&cursor, width)
				want, wantOK = "", prefix && size <= uint64(len(cursor))
				if wantOK {
					want, cursor = string(cursor[:size]), cursor[size:]
				}
			case 7, 8:
				n := int(count)
				wantOK = n >= 0 && n <= len(cursor)
				if op%9 == 7 {
					got, ok = stream.Bytes(n)
					want = []byte(nil)
					if wantOK {
						want = cursor[:n]
					}
				} else {
					ok = stream.Skip(n)
				}
				if wantOK {
					cursor = cursor[n:]
				}
			}
			if ok != wantOK || !reflect.DeepEqual(got, want) || !bytes.Equal(stream.Rest(), cursor) || stream.Size() != len(cursor) {
				t.Fatalf("operation %d: got (%v, %t), want (%v, %t), remaining bytes %d vs %d", op%9, got, ok, want, wantOK, stream.Size(), len(cursor))
			}
		}
	})
}

func fuzzOTBReadWord(cursor *[]byte, width int) (uint64, bool) {
	if len(*cursor) < width {
		return 0, false
	}
	var word [8]byte
	copy(word[:], (*cursor)[:width])
	*cursor = (*cursor)[width:]
	return binary.LittleEndian.Uint64(word[:]), true
}
