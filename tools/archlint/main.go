// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

func main() {
	os.Exit(run(".", os.Stderr))
}

func run(root string, out io.Writer) int {
	module, err := readModule(filepath.Join(root, "go.mod"))
	if err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	status := 0
	for _, dir := range []string{"world", "netmsg", "position"} {
		found, err := scan(root, filepath.Join("internal", dir), module, out)
		if err != nil {
			fmt.Fprintln(out, err)
			return 2
		}
		if found {
			status = 1
		}
	}
	return status
}

func readModule(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	module := ""
	lines := bufio.NewScanner(file)
	for line := 1; lines.Scan(); line++ {
		before, _, _ := strings.Cut(lines.Text(), "//")
		fields := strings.Fields(before)
		if len(fields) == 0 || fields[0] != "module" {
			continue
		}
		if len(fields) != 2 || module != "" {
			return "", fmt.Errorf("%s:%d:1: invalid module directive", path, line)
		}
		value := fields[1]
		if strings.HasPrefix(value, "`") || strings.HasPrefix(value, "\"") {
			value, err = strconv.Unquote(value)
		}
		if err != nil || value == "" || strings.ContainsFunc(value, unicode.IsSpace) || strings.ContainsAny(value, "\"`\\") {
			return "", fmt.Errorf("%s:%d:1: invalid module path", path, line)
		}
		module = value
	}
	if err := lines.Err(); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if module == "" {
		return "", fmt.Errorf("%s: missing module directive", path)
	}
	return module, nil
}

func scan(root, dir, module string, out io.Writer) (bool, error) {
	violations := false
	err := fs.WalkDir(os.DirFS(root), filepath.ToSlash(dir), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		set := token.NewFileSet()
		source, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(set, path, source, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			at := set.Position(spec.Path.Pos())
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return fmt.Errorf("%s: invalid import path: %w", at, err)
			}
			if forbidden(module, imported) {
				fmt.Fprintf(out, "%s: prohibited import %q\n", at, imported)
				violations = true
			}
		}
		return nil
	})
	return violations, err
}

func forbidden(module, imported string) bool {
	relative, ok := strings.CutPrefix(imported, module+"/internal/")
	if !ok {
		return false
	}
	pkg, _, _ := strings.Cut(relative, "/")
	switch pkg {
	case "db", "server", "net":
		return true
	}
	return false
}
