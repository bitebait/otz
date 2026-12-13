// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import "testing"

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
