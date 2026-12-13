// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"encoding/binary"
	"fmt"
	"testing"
)

func TestOutputMessageHeaderLittleEndian(t *testing.T) {
	o := GetOutputMessage()
	defer o.Release()
	o.PutU8(0xAB)
	before := o.start
	size := o.size
	o.addHeader16(0x1234)
	if o.start != before-2 || o.size != size+2 {
		t.Fatalf("start=%d size=%d after 16-bit header", o.start, o.size)
	}
	if binary.LittleEndian.Uint16(o.buf[o.start:]) != 0x1234 {
		t.Fatal("16-bit header was not little-endian")
	}
	o.addHeader32(0x89ABCDEF)
	if o.start != before-6 || o.size != size+6 {
		t.Fatalf("start=%d size=%d after 32-bit header", o.start, o.size)
	}
	if binary.LittleEndian.Uint32(o.buf[o.start:]) != 0x89ABCDEF {
		t.Fatal("32-bit header was not little-endian")
	}
	o.start = 1
	heldStart, heldSize := o.start, o.size
	o.addHeader16(1)
	o.addHeader32(1)
	if o.start != heldStart || o.size != heldSize {
		t.Fatalf("short header start=%d size=%d, want %d and %d", o.start, o.size, heldStart, heldSize)
	}
}

func BenchmarkOutput_XTEAFrame(b *testing.B) {
	for _, size := range []int{32, 1024} {
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			flags := SendFlags{Encrypt: true, Checksum: true, Key: testKey}
			b.SetBytes(int64(size))
			var length int
			for b.Loop() {
				m := GetOutputMessage()
				m.PutPadding(size)
				length = len(m.Finish(flags))
				m.Release()
			}
			encrypted := (size + 2 + 7) &^ 7 // Inner length plus payload, rounded up to an XTEA block.
			if want := HeaderSize + 4 + encrypted; length != want {
				b.Fatalf("frame length = %d, want %d", length, want)
			}
		})
	}
}

func TestWireSizeMatchesFinish(t *testing.T) {
	cases := []struct {
		name          string
		body          int
		raw, enc, sum bool
	}{
		{name: "empty raw", raw: true},
		{name: "raw body", body: 4, raw: true},
		{name: "empty clear"},
		{name: "payload", body: 5},
		{name: "encrypt", body: 5, enc: true},
		{name: "checksum", body: 5, sum: true},
		{name: "both", body: 5, enc: true, sum: true},
		{name: "both aligned", body: 6, enc: true, sum: true},
		{name: "encrypt aligned", body: 6, enc: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := GetOutputMessage()
			for i := 0; i < tc.body; i++ {
				o.PutU8(byte(i + 1))
			}
			flags := SendFlags{Raw: tc.raw, Encrypt: tc.enc, Checksum: tc.sum, Key: testKey}
			before := o.Size()
			buf := append([]byte(nil), o.OutputBuffer()...)
			got := o.WireSize(flags)
			if o.Size() != before || string(o.OutputBuffer()) != string(buf) {
				t.Fatal("WireSize changed the message")
			}
			frame := o.Finish(flags)
			if int(got) != len(frame) {
				t.Fatalf("WireSize=%d Finish=%d", got, len(frame))
			}
			o.Release()
		})
	}
}

func TestWireSizeNearLimit(t *testing.T) {
	o := GetOutputMessage()
	for i := 0; i < MaxSize; i++ {
		o.PutU8(2)
	}
	flags := SendFlags{Encrypt: true, Checksum: true, Key: testKey}
	got := o.WireSize(flags)
	frame := o.Finish(flags)
	if int(got) != len(frame) {
		t.Fatalf("WireSize=%d Finish=%d", got, len(frame))
	}
	o.Release()
}
