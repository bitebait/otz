package main

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func packageConstants(pkgName string, fset *token.FileSet, files []*ast.File) map[string]string {
	// Constant families use iota or separate blocks for incoming and outgoing values.
	var constFiles []*ast.File
	for _, f := range files {
		constFile := &ast.File{Name: f.Name, FileStart: f.FileStart, FileEnd: f.FileEnd}
		for _, decl := range f.Decls {
			if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.CONST {
				constFile.Decls = append(constFile.Decls, d)
			}
		}
		constFiles = append(constFiles, constFile)
	}
	config := types.Config{Error: func(error) {}}
	pkg, _ := config.Check(pkgName, fset, constFiles, nil)
	values := map[string]string{}
	for _, name := range pkg.Scope().Names() {
		if c, ok := pkg.Scope().Lookup(name).(*types.Const); ok && c.Val().Kind() == constant.Int {
			values[strings.ToLower(name)] = c.Val().ExactString()
		}
	}
	return values
}

var adminConstAliases = map[string]string{
	"CMD_SHUTDOWN_SERVER":     "cmdshutdown",
	"CMD_RELOAD_SCRIPTS":      "cmdreload",
	"CMD_SAVE_SERVER":         "cmdsave",
	"CMD_SHALLOW_SAVE_SERVER": "cmdshallowsave",
}

func normalizeAdminConst(name string) string {
	if alias, ok := adminConstAliases[name]; ok {
		return alias
	}
	return strings.ToLower(strings.ReplaceAll(name, "_", ""))
}

func fmtOp(v int64) string { return fmt.Sprintf("0X%02X", v) }

func (g *goIndex) collectConsts(f *ast.File, hex map[string]string) {
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			for i, n := range vs.Names {
				g.consts[n.Name] = true
				if i < len(vs.Values) {
					if bl, ok := vs.Values[i].(*ast.BasicLit); ok && bl.Kind == token.INT {
						if v, err := strconv.ParseInt(bl.Value, 0, 32); err == nil {
							hex[n.Name] = fmtOp(v)
						}
					}
				}
			}
		}
	}
}

func (g *goIndex) scanSQL(s string) {
	for _, m := range reCreate.FindAllStringSubmatch(s, -1) {
		g.sqlTabs[m[1]] = true
	}
}

