package main

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	reGetGlobal = regexp.MustCompile(`getGlobal(String|Number|Bool|Double)\(\s*"(\w+)"\s*(?:,\s*([^()]*(?:\([^()]*\))?[^()]*?))?\)`)
	reConfTgt   = regexp.MustCompile(`m_conf(?:String|Number|Bool|Double)\[(\w+)\]\s*=`)
	reCfgEnum   = regexp.MustCompile(`^\s*enum\s+(string|number|double|bool)_config_t`)
	reCfgMember = regexp.MustCompile(`^\s*([A-Z][A-Z0-9_]*)\s*(?:=\s*\d+)?\s*,?\s*(?://.*)?$`)
	reDistKey   = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*=\s*(.*)$`)
)

// Effects were checked against the r3777 scripts and the port's bindings.
var configDistBindings = map[string][]string{
	"advancedFragList":                    {"db.storeQuery", "doPlayerPopupFYI", "doPlayerSendTextMessage"},
	"deathLostPercent":                    {"getCreatureStorage", "doPlayerSetLossPercent"},
	"displayGamemastersWithOnlineCommand": {"getPlayersOnline", "getPlayerCustomFlagValue", "getPlayerGhostAccess", "doPlayerSendTextMessage"},
	"idleKickTime":                        {"getPlayerIdleTime", "doPlayerSetIdleTime", "doRemoveCreature"},
	"idleWarningTime":                     {"getPlayerIdleTime", "doPlayerSetIdleTime", "doPlayerSendTextMessage"},
	"loginMessage":                        {"getPlayerLastLogin", "doPlayerSendTextMessage", "doPlayerSendOutfitWindow"},
	"maxDeathRecords":                     {"db.escapeString", "db.storeQuery", "result.getDataInt", "result.getDataLong", "doPlayerPopupFYI"},
	"reportsExpirationAfterReads":         {"db.storeQuery", "result.getDataInt", "result.getDataString", "doPlayerSendTextMessage"},
	"truncateLogsOnStartup":               {}, // The plural key is available through getConfigValue and has no effect on logging.
}

func parseDist(root string) (map[string]int, error) {
	f, err := readLines(root, "config.lua.dist")
	if err != nil {
		return nil, err
	}
	keys := map[string]int{}
	depth := 0
	for i, l := range f.Lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "--") {
			continue
		}
		if depth == 0 {
			if m := reDistKey.FindStringSubmatch(l); m != nil {
				if _, ok := keys[m[1]]; !ok {
					keys[m[1]] = i + 1
				}
			}
		}
		code := t
		if j := strings.Index(code, "--"); j >= 0 {
			code = code[:j]
		}
		depth += strings.Count(code, "{") - strings.Count(code, "}")
		if depth < 0 {
			depth = 0
		}
	}
	return keys, nil
}

func buildConfig(root string) (*Section, *Section, error) {
	dist, err := parseDist(root)
	if err != nil {
		return nil, nil, err
	}
	s := &Section{ID: "config", Title: "config.lua keys read by C++ (configmanager.cpp)", Owner: "Data",
		Source: "src/configmanager.cpp getGlobal{String,Number,Bool,Double}; config.lua.dist",
		Unit:   "read key", Header: []string{"Key", "Type", "C++ default", "Target (enum)", "Read", "In config.lua.dist", "Enum uses outside configmanager", "Area", "Status"}}
	uses, err := configEnumUses(root)
	if err != nil {
		return nil, nil, err
	}
	read := map[string]bool{}
	var noEffect []string
	var dups []string
	for _, rel := range listFiles(root, "src", ".cpp") {
		f, err := readLines(root, rel)
		if err != nil {
			return nil, nil, err
		}
		for i, l := range f.Lines {
			if isCommentLine(l) {
				continue
			}
			for _, m := range reGetGlobal.FindAllStringSubmatch(l, -1) {
				key := m[2]
				if read[key] {
					dups = append(dups, key+" ("+loc(rel, i+1)+")")
					continue
				}
				read[key] = true
				tgt := "—"
				if t := reConfTgt.FindStringSubmatch(l); t != nil {
					tgt = t[1]
				}
				def := strings.TrimSpace(m[3])
				if def == "" {
					def = "—"
				}
				d := "no"
				if n, ok := dist[key]; ok {
					d = loc("config.lua.dist", n)
				}
				use := "—"
				if tgt != "—" {
					if u := uses[tgt]; u.n > 0 {
						use = fmt.Sprintf("%d (%s)", u.n, u.first)
						if n, ok := unreachableEffect[key]; ok {
							use += " — **read, effect unreachable**: " + n
						}
					} else {
						use = "0"
						noEffect = append(noEffect, key)
					}
				}
				s.add(key, key, strings.ToLower(m[1]), def, tgt, loc(rel, i+1), d, use, "Data")
			}
		}
	}
	// configmanager.h enumerators without a Lua key
	h, err := readLines(root, "src/configmanager.h")
	if err != nil {
		return nil, nil, err
	}
	assigned := map[string]bool{}
	cm, _ := readLines(root, "src/configmanager.cpp")
	for _, l := range cm.Lines {
		if t := reConfTgt.FindStringSubmatch(l); t != nil && reGetGlobal.MatchString(l) {
			assigned[t[1]] = true
		}
	}
	var internal []string
	totalEnum := 0
	inEnum := false
	for _, l := range h.Lines {
		if reCfgEnum.MatchString(l) {
			inEnum = true
			continue
		}
		if inEnum {
			if strings.Contains(l, "};") {
				inEnum = false
				continue
			}
			if m := reCfgMember.FindStringSubmatch(l); m != nil && !strings.HasPrefix(m[1], "LAST_") && !strings.HasPrefix(m[1], "DUMMY") {
				totalEnum++
				if !assigned[m[1]] {
					internal = append(internal, m[1])
				}
			}
		}
	}
	// keys in config.lua.dist with no C++ read
	only := &Section{ID: "config-dist", Title: "config.lua.dist keys not read by configmanager (Lua/scripts only)", Owner: "Data",
		Source: "config.lua.dist", Unit: "key from config.lua.dist", Header: []string{"Key", "Source", "Area", "Status"}}
	only.Notes = append(only.Notes,
		"`getConfigValue` reads globals through `internal/script/configvalue.go` and `internal/config/config.go` (`Raw`), as in `src/luascript.cpp:1342,10534`. Eight checked keys have datapack consumers.",
		"`advancedFragList` switches between console and window output in `data/talkactions/scripts/frags.lua:34,67–69`. `displayGamemastersWithOnlineCommand` includes the visible GM in `data/talkactions/scripts/online.lua:2,22`. Both values of each key were exercised with the Go bindings and original datapack.",
		"`deathLostPercent` applies experience loss in tenths of a percentage point (`loss * 10`), and `loginMessage` sets the greeting in `data/creaturescripts/scripts/login.lua:2,7–10,22–29` (`Test.*LoginRunsDatapackScripts`, `Test.*LoginFirstTimeAndAccountManager`).",
		"`idleWarningTime` warns at the threshold and `idleKickTime` disconnects the player once the threshold is exceeded, both in ms (`data/creaturescripts/scripts/idle.lua:2–3,12–17`, `Test.*ThinkIdleWarnsAndKicks`).",
		"`maxDeathRecords` limits the number of deaths in `data/talkactions/scripts/deathlist.lua:3,20`. `reportsExpirationAfterReads` filters by `reads < limit` in `data/talkactions/scripts/reports.lua:2,17`. The original commands were exercised with default values (5 and 1) and alternate values (2 and 4), checking queries in the Go bindings with a simulated database.",
		"The plural `truncateLogsOnStartup` has no consumer in either implementation. The logger reads singular `truncateLogOnStartup`, which defaults to true (`src/configmanager.cpp:89`, `src/textlogger.cpp:37`; `internal/config/specs.go:20`, `internal/boot/startup_resources.go:46`, `internal/textlog/logger.go:133`).")
	for _, k := range sortedKeys(dist) {
		if !read[k] {
			only.add(k, k, loc("config.lua.dist", dist[k]), "Data")
		}
	}
	s.Notes = append(s.Notes,
		fmt.Sprintf("Unique keys read: %d. Top-level keys in config.lua.dist: %d. Keys in config.lua.dist with no C++ read: %d.", len(read), len(dist), len(only.Rows)),
		fmt.Sprintf("Enumerators in configmanager.h (string/number/double/bool): %d. No getGlobal* assignment (internal or derived values): %d (%s).", totalEnum, len(internal), strings.Join(internal, ", ")))
	s.Notes = append(s.Notes, fmt.Sprintf("The \"Enum uses outside configmanager\" column counts code lines in src/ that reference `ConfigManager::ENUM`, excluding configmanager.cpp/.h and comments, and shows the first location. Keys read with no uses (no effect in the original): %d%s. A single reference can be unreachable: `forceSlowConnectionsToDisconnect` has one use in an unreachable branch, marked in the row.", len(noEffect), listSuffix(noEffect)))
	if len(dups) > 0 {
		s.Notes = append(s.Notes, "Key read more than once (only the first read counts): "+strings.Join(dups, ", "))
	}
	return s, only, nil
}

type enumUse struct {
	n     int
	first string
}

var reCfgUse = regexp.MustCompile(`ConfigManager::([A-Z][A-Z0-9_]*)`)

// configEnumUses counts source lines referencing each enumerator outside configmanager.*.
func configEnumUses(root string) (map[string]enumUse, error) {
	out := map[string]enumUse{}
	for _, rel := range append(listFiles(root, "src", ".cpp"), listFiles(root, "src", ".h")...) {
		if rel == "src/configmanager.cpp" || rel == "src/configmanager.h" {
			continue
		}
		f, err := readLines(root, rel)
		if err != nil {
			return nil, err
		}
		for i, l := range f.Lines {
			if isCommentLine(l) {
				continue
			}
			for _, m := range reCfgUse.FindAllStringSubmatch(l, -1) {
				u := out[m[1]]
				if u.n == 0 {
					u.first = loc(rel, i+1)
				}
				u.n++
				out[m[1]] = u
			}
		}
	}
	return out, nil
}

func listSuffix(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return ": " + strings.Join(l, ", ")
}

// unreachableEffect lists keys read and referenced in C++ whose branches never run.
// These branches were checked by inspecting the original source.
var unreachableEffect = map[string]string{
	"forceSlowConnectionsToDisconnect": "`> 100` at connection.cpp:496 is unreachable. internalSend runs only when m_pendingWrite == 0 (connection.cpp:486→494), increments it to 1 (:518), and onWriteOperation decrements it (:575). Other messages go to autoSend without incrementing it, so m_pendingWrite ≤ 1.",
}
