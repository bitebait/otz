package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Original source root, relative to the scripts/compat package.
func srcRoot() string { return filepath.Join("..", "..", "reference", "3777") }

func needSrc(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(srcRoot(), "src")); err != nil {
		t.Skip("reference/3777 is missing")
	}
}

func TestDeterministic(t *testing.T) {
	needSrc(t)
	for _, goDir := range []string{"", filepath.Join("..", "..", "internal")} {
		a, err := generate(srcRoot(), goDir)
		if err != nil {
			t.Fatal(err)
		}
		b, err := generate(srcRoot(), goDir)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("-go %q: repeated runs produced different output", goDir)
		}
		if len(a) < 1000 {
			t.Fatal("empty matrix")
		}
	}
}

func TestLuaLibraryMatrix(t *testing.T) {
	needSrc(t)
	goDir := filepath.Join("..", "..", "internal")
	sections, _, err := buildAll(srcRoot(), goDir)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{"lua-lib": 130, "lua-const": 93}
	knownDeps := map[string]string{
		"doPlayerWithdrawMoney": "doPlayerSetBalance", "doPlayerDepositMoney": "doPlayerSetBalance",
		"doPlayerWithdrawAllMoney": "doPlayerSetBalance", "doPlayerDepositAllMoney": "doPlayerSetBalance",
		"doPlayerTransferAllMoneyTo": "doPlayerTransferMoneyTo", "getTibiaTime": "getWorldTime",
	}
	native := map[string]string{}
	for _, section := range sections {
		if section.ID == "lua" {
			for _, row := range section.Rows {
				native[row.Key] = row.State
			}
		}
	}
	for _, section := range sections {
		want := counts[section.ID]
		if want == 0 {
			continue
		}
		if len(section.Rows) != want {
			t.Errorf("%s: got %d rows, want %d", section.ID, len(section.Rows), want)
		}
		for _, row := range section.Rows {
			wantState := stateDone
			if dep := knownDeps[row.Key]; section.ID == "lua-lib" && dep != "" {
				if native[dep] != stateDone {
					wantState = statePending
				}
				delete(knownDeps, row.Key)
			}
			if row.State != wantState {
				t.Errorf("%s/%s: %s, want %s", section.ID, row.Key, row.State, wantState)
			}
		}
		delete(counts, section.ID)
	}
	if len(counts) != 0 || len(knownDeps) != 0 {
		t.Fatalf("missing sections: %v, missing functions: %v", counts, knownDeps)
	}

	// Setting up the VM and reading files is insufficient without executing the chunk.
	findFilesByMethod := func(pkg string, want map[string]bool) map[string]string {
		dir := filepath.Join(goDir, pkg)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]string{}
		fset := token.NewFileSet()
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "doc.go" {
				continue
			}
			full := filepath.Join(dir, name)
			raw, err := os.ReadFile(full)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(fset, full, raw, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv != nil && want[fd.Name.Name] {
					found[pkg+"/"+name] = string(raw)
					break
				}
			}
		}
		if len(found) == 0 {
			t.Fatalf("no file in %s defines the expected methods %v", pkg, want)
		}
		return found
	}

	scriptFiles := findFilesByMethod("script", map[string]bool{"newInterface": true})
	luavmFiles := findFilesByMethod("luavm", map[string]bool{
		"InitState": true, "LoadDirectory": true, "LoadDirectoryWith": true,
		"loadDirectory": true, "LoadFileWith": true, "LoadChunkWith": true, "runChunk": true,
	})
	fixture := t.TempDir()
	for rel, body := range scriptFiles {
		write(t, fixture, rel, body)
	}
	rePCall := regexp.MustCompile(`\.L\.PCall\(\s*0\s*,\s*0\s*,\s*nil\s*\)`)
	row := Row{Key: "fromLib", Cols: []string{"fromLib", "data/lib/example.lua:1"}}
	for _, mutate := range []bool{false, true} {
		want := stateDone
		if mutate {
			want = statePending
		}
		replaced := false
		for rel, body := range luavmFiles {
			out := body
			if mutate && rePCall.MatchString(out) {
				out = rePCall.ReplaceAllString(out, ".skipChunk()")
				replaced = true
			}
			write(t, fixture, rel, out)
		}
		if mutate && !replaced {
			t.Fatal("no L.PCall(0, 0, nil) call in the luavm files")
		}
		g := loadGoIndex(fixture)
		if g.parseErr != 0 {
			t.Fatalf("mutate=%v: fixture parseErr=%d", mutate, g.parseErr)
		}
		g.luaLibReads = map[string][]string{"fromLib": nil}
		if got := g.state("lua-lib", row); got != want {
			t.Errorf("mutate=%v: %s, want %s", mutate, got, want)
		}
	}
	g := loadGoIndex(goDir)
	if g.parseErr != 0 {
		t.Fatalf("parseErr=%d in %s", g.parseErr, goDir)
	}
	if got := g.state("lua-lib", row); got != statePending {
		t.Errorf("function without dependency evidence: got %s, want %s", got, statePending)
	}
	for _, file := range []string{"data/lib/other/example.lua", "data/lib/example.LUA", "data/lib/.lua"} {
		row.Cols[1] = file + ":1"
		if got := g.state("lua-lib", row); got != stateAbsent {
			t.Errorf("%s: %s, want %s", file, got, stateAbsent)
		}
	}
}

func TestProtocolLinksAgainstReference(t *testing.T) {
	needSrc(t)
	sections, _, err := buildAll(srcRoot(), filepath.Join("..", "..", "internal"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"opcodes-in:0X14/cast": stateDone, "opcodes-in:0X1E/cast": stateDone,
		"opcodes-in:0X96/cast": stateDone, "opcodes-in:0X97/cast": stateDone, "opcodes-in:0XAA/cast": stateDone,
		"opcodes-out:0x14/ProtocolGame::login": stateDone, "opcodes-out:0x14/ProtocolGame::connect": stateDone,
		"opcodes-out:0x16/ProtocolGame::login":    stateDone,
		"opcodes-out:—/ProtocolGame::AddShopItem": stateDone,
		"protocols:ProtocolManager/0xFD":          stateDone, "protocols:ProtocolAdmin/0xFE": stateDone,
		"protocols:ProtocolOldLogin/0x01": stateDone,
		"protocols:ProtocolOldGame/0x0A":  stateDone, "protocols:ProtocolHTTP/0x00": stateAbsent,
	}
	manager, admin := 0, 0
	for _, section := range sections {
		for _, row := range section.Rows {
			key := section.ID + ":" + row.Key
			if state, ok := want[key]; ok {
				if row.State != state {
					t.Errorf("%s = %s, want %s", key, row.State, state)
				}
				delete(want, key)
			}
			if section.ID == "admin-manager" && strings.HasPrefix(row.Key, "src/manager.h/MP_MSG_") {
				manager++
				if row.State != stateDone {
					t.Errorf("%s = %s", key, row.State)
				}
			}
			if section.ID == "admin-manager" && strings.HasPrefix(row.Key, "src/admin.h/") {
				admin++
				if row.State != stateDone {
					t.Errorf("%s = %s", key, row.State)
				}
			}
		}
	}
	if len(want) != 0 || manager != 26 || admin != 28 {
		t.Fatalf("missing bindings: %v, Manager enums: %d, Admin enums: %d", want, manager, admin)
	}
}

func TestManagerEnumRequiresMatchingGoConstant(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "protomanager/manager.go", `package protomanager
const (
    login byte = iota + 1
    logout
)
const (
    errorReply byte = iota + 1
    success
)
`)
	write(t, dir, "world/other.go", "package world\nconst ping = 4\n")
	index := loadGoIndex(dir)
	for _, test := range []struct{ name, number, want string }{
		{"LOGIN", "1", stateDone}, {"LOGOUT", "2", stateDone},
		{"ERROR", "1", stateDone}, {"SUCCESS", "1", stateAbsent}, {"PING", "4", stateAbsent},
	} {
		row := Row{Key: "src/manager.h/MP_MSG_" + test.name, Cols: []string{"MP_MSG_" + test.name, test.number}}
		if got := index.state("admin-manager", row); got != test.want {
			t.Errorf("%s = %s, want %s", row.Key, got, test.want)
		}
	}
}

// Counts from the original source catch regressions in the generator's patterns.
func TestGoldCounts(t *testing.T) {
	needSrc(t)
	secs, _, err := buildAll(srcRoot(), "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, s := range secs {
		got[s.ID] = len(s.Rows)
	}
	for id, want := range map[string]int{"lua": 385, "opcodes-in": 77, "returnvalue": 66, "config": 234, "sql": 31, "lua-extra": 14} {
		if got[id] != want {
			t.Errorf("%s: got %d rows, want %d", id, got[id], want)
		}
	}
}

