// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var filterHomoglyphs = map[rune]rune{
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a', 'ā': 'a',
	'ç': 'c', 'ć': 'c', 'č': 'c', 'ð': 'd', 'è': 'e', 'é': 'e', 'ê': 'e',
	'ë': 'e', 'ē': 'e', 'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'ı': 'i',
	'ł': 'l', 'ñ': 'n', 'ń': 'n', 'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o',
	'ö': 'o', 'ø': 'o', 'ō': 'o', 'ř': 'r', 'ś': 's', 'š': 's', 'ſ': 's',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u', 'ū': 'u', 'ý': 'y', 'ÿ': 'y',
	'ź': 'z', 'ż': 'z', 'ž': 'z',

	'а': 'a', 'α': 'a', 'в': 'b', 'β': 'b', 'с': 'c', 'ϲ': 'c',
	'е': 'e', 'ε': 'e', 'н': 'h', 'і': 'i', 'ι': 'i', 'ј': 'j',
	'к': 'k', 'κ': 'k', 'ӏ': 'l', 'м': 'm', 'μ': 'm', 'о': 'o', 'ο': 'o',
	'р': 'p', 'ρ': 'p', 'ѕ': 's', 'т': 't', 'τ': 't', 'υ': 'u',
	'ν': 'v', 'х': 'x', 'χ': 'x', 'у': 'y',
}

type filterSeparators uint8

const (
	discardSeparators filterSeparators = iota
	keepDots
	keepSentenceBreaks
	keepWordBreaks
)

// NormalizeForFilter folds common visual variants before matching text.
func NormalizeForFilter(text string) string {
	return normalizeForFilter(text, discardSeparators)
}

func normalizeForFilter(text string, separators filterSeparators) string {
	var folded strings.Builder
	folded.Grow(len(text))
	for len(text) > 0 {
		r, size := decodeFilterRune(text)
		text = text[size:]
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		}
		dot := r == '.' || r == '。' || r == '｡'
		switch {
		case dot && (separators == keepDots || separators == keepSentenceBreaks):
			folded.WriteByte('.')
			if separators == keepSentenceBreaks && sentenceBreakAfterDot(text) {
				folded.WriteByte(' ')
			}
			continue
		case unicode.IsSpace(r) || unicode.IsPunct(r):
			if separators == keepWordBreaks {
				folded.WriteByte(' ')
			}
			continue
		case unicode.In(r, unicode.Cf, unicode.Mn):
			continue
		}
		r = unicode.ToLower(r)
		if ascii, ok := filterHomoglyphs[r]; ok {
			r = ascii
		}
		folded.WriteRune(r)
	}
	return folded.String()
}

func decodeFilterRune(text string) (rune, int) {
	r, size := utf8.DecodeRuneInString(text)
	if r == utf8.RuneError && size == 1 {
		// Client messages can contain Latin-1 bytes.
		return rune(text[0]), 1
	}
	return r, size
}

// An isolated letter after the space can be part of an obfuscated domain.
func sentenceBreakAfterDot(text string) bool {
	spaced, seenLetter := false, false
	for len(text) > 0 {
		r, size := decodeFilterRune(text)
		text = text[size:]
		switch {
		case unicode.In(r, unicode.Cf, unicode.Mn):
			continue
		case unicode.IsSpace(r):
			if seenLetter {
				return false
			}
			spaced = true
		case unicode.IsPunct(r):
			if seenLetter {
				return false
			}
		case !spaced:
			return false
		default:
			if seenLetter || !unicode.IsLetter(r) {
				return true
			}
			seenLetter = true
		}
	}
	return spaced && !seenLetter
}

// MatchesAdvertising checks for literal blocked terms and optionally retries with normalized text.
func MatchesAdvertising(msg string, list []string, normalize bool) bool {
	if len(list) == 0 {
		return false
	}
	literal := lowerAdvertisingText(msg)
	for _, term := range list {
		if term = strings.TrimSpace(lowerAdvertisingText(term)); term != "" && strings.Contains(literal, term) {
			return true
		}
	}
	if !normalize {
		return false
	}

	folded := normalizeForFilter(msg, keepSentenceBreaks)
	compact := strings.ReplaceAll(folded, ".", "")
	var words []string
	for _, term := range list {
		term = normalizeForFilter(term, keepDots)
		stripped := strings.ReplaceAll(term, ".", "")
		if stripped == "" {
			continue
		}
		switch strings.IndexByte(term, '.') {
		case 0:
			// Domain suffixes need the dot to avoid matching ordinary words.
			if strings.Contains(folded, term) {
				return true
			}
		case -1:
			if words == nil {
				words = strings.Fields(normalizeForFilter(msg, keepWordBreaks))
			}
			if matchesAdvertisingWords(words, term) {
				return true
			}
		default:
			if strings.Contains(compact, stripped) {
				return true
			}
		}
	}
	return false
}

// Allow substrings within one word. Across words, every fragment must match in full.
func matchesAdvertisingWords(words []string, term string) bool {
	for i, word := range words {
		if strings.Contains(word, term) {
			return true
		}
		rest := term
		for _, fragment := range words[i:] {
			var ok bool
			rest, ok = strings.CutPrefix(rest, fragment)
			if !ok {
				break
			}
			if rest == "" {
				return true
			}
		}
	}
	return false
}

func lowerAdvertisingText(text string) string {
	if utf8.ValidString(text) {
		return strings.ToLower(text)
	}
	var lower strings.Builder
	lower.Grow(len(text))
	for i := range len(text) {
		lower.WriteRune(unicode.ToLower(rune(text[i])))
	}
	return lower.String()
}
