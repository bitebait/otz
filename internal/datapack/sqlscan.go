// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/gopher-lua/ast"
	"github.com/yuin/gopher-lua/parse"

	"github.com/bitebait/otz/internal/tools"
)

// SQLTableRef associates a referenced SQL table with its source file and line.
type SQLTableRef struct {
	Table, File string
	Line        int
}

// ScanSQLTables locates table references in the Lua scripts and mod XML.
func ScanSQLTables(dataDir, modsDir string) ([]SQLTableRef, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	var refs []SQLTableRef
	var firstErr error
	scan := func(path string, mod bool) error {
		abs, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rel, err := filepath.Rel(cwd, abs)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		file := filepath.ToSlash(rel)
		add := func(table string, line int) {
			refs = append(refs, SQLTableRef{Table: table, File: file, Line: line})
		}
		if mod {
			return scanModSQL(path, add)
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanLuaSQL(string(source), file, 1, add)
		return nil
	}
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	data := os.DirFS(dataDir)
	record(fs.WalkDir(data, ".", func(rel string, entry fs.DirEntry, err error) error {
		path := filepath.Join(dataDir, filepath.FromSlash(rel))
		switch {
		case err != nil:
			record(fmt.Errorf("%s: %w", path, err))
		case rel == "." && !entry.IsDir():
			record(fmt.Errorf("%s: not a directory", path))
		case isSQLSource(entry, ".lua"):
			record(scan(path, false))
		}
		return nil
	}))
	mods, err := os.ReadDir(modsDir)
	record(err)
	for _, mod := range mods {
		if isSQLSource(mod, ".xml") {
			record(scan(filepath.Join(modsDir, mod.Name()), true))
		}
	}
	slices.SortFunc(refs, func(a, b SQLTableRef) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Table, b.Table))
	})
	return slices.Compact(refs), firstErr
}

func isSQLSource(entry fs.DirEntry, ext string) bool {
	return (entry.Type().IsRegular() || entry.Type()&fs.ModeSymlink != 0) && filepath.Ext(entry.Name()) == ext
}

func scanModSQL(path string, add func(string, int)) error {
	doc, err := tools.ParseXMLFile(path)
	if err != nil {
		return err
	}
	if doc.Root.Name != "mod" {
		return fmt.Errorf("%s: line %d: expected mod root element", path, doc.Root.Line)
	}
	enabled, _ := doc.Root.ReadString("enabled")
	if tools.BooleanString(enabled) {
		scanModSQLNode(doc.Root, path, add)
	}
	return nil
}

func scanModSQLNode(node *tools.XMLNode, file string, add func(string, int)) {
	var source strings.Builder
	line, endLine := 0, 0
	for _, child := range node.Children {
		switch child.Type {
		case tools.ElementNode:
			scanModSQLNode(child, file, add)
		case tools.TextNode, tools.CDataNode:
			startLine := max(1, child.Line-strings.Count(child.Content, "\n"))
			if line == 0 {
				line = startLine
			} else if startLine > endLine {
				source.WriteString(strings.Repeat("\n", startLine-endLine))
			}
			source.WriteString(child.Content)
			endLine = child.Line
		}
	}
	if line != 0 {
		scanLuaSQL(source.String(), file, line, add)
	}
}

func scanLuaSQL(source, file string, line int, add func(string, int)) {
	if strings.HasPrefix(source, "#") {
		_, rest, _ := strings.Cut(source, "\n")
		source = "\n" + rest
	}
	chunk, err := parse.Parse(strings.NewReader(source), file)
	if err != nil {
		return
	}
	walkSQLCalls(reflect.ValueOf(chunk), func(call *ast.FuncCallExpr) {
		field, ok := call.Func.(*ast.AttrGetExpr)
		if !ok || len(call.Args) == 0 {
			return
		}
		object, objectOK := field.Object.(*ast.IdentExpr)
		key, keyOK := field.Key.(*ast.StringExpr)
		if !objectOK || object.Value != "db" || !keyOK {
			return
		}
		switch key.Value {
		case "query", "storeQuery", "executeQuery", "getResult":
			var query strings.Builder
			appendSQLLiteral(&query, call.Args[0])
			for _, table := range literalSQLTables(query.String()) {
				add(table, line+call.Line()-1)
			}
		}
	})
}

