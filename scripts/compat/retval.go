package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	reRet     = regexp.MustCompile(`^\s*(RET_\w+)\s*=\s*(\d+)\s*,?`)
	reRetCase = regexp.MustCompile(`^\s*case\s+(RET_\w+)\s*:`)
	reLuaRet  = regexp.MustCompile(`^(RETURNVALUE_\w+)\s*=\s*(\d+)`)
	reQuoted  = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
)

func buildReturnValue(root string) (*Section, error) {
	s := &Section{ID: "returnvalue", Title: "ReturnValue (thing.h) and player messages", Owner: "World",
		Source: "src/thing.h enum ReturnValue; src/player.cpp Player::sendCancelMessage; data/lib/000-constant.lua",
		Unit:   "enum value", Header: []string{"Name", "Value", "Definition", "Message (sendCancel)", "Message source", "Uses in src/", "Lua constant", "Area", "Status"}}
	th, err := readLines(root, "src/thing.h")
	if err != nil {
		return nil, err
	}
	type rv struct {
		name  string
		val   int
		line  int
		msg   string
		mline int
	}
	var vals []*rv
	idx := map[string]*rv{}
	inEnum := false
	for i, l := range th.Lines {
		if strings.HasPrefix(l, "enum ReturnValue") {
			inEnum = true
			continue
		}
		if inEnum {
			if strings.HasPrefix(l, "}") {
				break
			}
			if m := reRet.FindStringSubmatch(l); m != nil {
				v, _ := strconv.Atoi(m[2])
				r := &rv{name: m[1], val: v, line: i + 1}
				vals = append(vals, r)
				idx[m[1]] = r
			}
		}
	}
	if len(vals) == 0 {
		return nil, fmt.Errorf("enum ReturnValue not found in thing.h")
	}
	pl, err := readLines(root, "src/player.cpp")
	if err != nil {
		return nil, err
	}
	start := -1
	for i, l := range pl.Lines {
		if strings.HasPrefix(l, "void Player::sendCancelMessage(ReturnValue") {
			start = i
			break
		}
	}
	defaultMsg := ""
	if start >= 0 {
		var pend []*rv
		for i := start; i < len(pl.Lines); i++ {
			l := pl.Lines[i]
			if i > start && strings.HasPrefix(l, "}") {
				break
			}
			if m := reRetCase.FindStringSubmatch(l); m != nil {
				if r := idx[m[1]]; r != nil {
					pend = append(pend, r)
				}
				continue
			}
			if strings.Contains(l, "sendCancel(") && len(pend) > 0 {
				q := reQuoted.FindStringSubmatch(l)
				msg := "(dynamic)"
				if q != nil {
					msg = q[1]
				}
				if strings.Contains(l, "default") {
					msg = "(default) " + msg
				}
				for _, r := range pend {
					r.msg, r.mline = msg, i+1
					if r.name == "RET_NOTPOSSIBLE" {
						defaultMsg = msg
					}
				}
				pend = nil
				continue
			}
			if strings.Contains(l, "break;") {
				pend = nil
			}
		}
	}
	// uses in src/
	use := map[string]int{}
	for _, rel := range listFiles(root, "src", ".cpp", ".h") {
		if rel == "src/thing.h" {
			continue
		}
		f, err := readLines(root, rel)
		if err != nil {
			return nil, err
		}
		for _, l := range f.Lines {
			if !strings.Contains(l, "RET_") || isCommentLine(l) {
				continue
			}
			for _, m := range regexp.MustCompile(`\bRET_\w+`).FindAllString(l, -1) {
				use[m]++
			}
		}
	}
	luaConst := map[int]string{}
	if cf, err := readLines(root, "data/lib/000-constant.lua"); err == nil {
		for _, l := range cf.Lines {
			if m := reLuaRet.FindStringSubmatch(l); m != nil {
				v, _ := strconv.Atoi(m[2])
				if _, ok := luaConst[v]; !ok {
					luaConst[v] = m[1]
				}
			}
		}
	}
	noMsg := 0
	for _, r := range vals {
		msg, ml := r.msg, "—"
		if msg == "" {
			msg = "—"
			noMsg++
		} else {
			ml = loc("src/player.cpp", r.mline)
		}
		lc := luaConst[r.val]
		if lc == "" {
			lc = "—"
		}
		s.add(r.name, r.name, strconv.Itoa(r.val), loc("src/thing.h", r.line), msg, ml, strconv.Itoa(use[r.name]), lc, "World")
	}
	s.Notes = append(s.Notes, fmt.Sprintf("%d values. %d have no dedicated message in sendCancelMessage and use `default` (%q) or are handled elsewhere.", len(vals), noMsg, defaultMsg))
	return s, nil
}
