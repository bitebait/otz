package main

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Section is a matrix family with one table row per item.
// The analysis in hook.go fills in each row's status.
type Section struct {
	ID     string
	Title  string
	Owner  string // responsible area (Network, Lua, World, Data, Database)
	Source string // main source in the original
	Unit   string // what each row represents
	Header []string
	Rows   []Row
	Notes  []string
	// Reasons records deviations and pending work for the family (motivos.tsv).
	Reasons []Reason
}

// Row is a matrix entry. Key identifies it during status checks.
type Row struct {
	Key   string
	Cols  []string
	State string
}

func (s *Section) add(key string, cols ...string) {
	s.Rows = append(s.Rows, Row{Key: key, Cols: cols})
}

type srcFile struct {
	Rel   string // path relative to the original source root, such as src/luascript.cpp
	Lines []string
}

func readLines(root, rel string) (*srcFile, error) {
	f, err := os.Open(filepath.Join(root, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	var out []string
	for sc.Scan() {
		out = append(out, strings.TrimRight(sc.Text(), "\r"))
	}
	return &srcFile{Rel: rel, Lines: out}, sc.Err()
}

func loc(rel string, line int) string { return rel + ":" + strconv.Itoa(line) }

func listFiles(root, sub string, exts ...string) []string {
	var out []string
	base := filepath.Join(root, sub)
	filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		for _, e := range exts {
			if strings.EqualFold(filepath.Ext(p), e) {
				r, _ := filepath.Rel(root, p)
				out = append(out, filepath.ToSlash(r))
				break
			}
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func isCommentLine(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), "//")
}

func sortedKeys[V any](m map[string]V) []string {
	k := make([]string, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}
