package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/ast"
	"github.com/yuin/gopher-lua/parse"
)

var updateLuaLibDeps = flag.Bool("update-lua-lib-deps", false, "regenerate the evidence of global reads in data/lib")

func TestLuaLibraryDigestIgnoresLineEndingStyle(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data", "lib")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "probe.lua")
	digest := func(source string) string {
		t.Helper()
		if err := os.WriteFile(file, []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
		hash, err := luaLibDigest(root)
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}
	lf := digest("function probe()\n  return true\nend\n")
	crlf := digest("function probe()\r\n  return true\r\nend\r\n")
	if crlf != lf {
		t.Fatalf("CRLF digest = %s, want LF digest %s", crlf, lf)
	}
}

func TestLuaLibraryEvidence(t *testing.T) {
	needSrc(t)
	root := srcRoot()
	stamp, err := luaLibDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	proof := luaLibProof{Source: stamp, Reads: map[string][]string{}}
	for _, file := range listFiles(root, "data/lib", ".lua") {
		if !isLuaLibFile(file) {
			continue
		}
		source, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		collectLuaLibReads(t, source, file, proof.Reads)
	}
	data, err := json.MarshalIndent(proof, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *updateLuaLibDeps {
		if err := os.WriteFile("lua-lib-deps.json", data, 0644); err != nil {
			t.Fatal(err)
		}
	} else if !bytes.Equal(data, luaLibEvidence) {
		t.Fatal("data/lib evidence is out of date: go test ./scripts/compat -run '^TestLuaLibraryEvidence$' -args -update-lua-lib-deps")
	}
}

func TestLuaLibraryIncompleteBindingPropagation(t *testing.T) {
	g := newGoIndex("")
	g.loaded, g.luaLibLoader = true, libReady
	g.stubErr, g.luaReg["native"] = true, true
	g.luaNative = map[string]string{"native": "lua", "db.query": "lua"}
	g.markers["lua:db.query"] = stateNamedErr
	g.markers["lua-lib:entry"] = stateDone
	g.luaLibReads = map[string][]string{}
	collectLuaLibReads(t, []byte(`
stubAlias = native
function entry() return hop() end
function hop() return entry() or stubAlias() end
function shadow(native) return native(), "db.query" end
function tableRead() return db.query("select") end
`), "data/lib/probe.lua", g.luaLibReads)
	for _, name := range []string{"entry", "hop", "shadow", "tableRead"} {
		want := statePending
		if name == "shadow" {
			want = stateDone
		}
		row := Row{Key: name, Cols: []string{name, "data/lib/probe.lua:1"}}
		if got := g.state("lua-lib", row); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	row := Row{Key: "entry", Cols: []string{"entry", "data/lib/probe.lua:3"}}
	g.luaPartial["native"] = true
	if got := g.state("lua-lib", row); got != statePending {
		t.Errorf("partial binding: got %s, want %s", got, statePending)
	}
	delete(g.luaPartial, "native")
	delete(g.luaReg, "native")
	if got := g.state("lua-lib", row); got != statePending {
		t.Errorf("absent binding: got %s, want %s", got, statePending)
	}
	g.luaImpl["native"] = true
	if got := g.state("lua-lib", row); got != stateDone {
		t.Errorf("cycle with an already promoted binding: got %s, want %s", got, stateDone)
	}
}

func TestLuaLibraryResultBindingTransitions(t *testing.T) {
	needSrc(t)
	file := "data/lib/004-database.lua"
	source, err := os.ReadFile(filepath.Join(srcRoot(), file))
	if err != nil {
		t.Fatal(err)
	}
	g := newGoIndex("")
	g.loaded, g.luaLibLoader = true, libReady
	g.luaLibReads = map[string][]string{}
	g.luaNative = map[string]string{
		"db.storeQuery": "lua", "result.next": "lua", "result.free": "lua",
	}
	for native := range g.luaNative {
		g.markers["lua:"+native] = stateDone
	}
	collectLuaLibReads(t, source, file, g.luaLibReads)
	cases := []struct {
		binding string
		state   string
		method  string
	}{
		{"db.storeQuery", statePartial, "Result.create"},
		{"result.next", stateAbsent, "Result.next"},
		{"result.free", stateNamedErr, "Result.free"},
	}
	for _, tc := range cases {
		t.Run(tc.binding, func(t *testing.T) {
			key := "lua:" + tc.binding
			for _, state := range []string{tc.state, stateDone} {
				g.markers[key] = state
				for _, name := range []string{tc.method, "db.getResult", "Result.getRows", "Result.numRows"} {
					want := stateDone
					if state != stateDone && (name != "db.getResult" || tc.binding == "db.storeQuery") {
						want = statePending
					}
					row := Row{Key: name, Cols: []string{name, file + ":1"}}
					if got := g.state("lua-lib", row); got != want {
						t.Errorf("%s with status %s: got %s, want %s", name, state, got, want)
					}
				}
			}
		})
	}
}

func collectLuaLibReads(t *testing.T, source []byte, file string, graph map[string][]string) {
	t.Helper()
	stmts, err := parse.Parse(bytes.NewReader(source), file)
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := lua.Compile(stmts, file)
	if err != nil {
		t.Fatal(err)
	}
	byLine := map[int]*lua.FunctionProto{}
	for _, fn := range chunk.FunctionPrototypes {
		byLine[fn.LineDefined] = fn
	}
	locals := map[string]bool{}
	record := func(name string, expr ast.Expr, resultMethod bool) {
		if fn, ok := expr.(*ast.FunctionExpr); ok {
			proto := byLine[fn.Line()]
			if proto == nil {
				t.Fatalf("%s:%d: missing prototype for %s", file, fn.Line(), name)
			}
			reads := map[string]bool{}
			collectGlobalReads(proto, reads)
			collectResultReads(proto, reads, resultMethod)
			graph[name] = sortedKeys(reads)
		} else if alias := luaGlobalName(expr, locals); alias != "" && alias != name {
			if reads, defined := graph[alias]; defined {
				// The assignment captures the alias value at load time.
				graph[name] = reads
			} else {
				graph[name] = []string{alias}
			}
		}
	}
	for _, stmt := range stmts {
		switch stmt := stmt.(type) {
		case *ast.FuncDefStmt:
			name := luaGlobalName(stmt.Name.Func, locals)
			rec := luaGlobalName(stmt.Name.Receiver, locals)
			if rec != "" {
				name = rec + "." + stmt.Name.Method
			}
			if name != "" {
				record(name, stmt.Func, rec == "Result")
			}
		case *ast.AssignStmt:
			for i, lhs := range stmt.Lhs {
				if name := luaGlobalName(lhs, locals); name != "" && i < len(stmt.Rhs) {
					record(name, stmt.Rhs[i], false)
				}
			}
		case *ast.LocalAssignStmt:
			for _, name := range stmt.Names {
				locals[name] = true
			}
		}
	}
}

func collectResultReads(fn *lua.FunctionProto, reads map[string]bool, method bool) {
	// This shortcut covers self and the first use immediately after Result:new() in the original.
	// Extend the analysis if the class gains other instance flows.
	local := &lua.LFunction{Proto: fn}
	for pc := 0; pc < len(fn.Code); pc++ {
		inst := fn.Code[pc]
		op := int(inst >> 26)
		if op == lua.OP_SETLIST && inst>>9&0x1ff == 0 {
			pc++
			continue
		}
		if op != lua.OP_SELF {
			continue
		}
		reg, key := inst&0x1ff, inst>>9&0x1ff
		if key < 256 {
			continue
		}
		name, ok := fn.Constants[key-256].(lua.LString)
		if !ok {
			continue
		}
		if method && reg == 0 && len(fn.DbgLocals) > 0 && fn.DbgLocals[0].Name == "self" {
			reads["Result."+string(name)] = true
			continue
		}
		// Result:new() takes no arguments, and its result is saved and used in the same register.
		if pc < 3 {
			continue
		}
		load, get, call := fn.Code[pc-3], fn.Code[pc-2], fn.Code[pc-1]
		if int(load>>26) != lua.OP_GETGLOBAL || load>>18&0xff != reg ||
			fn.Constants[load&0x3ffff] != lua.LString("Result") ||
			int(get>>26) != lua.OP_SELF || get>>18&0xff != reg || get&0x1ff != reg ||
			get>>9&0x1ff < 256 || fn.Constants[(get>>9&0x1ff)-256] != lua.LString("new") ||
			int(call>>26) != lua.OP_CALL || call>>18&0xff != reg ||
			call&0x1ff != 2 || call>>9&0x1ff != 2 {
			continue
		}
		if _, ok := local.LocalName(int(reg)+1, pc+1); ok {
			reads["Result."+string(name)] = true
		}
	}
}

func luaGlobalName(expr ast.Expr, locals map[string]bool) string {
	switch expr := expr.(type) {
	case *ast.IdentExpr:
		if !locals[expr.Value] {
			return expr.Value
		}
	case *ast.AttrGetExpr:
		if key, ok := expr.Key.(*ast.StringExpr); ok {
			if table := luaGlobalName(expr.Object, locals); table != "" {
				return table + "." + key.Value
			}
		}
	}
	return ""
}

func collectGlobalReads(fn *lua.FunctionProto, reads map[string]bool) {
	// Use the gopher-lua/opcode.go layout. GETGLOBAL identifies reads of globals,
	// including values passed as callbacks. Locals and strings are excluded.
	for pc := 0; pc < len(fn.Code); pc++ {
		inst := fn.Code[pc]
		if int(inst>>26) == lua.OP_SETLIST && inst>>9&0x1ff == 0 {
			pc++ // The SETLIST count occupies the following word.
			continue
		}
		if int(inst>>26) != lua.OP_GETGLOBAL {
			continue
		}
		name := string(fn.Constants[inst&0x3ffff].(lua.LString))
		reads[name] = true
		if pc+1 < len(fn.Code) {
			next := fn.Code[pc+1]
			op, reg, key := int(next>>26), next&0x1ff, next>>9&0x1ff
			if (op == lua.OP_GETTABLEKS || op == lua.OP_GETTABLE || op == lua.OP_SELF) &&
				reg == inst>>18&0xff && key >= 256 {
				if member, ok := fn.Constants[key-256].(lua.LString); ok {
					reads[name+"."+string(member)] = true
				}
			}
		}
	}
	for _, nested := range fn.FunctionPrototypes {
		collectGlobalReads(nested, reads)
	}
}
