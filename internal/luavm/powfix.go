// SPDX-License-Identifier: GPL-3.0-or-later

// Lua 5.1 uses glibc pow at runtime and when folding numeric literals.

package luavm

import (
	"errors"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/ast"
	"github.com/yuin/gopher-lua/parse"

	"github.com/bitebait/otz/internal/tools"
)

// Load compiles Lua source with Lua 5.1 power operator semantics.
func Load(L *lua.LState, reader io.Reader, name string) (*lua.LFunction, error) {
	proto, powMarker, _, err := compileProto(reader, name, 0)
	if err != nil {
		return nil, err
	}
	if powMarker != "" {
		bindPow(proto, powMarker, L.NewFunction(powOp))
	}
	return L.NewFunctionFromProto(proto), nil
}

func compileProto(reader io.Reader, name string, argLocals int) (*lua.FunctionProto, lua.LString, lua.LString, error) {
	chunk, err := parse.Parse(reader, name)
	if err != nil {
		message := err.Error()
		if strings.HasPrefix(name, "=") {
			message = chunkSource(name) + strings.TrimPrefix(message, name)
		}
		return nil, "", "", &lua.ApiError{Type: lua.ApiErrorSyntax, Object: lua.LString(message), Cause: err}
	}
	if !validBufferLocals(chunk, argLocals) {
		return nil, "", "", errors.New("invalid buffer local declarations")
	}
	powMarker, argMarker, _ := rewriteBufferConstants(chunk, argLocals)
	proto, err := lua.Compile(chunk, name)
	if err != nil {
		return nil, "", "", &lua.ApiError{Type: lua.ApiErrorSyntax, Object: lua.LString(err.Error()), Cause: err}
	}
	return proto, powMarker, argMarker, nil
}

func bindPow(proto *lua.FunctionProto, marker lua.LString, fn *lua.LFunction) {
	for i, value := range proto.Constants {
		if value == marker {
			proto.Constants[i] = fn
		}
	}
	for _, inner := range proto.FunctionPrototypes {
		bindPow(inner, marker, fn)
	}
}

// DoString compiles and runs a string with Lua 5.1 power operator semantics.
func DoString(L *lua.LState, source string) error {
	fn, err := Load(L, strings.NewReader(source), "<string>")
	if err != nil {
		return err
	}
	L.Push(fn)
	return L.PCall(0, lua.MultRet, nil)
}

// DoFile compiles and runs a Lua file with Lua 5.1 power operator semantics.
func DoFile(L *lua.LState, path string) error {
	fn, err := loadFile(L, path)
	if err != nil {
		return err
	}
	L.Push(fn)
	return L.PCall(0, lua.MultRet, nil)
}

// Keep the initial newline when skipping a shebang so diagnostics retain line numbers.
func loadFile(L *lua.LState, path string) (*lua.LFunction, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &lua.ApiError{Type: lua.ApiErrorFile, Object: lua.LString(err.Error()), Cause: err}
	}
	if len(data) > 0 && data[0] == '#' {
		if i := strings.IndexByte(string(data), '\n'); i >= 0 {
			data = data[i:]
		} else {
			data = nil
		}
	}
	return Load(L, strings.NewReader(string(data)), path)
}

// A function-position string emits LOADK. Use a NUL marker outside the source's literals because the compiler deduplicates constants.
func validBufferLocals(chunk []ast.Stmt, count int) bool {
	if count < 0 || count > len(chunk) {
		return false
	}
	for _, stmt := range chunk[:count] {
		local, ok := stmt.(*ast.LocalAssignStmt)
		if !ok || len(local.Names) != 1 || len(local.Exprs) != 1 {
			return false
		}
		if _, ok := local.Exprs[0].(*ast.NilExpr); !ok {
			return false
		}
	}
	return true
}

func rewriteBufferConstants(chunk []ast.Stmt, argLocals int) (lua.LString, lua.LString, int) {
	r := &powRewriter{strings: make(map[string]struct{})}
	r.stmts(chunk)
	var powMarker, argMarker lua.LString
	if len(r.calls) != 0 {
		powMarker = r.marker("\x00pow")
		for _, fn := range r.calls {
			fn.Value = string(powMarker)
		}
	}
	if argLocals != 0 {
		argMarker = r.marker("\x00buffer")
		for i := range argLocals {
			local := chunk[i].(*ast.LocalAssignStmt)
			line := local.Line()
			target := &ast.StringExpr{Value: string(argMarker)}
			target.SetLine(line)
			index := &ast.NumberExpr{Value: strconv.Itoa(i + 1)}
			index.SetLine(line)
			call := &ast.FuncCallExpr{Func: target, Args: []ast.Expr{index}}
			call.SetLine(line)
			local.Exprs[0] = call
		}
	}
	return powMarker, argMarker, len(r.calls)
}