func (g *goIndex) scanFile(rel, dir string, f *ast.File, hex map[string]string) {
	isDoc := filepath.Base(rel) == "doc.go"
	declByDoc := map[*ast.CommentGroup]ast.Decl{}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Doc != nil {
				declByDoc[d.Doc] = d
			}
		case *ast.GenDecl:
			if d.Doc != nil && d.Tok != token.IMPORT {
				declByDoc[d.Doc] = d
			}
		}
	}
	// Comment markers and port blocks.
	for _, cg := range f.Comments {
		var text []string
		porta := false
		for _, c := range cg.List {
			if m := reMarker.FindStringSubmatch(c.Text); m != nil {
				st := stateDone
				switch m[1] {
				case "-err":
					st = stateNamedErr
				case "-absent":
					st = stateAbsent
				case "-partial":
					st = statePartial
				}
				g.markers[m[2]+":"+m[3]] = st
			}
			t := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
			if strings.HasPrefix(t, "porta:") || strings.HasPrefix(t, "port:") {
				porta = true
			}
			text = append(text, t)
		}
		if porta && !isDoc {
			proto := strings.HasPrefix(filepath.Base(dir), "proto")
			decl := declByDoc[cg]
			var declLits map[string]bool
			if decl != nil {
				declLits = map[string]bool{}
				ast.Inspect(decl, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok {
						if s := litString(lit); s != "" {
							declLits[strings.ToLower(s)] = true
						}
					}
					return true
				})
			}
			fileWide := cg.End() < f.Package
			for _, sym := range portaSymbols(strings.Join(text, " ")) {
				k := sym[0] + "::" + sym[1]
				g.symbols[k] = appendUniq(g.symbols[k], rel)
				if fileWide || decl != nil {
					if g.xmlPorts[k] == nil {
						g.xmlPorts[k] = map[string]xmlPort{}
					}
					port := g.xmlPorts[k][rel]
					port.pkg = f.Name.Name
					port.fileWide = port.fileWide || fileWide
					if decl != nil {
						if port.lits == nil {
							port.lits = map[string]bool{}
						}
						maps.Copy(port.lits, declLits)
					}
					g.xmlPorts[k][rel] = port
				}
				if proto {
					g.protoSyms[k] = true
					g.protoClasses[sym[0]] = true
				}
			}
		}
	}
	if isDoc {
		return
	}
	lits := map[string]bool{}
	g.fileLits[rel] = lits
	pkg := filepath.Base(dir)

	topVar := ""
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			topVar = ""
			if len(x.Names) == 1 {
				topVar = x.Names[0].Name
			}
			// luaNpcNames / luaMoveEventNames list NpcScript and MoveEventScript extras in lua-extra.
			pfx, isLuaNames := map[string]string{"luaGlobalNames": "", "luaNpcNames": "npc.", "luaMoveEventNames": "movements."}[topVar]
			if isLuaNames {
				for _, v := range x.Values {
					for _, s := range stringElems(v) {
						g.luaReg[pfx+s] = true
					}
				}
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if s, err := strconv.Unquote(x.Value); err == nil {
					lits[strings.ToLower(s)] = true
					if pkg == "tools" && topVar == "combatTypeNames" {
						g.combatTypes[strings.ToLower(s)] = true
					}
					g.scanSQL(s)
					if pkg == "persist" {
						if m := reStoreTable.FindStringSubmatch(s); m != nil {
							g.sqlTabs[strings.ToLower(m[1])] = true
						}
					}
				}
			}
		case *ast.Ident:
			if reNotImpl.MatchString(x.Name) {
				g.stubErr = true
			}
		case *ast.CompositeLit:
			// {Name: "db", Names: []string{...}}
			var tname string
			var names []string
			for _, e := range x.Elts {
				kv, ok := e.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				k, _ := kv.Key.(*ast.Ident)
				if k == nil {
					continue
				}
				switch k.Name {
				case "Name":
					tname = litString(kv.Value)
				case "Names":
					names = stringElems(kv.Value)
				}
			}
			if tname != "" && names != nil {
				for _, nme := range names {
					g.luaReg[tname+"."+nme] = true
				}
			}
			if topVar == "specs" {
				for _, e := range x.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok {
						if k, _ := kv.Key.(*ast.Ident); k != nil && k.Name == "name" {
							if s := litString(kv.Value); s != "" {
								g.cfgRead[s] = true
							}
						}
					}
				}
			}
		case *ast.CallExpr:
			// Binder.setPartial("name", fn) installs a partial global binding.
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "setPartial" && len(x.Args) == 2 {
				if nme := litString(x.Args[0]); nme != "" {
					g.luaPartial[nme] = true
				}
			}
			// Binder.Set("table", "name", fn) uses an empty table name for globals.
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Set" && len(x.Args) == 3 {
				t, nme := litString(x.Args[0]), litString(x.Args[1])
				if nme != "" && (t != "" || isEmptyLit(x.Args[0])) {
					if t == "" {
						g.luaImpl[nme] = true
					} else {
						g.luaImpl[t+"."+nme] = true
					}
				}
			}
		case *ast.FuncDecl:
			topVar = ""
			g.scanFunc(pkg, rel, x, hex)
		}
		return true
	})
}

func (g *goIndex) addXMLSymbol(sym, rel, pkg string) {
	g.symbols[sym] = appendUniq(g.symbols[sym], rel)
	if g.xmlPorts[sym] == nil {
		g.xmlPorts[sym] = map[string]xmlPort{}
	}
	port := g.xmlPorts[sym][rel]
	port.pkg = pkg
	port.fileWide = true
	g.xmlPorts[sym][rel] = port
}