// Without -go or its directory, every row stays pending because no evidence is checked.
func TestNoGoAllPending(t *testing.T) {
	needSrc(t)
	for _, goDir := range []string{"", filepath.Join(t.TempDir(), "missing")} {
		secs, _, err := buildAll(srcRoot(), goDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range secs {
			for _, r := range s.Rows {
				if r.State != statePending {
					t.Fatalf("-go %q: %s/%s = %q, want pending", goDir, s.ID, r.Key, r.State)
				}
			}
		}
	}
}

// type discriminates event and weapon elements. On <look type="N"> it is data.
func TestXMLTypeDiscriminator(t *testing.T) {
	needSrc(t)
	secs, _, err := buildAll(srcRoot(), "")
	if err != nil {
		t.Fatal(err)
	}
	var disc, looks int
	for _, s := range secs {
		if s.ID != "xml" {
			continue
		}
		for _, r := range s.Rows {
			if strings.Contains(r.Key, "/look[") {
				looks++
			}
			if strings.Contains(r.Key, "[type=") {
				disc++
			}
		}
	}
	if looks != 0 {
		t.Errorf("found %d look[type=…] rows, but type on <look> is data", looks)
	}
	if disc == 0 {
		t.Error("no [type=…] rows: events and weapons lost their discriminator")
	}
}

func TestXMLSplitLoaderEvidence(t *testing.T) {
	const group = "data/spells/spells.xml"
	const key = group + "|spells/instant[type=fire]"
	const header = "// porta: Spells::registerEvent\n\n"
	const unlinked = "func unrelated() string { return \"fire\" }\n"
	const loader = "package script\n\n// porta: Spells::registerEvent\nfunc load() string { return \"instant\" }\n"
	const helper = "package script\n\n// port: Spells::registerEvent\nfunc kind() string { return \"fire\" }\n"

	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"original", map[string]string{"script/spells.go": strings.Replace(loader, "return \"instant\"", "return \"instant\" + \"fire\"", 1)}, stateDone},
		{"renamed file", map[string]string{"script/renamed.go": strings.Replace(loader, "return \"instant\"", "return \"instant\" + \"fire\"", 1)}, stateDone},
		{"split across files", map[string]string{"script/renamed.go": loader, "script/kind.go": helper}, stateDone},
		{"header and declaration in separate files", map[string]string{"script/renamed.go": header + "package script\nfunc load() string { return \"instant\" }\n", "script/kind.go": helper}, statePending},
		{"header only", map[string]string{"script/spells.go": header + "package script\nfunc load() string { return \"instant\" }\n" + unlinked}, stateDone},
		{"header with all literals in the same file", map[string]string{"script/spells.go": header + loader + unlinked}, stateDone},
		{"split across files with a header and linked declarations", map[string]string{"script/spells.go": loader, "script/kind.go": header + helper}, stateDone},
		{"split across files with a header and unlinked discriminator", map[string]string{"script/spells.go": loader, "script/kind.go": header + strings.Replace(helper, "\"fire\"", "\"ice\"", 1) + unlinked}, statePending},
		{"header and linked declarations", map[string]string{"script/spells.go": header + loader + strings.TrimPrefix(helper, "package script\n\n")}, stateDone},
		{"missing binding", map[string]string{"script/spells.go": loader, "script/kind.go": strings.Replace(helper, "// port: Spells::registerEvent\n", "", 1)}, statePending},
		{"different symbol", map[string]string{"script/spells.go": loader, "script/kind.go": strings.Replace(helper, "Spells::registerEvent", "Spells::getEvent", 1)}, statePending},
		{"different package", map[string]string{"script/spells.go": loader, "script/kind.go": strings.Replace(helper, "package script", "package other", 1)}, statePending},
		{"different directory", map[string]string{"script/spells.go": loader, "other/script/kind.go": helper}, statePending},
		{"unrelated declaration", map[string]string{"script/spells.go": loader, "script/kind.go": strings.Replace(helper, "return \"fire\" }", "return \"ice\" }\nfunc unrelated() string { return \"fire\" }", 1)}, statePending},
		{"test file only", map[string]string{"script/spells.go": loader, "script/kind_test.go": helper}, statePending},
		{"doc.go only", map[string]string{"script/spells.go": loader, "script/doc.go": helper}, statePending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tc.files {
				file := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			g := loadGoIndex(dir)
			if got := g.state("xml-groups", Row{Key: group}); got != stateDone {
				t.Errorf("group = %s, want %s", got, stateDone)
			}
			if got := g.state("xml", Row{Key: key}); got != tc.want {
				t.Errorf("element = %s, want %s", got, tc.want)
			}
		})
	}
}