// A function-position string emits LOADK. Choose markers outside the decoded literals.
func (r *powRewriter) marker(prefix string) lua.LString {
	marker := prefix
	for i := 1; ; i++ {
		if _, exists := r.strings[marker]; !exists {
			return lua.LString(marker)
		}
		marker = prefix + strconv.Itoa(i)
	}
}

type powRewriter struct {
	strings map[string]struct{}
	calls   []*ast.StringExpr
}

func (r *powRewriter) stmts(list []ast.Stmt) {
	for _, s := range list {
		r.stmt(s)
	}
}

func (r *powRewriter) exprs(list []ast.Expr) {
	for i, e := range list {
		list[i] = r.expr(e)
	}
}

func (r *powRewriter) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.AssignStmt:
		r.exprs(s.Lhs)
		r.exprs(s.Rhs)
	case *ast.LocalAssignStmt:
		r.exprs(s.Exprs)
	case *ast.FuncCallStmt:
		s.Expr = r.expr(s.Expr)
	case *ast.DoBlockStmt:
		r.stmts(s.Stmts)
	case *ast.WhileStmt:
		s.Condition = r.expr(s.Condition)
		r.stmts(s.Stmts)
	case *ast.RepeatStmt:
		s.Condition = r.expr(s.Condition)
		r.stmts(s.Stmts)
	case *ast.IfStmt:
		s.Condition = r.expr(s.Condition)
		r.stmts(s.Then)
		r.stmts(s.Else)
	case *ast.NumberForStmt:
		s.Init, s.Limit = r.expr(s.Init), r.expr(s.Limit)
		if s.Step != nil {
			s.Step = r.expr(s.Step)
		}
		r.stmts(s.Stmts)
	case *ast.GenericForStmt:
		r.exprs(s.Exprs)
		r.stmts(s.Stmts)
	case *ast.FuncDefStmt:
		if s.Name.Receiver != nil {
			s.Name.Receiver = r.expr(s.Name.Receiver)
		}
		r.stmts(s.Func.Stmts)
	case *ast.ReturnStmt:
		r.exprs(s.Exprs)
	}
}

func (r *powRewriter) expr(e ast.Expr) ast.Expr {
	switch e := e.(type) {
	case *ast.StringExpr:
		r.strings[e.Value] = struct{}{}
	case *ast.AttrGetExpr:
		e.Object, e.Key = r.expr(e.Object), r.expr(e.Key)
	case *ast.TableExpr:
		for _, f := range e.Fields {
			if f.Key != nil {
				f.Key = r.expr(f.Key)
			}
			f.Value = r.expr(f.Value)
		}
	case *ast.FuncCallExpr:
		if e.Func != nil {
			e.Func = r.expr(e.Func)
		}
		if e.Receiver != nil {
			e.Receiver = r.expr(e.Receiver)
		}
		r.exprs(e.Args)
	case *ast.LogicalOpExpr:
		e.Lhs, e.Rhs = r.expr(e.Lhs), r.expr(e.Rhs)
	case *ast.RelationalOpExpr:
		e.Lhs, e.Rhs = r.expr(e.Lhs), r.expr(e.Rhs)
	case *ast.StringConcatOpExpr:
		e.Lhs, e.Rhs = r.expr(e.Lhs), r.expr(e.Rhs)
	case *ast.UnaryMinusOpExpr:
		e.Expr = r.expr(e.Expr)
	case *ast.UnaryNotOpExpr:
		e.Expr = r.expr(e.Expr)
	case *ast.UnaryLenOpExpr:
		e.Expr = r.expr(e.Expr)
	case *ast.FunctionExpr:
		r.stmts(e.Stmts)
	case *ast.ArithmeticOpExpr:
		e.Lhs, e.Rhs = r.expr(e.Lhs), r.expr(e.Rhs)
		if e.Operator != "^" {
			return e
		}
		fn := &ast.StringExpr{}
		fn.SetLine(e.Line())
		fn.SetLastLine(e.LastLine())
		r.calls = append(r.calls, fn)
		call := &ast.FuncCallExpr{Func: fn, Args: []ast.Expr{e.Lhs, e.Rhs}, AdjustRet: true}
		call.SetLine(e.Line())
		call.SetLastLine(e.LastLine())
		return call
	}
	return e
}

func arithNumber(v lua.LValue) (float64, bool) {
	switch v := v.(type) {
	case lua.LNumber:
		return float64(v), true
	case lua.LString:
		return stringToNumber(string(v))
	}
	return 0, false
}

