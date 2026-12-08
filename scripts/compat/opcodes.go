package main

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	reCase     = regexp.MustCompile(`^\s*case\s+(0x[0-9A-Fa-f]{2})\s*:\s*(?://\s*(.*))?$`)
	reSwitch   = regexp.MustCompile(`^\s*switch\s*\(\s*recvbyte\s*\)`)
	reCall     = regexp.MustCompile(`\b([A-Za-z_]\w*)\s*\(`)
	reGameTask = regexp.MustCompile(`&Game::(\w+)`)
	reFuncDef  = regexp.MustCompile(`^[A-Za-z_][\w:<>\*&, ]*?\b([A-Za-z_]\w*)::(~?\w+)\s*\(`)
	rePutLit   = regexp.MustCompile(`put<(?:char|uint8_t)>\(\s*(0x[0-9A-Fa-f]{2})\s*\)`)
	reHelper   = regexp.MustCompile(`\b([A-Z]\w*)\s*\(`) // helpers with capitalized names (AddX, RemoveX, MoveX, GetX…)
	reBuilder  = regexp.MustCompile(`^(msg->)?(Get\w*Description|Add[A-Z]\w*|Remove[A-Z]\w*|Update[A-Z]\w*|Move(Up|Down)Creature)\s*\(`)
	reForLoop  = regexp.MustCompile(`^for\s*\(`)
	reCond     = regexp.MustCompile(`^(\}\s*)?(else\s+if\s*\(|if\s*\(|else$|for\s*\(|while\s*\()`)
	reDisc     = regexp.MustCompile(`disconnectClient\(\s*(0x[0-9A-Fa-f]{2})\s*,`)
	reProtoID  = regexp.MustCompile(`enum\s*\{\s*protocolId\s*=\s*(0x[0-9A-Fa-f]+)\s*\}`)
	reClass    = regexp.MustCompile(`^\s*class\s+(\w+)`)
	reEnumItem = regexp.MustCompile(`^\s*((?:AP|MP|CMD)_\w+)\s*=\s*(\w+)`)
)

func buildOpcodesIn(root string) (*Section, error) {
	s := &Section{ID: "opcodes-in", Title: "Incoming opcodes (client → server)", Owner: "Network",
		Source: "src/protocolgame.cpp ProtocolGame::parsePacket; status.cpp",
		Unit:   "opcode per mode", Header: []string{"Opcode", "Mode", "Handler", "Source (case)", "Definition", "Area", "Status"}}
	f, err := readLines(root, "src/protocolgame.cpp")
	if err != nil {
		return nil, err
	}
	defs := map[string]int{}
	start := -1
	for i, l := range f.Lines {
		if m := reFuncDef.FindStringSubmatch(l); m != nil {
			if m[1] == "ProtocolGame" {
				if _, ok := defs[m[2]]; !ok {
					defs[m[2]] = i + 1
				}
				if m[2] == "parsePacket" {
					start = i
				}
			}
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("ProtocolGame::parsePacket not found")
	}
	modes := []string{"cast", "account-manager", "game"}
	mi := -1
	inSwitch := false
	type pend struct {
		op   string
		line int
	}
	var pending []pend
	flush := func(handler string, mode string) {
		for _, p := range pending {
			def := "—"
			h := handler
			if i := strings.Index(h, "::"); i >= 0 {
				h = h[i+2:]
			}
			if d, ok := defs[h]; ok {
				def = loc(f.Rel, d)
			}
			s.add(strings.ToUpper(p.op)+"/"+mode, p.op, mode, handler, loc(f.Rel, p.line), def, "Network")
		}
		pending = nil
	}
	for i := start; i < len(f.Lines); i++ {
		l := f.Lines[i]
		if i > start && strings.HasPrefix(l, "}") {
			break
		}
		if reSwitch.MatchString(l) {
			mi++
			inSwitch = true
			continue
		}
		if !inSwitch || mi >= len(modes) {
			continue
		}
		if l == "\t\t}" {
			inSwitch = false
			pending = nil
			continue
		}
		if m := reCase.FindStringSubmatch(l); m != nil {
			pending = append(pending, pend{m[1], i + 1})
			continue
		}
		if len(pending) == 0 {
			continue
		}
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "break") || strings.HasPrefix(t, "default") || t == "{" {
			continue
		}
		h := ""
		if m := reGameTask.FindStringSubmatch(t); m != nil {
			h = "Game::" + m[1]
		} else if m := reCall.FindStringSubmatch(t); m != nil {
			h = m[1]
		} else {
			h = "(inline)"
		}
		flush(h, modes[mi])
	}
	// Status and login protocol IDs and status opcodes.
	if st, err := readLines(root, "src/status.cpp"); err == nil {
		for i, l := range st.Lines {
			if m := reCase.FindStringSubmatch(l); m != nil {
				c := "status"
				s.add(strings.ToUpper(m[1])+"/"+c, m[1], c, "ProtocolStatus::onRecvFirstMessage", loc(st.Rel, i+1), "—", "Network")
			}
		}
	}
	return s, nil
}

