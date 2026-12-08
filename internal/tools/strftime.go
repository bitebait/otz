// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"math"
	"strconv"
	"time"
)

// DefaultDateFormat formats a log timestamp with day, abbreviated month, year, and time.
const DefaultDateFormat = "%d %b %Y, %H:%M:%S"

const dateBufferSize = 25

// FormatDateEx formats Unix seconds in local time. Zero selects the current time.
func FormatDateEx(t int64, format string, now time.Time) string {
	if t == 0 {
		if now.IsZero() {
			now = time.Now()
		}
		t = now.Unix()
	}
	tm, ok := localtime(t)
	if !ok {
		return "UNIX Time: " + strconv.FormatInt(int64(int32(t)), 10)
	}
	out, _ := strftime(format, dateBufferSize, tm)
	return string(out)
}

type tmValue struct {
	sec, min, hour, mday, mon, year int
	wday, yday                      int
	gmtoff                          int
	zone                            string
	unix                            int64
}

// localtime fails when the year offset does not fit in int32.
func localtime(t int64) (*tmValue, bool) {
	const limit = 1e17
	if t > limit || t < -limit {
		return nil, false
	}
	lt := time.Unix(t, 0).Local()
	year := lt.Year()
	if year-1900 > math.MaxInt32 || year-1900 < math.MinInt32 {
		return nil, false
	}
	name, off := lt.Zone()
	_, mon, day := lt.Date()
	h, m, s := lt.Clock()
	return &tmValue{sec: s, min: m, hour: h, mday: day, mon: int(mon) - 1, year: year - 1900,
		wday: int(lt.Weekday()), yday: lt.YearDay() - 1, gmtoff: off, zone: name, unix: t}, true
}

var (
	wdayAbbr  = [...]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	wdayFull  = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	monthAbbr = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	monthFull = [...]string{"January", "February", "March", "April", "May", "June", "July", "August",
		"September", "October", "November", "December"}
)

const (
	convPlain = "abcdeghjklmnprstuwxyzABCDFGHIMPRSTUVWXYZ%"
	convE     = "cnprstuxyzCPRTXYZ%"
	convO     = "bdeghjklmnprstuwyzBCGHIMPRSTUVWZ%"
)

func conversionValid(modifier, c byte) bool {
	set := convPlain
	switch modifier {
	case 'E':
		set = convE
	case 'O':
		set = convO
	}
	for i := 0; i < len(set); i++ {
		if set[i] == c {
			return true
		}
	}
	return false
}

type sfWriter struct {
	out     []byte
	maxsize int
}

func (w *sfWriter) remaining() int { return w.maxsize - len(w.out) }

func lowerASCII(b []byte) {
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
}

func upperASCII(b []byte) {
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
}

func (w *sfWriter) add(piece []byte, width int, pad byte, lower, upper bool) bool {
	n := len(piece)
	delta := width - n
	incr := n
	if delta > 0 {
		incr += delta
	}
	if incr >= w.remaining() {
		return false
	}
	if delta > 0 {
		fill := byte(' ')
		if pad == '0' {
			fill = '0'
		}
		for i := 0; i < delta; i++ {
			w.out = append(w.out, fill)
		}
	}
	start := len(w.out)
	w.out = append(w.out, piece...)
	switch {
	case lower:
		lowerASCII(w.out[start:])
	case upper:
		upperASCII(w.out[start:])
	}
	return true
}

func (w *sfWriter) fill(c byte, n int) {
	for i := 0; i < n; i++ {
		w.out = append(w.out, c)
	}
}

