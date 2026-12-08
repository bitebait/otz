// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"fmt"
	"testing"
)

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
