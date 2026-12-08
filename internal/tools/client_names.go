// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// NameSource is the origin of a name presented for identity resolution.
type NameSource uint8

const (
	// NameSourceLatin1 is a name received from a client whose wire mode is Latin-1.
	NameSourceLatin1 NameSource = iota
	// NameSourceRaw is a name received from a client whose wire mode preserves bytes.
	NameSourceRaw
	// NameSourceInternal is a name produced inside the server, including scripts.
	NameSourceInternal
)

// NameStatus is the outcome of resolving one name inside an already limited scope.
// NameReadError is reserved for the caller that loaded the candidates: ResolveName
// does not perform I/O and never returns it.
type NameStatus uint8

const (
	NameAbsent NameStatus = iota
	NameFound
	NameAmbiguous
	NameReadError
)

// ErrNameNUL is returned when a received identity contains a NUL byte.
var ErrNameNUL = errors.New("tools: name contains a NUL byte")

// ErrNameSource is returned when source is not a known origin.
var ErrNameSource = errors.New("tools: unknown name source")

// NameCandidate is one stored identity. GUID is the deduplication key;
// a repeated GUID keeps the first name.
type NameCandidate struct {
	GUID uint32
	Name string
}

// NameHit is the single identity selected for a received name.
// Canonical is the stored spelling. ProjectClientName and ExpandClientName
// recover the Latin-1 selector and the UTF-8 expansion.
type NameHit struct {
	GUID      uint32
	Canonical string
}

// SelectedName is one list row that a Latin-1 client can still choose.
type SelectedName struct {
	Index int
	Wire  string
}

// ProjectClientName maps a stored name to the Latin-1 selector.
// A name that is not valid UTF-8 is kept byte for byte, so a legacy spelling
// is not recoded. Valid UTF-8 is projected only when every character fits in
// Latin-1. NUL and any character above U+00FF fail the whole name. The
// projection does not replace, strip accents, or apply a display fallback.
func ProjectClientName(name string) (string, bool) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", false
	}
	if !utf8.ValidString(name) {
		return name, true
	}
	for _, r := range name {
		if r > 0xFF {
			return "", false
		}
	}
	out := make([]byte, 0, len(name))
	for _, r := range name {
		out = append(out, byte(r))
	}
	return string(out), true
}

// ExpandClientName encodes each byte as its UTF-8 character.
// It fails when name contains a NUL byte.
func ExpandClientName(name string) (string, bool) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(name) + len(name)/2)
	for i := 0; i < len(name); i++ {
		b.WriteRune(rune(name[i]))
	}
	return b.String(), true
}

// CandidateSelector is the byte sequence an identity emits for source.
// Latin-1 fails when the stored name cannot be represented. Raw and internal
// origins return the stored bytes when they contain no NUL.
func CandidateSelector(source NameSource, canonical string) (string, bool) {
	switch source {
	case NameSourceLatin1:
		return ProjectClientName(canonical)
	case NameSourceRaw, NameSourceInternal:
		if strings.IndexByte(canonical, 0) >= 0 {
			return "", false
		}
		return canonical, true
	default:
		return "", false
	}
}

// Latin1Selectable projects names and drops rows a Latin-1 client must not be
// offered. A row is omitted when it contains NUL, does not fit in Latin-1, is
// longer than maxLen, or shares its selector with another row. Every row in a
// shared selector is omitted. The result keeps input order.
func Latin1Selectable(names []string, maxLen int) []SelectedName {
	type item struct {
		index int
		wire  string
	}
	groups := make(map[string][]item, len(names))
	order := make([]string, 0, len(names))
	for i, name := range names {
		wire, ok := ProjectClientName(name)
		if !ok || len(wire) > maxLen {
			continue
		}
		if _, seen := groups[wire]; !seen {
			order = append(order, wire)
		}
		groups[wire] = append(groups[wire], item{index: i, wire: wire})
	}
	out := make([]SelectedName, 0, len(names))
	for _, wire := range order {
		rows := groups[wire]
		if len(rows) != 1 {
			continue
		}
		out = append(out, SelectedName{Index: rows[0].index, Wire: rows[0].wire})
	}
	return out
}

