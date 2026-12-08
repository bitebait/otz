package main

// Lua functions registered outside luascript.cpp are added by LuaInterface subclasses that override
// registerFunctions(), such as NpcScript in npc.cpp and MoveEventScript in movement.cpp.
// Go binds them as interface extras through Binder.Set("npc"|"movements", name, fn) and luaNpcNames/luaMoveEventNames.
// These extras and the 385 registrations in luascript.cpp make up the full inventory of 399 Lua functions.

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	reRegFuncs   = regexp.MustCompile(`^void (\w+)::registerFunctions\(\)`)
	reExtraReg   = regexp.MustCompile(`^\s*lua_register\(\s*m_luaState\s*,\s*"(\w+)"\s*,\s*(?:(\w+)::)?(\w+)\s*\)`)
	reExtraRegCm = regexp.MustCompile(`^\s*//\s*lua_register\(`)
	reExtraImpl  = regexp.MustCompile(`^int32_t (\w+)::(\w+)\(lua_State\*\s*\w*\)`)
)

// luaInterfaceTable maps classes to Binder.Set interface names. Other classes use lowercase without "Script".
var luaInterfaceTable = map[string]string{"NpcScript": "npc", "MoveEventScript": "movements"}

func luaInterfaceName(class string) string {
	if t, ok := luaInterfaceTable[class]; ok {
		return t
	}
	return strings.ToLower(strings.TrimSuffix(class, "Script"))
}

// buildLuaExtra scans src/*.cpp except luascript.cpp for registerFunctions() on classes other than LuaInterface.
func buildLuaExtra(root string) (*Section, error) {
	use, nfiles, err := scanDatapackUse(root)
	if err != nil {
		return nil, err
	}
	s := &Section{ID: "lua-extra", Title: "Lua functions registered outside luascript.cpp (NpcScript, MoveEventScript)", Owner: "Lua",
		Source: "src/npc.cpp NpcScript::registerFunctions, src/movement.cpp MoveEventScript::registerFunctions",
		Unit:   "function registered by a LuaInterface subclass",
		Header: []string{"Lua function", "Interface", "C++ implementation", "Registration", "Datapack uses (occurrences/files)", "Area", "Status"}}
	useStr := func(k string) string {
		if u := use[k]; u != nil {
			return fmt.Sprintf("%d/%d", u.occ, len(u.files))
		}
		return "0/0"
	}
	var classes, noImpl, commented []string
	for _, rel := range listFiles(root, "src", ".cpp") {
		if rel == "src/luascript.cpp" {
			continue
		}
		f, err := readLines(root, rel)
		if err != nil {
			return nil, err
		}
		impl := map[string]int{}
		for i, l := range f.Lines {
			if m := reExtraImpl.FindStringSubmatch(l); m != nil {
				if _, ok := impl[m[1]+"::"+m[2]]; !ok {
					impl[m[1]+"::"+m[2]] = i + 1
				}
			}
		}
		cur := ""
		for i, l := range f.Lines {
			if m := reRegFuncs.FindStringSubmatch(l); m != nil {
				cur = ""
				if m[1] != "LuaInterface" {
					cur = m[1]
					classes = append(classes, cur+" ("+loc(f.Rel, i+1)+")")
				}
				continue
			}
			if cur == "" {
				continue
			}
			if l == "}" {
				cur = ""
				continue
			}
			if reExtraRegCm.MatchString(l) {
				commented = append(commented, cur+" ("+loc(f.Rel, i+1)+")")
				continue
			}
			if m := reExtraReg.FindStringSubmatch(l); m != nil {
				tbl := luaInterfaceName(cur)
				class, fn := m[2], m[3]
				if class == "" {
					class = cur
				}
				d := "—"
				if n, ok := impl[class+"::"+fn]; ok {
					d = class + "::" + fn + " (" + loc(f.Rel, n) + ")"
				} else {
					noImpl = append(noImpl, m[1])
				}
				s.add(tbl+"."+m[1], m[1], "interface "+tbl+" ("+cur+")", d, loc(f.Rel, i+1), useStr(m[1]), "Lua")
			}
		}
	}
	s.Notes = append(s.Notes,
		fmt.Sprintf("Active registrations outside luascript.cpp: **%d** across %d classes (%s). These count toward the Lua total.", len(s.Rows), len(classes), strings.Join(classes, "; ")),
		fmt.Sprintf("Uses are counted by unqualified name (the script calls `selfSay(…)` as an interface global) across %d .lua/.xml files in data/ and mods/, as in the Lua section. Go registers these functions as Binder extras (`Set(\"npc\"|\"movements\", name, fn)`).", nfiles))
	if len(noImpl) > 0 {
		s.Notes = append(s.Notes, "Registrations without an `int32_t Class::fn(lua_State*)` definition: "+strings.Join(noImpl, ", "))
	}
	if len(commented) > 0 {
		s.Notes = append(s.Notes, "Commented-out entries: "+strings.Join(commented, "; "))
	}
	return s, nil
}