// Match Lua 5.1 power coercion and left-to-right __pow lookup.
func powOp(L *lua.LState) int {
	lhs, rhs := L.Get(1), L.Get(2)
	if x, ok := arithNumber(lhs); ok {
		if y, ok := arithNumber(rhs); ok {
			L.Push(lua.LNumber(tools.PowGlibc(x, y)))
			return 1
		}
	}
	for _, v := range []lua.LValue{lhs, rhs} {
		if mm := L.GetMetaField(v, "__pow"); mm != lua.LNil {
			L.Push(mm)
			L.Push(lhs)
			L.Push(rhs)
			L.Call(2, 1)
			ret := L.Get(-1)
			L.Pop(1)
			L.Push(ret)
			return 1
		}
	}
	bad := lhs
	if _, ok := arithNumber(lhs); ok {
		bad = rhs
	}
	L.Error(lua.LString(chunkErrorText(L.Where(1)+" attempt to perform arithmetic on a "+bad.Type().String()+" value")), 0)
	return 0
}

// Hide the internal power helper from Lua frames observed by __pow via debug.getinfo.
func fixPowDebug(L *lua.LState) {
	debug, ok := L.GetGlobal("debug").(*lua.LTable)
	if !ok {
		return
	}
	getInfo := debug.RawGetString("getinfo").(*lua.LFunction).GFunction
	powPointer := reflect.ValueOf(powOp).Pointer()
	debug.RawSetString("getinfo", L.NewFunction(func(L *lua.LState) int {
		arg := L.Get(1)
		if level, ok := arg.(lua.LNumber); ok && int(level) > 0 {
			remaining := int(level)
			for i := 1; ; i++ {
				frame, ok := L.GetStack(i)
				if !ok {
					L.Push(lua.LNil)
					return 1
				}
				fn, _ := L.GetInfo("f", frame, lua.LNil)
				if f, ok := fn.(*lua.LFunction); ok && f.IsG && reflect.ValueOf(f.GFunction).Pointer() == powPointer {
					continue
				}
				remaining--
				if remaining == 0 {
					L.Replace(1, lua.LNumber(i))
					arg = fn
					break
				}
			}
		}
		n := getInfo(L)
		if f, ok := arg.(*lua.LFunction); ok && !f.IsG {
			if info, ok := L.Get(-1).(*lua.LTable); ok && strings.Contains(L.OptString(2, "Slunf"), "S") {
				if f.Proto.LineDefined == 0 {
					info.RawSetString("what", lua.LString("main"))
					info.RawSetString("lastlinedefined", lua.LNumber(0))
				}
				info.RawSetString("short_src", lua.LString(chunkSource(f.Proto.SourceName)))
			}
		}
		return n
	}))
}

func mathPow(L *lua.LState) int {
	L.Push(lua.LNumber(tools.PowGlibc(float64(L.CheckNumber(1)), float64(L.CheckNumber(2)))))
	return 1
}

func loadaux(L *lua.LState, fn *lua.LFunction, err error) int {
	if err != nil {
		L.Push(lua.LNil)
		L.Push(lua.LString(chunkErrorText(err.Error())))
		return 2
	}
	L.Push(fn)
	return 1
}

func baseLoadString(L *lua.LState) int {
	source := L.CheckString(1)
	return loadNamedChunk(L, source, L.OptString(2, source))
}

func loadNamedChunk(L *lua.LState, source, name string) int {
	fn, err := Load(L, strings.NewReader(source), name)
	if err == nil {
		display := chunkSource(name)
		setShortSource(fn.Proto, &display)
	}
	return loadaux(L, fn, err)
}

func setShortSource(proto *lua.FunctionProto, name *string) {
	proto.DbgShortSource = name
	for _, inner := range proto.FunctionPrototypes {
		setShortSource(inner, name)
	}
}

func baseLoadFile(L *lua.LState) int {
	if L.GetTop() < 1 {
		L.Push(lua.LNil)
		L.Push(lua.LString("can not read from stdin"))
		return 2
	}
	path := L.CheckString(1)
	if _, err := os.Stat(path); err != nil {
		L.Push(lua.LNil)
		L.Push(lua.LString("can not open file: " + path))
		return 2
	}
	fn, err := loadFile(L, path)
	return loadaux(L, fn, err)
}

func baseDoFile(L *lua.LState) int {
	top := L.GetTop()
	fn, err := loadFile(L, L.ToString(1))
	if err != nil {
		L.Push(lua.LString(err.Error()))
		L.Panic(L)
	}
	L.Push(fn)
	L.Call(0, lua.MultRet)
	return L.GetTop() - top
}

func baseLoad(L *lua.LState) int {
	reader := L.CheckFunction(1)
	chunkname := L.OptString(2, "=(load)")
	top := L.GetTop()
	var buf []string
	for {
		L.SetTop(top)
		L.Push(reader)
		L.Call(0, 1)
		ret := L.Get(-1)
		L.Pop(1)
		if ret == lua.LNil {
			break
		}
		if !lua.LVCanConvToString(ret) {
			L.Push(lua.LNil)
			L.Push(lua.LString("reader function must return a string"))
			return 2
		}
		str := ret.String()
		if len(str) == 0 {
			break
		}
		buf = append(buf, str)
	}
	return loadNamedChunk(L, strings.Join(buf, ""), chunkname)
}
