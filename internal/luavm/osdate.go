// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"strconv"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

var (
	weekdayNames = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	monthNames   = [...]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
)

func osDate(L *lua.LState) int {
	format, _, _ := strings.Cut(L.OptString(1, "%c"), "\x00")
	t := time.Now()
	if L.GetTop() >= 2 && L.Get(2) != lua.LNil {
		t = time.Unix(int64(L.CheckNumber(2)), 0)
	}
	utc := strings.HasPrefix(format, "!")
	if utc {
		format = format[1:]
		t = t.UTC()
	} else {
		t = t.Local()
	}
	if format == "*t" {
		tbl := L.CreateTable(0, 9)
		set := func(k string, v lua.LValue) { tbl.RawSetString(k, v) }
		set("sec", lua.LNumber(t.Second()))
		set("min", lua.LNumber(t.Minute()))
		set("hour", lua.LNumber(t.Hour()))
		set("day", lua.LNumber(t.Day()))
		set("month", lua.LNumber(int(t.Month())))
		set("year", lua.LNumber(t.Year()))
		set("wday", lua.LNumber(int(t.Weekday())+1))
		set("yday", lua.LNumber(t.YearDay()))
		set("isdst", lua.LBool(!utc && t.IsDST()))
		L.Push(tbl)
		return 1
	}
	L.Push(lua.LString(strftime(format, t, utc)))
	return 1
}

func pad(n, width int, fill byte) string {
	s := strconv.Itoa(n)
	for len(s) < width {
		s = string(fill) + s
	}
	return s
}

// Match glibc strftime in the C locale, including literal unknown specifiers.
func strftime(format string, t time.Time, utc bool) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' || i+1 >= len(format) {
			b.WriteByte(c)
			continue
		}
		i++
		b.WriteString(conv(format[i], t, utc))
	}
	return b.String()
}

func conv(c byte, t time.Time, utc bool) string {
	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	switch c {
	case 'a':
		return weekdayNames[t.Weekday()][:3]
	case 'A':
		return weekdayNames[t.Weekday()]
	case 'b', 'h':
		return monthNames[t.Month()-1][:3]
	case 'B':
		return monthNames[t.Month()-1]
	case 'c':
		return strftime("%a %b %e %H:%M:%S %Y", t, utc)
	case 'C':
		return pad(t.Year()/100, 2, '0')
	case 'd':
		return pad(t.Day(), 2, '0')
	case 'D', 'x':
		return strftime("%m/%d/%y", t, utc)
	case 'e':
		return pad(t.Day(), 2, ' ')
	case 'F':
		return strftime("%Y-%m-%d", t, utc)
	case 'g':
		y, _ := t.ISOWeek()
		return pad(y%100, 2, '0')
	case 'G':
		y, _ := t.ISOWeek()
		return strconv.Itoa(y)
	case 'H':
		return pad(t.Hour(), 2, '0')
	case 'I':
		return pad(hour12, 2, '0')
	case 'j':
		return pad(t.YearDay(), 3, '0')
	case 'm':
		return pad(int(t.Month()), 2, '0')
	case 'M':
		return pad(t.Minute(), 2, '0')
	case 'n':
		return "\n"
	case 'p':
		if t.Hour() < 12 {
			return "AM"
		}
		return "PM"
	case 'r':
		return strftime("%I:%M:%S %p", t, utc)
	case 'R':
		return strftime("%H:%M", t, utc)
	case 's':
		return strconv.FormatInt(t.Unix(), 10)
	case 'S':
		return pad(t.Second(), 2, '0')
	case 't':
		return "\t"
	case 'T', 'X':
		return strftime("%H:%M:%S", t, utc)
	case 'u':
		if t.Weekday() == time.Sunday {
			return "7"
		}
		return strconv.Itoa(int(t.Weekday()))
	case 'U':
		return pad((t.YearDay()+6-int(t.Weekday()))/7, 2, '0')
	case 'V':
		_, w := t.ISOWeek()
		return pad(w, 2, '0')
	case 'w':
		return strconv.Itoa(int(t.Weekday()))
	case 'W':
		return pad((t.YearDay()+6-(int(t.Weekday())+6)%7)/7, 2, '0')
	case 'y':
		return pad(t.Year()%100, 2, '0')
	case 'Y':
		return strconv.Itoa(t.Year())
	case 'z':
		_, off := t.Zone()
		sign := byte('+')
		if off < 0 {
			sign, off = '-', -off
		}
		return string(sign) + pad(off/3600, 2, '0') + pad(off%3600/60, 2, '0')
	case 'Z':
		if utc {
			return "GMT"
		}
		name, _ := t.Zone()
		return name
	case '%':
		return "%"
	}
	return "%" + string(c)
}