type callRef struct {
	name string
	line int
}

type funcOps struct {
	file, class, fn string
	line            int
	ops             map[string]int // opcode → first line
	counts          map[string]int
	calls           []callRef // first call to each capitalized helper in the body (sendX → AddX)
	order           []string
	extra           int // literals outside message headers
}

func buildOpcodesOut(root string) (*Section, error) {
	s := &Section{ID: "opcodes-out", Title: "Outgoing opcodes (server → client)", Owner: "Network",
		Source: "src/protocolgame.cpp (sendXxx/AddXxx), protocollogin.cpp, protocolold.cpp, status.cpp",
		Unit:   "function × literal opcode", Header: []string{"Opcode", "Function", "Source", "Occurrences", "Area", "Status"}}
	extraTotal, nChain := 0, 0
	files := []string{"src/protocolgame.cpp", "src/protocollogin.cpp", "src/protocolold.cpp", "src/status.cpp"}
	for _, rel := range files {
		f, err := readLines(root, rel)
		if err != nil {
			return nil, err
		}
		var cur *funcOps
		var all []*funcOps
		prevCode, prevCode2 := "", ""
		waitingOutputHeader := false
		for i, l := range f.Lines {
			if m := reFuncDef.FindStringSubmatch(l); m != nil && !strings.HasPrefix(l, "\t") && !strings.HasSuffix(strings.TrimSpace(l), ";") {
				cur = &funcOps{file: rel, class: m[1], fn: m[2], line: i + 1, ops: map[string]int{}, counts: map[string]int{}}
				all = append(all, cur)
				waitingOutputHeader = false
			}
			prev, prev2 := prevCode, prevCode2
			t := strings.TrimSpace(l)
			if t != "" && !strings.HasPrefix(t, "//") {
				prevCode2, prevCode = prevCode, t
			}
			if cur == nil || isCommentLine(l) {
				continue
			}
			if rel == "src/protocolgame.cpp" {
				if t == "TRACK_MESSAGE(output);" {
					waitingOutputHeader = true
				}
				for _, m := range reHelper.FindAllStringSubmatch(l, -1) {
					if m[1] != cur.fn && !strings.Contains(l, "::"+m[1]) {
						seen := false
						for _, c := range cur.calls {
							seen = seen || c.name == m[1]
						}
						if !seen {
							cur.calls = append(cur.calls, callRef{m[1], i + 1})
						}
					}
				}
			}
			// The first write to output starts a separate message. Queue text can be
			// built between TRACK_MESSAGE and the header.
			outputHeader := waitingOutputHeader && strings.HasPrefix(t, "output->put")
			if outputHeader {
				waitingOutputHeader = false
			}
			var hits []string
			for _, m := range rePutLit.FindAllStringSubmatch(l, -1) {
				hits = append(hits, m[1])
			}
			for _, m := range reDisc.FindAllStringSubmatch(l, -1) {
				hits = append(hits, m[1])
			}
			for j, op := range hits {
				op = "0x" + strings.ToUpper(op[2:])
				// ProtocolGame treats the first literal in the function or immediately after TRACK_MESSAGE as a header.
				// Other literals are usually data or sub-opcodes. A literal under a braceless if or else is conditional
				// data (AddCreature 0x00 hides health, protocolgame.cpp:2876, and AddShopItem 0x01 sets subtype, :3281).
				// Exceptions are an if at the start of the function, just after TRACK_MESSAGE (sendTradeItemRequest 0x7D/0x7E),
				// and an else whose matching if already contained a header.
				// GetXxxDescription helpers such as GetMapDescription and GetFloorDescription build payloads.
				// Their 0xFF byte marks skipped tiles (protocolgame.cpp:1075).
				if rel == "src/protocolgame.cpp" && strings.HasPrefix(cur.fn, "Get") {
					cur.extra++
					continue
				}
				if rel == "src/protocolgame.cpp" && !(outputHeader && j == 0) {
					cond := reCond.MatchString(prev) && !strings.HasSuffix(prev, "{") && !strings.HasSuffix(prev, ";")
					accept := false
					if cond {
						accept = (strings.HasSuffix(prev2, "TRACK_MESSAGE(msg);") && !strings.HasPrefix(prev, "else")) ||
							(strings.HasPrefix(prev, "else") && len(cur.order) > 0 && rePutLit.MatchString(prev2))
					}
					if (cond && !accept) || (!cond && len(cur.order) > 0 && !strings.HasSuffix(prev, "TRACK_MESSAGE(msg);")) {
						// A literal can start a message section inside a function if the next line builds its payload.
						// A builder such as GetMapDescription after put<char>(0x65) supplies map slices 0x65–0x68
						// in sendMoveCreature and MoveUp/DownCreature. A loop within a block can also build the payload,
						// as in sendAddCreature after put<char>(0x0B). A byte followed by another put,
						// an else, or the end of a block remains data.
						nx := nextCode(f.Lines, i)
						if !cond && (reBuilder.MatchString(nx) || (strings.HasSuffix(prev, "{") && reForLoop.MatchString(nx))) {
							goto accepted
						}
						cur.extra++
						continue
					}
				accepted:
				}
				if _, ok := cur.ops[op]; !ok {
					cur.ops[op] = i + 1
					cur.order = append(cur.order, op)
				}
				cur.counts[op]++
			}
		}
		byFn := map[string]*funcOps{}
		for _, fo := range all {
			if _, ok := byFn[fo.fn]; !ok {
				byFn[fo.fn] = fo
			}
		}
		// reach traverses the call chain to find header opcodes reachable from a helper, avoiding cycles.
		type reached struct{ op, via string }
		var reach func(fn string, path []string, seen map[string]bool) []reached
		reach = func(fn string, path []string, seen map[string]bool) []reached {
			callee := byFn[fn]
			if callee == nil || seen[fn] {
				return nil
			}
			seen[fn] = true
			var out []reached
			for _, op := range callee.order {
				out = append(out, reached{op, strings.Join(append(path, fn), "→")})
			}
			for _, c := range callee.calls {
				out = append(out, reach(c.name, append(path, fn), seen)...)
			}
			return out
		}
		for _, fo := range all {
			extraTotal += fo.extra
			name := fo.class + "::" + fo.fn
			isSend := rel == "src/protocolgame.cpp" && strings.HasPrefix(fo.fn, "send")
			for _, op := range fo.order {
				s.add(op+"/"+name, op, name, loc(rel, fo.ops[op]), strconv.Itoa(fo.counts[op]), "Network")
			}
			// A sendX function also inherits header opcodes from direct and nested AddX calls.
			// Each opcode appears once per function.
			chained := false
			if isSend {
				have := map[string]bool{}
				for _, op := range fo.order {
					have[op] = true
				}
				for _, c := range fo.calls {
					for _, r := range reach(c.name, nil, map[string]bool{fo.fn: true}) {
						if have[r.op] {
							continue
						}
						have[r.op] = true
						s.add(r.op+"/"+name, r.op, name+" (via "+r.via+")", loc(rel, c.line), "1", "Network")
						chained = true
						nChain++
					}
				}
			}
			if len(fo.order) == 0 && !chained && rel == "src/protocolgame.cpp" && (isSend || strings.HasPrefix(fo.fn, "Add")) {
				s.add("—/"+name, "—", name, loc(rel, fo.line), "0", "Network")
			}
		}
	}
	sort.SliceStable(s.Rows, func(i, j int) bool {
		a, b := s.Rows[i].Cols[0], s.Rows[j].Cols[0]
		if a == "—" || b == "—" {
			return a != "—" && b == "—"
		}
		return a < b
	})
	s.Notes = append(s.Notes, fmt.Sprintf("In ProtocolGame, the first `put<char>(0xNN)` in the function and the first one after `TRACK_MESSAGE(msg);` are headers. Direct output uses the first write to `output` after `TRACK_MESSAGE(output);`. The other %d literals in those functions are omitted as data or sub-opcodes. All literals in protocollogin, protocolold, and status count, including `put<char>(0xNN)` and `disconnectClient(0xNN, …)`. Literals under braceless if or else are also data (AddCreature 0x00, AddShopItem 0x01). A sub-opcode inside a function counts when the next line calls a builder (GetMapDescription, AddXxx…) or starts a loop inside a block (0x65–0x68 in sendMoveCreature, 0x0B in sendAddCreature). sendXxx inherits headers from direct and nested helper calls (%d rows marked via AddXxx, with the call as the source). Without a literal or a call chain, the row shows — for an opcode supplied as a parameter.", extraTotal, nChain))
	s.Notes = append(s.Notes,
		"`0x7D/0x7E` during a house sale: deed 1968 retains its base class and subtype 1 even with XML `type=depot`. The offer contains only the root item. Private locker 2589 retains its Container class and catalog capacity. The `internal/world` tests cover the XML profiles. The existing 8.60 session covers the offer and stock Look (`src/house.cpp:401–443`, `src/player.h:1044`, `src/player.cpp:56–57`, `src/protocolgame.cpp:2093–2127` ↔ `internal/world/natives_house.go:282–305`, `internal/world.Test.*HouseTransferDocumentClass`, `internal/world.Test.*HouseTransferLockerIsFixedContainer`, `internal/boot.Test.*HouseTradeSQLite860`, `internal/boot.Test.*GuildHallTradeSQLite860`).",
		"Cast party opcode `0x91`: on invitation and entry, the owner and eligible viewer receive the creature ID as a little-endian u32 and the shield as a u8. The 8.60 session confirmed one packet per pair and no packet for an unrelated cast or a player out of sight. General shield updates and Lua bindings use separate flows (`src/player.h:766–770`, `src/party.cpp:166–181,219–243`, `src/protocolgame.cpp:1747–1760` ↔ `internal/world/party.go:46–65,189–245,350–383`, `internal/protogame/client_extra.go`, `Test.*CastPartyShield860`).")
	return s, nil
}

