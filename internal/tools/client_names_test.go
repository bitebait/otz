// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"errors"
	"testing"
)

func TestProjectClientName(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{name: "empty", ok: true},
		{name: "ascii", in: "Bob", want: "Bob", ok: true},
		{name: "portuguese", in: "Jos\u00e9", want: "Jos\xe9", ok: true},
		{name: "e acute", in: "\u00c9loi", want: "\xc9loi", ok: true},
		{name: "legacy byte", in: "\xc9loi", want: "\xc9loi", ok: true},
		{name: "utf-8 wins over the same bytes", in: "\xc3\xa9", want: "\xe9", ok: true},
		{name: "double encoded", in: "\xc3\x83\xc2\xa9", want: "\xc3\xa9", ok: true},
		{name: "invalid sequence kept whole", in: "\xff\xc3\xa9", want: "\xff\xc3\xa9", ok: true},
		{name: "above latin1", in: "\u65e5"},
		{name: "mixed", in: "A\u65e5"},
		{name: "ligature", in: "\u0153"},
		{name: "euro", in: "\u20ac"},
		{name: "nul", in: "A\x00B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ProjectClientName(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("ProjectClientName(%q) = %q %v, want %q %v", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestExpandClientName(t *testing.T) {
	got, ok := ExpandClientName("\xe9")
	if !ok || got != "\u00e9" {
		t.Fatalf("expand e9 = %q %v", got, ok)
	}
	got, ok = ExpandClientName("\xc3\xa9")
	if !ok || got != "\xc3\x83\xc2\xa9" {
		t.Fatalf("expand c3 a9 = %q %v", got, ok)
	}
	got, ok = ExpandClientName("A")
	if !ok || got != "A" {
		t.Fatalf("expand ascii = %q %v", got, ok)
	}
	if _, ok = ExpandClientName("A\x00"); ok {
		t.Fatal("expand accepted NUL")
	}
}

func TestProjectExpandRoundTrip(t *testing.T) {
	for b := 1; b < 256; b++ {
		in := string([]byte{byte(b)})
		exp, ok := ExpandClientName(in)
		if !ok {
			t.Fatalf("expand %02x", b)
		}
		back, ok := ProjectClientName(exp)
		if !ok || back != in {
			t.Fatalf("round trip %02x = %q %v", b, back, ok)
		}
	}
	wire, ok := ProjectClientName("\u00e9")
	if !ok || wire != "\xe9" {
		t.Fatalf("project e-acute = %q %v", wire, ok)
	}
	back, ok := ExpandClientName(wire)
	if !ok || back != "\u00e9" {
		t.Fatalf("expand projected e-acute = %q %v", back, ok)
	}
}

func TestLatin1Selectable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		in    []string
		max   int
		wantI []int
		wantW []string
	}{
		{name: "empty", max: 8},
		{name: "projects and keeps order", in: []string{"Bob", "Jos\u00e9", "Ann"}, max: 8,
			wantI: []int{0, 1, 2}, wantW: []string{"Bob", "Jos\xe9", "Ann"}},
		{name: "drops unrepresentable", in: []string{"\u65e5", "Bob"}, max: 8,
			wantI: []int{1}, wantW: []string{"Bob"}},
		{name: "drops nul", in: []string{"A\x00B", "Bob"}, max: 8,
			wantI: []int{1}, wantW: []string{"Bob"}},
		{name: "drops the shared selector", in: []string{"\xc9x", "\u00c9x", "Bob"}, max: 8,
			wantI: []int{2}, wantW: []string{"Bob"}},
		{name: "keeps distinct case", in: []string{"Eloi", "eloi"}, max: 8,
			wantI: []int{0, 1}, wantW: []string{"Eloi", "eloi"}},
		{name: "drops over the length", in: []string{"Jose", "Bob"}, max: 3,
			wantI: []int{1}, wantW: []string{"Bob"}},
		{name: "keeps a name that shrinks under the length", in: []string{"Jos\u00e9"}, max: 4,
			wantI: []int{0}, wantW: []string{"Jos\xe9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Latin1Selectable(tc.in, tc.max)
			if len(got) != len(tc.wantI) {
				t.Fatalf("kept %d, want %d (%v)", len(got), len(tc.wantI), got)
			}
			for i, row := range got {
				if row.Index != tc.wantI[i] || row.Wire != tc.wantW[i] {
					t.Fatalf("row %d = %+v, want index %d wire %q", i, row, tc.wantI[i], tc.wantW[i])
				}
			}
		})
	}
}

