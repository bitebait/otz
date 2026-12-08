// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"testing"
	"unicode/utf8"
)

func TestNormalizeForFilter(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{"compatibility case and punctuation", " Ｓυρρｏrt... Team！ ", "supportteam"},
		{"mixed script domain", "Еxаmple．\u200bСΟΜ", "examplecom"},
		{"canonical composition", "CAFE\u0301", "cafe"},
		{"client encoding", "CAF\xC9", "cafe"},
		{"client encoding with Cyrillic", "сaf\xE9", "cafe"},
		{"empty normalized result", " - .\u200b ", ""},
		{"preserve unrelated script", "日本語です", "日本語です"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeForFilter(tc.input); got != tc.want {
				t.Fatalf("NormalizeForFilter(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestMatchesAdvertising(t *testing.T) {
	for _, tc := range []struct {
		name, msg, term string
		plain, folded   bool
	}{
		{"literal", "Visit WWW.X.COM now", " www.x.com ", true, true},
		{"interleaved spaces", "Visit w w w . x . c o m now", "www.x.com", false, true},
		{"interleaved punctuation", "Visit w-w-w / x : c-o-m now", "www.x.com", false, true},
		{"lookalikes", "Visit ｗｗｗ．х．соｍ now", "www.x.com", false, true},
		{"normalize list entries", "Visit www.x.com now", "ｗ wｗ．х．соｍ", false, true},
		{"Latin-1", "Visit CAF\xC9.example now", "café.example", true, true},
		{"Latin-1 and mixed script", "Visit CAF\xE9．е x a m p l e now", "cafe.example", false, true},
		{"domain suffix", "Visit X.COM now", ".com", true, true},
		{"folded domain suffix", "Visit х．с о м now", ".com", false, true},
		{"spaced domain suffix", "Visit w w w . x . c o m now", ".com", false, true},
		{"welcome", "Welcome", ".com", false, false},
		{"come", "come on", ".com", false, false},
		{"internet", "the internet", ".net", false, false},
		{"brother", "my brother", ".br", false, false},
		{"organize", "organize", ".org", false, false},
		{"ordinary speech", "Welcome to the community", "www.x.com", false, false},
		{"neighbor with Ipiranga", "to no Ipiranga", "no-ip", false, false},
		{"neighbor with iPhone", "comprei no iPhone", "no-ip", false, false},
		{"neighbor with obi", "obi zone", "biz", false, false},
		{"neighbor with Rubi", "Rubi Zone", "biz", false, false},
		{"punctuated neighbors", "Rubi-zone", "biz", false, false},
		{"literal word", "we use no-ip here", "no-ip", true, true},
		{"domain component", "www.mybaiak.com", "baiak", true, true},
		{"compound with digits", "servegame860", "servegame", true, true},
		{"compound with punctuation", "playno-ip", "no-ip", true, true},
		{"compound with accents", "superpromoção", "promoção", true, true},
		{"compound with homoglyph", "myѕervegame", "servegame", false, true},
		{"split word", "visit n o - i p today", "no-ip", false, true},
		{"homoglyph word", "visit nо—іp today", "no-ip", false, true},
		{"legacy term", "try servegame today", "servegame", true, true},
		{"short legacy term", "try biz today", "biz", true, true},
		{"suffix with spaced letters", "x . c o m", ".com", false, true},
		{"spaced Brazilian suffix", "s i t e . b r", ".br", false, true},
		{"literal with a suffix", "site.com", ".com", true, true},
		{"literal br suffix", "myserver.br", ".br", true, true},
		{"sentence before Brincadeira", "Oi. Brincadeira", ".br", false, false},
		{"sentence before Bruno", "Valeu. Bruno vem", ".br", false, false},
		{"sentence before Come", "Ok. Come here", ".com", false, false},
		{"sentence before Network", "Done. Network lag", ".net", false, false},
		{"sentence with fullwidth dot and Latin-1 space", "Ok．\xA0Come here", ".com", false, false},
		{"full domain across sentence break", "Site. Come here", "site.com", false, false},
		{"empty normalized literal", "Welcome to the community", " . - ", false, false},
		{"empty literal", "Welcome to the community", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := []string{"other.example", tc.term}
			if got := MatchesAdvertising(tc.msg, list, false); got != tc.plain {
				t.Errorf("literal match = %t, want %t", got, tc.plain)
			}
			if got := MatchesAdvertising(tc.msg, list, true); got != tc.folded {
				t.Errorf("normalized match = %t, want %t", got, tc.folded)
			}
		})
	}
	if MatchesAdvertising("www.x.com", nil, true) {
		t.Fatal("empty list matched a message")
	}
}

func FuzzAdvertisingText(f *testing.F) {
	for _, text := range []string{"EXAMPLE.org", "café", "caf\xe9", "buy gold!", "a. z", "\xff"} {
		f.Add(text, "example.org")
	}
	lowerASCII := func(r byte) byte {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}
	f.Fuzz(func(t *testing.T, text, term string) {
		if len(text) > 512 || len(term) > 128 {
			t.Skip()
		}
		lower := []byte(text)
		for i := range lower {
			lower[i] = lowerASCII(lower[i])
		}
		normalized := NormalizeForFilter(text)
		if !utf8.ValidString(normalized) || normalized != NormalizeForFilter(string(lower)) {
			t.Fatalf("normalization differs after ASCII case folding: %q", normalized)
		}
		list := []string{term}
		for _, normalize := range []bool{false, true} {
			if MatchesAdvertising(text, list, normalize) != MatchesAdvertising(string(lower), list, normalize) {
				t.Fatalf("match differs after ASCII case folding: %q / %q", text, term)
			}
		}
		if NormalizeForFilter("CAFÉ") != NormalizeForFilter("CAF\xc9") ||
			!MatchesAdvertising("Visit CAF\xe9.example now", []string{"café.example"}, true) ||
			MatchesAdvertising("Site. Come here", []string{"site.com"}, true) ||
			MatchesAdvertising("you belong", []string{".ong"}, true) {
			t.Fatal("accent or domain boundaries changed")
		}
	})
}
