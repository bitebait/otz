// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"math"
	"strconv"
	"strings"
)

func isCSpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r')
}

func scanInt(s string) int64 {
	i := 0
	for i < len(s) && isCSpace(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	var v uint64
	overflow := false
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := uint64(s[i] - '0')
		if v > (math.MaxUint64-d)/10 {
			overflow = true
			continue
		}
		v = v*10 + d
	}
	if neg {
		if overflow || v > uint64(math.MaxInt64)+1 {
			return math.MinInt64
		}
		return -int64(v)
	}
	if overflow || v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// Atoi saturates at the LP64 strtol range before narrowing to int32.
func Atoi(s string) int32 { return int32(scanInt(s)) }

// Atoll reads the leading signed decimal integer as an int64.
func Atoll(s string) int64 { return scanInt(s) }

// Atof parses the same numeric prefixes as glibc strtod in the C locale.
func Atof(s string) float64 {
	i := 0
	for i < len(s) && isCSpace(s[i]) {
		i++
	}
	start := i
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	if v, ok := atofSpecial(s[i:], neg); ok {
		return v
	}
	if i+1 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') {
		if v, ok := atofHex(s[i+2:], neg); ok {
			return v
		}

	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	end := i
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			end = k
		}
	}
	f, err := strconv.ParseFloat(s[start:end], 64)
	if err != nil && !math.IsInf(f, 0) {
		return 0
	}
	return f
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func atofSpecial(s string, neg bool) (float64, bool) {
	if hasPrefixFold(s, "inf") {
		if neg {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	}
	if !hasPrefixFold(s, "nan") {
		return 0, false
	}
	bits := uint64(0x7FF8000000000000)
	if neg {
		bits |= 1 << 63
	}
	if len(s) > 3 && s[3] == '(' {
		j := 4
		for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] == '_') {
			j++
		}
		if j < len(s) && s[j] == ')' && j > 4 {
			if v, ok := strtoull0(s[4:j]); ok {
				bits |= v & (1<<51 - 1)
			}
		}
	}
	return math.Float64frombits(bits), true
}

func strtoull0(s string) (uint64, bool) {
	base, i := uint64(10), 0
	switch {
	case len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') && hexVal(s[2]) >= 0:
		base, i = 16, 2
	case s[0] == '0':
		base, i = 8, 1
	}
	var v uint64
	over := false
	for ; i < len(s); i++ {
		d := hexVal(s[i])
		if d < 0 || uint64(d) >= base {
			return 0, false
		}
		if v > (math.MaxUint64-uint64(d))/base {
			over = true
		}
		v = v*base + uint64(d)
	}
	if over {
		return math.MaxUint64, true
	}
	return v, true
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// ParseFloat requires an explicit binary exponent for hex floats.
func atofHex(s string, neg bool) (float64, bool) {
	i := 0
	for i < len(s) && hexVal(s[i]) >= 0 {
		i++
	}
	digits := i
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && hexVal(s[i]) >= 0 {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	mant := s[:i]
	exp := "0"
	if i < len(s) && (s[i] == 'p' || s[i] == 'P') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			exp = s[i+1 : k]
		}
	}
	sign := ""
	if neg {
		sign = "-"
	}
	f, err := strconv.ParseFloat(sign+"0x"+mant+"p"+exp, 64)
	if err != nil && !math.IsInf(f, 0) {
		return 0, true
	}
	return f, true
}

// ToLower folds ASCII only, matching the C locale.
func ToLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// AsLowerCaseString applies the server's lowercase mapping to a copy of the string.
func AsLowerCaseString(s string) string { return ToLower(s) }

// UpChar uppercases ASCII and the original Latin-1 byte range.
func UpChar(c byte) byte {
	if (c >= 97 && c <= 122) || c >= 0xE0 {
		return c - 32
	}
	return c
}

// AsUpperCaseString applies the server's uppercase mapping to a copy of the string.
func AsUpperCaseString(s string) string {
	b := []byte(s)
	for i := range b {
		b[i] = UpChar(b[i])
	}
	return string(b)
}

// BooleanString accepts yes, true, and positive numeric values.
func BooleanString(s string) bool {
	s = ToLower(s)
	return s == "yes" || s == "true" || Atoi(s) > 0
}

// ExplodeString splits on the separator and preserves empty fields.
func ExplodeString(s, sep string) []string {
	if sep == "" {
		return []string{s}
	}
	return strings.Split(s, sep)
}

// VectorAtoi parses the leading decimal integer in each of the supplied strings.
func VectorAtoi(in []string) []int32 {
	out := make([]int32, len(in))
	for i, s := range in {
		out[i] = Atoi(s)
	}
	return out
}

// ParseIntegerVec expands semicolon-separated numbers and inclusive hyphenated ranges.
func ParseIntegerVec(s string) []int32 {
	var out []int32
	for _, part := range ExplodeString(s, ";") {
		v := VectorAtoi(ExplodeString(part, "-"))
		if v[0] == 0 && !strings.HasPrefix(part, "0") {
			continue
		}
		out = append(out, v[0])
		if len(v) > 1 {
			for v[0] < v[1] {
				v[0]++
				out = append(out, v[0])
			}
		}
	}
	return out
}

// TrimLeft strips leading bytes present in the supplied set.
func TrimLeft(s, set string) string {
	i := 0
	for i < len(s) && strings.IndexByte(set, s[i]) >= 0 {
		i++
	}
	return s[i:]
}

// TrimRight strips trailing bytes present in the supplied set.
func TrimRight(s, set string) string {
	j := len(s)
	for j > 0 && strings.IndexByte(set, s[j-1]) >= 0 {
		j--
	}
	return s[:j]
}

// TrimString strips ASCII space from both ends of the string.
func TrimString(s string) string { return TrimLeft(TrimRight(s, " "), " ") }

// ReplaceString replaces every occurrence of a nonempty key and reports whether it matched.
func ReplaceString(text, key, value string) (string, bool) {
	if key == "" || !strings.Contains(text, key) {
		return text, false
	}
	return strings.ReplaceAll(text, key, value), true
}

// HasBitSet reports whether flags contains every bit in the requested mask.
func HasBitSet(flag, flags uint32) bool { return flags&flag == flag }