func buildProtocols(root string) (*Section, error) {
	s := &Section{ID: "protocols", Title: "Protocols (protocolId per class)", Owner: "Network",
		Source: "src/*.h", Unit: "protocol class", Header: []string{"Class", "protocolId", "Source", "Area", "Status"}}
	for _, rel := range listFiles(root, "src", ".h") {
		f, err := readLines(root, rel)
		if err != nil {
			return nil, err
		}
		class := ""
		for i, l := range f.Lines {
			if m := reClass.FindStringSubmatch(l); m != nil {
				class = m[1]
			}
			if m := reProtoID.FindStringSubmatch(l); m != nil {
				s.add(class+"/"+m[1], class, m[1], loc(rel, i+1), "Network")
			}
		}
	}
	s.Notes = append(s.Notes,
		"The default r3777 build (`CMakeLists.txt:13`, `src/CMakeLists.txt:55–57`) compiles HTTP, but the `ProtocolHTTP` registration is commented out (`src/otserv.cpp:709`). The inventory lists the class as absent in Go.",
		"The login port registers `ProtocolOldLogin` (0x01) when `loginOnlyWithLoginServer` is false (the default in `config.lua.dist:106`) or in `__LOGIN_SERVER__` builds. It always registers `ProtocolOldGame` (0x0A). Go startup registers the same services as the default build (`src/otserv.cpp:710–723`, `internal/boot/net.go:207–215`, `internal/protologin/old.go`).")
	return s, nil
}