func (g *goIndex) scanFunc(pkg, rel string, fd *ast.FuncDecl, hex map[string]string) {
	if fd.Body == nil {
		return
	}
	if fd.Recv != nil && len(fd.Body.List) > 0 {
		if ptr, ok := fd.Recv.List[0].Type.(*ast.StarExpr); ok {
			if recv, ok := ptr.X.(*ast.Ident); ok {
				g.luaLibLoader |= luaLibStage(pkg, recv.Name, fd)
				if sym := xmlMethodLoaders[pkg+"."+recv.Name+"."+fd.Name.Name]; sym != "" {
					g.addXMLSymbol(sym, rel, pkg)
				}
				switch {
				case pkg == "protogame" && recv.Name == "Session":
					if sym := sessionSenders[fd.Name.Name]; sym != "" {
						g.protoSyms[sym] = true
					} else if sessionDirectSenders[fd.Name.Name] {
						g.protoSyms["ProtocolGame::send"+strings.TrimPrefix(fd.Name.Name, "Send")] = true
					}
					if fd.Name.Name == "SendWaitingList" && callsWithOpcode(fd.Body, "PutU8", 0x16, hex) {
						g.protoSyms["0x16/ProtocolGame::login"] = true
					}
				case pkg == "protogame" && recv.Name == "Server" && fd.Name.Name == "Service":
					g.protoClasses["ProtocolGame"] = serviceHasID(fd.Body, hex, "0X0A")
				case pkg == "protostatus" && recv.Name == "Server" && fd.Name.Name == "Service":
					g.protoClasses["ProtocolStatus"] = serviceHasID(fd.Body, hex, "0XFF")
				case pkg == "protostatus" && recv.Name == "Server" && fd.Name.Name == "GetInfo":
					g.protoSyms["Status::getInfo"] = true
				case pkg == "protologin" && recv.Name == "loginProto" && fd.Name.Name == "parseFirstPacket":
					g.protoSyms["ProtocolLogin::parseFirstPacket"] = true
				case pkg == "protologin" && recv.Name == "oldProto" && fd.Name.Name == "parseFirstPacket":
					g.protoSyms["ProtocolOld::parseFirstPacket"] = true
				case pkg == "protomanager" && recv.Name == "Server" && fd.Name.Name == "Service":
					g.protoClasses["ProtocolManager"] = serviceHasID(fd.Body, hex, "0XFD")
				case pkg == "protoadmin" && recv.Name == "Server" && fd.Name.Name == "Service":
					g.protoClasses["ProtocolAdmin"] = serviceHasID(fd.Body, hex, "0XFE")
				case pkg == "world" && recv.Name == "Game":
					if name := strings.ToLower(fd.Name.Name); (name == "login" || name == "connect") &&
						callsWithOpcode(fd.Body, "DisconnectClient", 0x14, hex) {
						g.protoSyms["0x14/ProtocolGame::"+name] = true
					}
				}
			}
		}
	}
	if fd.Recv == nil && len(fd.Body.List) > 0 {
		if sym := xmlFuncLoaders[pkg+"."+fd.Name.Name]; sym != "" {
			g.addXMLSymbol(sym, rel, pkg)
		}
		if pkg == "protogame" {
			if sym := protoGameEncoders[fd.Name.Name]; sym != "" {
				g.protoSyms[sym] = true
			}
		}
		switch pkg + "." + fd.Name.Name {
		case "protogame.putShop":
			if callsWithOpcode(fd.Body, "PutU8", 0x7a, hex) {
				g.protoSyms["ProtocolGame::AddShopItem"] = true
			}
		case "protologin.NewService":
			g.protoClasses["ProtocolLogin"] = serviceHasID(fd.Body, hex, "0X01")
		case "protologin.NewOldLoginService":
			g.protoClasses["ProtocolOldLogin"] = callsWithOpcode(fd.Body, "oldService", 0x01, hex)
		case "protologin.NewOldGameService":
			g.protoClasses["ProtocolOldGame"] = callsWithOpcode(fd.Body, "oldService", 0x0a, hex)
		}
	}
	// An implemented Lua table comes from NameFuncs() map[string]…, for example BitFuncs → bit.
	if n := fd.Name.Name; strings.HasSuffix(n, "Funcs") && len(n) > 5 && fd.Type.Results != nil {
		t := strings.ToLower(strings.TrimSuffix(n, "Funcs"))
		ast.Inspect(fd.Body, func(x ast.Node) bool {
			if cl, ok := x.(*ast.CompositeLit); ok {
				if _, isMap := cl.Type.(*ast.MapType); isMap {
					for _, e := range cl.Elts {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							if s := litString(kv.Key); s != "" {
								g.luaImpl[t+"."+s] = true
							}
						}
					}
				}
			}
			return true
		})
	}
	statusPkg := false
	switch pkg {
	case "protogame":
	case "protostatus":
		statusPkg = true
	default:
		return
	}
	mode := "game"
	low := strings.ToLower(fd.Name.Name)
	switch {
	case statusPkg:
		mode = "status"
	case strings.Contains(low, "cast") || strings.Contains(low, "viewer"):
		mode = "cast"
	case strings.Contains(low, "manager") || strings.Contains(low, "account"):
		mode = "account-manager"
	}
	// A switch inside an if whose condition names "manager" or "acct" can belong to account-manager mode,
	// such as if s.acctMgr.Load() { switch op {…} }. Go ParsePacket handles both modes in one function.
	var stack []ast.Node
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		cc, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		// Only an opcode switch counts: switch op {…}, switch {…} (case op == 0xNN), or switch msg.GetU8() {…}.
		// An unrelated switch tag such as rawFight, class, or direction contributes no opcode.
		if sw := enclosingSwitch(stack); sw != nil && !opcodeTag(sw.Tag) {
			return true
		}
		mode := mode
		if !statusPkg {
			for i, anc := range stack {
				if is, ok := anc.(*ast.IfStmt); ok && condNames(is.Cond, "manager", "acctmgr", "accountmanager") && i+1 < len(stack) {
					// The mode applies to the if body, or to the else branch for a negated condition.
					neg := false
					if u, ok := is.Cond.(*ast.UnaryExpr); ok && u.Op == token.NOT {
						neg = true
					}
					child := stack[i+1]
					if (child == ast.Node(is.Body) && !neg) || (is.Else != nil && child == is.Else && neg) {
						mode = "account-manager"
					}
				}
			}
		}
		st := stateDone
		for _, s := range cc.Body {
			ast.Inspect(s, func(m ast.Node) bool {
				if id, ok := m.(*ast.Ident); ok && reNotImpl.MatchString(id.Name) {
					st = stateNamedErr
				}
				return true
			})
		}
		for _, e := range cc.List {
			for _, op := range caseOpcodes(e, hex) {
				k := op + "/" + mode
				if old, ok := g.ops[k]; !ok || old == stateNamedErr {
					g.ops[k] = st
				}
			}
		}
		return true
	})
}