// Conditional data bytes are excluded. sendX inherits the opcode from AddX.
func TestOpcodesOutFalsePositives(t *testing.T) {
	needSrc(t)
	secs, _, err := buildAll(srcRoot(), "")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, s := range secs {
		if s.ID == "opcodes-out" {
			for _, r := range s.Rows {
				have[r.Key] = true
			}
		}
	}
	for _, bad := range []string{"0x00/ProtocolGame::AddCreature", "0x01/ProtocolGame::AddShopItem",
		"0xFF/ProtocolGame::GetFloorDescription", "0xFF/ProtocolGame::GetMapDescription", // tile-skip marker
		"0xFF/ProtocolGame::sendMoveCreature", "0x6D/ProtocolGame::sendUpdateTile"} {
		if have[bad] {
			t.Errorf("false positive returned: %s", bad)
		}
	}
	for _, want := range []string{
		"0x83/ProtocolGame::AddMagicEffect", "0x83/ProtocolGame::sendMagicEffect", // sendX → AddX call chain
		"0x7D/ProtocolGame::sendTradeItemRequest", "0x7E/ProtocolGame::sendTradeItemRequest", // if/else at the start of the function
		// In-body sub-opcodes with a builder or loop on the next line, and a nested call chain.
		"0x65/ProtocolGame::sendMoveCreature", "0x66/ProtocolGame::sendMoveCreature",
		"0x67/ProtocolGame::sendMoveCreature", "0x68/ProtocolGame::sendMoveCreature",
		"0x0B/ProtocolGame::sendAddCreature", "0x64/ProtocolGame::sendMoveCreature", "0xBE/ProtocolGame::sendMoveCreature",
		"0x6C/ProtocolGame::sendRemoveCreature", "0x79/ProtocolGame::sendUpdateInventoryItem",
	} {
		if !have[want] {
			t.Errorf("expected row missing: %s", want)
		}
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Small fixture covering every status in each section with a detector.
func TestHookStates(t *testing.T) {
	d := t.TempDir()
	write(t, d, "script/names.go", `package script

import "errors"

var ErrNotImplemented = errors.New("not implemented")

var luaGlobalNames = []string{"getFoo", "doBar", "doBaz"}

// NpcScript and MoveEventScript extras (lua-extra, keys "npc.x" and "movements.x").
var luaNpcNames = []string{"selfSay", "selfTurn"}

var luaMoveEventNames = []string{"callFunction"}

var luaTables = []luaTable{
	{Name: "db", Names: []string{"query", "escape"}},
	{Name: "bit", Names: []string{"bnot"}},
}

func wire(b *Binder) {
	b.Set("", "getFoo", nil)
	b.Set("db", "query", nil)
	b.Set("npc", "selfSay", nil)
	b.setPartial("doBar", nil)    // registered and installed as a partial binding
	b.setPartial("getFoo", nil)   // Set for the same name takes precedence
	b.setPartial("getPart", nil)  // partial binding outside the name list
}
`)
	write(t, d, "luavm/bit.go", `package luavm

func BitFuncs() map[string]int {
	return map[string]int{"bnot": 1}
}
`)
	write(t, d, "protogame/parse.go", `package protogame

const OpLogout = 0x14

func parse(op byte) error {
	switch op {
	case OpLogout:
		return nil
	case 0x96:
		return ErrNotImplemented
	case 0x1E, 0xAA:
	}
	return nil
}

func parseCast(op byte) {
	switch op {
	case 0x14:
	}
}
`)
	// internal/protogame/decode.go uses tagless switches with equality, ranges, and knownIgnored.
	write(t, d, "protogame/decode.go", `package protogame

var knownIgnored [256]bool

func decode(op byte, n int, s *session) {
	if s.acctMgr.Load() {
		switch op {
		case 0x14:
		case 0x97:
		}
		return
	}
	switch {
	case op == 0xA0: // fight modes
	case op == 0xA1:
		_ = ErrNotImplemented
	case op >= 0x65 && op <= 0x68:
	case 0xBE == op || op == 0xBF:
	case n == 0x20: // n is not an opcode variable
	case knownIgnored[op]:
	}
	// case op == 0x99: commented-out cases do not count
}
`)
	// An unrelated switch tag and the account-manager else branch.
	write(t, d, "protogame/mode.go", `package protogame

func parseMode(op byte, rawFight, dir int, s *session) {
	switch rawFight {
	case 0x31: // the tag is not an opcode
	}
	switch dir {
	case 0x32, 0x33:
	}
	if s.acctMgr.Load() {
		switch op {
		case 0x34:
		}
	} else {
		switch op {
		case 0x35:
		}
	}
	if !s.acctMgr.Load() {
		switch op {
		case 0x36:
		}
	} else if s.x {
		switch op {
		case 0x37:
		}
	} else {
		switch op {
		case 0x38:
		}
	}
}
`)
	write(t, d, "protostatus/status.go", `package protostatus

func recv(msg *Msg) {
	switch msg.GetU8() {
	case 0xFF:
	}
	switch msg.GetN() {
	case 0x39:
	}
}
`)
	write(t, d, "protogame/send.go", `// porta: src/protocolgame.cpp ProtocolGame::sendFoo/sendBar
package protogame

func (*Session) SendWaitingList() { output.PutU8(0x15) }
`)
	write(t, d, "protogame/send_en.go", `// port: src/protocolgame.cpp ProtocolGame::sendEn
package protogame
`)
	write(t, d, "protogame/account_packets.go", `package protogame

func parseMisc(op byte) {
	switch op {
	case 0x4A:
	}
}
`)
	write(t, d, "protogame/misc_extra.go", `package protogame

func parseViewer(op byte) {
	switch op {
	case 0x4B:
	}
}
`)
	write(t, d, "world/ports.go", `// porta: ProtocolGame::sendBaz is mentioned in a world package rather than a network package
package world

func (*Game) Login() { client.DisconnectClient(0x14, "recusa") }
`)
	write(t, d, "config/specs.go", `package config

var specs = []spec{
	{kind: 1, name: "serverName"},
}
`)
	write(t, d, "enums/e.go", `package enums

type ReturnValue uint8

const (
	RET_NOERROR ReturnValue = 1
)
`)
	write(t, d, "db/schema.go", "package db\n\nconst s = \"CREATE TABLE IF NOT EXISTS `accounts` (id INTEGER)\"\n")
	write(t, d, "db/more.sql", "CREATE TABLE players (id INTEGER);\n")
	write(t, d, "persist/guild.go", "package persist\nconst q = \"INSERT INTO `guild_kills` VALUES (?)\"\nconst read = \"SELECT `id` FROM `guild_wars` WHERE `id` = \"\nconst column = \"guild_ranks\"\n")
	write(t, d, "datapack/actions.go", `// porta: src/actions.cpp Actions::registerEvent, Actions::loadFromXml
// src/items.cpp Items::loadFromXml, parseItemNode, parseRandomizationBlock;
package datapack

var tags = []string{"action", "item"}
`)
	write(t, d, "misc/marker.go", `package misc

// compat-err:sql:guilds
// compat:xml-groups:data/XML/servers.xml
// compat-absent:config:url
`)
	// Test files and doc.go are excluded from evidence.
	write(t, d, "script/x_test.go", "package script\n\nfunc init() { b.Set(\"\", \"doBar\", nil) }\n")
	write(t, d, "protogame/doc.go", "// porta: src/protocolgame.cpp ProtocolGame::sendDoc\npackage protogame\n")

	g := loadGoIndex(d)
	cases := []struct{ sec, key, want string }{
		{"lua", "getFoo", stateDone},                           // Set global
		{"lua", "doBaz", stateNamedErr},                        // registered stub (the Set in _test.go is ignored)
		{"lua", "db.query", stateDone},                         // Set in a table
		{"lua", "db.escape", stateNamedErr},                    // registered without Set
		{"lua", "bit.bnot", stateDone},                         // BitFuncs
		{"lua-extra", "npc.selfSay", stateDone},                // Set("npc", …)
		{"lua-extra", "npc.selfTurn", stateNamedErr},           // listed in luaNpcNames without Set
		{"lua-extra", "movements.callFunction", stateNamedErr}, // luaMoveEventNames
		{"lua-extra", "npc.getNpcId", stateAbsent},
		{"lua", "selfTurn", stateAbsent},           // extra does not appear in the global table
		{"lua", "getNada", stateAbsent},            // unknown name
		{"lua", "doBar", statePartial},             // setPartial takes precedence over a named-error stub
		{"lua", "getPart", statePartial},           // setPartial without the name list
		{"lua", "getFoo", stateDone},               // Set takes precedence over setPartial
		{"opcodes-in", "0X14/game", stateDone},     // resolved constant
		{"opcodes-in", "0X96/game", stateNamedErr}, // body returns a named error
		{"opcodes-in", "0X1E/game", stateDone},     // case list
		{"opcodes-in", "0XAA/game", stateDone},
		{"opcodes-in", "0X14/cast", stateDone},            // mode from the function name
		{"opcodes-in", "0X14/account-manager", stateDone}, // switch inside if s.acctMgr…
		{"opcodes-in", "0X96/account-manager", stateAbsent},
		{"opcodes-in", "0X61/game", stateAbsent},
		{"opcodes-in", "0X31/game", stateAbsent}, // rawFight is not an opcode tag
		{"opcodes-in", "0X32/game", stateAbsent}, // tag dir
		{"opcodes-in", "0X33/game", stateAbsent},
		{"opcodes-in", "0X34/account-manager", stateDone}, // if body
		{"opcodes-in", "0X34/game", stateAbsent},
		{"opcodes-in", "0X35/game", stateDone}, // else is outside account-manager mode
		{"opcodes-in", "0X35/account-manager", stateAbsent},
		{"opcodes-in", "0X36/game", stateDone},            // if !acctMgr body belongs to game mode
		{"opcodes-in", "0X37/account-manager", stateDone}, // else branch of a negated condition
		{"opcodes-in", "0X38/account-manager", stateDone},
		{"opcodes-in", "0X36/account-manager", stateAbsent},
		{"opcodes-in", "0XFF/status", stateDone}, // tag msg.GetU8()
		{"opcodes-in", "0X39/status", stateAbsent},
		{"opcodes-in", "0XA0/game", stateDone},     // `case op == 0xNN`
		{"opcodes-in", "0XA1/game", stateNamedErr}, // equality case whose body returns a named error
		{"opcodes-in", "0X65/game", stateDone},     // range op >= A && op <= B
		{"opcodes-in", "0X66/game", stateDone},
		{"opcodes-in", "0X68/game", stateDone},
		{"opcodes-in", "0X69/game", stateAbsent}, // outside the range
		{"opcodes-in", "0XBE/game", stateDone},   // literal on the left and logical OR
		{"opcodes-in", "0XBF/game", stateDone},
		{"opcodes-in", "0X97/account-manager", stateDone}, // switch inside if s.acctMgr…
		{"opcodes-in", "0X97/game", stateAbsent},          // excluded from game mode
		{"opcodes-in", "0X20/game", stateAbsent},          // variable does not contain an opcode
		{"opcodes-in", "0X99/game", stateAbsent},          // commented-out case
		{"opcodes-in", "0X4A/game", stateDone},            // file name does not override function mode (hook_scan.go:298-304)
		{"opcodes-in", "0X4A/account-manager", stateAbsent},
		{"opcodes-in", "0X4B/cast", stateDone}, // "viewer" in function name maps to cast
		{"opcodes-out", "0x0A/ProtocolGame::sendFoo", stateDone},
		{"opcodes-out", "—/ProtocolGame::sendBar", stateDone},
		{"opcodes-out", "0x0A/ProtocolGame::sendEn", stateDone},    // English port marker
		{"opcodes-out", "0x0A/ProtocolGame::sendBaz", stateAbsent}, // reference outside a proto package
		{"opcodes-out", "0x0A/ProtocolGame::sendDoc", stateAbsent}, // only in doc.go
		{"opcodes-out", "0x14/ProtocolGame::login", stateDone},     // verified rejection sender
		{"opcodes-out", "0x16/ProtocolGame::login", stateAbsent},   // queue sender uses a different byte
		{"protocols", "ProtocolGame/0x0A", stateDone},
		{"protocols", "ProtocolLogin/0x01", stateAbsent},
		{"returnvalue", "RET_NOERROR", stateDone},
		{"returnvalue", "RET_NOTPOSSIBLE", stateAbsent},
		{"config", "serverName", stateDone},
		{"config", "ownerName", stateAbsent},
		{"config", "url", stateAbsent},
		{"sql", "accounts", stateDone}, // Go literal
		{"sql", "players", stateDone},  // .sql
		{"sql", "guilds", stateNamedErr},
		{"sql", "guild_kills", stateDone}, // Store INSERT with an external schema
		{"sql", "guild_wars", stateDone},  // SELECT assembled from pieces
		{"sql", "guild_ranks", stateAbsent},
		{"xml-groups", "data/actions/actions.xml", stateDone},
		{"xml-groups", "data/items/randomization.xml", stateDone}, // list of methods in an "Items::a, b, c;" marker
		{"xml-groups", "data/spells/spells.xml", stateAbsent},
		{"xml-groups", "data/npc/lib/*.xml (NPC XML modules)", stateAbsent}, // known loader missing from the fixture
		{"xml-groups", "data/XML/servers.xml", stateDone},                   // explicit marker takes precedence
		{"xml", "data/actions/actions.xml|actions/action", stateDone},
		{"xml", "data/actions/actions.xml|actions/nunca", statePending},
		{"xml", "data/spells/spells.xml|spells/spell", stateAbsent},
		{"lua-lib", "getPlayerStorage", statePending}, // fixture lacks the shared loader
		{"admin-manager", "AP_MSG_LOGIN", statePending},
	}
	for _, c := range cases {
		if got := g.state(c.sec, Row{Key: c.key}); got != c.want {
			t.Errorf("%s %q = %q, want %q", c.sec, c.key, got, c.want)
		}
	}
	if g.parseErr != 0 {
		t.Errorf("failed to parse %d fixture files", g.parseErr)
	}
}

func TestHasPkgLitStrictPackageDir(t *testing.T) {
	g := newGoIndex("")
	g.fileLits["items/sub/nested.go"] = map[string]bool{"blocksolid": true}
	g.fileLits["other/items.go"] = map[string]bool{"blocksolid": true}
	if g.hasPkgLit("items", "blocksolid") {
		t.Fatal("hasPkgLit should exclude subdirectories and other packages")
	}
	g.fileLits["items/attrs.go"] = map[string]bool{"blocksolid": true}
	if !g.hasPkgLit("items", "blocksolid") {
		t.Fatal("hasPkgLit should find a direct file in the items package")
	}
}

func TestPortaSymbols(t *testing.T) {
	got := portaSymbols("src/items.cpp Items::loadFromXml, parseItemNode, parseRandomizationBlock; Weapons::Weapons/clear/getEvent. Foo::bar (Baz::q)")
	want := []string{"Items::loadFromXml", "Items::parseItemNode", "Items::parseRandomizationBlock",
		"Weapons::Weapons", "Weapons::clear", "Weapons::getEvent", "Foo::bar", "Baz::q"}
	var s []string
	for _, p := range got {
		s = append(s, p[0]+"::"+p[1])
	}
	if strings.Join(s, " ") != strings.Join(want, " ") {
		t.Errorf("portaSymbols = %v, want %v", s, want)
	}
}

// Go port headers can span lines and list Class::{a,b,c}. send* is a wildcard and cannot prove a named symbol.
func TestPortaSymbolsBraces(t *testing.T) {
	got := portaSymbols("src/protocolgame.cpp ProtocolGame::{send*, canSee, AddCreature,  AddMagicEffect}; src/networkmessage.cpp NetworkMessage::{putItem,putItemId}; src/const.h fluidMap")
	var s []string
	for _, p := range got {
		s = append(s, p[0]+"::"+p[1])
	}
	want := "ProtocolGame::canSee ProtocolGame::AddCreature ProtocolGame::AddMagicEffect NetworkMessage::putItem NetworkMessage::putItemId"
	if strings.Join(s, " ") != want {
		t.Errorf("portaSymbols = %v, want %s", s, want)
	}
}

// forceSlowConnectionsToDisconnect is read and referenced (connection.cpp:496), but its effect is unreachable.
func TestItemAbsorbMatrix(t *testing.T) {
	g := newGoIndex("")
	g.loaded = true
	g.symbols["Items::loadFromXml"] = []string{"items/loadxml.go"}
	g.fileLits["items/loadxml.go"] = map[string]bool{"absorbpercent": true, "all": true, "poison": true, "magic": true}
	const path = "data/items/items.xml|items/item/attribute[key="
	for attr, want := range map[string]string{
		"absorbPercentAll": stateDone, "absorbPercentPoison": stateDone,
		"absorbPercentEarth": statePending, "absorbPercentMagic": statePending,
	} {
		if got := g.state("xml", Row{Key: path + attr + "]"}); got != want {
			t.Errorf("%s = %s, want %s", attr, got, want)
		}
	}
}

func TestAuditedItemAttributesMatrix(t *testing.T) {
	g := newGoIndex("")
	g.loaded = true
	g.symbols["Items::loadFromXml"] = []string{"items/loadxml.go"}
	lits := make(map[string]bool)
	g.fileLits["items/loadxml.go"] = lits
	const path = "data/items/items.xml|items/item/attribute[key="
	for _, attr := range auditedItemAttributes {
		row := Row{Key: path + attr + "]"}
		if got := g.state("xml", row); got != statePending {
			t.Errorf("without a loader literal, %s = %s, want pending", attr, got)
		}
		lits[attr] = true
		if got := g.state("xml", row); got != stateDone {
			t.Errorf("%s = %s, want %s", attr, got, stateDone)
		}
	}
	lits["skillfish"] = true
	for _, key := range []string{path + "skillFish]", "data/items/items.xml|items/other/attribute[key=armor]"} {
		if got := g.state("xml", Row{Key: key}); got != statePending {
			t.Errorf("%s = %s, want pending", key, got)
		}
	}
}

func TestAuditedMonsterXMLMatrix(t *testing.T) {
	g := newGoIndex("")
	g.loaded = true
	const loader = "datapack/monsters_monster.go"
	g.symbols["Monsters::loadMonster"] = []string{loader}
	g.fileLits[loader] = map[string]bool{"attack": true, "element": true, "loot": true}
	const stock = "data/monster/**/*.xml (monster files)|"
	const mods = "mods/monster/**/*.xml (mod monsters)|"
	check := func(key, want string) {
		t.Helper()
		if got := g.state("xml", Row{Key: key}); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}

	check(stock+"monster/attacks/attribute[key=areaEffect]", stateDone)
	check(stock+"monster/elements/elemetn", stateDone)
	check(stock+"monster/defenses/attribute[key=areaEffect]", statePending)
	check(mods+"monster/elements/elemetn", statePending)
	for _, group := range []string{stock, mods} {
		check(group+"monster/loot/item", statePending)
	}
	g.symbols["Monsters::loadLoot"] = []string{"datapack/monsters_loot.go"}
	for _, group := range []string{stock, mods} {
		check(group+"monster/loot/item", stateDone)
		check(group+"monster/loot/other/item", statePending)
	}
}

func TestAuditedWeaponXMLMatrix(t *testing.T) {
	g := newGoIndex("")
	g.loaded = true
	const loader = "script/weapons.go"
	g.symbols["Weapons::getEvent"] = []string{loader}
	lits := map[string]bool{"melee": true, "distance": true, "wand": true, "type": true}
	g.fileLits[loader] = lits
	vocations := map[string]bool{}
	g.fileLits["datapack/vocations.go"] = vocations
	check := func(path, want string) {
		t.Helper()
		if got := g.state("xml", Row{Key: "data/weapons/weapons.xml|weapons/" + path}); got != want {
			t.Errorf("%s = %s, want %s", path, got, want)
		}
	}

	for _, kind := range []string{"distance", "melee", "wand"} {
		path := kind + "/vocation"
		delete(vocations, "vocation")
		check(path, statePending)
		vocations["vocation"] = true
		check(path, stateDone)
		delete(lits, kind)
		check(path, statePending)
		lits[kind] = true
	}
	for _, element := range []string{"death", "earth", "energy", "fire", "ice"} {
		path := "wand[type=" + element + "]"
		check(path, statePending)
		g.combatTypes[element] = true
		check(path, stateDone)
	}
	for _, element := range []string{"earth", "energy", "fire", "ice"} {
		check("distance[type="+element+"]", stateDone)
	}
	check("distance[type=death]", statePending)
	delete(lits, "distance")
	check("distance[type=energy]", statePending)
	lits["distance"] = true
	delete(lits, "type")
	check("wand[type=energy]", statePending)
	check("distance[type=energy]", statePending)
	lits["type"] = true
	g.combatTypes["physical"] = true
	check("wand[type=physical]", statePending)
	check("distance[type=physical]", statePending)
	check("ammo/vocation", statePending)

	delete(g.combatTypes, "ice")
	delete(g.combatTypes, "death")
	const table = "tools/names_gen.go"
	source := `package tools
var combatTypeNames = []struct{ name string; value int }{{"ice", 1}}
var shootEffectNames = []struct{ name string; value int }{{"death", 2}}
`
	file, err := parser.ParseFile(token.NewFileSet(), table, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	g.scanFile(table, "tools", file, nil)
	check("wand[type=ice]", stateDone)
	check("wand[type=death]", statePending)
}

func TestAuditedMovementSpellAndModXMLMatrix(t *testing.T) {
	g := newGoIndex("")
	g.loaded = true
	g.symbols["MoveEvents::registerEvent"] = []string{"script/movement.go"}
	g.symbols["Spells::registerEvent"] = []string{"script/spells.go"}
	g.symbols["ScriptManager::loadMods"] = []string{"script/scriptmanager.go"}
	g.fileLits["script/movement.go"] = map[string]bool{"equip": true}
	g.fileLits["script/spells.go"] = map[string]bool{"conjure": true, "instant": true, "rune": true}
	check := func(key, want string) {
		t.Helper()
		if got := g.state("xml", Row{Key: key}); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}

	const move = "data/movements/movements.xml|movements/movevent/vocation"
	const spells = "data/spells/spells.xml|spells/"
	const mods = "mods/*.xml (mods)|mod/"
	check(move, statePending)
	for _, kind := range []string{"conjure", "instant", "rune"} {
		check(spells+kind+"/vocation", statePending)
	}
	g.fileLits["datapack/vocations.go"] = map[string]bool{"vocation": true}
	check(move, stateDone)
	for _, kind := range []string{"conjure", "instant", "rune"} {
		check(spells+kind+"/vocation", stateDone)
	}
	check(spells+"other/vocation", statePending)
	check(mods+"action", statePending)
	g.symbols["Actions::registerEvent"] = []string{"script/actions.go"}
	g.fileLits["script/actions.go"] = map[string]bool{"action": true}
	for _, kind := range []string{"action", "instant", "rune"} {
		check(mods+kind, stateDone)
	}
	check(mods+"conjure", statePending)
	delete(g.fileLits["script/spells.go"], "rune")
	check(spells+"rune/vocation", statePending)
	check(mods+"rune", statePending)
}

func TestConfigDistRequiresVerifiedBindings(t *testing.T) {
	g := newGoIndex("")
	g.loaded = true
	g.luaImpl["getConfigValue"] = true
	for _, bindings := range configDistBindings {
		for _, binding := range bindings {
			g.luaImpl[binding] = true
		}
	}
	for _, key := range []string{"advancedFragList", "deathLostPercent", "displayGamemastersWithOnlineCommand", "idleKickTime", "idleWarningTime", "loginMessage", "maxDeathRecords", "reportsExpirationAfterReads", "truncateLogsOnStartup"} {
		if state := g.state("config-dist", Row{Key: key}); state != stateDone {
			t.Errorf("%s: %s", key, state)
		}
	}
	delete(g.luaImpl, "doPlayerPopupFYI")
	for _, key := range []string{"advancedFragList", "unverifiedDistKey"} {
		if state := g.state("config-dist", Row{Key: key}); state != statePending {
			t.Errorf("%s: %s", key, state)
		}
	}
	delete(g.luaImpl, "getConfigValue")
	if state := g.state("config-dist", Row{Key: "loginMessage"}); state != statePending {
		t.Errorf("loginMessage without getConfigValue: %s", state)
	}
}

func TestConfigEnumUses(t *testing.T) {
	needSrc(t)
	secs, _, err := buildAll(srcRoot(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range secs {
		if s.ID != "config" {
			continue
		}
		for _, r := range s.Rows {
			if r.Key == "forceSlowConnectionsToDisconnect" {
				if got := r.Cols[len(r.Cols)-3]; !strings.HasPrefix(got, "1 (src/connection.cpp:496) — **read, effect unreachable**") {
					t.Errorf("forceSlowConnectionsToDisconnect uses = %q", got)
				}
				return
			}
		}
	}
	t.Error("forceSlowConnectionsToDisconnect key missing")
}

// weapons.xml belongs to World + Lua. The other test cases belong to Data.
func TestXMLOwners(t *testing.T) {
	needSrc(t)
	secs, _, err := buildAll(srcRoot(), "")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range secs {
		if s.ID != "xml" && s.ID != "xml-groups" {
			continue
		}
		own := len(s.Header) - 2 // Area column, before Status
		for _, r := range s.Rows {
			want := "Data"
			if strings.HasPrefix(r.Key, "data/weapons/weapons.xml") {
				want = "World + Lua"
				n++
			}
			if r.Cols[own] != want {
				t.Errorf("%s %q: owner %q, want %q", s.ID, r.Key, r.Cols[own], want)
			}
		}
	}
	if n == 0 {
		t.Fatal("no weapons.xml row")
	}
}

func TestParseReasons(t *testing.T) {
	txt := "# comment\n\ndeviation:security\ta\tk1; k2; *\treason A\tref A\npending:verification\ta\tk3\treason B\tref B\ndeviation:Go limitation\tb\tx\treason C\tref C\n"
	got, err := parseReasons(txt)
	if err != nil {
		t.Fatal(err)
	}
	a := got["a"]
	if len(a) != 2 || a[0].ID != "D1" || a[1].ID != "P1" || got["b"][0].ID != "D2" {
		t.Fatalf("ids: %+v", got)
	}
	if !a[0].Whole || len(a[0].Keys) != 2 || a[0].Detail != "security" || a[1].label() != "pending (verification)" {
		t.Errorf("fields: %+v", a)
	}
	for _, bad := range []string{
		"deviation:x\ta\tk\treason\n", // four fields
		"deviation:x\ta\tk\t\tref\n",  // empty reason
		"deviation\ta\tk\tm\tr\n",     // no category
		"unknown:x\ta\tk\tm\tr\n",     // unknown kind
		"pending: \ta\tk\tm\tr\n",     // empty batch
	} {
		if _, err := parseReasons(bad); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestApplyReasonsOrphans(t *testing.T) {
	secs := []*Section{{ID: "a", Rows: []Row{{Key: "k1"}, {Key: "k2"}}}}
	if err := applyReasons(secs, "deviation:security\ta\tk1; *\tm\tr\n"); err != nil || len(secs[0].Reasons) != 1 {
		t.Fatalf("valid reason: %v %+v", err, secs[0].Reasons)
	}
	if err := applyReasons(secs, "deviation:security\ta\tk9\tm\tr\n"); err == nil {
		t.Error("a nonexistent key should fail")
	}
	if err := applyReasons(secs, "deviation:security\tz\tk1\tm\tr\n"); err == nil {
		t.Error("a nonexistent section should fail")
	}
}

func TestReasonIndex(t *testing.T) {
	section := &Section{
		ID:    "example",
		Title: "Example family",
		Reasons: []Reason{
			{ID: "D1", Kind: "deviation", Detail: "bug", Keys: []string{"example"}},
			{ID: "P1", Kind: "pending", Detail: "example", Whole: true},
		},
	}
	var index bytes.Buffer
	renderReasonIndex(&index, []*Section{section})
	want := "## Reasons for deviations and pending work\n\n" +
		"| ID | Type | Family |\n|---|---|---|\n" +
		"| D1 | deviation (bug) | [Example family](#example) |\n" +
		"| P1 | pending (example) | [Example family](#example) |\n\n"
	if got := index.String(); got != want {
		t.Fatalf("reason index = %q, want %q", got, want)
	}
}

// Reasons resolve against the original source and appear in the matrix without changing row statuses.
func TestReasonsRendered(t *testing.T) {
	needSrc(t)
	secs, lua, err := buildAll(srcRoot(), filepath.Join("..", "..", "internal"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(render(secs, lua, filepath.Join("..", "..", "internal")))
	for _, want := range []string{
		"## Reasons for deviations and pending work",
		"projects only recognized player tokens",
		"preserves the stored list without lookup queries",
		"still removes uninvited occupants when confirming a guest or sub-owner list",
		"TestHouseWindowUnchangedSubmissionRechecksOccupants",
		"checks name selectors against the eligible characters",
		"House actions houseSell and houseKick resolve the supplied selector",
		"getCreatureByName, getPlayerByNameWildcard, or getPlayerGUIDByName receives a talk-action argument",
		"Cast login resolves the name among active casts",
		"`getIpByName`<br>`getAccountIdByName`<br>`getAccountByName` | For offline account and last-IP lookups by character name",
		"TestPlayerAccountLookupsByNameAndGUID",
		"| D1 | deviation (security) |",
		"`0X82/game`<br>`0X83/game`<br>`0X84/game`", "family-wide policy",
		"networkmessage.h:52-59",
		"mysqlEndpoint", "Tile::nullTile", "char motd[1300]", "`global_storage`",
		"stored in the prototype constants", "finite Lua script", "`doTeleportThing`", "(uint)atoi", "MYSQL_TCP_PORT",
		"`data/XML/vocations.xml\\|vocations/vocation/formula`",
		"= **399** registrations.",
		"| guild_kills | 4 | 4 | schemas/mysql.sql:362 | schemas/sqlite.sql:159 | — | Database | implemented |",
		"| 0x6A | ProtocolGame::sendCreatureEmblem | src/protocolgame.cpp:1720 | 1 | Network | implemented |",
		"| 0x6C | ProtocolGame::sendCreatureEmblem (via RemoveTileItem) | src/protocolgame.cpp:1719 | 1 | Network | implemented |",
		"| 0x7A | ProtocolGame::sendShop | src/protocolgame.cpp:2004 | 1 | Network | implemented |",
		"| 0x7B | ProtocolGame::sendGoods | src/protocolgame.cpp:2029 | 1 | Network | implemented |",
		"| 0x7C | ProtocolGame::sendCloseShop | src/protocolgame.cpp:2019 | 1 | Network | implemented |",
		"| 0x7D | ProtocolGame::sendTradeItemRequest | src/protocolgame.cpp:2100 | 1 | Network | implemented |",
		"| 0x7E | ProtocolGame::sendTradeItemRequest | src/protocolgame.cpp:2102 | 1 | Network | implemented |",
		"| 0x7F | ProtocolGame::sendCloseTrade | src/protocolgame.cpp:2126 | 1 | Network | implemented |",
		"| data/npc/lib/*.xml (NPC XML modules) | 3 | 17 | Data | implemented |",
		"| data/npc/lib/*.xml (NPC XML modules) | interaction/itemlist/item | 31 | 1 | buyprice, id, keywords, name, pname, sellprice, subtype | data/npc/lib/merchant.xml:6 | Data | implemented |",
		"| D40 | deviation (crash) | `data/npc/*.xml (NPC files)\\|npc/interaction/include` |",
		"| D41 | deviation (technical limitation) | family-wide policy |",
		"| D42 | deviation (security) | `0X96/game` | For public speech SPEAK_SAY (0x01)",
		"| D43 | deviation (crash) | `npc.openShopWindow` |",
		"| D44 | deviation (security) | `accounts` | When validating a plain-text recovery key in SQLite, Go compares %",
		"| D45 | deviation (security) | `accounts` | When validating a recovery key in SQLite or MySQL, Go",
		"| D46 | deviation (technical limitation) | `ProtocolManager/0xFD` | During >> Opening logs",
		"The effect on the original binary was not measured.",
		"| D47 | deviation (crash) | `doCreateItemEx`<br>`doDecayItem` | When decay starts immediately for an item in VirtualCylinder",
		"zero time remaining, a decayable type and non-null decayTo",
		"| D48 | deviation (crash) | `data/actions/actions.xml\\|actions/action` | When copying a native Action",
		"| D49 | deviation (crash) | `data/actions/actions.xml\\|actions/action` | In custom XML, the first ID",
		"| D50 | deviation (bug) | `setCombatCallback` | After reload",
		"| D51 | deviation (security) | `getThing` | While loading OTBM",
		"| D52 | deviation (security) | `players` | When loading `players.conditions`, Go",
		"| D53 | deviation (robustness) | `doCleanMap` | During trash cleanup, r3777",
		"| D54 | deviation (security) | `player_spells`<br>`player_storage`<br>`guild_invites`<br>`account_viplist`<br>`player_viplist` |",
		"| D55 | deviation (bug) | `player_spells`<br>`guild_invites`<br>`account_viplist`<br>`player_viplist` |",
		"| D56 | deviation (state preservation) | `0X14/game` | On player logout and SIGQUIT kick, onLogout precedes save",
		"| D57 | deviation (robustness) | `data/raids/raids.xml\\|raids` | On shutdown",
		"| D58 | deviation (security) | `0XE7/game` | When moderating an offline character",
		"| D59 | deviation (crash) | `getAccountByAccountId` | C++ initializes a std::string with a null",
		"| D60 | deviation (security) | `mods/*.xml (mods)\\|mod` | When mods reload, C++",
		"| D61 | deviation (security) | `doPlayerSetSkillLevel` | C++ indexes the skill array without checking",
		"| D62 | deviation (security) | `ProtocolLogin/0x01`<br>`ProtocolStatus/0xFF` | Go caps each history at",
		"| D63 | deviation (technical limitation) | `loadmodlib` | A library compilation syntax",
		"| D64 | deviation (robustness) | `loadmodlib`<br>`errors` | When the library is",
		"| D65 | deviation (robustness) | `dodirectory` | Go resolves paths relative to the effective dataDir",
		"The configured dataDir root may be a link, as at boot.",
		"Links and junctions below that root are rejected.",
		"TestLoadDataDirectoryRejectsLinks",
		"TestBootLoadDirectoryOrderAndFiltering",
		"the LoggingOut guard defers focus handling in NpcHandler.isInRange and NpcHandler.onWalkAway",
		"TestNPCThinkWhilePlayerIsDeparting",
		"`getPlayerSkillLevel`<br>`getCreatureMaxHealth`<br>`getCreatureMaxMana`<br>`getPlayerSoul` | Go supports the optional modifier flags introduced in r3884.",
		"Only explicit Lua false selects the effective level.",
		"TestPlayerModifierFlags",
		"| deviation (bug) | `getTownTemplePosition` | Go reads the town ID from argument 1",
		"TestGetTownTemplePositionReturnsPositionOrFalse",
		"r3777 checks the whole decay bucket in one tick. Go checks up to 4096 items per pass",
		"TestDecayYieldsBetweenBatches",
		"src/protocolgame.cpp:918–919,1640–1650",
		"The `players.conditions` header",
		"EOF between tags following a complete value and duplicate body TICKS were verified only for ATTRIBUTES",
		"| D161 | deviation (security) |",
		"| D162 | deviation (security) |",
		"| D163 | deviation (bug) |",
		"| D164 | deviation (security) |",
		"| D165 | deviation (robustness) |",
		"| D166 | deviation (security) |",
		"| D167 | deviation (technical limitation) |",
		"| D168 | deviation (bug) |",
		"| D169 | deviation (performance) |",
		"| D170 | deviation (bug) |",
		"| D171 | deviation (bug) |",
		"| D172 | deviation (bug) |",
		"| D173 | deviation (bug) |",
		"| D174 | deviation (security) |",
		"| D175 | deviation (bug) |",
		"| D176 | deviation (bug) |",
		"| D177 | deviation (bug) |",
		"| D178 | deviation (robustness) |",
		"| D179 | deviation (security) |",
		"| D180 | deviation (security) |",
		"| D181 | deviation (security) |",
		"| D182 | deviation (bug) |",
		"| D183 | deviation (bug) |",
		"| D184 | deviation (security) |",
		"| D185 | deviation (bug) |",
		"| D186 | deviation (bug) |",
		"| D187 | deviation (robustness) |",
		"| D188 | deviation (bug) |",
		"| D189 | deviation (bug) |",
		"| D190 | deviation (bug) |",
		"| D191 | deviation (bug) |",
		"| D192 | deviation (security) |",
		"| D193 | deviation (technical limitation) |",
		"| D194 | deviation (performance) |",
		"| D195 | deviation (robustness) |",
		"| D196 | deviation (bug) |",
		"| D197 | deviation (bug) |",
		"| D198 | deviation (bug) |",
		"| D199 | deviation (bug) |",
		"| D200 | deviation (performance) |",
		"| D201 | deviation (bug) |",
		"| D202 | deviation (bug) |",
		"| D203 | deviation (bug) |",
		"| D204 | deviation (bug) |",
		"| D205 | deviation (bug) |",
		"| D206 | deviation (bug) |",
		"| D207 | deviation (security) |",
		"| D208 | deviation (bug) |",
		"| D209 | deviation (bug) |",
		"| D210 | deviation (bug) |",
		"| D211 | deviation (bug) |",
		"| D212 | deviation (bug) |",
		"| D213 | deviation (security) |",
		"| D214 | deviation (bug) |",
		"| D215 | deviation (bug) |",
		"| D216 | deviation (bug) |",
		"| D217 | deviation (robustness) |",
		"| D218 | deviation (bug) |",
		"| D219 | deviation (bug) |",
		"| D220 | deviation (bug) |",
		"| D221 | deviation (bug) |",
		"| D222 | deviation (bug) |",
		"| D223 | deviation (bug) |",
		"| D224 | deviation (bug) |",
		"| D225 | deviation (bug) |",
		"| D226 | deviation (security) |",
		"| D227 | deviation (bug) |",
		"| D228 | deviation (robustness) |",
		"| D229 | deviation (performance) |",
		"| D230 | deviation (bug) |",
		"| D231 | deviation (bug) |",
		"| D232 | deviation (security) |",
		"| D233 | deviation (performance) |",
		"| D234 | deviation (performance) |",
		"| D235 | deviation (bug) |",
		"| D236 | deviation (performance) |",
		"| D237 | deviation (bug) |",
		"| D238 | deviation (robustness) |",
		"| D239 | deviation (security) |",
		"| D240 | deviation (security) |",
		"| D241 | deviation (bug) |",
		"| D242 | deviation (bug) |",
		"| D243 | deviation (bug) |",
		"| D244 | deviation (bug) |",
		"| D245 | deviation (bug) |",
		"| D246 | deviation (bug) |",
		"| D247 | deviation (bug) |",
		"| D248 | deviation (bug) |",
		"| D249 | deviation (bug) |",
		"| D250 | deviation (robustness) |",
		"| D251 | deviation (bug) |",
		"| D252 | deviation (bug) |",
		"| D253 | deviation (bug) |",
		"| D254 | deviation (bug) |",
		"| D255 | deviation (bug) |",
		"| D256 | deviation (bug) |",
		"| D257 | deviation (bug) |",
		"| D258 | deviation (bug) |",
		"| D259 | deviation (bug) |",
		"| D260 | deviation (bug) |",
		"| D261 | deviation (bug) |",
		"| D262 | deviation (bug) |",
		"| D263 | deviation (bug) |",
		"| D264 | deviation (performance) |",
		"| D265 | deviation (robustness) |",
		"| D266 | deviation (bug) |",
		"| D267 | deviation (bug) |",
		"| D268 | deviation (bug) | `0X78/game` |",
		"| D269 | deviation (bug) | `0X78/game` |",
		"| D286 | deviation (robustness) | `players`<br>`player_items`<br>`player_depotitems` |",
		"| D287 | deviation (performance) | `houseRentPeriod` |",
		"| D288 | deviation (robustness) | `src/admin.h/CMD_OPEN_SERVER` |",
		"| D289 | deviation (robustness) | `src/admin.h/CMD_PAY_HOUSES` |",
		"| D290 | deviation (robustness) | `players`<br>`houses`<br>`player_depotitems` |",
		"| D291 | deviation (robustness) | `houses`<br>`house_lists`<br>`player_depotitems` |",
		"| D292 | deviation (robustness) | `houses`<br>`house_lists`<br>`tiles`<br>`tile_items`<br>`house_data` |",
		"| D293 | deviation (robustness) | `houses`<br>`tiles`<br>`tile_items`<br>`house_data`<br>`player_depotitems` |",
		"| D294 | deviation (robustness) | `tiles`<br>`tile_items` |",
		"| D295 | deviation (state preservation) | `ProtocolGame/0x0A` |",
		"| D296 | deviation (security) | `ProtocolGame/0x0A` |",
		"| D297 | deviation (robustness) | `0x14/ProtocolGame::login` |",
		"| D298 | deviation (bug) | `0XE7/game` |",
		"internal/world/manager_state.go:99-145",
		"sessions with ACTION_STATEMENT outside Account Manager mode. Speech received before promotion cannot be reported.",
		"If permission is lost, the text is released, while previously seen IDs remain in the fixed 8 KiB bitset (p.seenStatementIDs) until session end. | src/protocolgame.cpp:2945-2946; src/game.cpp:5207-5213,5247-5258",
		"| D299 | deviation (bug) | `globalSaveEnabled`<br>`globalSaveHour`<br>`globalSaveMinute` |",
		"| D300 | deviation (security) | `0X7F/game` |",
		"| D301 | deviation (security) | `doPlayerTransferMoneyTo` |",
		"| D302 | deviation (security) | `doPlayerSwitchSaving` |",
		"| D303 | deviation (security) | `players`<br>`player_items` |",
		"Direct SQL changes require relogging to update session guards.",
		"| D304 | deviation (bug) | `data/monster/**/*.xml (monster files)\\|monster/attacks/attack`<br>`data/monster/**/*.xml (monster files)\\|monster/defenses/defense` |",
		"| D305 | deviation (bug) | `data/monster/**/*.xml (monster files)\\|monster/summons/summon` |",
		"| D306 | deviation (bug) | `data/npc/*.xml (NPC files)\\|npc/interaction` |",
		"| D315 | deviation (robustness) | `0X8A/game` |",
		"internal/world/natives_house.go:208-211,221",
		"TestHouseListClockStepBack",
		"| D316 | deviation (robustness) | `0X9A/game`<br>`0XDC/game` |",
		"TestNameMissReusesASCIICase",
		"| D319 | deviation (bug) | `0XFF/status` |",
		"internal/protostatus/status.go:155-166,337-343,345-374,456-466",
		"TestStatusStringWithoutPlayersFits",
		"| D320 | deviation (bug) | `0x21/Status::getInfo`<br>`0x22/Status::getInfo`<br>`0x23/Status::getInfo` |",
		"src/status.cpp:255-269,271-289",
		"internal/protostatus/status.go:416-417,433-451",
		"TestStatusGetInfoKeepsOpcode21",
		"| D327 | deviation (bug) | `src/manager.h/MP_MSG_USERS`<br>`src/manager.h/MP_MSG_CHAT_LIST`<br>`src/manager.h/MP_MSG_CHAT_USERS` |",
		"internal/protomanager/manager.go:332-340,381-391,427-434",
		"sendChatList",
		"openChannel",
		"TestManagerChatListFitsFrame",
		"TestManagerChannelUsersFitFrame",
		"| D331 | deviation (bug) | `0X96/account-manager` |",
		"| D332 | deviation (bug) | `houses`<br>`house_auctions` |",
		"src/iomapserialize.cpp:70-71",
		"internal/world/house_rent.go:279",
		"| D333 | deviation (bug) | `houses`<br>`house_auctions` |",
		"| D338 | deviation (bug) | `doSaveServer` |",
		"TestDoSaveServerSelectsPlayerSaveMode |",
		"| D340 | deviation (identity) | `motd` |",
		"TestConfigTemplateSetsOTZIdentity",
		"TestDefaultMotdMatchesAcrossDatabaseSeeds",
		"| D341 | deviation (robustness) | `ProtocolGame/0x0A`<br>`ProtocolLogin/0x01` |",
		"TestClientEncodingDistributionUsesLatin1",
		"| D355 | deviation (bug) | `ProtocolGame/0x0A` |",
		"TestAuthenticateWorldCharacterPinsAdmissionIdentity",
		"| D343 | deviation (robustness) | `sqlFile` |",
		"src/databasesqlite.cpp:41-42",
		"| D344 | deviation (performance) | `doReloadInfo` |",
		"src/game.cpp:6239-6249,6258-6259",
		"| D352 | deviation (bug) | `doReloadInfo` |",
		"| D353 | deviation (bug) | `doPlayerRemoveMoney` |",
		"TestRemoveMoneyPreservesReservedCoins",
		"TestRemoveMoneyRefusedChangePreservesAllCoins",
		"internal/script/luaapi_world.go:610-612",
		"src/game.cpp:6072-6102,6239-6249,6274-6275",
		"internal/world/game_state.go:499-505,512-516,561-563,587-602",
		"TestReloadAllUsesRegularPartsResult",
		"| D351 | deviation (bug) | `house_data`<br>`tiles`<br>`tile_items`<br>`player_depotitems` |",
		"src/iomapserialize.cpp:557-628,825-847",
		"| D369 | deviation (robustness) | `account_viplist` |",
		"| D370 | deviation (compatibility) | `getCreatureStorage`<br>`doCreatureSetStorage`<br>`getStorage`<br>`doSetStorage` |",
		"Too many connection attempts from your IP address",
		"forbidden connection attempt",
		"oversized message",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("MATRIX is missing %q", want)
		}
	}
	// Resolved pending work and superseded deviations stay out of the matrix.
	for _, obsolete := range []string{"ConditionInvisible", "__tfs_pow", "glibc 2.44", "Go writes the integer.", "Door::getAccessList dereferences", "the removed parentless item fails CanDecay and cannot enter the queue", "interpret wildcard characters", "internal/persist/persist.go:182–191", "at the start of the transaction", "ids.combats"} {
		if strings.Contains(md, obsolete) {
			t.Errorf("MATRIX contains a superseded record: %q", obsolete)
		}
	}
	if strings.Contains(md, "internal/world/house_rent.go:227,240") {
		t.Error("MATRIX still references stale internal/world/house_rent.go:227,240")
	}
	for _, stale := range []string{
		"internal/world/natives_house.go:192-215",
		"internal/protostatus/status.go:141-152,192-212",
		"internal/protostatus/status.go:286-302",
		"internal/protomanager/manager.go:324-331;",
	} {
		if strings.Contains(md, stale) {
			t.Errorf("MATRIX still references stale %s", stale)
		}
	}
	n := map[string]int{}
	for _, s := range secs {
		for _, r := range s.Reasons {
			n[r.Kind]++
		}
	}
	const wantDeviations = 394
	if n["deviation"] != wantDeviations || n["pending"] != 0 {
		t.Errorf("got %d deviations and %d pending reasons, want %d and 0", n["deviation"], n["pending"], wantDeviations)
	}
	// The reason leaves the status of 0x82 as determined by the detector.
	if strings.Contains(md, "| 0x82 | game | parseUseItem | src/protocolgame.cpp:761 | src/protocolgame.cpp:1325 | Network | implemented |") == false {
		t.Error("the 0x82 row should remain implemented")
	}
}

// Every original Lua registration belongs to a section: luascript.cpp (lua) or a LuaInterface subclass
// (lua-extra). This test detects lua_register, luaL_register, lua_pushcfunction, and lua_pushcclosure
// anywhere on a line outside those known sources.
var reLuaRegForms = regexp.MustCompile(`\b(lua_register|luaL_register|lua_pushcfunction|lua_pushcclosure)\(`)

// countLuaRegistrations counts registration forms outside comments and #define lines.
func countLuaRegistrations(lines []string) int {
	n := 0
	for _, l := range lines {
		if s := strings.TrimSpace(l); strings.HasPrefix(s, "#define") {
			continue
		}
		if i := strings.Index(l, "//"); i >= 0 {
			l = l[:i]
		}
		if reLuaRegForms.MatchString(l) {
			n++
		}
	}
	return n
}

func TestLuaRegistrationGuardForms(t *testing.T) {
	for _, c := range []struct {
		line string
		want int
	}{
		{"\tlua_register(m_luaState, \"a\", f);", 1},
		{"inline void f() { lua_register(L, \"a\", g); }", 1}, // after the start of the line
		{"\tluaL_register(L, \"t\", tbl);", 1},
		{"\tlua_pushcfunction(L, f); lua_setglobal(L, \"a\");", 1}, // another registration form
		{"\tlua_pushcclosure(L, f, 0);", 1},
		{"\t// lua_register(L, \"a\", f);", 0},      // comment
		{"\tx(); // lua_register(L, \"a\", f);", 0}, // end-of-line comment
		{"#define luaL_register(L, n, l) foo", 0},   // compatibility macro
		{"\tmy_lua_register(L);", 0},                // different identifier
	} {
		if got := countLuaRegistrations([]string{c.line}); got != c.want {
			t.Errorf("%q: %d, want %d", c.line, got, c.want)
		}
	}
}

func TestLuaRegistrationSources(t *testing.T) {
	needSrc(t)
	root := srcRoot()
	n := 0
	for _, rel := range listFiles(root, "src", ".cpp", ".h") {
		if rel == "src/luascript.cpp" || rel == "src/luascript.h" {
			continue
		}
		f, err := readLines(root, rel)
		if err != nil {
			t.Fatal(err)
		}
		n += countLuaRegistrations(f.Lines)
	}
	extra, err := buildLuaExtra(root)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(extra.Rows) {
		t.Errorf("found %d registrations outside luascript.cpp and %d lua-extra rows: check for an unhandled source", n, len(extra.Rows))
	}
	npc, movement := 0, 0
	for _, r := range extra.Rows {
		switch {
		case strings.HasPrefix(r.Key, "npc.") && strings.HasPrefix(r.Cols[3], "src/npc.cpp:"):
			npc++
		case r.Key == "movements.callFunction" && strings.HasPrefix(r.Cols[3], "src/movement.cpp:"):
			movement++
		}
	}
	if npc != 13 || movement != 1 || len(extra.Rows) != npc+movement {
		t.Errorf("lua-extra: got %d NpcScript and %d MoveEventScript registrations in %d rows, want 13 + 1", npc, movement, len(extra.Rows))
	}
}

func TestSQLNoteLoadPlayerMatchesD232(t *testing.T) {
	needSrc(t)
	sec, err := buildSQL(srcRoot())
	if err != nil {
		t.Fatal(err)
	}
	var note string
	for _, n := range sec.Notes {
		if strings.Contains(n, "`LoadPlayer`") {
			note = n
			break
		}
	}
	if note == "" {
		t.Fatal("buildSQL is missing the LoadPlayer note")
	}
	for _, want := range []string{
		"`accountNameLookup`", "`sqliteLikeLiteral`", "`LoadPlayer`",
		"ASCII case-insensitive equality", "rejects ambiguous matches", "binds admission to its GUID",
		"D232", "D355", "src/iologindata.cpp:232–272,380–391", "src/databasesqlite.cpp:149–169",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("LoadPlayer SQL note is missing %q: %s", want, note)
		}
	}
	for _, bad := range []string{"interpret wildcard characters"} {
		if strings.Contains(note, bad) {
			t.Errorf("LoadPlayer SQL note contains superseded text %q: %s", bad, note)
		}
	}
	if fixedLine := regexp.MustCompile(`internal/persist/[\w/]+\.go:\d+`).FindString(note); fixedLine != "" {
		t.Errorf("LoadPlayer SQL note pins a Go line number in %q", fixedLine)
	}
}

func TestASTDetectionWithoutPortComments(t *testing.T) {
	d := t.TempDir()
	write(t, d, "datapack/channels.go", `package datapack
func LoadChannels(path string) { _ = "channel" }
`)
	write(t, d, "datapack/monsters_monster.go", `package datapack
type monsterLoader struct{}
func (*monsterLoader) loadMonster() { _ = "monster"; _ = "loot" }
`)
	write(t, d, "datapack/monsters_loot.go", `package datapack
func (*monsterLoader) loadLoot() { _ = "item" }
`)
	write(t, d, "script/weapons.go", `package script
type Weapons struct{}
func (*Weapons) registerEvent() { _ = "weapons"; _ = "distance"; _ = "type" }
`)
	write(t, d, "script/actions.go", `package script
type Actions struct{}
func (*Actions) registerEvent() { _ = "action" }
`)
	write(t, d, "script/scriptmanager.go", `package script
type ScriptManager struct{}
func (*ScriptManager) LoadMods() { _ = "mod" }
`)
	write(t, d, "tools/names.go", `package tools
var combatTypeNames = []struct{ name string }{{"fire"}}
`)
	write(t, d, "protogame/server.go", `package protogame
const ProtocolID = 0x0A
type Server struct{}
func (*Server) Service() Service { return Service{ID: ProtocolID} }
`)
	write(t, d, "protogame/client.go", `package protogame
type Session struct{}
func (*Session) OnConnect() { _ = 1 }
func (*Session) SendAddCreature() { _ = 1 }
func (*Session) SendQuestLog() { _ = 1 }
func putAnimatedText() { _ = 1 }
`)
	write(t, d, "protologin/login.go", `package protologin
const loginProtocolID = 0x01
func NewService() Service { return Service{ID: loginProtocolID} }
type loginProto struct{}
func (*loginProto) parseFirstPacket() { _ = 1 }
type oldProto struct{}
func (*oldProto) parseFirstPacket() { _ = 1 }
`)
	write(t, d, "protostatus/status.go", `package protostatus
type Server struct{}
func (*Server) Service() Service { return Service{ID: 0xFF} }
func (*Server) GetInfo() { _ = 1 }
`)

	g := loadGoIndex(d)
	if g.parseErr != 0 {
		t.Fatalf("parseErr = %d", g.parseErr)
	}
	for _, tc := range []struct{ sec, key, want string }{
		{"xml-groups", "data/XML/channels.xml", stateDone},
		{"xml-groups", "data/weapons/weapons.xml", stateDone},
		{"xml-groups", "mods/*.xml (mods)", stateDone},
		{"xml", "data/XML/channels.xml|channels/channel", stateDone},
		{"xml", "data/weapons/weapons.xml|weapons/distance[type=fire]", stateDone},
		{"xml", "data/weapons/weapons.xml|weapons/distance[type=ice]", statePending},
		{"xml", "data/monster/**/*.xml (monster files)|monster/loot/item", stateDone},
		{"xml", "mods/*.xml (mods)|mod/action", stateDone},
		{"protocols", "ProtocolGame/0x0A", stateDone},
		{"protocols", "ProtocolLogin/0x01", stateDone},
		{"protocols", "ProtocolStatus/0xFF", stateDone},
		{"opcodes-out", "0x1F/ProtocolGame::onConnect", stateDone},
		{"opcodes-out", "0x6A/ProtocolGame::sendAddCreature", stateDone},
		{"opcodes-out", "0xF0/ProtocolGame::sendQuests", stateDone},
		{"opcodes-out", "0x84/ProtocolGame::AddAnimatedText", stateDone},
		{"opcodes-out", "0x0A/ProtocolLogin::parseFirstPacket", stateDone},
		{"opcodes-out", "0x0A/ProtocolOld::parseFirstPacket", stateDone},
		{"opcodes-out", "0x00/Status::getInfo", stateDone},
	} {
		if got := g.state(tc.sec, Row{Key: tc.key}); got != tc.want {
			t.Errorf("%s %q = %q, want %q", tc.sec, tc.key, got, tc.want)
		}
	}
}

func TestMatrixMatchesWithoutPortComments(t *testing.T) {
	needSrc(t)
	origDir := filepath.Join("..", "..", "internal")
	strippedDir := t.TempDir()
	rePortBlock := regexp.MustCompile(`(?m)^[ \t]*//\s*porta?:.*(?:\n[ \t]*//.*)*`)

	err := filepath.WalkDir(origDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(origDir, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == "vendor" || n == "testdata" || (strings.HasPrefix(n, ".") && p != origDir) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, "_test.go") || (!strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, ".sql")) {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".go") {
			raw = rePortBlock.ReplaceAll(raw, nil)
		}
		dst := filepath.Join(strippedDir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, raw, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}

	wantSecs, _, err := buildAll(srcRoot(), origDir)
	if err != nil {
		t.Fatal(err)
	}
	gotSecs, _, err := buildAll(srcRoot(), strippedDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotSecs) != len(wantSecs) {
		t.Fatalf("sections: got %d, want %d", len(gotSecs), len(wantSecs))
	}
	for i := range wantSecs {
		ws, gs := wantSecs[i], gotSecs[i]
		if gs.ID != ws.ID || len(gs.Rows) != len(ws.Rows) {
			t.Fatalf("section %d mismatch: got %s (%d), want %s (%d)", i, gs.ID, len(gs.Rows), ws.ID, len(ws.Rows))
		}
		for j := range ws.Rows {
			if gs.Rows[j].State != ws.Rows[j].State {
				t.Errorf("%s %q: without port comments = %s, want %s", ws.ID, ws.Rows[j].Key, gs.Rows[j].State, ws.Rows[j].State)
			}
		}
	}
}

var (
	reRepoFileLineRef = regexp.MustCompile(`([A-Za-z0-9_./-]+\.[A-Za-z0-9_]+):(\d+(?:[–-]\d+)?(?:,\d+(?:[–-]\d+)?)*)`)
	reLineNumber      = regexp.MustCompile(`\d+`)
)

func isReferenceTreePath(rel string) bool {
	for _, prefix := range []string{"src/", "data/", "mods/", "reference/"} {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func isRequiredRepoPath(rel string) bool {
	for _, prefix := range []string{"internal/", "cmd/", "scripts/", "docs/", "schemas/", "tools/", ".github/", "third_party/"} {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func countFileLines(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if len(raw) == 0 {
		return 0, nil
	}
	n := bytes.Count(raw, []byte{'\n'})
	if raw[len(raw)-1] != '\n' {
		n++
	}
	return n, nil
}

// findOutOfBoundsRepoRefs reports any path:line reference in docRel that points
// to a missing file or to a line outside that file. The generated SQL inventory
// refers to the original schemas when the reference checkout is available.
func findOutOfBoundsRepoRefs(repoRoot, docRel string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, docRel))
	if err != nil {
		return nil, err
	}
	lineCounts := map[string]int{}
	var violations []string
	referenceRoot := filepath.Join(repoRoot, "reference", "3777")
	_, referenceErr := os.Stat(filepath.Join(referenceRoot, "schemas"))
	inSQLTable := false
	for docLine, text := range strings.Split(string(raw), "\n") {
		inSQLTable = strings.HasPrefix(text, "| Table | MySQL columns |") ||
			(inSQLTable && strings.HasPrefix(text, "|"))
		inSQLInventory := inSQLTable || strings.HasPrefix(text, "- "+sqlSchemaObjectsNote)
		for _, m := range reRepoFileLineRef.FindAllStringSubmatch(text, -1) {
			target, spec := m[1], m[2]
			if isReferenceTreePath(target) {
				continue
			}
			root := repoRoot
			if inSQLInventory && strings.HasPrefix(target, "schemas/") {
				if os.IsNotExist(referenceErr) {
					continue
				}
				if referenceErr != nil {
					return nil, referenceErr
				}
				root = referenceRoot
			}
			full := filepath.Join(root, filepath.FromSlash(target))
			n, ok := lineCounts[full]
			if !ok {
				st, statErr := os.Stat(full)
				if statErr != nil || st.IsDir() {
					if isRequiredRepoPath(target) {
						violations = append(violations, fmt.Sprintf("%s:%d cites missing repository file %s:%s", docRel, docLine+1, target, spec))
					}
					continue
				}
				n, err = countFileLines(full)
				if err != nil {
					return nil, err
				}
				lineCounts[full] = n
			}
			for _, tok := range reLineNumber.FindAllString(spec, -1) {
				ln, convErr := strconv.Atoi(tok)
				if convErr != nil || ln < 1 || ln > n {
					violations = append(violations, fmt.Sprintf("%s:%d cites %s:%s (line %d outside 1..%d)", docRel, docLine+1, target, spec, ln, n))
					break
				}
			}
		}
	}
	return violations, nil
}

func TestMatrixAndReasonsRepoLineRefs(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	for _, doc := range []string{"scripts/compat/MATRIX.md", "scripts/compat/motivos.tsv"} {
		violations, err := findOutOfBoundsRepoRefs(repoRoot, doc)
		if err != nil {
			t.Fatalf("checking %s: %v", doc, err)
		}
		for _, v := range violations {
			t.Error(v)
		}
	}
}

func TestFindOutOfBoundsRepoRefs(t *testing.T) {
	root := t.TempDir()
	writeFile := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("internal/pkg/sample.go", "package pkg\n\nfunc f() {}\n")
	writeFile("internal/pkg/testdata/diffs.txt", "line1\nline2\nline3\n")
	writeFile("schemas/mysql.sql", "CREATE TABLE t (id INT);\n")
	writeFile("reference/3777/schemas/mysql.sql", "\nCREATE TABLE t (id INT);\n")
	writeFile(".github/workflows/ci.yml", "name: ci\non: push\n")
	writeFile("data/items/items.xml", "<items/>\n")

	cases := []struct {
		name    string
		content string
		wantHit bool
	}{
		{
			name:    "valid go, text, sql, and workflow references",
			content: "internal/pkg/sample.go:1-3 internal/pkg/testdata/diffs.txt:2–3 schemas/mysql.sql:1 .github/workflows/ci.yml:1,2\n",
			wantHit: false,
		},
		{
			name:    "reference tree paths are ignored",
			content: "src/game.cpp:9999 data/items/items.xml:16865 mods/custom.xml:50 reference/3777/schemas/mysql.sql:487\n",
			wantHit: false,
		},
		{
			name:    "go line past EOF rejected",
			content: "internal/pkg/sample.go:4\n",
			wantHit: true,
		},
		{
			name:    "non-go text range past EOF rejected",
			content: "internal/pkg/testdata/diffs.txt:2–5\n",
			wantHit: true,
		},
		{
			name:    "SQL inventory uses original schema",
			content: "- " + sqlSchemaObjectsNote + ": schemas/mysql.sql:2\n| Table | MySQL columns |\n| t | schemas/mysql.sql:2 |\n",
			wantHit: false,
		},
		{
			name:    "SQL inventory rejects lines past original schema EOF",
			content: "- " + sqlSchemaObjectsNote + ": schemas/mysql.sql:3\n",
			wantHit: true,
		},
		{
			name:    "sql line past EOF rejected",
			content: "schemas/mysql.sql:2\n",
			wantHit: true,
		},
		{
			name:    "workflow comma list past EOF rejected",
			content: ".github/workflows/ci.yml:1,3\n",
			wantHit: true,
		},
		{
			name:    "zero line number rejected",
			content: "internal/pkg/sample.go:0\n",
			wantHit: true,
		},
		{
			name:    "missing repository file rejected",
			content: "internal/pkg/deleted.go:10\n",
			wantHit: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := "docs/check.md"
			writeFile(doc, tc.content)
			got, err := findOutOfBoundsRepoRefs(root, doc)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantHit && len(got) == 0 {
				t.Fatalf("expected out-of-bounds violation for %q, got none", tc.content)
			}
			if !tc.wantHit && len(got) != 0 {
				t.Fatalf("unexpected violations for %q: %v", tc.content, got)
			}
		})
	}
}