func buildAdminManager(root string) (*Section, error) {
	s := &Section{ID: "admin-manager", Title: "Admin and Manager protocols (message and command enums)", Owner: "Network",
		Source: "src/admin.h, src/manager.h", Unit: "enumerator", Header: []string{"Name", "Value", "Incoming (case)", "Outgoing (put)", "Definition", "Area", "Status"}}
	for _, pair := range [][2]string{{"src/admin.h", "src/admin.cpp"}, {"src/manager.h", "src/manager.cpp"}} {
		h, err := readLines(root, pair[0])
		if err != nil {
			return nil, err
		}
		c, err := readLines(root, pair[1])
		if err != nil {
			return nil, err
		}
		for i, l := range h.Lines {
			m := reEnumItem.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			var in, out []string
			reIn := regexp.MustCompile(`case\s+` + m[1] + `\s*:`)
			reOut := regexp.MustCompile(`put<\w+>\(\s*` + m[1] + `\s*\)`)
			for j, cl := range c.Lines {
				if isCommentLine(cl) {
					continue
				}
				if reIn.MatchString(cl) {
					in = append(in, strconv.Itoa(j+1))
				}
				if reOut.MatchString(cl) {
					out = append(out, strconv.Itoa(j+1))
				}
			}
			fmtL := func(x []string) string {
				if len(x) == 0 {
					return "—"
				}
				return pair[1] + ":" + strings.Join(x, ",")
			}
			s.add(pair[0]+"/"+m[1], m[1], m[2], fmtL(in), fmtL(out), loc(pair[0], i+1), "Network")
		}
	}
	s.Notes = append(s.Notes, "AP_MSG_* reuses values for incoming and outgoing messages (for example, LOGIN=1 and HELLO=1). The case and put uses determine direction. Commented-out enumerators are excluded. The AP_MSG_*/CMD_* and MP_MSG_* checks compare constants by name and value in internal/protoadmin/protocol.go and internal/protomanager/manager.go.")
	return s, nil
}

// nextCode returns the next trimmed line after i, skipping blank lines and comments.
func nextCode(lines []string, i int) string {
	for j := i + 1; j < len(lines); j++ {
		if t := strings.TrimSpace(lines[j]); t != "" && !strings.HasPrefix(t, "//") {
			return t
		}
	}
	return ""
}
