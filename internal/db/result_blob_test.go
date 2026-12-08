// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"bytes"
	"testing"
)

func TestBufferedResultBlobEmptyAndMalformed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  []byte
	}{
		{"null", nil, nil},
		{"empty-blob", []byte{}, []byte{}},
		{"empty-blob-sqlite", []byte(nil), []byte{}},
		{"empty-text", "", []byte{}},
		{"truncated", []byte{6, 3, 0, 'x'}, []byte{6, 3, 0, 'x'}},
		{"non-utf8-text", "\xff\x00\x80", []byte{0xff, 0, 0x80}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkBufferedBlob(t, tc.value, tc.want)
		})
	}
}

func FuzzBufferedResultBlob(f *testing.F) {
	f.Add([]byte{}, false)
	f.Add([]byte{6, 3, 0, 'x'}, false)
	f.Add([]byte{0xff, 0, 0x80}, true)
	f.Fuzz(func(t *testing.T, data []byte, asText bool) {
		if data == nil {
			data = []byte{}
		}
		if asText {
			checkBufferedBlob(t, string(data), data)
			return
		}
		checkBufferedBlob(t, data, data)
	})
}

func checkBufferedBlob(t *testing.T, value any, want []byte) {
	t.Helper()
	r := &bufferedResult{names: []string{"blob"}, rows: [][]any{{value}}}
	got := r.Blob("blob")
	if !bytes.Equal(got, want) || (got == nil) != (want == nil) {
		t.Fatalf("Blob = %#v, want %#v", got, want)
	}
	if len(got) == 0 {
		return
	}
	first := want[0]
	got[0] ^= 0xff
	if again := r.Blob("blob"); len(again) != len(want) || again[0] != first {
		t.Fatal("mutating the returned blob changed the result")
	}
}
