package lua

import (
	"os"
	"strings"
	"time"
)

func getIntField(L *LState, tb *LTable, key string, v int) int {
	ret := L.GetField(tb, key)

	switch lv := ret.(type) {
	case LNumber:
		return int(lv)
	case LString:
		slv := string(lv)
		slv = strings.TrimLeft(slv, " ")
		if strings.HasPrefix(slv, "0") && !strings.HasPrefix(slv, "0x") && !strings.HasPrefix(slv, "0X") {
			// Standard lua interpreter only support decimal and hexadecimal
			slv = strings.TrimLeft(slv, "0")
			if slv == "" {
				return 0
			}
		}
		if num, err := parseNumber(slv); err == nil {
			return int(num)
		}
	}

	if v < 0 {
		L.RaiseError("field '%s' missing in date table", key)
	}
	return v
}

func OpenOs(L *LState) int {
	osmod := L.RegisterModule(OsLibName, osFuncs)
	L.Push(osmod)
	return 1
}

var osFuncs = map[string]LGFunction{
	"clock":     osClock,
	"difftime":  osDiffTime,
	"execute":   osExecute,
	"exit":      osExit,
	"date":      osDate,
	"getenv":    osGetEnv,
	"remove":    osRemove,
	"rename":    osRename,
	"setenv":    osSetEnv,
	"setlocale": osSetLocale,
	"time":      osTime,
	"tmpname":   osTmpname,
}

func osClock(L *LState) int {
	seconds, err := processCPUSeconds()
	if err != nil {
		L.RaiseError("os.clock: %s", err)
		return 0
	}
	L.Push(LNumber(seconds))
	return 1
}

func osDiffTime(L *LState) int {
	t1 := int64(L.CheckNumber(1))
	t2 := int64(L.OptNumber(2, 0))
	L.Push(LNumber(t1) - LNumber(t2))
	return 1
}

func osExecute(L *LState) int {
	var procAttr os.ProcAttr
	procAttr.Files = []*os.File{os.Stdin, os.Stdout, os.Stderr}
	cmd, args := popenArgs(L.CheckString(1))
	args = append([]string{cmd}, args...)
	process, err := os.StartProcess(cmd, args, &procAttr)
	if err != nil {
		L.Push(LNumber(1))
		return 1
	}

	ps, err := process.Wait()
	if err != nil || !ps.Success() {
		L.Push(LNumber(1))
		return 1
	}
	L.Push(LNumber(0))
	return 1
}

func osExit(L *LState) int {
	L.Close()
	os.Exit(L.OptInt(1, 0))
	return 1
}

func osDate(L *LState) int {
	t := time.Now()
	isUTC := false
	cfmt := "%c"
	if L.GetTop() >= 1 {
		cfmt = L.CheckString(1)
		if strings.HasPrefix(cfmt, "!") {
			cfmt = strings.TrimLeft(cfmt, "!")
			isUTC = true
		}
		if L.GetTop() >= 2 {
			t = time.Unix(L.CheckInt64(2), 0)
		}
		if isUTC {
			t = t.UTC()
		}
		if strings.HasPrefix(cfmt, "*t") {
			ret := L.NewTable()
			ret.RawSetString("year", LNumber(t.Year()))
			ret.RawSetString("month", LNumber(t.Month()))
			ret.RawSetString("day", LNumber(t.Day()))
			ret.RawSetString("hour", LNumber(t.Hour()))
			ret.RawSetString("min", LNumber(t.Minute()))
			ret.RawSetString("sec", LNumber(t.Second()))
			ret.RawSetString("wday", LNumber(t.Weekday()+1))
			// TODO yday & dst
			ret.RawSetString("yday", LNumber(0))
			ret.RawSetString("isdst", LFalse)
			L.Push(ret)
			return 1
		}
	}
	L.Push(LString(strftime(t, cfmt)))
	return 1
}

func osGetEnv(L *LState) int {
	v := os.Getenv(L.CheckString(1))
	if len(v) == 0 {
		L.Push(LNil)
	} else {
		L.Push(LString(v))
	}
	return 1
}

func osRemove(L *LState) int {
	err := os.Remove(L.CheckString(1))
	if err != nil {
		L.Push(LNil)
		L.Push(LString(err.Error()))
		return 2
	} else {
		L.Push(LTrue)
		return 1
	}
}

func osRename(L *LState) int {
	err := os.Rename(L.CheckString(1), L.CheckString(2))
	if err != nil {
		L.Push(LNil)
		L.Push(LString(err.Error()))
		return 2
	} else {
		L.Push(LTrue)
		return 1
	}
}

func osSetLocale(L *LState) int {
	// setlocale is not supported
	L.Push(LFalse)
	return 1
}

func osSetEnv(L *LState) int {
	err := os.Setenv(L.CheckString(1), L.CheckString(2))
	if err != nil {
		L.Push(LNil)
		L.Push(LString(err.Error()))
		return 2
	} else {
		L.Push(LTrue)
		return 1
	}
}

func osTime(L *LState) int {
	if L.Get(1) == LNil {
		L.Push(LNumber(time.Now().Unix()))
		return 1
	}

	tbl := L.CheckTable(1)
	sec := getIntField(L, tbl, "sec", 0)
	min := getIntField(L, tbl, "min", 0)
	hour := getIntField(L, tbl, "hour", 12)
	day := getIntField(L, tbl, "day", -1)
	month := time.Month(getIntField(L, tbl, "month", -1))
	year := getIntField(L, tbl, "year", -1)
	t := time.Date(year, month, day, hour, min, sec, 0, time.Local)
	if hint := L.GetField(tbl, "isdst"); hint != LNil {
		offset := osTimeOffset(t, LVAsBool(hint))
		// Apply the offset to the input wall time, which may be in a DST gap.
		wall := time.Date(year, month, day, hour, min, sec, 0, time.UTC)
		t = wall.Add(-time.Duration(offset) * time.Second)
	}
	L.Push(LNumber(t.Unix()))
	return 1
}

func osTimeOffset(t time.Time, isdst bool) int {
	_, offset := t.Zone()
	if t.IsDST() == isdst {
		return offset
	}

	// Search nearby zone intervals for the requested DST state, as mktime does.
	const searchLimit = 8 * 366 * 24 * time.Hour
	before, after := t.ZoneBounds()
	for {
		left := !before.IsZero() && t.Sub(before) <= searchLimit
		right := !after.IsZero() && after.After(t) && after.Sub(t) <= searchLimit
		if !left && !right {
			break
		}

		var probe time.Time
		if left && (!right || t.Sub(before) <= after.Sub(t)) {
			probe = before.Add(-time.Second)
			before, _ = probe.ZoneBounds()
			if before.After(probe) {
				before = time.Time{}
			}
		} else {
			probe = after
			_, after = probe.ZoneBounds()
			if !after.After(probe) {
				after = time.Time{}
			}
		}
		if probe.IsDST() == isdst {
			_, offset := probe.Zone()
			return offset
		}
	}

	// glibc assumes a one-hour adjustment when no nearby zone supplies one.
	if isdst {
		return offset + 3600
	}
	return offset - 3600
}

func osTmpname(L *LState) int {
	file, err := os.CreateTemp("", "")
	if err != nil {
		L.RaiseError("unable to generate a unique filename")
	}
	file.Close()
	os.Remove(file.Name()) // ignore errors
	L.Push(LString(file.Name()))
	return 1
}

//
