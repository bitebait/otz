package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	reLuaReg    = regexp.MustCompile(`^\s*lua_register\(\s*m_luaState\s*,\s*"(\w+)"\s*,\s*(?:LuaInterface::)?(\w+)\s*\)`)
	reLuaRegCom = regexp.MustCompile(`^\s*//\s*lua_register\(\s*m_luaState\s*,\s*"(\w+)"`)
	reTblReg    = regexp.MustCompile(`luaL_register\(\s*m_luaState\s*,\s*"(\w+)"\s*,\s*(?:LuaInterface::)?(\w+)\s*\)`)
	reTblDef    = regexp.MustCompile(`^const luaL_Reg LuaInterface::(\w+)\[\]`)
	reTblEnt    = regexp.MustCompile(`^\s*\{\s*"(\w+)"\s*,\s*(?:LuaInterface::)?(\w+)\s*\}`)
	reTblEntCom = regexp.MustCompile(`^\s*//\s*\{\s*"(\w+)"`)
	reImpl      = regexp.MustCompile(`^int32_t LuaInterface::(\w+)\(lua_State\*\s*\w*\)`)
	reLuaTok    = regexp.MustCompile(`[A-Za-z_]\w*`)
	reLuaTblUse = regexp.MustCompile(`\b(os|db|result|bit|std)\.(\w+)`)
	reLibFunc   = regexp.MustCompile(`^function\s+([\w.:]+)\s*\(`)
	reLibAssign = regexp.MustCompile(`^([A-Za-z_]\w*)\s*=\s*function\s*\(`)
	reConst     = regexp.MustCompile(`^([A-Za-z_]\w*)\s*=\s*(.+?)\s*$`)
)

type luaUse struct {
	occ   int
	files map[string]bool
}

// scanDatapackUse counts identifier uses in .lua and .xml files under data/ and mods/.
func scanDatapackUse(root string) (map[string]*luaUse, int, error) {
	// Cache by root so lua and lua-extra can share the read-only counts.
	if m, ok := useMemo[root]; ok {
		return m.use, m.n, nil
	}
	use, n, err := scanDatapackUseRaw(root)
	if err == nil {
		useMemo[root] = useMemoEntry{use, n}
	}
	return use, n, err
}

type useMemoEntry struct {
	use map[string]*luaUse
	n   int
}

var useMemo = map[string]useMemoEntry{}

func scanDatapackUseRaw(root string) (map[string]*luaUse, int, error) {
	use := map[string]*luaUse{}
	var files []string
	files = append(files, listFiles(root, "data", ".lua", ".xml")...)
	files = append(files, listFiles(root, "mods", ".lua", ".xml")...)
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return nil, 0, err
		}
		txt := string(b)
		bump := func(k string) {
			u := use[k]
			if u == nil {
				u = &luaUse{files: map[string]bool{}}
				use[k] = u
			}
			u.occ++
			u.files[rel] = true
		}
		for _, t := range reLuaTok.FindAllString(txt, -1) {
			bump(t)
		}
		for _, m := range reLuaTblUse.FindAllStringSubmatch(txt, -1) {
			bump(m[1] + "." + m[2])
		}
	}
	return use, len(files), nil
}

