package lua

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type formatSpec struct {
	flags     string
	width     int
	precision int // -1 means omitted.
	verb      byte
}

func strFormat(L *LState) int {
	format := formatString(L, 1)
	var out strings.Builder
	arg := 1
	for i := 0; i < len(format); {
		start := i
		for i < len(format) && format[i] != '%' {
			i++
		}
		out.WriteString(format[start:i])
		if i == len(format) {
			break
		}
		i++
		if i < len(format) && format[i] == '%' {
			out.WriteByte('%')
			i++
			continue
		}
		arg++
		if arg > L.GetTop() {
			formatArgError(L, arg, "no value")
		}
		spec, next := scanFormat(L, format, i)
		i = next
		switch spec.verb {
		case 'q':
			out.WriteString(quoteLuaString(formatString(L, arg)))
		case 's':
			value := formatString(L, arg)
			if spec.precision >= 0 || len(value) < 100 {
				if nul := strings.IndexByte(value, 0); nul >= 0 {
					value = value[:nul]
				}
				if spec.precision >= 0 {
					value = value[:intMin(len(value), spec.precision)]
				}
				value = spec.pad(value)
			}
			out.WriteString(value)
		case 'c':
			// Lua 5.1 takes strlen of the formatted buffer, including for %c.
			value := spec.pad(string([]byte{byte(formatInt(formatNumberArg(L, arg), 32))}))
			if nul := strings.IndexByte(value, 0); nul >= 0 {
				value = value[:nul]
			}
			out.WriteString(value)
		case 'd', 'i', 'o', 'u', 'x', 'X':
			out.WriteString(spec.integer(formatNumberArg(L, arg)))
		case 'e', 'E', 'f', 'g', 'G':
			out.WriteString(spec.float(formatNumberArg(L, arg)))
		default:
			if spec.verb == 0 {
				formatError(L, "invalid option '%%' to 'format'")
			}
			formatError(L, "invalid option '%%%c' to 'format'", spec.verb)
		}
	}
	L.Push(LString(out.String()))
	return 1
}

func scanFormat(L *LState, format string, i int) (formatSpec, int) {
	const flags = "-+ #0"
	start := i
	for i < len(format) && strings.IndexByte(flags, format[i]) >= 0 {
		i++
	}
	if i-start > len(flags) {
		formatError(L, "invalid format (repeated flags)")
	}
	spec := formatSpec{flags: format[start:i], precision: -1}
	spec.width, i = formatDigits(format, i)
	if i < len(format) && format[i] == '.' {
		spec.precision, i = formatDigits(format, i+1)
	}
	if i < len(format) {
		spec.verb = format[i]
		if spec.verb >= '0' && spec.verb <= '9' {
			formatError(L, "invalid format (width or precision too long)")
		}
		i++
	}
	return spec, i
}

func formatDigits(format string, start int) (int, int) {
	value, i := 0, start
	for i < len(format) && i-start < 2 && format[i] >= '0' && format[i] <= '9' {
		value = value*10 + int(format[i]-'0')
		i++
	}
	return value, i
}

func formatError(L *LState, message string, args ...interface{}) {
	level := 0
	if parent := L.currentFrame.Parent; parent != nil && !parent.Fn.IsG {
		level = 1
	}
	L.raiseError(level, message, args...)
}

func formatArgError(L *LState, arg int, detail string) {
	name := "?"
	if parent := L.currentFrame.Parent; parent != nil && !parent.Fn.IsG {
		for _, call := range parent.Fn.Proto.DbgCalls {
			if call.Pc != parent.Pc-1 {
				continue
			}
			if call.Name != "(anonymous)" {
				name = call.Name
			}
			if call.IsMethod {
				arg--
				if arg == 0 {
					formatError(L, "calling '%s' on bad self (%s)", name, detail)
				}
			}
			break
		}
	}
	formatError(L, "bad argument #%d to '%s' (%s)", arg, name, detail)
}

func formatString(L *LState, arg int) string {
	value := L.Get(arg)
	if !LVCanConvToString(value) {
		actual := value.Type().String()
		if arg > L.GetTop() {
			actual = "no value"
		}
		formatArgError(L, arg, "string expected, got "+actual)
	}
	return LVAsString(value)
}

func formatNumberArg(L *LState, arg int) float64 {
	value := L.Get(arg)
	switch n := value.(type) {
	case LNumber:
		return float64(n)
	case LString:
		if n, err := parseNumber(string(n)); err == nil {
			return float64(n)
		}
	}
	formatArgError(L, arg, "number expected, got "+value.Type().String())
	return 0
}

func (s formatSpec) has(flag byte) bool {
	return strings.IndexByte(s.flags, flag) >= 0
}

func (s formatSpec) pad(value string) string {
	size := s.width - len(value)
	if size <= 0 {
		return value
	}
	spaces := strings.Repeat(" ", size)
	if s.has('-') {
		return value + spaces
	}
	return spaces + value
}

func (s formatSpec) sign(negative bool) string {
	switch {
	case negative:
		return "-"
	case s.has('+'):
		return "+"
	case s.has(' '):
		return " "
	default:
		return ""
	}
}

func formatInt(value float64, bits int) int64 {
	limit := float64(uint64(1) << (bits - 1))
	if math.IsNaN(value) || value < -limit || value >= limit {
		// This matches the conversion used by the Lua 5.1 reference build.
		return int64(-1) << (bits - 1)
	}
	return int64(value)
}

func (s formatSpec) integer(value float64) string {
	prefix := ""
	var n uint64
	switch s.verb {
	case 'd', 'i':
		signed := formatInt(value, 64)
		prefix = s.sign(signed < 0)
		n = uint64(signed)
		if signed < 0 {
			n = -n
		}
	default:
		const midpoint = 1 << 63
		if value >= midpoint {
			n = uint64(formatInt(value-midpoint, 64)) + midpoint
		} else {
			n = uint64(formatInt(value, 64))
		}
	}

	base := 10
	switch s.verb {
	case 'o':
		base = 8
	case 'x', 'X':
		base = 16
	}
	digits := strconv.FormatUint(n, base)
	if n == 0 && s.precision == 0 {
		digits = ""
	}
	if s.verb == 'X' {
		digits = strings.ToUpper(digits)
	}
	precision := s.precision
	if s.has('#') {
		switch {
		case base == 8 && (n != 0 || digits == ""):
			precision = intMax(precision, len(digits)+1)
		case n != 0 && s.verb == 'x':
			prefix = "0x"
		case n != 0 && s.verb == 'X':
			prefix = "0X"
		}
	}
	if s.precision < 0 && s.has('0') && !s.has('-') {
		precision = intMax(precision, s.width-len(prefix))
	}
	if zeros := precision - len(digits); zeros > 0 {
		digits = strings.Repeat("0", zeros) + digits
	}
	return s.pad(prefix + digits)
}

func (s formatSpec) float(value float64) string {
	if math.IsInf(value, 0) || math.IsNaN(value) {
		word := formatNumber(math.Abs(value))
		if s.verb == 'E' || s.verb == 'G' {
			word = strings.ToUpper(word)
		}
		return s.pad(s.sign(math.Signbit(value)) + word)
	}
	precision := s.precision
	if precision < 0 {
		precision = 6
	}
	// Width, precision and the conversion have already passed Lua's format scan.
	return fmt.Sprintf("%"+s.flags+"*.*"+string(s.verb), s.width, precision, value)
}
