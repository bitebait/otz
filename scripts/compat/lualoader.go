package main

import (
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strings"
)

type luaLibStages uint16

const (
	libPath luaLibStages = 1 << iota
	libInit
	libDirectory
	libFiles
	libCompile
	libExecute
	libDirectoryDelegates
	libDirectoryHelper
	libFileDelegates
	libChunkCompile

	libReady = libPath | libInit | libDirectory | libFiles | libCompile | libExecute
)

func (stages luaLibStages) ready() bool {
	if stages&(libDirectoryDelegates|libDirectoryHelper) == libDirectoryDelegates|libDirectoryHelper {
		stages |= libFiles
	}
	if stages&(libFileDelegates|libChunkCompile) == libFileDelegates|libChunkCompile {
		stages |= libCompile
	}
	return stages&libReady == libReady
}

// The shared loader consumes every row. TestLibLoaded checks the symbols in a real VM.
func luaLibStage(pkg, typ string, fn *ast.FuncDecl) luaLibStages {
	rec := fn.Recv.List[0].Names
	if len(rec) != 1 {
		return 0
	}
	r := rec[0].Name + "."
	calls := func(names ...string) bool {
		for n := range ast.Preorder(fn.Body) {
			if call, ok := n.(*ast.CallExpr); ok {
				name := luaSelector(call.Fun)
				names = slices.DeleteFunc(names, func(want string) bool { return want == name })
				if len(names) == 0 {
					return true
				}
			}
		}
		return false
	}
	switch pkg + "." + typ + "." + fn.Name.Name {
	case "script.Deps.newInterface":
		for _, stmt := range fn.Body.List {
			ret, ok := stmt.(*ast.ReturnStmt)
			if !ok || len(ret.Results) != 1 {
				continue
			}
			call, ok := ret.Results[0].(*ast.CallExpr)
			if !ok || luaSelector(call.Fun) != "luavm.New" || len(call.Args) != 1 {
				continue
			}
			opts, ok := call.Args[0].(*ast.CompositeLit)
			if !ok || luaSelector(opts.Type) != "luavm.Options" {
				continue
			}
			for _, field := range opts.Elts {
				kv, ok := field.(*ast.KeyValueExpr)
				if !ok || luaSelector(kv.Key) != "LibDir" {
					continue
				}
				if add, ok := kv.Value.(*ast.BinaryExpr); ok && add.Op == token.ADD &&
					luaSelector(add.X) == r+"DataDir" && litString(add.Y) == "lib/" {
					return libPath
				}
			}
		}
	case "luavm.Interface.InitState":
		for n := range ast.Preorder(fn.Body) {
			if call, ok := n.(*ast.CallExpr); ok && luaSelector(call.Fun) == r+"LoadDirectory" &&
				len(call.Args) == 1 && luaSelector(call.Args[0]) == r+"opts.LibDir" {
				return libInit
			}
		}
	case "luavm.Interface.LoadDirectory":
		if calls(r + "LoadDirectoryWith") {
			return libDirectory
		}
	case "luavm.Interface.LoadDirectoryWith", "luavm.Interface.loadDirectory":
		if fn.Name.Name == "LoadDirectoryWith" && calls(r+"loadDirectory") {
			return libDirectoryDelegates
		}
		if calls("os.ReadDir", "sort.Strings", r+"LoadFileWith") {
			for n := range ast.Preorder(fn.Body) {
				if expr, ok := n.(*ast.BinaryExpr); ok && expr.Op == token.EQL && litString(expr.Y) == ".lua" {
					if fn.Name.Name == "loadDirectory" {
						return libDirectoryHelper
					}
					return libFiles
				}
			}
		}
	case "luavm.Interface.LoadFileWith":
		if calls("readChunkFile", r+"compile", r+"runChunk") || calls("ReadChunk", r+"compile", r+"runChunk") {
			return libCompile
		}
		if calls("ReadChunk", r+"LoadChunkWith") {
			return libFileDelegates
		}
	case "luavm.Interface.LoadChunkWith":
		if calls(r+"compile", r+"runChunk") {
			return libChunkCompile
		}
	case "luavm.Interface.runChunk":
		if calls(r + "L.PCall") {
			return libExecute
		}
	}
	return 0
}

func luaSelector(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return luaSelector(e.X) + "." + e.Sel.Name
	}
	return ""
}

func (g *goIndex) luaLibState(section string, row Row) string {
	if !g.luaLibLoader.ready() {
		return statePending
	}
	originCol := 1
	if section == "lua-const" {
		originCol = 2
	}
	if len(row.Cols) <= originCol {
		return statePending
	}
	origin := row.Cols[originCol]
	end := strings.LastIndexByte(origin, ':')
	if end < 0 {
		return statePending
	}
	if !isLuaLibFile(origin[:end]) {
		return stateAbsent
	}
	if section == "lua-lib" {
		name := luaLibName(row.Key)
		if _, ok := g.luaLibReads[name]; !ok || g.luaLibBlocked(name) {
			return statePending
		}
	}
	return stateDone
}

func isLuaLibFile(file string) bool {
	return path.Dir(file) == "data/lib" && path.Ext(file) == ".lua" && len(path.Base(file)) > 4
}