func buildLua(root string) (*Section, *Section, *Section, error) {
	f, err := readLines(root, "src/luascript.cpp")
	if err != nil {
		return nil, nil, nil, err
	}
	use, nfiles, err := scanDatapackUse(root)
	if err != nil {
		return nil, nil, nil, err
	}
	impl := map[string]int{}
	for i, l := range f.Lines {
		if m := reImpl.FindStringSubmatch(l); m != nil {
			if _, ok := impl[m[1]]; !ok {
				impl[m[1]] = i + 1
			}
		}
	}
	s := &Section{ID: "lua", Title: "Registered Lua functions (luascript.cpp)", Owner: "Lua",
		Source: "src/luascript.cpp LuaInterface::registerFunctions + luaL_Reg",
		Unit:   "registered function", Header: []string{"Lua function", "Type", "C++ implementation", "Registration", "Datapack usage (occurrences/files)", "Area", "Status"}}
	useStr := func(k string) string {
		if u := use[k]; u != nil {
			return fmt.Sprintf("%d/%d", u.occ, len(u.files))
		}
		return "0/0"
	}
	seen := map[string]int{}
	var dups, noImpl, commented []string
	nGlobal, nTable := 0, 0
	tblName := map[string]string{} // luaL_Reg name → Lua table
	for _, l := range f.Lines {
		if isCommentLine(l) {
			continue
		}
		if m := reTblReg.FindStringSubmatch(l); m != nil {
			tblName[m[2]] = m[1]
		}
	}
	curTbl := ""
	for i, l := range f.Lines {
		if m := reTblDef.FindStringSubmatch(l); m != nil {
			curTbl = m[1]
			continue
		}
		if curTbl != "" {
			if strings.HasPrefix(strings.TrimSpace(l), "{NULL") || l == "};" {
				curTbl = ""
				continue
			}
			if m := reTblEntCom.FindStringSubmatch(l); m != nil {
				commented = append(commented, tblName[curTbl]+"."+m[1]+" ("+loc(f.Rel, i+1)+")")
				continue
			}
			if m := reTblEnt.FindStringSubmatch(l); m != nil {
				t := tblName[curTbl]
				if t == "" {
					t = curTbl
				}
				name := t + "." + m[1]
				d := "—"
				if n, ok := impl[m[2]]; ok {
					d = m[2] + " (" + loc(f.Rel, n) + ")"
				} else {
					noImpl = append(noImpl, name)
				}
				seen[name]++
				nTable++
				s.add(name, name, "table "+t, d, loc(f.Rel, i+1), useStr(name), "Lua")
			}
			continue
		}
		if m := reLuaRegCom.FindStringSubmatch(l); m != nil {
			commented = append(commented, m[1]+" ("+loc(f.Rel, i+1)+")")
			continue
		}
		if m := reLuaReg.FindStringSubmatch(l); m != nil {
			d := "—"
			if n, ok := impl[m[2]]; ok {
				d = m[2] + " (" + loc(f.Rel, n) + ")"
			} else {
				noImpl = append(noImpl, m[1])
			}
			seen[m[1]]++
			nGlobal++
			s.add(m[1], m[1], "global", d, loc(f.Rel, i+1), useStr(m[1]), "Lua")
		}
	}
	for _, k := range sortedKeys(seen) {
		if seen[k] > 1 {
			dups = append(dups, k)
		}
	}
	s.Notes = append(s.Notes,
		fmt.Sprintf("Active registrations: %d globals (`lua_register`) + %d table functions (os/db/result/bit/std) = **%d** in luascript.cpp.", nGlobal, nTable, nGlobal+nTable),
		fmt.Sprintf("Commented-out entries in the original (unregistered): %d. Usage across %d .lua or .xml files under data/ and mods/.", len(commented), nfiles),
		"`getHouseInfo().doors`: a movable door is registered each time it enters a house tile, retains its first association, and appears at its current position. A door replacing the ground is registered after it receives its new parent. Registration uses the instance class, including when the OTB group takes precedence over the XML type. Per-instance access lists and save behavior are checked separately (`src/house.cpp:57–95,635–643`, `src/housetile.cpp:34–64`, `src/tile.cpp:896–921`, `src/luascript.cpp:5462–5470` ↔ `internal/world/house.go:136–149,192–198,315–323`, `internal/world/game_items.go:21–38`, `internal/world/item_mutations.go:101–112`, `internal/script/luaitems.go:597–604`, `internal/world.Test.*HouseDoorMovesBetweenTilesAndHouses`, `internal/world.Test.*HouseGroundDoorReplacement`, `internal/world.Test.*HouseDoorGuardUsesFactoryClass`).",
		"`getThing` after a trade: after both capacity checks pass, the preliminary check calls the equivalent of `onRemoved` and removes the global UID. The transferred sword retains attribute 65000, but a fresh Lua environment resolves both UID and item to 0. A capacity rejection preserves registration. Gameplay tests and the 8.60 session verified the behavior (`src/game.cpp:1701–1730,3102–3117`, `src/item.cpp:226–237`, `src/luascript.cpp:430–438` ↔ `internal/world/trade.go:186–199,259–269`, `internal/world/game_items.go:418–442`, `internal/script/scriptenv.go:292–318`, `internal/boot.Test.*TradeUniqueID860`).",
		"`doRemoveItem` and the preliminary trade check: after the removal checks, `canRemove` rejects a Depot or a bed without a house association with `RET_NOTPOSSIBLE` before mutation or `onRemoved`. A count of −1 removes everything. Gameplay tests verified the guard and the `doCleanMap` behavior in D53 (`src/game.cpp:1701–1730,3102–3114`, `src/item.h:281`, `src/depot.h:62`, `src/beds.h:37`, `src/luascript.cpp:3234–3258` ↔ `internal/script/luaitems.go:145–159`, `internal/world/game_items.go:378–416`, `internal/world/trade.go:259–269`, `internal/world/item.go:490–498`, `Test.*InternalRemoveItemCanRemove`).")
	if len(dups) > 0 {
		s.Notes = append(s.Notes, "Names registered more than once (last registration wins): "+strings.Join(dups, ", "))
	}
	if len(noImpl) > 0 {
		s.Notes = append(s.Notes, "Registrations without a matching `int32_t LuaInterface::fn(lua_State*)` definition: "+strings.Join(noImpl, ", "))
	}
	if len(commented) > 0 {
		s.Notes = append(s.Notes, "Commented-out entries: "+strings.Join(commented, "; "))
	}

	// Functions and constants defined in data/lib.
	lib := &Section{ID: "lua-lib", Title: "Lua functions defined in data/lib (datapack)", Owner: "Lua",
		Source: "data/lib/*.lua", Unit: "shared library function",
		Header: []string{"Function", "Source", "Area", "Status"}}
	lib.Notes = append(lib.Notes,
		"After registering the bindings, both servers load the .lua files directly under data/lib in filename order and execute each chunk. `TestLibLoaded` checks source file and line for all 130 functions in the scripting VM. C++ `src/luascript.cpp:701–753,853–864` ↔ Go `internal/script/deps.go:115–132` and `internal/luavm/interface.go:118–141,196–246,268–287`.",
		"Promotion requires evidence of loading and bytecode reads of globals. A function stays pending if it reaches a native r3777 binding whose status is not implemented, whether directly or through an alias or wrapper. The generator checks the evidence against the Lua files.",
		"`table.serialize` uses `string.format(\"%q\", x)` for strings in the original datapack (`data/lib/012-table.lua:71–80,93–94`). The port reproduces PUC Lua 5.1.5 string output for `%q`, including nested keys and values. Source review verified the implementation. `internal/luavm.Test.*TableSerializeLua51` and `internal/luavm.Test.*FormatQuoteMatchesLua51` passed in standard and `tfsassert` builds (`third_party/gopher-lua/stringlib.go:136–172`). The Lua section records other VM deviations.")
	cons := &Section{ID: "lua-const", Title: "Lua constants by prefix (data/lib/000-constant.lua)", Owner: "Lua",
		Source: "data/lib/000-constant.lua", Unit: "constant group (heuristic: first 2 tokens when there are at least 3)",
		Header: []string{"Prefix", "Constants", "First occurrence", "Area", "Status"}}
	type grp struct {
		n     int
		first string
	}
	groups := map[string]*grp{}
	for _, rel := range listFiles(root, "data/lib", ".lua") {
		lf, err := readLines(root, rel)
		if err != nil {
			return nil, nil, nil, err
		}
		for i, l := range lf.Lines {
			if m := reLibFunc.FindStringSubmatch(l); m != nil {
				lib.add(m[1], m[1], loc(rel, i+1), "Lua")
			} else if m := reLibAssign.FindStringSubmatch(l); m != nil {
				lib.add(m[1], m[1], loc(rel, i+1), "Lua")
			}
			if rel == "data/lib/000-constant.lua" {
				if m := reConst.FindStringSubmatch(l); m != nil && !strings.HasPrefix(m[2], "function") {
					toks := strings.Split(m[1], "_")
					p := toks[0]
					if len(toks) >= 3 {
						p = toks[0] + "_" + toks[1]
					}
					g := groups[p]
					if g == nil {
						g = &grp{first: loc(rel, i+1)}
						groups[p] = g
					}
					g.n++
				}
			}
		}
	}
	total := 0
	for _, p := range sortedKeys(groups) {
		g := groups[p]
		total += g.n
		cons.add(p, p, strconv.Itoa(g.n), g.first, "Lua")
	}
	cons.Notes = append(cons.Notes, fmt.Sprintf("**%d** assignments from `000-constant.lua` across %d groups. The shared loader executes the original file and preserves Lua types and values. `TestLibLoaded` compares VM assignments against isolated execution, including aliases and table contents. Bindings that convert Lua values to server types have their own statuses.", total, len(groups)))
	return s, lib, cons, nil
}
