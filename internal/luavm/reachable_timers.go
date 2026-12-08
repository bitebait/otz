// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import lua "github.com/yuin/gopher-lua"

func reachableTimers(interfaces []*Interface, normalSeen map[lua.LValue]struct{}, visit func(lua.LValue, func(ReachableFunction), bool) bool) map[*TimerEvent]struct{} {
	// Walk shared timer graphs once, then follow edges back from selected values.
	var pending []lua.LValue
	parents := make(map[lua.LValue][]lua.LValue)
	timerRoots := make(map[lua.LValue][]*TimerEvent)
	add := func(value, source lua.LValue) {
		if !reachableType(value) {
			return
		}
		if _, normal := normalSeen[value]; normal {
			return
		}
		if source != nil {
			parents[value] = append(parents[value], source)
		} else if _, ok := parents[value]; !ok {
			parents[value] = nil
		}
		pending = append(pending, value)
	}
	addTimerRoot := func(timer *TimerEvent, value lua.LValue) {
		before := len(pending)
		add(value, nil)
		if len(pending) != before {
			timerRoots[value] = append(timerRoots[value], timer)
		}
	}
	for _, in := range interfaces {
		for _, timer := range in.Timers {
			if timer.Function != nil {
				addTimerRoot(timer, timer.Function)
			}
			for _, p := range timer.Params {
				addTimerRoot(timer, p)
			}
		}
	}
	timerSeen := make(map[lua.LValue]struct{})
	var selected []lua.LValue
	for len(pending) != 0 {
		last := len(pending) - 1
		value := pending[last]
		pending[last] = nil
		pending = pending[:last]
		if _, seen := timerSeen[value]; seen {
			continue
		}
		timerSeen[value] = struct{}{}
		switch value.(type) {
		case lua.LNumber, lua.LString, lua.LBool:
			if visit(value, func(ref ReachableFunction) {
				if fn := ref.Get(); fn != nil {
					add(fn, value)
				}
			}, true) {
				selected = append(selected, value)
			}
		default:
			visitLuaReferences(value, func(ref luaReference) { add(ref.value, value) })
		}
	}
	if len(selected) == 0 {
		return nil
	}
	keepers := make(map[*TimerEvent]struct{})
	for len(selected) != 0 {
		last := len(selected) - 1
		value := selected[last]
		selected = selected[:last]
		sources, ok := parents[value]
		if !ok {
			continue
		}
		delete(parents, value)
		selected = append(selected, sources...)
		for _, timer := range timerRoots[value] {
			keepers[timer] = struct{}{}
		}
	}
	return keepers
}
