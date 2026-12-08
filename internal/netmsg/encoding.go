// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"unicode/utf8"

	"github.com/bitebait/otz/internal/tools"
)

// EncodeClientText converts valid UTF-8 sequences to ISO-8859-1 when latin1 is true.
// Invalid UTF-8 bytes, including legacy ISO-8859-1 text, are copied verbatim.
// The result is never longer than s, and a NUL byte stays in place.
func EncodeClientText(s string, latin1 bool) string {
	if !latin1 {
		return s
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return encodeClientLatin1(s)
		}
	}
	return s
}

func encodeClientLatin1(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] < 0x80 {
			out = append(out, s[i])
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			out = append(out, s[i])
			i++
		case r <= 0xFF:
			out = append(out, byte(r))
			i += size
		default:
			if fb, ok := tools.ClientLatin1Fallback(r); ok {
				out = append(out, fb...)
			} else {
				out = append(out, '?')
			}
			i += size
		}
	}
	return string(out)
}