// ResolveName selects at most one candidate for received.
// candidates must already be limited to one admission scope.
// A Latin-1 query discards stored names whose selector differs, and it is
// ambiguous when two identities emit that exact selector. Literal bytes win
// over ASCII case, and both win over the other representation. An alternative
// that is identical to the query is ignored.
func ResolveName(source NameSource, received string, candidates []NameCandidate) (NameHit, NameStatus, error) {
	if strings.IndexByte(received, 0) >= 0 {
		return NameHit{}, NameAbsent, ErrNameNUL
	}
	switch source {
	case NameSourceLatin1, NameSourceRaw, NameSourceInternal:
	default:
		return NameHit{}, NameAbsent, ErrNameSource
	}
	prepared := dedupCandidates(candidates)
	scope := prepared
	if source == NameSourceLatin1 {
		if latin1SelectorCollision(prepared, received) {
			return NameHit{}, NameAmbiguous, nil
		}
		scope = latin1Matches(prepared, received)
	}
	if hit, status, done := matchNames(scope, received, false); done {
		return hit, status, nil
	}
	if hit, status, done := matchNames(scope, received, true); done {
		return hit, status, nil
	}
	alt, ok := alternativeClientName(source, received)
	if !ok || alt == received {
		return NameHit{}, NameAbsent, nil
	}
	if hit, status, done := matchNames(scope, alt, false); done {
		return hit, status, nil
	}
	if hit, status, done := matchNames(scope, alt, true); done {
		return hit, status, nil
	}
	return NameHit{}, NameAbsent, nil
}

func dedupCandidates(in []NameCandidate) []NameCandidate {
	seen := make(map[uint32]struct{}, len(in))
	out := make([]NameCandidate, 0, len(in))
	for _, c := range in {
		if strings.IndexByte(c.Name, 0) >= 0 {
			continue
		}
		if _, ok := seen[c.GUID]; ok {
			continue
		}
		seen[c.GUID] = struct{}{}
		out = append(out, c)
	}
	return out
}

func latin1SelectorCollision(pool []NameCandidate, received string) bool {
	var guid uint32
	n := 0
	for _, c := range pool {
		sel, ok := ProjectClientName(c.Name)
		if !ok || sel != received {
			continue
		}
		if n == 0 {
			guid = c.GUID
			n = 1
			continue
		}
		if c.GUID != guid {
			return true
		}
	}
	return false
}

func latin1Matches(pool []NameCandidate, received string) []NameCandidate {
	out := make([]NameCandidate, 0, len(pool))
	for _, c := range pool {
		sel, ok := ProjectClientName(c.Name)
		if !ok || !equalFold(sel, received) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func matchNames(pool []NameCandidate, want string, fold bool) (NameHit, NameStatus, bool) {
	var hit NameCandidate
	var guid uint32
	n := 0
	for _, c := range pool {
		eq := c.Name == want
		if fold {
			eq = equalFold(c.Name, want)
		}
		if !eq {
			continue
		}
		if n == 0 {
			hit = c
			guid = c.GUID
			n = 1
			continue
		}
		if c.GUID != guid {
			return NameHit{}, NameAmbiguous, true
		}
	}
	if n == 0 {
		return NameHit{}, NameAbsent, false
	}
	return NameHit{GUID: hit.GUID, Canonical: hit.Name}, NameFound, true
}

func alternativeClientName(source NameSource, received string) (string, bool) {
	switch source {
	case NameSourceLatin1:
		return ExpandClientName(received)
	case NameSourceRaw, NameSourceInternal:
		if !utf8.ValidString(received) {
			return ExpandClientName(received)
		}
		return ProjectClientName(received)
	default:
		return "", false
	}
}