// The Lua AST has no visitor and contains only acyclic syntax nodes.
func walkSQLCalls(node reflect.Value, visit func(*ast.FuncCallExpr)) {
	switch node.Kind() {
	case reflect.Interface:
		walkSQLCalls(node.Elem(), visit)
	case reflect.Pointer:
		if !node.IsNil() && node.CanInterface() {
			if call, ok := node.Interface().(*ast.FuncCallExpr); ok {
				visit(call)
			}
			walkSQLCalls(node.Elem(), visit)
		}
	case reflect.Struct:
		for i := 0; i < node.NumField(); i++ {
			walkSQLCalls(node.Field(i), visit)
		}
	case reflect.Slice:
		for i := 0; i < node.Len(); i++ {
			walkSQLCalls(node.Index(i), visit)
		}
	}
}

func appendSQLLiteral(query *strings.Builder, expr ast.Expr) {
	switch expr := expr.(type) {
	case *ast.StringExpr:
		query.WriteString(expr.Value)
	case *ast.StringConcatOpExpr:
		appendSQLLiteral(query, expr.Lhs)
		appendSQLLiteral(query, expr.Rhs)
	default:
		query.WriteByte(0) // Keep runtime values from turning partial names into literal tables.
	}
}

var sqlLexemes = regexp.MustCompile("(?s)--[^\\r\\n]*|#[^\\r\\n]*|/\\*.*?(?:\\*/|\\z)|" +
	"'(?:''|\\\\.|[^'\\\\])*(?:'|\\z)|\x60(?:\x60\x60|[^\x60])*(?:\x60|\\z)|" +
	"\"(?:\"\"|\\\\.|[^\"\\\\])*(?:\"|\\z)|[\\pL\\pN_$\\x00]+|[^[:space:]]")

func literalSQLTables(query string) []string {
	var tokens []string
	for _, token := range sqlLexemes.FindAllString(query, -1) {
		if !strings.HasPrefix(token, "--") && !strings.HasPrefix(token, "#") && !strings.HasPrefix(token, "/*") {
			tokens = append(tokens, token)
		}
	}
	var tables []string
	scopes := []string{""}
	for i, token := range tokens {
		scope := &scopes[len(scopes)-1]
		nameIndex := -1
		switch strings.ToUpper(token) {
		case "(":
			scopes = append(scopes, "")
		case ")":
			if len(scopes) > 1 {
				scopes = scopes[:len(scopes)-1]
			}
		case ";":
			*scope = ""
		case "SELECT", "INSERT", "DELETE":
			*scope = strings.ToUpper(token)
		case "UPDATE":
			if *scope == "" {
				*scope = "UPDATE"
				nameIndex = i + 1
				for nameIndex < len(tokens) && isSQLUpdateModifier(tokens[nameIndex]) {
					nameIndex++
				}
			}
		case "FROM", "JOIN":
			if *scope == "SELECT" || *scope == "DELETE" || *scope == "UPDATE" {
				nameIndex = i + 1
			}
		case "INTO":
			if *scope == "INSERT" {
				nameIndex = i + 1
			}
		default:
			if *scope == "" && token != "\x00" {
				*scope = "-"
			}
		}
		if nameIndex >= 0 {
			if table := sqlTableName(tokens, nameIndex); table != "" {
				tables = append(tables, table)
			}
		}
	}
	return tables
}

func isSQLUpdateModifier(token string) bool {
	switch strings.ToUpper(token) {
	case "LOW_PRIORITY", "IGNORE", "OR", "ROLLBACK", "ABORT", "REPLACE", "FAIL":
		return true
	default:
		return false
	}
}

func sqlTableName(tokens []string, i int) string {
	if i >= len(tokens) {
		return ""
	}
	for {
		token := tokens[i]
		if strings.IndexByte(token, 0) >= 0 {
			return ""
		}
		name := ""
		if quote := token[0]; quote == '\x60' || quote == '"' {
			if len(token) > 2 && token[len(token)-1] == quote {
				name = strings.ReplaceAll(token[1:len(token)-1], token[:1]+token[:1], token[:1])
			}
		} else if first, _ := utf8.DecodeRuneInString(token); first == '_' || unicode.IsLetter(first) {
			name = token
		}
		if name == "" || i+1 == len(tokens) || tokens[i+1] != "." {
			return name
		}
		i += 2
		if i >= len(tokens) {
			return ""
		}
	}
}
