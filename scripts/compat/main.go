// Command compat generates scripts/compat/MATRIX.md from the original source (reference/3777).
//
// It uses only the standard library, with stable ordering and no timestamps.
// Run it from the repository root:
//
//	go run ./scripts/compat                       # reference/3777 + internal/ -> scripts/compat/MATRIX.md
//	go run ./scripts/compat -src X -out Y -go internal   # -go "" = skip Go analysis (all rows pending)
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	src := flag.String("src", "reference/3777", "root of the original source tree")
	out := flag.String("out", "scripts/compat/MATRIX.md", "output file ('-' for stdout)")
	goDir := flag.String("go", "internal", "Go source directory for status checks (all rows pending if empty or missing)")
	flag.Parse()
	md, err := generate(*src, *goDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "compat:", err)
		os.Exit(1)
	}
	if *out == "-" {
		os.Stdout.Write(md)
		return
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "compat:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, md, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "compat:", err)
		os.Exit(1)
	}
}

func esc(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func generate(root, goDir string) ([]byte, error) {
	secs, lua, err := buildAll(root, goDir)
	if err != nil {
		return nil, err
	}
	return render(secs, lua, goDir), nil
}

// buildAll assembles the sections with their Go statuses and returns the Lua section for the introductory notes.
func buildAll(root, goDir string) ([]*Section, *Section, error) {
	if _, err := os.Stat(filepath.Join(root, "src")); err != nil {
		return nil, nil, fmt.Errorf("original source not found at %q: %w", root, err)
	}
	var secs []*Section
	add := func(s *Section, err error) error {
		if err != nil {
			return err
		}
		secs = append(secs, s)
		return nil
	}
	if err := add(buildOpcodesIn(root)); err != nil {
		return nil, nil, err
	}
	if err := add(buildOpcodesOut(root)); err != nil {
		return nil, nil, err
	}
	if err := add(buildProtocols(root)); err != nil {
		return nil, nil, err
	}
	if err := add(buildAdminManager(root)); err != nil {
		return nil, nil, err
	}
	lua, lib, cons, err := buildLua(root)
	if err != nil {
		return nil, nil, err
	}
	extra, err := buildLuaExtra(root)
	if err != nil {
		return nil, nil, err
	}
	secs = append(secs, lua, extra, lib, cons)
	xs, groups, err := buildXML(root)
	if err != nil {
		return nil, nil, err
	}
	xg := &Section{ID: "xml-groups", Title: "XML families: files and entries", Owner: "Data",
		Source: "data/**/*.xml, mods/*.xml", Unit: "file or group of files",
		Header: []string{"File/group", "Files", "Entries", "Area", "Status"}}
	for _, g := range groups {
		xg.add(g.name, g.name, strconv.Itoa(len(g.files)), strconv.Itoa(g.entries), xmlOwner(g.name))
	}
	xg.Notes = append(xg.Notes, "Entries are the root element’s uncommented direct children, such as `<action>` in actions.xml. In individual monster and NPC files, the root is the entry. This matrix inventories records, so it omits binary formats (items.otb, forgotten.otbm).")
	secs = append(secs, xg, xs)
	if err := add(buildReturnValue(root)); err != nil {
		return nil, nil, err
	}
	cfg, dist, err := buildConfig(root)
	if err != nil {
		return nil, nil, err
	}
	secs = append(secs, cfg, dist)
	if err := add(buildSQL(root)); err != nil {
		return nil, nil, err
	}

	gi := loadGoIndex(goDir)
	if gi.luaLibLoader.ready() {
		gi.luaLibReads, err = readLuaLibProof(root)
		if err != nil {
			return nil, nil, err
		}
		gi.luaNative = map[string]string{}
		for _, section := range []*Section{lua, extra} {
			for _, row := range section.Rows {
				gi.luaNative[row.Key] = section.ID
			}
		}
	}
	for _, s := range secs {
		for i := range s.Rows {
			s.Rows[i].State = gi.state(s.ID, s.Rows[i])
			s.Rows[i].Cols = append(s.Rows[i].Cols, s.Rows[i].State)
		}
	}
	if err := applyReasons(secs, motivosTSV); err != nil {
		return nil, nil, err
	}
	return secs, lua, nil
}

var statusLabels = map[string]string{
	statePending:  "pending",
	stateDone:     "implemented",
	statePartial:  "partial",
	stateNamedErr: "named error",
	stateAbsent:   "absent",
}

func render(secs []*Section, lua *Section, goDir string) []byte {
	var b bytes.Buffer
	w := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	w("# OTZ Compatibility Matrix (TFS 0.4 r3777)\n\n")
	w("> To regenerate this matrix, place an optional checkout of TFS 0.4 r3777 in `reference/3777` and run `go run ./scripts/compat`. Verify the result with `make compat`.\n")
	w("> Original source paths under `src/`, `data/`, and `mods/` are relative to `reference/3777/`. In deviation notes, original files shared by both trees, such as `config.lua.dist` and `schemas/*.sql`, carry the explicit `reference/3777/` prefix. Status reflects static analysis of the Go source. **Pending** means unchecked, **partial** means incomplete or different, **named error** marks a stub that reports a named error for an unimplemented or unsupported operation, and **absent** means no matching implementation was found. See `scripts/compat/hook.go` for the checks.\n\n")
	if st, err := os.Stat(goDir); goDir != "" && err == nil && st.IsDir() {
		w("> Go source checked: `%s/` (excluding `_test.go` and `doc.go`).\n\n", goDir)
	} else {
		w("> Go source unavailable for analysis. All rows are pending.\n\n")
	}
	w("## Counts by family\n\n")
	w("| Family | Items | Pending | Implemented | Partial | Named error | Absent | Area | Source |\n|---|---:|---:|---:|---:|---:|---:|---|---|\n")
	tot := map[string]int{}
	totalItems := 0
	for _, s := range secs {
		c := map[string]int{}
		for _, r := range s.Rows {
			c[r.State]++
		}
		w("| [%s](#%s) | %d | %d | %d | %d | %d | %d | %s | %s |\n", esc(s.Title), s.ID, len(s.Rows), c[statePending], c[stateDone], c[statePartial], c[stateNamedErr], c[stateAbsent], s.Owner, esc(s.Source))
		for k, v := range c {
			tot[k] += v
		}
		totalItems += len(s.Rows)
	}
	w("| **Total** | **%d** | %d | %d | %d | %d | %d | | |\n\n", totalItems, tot[statePending], tot[stateDone], tot[statePartial], tot[stateNamedErr], tot[stateAbsent])
	for _, n := range lua.Notes[:1] {
		w("Lua: %s\n", n)
	}
	for _, s := range secs {
		if s.ID == "lua-extra" {
			w("Lua inventory: %d in luascript.cpp + %d in NpcScript and MoveEventScript = **%d** registrations. TFS 0.4 r3777 reference total: 399.\n\n", len(lua.Rows), len(s.Rows), len(lua.Rows)+len(s.Rows))
		}
	}
	renderReasonIndex(&b, secs)
	for _, s := range secs {
		w("<a id=\"%s\"></a>\n## %s\n\n", s.ID, s.Title)
		w("Area: %s · Source: %s · One row per %s · Items: %d\n\n", s.Owner, esc(s.Source), esc(s.Unit), len(s.Rows))
		for _, n := range s.Notes {
			w("- %s\n", n)
		}
		if len(s.Notes) > 0 {
			w("\n")
		}
		renderReasons(&b, s)
		w("| %s |\n|%s\n", strings.Join(s.Header, " | "), strings.Repeat("---|", len(s.Header)))
		for _, r := range s.Rows {
			cells := make([]string, len(r.Cols))
			for i, c := range r.Cols {
				cells[i] = esc(c)
			}
			cells[len(cells)-1] = statusLabels[r.State]
			w("| %s |\n", strings.Join(cells, " | "))
		}
		w("\n")
	}
	return b.Bytes()
}

// renderReasonIndex lists one row per deviation or pending reason after the family counts.
func renderReasonIndex(b *bytes.Buffer, secs []*Section) {
	var rows []string
	for _, s := range secs {
		for _, r := range s.Reasons {
			scope := fmt.Sprintf("%d row(s)", len(r.Keys))
			if r.Whole {
				scope += " + family-wide policy"
			}
			rows = append(rows, fmt.Sprintf("| %s | %s | [%s](#%s) | %s |\n", r.ID, r.label(), esc(s.Title), s.ID, scope))
		}
	}
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(b, "## Reasons for deviations and pending work\n\nA deviation is a deliberate difference from the original C++ to address a bug, crash, security issue, or technical limitation. A pending reason records work awaiting implementation. The records in `scripts/compat/motivos.tsv` appear before each family’s table and leave the Status column unchanged.\n\n| ID | Type | Family | Scope |\n|---|---|---|---|\n")
	for _, r := range rows {
		b.WriteString(r)
	}
	b.WriteString("\n")
}

// renderReasons lists the reasons and the rows they cover before the family table.
func renderReasons(b *bytes.Buffer, s *Section) {
	if len(s.Reasons) == 0 {
		return
	}
	fmt.Fprintf(b, "**Reasons for deviations and pending work in this family**\n\n| ID | Type | Rows | Reason | References |\n|---|---|---|---|---|\n")
	for _, r := range s.Reasons {
		var ks []string
		for _, k := range r.Keys {
			ks = append(ks, "`"+esc(k)+"`")
		}
		if r.Whole {
			ks = append(ks, "family-wide policy")
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", r.ID, r.label(), strings.Join(ks, "<br>"), esc(r.Motivo), esc(r.Refs))
	}
	b.WriteString("\n")
}
