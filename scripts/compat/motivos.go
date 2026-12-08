package main

// Each deliberate deviation from the original has a reason in the MATRIX.
// The versioned motivos.tsv is embedded for deterministic output. Use "*" for a whole family.

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed motivos.tsv
var motivosTSV string

// Reason is a record resolved against a section.
type Reason struct {
	ID     string   // D1… (deviation) or P1… (pending), in file order
	Kind   string   // literal kind from the first field
	Detail string   // deviation category or batch for pending work
	Keys   []string // section row keys (empty for an entire family)
	Whole  bool     // "*" marks a family-wide policy
	Motivo string
	Refs   string
}

// parseReasons reads motivos.tsv and groups records by section.
func parseReasons(text string) (map[string][]Reason, error) {
	out := map[string][]Reason{}
	n := map[string]int{}
	for i, ln := range strings.Split(text, "\n") {
		ln = strings.TrimRight(ln, "\r")
		if strings.TrimSpace(ln) == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) != 5 {
			return nil, fmt.Errorf("motivos.tsv:%d: got %d fields, want 5 (type, section, keys, reason, references)", i+1, len(f))
		}
		for j := range f {
			f[j] = strings.TrimSpace(f[j])
			if f[j] == "" {
				return nil, fmt.Errorf("motivos.tsv:%d: empty field %d", i+1, j+1)
			}
		}
		kind, detail, _ := strings.Cut(f[0], ":")
		prefix := ""
		switch kind {
		case "deviation":
			prefix = "D"
		case "pending":
			prefix = "P"
		default:
			return nil, fmt.Errorf("motivos.tsv:%d: invalid type %q (use deviation:<category> or pending:<batch>)", i+1, f[0])
		}
		if strings.TrimSpace(detail) == "" {
			return nil, fmt.Errorf("motivos.tsv:%d: type %q is missing its category or batch", i+1, f[0])
		}
		n[prefix]++
		r := Reason{ID: fmt.Sprintf("%s%d", prefix, n[prefix]), Kind: kind, Detail: strings.TrimSpace(detail), Motivo: f[3], Refs: f[4]}
		for _, k := range strings.Split(f[2], ";") {
			k = strings.TrimSpace(k)
			switch {
			case k == "":
			case k == "*":
				r.Whole = true
			default:
				r.Keys = append(r.Keys, k)
			}
		}
		out[f[1]] = append(out[f[1]], r)
	}
	return out, nil
}

// applyReasons attaches each record after validating its section and keys.
func applyReasons(secs []*Section, text string) error {
	recs, err := parseReasons(text)
	if err != nil {
		return err
	}
	byID := map[string]*Section{}
	for _, s := range secs {
		byID[s.ID] = s
	}
	for _, id := range sortedKeys(recs) {
		s := byID[id]
		if s == nil {
			return fmt.Errorf("motivos.tsv: unknown section %q", id)
		}
		keys := map[string]bool{}
		for _, r := range s.Rows {
			keys[r.Key] = true
		}
		for _, r := range recs[id] {
			for _, k := range r.Keys {
				if !keys[k] {
					return fmt.Errorf("motivos.tsv: %s: unknown key %q in section %s", r.ID, k, id)
				}
			}
			s.Reasons = append(s.Reasons, r)
		}
	}
	return nil
}

// label formats the type for the global index and family tables.
func (r Reason) label() string {
	if r.Kind == "deviation" {
		return "deviation (" + r.Detail + ")"
	}
	return "pending (" + r.Detail + ")"
}