func callsWithOpcode(body *ast.BlockStmt, name string, opcode int64, hex map[string]string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) > 0 {
			var called string
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				called = fun.Name
			case *ast.SelectorExpr:
				called = fun.Sel.Name
			}
			found = called == name && slices.Contains(caseOpcodes(call.Args[0], hex), fmtOp(opcode))
		}
		return !found
	})
	return found
}

func serviceHasID(body *ast.BlockStmt, hex map[string]string, want string) bool {
	for _, stmt := range body.List {
		ret, ok := stmt.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			continue
		}
		service, ok := ret.Results[0].(*ast.CompositeLit)
		if !ok {
			continue
		}
		for _, field := range service.Elts {
			if kv, ok := field.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "ID" {
					return slices.Contains(caseOpcodes(kv.Value, hex), want)
				}
			}
		}
	}
	return false
}

// enclosingSwitch returns the expression switch that encloses the case at the top of the stack.
func enclosingSwitch(stack []ast.Node) *ast.SwitchStmt {
	for i := len(stack) - 1; i >= 0; i-- {
		if sw, ok := stack[i].(*ast.SwitchStmt); ok {
			return sw
		}
	}
	return nil
}

// opcodeTag reports whether the switch tag is absent, an opcode variable (opVars), or a GetU8() call.
func opcodeTag(e ast.Expr) bool {
	switch v := e.(type) {
	case nil:
		return true
	case *ast.Ident:
		return opVars[v.Name]
	case *ast.CallExpr:
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
			return sel.Sel.Name == "GetU8"
		}
	}
	return false
}