func (w *sfWriter) number(abs uint64, negative bool, digits int, pad byte, width int) bool {
	b := []byte(strconv.FormatUint(abs, 10))
	if negative {
		b = append([]byte{'-'}, b...)
	}
	if pad != '-' {
		padding := digits - len(b)
		if padding > 0 {
			if pad == '_' {
				if padding >= w.remaining() {
					return false
				}
				w.fill(' ', padding)
				if width > padding {
					width -= padding
				} else {
					width = 0
				}
			} else {
				if digits >= w.remaining() {
					return false
				}
				if negative {
					b = b[1:]
					w.out = append(w.out, '-')
				}
				w.fill('0', padding)
				width = 0
			}
		}
	}
	return w.add(b, width, pad, false, false)
}

func strftime(format string, maxsize int, tp *tmValue) ([]byte, bool) {
	w := &sfWriter{maxsize: maxsize}
	ok := w.format(format, tp)
	return w.out, ok
}

func (w *sfWriter) format(format string, tp *tmValue) bool {
	for i := 0; i < len(format); {
		if format[i] != '%' {
			if !w.add([]byte{format[i]}, -1, 0, false, false) {
				return false
			}
			i++
			continue
		}
		pct := i
		i++
		var pad byte
		upper, changeCase, lower := false, false, false
	flags:
		for i < len(format) {
			switch format[i] {
			case '_', '-', '0':
				pad = format[i]
			case '^':
				upper = true
			case '#':
				changeCase = true
			default:
				break flags
			}
			i++
		}
		width := -1
		if i < len(format) && format[i] >= '0' && format[i] <= '9' {
			width = 0
			for i < len(format) && format[i] >= '0' && format[i] <= '9' {
				d := int(format[i] - '0')
				if width > math.MaxInt32/10 || (width == math.MaxInt32/10 && d > math.MaxInt32%10) {
					width = math.MaxInt32
				} else {
					width = width*10 + d
				}
				i++
			}
		}
		var modifier byte
		if i < len(format) && (format[i] == 'E' || format[i] == 'O') {
			modifier = format[i]
			i++
		}
		if i >= len(format) {
			return w.add([]byte(format[pct:]), width, pad, lower, upper)
		}
		c := format[i]
		i++
		if !conversionValid(modifier, c) {
			if !w.add([]byte(format[pct:i]), width, pad, lower, upper) {
				return false
			}
			continue
		}
		if !w.conversion(c, tp, pad, width, upper, lower, changeCase) {
			return false
		}
	}
	return true
}

