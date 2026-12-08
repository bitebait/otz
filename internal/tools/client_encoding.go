// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import "strings"

// ClientLatin1Fallback maps common non-Latin-1 punctuation and French ligatures to ASCII.
func ClientLatin1Fallback(r rune) (string, bool) {
	switch r {
	case '—', '–', '‒', '―', '−':
		return "-", true
	case '“', '”', '„':
		return "\"", true
	case '‘', '’', '‚':
		return "'", true
	case '…':
		return "...", true
	case '•':
		return "*", true
	case '€':
		return "EUR", true
	case '™':
		return "TM", true
	case 'Œ':
		return "OE", true
	case 'œ':
		return "oe", true
	case 'Ÿ':
		return "Y", true
	default:
		return "", false
	}
}

// XMLSingleByteDecoder returns the XML loader's byte mapping for a legacy charset.
// It returns nil when the label does not denote a supported single-byte charset.
func XMLSingleByteDecoder(label string) func(byte) rune {
	switch strings.ToLower(label) {
	case "ascii", "us-ascii", "iso-8859-1", "latin1", "latin-1", "iso8859-1":
		return func(b byte) rune { return rune(b) }
	case "windows-1252", "cp1252":
		return func(b byte) rune {
			if b >= 0x80 && b <= 0x9F {
				return xmlCP1252[b-0x80]
			}
			return rune(b)
		}
	case "iso-8859-15":
		return func(b byte) rune {
			if r := xmlLatin9[b]; r != 0 {
				return r
			}
			return rune(b)
		}
	default:
		return nil
	}
}
