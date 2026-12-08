// SPDX-License-Identifier: GPL-3.0-or-later

package tools

// UTF8ToLatin1 matches libxml2. The XML caller falls back to the original UTF-8 on failure.
func UTF8ToLatin1(in string) (string, bool) {
	if in == "" {
		return "", false
	}
	out := make([]byte, 0, len(in))
	i := 0
	for i < len(in) {
		d := uint32(in[i])
		i++
		var c uint32
		var trailing int
		switch {
		case d < 0x80:
			c, trailing = d, 0
		case d < 0xC0:
			return "", false
		case d < 0xE0:
			c, trailing = d&0x1F, 1
		case d < 0xF0:
			c, trailing = d&0x0F, 2
		case d < 0xF8:
			c, trailing = d&0x07, 3
		default:
			return "", false
		}
		if len(in)-i < trailing { // libxml2 keeps the converted prefix of a truncated sequence.
			break
		}
		for ; trailing > 0; trailing-- {
			d = uint32(in[i])
			i++
			if d&0xC0 != 0x80 {
				return "", false
			}
			c = c<<6 | d&0x3F
		}
		if c > 0xFF {
			return "", false
		}
		out = append(out, byte(c))
	}
	// The original C string ends at the first NUL.
	for j, b := range out {
		if b == 0 {
			out = out[:j]
			break
		}
	}
	return string(out), true
}