// condNames reports whether any identifier in the expression contains a given lowercase substring.
func condNames(e ast.Expr, parts ...string) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			low := strings.ToLower(id.Name)
			for _, p := range parts {
				if strings.Contains(low, p) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// opVars holds names assigned the opcode (op := msg.GetU8()) for tagless switches.
var opVars = map[string]bool{"op": true, "opcode": true, "recvbyte": true, "recvByte": true}

// caseOpcodes returns the opcodes (0XNN) represented by a case: a literal or constant (case 0x14 or
// case OpLogout), equality (case op == 0x14), a range (case op >= 0x65 && op <= 0x68), or a union of these.
// Comparisons require an opcode variable (opVars). Cases such as n == 0x20 or knownIgnored[op] do not count.
func caseOpcodes(e ast.Expr, hex map[string]string) []string {
	val := func(x ast.Expr) (int64, bool) {
		switch v := x.(type) {
		case *ast.BasicLit:
			if v.Kind == token.INT {
				n, err := strconv.ParseInt(v.Value, 0, 32)
				return n, err == nil
			}
		case *ast.Ident:
			if h, ok := hex[v.Name]; ok {
				n, err := strconv.ParseInt(h[2:], 16, 32)
				return n, err == nil
			}
		}
		return 0, false
	}
	isOp := func(x ast.Expr) bool {
		id, ok := x.(*ast.Ident)
		return ok && opVars[id.Name]
	}
	switch v := e.(type) {
	case *ast.ParenExpr:
		return caseOpcodes(v.X, hex)
	case *ast.BasicLit, *ast.Ident:
		if n, ok := val(v); ok {
			return []string{fmtOp(n)}
		}
	case *ast.BinaryExpr:
		switch v.Op {
		case token.EQL:
			if isOp(v.X) {
				if n, ok := val(v.Y); ok {
					return []string{fmtOp(n)}
				}
			} else if isOp(v.Y) {
				if n, ok := val(v.X); ok {
					return []string{fmtOp(n)}
				}
			}
		case token.LOR:
			return append(caseOpcodes(v.X, hex), caseOpcodes(v.Y, hex)...)
		case token.LAND:
			lo, hi := int64(-1), int64(-1)
			for _, side := range []ast.Expr{v.X, v.Y} {
				b, ok := side.(*ast.BinaryExpr)
				if !ok || !isOp(b.X) {
					return nil
				}
				n, ok := val(b.Y)
				if !ok {
					return nil
				}
				switch b.Op {
				case token.GEQ:
					lo = n
				case token.LEQ:
					hi = n
				case token.GTR:
					lo = n + 1
				case token.LSS:
					hi = n - 1
				default:
					return nil
				}
			}
			if lo < 0 || hi < lo || hi > 0xFF {
				return nil
			}
			var out []string
			for n := lo; n <= hi; n++ {
				out = append(out, fmtOp(n))
			}
			return out
		}
	}
	return nil
}