func TestResolveName(t *testing.T) {
	eloi := "\u00c9loi"
	legacy := "\xc9loi"
	utf8E := "\u00e9"
	latinE := "\xe9"
	doubleE := "\xc3\x83\xc2\xa9"
	storedE := "\xc3\xa9"
	for _, tc := range []struct {
		name       string
		source     NameSource
		received   string
		candidates []NameCandidate
		status     NameStatus
		guid       uint32
		canonical  string
		wantErr    error
	}{
		{name: "latin1 expands to the stored utf-8", source: NameSourceLatin1, received: latinE,
			candidates: []NameCandidate{{1, utf8E}}, status: NameFound, guid: 1, canonical: utf8E},
		{name: "latin1 bytes do not select their utf-8 lookalike", source: NameSourceLatin1, received: storedE,
			candidates: []NameCandidate{{1, storedE}}, status: NameAbsent},
		{name: "latin1 bytes select the double encoded name", source: NameSourceLatin1, received: storedE,
			candidates: []NameCandidate{{1, storedE}, {2, doubleE}}, status: NameFound, guid: 2, canonical: doubleE},
		{name: "latin1 selector collision", source: NameSourceLatin1, received: legacy,
			candidates: []NameCandidate{{1, legacy}, {2, eloi}}, status: NameAmbiguous},
		{name: "same guid is not a collision", source: NameSourceLatin1, received: latinE,
			candidates: []NameCandidate{{1, utf8E}, {1, latinE}}, status: NameFound, guid: 1, canonical: utf8E},
		{name: "literal beats case", source: NameSourceLatin1, received: "Eloi",
			candidates: []NameCandidate{{1, "eloi"}, {2, "Eloi"}}, status: NameFound, guid: 2, canonical: "Eloi"},
		{name: "case is ambiguous without a literal", source: NameSourceLatin1, received: "ELOI",
			candidates: []NameCandidate{{1, "Eloi"}, {2, "eloi"}}, status: NameAmbiguous},
		{name: "unique case", source: NameSourceLatin1, received: "eloi",
			candidates: []NameCandidate{{1, "Eloi"}}, status: NameFound, guid: 1, canonical: "Eloi"},
		{name: "accented and plain stay distinct", source: NameSourceLatin1, received: legacy,
			candidates: []NameCandidate{{1, eloi}, {2, "Eloi"}}, status: NameFound, guid: 1, canonical: eloi},
		{name: "raw literal beats the legacy alternative", source: NameSourceRaw, received: storedE,
			candidates: []NameCandidate{{1, storedE}, {2, latinE}}, status: NameFound, guid: 1, canonical: storedE},
		{name: "raw legacy literal beats the utf-8 alternative", source: NameSourceRaw, received: latinE,
			candidates: []NameCandidate{{1, storedE}, {2, latinE}}, status: NameFound, guid: 2, canonical: latinE},
		{name: "raw projects when the literal is absent", source: NameSourceRaw, received: storedE,
			candidates: []NameCandidate{{2, latinE}}, status: NameFound, guid: 2, canonical: latinE},
		{name: "raw expands an invalid sequence", source: NameSourceRaw, received: latinE,
			candidates: []NameCandidate{{1, storedE}}, status: NameFound, guid: 1, canonical: storedE},
		{name: "internal uses the raw rule", source: NameSourceInternal, received: storedE,
			candidates: []NameCandidate{{2, latinE}}, status: NameFound, guid: 2, canonical: latinE},
		{name: "raw keeps a name outside latin1", source: NameSourceRaw, received: "\u65e5",
			candidates: []NameCandidate{{4, "\u65e5"}}, status: NameFound, guid: 4, canonical: "\u65e5"},
		{name: "latin1 cannot select a name outside latin1", source: NameSourceLatin1, received: "\u65e5",
			candidates: []NameCandidate{{4, "\u65e5"}}, status: NameAbsent},
		{name: "absent", source: NameSourceLatin1, received: "Bob", status: NameAbsent},
		{name: "nul", source: NameSourceRaw, received: "A\x00", wantErr: ErrNameNUL},
		{name: "unknown source", source: NameSource(9), received: "Bob", wantErr: ErrNameSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hit, status, err := ResolveName(tc.source, tc.received, tc.candidates)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if status != tc.status || hit.GUID != tc.guid || hit.Canonical != tc.canonical {
				t.Fatalf("result = %+v %v, want guid %d %q %v", hit, status, tc.guid, tc.canonical, tc.status)
			}
		})
	}
}

func TestCandidateSelector(t *testing.T) {
	wire, ok := CandidateSelector(NameSourceLatin1, "Jos\u00e9")
	if !ok || wire != "Jos\xe9" {
		t.Fatalf("latin1 selector = %q %v", wire, ok)
	}
	if _, ok = CandidateSelector(NameSourceLatin1, "\u65e5"); ok {
		t.Fatal("latin1 selector accepted a name outside Latin-1")
	}
	wire, ok = CandidateSelector(NameSourceRaw, "\u65e5")
	if !ok || wire != "\u65e5" {
		t.Fatalf("raw selector = %q %v", wire, ok)
	}
	wire, ok = CandidateSelector(NameSourceInternal, "\xc9")
	if !ok || wire != "\xc9" {
		t.Fatalf("internal selector = %q %v", wire, ok)
	}
	if _, ok = CandidateSelector(NameSourceRaw, "A\x00"); ok {
		t.Fatal("selector accepted NUL")
	}
}
