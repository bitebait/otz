// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"testing"
	"unicode/utf8"
)

func TestClientLatin1FallbackTable(t *testing.T) {
	for _, tc := range []struct {
		r    rune
		want string
	}{
		{'—', "-"}, {'–', "-"}, {'‒', "-"}, {'―', "-"}, {'−', "-"},
		{'“', "\""}, {'”', "\""}, {'„', "\""},
		{'‘', "'"}, {'’', "'"}, {'‚', "'"},
		{'…', "..."}, {'•', "*"}, {'€', "EUR"}, {'™', "TM"},
		{'Œ', "OE"}, {'œ', "oe"}, {'Ÿ', "Y"},
		{'a', ""}, {'é', ""}, {'ł', ""}, {'界', ""}, {'😀', ""},
	} {
		got, ok := ClientLatin1Fallback(tc.r)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("fallback for %U = %q, %t, want %q", tc.r, got, ok, tc.want)
		}
		if len(got) > utf8.RuneLen(tc.r) {
			t.Errorf("fallback for %U grows the text to %d bytes", tc.r, len(got))
		}
	}
}