func (w *sfWriter) conversion(c byte, tp *tmValue, pad byte, width int, upper, lower, changeCase bool) bool {
	str := func(s string) bool { return w.add([]byte(s), width, pad, lower, upper) }
	digitsOf := func(d int) int {
		if width > d {
			return width
		}
		return d
	}
	num := func(d int, v int) bool {
		if v < 0 {
			return w.number(uint64(-int64(v)), true, digitsOf(d), pad, width)
		}
		return w.number(uint64(v), false, digitsOf(d), pad, width)
	}
	spacepad := func(d int, v int) bool {
		if pad != '-' && pad != '0' {
			pad = '_'
		}
		return num(d, v)
	}
	sub := func(subfmt string) bool {
		inner := &sfWriter{maxsize: math.MaxInt}
		inner.format(subfmt, tp)
		start := len(w.out)
		if !w.add(inner.out, width, pad, false, false) {
			return false
		}
		if upper {
			upperASCII(w.out[start:])
		}
		return true
	}
	year := int(int32(tp.year + 1900)) // Match the original 32-bit C int overflow.
	hour12 := tp.hour
	if hour12 > 12 {
		hour12 -= 12
	} else if hour12 == 0 {
		hour12 = 12
	}

	switch c {
	case '%':
		return w.add([]byte{'%'}, width, pad, lower, upper)
	case 'a':
		if changeCase {
			upper, lower = true, false
		}
		return str(wdayAbbr[tp.wday])
	case 'A':
		if changeCase {
			upper, lower = true, false
		}
		return str(wdayFull[tp.wday])
	case 'b', 'h':
		if changeCase {
			upper, lower = true, false
		}
		return str(monthAbbr[tp.mon])
	case 'B':
		if changeCase {
			upper, lower = true, false
		}
		return str(monthFull[tp.mon])
	case 'c':
		return sub("%a %b %e %H:%M:%S %Y")
	case 'C':
		return num(1, floorDiv(year, 100))
	case 'd':
		return num(2, tp.mday)
	case 'D', 'x':
		return sub("%m/%d/%y")
	case 'e':
		return spacepad(2, tp.mday)
	case 'F':
		return sub("%Y-%m-%d")
	case 'H':
		return num(2, tp.hour)
	case 'I':
		return num(2, hour12)
	case 'j':
		return num(3, tp.yday+1)
	case 'k':
		return spacepad(2, tp.hour)
	case 'l':
		return spacepad(2, hour12)
	case 'm':
		return num(2, tp.mon+1)
	case 'M':
		return num(2, tp.min)
	case 'n':
		return w.add([]byte{'\n'}, width, pad, lower, upper)
	case 'P', 'p':
		if c == 'P' {
			lower = true
		} else if changeCase {
			upper, lower = false, true
		}
		if tp.hour > 11 {
			return str("PM")
		}
		return str("AM")
	case 'r':
		return sub("%I:%M:%S %p")
	case 'R':
		return sub("%H:%M")
	case 's':
		t := tp.unix
		return w.number(uint64(absInt64(t)), t < 0, 1, pad, width)
	case 'S':
		return num(2, tp.sec)
	case 't':
		return w.add([]byte{'\t'}, width, pad, lower, upper)
	case 'T', 'X':
		return sub("%H:%M:%S")
	case 'u':
		return num(1, (tp.wday-1+7)%7+1)
	case 'U':
		return num(2, (tp.yday-tp.wday+7)/7)
	case 'V', 'g', 'G':
		y, days := isoWeek(year, tp.yday, tp.wday)
		switch c {
		case 'g':
			return num(2, ((y%100)+100)%100)
		case 'G':
			return num(1, y)
		}
		return num(2, days/7+1)
	case 'w':
		return num(1, tp.wday)
	case 'W':
		return num(2, (tp.yday-(tp.wday-1+7)%7+7)/7)
	case 'y':
		return num(2, ((tp.year%100)+100)%100)
	case 'Y':
		return num(1, year)
	case 'z':
		return w.zoneOffset(tp, pad, width)
	case 'Z':
		if changeCase {
			upper, lower = false, true
		}
		return str(tp.zone)
	}
	return false
}

func (w *sfWriter) zoneOffset(tp *tmValue, pad byte, width int) bool {
	diff := tp.gmtoff
	sign := byte('+')
	if diff < 0 || (diff == 0 && len(tp.zone) > 0 && tp.zone[0] == '-') {
		sign = '-'
	}
	if diff < 0 {
		diff = -diff
	}
	if !w.add([]byte{sign}, width, pad, false, false) {
		return false
	}
	diff /= 60
	digits := 4
	if width > digits {
		digits = width
	}
	return w.number(uint64((diff/60)*100+diff%60), false, digits, pad, width)
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func isLeap(year int) bool { return year%4 == 0 && (year%100 != 0 || year%400 == 0) }

func isoWeekDays(yday, wday int) int {
	const bigEnoughMultipleOf7 = (366/7 + 2) * 7
	return yday - (yday-wday+4+bigEnoughMultipleOf7)%7 + 4 - 1
}

func isoWeek(year, yday, wday int) (int, int) {
	days := isoWeekDays(yday, wday)
	if days < 0 {
		year = int(int32(year - 1))
		leap := 365
		if isLeap(year) {
			leap = 366
		}
		return year, isoWeekDays(yday+leap, wday)
	}
	leap := 365
	if isLeap(year) {
		leap = 366
	}
	if d := isoWeekDays(yday-leap, wday); d >= 0 {
		return int(int32(year + 1)), d
	}
	return year, days
}
